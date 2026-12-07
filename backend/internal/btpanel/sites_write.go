package btpanel

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// SiteSSLInfo describes a Baota site's SSL certificate status and metadata.
// CertPEM and KeyPEM are excluded from JSON serialization so private key
// material can never leak accidentally into API responses or LLM tool outputs.
type SiteSSLInfo struct {
	Status   bool   `json:"status"`
	CertPEM  string `json:"-"` // NEVER serialize cert/key material accidentally
	KeyPEM   string `json:"-"`
	Issuer   string `json:"issuer,omitempty"`
	NotAfter string `json:"notAfter,omitempty"`
	Subject  string `json:"subject,omitempty"`
}

// CreateReverseProxyRequest configures creating an official Baota site and
// attaching a reverse-proxy rule in one workflow.
type CreateReverseProxyRequest struct {
	Domain       string
	ProxyURL     string // e.g. "http://127.0.0.1:19113"
	ProxyName    string // optional; default derived from domain
	Note         string // optional site remark (ps)
	EnableWS     bool   // keep WebSocket headers / friendly config
	DisableCache bool   // disable proxy cache/buffering (SSE-friendly)
}

// CreateReverseProxyResult reports the outcome of CreateReverseProxySite.
type CreateReverseProxyResult struct {
	Domain   string `json:"domain"`
	ProxyURL string `json:"proxyUrl"`
	SitePath string `json:"sitePath"`
	Message  string `json:"message"`
}

// SetSiteSSLRequest deploys an SSL certificate to a Baota site, either using
// direct PEM blocks or copying CertPEM/KeyPEM server-side from another site on
// the same Baota panel so private keys never pass through LLM context.
type SetSiteSSLRequest struct {
	SiteName     string
	CopyFromSite string // optional: fetch CertPEM + KeyPEM via GetSiteSSL inside Go so private key NEVER enters LLM context!
	CertPEM      string // optional when CopyFromSite is provided
	KeyPEM       string // optional when CopyFromSite is provided
	ForceHTTPS   bool
}

var (
	fqdnLabelRe    = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	allDigitsRe    = regexp.MustCompile(`^\d+$`)
	pemCertBlockRe = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*CERTIFICATE[A-Z0-9 ]*-----\s*[A-Za-z0-9+/=\r\n._-]+\s*-----END [A-Z0-9 ]*CERTIFICATE[A-Z0-9 ]*-----`)
	pemKeyBlockRe  = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY[A-Z0-9 ]*-----\s*[A-Za-z0-9+/=\r\n._-]+\s*-----END [A-Z0-9 ]*PRIVATE KEY[A-Z0-9 ]*-----`)
	pemPrivateRe   = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY[A-Z0-9 ]*-----.*?-----END [A-Z0-9 ]*PRIVATE KEY[A-Z0-9 ]*-----`)
)

// validateFQDN enforces strict RFC 1123 FQDN hostname rules (no path traversal,
// no shell metacharacters, no whitespace, no IP literals).
func validateFQDN(raw, field string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "", fmt.Errorf("%w: %s is required", ErrInvalidInput, field)
	}
	if len(s) > 253 {
		return "", fmt.Errorf("%w: %s exceeds 253 characters", ErrInvalidInput, field)
	}
	if hasControlChars(s) || strings.ContainsAny(s, " \t/\\;\"'`$|&<>(){}[]?*~!") {
		return "", fmt.Errorf("%w: %s contains disallowed characters", ErrInvalidInput, field)
	}
	if strings.Contains(s, "..") || strings.HasPrefix(s, ".") || strings.HasSuffix(s, ".") {
		return "", fmt.Errorf("%w: invalid %s %q", ErrInvalidInput, field, raw)
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return "", fmt.Errorf("%w: %s must be a valid FQDN (e.g. app.example.com), got %q", ErrInvalidInput, field, raw)
	}
	for _, label := range labels {
		if !fqdnLabelRe.MatchString(label) {
			return "", fmt.Errorf("%w: invalid %s label %q in %q", ErrInvalidInput, field, label, raw)
		}
	}
	if allDigitsRe.MatchString(labels[len(labels)-1]) {
		return "", fmt.Errorf("%w: %s must be a hostname, not an IP address: %q", ErrInvalidInput, field, raw)
	}
	return s, nil
}

