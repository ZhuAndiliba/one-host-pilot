package dnsprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const DefaultCloudflareBaseURL = "https://api.cloudflare.com/client/v4"

// CloudflareClient implements Provider against the Cloudflare API v4 using
// Bearer Token authentication (works for both user and account-owned tokens).
type CloudflareClient struct {
	BaseURL    string
	apiToken   string
	httpClient *http.Client
	Now        func() time.Time
}

// NewCloudflareClient creates a Cloudflare API v4 client backed by the shared
// bounded HTTP transport.
func NewCloudflareClient(apiToken string) (*CloudflareClient, error) {
	tok := strings.TrimSpace(apiToken)
	if tok == "" {
		return nil, fmt.Errorf("%w: cloudflare api token is required", ErrInvalidInput)
	}
	return &CloudflareClient{
		BaseURL:    DefaultCloudflareBaseURL,
		apiToken:   tok,
		httpClient: newHTTPClient(DefaultRequestTimeout),
		Now:        time.Now,
	}, nil
}

func (c *CloudflareClient) Kind() ProviderKind {
	return ProviderCloudflare
}

func (c *CloudflareClient) baseURL() string {
	b := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if b == "" {
		return DefaultCloudflareBaseURL
	}
	return b
}

func (c *CloudflareClient) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

type cfErrorItem struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type cfResultInfo struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	Count      int `json:"count"`
	TotalCount int `json:"total_count"`
	TotalPages int `json:"total_pages"`
}

type cfEnvelope struct {
	Success    bool            `json:"success"`
	Errors     []cfErrorItem   `json:"errors"`
	Result     json.RawMessage `json:"result"`
	ResultInfo *cfResultInfo   `json:"result_info"`
}

type cfAPIError struct {
	StatusCode int
	Codes      []int
	Message    string
}

func (e *cfAPIError) Error() string {
	if len(e.Codes) > 0 {
		return fmt.Sprintf("%s: cloudflare http %d (code %d): %s", ErrProviderAPI.Error(), e.StatusCode, e.Codes[0], e.Message)
	}
	return fmt.Sprintf("%s: cloudflare http %d: %s", ErrProviderAPI.Error(), e.StatusCode, e.Message)
}

func (e *cfAPIError) Unwrap() error {
	return ErrProviderAPI
}

func (c *CloudflareClient) doJSON(ctx context.Context, method, pathAndQuery string, body any) (cfEnvelope, error) {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return cfEnvelope{}, fmt.Errorf("marshal cloudflare request: %w", err)
		}
		bodyReader = bytes.NewReader(raw)
	}

	endpoint := c.baseURL() + pathAndQuery
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return cfEnvelope{}, fmt.Errorf("build cloudflare request: %s", redactSecrets(err.Error(), c.apiToken))
	}
	req.Header.Set("Authorization", "Bearer "+c.apiToken)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return cfEnvelope{}, fmt.Errorf("request cloudflare %s: %s", pathAndQuery, redactSecrets(err.Error(), c.apiToken))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return cfEnvelope{}, fmt.Errorf("read cloudflare response: %s", redactSecrets(err.Error(), c.apiToken))
	}

	var env cfEnvelope
	if jsonErr := json.Unmarshal(rawResp, &env); jsonErr != nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return cfEnvelope{}, &cfAPIError{
				StatusCode: resp.StatusCode,
				Message:    redactSecrets(trimSnippet(string(rawResp), 240), c.apiToken),
			}
		}
		return cfEnvelope{}, fmt.Errorf("parse cloudflare response: %w", jsonErr)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !env.Success {
		var codes []int
		var msgs []string
		for _, item := range env.Errors {
			if item.Code != 0 {
				codes = append(codes, item.Code)
			}
			if m := strings.TrimSpace(item.Message); m != "" {
				msgs = append(msgs, m)
			}
		}
		msg := strings.Join(msgs, "; ")
		if msg == "" {
			msg = trimSnippet(string(rawResp), 240)
		}
		return env, &cfAPIError{
			StatusCode: resp.StatusCode,
			Codes:      codes,
			Message:    redactSecrets(msg, c.apiToken),
		}
	}

	return env, nil
}

