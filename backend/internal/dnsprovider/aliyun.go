package dnsprovider

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultAliyunDNSBaseURL    = "https://alidns.aliyuncs.com"
	DefaultAliyunDomainBaseURL = "https://domain.aliyuncs.com"
	aliyunDNSAPIVersion        = "2015-01-09"
	aliyunDomainAPIVersion     = "2018-01-29"
)

// AliyunClient implements Provider against Aliyun Alidns (2015-01-09) and
// Aliyun Domain API (2018-01-29) using Aliyun RPC Signature 1.0 (HMAC-SHA1).
type AliyunClient struct {
	DNSBaseURL      string
	DomainBaseURL   string
	accessKeyID     string
	accessKeySecret string
	httpClient      *http.Client
	Clock           func() time.Time
	Nonce           func() string
}

// NewAliyunClient creates an Aliyun DNS/Domain client backed by the shared
// bounded HTTP transport.
func NewAliyunClient(accessKeyID, accessKeySecret string) (*AliyunClient, error) {
	ak := strings.TrimSpace(accessKeyID)
	sk := strings.TrimSpace(accessKeySecret)
	if ak == "" || sk == "" {
		return nil, fmt.Errorf("%w: aliyun accessKeyId and accessKeySecret are required", ErrInvalidInput)
	}
	return &AliyunClient{
		DNSBaseURL:      DefaultAliyunDNSBaseURL,
		DomainBaseURL:   DefaultAliyunDomainBaseURL,
		accessKeyID:     ak,
		accessKeySecret: sk,
		httpClient:      newHTTPClient(DefaultRequestTimeout),
		Clock:           time.Now,
		Nonce:           defaultNonce,
	}, nil
}

func (c *AliyunClient) Kind() ProviderKind {
	return ProviderAliyun
}

func (c *AliyunClient) dnsBaseURL() string {
	b := strings.TrimRight(strings.TrimSpace(c.DNSBaseURL), "/")
	if b == "" {
		return DefaultAliyunDNSBaseURL
	}
	return b
}

func (c *AliyunClient) domainBaseURL() string {
	b := strings.TrimRight(strings.TrimSpace(c.DomainBaseURL), "/")
	if b == "" {
		return DefaultAliyunDomainBaseURL
	}
	return b
}

func (c *AliyunClient) now() time.Time {
	if c.Clock != nil {
		return c.Clock().UTC()
	}
	return time.Now().UTC()
}

func (c *AliyunClient) nextNonce() string {
	if c.Nonce != nil {
		return c.Nonce()
	}
	return defaultNonce()
}

func defaultNonce() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// AliyunPercentEncode encodes a string according to RFC 3986 as required by
// Aliyun RPC Signature 1.0 (+ -> %20, * -> %2A, %7E -> ~).
func AliyunPercentEncode(s string) string {
	e := url.QueryEscape(s)
	e = strings.ReplaceAll(e, "+", "%20")
	e = strings.ReplaceAll(e, "*", "%2A")
	e = strings.ReplaceAll(e, "%7E", "~")
	return e
}

// SignAliyunRPC computes the canonical query string and Base64 HMAC-SHA1
// signature according to Aliyun RPC Signature 1.0.
func SignAliyunRPC(method string, params map[string]string, accessKeySecret string) (signature string, canonicalQuery string) {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k == "Signature" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, AliyunPercentEncode(k)+"="+AliyunPercentEncode(params[k]))
	}
	canonicalQuery = strings.Join(parts, "&")
	stringToSign := strings.ToUpper(strings.TrimSpace(method)) + "&%2F&" + AliyunPercentEncode(canonicalQuery)

	mac := hmac.New(sha1.New, []byte(accessKeySecret+"&"))
	_, _ = mac.Write([]byte(stringToSign))
	signature = base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return signature, canonicalQuery
}

type aliAPIError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *aliAPIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("%s: aliyun %s: %s", ErrProviderAPI.Error(), e.Code, e.Message)
	}
	return fmt.Sprintf("%s: aliyun http %d: %s", ErrProviderAPI.Error(), e.StatusCode, e.Message)
}

func (e *aliAPIError) Unwrap() error {
	return ErrProviderAPI
}

