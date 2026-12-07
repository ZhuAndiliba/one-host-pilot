// Package dnsprovider implements zero-dependency Go standard library clients
// for Cloudflare, Aliyun DNS, Tencent Cloud DNS (API 3.0), and legacy DNSPod APIs.
package dnsprovider

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	DefaultRequestTimeout = 15 * time.Second
	maxResponseBytes      = 4 << 20 // 4 MiB
)

// ProviderKind identifies an upstream DNS / domain provider.
type ProviderKind string

const (
	ProviderCloudflare   ProviderKind = "cloudflare"
	ProviderAliyun       ProviderKind = "aliyun"
	ProviderTencentCloud ProviderKind = "tencentcloud"
	ProviderDNSPod       ProviderKind = "dnspod"
)

var (
	// ErrInvalidInput indicates invalid caller parameters or credentials.
	ErrInvalidInput = errors.New("dnsprovider: invalid input")
	// ErrProviderAPI indicates the upstream provider returned an API error.
	ErrProviderAPI = errors.New("dnsprovider: upstream api error")
)

// sharedTransport bounds outbound connection pools across all DNS provider
// requests so repeated syncs or verifications never leak idle sockets.
var sharedTransport = &http.Transport{
	Proxy: http.ProxyFromEnvironment,
	DialContext: (&net.Dialer{
		Timeout:   8 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext,
	ForceAttemptHTTP2:     true,
	MaxIdleConns:          16,
	MaxIdleConnsPerHost:   4,
	MaxConnsPerHost:       8,
	IdleConnTimeout:       30 * time.Second,
	TLSHandshakeTimeout:   8 * time.Second,
	ResponseHeaderTimeout: 12 * time.Second,
}

func newHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = DefaultRequestTimeout
	}
	return &http.Client{
		Transport: sharedTransport,
		Timeout:   timeout,
	}
}

// ZoneInfo describes a single authoritative DNS zone / registered domain fetched
// from an upstream DNS provider. Nullable fields remain nil when not available from
// the provider (honest missing data — NEVER fabricated).
type ZoneInfo struct {
	Provider     ProviderKind
	ZoneID       string
	Domain       string
	Registrar    string
	Status       string
	AutoRenew    *bool
	RegisteredAt *time.Time
	ExpiresAt    *time.Time
	Nameservers  []string
	DNSSEC       *bool
	AccountID    string
}

// DNSRecord represents a single authoritative DNS resource record at a provider.
type DNSRecord struct {
	Provider         ProviderKind
	ZoneID           string
	Domain           string
	ProviderRecordID string
	FQDN             string
	RR               string
	Type             string
	Content          string
	TTL              int
	Proxied          *bool
	Priority         *int
	Line             string
	Status           string
	Remark           string
	UpdatedAt        *time.Time
}

// UpsertRecordInput carries validated inputs for creating or updating a DNS record.
type UpsertRecordInput struct {
	ZoneID   string
	Domain   string
	RR       string
	Type     string
	Content  string
	TTL      int
	Proxied  *bool
	Priority *int
	Line     string
	Remark   string
}

// VerifyResult reports the outcome of testing provider credentials.
type VerifyResult struct {
	OK          bool
	ZoneCount   int
	DomainAPIOK bool
	LatencyMs   int64
	Message     string
}

// ListZonesResult holds discovered zones and any non-fatal warnings (e.g. missing
// optional registrar or domain-expiry read permissions).
type ListZonesResult struct {
	Zones    []ZoneInfo
	Warnings []string
}

// Provider defines the common interface implemented by upstream DNS provider clients.
type Provider interface {
	Kind() ProviderKind
	VerifyCredentials(ctx context.Context) VerifyResult
	ListZones(ctx context.Context) (ListZonesResult, error)
	ListRecords(ctx context.Context, zoneID, domain string) ([]DNSRecord, error)
	CreateRecord(ctx context.Context, in UpsertRecordInput) (DNSRecord, error)
	UpdateRecord(ctx context.Context, zoneID, domain, recordID string, in UpsertRecordInput) (DNSRecord, error)
	DeleteRecord(ctx context.Context, zoneID, domain, recordID string) error
}

// ZoneLocator is an optional fast-path interface implemented by DNS providers
// that can enumerate authoritative zones without expensive per-zone DNSSEC or
// registrar enrichment (used by ACME DNS-01 issuance).
type ZoneLocator interface {
	ListZonesBasic(ctx context.Context) ([]ZoneInfo, error)
}

var allowedRecordTypes = map[string]struct{}{
	"A":     {},
	"AAAA":  {},
	"CNAME": {},
	"TXT":   {},
	"MX":    {},
	"SRV":   {},
	"CAA":   {},
	"NS":    {},
}

// NormalizeRecordType validates and uppercases a supported DNS record type.
func NormalizeRecordType(raw string) (string, error) {
	t := strings.ToUpper(strings.TrimSpace(raw))
	if _, ok := allowedRecordTypes[t]; !ok {
		return "", fmt.Errorf("%w: unsupported DNS record type %q", ErrInvalidInput, raw)
	}
	return t, nil
}

// ComputeRR derives the relative host label ("@" for apex) from a full record
// name and its parent zone domain.
func ComputeRR(name, domain string) string {
	n := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	d := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if n == "" || n == "@" || n == d {
		return "@"
	}
	suffix := "." + d
	if d != "" && strings.HasSuffix(n, suffix) {
		rr := strings.TrimSuffix(n, suffix)
		if rr == "" {
			return "@"
		}
		return rr
	}
	return n
}

// BuildFQDN combines a relative record label ("@", "api", "*.app") with its zone domain.
func BuildFQDN(rr, domain string) string {
	r := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(rr)), ".")
	d := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if r == "" || r == "@" {
		return d
	}
	if d == "" || r == d || strings.HasSuffix(r, "."+d) {
		return r
	}
	return r + "." + d
}

func redactSecrets(text string, secrets ...string) string {
	out := text
	for _, s := range secrets {
		if s != "" {
			out = strings.ReplaceAll(out, s, "[REDACTED]")
		}
	}
	return out
}

func boolPtr(v bool) *bool {
	return &v
}

func intPtr(v int) *int {
	return &v
}

func trimSnippet(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
