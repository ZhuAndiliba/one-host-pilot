package ohpd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/protocol"
)

func TestClaudeOnePanelTools_PluginAwareVisibilityAndPermissionsOverview(t *testing.T) {
	srv, store := newPermTestServer(t)
	clock := time.Date(2026, 12, 7, 0, 10, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })
	if err := srv.SyncRegisteredPlugins(context.Background()); err != nil {
		t.Fatalf("SyncRegisteredPlugins: %v", err)
	}

	// Register an online full_access host so includeDebug=true (34 total tools vs 27 without one-panel).
	regRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID:   "host-1p-vis",
		Name: "1Panel Visibility Host",
		IP:   "10.30.0.1",
	}, nil)
	var reg protocol.RegisterHostResponse
	_ = json.Unmarshal(regRec.Body.Bytes(), &reg)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID:        "host-1p-vis",
		CredentialID:  reg.CredentialID,
		Seq:           1,
		CollectedAt:   clock,
		PayloadDigest: "sha256:1p-vis-1",
	}, probeHeaders(reg))
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-1p-vis/policy", protocol.UpdateClaudeHostPolicyRequest{
		PermissionTier: "full_access",
	}, nil)

	listMCPToolNames := func() []string {
		t.Helper()
		rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/mcp", map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/list",
		}, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("MCP tools/list failed: %d %s", rec.Code, rec.Body.String())
		}
		var parsed struct {
			Result struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
			t.Fatalf("decode tools/list: %v", err)
		}
		names := make([]string, 0, len(parsed.Result.Tools))
		for _, tool := range parsed.Result.Tools {
			names = append(names, tool.Name)
		}
		return names
	}

	// 1. one-panel plugin defaults to disabled -> MCP tools/list MUST omit all 7 onepanel_* tools (28 tools)!
	namesDisabled := listMCPToolNames()
	if len(namesDisabled) != 28 {
		t.Fatalf("expected 28 tools when one-panel plugin disabled, got %d (%v)", len(namesDisabled), namesDisabled)
	}
	for _, n := range namesDisabled {
		if strings.HasPrefix(n, "onepanel_") {
			t.Fatalf("expected %q omitted when one-panel plugin is disabled", n)
		}
	}

	// 2. Direct execution while plugin disabled returns clear Chinese error!
	resDisabled := srv.executeClaudeTool(context.Background(), "onepanel_list_overview",
		json.RawMessage(`{"hostId":"host-1p-vis"}`), ClaudeToolExecContext{})
	if resDisabled.Status != "error" || !strings.Contains(resDisabled.Output, "1Panel 插件当前未启用") {
		t.Fatalf("expected clear plugin-disabled error, got %+v", resDisabled)
	}

	// 3. GET /api/v1/claude/permissions MUST STILL return all 35 tools across 6 domains (for Settings pre-config)!
	ovRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/claude/permissions", nil, nil)
	if ovRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/claude/permissions failed: %d %s", ovRec.Code, ovRec.Body.String())
	}
	var ov protocol.ClaudePermissionsOverviewDTO
	_ = json.Unmarshal(ovRec.Body.Bytes(), &ov)
	if len(ov.Domains) != 6 || ov.Summary.TotalTools != 35 {
		t.Fatalf("expected 6 domains & 35 total tools in permissions overview, got domains=%d total=%d", len(ov.Domains), ov.Summary.TotalTools)
	}
	var foundOnePanelDomain bool
	for _, d := range ov.Domains {
		if d.ID == "one_panel" {
			foundOnePanelDomain = true
			if len(d.Tools) != 7 {
				t.Fatalf("expected 7 tools in one_panel domain, got %d", len(d.Tools))
			}
		}
	}
	if !foundOnePanelDomain {
		t.Fatal("expected one_panel domain in permissions overview")
	}

	// 4. Enable one-panel plugin -> MCP tools/list exposes all 35 tools!
	if _, err := store.SetPluginEnabled(context.Background(), onePanelPluginID, true, "admin", clock); err != nil {
		t.Fatalf("enable one-panel plugin: %v", err)
	}
	namesEnabled := listMCPToolNames()
	if len(namesEnabled) != 35 {
		t.Fatalf("expected 35 tools when one-panel plugin enabled, got %d", len(namesEnabled))
	}

	// 5. Deny one 1Panel tool via permission matrix -> tools/list exposes 34 tools & runtime blocks it!
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/permissions/tools", protocol.UpdateClaudeToolPoliciesRequest{
		Updates: []protocol.ClaudeToolPolicyUpdateItem{
			{ToolName: "onepanel_backup_database", Mode: ClaudeToolModeDeny},
		},
	}, nil)
	namesAfterDeny := listMCPToolNames()
	if len(namesAfterDeny) != 34 {
		t.Fatalf("expected 34 tools after denying 1 one-panel tool, got %d", len(namesAfterDeny))
	}
	for _, n := range namesAfterDeny {
		if n == "onepanel_backup_database" {
			t.Fatal("expected denied onepanel_backup_database omitted from tools/list")
		}
	}
	denyExec := srv.executeClaudeTool(context.Background(), "onepanel_backup_database",
		json.RawMessage(`{"hostId":"host-1p-vis","engine":"mysql","instance":"mysql-local","id":11,"name":"appdb"}`),
		ClaudeToolExecContext{},
	)
	if denyExec.Status != "blocked" {
		t.Fatalf("expected denied onepanel_backup_database blocked, got %+v", denyExec)
	}
}