func (c *AliyunClient) isPermissionError(err error) bool {
	var ae *aliAPIError
	if !errors.As(err, &ae) {
		return false
	}
	code := strings.ToLower(ae.Code)
	return strings.Contains(code, "forbidden") ||
		strings.Contains(code, "nopermission") ||
		strings.Contains(code, "unauthorized") ||
		ae.StatusCode == http.StatusForbidden
}

func (c *AliyunClient) doRPC(ctx context.Context, baseURL, version, action string, extra map[string]string, dst any) error {
	params := map[string]string{
		"Action":           action,
		"Format":           "JSON",
		"Version":          version,
		"AccessKeyId":      c.accessKeyID,
		"SignatureMethod":  "HMAC-SHA1",
		"Timestamp":        c.now().Format("2006-01-02T15:04:05Z"),
		"SignatureVersion": "1.0",
		"SignatureNonce":   c.nextNonce(),
	}
	for k, v := range extra {
		if k != "" {
			params[k] = v
		}
	}

	sig, canonicalQuery := SignAliyunRPC(http.MethodGet, params, c.accessKeySecret)
	endpoint := baseURL + "/?" + canonicalQuery + "&Signature=" + AliyunPercentEncode(sig)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("build aliyun request %s: %s", action, redactSecrets(err.Error(), c.accessKeySecret))
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request aliyun %s: %s", action, redactSecrets(err.Error(), c.accessKeySecret))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("read aliyun response %s: %s", action, redactSecrets(err.Error(), c.accessKeySecret))
	}

	var errObj struct {
		Code    string `json:"Code"`
		Message string `json:"Message"`
	}
	_ = json.Unmarshal(raw, &errObj)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || errObj.Code != "" {
		msg := strings.TrimSpace(errObj.Message)
		if msg == "" {
			msg = trimSnippet(string(raw), 240)
		}
		return &aliAPIError{
			StatusCode: resp.StatusCode,
			Code:       strings.TrimSpace(errObj.Code),
			Message:    redactSecrets(msg, c.accessKeySecret),
		}
	}

	if dst != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, dst); err != nil {
			return fmt.Errorf("parse aliyun %s response: %w", action, err)
		}
	}
	return nil
}

type aliDescribeDomainsResp struct {
	TotalCount int `json:"TotalCount"`
	PageNumber int `json:"PageNumber"`
	PageSize   int `json:"PageSize"`
	Domains    struct {
		Domain []struct {
			DomainID   string `json:"DomainId"`
			DomainName string `json:"DomainName"`
			AliDomain  bool   `json:"AliDomain"`
			DNSServers struct {
				DNSServer []string `json:"DnsServer"`
			} `json:"DnsServers"`
		} `json:"Domain"`
	} `json:"Domains"`
}

type aliQueryDomainListResp struct {
	TotalItemNum int `json:"TotalItemNum"`
	CurrentPage  int `json:"CurrentPageNum"`
	TotalPageNum int `json:"TotalPageNum"`
	Data         struct {
		Domain []struct {
			DomainName           string `json:"DomainName"`
			DomainStatus         string `json:"DomainStatus"`
			RegistrationDate     string `json:"RegistrationDate"`
			RegistrationDateLong int64  `json:"RegistrationDateLong"`
			ExpirationDate       string `json:"ExpirationDate"`
			ExpirationDateLong   int64  `json:"ExpirationDateLong"`
		} `json:"Domain"`
	} `json:"Data"`
}

// VerifyCredentials checks Alidns DescribeDomains and best-effort Domain API QueryDomainList.
func (c *AliyunClient) VerifyCredentials(ctx context.Context) VerifyResult {
	start := time.Now()
	var dnsResp aliDescribeDomainsResp
	err := c.doRPC(ctx, c.dnsBaseURL(), aliyunDNSAPIVersion, "DescribeDomains", map[string]string{
		"PageNumber": "1",
		"PageSize":   "1",
	}, &dnsResp)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		return VerifyResult{
			OK:        false,
			LatencyMs: latencyMs,
			Message:   redactSecrets(err.Error(), c.accessKeySecret),
		}
	}

	var domResp aliQueryDomainListResp
	domErr := c.doRPC(ctx, c.domainBaseURL(), aliyunDomainAPIVersion, "QueryDomainList", map[string]string{
		"PageNum":  "1",
		"PageSize": "1",
	}, &domResp)
	domainAPIOK := domErr == nil

	msg := fmt.Sprintf("阿里云 DNS 已连通（%d 个域名，到期查询已就绪，%dms）", dnsResp.TotalCount, latencyMs)
	if !domainAPIOK {
		msg = fmt.Sprintf("阿里云 DNS 已连通（%d 个域名，%dms）；未授域名到期只读权限", dnsResp.TotalCount, latencyMs)
	}
	return VerifyResult{
		OK:          true,
		ZoneCount:   dnsResp.TotalCount,
		DomainAPIOK: domainAPIOK,
		LatencyMs:   latencyMs,
		Message:     msg,
	}
}