// validateProxyURL validates a reverse-proxy upstream URL: must use http:// or
// https:// with a valid host (and valid numeric port if specified), with zero
// control chars, newlines, or Nginx directive injection characters.
func validateProxyURL(raw string) (string, error) {
	if hasControlChars(raw) {
		return "", fmt.Errorf("%w: proxyUrl must not contain control characters or newlines", ErrInvalidInput)
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("%w: proxyUrl is required", ErrInvalidInput)
	}
	if strings.ContainsAny(s, " \t;\"'`{}\\<>|$") {
		return "", fmt.Errorf("%w: proxyUrl contains disallowed characters", ErrInvalidInput)
	}

	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("%w: invalid proxyUrl: %v", ErrInvalidInput, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("%w: proxyUrl must use http:// or https://", ErrInvalidInput)
	}
	if u.Host == "" || strings.HasSuffix(u.Host, ":") {
		return "", fmt.Errorf("%w: proxyUrl host/port is invalid", ErrInvalidInput)
	}

	host := u.Hostname()
	if host == "" {
		return "", fmt.Errorf("%w: proxyUrl host is empty", ErrInvalidInput)
	}
	if net.ParseIP(host) == nil {
		// Allow "localhost" or valid single/multi-label DNS hostnames (e.g. Docker service names).
		lh := strings.ToLower(host)
		if strings.Contains(lh, "..") || strings.HasPrefix(lh, ".") || strings.HasSuffix(lh, ".") {
			return "", fmt.Errorf("%w: invalid proxyUrl host %q", ErrInvalidInput, host)
		}
		for _, label := range strings.Split(lh, ".") {
			if !fqdnLabelRe.MatchString(label) {
				return "", fmt.Errorf("%w: invalid proxyUrl host %q", ErrInvalidInput, host)
			}
		}
	}

	if portStr := u.Port(); portStr != "" {
		p, perr := strconv.Atoi(portStr)
		if perr != nil || p < 1 || p > 65535 {
			return "", fmt.Errorf("%w: invalid proxyUrl port %q (expected 1..65535)", ErrInvalidInput, portStr)
		}
	}
	if u.Fragment != "" {
		return "", fmt.Errorf("%w: proxyUrl must not include a fragment", ErrInvalidInput)
	}

	u.Scheme = scheme
	return strings.TrimRight(u.String(), "/"), nil
}

func sanitizeProxyName(raw, domain string) string {
	src := strings.TrimSpace(raw)
	if src == "" {
		src = domain
	}
	var b strings.Builder
	prevUnderscore := false
	for _, r := range src {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if isAlnum {
			b.WriteRune(r)
			prevUnderscore = false
		} else if !prevUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			prevUnderscore = true
		}
	}
	out := strings.Trim(b.String(), "_")
	if len(out) > 24 {
		out = strings.TrimRight(out[:24], "_")
	}
	if len(out) < 3 {
		return "ohp_proxy"
	}
	return out
}

func sanitizeSiteNote(raw, proxyURL string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		s = fmt.Sprintf("OH Pilot 反代至 %s", proxyURL)
	}
	s = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(s)
	runes := []rune(strings.TrimSpace(s))
	if len(runes) > 120 {
		return string(runes[:120])
	}
	return string(runes)
}

func validateCertPEM(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("%w: certPem is required", ErrInvalidInput)
	}
	if strings.ContainsRune(s, '\x00') || !pemCertBlockRe.MatchString(s) {
		return "", fmt.Errorf("%w: certPem must be a valid PEM certificate block (-----BEGIN CERTIFICATE-----)", ErrInvalidInput)
	}
	return s, nil
}

