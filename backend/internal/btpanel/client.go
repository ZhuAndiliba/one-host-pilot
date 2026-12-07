package btpanel

import (
	"context"
	"crypto/md5"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	DefaultTimeout = 6 * time.Second
	maxRespBytes   = 4 << 20 // 4 MiB
)

var (
	ErrInvalidInput      = errors.New("invalid bt-panel input")
	ErrUnsupportedAction = errors.New("unsupported bt-panel action")
	ErrPanelAPI          = errors.New("baota panel api error")
	errHTTPNotFound      = errors.New("baota endpoint not found (404)")

	portSpecRe  = regexp.MustCompile(`^\d{1,5}(:\d{1,5})?$`)
	numericIDRe = regexp.MustCompile(`^\d{1,12}$`)
	siteNameRe  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,254}$`)
	dbNameRe    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	sourceIPRe  = regexp.MustCompile(`^[0-9a-fA-F.:/,-]{0,128}$`)
)

// ValidatePanelURL validates that panelURL uses http:// or https:// with a host
// and returns the normalized URL without trailing slash.
func ValidatePanelURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("%w: panelUrl is required", ErrInvalidInput)
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("%w: invalid panelUrl: %v", ErrInvalidInput, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("%w: panelUrl must use http:// or https://", ErrInvalidInput)
	}
	if u.Host == "" {
		return "", fmt.Errorf("%w: panelUrl host is empty", ErrInvalidInput)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// ValidatePortSpec strictly validates a Baota firewall port specification
// matching ^\d{1,5}(:\d{1,5})?$ with each port in 1..65535.
func ValidatePortSpec(port string) error {
	port = strings.TrimSpace(port)
	if !portSpecRe.MatchString(port) {
		return fmt.Errorf("%w: invalid port %q (expected 1-65535 or start:end)", ErrInvalidInput, port)
	}
	parts := strings.Split(port, ":")
	p1, err := strconv.Atoi(parts[0])
	if err != nil || p1 < 1 || p1 > 65535 {
		return fmt.Errorf("%w: port out of range 1..65535: %q", ErrInvalidInput, port)
	}
	if len(parts) == 2 {
		p2, err := strconv.Atoi(parts[1])
		if err != nil || p2 < 1 || p2 > 65535 || p2 < p1 {
			return fmt.Errorf("%w: invalid port range %q", ErrInvalidInput, port)
		}
	}
	return nil
}

func validateNumericID(id, field string) (string, error) {
	id = strings.TrimSpace(id)
	if !numericIDRe.MatchString(id) {
		return "", fmt.Errorf("%w: %s must be a numeric id, got %q", ErrInvalidInput, field, id)
	}
	return id, nil
}

func validateSiteName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !siteNameRe.MatchString(name) {
		return "", fmt.Errorf("%w: invalid site name %q", ErrInvalidInput, name)
	}
	return name, nil
}

func validateDBName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !dbNameRe.MatchString(name) {
		return "", fmt.Errorf("%w: invalid database name %q", ErrInvalidInput, name)
	}
	return name, nil
}

func validateFirewallProtocol(proto string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(proto))
	if p == "" {
		return "tcp", nil
	}
	switch p {
	case "tcp", "udp", "tcp/udp":
		return p, nil
	default:
		return "", fmt.Errorf("%w: invalid protocol %q (expected tcp, udp, or tcp/udp)", ErrInvalidInput, proto)
	}
}

func validateFirewallPolicy(policy string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(policy))
	if p == "" {
		return "accept", nil
	}
	switch p {
	case "accept", "drop":
		return p, nil
	default:
		return "", fmt.Errorf("%w: invalid policy %q (expected accept or drop)", ErrInvalidInput, policy)
	}
}

func validateFirewallSource(src string) (string, error) {
	s := strings.TrimSpace(src)
	if s == "" || strings.EqualFold(s, "all") || s == "全部" {
		return "", nil
	}
	if !sourceIPRe.MatchString(s) {
		return "", fmt.Errorf("%w: invalid source address %q", ErrInvalidInput, src)
	}
	return s, nil
}

// SignRequest computes the official Baota API signature:
// request_time = unix seconds, request_token = md5(request_time + md5(api_sk)).
func SignRequest(apiKey string, unixSec int64) (string, string) {
	reqTime := strconv.FormatInt(unixSec, 10)
	keyHash := md5Hex(apiKey)
	token := md5Hex(reqTime + keyHash)
	return reqTime, token
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Client talks to a single host's Baota Panel official HTTP API using stdlib only.
// Supports both Baota 13.x (/mod/docker/com/*, /safe/firewall/*, pgsql_manager)
// and legacy Baota (/data?action=getData, /site, /firewall, /database) seamlessly.
type Client struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
	now        func() time.Time
}

var (
	sharedTransport         = newSharedTransport(false)
	sharedInsecureTransport = newSharedTransport(true)
)

func newSharedTransport(skipTLSVerify bool) *http.Transport {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	tr.MaxIdleConns = 8
	tr.MaxIdleConnsPerHost = 2
	tr.MaxConnsPerHost = 4
	tr.IdleConnTimeout = 15 * time.Second
	tr.ResponseHeaderTimeout = 10 * time.Second
	if tr.TLSClientConfig == nil {
		tr.TLSClientConfig = &tls.Config{}
	}
	tr.TLSClientConfig.InsecureSkipVerify = skipTLSVerify //nolint:gosec // user-controlled option for self-signed Baota panel certs
	return tr
}

// NewClient constructs a Baota Panel HTTP API client reusing a package-level
// bounded *http.Transport (never creating per-request transports that leak
// keep-alive sockets).
func NewClient(panelURL, apiKey string, skipTLSVerify bool, timeout time.Duration) (*Client, error) {
	normalized, err := ValidatePanelURL(panelURL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("%w: apiKey is required", ErrInvalidInput)
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	jar, _ := cookiejar.New(nil)
	tr := sharedTransport
	if skipTLSVerify {
		tr = sharedInsecureTransport
	}

	return &Client{
		baseURL: normalized,
		apiKey:  strings.TrimSpace(apiKey),
		httpClient: &http.Client{
			Jar:       jar,
			Transport: tr,
			Timeout:   timeout,
		},
		now: time.Now,
	}, nil
}

// SetClock overrides the timestamp source for deterministic signature tests.
func (c *Client) SetClock(fn func() time.Time) {
	if fn != nil {
		c.now = fn
	}
}

func (c *Client) postForm(ctx context.Context, pathAndQuery string, extra url.Values) ([]byte, error) {
	body, _, err := c.postFormSigned(ctx, pathAndQuery, extra)
	return body, err
}

func (c *Client) postFormSigned(ctx context.Context, pathAndQuery string, extra url.Values) ([]byte, string, error) {
	reqTime, reqToken := SignRequest(c.apiKey, c.now().Unix())
	form := url.Values{}
	for k, vals := range extra {
		for _, v := range vals {
			form.Add(k, v)
		}
	}
	form.Set("request_time", reqTime)
	form.Set("request_token", reqToken)

	endpoint := c.baseURL + pathAndQuery
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, reqToken, fmt.Errorf("build baota request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, reqToken, fmt.Errorf("request baota api %s: %w", pathAndQuery, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRespBytes))
	if err != nil {
		return nil, reqToken, fmt.Errorf("read baota response: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return body, reqToken, fmt.Errorf("%w: %s", errHTTPNotFound, pathAndQuery)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return body, reqToken, fmt.Errorf("%w: http %d: %s", ErrPanelAPI, resp.StatusCode, trimSnippet(string(body), 240))
	}
	return body, reqToken, nil
}

// checkBaotaError inspects standard Baota JSON error payloads like {"status":false,"msg":"..."}.
func checkBaotaError(raw []byte) error {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil
	}
	if st, ok := obj["status"]; ok {
		if b, isBool := st.(bool); isBool && !b {
			msg := asString(obj["msg"])
			if msg == "" {
				msg = asString(obj["data"])
			}
			if msg == "" {
				msg = "baota panel returned status=false"
			}
			return fmt.Errorf("%w: %s", ErrPanelAPI, msg)
		}
	}
	return nil
}

// isFatalBaotaError returns true for authentication, IP-ban, lockout, timeout,
// or transport errors where issuing additional Baota API calls would be futile
// and could trip Baota's 20-failure 1-hour IP ban.
func isFatalBaotaError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return true
	}
	lower := strings.ToLower(err.Error())
	for _, marker := range []string{
		"密钥校验失败",
		"禁止",
		"ip校验失败",
		"ip白名单",
		"非法请求",
		"接口未开启",
		"api未开启",
		"connection refused",
		"no such host",
		"i/o timeout",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// extractRowList parses Baota list responses across legacy and 13.x formats:
// bare `[...]`, `{"data":[...]}`, `{"data":{"data":[...]}}`, `{"message":{"data":[...]}}`.
func extractRowList(raw []byte) ([]map[string]any, error) {
	var arr []map[string]any
	if err := json.Unmarshal(raw, &arr); err == nil {
		if arr == nil {
			return []map[string]any{}, nil
		}
		return arr, nil
	}

	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}

	if list, ok := extractMapSlice(obj["data"]); ok {
		return list, nil
	}
	if msgObj, ok := obj["message"].(map[string]any); ok {
		if list, ok := extractMapSlice(msgObj["data"]); ok {
			return list, nil
		}
	}
	return []map[string]any{}, nil
}

func extractMapSlice(v any) ([]map[string]any, bool) {
	switch x := v.(type) {
	case []any:
		out := make([]map[string]any, 0, len(x))
		for _, item := range x {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out, true
	case map[string]any:
		return extractMapSlice(x["data"])
	default:
		return nil, false
	}
}

// GetSystemTotal calls /system?action=GetSystemTotal.
func (c *Client) GetSystemTotal(ctx context.Context) (*protocol.BtSystemInfo, error) {
	raw, err := c.postForm(ctx, "/system?action=GetSystemTotal", nil)
	if err != nil {
		return nil, err
	}
	if err := checkBaotaError(raw); err != nil {
		return nil, err
	}

	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("parse GetSystemTotal: %w", err)
	}
	return &protocol.BtSystemInfo{
		System:        asString(obj["system"]),
		Version:       asString(obj["version"]),
		MemTotalMB:    asFloatPtr(obj["memTotal"]),
		MemRealUsedMB: asFloatPtr(obj["memRealUsed"]),
	}, nil
}

func (c *Client) fetchTableRows(ctx context.Context, table string) ([]map[string]any, error) {
	form := url.Values{}
	form.Set("table", table)
	form.Set("limit", "200")
	form.Set("p", "1")
	raw, err := c.postForm(ctx, "/data?action=getData&table="+url.QueryEscape(table), form)
	if err != nil {
		return nil, err
	}
	if err := checkBaotaError(raw); err != nil {
		return nil, err
	}
	rows, err := extractRowList(raw)
	if err != nil {
		return nil, fmt.Errorf("parse getData(%s): %w", table, err)
	}
	return rows, nil
}

func (c *Client) listLegacySites(ctx context.Context) ([]protocol.BtSite, error) {
	rows, err := c.fetchTableRows(ctx, "sites")
	if err != nil {
		return nil, err
	}
	out := make([]protocol.BtSite, 0, len(rows))
	for _, r := range rows {
		out = append(out, protocol.BtSite{
			ID:          asInt(r["id"]),
			Name:        asString(r["name"]),
			Path:        asString(r["path"]),
			Status:      normalizeStatus(r["status"]),
			PS:          asString(r["ps"]),
			Addtime:     formatBaotaTime(r["addtime"]),
			Edate:       asString(r["edate"]),
			ProjectType: asString(r["project_type"]),
		})
	}
	return out, nil
}

// listDockerSites queries Baota 13.x Docker sites via /mod/docker/com/get_site_list.
func (c *Client) listDockerSites(ctx context.Context) ([]protocol.BtSite, error) {
	form := url.Values{}
	form.Set("p", "1")
	form.Set("row", "200")
	form.Set("type", "all")

	raw, err := c.postForm(ctx, "/mod/docker/com/get_site_list", form)
	if err != nil {
		return nil, err
	}
	if err := checkBaotaError(raw); err != nil {
		return nil, err
	}
	rows, err := extractRowList(raw)
	if err != nil {
		return nil, fmt.Errorf("parse docker_sites: %w", err)
	}

	out := make([]protocol.BtSite, 0, len(rows))
	for _, r := range rows {
		path := asString(r["proxy_pass"])
		if path == "" {
			path = asString(r["path"])
		}
		if path == "" {
			path = asString(r["conf_path"])
		}
		ps := asString(r["remark"])
		if ps == "" {
			ps = asString(r["ps"])
		}
		rawType := asString(r["type"])
		projType := "Docker"
		switch strings.ToLower(rawType) {
		case "proxy", "反向代理":
			projType = "Docker反代"
		case "", "app", "docker应用", "docker":
			projType = "Docker"
		default:
			projType = "Docker · " + rawType
		}

		out = append(out, protocol.BtSite{
			ID:          asInt(r["id"]),
			Name:        asString(r["name"]),
			Path:        path,
			Status:      normalizeStatus(r["status"]),
			PS:          ps,
			Addtime:     formatBaotaTime(r["addtime"]),
			Edate:       asString(r["edate"]),
			ProjectType: projType,
		})
	}
	return out, nil
}

// ListSites merges legacy Baota websites (PHP/Node/HTML) and Baota 13.x Docker
// sites, gracefully tolerating older panels that do not expose /mod/docker/com/*.
func (c *Client) ListSites(ctx context.Context) ([]protocol.BtSite, error) {
	legacy, legacyErr := c.listLegacySites(ctx)
	if legacyErr != nil && isFatalBaotaError(legacyErr) {
		return nil, legacyErr
	}
	dockerSites, dockerErr := c.listDockerSites(ctx)
	if dockerErr != nil && (isFatalBaotaError(dockerErr) || ctx.Err() != nil) {
		return nil, dockerErr
	}

	if legacyErr != nil && dockerErr != nil {
		return nil, legacyErr
	}

	merged := make([]protocol.BtSite, 0, len(legacy)+len(dockerSites))
	seen := make(map[string]struct{}, len(legacy)+len(dockerSites))

	for _, s := range legacy {
		key := strings.ToLower(strings.TrimSpace(s.Name))
		if key != "" {
			seen[key] = struct{}{}
		}
		merged = append(merged, s)
	}
	for _, s := range dockerSites {
		key := strings.ToLower(strings.TrimSpace(s.Name))
		if key != "" {
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
		}
		merged = append(merged, s)
	}
	return merged, nil
}

func (c *Client) listLegacyFirewallRules(ctx context.Context) ([]protocol.BtFirewallRule, error) {
	rows, err := c.fetchTableRows(ctx, "firewall")
	if err != nil {
		return nil, err
	}
	out := make([]protocol.BtFirewallRule, 0, len(rows))
	for _, r := range rows {
		st := normalizeStatus(r["status"])
		if st == "" {
			st = "1"
		}
		out = append(out, protocol.BtFirewallRule{
			ID:       asInt(r["id"]),
			Port:     asString(r["port"]),
			Protocol: "tcp",
			Types:    "accept",
			PS:       asString(r["ps"]),
			Addtime:  formatBaotaTime(r["addtime"]),
			Status:   st,
		})
	}
	return out, nil
}

func (c *Client) listFirewallNewRules(ctx context.Context) ([]protocol.BtFirewallRule, error) {
	dataJSON, _ := json.Marshal(map[string]any{
		"p":     1,
		"limit": 200,
	})
	form := url.Values{}
	form.Set("data", string(dataJSON))

	raw, err := c.postForm(ctx, "/safe/firewall/get_rules_list", form)
	if err != nil {
		return nil, err
	}
	if err := checkBaotaError(raw); err != nil {
		return nil, err
	}
	rows, err := extractRowList(raw)
	if err != nil {
		return nil, fmt.Errorf("parse firewall_new: %w", err)
	}

	out := make([]protocol.BtFirewallRule, 0, len(rows))
	for _, r := range rows {
		port := asString(r["ports"])
		if port == "" {
			port = asString(r["port"])
		}
		proto := strings.ToLower(asString(r["protocol"]))
		if proto == "" {
			proto = "tcp"
		}
		policy := strings.ToLower(asString(r["types"]))
		if policy == "" {
			policy = "accept"
		}
		ps := asString(r["brief"])
		if ps == "" {
			ps = asString(r["ps"])
		}
		out = append(out, protocol.BtFirewallRule{
			ID:       asInt(r["id"]),
			Port:     port,
			Protocol: proto,
			Types:    policy,
			Source:   asString(r["address"]),
			PS:       ps,
			Addtime:  formatBaotaTime(r["addtime"]),
			Status:   "1",
		})
	}
	return out, nil
}

// ListFirewallRules prefers Baota 13.x firewall_new (/safe/firewall/get_rules_list),
// backfilling any missing port remarks from legacy table=firewall (e.g. 5432 ->
// PgSQL数据库端口放行), and falls back cleanly to legacy table=firewall on older panels.
func (c *Client) ListFirewallRules(ctx context.Context) ([]protocol.BtFirewallRule, error) {
	legacyRules, legacyErr := c.listLegacyFirewallRules(ctx)
	if legacyErr != nil && isFatalBaotaError(legacyErr) {
		return nil, legacyErr
	}
	legacyRemarks := make(map[string]string, len(legacyRules))
	for _, r := range legacyRules {
		p := strings.TrimSpace(r.Port)
		if p != "" && strings.TrimSpace(r.PS) != "" {
			legacyRemarks[p] = strings.TrimSpace(r.PS)
		}
	}

	newRules, newErr := c.listFirewallNewRules(ctx)
	if newErr == nil && len(newRules) > 0 {
		for i := range newRules {
			if strings.TrimSpace(newRules[i].PS) == "" {
				if remark, ok := legacyRemarks[strings.TrimSpace(newRules[i].Port)]; ok {
					newRules[i].PS = remark
				}
			}
		}
		return newRules, nil
	}
	if newErr == nil && legacyErr != nil {
		return newRules, nil
	}
	if legacyErr == nil {
		return legacyRules, nil
	}
	return nil, newErr
}

// ListCrontabs fetches Baota scheduled tasks.
func (c *Client) ListCrontabs(ctx context.Context) ([]protocol.BtCrontab, error) {
	rows, err := c.fetchTableRows(ctx, "crontab")
	if err != nil {
		return nil, err
	}
	out := make([]protocol.BtCrontab, 0, len(rows))
	for _, r := range rows {
		cycle := asString(r["cycle"])
		if cycle == "" {
			cycle = formatCrontabCycle(r)
		}
		out = append(out, protocol.BtCrontab{
			ID:      asInt(r["id"]),
			Name:    asString(r["name"]),
			Type:    asString(r["type"]),
			Cycle:   cycle,
			Status:  normalizeStatus(r["status"]),
			Addtime: formatBaotaTime(r["addtime"]),
			Echo:    asString(r["echo"]),
		})
	}
	return out, nil
}

func (c *Client) listMySQLDatabases(ctx context.Context) ([]protocol.BtDatabase, error) {
	rows, err := c.fetchTableRows(ctx, "databases")
	if err != nil {
		return nil, err
	}
	out := make([]protocol.BtDatabase, 0, len(rows))
	for _, r := range rows {
		dbType := asString(r["type"])
		if dbType == "" || strings.EqualFold(dbType, "mysql") {
			dbType = "MySQL"
		}
		out = append(out, protocol.BtDatabase{
			ID:          asInt(r["id"]),
			Name:        asString(r["name"]),
			Username:    asString(r["username"]),
			Type:        dbType,
			PS:          asString(r["ps"]),
			Addtime:     formatBaotaTime(r["addtime"]),
			BackupCount: asInt(r["backup_count"]),
		})
	}
	return out, nil
}

// listPgSQLDatabases queries Baota 13's native /database/pgsql/get_list AND
// the pgsql_manager plugin (/plugin?action=a&name=pgsql_manager&s=get_database_list).
// Security invariant: NEVER reads, logs, or returns any database password field.
func (c *Client) listPgSQLDatabases(ctx context.Context) ([]protocol.BtDatabase, error) {
	var (
		out      = make([]protocol.BtDatabase, 0)
		seen     = make(map[string]struct{})
		anyOK    bool
		firstErr error
	)

	appendRows := func(rows []map[string]any, syntheticBase int) {
		for i, r := range rows {
			name := asString(r["name"])
			if name == "" {
				name = asString(r["database"])
			}
			if name == "" {
				continue
			}
			key := strings.ToLower(name)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}

			id := asInt(r["id"])
			if id == 0 {
				id = syntheticBase + i + 1
			}
			ps := asString(r["ps"])
			if ps == "" {
				if listenIP := asString(r["listen_ip"]); listenIP != "" {
					ps = "监听权限: " + listenIP
				}
			}
			out = append(out, protocol.BtDatabase{
				ID:          id,
				Name:        name,
				Username:    asString(r["username"]),
				Type:        "PostgreSQL",
				PS:          ps,
				Addtime:     formatBaotaTime(r["addtime"]),
				BackupCount: asInt(r["backup_count"]),
			})
		}
	}

	// 1. Baota 13 built-in PgSQL module (/database/pgsql/get_list)
	modelData, _ := json.Marshal(map[string]any{"p": 1, "limit": 200})
	modelForm := url.Values{}
	modelForm.Set("data", string(modelData))
	if raw, err := c.postForm(ctx, "/database/pgsql/get_list", modelForm); err == nil {
		if baotaErr := checkBaotaError(raw); baotaErr == nil {
			if rows, parseErr := extractRowList(raw); parseErr == nil {
				anyOK = true
				appendRows(rows, 200000)
			}
		} else if isFatalBaotaError(baotaErr) {
			return nil, baotaErr
		}
	} else {
		if isFatalBaotaError(err) {
			return nil, err
		}
		firstErr = err
	}

	// 2. Baota pgsql_manager plugin (/plugin?action=a&name=pgsql_manager&s=get_database_list)
	if raw, err := c.postForm(ctx, "/plugin?action=a&name=pgsql_manager&s=get_database_list", nil); err == nil {
		if baotaErr := checkBaotaError(raw); baotaErr == nil {
			if rows, parseErr := extractRowList(raw); parseErr == nil {
				anyOK = true
				appendRows(rows, 100000)
			}
		} else if isFatalBaotaError(baotaErr) {
			return nil, baotaErr
		}
	} else if firstErr == nil {
		firstErr = err
	}

	if !anyOK && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// ListDatabases merges legacy MySQL databases (table=databases) and Baota
// pgsql_manager PostgreSQL databases, ignoring pgsql_manager if not installed.
func (c *Client) ListDatabases(ctx context.Context) ([]protocol.BtDatabase, error) {
	mysqlDBs, mysqlErr := c.listMySQLDatabases(ctx)
	if mysqlErr != nil && isFatalBaotaError(mysqlErr) {
		return nil, mysqlErr
	}
	pgDBs, pgErr := c.listPgSQLDatabases(ctx)

	if mysqlErr != nil && pgErr != nil {
		return nil, mysqlErr
	}

	merged := make([]protocol.BtDatabase, 0, len(mysqlDBs)+len(pgDBs))
	seen := make(map[string]struct{}, len(mysqlDBs)+len(pgDBs))

	for _, d := range mysqlDBs {
		key := strings.ToLower(d.Type) + ":" + strings.ToLower(d.Name)
		seen[key] = struct{}{}
		merged = append(merged, d)
	}
	for _, d := range pgDBs {
		key := strings.ToLower(d.Type) + ":" + strings.ToLower(d.Name)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		merged = append(merged, d)
	}
	return merged, nil
}

// FetchOverview retrieves system info and all 4 resource tables, recording
// per-table failures in Warnings so partial results still render cleanly.
func (c *Client) FetchOverview(ctx context.Context, binding protocol.BtPanelBinding) (protocol.BtPanelOverview, error) {
	overview := protocol.BtPanelOverview{
		Binding:       binding,
		Sites:         []protocol.BtSite{},
		Projects:      []protocol.BtProject{},
		FirewallRules: []protocol.BtFirewallRule{},
		Crontabs:      []protocol.BtCrontab{},
		Databases:     []protocol.BtDatabase{},
		FetchedAt:     c.now().UTC().Format(time.RFC3339),
		Warnings:      []string{},
	}

	sysInfo, err := c.GetSystemTotal(ctx)
	if err != nil {
		overview.Warnings = append(overview.Warnings, fmt.Sprintf("系统概览拉取失败：%v", err))
		// Fail-fast circuit breaker: on auth/IP-ban/transport failure, STOP immediately
		// so we never fire 10+ sub-requests and trip Baota's 20-failure IP ban.
		if isFatalBaotaError(err) {
			return overview, nil
		}
	} else {
		overview.System = sysInfo
		if sysInfo.Version != "" {
			overview.Binding.BtVersion = sysInfo.Version
		}
	}

	if sites, err := c.ListSites(ctx); err != nil {
		overview.Warnings = append(overview.Warnings, fmt.Sprintf("站点列表拉取失败：%v", err))
		if isFatalBaotaError(err) {
			return overview, nil
		}
	} else {
		overview.Sites = sites
	}

	if projects, err := c.ListProjects(ctx); err != nil {
		overview.Warnings = append(overview.Warnings, fmt.Sprintf("项目管理列表拉取失败：%v", err))
		if isFatalBaotaError(err) {
			return overview, nil
		}
	} else {
		overview.Projects = projects
	}

	if rules, err := c.ListFirewallRules(ctx); err != nil {
		overview.Warnings = append(overview.Warnings, fmt.Sprintf("防火墙规则拉取失败：%v", err))
		if isFatalBaotaError(err) {
			return overview, nil
		}
	} else {
		overview.FirewallRules = rules
	}

	if crons, err := c.ListCrontabs(ctx); err != nil {
		overview.Warnings = append(overview.Warnings, fmt.Sprintf("计划任务拉取失败：%v", err))
		if isFatalBaotaError(err) {
			return overview, nil
		}
	} else {
		overview.Crontabs = crons
	}

	if dbs, err := c.ListDatabases(ctx); err != nil {
		overview.Warnings = append(overview.Warnings, fmt.Sprintf("数据库列表拉取失败：%v", err))
	} else {
		overview.Databases = dbs
	}

	return overview, nil
}

// ExecuteAction runs one of the 7 strictly allowlisted Baota panel write actions,
// routing Baota 13.x Docker sites, firewall_new, and pgsql_manager accurately
// with graceful fallback to legacy Baota endpoints.
func (c *Client) ExecuteAction(ctx context.Context, req protocol.BtPanelActionRequest) (string, error) {
	action := strings.ToLower(strings.TrimSpace(req.Action))
	params := req.Params
	if params == nil {
		params = map[string]string{}
	}

	var (
		endpoint         string
		form             = url.Values{}
		fallbackEndpoint string
		fallbackForm     url.Values
	)

	switch action {
	case "bt_site_start", "bt_site_stop":
		idVal := strings.TrimSpace(req.TargetID)
		if idVal == "" {
			idVal = strings.TrimSpace(params["id"])
		}
		id, err := validateNumericID(idVal, "id")
		if err != nil {
			return "", err
		}
		nameVal := strings.TrimSpace(params["name"])
		if nameVal == "" {
			nameVal = strings.TrimSpace(req.TargetLabel)
		}
		name, err := validateSiteName(nameVal)
		if err != nil {
			return "", err
		}

		if strings.Contains(strings.ToLower(params["projectType"]), "docker") {
			statusVal := "1"
			if action == "bt_site_stop" {
				statusVal = "0"
			}
			form.Set("id", id)
			form.Set("site_name", name)
			form.Set("status", statusVal)
			endpoint = "/mod/docker/com/set_site_status"
		} else {
			form.Set("id", id)
			form.Set("name", name)
			if action == "bt_site_start" {
				endpoint = "/site?action=SiteStart"
			} else {
				endpoint = "/site?action=SiteStop"
			}
		}

	case "bt_firewall_add":
		port := strings.TrimSpace(params["port"])
		if port == "" {
			port = strings.TrimSpace(req.TargetLabel)
		}
		if err := ValidatePortSpec(port); err != nil {
			return "", err
		}
		proto, err := validateFirewallProtocol(params["protocol"])
		if err != nil {
			return "", err
		}
		policy, err := validateFirewallPolicy(params["types"])
		if err != nil {
			return "", err
		}
		src := params["source"]
		if src == "" {
			src = params["address"]
		}
		source, err := validateFirewallSource(src)
		if err != nil {
			return "", err
		}
		ps := strings.TrimSpace(params["ps"])
		if len(ps) > 200 {
			ps = ps[:200]
		}

		// Primary: Baota 13 firewall_new (/safe/firewall/create_rules)
		dataJSON, _ := json.Marshal(map[string]string{
			"protocol": proto,
			"ports":    port,
			"types":    policy,
			"source":   source,
			"brief":    ps,
		})
		form.Set("data", string(dataJSON))
		endpoint = "/safe/firewall/create_rules"

		// Fallback for legacy Baota hosts
		fallbackEndpoint = "/firewall?action=AddAcceptPort"
		fallbackForm = url.Values{}
		fallbackForm.Set("port", port)
		fallbackForm.Set("ps", ps)
		fallbackForm.Set("type", "port")

	case "bt_firewall_del":
		idVal := strings.TrimSpace(req.TargetID)
		if idVal == "" {
			idVal = strings.TrimSpace(params["id"])
		}
		id, err := validateNumericID(idVal, "id")
		if err != nil {
			return "", err
		}
		port := strings.TrimSpace(params["port"])
		if port == "" {
			port = strings.TrimSpace(req.TargetLabel)
		}
		if err := ValidatePortSpec(port); err != nil {
			return "", err
		}
		proto, err := validateFirewallProtocol(params["protocol"])
		if err != nil {
			return "", err
		}
		policy, err := validateFirewallPolicy(params["types"])
		if err != nil {
			return "", err
		}
		addr := params["address"]
		if addr == "" {
			addr = params["source"]
		}
		address, err := validateFirewallSource(addr)
		if err != nil {
			return "", err
		}

		// Primary: Baota 13 firewall_new (/safe/firewall/remove_rules)
		dataJSON, _ := json.Marshal(map[string]string{
			"id":       id,
			"address":  address,
			"protocol": proto,
			"ports":    port,
			"types":    policy,
		})
		form.Set("data", string(dataJSON))
		endpoint = "/safe/firewall/remove_rules"

		// Fallback for legacy Baota hosts
		fallbackEndpoint = "/firewall?action=DelAcceptPort"
		fallbackForm = url.Values{}
		fallbackForm.Set("id", id)
		fallbackForm.Set("port", port)

	case "bt_crontab_run":
		idVal := strings.TrimSpace(req.TargetID)
		if idVal == "" {
			idVal = strings.TrimSpace(params["id"])
		}
		id, err := validateNumericID(idVal, "id")
		if err != nil {
			return "", err
		}
		form.Set("id", id)
		endpoint = "/crontab?action=StartTask"

	case "bt_crontab_toggle":
		idVal := strings.TrimSpace(req.TargetID)
		if idVal == "" {
			idVal = strings.TrimSpace(params["id"])
		}
		id, err := validateNumericID(idVal, "id")
		if err != nil {
			return "", err
		}
		form.Set("id", id)
		endpoint = "/crontab?action=set_cron_status"

	case "bt_database_backup":
		dbType := strings.ToLower(strings.TrimSpace(params["dbType"] + " " + params["type"]))
		if strings.Contains(dbType, "postgres") || strings.Contains(dbType, "pgsql") {
			nameVal := strings.TrimSpace(params["name"])
			if nameVal == "" {
				nameVal = strings.TrimSpace(req.TargetLabel)
			}
			dbName, err := validateDBName(nameVal)
			if err != nil {
				return "", err
			}
			form.Set("database", dbName)
			endpoint = "/plugin?action=a&name=pgsql_manager&s=pgsql_back"
		} else {
			idVal := strings.TrimSpace(req.TargetID)
			if idVal == "" {
				idVal = strings.TrimSpace(params["id"])
			}
			id, err := validateNumericID(idVal, "id")
			if err != nil {
				return "", err
			}
			form.Set("id", id)
			endpoint = "/database?action=ToBackup"
		}

	case "bt_project_start", "bt_project_stop", "bt_project_restart":
		name := strings.TrimSpace(params["name"])
		if name == "" {
			name = strings.TrimSpace(req.TargetLabel)
		}
		if name == "" {
			name = strings.TrimSpace(req.TargetID)
		}
		projType := strings.TrimSpace(params["projectType"])
		if projType == "" {
			projType = strings.TrimSpace(params["type"])
		}
		verb := strings.TrimPrefix(action, "bt_project_")
		return c.ProjectAction(ctx, projType, name, verb)

	default:
		return "", fmt.Errorf("%w: %q", ErrUnsupportedAction, action)
	}

	raw, err := c.postForm(ctx, endpoint, form)
	if err != nil && errors.Is(err, errHTTPNotFound) && fallbackEndpoint != "" {
		raw, err = c.postForm(ctx, fallbackEndpoint, fallbackForm)
	}
	if err != nil {
		return trimSnippet(string(raw), 512), err
	}
	if err := checkBaotaError(raw); err != nil {
		return trimSnippet(string(raw), 512), err
	}

	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err == nil {
		if msg := asString(obj["msg"]); msg != "" {
			return msg, nil
		}
		if d := asString(obj["data"]); d != "" {
			return d, nil
		}
	}
	return trimSnippet(string(raw), 512), nil
}

// ============================================================================
// Flexible Baota JSON Coercion Helpers
// ============================================================================

func asString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "1"
		}
		return "0"
	default:
		return fmt.Sprintf("%v", x)
	}
}

func asInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	default:
		return 0
	}
}

func asFloatPtr(v any) *float64 {
	switch x := v.(type) {
	case float64:
		f := x
		return &f
	case int:
		f := float64(x)
		return &f
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return &f
		}
		return nil
	default:
		return nil
	}
}

func normalizeStatus(v any) string {
	s := strings.ToLower(asString(v))
	switch s {
	case "1", "true", "running", "active", "enable", "enabled":
		return "1"
	case "0", "false", "stopped", "stop", "disable", "disabled":
		return "0"
	default:
		return s
	}
}

func formatBaotaTime(v any) string {
	s := asString(v)
	if s == "" {
		return ""
	}
	// Baota 13 docker_sites stores unix seconds as integer/string (e.g. 1730000000).
	if ts, err := strconv.ParseInt(s, 10, 64); err == nil && ts >= 1000000000 && ts < 9999999999 {
		return time.Unix(ts, 0).Format("2006-01-02 15:04:05")
	}
	return s
}

func formatCrontabCycle(r map[string]any) string {
	t := strings.ToLower(asString(r["type"]))
	w1 := asString(r["where1"])
	hour := asInt(r["where_hour"])
	min := asInt(r["where_minute"])
	switch t {
	case "day":
		return fmt.Sprintf("每天 %02d:%02d", hour, min)
	case "day-n":
		return fmt.Sprintf("每 %s 天 %02d:%02d", w1, hour, min)
	case "hour":
		return fmt.Sprintf("每小时第 %d 分", min)
	case "hour-n":
		return fmt.Sprintf("每 %s 小时第 %d 分", w1, min)
	case "minute-n":
		return fmt.Sprintf("每 %s 分钟", w1)
	case "week":
		return fmt.Sprintf("每周 %s %02d:%02d", w1, hour, min)
	case "month":
		return fmt.Sprintf("每月 %s 日 %02d:%02d", w1, hour, min)
	default:
		return t
	}
}

func trimSnippet(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
