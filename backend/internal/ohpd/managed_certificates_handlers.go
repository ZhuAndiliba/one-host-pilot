package ohpd

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"strings"
	"time"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/protocol"
)

// TXTLookupFunc resolves DNS TXT records for DNS-01 propagation checks.
// Injectable on Server for deterministic unit tests without real DNS queries.
type TXTLookupFunc func(ctx context.Context, host string) ([]string, error)

const (
	defaultCertDNSPollInterval = 3 * time.Second
	defaultCertDNSMaxAttempts  = 40
	defaultCertRenewBeforeDays = 30
)

func defaultTXTLookup(ctx context.Context, host string) ([]string, error) {
	lookupCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	return net.DefaultResolver.LookupTXT(lookupCtx, strings.TrimSpace(host))
}

func (s *Server) tryAcquireCertLock(certID string) (release func(), ok bool) {
	s.certLockMu.Lock()
	defer s.certLockMu.Unlock()
	if s.certInFlight == nil {
		s.certInFlight = make(map[string]struct{})
	}
	if _, busy := s.certInFlight[certID]; busy {
		return nil, false
	}
	s.certInFlight[certID] = struct{}{}
	return func() {
		s.certLockMu.Lock()
		delete(s.certInFlight, certID)
		s.certLockMu.Unlock()
	}, true
}

func normalizeCertKeyAlgorithm(raw string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return protocol.CertKeyAlgoEC256, true
	}
	switch v {
	case protocol.CertKeyAlgoEC256, protocol.CertKeyAlgoRSA2048, protocol.CertKeyAlgoRSA4096:
		return v, true
	default:
		return "", false
	}
}

func normalizeCertValidationMode(raw string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return protocol.CertValidationModeDirect, true
	}
	switch v {
	case protocol.CertValidationModeDirect, protocol.CertValidationModeCNAMEDelegation:
		return v, true
	default:
		return "", false
	}
}

func isValidDNSLabel(label string, allowUnderscore bool) bool {
	if len(label) == 0 || len(label) > 63 {
		return false
	}
	if label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for i := 0; i < len(label); i++ {
		c := label[i]
		isAlpha := (c >= 'a' && c <= 'z')
		isDigit := (c >= '0' && c <= '9')
		if isAlpha || isDigit || c == '-' {
			continue
		}
		if allowUnderscore && c == '_' {
			continue
		}
		return false
	}
	return true
}

// normalizeFQDN validates and canonicalizes a non-wildcard DNS hostname (used
// for delegation targets and _acme-challenge records).
func normalizeFQDN(raw string, allowUnderscore bool) (string, error) {
	clean := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if clean == "" || len(clean) > 253 {
		return "", errors.New("域名格式无效")
	}
	if strings.ContainsAny(clean, " \t\r\n/*") {
		return "", fmt.Errorf("域名 %q 包含非法字符", raw)
	}
	if net.ParseIP(clean) != nil {
		return "", fmt.Errorf("不支持 IP 地址 %q，请填写有效域名", raw)
	}
	labels := strings.Split(clean, ".")
	if len(labels) < 2 {
		return "", fmt.Errorf("域名 %q 至少需要两级标签", raw)
	}
	for _, lbl := range labels {
		if !isValidDNSLabel(lbl, allowUnderscore) {
			return "", fmt.Errorf("域名 %q 标签 %q 格式无效", raw, lbl)
		}
	}
	return clean, nil
}

// normalizeCertificateDomain validates and canonicalizes one certificate SAN
// (supports exact hostnames and single-leading-label wildcards like *.example.com).
func normalizeCertificateDomain(raw string) (string, error) {
	clean := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if clean == "" || len(clean) > 253 {
		return "", errors.New("域名不能为空且长度不能超过 253 字符")
	}
	if strings.ContainsAny(clean, " \t\r\n/") {
		return "", fmt.Errorf("域名 %q 格式无效", raw)
	}
	wildcard := false
	base := clean
	if strings.HasPrefix(clean, "*.") {
		wildcard = true
		base = strings.TrimPrefix(clean, "*.")
		if strings.Contains(base, "*") {
			return "", fmt.Errorf("通配符域名 %q 仅允许最左侧单个 *.", raw)
		}
	} else if strings.Contains(clean, "*") {
		return "", fmt.Errorf("通配符域名 %q 仅允许形如 *.example.com 的格式", raw)
	}
	if net.ParseIP(base) != nil {
		return "", fmt.Errorf("DNS-01 证书不支持 IP 地址 %q", raw)
	}
	labels := strings.Split(base, ".")
	if len(labels) < 2 {
		if wildcard {
			return "", fmt.Errorf("通配符域名 %q 不能仅包含顶级域", raw)
		}
		return "", fmt.Errorf("域名 %q 至少需要两级标签", raw)
	}
	for _, lbl := range labels {
		if !isValidDNSLabel(lbl, false) {
			return "", fmt.Errorf("域名 %q 标签 %q 格式无效", raw, lbl)
		}
	}
	if wildcard {
		return "*." + base, nil
	}
	return base, nil
}

func normalizeCertificateDomains(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, errors.New("请至少填写一个域名")
	}
	if len(raw) > 100 {
		return nil, errors.New("单张证书最多包含 100 个域名")
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		norm, err := normalizeCertificateDomain(item)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	if len(out) == 0 {
		return nil, errors.New("请至少填写一个有效域名")
	}
	return out, nil
}

