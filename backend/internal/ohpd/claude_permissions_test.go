package ohpd

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/db"
	"one-host-pilot/backend/internal/dnsprovider"
	"one-host-pilot/backend/internal/protocol"
	"one-host-pilot/backend/migrations"
)

func boolPtrPerm(v bool) *bool { return &v }

type fakeClaudeDNSProvider struct {
	mu      sync.Mutex
	records []dnsprovider.DNSRecord
	nextID  int
}

func (f *fakeClaudeDNSProvider) Kind() dnsprovider.ProviderKind { return dnsprovider.ProviderCloudflare }
func (f *fakeClaudeDNSProvider) VerifyCredentials(context.Context) dnsprovider.VerifyResult {
	return dnsprovider.VerifyResult{OK: true}
}
func (f *fakeClaudeDNSProvider) ListZones(context.Context) (dnsprovider.ListZonesResult, error) {
	return dnsprovider.ListZonesResult{
		Zones: []dnsprovider.ZoneInfo{{ZoneID: "z-1", Domain: "example.com", Status: "active"}},
	}, nil
}
func (f *fakeClaudeDNSProvider) ListRecords(_ context.Context, _, _ string) ([]dnsprovider.DNSRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]dnsprovider.DNSRecord, len(f.records))
	copy(out, f.records)
	return out, nil
}
func (f *fakeClaudeDNSProvider) CreateRecord(_ context.Context, in dnsprovider.UpsertRecordInput) (dnsprovider.DNSRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	rec := dnsprovider.DNSRecord{
		ProviderRecordID: "cf-rec-" + string(rune('0'+f.nextID)),
		RR:               in.RR,
		FQDN:             dnsprovider.BuildFQDN(in.RR, in.Domain),
		Type:             in.Type,
		Content:          in.Content,
		TTL:              in.TTL,
		Proxied:          in.Proxied,
		Priority:         in.Priority,
		Line:             in.Line,
	}
	f.records = append(f.records, rec)
	return rec, nil
}
func (f *fakeClaudeDNSProvider) UpdateRecord(_ context.Context, _, _, providerRecordID string, in dnsprovider.UpsertRecordInput) (dnsprovider.DNSRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.records {
		if f.records[i].ProviderRecordID == providerRecordID {
			f.records[i].RR = in.RR
			f.records[i].FQDN = dnsprovider.BuildFQDN(in.RR, in.Domain)
			f.records[i].Type = in.Type
			f.records[i].Content = in.Content
			f.records[i].TTL = in.TTL
			f.records[i].Proxied = in.Proxied
			return f.records[i], nil
		}
	}
	return dnsprovider.DNSRecord{}, ErrNotFound
}
func (f *fakeClaudeDNSProvider) DeleteRecord(_ context.Context, _, _, providerRecordID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.records {
		if f.records[i].ProviderRecordID == providerRecordID {
			f.records = append(f.records[:i], f.records[i+1:]...)
			return nil
		}
	}
	return ErrNotFound
}

func newPermTestServer(t *testing.T) (*Server, *MemStore) {
	t.Helper()
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cfg.LocalHostID = "none"
	cfg.DisableLocalExec = true
	srv := NewServer(cfg, store)
	return srv, store
}

