package onepanel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	maxDatabasePage            = 10000
	databaseBackupWatchTime    = 15 * time.Second
	databaseBackupPollInterval = time.Second
	// MaxVerifiableDatabaseBackupsV1 是 v1 单库备份前后可完整比对的历史记录上限。
	MaxVerifiableDatabaseBackupsV1 = 5 * PageSize
)

var (
	// ErrBackupUnconfirmed 表示备份可能已提交，客户端无法确认结果；不应盲目重试。
	ErrBackupUnconfirmed = errors.New("1Panel database backup result could not be confirmed")
	ErrBackupFailed      = errors.New("1Panel database backup failed")
	// ErrBackupHistoryFull 表示 v1 历史记录过多，无法核对新增记录；未提交备份。
	ErrBackupHistoryFull = errors.New("1Panel v1 database backup history exceeds the verifiable limit")
)

type DatabaseInstance struct {
	ID     uint64 `json:"id"`
	Name   string `json:"name"`
	Engine string `json:"engine"`
	Scope  string `json:"scope"`
}

type Database struct {
	ID        uint64 `json:"id"`
	Name      string `json:"name"`
	Instance  string `json:"instance"`
	Engine    string `json:"engine"`
	CanBackup bool   `json:"canBackup"`
}

// DatabaseTarget 是操作者确认的数据库标识；写入前仍须与面板名录比对。
type DatabaseTarget struct {
	Engine   string
	Instance string
	ID       uint64
	Name     string
}

// AuditLabel 仅返回通过白名单校验的标识，不回显无效的请求文本。
func (t DatabaseTarget) AuditLabel() string {
	if !validDatabaseID(t.ID) {
		return "database"
	}
	if validDatabaseEngine(t.Engine) && safeDatabaseBackupName(t.Instance) && safeDatabaseBackupName(t.Name) {
		return t.Engine + "/" + t.Instance + "/" + t.Name
	}
	return "database #" + strconv.FormatUint(t.ID, 10)
}

func (c *Client) ListDatabaseInstances(ctx context.Context, engine string, page int) (Page[DatabaseInstance], error) {
	if !validDatabaseEngine(engine) || !validDatabasePage(page) {
		return Page[DatabaseInstance]{}, ErrQuery
	}
	items, err := c.readDatabaseInstances(ctx, engine)
	if err != nil {
		return Page[DatabaseInstance]{}, err
	}
	return databaseCatalogPage(items, page), nil
}

func (c *Client) readDatabaseInstances(ctx context.Context, engine string) ([]DatabaseInstance, error) {
	// 两个代际的 list/item 都只读面板的数据库名录；db/:name、db/search 会返回连接配置。
	// 上游以 database 字段里的实例名定位实例，不使用容器名或数值 ID。
	var rows []struct {
		ID       uint64 `json:"id"`
		Database string `json:"database"`
		Type     string `json:"type"`
		From     string `json:"from"`
	}
	if err := c.read(ctx, http.MethodGet, "/databases/db/list/"+engine, nil, &rows); err != nil {
		return nil, err
	}
	items := make([]DatabaseInstance, 0, len(rows))
	for _, row := range rows {
		if !validDatabaseID(row.ID) || !validDatabaseLabel(row.Database) || row.Type != engine || !validDatabaseScope(row.From) {
			return nil, ErrResponse
		}
		items = append(items, DatabaseInstance{ID: row.ID, Name: row.Database, Engine: row.Type, Scope: row.From})
	}
	return items, nil
}

func (c *Client) ListDatabases(ctx context.Context, engine, instance string, page int) (Page[Database], error) {
	if !validDatabaseEngine(engine) || !validDatabaseLabel(instance) || !validDatabasePage(page) {
		return Page[Database]{}, ErrQuery
	}
	items, err := c.readInstanceDatabases(ctx, engine, instance)
	if err != nil {
		return Page[Database]{}, err
	}
	return databaseCatalogPage(items, page), nil
}

