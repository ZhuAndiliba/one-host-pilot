package ohpd

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/dnsprovider"
	"one-host-pilot/backend/internal/protocol"
)

const domainsPluginID = "domains"

type dnsProviderCreds struct {
	CloudflareAPIToken    string
	AliyunAccessKeyID     string
	AliyunAccessKeySecret string
	TencentCloudSecretID  string
	TencentCloudSecretKey string
	DNSPodTokenID         string
	DNSPodToken           string
}

func isSupportedDNSProvider(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case string(dnsprovider.ProviderCloudflare),
		string(dnsprovider.ProviderAliyun),
		string(dnsprovider.ProviderTencentCloud),
		string(dnsprovider.ProviderDNSPod):
		return true
	default:
		return false
	}
}

// DNSProviderFactory constructs an upstream Cloudflare or Aliyun provider client.
// Injectable on Server for deterministic unit tests.
type DNSProviderFactory func(kind dnsprovider.ProviderKind, creds dnsProviderCreds) (dnsprovider.Provider, error)

// EndpointProber performs a bounded single-point DNS + TLS + HTTP check for a HostnameEndpoint.
// Injectable on Server for deterministic unit tests.
type EndpointProber func(ctx context.Context, ep protocol.HostnameEndpoint, now time.Time) EndpointProbeObservation

// NSLookupFunc resolves a domain's live public authoritative NS records.
// Injectable on Server for deterministic unit tests.
type NSLookupFunc func(ctx context.Context, domain string) ([]string, error)

func defaultNSLookup(ctx context.Context, domain string) ([]string, error) {
	nsCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	recs, err := net.DefaultResolver.LookupNS(nsCtx, strings.TrimSpace(domain))
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(recs))
	out := make([]string, 0, len(recs))
	for _, r := range recs {
		host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.Host)), ".")
		if host == "" {
			continue
		}
		if _, dup := seen[host]; dup {
			continue
		}
		seen[host] = struct{}{}
		out = append(out, host)
	}
	sort.Strings(out)
	return out, nil
}

func (s *Server) lookupPublicNS(ctx context.Context, domain string) ([]string, error) {
	fn := s.nsLookup
	if fn == nil {
		fn = defaultNSLookup
	}
	raw, err := fn(ctx, domain)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(item)), ".")
		if h == "" {
			continue
		}
		if _, dup := seen[h]; dup {
			continue
		}
		seen[h] = struct{}{}
		out = append(out, h)
	}
	sort.Strings(out)
	return out, nil
}

// isProviderAuthoritativeForNS checks whether a specific provider account actually
// controls the live public NS delegation of a domain.
// CRITICAL for multi-account Cloudflare / Aliyun: when both liveNS and zoneNS are
// non-empty, require EXACT case-insensitive intersection so Account A never hijacks
// Account B's domain on a different NS pair!
func isProviderAuthoritativeForNS(provider string, liveNS []string, zoneNS []string, zoneStatus string) bool {
	if len(liveNS) == 0 {
		// Fallback conservatively only when live NS resolution failed/timed out.
		if provider == string(dnsprovider.ProviderCloudflare) {
			return strings.EqualFold(strings.TrimSpace(zoneStatus), "active")
		}
		return true
	}

	zoneSet := make(map[string]struct{}, len(zoneNS))
	for _, z := range zoneNS {
		if norm := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(z)), "."); norm != "" {
			zoneSet[norm] = struct{}{}
		}
	}

	// Exact intersection when provider zone reports its assigned NS pair.
	if len(zoneSet) > 0 {
		for _, ns := range liveNS {
			norm := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(ns)), ".")
			if norm == "" {
				continue
			}
			if _, matched := zoneSet[norm]; matched {
				return true
			}
		}
		return false
	}

	// Suffix fallback ONLY when zoneNS is empty.
	for _, ns := range liveNS {
		norm := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(ns)), ".")
		if norm == "" {
			continue
		}
		switch provider {
		case string(dnsprovider.ProviderAliyun):
			if strings.HasSuffix(norm, ".hichina.com") ||
				strings.HasSuffix(norm, ".alidns.com") ||
				strings.HasSuffix(norm, ".alibabadns.com") {
				return true
			}
		case string(dnsprovider.ProviderCloudflare):
			if strings.HasSuffix(norm, ".ns.cloudflare.com") {
				return true
			}
		case string(dnsprovider.ProviderTencentCloud), string(dnsprovider.ProviderDNSPod):
			if isDNSPodNameserver(norm) {
				return true
			}
		}
	}
	return false
}

func isDNSPodNameserver(norm string) bool {
	return strings.HasSuffix(norm, ".dnspod.net") ||
		strings.HasSuffix(norm, ".dnspod.com") ||
		strings.HasSuffix(norm, ".dnsv1.com") ||
		strings.HasSuffix(norm, ".dnsv2.com") ||
		strings.HasSuffix(norm, ".dnsv3.com") ||
		strings.HasSuffix(norm, ".dnsv4.com") ||
		strings.HasSuffix(norm, ".dnsv5.com") ||
		strings.HasSuffix(norm, ".tdnsv1.com") ||
		strings.HasSuffix(norm, ".tdnsv2.com") ||
		strings.HasSuffix(norm, ".tdnsv3.com") ||
		strings.HasSuffix(norm, ".tdnsv4.com") ||
		strings.HasSuffix(norm, ".tdnsv5.com") ||
		strings.HasSuffix(norm, ".tencentyun.com")
}

var sharedProbeTransport = &http.Transport{
	Proxy: http.ProxyFromEnvironment,
	DialContext: (&net.Dialer{
		Timeout:   4 * time.Second,
		KeepAlive: 15 * time.Second,
	}).DialContext,
	MaxIdleConns:          8,
	MaxIdleConnsPerHost:   2,
	MaxConnsPerHost:       4,
	IdleConnTimeout:       30 * time.Second,
	TLSHandshakeTimeout:   4 * time.Second,
	ResponseHeaderTimeout: 5 * time.Second,
}

func defaultDNSProviderFactory(kind dnsprovider.ProviderKind, creds dnsProviderCreds) (dnsprovider.Provider, error) {
	switch kind {
	case dnsprovider.ProviderCloudflare:
		return dnsprovider.NewCloudflareClient(creds.CloudflareAPIToken)
	case dnsprovider.ProviderAliyun:
		return dnsprovider.NewAliyunClient(creds.AliyunAccessKeyID, creds.AliyunAccessKeySecret)
	case dnsprovider.ProviderTencentCloud:
		return dnsprovider.NewTencentCloudClient(creds.TencentCloudSecretID, creds.TencentCloudSecretKey)
	case dnsprovider.ProviderDNSPod:
		return dnsprovider.NewDNSPodClient(creds.DNSPodTokenID, creds.DNSPodToken)
	default:
		return nil, fmt.Errorf("unsupported DNS provider %q", kind)
	}
}

type authEndpointTarget struct {
	recType string
	value   string
}

