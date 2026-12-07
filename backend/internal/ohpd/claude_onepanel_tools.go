package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"one-host-pilot/backend/internal/onepanel"
	"one-host-pilot/backend/internal/protocol"
)

const onePanelPluginDisabledErrMsg = "1Panel 插件当前未启用，请先在「插件中心」启用并为主机配置 1Panel 绑定。"

var onePanelLogSecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(authorization\s*[:=]\s*(?:bearer|basic)\s+)[^\s"';]+`),
	regexp.MustCompile(`(?i)((?:api[_-]?key|token|password|passwd|secret|access[_-]?token)\s*[:=]\s*)[^\s&"';,]+`),
	regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`),
}

func redactOnePanelLogText(raw string) string {
	out := raw
	for i, pat := range onePanelLogSecretPatterns {
		if i == 2 {
			out = pat.ReplaceAllString(out, "[REDACTED_PRIVATE_KEY]")
		} else {
			out = pat.ReplaceAllString(out, "${1}[REDACTED]")
		}
	}
	return out
}

func (s *Server) isOnePanelPluginEnabled(ctx context.Context) bool {
	enabled, err := s.store.IsPluginEnabled(ctx, onePanelPluginID)
	return err == nil && enabled
}

func (s *Server) openClaudeOnePanelSession(ctx context.Context, hostID string) (*onePanelSession, error) {
	if !s.isOnePanelPluginEnabled(ctx) {
		return nil, errors.New(onePanelPluginDisabledErrMsg)
	}
	if err := validatePluginScopeHostID(hostID); err != nil {
		return nil, err
	}
	session, _, _, msg := s.loadOnePanelSession(ctx, hostID, nil)
	if session == nil {
		if strings.TrimSpace(msg) == "" {
			msg = "无法建立 1Panel 会话，请检查主机的 1Panel 绑定配置。"
		}
		return nil, errors.New(msg)
	}
	return session, nil
}

func onePanelReadErrorMessage(err error) string {
	switch {
	case errors.Is(err, onepanel.ErrQuery):
		return "1Panel 查询参数无效或超出允许范围。"
	case errors.Is(err, onepanel.ErrAuth):
		return "1Panel 拒绝鉴权，请检查该主机的 API Key / Key ID 配置。"
	case errors.Is(err, onepanel.ErrTarget):
		return "目标资源不存在或无法识别，请先刷新 1Panel 资产列表。"
	case errors.Is(err, onepanel.ErrTimeout):
		return "请求 1Panel 超时，请检查面板连通性。"
	case errors.Is(err, onepanel.ErrNetwork):
		return "无法连接到 1Panel 面板，请检查地址与网络。"
	default:
		return "读取 1Panel 数据失败，请检查面板状态与绑定配置。"
	}
}

func (s *Server) runGuardedClaudeOnePanelWrite(
	ctx context.Context,
	spec ClaudeToolSpec,
	effectiveMode string,
	policy ClaudeHostPolicyRecord,
	execCtx ClaudeToolExecContext,
	hostID, hostName string,
	rawArgs json.RawMessage,
	outcomeAction string,
	auditAction string,
	targetType string,
	targetLabel string,
	summary string,
	diffAfter string,
	recordAudit func(action string, result protocol.AuditResult, detail string, viaConfirm bool) string,
	run func(ctx context.Context, client *onepanel.Client) error,
) ClaudeToolExecResult {
	if hostID == "" {
		return claudeToolErr(spec.Category, "", "", summary+"（失败）", errors.New("hostId 不能为空"))
	}
	session, err := s.openClaudeOnePanelSession(ctx, hostID)
	if err != nil {
		return claudeToolErr(spec.Category, hostID, hostName, summary+"（失败）", err)
	}

	var approvedID string
	if effectiveMode == ClaudeToolModeConfirm {
		var blockedRes *ClaudeToolExecResult
		approvedID, blockedRes = s.maybeAwaitWriteApproval(
			ctx, policy, execCtx,
			hostID, hostName, spec.Name, summary,
			string(rawArgs), "", diffAfter, true, recordAudit,
		)
		if blockedRes != nil {
			return *blockedRes
		}
	}

	viaConfirm := approvedID != ""
	appendOnePanelAudit := func(actCtx context.Context, actionCode string, result protocol.AuditResult, detail string) (protocol.AuditLogEntry, error) {
		return s.store.AppendAuditLog(actCtx, AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       s.now().UTC(),
			Actor:           claudeActorName,
			HostID:          hostID,
			TargetType:      targetType,
			TargetLabel:     targetLabel,
			Action:          actionCode,
			Result:          result,
			Detail:          truncateString(detail, 500),
			ViaConfirmation: viaConfirm,
		})
	}

	started := time.Now()
	callCtx, cancel := context.WithDeadline(ctx, started.Add(onePanelWorkTimeout))
	defer cancel()

	submitted := false
	guardedClient := session.client.WithWriteGuard(func(gctx context.Context) (func(), error) {
		release, ok := s.onePanelDispatch.beginHost(hostID, true)
		if !ok {
			return nil, errOnePanelBusy
		}
		handedOff := false
		defer func() {
			if !handedOff {
				release()
			}
		}()
		if err := s.verifyOnePanelDispatchBinding(gctx, hostID, session.revision); err != nil {
			return nil, err
		}
		if _, err := appendOnePanelAudit(gctx, auditAction+"_confirmed", protocol.AuditResultConfirmed, "AI 已收到操作确认，尚未向 1Panel 提交。"); err != nil {
			return nil, errOnePanelAuditBeforeWrite
		}
		if err := s.verifyOnePanelDispatchHost(gctx, hostID); err != nil {
			return nil, err
		}
		submitted = true
		handedOff = true
		return release, nil
	})

	callErr := run(callCtx, guardedClient)
	outcome := onePanelOutcome(outcomeAction, callErr, submitted)

	resultAuditCtx, resultCancel := context.WithTimeout(context.WithoutCancel(ctx), onePanelAuditTimeout)
	entry, _ := appendOnePanelAudit(resultAuditCtx, auditAction, outcome.result, summary+"："+outcome.message)
	resultCancel()

	if callErr != nil {
		status := "error"
		if outcome.result == protocol.AuditResultBlocked {
			status = "blocked"
		}
		return ClaudeToolExecResult{
			Status:     status,
			Category:   spec.Category,
			HostID:     hostID,
			HostName:   hostName,
			Summary:    summary + "（未完成）",
			Output:     outcome.message,
			ApprovalID: approvedID,
			DiffAfter:  diffAfter,
			AuditID:    entry.ID,
			IsError:    true,
		}
	}

	res := claudeToolJSON(spec.Category, hostID, hostName, summary, map[string]any{
		"ok":       true,
		"hostId":   hostID,
		"hostName": hostName,
		"target":   targetLabel,
		"result":   outcome.result,
		"message":  outcome.message,
	})
	res.ApprovalID = approvedID
	res.DiffAfter = diffAfter
	res.AuditID = entry.ID
	return res
}

func (s *Server) executeClaudeOnePanelTool(
	ctx context.Context,
	spec ClaudeToolSpec,
	effectiveMode string,
	policy ClaudeHostPolicyRecord,
	hostID, hostName string,
	rawArgs json.RawMessage,
	execCtx ClaudeToolExecContext,
	recordAudit func(action string, result protocol.AuditResult, detail string, viaConfirm bool) string,
) (ClaudeToolExecResult, bool) {
	switch spec.Name {
	case "onepanel_list_overview":
		var a struct {
			HostID   string `json:"hostId"`
			Scope    string `json:"scope"`
			Engine   string `json:"engine"`
			Instance string `json:"instance"`
			Page     int    `json:"page"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		if hostID == "" {
			return claudeToolErr(spec.Category, "", "", "查询 1Panel 资产概览失败", errors.New("hostId 不能为空")), true
		}
		session, err := s.openClaudeOnePanelSession(ctx, hostID)
		if err != nil {
			return claudeToolErr(spec.Category, hostID, hostName, "查询 1Panel 资产概览失败", err), true
		}

		scope := strings.ToLower(strings.TrimSpace(a.Scope))
		if scope == "" {
			scope = "all"
		}
		switch scope {
		case "all", "apps", "websites", "firewall", "cronjobs", "databases":
		default:
			return claudeToolErr(spec.Category, hostID, hostName, "查询 1Panel 资产概览参数无效", errors.New("scope 仅支持 all / apps / websites / firewall / cronjobs / databases")), true
		}
		page := a.Page
		if page <= 0 {
			page = 1
		}

		callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()

		payload := map[string]any{
			"hostId":   hostID,
			"hostName": hostName,
			"scope":    scope,
			"page":     page,
		}
		sectionErrors := map[string]string{}

		if info, err := session.client.Check(callCtx); err == nil {
			payload["system"] = info
		} else {
			sectionErrors["system"] = onePanelReadErrorMessage(err)
		}

		if scope == "all" || scope == "apps" {
			if apps, err := session.client.ListApps(callCtx, page); err == nil {
				payload["apps"] = apps
			} else {
				sectionErrors["apps"] = onePanelReadErrorMessage(err)
			}
		}

		if scope == "all" || scope == "websites" {
			if sites, err := session.client.ListWebsites(callCtx, page); err == nil {
				payload["websites"] = sites
			} else {
				sectionErrors["websites"] = onePanelReadErrorMessage(err)
			}
		}

		if scope == "all" || scope == "firewall" {
			if fw, err := session.client.ListFirewallRules(callCtx, page); err == nil {
				payload["firewall"] = fw
			} else {
				sectionErrors["firewall"] = onePanelReadErrorMessage(err)
			}
		}

		if scope == "all" || scope == "cronjobs" {
			if jobs, err := session.client.ListCronjobs(callCtx, page); err == nil {
				payload["cronjobs"] = jobs
			} else {
				sectionErrors["cronjobs"] = onePanelReadErrorMessage(err)
			}
		}

		if scope == "all" || scope == "databases" {
			engine := strings.ToLower(strings.TrimSpace(a.Engine))
			instance := strings.TrimSpace(a.Instance)
			if engine != "" && instance != "" {
				if dbs, err := session.client.ListDatabases(callCtx, engine, instance, page); err == nil {
					payload["databases"] = dbs
				} else {
					sectionErrors["databases"] = onePanelReadErrorMessage(err)
				}
			} else {
				engines := []string{"mysql", "mariadb", "postgresql"}
				if engine != "" {
					engines = []string{engine}
				}
				allInstances := make([]onepanel.DatabaseInstance, 0)
				allDBs := make([]onepanel.Database, 0)
				var firstErr error
				for _, eng := range engines {
					insts, ierr := session.client.ListDatabaseInstances(callCtx, eng, page)
					if ierr != nil {
						if firstErr == nil {
							firstErr = ierr
						}
						continue
					}
					allInstances = append(allInstances, insts.Items...)
					limit := len(insts.Items)
					if limit > 3 {
						limit = 3
					}
					for i := 0; i < limit; i++ {
						inst := insts.Items[i]
						if dbs, derr := session.client.ListDatabases(callCtx, inst.Engine, inst.Name, 1); derr == nil {
							allDBs = append(allDBs, dbs.Items...)
						}
					}
				}
				payload["databaseInstances"] = allInstances
				payload["databases"] = allDBs
				if len(allInstances) == 0 && firstErr != nil {
					sectionErrors["databases"] = onePanelReadErrorMessage(firstErr)
				}
			}
		}

		if len(sectionErrors) > 0 {
			payload["errors"] = sectionErrors
		}

		return claudeToolJSON(spec.Category, hostID, hostName,
			fmt.Sprintf("已查询「%s」1Panel 资产概览（scope=%s）", hostName, scope),
			payload,
		), true

	case "onepanel_read_logs":
		var a struct {
			HostID     string `json:"hostId"`
			TargetType string `json:"targetType"`
			ID         uint64 `json:"id"`
			LogKind    string `json:"logKind"`
			Page       int    `json:"page"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		if hostID == "" {
			return claudeToolErr(spec.Category, "", "", "读取 1Panel 日志失败", errors.New("hostId 不能为空")), true
		}
		targetType := strings.ToLower(strings.TrimSpace(a.TargetType))
		if targetType != "website" && targetType != "cronjob" {
			return claudeToolErr(spec.Category, hostID, hostName, "读取 1Panel 日志参数无效", errors.New("targetType 必须为 website 或 cronjob")), true
		}
		if a.ID == 0 {
			return claudeToolErr(spec.Category, hostID, hostName, "读取 1Panel 日志参数无效", errors.New("id 必须为正整数")), true
		}
		session, err := s.openClaudeOnePanelSession(ctx, hostID)
		if err != nil {
			return claudeToolErr(spec.Category, hostID, hostName, "读取 1Panel 日志失败", err), true
		}
		page := a.Page
		if page <= 0 {
			page = 1
		}
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()

		if targetType == "website" {
			kind := strings.ToLower(strings.TrimSpace(a.LogKind))
			if kind == "" {
				kind = "error"
			}
			if kind != "access" && kind != "error" {
				return claudeToolErr(spec.Category, hostID, hostName, "读取 1Panel 站点日志参数无效", errors.New("logKind 仅支持 access 或 error")), true
			}
			wlog, err := session.client.ReadWebsiteLog(callCtx, a.ID, kind, page)
			if err != nil {
				return claudeToolErr(spec.Category, hostID, hostName, "读取 1Panel 站点日志失败", errors.New(onePanelReadErrorMessage(err))), true
			}
			sanitized := redactOnePanelLogText(wlog.Content)
			trimmed, trunc := truncateHeadTail(sanitized, claudeMaxToolOutputBytes)
			res := claudeToolJSON(spec.Category, hostID, hostName,
				fmt.Sprintf("已读取「%s」1Panel 站点 #%d %s 日志", hostName, a.ID, kind),
				map[string]any{
					"hostId":     hostID,
					"targetType": "website",
					"id":         a.ID,
					"logKind":    kind,
					"enabled":    wlog.Enabled,
					"page":       page,
					"end":        wlog.End,
					"truncated":  trunc || wlog.Truncated,
					"content":    trimmed,
				},
			)
			res.Truncated = trunc || wlog.Truncated
			return res, true
		}

		runs, err := session.client.ListCronjobRuns(callCtx, a.ID, page)
		if err != nil {
			return claudeToolErr(spec.Category, hostID, hostName, "读取 1Panel 计划任务记录失败", errors.New(onePanelReadErrorMessage(err))), true
		}
		return claudeToolJSON(spec.Category, hostID, hostName,
			fmt.Sprintf("已读取「%s」1Panel 计划任务 #%d 执行记录（%d 条）", hostName, a.ID, len(runs.Items)),
			map[string]any{
				"hostId":     hostID,
				"targetType": "cronjob",
				"id":         a.ID,
				"runs":       runs,
			},
		), true

	case "onepanel_operate_app":
		var a struct {
			HostID string `json:"hostId"`
			ID     uint64 `json:"id"`
			Name   string `json:"name"`
			Action string `json:"action"`
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		action := strings.ToLower(strings.TrimSpace(a.Action))
		name := strings.TrimSpace(a.Name)
		if a.ID == 0 || name == "" || (action != "start" && action != "stop" && action != "restart") {
			return claudeToolErr(spec.Category, hostID, hostName, "1Panel 应用操作参数无效", errors.New("id、name 与 action（start/stop/restart）均为必填项")), true
		}
		summary := fmt.Sprintf("1Panel %s 应用「%s」(#%d)", action, name, a.ID)
		diffAfter := fmt.Sprintf("host: %s (%s)\napp: %s (#%d)\naction: %s", hostName, hostID, name, a.ID, action)
		if r := strings.TrimSpace(a.Reason); r != "" {
			diffAfter += "\nreason: " + r
		}
		return s.runGuardedClaudeOnePanelWrite(
			ctx, spec, effectiveMode, policy, execCtx,
			hostID, hostName, rawArgs,
			"app_"+action, "claude_onepanel_app_operate", "host", fmt.Sprintf("1Panel 应用 %s (#%d)", name, a.ID),
			summary, diffAfter, recordAudit,
			func(cctx context.Context, c *onepanel.Client) error {
				return c.OperateApp(cctx, a.ID, name, action)
			},
		), true

	case "onepanel_toggle_website":
		var a struct {
			HostID  string `json:"hostId"`
			ID      uint64 `json:"id"`
			Name    string `json:"name"`
			Enabled *bool  `json:"enabled"`
			Reason  string `json:"reason"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		name := strings.TrimSpace(a.Name)
		if a.ID == 0 || name == "" || a.Enabled == nil {
			return claudeToolErr(spec.Category, hostID, hostName, "1Panel 站点启停参数无效", errors.New("id、name 与 enabled（boolean）均为必填项")), true
		}
		enabled := *a.Enabled
		outcomeAct := "site_disable"
		verb := "停用"
		if enabled {
			outcomeAct = "site_enable"
			verb = "启用"
		}
		summary := fmt.Sprintf("1Panel %s网站「%s」(#%d)", verb, name, a.ID)
		diffAfter := fmt.Sprintf("host: %s (%s)\nwebsite: %s (#%d)\nenabled: %t", hostName, hostID, name, a.ID, enabled)
		if r := strings.TrimSpace(a.Reason); r != "" {
			diffAfter += "\nreason: " + r
		}
		return s.runGuardedClaudeOnePanelWrite(
			ctx, spec, effectiveMode, policy, execCtx,
			hostID, hostName, rawArgs,
			outcomeAct, "claude_onepanel_website_toggle", "nginx", fmt.Sprintf("1Panel 站点 %s (#%d)", name, a.ID),
			summary, diffAfter, recordAudit,
			func(cctx context.Context, c *onepanel.Client) error {
				return c.SetWebsiteEnabled(cctx, a.ID, name, enabled)
			},
		), true

	case "onepanel_operate_cronjob":
		var a struct {
			HostID string `json:"hostId"`
			ID     uint64 `json:"id"`
			Name   string `json:"name"`
			Action string `json:"action"`
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		action := strings.ToLower(strings.TrimSpace(a.Action))
		name := strings.TrimSpace(a.Name)
		if a.ID == 0 || name == "" || (action != "enable" && action != "disable" && action != "run") {
			return claudeToolErr(spec.Category, hostID, hostName, "1Panel 计划任务操作参数无效", errors.New("id、name 与 action（enable/disable/run）均为必填项")), true
		}
		summary := fmt.Sprintf("1Panel %s 计划任务「%s」(#%d)", action, name, a.ID)
		diffAfter := fmt.Sprintf("host: %s (%s)\ncronjob: %s (#%d)\naction: %s", hostName, hostID, name, a.ID, action)
		if r := strings.TrimSpace(a.Reason); r != "" {
			diffAfter += "\nreason: " + r
		}
		return s.runGuardedClaudeOnePanelWrite(
			ctx, spec, effectiveMode, policy, execCtx,
			hostID, hostName, rawArgs,
			"task_"+action, "claude_onepanel_cronjob_operate", "host", fmt.Sprintf("1Panel 计划任务 %s (#%d)", name, a.ID),
			summary, diffAfter, recordAudit,
			func(cctx context.Context, c *onepanel.Client) error {
				if action == "run" {
					return c.RunCronjob(cctx, a.ID, name)
				}
				return c.SetCronjobEnabled(cctx, a.ID, name, action == "enable")
			},
		), true

	case "onepanel_manage_firewall":
		var a struct {
			HostID   string `json:"hostId"`
			Action   string `json:"action"`
			Port     int    `json:"port"`
			Protocol string `json:"protocol"`
			Source   string `json:"source"`
			RuleID   string `json:"ruleId"`
			Reason   string `json:"reason"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		action := strings.ToLower(strings.TrimSpace(a.Action))
		if action != "allow" && action != "delete" {
			return claudeToolErr(spec.Category, hostID, hostName, "1Panel 防火墙参数无效", errors.New("action 必须为 allow 或 delete")), true
		}
		if action == "allow" {
			proto := strings.ToLower(strings.TrimSpace(a.Protocol))
			if proto == "" {
				proto = "tcp"
			}
			source := strings.TrimSpace(a.Source)
			if a.Port <= 0 || a.Port > 65535 || (proto != "tcp" && proto != "udp" && proto != "tcp/udp") {
				return claudeToolErr(spec.Category, hostID, hostName, "1Panel 防火墙放行参数无效", errors.New("放行端口需提供有效 port（1..65535）与 protocol（tcp/udp/tcp/udp）")), true
			}
			summary := fmt.Sprintf("1Panel 防火墙放行端口 %d/%s", a.Port, proto)
			diffAfter := fmt.Sprintf("host: %s (%s)\naction: allow\nport: %d\nprotocol: %s\nsource: %s", hostName, hostID, a.Port, proto, source)
			if r := strings.TrimSpace(a.Reason); r != "" {
				diffAfter += "\nreason: " + r
			}
			return s.runGuardedClaudeOnePanelWrite(
				ctx, spec, effectiveMode, policy, execCtx,
				hostID, hostName, rawArgs,
				"firewall_allow", "claude_onepanel_firewall_manage", "firewall", fmt.Sprintf("1Panel 防火墙端口 %d/%s", a.Port, proto),
				summary, diffAfter, recordAudit,
				func(cctx context.Context, c *onepanel.Client) error {
					return c.AllowFirewallPort(cctx, a.Port, proto, source)
				},
			), true
		}

		ruleID := strings.TrimSpace(a.RuleID)
		if ruleID == "" {
			return claudeToolErr(spec.Category, hostID, hostName, "1Panel 删除防火墙规则参数无效", errors.New("删除规则时 ruleId 不能为空")), true
		}
		summary := fmt.Sprintf("1Panel 删除防火墙规则 %s", truncateString(ruleID, 32))
		diffAfter := fmt.Sprintf("host: %s (%s)\naction: delete\nruleId: %s", hostName, hostID, ruleID)
		if r := strings.TrimSpace(a.Reason); r != "" {
			diffAfter += "\nreason: " + r
		}
		return s.runGuardedClaudeOnePanelWrite(
			ctx, spec, effectiveMode, policy, execCtx,
			hostID, hostName, rawArgs,
			"firewall_delete", "claude_onepanel_firewall_manage", "firewall", "1Panel 防火墙规则",
			summary, diffAfter, recordAudit,
			func(cctx context.Context, c *onepanel.Client) error {
				return c.DeleteFirewallRule(cctx, ruleID)
			},
		), true

	case "onepanel_backup_database":
		var a struct {
			HostID   string `json:"hostId"`
			Engine   string `json:"engine"`
			Instance string `json:"instance"`
			ID       uint64 `json:"id"`
			Name     string `json:"name"`
			Reason   string `json:"reason"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		engine := strings.ToLower(strings.TrimSpace(a.Engine))
		instance := strings.TrimSpace(a.Instance)
		name := strings.TrimSpace(a.Name)
		if (engine != "mysql" && engine != "mariadb" && engine != "postgresql") || instance == "" || a.ID == 0 || name == "" {
			return claudeToolErr(spec.Category, hostID, hostName, "1Panel 备份数据库参数无效", errors.New("engine（mysql/mariadb/postgresql）、instance、id 与 name 均为必填项")), true
		}
		target := onepanel.DatabaseTarget{
			Engine:   engine,
			Instance: instance,
			ID:       a.ID,
			Name:     name,
		}
		summary := fmt.Sprintf("1Panel 备份数据库 %s/%s/%s (#%d)", engine, instance, name, a.ID)
		diffAfter := fmt.Sprintf("host: %s (%s)\nengine: %s\ninstance: %s\ndatabase: %s (#%d)", hostName, hostID, engine, instance, name, a.ID)
		if r := strings.TrimSpace(a.Reason); r != "" {
			diffAfter += "\nreason: " + r
		}
		return s.runGuardedClaudeOnePanelWrite(
			ctx, spec, effectiveMode, policy, execCtx,
			hostID, hostName, rawArgs,
			"database_backup", "claude_onepanel_database_backup", "host", "1Panel "+target.AuditLabel(),
			summary, diffAfter, recordAudit,
			func(cctx context.Context, c *onepanel.Client) error {
				return c.BackupDatabase(cctx, target)
			},
		), true
	}

	return ClaudeToolExecResult{}, false
}
