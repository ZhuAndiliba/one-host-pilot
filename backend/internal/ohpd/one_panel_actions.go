package ohpd

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"one-host-pilot/backend/internal/onepanel"
	"one-host-pilot/backend/internal/protocol"
)

func (s *Server) registerOnePanelOpsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+onePanelHostPath+"/actions", s.handleOnePanelAction)
	mux.HandleFunc("GET "+onePanelHostPath+"/firewall", onePanelHistoryPage(s, func(c *onepanel.Client, r *http.Request, page int) (onepanel.Page[onepanel.FirewallRule], error) {
		return c.ListFirewallRules(r.Context(), page)
	}))
	mux.HandleFunc("GET "+onePanelHostPath+"/database-instances", onePanelHistoryPage(s, func(c *onepanel.Client, r *http.Request, page int) (onepanel.Page[onepanel.DatabaseInstance], error) {
		return c.ListDatabaseInstances(r.Context(), r.URL.Query().Get("engine"), page)
	}))
	mux.HandleFunc("GET "+onePanelHostPath+"/databases", onePanelHistoryPage(s, func(c *onepanel.Client, r *http.Request, page int) (onepanel.Page[onepanel.Database], error) {
		query := r.URL.Query()
		return c.ListDatabases(r.Context(), query.Get("engine"), query.Get("instance"), page)
	}))
	mux.HandleFunc("GET "+onePanelHostPath+"/databases/{databaseID}/backups", onePanelHistoryPage(s, func(c *onepanel.Client, r *http.Request, page int) (onepanel.Page[onepanel.BackupRecord], error) {
		id, err := strconv.ParseUint(r.PathValue("databaseID"), 10, 63)
		if err != nil || id == 0 {
			return onepanel.Page[onepanel.BackupRecord]{}, onepanel.ErrQuery
		}
		query := r.URL.Query()
		return c.ListDatabaseBackups(r.Context(), query.Get("engine"), query.Get("instance"), id, page)
	}))
}

type onePanelActionRequest struct {
	Action          string `json:"action"`
	BindingRevision string `json:"bindingRevision"`
	ViaConfirmation bool   `json:"viaConfirmation"`
	ID              uint64 `json:"id,omitempty"`
	Name            string `json:"name,omitempty"`
	RuleID          string `json:"ruleId,omitempty"`
	Port            int    `json:"port,omitempty"`
	Protocol        string `json:"protocol,omitempty"`
	Source          string `json:"source,omitempty"`
	Engine          string `json:"engine,omitempty"`
	Instance        string `json:"instance,omitempty"`
}

type onePanelAction struct {
	targetType string
	target     string
	run        func(context.Context, *onepanel.Client) error
}

func (req onePanelActionRequest) operation() (onePanelAction, bool) {
	// 审计只记本地动作和对象标识，不接受任意上游路径、响应或调用者提供的文案。
	switch req.Action {
	case "app_start", "app_stop", "app_restart":
		return onePanelAction{"host", fmt.Sprintf("1Panel 应用 #%d", req.ID), func(ctx context.Context, c *onepanel.Client) error {
			return c.OperateApp(ctx, req.ID, req.Name, strings.TrimPrefix(req.Action, "app_"))
		}}, true
	case "site_enable", "site_disable":
		return onePanelAction{"nginx", fmt.Sprintf("1Panel 站点 #%d", req.ID), func(ctx context.Context, c *onepanel.Client) error {
			return c.SetWebsiteEnabled(ctx, req.ID, req.Name, req.Action == "site_enable")
		}}, true
	case "task_enable", "task_disable", "task_run":
		return onePanelAction{"host", fmt.Sprintf("1Panel 计划任务 #%d", req.ID), func(ctx context.Context, c *onepanel.Client) error {
			if req.Action == "task_run" {
				return c.RunCronjob(ctx, req.ID, req.Name)
			}
			return c.SetCronjobEnabled(ctx, req.ID, req.Name, req.Action == "task_enable")
		}}, true
	case "firewall_allow":
		target := fmt.Sprintf("1Panel 防火墙端口 %d", req.Port)
		return onePanelAction{"firewall", target, func(ctx context.Context, c *onepanel.Client) error {
			return c.AllowFirewallPort(ctx, req.Port, req.Protocol, req.Source)
		}}, true
	case "firewall_delete":
		target := "1Panel 防火墙规则"
		// 规则标识是列表生成的摘要，不回显任意调用者输入。
		if digest, ok := strings.CutPrefix(req.RuleID, "v2-"); ok && len(digest) == 64 {
			if _, err := hex.DecodeString(digest); err == nil {
				target += " #" + req.RuleID
			}
		}
		return onePanelAction{"firewall", target, func(ctx context.Context, c *onepanel.Client) error {
			return c.DeleteFirewallRule(ctx, req.RuleID)
		}}, true
	case "database_backup":
		selection := onepanel.DatabaseTarget{Engine: req.Engine, Instance: req.Instance, ID: req.ID, Name: req.Name}
		return onePanelAction{"host", "1Panel " + selection.AuditLabel(), func(ctx context.Context, c *onepanel.Client) error {
			return c.BackupDatabase(ctx, selection)
		}}, true
	default:
		return onePanelAction{}, false
	}
}

