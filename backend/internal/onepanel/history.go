package onepanel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	WebsiteLogPageSize = 100
	WebsiteLogMaxPages = 20
	maxWebsiteLogBytes = 64 << 10
	CronjobHistoryDays = 30
)

var ErrQuery = errors.New("invalid 1Panel query")

type WebsiteLog struct {
	Enabled   bool   `json:"enabled"`
	Content   string `json:"content"`
	End       bool   `json:"end"`
	Truncated bool   `json:"truncated"`
}

// ReadWebsiteLog 不接受文件路径或面板操作名。两个代际都从日志文件开头分页。
func (c *Client) ReadWebsiteLog(ctx context.Context, websiteID uint64, kind string, page int) (WebsiteLog, error) {
	if websiteID == 0 || (kind != "access" && kind != "error") || page < 1 || page > WebsiteLogMaxPages {
		return WebsiteLog{}, ErrQuery
	}
	req := struct {
		ID       uint64 `json:"id"`
		LogType  string `json:"logType"`
		Operate  string `json:"operate,omitempty"`
		Page     int    `json:"page"`
		PageSize int    `json:"pageSize"`
	}{ID: websiteID, LogType: kind + ".log", Page: page, PageSize: WebsiteLogPageSize}
	endpoint := "/websites/log/search"
	if c.prefix == "/api/v1" {
		// v1 在同一路由提供清空和开关。只发送固定的 get 分支。
		endpoint, req.Operate = "/websites/log", "get"
	}
	var result struct {
		Enabled *bool   `json:"enable"`
		Content *string `json:"content"`
		End     *bool   `json:"end"`
	}
	if err := c.readJSON(ctx, endpoint, req, &result); err != nil {
		return WebsiteLog{}, err
	}
	if result.Enabled == nil || (*result.Enabled && (result.End == nil || result.Content == nil)) {
		return WebsiteLog{}, ErrResponse
	}
	if !*result.Enabled {
		return WebsiteLog{End: true}, nil
	}
	text, truncated := boundWebsiteLog(*result.Content)
	return WebsiteLog{Enabled: true, Content: text, End: *result.End, Truncated: truncated}, nil
}

func boundWebsiteLog(text string) (string, bool) {
	truncated := len(text) > maxWebsiteLogBytes
	if truncated {
		end := maxWebsiteLogBytes
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end]
	}
	// 即使上游不遵守每页行数，也只接受本页范围内的文本；末尾单个换行不视为多出一行。
	if lines := strings.SplitN(text, "\n", WebsiteLogPageSize+2); len(lines) > WebsiteLogPageSize {
		if len(lines) == WebsiteLogPageSize+1 && lines[WebsiteLogPageSize] == "" {
			return text, truncated
		}
		text = strings.Join(lines[:WebsiteLogPageSize], "\n")
		truncated = true
	}
	return text, truncated
}

type Cronjob struct {
	ID               uint64 `json:"id"`
	Name             string `json:"name"`
	Type             string `json:"type"`
	Spec             string `json:"spec"`
	Status           string `json:"status"`
	LastRecordTime   string `json:"lastRecordTime"`
	LastRecordStatus string `json:"lastRecordStatus,omitempty"`
}

type CronjobRun struct {
	ID        uint64 `json:"id"`
	StartTime string `json:"startTime"`
	Status    string `json:"status"`
}

type historyPageRequest struct {
	Page     int `json:"page"`
	PageSize int `json:"pageSize"`
}

func (c *Client) ListCronjobs(ctx context.Context, page int) (Page[Cronjob], error) {
	// name 是两个代际都接受的排序字段；不回传上游的脚本、命令、URL 或 Secret。
	return readHistoryPage[Cronjob](ctx, c, "/cronjobs/search", page, struct {
		historyPageRequest
		OrderBy string `json:"orderBy"`
		Order   string `json:"order"`
	}{historyPageRequest{page, PageSize}, "name", "ascending"})
}