func TestClaudePermissions_MatrixCRUDDomainToggleResetMCPHideAndConfirmOverride(t *testing.T) {
	srv, store := newPermTestServer(t)
	clock := time.Date(2026, 12, 6, 22, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	// Register an online host with full_access tier.
	regRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID:   "host-perm-fa",
		Name: "Perm FullAccess Host",
		IP:   "10.10.0.1",
	}, nil)
	var reg protocol.RegisterHostResponse
	_ = json.Unmarshal(regRec.Body.Bytes(), &reg)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID:        "host-perm-fa",
		CredentialID:  reg.CredentialID,
		Seq:           1,
		CollectedAt:   clock,
		PayloadDigest: "sha256:perm-1",
	}, probeHeaders(reg))
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-perm-fa/policy", protocol.UpdateClaudeHostPolicyRequest{
		PermissionTier: "full_access",
	}, nil)

	fakeExec := &claudeTestFakeExecutor{}
	srv.SetExecutor(fakeExec)

	// 1. GET /api/v1/claude/permissions returns 5 domains & 27 tools.
	getRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/claude/permissions", nil, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/claude/permissions failed: %d %s", getRec.Code, getRec.Body.String())
	}
	var ov protocol.ClaudePermissionsOverviewDTO
	if err := json.Unmarshal(getRec.Body.Bytes(), &ov); err != nil {
		t.Fatalf("decode permissions overview: %v", err)
	}
	if len(ov.Domains) != 5 {
		t.Fatalf("expected 5 domains, got %d", len(ov.Domains))
	}
	if ov.Summary.TotalTools != 27 {
		t.Fatalf("expected 27 total tools, got %+v", ov.Summary)
	}
	if len(ov.BuiltinCommands) == 0 || len(ov.ReadonlyRoots) == 0 || len(ov.Redlines.SecretPaths) == 0 {
		t.Fatalf("expected populated builtins/roots/redlines, got %d/%d/%d",
			len(ov.BuiltinCommands), len(ov.ReadonlyRoots), len(ov.Redlines.SecretPaths))
	}

	// 2. Batch update: deny bt_list_sites + bt_create_reverse_proxy_site, and explicitly set run_host_action = confirm.
	putRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/permissions/tools", protocol.UpdateClaudeToolPoliciesRequest{
		Updates: []protocol.ClaudeToolPolicyUpdateItem{
			{ToolName: "bt_list_sites", Mode: ClaudeToolModeDeny},
			{ToolName: "bt_create_reverse_proxy_site", Mode: ClaudeToolModeDeny},
			{ToolName: "run_host_action", Mode: ClaudeToolModeConfirm},
		},
	}, nil)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/claude/permissions/tools failed: %d %s", putRec.Code, putRec.Body.String())
	}
	var updatedOv protocol.ClaudePermissionsOverviewDTO
	_ = json.Unmarshal(putRec.Body.Bytes(), &updatedOv)
	if updatedOv.Summary.DeniedTools != 2 {
		t.Fatalf("expected 2 denied tools, got %+v", updatedOv.Summary)
	}

	// 3. MCP tools/list MUST omit denied tools!
	mcpListRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/list",
	}, nil)
	if mcpListRec.Code != http.StatusOK {
		t.Fatalf("MCP tools/list failed: %d", mcpListRec.Code)
	}
	mcpBody := mcpListRec.Body.String()
	if strings.Contains(mcpBody, `"bt_list_sites"`) || strings.Contains(mcpBody, `"bt_create_reverse_proxy_site"`) {
		t.Fatalf("expected denied tools hidden from MCP tools/list, got %s", mcpBody)
	}
	if !strings.Contains(mcpBody, `"list_dns_records"`) || !strings.Contains(mcpBody, `"bt_set_site_ssl"`) {
		t.Fatalf("expected non-denied DNS/Baota tools present in MCP tools/list")
	}

	// 4. Direct execution of denied tool MUST be blocked with clear Chinese error!
	denyRes := srv.executeClaudeTool(context.Background(), "bt_list_sites", json.RawMessage(`{"hostId":"host-perm-fa"}`), ClaudeToolExecContext{})
	if denyRes.Status != "blocked" || !strings.Contains(denyRes.Output, "禁用") {
		t.Fatalf("expected denied tool blocked, got %+v", denyRes)
	}

	// 5. Explicit confirm override on run_host_action MUST force approval EVEN under full_access!
	// Non-interactive call blocks because approval cannot be bypassed.
	nonIntRes := srv.executeClaudeTool(context.Background(), "run_host_action",
		json.RawMessage(`{"hostId":"host-perm-fa","actionCode":"docker_restart","targetObjectId":"web"}`),
		ClaudeToolExecContext{Interactive: false},
	)
	if nonIntRes.Status != "blocked" || fakeExec.hostActionHits != 0 {
		t.Fatalf("expected explicit confirm override to block non-interactive full_access write, got res=%+v hits=%d", nonIntRes, fakeExec.hostActionHits)
	}

	// Interactive call triggers OnApprovalRequired and executes once approved!
	var gotApprovalID string
	intRes := srv.executeClaudeTool(context.Background(), "run_host_action",
		json.RawMessage(`{"hostId":"host-perm-fa","actionCode":"docker_restart","targetObjectId":"web"}`),
		ClaudeToolExecContext{
			SessionID:   "csess-perm-1",
			MessageID:   "cmsg-perm-1",
			ToolCallID:  "tc-perm-1",
			Interactive: true,
			Callbacks: ClaudeToolCallbacks{
				OnApprovalRequired: func(appr protocol.ClaudeApprovalDTO) {
					gotApprovalID = appr.ID
					go func() {
						time.Sleep(10 * time.Millisecond)
						_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/approvals/"+appr.ID+"/decision", protocol.ClaudeApprovalDecisionRequest{
							Decision: "approve",
						}, nil)
					}()
				},
			},
		},
	)
	if intRes.Status != "success" || gotApprovalID == "" || fakeExec.hostActionHits != 1 {
		t.Fatalf("expected approved full_access write with explicit confirm override, got res=%+v apprID=%q hits=%d", intRes, gotApprovalID, fakeExec.hostActionHits)
	}

	// 6. Reset tool policies -> denied tools reappear & audit trail recorded.
	resetRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/permissions/tools/reset", nil, nil)
	if resetRec.Code != http.StatusOK {
		t.Fatalf("POST /tools/reset failed: %d %s", resetRec.Code, resetRec.Body.String())
	}
	var resetOv protocol.ClaudePermissionsOverviewDTO
	_ = json.Unmarshal(resetRec.Body.Bytes(), &resetOv)
	if resetOv.Summary.DeniedTools != 0 {
		t.Fatalf("expected 0 denied tools after reset, got %+v", resetOv.Summary)
	}

	audits, _ := store.ListAuditLogs(context.Background(), "", 30)
	var sawUpdate, sawReset bool
	for _, a := range audits {
		if a.Action == "claude_tool_policy_update" {
			sawUpdate = true
		}
		if a.Action == "claude_tool_policy_reset" {
			sawReset = true
		}
	}
	if !sawUpdate || !sawReset {
		t.Fatalf("expected tool policy audit entries, got update=%v reset=%v", sawUpdate, sawReset)
	}
}