func validateKeyPEM(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("%w: keyPem is required", ErrInvalidInput)
	}
	if strings.ContainsRune(s, '\x00') || !pemKeyBlockRe.MatchString(s) {
		return "", fmt.Errorf("%w: keyPem must be a valid PEM private key block (-----BEGIN ... PRIVATE KEY-----)", ErrInvalidInput)
	}
	return s, nil
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func redactSensitivePEM(text string, secrets ...string) string {
	out := pemPrivateRe.ReplaceAllString(text, "[REDACTED PRIVATE KEY]")
	for _, sec := range secrets {
		if sec != "" {
			out = strings.ReplaceAll(out, sec, "[REDACTED]")
		}
	}
	return out
}

// GetSiteSSL queries Baota's /site?action=GetSSL for a site and parses both
// legacy and Baota 13.x response shapes without leaking private keys in errors.
func (c *Client) GetSiteSSL(ctx context.Context, siteName string) (*SiteSSLInfo, error) {
	site, err := validateFQDN(siteName, "siteName")
	if err != nil {
		return nil, err
	}

	form := url.Values{}
	form.Set("siteName", site)

	raw, err := c.postForm(ctx, "/site?action=GetSSL", form)
	if err != nil {
		return nil, fmt.Errorf("%w", sanitizeError(err))
	}

	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, fmt.Errorf("%w: parse GetSSL response: %v", ErrPanelAPI, err)
	}

	payload := unwrapSSLEnvelope(top)

	// Baota returns {"status":false,"msg":"密钥校验失败"} on API errors, whereas
	// an existing site with SSL disabled returns {"status":false,"oid":-1,"csr":"","key":"","cert_data":false}
	// with NO error msg. Distinguish cleanly between those two cases!
	if st, ok := top["status"].(bool); ok && !st {
		if msg := asString(top["msg"]); msg != "" {
			return nil, fmt.Errorf("%w: %s", ErrPanelAPI, redactSensitivePEM(msg))
		}
		if dStr, isStr := top["data"].(string); isStr && strings.TrimSpace(dStr) != "" {
			return nil, fmt.Errorf("%w: %s", ErrPanelAPI, redactSensitivePEM(strings.TrimSpace(dStr)))
		}
		if !hasSSLFields(top) && !hasSSLFields(payload) {
			return nil, fmt.Errorf("%w: baota panel returned status=false", ErrPanelAPI)
		}
	}

	// Check error status inside unwrapped envelope too (Baota 13.x).
	if st, ok := payload["status"].(bool); ok && !st {
		if msg := asString(payload["msg"]); msg != "" {
			return nil, fmt.Errorf("%w: %s", ErrPanelAPI, redactSensitivePEM(msg))
		}
	}

	certPEM := firstNonEmptyString(payload["csr"], payload["cert"], payload["pem"], top["csr"])
	keyPEM := firstNonEmptyString(payload["key"], payload["private_key"], top["key"])

	status := false
	if v, exists := payload["status"]; exists {
		status = parseBoolish(v)
	} else if v, exists := top["status"]; exists {
		status = parseBoolish(v)
	}
	if !status && certPEM != "" && keyPEM != "" && payload["status"] == nil && top["status"] == nil {
		status = true
	}

	info := &SiteSSLInfo{
		Status:  status,
		CertPEM: certPEM,
		KeyPEM:  keyPEM,
	}

	var certData map[string]any
	if m, ok := payload["cert_data"].(map[string]any); ok {
		certData = m
	} else if m, ok := top["cert_data"].(map[string]any); ok {
		certData = m
	}

	if certData != nil {
		info.Issuer = firstNonEmptyString(certData["issuer"], certData["issuer_O"], payload["issuer"])
		info.NotAfter = firstNonEmptyString(certData["notAfter"], certData["not_after"], certData["end_time"], certData["endtime"], payload["notAfter"])
		info.Subject = firstNonEmptyString(certData["subject"], firstSliceString(certData["dns"]), payload["subject"])
	} else {
		info.Issuer = firstNonEmptyString(payload["issuer"], top["issuer"])
		info.NotAfter = firstNonEmptyString(payload["notAfter"], payload["not_after"], payload["endtime"], top["notAfter"])
		info.Subject = firstNonEmptyString(payload["subject"], top["subject"])
	}

	return info, nil
}