// VerifyCredentials checks the Cloudflare token by querying GET /zones?per_page=1,
// which succeeds for both User API Tokens and Account-owned API Tokens.
func (c *CloudflareClient) VerifyCredentials(ctx context.Context) VerifyResult {
	start := time.Now()
	env, err := c.doJSON(ctx, http.MethodGet, "/zones?per_page=1", nil)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		return VerifyResult{
			OK:        false,
			LatencyMs: latencyMs,
			Message:   redactSecrets(err.Error(), c.apiToken),
		}
	}
	total := 0
	if env.ResultInfo != nil {
		total = env.ResultInfo.TotalCount
	}
	return VerifyResult{
		OK:          true,
		ZoneCount:   total,
		DomainAPIOK: true,
		LatencyMs:   latencyMs,
		Message:     fmt.Sprintf("Cloudflare API 验证通过（可管理 %d 个域名 Zone，%dms）", total, latencyMs),
	}
}

type cfZone struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	NameServers []string `json:"name_servers"`
	Account     struct {
		ID string `json:"id"`
	} `json:"account"`
}

type cfDNSSEC struct {
	Status string `json:"status"`
}

type cfRegistrarDomain struct {
	CreatedAt string `json:"created_at"`
	ExpiresAt string `json:"expires_at"`
	AutoRenew *bool  `json:"auto_renew"`
}

// ListZonesBasic enumerates Cloudflare zones without per-zone DNSSEC or
// Registrar enrichment, avoiding 2*N extra API calls during ACME DNS-01 issuance.
func (c *CloudflareClient) ListZonesBasic(ctx context.Context) ([]ZoneInfo, error) {
	zones := make([]ZoneInfo, 0)
	const perPage = 50
	const maxPages = 50
	for page := 1; page <= maxPages; page++ {
		path := fmt.Sprintf("/zones?per_page=%d&page=%d", perPage, page)
		env, err := c.doJSON(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		var pageZones []cfZone
		if len(env.Result) > 0 {
			if err := json.Unmarshal(env.Result, &pageZones); err != nil {
				return nil, fmt.Errorf("parse cloudflare zones page %d: %w", page, err)
			}
		}
		for _, z := range pageZones {
			domain := strings.ToLower(strings.TrimSpace(z.Name))
			if domain == "" {
				continue
			}
			zones = append(zones, ZoneInfo{
				Provider:  ProviderCloudflare,
				ZoneID:    strings.TrimSpace(z.ID),
				Domain:    domain,
				Registrar: "Cloudflare DNS",
				Status:    normalizeCFZoneStatus(z.Status),
				AccountID: strings.TrimSpace(z.Account.ID),
			})
		}
		if env.ResultInfo == nil || env.ResultInfo.TotalPages <= page || len(pageZones) == 0 {
			break
		}
	}
	return zones, nil
}

// ListZones fetches all Cloudflare zones across pages, enriching each with
// best-effort DNSSEC status and Cloudflare Registrar registration/expiry details.
func (c *CloudflareClient) ListZones(ctx context.Context) (ListZonesResult, error) {
	out := ListZonesResult{
		Zones:    []ZoneInfo{},
		Warnings: []string{},
	}

	const perPage = 50
	const maxPages = 50
	for page := 1; page <= maxPages; page++ {
		path := fmt.Sprintf("/zones?per_page=%d&page=%d", perPage, page)
		env, err := c.doJSON(ctx, http.MethodGet, path, nil)
		if err != nil {
			return out, err
		}

		var pageZones []cfZone
		if len(env.Result) > 0 {
			if err := json.Unmarshal(env.Result, &pageZones); err != nil {
				return out, fmt.Errorf("parse cloudflare zones page %d: %w", page, err)
			}
		}

		for _, z := range pageZones {
			domain := strings.ToLower(strings.TrimSpace(z.Name))
			if domain == "" {
				continue
			}
			ns := make([]string, 0, len(z.NameServers))
			for _, item := range z.NameServers {
				if trimmed := strings.TrimSpace(item); trimmed != "" {
					ns = append(ns, trimmed)
				}
			}

			zi := ZoneInfo{
				Provider:    ProviderCloudflare,
				ZoneID:      strings.TrimSpace(z.ID),
				Domain:      domain,
				Registrar:   "Cloudflare DNS",
				Status:      normalizeCFZoneStatus(z.Status),
				Nameservers: ns,
				AccountID:   strings.TrimSpace(z.Account.ID),
			}

			// Best-effort DNSSEC status.
			if zi.ZoneID != "" {
				if dnssecEnv, err := c.doJSON(ctx, http.MethodGet, "/zones/"+url.PathEscape(zi.ZoneID)+"/dnssec", nil); err == nil && len(dnssecEnv.Result) > 0 {
					var ds cfDNSSEC
					if json.Unmarshal(dnssecEnv.Result, &ds) == nil && ds.Status != "" {
						zi.DNSSEC = boolPtr(strings.EqualFold(strings.TrimSpace(ds.Status), "active"))
					}
				}
			}

			// Best-effort Cloudflare Registrar domain expiry & auto-renew.
			// 403/404 simply means the domain is registered elsewhere or the token
			// has DNS-only scope -> keep Registrar="Cloudflare DNS" and ExpiresAt=nil.
			if zi.AccountID != "" {
				regPath := fmt.Sprintf("/accounts/%s/registrar/domains/%s", url.PathEscape(zi.AccountID), url.PathEscape(domain))
				regEnv, regErr := c.doJSON(ctx, http.MethodGet, regPath, nil)
				if regErr == nil && len(regEnv.Result) > 0 {
					var rd cfRegistrarDomain
					if json.Unmarshal(regEnv.Result, &rd) == nil {
						zi.Registrar = "Cloudflare Registrar"
						if rd.AutoRenew != nil {
							zi.AutoRenew = boolPtr(*rd.AutoRenew)
						}
						if t, ok := parseFlexibleTime(rd.CreatedAt); ok {
							zi.RegisteredAt = &t
						}
						if t, ok := parseFlexibleTime(rd.ExpiresAt); ok {
							zi.ExpiresAt = &t
						}
					}
				} else if regErr != nil {
					var apiErr *cfAPIError
					if !errors.As(regErr, &apiErr) || (apiErr.StatusCode != http.StatusNotFound && apiErr.StatusCode != http.StatusForbidden) {
						out.Warnings = append(out.Warnings, fmt.Sprintf("Cloudflare Registrar 查询 %s 失败：%v", domain, regErr))
					}
				}
			}

			out.Zones = append(out.Zones, zi)
		}

		if env.ResultInfo == nil || env.ResultInfo.TotalPages <= page || len(pageZones) == 0 {
			break
		}
	}

	return out, nil
}

type cfDNSRecord struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Name       string `json:"name"`
	Content    string `json:"content"`
	TTL        int    `json:"ttl"`
	Proxied    *bool  `json:"proxied"`
	Priority   *int   `json:"priority"`
	Comment    string `json:"comment"`
	ModifiedOn string `json:"modified_on"`
}

