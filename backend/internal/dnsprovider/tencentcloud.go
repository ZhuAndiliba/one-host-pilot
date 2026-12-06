package dnsprovider

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultTencentCloudBaseURL = "https://dnspod.tencentcloudapi.com"
	tencentCloudDNSService     = "dnspod"
	tencentCloudDNSVersion     = "2021-03-23"
	tencentCloudContentType    = "application/json; charset=utf-8"
)

// TencentCloudClient implements Provider against Tencent Cloud DNSPod API 3.0
// (dnspod.tencentcloudapi.com, 2021-03-23) using TC3-HMAC-SHA256 signatures.
type TencentCloudClient struct {
	BaseURL    string
	secretID   string
	secretKey  string
	httpClient *http.Client
	Clock      func() time.Time
}

// NewTencentCloudClient creates a Tencent Cloud DNSPod API 3.0 client backed
// by the shared bounded HTTP transport.
func NewTencentCloudClient(secretID, secretKey string) (*TencentCloudClient, error) {
	sid := strings.TrimSpace(secretID)
	skey := strings.TrimSpace(secretKey)
	if sid == "" || skey == "" {
		return nil, fmt.Errorf("%w: tencentcloud secretId and secretKey are required", ErrInvalidInput)
	}
	return &TencentCloudClient{
		BaseURL:    DefaultTencentCloudBaseURL,
		secretID:   sid,
		secretKey:  skey,
		httpClient: newHTTPClient(DefaultRequestTimeout),
		Clock:      time.Now,
	}, nil
}

func (c *TencentCloudClient) Kind() ProviderKind {
	return ProviderTencentCloud
}

func (c *TencentCloudClient) baseURL() string {
	b := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if b == "" {
		return DefaultTencentCloudBaseURL
	}
	return b
}

func (c *TencentCloudClient) now() time.Time {
	if c.Clock != nil {
		return c.Clock().UTC()
	}
	return time.Now().UTC()
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256Bytes(key []byte, msg string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(msg))
	return mac.Sum(nil)
}

// SignTencentCloudTC3 computes the TC3-HMAC-SHA256 Authorization header value
// and hex signature for a Tencent Cloud API 3.0 POST JSON request.
func SignTencentCloudTC3(
	secretID, secretKey, service, host, action, contentType string,
	payload []byte,
	timestamp int64,
) (authorization string, signature string) {
	normCT := strings.ToLower(strings.TrimSpace(contentType))
	normHost := strings.ToLower(strings.TrimSpace(host))
	normAction := strings.ToLower(strings.TrimSpace(action))

	canonicalHeaders := fmt.Sprintf("content-type:%s\nhost:%s\nx-tc-action:%s\n", normCT, normHost, normAction)
	const signedHeaders = "content-type;host;x-tc-action"
	hashedPayload := sha256Hex(payload)

	canonicalRequest := strings.Join([]string{
		http.MethodPost,
		"/",
		"",
		canonicalHeaders,
		signedHeaders,
		hashedPayload,
	}, "\n")

	date := time.Unix(timestamp, 0).UTC().Format("2006-01-02")
	credentialScope := fmt.Sprintf("%s/%s/tc3_request", date, service)
	stringToSign := fmt.Sprintf("TC3-HMAC-SHA256\n%d\n%s\n%s",
		timestamp,
		credentialScope,
		sha256Hex([]byte(canonicalRequest)),
	)

	secretDate := hmacSHA256Bytes([]byte("TC3"+secretKey), date)
	secretService := hmacSHA256Bytes(secretDate, service)
	secretSigning := hmacSHA256Bytes(secretService, "tc3_request")
	signature = hex.EncodeToString(hmacSHA256Bytes(secretSigning, stringToSign))
	authorization = fmt.Sprintf(
		"TC3-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		secretID,
		credentialScope,
		signedHeaders,
		signature,
	)
	return authorization, signature
}

type tcAPIError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *tcAPIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("%s: tencentcloud %s: %s", ErrProviderAPI.Error(), e.Code, e.Message)
	}
	return fmt.Sprintf("%s: tencentcloud http %d: %s", ErrProviderAPI.Error(), e.StatusCode, e.Message)
}