// CreateReverseProxySite creates an official static/proxy site in Baota's DB
// (/site?action=AddSite) and configures its reverse proxy (/site?action=CreateProxy).
func (c *Client) CreateReverseProxySite(ctx context.Context, req CreateReverseProxyRequest) (*CreateReverseProxyResult, error) {
	domain, err := validateFQDN(req.Domain, "domain")
	if err != nil {
		return nil, err
	}
	proxyURL, err := validateProxyURL(req.ProxyURL)
	if err != nil {
		return nil, err
	}

	proxyName := sanitizeProxyName(req.ProxyName, domain)
	sitePath := "/www/wwwroot/" + domain
	note := sanitizeSiteNote(req.Note, proxyURL)

	// Step 1: Create official site in Baota DB via /site?action=AddSite.
	webnameJSON, err := json.Marshal(map[string]any{
		"domain":     domain,
		"domainlist": []string{},
		"count":      0,
	})
	if err != nil {
		return nil, fmt.Errorf("encode webname: %w", err)
	}

	addForm := url.Values{}
	addForm.Set("webname", string(webnameJSON))
	addForm.Set("path", sitePath)
	addForm.Set("type_id", "0")
	addForm.Set("type", "PHP")
	addForm.Set("version", "00")
	addForm.Set("port", "80")
	addForm.Set("ps", note)
	addForm.Set("ftp", "false")
	addForm.Set("sql", "false")
	addForm.Set("codeing", "utf8")

	addRaw, err := c.postForm(ctx, "/site?action=AddSite", addForm)
	if err != nil {
		return nil, err
	}
	if err := checkBaotaWriteResult(addRaw, "创建宝塔站点失败", domain); err != nil {
		return nil, err
	}

	// Step 2: Configure reverse proxy via /site?action=CreateProxy.
	cacheFlag := "0"
	if !req.DisableCache {
		// Dynamic reverse-proxy apps keep cache disabled by default ("0") for SSE/WS safety.
		cacheFlag = "0"
	}

	proxyForm := url.Values{}
	proxyForm.Set("sitename", domain)
	proxyForm.Set("proxyname", proxyName)
	proxyForm.Set("type", "1")
	proxyForm.Set("proxydir", "/")
	proxyForm.Set("proxysite", proxyURL)
	proxyForm.Set("todomain", "$host")
	proxyForm.Set("cache", cacheFlag)
	proxyForm.Set("cachetime", "1")
	proxyForm.Set("advanced", "0")
	proxyForm.Set("subfilter", `[{"sub1":"","sub2":""}]`)

	proxyRaw, err := c.postForm(ctx, "/site?action=CreateProxy", proxyForm)
	if err != nil {
		return nil, fmt.Errorf("站点 %s 已创建（%s），但配置反向代理失败: %w", domain, sitePath, err)
	}
	if err := checkBaotaWriteResult(proxyRaw, "配置反向代理失败", domain); err != nil {
		return nil, fmt.Errorf("站点 %s 已创建（%s），但配置反向代理失败: %w", domain, sitePath, err)
	}

	features := make([]string, 0, 2)
	if req.EnableWS {
		features = append(features, "WebSocket 友好")
	}
	if req.DisableCache {
		features = append(features, "禁用反代缓存")
	}
	msg := fmt.Sprintf("已在宝塔创建反向代理站点 %s -> %s（规则 %s）", domain, proxyURL, proxyName)
	if len(features) > 0 {
		msg += "（" + strings.Join(features, "，") + "）"
	}

	return &CreateReverseProxyResult{
		Domain:   domain,
		ProxyURL: proxyURL,
		SitePath: sitePath,
		Message:  msg,
	}, nil
}