// buildAuthoritativeEndpointMap maps lowercase FQDN -> authoritative A/AAAA/CNAME target
// for aligning hostname_endpoints.expected_value during provider sync.
func buildAuthoritativeEndpointMap(records []protocol.DNSRecord) map[string]authEndpointTarget {
	aVals := make(map[string][]string)
	aaaaVals := make(map[string][]string)
	cnameVals := make(map[string]string)

	for _, r := range records {
		if strings.EqualFold(r.Status, "paused") {
			continue
		}
		fqdn := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.FQDN)), ".")
		val := strings.TrimSpace(r.Content)
		if fqdn == "" || val == "" {
			continue
		}
		switch strings.ToUpper(strings.TrimSpace(r.Type)) {
		case "A":
			aVals[fqdn] = append(aVals[fqdn], val)
		case "AAAA":
			aaaaVals[fqdn] = append(aaaaVals[fqdn], val)
		case "CNAME":
			if _, exists := cnameVals[fqdn]; !exists {
				cnameVals[fqdn] = strings.TrimSuffix(val, ".")
			}
		}
	}

	out := make(map[string]authEndpointTarget)
	for fqdn, val := range cnameVals {
		out[fqdn] = authEndpointTarget{recType: "CNAME", value: val}
	}
	for fqdn, vals := range aaaaVals {
		sort.Strings(vals)
		out[fqdn] = authEndpointTarget{recType: "AAAA", value: strings.Join(vals, ", ")}
	}
	for fqdn, vals := range aVals {
		sort.Strings(vals)
		out[fqdn] = authEndpointTarget{recType: "A", value: strings.Join(vals, ", ")}
	}
	return out
}

func (s *Server) requireDomainsPluginEnabled(w http.ResponseWriter, r *http.Request) bool {
	enabled, err := s.store.IsPluginEnabled(r.Context(), domainsPluginID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to verify domains plugin state")
		return false
	}
	if !enabled {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":       false,
			"error":    "plugin_disabled",
			"pluginId": domainsPluginID,
		})
		return false
	}
	return true
}

func (s *Server) loadDomainsProviderCreds(ctx context.Context) (dnsProviderCreds, error) {
	rec, err := s.store.GetPluginSettings(ctx, domainsPluginID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return dnsProviderCreds{}, nil
		}
		return dnsProviderCreds{}, err
	}
	if rec == nil || len(rec.SecretsEnc) == 0 {
		return dnsProviderCreds{}, nil
	}

	var key []byte
	decryptField := func(name string) (string, error) {
		enc := strings.TrimSpace(rec.SecretsEnc[name])
		if enc == "" {
			return "", nil
		}
		if key == nil {
			k, err := s.btSecretKey()
			if err != nil {
				return "", fmt.Errorf("OHP_SECRET_KEY unavailable: %w", err)
			}
			key = k
		}
		return btpanel.DecryptAPIKey(key, enc)
	}

	cfTok, err := decryptField("cloudflareApiToken")
	if err != nil {
		return dnsProviderCreds{}, fmt.Errorf("decrypt cloudflareApiToken: %w", err)
	}
	aliAK, err := decryptField("aliyunAccessKeyId")
	if err != nil {
		return dnsProviderCreds{}, fmt.Errorf("decrypt aliyunAccessKeyId: %w", err)
	}
	aliSK, err := decryptField("aliyunAccessKeySecret")
	if err != nil {
		return dnsProviderCreds{}, fmt.Errorf("decrypt aliyunAccessKeySecret: %w", err)
	}

	return dnsProviderCreds{
		CloudflareAPIToken:    strings.TrimSpace(cfTok),
		AliyunAccessKeyID:     strings.TrimSpace(aliAK),
		AliyunAccessKeySecret: strings.TrimSpace(aliSK),
	}, nil
}

func (c dnsProviderCreds) hasCloudflare() bool {
	return strings.TrimSpace(c.CloudflareAPIToken) != ""
}

func (c dnsProviderCreds) hasAliyun() bool {
	return strings.TrimSpace(c.AliyunAccessKeyID) != "" && strings.TrimSpace(c.AliyunAccessKeySecret) != ""
}

func requestedProviderKinds(raw string) []dnsprovider.ProviderKind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "cloudflare":
		return []dnsprovider.ProviderKind{dnsprovider.ProviderCloudflare}
	case "aliyun":
		return []dnsprovider.ProviderKind{dnsprovider.ProviderAliyun}
	case "tencentcloud":
		return []dnsprovider.ProviderKind{dnsprovider.ProviderTencentCloud}
	case "dnspod":
		return []dnsprovider.ProviderKind{dnsprovider.ProviderDNSPod}
	default:
		return []dnsprovider.ProviderKind{
			dnsprovider.ProviderCloudflare,
			dnsprovider.ProviderAliyun,
			dnsprovider.ProviderTencentCloud,
			dnsprovider.ProviderDNSPod,
		}
	}
}

func computeSyncedDomainStatus(z dnsprovider.ZoneInfo, now time.Time) string {
	if z.ExpiresAt != nil {
		daysLeft := int(math.Floor(z.ExpiresAt.Sub(now).Hours() / 24.0))
		if daysLeft <= 30 {
			return "expiring_soon"
		}
		if z.AutoRenew != nil && !*z.AutoRenew && daysLeft <= 60 {
			return "manual_renew"
		}
		return "active"
	}
	switch strings.ToLower(strings.TrimSpace(z.Status)) {
	case "expiring", "expiring_soon", "redemption":
		return "expiring_soon"
	case "manual_renew":
		return "manual_renew"
	default:
		return "active"
	}
}

func toProtocolDNSRecord(domainID string, r dnsprovider.DNSRecord, syncedAt time.Time) protocol.DNSRecord {
	prov := string(r.Provider)
	recID := fmt.Sprintf("dnsrec-%s-%s", prov, slugify(r.ProviderRecordID))
	return protocol.DNSRecord{
		ID:                 recID,
		RegisteredDomainID: domainID,
		Provider:           prov,
		ProviderRecordID:   r.ProviderRecordID,
		FQDN:               r.FQDN,
		RR:                 r.RR,
		Type:               r.Type,
		Content:            r.Content,
		TTL:                r.TTL,
		Proxied:            r.Proxied,
		Priority:           r.Priority,
		Line:               r.Line,
		Status:             r.Status,
		Remark:             r.Remark,
		SyncedAt:           syncedAt.UTC().Format(time.RFC3339),
	}
}

func scrubCredsFromError(err error, creds dnsProviderCreds) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	dpLoginToken := ""
	if creds.DNSPodTokenID != "" && creds.DNSPodToken != "" {
		dpLoginToken = creds.DNSPodTokenID + "," + creds.DNSPodToken
	}
	for _, secret := range []string{
		creds.CloudflareAPIToken,
		creds.AliyunAccessKeySecret,
		creds.AliyunAccessKeyID,
		creds.TencentCloudSecretKey,
		creds.TencentCloudSecretID,
		dpLoginToken,
		creds.DNSPodToken,
		creds.DNSPodTokenID,
	} {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[REDACTED]")
		}
	}
	return s
}

// ============================================================================
// 1. POST /api/v1/domains/providers/test
// ============================================================================