func (e *tcAPIError) Unwrap() error {
	return ErrProviderAPI
}

func isTCErrorCode(err error, code string) bool {
	var te *tcAPIError
	if !errors.As(err, &te) {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(te.Code), code)
}

func (c *TencentCloudClient) doTC3(ctx context.Context, action string, reqBody any, dst any) error {
	var payload []byte
	if reqBody == nil {
		payload = []byte("{}")
	} else {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("marshal tencentcloud %s request: %w", action, err)
		}
		payload = raw
	}

	endpoint := c.baseURL() + "/"
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return fmt.Errorf("parse tencentcloud endpoint: %s", redactSecrets(err.Error(), c.secretKey, c.secretID))
	}
	host := parsed.Host
	ts := c.now().Unix()
	auth, _ := SignTencentCloudTC3(
		c.secretID,
		c.secretKey,
		tencentCloudDNSService,
		host,
		action,
		tencentCloudContentType,
		payload,
		ts,
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build tencentcloud %s request: %s", action, redactSecrets(err.Error(), c.secretKey, c.secretID))
	}
	req.Host = host
	req.Header.Set("Content-Type", tencentCloudContentType)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-TC-Action", action)
	req.Header.Set("X-TC-Version", tencentCloudDNSVersion)
	req.Header.Set("X-TC-Timestamp", strconv.FormatInt(ts, 10))
	req.Header.Set("Authorization", auth)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request tencentcloud %s: %s", action, redactSecrets(err.Error(), c.secretKey, c.secretID))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("read tencentcloud %s response: %s", action, redactSecrets(err.Error(), c.secretKey, c.secretID))
	}

	var envelope struct {
		Response json.RawMessage `json:"Response"`
	}
	if jsonErr := json.Unmarshal(rawResp, &envelope); jsonErr != nil || len(envelope.Response) == 0 {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return &tcAPIError{
				StatusCode: resp.StatusCode,
				Message:    redactSecrets(trimSnippet(string(rawResp), 240), c.secretKey, c.secretID),
			}
		}
		if jsonErr != nil {
			return fmt.Errorf("parse tencentcloud %s response: %w", action, jsonErr)
		}
		return fmt.Errorf("parse tencentcloud %s response: empty Response envelope", action)
	}

	var errWrap struct {
		Error *struct {
			Code    string `json:"Code"`
			Message string `json:"Message"`
		} `json:"Error"`
	}
	_ = json.Unmarshal(envelope.Response, &errWrap)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || (errWrap.Error != nil && strings.TrimSpace(errWrap.Error.Code) != "") {
		code := ""
		msg := ""
		if errWrap.Error != nil {
			code = strings.TrimSpace(errWrap.Error.Code)
			msg = strings.TrimSpace(errWrap.Error.Message)
		}
		if msg == "" {
			msg = trimSnippet(string(rawResp), 240)
		}
		return &tcAPIError{
			StatusCode: resp.StatusCode,
			Code:       code,
			Message:    redactSecrets(msg, c.secretKey, c.secretID),
		}
	}

	if dst != nil {
		if err := json.Unmarshal(envelope.Response, dst); err != nil {
			return fmt.Errorf("decode tencentcloud %s response: %w", action, err)
		}
	}
	return nil
}

type tcDomainCountInfo struct {
	DomainTotal int `json:"DomainTotal"`
	AllTotal    int `json:"AllTotal"`
}

type tcDomainItem struct {
	DomainID     uint64   `json:"DomainId"`
	Name         string   `json:"Name"`
	Status       string   `json:"Status"`
	EffectiveDNS []string `json:"EffectiveDNS"`
}

type tcDescribeDomainListResp struct {
	DomainCountInfo tcDomainCountInfo `json:"DomainCountInfo"`
	DomainList      []tcDomainItem    `json:"DomainList"`
}