// acmeChallengeFQDN returns `_acme-challenge.<normalized-domain>`, stripping a
// leading `*.` for wildcard domains per RFC 8555 Section 8.4.
func acmeChallengeFQDN(domain string) string {
	d := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	d = strings.TrimPrefix(d, "*.")
	return "_acme-challenge." + d
}

type resolvedDomainValidationPlan struct {
	Domain               string
	Mode                 string
	DNSAccountID         string
	ChallengeFQDN        string
	DelegationTargetFQDN string
	WriteFQDN            string
}

func buildDomainValidationPlans(
	domains []string,
	defaultMode string,
	defaultDNSAccountID string,
	defaultDelegationTarget string,
	rules []protocol.CertificateDomainValidationRule,
) ([]resolvedDomainValidationPlan, []protocol.CertificateDomainValidationRule, []DNSAccountRefBinding, error) {
	domainSet := make(map[string]struct{}, len(domains))
	for _, d := range domains {
		domainSet[d] = struct{}{}
	}

	// Normalize explicit per-domain rules and deduplicate by canonical domain (last wins).
	ruleByDomain := make(map[string]protocol.CertificateDomainValidationRule, len(rules))
	ruleOrder := make([]string, 0, len(rules))
	for _, r := range rules {
		normDom, err := normalizeCertificateDomain(r.Domain)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("域名验证规则无效：%w", err)
		}
		if _, ok := domainSet[normDom]; !ok {
			return nil, nil, nil, fmt.Errorf("域名验证规则中的 %q 不在当前证书域名列表中", normDom)
		}
		mode, ok := normalizeCertValidationMode(r.Mode)
		if !ok {
			return nil, nil, nil, fmt.Errorf("域名 %q 的验证模式必须为 direct 或 cname_delegation", normDom)
		}
		target := ""
		if mode == protocol.CertValidationModeCNAMEDelegation {
			rawTarget := strings.TrimSpace(r.DelegationTargetFQDN)
			if rawTarget == "" {
				rawTarget = defaultDelegationTarget
			}
			normTarget, err := normalizeFQDN(rawTarget, true)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("域名 %q 启用 CNAME 验证委派时必须填写有效的委派目标域名", normDom)
			}
			if strings.EqualFold(normTarget, acmeChallengeFQDN(normDom)) {
				return nil, nil, nil, fmt.Errorf("域名 %q 的 CNAME 委派目标不能指向自身的 %s（自环委派无效）", normDom, acmeChallengeFQDN(normDom))
			}
			target = normTarget
		}
		clean := protocol.CertificateDomainValidationRule{
			Domain:               normDom,
			Mode:                 mode,
			DNSAccountID:         strings.TrimSpace(r.DNSAccountID),
			DelegationTargetFQDN: target,
		}
		if _, existed := ruleByDomain[normDom]; !existed {
			ruleOrder = append(ruleOrder, normDom)
		}
		ruleByDomain[normDom] = clean
	}
	cleanRules := make([]protocol.CertificateDomainValidationRule, 0, len(ruleOrder))
	for _, dom := range ruleOrder {
		cleanRules = append(cleanRules, ruleByDomain[dom])
	}

	plans := make([]resolvedDomainValidationPlan, 0, len(domains))
	dnsRefs := make([]DNSAccountRefBinding, 0, len(domains)+1)
	cleanDefaultAccID := strings.TrimSpace(defaultDNSAccountID)
	defaultUsage := ""
	if cleanDefaultAccID != "" {
		defaultUsage = "default"
		if defaultMode == protocol.CertValidationModeCNAMEDelegation {
			defaultUsage = protocol.CertValidationModeCNAMEDelegation
		}
		dnsRefs = append(dnsRefs, DNSAccountRefBinding{
			AccountID: cleanDefaultAccID,
			Usage:     defaultUsage,
		})
	}

	for _, dom := range domains {
		mode := defaultMode
		accID := cleanDefaultAccID
		target := strings.TrimSpace(defaultDelegationTarget)
		if override, ok := ruleByDomain[dom]; ok {
			mode = override.Mode
			if override.DNSAccountID != "" {
				accID = override.DNSAccountID
			}
			if mode == protocol.CertValidationModeCNAMEDelegation {
				if override.DelegationTargetFQDN != "" {
					target = override.DelegationTargetFQDN
				}
			} else {
				target = ""
			}
		}

		if accID == "" {
			return nil, nil, nil, fmt.Errorf("域名 %q 未绑定用于写入 DNS-01 TXT 的共享 DNS 账号", dom)
		}
		challengeFQDN := acmeChallengeFQDN(dom)
		writeFQDN := challengeFQDN
		usage := "direct"
		if mode == protocol.CertValidationModeCNAMEDelegation {
			if target == "" {
				return nil, nil, nil, fmt.Errorf("域名 %q 启用 CNAME 验证委派时必须填写委派目标域名", dom)
			}
			normTarget, err := normalizeFQDN(target, true)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("域名 %q 的 CNAME 委派目标无效：%w", dom, err)
			}
			if strings.EqualFold(normTarget, challengeFQDN) {
				return nil, nil, nil, fmt.Errorf("域名 %q 的 CNAME 委派目标不能指向自身的 %s（自环委派无效）", dom, challengeFQDN)
			}
			target = normTarget
			writeFQDN = normTarget
			usage = protocol.CertValidationModeCNAMEDelegation
		}

		// Avoid inserting a redundant (account, cert, "direct") row when the same
		// account is already referenced as this certificate's "default" direct account.
		if !(usage == "direct" && defaultUsage == "default" && accID == cleanDefaultAccID) {
			dnsRefs = append(dnsRefs, DNSAccountRefBinding{
				AccountID: accID,
				Usage:     usage,
			})
		}
		plans = append(plans, resolvedDomainValidationPlan{
			Domain:               dom,
			Mode:                 mode,
			DNSAccountID:         accID,
			ChallengeFQDN:        challengeFQDN,
			DelegationTargetFQDN: target,
			WriteFQDN:            writeFQDN,
		})
	}

	return plans, cleanRules, dnsRefs, nil
}