func (c *Client) ListCronjobRuns(ctx context.Context, jobID uint64, page int) (Page[CronjobRun], error) {
	if jobID == 0 || jobID > 1<<63-1 {
		return Page[CronjobRun]{}, ErrQuery
	}
	now := c.now().UTC()
	return readHistoryPage[CronjobRun](ctx, c, "/cronjobs/search/records", page, struct {
		historyPageRequest
		CronjobID uint64    `json:"cronjobID"`
		StartTime time.Time `json:"startTime"`
		EndTime   time.Time `json:"endTime"`
	}{historyPageRequest{page, PageSize}, jobID, now.AddDate(0, 0, -CronjobHistoryDays), now})
}

type BackupRecord struct {
	ID        uint64 `json:"id"`
	CreatedAt string `json:"createdAt"`
	FileName  string `json:"fileName"`
	Source    string `json:"source"`
	Status    string `json:"status,omitempty"`
}

func (c *Client) ListWebsiteBackups(ctx context.Context, primaryDomain, alias string, page int) (Page[BackupRecord], error) {
	// 1Panel 的记录以对象名称精确查询，v1 用主域名，v2 用网站代号。
	name := alias
	if c.prefix == "/api/v1" {
		name = primaryDomain
	}
	if strings.TrimSpace(name) == "" || len(name) > 255 || strings.ContainsAny(name, `/\`) || strings.ContainsFunc(name, unicode.IsControl) {
		return Page[BackupRecord]{}, ErrQuery
	}
	return c.readBackupRecords(ctx, "", page, struct {
		historyPageRequest
		Type string `json:"type"`
		Name string `json:"name"`
	}{historyPageRequest{page, PageSize}, "website", name})
}

func (c *Client) ListCronjobBackups(ctx context.Context, jobID uint64, page int) (Page[BackupRecord], error) {
	if jobID == 0 || jobID > 1<<63-1 {
		return Page[BackupRecord]{}, ErrQuery
	}
	return c.readBackupRecords(ctx, "/bycronjob", page, struct {
		historyPageRequest
		CronjobID uint64 `json:"cronjobID"`
	}{historyPageRequest{page, PageSize}, jobID})
}

func (c *Client) readBackupRecords(ctx context.Context, suffix string, page int, input any) (Page[BackupRecord], error) {
	endpoint := "/backups/record/search"
	if c.prefix == "/api/v1" {
		endpoint = "/settings/backup/record/search"
	}
	type upstreamBackup struct {
		ID          uint64 `json:"id"`
		CreatedAt   string `json:"createdAt"`
		FileName    string `json:"fileName"`
		Source      string `json:"source"`
		AccountType string `json:"accountType"`
		Status      string `json:"status"`
	}
	records, err := readHistoryPage[upstreamBackup](ctx, c, endpoint+suffix, page, input)
	if err != nil {
		return Page[BackupRecord]{}, err
	}
	items := make([]BackupRecord, 0, len(records.Items))
	for _, record := range records.Items {
		source := record.AccountType
		if c.prefix == "/api/v1" {
			source = record.Source
		}
		fileName := ""
		if record.FileName != "" {
			fileName = path.Base(strings.ReplaceAll(record.FileName, `\`, "/"))
		}
		items = append(items, BackupRecord{ID: record.ID, CreatedAt: record.CreatedAt, FileName: fileName, Source: source, Status: record.Status})
	}
	return Page[BackupRecord]{Total: records.Total, Items: items}, nil
}

func readHistoryPage[T any](ctx context.Context, c *Client, endpoint string, page int, input any) (Page[T], error) {
	if page < 1 || page > 10000 {
		return Page[T]{}, ErrQuery
	}
	var response struct {
		Items []T    `json:"items"`
		Total *int64 `json:"total"`
	}
	if err := c.readJSON(ctx, endpoint, input, &response); err != nil {
		return Page[T]{}, err
	}
	if response.Total == nil || *response.Total < 0 || len(response.Items) > PageSize ||
		(len(response.Items) == 0 && int64((page-1)*PageSize) < *response.Total) {
		return Page[T]{}, ErrResponse
	}
	if response.Items == nil {
		response.Items = []T{}
	}
	return Page[T]{Total: *response.Total, Items: response.Items}, nil
}

func (c *Client) readJSON(ctx context.Context, endpoint string, input, output any) error {
	body, err := json.Marshal(input)
	if err != nil {
		return ErrQuery
	}
	return c.read(ctx, http.MethodPost, endpoint, body, output)
}