const (
	onePanelWorkTimeout  = 55 * time.Second
	onePanelAuditTimeout = 4 * time.Second
	onePanelReplyTimeout = 63 * time.Second
)

type onePanelActionResult struct {
	status  int
	result  protocol.AuditResult
	code    string
	message string
}

func (s *Server) handleOnePanelAction(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	ctx, cancel := context.WithDeadline(r.Context(), started.Add(onePanelWorkTimeout))
	defer cancel()
	r = r.WithContext(ctx)
	host, ok := s.onePanelHostForRequest(w, r, true)
	if !ok {
		return
	}
	var req onePanelActionRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "1Panel 操作请求格式无效。")
		return
	}
	action, ok := req.operation()
	if !ok {
		writeError(w, http.StatusBadRequest, "不支持此 1Panel 操作。")
		return
	}
	code := "one_panel_" + req.Action
	audit := func(ctx context.Context, actionCode string, result protocol.AuditResult, detail string) (protocol.AuditLogEntry, error) {
		return s.store.AppendAuditLog(ctx, AuditLogInput{
			CreatedAt: s.now().UTC(), Actor: "admin", HostID: host.ID,
			TargetType: action.targetType, TargetLabel: action.target, Action: actionCode,
			Result: result, Detail: detail, ViaConfirmation: req.ViaConfirmation,
		})
	}
	send := func(outcome onePanelActionResult) {
		// 浏览器关闭后仍要记录可能已发生的上游操作。
		resultCtx, done := context.WithTimeout(context.WithoutCancel(ctx), onePanelAuditTimeout)
		defer done()
		entry, err := audit(resultCtx, code, outcome.result, outcome.message)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "写入 1Panel 操作结果审计失败。若已确认提交，请到面板核对，勿重复执行。")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		var pluginID string
		if outcome.code == "plugin_disabled" {
			pluginID = onePanelPluginID
		}
		writeJSON(w, outcome.status, struct {
			OK       bool                   `json:"ok"`
			Result   protocol.AuditResult   `json:"result"`
			Error    string                 `json:"error,omitempty"`
			PluginID string                 `json:"pluginId,omitempty"`
			Message  string                 `json:"message"`
			AuditLog protocol.AuditLogEntry `json:"auditLog"`
		}{outcome.status == http.StatusOK, outcome.result, outcome.code, pluginID, outcome.message, entry})
	}
	if host.ProbeStatus == protocol.ProbeStatusDisconnected {
		send(onePanelOutcome(req.Action, errOnePanelDisconnected, false))
		return
	}
	if !req.ViaConfirmation {
		send(onePanelActionResult{http.StatusBadRequest, protocol.AuditResultBlocked, "", "执行 1Panel 操作前需二次确认。"})
		return
	}
	var expectedRev []string
	if req.BindingRevision != "" {
		expectedRev = []string{req.BindingRevision}
	}
	session, status, errCode, errMsg := s.loadOnePanelSession(ctx, host.ID, expectedRev)
	if session == nil {
		send(onePanelActionResult{status, protocol.AuditResultBlocked, errCode, errMsg})
		return
	}
	if session.revision != req.BindingRevision {
		send(onePanelOutcome(req.Action, errOnePanelBindingChanged, false))
		return
	}
	// 只为本路由扩展有界响应期限，留出给上游核对及结果审计的时间。
	if err := http.NewResponseController(w).SetWriteDeadline(started.Add(onePanelReplyTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		send(onePanelOutcome(req.Action, errOnePanelGuardUnavailable, false))
		return
	}

	submitted := false
	client := session.client.WithWriteGuard(func(ctx context.Context) (func(), error) {
		release, ok := s.onePanelDispatch.beginHost(host.ID, true)
		if !ok {
			return nil, errOnePanelBusy
		}
		handedOff := false
		defer func() {
			if !handedOff {
				release()
			}
		}()
		if err := s.verifyOnePanelDispatchBinding(ctx, host.ID, session.revision); err != nil {
			return nil, err
		}
		// 在实际写出前留下确认记录。审计不可用时不得提交。
		if _, err := audit(ctx, code+"_confirmed", protocol.AuditResultConfirmed, "已收到操作确认，尚未向 1Panel 提交。"); err != nil {
			return nil, errOnePanelAuditBeforeWrite
		}
		if err := s.verifyOnePanelDispatchHost(ctx, host.ID); err != nil {
			return nil, err
		}
		submitted = true
		handedOff = true
		return release, nil
	})
	err := action.run(ctx, client)
	send(onePanelOutcome(req.Action, err, submitted))
}