func mapCFRecord(zoneID, domain string, r cfDNSRecord) DNSRecord {
	rec := DNSRecord{
		Provider:         ProviderCloudflare,
		ZoneID:           zoneID,
		Domain:           strings.ToLower(strings.TrimSpace(domain)),
		ProviderRecordID: strings.TrimSpace(r.ID),
		FQDN:             strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.Name)), "."),
		RR:               ComputeRR(r.Name, domain),
		Type:             strings.ToUpper(strings.TrimSpace(r.Type)),
		Content:          strings.TrimSpace(r.Content),
		TTL:              r.TTL,
		Status:           "active",
		Remark:           strings.TrimSpace(r.Comment),
	}
	if r.Proxied != nil {
		rec.Proxied = boolPtr(*r.Proxied)
	}
	if r.Priority != nil {
		rec.Priority = intPtr(*r.Priority)
	}
	if t, ok := parseFlexibleTime(r.ModifiedOn); ok {
		rec.UpdatedAt = &t
	}
	return rec
}

// ListRecords fetches all DNS records for a Cloudflare zone across pages.
func (c *CloudflareClient) ListRecords(ctx context.Context, zoneID, domain string) ([]DNSRecord, error) {
	zoneID = strings.TrimSpace(zoneID)
	if zoneID == "" {
		return nil, fmt.Errorf("%w: cloudflare zoneID is required", ErrInvalidInput)
	}

	const perPage = 100
	const maxPages = 100
	records := []DNSRecord{}
	for page := 1; page <= maxPages; page++ {
		path := fmt.Sprintf("/zones/%s/dns_records?per_page=%d&page=%d", url.PathEscape(zoneID), perPage, page)
		env, err := c.doJSON(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		var pageRecs []cfDNSRecord
		if len(env.Result) > 0 {
			if err := json.Unmarshal(env.Result, &pageRecs); err != nil {
				return nil, fmt.Errorf("parse cloudflare records page %d: %w", page, err)
			}
		}
		for _, r := range pageRecs {
			records = append(records, mapCFRecord(zoneID, domain, r))
		}
		if env.ResultInfo == nil || env.ResultInfo.TotalPages <= page || len(pageRecs) == 0 {
			break
		}
	}
	return records, nil
}

// CreateRecord creates a DNS record in the given Cloudflare zone.
func (c *CloudflareClient) CreateRecord(ctx context.Context, in UpsertRecordInput) (DNSRecord, error) {
	zoneID := strings.TrimSpace(in.ZoneID)
	if zoneID == "" || strings.TrimSpace(in.Domain) == "" {
		return DNSRecord{}, fmt.Errorf("%w: zoneID and domain are required", ErrInvalidInput)
	}
	recType, err := NormalizeRecordType(in.Type)
	if err != nil {
		return DNSRecord{}, err
	}
	content := strings.TrimSpace(in.Content)
	if content == "" {
		return DNSRecord{}, fmt.Errorf("%w: record content is required", ErrInvalidInput)
	}

	ttl := in.TTL
	if ttl <= 0 {
		ttl = 1 // Cloudflare Auto TTL
	}
	payload := map[string]any{
		"type":    recType,
		"name":    BuildFQDN(in.RR, in.Domain),
		"content": content,
		"ttl":     ttl,
	}
	if in.Proxied != nil {
		payload["proxied"] = *in.Proxied
	}
	if in.Priority != nil {
		payload["priority"] = *in.Priority
	}
	if remark := strings.TrimSpace(in.Remark); remark != "" {
		payload["comment"] = remark
	}

	env, err := c.doJSON(ctx, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/dns_records", payload)
	if err != nil {
		return DNSRecord{}, err
	}
	var created cfDNSRecord
	if err := json.Unmarshal(env.Result, &created); err != nil {
		return DNSRecord{}, fmt.Errorf("parse created cloudflare record: %w", err)
	}
	return mapCFRecord(zoneID, in.Domain, created), nil
}

// UpdateRecord updates an existing Cloudflare DNS record via PATCH.
func (c *CloudflareClient) UpdateRecord(ctx context.Context, zoneID, domain, recordID string, in UpsertRecordInput) (DNSRecord, error) {
	zoneID = strings.TrimSpace(zoneID)
	recordID = strings.TrimSpace(recordID)
	if zoneID == "" || recordID == "" || strings.TrimSpace(domain) == "" {
		return DNSRecord{}, fmt.Errorf("%w: zoneID, domain, and recordID are required", ErrInvalidInput)
	}
	recType, err := NormalizeRecordType(in.Type)
	if err != nil {
		return DNSRecord{}, err
	}
	content := strings.TrimSpace(in.Content)
	if content == "" {
		return DNSRecord{}, fmt.Errorf("%w: record content is required", ErrInvalidInput)
	}

	ttl := in.TTL
	if ttl <= 0 {
		ttl = 1
	}
	payload := map[string]any{
		"type":    recType,
		"name":    BuildFQDN(in.RR, domain),
		"content": content,
		"ttl":     ttl,
		"comment": strings.TrimSpace(in.Remark),
	}
	if in.Proxied != nil {
		payload["proxied"] = *in.Proxied
	}
	if in.Priority != nil {
		payload["priority"] = *in.Priority
	}

	path := fmt.Sprintf("/zones/%s/dns_records/%s", url.PathEscape(zoneID), url.PathEscape(recordID))
	env, err := c.doJSON(ctx, http.MethodPatch, path, payload)
	if err != nil {
		return DNSRecord{}, err
	}
	var updated cfDNSRecord
	if err := json.Unmarshal(env.Result, &updated); err != nil {
		return DNSRecord{}, fmt.Errorf("parse updated cloudflare record: %w", err)
	}
	return mapCFRecord(zoneID, domain, updated), nil
}

// DeleteRecord deletes a Cloudflare DNS record by ID.
func (c *CloudflareClient) DeleteRecord(ctx context.Context, zoneID, _ string, recordID string) error {
	zoneID = strings.TrimSpace(zoneID)
	recordID = strings.TrimSpace(recordID)
	if zoneID == "" || recordID == "" {
		return fmt.Errorf("%w: zoneID and recordID are required", ErrInvalidInput)
	}
	path := fmt.Sprintf("/zones/%s/dns_records/%s", url.PathEscape(zoneID), url.PathEscape(recordID))
	_, err := c.doJSON(ctx, http.MethodDelete, path, nil)
	return err
}

func normalizeCFZoneStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "active":
		return "active"
	case "pending", "initializing":
		return "pending"
	case "":
		return "active"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func parseFlexibleTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}