func (s *Server) handleTestDNSProviders(w http.ResponseWriter, r *http.Request) {
	if !s.requireDNSAccountPoolEnabled(w, r) {
		return
	}
	_ = s.ensureLegacyDNSAccountsMigrated(r.Context())

	var req protocol.TestDNSProvidersRequest
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
	}

	// 1. Specific accountId requested -> test that account (with optional draft overrides).
	if acctID := strings.TrimSpace(req.AccountID); acctID != "" {
		acct, err := s.store.GetDNSProviderAccount(r.Context(), acctID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				writeError(w, http.StatusNotFound, "dns provider account not found")
				return
			}
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("load dns provider account failed: %v", err))
			return
		}
		item := s.testSavedDNSAccount(r.Context(), acct, req)
		writeJSON(w, http.StatusOK, protocol.TestDNSProvidersResponse{
			OK:      item.OK,
			Results: []protocol.DNSProviderTestItem{item},
		})
		return
	}

	// 2. Inline draft credentials provided -> test draft directly (used before saving a new account).
	hasInlineCF := strings.TrimSpace(req.CloudflareAPIToken) != ""
	hasInlineAli := strings.TrimSpace(req.AliyunAccessKeyID) != "" || strings.TrimSpace(req.AliyunAccessKeySecret) != ""
	hasInlineTC := strings.TrimSpace(req.TencentCloudSecretID) != "" || strings.TrimSpace(req.TencentCloudSecretKey) != ""
	hasInlineDP := strings.TrimSpace(req.DNSPodTokenID) != "" || strings.TrimSpace(req.DNSPodToken) != ""
	if hasInlineCF || hasInlineAli || hasInlineTC || hasInlineDP {
		creds := dnsProviderCreds{
			CloudflareAPIToken:    strings.TrimSpace(req.CloudflareAPIToken),
			AliyunAccessKeyID:     strings.TrimSpace(req.AliyunAccessKeyID),
			AliyunAccessKeySecret: strings.TrimSpace(req.AliyunAccessKeySecret),
			TencentCloudSecretID:  strings.TrimSpace(req.TencentCloudSecretID),
			TencentCloudSecretKey: strings.TrimSpace(req.TencentCloudSecretKey),
			DNSPodTokenID:         strings.TrimSpace(req.DNSPodTokenID),
			DNSPodToken:           strings.TrimSpace(req.DNSPodToken),
		}
		kinds := requestedProviderKinds(req.Provider)
		if strings.TrimSpace(req.Provider) == "" {
			kinds = nil
			if hasInlineCF {
				kinds = append(kinds, dnsprovider.ProviderCloudflare)
			}
			if hasInlineAli {
				kinds = append(kinds, dnsprovider.ProviderAliyun)
			}
			if hasInlineTC {
				kinds = append(kinds, dnsprovider.ProviderTencentCloud)
			}
			if hasInlineDP {
				kinds = append(kinds, dnsprovider.ProviderDNSPod)
			}
		}
		results := make([]protocol.DNSProviderTestItem, 0, len(kinds))
		allOK := len(kinds) > 0
		for _, kind := range kinds {
			prov, err := s.dnsProviderFactory(kind, creds)
			if err != nil {
				allOK = false
				results = append(results, protocol.DNSProviderTestItem{
					Provider:   string(kind),
					Configured: true,
					OK:         false,
					Message:    scrubCredsFromError(err, creds),
				})
				continue
			}
			testCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			vr := prov.VerifyCredentials(testCtx)
			cancel()
			if !vr.OK {
				allOK = false
			}
			item := protocol.DNSProviderTestItem{
				Provider:   string(kind),
				Configured: true,
				OK:         vr.OK,
				ZoneCount:  vr.ZoneCount,
				LatencyMs:  vr.LatencyMs,
				Message:    vr.Message,
			}
			if kind == dnsprovider.ProviderAliyun {
				b := vr.DomainAPIOK
				item.DomainAPIOK = &b
			}
			results = append(results, item)
		}
		writeJSON(w, http.StatusOK, protocol.TestDNSProvidersResponse{
			OK:      allOK,
			Results: results,
		})
		return
	}

	// 3. Test all enabled accounts (optionally filtered by req.Provider).
	accounts, _, err := s.store.ListDNSProviderAccounts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list dns provider accounts failed: %v", err))
		return
	}
	filterProvider := strings.ToLower(strings.TrimSpace(req.Provider))
	if filterProvider == "all" || filterProvider == "mixed" {
		filterProvider = ""
	}

	var toTest []DNSProviderAccountRecord
	for _, acct := range accounts {
		if !acct.Enabled {
			continue
		}
		if filterProvider != "" && acct.Provider != filterProvider {
			continue
		}
		toTest = append(toTest, acct)
	}

	if len(toTest) == 0 {
		kinds := requestedProviderKinds(req.Provider)
		results := make([]protocol.DNSProviderTestItem, 0, len(kinds))
		for _, kind := range kinds {
			results = append(results, protocol.DNSProviderTestItem{
				Provider:   string(kind),
				Configured: false,
				OK:         false,
				Message:    "尚未配置凭据",
			})
		}
		writeJSON(w, http.StatusOK, protocol.TestDNSProvidersResponse{
			OK:      false,
			Results: results,
		})
		return
	}

	results := make([]protocol.DNSProviderTestItem, 0, len(toTest))
	allOK := true
	for i := range toTest {
		item := s.testSavedDNSAccount(r.Context(), &toTest[i], protocol.TestDNSProvidersRequest{})
		if !item.OK {
			allOK = false
		}
		results = append(results, item)
	}

	writeJSON(w, http.StatusOK, protocol.TestDNSProvidersResponse{
		OK:      allOK,
		Results: results,
	})
}

// ============================================================================
// 2. POST /api/v1/domains/sync
// ============================================================================

