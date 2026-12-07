package onepanel

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"unicode"
)

const (
	maxWebsiteSSLSearchPages  = 10
	maxWebsiteSSLDescRunes    = 200
	defaultWebsiteHTTPConfig  = "HTTPToHTTPS"
	defaultWebsiteSSLCiphers  = "ECDHE-ECDSA-AES256-GCM-SHA384:ECDHE-RSA-AES256-GCM-SHA384:ECDHE-ECDSA-CHACHA20-POLY1305:ECDHE-RSA-CHACHA20-POLY1305:ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-GCM-SHA256"
)

// WebsiteSSL holds strictly secret-free metadata for a 1Panel website SSL
// certificate. Security invariant: NEVER add privateKey, pem, acmeAccount,
// dnsAccount, or shell fields here.
type WebsiteSSL struct {
	ID            uint64   `json:"id"`
	PrimaryDomain string   `json:"primaryDomain"`
	Domains       []string `json:"domains"`
	Provider      string   `json:"provider,omitempty"`
	Issuer        string   `json:"issuer,omitempty"`
	Organization  string   `json:"organization,omitempty"`
	Status        string   `json:"status,omitempty"`
	StartDate     string   `json:"startDate,omitempty"`
	ExpireDate    string   `json:"expireDate,omitempty"`
	Description   string   `json:"description,omitempty"`
	AutoRenew     bool     `json:"autoRenew"`
}

// upstreamWebsiteSSL intentionally omits privateKey, pem, acmeAccount,
// dnsAccount, shell, certPath, and privateKeyPath so encoding/json discards
// those upstream fields without ever decoding them into Go memory.
type upstreamWebsiteSSL struct {
	ID            uint64 `json:"id"`
	PrimaryDomain string `json:"primaryDomain"`
	Domains       string `json:"domains"`
	Type          string `json:"type"`
	Provider      string `json:"provider"`
	Organization  string `json:"organization"`
	Status        string `json:"status"`
	StartDate     string `json:"startDate"`
	ExpireDate    string `json:"expireDate"`
	Description   string `json:"description"`
	AutoRenew     bool   `json:"autoRenew"`
}

// ListWebsiteSSLs lists website SSL certificates from 1Panel v1 or v2
// (POST /websites/ssl/search), decoding ONLY safe metadata fields.
func (c *Client) ListWebsiteSSLs(ctx context.Context, page int) (Page[WebsiteSSL], error) {
	rawPage, err := readHistoryPage[upstreamWebsiteSSL](
		ctx,
		c,
		"/websites/ssl/search",
		page,
		historyPageRequest{Page: page, PageSize: PageSize},
	)
	if err != nil {
		return Page[WebsiteSSL]{}, err
	}
	items := make([]WebsiteSSL, 0, len(rawPage.Items))
	for _, row := range rawPage.Items {
		if row.ID == 0 {
			return Page[WebsiteSSL]{}, ErrResponse
		}
		primary := strings.TrimSpace(row.PrimaryDomain)
		items = append(items, WebsiteSSL{
			ID:            row.ID,
			PrimaryDomain: primary,
			Domains:       normalizeWebsiteSSLDomains(primary, row.Domains),
			Provider:      strings.TrimSpace(row.Provider),
			Issuer:        strings.TrimSpace(row.Type),
			Organization:  strings.TrimSpace(row.Organization),
			Status:        strings.TrimSpace(row.Status),
			StartDate:     strings.TrimSpace(row.StartDate),
			ExpireDate:    strings.TrimSpace(row.ExpireDate),
			Description:   strings.TrimSpace(row.Description),
			AutoRenew:     row.AutoRenew,
		})
	}
	return Page[WebsiteSSL]{Total: rawPage.Total, Items: items}, nil
}

func normalizeWebsiteSSLDomains(primaryDomain, rawDomains string) []string {
	seen := make(map[string]struct{}, 4)
	out := make([]string, 0, 4)
	add := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	add(primaryDomain)
	for _, part := range strings.Split(rawDomains, ",") {
		add(part)
	}
	return out
}