// ListZones fetches all Alidns domains and enriches matching domains with
// registration/expiration timestamps from Aliyun Domain API (best-effort).
func (c *AliyunClient) ListZones(ctx context.Context) (ListZonesResult, error) {
	out := ListZonesResult{
		Zones:    []ZoneInfo{},
		Warnings: []string{},
	}

	const pageSize = 100
	const maxPages = 50
	zoneIdxByDomain := make(map[string]int)

	for page := 1; page <= maxPages; page++ {
		var resp aliDescribeDomainsResp
		if err := c.doRPC(ctx, c.dnsBaseURL(), aliyunDNSAPIVersion, "DescribeDomains", map[string]string{
			"PageNumber": strconv.Itoa(page),
			"PageSize":   strconv.Itoa(pageSize),
		}, &resp); err != nil {
			return out, err
		}

		items := resp.Domains.Domain
		for _, d := range items {
			domain := strings.ToLower(strings.TrimSpace(d.DomainName))
			if domain == "" {
				continue
			}
			ns := make([]string, 0, len(d.DNSServers.DNSServer))
			for _, s := range d.DNSServers.DNSServer {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					ns = append(ns, trimmed)
				}
			}
			registrar := "阿里云 DNS"
			if d.AliDomain {
				registrar = "阿里云（万网）"
			}
			zoneIdxByDomain[domain] = len(out.Zones)
			out.Zones = append(out.Zones, ZoneInfo{
				Provider:    ProviderAliyun,
				ZoneID:      strings.TrimSpace(d.DomainID),
				Domain:      domain,
				Registrar:   registrar,
				Status:      "active",
				Nameservers: ns,
			})
		}

		if len(items) == 0 || len(out.Zones) >= resp.TotalCount || len(items) < pageSize {
			break
		}
	}

	// Best-effort enrichment from Aliyun Domain API (registration/expiry dates & registrar status).
	for page := 1; page <= maxPages; page++ {
		var domResp aliQueryDomainListResp
		err := c.doRPC(ctx, c.domainBaseURL(), aliyunDomainAPIVersion, "QueryDomainList", map[string]string{
			"PageNum":  strconv.Itoa(page),
			"PageSize": strconv.Itoa(pageSize),
		}, &domResp)
		if err != nil {
			if c.isPermissionError(err) {
				out.Warnings = append(out.Warnings, "阿里云域名到期查询未授权（RAM 需 AliyunDomainReadOnlyAccess），已仅同步云解析 DNS 列表")
			} else {
				out.Warnings = append(out.Warnings, fmt.Sprintf("阿里云域名到期列表查询失败（已保留 DNS 列表）：%v", err))
			}
			break
		}

		items := domResp.Data.Domain
		for _, d := range items {
			domain := strings.ToLower(strings.TrimSpace(d.DomainName))
			idx, exists := zoneIdxByDomain[domain]
			if !exists {
				continue
			}
			z := &out.Zones[idx]
			z.Registrar = "阿里云（万网）"
			if t, ok := parseAliyunTimestamp(d.RegistrationDateLong, d.RegistrationDate); ok {
				z.RegisteredAt = &t
			}
			if t, ok := parseAliyunTimestamp(d.ExpirationDateLong, d.ExpirationDate); ok {
				z.ExpiresAt = &t
			}
			switch strings.TrimSpace(d.DomainStatus) {
			case "1":
				z.Status = "expiring"
			case "2":
				z.Status = "redemption"
			case "3":
				z.Status = "active"
			}
		}

		if len(items) == 0 || (domResp.TotalPageNum > 0 && page >= domResp.TotalPageNum) || len(items) < pageSize {
			break
		}
	}

	return out, nil
}