func (s *Server) handleSyncDomains(w http.ResponseWriter, r *http.Request) {
	if !s.requireDomainsPluginEnabled(w, r) {
		return
	}
	if err := s.ensureLegacyDNSAccountsMigrated(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("migrate legacy dns accounts failed: %v", err))
		return
	}

	var req protocol.SyncDomainsRequest
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	now := s.now().UTC()

	var targetDomainName string
	if domID := strings.TrimSpace(req.DomainID); domID != "" {
		existingDom, err := s.store.GetRegisteredDomain(r.Context(), domID, now)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				writeError(w, http.StatusNotFound, "registered domain not found")
				return
			}
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("load domain failed: %v", err))
			return
		}
		targetDomainName = strings.ToLower(strings.TrimSpace(existingDom.Domain))
		if strings.TrimSpace(req.AccountID) == "" && existingDom.ProviderAccountID != "" {
			req.AccountID = existingDom.ProviderAccountID
		}
		if strings.TrimSpace(req.Provider) == "" && existingDom.Provider != "" {
			req.Provider = existingDom.Provider
		}
	}

	var targetAccounts []DNSProviderAccountRecord
	if acctID := strings.TrimSpace(req.AccountID); acctID != "" {
		acct, err := s.store.GetDNSProviderAccount(r.Context(), acctID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				writeError(w, http.StatusNotFound, "dns provider account not found")
				return
			}
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("load dns provider account failed: %v", err))
			return
		}
		if !acct.Enabled {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("账号「%s」已停用，请先启用后再同步", acct.Name))
			return
		}
		targetAccounts = append(targetAccounts, *acct)
	} else {
		allAccounts, _, err := s.store.ListDNSProviderAccounts(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("list dns provider accounts failed: %v", err))
			return
		}
		filterProvider := strings.ToLower(strings.TrimSpace(req.Provider))
		if filterProvider == "all" || filterProvider == "mixed" {
			filterProvider = ""
		}
		for _, acct := range allAccounts {
			if !acct.Enabled {
				continue
			}
			if filterProvider != "" && acct.Provider != filterProvider {
				continue
			}
			targetAccounts = append(targetAccounts, acct)
		}
	}

	if len(targetAccounts) == 0 {
		writeError(w, http.StatusBadRequest, "尚未配置已启用的域名商账号，请先在「配置域名商」中添加账号")
		return
	}

	providerSet := make(map[string]struct{})
	providersSynced := make([]string, 0, 2)
	accountsSynced := 0
	warnings := make([]string, 0)
	domainsSynced := 0
	recordsSynced := 0
	endpointsUpdated := 0
	delegatedElsewhere := 0

	// Cache public NS lookups across accounts within the same sync request.
	var nsCacheMu sync.Mutex
	nsCache := make(map[string][]string)

	for _, acct := range targetAccounts {
		kind := dnsprovider.ProviderKind(acct.Provider)
		creds, err := s.decryptDNSAccountCreds(&acct)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s（%s）解密凭据失败", acct.Name, acct.Provider))
			continue
		}

		prov, err := s.dnsProviderFactory(kind, creds)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s（%s）初始化失败：%s", acct.Name, acct.Provider, scrubCredsFromError(err, creds)))
			continue
		}

		listCtx, cancelList := context.WithTimeout(r.Context(), 45*time.Second)
		zRes, err := prov.ListZones(listCtx)
		cancelList()
		if len(zRes.Warnings) > 0 {
			for _, wMsg := range zRes.Warnings {
				warnings = append(warnings, fmt.Sprintf("[%s] %s", acct.Name, wMsg))
			}
		}
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s 拉取域名列表失败：%s", acct.Name, scrubCredsFromError(err, creds)))
			continue
		}

		accountsSynced++
		if _, seen := providerSet[string(kind)]; !seen {
			providerSet[string(kind)] = struct{}{}
			providersSynced = append(providersSynced, string(kind))
		}

		zonesToProcess := make([]dnsprovider.ZoneInfo, 0, len(zRes.Zones))
		for _, z := range zRes.Zones {
			if targetDomainName != "" && !strings.EqualFold(z.Domain, targetDomainName) {
				continue
			}
			zonesToProcess = append(zonesToProcess, z)
		}

		// Concurrently resolve live public NS for all zones (bounded to 5 goroutines).
		liveNSByIdx := make([][]string, len(zonesToProcess))
		var wg sync.WaitGroup
		sem := make(chan struct{}, 5)
		for i, z := range zonesToProcess {
			domKey := strings.ToLower(strings.TrimSpace(z.Domain))
			nsCacheMu.Lock()
			cached, hit := nsCache[domKey]
			nsCacheMu.Unlock()
			if hit {
				liveNSByIdx[i] = cached
				continue
			}
			wg.Add(1)
			go func(idx int, domain, key string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				if ns, nsErr := s.lookupPublicNS(r.Context(), domain); nsErr == nil && len(ns) > 0 {
					liveNSByIdx[idx] = ns
					nsCacheMu.Lock()
					nsCache[key] = ns
					nsCacheMu.Unlock()
				}
			}(i, z.Domain, domKey)
		}
		wg.Wait()

		for i, z := range zonesToProcess {
			liveNS := liveNSByIdx[i]
			effectiveNS := liveNS
			if len(effectiveNS) == 0 {
				effectiveNS = z.Nameservers
			}

			authoritative := isProviderAuthoritativeForNS(string(kind), liveNS, z.Nameservers, z.Status)
			if !authoritative {
				delegatedElsewhere++
				// Keep domain visible with registrar/expiry/real public NS; clear stale
				// binding ONLY if previously owned by THIS account (never clobber another account!).
				dom, upErr := s.store.UpsertSyncedDomain(r.Context(), SyncedDomainUpsert{
					Domain:         z.Domain,
					Provider:       "",
					ClearProvider:  string(kind),
					ClearAccountID: acct.ID,
					Registrar:      z.Registrar,
					AutoRenew:      z.AutoRenew,
					RegisteredAt:   z.RegisteredAt,
					ExpiresAt:      z.ExpiresAt,
					Nameservers:    effectiveNS,
					DNSSEC:         z.DNSSEC,
					Status:         computeSyncedDomainStatus(z, now),
					SyncError:      "",
					SyncedAt:       now,
				}, now)
				if upErr != nil {
					warnings = append(warnings, fmt.Sprintf("写入域名 %s 失败：%v", z.Domain, upErr))
					continue
				}
				domainsSynced++
				// Purge stale records for this provider ONLY if no other account of this provider owns the domain!
				if dom.Provider != string(kind) {
					_, _ = s.store.ReplaceDomainDNSRecords(r.Context(), dom.ID, string(kind), []protocol.DNSRecord{}, now)
				}
				continue
			}

			recCtx, cancelRec := context.WithTimeout(r.Context(), 30*time.Second)
			rawRecs, recErr := prov.ListRecords(recCtx, z.ZoneID, z.Domain)
			cancelRec()

			syncErrMsg := ""
			if recErr != nil {
				syncErrMsg = scrubCredsFromError(recErr, creds)
				warnings = append(warnings, fmt.Sprintf("%s 拉取 %s 解析记录失败：%s", acct.Name, z.Domain, syncErrMsg))
			}

			dom, upErr := s.store.UpsertSyncedDomain(r.Context(), SyncedDomainUpsert{
				Domain:              z.Domain,
				Provider:            string(z.Provider),
				ProviderZoneID:      z.ZoneID,
				ProviderAccountID:   acct.ID,
				ProviderAccountName: acct.Name,
				Registrar:           z.Registrar,
				AutoRenew:           z.AutoRenew,
				RegisteredAt:        z.RegisteredAt,
				ExpiresAt:           z.ExpiresAt,
				Nameservers:         effectiveNS,
				DNSSEC:              z.DNSSEC,
				Status:              computeSyncedDomainStatus(z, now),
				SyncError:           syncErrMsg,
				SyncedAt:            now,
			}, now)
			if upErr != nil {
				warnings = append(warnings, fmt.Sprintf("写入域名 %s 失败：%v", z.Domain, upErr))
				continue
			}
			domainsSynced++

			if recErr == nil {
				protoRecs := make([]protocol.DNSRecord, 0, len(rawRecs))
				for _, rItem := range rawRecs {
					protoRecs = append(protoRecs, toProtocolDNSRecord(dom.ID, rItem, now))
				}
				updatedEP, repErr := s.store.ReplaceDomainDNSRecords(r.Context(), dom.ID, string(z.Provider), protoRecs, now)
				if repErr != nil {
					warnings = append(warnings, fmt.Sprintf("写入 %s 解析记录失败：%v", z.Domain, repErr))
				} else {
					recordsSynced += len(protoRecs)
					endpointsUpdated += updatedEP
				}
			}
		}
	}

	if delegatedElsewhere > 0 {
		warnings = append(warnings, fmt.Sprintf("%d 个域名当前 NS 未指向对应账号，已仅保留注册商信息", delegatedElsewhere))
	}

	resultStatus := protocol.AuditResultSuccess
	if accountsSynced == 0 {
		resultStatus = protocol.AuditResultFailed
	}
	targetLabel := strings.Join(providersSynced, ",")
	if targetLabel == "" {
		targetLabel = "dns-providers"
	}
	if targetDomainName != "" {
		targetLabel = targetDomainName
	}

	detail := fmt.Sprintf("已同步 %d 个域名商账号（%s）：%d 个域名，%d 条解析记录。",
		accountsSynced, strings.Join(providersSynced, ", "), domainsSynced, recordsSynced)
	if endpointsUpdated > 0 {
		detail = fmt.Sprintf("已同步 %d 个域名商账号（%s）：%d 个域名，%d 条解析记录，对齐 %d 个站点。",
			accountsSynced, strings.Join(providersSynced, ", "), domainsSynced, recordsSynced, endpointsUpdated)
	}

	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          "global",
		TargetType:      "domain",
		TargetLabel:     targetLabel,
		Action:          "domain_provider_sync",
		Result:          resultStatus,
		Detail:          detail,
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusOK, protocol.SyncDomainsResponse{
		OK:               accountsSynced > 0,
		ProvidersSynced:  providersSynced,
		AccountsSynced:   accountsSynced,
		DomainsSynced:    domainsSynced,
		RecordsSynced:    recordsSynced,
		EndpointsUpdated: endpointsUpdated,
		Warnings:         warnings,
		AuditLog:         &auditEntry,
	})
}

