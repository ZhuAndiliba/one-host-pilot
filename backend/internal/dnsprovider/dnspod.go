package dnsprovider

import (
	"context"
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
	DefaultDNSPodBaseURL = "https://dnsapi.cn"
	dnspodUserAgent      = "OneHostPilot/1.0 (ohp-dns@localhost)"
	dnspodCodeSuccess    = "1"
	dnspodCodeNoDomains  = "9"
	dnspodCodeNoRecords  = "10"
)

// DNSPodClient implements Provider against the legacy DNSPod Token API
// (dnsapi.cn) using form-encoded POST requests with login_token=ID,Token.
type DNSPodClient struct {
	BaseURL    string
	tokenID    string
	token      string
	httpClient *http.Client
	Clock      func() time.Time
}

// NewDNSPodClient creates a legacy DNSPod Token client backed by the shared
// bounded HTTP transport.
func NewDNSPodClient(tokenID, token string) (*DNSPodClient, error) {
	id := strings.TrimSpace(tokenID)
	tok := strings.TrimSpace(token)
	if id == "" || tok == "" {
		return nil, fmt.Errorf("%w: dnspod tokenId and token are required", ErrInvalidInput)
	}
	return &DNSPodClient{
		BaseURL:    DefaultDNSPodBaseURL,
		tokenID:    id,
		token:      tok,
		httpClient: newHTTPClient(DefaultRequestTimeout),
		Clock:      time.Now,
	}, nil
}

func (c *DNSPodClient) Kind() ProviderKind {
	return ProviderDNSPod
}

func (c *DNSPodClient) baseURL() string {
	b := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if b == "" {
		return DefaultDNSPodBaseURL
	}
	return b
}

func (c *DNSPodClient) now() time.Time {
	if c.Clock != nil {
		return c.Clock().UTC()
	}
	return time.Now().UTC()
}

func (c *DNSPodClient) loginToken() string {
	return c.tokenID + "," + c.token
}

// flexString unmarshals JSON string or numeric values into a Go string,
// handling legacy DNSPod's inconsistent string-vs-number JSON fields.
type flexString string

func (f *flexString) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = ""
		return nil
	}
	if len(trimmed) >= 2 && trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*f = flexString(s)
		return nil
	}
	*f = flexString(trimmed)
	return nil
}

// flexInt unmarshals JSON integers represented as either numbers or quoted strings.
type flexInt int

func (f *flexInt) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" || trimmed == `""` {
		*f = 0
		return nil
	}
	if len(trimmed) >= 2 && trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*f = 0
			return nil
		}
		v, err := strconv.Atoi(s)
		if err != nil {
			return err
		}
		*f = flexInt(v)
		return nil
	}
	var v int
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*f = flexInt(v)
	return nil
}

type dnspodAPIError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *dnspodAPIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("%s: dnspod code %s: %s", ErrProviderAPI.Error(), e.Code, e.Message)
	}
	return fmt.Sprintf("%s: dnspod http %d: %s", ErrProviderAPI.Error(), e.StatusCode, e.Message)
}

func (e *dnspodAPIError) Unwrap() error {
	return ErrProviderAPI
}

func isDNSPodCode(err error, code string) bool {
	var de *dnspodAPIError
	if !errors.As(err, &de) {
		return false
	}
	return strings.TrimSpace(de.Code) == code
}