// SetSiteSSL deploys an SSL certificate to a Baota site via /site?action=SetSSL
// and optionally enables Force HTTPS via /site?action=HttpToHttps.
// When CopyFromSite is set, CertPEM and KeyPEM are fetched inside Go via
// GetSiteSSL so private keys never enter LLM context or returned messages.
func (c *Client) SetSiteSSL(ctx context.Context, req SetSiteSSLRequest) (string, error) {
	siteName, err := validateFQDN(req.SiteName, "siteName")
	if err != nil {
		return "", err
	}

	var (
		certPEM string
		keyPEM  string
		srcSite string
	)

	if strings.TrimSpace(req.CopyFromSite) != "" {
		srcSite, err = validateFQDN(req.CopyFromSite, "copyFromSite")
		if err != nil {
			return "", err
		}
		sslInfo, err := c.GetSiteSSL(ctx, srcSite)
		if err != nil {
			return "", fmt.Errorf("获取源站点 %s SSL 证书失败: %w", srcSite, err)
		}
		if sslInfo == nil || !sslInfo.Status || strings.TrimSpace(sslInfo.CertPEM) == "" || strings.TrimSpace(sslInfo.KeyPEM) == "" {
			return "", fmt.Errorf("%w: 源站点 %s 未启用或缺少有效的 SSL 证书与私钥，无法复用", ErrPanelAPI, srcSite)
		}
		certPEM, err = validateCertPEM(sslInfo.CertPEM)
		if err != nil {
			return "", fmt.Errorf("%w: 源站点 %s 返回的 SSL 证书格式无效", ErrPanelAPI, srcSite)
		}
		keyPEM, err = validateKeyPEM(sslInfo.KeyPEM)
		if err != nil {
			return "", fmt.Errorf("%w: 源站点 %s 返回的 SSL 私钥格式无效", ErrPanelAPI, srcSite)
		}
	} else {
		certPEM, err = validateCertPEM(req.CertPEM)
		if err != nil {
			return "", err
		}
		keyPEM, err = validateKeyPEM(req.KeyPEM)
		if err != nil {
			return "", err
		}
	}

	setForm := url.Values{}
	setForm.Set("type", "1")
	setForm.Set("siteName", siteName)
	setForm.Set("key", keyPEM)
	setForm.Set("csr", certPEM)

	setRaw, err := c.postForm(ctx, "/site?action=SetSSL", setForm)
	if err != nil {
		return "", sanitizeError(err, keyPEM, certPEM)
	}
	if err := checkBaotaWriteResult(setRaw, "部署 SSL 证书失败", siteName, keyPEM, certPEM); err != nil {
		return "", err
	}

	httpsNote := ""
	if req.ForceHTTPS {
		httpsForm := url.Values{}
		httpsForm.Set("siteName", siteName)
		httpsRaw, httpsErr := c.postForm(ctx, "/site?action=HttpToHttps", httpsForm)
		if httpsErr != nil {
			return "", fmt.Errorf("SSL 证书已部署到 %s，但开启强制 HTTPS 失败: %w", siteName, sanitizeError(httpsErr, keyPEM, certPEM))
		}
		if err := checkBaotaWriteResult(httpsRaw, "开启强制 HTTPS 失败", siteName, keyPEM, certPEM); err != nil {
			if isFatalBaotaError(err) {
				return "", fmt.Errorf("SSL 证书已部署到 %s，但开启强制 HTTPS 失败: %w", siteName, err)
			}
			lower := strings.ToLower(err.Error())
			if strings.Contains(lower, "已开启") || strings.Contains(lower, "已启用") || strings.Contains(lower, "already") {
				httpsNote = "（强制 HTTPS 已处于开启状态）"
			} else {
				return "", fmt.Errorf("SSL 证书已部署到 %s，但开启强制 HTTPS 失败: %w", siteName, err)
			}
		} else {
			httpsNote = "（已开启强制 HTTPS）"
		}
	}

	if srcSite != "" {
		return redactSensitivePEM(fmt.Sprintf("已从站点 %s 复用 SSL 证书并部署至 %s%s", srcSite, siteName, httpsNote), keyPEM, certPEM), nil
	}
	return redactSensitivePEM(fmt.Sprintf("已为站点 %s 部署 SSL 证书%s", siteName, httpsNote), keyPEM, certPEM), nil
}

