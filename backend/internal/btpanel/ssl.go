package btpanel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const (
	SiteTypeClassic = "classic"
	SiteTypeDocker  = "docker"

	classicSetSSLEndpoint = "/site?action=SetSSL"
	dockerSetSSLEndpoint  = "/mod/docker/com/set_site_ssl"
)

// DeploySiteSSLRequest specifies a website SSL certificate upload to either a
// classic Baota website (/site?action=SetSSL) or a Baota 13.x Docker website
// (/mod/docker/com/set_site_ssl).
//
// Security invariant: strictly website SSL ONLY — NEVER calls panel console
// HTTPS certificate endpoints (/config?action=...).
type DeploySiteSSLRequest struct {
	SiteName     string
	SiteType     string // "classic" | "docker"; empty inferred from ProjectType
	SiteID       int    // optional numeric site ID from ListSites
	ProjectType  string // optional display/type hint e.g. "PHP", "Proxy", "Docker反代"
	FullchainPEM string
	PrivkeyPEM   string
}

// DeploySiteSSLResult captures the sanitized outcome of a website SSL upload.
type DeploySiteSSLResult struct {
	Endpoint string
	SiteType string
	Message  string
}

// IsDockerProjectType returns true when a Baota site's projectType indicates a
// Baota 13.x Docker site.
func IsDockerProjectType(projectType string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(projectType)), "docker")
}

// ValidateSiteName validates a Baota website name before submitting to the panel API.
func ValidateSiteName(name string) (string, error) {
	return validateSiteName(name)
}

// NormalizeSiteType validates and normalizes a Baota site type ("classic" or "docker"),
// falling back to ProjectType inference when siteType is empty.
func NormalizeSiteType(siteType, projectType string) (string, error) {
	st := strings.ToLower(strings.TrimSpace(siteType))
	if st == "" {
		if IsDockerProjectType(projectType) {
			return SiteTypeDocker, nil
		}
		return SiteTypeClassic, nil
	}
	switch st {
	case SiteTypeClassic, SiteTypeDocker:
		return st, nil
	default:
		return "", fmt.Errorf("%w: unsupported siteType %q (expected %q or %q)", ErrInvalidInput, siteType, SiteTypeClassic, SiteTypeDocker)
	}
}

// ScrubSecrets redacts raw secrets, multi-line PEM body fragments, and any
// remaining PEM PRIVATE KEY blocks from error strings and response snippets.
func ScrubSecrets(text string, secrets ...string) string {
	if text == "" {
		return ""
	}
	out := text
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		out = strings.ReplaceAll(out, secret, "[REDACTED]")
		trimmed := strings.TrimSpace(secret)
		if trimmed != "" && trimmed != secret {
			out = strings.ReplaceAll(out, trimmed, "[REDACTED]")
		}
		// Scrub JSON-escaped newline representations and individual base64 lines.
		if strings.Contains(trimmed, "\n") {
			escaped := strings.ReplaceAll(trimmed, "\n", `\n`)
			out = strings.ReplaceAll(out, escaped, "[REDACTED]")
			for _, line := range strings.Split(trimmed, "\n") {
				l := strings.TrimSpace(line)
				if len(l) >= 16 && !strings.HasPrefix(l, "-----") {
					out = strings.ReplaceAll(out, l, "[REDACTED]")
				}
			}
		}
	}
	for {
		start := strings.Index(out, "-----BEGIN ")
		if start < 0 {
			break
		}
		rest := out[start:]
		keyIdx := strings.Index(rest, "PRIVATE KEY-----")
		if keyIdx < 0 {
			break
		}
		// Find matching END marker if present, otherwise truncate from BEGIN.
		endRel := strings.Index(rest[keyIdx:], "-----END ")
		if endRel >= 0 {
			endHeaderStart := keyIdx + endRel
			endTail := strings.Index(rest[endHeaderStart:], "PRIVATE KEY-----")
			if endTail >= 0 {
				afterEnd := start + endHeaderStart + endTail + len("PRIVATE KEY-----")
				out = out[:start] + "[REDACTED_PEM]" + out[afterEnd:]
				continue
			}
		}
		out = out[:start] + "[REDACTED_PEM]"
		break
	}
	return out
}