func TestClaudePermissions_DynamicSSHRulesValidatorTesterAndExecution(t *testing.T) {
	tmp := t.TempDir()
	clientKey := generateTestEd25519Key(t, tmp, "ohp_ed25519")
	hostKey := generateTestEd25519Key(t, tmp, "host_ed25519")
	sshSrv := startTestInProcessSSHServerWithExec(t, clientKey.authorizedPub, hostKey.signer)

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cfg.MasterSSHKeyPath = clientKey.privateKeyPath
	cfg.MasterSSHKnownHosts = filepath.Join(tmp, "known_hosts")
	cfg.LocalHostID = "none"
	cfg.DisableLocalExec = true
	srv := NewServer(cfg, store)

	clock := time.Date(2026, 12, 6, 22, 10, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	// Register online read_only host (NO Debug Shell enabled!).
	regRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID:   "host-ssh-rules",
		Name: "Rules Host",
		IP:   sshSrv.host,
	}, nil)
	var reg protocol.RegisterHostResponse
	_ = json.Unmarshal(regRec.Body.Bytes(), &reg)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID:        "host-ssh-rules",
		CredentialID:  reg.CredentialID,
		Seq:           1,
		CollectedAt:   clock,
		PayloadDigest: "sha256:rules-1",
	}, probeHeaders(reg))
	_, _ = store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID:  "host-ssh-rules",
		SSHHost: sshSrv.host,
		SSHPort: sshSrv.port,
		SSHUser: "root",
	}, clock)

	testRule := func(cmd string) protocol.ClaudeCommandRuleTestResult {
		t.Helper()
		rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/permissions/rules/test", protocol.TestClaudeCommandRuleRequest{
			Command: cmd,
		}, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /rules/test failed for %q: %d %s", cmd, rec.Code, rec.Body.String())
		}
		var r protocol.ClaudeCommandRuleTestResult
		_ = json.Unmarshal(rec.Body.Bytes(), &r)
		return r
	}

	// 1. Reject dangerous binaries for allow_auto & shell injection in custom_allow_cmd.
	for _, bad := range []protocol.UpsertClaudeCommandRuleRequest{
		{RuleType: ClaudeRuleTypeCustomAllowCmd, Pattern: "rm -rf /tmp/foo", Action: ClaudeRuleActionAllowAuto},
		{RuleType: ClaudeRuleTypeCustomAllowCmd, Pattern: "bash -c whoami", Action: ClaudeRuleActionAllowAuto},
		{RuleType: ClaudeRuleTypeCustomAllowCmd, Pattern: "python3 -m http.server", Action: ClaudeRuleActionAllowAuto},
		{RuleType: ClaudeRuleTypeCustomAllowCmd, Pattern: "pm2 list; id", Action: ClaudeRuleActionAllowAuto},
		{RuleType: ClaudeRuleTypeCustomAllowCmd, Pattern: "pm2 list > /tmp/x", Action: ClaudeRuleActionAllowAuto},
		{RuleType: ClaudeRuleTypeReadonlyRoot, Pattern: "/", Action: ClaudeRuleActionAllowAuto},
		{RuleType: ClaudeRuleTypeReadonlyRoot, Pattern: "/etc/ohp", Action: ClaudeRuleActionAllowAuto},
		{RuleType: ClaudeRuleTypeReadonlyRoot, Pattern: "/root/.ssh", Action: ClaudeRuleActionAllowAuto},
	} {
		rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/permissions/rules", bad, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 rejecting unsafe rule %+v, got %d %s", bad, rec.Code, rec.Body.String())
		}
	}

	// 2. Add custom_allow_cmd: `pm2 list` (allow_auto) and `nginx -s reload` (require_confirm).
	if rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/permissions/rules", protocol.UpsertClaudeCommandRuleRequest{
		RuleType: ClaudeRuleTypeCustomAllowCmd,
		Pattern:  "pm2 list",
		Action:   ClaudeRuleActionAllowAuto,
		Note:     "允许自动查看 pm2 进程",
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("add pm2 list failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/permissions/rules", protocol.UpsertClaudeCommandRuleRequest{
		RuleType: ClaudeRuleTypeCustomAllowCmd,
		Pattern:  "nginx -s reload",
		Action:   ClaudeRuleActionRequireConfirm,
		Note:     "允许经审批平滑重载 Nginx",
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("add nginx -s reload failed: %d %s", rec.Code, rec.Body.String())
	}

	// Rule tester matches both cleanly (including safe pipe!).
	if r := testRule("pm2 list | grep online"); r.Decision != ClaudeRuleActionAllowAuto || r.MatchedSource != "custom_allow" {
		t.Fatalf("expected allow_auto custom_allow for pm2 list pipe, got %+v", r)
	}
	if r := testRule("nginx -s reload"); r.Decision != ClaudeRuleActionRequireConfirm || r.MatchedSource != "custom_allow" {
		t.Fatalf("expected require_confirm custom_allow for nginx -s reload, got %+v", r)
	}

	// Execute `pm2 list` on read_only host directly via ssh_readonly_inspect!
	pm2Exec := srv.executeClaudeTool(context.Background(), "ssh_readonly_inspect",
		json.RawMessage(`{"hostId":"host-ssh-rules","command":"pm2 list"}`),
		ClaudeToolExecContext{},
	)
	if pm2Exec.Status != "success" || !strings.Contains(pm2Exec.Output, "pm2 list") {
		t.Fatalf("expected pm2 list to run via custom allowlist, got %+v", pm2Exec)
	}

	// Execute `nginx -s reload` on read_only host -> requires approval, succeeds once approved (NO Debug Shell needed!).
	var reloadApprID string
	reloadExec := srv.executeClaudeTool(context.Background(), "ssh_readonly_inspect",
		json.RawMessage(`{"hostId":"host-ssh-rules","command":"nginx -s reload"}`),
		ClaudeToolExecContext{
			SessionID:   "csess-rules-1",
			MessageID:   "cmsg-rules-1",
			ToolCallID:  "tc-rules-1",
			Interactive: true,
			Callbacks: ClaudeToolCallbacks{
				OnApprovalRequired: func(appr protocol.ClaudeApprovalDTO) {
					reloadApprID = appr.ID
					go func() {
						time.Sleep(10 * time.Millisecond)
						_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/approvals/"+appr.ID+"/decision", protocol.ClaudeApprovalDecisionRequest{
							Decision: "approve",
						}, nil)
					}()
				},
			},
		},
	)
	if reloadExec.Status != "success" || reloadApprID == "" || !strings.Contains(reloadExec.Output, "nginx -s reload") {
		t.Fatalf("expected approved nginx -s reload to execute without debug shell, got res=%+v appr=%q", reloadExec, reloadApprID)
	}

	// 3. Built-in command disable override (`curl` disabled -> blocked).
	if rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/permissions/rules", protocol.UpsertClaudeCommandRuleRequest{
		RuleType: ClaudeRuleTypeBuiltinCmdOverride,
		Pattern:  "curl",
		Enabled:  boolPtrPerm(false),
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("disable curl failed: %d %s", rec.Code, rec.Body.String())
	}
	if r := testRule("curl -I https://example.com"); r.Decision != "blocked" {
		t.Fatalf("expected disabled builtin curl to be blocked, got %+v", r)
	}

	// 4. Custom readonly_root (`/programs` added) + built-in root disabled (`/var/log` disabled).
	if r := testRule("cat /programs/app.log"); r.Decision != "blocked" {
		t.Fatalf("expected /programs blocked before adding readonly_root, got %+v", r)
	}
	if rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/permissions/rules", protocol.UpsertClaudeCommandRuleRequest{
		RuleType: ClaudeRuleTypeReadonlyRoot,
		Pattern:  "/programs",
		Enabled:  boolPtrPerm(true),
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("add /programs readonly_root failed: %d %s", rec.Code, rec.Body.String())
	}
	if r := testRule("cat /programs/app.log"); r.Decision != ClaudeRuleActionAllowAuto {
		t.Fatalf("expected cat /programs/app.log allowed after adding readonly_root, got %+v", r)
	}
	if rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/permissions/rules", protocol.UpsertClaudeCommandRuleRequest{
		RuleType: ClaudeRuleTypeReadonlyRoot,
		Pattern:  "/var/log",
		Enabled:  boolPtrPerm(false),
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("disable /var/log root failed: %d %s", rec.Code, rec.Body.String())
	}
	if r := testRule("cat /var/log/syslog"); r.Decision != "blocked" {
		t.Fatalf("expected cat /var/log/syslog blocked after disabling builtin root, got %+v", r)
	}

	// 5. Custom deny rule (`docker logs`) overrides builtin allowlist!
	denyAddRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/permissions/rules", protocol.UpsertClaudeCommandRuleRequest{
		RuleType: ClaudeRuleTypeCustomDeny,
		Pattern:  "docker logs",
		Note:     "防止直接输出业务日志",
	}, nil)
	if denyAddRec.Code != http.StatusOK {
		t.Fatalf("add custom_deny failed: %d %s", denyAddRec.Code, denyAddRec.Body.String())
	}
	var ovAfterDeny protocol.ClaudePermissionsOverviewDTO
	_ = json.Unmarshal(denyAddRec.Body.Bytes(), &ovAfterDeny)
	if r := testRule("docker logs web"); r.Decision != "blocked" || r.MatchedSource != "custom_deny" {
		t.Fatalf("expected docker logs blocked by custom_deny, got %+v", r)
	}

	// 6. L0 immutable redlines ALWAYS win!
	for _, redCmd := range []string{"cat /etc/shadow", "cat /etc/ohp/docker.env", "rm -rf /", "pm2 list && cat /etc/ohp/docker.env"} {
		if r := testRule(redCmd); r.Decision != "blocked" || r.MatchedSource != "redline" {
			t.Fatalf("expected L0 redline block for %q, got %+v", redCmd, r)
		}
	}

	// 7. PATCH & DELETE & RESET rules.
	if len(ovAfterDeny.CustomDenyRules) != 1 {
		t.Fatalf("expected 1 custom deny rule, got %d", len(ovAfterDeny.CustomDenyRules))
	}
	denyID := ovAfterDeny.CustomDenyRules[0].ID
	if rec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/claude/permissions/rules/"+denyID, protocol.PatchClaudeCommandRuleRequest{
		Enabled: boolPtrPerm(false),
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("PATCH rule failed: %d %s", rec.Code, rec.Body.String())
	}
	if r := testRule("docker logs web"); r.Decision != ClaudeRuleActionAllowAuto {
		t.Fatalf("expected docker logs allowed when custom_deny disabled, got %+v", r)
	}
	if rec := doJSONReq(t, srv, http.MethodDelete, "/api/v1/claude/permissions/rules/"+denyID, nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("DELETE rule failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/permissions/rules/reset", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("POST /rules/reset failed: %d %s", rec.Code, rec.Body.String())
	}
	if r := testRule("cat /var/log/syslog"); r.Decision != ClaudeRuleActionAllowAuto {
		t.Fatalf("expected /var/log restored after reset, got %+v", r)
	}
}

