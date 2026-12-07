package ohpd

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/acme"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/dnsprovider"
	"one-host-pilot/backend/internal/protocol"
)

const (
	certPersistTimeout     = 15 * time.Second
	certLongHandlerTimeout = 10 * time.Minute
)

func certPersistContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), certPersistTimeout)
}

func extendCertWriteDeadline(w http.ResponseWriter, d time.Duration) {
	if w == nil || d <= 0 {
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d))
}

func isBlockedACMEIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	return ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast()
}

type httpsOnlyRoundTripper struct {
	base http.RoundTripper
}

func (rt httpsOnlyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil || !strings.EqualFold(req.URL.Scheme, "https") {
		return nil, errors.New("ACME 请求必须严格使用 https:// 协议，已拦截非 HTTPS 降级请求")
	}
	return rt.base.RoundTrip(req)
}

func safeACMEDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	if ip := net.ParseIP(host); ip != nil {
		if isBlockedACMEIP(ip) {
			return nil, fmt.Errorf("ACME 目标地址 %s 命中受限链路本地/元数据网段，已拦截", ip.String())
		}
		return dialer.DialContext(ctx, network, addr)
	}
	resolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(resolved) == 0 {
		return nil, fmt.Errorf("无法解析 ACME 目标主机名 %q", host)
	}
	for _, r := range resolved {
		if isBlockedACMEIP(r.IP) {
			return nil, fmt.Errorf("ACME 目标主机 %q 解析到受限链路本地/元数据地址 %s，已拦截", host, r.IP.String())
		}
	}
	var lastErr error
	for _, r := range resolved {
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(r.IP.String(), port))
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
	}
	return nil, lastErr
}

func newDefaultACMEHTTPClient() *http.Client {
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           safeACMEDialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	return &http.Client{
		Timeout:   45 * time.Second,
		Transport: httpsOnlyRoundTripper{base: transport},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("ACME 请求重定向次数过多，已中止")
			}
			if req == nil || req.URL == nil || !strings.EqualFold(req.URL.Scheme, "https") {
				return errors.New("ACME 请求禁止重定向至非 https:// 地址")
			}
			return nil
		},
	}
}

var defaultACMEHTTPClient = newDefaultACMEHTTPClient()

func (s *Server) effectiveACMEHTTPClient() *http.Client {
	if s.acmeHTTPClient != nil {
		return s.acmeHTTPClient
	}
	return defaultACMEHTTPClient
}

func decodeEABHMACKey(raw string) ([]byte, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "=")
	if trimmed == "" {
		return nil, errors.New("EAB HMAC 密钥不能为空")
	}
	if b, err := base64.RawURLEncoding.DecodeString(trimmed); err == nil && len(b) > 0 {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(trimmed); err == nil && len(b) > 0 {
		return b, nil
	}
	return nil, errors.New("EAB HMAC 密钥不是合法的 Base64URL / Base64 编码")
}

func scrubCertSecretText(text string, secrets ...string) string {
	out := text
	for _, secret := range secrets {
		if secret != "" {
			out = strings.ReplaceAll(out, secret, "[REDACTED]")
		}
	}
	if idx := strings.Index(out, "-----BEGIN "); idx >= 0 && strings.Contains(out[idx:], "PRIVATE KEY") {
		out = out[:idx] + "[REDACTED_PEM]"
	}
	return out
}

func generateCertKeyPair(algo string) (crypto.Signer, string, error) {
	var signer crypto.Signer
	var err error
	switch algo {
	case protocol.CertKeyAlgoEC256, "":
		signer, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	case protocol.CertKeyAlgoRSA2048:
		signer, err = rsa.GenerateKey(rand.Reader, 2048)
	case protocol.CertKeyAlgoRSA4096:
		signer, err = rsa.GenerateKey(rand.Reader, 4096)
	default:
		return nil, "", fmt.Errorf("不支持的密钥算法 %q", algo)
	}
	if err != nil {
		return nil, "", fmt.Errorf("生成证书私钥失败: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(signer)
	if err != nil {
		return nil, "", fmt.Errorf("编码证书私钥失败: %w", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: der,
	})
	return signer, string(pemBytes), nil
}

func createCertificateCSR(signer crypto.Signer, domains []string) ([]byte, error) {
	if len(domains) == 0 {
		return nil, errors.New("CSR 缺少域名列表")
	}
	tmpl := &x509.CertificateRequest{
		DNSNames: append([]string{}, domains...),
	}
	if len(domains[0]) <= 64 {
		tmpl.Subject = pkix.Name{CommonName: domains[0]}
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, tmpl, signer)
	if err != nil {
		return nil, fmt.Errorf("生成 CSR 失败: %w", err)
	}
	return csrDER, nil
}

type validatedCertificateBundle struct {
	FullchainPEM string
	Serial       string
	Fingerprint  string
	Issuer       string
	NotBefore    time.Time
	NotAfter     time.Time
	SANs         []string
}

func publicKeysEqual(a, b crypto.PublicKey) bool {
	type equaler interface {
		Equal(crypto.PublicKey) bool
	}
	if ea, ok := a.(equaler); ok {
		return ea.Equal(b)
	}
	return false
}

func certCoversRequestedDomain(leaf *x509.Certificate, requested string) bool {
	want := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(requested), "."))
	for _, san := range leaf.DNSNames {
		if strings.EqualFold(strings.TrimSuffix(strings.TrimSpace(san), "."), want) {
			return true
		}
	}
	if !strings.HasPrefix(want, "*.") {
		if err := leaf.VerifyHostname(want); err == nil {
			return true
		}
	}
	return false
}