// ============================================================================
// 3. GET /api/v1/domains/{id}/records
// ============================================================================

func (s *Server) handleListDomainRecords(w http.ResponseWriter, r *http.Request) {
	if !s.requireDomainsPluginEnabled(w, r) {
		return
	}
	_ = s.ensureLegacyDNSAccountsMigrated(r.Context())

	domainID := strings.TrimSpace(r.PathValue("id"))
	now := s.now().UTC()
	dom, err := s.store.GetRegisteredDomain(r.Context(), domainID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "registered domain not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load domain failed: %v", err))
		return
	}

	var warnings []string
	if r.URL.Query().Get("live") == "1" && dom.Provider != "" && dom.ProviderZoneID != "" {
		prov, creds, errStatus, errMsg := s.resolveDomainProviderClient(r.Context(), dom)
		if errStatus != 0 {
			warnings = append(warnings, fmt.Sprintf("实时刷新解析记录跳过（已展示本地缓存）：%s", errMsg))
		} else {
			recCtx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			rawRecs, fErr := prov.ListRecords(recCtx, dom.ProviderZoneID, dom.Domain)
			cancel()
			if fErr != nil {
				warnings = append(warnings, fmt.Sprintf("实时刷新解析记录失败（已展示本地缓存）：%s", scrubCredsFromError(fErr, creds)))
			} else {
				protoRecs := make([]protocol.DNSRecord, 0, len(rawRecs))
				for _, item := range rawRecs {
					protoRecs = append(protoRecs, toProtocolDNSRecord(dom.ID, item, now))
				}
				_, _ = s.store.ReplaceDomainDNSRecords(r.Context(), dom.ID, dom.Provider, protoRecs, now)
			}
		}
	}

	records, err := s.store.ListDomainDNSRecords(r.Context(), dom.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list dns records failed: %v", err))
		return
	}
	if records == nil {
		records = []protocol.DNSRecord{}
	}

	writeJSON(w, http.StatusOK, protocol.DomainDNSRecordsResponse{
		DomainID:       dom.ID,
		Domain:         dom.Domain,
		Provider:       dom.Provider,
		ProviderZoneID: dom.ProviderZoneID,
		LastSyncedAt:   dom.LastSyncedAt,
		Records:        records,
		Warnings:       warnings,
	})
}

// ============================================================================
// 4/5/6. POST/PUT/DELETE /api/v1/domains/{id}/records[/{recordId}]
// ============================================================================

func validateUpsertDNSRecordRequest(req *protocol.UpsertDNSRecordRequest, provider string) (string, string, int, error) {
	recType, err := dnsprovider.NormalizeRecordType(req.Type)
	if err != nil {
		return "", "", 0, err
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		return "", "", 0, errors.New("record content is required")
	}
	if strings.ContainsAny(content, "\r\n\x00") {
		return "", "", 0, errors.New("record content contains invalid control characters")
	}
	rr := strings.TrimSpace(req.RR)
	if rr == "" {
		rr = "@"
	}
	if strings.ContainsAny(rr, " \t\r\n\x00") {
		return "", "", 0, errors.New("invalid rr hostname label")
	}
	ttl := req.TTL
	if ttl == 0 {
		if provider == string(dnsprovider.ProviderCloudflare) {
			ttl = 1
		} else {
			ttl = 600
		}
	}
	if ttl < 1 {
		return "", "", 0, errors.New("ttl must be >= 1")
	}
	return rr, recType, ttl, nil
}

func (s *Server) resolveDomainProviderClient(ctx context.Context, dom *protocol.RegisteredDomain) (dnsprovider.Provider, dnsProviderCreds, int, string) {
	_ = s.ensureLegacyDNSAccountsMigrated(ctx)

	if !isSupportedDNSProvider(dom.Provider) {
		return nil, dnsProviderCreds{}, http.StatusBadRequest, "该域名尚未关联已支持的域名商托管区域，请先点击「同步域名商」"
	}
	if strings.TrimSpace(dom.ProviderZoneID) == "" {
		return nil, dnsProviderCreds{}, http.StatusBadRequest, "该域名缺少服务商 Zone ID，请先点击「同步域名商」"
	}

	var acct *DNSProviderAccountRecord
	if acctID := strings.TrimSpace(dom.ProviderAccountID); acctID != "" {
		found, err := s.store.GetDNSProviderAccount(ctx, acctID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil, dnsProviderCreds{}, http.StatusBadRequest, "该域名所属的域名商账号已删除，请重新同步域名商"
			}
			return nil, dnsProviderCreds{}, http.StatusInternalServerError, "读取域名商账号失败"
		}
		if !found.Enabled {
			return nil, dnsProviderCreds{}, http.StatusBadRequest, fmt.Sprintf("该域名所属账号「%s」已停用，请先在「配置域名商」中启用", found.Name)
		}
		acct = found
	} else {
		// Backward-compatible fallback when providerAccountId is empty: match a single enabled account of that provider.
		allAccounts, _, err := s.store.ListDNSProviderAccounts(ctx)
		if err != nil {
			return nil, dnsProviderCreds{}, http.StatusInternalServerError, "读取域名商账号列表失败"
		}
		var matches []DNSProviderAccountRecord
		for _, a := range allAccounts {
			if a.Enabled && a.Provider == dom.Provider {
				matches = append(matches, a)
			}
		}
		if len(matches) == 0 {
			return nil, dnsProviderCreds{}, http.StatusBadRequest, fmt.Sprintf("缺少已启用的 %s 账号，请先在「配置域名商」中添加并同步", dom.Provider)
		}
		if len(matches) > 1 {
			return nil, dnsProviderCreds{}, http.StatusBadRequest, fmt.Sprintf("存在多个 %s 账号，请先点击「同步域名商」以确定该域名归属账号", dom.Provider)
		}
		cp := matches[0]
		acct = &cp
	}

	creds, err := s.decryptDNSAccountCreds(acct)
	if err != nil {
		return nil, creds, http.StatusInternalServerError, "读取域名商加密凭据失败"
	}
	prov, err := s.dnsProviderFactory(dnsprovider.ProviderKind(dom.Provider), creds)
	if err != nil {
		return nil, creds, http.StatusBadRequest, fmt.Sprintf("账号「%s」凭据不完整，请先在「配置域名商」中更新", acct.Name)
	}
	return prov, creds, 0, ""
}