func (c *Client) readInstanceDatabases(ctx context.Context, engine, instance string) ([]Database, error) {
	ctx, cancel := context.WithTimeout(ctx, panelHTTP.Timeout)
	defer cancel()
	instances, err := c.readDatabaseInstances(ctx, engine)
	if err != nil {
		return nil, err
	}
	var selected DatabaseInstance
	for _, item := range instances {
		if item.Name == instance {
			if selected.ID != 0 {
				return nil, ErrTarget
			}
			selected = item
		}
	}
	if selected.ID == 0 {
		return nil, ErrTarget
	}

	// item 仅返回库名、ID、作用域及所属实例；不用可能带账户信息的 search/pg/search，
	// 也不用会连接数据库、同步和写入状态的 load。
	var rows []struct {
		ID       uint64 `json:"id"`
		Name     string `json:"name"`
		Database string `json:"database"`
		From     string `json:"from"`
	}
	if err := c.read(ctx, http.MethodGet, "/databases/db/item/"+engine, nil, &rows); err != nil {
		return nil, err
	}
	items := make([]Database, 0)
	ids := make(map[uint64]bool)
	nameCount := make(map[string]int)
	for _, row := range rows {
		if row.Database != instance {
			continue
		}
		if !validDatabaseID(row.ID) || ids[row.ID] || !validDatabaseLabel(row.Name) || !validDatabaseScope(row.From) {
			return nil, ErrResponse
		}
		ids[row.ID] = true
		nameCount[row.Name]++
		canBackup := selected.Scope == "local" && row.From == "local" && safeDatabaseBackupName(instance) && safeDatabaseBackupName(row.Name)
		items = append(items, Database{ID: row.ID, Name: row.Name, Instance: instance, Engine: engine, CanBackup: canBackup})
	}
	for i := range items {
		// 面板以实例名和库名而不是 ID 执行备份，同实例重名时不可写。
		items[i].CanBackup = items[i].CanBackup && nameCount[items[i].Name] == 1
	}
	return items, nil
}

type databaseBackupV1Key struct {
	origin, engine, instance, name string
}

var activeDatabaseBackupsV1 sync.Map // databaseBackupV1Key -> struct{}；只保留进行中的操作。

func (c *Client) BackupDatabase(ctx context.Context, selection DatabaseTarget) error {
	if !validDatabaseLocator(selection.Engine, selection.Instance, selection.ID) || !safeDatabaseBackupName(selection.Name) {
		return ErrQuery
	}
	if c.prefix == "/api/v1" {
		// 按上游备份历史的查询键隔离，而不是按客户端、账号或数据库 ID 隔离。
		key := databaseBackupV1Key{panelOriginKey(c.origin), selection.Engine, selection.Instance, selection.Name}
		if _, busy := activeDatabaseBackupsV1.LoadOrStore(key, struct{}{}); busy {
			return ErrOperationInProgress
		}
		defer activeDatabaseBackupsV1.Delete(key)
	}
	target, err := c.resolveDatabase(ctx, selection.Engine, selection.Instance, selection.ID)
	if err != nil {
		return err
	}
	if !target.CanBackup || target.Name != selection.Name {
		return ErrTarget
	}
	// 两个代际的单库手动备份都固定写到面板的 LOCAL 存储。
	// 只发送核实过的标识；不传文件路径、存储账号、密码或额外 dump 参数。
	req := struct {
		Type       string `json:"type"`
		Name       string `json:"name"`
		DetailName string `json:"detailName"`
		TaskID     string `json:"taskID,omitempty"`
	}{Type: target.Engine, Name: target.Instance, DetailName: target.Name}
	endpoint := "/settings/backup/backup"
	var before map[uint64]databaseBackupV1Record
	if c.prefix == "/api/v1" {
		before, err = c.snapshotDatabaseBackupsV1(ctx, target)
		if err != nil {
			return err // 未提交写入。
		}
		if len(before) >= MaxVerifiableDatabaseBackupsV1 {
			return ErrBackupHistoryFull // 没有空间在有界的第二次快照中核对新增记录。
		}
	} else {
		endpoint, req.TaskID = "/backups/backup", panelTaskID()
	}
	if err := ctx.Err(); err != nil {
		return panelNetworkError(err)
	}
	if err := c.writeJSON(ctx, endpoint, req); err != nil {
		if !errors.Is(err, ErrTimeout) && !errors.Is(err, ErrNetwork) && !errors.Is(err, ErrResponse) {
			return err
		}
		if req.TaskID == "" {
			return ErrBackupUnconfirmed
		}
	}
	if req.TaskID != "" {
		// 即使回执不明确也只查记录，不重发动作。v2 的回执本身不证明备份完成。
		return c.waitDatabaseBackup(ctx, target, req.TaskID)
	}
	return c.confirmDatabaseBackupV1(ctx, target, before)
}