// validateIssuedCertificateBundle performs strict local x509 verification on the
// CA-returned DER chain before encrypting and persisting it.
func validateIssuedCertificateBundle(derChain [][]byte, privKey crypto.Signer, requestedDomains []string) (validatedCertificateBundle, error) {
	if len(derChain) == 0 {
		return validatedCertificateBundle{}, errors.New("CA 返回的证书链为空")
	}
	var pemBuf bytes.Buffer
	var leaf *x509.Certificate
	for i, der := range derChain {
		if len(der) == 0 {
			return validatedCertificateBundle{}, fmt.Errorf("证书链第 %d 节数据为空", i+1)
		}
		parsed, err := x509.ParseCertificate(der)
		if err != nil {
			return validatedCertificateBundle{}, fmt.Errorf("解析证书链第 %d 节失败: %w", i+1, err)
		}
		if i == 0 {
			leaf = parsed
		}
		if err := pem.Encode(&pemBuf, &pem.Block{Type: "CERTIFICATE", Bytes: der}); err != nil {
			return validatedCertificateBundle{}, fmt.Errorf("编码 PEM 证书链失败: %w", err)
		}
	}
	if leaf == nil {
		return validatedCertificateBundle{}, errors.New("证书链缺少终端叶证书")
	}
	if !publicKeysEqual(leaf.PublicKey, privKey.Public()) {
		return validatedCertificateBundle{}, errors.New("本地 x509 校验失败：签发证书公钥与本地生成的私钥不匹配")
	}
	for _, dom := range requestedDomains {
		if !certCoversRequestedDomain(leaf, dom) {
			return validatedCertificateBundle{}, fmt.Errorf("本地 x509 校验失败：签发证书 SAN (%v) 未覆盖请求域名 %q", leaf.DNSNames, dom)
		}
	}

	sum := sha256.Sum256(leaf.Raw)
	issuer := strings.TrimSpace(leaf.Issuer.CommonName)
	if issuer == "" {
		issuer = strings.TrimSpace(leaf.Issuer.String())
	}
	sans := make([]string, 0, len(leaf.DNSNames))
	for _, s := range leaf.DNSNames {
		if clean := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), ".")); clean != "" {
			sans = append(sans, clean)
		}
	}
	return validatedCertificateBundle{
		FullchainPEM: pemBuf.String(),
		Serial:       strings.ToUpper(leaf.SerialNumber.Text(16)),
		Fingerprint:  hex.EncodeToString(sum[:]),
		Issuer:       issuer,
		NotBefore:    leaf.NotBefore.UTC(),
		NotAfter:     leaf.NotAfter.UTC(),
		SANs:         sans,
	}, nil
}

type cachedDNSAccountClient struct {
	account  *DNSProviderAccountRecord
	creds    dnsProviderCreds
	provider dnsprovider.Provider
	zones    []dnsprovider.ZoneInfo
}

func (s *Server) getCachedDNSProvider(
	ctx context.Context,
	accountID string,
	cache map[string]*cachedDNSAccountClient,
) (*cachedDNSAccountClient, error) {
	if existing, ok := cache[accountID]; ok {
		return existing, nil
	}
	acct, err := s.store.GetDNSProviderAccount(ctx, accountID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("共享 DNS 账号 (%s) 不存在", accountID)
		}
		return nil, fmt.Errorf("加载共享 DNS 账号失败: %w", err)
	}
	if !acct.Enabled {
		return nil, fmt.Errorf("共享 DNS 账号「%s」当前已禁用，无法写入 DNS-01 TXT 记录", acct.Name)
	}
	creds, err := s.decryptDNSAccountCreds(acct)
	if err != nil {
		return nil, fmt.Errorf("解密共享 DNS 账号「%s」凭据失败: %w", acct.Name, err)
	}
	factory := s.dnsProviderFactory
	if factory == nil {
		factory = defaultDNSProviderFactory
	}
	prov, err := factory(dnsprovider.ProviderKind(acct.Provider), creds)
	if err != nil {
		return nil, fmt.Errorf("初始化 DNS 服务商「%s」客户端失败: %s", acct.Name, scrubCredsFromError(err, creds))
	}
	var zones []dnsprovider.ZoneInfo
	if locator, ok := prov.(dnsprovider.ZoneLocator); ok {
		zones, err = locator.ListZonesBasic(ctx)
	} else {
		zonesRes, listErr := prov.ListZones(ctx)
		err = listErr
		zones = zonesRes.Zones
	}
	if err != nil {
		return nil, fmt.Errorf("查询 DNS 账号「%s」权威域名列表失败: %s", acct.Name, scrubCredsFromError(err, creds))
	}
	entry := &cachedDNSAccountClient{
		account:  acct,
		creds:    creds,
		provider: prov,
		zones:    zones,
	}
	cache[accountID] = entry
	return entry, nil
}