func TestClaudePermissions_DNSAndBaotaMCPToolsAndProbeOnlyIsolation(t *testing.T) {
	srv, store := newPermTestServer(t)
	clock := time.Date(2026, 12, 6, 22, 20, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	// 1. Seed DNS provider account + domain + fake provider factory + fake endpoint prober.
	secretKey, err := srv.btSecretKey()
	if err != nil {
		t.Fatalf("btSecretKey: %v", err)
	}
	encCF, err := btpanel.EncryptAPIKey(secretKey, "cf_dummy_token_for_unit_test")
	if err != nil {
		t.Fatalf("encrypt cf token: %v", err)
	}
	acct, err := store.UpsertDNSProviderAccount(context.Background(), DNSProviderAccountRecord{
		ID:       "dnsacct-test-1",
		Provider: "cloudflare",
		Name:     "Test CF",
		Enabled:  true,
		SecretsEnc: map[string]string{
			"apiToken": encCF,
		},
	}, clock)
	if err != nil {
		t.Fatalf("UpsertDNSProviderAccount: %v", err)
	}
	dom, err := store.UpsertSyncedDomain(context.Background(), SyncedDomainUpsert{
		Domain:            "example.com",
		Provider:          "cloudflare",
		ProviderAccountID: acct.ID,
		ProviderZoneID:    "z-1",
		Status:            "healthy",
	}, clock)
	if err != nil {
		t.Fatalf("UpsertSyncedDomain: %v", err)
	}

	fakeDNS := &fakeClaudeDNSProvider{
		records: []dnsprovider.DNSRecord{
			{ProviderRecordID: "cf-rec-0", RR: "@", FQDN: "example.com", Type: "A", Content: "203.0.113.10", TTL: 300},
		},
	}
	srv.SetDNSProviderFactory(func(_ dnsprovider.ProviderKind, _ dnsProviderCreds) (dnsprovider.Provider, error) {
		return fakeDNS, nil
	})
	srv.SetEndpointProber(func(_ context.Context, ep protocol.HostnameEndpoint, now time.Time) EndpointProbeObservation {
		ip := "203.0.113.10"
		code := 200
		lat := 42
		days := 80
		return EndpointProbeObservation{
			EndpointID:     ep.ID,
			DNSStatus:      "matched",
			ObservedValue:  &ip,
			DNSMatch:       true,
			TLSStatus:      "valid",
			TLSIssuer:      "Let's Encrypt",
			TLSDaysLeft:    &days,
			HTTPStatus:     &code,
			HTTPLatencyMs:  &lat,
			EndpointHealth: "healthy",
			ObservedAt:     now,
		}
	})

	// 1a. list_dns_records (by domain name) pulls live records when cache empty.
	listDNS := srv.executeClaudeTool(context.Background(), "list_dns_records", json.RawMessage(`{"domain":"example.com"}`), ClaudeToolExecContext{})
	if listDNS.Status != "success" || !strings.Contains(listDNS.Output, "203.0.113.10") {
		t.Fatalf("list_dns_records failed: %+v", listDNS)
	}

	// 1b. probe_endpoint probes arbitrary fqdn cleanly.
	probeRes := srv.executeClaudeTool(context.Background(), "probe_endpoint", json.RawMessage(`{"fqdn":"app.example.com"}`), ClaudeToolExecContext{})
	if probeRes.Status != "success" || !strings.Contains(probeRes.Output, `"endpointHealth":"healthy"`) {
		t.Fatalf("probe_endpoint failed: %+v", probeRes)
	}

	// 1c. create_dns_record defaults to confirm -> requires interactive approval with hostId="" synthetic target!
	var dnsApprHostName string
	createDNS := srv.executeClaudeTool(context.Background(), "create_dns_record",
		json.RawMessage(`{"domain":"example.com","type":"A","name":"panel","value":"203.0.113.20","ttl":300}`),
		ClaudeToolExecContext{
			SessionID:   "csess-dns-1",
			MessageID:   "cmsg-dns-1",
			ToolCallID:  "tc-dns-1",
			Interactive: true,
			Callbacks: ClaudeToolCallbacks{
				OnApprovalRequired: func(appr protocol.ClaudeApprovalDTO) {
					dnsApprHostName = appr.HostName
					go func() {
						time.Sleep(10 * time.Millisecond)
						_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/approvals/"+appr.ID+"/decision", protocol.ClaudeApprovalDecisionRequest{
							Decision: "approve",
						}, nil)
					}()
				},
			},
		},
	)
	if createDNS.Status != "success" || !strings.Contains(dnsApprHostName, "全局域名管理") || !strings.Contains(createDNS.Output, "panel.example.com") {
		t.Fatalf("create_dns_record failed: res=%+v apprHostName=%q", createDNS, dnsApprHostName)
	}

	// Verify created record exists in store & update/delete work when tool mode is set to "auto".
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/permissions/tools", protocol.UpdateClaudeToolPoliciesRequest{
		Updates: []protocol.ClaudeToolPolicyUpdateItem{
			{ToolName: "update_dns_record", Mode: ClaudeToolModeAuto},
			{ToolName: "delete_dns_record", Mode: ClaudeToolModeAuto},
		},
	}, nil)
	recsAfterCreate, _ := store.ListDomainDNSRecords(context.Background(), dom.ID)
	var panelRecID string
	for _, r := range recsAfterCreate {
		if r.RR == "panel" {
			panelRecID = r.ID
			break
		}
	}
	if panelRecID == "" {
		t.Fatalf("expected panel record persisted in store, got %+v", recsAfterCreate)
	}

	updDNS := srv.executeClaudeTool(context.Background(), "update_dns_record",
		json.RawMessage(`{"domain":"example.com","recordId":"`+panelRecID+`","type":"A","name":"panel","value":"203.0.113.21","ttl":600}`),
		ClaudeToolExecContext{},
	)
	if updDNS.Status != "success" || !strings.Contains(updDNS.Output, "203.0.113.21") {
		t.Fatalf("update_dns_record under auto mode failed: %+v", updDNS)
	}
	delDNS := srv.executeClaudeTool(context.Background(), "delete_dns_record",
		json.RawMessage(`{"domain":"example.com","recordId":"`+panelRecID+`"}`),
		ClaudeToolExecContext{},
	)
	if delDNS.Status != "success" {
		t.Fatalf("delete_dns_record under auto mode failed: %+v", delDNS)
	}

	// 2. Seed fake Baota panel server + host binding and test all 3 Baota MCP tools!
	const (
		fakeBtAPIKey  = "bt_super_secret_api_key_999"
		fakePrivKeyPM = "-----BEGIN PRIVATE KEY-----\nTOP_SECRET_SSL_PRIVATE_KEY_NEVER_LEAK\n-----END PRIVATE KEY-----"
		fakeCertPEM   = "-----BEGIN CERTIFICATE-----\nFAKE_CERT_BODY\n-----END CERTIFICATE-----"
	)
	var btCalls []string
	var btMu sync.Mutex
	btSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		key := r.URL.Path + "?" + r.URL.RawQuery
		btMu.Lock()
		btCalls = append(btCalls, key)
		btMu.Unlock()

		switch {
		case r.URL.Path == "/data" && r.URL.Query().Get("action") == "getData":
			writeJSON(w, http.StatusOK, map[string]any{
				"data": []map[string]any{
					{"id": 1, "name": "wild.example.com", "status": "1", "path": "/www/wwwroot/wild.example.com", "ps": "泛域名主站"},
				},
			})
		case r.URL.Path == "/site" && r.URL.Query().Get("action") == "AddSite":
			writeJSON(w, http.StatusOK, map[string]any{"siteStatus": true, "status": true, "msg": "创建成功"})
		case r.URL.Path == "/site" && r.URL.Query().Get("action") == "CreateProxy":
			writeJSON(w, http.StatusOK, map[string]any{"status": true, "msg": "添加反代成功"})
		case r.URL.Path == "/site" && r.URL.Query().Get("action") == "GetSSL":
			writeJSON(w, http.StatusOK, map[string]any{
				"status": true,
				"csr":    fakeCertPEM,
				"key":    fakePrivKeyPM,
				"cert_data": map[string]any{
					"issuer":   "Let's Encrypt",
					"notAfter": "2027-03-01",
					"subject":  "*.example.com",
				},
			})
		case r.URL.Path == "/site" && r.URL.Query().Get("action") == "SetSSL":
			if r.FormValue("key") != fakePrivKeyPM || r.FormValue("csr") != fakeCertPEM {
				writeJSON(w, http.StatusOK, map[string]any{"status": false, "msg": "missing cert/key"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"status": true, "msg": "证书部署成功"})
		case r.URL.Path == "/site" && r.URL.Query().Get("action") == "HttpToHttps":
			writeJSON(w, http.StatusOK, map[string]any{"status": true, "msg": "已开启强制 HTTPS"})
		default:
			writeJSON(w, http.StatusOK, map[string]any{"status": true})
		}
	}))
	defer btSrv.Close()

	// Register online host with confirm_write policy and Baota binding.
	btHostReg := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID:   "host-bt-1",
		Name: "BT Node",
		IP:   "10.20.0.1",
	}, nil)
	var btReg protocol.RegisterHostResponse
	_ = json.Unmarshal(btHostReg.Body.Bytes(), &btReg)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID:        "host-bt-1",
		CredentialID:  btReg.CredentialID,
		Seq:           1,
		CollectedAt:   clock,
		PayloadDigest: "sha256:bt-1",
	}, probeHeaders(btReg))
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-bt-1/policy", protocol.UpdateClaudeHostPolicyRequest{
		PermissionTier: "confirm_write",
	}, nil)
	encBtKey, _ := btpanel.EncryptAPIKey(secretKey, fakeBtAPIKey)
	_, err = store.UpsertBtBinding(context.Background(), BtBindingRecord{
		HostID:        "host-bt-1",
		PanelURL:      btSrv.URL,
		APIKeyEnc:     encBtKey,
		SkipTLSVerify: true,
	}, clock)
	if err != nil {
		t.Fatalf("UpsertBtBinding: %v", err)
	}
	if _, err := store.SetPluginEnabled(context.Background(), btPluginID, true, "admin", clock); err != nil {
		t.Fatalf("enable bt-panel plugin: %v", err)
	}

	// 2a. bt_list_sites returns sites and NEVER leaks Baota API key.
	btSites := srv.executeClaudeTool(context.Background(), "bt_list_sites", json.RawMessage(`{"hostId":"host-bt-1"}`), ClaudeToolExecContext{})
	if btSites.Status != "success" || !strings.Contains(btSites.Output, "wild.example.com") {
		t.Fatalf("bt_list_sites failed: %+v", btSites)
	}
	if strings.Contains(btSites.Output, fakeBtAPIKey) {
		t.Fatal("SECURITY VIOLATION: Baota API key leaked in bt_list_sites output")
	}

	// 2b. bt_create_reverse_proxy_site runs via interactive approval.
	btProxy := srv.executeClaudeTool(context.Background(), "bt_create_reverse_proxy_site",
		json.RawMessage(`{"hostId":"host-bt-1","domain":"panel.example.com","proxyUrl":"http://127.0.0.1:19113","enableWs":true,"disableCache":true}`),
		ClaudeToolExecContext{
			SessionID:   "csess-bt-1",
			MessageID:   "cmsg-bt-1",
			ToolCallID:  "tc-bt-1",
			Interactive: true,
			Callbacks: ClaudeToolCallbacks{
				OnApprovalRequired: func(appr protocol.ClaudeApprovalDTO) {
					go func() {
						time.Sleep(10 * time.Millisecond)
						_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/approvals/"+appr.ID+"/decision", protocol.ClaudeApprovalDecisionRequest{
							Decision: "approve",
						}, nil)
					}()
				},
			},
		},
	)
	if btProxy.Status != "success" || !strings.Contains(btProxy.Output, "panel.example.com") {
		t.Fatalf("bt_create_reverse_proxy_site failed: %+v", btProxy)
	}

	// 2c. bt_set_site_ssl with copyFromSite keeps private key 100% inside Go!
	var sslAppr protocol.ClaudeApprovalDTO
	btSSL := srv.executeClaudeTool(context.Background(), "bt_set_site_ssl",
		json.RawMessage(`{"hostId":"host-bt-1","siteName":"panel.example.com","copyFromSite":"wild.example.com","forceHttps":true}`),
		ClaudeToolExecContext{
			SessionID:   "csess-bt-1",
			MessageID:   "cmsg-bt-2",
			ToolCallID:  "tc-bt-2",
			Interactive: true,
			Callbacks: ClaudeToolCallbacks{
				OnApprovalRequired: func(appr protocol.ClaudeApprovalDTO) {
					sslAppr = appr
					go func() {
						time.Sleep(10 * time.Millisecond)
						_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/approvals/"+appr.ID+"/decision", protocol.ClaudeApprovalDecisionRequest{
							Decision: "approve",
						}, nil)
					}()
				},
			},
		},
	)
	if btSSL.Status != "success" {
		t.Fatalf("bt_set_site_ssl failed: %+v", btSSL)
	}
	if strings.Contains(btSSL.Output, fakePrivKeyPM) || strings.Contains(sslAppr.ArgsJSON, fakePrivKeyPM) || strings.Contains(sslAppr.DiffAfter, fakePrivKeyPM) {
		t.Fatal("SECURITY VIOLATION: SSL private key leaked into tool output or approval card")
	}

	// Direct PEM args redaction sanity check.
	redacted := sanitizeApprovalArgsJSON("bt_set_site_ssl", json.RawMessage(`{"hostId":"h","siteName":"a.com","certPem":"CERT","keyPem":"SECRET_KEY_123"}`))
	if strings.Contains(redacted, "SECRET_KEY_123") {
		t.Fatalf("SECURITY VIOLATION: sanitizeApprovalArgsJSON did not redact keyPem: %s", redacted)
	}

	// Check audit entries for DNS & Baota tools.
	audits, _ := store.ListAuditLogs(context.Background(), "", 50)
	seen := map[string]bool{}
	for _, a := range audits {
		seen[a.Action] = true
		if strings.Contains(a.Detail, fakePrivKeyPM) || strings.Contains(a.Detail, fakeBtAPIKey) {
			t.Fatalf("SECURITY VIOLATION: secret leaked in audit log: %+v", a)
		}
	}
	for _, want := range []string{"claude_dns_record_create", "claude_dns_record_update", "claude_dns_record_delete", "bt_create_reverse_proxy_site", "bt_set_site_ssl"} {
		if !seen[want] {
			t.Fatalf("expected audit action %q to be recorded, seen=%v", want, seen)
		}
	}

	// 3. :19114 ProbeOnlyHandler MUST return 404 on ALL /api/v1/claude/permissions* routes!
	probeH := srv.ProbeOnlyHandler()
	for _, ep := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/claude/permissions"},
		{http.MethodPut, "/api/v1/claude/permissions/tools"},
		{http.MethodPost, "/api/v1/claude/permissions/tools/reset"},
		{http.MethodPost, "/api/v1/claude/permissions/rules"},
		{http.MethodPost, "/api/v1/claude/permissions/rules/test"},
	} {
		rec := doReqWithCookie(t, probeH, ep.method, ep.path, nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 on ProbeOnlyHandler for %s %s, got %d", ep.method, ep.path, rec.Code)
		}
	}
}