func computeCertDaysLeft(notAfter *time.Time, now time.Time) *int {
	if notAfter == nil {
		return nil
	}
	days := int(math.Floor(notAfter.UTC().Sub(now.UTC()).Hours() / 24.0))
	return &days
}

func effectiveManagedCertStatus(rec *ManagedCertificateRecord, now time.Time) (string, *int) {
	daysLeft := computeCertDaysLeft(rec.CertNotAfter, now)
	st := strings.TrimSpace(rec.Status)
	if st == "" {
		st = protocol.ManagedCertStatusPending
	}
	if st == protocol.ManagedCertStatusIssued && daysLeft != nil && *daysLeft <= rec.RenewBeforeDays {
		return protocol.ManagedCertStatusRenewDue, daysLeft
	}
	return st, daysLeft
}

func (s *Server) buildManagedCertificateDTO(
	rec *ManagedCertificateRecord,
	acmeMap map[string]ACMEAccountRecord,
	dnsMap map[string]DNSProviderAccountRecord,
	now time.Time,
) protocol.ManagedCertificateDTO {
	if rec == nil {
		return protocol.ManagedCertificateDTO{
			Domains:         []string{},
			ValidationRules: []protocol.CertificateDomainValidationRule{},
			CertSANs:        []string{},
		}
	}
	status, daysLeft := effectiveManagedCertStatus(rec, now)

	domains := append([]string{}, rec.Domains...)
	sans := append([]string{}, rec.CertSANs...)

	rules := make([]protocol.CertificateDomainValidationRule, 0, len(rec.ValidationRules))
	for _, r := range rec.ValidationRules {
		enriched := r
		enriched.ChallengeRecordName = acmeChallengeFQDN(r.Domain)
		if dnsAcc, ok := dnsMap[r.DNSAccountID]; ok {
			enriched.DNSAccountName = dnsAcc.Name
			enriched.DNSProvider = dnsAcc.Provider
		}
		rules = append(rules, enriched)
	}

	dto := protocol.ManagedCertificateDTO{
		ID:                   rec.ID,
		Name:                 rec.Name,
		ACMEAccountID:        rec.ACMEAccountID,
		Domains:              domains,
		RegisteredDomainID:   rec.RegisteredDomainID,
		HostnameEndpointID:   rec.HostnameEndpointID,
		KeyAlgorithm:         rec.KeyAlgorithm,
		ValidationMode:       rec.ValidationMode,
		DefaultDNSAccountID:  rec.DefaultDNSAccountID,
		DelegationTargetFQDN: rec.DelegationTargetFQDN,
		ValidationRules:      rules,
		AutoRenew:            rec.AutoRenew,
		RenewBeforeDays:      rec.RenewBeforeDays,
		Status:               status,
		HasCertificate:       strings.TrimSpace(rec.FullchainPEMEnc) != "" && strings.TrimSpace(rec.PrivkeyPEMEnc) != "",
		CertSerial:           rec.CertSerial,
		CertFingerprint:      rec.CertFingerprint,
		CertIssuer:           rec.CertIssuer,
		CertNotBefore:        formatTimestamp(rec.CertNotBefore),
		CertNotAfter:         formatTimestamp(rec.CertNotAfter),
		DaysLeft:             daysLeft,
		CertSANs:             sans,
		LastIssuedAt:         formatTimestamp(rec.LastIssuedAt),
		LastError:            rec.LastError,
		ConsecutiveFailures:  rec.ConsecutiveFailures,
		NextRetryAt:          formatTimestamp(rec.NextRetryAt),
		TargetSummary:        protocol.CertificateTargetSummaryDTO{},
		CreatedAt:            rec.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:            rec.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if acmeAcc, ok := acmeMap[rec.ACMEAccountID]; ok {
		dto.ACMEAccountName = acmeAcc.Name
		dto.ACMECAProvider = acmeAcc.CAProvider
	}
	if dnsAcc, ok := dnsMap[rec.DefaultDNSAccountID]; ok {
		dto.DefaultDNSAccountName = dnsAcc.Name
		dto.DefaultDNSProvider = dnsAcc.Provider
	}
	return dto
}

func (s *Server) loadCertLookupMaps(ctx context.Context) (map[string]ACMEAccountRecord, map[string]DNSProviderAccountRecord) {
	acmeMap := make(map[string]ACMEAccountRecord)
	if acmeList, err := s.store.ListACMEAccounts(ctx); err == nil {
		for _, a := range acmeList {
			acmeMap[a.ID] = a
		}
	}
	dnsMap := make(map[string]DNSProviderAccountRecord)
	if dnsList, _, err := s.store.ListDNSProviderAccounts(ctx); err == nil {
		for _, d := range dnsList {
			dnsMap[d.ID] = d
		}
	}
	return acmeMap, dnsMap
}

func isManagedCertExpiringSoon(c protocol.ManagedCertificateDTO) bool {
	if c.Status == protocol.ManagedCertStatusRenewDue {
		return true
	}
	return c.HasCertificate && c.DaysLeft != nil && *c.DaysLeft <= c.RenewBeforeDays
}

func summarizeManagedCertificates(dtos []protocol.ManagedCertificateDTO) protocol.ManagedCertificatesSummaryDTO {
	var sum protocol.ManagedCertificatesSummaryDTO
	sum.Total = len(dtos)
	for _, c := range dtos {
		expiring := isManagedCertExpiringSoon(c)
		switch c.Status {
		case protocol.ManagedCertStatusIssued:
			sum.Issued++
		case protocol.ManagedCertStatusPending, protocol.ManagedCertStatusIssuing:
			sum.Pending++
		case protocol.ManagedCertStatusRenewDue:
			sum.Issued++
		case protocol.ManagedCertStatusFailed:
			sum.Failed++
			sum.IssueFailed++
		}
		if expiring {
			sum.ExpiringSoon++
		}
		sum.PendingCatchup += c.TargetSummary.PendingCatchup
		sum.DeployFailed += c.TargetSummary.Failed
		if expiring ||
			c.Status == protocol.ManagedCertStatusFailed ||
			c.TargetSummary.PendingCatchup > 0 ||
			c.TargetSummary.Failed > 0 {
			sum.AttentionCount++
		}
	}
	return sum
}

func (s *Server) validateUpsertManagedCertificateInput(
	ctx context.Context,
	req protocol.UpsertManagedCertificateRequest,
	existing *ManagedCertificateRecord,
) (ManagedCertificateRecord, []DNSAccountRefBinding, error) {
	domains, err := normalizeCertificateDomains(req.Domains)
	if err != nil {
		return ManagedCertificateRecord{}, nil, err
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		if existing != nil && strings.TrimSpace(existing.Name) != "" {
			name = existing.Name
		} else {
			name = domains[0]
		}
	}
	if len([]rune(name)) > 80 {
		return ManagedCertificateRecord{}, nil, errors.New("证书名称不能超过 80 个字符")
	}

	acmeAccountID := strings.TrimSpace(req.ACMEAccountID)
	if acmeAccountID == "" && existing != nil {
		acmeAccountID = existing.ACMEAccountID
	}
	if acmeAccountID == "" {
		return ManagedCertificateRecord{}, nil, errors.New("请选择签发所用的 ACME 账户")
	}
	if _, err := s.store.GetACMEAccount(ctx, acmeAccountID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return ManagedCertificateRecord{}, nil, errors.New("所选 ACME 账户不存在")
		}
		return ManagedCertificateRecord{}, nil, fmt.Errorf("校验 ACME 账户失败: %w", err)
	}

	rawAlgo := req.KeyAlgorithm
	if strings.TrimSpace(rawAlgo) == "" && existing != nil {
		rawAlgo = existing.KeyAlgorithm
	}
	keyAlgo, ok := normalizeCertKeyAlgorithm(rawAlgo)
	if !ok {
		return ManagedCertificateRecord{}, nil, errors.New("密钥算法必须为 ec256、rsa2048 或 rsa4096")
	}

	rawMode := req.ValidationMode
	if strings.TrimSpace(rawMode) == "" && existing != nil {
		rawMode = existing.ValidationMode
	}
	validationMode, ok := normalizeCertValidationMode(rawMode)
	if !ok {
		return ManagedCertificateRecord{}, nil, errors.New("验证模式必须为 direct 或 cname_delegation")
	}

	delegationTarget := strings.TrimSpace(req.DelegationTargetFQDN)
	if validationMode == protocol.CertValidationModeCNAMEDelegation {
		if delegationTarget != "" {
			normTarget, err := normalizeFQDN(delegationTarget, true)
			if err != nil {
				return ManagedCertificateRecord{}, nil, fmt.Errorf("CNAME 验证委派目标域名无效：%w", err)
			}
			delegationTarget = normTarget
		}
	} else {
		delegationTarget = ""
	}

	defaultDNSAccID := strings.TrimSpace(req.DefaultDNSAccountID)

	_, cleanRules, dnsRefs, err := buildDomainValidationPlans(
		domains,
		validationMode,
		defaultDNSAccID,
		delegationTarget,
		req.ValidationRules,
	)
	if err != nil {
		return ManagedCertificateRecord{}, nil, err
	}

	// Verify all referenced DNS provider accounts exist in the shared DNS pool.
	checkedDNS := make(map[string]struct{}, len(dnsRefs))
	for _, ref := range dnsRefs {
		if _, done := checkedDNS[ref.AccountID]; done {
			continue
		}
		checkedDNS[ref.AccountID] = struct{}{}
		if _, err := s.store.GetDNSProviderAccount(ctx, ref.AccountID); err != nil {
			if errors.Is(err, ErrNotFound) {
				return ManagedCertificateRecord{}, nil, fmt.Errorf("关联的共享 DNS 账号 (%s) 不存在", ref.AccountID)
			}
			return ManagedCertificateRecord{}, nil, fmt.Errorf("校验共享 DNS 账号失败: %w", err)
		}
	}

	autoRenew := true
	if existing != nil {
		autoRenew = existing.AutoRenew
	}
	if req.AutoRenew != nil {
		autoRenew = *req.AutoRenew
	}

	renewBeforeDays := defaultCertRenewBeforeDays
	if existing != nil && existing.RenewBeforeDays > 0 {
		renewBeforeDays = existing.RenewBeforeDays
	}
	if req.RenewBeforeDays != nil {
		renewBeforeDays = *req.RenewBeforeDays
	}
	if renewBeforeDays < 1 || renewBeforeDays > 90 {
		return ManagedCertificateRecord{}, nil, errors.New("提前续期天数必须在 1 至 90 天之间")
	}

	rec := ManagedCertificateRecord{
		Name:                 name,
		ACMEAccountID:        acmeAccountID,
		Domains:              domains,
		RegisteredDomainID:   strings.TrimSpace(req.RegisteredDomainID),
		HostnameEndpointID:   strings.TrimSpace(req.HostnameEndpointID),
		KeyAlgorithm:         keyAlgo,
		ValidationMode:       validationMode,
		DefaultDNSAccountID:  defaultDNSAccID,
		DelegationTargetFQDN: delegationTarget,
		ValidationRules:      cleanRules,
		AutoRenew:            autoRenew,
		RenewBeforeDays:      renewBeforeDays,
		Status:               protocol.ManagedCertStatusPending,
		CertSANs:             []string{},
	}
	if existing != nil {
		rec.ID = existing.ID
		rec.Status = existing.Status
		rec.CertSerial = existing.CertSerial
		rec.CertFingerprint = existing.CertFingerprint
		rec.CertIssuer = existing.CertIssuer
		rec.CertNotBefore = existing.CertNotBefore
		rec.CertNotAfter = existing.CertNotAfter
		rec.CertSANs = existing.CertSANs
		rec.FullchainPEMEnc = existing.FullchainPEMEnc
		rec.PrivkeyPEMEnc = existing.PrivkeyPEMEnc
		rec.LastIssuedAt = existing.LastIssuedAt
		rec.LastError = existing.LastError
		rec.ConsecutiveFailures = existing.ConsecutiveFailures
		rec.NextRetryAt = existing.NextRetryAt
		rec.CreatedAt = existing.CreatedAt
	}
	return rec, dnsRefs, nil
}