func validWebsiteSSLID(id uint64) bool {
	return id > 0 && id <= 1<<63-1
}

func validWebsiteSSLPEM(fullchainPEM, privkeyPEM string) bool {
	cert := strings.TrimSpace(fullchainPEM)
	key := strings.TrimSpace(privkeyPEM)
	if cert == "" || key == "" {
		return false
	}
	return strings.Contains(cert, "-----BEGIN ") && strings.Contains(key, "-----BEGIN ")
}

func normalizeWebsiteSSLDescription(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.ContainsFunc(trimmed, unicode.IsControl) {
		return "", ErrQuery
	}
	runes := []rune(trimmed)
	if len(runes) > maxWebsiteSSLDescRunes {
		return "", ErrQuery
	}
	return trimmed, nil
}

func (c *Client) findWebsiteSSL(ctx context.Context, sslID uint64) (WebsiteSSL, error) {
	ctx, cancel := context.WithTimeout(ctx, panelHTTP.Timeout)
	defer cancel()
	for page := 1; page <= maxWebsiteSSLSearchPages; page++ {
		res, err := c.ListWebsiteSSLs(ctx, page)
		if err != nil {
			return WebsiteSSL{}, err
		}
		for _, item := range res.Items {
			if item.ID == sslID {
				return item, nil
			}
		}
		if int64(page*PageSize) >= res.Total {
			break
		}
	}
	return WebsiteSSL{}, ErrTarget
}

// UploadWebsiteSSL overwrites an existing 1Panel website SSL certificate record
// (sslID > 0) in paste mode so 1Panel updates the certificate store and syncs
// all bound OpenResty websites. Strictly website SSL ONLY.
func (c *Client) UploadWebsiteSSL(ctx context.Context, sslID uint64, fullchainPEM, privkeyPEM, description string) error {
	if !validWebsiteSSLID(sslID) || !validWebsiteSSLPEM(fullchainPEM, privkeyPEM) {
		return ErrQuery
	}
	desc, err := normalizeWebsiteSSLDescription(description)
	if err != nil {
		return err
	}
	existing, err := c.findWebsiteSSL(ctx, sslID)
	if err != nil {
		return err
	}
	if desc == "" {
		desc = existing.Description
	}
	return c.writeJSON(ctx, "/websites/ssl/upload", struct {
		Type        string `json:"type"`
		SSLID       uint64 `json:"sslID"`
		Certificate string `json:"certificate"`
		PrivateKey  string `json:"privateKey"`
		Description string `json:"description"`
	}{
		Type:        "paste",
		SSLID:       sslID,
		Certificate: fullchainPEM,
		PrivateKey:  privkeyPEM,
		Description: desc,
	})
}

// upstreamWebsiteHTTPS omits SSL.privateKey and SSL.pem so existing secret
// material returned by GET /websites/{id}/https is never decoded.
type upstreamWebsiteHTTPS struct {
	Enable                *bool    `json:"enable"`
	HttpConfig            string   `json:"httpConfig"`
	SSLProtocol           []string `json:"SSLProtocol"`
	Algorithm             string   `json:"algorithm"`
	Hsts                  bool     `json:"hsts"`
	HstsIncludeSubDomains bool     `json:"hstsIncludeSubDomains"`
	HttpsPorts            []int    `json:"httpsPorts"`
	HttpsPort             string   `json:"httpsPort"`
	Http3                 bool     `json:"http3"`
}

func normalizeWebsiteHTTPConfig(raw string) string {
	switch strings.TrimSpace(raw) {
	case "HTTPSOnly", "HTTPAlso", "HTTPToHTTPS":
		return strings.TrimSpace(raw)
	default:
		return defaultWebsiteHTTPConfig
	}
}