type databaseBackupV1Record struct {
	ID         uint64 `json:"id"`
	Source     string `json:"source"`
	BackupType string `json:"backupType"`
	FileName   string `json:"fileName"`
}

func (c *Client) snapshotDatabaseBackupsV1(ctx context.Context, target Database) (map[uint64]databaseBackupV1Record, error) {
	ctx, cancel := context.WithTimeout(ctx, panelHTTP.Timeout)
	defer cancel()
	records := make(map[uint64]databaseBackupV1Record)
	var total int
	for page := 1; ; page++ {
		var data struct {
			Total *int            `json:"total"`
			Items json.RawMessage `json:"items"`
		}
		if err := c.readJSON(ctx, "/settings/backup/record/search", databaseRecordsRequest(target, page), &data); err != nil {
			return nil, err
		}
		if data.Total != nil && *data.Total > MaxVerifiableDatabaseBackupsV1 {
			return nil, ErrBackupHistoryFull
		}
		if data.Total == nil || *data.Total < 0 || (page > 1 && *data.Total != total) {
			return nil, ErrResponse
		}
		total = *data.Total
		var items []databaseBackupV1Record
		if json.Unmarshal(data.Items, &items) != nil || len(items) != min(PageSize, total-len(records)) {
			return nil, ErrResponse
		}
		for _, record := range items {
			if _, exists := records[record.ID]; exists || !validDatabaseID(record.ID) {
				return nil, ErrResponse
			}
			records[record.ID] = record
		}
		if len(records) == total {
			return records, nil
		}
	}
}