// ============================================================================
// GET /api/v1/certificates
// ============================================================================

func (s *Server) handleListManagedCertificates(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	records, err := s.store.ListManagedCertificates(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list managed certificates failed: %v", err))
		return
	}
	acmeMap, dnsMap := s.loadCertLookupMaps(r.Context())
	targetsByCert := make(map[string][]CertificateDeployTargetRecord)
	if allTargets, tErr := s.store.ListAllCertificateDeployTargets(r.Context()); tErr == nil {
		for _, t := range allTargets {
			targetsByCert[t.ManagedCertificateID] = append(targetsByCert[t.ManagedCertificateID], t)
		}
	}
	now := s.now().UTC()
	dtos := make([]protocol.ManagedCertificateDTO, 0, len(records))
	for i := range records {
		dto := s.buildManagedCertificateDTO(&records[i], acmeMap, dnsMap, now)
		dto.TargetSummary = summarizeCertTargets(targetsByCert[records[i].ID], records[i].CertFingerprint)
		dtos = append(dtos, dto)
	}
	writeJSON(w, http.StatusOK, protocol.ManagedCertificatesPayload{
		Certificates: dtos,
		Summary:      summarizeManagedCertificates(dtos),
	})
}

// ============================================================================
// POST /api/v1/certificates
// ============================================================================

