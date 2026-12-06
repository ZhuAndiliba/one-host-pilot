package onepanel

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

var (
	ErrTarget              = errors.New("1Panel target changed or cannot be identified")
	ErrStateChanged        = errors.New("1Panel target already has the requested state")
	ErrOperationInProgress = errors.New("1Panel operation already in progress")
)

// writeJSON 只由固定动作调用。上游成功回执可没有 data，不转发响应或错误正文。
func (c *Client) writeJSON(ctx context.Context, endpoint string, input any) error {
	body, err := json.Marshal(input)
	if err != nil {
		return ErrQuery
	}
	req, err := c.newRequest(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return err
	}
	req.GetBody = nil // 不重放可能已被面板受理的写请求。
	if c.writeGuard != nil {
		release, err := c.writeGuard(ctx)
		if err != nil {
			return err
		}
		if release != nil {
			defer release()
		}
	}
	_, err = c.sendRequest(req, panelWriteTimeout)
	return err
}

func panelTaskID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func validActionName(name string) bool {
	return strings.TrimSpace(name) != "" && len(name) <= 255 && !strings.ContainsFunc(name, unicode.IsControl)
}

func (c *Client) OperateApp(ctx context.Context, id uint64, name, action string) error {
	if id == 0 || !validActionName(name) || (action != "start" && action != "stop" && action != "restart") {
		return ErrQuery
	}
	apps, err := c.installedApps(ctx)
	if err != nil {
		return err
	}
	for _, app := range apps {
		if app.ID == id && app.Name == name && app.Key != "" {
			// 只接受启动、停止和重启，不把 Compose、卸载或升级参数交给面板。
			return c.writeJSON(ctx, "/apps/installed/op", struct {
				InstallID uint64 `json:"installId"`
				Operate   string `json:"operate"`
			}{id, action})
		}
	}
	return ErrTarget
}

func (c *Client) SetWebsiteEnabled(ctx context.Context, id uint64, name string, enabled bool) error {
	if id == 0 || !validActionName(name) {
		return ErrQuery
	}
	if err := c.verifyWebsite(ctx, id, name); err != nil {
		return err
	}
	action := "stop"
	if enabled {
		action = "start"
	}
	return c.writeJSON(ctx, "/websites/operate", struct {
		ID      uint64 `json:"id"`
		Operate string `json:"operate"`
	}{id, action})
}

func (c *Client) verifyWebsite(ctx context.Context, id uint64, name string) error {
	labelMatches := func(site Website) bool {
		if site.PrimaryDomain != "" {
			return site.PrimaryDomain == name
		}
		return site.Alias == name
	}
	if c.prefix == "/api/v1" {
		var sites []Website
		if err := c.read(ctx, http.MethodGet, "/websites/options", nil, &sites); err != nil {
			return err
		}
		for _, site := range sites {
			if site.ID == id && labelMatches(site) {
				return nil
			}
		}
		return ErrTarget
	}

	// v2 的名录返回 type，options 不返回它。只查询名录，不读取可能包含私钥的详情。
	ctx, cancel := context.WithTimeout(ctx, panelHTTP.Timeout)
	defer cancel()
	// 较早的 v2 不一定能按别名搜索。过滤未找到该 ID 时，再查不带筛选条件的同一名录。
	for _, filter := range []string{name, ""} {
		for page := 1; ; page++ {
			sites, err := c.readWebsitePage(ctx, page, filter)
			if err != nil {
				return err
			}
			for _, site := range sites.Items {
				if site.ID != id {
					continue
				}
				if !labelMatches(site) {
					return ErrTarget
				}
				switch site.Type {
				case "deployment", "static", "proxy", "runtime", "subsite":
					return nil
				default:
					return ErrTarget // 四层代理及未知类型不能执行单站启停。
				}
			}
			if int64(page)*PageSize >= sites.Total {
				break
			}
		}
	}
	return ErrTarget
}

func validCronjobTarget(id uint64, name string) bool {
	return id > 0 && id <= 1<<63-1 && validActionName(name)
}

// findCronjob 以当前名录中的任务 ID 和名称为准；查询结果不会被转发。
func (c *Client) findCronjob(ctx context.Context, id uint64, name string) (Cronjob, error) {
	for page := 1; page <= 5; page++ {
		jobs, err := readHistoryPage[Cronjob](ctx, c, "/cronjobs/search", page, struct {
			historyPageRequest
			Info    string `json:"info"`
			OrderBy string `json:"orderBy"`
			Order   string `json:"order"`
		}{historyPageRequest{page, PageSize}, name, "name", "ascending"})
		if err != nil {
			return Cronjob{}, err
		}
		for _, job := range jobs.Items {
			if job.ID == id && job.Name == name {
				return job, nil
			}
		}
		if int64(page*PageSize) >= jobs.Total {
			break
		}
	}
	return Cronjob{}, ErrTarget
}

var activeCronjobChanges sync.Map // 任务 ID -> struct{}；只保留正在处理的键。

func panelOriginKey(origin string) string {
	// 同一源可在不同绑定中拼写不同；不按 API 版本、账号或主机 ID 区分。
	u, err := url.Parse(origin)
	if err != nil {
		return origin
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	} else if n, err := strconv.Atoi(port); err == nil {
		port = strconv.Itoa(n)
	}
	return u.Scheme + "://" + net.JoinHostPort(host, port)
}

func (c *Client) SetCronjobEnabled(ctx context.Context, id uint64, name string, enabled bool) error {
	if !validCronjobTarget(id, name) {
		return ErrQuery
	}
	// v1 每次收到启用都会再挂一份调度。同一面板可经 IP、域名等不同地址绑定，
	// 地址无法证明是否同一面板，因此按任务 ID 在整个控制面串行，宁可误报繁忙。
	key := id
	if _, busy := activeCronjobChanges.LoadOrStore(key, struct{}{}); busy {
		return ErrOperationInProgress
	}
	defer activeCronjobChanges.Delete(key)

	job, err := c.findCronjob(ctx, id, name)
	if err != nil {
		return err
	}
	current, target := "Enable", "Disable"
	if enabled {
		current, target = target, current
	}
	if job.Status == target {
		return ErrStateChanged
	}
	if job.Status != current {
		return ErrTarget
	}
	return c.writeJSON(ctx, "/cronjobs/status", struct {
		ID     uint64 `json:"id"`
		Status string `json:"status"`
	}{id, target})
}

func (c *Client) RunCronjob(ctx context.Context, id uint64, name string) error {
	if !validCronjobTarget(id, name) {
		return ErrQuery
	}
	if _, err := c.findCronjob(ctx, id, name); err != nil {
		return err
	}
	// 按 ID 执行面板中已有的任务，不接收脚本、命令或执行参数。
	return c.writeJSON(ctx, "/cronjobs/handle", struct {
		ID uint64 `json:"id"`
	}{id})
}