// VerifyCredentials checks Tencent Cloud DNSPod API 3.0 connectivity via DescribeDomainList.
func (c *TencentCloudClient) VerifyCredentials(ctx context.Context) VerifyResult {
	start := time.Now()
	var resp tcDescribeDomainListResp
	err := c.doTC3(ctx, "DescribeDomainList", map[string]any{
		"Offset": 0,
		"Limit":  1,
	}, &resp)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		if isTCErrorCode(err, "ResourceNotFound.NoDataOfDomain") {
			return VerifyResult{
				OK:        true,
				ZoneCount: 0,
				LatencyMs: latencyMs,
				Message:   fmt.Sprintf("腾讯云 DNS 已连通（0 个域名，%dms）", latencyMs),
			}
		}
		return VerifyResult{
			OK:        false,
			LatencyMs: latencyMs,
			Message:   redactSecrets(err.Error(), c.secretKey, c.secretID),
		}
	}

	total := resp.DomainCountInfo.DomainTotal
	if total == 0 {
		total = resp.DomainCountInfo.AllTotal
	}
	if total == 0 {
		total = len(resp.DomainList)
	}
	return VerifyResult{
		OK:        true,
		ZoneCount: total,
		LatencyMs: latencyMs,
		Message:   fmt.Sprintf("腾讯云 DNS 已连通（%d 个域名，%dms）", total, latencyMs),
	}
}

func normalizeDNSPodDomainStatus(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "ENABLE", "":
		return "active"
	case "PAUSE":
		return "paused"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

// ListZones fetches all Tencent Cloud DNSPod domains across pages.
// Fields unavailable from the DNSPod DNS API (registration/expiry dates,
// auto-renew, DNSSEC) remain strictly nil (honest missing data).
func (c *TencentCloudClient) ListZones(ctx context.Context) (ListZonesResult, error) {
	out := ListZonesResult{
		Zones:    []ZoneInfo{},
		Warnings: []string{},
	}

	const pageLimit = 100
	const maxPages = 50
	offset := 0

	for page := 0; page < maxPages; page++ {
		var resp tcDescribeDomainListResp
		err := c.doTC3(ctx, "DescribeDomainList", map[string]any{
			"Offset": offset,
			"Limit":  pageLimit,
		}, &resp)
		if err != nil {
			if isTCErrorCode(err, "ResourceNotFound.NoDataOfDomain") {
				break
			}
			return out, err
		}

		items := resp.DomainList
		for _, d := range items {
			domain := strings.ToLower(strings.TrimSpace(d.Name))
			if domain == "" {
				continue
			}
			ns := make([]string, 0, len(d.EffectiveDNS))
			for _, item := range d.EffectiveDNS {
				if trimmed := strings.TrimSuffix(strings.TrimSpace(item), "."); trimmed != "" {
					ns = append(ns, trimmed)
				}
			}
			zoneID := ""
			if d.DomainID > 0 {
				zoneID = strconv.FormatUint(d.DomainID, 10)
			}
			out.Zones = append(out.Zones, ZoneInfo{
				Provider:    ProviderTencentCloud,
				ZoneID:      zoneID,
				Domain:      domain,
				Registrar:   "腾讯云 DNS",
				Status:      normalizeDNSPodDomainStatus(d.Status),
				Nameservers: ns,
			})
		}

		if len(items) == 0 {
			break
		}
		offset += len(items)
		total := resp.DomainCountInfo.DomainTotal
		if total == 0 {
			total = resp.DomainCountInfo.AllTotal
		}
		if (total > 0 && offset >= total) || (total == 0 && len(items) < pageLimit) {
			break
		}
	}

	return out, nil
}

func normalizeDNSPodLine(raw string) string {
	line := strings.TrimSpace(raw)
	if line == "" || strings.EqualFold(line, "default") {
		return "默认"
	}
	return line
}

func parsePositiveUint64(raw string) (uint64, bool) {
	v, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil || v == 0 {
		return 0, false
	}
	return v, true
}

type tcRecordCountInfo struct {
	SubdomainCount int `json:"SubdomainCount"`
	ListCount      int `json:"ListCount"`
	TotalCount     int `json:"TotalCount"`
}

type tcRecordItem struct {
	RecordID  uint64 `json:"RecordId"`
	Name      string `json:"Name"`
	Type      string `json:"Type"`
	Value     string `json:"Value"`
	TTL       int    `json:"TTL"`
	MX        int    `json:"MX"`
	Line      string `json:"Line"`
	Status    string `json:"Status"`
	Remark    string `json:"Remark"`
	UpdatedOn string `json:"UpdatedOn"`
}

type tcDescribeRecordListResp struct {
	RecordCountInfo tcRecordCountInfo `json:"RecordCountInfo"`
	RecordList      []tcRecordItem    `json:"RecordList"`
}

// ListRecords fetches all DNSPod DNS records for a domain across pages.
func (c *TencentCloudClient) ListRecords(ctx context.Context, zoneID, domain string) ([]DNSRecord, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return nil, fmt.Errorf("%w: tencentcloud domain is required", ErrInvalidInput)
	}

	const pageLimit = 100
	const maxPages = 100
	records := []DNSRecord{}
	offset := 0

	for page := 0; page < maxPages; page++ {
		reqBody := map[string]any{
			"Domain": domain,
			"Offset": offset,
			"Limit":  pageLimit,
		}
		if domID, ok := parsePositiveUint64(zoneID); ok {
			reqBody["DomainId"] = domID
		}

		var resp tcDescribeRecordListResp
		err := c.doTC3(ctx, "DescribeRecordList", reqBody, &resp)
		if err != nil {
			if isTCErrorCode(err, "ResourceNotFound.NoDataOfRecord") {
				break
			}
			return nil, err
		}

		items := resp.RecordList
		for _, r := range items {
			rr := strings.TrimSpace(r.Name)
			if rr == "" {
				rr = "@"
			}
			recType := strings.ToUpper(strings.TrimSpace(r.Type))
			st := "active"
			if strings.EqualFold(strings.TrimSpace(r.Status), "DISABLE") {
				st = "paused"
			}
			rec := DNSRecord{
				Provider:         ProviderTencentCloud,
				ZoneID:           strings.TrimSpace(zoneID),
				Domain:           domain,
				ProviderRecordID: strconv.FormatUint(r.RecordID, 10),
				FQDN:             BuildFQDN(rr, domain),
				RR:               rr,
				Type:             recType,
				Content:          strings.TrimSpace(r.Value),
				TTL:              r.TTL,
				Line:             strings.TrimSpace(r.Line),
				Status:           st,
				Remark:           strings.TrimSpace(r.Remark),
			}
			if r.MX > 0 || recType == "MX" {
				rec.Priority = intPtr(r.MX)
			}
			if t, ok := parseFlexibleTime(r.UpdatedOn); ok {
				rec.UpdatedAt = &t
			}
			records = append(records, rec)
		}

		if len(items) == 0 {
			break
		}
		offset += len(items)
		total := resp.RecordCountInfo.TotalCount
		if (total > 0 && offset >= total) || (total == 0 && len(items) < pageLimit) {
			break
		}
	}

	return records, nil
}