func (c *DNSPodClient) doForm(ctx context.Context, action string, params map[string]string, dst any) error {
	form := url.Values{}
	form.Set("login_token", c.loginToken())
	form.Set("format", "json")
	form.Set("lang", "cn")
	for k, v := range params {
		if k != "" {
			form.Set(k, v)
		}
	}

	endpoint := c.baseURL() + "/" + strings.TrimLeft(action, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("build dnspod %s request: %s", action, redactSecrets(err.Error(), c.loginToken(), c.token, c.tokenID))
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", dnspodUserAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request dnspod %s: %s", action, redactSecrets(err.Error(), c.loginToken(), c.token, c.tokenID))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("read dnspod %s response: %s", action, redactSecrets(err.Error(), c.loginToken(), c.token, c.tokenID))
	}

	var statusWrap struct {
		Status struct {
			Code    flexString `json:"code"`
			Message string     `json:"message"`
		} `json:"status"`
	}
	if jsonErr := json.Unmarshal(rawResp, &statusWrap); jsonErr != nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return &dnspodAPIError{
				StatusCode: resp.StatusCode,
				Message:    redactSecrets(trimSnippet(string(rawResp), 240), c.loginToken(), c.token, c.tokenID),
			}
		}
		return fmt.Errorf("parse dnspod %s response: %w", action, jsonErr)
	}

	code := strings.TrimSpace(string(statusWrap.Status.Code))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || code != dnspodCodeSuccess {
		msg := strings.TrimSpace(statusWrap.Status.Message)
		if msg == "" {
			msg = trimSnippet(string(rawResp), 240)
		}
		return &dnspodAPIError{
			StatusCode: resp.StatusCode,
			Code:       code,
			Message:    redactSecrets(msg, c.loginToken(), c.token, c.tokenID),
		}
	}

	if dst != nil {
		if err := json.Unmarshal(rawResp, dst); err != nil {
			return fmt.Errorf("decode dnspod %s response: %w", action, err)
		}
	}
	return nil
}

type dnspodDomainListResp struct {
	Info struct {
		DomainTotal flexInt `json:"domain_total"`
		AllTotal    flexInt `json:"all_total"`
	} `json:"info"`
	Domains []struct {
		ID           flexString `json:"id"`
		Name         string     `json:"name"`
		Status       string     `json:"status"`
		EffectiveDNS []string   `json:"effective_dns"`
		DNSPodNS     []string   `json:"dnspod_ns"`
	} `json:"domains"`
}

// VerifyCredentials checks legacy DNSPod Token validity via POST /Domain.List.
func (c *DNSPodClient) VerifyCredentials(ctx context.Context) VerifyResult {
	start := time.Now()
	var resp dnspodDomainListResp
	err := c.doForm(ctx, "Domain.List", map[string]string{
		"offset": "0",
		"length": "1",
	}, &resp)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		if isDNSPodCode(err, dnspodCodeNoDomains) {
			return VerifyResult{
				OK:        true,
				ZoneCount: 0,
				LatencyMs: latencyMs,
				Message:   fmt.Sprintf("DNSPod Token 已连通（0 个域名，%dms）", latencyMs),
			}
		}
		return VerifyResult{
			OK:        false,
			LatencyMs: latencyMs,
			Message:   redactSecrets(err.Error(), c.loginToken(), c.token, c.tokenID),
		}
	}

	total := int(resp.Info.DomainTotal)
	if total == 0 {
		total = int(resp.Info.AllTotal)
	}
	if total == 0 {
		total = len(resp.Domains)
	}
	return VerifyResult{
		OK:        true,
		ZoneCount: total,
		LatencyMs: latencyMs,
		Message:   fmt.Sprintf("DNSPod Token 已连通（%d 个域名，%dms）", total, latencyMs),
	}
}

type dnspodDomainInfoResp struct {
	Domain struct {
		DNSPodNS     []string `json:"dnspod_ns"`
		EffectiveDNS []string `json:"effective_dns"`
	} `json:"domain"`
}

func cleanNSList(raw ...[]string) []string {
	out := []string{}
	seen := make(map[string]struct{})
	for _, list := range raw {
		for _, item := range list {
			h := strings.TrimSuffix(strings.TrimSpace(item), ".")
			if h == "" {
				continue
			}
			key := strings.ToLower(h)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, h)
		}
	}
	return out
}