// --- Internal Response Helpers ---

func checkBaotaWriteResult(raw []byte, fallbackMsg, target string, secrets ...string) error {
	if err := checkBaotaError(raw); err != nil {
		cleanMsg := redactSensitivePEM(err.Error(), secrets...)
		if isAlreadyExistsMsg(cleanMsg) {
			return fmt.Errorf("%w: 站点 %s 已存在，请勿重复创建（%s）", ErrPanelAPI, target, trimSnippet(strings.TrimPrefix(cleanMsg, ErrPanelAPI.Error()+": "), 200))
		}
		return fmt.Errorf("%w: %s", ErrPanelAPI, strings.TrimPrefix(cleanMsg, ErrPanelAPI.Error()+": "))
	}

	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return fmt.Errorf("%w: %s: 宝塔返回非 JSON 响应", ErrPanelAPI, fallbackMsg)
	}

	if st, ok := obj["siteStatus"]; ok && !parseBoolish(st) {
		msg := firstNonEmptyString(obj["msg"], obj["data"])
		if msg == "" {
			msg = fallbackMsg
		}
		msg = redactSensitivePEM(msg, secrets...)
		if isAlreadyExistsMsg(msg) {
			return fmt.Errorf("%w: 站点 %s 已存在，请勿重复创建（%s）", ErrPanelAPI, target, trimSnippet(msg, 200))
		}
		return fmt.Errorf("%w: %s", ErrPanelAPI, msg)
	}

	// Some Baota 13.x endpoints wrap errors inside {"data":{"status":false,"msg":"..."}}
	// or {"message":{"status":false,"msg":"..."}}.
	for _, key := range []string{"data", "message"} {
		if inner, ok := obj[key].(map[string]any); ok {
			if st, exists := inner["status"]; exists && !parseBoolish(st) {
				msg := firstNonEmptyString(inner["msg"], inner["data"], obj["msg"])
				if msg == "" {
					msg = fallbackMsg
				}
				msg = redactSensitivePEM(msg, secrets...)
				if isAlreadyExistsMsg(msg) {
					return fmt.Errorf("%w: 站点 %s 已存在，请勿重复创建（%s）", ErrPanelAPI, target, trimSnippet(msg, 200))
				}
				return fmt.Errorf("%w: %s", ErrPanelAPI, msg)
			}
		}
	}

	return nil
}

func isAlreadyExistsMsg(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(msg, "已存在") || strings.Contains(lower, "already exists")
}

func sanitizeError(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	raw := err.Error()
	clean := redactSensitivePEM(raw, secrets...)
	if clean == raw {
		return err
	}
	return fmt.Errorf("%w: %s", ErrPanelAPI, clean)
}

func unwrapSSLEnvelope(top map[string]any) map[string]any {
	if hasSSLFields(top) {
		return top
	}
	for _, key := range []string{"data", "message"} {
		if m, ok := top[key].(map[string]any); ok {
			if hasSSLFields(m) {
				return m
			}
			if nested, ok := m["data"].(map[string]any); ok && hasSSLFields(nested) {
				return nested
			}
		}
	}
	return top
}

func hasSSLFields(m map[string]any) bool {
	for _, k := range []string{"csr", "key", "cert_data", "cert", "pem", "httpTohttps"} {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}

func parseBoolish(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case int:
		return x != 0
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "1" || s == "true" || s == "yes" || s == "on"
	default:
		return false
	}
}

func firstNonEmptyString(vals ...any) string {
	for _, v := range vals {
		if s := asString(v); s != "" {
			return s
		}
	}
	return ""
}

func firstSliceString(v any) string {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return ""
	}
	for _, item := range arr {
		if s := asString(item); s != "" {
			return s
		}
	}
	return ""
}