type normalizedDNSPodUpsert struct {
	zoneID     string
	domain     string
	rr         string
	recType    string
	value      string
	ttl        int
	line       string
	remark     string
	mxPriority *int
}

func prepareDNSPodUpsert(zoneID, domain string, in UpsertRecordInput) (normalizedDNSPodUpsert, error) {
	recType, err := NormalizeRecordType(in.Type)
	if err != nil {
		return normalizedDNSPodUpsert{}, err
	}
	value := strings.TrimSpace(in.Content)
	if value == "" {
		return normalizedDNSPodUpsert{}, fmt.Errorf("%w: record content is required", ErrInvalidInput)
	}
	ttl := in.TTL
	if ttl <= 0 {
		ttl = 600
	}
	var mxPriority *int
	if recType == "MX" {
		if in.Priority != nil {
			mxPriority = intPtr(*in.Priority)
		} else {
			mxPriority = intPtr(10)
		}
	}
	return normalizedDNSPodUpsert{
		zoneID:     strings.TrimSpace(zoneID),
		domain:     domain,
		rr:         ComputeRR(in.RR, domain),
		recType:    recType,
		value:      value,
		ttl:        ttl,
		line:       normalizeDNSPodLine(in.Line),
		remark:     strings.TrimSpace(in.Remark),
		mxPriority: mxPriority,
	}, nil
}