func findBestMatchingZone(fqdn string, zones []dnsprovider.ZoneInfo) (dnsprovider.ZoneInfo, bool) {
	target := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(fqdn)), ".")
	var best dnsprovider.ZoneInfo
	bestLen := -1
	for _, z := range zones {
		dom := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(z.Domain)), ".")
		if dom == "" {
			continue
		}
		if target == dom || strings.HasSuffix(target, "."+dom) {
			if len(dom) > bestLen {
				best = z
				best.Domain = dom
				bestLen = len(dom)
			}
		}
	}
	return best, bestLen >= 0
}

func (s *Server) waitForTXTPropagation(ctx context.Context, fqdn, expectedValue string) error {
	lookup := s.txtLookup
	if lookup == nil {
		lookup = defaultTXTLookup
	}
	maxAttempts := s.certDNSMaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 1
	}
	interval := s.certDNSPollInterval

	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		records, err := lookup(ctx, fqdn)
		if err == nil {
			for _, raw := range records {
				val := strings.Trim(strings.TrimSpace(raw), `"`)
				if val == expectedValue {
					return nil
				}
			}
		} else {
			lastErr = err
		}
		if attempt == maxAttempts {
			break
		}
		if interval > 0 {
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if lastErr != nil {
		return fmt.Errorf("DNS-01 TXT 传播校验超时（%s，共检测 %d 次，最后错误：%v）", fqdn, maxAttempts, lastErr)
	}
	return fmt.Errorf("DNS-01 TXT 传播校验超时（%s，共检测 %d 次未观测到预期验证值）", fqdn, maxAttempts)
}

func computeCertRetryBackoff(consecutiveFailures int) time.Duration {
	if consecutiveFailures <= 1 {
		return 15 * time.Minute
	}
	shift := consecutiveFailures - 1
	if shift > 7 {
		shift = 7
	}
	d := 15 * time.Minute * time.Duration(1<<shift)
	if d > 24*time.Hour {
		return 24 * time.Hour
	}
	return d
}

type preparedDNS01Authz struct {
	authz     *acme.Authorization
	lookupKey string
	challenge *acme.Challenge
	plan      resolvedDomainValidationPlan
	txtValue  string
}

type createdDNS01Record struct {
	dnsClient *cachedDNSAccountClient
	zone      dnsprovider.ZoneInfo
	writeFQDN string
	recordID  string
}