func (s *Server) handleCreateManagedCertificate(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	var req protocol.UpsertManagedCertificateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec, dnsRefs, err := s.validateUpsertManagedCertificateInput(r.Context(), req, nil)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	rec.ID = NewID("cert")
	now := s.now().UTC()
	saved, err := s.store.UpsertManagedCertificate(r.Context(), rec, dnsRefs, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save managed certificate failed: %v", err))
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	acmeMap, dnsMap := s.loadCertLookupMaps(r.Context())
	dto := s.buildManagedCertificateDTO(saved, acmeMap, dnsMap, now)
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          "global",
		TargetType:      "certificate",
		TargetLabel:     saved.Name,
		Action:          "certificate_create",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已创建托管证书「%s」（ID=%s，域名=%s，算法=%s，验证=%s）。", saved.Name, saved.ID, strings.Join(saved.Domains, ", "), saved.KeyAlgorithm, saved.ValidationMode),
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusCreated, protocol.ManagedCertificateMutationResponse{
		OK:          true,
		Certificate: &dto,
		AuditLog:    &auditEntry,
		Message:     fmt.Sprintf("已创建托管证书「%s」", saved.Name),
	})
}

// ============================================================================
// GET /api/v1/certificates/{id}
// ============================================================================

func (s *Server) handleGetManagedCertificate(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	certID := strings.TrimSpace(r.PathValue("id"))
	rec, err := s.store.GetManagedCertificate(r.Context(), certID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "managed certificate not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load managed certificate failed: %v", err))
		return
	}
	runs, err := s.store.ListCertificateRuns(r.Context(), rec.ID, 50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list certificate runs failed: %v", err))
		return
	}
	runDTOs := make([]protocol.CertificateRunDTO, 0, len(runs))
	for i := range runs {
		runDTOs = append(runDTOs, runs[i].ToDTO())
	}
	_, _ = s.SweepNow(r.Context())
	now := s.now().UTC()
	dto, targetDTOs := s.buildManagedCertificateDTOWithTargets(r.Context(), rec, now)
	writeJSON(w, http.StatusOK, protocol.ManagedCertificateDetailPayload{
		Certificate: dto,
		Targets:     targetDTOs,
		Runs:        runDTOs,
	})
}