// ScrubText redacts this client's Baota API key (and its MD5 hash) plus any
// extra secrets (such as certificate private keys) from text.
func (c *Client) ScrubText(text string, extraSecrets ...string) string {
	secrets := make([]string, 0, len(extraSecrets)+2)
	if c != nil && c.apiKey != "" {
		secrets = append(secrets, c.apiKey, md5Hex(c.apiKey))
	}
	secrets = append(secrets, extraSecrets...)
	return ScrubSecrets(text, secrets...)
}

// DeploySiteSSL uploads a website SSL certificate (fullchain PEM + private key PEM)
// to a classic Baota site (/site?action=SetSSL) or a Baota 13.x Docker site
// (/mod/docker/com/set_site_ssl, falling back to /site?action=SetSSL only on HTTP 404).
//
// Strictly targets website SSL APIs ONLY and scrubs the Baota API key, token,
// and certificate private key from all returned errors and messages.
func (c *Client) DeploySiteSSL(ctx context.Context, req DeploySiteSSLRequest) (DeploySiteSSLResult, error) {
	cleanName, err := validateSiteName(req.SiteName)
	if err != nil {
		return DeploySiteSSLResult{}, err
	}
	siteType, err := NormalizeSiteType(req.SiteType, req.ProjectType)
	if err != nil {
		return DeploySiteSSLResult{}, err
	}
	if req.SiteID < 0 {
		return DeploySiteSSLResult{}, fmt.Errorf("%w: siteId must be non-negative", ErrInvalidInput)
	}

	fullchain := strings.TrimSpace(req.FullchainPEM)
	if fullchain == "" || !strings.Contains(fullchain, "-----BEGIN CERTIFICATE-----") {
		return DeploySiteSSLResult{}, fmt.Errorf("%w: fullchainPem must contain a valid PEM certificate", ErrInvalidInput)
	}
	privkey := strings.TrimSpace(req.PrivkeyPEM)
	if privkey == "" || !strings.Contains(privkey, "-----BEGIN ") || !strings.Contains(privkey, "PRIVATE KEY-----") {
		return DeploySiteSSLResult{}, fmt.Errorf("%w: privkeyPem must contain a valid PEM private key", ErrInvalidInput)
	}

	buildClassicForm := func() url.Values {
		f := url.Values{}
		f.Set("type", "1")
		f.Set("siteName", cleanName)
		f.Set("key", privkey)
		f.Set("csr", fullchain)
		return f
	}
	buildDockerForm := func() url.Values {
		f := url.Values{}
		f.Set("type", "1")
		f.Set("site_name", cleanName)
		f.Set("key", privkey)
		f.Set("csr", fullchain)
		if req.SiteID > 0 {
			f.Set("id", strconv.Itoa(req.SiteID))
		}
		return f
	}

	var (
		endpoint         string
		form             url.Values
		fallbackEndpoint string
		fallbackForm     url.Values
	)
	if siteType == SiteTypeDocker {
		endpoint = dockerSetSSLEndpoint
		form = buildDockerForm()
		fallbackEndpoint = classicSetSSLEndpoint
		fallbackForm = buildClassicForm()
	} else {
		endpoint = classicSetSSLEndpoint
		form = buildClassicForm()
	}

	tokensUsed := make([]string, 0, 2)
	scrub := func(s string) string {
		extras := make([]string, 0, len(tokensUsed)+1)
		extras = append(extras, privkey)
		extras = append(extras, tokensUsed...)
		return c.ScrubText(s, extras...)
	}
	scrubErr := func(baseErr error) error {
		if baseErr == nil {
			return nil
		}
		cleanMsg := scrub(baseErr.Error())
		if errors.Is(baseErr, ErrPanelAPI) {
			return fmt.Errorf("%w: %s", ErrPanelAPI, strings.TrimPrefix(cleanMsg, ErrPanelAPI.Error()+": "))
		}
		if errors.Is(baseErr, ErrInvalidInput) {
			return fmt.Errorf("%w: %s", ErrInvalidInput, strings.TrimPrefix(cleanMsg, ErrInvalidInput.Error()+": "))
		}
		return errors.New(cleanMsg)
	}

	usedEndpoint := endpoint
	raw, tok, err := c.postFormSigned(ctx, endpoint, form)
	if tok != "" {
		tokensUsed = append(tokensUsed, tok)
	}
	if err != nil && errors.Is(err, errHTTPNotFound) && fallbackEndpoint != "" && !isFatalBaotaError(err) {
		usedEndpoint = fallbackEndpoint
		raw, tok, err = c.postFormSigned(ctx, fallbackEndpoint, fallbackForm)
		if tok != "" {
			tokensUsed = append(tokensUsed, tok)
		}
	}
	if err != nil {
		return DeploySiteSSLResult{
			Endpoint: usedEndpoint,
			SiteType: siteType,
			Message:  scrub(trimSnippet(string(raw), 512)),
		}, scrubErr(err)
	}

	msg, respErr := parseBaotaSSLResponse(raw)
	if respErr != nil {
		return DeploySiteSSLResult{
			Endpoint: usedEndpoint,
			SiteType: siteType,
			Message:  scrub(trimSnippet(msg, 512)),
		}, scrubErr(respErr)
	}

	cleanMsg := scrub(trimSnippet(msg, 512))
	if cleanMsg == "" {
		cleanMsg = "宝塔站点 SSL 证书部署成功"
	}
	return DeploySiteSSLResult{
		Endpoint: usedEndpoint,
		SiteType: siteType,
		Message:  cleanMsg,
	}, nil
}

