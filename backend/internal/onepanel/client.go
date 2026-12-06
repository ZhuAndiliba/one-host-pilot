// Package onepanel 封装 1Panel API v1 和 v2 的固定查询与受控操作。
package onepanel

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	ErrAddress     = errors.New("invalid panel address")
	ErrVersion     = errors.New("unsupported 1Panel API version")
	ErrCredentials = errors.New("invalid panel credentials")
	ErrAuth        = errors.New("panel rejected authentication")
	ErrRoute       = errors.New("panel API route unavailable")
	ErrTimeout     = errors.New("panel request timed out")
	ErrNetwork     = errors.New("panel connection failed")
	ErrResponse    = errors.New("unexpected panel response")
)

const (
	APIV1             = "v1"
	APIV2             = "v2"
	maxResponseBytes  = 8 << 20
	panelWriteTimeout = 45 * time.Second
)

var panelHTTP = &http.Client{
	Transport: &http.Transport{
		// 主控直连配置的地址，不经环境代理，也不转发到重定向目标。
		DialContext:         (&net.Dialer{Timeout: 4 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout: 4 * time.Second,
		IdleConnTimeout:     60 * time.Second,
		MaxIdleConns:        16,
	},
	Timeout:       8 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type Client struct {
	origin     string
	prefix     string
	apiKey     string
	keyID      string
	now        func() time.Time
	writeGuard func(context.Context) (release func(), err error)
}

func NewClient(address, apiVersion, apiKey, keyID string, now func() time.Time) (*Client, error) {
	prefix := ""
	switch apiVersion {
	case APIV1:
		prefix, keyID = "/api/v1", ""
	case APIV2:
		prefix = "/api/v2"
	default:
		return nil, ErrVersion
	}
	origin, err := NormalizeAddress(address)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(apiKey) == "" || len(keyID) > 128 || strings.ContainsFunc(keyID, func(r rune) bool {
		return r < '!' || r > '~'
	}) {
		return nil, ErrCredentials
	}
	if now == nil {
		now = time.Now
	}
	return &Client{origin: origin, prefix: prefix, apiKey: apiKey, keyID: keyID, now: now}, nil
}

// WithWriteGuard 返回仅在发送写请求前调用 guard 的浅拷贝，不修改原客户端。
// guard 返回错误时不发送请求；若成功返回 release，则在该次请求处理完响应或失败后调用。
func (c *Client) WithWriteGuard(guard func(context.Context) (release func(), err error)) *Client {
	copy := *c
	copy.writeGuard = guard
	return &copy
}

// NormalizeAddress 返回实际发送签名请求的面板源地址。
func NormalizeAddress(address string) (string, error) {
	address = strings.TrimSpace(address)
	u, err := url.Parse(address)
	if err != nil || len(address) > 512 || strings.ContainsAny(address, "?#") ||
		(u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return "", ErrAddress
	}
	return u.Scheme + "://" + u.Host, nil
}

type SystemInfo struct {
	OS       string `json:"os"`
	Platform string `json:"platform"`
}

func (c *Client) Check(ctx context.Context) (SystemInfo, error) {
	var info SystemInfo
	if err := c.read(ctx, http.MethodGet, "/dashboard/base/os", nil, &info); err != nil {
		return SystemInfo{}, err
	}
	if strings.TrimSpace(info.OS) == "" {
		return SystemInfo{}, ErrResponse
	}
	return info, nil
}

const PageSize = 50

type Page[T any] struct {
	Total int64 `json:"total"`
	Items []T   `json:"items"`
}

type App struct {
	ID                  uint64 `json:"id"`
	Name                string `json:"name"`
	AppKey              string `json:"appKey"`
	OpenRestyResponsive bool   `json:"openRestyResponsive,omitempty"`
}

type installedApp struct {
	ID   uint64 `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

func (c *Client) installedApps(ctx context.Context) ([]installedApp, error) {
	// 不使用 installed/search：例如 v2.5.1 即使 sync:false 也可能写回应用状态。
	var apps []installedApp
	err := c.read(ctx, http.MethodGet, "/apps/installed/list", nil, &apps)
	return apps, err
}

func (c *Client) ListApps(ctx context.Context, page int) (Page[App], error) {
	if page < 1 || page > 10000 {
		return Page[App]{}, ErrQuery
	}
	ctx, cancel := context.WithTimeout(ctx, panelHTTP.Timeout)
	defer cancel()
	apps, err := c.installedApps(ctx)
	if err != nil {
		return Page[App]{}, err
	}

	// 上游应用名录不分页，保留控制面的分页接口。
	start := min((page-1)*PageSize, len(apps))
	end := min(start+PageSize, len(apps))
	result := Page[App]{Total: int64(len(apps)), Items: make([]App, 0, end-start)}
	openRestyCount := 0
	for _, app := range apps {
		if app.Key == "openresty" {
			openRestyCount++
		}
	}
	for _, app := range apps[start:end] {
		item := App{ID: app.ID, Name: app.Name, AppKey: app.Key}
		// 状态接口不按实例 ID 查询；无法唯一对应时不推断任何一项的状态。
		if app.Key == "openresty" && openRestyCount == 1 {
			item.OpenRestyResponsive = c.openRestyResponsive(ctx)
		}
		result.Items = append(result.Items, item)
	}
	return result, nil
}

func (c *Client) openRestyResponsive(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// v1 返回字符串，v2 返回数字。请求失败或未取得正数时只保留安装记录。
	var status struct {
		Active json.Number `json:"active"`
	}
	if err := c.read(ctx, http.MethodGet, "/openresty/status", nil, &status); err != nil {
		return false
	}
	count, err := status.Active.Int64()
	return err == nil && count > 0
}

type Website struct {
	ID            uint64 `json:"id"`
	PrimaryDomain string `json:"primaryDomain"`
	Alias         string `json:"alias"`
	Type          string `json:"type"`
	Status        string `json:"status"`
	Protocol      string `json:"protocol"`
}

type WebsitePage struct {
	Page[Website]
	OpenRestyNotDetected bool `json:"openRestyNotDetected,omitempty"`
}

func (c *Client) ListWebsites(ctx context.Context, page int) (WebsitePage, error) {
	if page < 1 || page > 10000 {
		return WebsitePage{}, ErrQuery
	}
	// 站点查询与 v1 的空态复核共用一个超时。
	ctx, cancel := context.WithTimeout(ctx, panelHTTP.Timeout)
	defer cancel()
	webs, err := c.readWebsitePage(ctx, page, "")
	if err != nil {
		return WebsitePage{}, err
	}
	result := WebsitePage{Page: webs}
	if c.prefix != "/api/v1" || result.Total != 0 {
		return result, nil
	}

	// v1 缺少 OpenResty 安装记录时也会返回空列表。
	installed, err := c.hasOpenResty(ctx)
	if err != nil {
		return WebsitePage{}, err
	}
	if !installed {
		result.OpenRestyNotDetected = true
		return result, nil
	}
	// 安装记录可能在第一次查询后恢复；确认已安装后重新查询同一页。
	result.Page, err = c.readWebsitePage(ctx, page, "")
	if err != nil {
		return WebsitePage{}, err
	}
	if result.Total == 0 {
		// 若重查期间又失去安装记录，仍不能据此断定没有站点。
		installed, err = c.hasOpenResty(ctx)
		if err != nil {
			return WebsitePage{}, err
		}
		result.OpenRestyNotDetected = !installed
	}
	return result, nil
}

func (c *Client) hasOpenResty(ctx context.Context) (bool, error) {
	apps, err := c.installedApps(ctx)
	if err != nil {
		return false, err
	}
	for _, app := range apps {
		if app.Key == "openresty" {
			return true, nil
		}
	}
	return false, nil
}

type Binding struct {
	ID     uint64 `json:"id"`
	Domain string `json:"domain"`
	Port   int    `json:"port"`
	SSL    *bool  `json:"ssl,omitempty"`
}

func (c *Client) ListBindings(ctx context.Context, websiteID uint64) ([]Binding, error) {
	items := []Binding{}
	if err := c.read(ctx, http.MethodGet, "/websites/domains/"+strconv.FormatUint(websiteID, 10), nil, &items); err != nil {
		return nil, err
	}
	if items == nil {
		items = []Binding{}
	}
	return items, nil
}

func (c *Client) readWebsitePage(ctx context.Context, page int, name string) (Page[Website], error) {
	var result Page[Website]
	body, err := json.Marshal(struct {
		Page     int    `json:"page"`
		PageSize int    `json:"pageSize"`
		OrderBy  string `json:"orderBy"`
		Order    string `json:"order"`
		Name     string `json:"name,omitempty"`
	}{Page: page, PageSize: PageSize, OrderBy: "created_at", Order: "descending", Name: name})
	if err != nil {
		return result, err
	}
	var data struct {
		Total *int64          `json:"total"`
		Items json.RawMessage `json:"items"`
	}
	if err := c.read(ctx, http.MethodPost, "/websites/search", body, &data); err != nil {
		return result, err
	}
	if data.Total == nil || *data.Total < 0 || json.Unmarshal(data.Items, &result.Items) != nil {
		return Page[Website]{}, ErrResponse
	}
	result.Total = *data.Total
	if len(result.Items) > PageSize || (len(result.Items) == 0 && int64(page-1)*PageSize < result.Total) {
		return Page[Website]{}, ErrResponse
	}
	if result.Items == nil {
		result.Items = []Website{}
	}
	return result, nil
}

// read 仅供固定查询使用，不返回上游正文或错误详情。
func (c *Client) read(ctx context.Context, method, path string, payload []byte, dst any) error {
	req, err := c.newRequest(ctx, method, path, payload)
	if err != nil {
		return err
	}
	data, err := c.sendRequest(req, panelHTTP.Timeout)
	if err != nil {
		return err
	}
	if json.Unmarshal(data, dst) != nil {
		return ErrResponse
	}
	return nil
}

func (c *Client) newRequest(ctx context.Context, method, path string, payload []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.origin+c.prefix+path, bytes.NewReader(payload))
	if err != nil {
		return nil, ErrAddress
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func (c *Client) sendRequest(req *http.Request, timeout time.Duration) (json.RawMessage, error) {
	ts := strconv.FormatInt(c.now().Unix(), 10)
	req.Header.Set("1Panel-Timestamp", ts)
	if c.keyID != "" {
		mac := hmac.New(sha256.New, []byte(c.apiKey))
		_, _ = mac.Write([]byte("1panel:" + ts))
		req.Header.Set("1Panel-Token", hex.EncodeToString(mac.Sum(nil)))
		req.Header.Set("1Panel-Signature-Version", "hmac-sha256")
		req.Header.Set("1Panel-Key-ID", c.keyID)
	} else {
		// v1 和早期 v2 的旧式密钥使用 MD5 签名；不用于本地凭据加密或存储。
		sum := md5.Sum([]byte("1panel" + c.apiKey + ts))
		req.Header.Set("1Panel-Token", hex.EncodeToString(sum[:]))
	}
	client := *panelHTTP
	client.Timeout = timeout
	resp, err := client.Do(req)
	if err != nil {
		return nil, panelNetworkError(err)
	}
	defer resp.Body.Close()
	if err := panelResponseError(resp.StatusCode); err != nil {
		return nil, err
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, panelNetworkError(err)
	}
	var envelope struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if len(body) > maxResponseBytes || json.Unmarshal(body, &envelope) != nil {
		return nil, ErrResponse
	}
	if err := panelResponseError(envelope.Code); err != nil {
		return nil, err
	}
	return envelope.Data, nil
}

func panelResponseError(code int) error {
	switch code {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrAuth
	case http.StatusNotFound, http.StatusMethodNotAllowed, 301, 302, 303, 307, 308:
		return ErrRoute
	default:
		return ErrResponse
	}
}

func panelNetworkError(err error) error {
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return ErrTimeout
	}
	return ErrNetwork
}