// ============================================================================
// PUT /api/v1/certificates/{id}
// ============================================================================

func (s *Server) handleUpdateManagedCertificate(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	certID := strings.TrimSpace(r.PathValue("id"))

	release, locked := s.tryAcquireCertLock(certID)
	if !locked {
		writeJSON(w, http.StatusConflict, protocol.ManagedCertificateMutationResponse{
			OK:      false,
			Message: "该托管证书正在签发或续期中，请等待任务完成后再修改配置。",
		})
		return
	}
	defer release()

	existing, err := s.store.GetManagedCertificate(r.Context(), certID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "managed certificate not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load managed certificate failed: %v", err))
		return
	}

	var req protocol.UpsertManagedCertificateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec, dnsRefs, err := s.validateUpsertManagedCertificateInput(r.Context(), req, existing)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	now := s.now().UTC()
	saved, err := s.store.UpsertManagedCertificate(r.Context(), rec, dnsRefs, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("update managed certificate failed: %v", err))
		return
	}

	// If an admin edits a failed certificate (e.g. fixing DNS/CNAME/ACME config),
	// clear any pending exponential backoff window so the next sweep retries promptly.
	if saved != nil && saved.Status == protocol.ManagedCertStatusFailed && saved.NextRetryAt != nil {
		cleared := *saved
		cleared.NextRetryAt = nil
		if refreshed, cErr := s.store.UpdateManagedCertificateIssuanceState(r.Context(), cleared, now); cErr == nil && refreshed != nil {
			saved = refreshed
		}
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	dto, _ := s.buildManagedCertificateDTOWithTargets(r.Context(), saved, now)
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          "global",
		TargetType:      "certificate",
		TargetLabel:     saved.Name,
		Action:          "certificate_update",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已更新托管证书「%s」（ID=%s，域名=%s，算法=%s，验证=%s）。", saved.Name, saved.ID, strings.Join(saved.Domains, ", "), saved.KeyAlgorithm, saved.ValidationMode),
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusOK, protocol.ManagedCertificateMutationResponse{
		OK:          true,
		Certificate: &dto,
		AuditLog:    &auditEntry,
		Message:     fmt.Sprintf("已更新托管证书「%s」", saved.Name),
	})
}

// ============================================================================
// DELETE /api/v1/certificates/{id}
// ============================================================================

func (s *Server) handleDeleteManagedCertificate(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	certID := strings.TrimSpace(r.PathValue("id"))
	existing, err := s.store.GetManagedCertificate(r.Context(), certID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "managed certificate not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load managed certificate failed: %v", err))
		return
	}

	var req protocol.DeleteManagedCertificateRequest
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	now := s.now().UTC()

	if !req.ViaConfirmation {
		msg := "执行「删除托管证书」前需要完成二次确认，本次操作已取消。"
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          "global",
			TargetType:      "certificate",
			TargetLabel:     existing.Name,
			Action:          "certificate_delete",
			Result:          protocol.AuditResultBlocked,
			Detail:          msg,
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, protocol.ManagedCertificateMutationResponse{
			OK:       false,
			AuditLog: &auditEntry,
			Message:  msg,
		})
		return
	}

	release, locked := s.tryAcquireCertLock(existing.ID)
	if !locked {
		writeJSON(w, http.StatusConflict, protocol.ManagedCertificateMutationResponse{
			OK:      false,
			Message: "该托管证书正在签发或续期中，请等待任务完成后再删除。",
		})
		return
	}
	defer release()

	// Safe delete invariant: ONLY delete control-plane records; NEVER touch remote host files.
	if err := s.store.DeleteManagedCertificate(r.Context(), existing.ID); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "managed certificate not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("delete managed certificate failed: %v", err))
		return
	}

	acmeMap, dnsMap := s.loadCertLookupMaps(r.Context())
	dto := s.buildManagedCertificateDTO(existing, acmeMap, dnsMap, now)
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          "global",
		TargetType:      "certificate",
		TargetLabel:     existing.Name,
		Action:          "certificate_delete",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已删除托管证书「%s」（ID=%s，域名=%s）；仅移除控制面记录，未删除任何目标主机或面板上的现有证书文件。", existing.Name, existing.ID, strings.Join(existing.Domains, ", ")),
		ViaConfirmation: true,
	})

	writeJSON(w, http.StatusOK, protocol.ManagedCertificateMutationResponse{
		OK:          true,
		Certificate: &dto,
		AuditLog:    &auditEntry,
		Message:     fmt.Sprintf("已删除托管证书「%s」（仅删除控制面记录）", existing.Name),
	})
}

// ============================================================================
// GET /api/v1/certificates/{id}/runs
// ============================================================================

func (s *Server) handleListCertificateRuns(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	certID := strings.TrimSpace(r.PathValue("id"))
	if _, err := s.store.GetManagedCertificate(r.Context(), certID); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "managed certificate not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load managed certificate failed: %v", err))
		return
	}
	runs, err := s.store.ListCertificateRuns(r.Context(), certID, 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list certificate runs failed: %v", err))
		return
	}
	out := make([]protocol.CertificateRunDTO, 0, len(runs))
	for i := range runs {
		out = append(out, runs[i].ToDTO())
	}
	writeJSON(w, http.StatusOK, protocol.CertificateRunsPayload{
		CertificateID: certID,
		Runs:          out,
	})
}