func TestClaudePermissions_Migration024Embedded(t *testing.T) {
	files, err := db.ListMigrations(migrations.FS)
	if err != nil {
		t.Fatalf("ListMigrations: %v", err)
	}
	found := false
	for _, f := range files {
		if f == "024_claude_permission_matrix.sql" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected 024_claude_permission_matrix.sql in migrations, got %v", files)
	}
	rawSQL, err := fs.ReadFile(migrations.FS, "024_claude_permission_matrix.sql")
	if err != nil {
		t.Fatalf("read 024 migration: %v", err)
	}
	sqlText := string(rawSQL)
	if !strings.Contains(sqlText, "CREATE TABLE IF NOT EXISTS claude_tool_policies") ||
		!strings.Contains(sqlText, "CREATE TABLE IF NOT EXISTS claude_command_rules") {
		t.Fatalf("unexpected 024 migration SQL:\n%s", sqlText)
	}

	dsn := strings.TrimSpace(os.Getenv("OHP_DATABASE_URL"))
	if dsn == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	defer pool.Close()

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SET LOCAL search_path TO pg_temp`); err != nil {
		t.Fatalf("set search_path: %v", err)
	}
	if _, err := tx.Exec(ctx, sqlText); err != nil {
		t.Fatalf("exec 024 migration: %v", err)
	}
	if _, err := tx.Exec(ctx, sqlText); err != nil {
		t.Fatalf("re-exec 024 migration (idempotency): %v", err)
	}
}

func TestClaudePermissions_CustomDenyBlocksDebugExecEvenOnFullAccess(t *testing.T) {
	tmp := t.TempDir()
	clientKey := generateTestEd25519Key(t, tmp, "ohp_ed25519")
	hostKey := generateTestEd25519Key(t, tmp, "host_ed25519")
	sshSrv := startTestInProcessSSHServerWithExec(t, clientKey.authorizedPub, hostKey.signer)

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cfg.MasterSSHKeyPath = clientKey.privateKeyPath
	cfg.MasterSSHKnownHosts = filepath.Join(tmp, "known_hosts")
	cfg.LocalHostID = "none"
	cfg.DisableLocalExec = true
	srv := NewServer(cfg, store)

	clock := time.Date(2026, 12, 6, 23, 15, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	// Register online host with full_access tier and SSH config.
	regRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID:   "host-dbg-deny",
		Name: "FullAccess Debug Deny Host",
		IP:   sshSrv.host,
	}, nil)
	var reg protocol.RegisterHostResponse
	_ = json.Unmarshal(regRec.Body.Bytes(), &reg)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID:        "host-dbg-deny",
		CredentialID:  reg.CredentialID,
		Seq:           1,
		CollectedAt:   clock,
		PayloadDigest: "sha256:dbg-deny-1",
	}, probeHeaders(reg))
	_, _ = store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID:  "host-dbg-deny",
		SSHHost: sshSrv.host,
		SSHPort: sshSrv.port,
		SSHUser: "root",
	}, clock)
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-dbg-deny/policy", protocol.UpdateClaudeHostPolicyRequest{
		PermissionTier: "full_access",
	}, nil)

	// 1. Add enabled custom_deny rule for "docker compose down".
	addRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/permissions/rules", protocol.UpsertClaudeCommandRuleRequest{
		RuleType: ClaudeRuleTypeCustomDeny,
		Pattern:  "docker compose down",
		Note:     "禁止停栈",
	}, nil)
	if addRec.Code != http.StatusOK {
		t.Fatalf("add custom_deny failed: %d %s", addRec.Code, addRec.Body.String())
	}
	var ov protocol.ClaudePermissionsOverviewDTO
	_ = json.Unmarshal(addRec.Body.Bytes(), &ov)
	if len(ov.CustomDenyRules) != 1 {
		t.Fatalf("expected 1 custom deny rule, got %d", len(ov.CustomDenyRules))
	}
	ruleID := ov.CustomDenyRules[0].ID

	// 2. Enabled custom_deny MUST block ssh_debug_exec even on a full_access host and record blocked audit!
	blocked := srv.executeClaudeTool(context.Background(), "ssh_debug_exec",
		json.RawMessage(`{"hostId":"host-dbg-deny","command":"docker compose down"}`),
		ClaudeToolExecContext{},
	)
	if blocked.Status != "blocked" || !blocked.IsError || !strings.Contains(blocked.Output, `命中自定义禁止规则 "docker compose down"，已拦截执行。`) {
		t.Fatalf("expected enabled custom_deny to block ssh_debug_exec on full_access host, got %+v", blocked)
	}
	audits, _ := store.ListAuditLogs(context.Background(), "host-dbg-deny", 20)
	var sawBlockedAudit bool
	for _, a := range audits {
		if a.Action == "claude_debug_exec" && a.Result == protocol.AuditResultBlocked && strings.Contains(a.Detail, "docker compose down") {
			sawBlockedAudit = true
			break
		}
	}
	if !sawBlockedAudit {
		t.Fatalf("expected claude_debug_exec blocked audit log, got %+v", audits)
	}

	// 3. Disable custom_deny rule -> ssh_debug_exec on full_access host executes cleanly!
	patchRec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/claude/permissions/rules/"+ruleID, protocol.PatchClaudeCommandRuleRequest{
		Enabled: boolPtrPerm(false),
	}, nil)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("disable custom_deny failed: %d %s", patchRec.Code, patchRec.Body.String())
	}
	allowed := srv.executeClaudeTool(context.Background(), "ssh_debug_exec",
		json.RawMessage(`{"hostId":"host-dbg-deny","command":"docker compose down"}`),
		ClaudeToolExecContext{},
	)
	if allowed.Status != "success" || allowed.IsError || !strings.Contains(allowed.Output, "docker compose down") {
		t.Fatalf("expected disabled custom_deny to allow ssh_debug_exec on full_access host, got %+v", allowed)
	}
}