func (s *Server) handleCreateDomainRecord(w http.ResponseWriter, r *http.Request) {
	if !s.requireDomainsPluginEnabled(w, r) {
		return
	}

	domainID := strings.TrimSpace(r.PathValue("id"))
	now := s.now().UTC()
	dom, err := s.store.GetRegisteredDomain(r.Context(), domainID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "registered domain not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load domain failed: %v", err))
		return
	}

	var req protocol.UpsertDNSRecordRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}

	if !req.ViaConfirmation {
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          "global",
			TargetType:      "domain",
			TargetLabel:     dom.Domain,
			Action:          "dns_record_create",
			Result:          protocol.AuditResultBlocked,
			Detail:          "执行「新增 DNS 解析记录」前需要完成二次确认，本次操作已取消。",
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, protocol.DNSRecordMutationResponse{
			OK:       false,
			AuditLog: &auditEntry,
			Message:  "执行「新增 DNS 解析记录」前需要完成二次确认，本次操作已取消。",
		})
		return
	}

	prov, creds, errStatus, errMsg := s.resolveDomainProviderClient(r.Context(), dom)
	if errStatus != 0 {
		writeError(w, errStatus, errMsg)
		return
	}

	rr, recType, ttl, err := validateUpsertDNSRecordRequest(&req, dom.Provider)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	callCtx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	created, callErr := prov.CreateRecord(callCtx, dnsprovider.UpsertRecordInput{
		ZoneID:   dom.ProviderZoneID,
		Domain:   dom.Domain,
		RR:       rr,
		Type:     recType,
		Content:  strings.TrimSpace(req.Content),
		TTL:      ttl,
		Proxied:  req.Proxied,
		Priority: req.Priority,
		Line:     strings.TrimSpace(req.Line),
		Remark:   strings.TrimSpace(req.Remark),
	})
	cancel()

	fqdn := dnsprovider.BuildFQDN(rr, dom.Domain)
	if callErr != nil {
		safeErr := scrubCredsFromError(callErr, creds)
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       s.now().UTC(),
			Actor:           actor,
			HostID:          "global",
			TargetType:      "domain",
			TargetLabel:     fqdn,
			Action:          "dns_record_create",
			Result:          protocol.AuditResultFailed,
			Detail:          fmt.Sprintf("新增 DNS 记录失败（%s %s -> %s）：%s", fqdn, recType, strings.TrimSpace(req.Content), safeErr),
			ViaConfirmation: true,
		})
		writeJSON(w, http.StatusBadGateway, protocol.DNSRecordMutationResponse{
			OK:       false,
			AuditLog: &auditEntry,
			Message:  fmt.Sprintf("上游服务商创建记录失败：%s", safeErr),
		})
		return
	}

	saved, err := s.store.UpsertDomainDNSRecord(r.Context(), toProtocolDNSRecord(dom.ID, created, s.now().UTC()), s.now().UTC())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save created dns record failed: %v", err))
		return
	}

	detail := fmt.Sprintf("已在 %s 新增 DNS 记录：%s %s -> %s（TTL=%d", dom.Provider, saved.FQDN, saved.Type, saved.Content, saved.TTL)
	if saved.Proxied != nil {
		detail += fmt.Sprintf(", proxied=%t", *saved.Proxied)
	}
	if saved.Line != "" {
		detail += fmt.Sprintf(", line=%s", saved.Line)
	}
	detail += "）。"

	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       s.now().UTC(),
		Actor:           actor,
		HostID:          "global",
		TargetType:      "domain",
		TargetLabel:     saved.FQDN,
		Action:          "dns_record_create",
		Result:          protocol.AuditResultSuccess,
		Detail:          detail,
		ViaConfirmation: true,
	})

	writeJSON(w, http.StatusCreated, protocol.DNSRecordMutationResponse{
		OK:       true,
		Record:   saved,
		AuditLog: &auditEntry,
		Message:  fmt.Sprintf("已新增 %s (%s)", saved.FQDN, saved.Type),
	})
}

func (s *Server) handleUpdateDomainRecord(w http.ResponseWriter, r *http.Request) {
	if !s.requireDomainsPluginEnabled(w, r) {
		return
	}

	domainID := strings.TrimSpace(r.PathValue("id"))
	recordID := strings.TrimSpace(r.PathValue("recordId"))
	now := s.now().UTC()

	dom, err := s.store.GetRegisteredDomain(r.Context(), domainID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "registered domain not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load domain failed: %v", err))
		return
	}

	var req protocol.UpsertDNSRecordRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}

	if !req.ViaConfirmation {
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          "global",
			TargetType:      "domain",
			TargetLabel:     dom.Domain,
			Action:          "dns_record_update",
			Result:          protocol.AuditResultBlocked,
			Detail:          "执行「修改 DNS 解析记录」前需要完成二次确认，本次操作已取消。",
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, protocol.DNSRecordMutationResponse{
			OK:       false,
			AuditLog: &auditEntry,
			Message:  "执行「修改 DNS 解析记录」前需要完成二次确认，本次操作已取消。",
		})
		return
	}

	existing, err := s.store.GetDomainDNSRecord(r.Context(), dom.ID, recordID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "dns record not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load dns record failed: %v", err))
		return
	}

	prov, creds, errStatus, errMsg := s.resolveDomainProviderClient(r.Context(), dom)
	if errStatus != 0 {
		writeError(w, errStatus, errMsg)
		return
	}

	rr, recType, ttl, err := validateUpsertDNSRecordRequest(&req, dom.Provider)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	callCtx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	updated, callErr := prov.UpdateRecord(callCtx, dom.ProviderZoneID, dom.Domain, existing.ProviderRecordID, dnsprovider.UpsertRecordInput{
		ZoneID:   dom.ProviderZoneID,
		Domain:   dom.Domain,
		RR:       rr,
		Type:     recType,
		Content:  strings.TrimSpace(req.Content),
		TTL:      ttl,
		Proxied:  req.Proxied,
		Priority: req.Priority,
		Line:     strings.TrimSpace(req.Line),
		Remark:   strings.TrimSpace(req.Remark),
	})
	cancel()

	if callErr != nil {
		safeErr := scrubCredsFromError(callErr, creds)
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       s.now().UTC(),
			Actor:           actor,
			HostID:          "global",
			TargetType:      "domain",
			TargetLabel:     existing.FQDN,
			Action:          "dns_record_update",
			Result:          protocol.AuditResultFailed,
			Detail:          fmt.Sprintf("修改 DNS 记录失败（%s）：%s", existing.FQDN, safeErr),
			ViaConfirmation: true,
		})
		writeJSON(w, http.StatusBadGateway, protocol.DNSRecordMutationResponse{
			OK:       false,
			AuditLog: &auditEntry,
			Message:  fmt.Sprintf("上游服务商更新记录失败：%s", safeErr),
		})
		return
	}

	protoRec := toProtocolDNSRecord(dom.ID, updated, s.now().UTC())
	protoRec.ID = existing.ID
	saved, err := s.store.UpsertDomainDNSRecord(r.Context(), protoRec, s.now().UTC())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save updated dns record failed: %v", err))
		return
	}

	detail := fmt.Sprintf("已在 %s 修改 DNS 记录：%s [%s %s TTL=%d] -> [%s %s TTL=%d]。",
		dom.Provider, saved.FQDN,
		existing.Type, existing.Content, existing.TTL,
		saved.Type, saved.Content, saved.TTL,
	)
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       s.now().UTC(),
		Actor:           actor,
		HostID:          "global",
		TargetType:      "domain",
		TargetLabel:     saved.FQDN,
		Action:          "dns_record_update",
		Result:          protocol.AuditResultSuccess,
		Detail:          detail,
		ViaConfirmation: true,
	})

	writeJSON(w, http.StatusOK, protocol.DNSRecordMutationResponse{
		OK:       true,
		Record:   saved,
		AuditLog: &auditEntry,
		Message:  fmt.Sprintf("已更新 %s (%s)", saved.FQDN, saved.Type),
	})
}