// fulfillOrderDNS01Authorizations presents all pending DNS-01 TXT records for an
// order BEFORE starting TXT propagation polling and CA verification, then cleans
// up every created TXT record in a single detached-context defer. Batching avoids
// recursive DNS cache poisoning when multiple authorizations share the same TXT
// FQDN (e.g. `*.example.com` + `example.com` or a shared CNAME delegation target).
func (s *Server) fulfillOrderDNS01Authorizations(
	ctx context.Context,
	client *acme.Client,
	authzURLs []string,
	planByDomain map[string]resolvedDomainValidationPlan,
	dnsCache map[string]*cachedDNSAccountClient,
	logBuf *strings.Builder,
) error {
	var createdRecords []createdDNS01Record
	defer func() {
		// Always attempt cleanup of EVERY created temporary TXT record on success,
		// failure, or cancellation using a detached bounded context.
		for i := len(createdRecords) - 1; i >= 0; i-- {
			rec := createdRecords[i]
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			delErr := rec.dnsClient.provider.DeleteRecord(cleanupCtx, rec.zone.ZoneID, rec.zone.Domain, rec.recordID)
			cancel()
			if delErr != nil {
				fmt.Fprintf(logBuf, "[dns-01] cleanup TXT %s warning: %s\n",
					rec.writeFQDN, scrubCredsFromError(delErr, rec.dnsClient.creds))
			} else {
				fmt.Fprintf(logBuf, "[dns-01] cleaned up TXT %s\n", rec.writeFQDN)
			}
		}
	}()

	pending := make([]preparedDNS01Authz, 0, len(authzURLs))
	for _, authzURL := range authzURLs {
		authz, err := client.GetAuthorization(ctx, authzURL)
		if err != nil {
			return fmt.Errorf("获取 ACME 授权状态失败: %w", err)
		}
		identDomain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(authz.Identifier.Value), "."))
		lookupKey := identDomain
		if authz.Wildcard {
			lookupKey = "*." + identDomain
		}
		if authz.Status == acme.StatusValid {
			fmt.Fprintf(logBuf, "[acme] authorization already valid for %s\n", lookupKey)
			continue
		}

		var dnsChal *acme.Challenge
		for _, ch := range authz.Challenges {
			if ch != nil && ch.Type == "dns-01" {
				dnsChal = ch
				break
			}
		}
		if dnsChal == nil {
			return fmt.Errorf("ACME CA 未为域名 %q 提供 dns-01 挑战", lookupKey)
		}

		plan, ok := planByDomain[lookupKey]
		if !ok {
			plan, ok = planByDomain[identDomain]
		}
		if !ok {
			return fmt.Errorf("未找到域名 %q 对应的 DNS-01 验证配置", lookupKey)
		}

		txtValue, err := client.DNS01ChallengeRecord(dnsChal.Token)
		if err != nil {
			return fmt.Errorf("计算域名 %q 的 DNS-01 摘要失败: %w", lookupKey, err)
		}

		dnsClient, err := s.getCachedDNSProvider(ctx, plan.DNSAccountID, dnsCache)
		if err != nil {
			return err
		}
		zone, found := findBestMatchingZone(plan.WriteFQDN, dnsClient.zones)
		if !found {
			return fmt.Errorf("在共享 DNS 账号「%s」中未找到匹配 %s 的权威域名 Zone", dnsClient.account.Name, plan.WriteFQDN)
		}

		rr := dnsprovider.ComputeRR(plan.WriteFQDN, zone.Domain)
		ttl := 0
		if dnsClient.account.Provider == string(dnsprovider.ProviderCloudflare) {
			ttl = 60
		}
		created, err := dnsClient.provider.CreateRecord(ctx, dnsprovider.UpsertRecordInput{
			ZoneID:  zone.ZoneID,
			Domain:  zone.Domain,
			RR:      rr,
			Type:    "TXT",
			Content: txtValue,
			TTL:     ttl,
		})
		if err != nil {
			return fmt.Errorf("通过 DNS 账号「%s」写入 TXT 记录 (%s) 失败: %s",
				dnsClient.account.Name, plan.WriteFQDN, scrubCredsFromError(err, dnsClient.creds))
		}
		createdRecords = append(createdRecords, createdDNS01Record{
			dnsClient: dnsClient,
			zone:      zone,
			writeFQDN: plan.WriteFQDN,
			recordID:  created.ProviderRecordID,
		})
		fmt.Fprintf(logBuf, "[dns-01] created TXT %s (zone=%s, rr=%s, provider=%s)\n",
			plan.WriteFQDN, zone.Domain, rr, dnsClient.account.Provider)

		pending = append(pending, preparedDNS01Authz{
			authz:     authz,
			lookupKey: lookupKey,
			challenge: dnsChal,
			plan:      plan,
			txtValue:  txtValue,
		})
	}

	if len(pending) == 0 {
		return nil
	}

	// Give authoritative DNS servers a short initial grace window in production
	// before the first recursive LookupTXT to avoid immediate NXDOMAIN negative caching.
	if s.certDNSPollInterval >= 500*time.Millisecond {
		grace := s.certDNSPollInterval
		if grace > 2*time.Second {
			grace = 2 * time.Second
		}
		timer := time.NewTimer(grace)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}

	for _, item := range pending {
		if err := s.waitForTXTPropagation(ctx, item.plan.WriteFQDN, item.txtValue); err != nil {
			return err
		}
		fmt.Fprintf(logBuf, "[dns-01] TXT propagation verified for %s\n", item.plan.WriteFQDN)

		if _, err := client.Accept(ctx, item.challenge); err != nil {
			return fmt.Errorf("提交 ACME dns-01 挑战校验失败 (%s): %w", item.lookupKey, err)
		}
		if _, err := client.WaitAuthorization(ctx, item.authz.URI); err != nil {
			return fmt.Errorf("ACME CA dns-01 授权校验失败 (%s): %w", item.lookupKey, err)
		}
		fmt.Fprintf(logBuf, "[acme] authorization valid for %s\n", item.lookupKey)
	}
	return nil
}