func (c *Client) confirmDatabaseBackupV1(ctx context.Context, target Database, before map[uint64]databaseBackupV1Record) error {
	// v1 同步执行，但写入备份记录失败时仍可能返回业务 200，也没有 taskID。
	// 只有历史记录集合恰好多出一条、且原记录都不变时才接受结果。
	after, err := c.snapshotDatabaseBackupsV1(ctx, target)
	if err != nil || len(after) != len(before)+1 {
		return ErrBackupUnconfirmed
	}
	for id, record := range before {
		if after[id] != record {
			return ErrBackupUnconfirmed
		}
	}
	for id, record := range after {
		if _, existed := before[id]; existed {
			continue
		}
		if record.Source == "LOCAL" && (record.BackupType == "" || record.BackupType == "LOCAL") && validDatabaseLabel(record.FileName) &&
			!strings.ContainsAny(record.FileName, `/\`) && record.FileName != "." && record.FileName != ".." {
			return nil
		}
	}
	return ErrBackupUnconfirmed
}

func (c *Client) waitDatabaseBackup(ctx context.Context, target Database, taskID string) error {
	ctx, cancel := context.WithTimeout(ctx, databaseBackupWatchTime)
	defer cancel()
	ticker := time.NewTicker(databaseBackupPollInterval)
	defer ticker.Stop()
	type backupResult struct {
		ID                uint64 `json:"id"`
		DownloadAccountID uint64 `json:"downloadAccountID"`
		AccountType       string `json:"accountType"`
		TaskID            string `json:"taskID"`
		Status            string `json:"status"`
		FileName          string `json:"fileName"`
	}
	req := databaseRecordsRequest(target, 1)
	for ctx.Err() == nil {
		// 记录在提交时创建，按最新优先返回。仅查首屏，避免刷遍旧记录；
		// 只认该次请求的 taskID，不能把同库的其他成功记录当成这次完成。
		page, err := readHistoryPage[backupResult](ctx, c, "/backups/record/search", 1, req)
		if err != nil {
			return ErrBackupUnconfirmed
		}
		var matching *backupResult
		for i := range page.Items {
			record := &page.Items[i]
			if record.TaskID != taskID {
				continue
			}
			// 固定版本的手动库备份使用内置 LOCAL 账号 1。
			if matching != nil || !validDatabaseID(record.ID) || record.DownloadAccountID != 1 || record.AccountType != "LOCAL" {
				return ErrBackupUnconfirmed
			}
			matching = record
		}
		if matching != nil {
			switch matching.Status {
			case "Waiting", "Running":
			case "Success":
				if matching.FileName == "" {
					return ErrBackupUnconfirmed
				}
				return nil
			case "Failed", "Canceled":
				return ErrBackupFailed
			default:
				return ErrBackupUnconfirmed
			}
		}
		select {
		case <-ctx.Done():
			return ErrBackupUnconfirmed
		case <-ticker.C:
		}
	}
	return ErrBackupUnconfirmed
}

func (c *Client) ListDatabaseBackups(ctx context.Context, engine, instance string, id uint64, page int) (Page[BackupRecord], error) {
	if !validDatabasePage(page) || !validDatabaseLocator(engine, instance, id) {
		return Page[BackupRecord]{}, ErrQuery
	}
	ctx, cancel := context.WithTimeout(ctx, panelHTTP.Timeout)
	defer cancel()
	target, err := c.resolveDatabase(ctx, engine, instance, id)
	if err != nil {
		return Page[BackupRecord]{}, err
	}
	return c.readBackupRecords(ctx, "", page, databaseRecordsRequest(target, page))
}

func (c *Client) resolveDatabase(ctx context.Context, engine, instance string, id uint64) (Database, error) {
	items, err := c.readInstanceDatabases(ctx, engine, instance)
	if err != nil {
		return Database{}, err
	}
	for _, item := range items {
		if item.ID != id {
			continue
		}
		for _, other := range items {
			if other.ID != id && other.Name == item.Name {
				return Database{}, ErrTarget
			}
		}
		return item, nil
	}
	return Database{}, ErrTarget
}

func databaseRecordsRequest(target Database, page int) any {
	// 两个代际都按 type/name/detailName 精确检索：不能省略其中任何一项。
	return struct {
		historyPageRequest
		Type       string `json:"type"`
		Name       string `json:"name"`
		DetailName string `json:"detailName"`
	}{historyPageRequest{page, PageSize}, target.Engine, target.Instance, target.Name}
}

func databaseCatalogPage[T any](items []T, page int) Page[T] {
	start := min((page-1)*PageSize, len(items))
	end := min(start+PageSize, len(items))
	return Page[T]{Total: int64(len(items)), Items: items[start:end]}
}

func validDatabaseEngine(engine string) bool {
	return engine == "mysql" || engine == "mariadb" || engine == "postgresql"
}

func validDatabaseScope(scope string) bool {
	return scope == "local" || scope == "remote"
}

func validDatabasePage(page int) bool {
	return page >= 1 && page <= maxDatabasePage
}

func validDatabaseLocator(engine, instance string, id uint64) bool {
	return validDatabaseEngine(engine) && validDatabaseLabel(instance) && validDatabaseID(id)
}

func validDatabaseID(id uint64) bool {
	return id > 0 && id <= 1<<63-1
}

func validDatabaseLabel(name string) bool {
	return strings.TrimSpace(name) != "" && len(name) <= 1024 && !strings.ContainsFunc(name, unicode.IsControl)
}

var databaseBackupName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)

func safeDatabaseBackupName(name string) bool {
	// 上游将这些名称用作文件路径和 dump 参数；不允许路径分隔、选项或连接串。
	return databaseBackupName.MatchString(name) && !strings.Contains(name, "..")
}