func parseWebsiteHTTPSPorts(ports []int, raw string) []int {
	seen := make(map[int]struct{}, len(ports))
	out := make([]int, 0, len(ports))
	add := func(p int) {
		if p < 1 || p > 65535 {
			return
		}
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	for _, p := range ports {
		add(p)
	}
	if len(out) == 0 && strings.TrimSpace(raw) != "" {
		for _, part := range strings.Split(raw, ",") {
			if p, err := strconv.Atoi(strings.TrimSpace(part)); err == nil {
				add(p)
			}
		}
	}
	return out
}

// BindWebsiteSSL uploads and binds a certificate to a specific 1Panel OpenResty
// website via GET/POST /websites/{websiteId}/https while preserving existing
// HTTPS settings (httpConfig, protocols, ciphers, HSTS, and v2 ports/HTTP3).
// Strictly website SSL ONLY — never modifies 1Panel console HTTPS settings.
func (c *Client) BindWebsiteSSL(ctx context.Context, websiteID uint64, fullchainPEM, privkeyPEM string) error {
	if !validWebsiteSSLID(websiteID) || !validWebsiteSSLPEM(fullchainPEM, privkeyPEM) {
		return ErrQuery
	}
	endpoint := "/websites/" + strconv.FormatUint(websiteID, 10) + "/https"
	var current upstreamWebsiteHTTPS
	if err := c.read(ctx, http.MethodGet, endpoint, nil, &current); err != nil {
		return err
	}
	if current.Enable == nil {
		return ErrResponse
	}

	protocols := make([]string, 0, len(current.SSLProtocol))
	for _, proto := range current.SSLProtocol {
		if trimmed := strings.TrimSpace(proto); trimmed != "" {
			protocols = append(protocols, trimmed)
		}
	}
	if len(protocols) == 0 {
		protocols = []string{"TLSv1.3", "TLSv1.2"}
	}
	algorithm := strings.TrimSpace(current.Algorithm)
	if algorithm == "" {
		algorithm = defaultWebsiteSSLCiphers
	}
	httpConfig := normalizeWebsiteHTTPConfig(current.HttpConfig)

	if c.prefix == "/api/v2" {
		payload := struct {
			WebsiteID             uint64   `json:"websiteId"`
			Enable                bool     `json:"enable"`
			Type                  string   `json:"type"`
			ImportType            string   `json:"importType"`
			Certificate           string   `json:"certificate"`
			PrivateKey            string   `json:"privateKey"`
			HttpConfig            string   `json:"httpConfig"`
			SSLProtocol           []string `json:"SSLProtocol"`
			Algorithm             string   `json:"algorithm"`
			Hsts                  bool     `json:"hsts"`
			HstsIncludeSubDomains bool     `json:"hstsIncludeSubDomains,omitempty"`
			HttpsPorts            []int    `json:"httpsPorts,omitempty"`
			Http3                 bool     `json:"http3,omitempty"`
		}{
			WebsiteID:             websiteID,
			Enable:                true,
			Type:                  "manual",
			ImportType:            "paste",
			Certificate:           fullchainPEM,
			PrivateKey:            privkeyPEM,
			HttpConfig:            httpConfig,
			SSLProtocol:           protocols,
			Algorithm:             algorithm,
			Hsts:                  current.Hsts,
			HstsIncludeSubDomains: current.HstsIncludeSubDomains,
			HttpsPorts:            parseWebsiteHTTPSPorts(current.HttpsPorts, current.HttpsPort),
			Http3:                 current.Http3,
		}
		return c.writeJSON(ctx, endpoint, payload)
	}

	payload := struct {
		WebsiteID   uint64   `json:"websiteId"`
		Enable      bool     `json:"enable"`
		Type        string   `json:"type"`
		ImportType  string   `json:"importType"`
		Certificate string   `json:"certificate"`
		PrivateKey  string   `json:"privateKey"`
		HttpConfig  string   `json:"httpConfig"`
		SSLProtocol []string `json:"SSLProtocol"`
		Algorithm   string   `json:"algorithm"`
		Hsts        bool     `json:"hsts"`
	}{
		WebsiteID:   websiteID,
		Enable:      true,
		Type:        "manual",
		ImportType:  "paste",
		Certificate: fullchainPEM,
		PrivateKey:  privkeyPEM,
		HttpConfig:  httpConfig,
		SSLProtocol: protocols,
		Algorithm:   algorithm,
		Hsts:        current.Hsts,
	}
	return c.writeJSON(ctx, endpoint, payload)
}