// ListZones fetches all legacy DNSPod domains across pages, enriching each
// with best-effort authoritative NS from Domain.Info when not present inline.
// Unavailable registrar fields remain strictly nil (honest missing data).
func (c *DNSPodClient) ListZones(ctx context.Context) (ListZonesResult, error) {
	out := ListZonesResult{
		Zones:    []ZoneInfo{},
		Warnings: []string{},
	}

	const pageLen = 100
	const maxPages = 50
	offset := 0

	for page := 0; page < maxPages; page++ {
		var resp dnspodDomainListResp
		err := c.doForm(ctx, "Domain.List", map[string]string{
			"offset": strconv.Itoa(offset),
			"length": strconv.Itoa(pageLen),
		}, &resp)
		if err != nil {
			if isDNSPodCode(err, dnspodCodeNoDomains) {
				break
			}
			return out, err
		}

		items := resp.Domains
		for _, d := range items {
			domain := strings.ToLower(strings.TrimSpace(d.Name))
			if domain == "" {
				continue
			}
			zoneID := strings.TrimSpace(string(d.ID))
			ns := cleanNSList(d.EffectiveDNS, d.DNSPodNS)
			if len(ns) == 0 && zoneID != "" {
				var infoResp dnspodDomainInfoResp
				if infoErr := c.doForm(ctx, "Domain.Info", map[string]string{
					"domain_id": zoneID,
				}, &infoResp); infoErr == nil {
					ns = cleanNSList(infoResp.Domain.EffectiveDNS, infoResp.Domain.DNSPodNS)
				} else if ctx.Err() != nil {
					return out, ctx.Err()
				}
			}

			out.Zones = append(out.Zones, ZoneInfo{
				Provider:    ProviderDNSPod,
				ZoneID:      zoneID,
				Domain:      domain,
				Registrar:   "DNSPod",
				Status:      normalizeDNSPodDomainStatus(d.Status),
				Nameservers: ns,
			})
		}

		if len(items) == 0 {
			break
		}
		offset += len(items)
		total := int(resp.Info.DomainTotal)
		if total == 0 {
			total = int(resp.Info.AllTotal)
		}
		if (total > 0 && offset >= total) || (total == 0 && len(items) < pageLen) {
			break
		}
	}

	return out, nil
}

func setDNSPodDomainParam(params map[string]string, zoneID, domain string) {
	if zid := strings.TrimSpace(zoneID); zid != "" {
		params["domain_id"] = zid
		return
	}
	params["domain"] = strings.ToLower(strings.TrimSpace(domain))
}

type dnspodRecordListResp struct {
	Info struct {
		RecordTotal flexInt `json:"record_total"`
	} `json:"info"`
	Records []struct {
		ID        flexString `json:"id"`
		Name      string     `json:"name"`
		Type      string     `json:"type"`
		Value     string     `json:"value"`
		TTL       flexInt    `json:"ttl"`
		MX        flexInt    `json:"mx"`
		Line      string     `json:"line"`
		Enabled   flexString `json:"enabled"`
		Status    string     `json:"status"`
		Remark    string     `json:"remark"`
		UpdatedOn string     `json:"updated_on"`
	} `json:"records"`
}