func TestClaudeOnePanelTools_EndToEndReadWriteGuardsApprovalsAndAudit(t *testing.T) {
	const fakeOnePanelAPIKey = "1p_super_secret_api_key_do_not_leak_998877"

	var (
		mu             sync.Mutex
		calledPaths    []string
		cronEnabled    atomic.Bool
		backupTaskID   string
	)

	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/v2") {
			t.Errorf("expected /api/v2 path, got %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		sub := strings.TrimPrefix(r.URL.Path, "/api/v2")
		var body map[string]any
		if r.Method == http.MethodPost {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		mu.Lock()
		calledPaths = append(calledPaths, r.Method+" "+sub)
		mu.Unlock()

		switch sub {
		case "/dashboard/base/os":
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": map[string]any{"os": "linux", "platform": "ubuntu", "platformVersion": "24.04", "kernelArch": "x86_64"},
			})
		case "/apps/installed/list":
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": []map[string]any{
					{"id": 7, "name": "openresty", "key": "openresty", "status": "Running", "version": "1.25"},
				},
			})
		case "/openresty/status":
			writeJSON(w, http.StatusOK, map[string]any{"code": 200, "data": map[string]any{"status": "Running"}})
		case "/websites/search":
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": map[string]any{
					"total": 1,
					"items": []map[string]any{
						{"id": 8, "primaryDomain": "site.example.test", "alias": "site_main", "status": "Running", "type": "static"},
					},
				},
			})
		case "/websites/log/search":
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": map[string]any{
					"enable":  true,
					"content": "2026/12/07 [error] upstream timeout\nAuthorization: Bearer super_secret_header_tok\ntoken=abc123456\n",
					"end":     true,
				},
			})
		case "/cronjobs/search":
			st := "Disable"
			if cronEnabled.Load() {
				st = "Enable"
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": map[string]any{
					"total": 1,
					"items": []map[string]any{
						{"id": 9, "name": "nightly-backup", "type": "shell", "status": st, "spec": "0 3 * * *"},
					},
				},
			})
		case "/cronjobs/search/records":
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": map[string]any{
					"total": 1,
					"items": []map[string]any{
						{"id": 91, "status": "Success", "startTime": "2026-12-07T03:00:00Z", "interval": 2.5, "message": "backup ok api_key=leakme123"},
					},
				},
			})
		case "/hosts/firewall/settings":
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": map[string]any{
					"system":      map[string]any{"selected": "ufw"},
					"ipv6Enabled": false,
					"panelPort":   "19090",
					"sshPort":     "22",
				},
			})
		case "/hosts/firewall/rules/search":
			fwRuleObj := map[string]any{
				"scope":           map[string]any{"provider": "ufw", "family": "ipv4", "direction": "input", "chain": "incoming"},
				"nativeKind":      "ufw_rule",
				"destinationPort": "8080",
				"protocol":        "tcp",
				"sourceAddress":   "203.0.113.0/24",
				"action":          "accept",
				"description":     "test rule",
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": map[string]any{
					"total": 1,
					"items": []map[string]any{
						{
							"isWhitelist": false,
							"rule":        fwRuleObj,
							"observed": map[string]any{
								"rule": fwRuleObj,
								"locator": map[string]any{
									"provider":  "ufw",
									"scopeKey":  "ufw:incoming:ipv4",
									"canonical": "accept|tcp|203.0.113.0/24||8080|",
								},
								"instanceKey":     "sha256:" + strings.Repeat("a", 64),
								"parseStatus":     "supported",
								"protected":       false,
								"persistence":     "converged",
								"uncertainFields": []string{},
								"raw":             "8080/tcp ALLOW 203.0.113.0/24",
							},
						},
					},
				},
			})
		case "/hosts/firewall/rules", "/hosts/firewall/rules/delete":
			writeJSON(w, http.StatusOK, map[string]any{"code": 200, "data": map[string]any{}})
		case "/databases/db/list/mysql":
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": []map[string]any{{"id": 1, "database": "mysql-local", "type": "mysql", "from": "local"}},
			})
		case "/databases/db/list/mariadb", "/databases/db/list/postgresql":
			writeJSON(w, http.StatusOK, map[string]any{"code": 200, "data": []map[string]any{}})
		case "/databases/db/item/mysql":
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": []map[string]any{{"id": 11, "name": "appdb", "database": "mysql-local", "from": "local"}},
			})
		case "/backups/backup":
			if tid, _ := body["taskID"].(string); tid != "" {
				mu.Lock()
				backupTaskID = tid
				mu.Unlock()
			}
			writeJSON(w, http.StatusOK, map[string]any{"code": 200, "data": map[string]any{}})
		case "/backups/record/search":
			mu.Lock()
			tid := backupTaskID
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": map[string]any{
					"total": 1,
					"items": []map[string]any{
						{"id": 501, "downloadAccountID": 1, "accountType": "LOCAL", "taskID": tid, "fileName": "appdb_20261207.sql.gz", "status": "Success", "createdAt": "2026-12-07T00:15:00Z"},
					},
				},
			})
		case "/apps/installed/op", "/websites/operate", "/cronjobs/handle":
			writeJSON(w, http.StatusOK, map[string]any{"code": 200, "message": "ok"})
		case "/cronjobs/status":
			cronEnabled.Store(body["status"] == "Enable")
			writeJSON(w, http.StatusOK, map[string]any{"code": 200, "message": "ok"})
		default:
			t.Errorf("unexpected 1Panel route: %s %s", r.Method, sub)
			http.NotFound(w, r)
		}
	}))
	defer panel.Close()

	srv, store := newPermTestServer(t)
	clock := time.Date(2026, 12, 7, 0, 15, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })
	if err := srv.SyncRegisteredPlugins(context.Background()); err != nil {
		t.Fatalf("SyncRegisteredPlugins: %v", err)
	}
	if _, err := store.SetPluginEnabled(context.Background(), onePanelPluginID, true, "admin", clock); err != nil {
		t.Fatalf("enable one-panel plugin: %v", err)
	}

	// Register online host with confirm_write policy and 1Panel v2 binding.
	regRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID:   "host-1p-e2e",
		Name: "1Panel E2E Host",
		IP:   "10.30.0.2",
	}, nil)
	var reg protocol.RegisterHostResponse
	_ = json.Unmarshal(regRec.Body.Bytes(), &reg)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID:        "host-1p-e2e",
		CredentialID:  reg.CredentialID,
		Seq:           1,
		CollectedAt:   clock,
		PayloadDigest: "sha256:1p-e2e-1",
	}, probeHeaders(reg))
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-1p-e2e/policy", protocol.UpdateClaudeHostPolicyRequest{
		PermissionTier: "confirm_write",
	}, nil)

	secretKey, err := srv.btSecretKey()
	if err != nil {
		t.Fatalf("btSecretKey: %v", err)
	}
	encKey, err := btpanel.EncryptAPIKey(secretKey, fakeOnePanelAPIKey)
	if err != nil {
		t.Fatalf("encrypt api key: %v", err)
	}
	_, err = store.UpsertPluginSetting(context.Background(), PluginSettingsRecord{
		PluginID:    onePanelPluginID,
		ScopeHostID: "host-1p-e2e",
		Config: map[string]string{
			"panelUrl":   panel.URL,
			"apiVersion": "v2",
		},
		SecretsEnc:    map[string]string{"apiKey": encKey},
		SecretsMasked: map[string]string{"apiKey": "1p_s****8877"},
	}, clock)
	if err != nil {
		t.Fatalf("UpsertPluginSetting: %v", err)
	}

	runInteractiveApproved := func(toolName, rawArgs string) ClaudeToolExecResult {
		t.Helper()
		var sawApproval bool
		res := srv.executeClaudeTool(context.Background(), toolName, json.RawMessage(rawArgs), ClaudeToolExecContext{
			SessionID:   "csess-1p-1",
			MessageID:   "cmsg-1p-1",
			ToolCallID:  "tc-1p-" + toolName,
			Interactive: true,
			Callbacks: ClaudeToolCallbacks{
				OnApprovalRequired: func(appr protocol.ClaudeApprovalDTO) {
					sawApproval = true
					if strings.Contains(appr.ArgsJSON, fakeOnePanelAPIKey) || strings.Contains(appr.DiffAfter, fakeOnePanelAPIKey) {
						t.Errorf("SECURITY VIOLATION: 1Panel API key leaked in approval card for %s", toolName)
					}
					go func() {
						time.Sleep(10 * time.Millisecond)
						_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/approvals/"+appr.ID+"/decision", protocol.ClaudeApprovalDecisionRequest{
							Decision: "approve",
						}, nil)
					}()
				},
			},
		})
		if !sawApproval {
			t.Fatalf("expected interactive approval for default-confirm tool %s, got res=%+v", toolName, res)
		}
		if strings.Contains(res.Output, fakeOnePanelAPIKey) {
			t.Fatalf("SECURITY VIOLATION: 1Panel API key leaked in %s output", toolName)
		}
		return res
	}

	// 1. onepanel_list_overview (scope=all) returns apps, websites, firewall, cronjobs, databases, ZERO secrets.
	ovRes := srv.executeClaudeTool(context.Background(), "onepanel_list_overview",
		json.RawMessage(`{"hostId":"host-1p-e2e","scope":"all"}`), ClaudeToolExecContext{})
	if ovRes.Status != "success" ||
		!strings.Contains(ovRes.Output, "openresty") ||
		!strings.Contains(ovRes.Output, "site.example.test") ||
		!strings.Contains(ovRes.Output, "nightly-backup") ||
		!strings.Contains(ovRes.Output, "appdb") ||
		!strings.Contains(ovRes.Output, "8080") {
		t.Fatalf("onepanel_list_overview missing expected assets: %+v", ovRes)
	}
	if strings.Contains(ovRes.Output, fakeOnePanelAPIKey) {
		t.Fatal("SECURITY VIOLATION: 1Panel API key leaked in overview output")
	}

	// Extract firewall ruleId from overview for delete test.
	var ovParsed struct {
		Firewall struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		} `json:"firewall"`
	}
	_ = json.Unmarshal([]byte(ovRes.Output), &ovParsed)
	if len(ovParsed.Firewall.Items) == 0 || ovParsed.Firewall.Items[0].ID == "" {
		t.Fatalf("expected firewall rule ID in overview, got %s", ovRes.Output)
	}
	fwRuleID := ovParsed.Firewall.Items[0].ID

	// 2. onepanel_read_logs (website + cronjob) redacts secrets cleanly!
	webLog := srv.executeClaudeTool(context.Background(), "onepanel_read_logs",
		json.RawMessage(`{"hostId":"host-1p-e2e","targetType":"website","id":8,"logKind":"error"}`), ClaudeToolExecContext{})
	if webLog.Status != "success" || !strings.Contains(webLog.Output, "upstream timeout") {
		t.Fatalf("onepanel_read_logs website failed: %+v", webLog)
	}
	if strings.Contains(webLog.Output, "super_secret_header_tok") || strings.Contains(webLog.Output, "abc123456") {
		t.Fatalf("SECURITY VIOLATION: secret not redacted from website log: %s", webLog.Output)
	}

	cronLog := srv.executeClaudeTool(context.Background(), "onepanel_read_logs",
		json.RawMessage(`{"hostId":"host-1p-e2e","targetType":"cronjob","id":9}`), ClaudeToolExecContext{})
	if cronLog.Status != "success" || !strings.Contains(cronLog.Output, `"status":"Success"`) {
		t.Fatalf("onepanel_read_logs cronjob failed: %+v", cronLog)
	}
	if strings.Contains(cronLog.Output, "leakme123") {
		t.Fatalf("SECURITY VIOLATION: secret not stripped from cronjob run output: %s", cronLog.Output)
	}

	// 3. Stateless non-interactive write tool call MUST be blocked under default confirm!
	blockedNonInt := srv.executeClaudeTool(context.Background(), "onepanel_operate_app",
		json.RawMessage(`{"hostId":"host-1p-e2e","id":7,"name":"openresty","action":"restart"}`),
		ClaudeToolExecContext{Interactive: false},
	)
	if blockedNonInt.Status != "blocked" {
		t.Fatalf("expected non-interactive default-confirm 1Panel write blocked, got %+v", blockedNonInt)
	}

	// 4. All 5 write tools execute cleanly with interactive approval & write guards!
	if res := runInteractiveApproved("onepanel_operate_app", `{"hostId":"host-1p-e2e","id":7,"name":"openresty","action":"restart","reason":"重载"}`); res.Status != "success" {
		t.Fatalf("onepanel_operate_app failed: %+v", res)
	}
	if res := runInteractiveApproved("onepanel_toggle_website", `{"hostId":"host-1p-e2e","id":8,"name":"site.example.test","enabled":true}`); res.Status != "success" {
		t.Fatalf("onepanel_toggle_website failed: %+v", res)
	}
	if res := runInteractiveApproved("onepanel_operate_cronjob", `{"hostId":"host-1p-e2e","id":9,"name":"nightly-backup","action":"enable"}`); res.Status != "success" {
		t.Fatalf("onepanel_operate_cronjob enable failed: %+v", res)
	}
	if res := runInteractiveApproved("onepanel_operate_cronjob", `{"hostId":"host-1p-e2e","id":9,"name":"nightly-backup","action":"run"}`); res.Status != "success" {
		t.Fatalf("onepanel_operate_cronjob run failed: %+v", res)
	}
	if res := runInteractiveApproved("onepanel_manage_firewall", `{"hostId":"host-1p-e2e","action":"allow","port":9443,"protocol":"tcp","source":"203.0.113.10"}`); res.Status != "success" {
		t.Fatalf("onepanel_manage_firewall allow failed: %+v", res)
	}
	if res := runInteractiveApproved("onepanel_manage_firewall", `{"hostId":"host-1p-e2e","action":"delete","ruleId":"`+fwRuleID+`"}`); res.Status != "success" {
		t.Fatalf("onepanel_manage_firewall delete failed: %+v", res)
	}
	if res := runInteractiveApproved("onepanel_backup_database", `{"hostId":"host-1p-e2e","engine":"mysql","instance":"mysql-local","id":11,"name":"appdb"}`); res.Status != "success" {
		t.Fatalf("onepanel_backup_database failed: %+v", res)
	}

	// 5. GlobalWriteKillSwitch unconditionally blocks 1Panel write tools even when set to "auto"!
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/permissions/tools", protocol.UpdateClaudeToolPoliciesRequest{
		Updates: []protocol.ClaudeToolPolicyUpdateItem{
			{ToolName: "onepanel_operate_app", Mode: ClaudeToolModeAuto},
		},
	}, nil)
	ks := true
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{
		GlobalWriteKillSwitch: &ks,
	}, nil)
	ksRes := srv.executeClaudeTool(context.Background(), "onepanel_operate_app",
		json.RawMessage(`{"hostId":"host-1p-e2e","id":7,"name":"openresty","action":"restart"}`),
		ClaudeToolExecContext{},
	)
	if ksRes.Status != "blocked" {
		t.Fatalf("expected GlobalWriteKillSwitch to block 1Panel write even under auto mode, got %+v", ksRes)
	}

	// 6. Verify all 5 required audit actions were recorded & ZERO API key leaked!
	audits, _ := store.ListAuditLogs(context.Background(), "host-1p-e2e", 80)
	seen := map[string]bool{}
	for _, a := range audits {
		seen[a.Action] = true
		if strings.Contains(a.Detail, fakeOnePanelAPIKey) {
			t.Fatalf("SECURITY VIOLATION: 1Panel API key leaked in audit log: %+v", a)
		}
	}
	for _, want := range []string{
		"claude_onepanel_app_operate",
		"claude_onepanel_website_toggle",
		"claude_onepanel_cronjob_operate",
		"claude_onepanel_firewall_manage",
		"claude_onepanel_database_backup",
	} {
		if !seen[want] {
			t.Fatalf("expected audit action %q recorded, seen=%v", want, seen)
		}
	}
}