func parseAliyunTimestamp(epochMs int64, rawStr string) (time.Time, bool) {
	if epochMs > 0 {
		return time.UnixMilli(epochMs).UTC(), true
	}
	return parseFlexibleTime(rawStr)
}

type aliDescribeRecordsResp struct {
	TotalCount    int `json:"TotalCount"`
	PageNumber    int `json:"PageNumber"`
	PageSize      int `json:"PageSize"`
	DomainRecords struct {
		Record []struct {
			RecordID        string `json:"RecordId"`
			DomainName      string `json:"DomainName"`
			RR              string `json:"RR"`
			Type            string `json:"Type"`
			Value           string `json:"Value"`
			TTL             int    `json:"TTL"`
			Priority        int    `json:"Priority"`
			Line            string `json:"Line"`
			Status          string `json:"Status"`
			Remark          string `json:"Remark"`
			UpdateTimestamp int64  `json:"UpdateTimestamp"`
		} `json:"Record"`
	} `json:"DomainRecords"`
}

// ListRecords fetches all Alidns records for a domain across pages.
func (c *AliyunClient) ListRecords(ctx context.Context, zoneID, domain string) ([]DNSRecord, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return nil, fmt.Errorf("%w: aliyun domain is required", ErrInvalidInput)
	}

	const pageSize = 100
	const maxPages = 100
	records := []DNSRecord{}
	for page := 1; page <= maxPages; page++ {
		var resp aliDescribeRecordsResp
		if err := c.doRPC(ctx, c.dnsBaseURL(), aliyunDNSAPIVersion, "DescribeDomainRecords", map[string]string{
			"DomainName": domain,
			"PageNumber": strconv.Itoa(page),
			"PageSize":   strconv.Itoa(pageSize),
		}, &resp); err != nil {
			return nil, err
		}

		items := resp.DomainRecords.Record
		for _, r := range items {
			rr := strings.TrimSpace(r.RR)
			if rr == "" {
				rr = "@"
			}
			recType := strings.ToUpper(strings.TrimSpace(r.Type))
			st := "active"
			if strings.EqualFold(strings.TrimSpace(r.Status), "DISABLE") {
				st = "paused"
			}
			rec := DNSRecord{
				Provider:         ProviderAliyun,
				ZoneID:           strings.TrimSpace(zoneID),
				Domain:           domain,
				ProviderRecordID: strings.TrimSpace(r.RecordID),
				FQDN:             BuildFQDN(rr, domain),
				RR:               rr,
				Type:             recType,
				Content:          strings.TrimSpace(r.Value),
				TTL:              r.TTL,
				Line:             strings.TrimSpace(r.Line),
				Status:           st,
				Remark:           strings.TrimSpace(r.Remark),
			}
			if r.Priority > 0 || recType == "MX" {
				rec.Priority = intPtr(r.Priority)
			}
			if r.UpdateTimestamp > 0 {
				t := time.UnixMilli(r.UpdateTimestamp).UTC()
				rec.UpdatedAt = &t
			}
			records = append(records, rec)
		}

		if len(items) == 0 || len(records) >= resp.TotalCount || len(items) < pageSize {
			break
		}
	}
	return records, nil
}