// ListRecords fetches all legacy DNSPod records for a domain across pages.
func (c *DNSPodClient) ListRecords(ctx context.Context, zoneID, domain string) ([]DNSRecord, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	zoneID = strings.TrimSpace(zoneID)
	if domain == "" && zoneID == "" {
		return nil, fmt.Errorf("%w: dnspod zoneID or domain is required", ErrInvalidInput)
	}

	const pageLen = 100
	const maxPages = 100
	records := []DNSRecord{}
	offset := 0

	for page := 0; page < maxPages; page++ {
		params := map[string]string{
			"offset": strconv.Itoa(offset),
			"length": strconv.Itoa(pageLen),
		}
		setDNSPodDomainParam(params, zoneID, domain)

		var resp dnspodRecordListResp
		err := c.doForm(ctx, "Record.List", params, &resp)
		if err != nil {
			if isDNSPodCode(err, dnspodCodeNoRecords) {
				break
			}
			return nil, err
		}

		items := resp.Records
		for _, r := range items {
			rr := strings.TrimSpace(r.Name)
			if rr == "" {
				rr = "@"
			}
			recType := strings.ToUpper(strings.TrimSpace(r.Type))
			st := "active"
			if strings.TrimSpace(string(r.Enabled)) == "0" || strings.EqualFold(strings.TrimSpace(r.Status), "disable") {
				st = "paused"
			}
			rec := DNSRecord{
				Provider:         ProviderDNSPod,
				ZoneID:           zoneID,
				Domain:           domain,
				ProviderRecordID: strings.TrimSpace(string(r.ID)),
				FQDN:             BuildFQDN(rr, domain),
				RR:               rr,
				Type:             recType,
				Content:          strings.TrimSpace(r.Value),
				TTL:              int(r.TTL),
				Line:             strings.TrimSpace(r.Line),
				Status:           st,
				Remark:           strings.TrimSpace(r.Remark),
			}
			if int(r.MX) > 0 || recType == "MX" {
				rec.Priority = intPtr(int(r.MX))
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
		total := int(resp.Info.RecordTotal)
		if (total > 0 && offset >= total) || (total == 0 && len(items) < pageLen) {
			break
		}
	}

	return records, nil
}

func buildDNSPodUpsertForm(u normalizedDNSPodUpsert) map[string]string {
	params := map[string]string{
		"sub_domain":  u.rr,
		"record_type": u.recType,
		"record_line": u.line,
		"value":       u.value,
		"ttl":         strconv.Itoa(u.ttl),
	}
	setDNSPodDomainParam(params, u.zoneID, u.domain)
	if u.mxPriority != nil {
		params["mx"] = strconv.Itoa(*u.mxPriority)
	}
	return params
}

// CreateRecord adds a DNS record via legacy DNSPod POST /Record.Create.
func (c *DNSPodClient) CreateRecord(ctx context.Context, in UpsertRecordInput) (DNSRecord, error) {
	domain := strings.ToLower(strings.TrimSpace(in.Domain))
	zoneID := strings.TrimSpace(in.ZoneID)
	if domain == "" && zoneID == "" {
		return DNSRecord{}, fmt.Errorf("%w: dnspod zoneID or domain is required", ErrInvalidInput)
	}
	u, err := prepareDNSPodUpsert(zoneID, domain, in)
	if err != nil {
		return DNSRecord{}, err
	}

	var resp struct {
		Record struct {
			ID flexString `json:"id"`
		} `json:"record"`
	}
	if err := c.doForm(ctx, "Record.Create", buildDNSPodUpsertForm(u), &resp); err != nil {
		return DNSRecord{}, err
	}

	recID := strings.TrimSpace(string(resp.Record.ID))
	if u.remark != "" && recID != "" {
		remParams := map[string]string{
			"record_id": recID,
			"remark":    u.remark,
		}
		setDNSPodDomainParam(remParams, u.zoneID, u.domain)
		_ = c.doForm(ctx, "Record.Remark", remParams, nil)
	}
	return u.toDNSRecord(ProviderDNSPod, recID, c.now()), nil
}

// UpdateRecord updates a DNS record via legacy DNSPod POST /Record.Modify.
func (c *DNSPodClient) UpdateRecord(ctx context.Context, zoneID, domain, recordID string, in UpsertRecordInput) (DNSRecord, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	zoneID = strings.TrimSpace(zoneID)
	recordID = strings.TrimSpace(recordID)
	if (domain == "" && zoneID == "") || recordID == "" {
		return DNSRecord{}, fmt.Errorf("%w: zoneID/domain and recordID are required", ErrInvalidInput)
	}
	u, err := prepareDNSPodUpsert(zoneID, domain, in)
	if err != nil {
		return DNSRecord{}, err
	}

	params := buildDNSPodUpsertForm(u)
	params["record_id"] = recordID

	var resp struct {
		Record struct {
			ID flexString `json:"id"`
		} `json:"record"`
	}
	if err := c.doForm(ctx, "Record.Modify", params, &resp); err != nil {
		return DNSRecord{}, err
	}

	outID := strings.TrimSpace(string(resp.Record.ID))
	if outID == "" {
		outID = recordID
	}
	remParams := map[string]string{
		"record_id": outID,
		"remark":    u.remark,
	}
	setDNSPodDomainParam(remParams, u.zoneID, u.domain)
	_ = c.doForm(ctx, "Record.Remark", remParams, nil)

	return u.toDNSRecord(ProviderDNSPod, outID, c.now()), nil
}

// DeleteRecord removes a DNS record via legacy DNSPod POST /Record.Remove.
func (c *DNSPodClient) DeleteRecord(ctx context.Context, zoneID, domain, recordID string) error {
	domain = strings.ToLower(strings.TrimSpace(domain))
	zoneID = strings.TrimSpace(zoneID)
	recordID = strings.TrimSpace(recordID)
	if (domain == "" && zoneID == "") || recordID == "" {
		return fmt.Errorf("%w: zoneID/domain and recordID are required", ErrInvalidInput)
	}
	params := map[string]string{
		"record_id": recordID,
	}
	setDNSPodDomainParam(params, zoneID, domain)
	return c.doForm(ctx, "Record.Remove", params, nil)
}