// ============================================================================
// POST /api/v1/certificates/verify-cname
// ============================================================================

func (s *Server) verifySingleCNAMEDelegation(ctx context.Context, domain, expectedTarget string) protocol.VerifyCNAMEDelegationResultItem {
	challengeFQDN := acmeChallengeFQDN(domain)
	expected := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(expectedTarget)), ".")
	guidance := fmt.Sprintf("%s CNAME %s", challengeFQDN, expected)

	lookup := s.cnameLookup
	if lookup == nil {
		lookup = defaultCNAMELookup
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	observedRaw, err := lookup(lookupCtx, challengeFQDN)
	observed := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(observedRaw)), ".")
	if err != nil {
		return protocol.VerifyCNAMEDelegationResultItem{
			Domain:         domain,
			ChallengeFQDN:  challengeFQDN,
			ExpectedTarget: expected,
			Matched:        false,
			Guidance:       guidance,
			Message:        fmt.Sprintf("未检测到有效的 CNAME 委派记录（查询失败：%v）。请在外部 DNS 添加：%s", err, guidance),
		}
	}
	if observed == "" || strings.EqualFold(observed, challengeFQDN) {
		return protocol.VerifyCNAMEDelegationResultItem{
			Domain:         domain,
			ChallengeFQDN:  challengeFQDN,
			ExpectedTarget: expected,
			Matched:        false,
			Guidance:       guidance,
			Message:        fmt.Sprintf("尚未配置 CNAME 委派。请在外部 DNS 添加：%s", guidance),
		}
	}
	if strings.EqualFold(observed, expected) {
		return protocol.VerifyCNAMEDelegationResultItem{
			Domain:         domain,
			ChallengeFQDN:  challengeFQDN,
			ExpectedTarget: expected,
			ObservedCNAME:  observed,
			Matched:        true,
			Guidance:       guidance,
			Message:        fmt.Sprintf("CNAME 验证委派已生效（%s → %s）。", challengeFQDN, observed),
		}
	}
	return protocol.VerifyCNAMEDelegationResultItem{
		Domain:         domain,
		ChallengeFQDN:  challengeFQDN,
		ExpectedTarget: expected,
		ObservedCNAME:  observed,
		Matched:        false,
		Guidance:       guidance,
		Message:        fmt.Sprintf("当前 CNAME 指向 %s，与预期委派目标 %s 不匹配。请修改为：%s", observed, expected, guidance),
	}
}

func (s *Server) handleVerifyCNAMEDelegation(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	extendCertWriteDeadline(w, 2*time.Minute)
	var req protocol.VerifyCNAMEDelegationRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	items := make([]protocol.VerifyCNAMEDelegationItemInput, 0, len(req.Items)+len(req.Domains)+1)
	if len(req.Items) > 0 {
		items = append(items, req.Items...)
	} else {
		rawDomains := req.Domains
		if len(rawDomains) == 0 && strings.TrimSpace(req.Domain) != "" {
			rawDomains = []string{req.Domain}
		}
		for _, d := range rawDomains {
			items = append(items, protocol.VerifyCNAMEDelegationItemInput{
				Domain:               d,
				DelegationTargetFQDN: req.DelegationTargetFQDN,
			})
		}
	}
	if len(items) == 0 {
		writeError(w, http.StatusBadRequest, "请提供待检测的域名与 CNAME 委派目标")
		return
	}
	if len(items) > 100 {
		writeError(w, http.StatusBadRequest, "单次最多检测 100 条 CNAME 委派记录")
		return
	}

	results := make([]protocol.VerifyCNAMEDelegationResultItem, 0, len(items))
	allMatched := true
	matchedCount := 0
	for _, it := range items {
		normDom, err := normalizeCertificateDomain(it.Domain)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		normTarget, err := normalizeFQDN(it.DelegationTargetFQDN, true)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("委派目标域名无效：%v", err))
			return
		}
		res := s.verifySingleCNAMEDelegation(r.Context(), normDom, normTarget)
		if res.Matched {
			matchedCount++
		} else {
			allMatched = false
		}
		results = append(results, res)
	}

	msg := fmt.Sprintf("全部 %d 条 CNAME 验证委派已生效。", len(results))
	if !allMatched {
		msg = fmt.Sprintf("已检测 %d 条记录，其中 %d 条生效、%d 条未匹配，请按指引完成 DNS 配置。", len(results), matchedCount, len(results)-matchedCount)
	}
	writeJSON(w, http.StatusOK, protocol.VerifyCNAMEDelegationResponse{
		OK:      allMatched,
		Results: results,
		Message: msg,
	})
}

func certFilenameSlug(rec *ManagedCertificateRecord) string {
	base := rec.Name
	if len(rec.Domains) > 0 && strings.TrimSpace(rec.Domains[0]) != "" {
		base = rec.Domains[0]
	}
	base = strings.ReplaceAll(base, "*.", "wildcard-")
	s := slugify(base)
	if s == "" {
		return "certificate"
	}
	return s
}

// ============================================================================
// GET / POST /api/v1/certificates/{id}/download
// ============================================================================