// issueManagedCertificate executes the complete multi-CA ACME DNS-01 issuance
// workflow for one managed certificate while holding its per-certificate mutex.
// Security invariant: NEVER modifies probe Nginx or HostnameEndpoint TLS observations.
func (s *Server) issueManagedCertificate(
	ctx context.Context,
	cert *ManagedCertificateRecord,
	action string,
	triggerSource string,
	actor string,
	viaConfirmation bool,
	auditAction string,
) (*ManagedCertificateRecord, *CertificateRunRecord, *protocol.AuditLogEntry, int, error) {
	now := s.now().UTC()
	run := CertificateRunRecord{
		ID:            NewID("crun"),
		CertificateID: cert.ID,
		Action:        action,
		TriggerSource: triggerSource,
		Actor:         actor,
		Status:        protocol.CertRunStatusRunning,
		Summary:       fmt.Sprintf("开始执行 %s（%s）", action, strings.Join(cert.Domains, ", ")),
		StartedAt:     now,
	}
	if _, err := s.store.CreateCertificateRun(ctx, run); err != nil {
		return nil, nil, nil, http.StatusInternalServerError, fmt.Errorf("创建证书执行记录失败: %w", err)
	}

	// Mark certificate status issuing while preserving any previously issued PEM/metadata.
	issuingState := *cert
	issuingState.Status = protocol.ManagedCertStatusIssuing
	_, _ = s.store.UpdateManagedCertificateIssuanceState(ctx, issuingState, now)

	var logBuf strings.Builder
	var secretsToScrub []string

	failIssuance := func(httpStatus int, rawErr error) (*ManagedCertificateRecord, *CertificateRunRecord, *protocol.AuditLogEntry, int, error) {
		endTime := s.now().UTC()
		errMsg := scrubCertSecretText(rawErr.Error(), secretsToScrub...)
		fmt.Fprintf(&logBuf, "[error] %s\n", errMsg)
		outStr := truncateOutput([]byte(logBuf.String()))

		persistCtx, cancelPersist := certPersistContext()
		defer cancelPersist()

		run.Status = protocol.CertRunStatusFailed
		run.Summary = fmt.Sprintf("证书 %s 失败", action)
		run.Output = outStr
		run.ErrorMessage = errMsg
		run.FinishedAt = &endTime
		if _, uErr := s.store.UpdateCertificateRun(persistCtx, run); uErr != nil && s.logger != nil {
			s.logger.Printf("ohpd warn: persist failed certificate run %s: %v", run.ID, uErr)
		}

		// Preserve existing issued certificate PEM/metadata on failed renewal; only update failure tracking.
		failedState := *cert
		failedState.Status = protocol.ManagedCertStatusFailed
		failedState.LastError = errMsg
		failedState.ConsecutiveFailures = cert.ConsecutiveFailures + 1
		nextRetry := endTime.Add(computeCertRetryBackoff(failedState.ConsecutiveFailures))
		failedState.NextRetryAt = &nextRetry
		updatedCert, uErr := s.store.UpdateManagedCertificateIssuanceState(persistCtx, failedState, endTime)
		if uErr != nil && s.logger != nil {
			s.logger.Printf("ohpd warn: persist failed certificate state %s: %v", cert.ID, uErr)
		}
		if updatedCert == nil {
			updatedCert = &failedState
		}

		auditEntry, aErr := s.store.AppendAuditLog(persistCtx, AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       endTime,
			Actor:           actor,
			HostID:          "global",
			TargetType:      "certificate",
			TargetLabel:     cert.Name,
			Action:          auditAction,
			Result:          protocol.AuditResultFailed,
			Detail:          fmt.Sprintf("托管证书「%s」（%s）签发失败：%s", cert.Name, strings.Join(cert.Domains, ", "), errMsg),
			ViaConfirmation: viaConfirmation,
		})
		if aErr != nil && s.logger != nil {
			s.logger.Printf("ohpd warn: append failed certificate audit log %s: %v", cert.ID, aErr)
		}
		return updatedCert, &run, &auditEntry, httpStatus, errors.New(errMsg)
	}

	// 1. Resolve per-domain validation plans & verify CNAME delegation BEFORE touching ACME or DNS!
	plans, _, _, err := buildDomainValidationPlans(
		cert.Domains,
		cert.ValidationMode,
		cert.DefaultDNSAccountID,
		cert.DelegationTargetFQDN,
		cert.ValidationRules,
	)
	if err != nil {
		return failIssuance(http.StatusBadRequest, err)
	}
	planByDomain := make(map[string]resolvedDomainValidationPlan, len(plans))
	for _, p := range plans {
		planByDomain[p.Domain] = p
		if p.Mode == protocol.CertValidationModeCNAMEDelegation {
			check := s.verifySingleCNAMEDelegation(ctx, p.Domain, p.DelegationTargetFQDN)
			if !check.Matched {
				return failIssuance(http.StatusBadRequest, errors.New(check.Message))
			}
			fmt.Fprintf(&logBuf, "[cname] verified %s -> %s\n", check.ChallengeFQDN, check.ObservedCNAME)
		}
	}

	// 2. Load & validate ACME account + encryption key.
	secretKey, err := s.btSecretKey()
	if err != nil {
		return failIssuance(http.StatusInternalServerError, errors.New("OHP_SECRET_KEY 未配置，无法加解密证书私钥"))
	}
	acmeAcct, err := s.store.GetACMEAccount(ctx, cert.ACMEAccountID)
	if err != nil {
		return failIssuance(http.StatusBadRequest, fmt.Errorf("加载 ACME 账户失败: %w", err))
	}
	dirURL, err := validateACMEHTTPSURL(acmeAcct.DirectoryURL)
	if err != nil {
		return failIssuance(http.StatusBadRequest, err)
	}
	accountSigner, eabHMACStr, err := s.decryptACMEAccountSecrets(acmeAcct)
	if err != nil {
		return failIssuance(http.StatusInternalServerError, fmt.Errorf("解密 ACME 账户密钥失败: %w", err))
	}
	if eabHMACStr != "" {
		secretsToScrub = append(secretsToScrub, eabHMACStr)
	}

	client := &acme.Client{
		Key:          accountSigner,
		DirectoryURL: dirURL,
		HTTPClient:   s.effectiveACMEHTTPClient(),
		UserAgent:    "One-Host-Pilot/" + Version,
	}
	if s.acmeHTTPClient != nil {
		client.RetryBackoff = func(n int, _ *http.Request, _ *http.Response) time.Duration {
			if n > 5 {
				return 0
			}
			return time.Microsecond
		}
	}
	if uri := strings.TrimSpace(acmeAcct.AccountURI); uri != "" {
		client.KID = acme.KeyID(uri)
	}

	// 3. Discover directory & register ACME account on first use (with RFC 8555 EAB if configured).
	if _, err := client.Discover(ctx); err != nil {
		return failIssuance(http.StatusBadGateway, fmt.Errorf("连接 ACME Directory (%s) 失败: %w", dirURL, err))
	}
	fmt.Fprintf(&logBuf, "[acme] directory discovered (%s)\n", dirURL)

	if strings.TrimSpace(acmeAcct.AccountURI) == "" {
		reg := &acme.Account{
			Contact: []string{"mailto:" + acmeAcct.Email},
		}
		if strings.TrimSpace(acmeAcct.EABKID) != "" || eabHMACStr != "" {
			macKey, err := decodeEABHMACKey(eabHMACStr)
			if err != nil {
				return failIssuance(http.StatusBadRequest, err)
			}
			reg.ExternalAccountBinding = &acme.ExternalAccountBinding{
				KID: strings.TrimSpace(acmeAcct.EABKID),
				Key: macKey,
			}
		}
		registered, regErr := client.Register(ctx, reg, acme.AcceptTOS)
		var acctURI string
		if regErr != nil {
			if errors.Is(regErr, acme.ErrAccountAlreadyExists) {
				acctURI = strings.TrimSpace(string(client.KID))
				if acctURI == "" {
					if fetched, gErr := client.GetReg(ctx, ""); gErr == nil && fetched != nil {
						acctURI = strings.TrimSpace(fetched.URI)
					}
				}
			} else {
				cleanRegErr := scrubCertSecretText(regErr.Error(), secretsToScrub...)
				regPersistCtx, cancelRegPersist := certPersistContext()
				_ = s.store.UpdateACMEAccountRegistration(regPersistCtx, acmeAcct.ID, acmeAcct.AccountURI, protocol.ACMEAccountStatusError, cleanRegErr, s.now().UTC())
				cancelRegPersist()
				return failIssuance(http.StatusBadGateway, fmt.Errorf("ACME 账户注册失败: %s", cleanRegErr))
			}
		} else if registered != nil {
			acctURI = strings.TrimSpace(registered.URI)
		}
		if acctURI != "" {
			client.KID = acme.KeyID(acctURI)
			regPersistCtx, cancelRegPersist := certPersistContext()
			_ = s.store.UpdateACMEAccountRegistration(regPersistCtx, acmeAcct.ID, acctURI, protocol.ACMEAccountStatusRegistered, "", s.now().UTC())
			cancelRegPersist()
			fmt.Fprintf(&logBuf, "[acme] account registered (%s)\n", acctURI)
		}
	}

	// 4. Create ACME order & fulfill DNS-01 authorizations with defer cleanup.
	order, err := client.AuthorizeOrder(ctx, acme.DomainIDs(cert.Domains...))
	if err != nil {
		return failIssuance(http.StatusBadGateway, fmt.Errorf("创建 ACME 签发订单失败: %w", err))
	}
	fmt.Fprintf(&logBuf, "[acme] order created (%d authorization(s))\n", len(order.AuthzURLs))

	dnsCache := make(map[string]*cachedDNSAccountClient)
	if err := s.fulfillOrderDNS01Authorizations(ctx, client, order.AuthzURLs, planByDomain, dnsCache, &logBuf); err != nil {
		for _, c := range dnsCache {
			secretsToScrub = append(secretsToScrub,
				c.creds.CloudflareAPIToken,
				c.creds.AliyunAccessKeyID,
				c.creds.AliyunAccessKeySecret,
				c.creds.TencentCloudSecretID,
				c.creds.TencentCloudSecretKey,
				c.creds.DNSPodTokenID,
				c.creds.DNSPodToken,
			)
		}
		return failIssuance(http.StatusBadGateway, err)
	}

	// 5. Generate local keypair & CSR, finalize order, and run local x509 validation.
	certSigner, privKeyPEM, err := generateCertKeyPair(cert.KeyAlgorithm)
	if err != nil {
		return failIssuance(http.StatusInternalServerError, err)
	}
	secretsToScrub = append(secretsToScrub, privKeyPEM)

	csrDER, err := createCertificateCSR(certSigner, cert.Domains)
	if err != nil {
		return failIssuance(http.StatusInternalServerError, err)
	}

	if _, err := client.WaitOrder(ctx, order.URI); err != nil {
		return failIssuance(http.StatusBadGateway, fmt.Errorf("等待 ACME 订单就绪失败: %w", err))
	}
	derChain, _, err := client.CreateOrderCert(ctx, order.FinalizeURL, csrDER, true)
	if err != nil {
		return failIssuance(http.StatusBadGateway, fmt.Errorf("提交 CSR 并拉取证书链失败: %w", err))
	}

	bundle, err := validateIssuedCertificateBundle(derChain, certSigner, cert.Domains)
	if err != nil {
		return failIssuance(http.StatusBadGateway, err)
	}
	fmt.Fprintf(&logBuf, "[x509] verified leaf keypair, SANs=%v, serial=%s, notAfter=%s\n",
		bundle.SANs, bundle.Serial, bundle.NotAfter.Format(time.RFC3339))

	// 6. Encrypt fullchain & private key at rest with OHP_SECRET_KEY.
	fullchainEnc, err := btpanel.EncryptAPIKey(secretKey, bundle.FullchainPEM)
	if err != nil {
		return failIssuance(http.StatusInternalServerError, errors.New("加密证书链 PEM 失败"))
	}
	privkeyEnc, err := btpanel.EncryptAPIKey(secretKey, privKeyPEM)
	if err != nil {
		return failIssuance(http.StatusInternalServerError, errors.New("加密证书私钥 PEM 失败"))
	}

	finishedAt := s.now().UTC()
	nextState := *cert
	nextState.Status = protocol.ManagedCertStatusIssued
	nextState.CertSerial = bundle.Serial
	nextState.CertFingerprint = bundle.Fingerprint
	nextState.CertIssuer = bundle.Issuer
	nextState.CertNotBefore = &bundle.NotBefore
	nextState.CertNotAfter = &bundle.NotAfter
	nextState.CertSANs = bundle.SANs
	nextState.FullchainPEMEnc = fullchainEnc
	nextState.PrivkeyPEMEnc = privkeyEnc
	nextState.LastIssuedAt = &finishedAt
	nextState.LastError = ""
	nextState.ConsecutiveFailures = 0
	nextState.NextRetryAt = nil

	persistCtx, cancelPersist := certPersistContext()
	defer cancelPersist()

	updatedCert, err := s.store.UpdateManagedCertificateIssuanceState(persistCtx, nextState, finishedAt)
	if err != nil {
		return failIssuance(http.StatusInternalServerError, fmt.Errorf("持久化签发证书失败: %w", err))
	}

	outStr := truncateOutput([]byte(logBuf.String()))
	run.Status = protocol.CertRunStatusSuccess
	run.Summary = fmt.Sprintf("签发成功（%s，有效期至 %s）", bundle.Issuer, bundle.NotAfter.Format("2006-01-02"))
	run.Output = outStr
	run.ErrorMessage = ""
	run.CertFingerprint = bundle.Fingerprint
	run.FinishedAt = &finishedAt
	if _, uErr := s.store.UpdateCertificateRun(persistCtx, run); uErr != nil && s.logger != nil {
		s.logger.Printf("ohpd warn: persist succeeded certificate run %s: %v", run.ID, uErr)
	}

	auditEntry, aErr := s.store.AppendAuditLog(persistCtx, AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       finishedAt,
		Actor:           actor,
		HostID:          "global",
		TargetType:      "certificate",
		TargetLabel:     cert.Name,
		Action:          auditAction,
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已为托管证书「%s」（%s）完成 %s，颁发者=%s，指纹=%s，到期=%s。", cert.Name, strings.Join(cert.Domains, ", "), action, bundle.Issuer, bundle.Fingerprint[:16], bundle.NotAfter.Format(time.RFC3339)),
		ViaConfirmation: viaConfirmation,
	})
	if aErr != nil && s.logger != nil {
		s.logger.Printf("ohpd warn: append succeeded certificate audit log %s: %v", cert.ID, aErr)
	}

	return updatedCert, &run, &auditEntry, http.StatusOK, nil
}