// CreateRecord adds a new DNS record via Alidns AddDomainRecord.
func (c *AliyunClient) CreateRecord(ctx context.Context, in UpsertRecordInput) (DNSRecord, error) {
	domain := strings.ToLower(strings.TrimSpace(in.Domain))
	if domain == "" {
		return DNSRecord{}, fmt.Errorf("%w: aliyun domain is required", ErrInvalidInput)
	}
	recType, err := NormalizeRecordType(in.Type)
	if err != nil {
		return DNSRecord{}, err
	}
	value := strings.TrimSpace(in.Content)
	if value == "" {
		return DNSRecord{}, fmt.Errorf("%w: record content is required", ErrInvalidInput)
	}
	rr := ComputeRR(in.RR, domain)
	ttl := in.TTL
	if ttl <= 0 {
		ttl = 600
	}

	extra := map[string]string{
		"DomainName": domain,
		"RR":         rr,
		"Type":       recType,
		"Value":      value,
		"TTL":        strconv.Itoa(ttl),
	}
	if in.Priority != nil {
		extra["Priority"] = strconv.Itoa(*in.Priority)
	}
	if line := strings.TrimSpace(in.Line); line != "" {
		extra["Line"] = line
	}

	var resp struct {
		RecordID string `json:"RecordId"`
	}
	if err := c.doRPC(ctx, c.dnsBaseURL(), aliyunDNSAPIVersion, "AddDomainRecord", extra, &resp); err != nil {
		return DNSRecord{}, err
	}

	remark := strings.TrimSpace(in.Remark)
	if remark != "" && resp.RecordID != "" {
		_ = c.doRPC(ctx, c.dnsBaseURL(), aliyunDNSAPIVersion, "UpdateDomainRecordRemark", map[string]string{
			"RecordId": resp.RecordID,
			"Remark":   remark,
		}, nil)
	}

	now := c.now()
	return DNSRecord{
		Provider:         ProviderAliyun,
		ZoneID:           strings.TrimSpace(in.ZoneID),
		Domain:           domain,
		ProviderRecordID: strings.TrimSpace(resp.RecordID),
		FQDN:             BuildFQDN(rr, domain),
		RR:               rr,
		Type:             recType,
		Content:          value,
		TTL:              ttl,
		Priority:         in.Priority,
		Line:             strings.TrimSpace(in.Line),
		Status:           "active",
		Remark:           remark,
		UpdatedAt:        &now,
	}, nil
}

// UpdateRecord updates an existing DNS record via Alidns UpdateDomainRecord.
func (c *AliyunClient) UpdateRecord(ctx context.Context, zoneID, domain, recordID string, in UpsertRecordInput) (DNSRecord, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	recordID = strings.TrimSpace(recordID)
	if domain == "" || recordID == "" {
		return DNSRecord{}, fmt.Errorf("%w: domain and recordID are required", ErrInvalidInput)
	}
	recType, err := NormalizeRecordType(in.Type)
	if err != nil {
		return DNSRecord{}, err
	}
	value := strings.TrimSpace(in.Content)
	if value == "" {
		return DNSRecord{}, fmt.Errorf("%w: record content is required", ErrInvalidInput)
	}
	rr := ComputeRR(in.RR, domain)
	ttl := in.TTL
	if ttl <= 0 {
		ttl = 600
	}

	extra := map[string]string{
		"RecordId": recordID,
		"RR":       rr,
		"Type":     recType,
		"Value":    value,
		"TTL":      strconv.Itoa(ttl),
	}
	if in.Priority != nil {
		extra["Priority"] = strconv.Itoa(*in.Priority)
	}
	if line := strings.TrimSpace(in.Line); line != "" {
		extra["Line"] = line
	}

	if err := c.doRPC(ctx, c.dnsBaseURL(), aliyunDNSAPIVersion, "UpdateDomainRecord", extra, nil); err != nil {
		return DNSRecord{}, err
	}

	remark := strings.TrimSpace(in.Remark)
	if remark != "" {
		_ = c.doRPC(ctx, c.dnsBaseURL(), aliyunDNSAPIVersion, "UpdateDomainRecordRemark", map[string]string{
			"RecordId": recordID,
			"Remark":   remark,
		}, nil)
	}

	now := c.now()
	return DNSRecord{
		Provider:         ProviderAliyun,
		ZoneID:           strings.TrimSpace(zoneID),
		Domain:           domain,
		ProviderRecordID: recordID,
		FQDN:             BuildFQDN(rr, domain),
		RR:               rr,
		Type:             recType,
		Content:          value,
		TTL:              ttl,
		Priority:         in.Priority,
		Line:             strings.TrimSpace(in.Line),
		Status:           "active",
		Remark:           remark,
		UpdatedAt:        &now,
	}, nil
}

// DeleteRecord removes an Alidns record via DeleteDomainRecord.
func (c *AliyunClient) DeleteRecord(ctx context.Context, _, _ string, recordID string) error {
	recordID = strings.TrimSpace(recordID)
	if recordID == "" {
		return fmt.Errorf("%w: recordID is required", ErrInvalidInput)
	}
	return c.doRPC(ctx, c.dnsBaseURL(), aliyunDNSAPIVersion, "DeleteDomainRecord", map[string]string{
		"RecordId": recordID,
	}, nil)
}