func (s *Server) handleDownloadManagedCertificate(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	certID := strings.TrimSpace(r.PathValue("id"))
	rec, err := s.store.GetManagedCertificate(r.Context(), certID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "managed certificate not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load managed certificate failed: %v", err))
		return
	}

	part := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("part")))
	actor := strings.TrimSpace(r.URL.Query().Get("actor"))
	viaConfirmation := false
	if r.Method == http.MethodPost && r.Body != nil {
		var req protocol.DownloadCertificateRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
		if p := strings.ToLower(strings.TrimSpace(req.Part)); p != "" {
			part = p
		}
		if a := strings.TrimSpace(req.Actor); a != "" {
			actor = a
		}
		viaConfirmation = req.ViaConfirmation
	}
	if part == "" {
		part = "fullchain"
	}
	if part == "zip" {
		part = "bundle"
	}
	if actor == "" {
		actor = "admin"
	}

	switch part {
	case "fullchain", "privkey", "bundle":
	default:
		writeError(w, http.StatusBadRequest, "part 必须为 fullchain、privkey 或 bundle")
		return
	}

	isSecretExport := part == "privkey" || part == "bundle"
	if isSecretExport && r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "导出私钥或打包 ZIP 必须使用 POST 请求并完成二次确认")
		return
	}

	if strings.TrimSpace(rec.FullchainPEMEnc) == "" || strings.TrimSpace(rec.PrivkeyPEMEnc) == "" {
		writeError(w, http.StatusConflict, "该托管证书尚未签发，暂无可导出的 PEM 文件")
		return
	}

	now := s.now().UTC()
	if isSecretExport && !viaConfirmation {
		blockedAction := "certificate_export_privkey"
		if part == "bundle" {
			blockedAction = "certificate_export_bundle"
		}
		msg := "导出证书私钥或打包文件前需要完成二次确认，本次操作已取消。"
		_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          "global",
			TargetType:      "certificate",
			TargetLabel:     rec.Name,
			Action:          blockedAction,
			Result:          protocol.AuditResultBlocked,
			Detail:          fmt.Sprintf("管理员尝试导出托管证书「%s」（ID=%s，part=%s）但未完成二次确认，操作已拦截。", rec.Name, rec.ID, part),
			ViaConfirmation: false,
		})
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	secretKey, err := s.btSecretKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "OHP_SECRET_KEY 未配置，无法解密证书文件")
		return
	}

	var (
		fullchainPEM string
		privkeyPEM   string
	)
	if part == "fullchain" || part == "bundle" {
		fullchainPEM, err = btpanel.DecryptAPIKey(secretKey, rec.FullchainPEMEnc)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "解密 fullchain.pem 失败")
			return
		}
	}
	if part == "privkey" || part == "bundle" {
		privkeyPEM, err = btpanel.DecryptAPIKey(secretKey, rec.PrivkeyPEMEnc)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "解密 privkey.pem 失败")
			return
		}
	}

	fpShort := rec.CertFingerprint
	if len(fpShort) > 16 {
		fpShort = fpShort[:16]
	}

	var (
		auditAction string
		auditDetail string
		contentType string
		filename    string
		payload     []byte
	)
	slug := certFilenameSlug(rec)

	switch part {
	case "fullchain":
		auditAction = "certificate_export_fullchain"
		auditDetail = fmt.Sprintf("管理员导出了托管证书「%s」（ID=%s，指纹=%s）的公钥链 fullchain.pem。", rec.Name, rec.ID, fpShort)
		contentType = "application/x-pem-file; charset=utf-8"
		filename = slug + "-fullchain.pem"
		payload = []byte(fullchainPEM)
	case "privkey":
		auditAction = "certificate_export_privkey"
		auditDetail = fmt.Sprintf("管理员导出了托管证书「%s」（ID=%s，指纹=%s）的私钥 privkey.pem（已脱敏留痕）。", rec.Name, rec.ID, fpShort)
		contentType = "application/x-pem-file; charset=utf-8"
		filename = slug + "-privkey.pem"
		payload = []byte(privkeyPEM)
	case "bundle":
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, entry := range []struct {
			name string
			body string
		}{
			{name: "fullchain.pem", body: fullchainPEM},
			{name: "privkey.pem", body: privkeyPEM},
		} {
			fw, err := zw.Create(entry.name)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "打包证书 ZIP 失败")
				return
			}
			if _, err := fw.Write([]byte(entry.body)); err != nil {
				writeError(w, http.StatusInternalServerError, "写入证书 ZIP 失败")
				return
			}
		}
		if err := zw.Close(); err != nil {
			writeError(w, http.StatusInternalServerError, "完成证书 ZIP 打包失败")
			return
		}
		auditAction = "certificate_export_bundle"
		auditDetail = fmt.Sprintf("管理员导出了托管证书「%s」（ID=%s，指纹=%s）的证书与私钥打包文件（fullchain.pem + privkey.pem）。", rec.Name, rec.ID, fpShort)
		contentType = "application/zip"
		filename = slug + "-bundle.zip"
		payload = buf.Bytes()
	}

	if _, auditErr := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          "global",
		TargetType:      "certificate",
		TargetLabel:     rec.Name,
		Action:          auditAction,
		Result:          protocol.AuditResultSuccess,
		Detail:          auditDetail,
		ViaConfirmation: isSecretExport,
	}); auditErr != nil && isSecretExport {
		writeError(w, http.StatusInternalServerError, "记录私钥导出审计失败，已中止导出")
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