func (u normalizedDNSPodUpsert) toDNSRecord(provider ProviderKind, recordID string, now time.Time) DNSRecord {
	return DNSRecord{
		Provider:         provider,
		ZoneID:           u.zoneID,
		Domain:           u.domain,
		ProviderRecordID: recordID,
		FQDN:             BuildFQDN(u.rr, u.domain),
		RR:               u.rr,
		Type:             u.recType,
		Content:          u.value,
		TTL:              u.ttl,
		Priority:         u.mxPriority,
		Line:             u.line,
		Status:           "active",
		Remark:           u.remark,
		UpdatedAt:        &now,
	}
}

func buildTCUpsertBody(u normalizedDNSPodUpsert, includeEmptyRemark bool) map[string]any {
	reqBody := map[string]any{
		"Domain":     u.domain,
		"SubDomain":  u.rr,
		"RecordType": u.recType,
		"RecordLine": u.line,
		"Value":      u.value,
		"TTL":        u.ttl,
	}
	if domID, ok := parsePositiveUint64(u.zoneID); ok {
		reqBody["DomainId"] = domID
	}
	if u.mxPriority != nil {
		reqBody["MX"] = *u.mxPriority
	}
	if includeEmptyRemark || u.remark != "" {
		reqBody["Remark"] = u.remark
	}
	return reqBody
}

// CreateRecord creates a DNS record via Tencent Cloud DNSPod CreateRecord.
func (c *TencentCloudClient) CreateRecord(ctx context.Context, in UpsertRecordInput) (DNSRecord, error) {
	domain := strings.ToLower(strings.TrimSpace(in.Domain))
	if domain == "" {
		return DNSRecord{}, fmt.Errorf("%w: tencentcloud domain is required", ErrInvalidInput)
	}
	u, err := prepareDNSPodUpsert(in.ZoneID, domain, in)
	if err != nil {
		return DNSRecord{}, err
	}

	var resp struct {
		RecordID uint64 `json:"RecordId"`
	}
	if err := c.doTC3(ctx, "CreateRecord", buildTCUpsertBody(u, false), &resp); err != nil {
		return DNSRecord{}, err
	}
	return u.toDNSRecord(ProviderTencentCloud, strconv.FormatUint(resp.RecordID, 10), c.now()), nil
}

// UpdateRecord updates a DNS record via Tencent Cloud DNSPod ModifyRecord.
func (c *TencentCloudClient) UpdateRecord(ctx context.Context, zoneID, domain, recordID string, in UpsertRecordInput) (DNSRecord, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	recIDUint, ok := parsePositiveUint64(recordID)
	if domain == "" || !ok {
		return DNSRecord{}, fmt.Errorf("%w: domain and numeric recordID are required", ErrInvalidInput)
	}
	u, err := prepareDNSPodUpsert(zoneID, domain, in)
	if err != nil {
		return DNSRecord{}, err
	}

	reqBody := buildTCUpsertBody(u, true)
	reqBody["RecordId"] = recIDUint

	var resp struct {
		RecordID uint64 `json:"RecordId"`
	}
	if err := c.doTC3(ctx, "ModifyRecord", reqBody, &resp); err != nil {
		return DNSRecord{}, err
	}

	outID := strconv.FormatUint(recIDUint, 10)
	if resp.RecordID > 0 {
		outID = strconv.FormatUint(resp.RecordID, 10)
	}
	return u.toDNSRecord(ProviderTencentCloud, outID, c.now()), nil
}

// DeleteRecord removes a DNS record via Tencent Cloud DNSPod DeleteRecord.
func (c *TencentCloudClient) DeleteRecord(ctx context.Context, zoneID, domain, recordID string) error {
	domain = strings.ToLower(strings.TrimSpace(domain))
	recIDUint, ok := parsePositiveUint64(recordID)
	if domain == "" || !ok {
		return fmt.Errorf("%w: domain and numeric recordID are required", ErrInvalidInput)
	}
	reqBody := map[string]any{
		"Domain":   domain,
		"RecordId": recIDUint,
	}
	if domID, ok := parsePositiveUint64(zoneID); ok {
		reqBody["DomainId"] = domID
	}
	return c.doTC3(ctx, "DeleteRecord", reqBody, nil)
}