func (s *Server) handleDeleteDomainRecord(w http.ResponseWriter, r *http.Request) {
	if !s.requireDomainsPluginEnabled(w, r) {
		return
	}

	domainID := strings.TrimSpace(r.PathValue("id"))
	recordID := strings.TrimSpace(r.PathValue("recordId"))
	now := s.now().UTC()

	dom, err := s.store.GetRegisteredDomain(r.Context(), domainID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "registered domain not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load domain failed: %v", err))
		return
	}

	var req protocol.DeleteDNSRecordRequest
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

	if !req.ViaConfirmation {
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          "global",
			TargetType:      "domain",
			TargetLabel:     dom.Domain,
			Action:          "dns_record_delete",
			Result:          protocol.AuditResultBlocked,
			Detail:          "执行「删除 DNS 解析记录」前需要完成二次确认，本次操作已取消。",
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, protocol.DNSRecordMutationResponse{
			OK:       false,
			AuditLog: &auditEntry,
			Message:  "执行「删除 DNS 解析记录」前需要完成二次确认，本次操作已取消。",
		})
		return
	}

	existing, err := s.store.GetDomainDNSRecord(r.Context(), dom.ID, recordID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "dns record not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load dns record failed: %v", err))
		return
	}

	prov, creds, errStatus, errMsg := s.resolveDomainProviderClient(r.Context(), dom)
	if errStatus != 0 {
		writeError(w, errStatus, errMsg)
		return
	}

	callCtx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	callErr := prov.DeleteRecord(callCtx, dom.ProviderZoneID, dom.Domain, existing.ProviderRecordID)
	cancel()

	if callErr != nil {
		safeErr := scrubCredsFromError(callErr, creds)
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       s.now().UTC(),
			Actor:           actor,
			HostID:          "global",
			TargetType:      "domain",
			TargetLabel:     existing.FQDN,
			Action:          "dns_record_delete",
			Result:          protocol.AuditResultFailed,
			Detail:          fmt.Sprintf("删除 DNS 记录失败（%s %s -> %s）：%s", existing.FQDN, existing.Type, existing.Content, safeErr),
			ViaConfirmation: true,
		})
		writeJSON(w, http.StatusBadGateway, protocol.DNSRecordMutationResponse{
			OK:       false,
			AuditLog: &auditEntry,
			Message:  fmt.Sprintf("上游服务商删除记录失败：%s", safeErr),
		})
		return
	}

	_ = s.store.DeleteDomainDNSRecord(r.Context(), dom.ID, existing.ID)

	detail := fmt.Sprintf("已在 %s 删除 DNS 记录（可回滚快照）：%s %s -> %s（RR=%s, TTL=%d, providerRecordId=%s）。",
		dom.Provider, existing.FQDN, existing.Type, existing.Content, existing.RR, existing.TTL, existing.ProviderRecordID)
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       s.now().UTC(),
		Actor:           actor,
		HostID:          "global",
		TargetType:      "domain",
		TargetLabel:     existing.FQDN,
		Action:          "dns_record_delete",
		Result:          protocol.AuditResultSuccess,
		Detail:          detail,
		ViaConfirmation: true,
	})

	writeJSON(w, http.StatusOK, protocol.DNSRecordMutationResponse{
		OK:       true,
		Record:   existing,
		AuditLog: &auditEntry,
		Message:  fmt.Sprintf("已删除 %s (%s)", existing.FQDN, existing.Type),
	})
}

// ============================================================================
// 7. POST /api/v1/domains/endpoints/{id}/probe
// ============================================================================

// CNAMELookupFunc resolves the canonical name for an FQDN (mockable in tests).
type CNAMELookupFunc func(ctx context.Context, host string) (string, error)

func defaultCNAMELookup(ctx context.Context, host string) (string, error) {
	return net.DefaultResolver.LookupCNAME(ctx, host)
}

// probeEndpointDNS performs the bounded single-point DNS/CNAME resolution step
// for an endpoint and evaluates its semantic (observedValue, dnsStatus, dnsMatch).
func (s *Server) probeEndpointDNS(ctx context.Context, ep protocol.HostnameEndpoint) (*string, string, bool) {
	fqdn := strings.TrimSuffix(strings.TrimSpace(ep.FQDN), ".")
	if fqdn == "" {
		return nil, DNSStatusUnresolved, false
	}

	dnsCtx, cancelDNS := context.WithTimeout(ctx, 4*time.Second)
	defer cancelDNS()

	lookup := s.dnsLookup
	if lookup == nil {
		lookup = defaultDNSLookup
	}
	cnameLookup := s.cnameLookup
	if cnameLookup == nil {
		cnameLookup = defaultCNAMELookup
	}

	var observedVals []string
	cnameMatched := false
	if strings.EqualFold(strings.TrimSpace(ep.RecordType), "CNAME") && !ep.Proxied {
		cname, cnameErr := cnameLookup(dnsCtx, fqdn)
		cname = strings.TrimSuffix(strings.TrimSpace(cname), ".")
		if cnameErr == nil && cname != "" && !strings.EqualFold(cname, fqdn) {
			observedVals = []string{cname}
			if matchExpectedDNS(ep.ExpectedValue, observedVals) {
				cnameMatched = true
			} else if expTarget := cleanSingleExpectedTarget(ep.ExpectedValue); expTarget != "" {
				// Multi-hop CNAME chains (e.g. CDN/ESA): compare canonical target of expected CNAME.
				if expCNAME, err2 := cnameLookup(dnsCtx, expTarget); err2 == nil {
					expCNAME = strings.TrimSuffix(strings.TrimSpace(expCNAME), ".")
					if expCNAME != "" && strings.EqualFold(expCNAME, cname) {
						cnameMatched = true
					}
				}
				// Fallback: compare resolved edge/origin IP sets.
				if !cnameMatched {
					if fqdnIPs, err1 := lookup(dnsCtx, fqdn); err1 == nil && len(fqdnIPs) > 0 {
						if expIPs, err2 := lookup(dnsCtx, expTarget); err2 == nil && slicesIntersectFold(fqdnIPs, expIPs) {
							cnameMatched = true
						}
					}
				}
			}
		} else if addrs, err := lookup(dnsCtx, fqdn); err == nil && len(addrs) > 0 {
			// Flattened CNAME or direct A/AAAA response.
			observedVals = addrs
			if expTarget := cleanSingleExpectedTarget(ep.ExpectedValue); expTarget != "" {
				if expIPs, err2 := lookup(dnsCtx, expTarget); err2 == nil && slicesIntersectFold(addrs, expIPs) {
					cnameMatched = true
				}
			}
		}
	} else {
		if addrs, err := lookup(dnsCtx, fqdn); err == nil && len(addrs) > 0 {
			observedVals = addrs
		}
	}

	var observedVal *string
	if len(observedVals) > 0 {
		sort.Strings(observedVals)
		joined := strings.Join(observedVals, ", ")
		observedVal = &joined
	}
	status, match := evaluateProbedDNS(ep, observedVals, cnameMatched)
	return observedVal, status, match
}