func onePanelOutcome(action string, err error, submitted bool) onePanelActionResult {
	switch {
	case err == nil:
		if action == "database_backup" {
			return onePanelActionResult{http.StatusOK, protocol.AuditResultSuccess, "", "已核实 1Panel 的本地备份记录；不代表文件可恢复。"}
		}
		return onePanelActionResult{http.StatusOK, protocol.AuditResultAccepted, "", onePanelActionAcceptedMessage(action)}
	case errors.Is(err, errOnePanelBusy) || errors.Is(err, onepanel.ErrOperationInProgress):
		return onePanelActionResult{http.StatusConflict, protocol.AuditResultBlocked, "", "目标正在操作或刚提交过变更，本次未提交。请稍后刷新确认。"}
	case errors.Is(err, onepanel.ErrBackupHistoryFull):
		return onePanelActionResult{http.StatusConflict, protocol.AuditResultBlocked, "", fmt.Sprintf(
			"该库在 1Panel v1 已有 %d 条及以上备份记录，无法核对本次是否新增，未提交备份。请先在 1Panel 清理旧记录。",
			onepanel.MaxVerifiableDatabaseBackupsV1)}
	case errors.Is(err, errOnePanelDisabled):
		return onePanelActionResult{http.StatusForbidden, protocol.AuditResultBlocked, "plugin_disabled", "1Panel 插件已停用，未提交操作。"}
	case errors.Is(err, errOnePanelDisconnected):
		return onePanelActionResult{http.StatusConflict, protocol.AuditResultBlocked, "", "目标主机已断联，未提交 1Panel 操作。"}
	case errors.Is(err, errOnePanelBindingChanged):
		return onePanelActionResult{http.StatusConflict, protocol.AuditResultBlocked, onePanelBindingChangedCode, onePanelBindingChangedMessage}
	case errors.Is(err, errOnePanelGuardUnavailable):
		return onePanelActionResult{http.StatusServiceUnavailable, protocol.AuditResultBlocked, "", "无法核实 1Panel 操作条件，本次未提交。"}
	case errors.Is(err, errOnePanelAuditBeforeWrite):
		return onePanelActionResult{http.StatusInternalServerError, protocol.AuditResultBlocked, "", "操作确认无法写入审计，未提交 1Panel 操作。"}
	case errors.Is(err, onepanel.ErrQuery):
		return onePanelActionResult{http.StatusBadRequest, protocol.AuditResultBlocked, "", "1Panel 操作参数无效或不在支持的范围内。"}
	case errors.Is(err, onepanel.ErrStateChanged):
		return onePanelActionResult{http.StatusConflict, protocol.AuditResultBlocked, "", "任务已处于选定的调度状态，未重复提交。请刷新列表。"}
	case errors.Is(err, onepanel.ErrTarget):
		return onePanelActionResult{http.StatusConflict, protocol.AuditResultBlocked, "", "目标已变化、不存在或无法安全识别。请刷新列表。"}
	case errors.Is(err, onepanel.ErrAuth):
		return onePanelActionResult{http.StatusBadGateway, protocol.AuditResultFailed, "", "1Panel 拒绝鉴权，请检查连接配置。"}
	case errors.Is(err, onepanel.ErrBackupUnconfirmed):
		return onePanelActionResult{http.StatusGatewayTimeout, protocol.AuditResultUnconfirmed, "", "未确认数据库备份结果，请查看备份记录，勿重复提交。"}
	case errors.Is(err, onepanel.ErrBackupFailed):
		return onePanelActionResult{http.StatusBadGateway, protocol.AuditResultFailed, "", "1Panel 备份记录报告失败，请到面板检查原因。"}
	case submitted && (errors.Is(err, onepanel.ErrNetwork) || errors.Is(err, onepanel.ErrTimeout)):
		return onePanelActionResult{http.StatusGatewayTimeout, protocol.AuditResultUnconfirmed, "", "未收到 1Panel 操作确认，请核对当前状态，勿直接重试。"}
	case submitted:
		return onePanelActionResult{http.StatusBadGateway, protocol.AuditResultUnconfirmed, "", "1Panel 未确认操作结果，请到面板核对状态或记录。"}
	default:
		return onePanelActionResult{http.StatusBadGateway, protocol.AuditResultFailed, "", "从 1Panel 读取操作目标失败，未提交写操作。"}
	}
}

func onePanelActionAcceptedMessage(action string) string {
	switch action {
	case "task_run":
		return "1Panel 已受理任务执行请求，请在执行记录中查看结果。"
	case "firewall_allow", "firewall_delete":
		return "1Panel 已受理规则变更，请刷新规则列表确认是否生效。"
	default:
		return "1Panel 已确认收到操作，请查看面板状态。"
	}
}