// ============================================================================
// POST /api/v1/certificates/{id}/issue
// ============================================================================

func (s *Server) handleIssueManagedCertificate(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	extendCertWriteDeadline(w, certLongHandlerTimeout)
	certID := strings.TrimSpace(r.PathValue("id"))

	var req protocol.IssueManagedCertificateRequest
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

	// Acquire per-certificate concurrency mutex BEFORE reading current state & evaluating
	// renewal-window / SAN-coverage guards to eliminate TOCTOU races.
	release, locked := s.tryAcquireCertLock(certID)
	if !locked {
		writeJSON(w, http.StatusConflict, protocol.ManagedCertificateMutationResponse{
			OK:      false,
			Message: "该托管证书正在签发或续期中，请勿并发重复操作。",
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
	now := s.now().UTC()

	hasCert := strings.TrimSpace(existing.FullchainPEMEnc) != "" && strings.TrimSpace(existing.PrivkeyPEMEnc) != ""
	effStatus, daysLeft := effectiveManagedCertStatus(existing, now)

	// Force reissue ALWAYS requires explicit confirmation and writes an audit record.
	if req.ForceReissue && !req.ViaConfirmation {
		msg := "执行「强制重签托管证书」前需要完成二次确认，本次操作已取消。"
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          "global",
			TargetType:      "certificate",
			TargetLabel:     existing.Name,
			Action:          "certificate_force_reissue",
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

	// Already issued, covers all requested domains, and not within renewal window
	// -> require explicit forceReissue + confirmation.
	domainsCovered := hasCert && len(existing.CertSANs) > 0
	if domainsCovered {
		sanSet := make(map[string]struct{}, len(existing.CertSANs))
		for _, san := range existing.CertSANs {
			sanSet[strings.ToLower(strings.TrimSuffix(strings.TrimSpace(san), "."))] = struct{}{}
		}
		for _, d := range existing.Domains {
			if _, ok := sanSet[strings.ToLower(strings.TrimSuffix(strings.TrimSpace(d), "."))]; !ok {
				domainsCovered = false
				break
			}
		}
	}
	if !req.ForceReissue && domainsCovered && effStatus == protocol.ManagedCertStatusIssued && daysLeft != nil && *daysLeft > existing.RenewBeforeDays {
		msg := fmt.Sprintf("托管证书「%s」当前仍在有效期内（剩余 %d 天，提前续期阈值 %d 天），如需立即重签请使用经确认的「强制重签」。", existing.Name, *daysLeft, existing.RenewBeforeDays)
		writeJSON(w, http.StatusConflict, protocol.ManagedCertificateMutationResponse{
			OK:      false,
			Message: msg,
		})
		return
	}

	action := protocol.CertRunActionIssue
	if hasCert {
		action = protocol.CertRunActionRenew
	}
	auditAction := "certificate_issue"
	if req.ForceReissue {
		auditAction = "certificate_force_reissue"
	}

	updatedCert, runRec, auditEntry, statusCode, issueErr := s.issueManagedCertificate(
		r.Context(),
		existing,
		action,
		"manual",
		actor,
		req.ViaConfirmation,
		auditAction,
	)

	var certDTO *protocol.ManagedCertificateDTO
	if updatedCert != nil {
		dtoCtx := r.Context()
		var cancelDTO context.CancelFunc
		if dtoCtx.Err() != nil {
			dtoCtx, cancelDTO = certPersistContext()
			defer cancelDTO()
		}
		d, _ := s.buildManagedCertificateDTOWithTargets(dtoCtx, updatedCert, s.now().UTC())
		certDTO = &d
	}
	var runDTO *protocol.CertificateRunDTO
	if runRec != nil {
		d := runRec.ToDTO()
		runDTO = &d
	}

	if issueErr != nil {
		writeJSON(w, statusCode, protocol.ManagedCertificateMutationResponse{
			OK:          false,
			Certificate: certDTO,
			Run:         runDTO,
			AuditLog:    auditEntry,
			Message:     issueErr.Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, protocol.ManagedCertificateMutationResponse{
		OK:          true,
		Certificate: certDTO,
		Run:         runDTO,
		AuditLog:    auditEntry,
		Message:     fmt.Sprintf("托管证书「%s」签发成功", updatedCert.Name),
	})
}