func rollupEndpointHealth(obs EndpointProbeObservation) string {
	dnsDegraded := obs.DNSStatus == DNSStatusMismatch || obs.DNSStatus == DNSStatusOriginExposed
	switch {
	case obs.ObservedValue == nil || obs.HTTPStatus == nil || *obs.HTTPStatus >= 500:
		return "error"
	case obs.TLSStatus == "error" || obs.TLSStatus == "expiring" || (*obs.HTTPStatus >= 400) || dnsDegraded:
		return "degraded"
	default:
		return "ok"
	}
}

func (s *Server) defaultEndpointProber(parentCtx context.Context, ep protocol.HostnameEndpoint, now time.Time) EndpointProbeObservation {
	ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
	defer cancel()

	obs := EndpointProbeObservation{
		EndpointID:     ep.ID,
		DNSStatus:      DNSStatusUnresolved,
		ObservedFrom:   "ohpd-master",
		ObservedAt:     now.UTC(),
		TLSStatus:      "none",
		EndpointHealth: "unknown",
	}

	fqdn := strings.TrimSuffix(strings.TrimSpace(ep.FQDN), ".")
	if fqdn == "" {
		return obs
	}

	// 1. Single-point DNS lookup (proxy-aware & multi-hop CNAME-aware).
	obs.ObservedValue, obs.DNSStatus, obs.DNSMatch = s.probeEndpointDNS(ctx, ep)

	// 2. Real TLS certificate check on :443 (4s timeout).
	tlsDialer := &net.Dialer{Timeout: 4 * time.Second}
	tlsConn, tlsErr := tls.DialWithDialer(tlsDialer, "tcp", net.JoinHostPort(fqdn, "443"), &tls.Config{
		ServerName: fqdn,
		MinVersion: tls.VersionTLS12,
	})
	if tlsErr == nil {
		state := tlsConn.ConnectionState()
		_ = tlsConn.Close()
		if len(state.PeerCertificates) > 0 {
			leaf := state.PeerCertificates[0]
			issuer := strings.TrimSpace(leaf.Issuer.CommonName)
			if issuer == "" && len(leaf.Issuer.Organization) > 0 {
				issuer = strings.TrimSpace(leaf.Issuer.Organization[0])
			}
			expUTC := leaf.NotAfter.UTC()
			daysLeft := int(math.Floor(expUTC.Sub(now).Hours() / 24.0))
			obs.TLSIssuer = issuer
			obs.TLSExpiresAt = &expUTC
			obs.TLSDaysLeft = &daysLeft
			switch {
			case daysLeft < 0:
				obs.TLSStatus = "error"
			case daysLeft <= 14:
				obs.TLSStatus = "expiring"
			default:
				obs.TLSStatus = "valid"
			}
		}
	} else if obs.ObservedValue != nil {
		if !strings.Contains(strings.ToLower(tlsErr.Error()), "connection refused") {
			obs.TLSStatus = "error"
		}
	}

	// 3. Real bounded HTTP check (5s timeout, no redirect following so 301/302 is reported honestly).
	httpClient := &http.Client{
		Transport: sharedProbeTransport,
		Timeout:   5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	probeURL := "https://" + fqdn
	if obs.TLSStatus == "none" {
		probeURL = "http://" + fqdn
	}
	httpStart := time.Now()
	httpCtx, cancelHTTP := context.WithTimeout(ctx, 5*time.Second)
	httpReq, reqErr := http.NewRequestWithContext(httpCtx, http.MethodHead, probeURL, nil)
	if reqErr == nil {
		httpReq.Header.Set("User-Agent", "ohp-master-probe/"+Version)
		resp, doErr := httpClient.Do(httpReq)
		if doErr == nil && resp != nil && resp.StatusCode == http.StatusMethodNotAllowed {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if getReq, gErr := http.NewRequestWithContext(httpCtx, http.MethodGet, probeURL, nil); gErr == nil {
				getReq.Header.Set("User-Agent", "ohp-master-probe/"+Version)
				resp, doErr = httpClient.Do(getReq)
			}
		}
		if doErr == nil && resp != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			code := resp.StatusCode
			lat := int(time.Since(httpStart).Milliseconds())
			obs.HTTPStatus = &code
			obs.HTTPLatencyMs = &lat
		}
	}
	cancelHTTP()

	// 4. Honest endpointHealth rollup (缺测 != ok; proxied/unverified != mismatch).
	obs.EndpointHealth = rollupEndpointHealth(obs)

	return obs
}

func matchExpectedDNS(expected string, observed []string) bool {
	exp := strings.TrimSpace(expected)
	if exp == "" || len(observed) == 0 {
		return false
	}
	expSet := make(map[string]struct{})
	for _, part := range strings.Split(exp, ",") {
		if norm := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(part)), "."); norm != "" {
			expSet[norm] = struct{}{}
		}
	}
	for _, obs := range observed {
		norm := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(obs)), ".")
		if _, ok := expSet[norm]; ok {
			return true
		}
	}
	return false
}

func (s *Server) handleProbeEndpoint(w http.ResponseWriter, r *http.Request) {
	if !s.requireDomainsPluginEnabled(w, r) {
		return
	}

	endpointID := strings.TrimSpace(r.PathValue("id"))
	now := s.now().UTC()
	ep, err := s.store.GetHostnameEndpoint(r.Context(), endpointID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "hostname endpoint not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load hostname endpoint failed: %v", err))
		return
	}

	prober := s.endpointProber
	if prober == nil {
		prober = s.defaultEndpointProber
	}
	obs := prober(r.Context(), *ep, now)
	obs.EndpointID = ep.ID
	if obs.ObservedAt.IsZero() {
		obs.ObservedAt = now
	}

	updated, err := s.store.RecordEndpointObservation(r.Context(), obs, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("persist endpoint observation failed: %v", err))
		return
	}

	msg := fmt.Sprintf("已完成 %s 单点探测（健康状态：%s）", updated.FQDN, updated.EndpointHealth)
	if updated.HTTPStatus != nil && updated.HTTPLatencyMs != nil {
		msg = fmt.Sprintf("已完成 %s 单点探测（HTTP %d · %dms · TLS=%s）", updated.FQDN, *updated.HTTPStatus, *updated.HTTPLatencyMs, updated.TLSStatus)
	}

	writeJSON(w, http.StatusOK, protocol.ProbeEndpointResponse{
		OK:       true,
		Endpoint: *updated,
		Message:  msg,
	})
}