func isBaotaSSLStatusFailure(st any) (bool, string) {
	switch v := st.(type) {
	case bool:
		if !v {
			return true, "baota panel returned status=false"
		}
	case float64:
		if v < 0 {
			return true, fmt.Sprintf("baota panel returned status=%g", v)
		}
	case string:
		lower := strings.ToLower(strings.TrimSpace(v))
		if lower == "false" || lower == "-1" {
			return true, fmt.Sprintf("baota panel returned status=%q", v)
		}
	}
	return false, ""
}

func parseBaotaSSLResponse(raw []byte) (string, error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return string(raw), fmt.Errorf("%w: unexpected non-JSON response: %s", ErrPanelAPI, trimSnippet(string(raw), 240))
	}

	extractMsg := func() string {
		if m := asString(obj["msg"]); m != "" {
			return m
		}
		switch mv := obj["message"].(type) {
		case string:
			if s := strings.TrimSpace(mv); s != "" {
				return s
			}
		case map[string]any:
			if r := asString(mv["result"]); r != "" {
				return r
			}
			if m := asString(mv["msg"]); m != "" {
				return m
			}
		}
		switch dv := obj["data"].(type) {
		case string:
			if s := strings.TrimSpace(dv); s != "" {
				return s
			}
		case map[string]any:
			if m := asString(dv["msg"]); m != "" {
				return m
			}
			if r := asString(dv["result"]); r != "" {
				return r
			}
		}
		return ""
	}

	if st, ok := obj["status"]; ok {
		if failed, fallback := isBaotaSSLStatusFailure(st); failed {
			msg := extractMsg()
			if msg == "" {
				msg = fallback
			}
			return msg, fmt.Errorf("%w: %s", ErrPanelAPI, msg)
		}
	}

	// Baota 13.x endpoints frequently return top-level status=0 (or omit it) and
	// nest the actual failure inside {"data":{"status":false,"msg":"..."}} or
	// {"message":{"status":false,"msg":"..."}}.
	for _, key := range []string{"data", "message"} {
		if inner, ok := obj[key].(map[string]any); ok {
			if st, exists := inner["status"]; exists {
				if failed, fallback := isBaotaSSLStatusFailure(st); failed {
					msg := firstNonEmptyString(inner["msg"], inner["result"], inner["data"], extractMsg())
					if msg == "" {
						msg = fallback
					}
					return msg, fmt.Errorf("%w: %s", ErrPanelAPI, msg)
				}
			}
		}
	}

	return extractMsg(), nil
}
