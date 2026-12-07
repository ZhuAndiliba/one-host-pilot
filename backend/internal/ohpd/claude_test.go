package ohpd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/protocol"
)

type claudeTestFakeExecutor struct {
	mu               sync.Mutex
	composeContent   string
	writeComposeHits int
	hostActionHits   int
}

func (f *claudeTestFakeExecutor) RunHostAction(_ context.Context, _ string, req protocol.HostActionRequest) (ActionExecResult, error) {
	f.mu.Lock()
	f.hostActionHits++
	f.mu.Unlock()
	return ActionExecResult{Output: "executed " + req.ActionCode + " on " + req.TargetObjectID}, nil
}

func (f *claudeTestFakeExecutor) ReadSystemdUnitFile(_ context.Context, hostID, unit string) (protocol.SystemdUnitFileResponse, error) {
	return protocol.SystemdUnitFileResponse{HostID: hostID, Unit: unit, Path: "/etc/systemd/system/" + unit, Content: "[Unit]\nDescription=Old\n"}, nil
}

func (f *claudeTestFakeExecutor) WriteSystemdUnitFile(_ context.Context, _, unit string, _ protocol.UpdateSystemdUnitFileRequest) (UnitFileWriteResult, error) {
	return UnitFileWriteResult{Path: "/etc/systemd/system/" + unit, BackupPath: "/var/lib/ohp/backups/" + unit + ".bak", Reloaded: true}, nil
}

func (f *claudeTestFakeExecutor) ReadDockerLogs(_ context.Context, hostID, container string, tail int) (protocol.DockerLogsResponse, error) {
	return protocol.DockerLogsResponse{
		HostID:    hostID,
		Container: container,
		Tail:      tail,
		Lines:     []string{"2026-12-03 INFO container " + container + " started", "2026-12-03 WARN high memory"},
	}, nil
}

func (f *claudeTestFakeExecutor) InspectDockerContainer(_ context.Context, hostID, container string) (protocol.DockerInspectSummary, error) {
	return protocol.DockerInspectSummary{HostID: hostID, Container: container, Image: "nginx:alpine", Status: "running"}, nil
}

func (f *claudeTestFakeExecutor) ReadComposeFile(_ context.Context, hostID, project string) (protocol.ComposeFileResponse, error) {
	f.mu.Lock()
	c := f.composeContent
	f.mu.Unlock()
	return protocol.ComposeFileResponse{HostID: hostID, Project: project, Path: "/opt/" + project + "/docker-compose.yml", Content: c}, nil
}

func (f *claudeTestFakeExecutor) WriteComposeFile(_ context.Context, _, project string, req protocol.UpdateComposeFileRequest) (ComposeFileWriteResult, error) {
	f.mu.Lock()
	f.writeComposeHits++
	f.composeContent = req.Content
	f.mu.Unlock()
	return ComposeFileWriteResult{
		Path:       "/opt/" + project + "/docker-compose.yml",
		BackupPath: "/var/lib/ohp/backups/" + project + ".yml.bak",
		Applied:    req.ApplyUp,
		Output:     "compose applied ok",
	}, nil
}

func (f *claudeTestFakeExecutor) ListHostProcesses(_ context.Context, hostID string) (protocol.HostProcessListResponse, error) {
	return protocol.HostProcessListResponse{HostID: hostID, Source: "live", TotalCount: 1, Processes: []protocol.HostProcess{{PID: 100, Name: "nginx"}}}, nil
}

func (f *claudeTestFakeExecutor) InspectHostProcess(_ context.Context, hostID string, pid int) (protocol.HostProcessDetail, error) {
	return protocol.HostProcessDetail{HostID: hostID, Process: protocol.HostProcess{PID: pid, Name: "nginx"}}, nil
}

func (f *claudeTestFakeExecutor) ListListeningPortProcesses(_ context.Context, _ string) ([]protocol.ProbeListeningPort, error) {
	return nil, nil
}

func (f *claudeTestFakeExecutor) ReadLiveNetworkState(_ context.Context, hostID string) (protocol.NetworkLiveResponse, error) {
	return protocol.NetworkLiveResponse{HostID: hostID, Source: "live", FirewallActive: true}, nil
}

func TestClaudeConfigMigrationPoliciesSessionsCleanupAndMCP(t *testing.T) {
	const (
		secretHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		legacyKey = "sk-ant-legacy-secret-998877"
		newKey    = "sk-ant-updated-secret-112233"
		adminKey  = "ohp-test-admin-key-claude"
	)

	var seenAuthHeader string
	mockAnthropic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuthHeader = r.Header.Get("Authorization")
		if seenAuthHeader == "" {
			seenAuthHeader = r.Header.Get("x-api-key")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_test","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":"OK"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":2}}`))
	}))
	defer mockAnthropic.Close()

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = secretHex
	cfg.AdminKey = adminKey
	srv := NewServer(cfg, store)

	clock := time.Date(2026, 12, 3, 6, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	authHdr := map[string]string{"X-OHP-Admin-Key": adminKey}

	// Register an online host.
	regRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID: "host-c1", Name: "Claude Node 1", IP: "10.0.0.10",
	}, authHdr)
	var reg protocol.RegisterHostResponse
	_ = json.Unmarshal(regRec.Body.Bytes(), &reg)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID: "host-c1", CredentialID: reg.CredentialID, ProbeVersion: "0.3.2",
		Seq: 1, CollectedAt: clock, PayloadDigest: "sha256:c1",
	}, probeHeaders(reg))

	// 1. Verify :19114 probe-only handler returns 404 for /api/v1/mcp and /api/v1/claude/config;
	// unauth admin requests return 401.
	for _, tc := range []struct{ m, p string }{
		{http.MethodPost, "/api/v1/mcp"},
		{http.MethodGet, "/api/v1/claude/config"},
		{http.MethodGet, "/api/v1/claude/sessions"},
	} {
		probeReq := httptest.NewRequest(tc.m, tc.p, nil)
		probeRec := httptest.NewRecorder()
		srv.ProbeOnlyHandler().ServeHTTP(probeRec, probeReq)
		if probeRec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 on ProbeOnlyHandler for %s %s, got %d", tc.m, tc.p, probeRec.Code)
		}
		unauthRec := doJSONReq(t, srv, tc.m, tc.p, nil, nil)
		if unauthRec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 unauth for %s %s, got %d", tc.m, tc.p, unauthRec.Code)
		}
	}

	// 2. Seed legacy plugin_settings('claude') and verify seamless auto-migration on GET /api/v1/claude/config!
	secKey, _ := srv.btSecretKey()
	encLegacy, _ := btpanel.EncryptAPIKey(secKey, legacyKey)
	_, _ = store.UpsertPluginSettings(context.Background(), PluginSettingsRecord{
		PluginID:   "claude",
		Config:     map[string]string{"baseUrl": mockAnthropic.URL, "model": "claude-opus-4-6"},
		SecretsEnc: map[string]string{"apiKey": encLegacy},
	}, clock)

	// Disabling legacy 'claude' plugin row MUST NOT block native Claude APIs!
	dis := false
	_ = doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/claude", protocol.PatchPluginRequest{Enabled: &dis}, authHdr)

	getCfg := doJSONReq(t, srv, http.MethodGet, "/api/v1/claude/config", nil, authHdr)
	if getCfg.Code != http.StatusOK {
		t.Fatalf("GET /claude/config failed: %d %s", getCfg.Code, getCfg.Body.String())
	}
	if strings.Contains(getCfg.Body.String(), legacyKey) {
		t.Fatalf("SECURITY VIOLATION: plaintext legacy API key leaked in GET /claude/config")
	}
	var cfgDTO protocol.ClaudeConfigDTO
	_ = json.Unmarshal(getCfg.Body.Bytes(), &cfgDTO)
	if !cfgDTO.Configured || !cfgDTO.HasAPIKey || cfgDTO.BaseURL != mockAnthropic.URL || cfgDTO.DefaultModel != "claude-opus-4-6" || cfgDTO.KernelSystemPrompt == "" {
		t.Fatalf("unexpected migrated config DTO: %+v", cfgDTO)
	}

	// 3. PUT /api/v1/claude/config updates encrypted key & bearer mode, then POST /config/test succeeds.
	bearer := "bearer"
	nk := newKey
	putCfg := doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{
		APIKey:         &nk,
		AuthHeaderMode: &bearer,
		CustomModels:   []string{"claude-sonnet-4-6", "my-relay-model"},
	}, authHdr)
	if putCfg.Code != http.StatusOK || strings.Contains(putCfg.Body.String(), newKey) {
		t.Fatalf("PUT /claude/config failed or leaked key: %d %s", putCfg.Code, putCfg.Body.String())
	}

	testRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/config/test", map[string]any{}, authHdr)
	var testResp protocol.TestClaudeConfigResponse
	_ = json.Unmarshal(testRec.Body.Bytes(), &testResp)
	if !testResp.OK || seenAuthHeader != "Bearer "+newKey {
		t.Fatalf("expected OK test with Bearer header, got resp=%+v seen=%q", testResp, seenAuthHeader)
	}

	// 4. Per-host policy & Plan 2 temporary debug shell TTL expiry.
	polPut := doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-c1/policy", protocol.UpdateClaudeHostPolicyRequest{
		PermissionTier: "confirm_write",
		HostNote:       "生产主力节点，谨慎操作",
	}, authHdr)
	if polPut.Code != http.StatusOK {
		t.Fatalf("PUT host policy failed: %d %s", polPut.Code, polPut.Body.String())
	}
	dbgOn := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/hosts/host-c1/debug-shell", protocol.ToggleClaudeDebugShellRequest{
		Enabled:    true,
		TTLMinutes: 15,
	}, authHdr)
	var dbgDTO protocol.ClaudeHostPolicyDTO
	_ = json.Unmarshal(dbgOn.Body.Bytes(), &dbgDTO)
	if !dbgDTO.DebugShellActive || dbgDTO.DebugShellRemainingSec < 890 {
		t.Fatalf("expected active 15m debug shell, got %+v", dbgDTO)
	}

	// MCP tools/list includes ssh_debug_exec while debug shell is active!
	mcpListActive := doJSONReq(t, srv, http.MethodPost, "/api/v1/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/list",
	}, authHdr)
	if mcpListActive.Code != http.StatusOK || !strings.Contains(mcpListActive.Body.String(), `"ssh_debug_exec"`) {
		t.Fatalf("expected ssh_debug_exec in MCP tools/list when active, got %d %s", mcpListActive.Code, mcpListActive.Body.String())
	}

	// Advance clock past 15m TTL -> debugShellActive becomes false & MCP tools/list omits ssh_debug_exec!
	clock = clock.Add(16 * time.Minute)
	polExpired := doJSONReq(t, srv, http.MethodGet, "/api/v1/claude/hosts/host-c1/policy", nil, authHdr)
	var expDTO protocol.ClaudeHostPolicyDTO
	_ = json.Unmarshal(polExpired.Body.Bytes(), &expDTO)
	if expDTO.DebugShellActive || expDTO.DebugShellRemainingSec != 0 {
		t.Fatalf("expected expired debug shell after 16m, got %+v", expDTO)
	}
	mcpListExp := doJSONReq(t, srv, http.MethodPost, "/api/v1/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/list",
	}, authHdr)
	if strings.Contains(mcpListExp.Body.String(), `"ssh_debug_exec"`) {
		t.Fatalf("expected ssh_debug_exec omitted after TTL expiry, got %s", mcpListExp.Body.String())
	}

	// 5. MCP initialize + tools/call (read succeeds; confirm_write returns structured approval-required notice).
	mcpInit := doJSONReq(t, srv, http.MethodPost, "/api/v1/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "initialize",
	}, authHdr)
	if mcpInit.Code != http.StatusOK || !strings.Contains(mcpInit.Body.String(), `"one-host-pilot"`) {
		t.Fatalf("MCP initialize failed: %d %s", mcpInit.Code, mcpInit.Body.String())
	}
	mcpCallRead := doJSONReq(t, srv, http.MethodPost, "/api/v1/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{"name": "list_hosts", "arguments": map[string]any{}},
	}, authHdr)
	if mcpCallRead.Code != http.StatusOK || !strings.Contains(mcpCallRead.Body.String(), "host-c1") {
		t.Fatalf("MCP list_hosts failed: %d %s", mcpCallRead.Code, mcpCallRead.Body.String())
	}
	mcpCallWrite := doJSONReq(t, srv, http.MethodPost, "/api/v1/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 5, "method": "tools/call",
		"params": map[string]any{
			"name":      "run_host_action",
			"arguments": map[string]any{"hostId": "host-c1", "actionCode": "docker_restart", "targetObjectId": "web"},
		},
	}, authHdr)
	if mcpCallWrite.Code != http.StatusOK || !strings.Contains(mcpCallWrite.Body.String(), `"isError":true`) || !strings.Contains(mcpCallWrite.Body.String(), "Diff") {
		t.Fatalf("expected stateless MCP confirm_write approval notice, got %d %s", mcpCallWrite.Code, mcpCallWrite.Body.String())
	}

	// 6. Sessions CRUD & cleanup (NEVER touches audit_logs!).
	s1Rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/sessions", protocol.CreateClaudeSessionRequest{
		Title: "Old Session", ScopeType: "host", ScopeTargetID: "host-c1", ScopeLabel: "Claude Node 1",
	}, authHdr)
	var s1 protocol.ClaudeSessionDetailDTO
	_ = json.Unmarshal(s1Rec.Body.Bytes(), &s1)

	clock = clock.Add(10 * 24 * time.Hour)
	s2Rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/sessions", protocol.CreateClaudeSessionRequest{
		Title: "Fresh Session", ScopeType: "global", ScopeLabel: "全局运维",
	}, authHdr)
	var s2 protocol.ClaudeSessionDetailDTO
	_ = json.Unmarshal(s2Rec.Body.Bytes(), &s2)

	auditsBefore, _ := store.ListAuditLogs(context.Background(), "", 200)
	unconfClean := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/sessions/cleanup", protocol.CleanupClaudeSessionsRequest{
		Mode: "all", ViaConfirmation: false,
	}, authHdr)
	if unconfClean.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed cleanup, got %d", unconfClean.Code)
	}

	cleanOld := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/sessions/cleanup", protocol.CleanupClaudeSessionsRequest{
		Mode: "older_than_days", OlderThanDays: 7, ViaConfirmation: true,
	}, authHdr)
	var cleanResp protocol.CleanupClaudeSessionsResponse
	_ = json.Unmarshal(cleanOld.Body.Bytes(), &cleanResp)
	if !cleanResp.OK || cleanResp.DeletedCount != 1 {
		t.Fatalf("expected 1 old session cleaned, got %+v", cleanResp)
	}
	auditsAfter, _ := store.ListAuditLogs(context.Background(), "", 200)
	if len(auditsAfter) < len(auditsBefore)+2 {
		t.Fatalf("cleanup MUST NEVER delete audit_logs! before=%d after=%d", len(auditsBefore), len(auditsAfter))
	}
	if s2Check := doJSONReq(t, srv, http.MethodGet, "/api/v1/claude/sessions/"+s2.ID, nil, authHdr); s2Check.Code != http.StatusOK {
		t.Fatalf("expected fresh session preserved, got %d", s2Check.Code)
	}
}

func TestClaudeSSEAgent_ApprovalCancelGuardrailsAndPlan2DebugShell(t *testing.T) {
	const (
		secretHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		apiKey    = "sk-ant-sse-agent-test-key-777"
	)

	var llmTurn atomic.Int32
	var slowMode atomic.Bool
	mockAnthropic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)

		if slowMode.Load() {
			_, _ = fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m_slow\",\"model\":\"claude-sonnet-4-6\",\"usage\":{\"input_tokens\":10}}}\n\n")
			_, _ = fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
			_, _ = fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"正在处理...\"}}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			<-r.Context().Done()
			return
		}

		turn := llmTurn.Add(1)
		if turn%2 == 1 {
			// Turn 1: thinking + text + read_docker_logs + write_compose_file!
			events := []string{
				`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"m1","model":"claude-sonnet-4-6","usage":{"input_tokens":120}}}` + "\n\n",
				`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}` + "\n\n",
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"先读取日志再更新 compose"}}` + "\n\n",
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_abc"}}` + "\n\n",
				`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":0}` + "\n\n",
				`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu_read_1","name":"read_docker_logs","input":{}}}` + "\n\n",
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"hostId\":\"host-a1\",\"container\":\"web\",\"tail\":50}"}}` + "\n\n",
				`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":1}` + "\n\n",
				`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"tu_write_1","name":"write_compose_file","input":{}}}` + "\n\n",
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"hostId\":\"host-a1\",\"project\":\"demo\",\"content\":\"services:\\n  web:\\n    image: nginx:1.27\\n\",\"applyUp\":true,\"reason\":\"upgrade\"}"}}` + "\n\n",
				`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":2}` + "\n\n",
				`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":80}}` + "\n\n",
				`event: message_stop` + "\n" + `data: {"type":"message_stop"}` + "\n\n",
			}
			for _, ev := range events {
				_, _ = io.WriteString(w, ev)
			}
		} else {
			// Turn 2: final summary text after tool results.
			events := []string{
				`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"m2","model":"claude-sonnet-4-6","usage":{"input_tokens":200}}}` + "\n\n",
				`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n",
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"已完成诊断与处理。"}}` + "\n\n",
				`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":0}` + "\n\n",
				`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":30}}` + "\n\n",
				`event: message_stop` + "\n" + `data: {"type":"message_stop"}` + "\n\n",
			}
			for _, ev := range events {
				_, _ = io.WriteString(w, ev)
			}
		}
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer mockAnthropic.Close()

	// Real in-process SSH server for Plan 2 ssh_debug_exec streaming test!
	tmp := t.TempDir()
	clientKey := generateTestEd25519Key(t, tmp, "ohp_ed25519")
	hostKey := generateTestEd25519Key(t, tmp, "host_ed25519")
	knownHostsPath := filepath.Join(tmp, "known_hosts")
	sshSrv := startTestInProcessSSHServerWithExec(t, clientKey.authorizedPub, hostKey.signer)

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = secretHex
	cfg.MasterSSHKeyPath = clientKey.privateKeyPath
	cfg.MasterSSHKnownHosts = knownHostsPath
	srv := NewServer(cfg, store)

	fakeExec := &claudeTestFakeExecutor{composeContent: "services:\n  web:\n    image: nginx:1.25\n"}
	srv.SetExecutor(fakeExec)

	now := time.Date(2026, 12, 3, 7, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	// Configure Claude API.
	bu := mockAnthropic.URL
	ak := apiKey
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{
		BaseURL: &bu, APIKey: &ak, CustomModels: []string{"claude-sonnet-4-6"},
	}, nil)

	// Register online host-a1 (confirm_write) & disconnected host-off.
	r1 := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-a1", Name: "Alpha", IP: sshSrv.host}, nil)
	var reg1 protocol.RegisterHostResponse
	_ = json.Unmarshal(r1.Body.Bytes(), &reg1)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID: "host-a1", CredentialID: reg1.CredentialID, ProbeVersion: "0.3.2", Seq: 1, CollectedAt: now, PayloadDigest: "sha256:a1",
	}, probeHeaders(reg1))
	_, _ = store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID: "host-a1", SSHHost: sshSrv.host, SSHPort: sshSrv.port, SSHUser: "root", PubkeyInstalled: true,
	}, now)
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-a1/policy", protocol.UpdateClaudeHostPolicyRequest{
		PermissionTier: "confirm_write",
	}, nil)

	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-off", Name: "Offline", IP: "10.0.0.99"}, nil)
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-off/policy", protocol.UpdateClaudeHostPolicyRequest{
		PermissionTier: "full_access",
	}, nil)

	httpSrv := httptest.NewServer(srv)
	defer httpSrv.Close()

	// Helper to run an SSE turn and optionally auto-decide approvals.
	runSSETurn := func(sessionID, prompt, decision string) (events []string, sawDiff bool, doneMsg protocol.ClaudeMessageDTO) {
		t.Helper()
		body, _ := json.Marshal(protocol.SendClaudeMessageRequest{Content: prompt})
		req, _ := http.NewRequest(http.MethodPost, httpSrv.URL+"/api/v1/claude/sessions/"+sessionID+"/messages", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("SSE request failed: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 200 SSE, got %d: %s", resp.StatusCode, string(b))
		}

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		curEvent := ""
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event: ") {
				curEvent = strings.TrimPrefix(line, "event: ")
				events = append(events, curEvent)
			} else if strings.HasPrefix(line, "data: ") {
				data := strings.TrimPrefix(line, "data: ")
				switch curEvent {
				case "approval_required":
					var payload struct {
						Approval protocol.ClaudeApprovalDTO `json:"approval"`
					}
					_ = json.Unmarshal([]byte(data), &payload)
					if strings.Contains(payload.Approval.DiffBefore, "nginx:1.25") && strings.Contains(payload.Approval.DiffAfter, "nginx:1.27") {
						sawDiff = true
					}
					if decision != "" {
						decBody, _ := json.Marshal(protocol.ClaudeApprovalDecisionRequest{Decision: decision})
						decResp, derr := http.Post(httpSrv.URL+"/api/v1/claude/approvals/"+payload.Approval.ID+"/decision", "application/json", bytes.NewReader(decBody))
						if derr != nil || decResp.StatusCode != http.StatusOK {
							t.Fatalf("approval decision failed: err=%v resp=%v", derr, decResp)
						}
						_ = decResp.Body.Close()
					}
				case "done":
					var payload struct {
						Message protocol.ClaudeMessageDTO `json:"message"`
					}
					_ = json.Unmarshal([]byte(data), &payload)
					doneMsg = payload.Message
				}
			}
		}
		return events, sawDiff, doneMsg
	}

	// 1. SSE Turn with APPROVE -> executes write_compose_file with Diff & persists thinking/toolCalls/tokens!
	sessRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/sessions", protocol.CreateClaudeSessionRequest{
		ScopeType: "host", ScopeTargetID: "host-a1", ScopeLabel: "Alpha",
	}, nil)
	var sess protocol.ClaudeSessionDetailDTO
	_ = json.Unmarshal(sessRec.Body.Bytes(), &sess)

	evs, sawDiff, doneMsg := runSSETurn(sess.ID, "请排查 web 容器并升级 nginx", "approve")
	if !sawDiff {
		t.Fatalf("expected real diffBefore (nginx:1.25) -> diffAfter (nginx:1.27) in approval_required")
	}
	if doneMsg.Status != "done" || !strings.Contains(doneMsg.ThinkingText, "先读取日志") || !strings.Contains(doneMsg.Content, "已完成诊断与处理") || len(doneMsg.ToolCalls) != 2 {
		t.Fatalf("unexpected approved doneMsg: %+v events=%v", doneMsg, evs)
	}
	if fakeExec.writeComposeHits != 1 {
		t.Fatalf("expected WriteComposeFile called once after approval, got %d", fakeExec.writeComposeHits)
	}

	// 2. SSE Turn with REJECT -> WriteComposeFile MUST NOT be executed!
	fakeExec.composeContent = "services:\n  web:\n    image: nginx:1.25\n"
	_, _, rejMsg := runSSETurn(sess.ID, "再次升级 nginx", "reject")
	if fakeExec.writeComposeHits != 1 {
		t.Fatalf("expected WriteComposeFile NOT called on reject, got %d", fakeExec.writeComposeHits)
	}
	if len(rejMsg.ToolCalls) != 2 || rejMsg.ToolCalls[1].Status != "rejected" {
		t.Fatalf("expected rejected toolCall status, got %+v", rejMsg.ToolCalls)
	}

	// 3. Cancel in-flight SSE stream via POST /api/v1/claude/sessions/{id}/cancel!
	slowMode.Store(true)
	cancelDone := make(chan protocol.ClaudeMessageDTO, 1)
	go func() {
		_, _, m := runSSETurn(sess.ID, "慢查询测试", "")
		cancelDone <- m
	}()
	time.Sleep(120 * time.Millisecond)
	cancelResp, err := http.Post(httpSrv.URL+"/api/v1/claude/sessions/"+sess.ID+"/cancel", "application/json", nil)
	if err != nil || cancelResp.StatusCode != http.StatusOK {
		t.Fatalf("POST cancel failed: err=%v resp=%v", err, cancelResp)
	}
	_ = cancelResp.Body.Close()
	select {
	case cm := <-cancelDone:
		if cm.Status != "cancelled" {
			t.Fatalf("expected cancelled message status, got %+v", cm)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for SSE cancel")
	}
	slowMode.Store(false)

	// 4. 4-Gate Guardrails + Plan 2 ssh_debug_exec streaming over real in-process SSH!
	// Legacy removed tier "auto_fix" MUST be rejected with 400 Bad Request!
	badTierRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-a1/policy", protocol.UpdateClaudeHostPolicyRequest{
		PermissionTier: "auto_fix",
	}, nil)
	if badTierRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting removed tier 'auto_fix', got %d: %s", badTierRec.Code, badTierRec.Body.String())
	}

	// Switch host-a1 to full_access to verify hard guardrails STILL block sshd, /etc/ohp/, and rm -rf /!
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-a1/policy", protocol.UpdateClaudeHostPolicyRequest{
		PermissionTier: "full_access",
	}, nil)

	// Hard guardrail: stopping sshd blocked even under full_access!
	resSSHD := srv.executeClaudeTool(context.Background(), "run_host_action", json.RawMessage(`{"hostId":"host-a1","actionCode":"systemd_stop","targetObjectId":"sshd.service"}`), ClaudeToolExecContext{})
	if resSSHD.Status != "blocked" {
		t.Fatalf("expected hard guardrail block on sshd.service, got %+v", resSSHD)
	}

	// Disconnected host blocked even under full_access!
	resOff := srv.executeClaudeTool(context.Background(), "run_host_action", json.RawMessage(`{"hostId":"host-off","actionCode":"docker_restart","targetObjectId":"web"}`), ClaudeToolExecContext{})
	if resOff.Status != "blocked" {
		t.Fatalf("expected disconnected host block, got %+v", resOff)
	}

	// Global Write Kill Switch blocks all writes!
	ks := true
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{GlobalWriteKillSwitch: &ks}, nil)
	resKS := srv.executeClaudeTool(context.Background(), "run_host_action", json.RawMessage(`{"hostId":"host-a1","actionCode":"docker_restart","targetObjectId":"web"}`), ClaudeToolExecContext{})
	if resKS.Status != "blocked" {
		t.Fatalf("expected globalWriteKillSwitch block, got %+v", resKS)
	}
	ks = false
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{GlobalWriteKillSwitch: &ks}, nil)

	// Switch back to confirm_write to verify temporary Plan 2 ssh_debug_exec TTL gating!
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-a1/policy", protocol.UpdateClaudeHostPolicyRequest{
		PermissionTier: "confirm_write",
	}, nil)

	// Plan 2 ssh_debug_exec: blocked before enabling temporary debug shell!
	resDbgOff := srv.executeClaudeTool(context.Background(), "ssh_debug_exec", json.RawMessage(`{"hostId":"host-a1","command":"uname -a"}`), ClaudeToolExecContext{})
	if resDbgOff.Status != "blocked" {
		t.Fatalf("expected ssh_debug_exec blocked when debug shell disabled, got %+v", resDbgOff)
	}

	// Enable 15m Plan 2 debug shell -> reading /etc/ohp/docker.env STILL blocked by hard guardrail,
	// while safe command `echo OHP_DEBUG_OK` streams chunks over real SSH!
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/hosts/host-a1/debug-shell", protocol.ToggleClaudeDebugShellRequest{Enabled: true, TTLMinutes: 15}, nil)
	resSecret := srv.executeClaudeTool(context.Background(), "ssh_debug_exec", json.RawMessage(`{"hostId":"host-a1","command":"cat /etc/ohp/docker.env"}`), ClaudeToolExecContext{})
	if resSecret.Status != "blocked" {
		t.Fatalf("expected hard guardrail block on /etc/ohp/docker.env, got %+v", resSecret)
	}

	var streamed strings.Builder
	resDbgOK := srv.executeClaudeTool(context.Background(), "ssh_debug_exec", json.RawMessage(`{"hostId":"host-a1","command":"echo OHP_DEBUG_OK"}`), ClaudeToolExecContext{
		Callbacks: ClaudeToolCallbacks{
			OnChunk: func(_, chunk string) { streamed.WriteString(chunk) },
		},
	})
	if resDbgOK.Status != "success" || !strings.Contains(resDbgOK.Output, "OHP_DEBUG_OK") || !strings.Contains(streamed.String(), "OHP_DEBUG_OK") {
		t.Fatalf("expected successful streaming ssh_debug_exec, got res=%+v streamed=%q", resDbgOK, streamed.String())
	}
}

func startTestInProcessSSHServerWithExec(t *testing.T, authorizedPub ssh.PublicKey, hostSigner ssh.Signer) *testInProcessSSHServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen test exec ssh server: %v", err)
	}
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)

	authKeyBytes := authorizedPub.Marshal()
	srvCfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(key.Marshal(), authKeyBytes) {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("unauthorized")
		},
	}
	srvCfg.AddHostKey(hostSigner)

	ts := &testInProcessSSHServer{host: host, port: port, hostKey: hostSigner.PublicKey(), listener: ln}
	ts.wg.Add(1)
	go func() {
		defer ts.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			ts.wg.Add(1)
			go func(c net.Conn) {
				defer ts.wg.Done()
				defer c.Close()
				sc, chans, reqs, err := ssh.NewServerConn(c, srvCfg)
				if err != nil {
					return
				}
				defer sc.Close()
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					if nc.ChannelType() != "session" {
						_ = nc.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					ch, creqs, err := nc.Accept()
					if err != nil {
						continue
					}
					go func(channel ssh.Channel, in <-chan *ssh.Request) {
						defer channel.Close()
						for req := range in {
							if req.Type == "exec" && len(req.Payload) >= 4 {
								n := int(binary.BigEndian.Uint32(req.Payload[:4]))
								cmd := ""
								if len(req.Payload) >= 4+n {
									cmd = string(req.Payload[4 : 4+n])
								}
								if req.WantReply {
									_ = req.Reply(true, nil)
								}
								_, _ = io.WriteString(channel, "EXEC_OUT:"+cmd+"\n")
								var status [4]byte
								binary.BigEndian.PutUint32(status[:], 0)
								_, _ = channel.SendRequest("exit-status", false, status[:])
								return
							}
							if req.WantReply {
								_ = req.Reply(false, nil)
							}
						}
					}(ch, creqs)
				}
			}(conn)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		ts.wg.Wait()
	})
	return ts
}

func TestBuildAnthropicHistory_ReconstructsMultiTurnToolCalls(t *testing.T) {
	longOut := strings.Repeat("日志内容A", 5000) // 25000 runes > 24000 recent cap
	past := []protocol.ClaudeMessageDTO{
		// Leading stray assistant message must be dropped so history starts with user.
		{ID: "m0", Role: "assistant", Content: "stray leading assistant"},
		{ID: "m1", Role: "user", Content: "查一下两台主机状态"},
		{
			ID:      "m2",
			Role:    "assistant",
			Content: "两台主机当前均在线。",
			ToolCalls: []protocol.ClaudeToolCallRecord{
				{
					ID:         "bad id!@#",
					ToolName:   "list_hosts",
					HostID:     "",
					ArgsJSON:   `{"bad":`, // malformed JSON -> normalized to {}
					Status:     "success",
					DurationMs: 42,
					Output:     longOut,
				},
				{
					ID:         "tu_err_2",
					ToolName:   "run_host_action",
					HostID:     "host-kra",
					ArgsJSON:   `{"hostId":"host-kra","actionCode":"docker_restart","targetObjectId":"web"}`,
					Status:     "blocked",
					DurationMs: 5,
					Output:     "只读策略拦截",
				},
			},
		},
	}

	msgs := buildAnthropicHistory(past, "再帮我打开 SSH 终端", "当前页: 主机列表")
	// Expected alternating sequence:
	// [0] user ("查一下两台主机状态")
	// [1] assistant (tool_use x2)
	// [2] user (tool_result x2)
	// [3] assistant (text: "两台主机当前均在线。")
	// [4] user ("再帮我打开 SSH 终端" with contextHint)
	if len(msgs) != 5 {
		t.Fatalf("expected 5 alternating messages, got %d: %+v", len(msgs), msgs)
	}
	wantRoles := []string{"user", "assistant", "user", "assistant", "user"}
	for i, want := range wantRoles {
		if msgs[i].Role != want {
			t.Fatalf("msg[%d] role=%q, want %q", i, msgs[i].Role, want)
		}
	}
	if len(msgs[1].Content) != 2 || msgs[1].Content[0].Type != "tool_use" || msgs[1].Content[1].Type != "tool_use" {
		t.Fatalf("expected 2 tool_use blocks in msg[1], got %+v", msgs[1].Content)
	}
	if string(msgs[1].Content[0].Input) != "{}" {
		t.Fatalf("expected malformed ArgsJSON normalized to {}, got %s", string(msgs[1].Content[0].Input))
	}
	if msgs[1].Content[0].ID != "badid" || msgs[1].Content[1].ID != "tu_err_2" {
		t.Fatalf("unexpected sanitized tool_use IDs: %q, %q", msgs[1].Content[0].ID, msgs[1].Content[1].ID)
	}
	if len(msgs[2].Content) != 2 || msgs[2].Content[0].Type != "tool_result" || msgs[2].Content[1].Type != "tool_result" {
		t.Fatalf("expected 2 tool_result blocks in msg[2], got %+v", msgs[2].Content)
	}
	if msgs[2].Content[0].ToolUseID != msgs[1].Content[0].ID || msgs[2].Content[0].IsError {
		t.Fatalf("unexpected tool_result[0]: %+v", msgs[2].Content[0])
	}
	if !strings.Contains(msgs[2].Content[0].Content, "[host=global status=success duration=42ms]") || !strings.Contains(msgs[2].Content[0].Content, "历史输出已截断") {
		t.Fatalf("expected bounded header+truncated output in tool_result[0], got %q", msgs[2].Content[0].Content)
	}
	if !msgs[2].Content[1].IsError || !strings.Contains(msgs[2].Content[1].Content, "[host=host-kra status=blocked duration=5ms]") {
		t.Fatalf("expected is_error=true blocked tool_result[1], got %+v", msgs[2].Content[1])
	}
	if msgs[3].Content[0].Text != "两台主机当前均在线。" {
		t.Fatalf("unexpected assistant final text in msg[3]: %+v", msgs[3].Content)
	}
	if !strings.Contains(msgs[4].Content[0].Text, "当前页: 主机列表") || !strings.Contains(msgs[4].Content[0].Text, "再帮我打开 SSH 终端") {
		t.Fatalf("unexpected final user prompt in msg[4]: %+v", msgs[4].Content)
	}
}

func TestOpenWebSSHToolAndTextOffsetInterleaving(t *testing.T) {
	if got := len(claudeToolCatalog(false)); got != 34 {
		t.Fatalf("expected 34 default tools, got %d", got)
	}
	if got := len(claudeToolCatalog(true)); got != 35 {
		t.Fatalf("expected 35 tools with Plan 2 debug shell, got %d", got)
	}
	// Verify UTF-16 code unit length matches JS string.length for BMP Chinese + surrogate-pair emoji!
	if got := utf16CodeUnitLen("好🚀"); got != 3 {
		t.Fatalf("expected utf16CodeUnitLen(\"好🚀\")=3, got %d", got)
	}

	const (
		secretHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		apiKey    = "sk-ant-open-web-ssh-test-key"
	)

	var turn atomic.Int32
	mockAnthropic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if turn.Add(1) == 1 {
			// Emit pre-tool text "好🚀" (3 UTF-16 units) THEN open_web_ssh tool_use!
			events := []string{
				`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"m_ssh1","model":"claude-sonnet-4-6","usage":{"input_tokens":50}}}` + "\n\n",
				`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n",
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"好🚀"}}` + "\n\n",
				`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":0}` + "\n\n",
				`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu_ssh_1","name":"open_web_ssh","input":{}}}` + "\n\n",
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"initialCommand\":\"htop\\n\"}"}}` + "\n\n",
				`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":1}` + "\n\n",
				`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":20}}` + "\n\n",
				`event: message_stop` + "\n" + `data: {"type":"message_stop"}` + "\n\n",
			}
			for _, ev := range events {
				_, _ = io.WriteString(w, ev)
			}
		} else {
			events := []string{
				`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"m_ssh2","model":"claude-sonnet-4-6","usage":{"input_tokens":70}}}` + "\n\n",
				`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n",
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"已为你准备好 SSH 入口。"}}` + "\n\n",
				`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":0}` + "\n\n",
				`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":15}}` + "\n\n",
				`event: message_stop` + "\n" + `data: {"type":"message_stop"}` + "\n\n",
			}
			for _, ev := range events {
				_, _ = io.WriteString(w, ev)
			}
		}
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer mockAnthropic.Close()

	tmp := t.TempDir()
	clientKey := generateTestEd25519Key(t, tmp, "ohp_ed25519")

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = secretHex
	cfg.MasterSSHKeyPath = clientKey.privateKeyPath
	srv := NewServer(cfg, store)

	now := time.Date(2026, 12, 3, 8, 15, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	bu := mockAnthropic.URL
	ak := apiKey
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{BaseURL: &bu, APIKey: &ak, CustomModels: []string{"claude-sonnet-4-6"}}, nil)

	// Register 3 hosts: host-ok (online + ssh), host-off (disconnected), host-dis (online + AI disabled).
	regOK := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-ok", Name: "主宿主机", IP: "10.0.0.1"}, nil)
	var cOK protocol.RegisterHostResponse
	_ = json.Unmarshal(regOK.Body.Bytes(), &cOK)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID: "host-ok", CredentialID: cOK.CredentialID, ProbeVersion: "0.3.2", Seq: 1, CollectedAt: now, PayloadDigest: "sha256:ok",
	}, probeHeaders(cOK))
	_, _ = store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID: "host-ok", SSHHost: "host.docker.internal", SSHPort: 22, SSHUser: "root", PubkeyInstalled: true,
	}, now)

	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-off", Name: "离线节点", IP: "10.0.0.2"}, nil)

	regDis := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-dis", Name: "禁用节点", IP: "10.0.0.3"}, nil)
	var cDis protocol.RegisterHostResponse
	_ = json.Unmarshal(regDis.Body.Bytes(), &cDis)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID: "host-dis", CredentialID: cDis.CredentialID, ProbeVersion: "0.3.2", Seq: 1, CollectedAt: now, PayloadDigest: "sha256:dis",
	}, probeHeaders(cDis))
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-dis/policy", protocol.UpdateClaudeHostPolicyRequest{PermissionTier: "disabled"}, nil)

	// 1. Direct open_web_ssh with explicit mixed hostIds verifies ready/host_disconnected/ai_disabled statuses.
	resMix := srv.executeClaudeTool(context.Background(), "open_web_ssh",
		json.RawMessage(`{"hostIds":["host-ok","host-off","host-dis"],"initialCommand":"htop\nrm"}`), ClaudeToolExecContext{})
	if resMix.Status != "success" {
		t.Fatalf("expected open_web_ssh success, got %+v", resMix)
	}
	var parsed struct {
		WebSSHPluginEnabled bool   `json:"webSshPluginEnabled"`
		InitialCommand      string `json:"initialCommand"`
		Targets             []struct {
			HostID    string `json:"hostId"`
			Ready     bool   `json:"ready"`
			SSHTarget string `json:"sshTarget"`
			RoutePath string `json:"routePath"`
			Reason    string `json:"reason"`
		} `json:"targets"`
	}
	if err := json.Unmarshal([]byte(resMix.Output), &parsed); err != nil {
		t.Fatalf("parse open_web_ssh output: %v (%s)", err, resMix.Output)
	}
	if !parsed.WebSSHPluginEnabled || parsed.InitialCommand != "htop rm" || len(parsed.Targets) != 3 {
		t.Fatalf("unexpected open_web_ssh payload: %+v", parsed)
	}
	if !parsed.Targets[0].Ready || parsed.Targets[0].SSHTarget != "root@host.docker.internal:22" || parsed.Targets[0].RoutePath != "/hosts/host-ok?tab=terminal" {
		t.Fatalf("expected host-ok ready, got %+v", parsed.Targets[0])
	}
	if parsed.Targets[1].Ready || parsed.Targets[1].Reason != "host_disconnected" {
		t.Fatalf("expected host-off host_disconnected, got %+v", parsed.Targets[1])
	}
	if parsed.Targets[2].Ready || parsed.Targets[2].Reason != "ai_disabled" {
		t.Fatalf("expected host-dis ai_disabled, got %+v", parsed.Targets[2])
	}

	// 2. SSE turn verifies textOffset=3 on BOTH tool_start SSE and persisted ClaudeToolCallRecord!
	httpSrv := httptest.NewServer(srv)
	defer httpSrv.Close()

	sessRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/sessions", protocol.CreateClaudeSessionRequest{
		ScopeType: "global", ScopeLabel: "全局运维",
	}, nil)
	var sess protocol.ClaudeSessionDetailDTO
	_ = json.Unmarshal(sessRec.Body.Bytes(), &sess)

	reqBody, _ := json.Marshal(protocol.SendClaudeMessageRequest{Content: "打开所有在线主机的 htop"})
	resp, err := http.Post(httpSrv.URL+"/api/v1/claude/sessions/"+sess.ID+"/messages", "application/json", bytes.NewReader(reqBody))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE open_web_ssh request failed: err=%v resp=%v", err, resp)
	}
	defer resp.Body.Close()

	var toolStartOffset int
	var toolStartExecMode string
	var doneMsg protocol.ClaudeMessageDTO
	scanner := bufio.NewScanner(resp.Body)
	curEvent := ""
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "event: ") {
			curEvent = strings.TrimPrefix(line, "event: ")
		} else if strings.HasPrefix(line, "data: ") {
			data := strings.TrimPrefix(line, "data: ")
			switch curEvent {
			case "tool_start":
				var p struct {
					TextOffset    int    `json:"textOffset"`
					ExecutionMode string `json:"executionMode"`
				}
				_ = json.Unmarshal([]byte(data), &p)
				toolStartOffset = p.TextOffset
				toolStartExecMode = p.ExecutionMode
			case "done":
				var p struct {
					Message protocol.ClaudeMessageDTO `json:"message"`
				}
				_ = json.Unmarshal([]byte(data), &p)
				doneMsg = p.Message
			}
		}
	}

	if toolStartOffset != 3 || toolStartExecMode != "api" {
		t.Fatalf("expected tool_start SSE textOffset=3 and executionMode='api', got offset=%d mode=%q", toolStartOffset, toolStartExecMode)
	}
	if len(doneMsg.ToolCalls) != 1 || doneMsg.ToolCalls[0].TextOffset != 3 || doneMsg.ToolCalls[0].ToolName != "open_web_ssh" || doneMsg.ToolCalls[0].ExecutionMode != "api" {
		t.Fatalf("expected persisted toolCall textOffset=3 and executionMode='api', got %+v", doneMsg.ToolCalls)
	}
	if !strings.Contains(doneMsg.ToolCalls[0].Output, `"host-ok"`) || strings.Contains(doneMsg.ToolCalls[0].Output, `"host-dis"`) {
		t.Fatalf("expected default open_web_ssh to include only online non-disabled host-ok, got %s", doneMsg.ToolCalls[0].Output)
	}
}

func TestValidateReadOnlyInspectCommandAndStreamingTools(t *testing.T) {
	accepted := []string{
		"df -h",
		"du -sh /var/log/* | sort -hr | head -n 20",
		"docker system df",
		"journalctl --disk-usage",
		"find /var/log -type f -size +20M",
		"top -bn1 | head -n 20",
		"systemctl status nginx",
		"curl -sI -m 5 http://127.0.0.1:80",
		"docker stats --no-stream | head -n 10",
		"awk '{print $1, $2}' /proc/loadavg",
		"top -b -n 5 -d 2 -o %CPU | awk '/^top -/{n=0} /^%Cpu/{print} /^ *PID /{n=1;next} n>0 && n<7{print;n++}'",
		"ps aux | awk '$3+0 > 5.0 || $4+0 >= 10.0 {print $1,$2,$3,$11}' | head -n 10",
		"grep -E 'error|warn' /var/log/syslog | head -n 20",
		"uptime && free -h && df -h",
		"echo '=== CPU ==='; mpstat 1 1",
		"find /var/log -type f -size +10M 2>/dev/null | head -n 10",
		"nginx -t 2>&1",
		"lsof -i :80 2>/dev/null | head -n 10",
		"sed -n '1,20p' /etc/ssh/sshd_config",
		"cat /etc/fail2ban/jail.local",
		"cat /opt/one-host-pilot/docker-compose.yml",
		"crontab -l",
		"fail2ban-client status",
		"openssl x509 -noout -dates -in /etc/nginx/cert.crt",
		"ping -c 2 127.0.0.1",
		"sysctl net.ipv4.ip_forward",
		"dpkg -l | head -n 20",
		"ufw status verbose",
		"nginx -t",
	}
	for _, cmd := range accepted {
		if reason := validateReadOnlyInspectCommand(cmd); reason != "" {
			t.Errorf("expected read-only command ACCEPTED: %q, got rejected: %s", cmd, reason)
		}
	}

	rejected := []string{
		"rm -rf /tmp/x",
		"find /tmp -delete",
		`find /tmp -exec rm {} \;`,
		"cat /etc/ohp/docker.env",
		"cat /root/.ssh/id_ed25519",
		"echo hi > /tmp/x",
		"du -sh /var; reboot",
		"du -sh /var && rm -rf /tmp/a",
		"du -sh $(whoami)",
		"docker rm foo",
		"docker stats",
		"systemctl stop sshd",
		"journalctl --vacuum-size=100M",
		"top",
		"curl -X POST http://127.0.0.1:80",
		"curl -o /tmp/evil http://127.0.0.1:80",
		"awk 'BEGIN { system(\"id\") }'",
		"awk '{print \"pwn\" > \"/tmp/evil\"}'",
		"awk 'BEGIN{f=\"/tmp/evil\"; print 1 > f}'",
		"awk '{printf \"%s\" > \"/tmp/evil\", $1}'",
		"awk '{print $1 >> \"/tmp/evil\"}'",
		"awk '{print $1 | \"sh\"}'",
		"awk -i inplace '{print}' /tmp/test",
		"awk '{print}' /etc/passwd",
		"echo \"$(id)\"",
		"echo `id`",
		"df -h > /tmp/out",
		"df -h; rm -rf /tmp/x",
		"df -h && touch /tmp/x",
		"sed -i 's/a/b/' /tmp/test",
		"crontab -r",
		"sysctl -w net.ipv4.ip_forward=1",
		"fail2ban-client set sshd banip 1.2.3.4",
		"ping 127.0.0.1",
		"cat /opt/app/.env",
		"cat /home/user/.ssh/id_rsa",
		"cat /etc/gshadow",
		"sort -o /tmp/out /var/log/syslog",
	}
	for _, cmd := range rejected {
		if reason := validateReadOnlyInspectCommand(cmd); reason == "" {
			t.Errorf("expected dangerous/write command REJECTED: %q, but it was accepted!", cmd)
		}
	}

	// End-to-end streaming test for inspect_host_disk_usage & ssh_readonly_inspect in read_only mode!
	tmp := t.TempDir()
	clientKey := generateTestEd25519Key(t, tmp, "ohp_ed25519")
	hostKey := generateTestEd25519Key(t, tmp, "host_ed25519")
	sshSrv := startTestInProcessSSHServerWithExec(t, clientKey.authorizedPub, hostKey.signer)

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.MasterSSHKeyPath = clientKey.privateKeyPath
	cfg.MasterSSHKnownHosts = filepath.Join(tmp, "known_hosts")
	srv := NewServer(cfg, store)

	now := time.Date(2026, 12, 3, 8, 40, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	rOK := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-ro-1", Name: "RO Node", IP: sshSrv.host}, nil)
	var regOK protocol.RegisterHostResponse
	_ = json.Unmarshal(rOK.Body.Bytes(), &regOK)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID: "host-ro-1", CredentialID: regOK.CredentialID, ProbeVersion: "0.3.2", Seq: 1, CollectedAt: now, PayloadDigest: "sha256:ro1",
	}, probeHeaders(regOK))
	_, _ = store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID: "host-ro-1", SSHHost: sshSrv.host, SSHPort: sshSrv.port, SSHUser: "root", PubkeyInstalled: true,
	}, now)
	// Default policy is read_only; globalWriteKillSwitch=true MUST STILL allow read-only inspect tools!
	ks := true
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{GlobalWriteKillSwitch: &ks}, nil)

	var diskChunks strings.Builder
	diskRes := srv.executeClaudeTool(context.Background(), "inspect_host_disk_usage",
		json.RawMessage(`{"hostId":"host-ro-1","paths":["/var/log"]}`), ClaudeToolExecContext{
			Callbacks: ClaudeToolCallbacks{OnChunk: func(_, c string) { diskChunks.WriteString(c) }},
		})
	if diskRes.Status != "success" || !strings.Contains(diskRes.Output, "docker system df") || !strings.Contains(diskChunks.String(), "inspect_host_disk_usage") {
		t.Fatalf("expected inspect_host_disk_usage streaming success in read_only+killSwitch mode, got res=%+v chunks=%q", diskRes, diskChunks.String())
	}

	// Sensitive path /etc/ohp blocked cleanly!
	diskBadPath := srv.executeClaudeTool(context.Background(), "inspect_host_disk_usage",
		json.RawMessage(`{"hostId":"host-ro-1","paths":["/etc/ohp"]}`), ClaudeToolExecContext{})
	if diskBadPath.Status != "blocked" {
		t.Fatalf("expected /etc/ohp blocked in inspect_host_disk_usage, got %+v", diskBadPath)
	}

	var roChunks strings.Builder
	roRes := srv.executeClaudeTool(context.Background(), "ssh_readonly_inspect",
		json.RawMessage(`{"hostId":"host-ro-1","command":"docker system df"}`), ClaudeToolExecContext{
			Callbacks: ClaudeToolCallbacks{OnChunk: func(_, c string) { roChunks.WriteString(c) }},
		})
	if roRes.Status != "success" || roRes.ExecutionMode != "ssh" || !strings.Contains(roRes.Output, "docker system df") || !strings.Contains(roChunks.String(), "$ [RO Node] docker system df") {
		t.Fatalf("expected ssh_readonly_inspect streaming success, got res=%+v chunks=%q", roRes, roChunks.String())
	}

	// Disconnected host blocked cleanly on both new read-only SSH tools!
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-ro-off", Name: "Off Node"}, nil)
	if r := srv.executeClaudeTool(context.Background(), "inspect_host_disk_usage", json.RawMessage(`{"hostId":"host-ro-off"}`), ClaudeToolExecContext{}); r.Status != "blocked" {
		t.Fatalf("expected disconnected host blocked on inspect_host_disk_usage, got %+v", r)
	}
	if r := srv.executeClaudeTool(context.Background(), "ssh_readonly_inspect", json.RawMessage(`{"hostId":"host-ro-off","command":"df -h"}`), ClaudeToolExecContext{}); r.Status != "blocked" {
		t.Fatalf("expected disconnected host blocked on ssh_readonly_inspect, got %+v", r)
	}

	// Tiered relaxation: on full_access host (when kill switch is OFF), ssh_readonly_inspect uses
	// kernel hard guardrails (allowing non-allowlisted diagnostic commands while STILL blocking secrets/destructive cmds);
	// when global kill switch is ON, even full_access falls back to strict read-only allowlist!
	ksOff := false
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{GlobalWriteKillSwitch: &ksOff}, nil)
	_, _ = store.UpsertClaudeHostPolicy(context.Background(), ClaudeHostPolicyRecord{
		HostID: "host-ro-1", PermissionTier: "full_access",
	}, now)
	if r := srv.executeClaudeTool(context.Background(), "ssh_readonly_inspect", json.RawMessage(`{"hostId":"host-ro-1","command":"python3 --version"}`), ClaudeToolExecContext{}); r.Status != "success" {
		t.Fatalf("expected full_access host to allow non-whitelist command via kernel guardrails, got %+v", r)
	}
	if r := srv.executeClaudeTool(context.Background(), "ssh_readonly_inspect", json.RawMessage(`{"hostId":"host-ro-1","command":"cat /etc/ohp/docker.env"}`), ClaudeToolExecContext{}); r.Status != "blocked" {
		t.Fatalf("full_access MUST still block secret paths, got %+v", r)
	}
	if r := srv.executeClaudeTool(context.Background(), "ssh_readonly_inspect", json.RawMessage(`{"hostId":"host-ro-1","command":"rm -rf /"}`), ClaudeToolExecContext{}); r.Status != "blocked" {
		t.Fatalf("full_access MUST still block destructive rm -rf /, got %+v", r)
	}
	// Enable global kill switch -> full_access immediately drops back to strict read-only whitelist!
	ksOn := true
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{GlobalWriteKillSwitch: &ksOn}, nil)
	if r := srv.executeClaudeTool(context.Background(), "ssh_readonly_inspect", json.RawMessage(`{"hostId":"host-ro-1","command":"python3 --version"}`), ClaudeToolExecContext{}); r.Status != "blocked" {
		t.Fatalf("when global kill switch is ON, full_access MUST fall back to strict read-only whitelist, got %+v", r)
	}
}

func TestCompactHostDetailAndServicesOutput(t *testing.T) {
	store := NewMemStore()
	srv := NewServer(DefaultConfig(), store)
	now := time.Date(2026, 12, 3, 8, 45, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	r1 := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-big", Name: "Big Node", IP: "10.0.0.88"}, nil)
	var reg protocol.RegisterHostResponse
	_ = json.Unmarshal(r1.Body.Bytes(), &reg)

	// Seed 40 containers (39 running + 1 exited) and 50 systemd units (49 active + 1 failed) with verbose logs.
	ctrs := make([]protocol.ProbeDockerContainer, 0, 40)
	for i := 0; i < 39; i++ {
		ctrs = append(ctrs, protocol.ProbeDockerContainer{
			ID: fmt.Sprintf("ctr%02d", i), Name: fmt.Sprintf("svc-%02d", i), Image: "nginx:alpine", State: "running",
			RecentLogs: []string{strings.Repeat("verbose-log-line-", 20)},
		})
	}
	ctrs = append(ctrs, protocol.ProbeDockerContainer{ID: "bad1", Name: "crashed-worker", Image: "app:v1", State: "exited", Restarts: 5})

	units := make([]protocol.ProbeSystemdUnit, 0, 50)
	for i := 0; i < 49; i++ {
		units = append(units, protocol.ProbeSystemdUnit{
			Name: fmt.Sprintf("daemon-%02d.service", i), ActiveState: "active", SubState: "running",
			RecentLogs: []string{strings.Repeat("journal-noise-", 20)},
		})
	}
	units = append(units, protocol.ProbeSystemdUnit{Name: "broken-job.service", ActiveState: "failed", SubState: "failed"})

	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID: "host-big", CredentialID: reg.CredentialID, ProbeVersion: "0.3.2", Seq: 1, CollectedAt: now, PayloadDigest: "sha256:big1",
		Inventory: &protocol.ProbeInventory{
			DockerContainers: ctrs,
			SystemdUnits:     units,
			CollectorStatuses: map[string]protocol.CollectorState{
				"docker":  {Status: protocol.CollectorStatusOK},
				"systemd": {Status: protocol.CollectorStatusOK},
			},
		},
	}, probeHeaders(reg))

	detRes := srv.executeClaudeTool(context.Background(), "get_host_detail", json.RawMessage(`{"hostId":"host-big"}`), ClaudeToolExecContext{})
	if detRes.Status != "success" || detRes.Truncated {
		t.Fatalf("expected non-truncated compact get_host_detail, got status=%s trunc=%v", detRes.Status, detRes.Truncated)
	}
	if len(detRes.Output) > 8192 {
		t.Fatalf("expected compact get_host_detail <= 8KB, got %d bytes", len(detRes.Output))
	}
	if !strings.Contains(detRes.Output, "crashed-worker") || !strings.Contains(detRes.Output, "broken-job.service") {
		t.Fatalf("compact get_host_detail MUST preserve ALL abnormal containers & failed units: %s", detRes.Output)
	}

	// Seed services across ubuntu & krA with bloated providerMeta and verify compact list_services strips providerMeta while keeping ALL instances!
	store.mu.Lock()
	store.projects["proj-u"] = protocol.Project{ID: "proj-u", Name: "Ubuntu Stack", Code: "u-stack", Environment: "prod"}
	store.projects["proj-k"] = protocol.Project{ID: "proj-k", Name: "krA Baota Stack", Code: "k-stack", Environment: "prod"}
	store.services["svc-u"] = protocol.BusinessService{ID: "svc-u", ProjectID: "proj-u", Name: "API Ubuntu", Tier: "core", RuntimeRollupStatus: "running"}
	store.services["svc-k"] = protocol.BusinessService{ID: "svc-k", ProjectID: "proj-k", Name: "Baota Node krA", Tier: "edge", RuntimeRollupStatus: "running"}
	store.instances["inst-u"] = protocol.DeploymentInstance{ID: "inst-u", ServiceID: "svc-u", HostID: "host-ubuntu-main", RuntimeType: "docker", TargetObjectID: "ohp-api", Status: "running", Port: 18090, ProviderMeta: map[string]string{"hugeBlob": strings.Repeat("X", 5000)}}
	store.instances["inst-k"] = protocol.DeploymentInstance{ID: "inst-k", ServiceID: "svc-k", HostID: "host-kra", RuntimeType: "bt-project", TargetObjectID: "p", ManagedBy: "bt-panel", Status: "running", Port: 8912, ProviderMeta: map[string]string{"hugeBlob": strings.Repeat("Y", 5000)}}
	store.mu.Unlock()

	svcRes := srv.executeClaudeTool(context.Background(), "list_services", json.RawMessage(`{}`), ClaudeToolExecContext{})
	if svcRes.Status != "success" || svcRes.Truncated {
		t.Fatalf("expected compact non-truncated list_services, got %+v", svcRes)
	}
	if !strings.Contains(svcRes.Output, "host-ubuntu-main") || !strings.Contains(svcRes.Output, "host-kra") || strings.Contains(svcRes.Output, "hugeBlob") {
		t.Fatalf("expected both ubuntu & krA services without providerMeta bloat, got %s", svcRes.Output)
	}
}

func TestClaudeModelsMaxThinkingAndFullAccessTier(t *testing.T) {
	const (
		secretHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		savedKey  = "sk-ant-saved-models-key-111"
		draftKey  = "sk-ant-draft-models-key-222"
	)

	var seenKey string
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		seenKey = r.Header.Get("x-api-key")
		if seenKey == "" {
			seenKey = r.Header.Get("Authorization")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o","owned_by":"openai"},{"id":"claude-opus-4-6","display_name":"Claude Opus 4.6"},{"id":"claude-sonnet-4-6","display_name":"Claude Sonnet 4.6"}]}`))
	}))
	defer mockAPI.Close()

	tmp := t.TempDir()
	clientKey := generateTestEd25519Key(t, tmp, "ohp_ed25519")
	hostKey := generateTestEd25519Key(t, tmp, "host_ed25519")
	sshSrv := startTestInProcessSSHServerWithExec(t, clientKey.authorizedPub, hostKey.signer)

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = secretHex
	cfg.MasterSSHKeyPath = clientKey.privateKeyPath
	cfg.MasterSSHKnownHosts = filepath.Join(tmp, "known_hosts")
	srv := NewServer(cfg, store)

	fakeExec := &claudeTestFakeExecutor{}
	srv.SetExecutor(fakeExec)

	now := time.Date(2026, 12, 3, 9, 15, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	// 1. Probe-only handler (:19114) returns 404 for POST /api/v1/claude/config/models.
	probeReq := httptest.NewRequest(http.MethodPost, "/api/v1/claude/config/models", nil)
	probeRec := httptest.NewRecorder()
	srv.ProbeOnlyHandler().ServeHTTP(probeRec, probeReq)
	if probeRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on ProbeOnlyHandler for /config/models, got %d", probeRec.Code)
	}

	// 2. Calling /config/models with no saved key and no override returns 400.
	noKeyRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/config/models", map[string]any{}, nil)
	if noKeyRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when no API key configured, got %d: %s", noKeyRec.Code, noKeyRec.Body.String())
	}

	// 3. Save config with thinkingEffort="max" & savedKey, then fetch live models using saved key AND draft override.
	bu := mockAPI.URL
	ak := savedKey
	maxEff := "max"
	putCfg := doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{
		BaseURL:        &bu,
		APIKey:         &ak,
		ThinkingEffort: &maxEff,
	}, nil)
	if putCfg.Code != http.StatusOK {
		t.Fatalf("PUT config with max effort failed: %d %s", putCfg.Code, putCfg.Body.String())
	}
	var cfgDTO protocol.ClaudeConfigDTO
	_ = json.Unmarshal(putCfg.Body.Bytes(), &cfgDTO)
	if cfgDTO.ThinkingEffort != "max" {
		t.Fatalf("expected thinkingEffort='max', got %q", cfgDTO.ThinkingEffort)
	}

	modSavedRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/config/models", map[string]any{}, nil)
	if modSavedRec.Code != http.StatusOK {
		t.Fatalf("POST /config/models (saved) failed: %d %s", modSavedRec.Code, modSavedRec.Body.String())
	}
	var modResp protocol.ClaudeListModelsResponse
	_ = json.Unmarshal(modSavedRec.Body.Bytes(), &modResp)
	if !modResp.OK || len(modResp.Models) != 3 || !strings.HasPrefix(modResp.Models[0].ID, "claude-") || seenKey != savedKey {
		t.Fatalf("unexpected saved /config/models response: resp=%+v seenKey=%q", modResp, seenKey)
	}

	modDraftRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/config/models", protocol.ClaudeListModelsRequest{
		BaseURL:        mockAPI.URL,
		APIKey:         draftKey,
		AuthHeaderMode: "bearer",
	}, nil)
	if modDraftRec.Code != http.StatusOK || seenKey != "Bearer "+draftKey {
		t.Fatalf("POST /config/models (draft bearer) failed: code=%d seenKey=%q body=%s", modDraftRec.Code, seenKey, modDraftRec.Body.String())
	}

	// 4. Register online host + disconnected host and grant full_access tier (NO /debug-shell TTL!).
	rOnline := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-fa", Name: "FullAccess Node", IP: sshSrv.host}, nil)
	var cOnline protocol.RegisterHostResponse
	_ = json.Unmarshal(rOnline.Body.Bytes(), &cOnline)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID: "host-fa", CredentialID: cOnline.CredentialID, ProbeVersion: "0.3.2", Seq: 1, CollectedAt: now, PayloadDigest: "sha256:fa1",
	}, probeHeaders(cOnline))
	_, _ = store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID: "host-fa", SSHHost: sshSrv.host, SSHPort: sshSrv.port, SSHUser: "root", PubkeyInstalled: true,
	}, now)

	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-fa-off", Name: "Offline FA", IP: "10.0.0.99"}, nil)

	faPut := doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-fa/policy", protocol.UpdateClaudeHostPolicyRequest{
		PermissionTier: "full_access",
		HostNote:       "全权托管测试节点",
	}, nil)
	if faPut.Code != http.StatusOK {
		t.Fatalf("PUT full_access policy failed: %d %s", faPut.Code, faPut.Body.String())
	}
	var faPol protocol.ClaudeHostPolicyDTO
	_ = json.Unmarshal(faPut.Body.Bytes(), &faPol)
	if faPol.PermissionTier != "full_access" || !faPol.DebugShellActive {
		t.Fatalf("expected full_access with debugShellActive=true, got %+v", faPol)
	}
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-fa-off/policy", protocol.UpdateClaudeHostPolicyRequest{
		PermissionTier: "full_access",
	}, nil)

	// MCP tools/list automatically includes ssh_debug_exec when any host has full_access!
	mcpList := doJSONReq(t, srv, http.MethodPost, "/api/v1/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, nil)
	if !strings.Contains(mcpList.Body.String(), `"ssh_debug_exec"`) {
		t.Fatalf("expected ssh_debug_exec exposed in MCP tools/list for full_access host, got %s", mcpList.Body.String())
	}

	// full_access auto-executes BOTH Plan 1 write (no Diff pause!) AND Plan 2 ssh_debug_exec (no TTL!).
	actRes := srv.executeClaudeTool(context.Background(), "run_host_action",
		json.RawMessage(`{"hostId":"host-fa","actionCode":"docker_restart","targetObjectId":"web"}`), ClaudeToolExecContext{})
	if actRes.Status != "success" || fakeExec.hostActionHits != 1 {
		t.Fatalf("expected full_access to auto-execute Plan 1 write, got res=%+v hits=%d", actRes, fakeExec.hostActionHits)
	}
	dbgRes := srv.executeClaudeTool(context.Background(), "ssh_debug_exec",
		json.RawMessage(`{"hostId":"host-fa","command":"echo FULL_ACCESS_OK"}`), ClaudeToolExecContext{})
	if dbgRes.Status != "success" || !strings.Contains(dbgRes.Output, "FULL_ACCESS_OK") {
		t.Fatalf("expected full_access to auto-allow Plan 2 ssh_debug_exec without TTL, got %+v", dbgRes)
	}

	// Hard guardrails STILL unconditionally block sshd & /etc/ohp/docker.env even under full_access!
	if r := srv.executeClaudeTool(context.Background(), "run_host_action", json.RawMessage(`{"hostId":"host-fa","actionCode":"systemd_stop","targetObjectId":"sshd.service"}`), ClaudeToolExecContext{}); r.Status != "blocked" {
		t.Fatalf("full_access MUST still block sshd.service, got %+v", r)
	}
	if r := srv.executeClaudeTool(context.Background(), "ssh_debug_exec", json.RawMessage(`{"hostId":"host-fa","command":"cat /etc/ohp/docker.env"}`), ClaudeToolExecContext{}); r.Status != "blocked" {
		t.Fatalf("full_access MUST still block /etc/ohp/docker.env, got %+v", r)
	}

	// Disconnected host STILL unconditionally blocks full_access writes & debug shell!
	if r := srv.executeClaudeTool(context.Background(), "run_host_action", json.RawMessage(`{"hostId":"host-fa-off","actionCode":"docker_restart","targetObjectId":"web"}`), ClaudeToolExecContext{}); r.Status != "blocked" {
		t.Fatalf("disconnected host MUST still block full_access write, got %+v", r)
	}
	if r := srv.executeClaudeTool(context.Background(), "ssh_debug_exec", json.RawMessage(`{"hostId":"host-fa-off","command":"uptime"}`), ClaudeToolExecContext{}); r.Status != "blocked" {
		t.Fatalf("disconnected host MUST still block full_access debug shell, got %+v", r)
	}

	// Global write kill switch STILL unconditionally blocks full_access writes & debug shell!
	ks := true
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{GlobalWriteKillSwitch: &ks}, nil)
	if r := srv.executeClaudeTool(context.Background(), "run_host_action", json.RawMessage(`{"hostId":"host-fa","actionCode":"docker_restart","targetObjectId":"web"}`), ClaudeToolExecContext{}); r.Status != "blocked" {
		t.Fatalf("globalWriteKillSwitch MUST still block full_access write, got %+v", r)
	}
	if r := srv.executeClaudeTool(context.Background(), "ssh_debug_exec", json.RawMessage(`{"hostId":"host-fa","command":"uptime"}`), ClaudeToolExecContext{}); r.Status != "blocked" {
		t.Fatalf("globalWriteKillSwitch MUST still block full_access debug shell, got %+v", r)
	}
}

func TestClaudeToolExecutionModeAndUnifiedTerminalStream(t *testing.T) {
	// 1. Catalog invariant: exactly 21 "api" tools and 14 "ssh" tools (35 total).
	specs := claudeToolCatalog(true)
	apiCount, sshCount := 0, 0
	for _, sp := range specs {
		switch sp.ExecutionMode {
		case "api":
			apiCount++
		case "ssh":
			sshCount++
		default:
			t.Fatalf("tool %q has unexpected ExecutionMode %q", sp.Name, sp.ExecutionMode)
		}
	}
	if apiCount != 21 || sshCount != 14 {
		t.Fatalf("expected 21 api + 14 ssh tools, got api=%d ssh=%d", apiCount, sshCount)
	}

	tmp := t.TempDir()
	clientKey := generateTestEd25519Key(t, tmp, "ohp_ed25519")
	hostKey := generateTestEd25519Key(t, tmp, "host_ed25519")
	sshSrv := startTestInProcessSSHServerWithExec(t, clientKey.authorizedPub, hostKey.signer)

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.MasterSSHKeyPath = clientKey.privateKeyPath
	cfg.MasterSSHKnownHosts = filepath.Join(tmp, "known_hosts")
	srv := NewServer(cfg, store)
	fakeExec := &claudeTestFakeExecutor{}
	srv.SetExecutor(fakeExec)

	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	// Register online host with SSH config + second online host WITHOUT SSH config (for error test).
	rOK := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-stream", Name: "Stream Node", IP: sshSrv.host}, nil)
	var cOK protocol.RegisterHostResponse
	_ = json.Unmarshal(rOK.Body.Bytes(), &cOK)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID: "host-stream", CredentialID: cOK.CredentialID, ProbeVersion: "0.3.2", Seq: 1, CollectedAt: now, PayloadDigest: "sha256:s1",
	}, probeHeaders(cOK))
	_, _ = store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID: "host-stream", SSHHost: sshSrv.host, SSHPort: sshSrv.port, SSHUser: "root", PubkeyInstalled: true,
	}, now)
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-stream/policy", protocol.UpdateClaudeHostPolicyRequest{
		PermissionTier: "full_access",
	}, nil)

	rNoSSH := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-nossh", Name: "NoSSH Node", IP: "10.0.0.55"}, nil)
	var cNoSSH protocol.RegisterHostResponse
	_ = json.Unmarshal(rNoSSH.Body.Bytes(), &cNoSSH)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID: "host-nossh", CredentialID: cNoSSH.CredentialID, ProbeVersion: "0.3.2", Seq: 1, CollectedAt: now, PayloadDigest: "sha256:s2",
	}, probeHeaders(cNoSSH))

	type capturedChunk struct {
		stream string
		chunk  string
	}
	capture := func() (*sync.Mutex, *[]capturedChunk, func(stream, chunk string)) {
		var mu sync.Mutex
		chunks := make([]capturedChunk, 0, 8)
		fn := func(stream, chunk string) {
			mu.Lock()
			chunks = append(chunks, capturedChunk{stream: stream, chunk: chunk})
			mu.Unlock()
		}
		return &mu, &chunks, fn
	}

	// 2. All 6 "api" tools MUST emit 0 OnChunk calls and set ExecutionMode == "api".
	apiCases := []struct {
		name string
		args string
	}{
		{"list_hosts", `{}`},
		{"get_host_detail", `{"hostId":"host-stream"}`},
		{"list_services", `{}`},
		{"list_domains", `{}`},
		{"list_certificates", `{}`},
		{"open_web_ssh", `{"hostId":"host-stream"}`},
	}
	for _, tc := range apiCases {
		_, chunks, cb := capture()
		res := srv.executeClaudeTool(context.Background(), tc.name, json.RawMessage(tc.args), ClaudeToolExecContext{
			Callbacks: ClaudeToolCallbacks{OnChunk: cb},
		})
		if res.ExecutionMode != "api" {
			t.Fatalf("api tool %s expected ExecutionMode='api', got %q", tc.name, res.ExecutionMode)
		}
		if len(*chunks) != 0 {
			t.Fatalf("api tool %s MUST emit 0 OnChunk calls, got %d: %+v", tc.name, len(*chunks), *chunks)
		}
	}

	// 3. Streaming "ssh" tool emits 1 entry banner + real stdout chunks (NO duplicate "$" banner!) + 1 duration footer.
	{
		_, chunks, cb := capture()
		res := srv.executeClaudeTool(context.Background(), "ssh_readonly_inspect",
			json.RawMessage(`{"hostId":"host-stream","command":"docker system df"}`), ClaudeToolExecContext{
				Callbacks: ClaudeToolCallbacks{OnChunk: cb},
			})
		if res.Status != "success" || res.ExecutionMode != "ssh" {
			t.Fatalf("expected streaming ssh_readonly_inspect success/ssh, got %+v", res)
		}
		list := *chunks
		if len(list) < 3 {
			t.Fatalf("expected >=3 chunks (entry banner + stdout + exit banner), got %+v", list)
		}
		if list[0].stream != "banner" || !strings.Contains(list[0].chunk, "$ [Stream Node] docker system df") {
			t.Fatalf("expected first chunk to be entry banner, got %+v", list[0])
		}
		last := list[len(list)-1]
		if last.stream != "banner" || !strings.Contains(last.chunk, "✓ 完成 (") {
			t.Fatalf("expected last chunk to be success footer banner, got %+v", last)
		}
		bannerCount := 0
		stdoutJoined := strings.Builder{}
		for _, c := range list {
			if c.stream == "banner" {
				bannerCount++
			} else if c.stream == "stdout" {
				stdoutJoined.WriteString(c.chunk)
			}
		}
		if bannerCount != 2 {
			t.Fatalf("expected exactly 2 banners (1 entry + 1 footer), got %d: %+v", bannerCount, list)
		}
		if !strings.Contains(stdoutJoined.String(), "docker system df") {
			t.Fatalf("expected real streamed stdout, got %q", stdoutJoined.String())
		}
		if strings.Contains(stdoutJoined.String(), "\x1b[1;36m$") {
			t.Fatalf("stdout MUST NOT contain duplicate cyan '$' banner: %q", stdoutJoined.String())
		}
	}

	// 4. Non-streaming "ssh" tool (read_docker_logs) emits 1 entry banner + exact stdout body + 1 footer banner.
	{
		_, chunks, cb := capture()
		res := srv.executeClaudeTool(context.Background(), "read_docker_logs",
			json.RawMessage(`{"hostId":"host-stream","container":"ohp-api","tail":50}`), ClaudeToolExecContext{
				Callbacks: ClaudeToolCallbacks{OnChunk: cb},
			})
		if res.Status != "success" || res.ExecutionMode != "ssh" {
			t.Fatalf("expected read_docker_logs success/ssh, got %+v", res)
		}
		list := *chunks
		if len(list) != 3 {
			t.Fatalf("expected exactly 3 chunks (banner + stdout + footer), got %d: %+v", len(list), list)
		}
		if list[0].stream != "banner" || !strings.Contains(list[0].chunk, "$ [Stream Node] docker logs --tail 50 ohp-api") {
			t.Fatalf("unexpected entry banner: %+v", list[0])
		}
		if list[1].stream != "stdout" || !strings.Contains(list[1].chunk, "container ohp-api started") {
			t.Fatalf("unexpected non-streaming stdout body: %+v", list[1])
		}
		if list[2].stream != "banner" || !strings.Contains(list[2].chunk, "✓ 完成 (") {
			t.Fatalf("unexpected footer banner: %+v", list[2])
		}
	}

	// 5. Blocked "ssh" tool (guardrail on sshd.service) emits 1 entry banner + stderr reason + 1 blocked footer (never empty!).
	{
		_, chunks, cb := capture()
		res := srv.executeClaudeTool(context.Background(), "run_host_action",
			json.RawMessage(`{"hostId":"host-stream","actionCode":"systemd_stop","targetObjectId":"sshd.service"}`), ClaudeToolExecContext{
				Callbacks: ClaudeToolCallbacks{OnChunk: cb},
			})
		if res.Status != "blocked" || res.ExecutionMode != "ssh" {
			t.Fatalf("expected blocked/ssh on sshd.service, got %+v", res)
		}
		list := *chunks
		if len(list) != 3 {
			t.Fatalf("expected exactly 3 chunks (banner + stderr + footer) on blocked ssh tool, got %d: %+v", len(list), list)
		}
		if list[0].stream != "banner" || !strings.Contains(list[0].chunk, "$ [Stream Node] systemd_stop sshd.service") {
			t.Fatalf("unexpected blocked entry banner: %+v", list[0])
		}
		if list[1].stream != "stderr" || !strings.Contains(list[1].chunk, "安全策略拦截") {
			t.Fatalf("expected guardrail reason in stderr chunk, got %+v", list[1])
		}
		if list[2].stream != "banner" || !strings.Contains(list[2].chunk, "✗ blocked (") {
			t.Fatalf("expected blocked footer banner, got %+v", list[2])
		}
	}

	// 6. Errored "ssh" tool (early SSH target missing) emits 1 entry banner + stderr error + 1 error footer (never empty!).
	{
		_, chunks, cb := capture()
		res := srv.executeClaudeTool(context.Background(), "ssh_readonly_inspect",
			json.RawMessage(`{"hostId":"host-nossh","command":"df -h"}`), ClaudeToolExecContext{
				Callbacks: ClaudeToolCallbacks{OnChunk: cb},
			})
		if res.Status != "error" || res.ExecutionMode != "ssh" {
			t.Fatalf("expected error/ssh on missing SSH config, got %+v", res)
		}
		list := *chunks
		if len(list) != 3 {
			t.Fatalf("expected exactly 3 chunks (banner + stderr + footer) on errored ssh tool, got %d: %+v", len(list), list)
		}
		if list[0].stream != "banner" || !strings.Contains(list[0].chunk, "$ [NoSSH Node] df -h") {
			t.Fatalf("unexpected error entry banner: %+v", list[0])
		}
		if list[1].stream != "stderr" || strings.TrimSpace(list[1].chunk) == "" {
			t.Fatalf("expected non-empty error output in stderr chunk, got %+v", list[1])
		}
		if list[2].stream != "banner" || !strings.Contains(list[2].chunk, "✗ error (") {
			t.Fatalf("expected error footer banner, got %+v", list[2])
		}
	}
}

func TestClaudeArchitecturalCleanupHardening(t *testing.T) {
	const (
		secretHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		legacyKey = "sk-ant-legacy-resurrect-test-12345"
	)

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = secretHex
	srv := NewServer(cfg, store)
	fakeExec := &claudeTestFakeExecutor{}
	srv.SetExecutor(fakeExec)

	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	// 1. P0-1: ReconcileOrphanedClaudeRuns fixes stuck streaming messages & pending approvals.
	sess, err := store.CreateClaudeSession(context.Background(), protocol.ClaudeSessionSummaryDTO{
		ID: "csess-orphan", Title: "Orphan Test", ScopeType: "global", ScopeLabel: "全局",
	}, now)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	_, _ = store.CreateClaudeMessage(context.Background(), protocol.ClaudeMessageDTO{
		ID: "cmsg-stuck", SessionID: sess.ID, Role: "assistant", Content: "partial", Status: "streaming",
	}, now)
	_, _ = store.CreateClaudeApproval(context.Background(), protocol.ClaudeApprovalDTO{
		ID: "appr-stuck", SessionID: sess.ID, MessageID: "cmsg-stuck", ToolCallID: "tc-1",
		HostID: "host-a", HostName: "Host A", ToolName: "run_host_action", Summary: "restart", Status: "pending",
	}, now)

	fixedMsgs, expiredApprs, err := store.ReconcileOrphanedClaudeRuns(context.Background(), now.Add(time.Minute))
	if err != nil || fixedMsgs != 1 || expiredApprs != 1 {
		t.Fatalf("expected ReconcileOrphanedClaudeRuns=(1,1,nil), got (%d,%d,%v)", fixedMsgs, expiredApprs, err)
	}
	det, _ := store.GetClaudeSessionDetail(context.Background(), sess.ID)
	if len(det.Messages) != 1 || det.Messages[0].Status != "error" || !strings.Contains(det.Messages[0].ErrorMessage, "控制面重启") {
		t.Fatalf("expected streaming message transitioned to error, got %+v", det.Messages)
	}
	if len(det.PendingApprovals) != 0 {
		t.Fatalf("expected 0 pending approvals after reconciliation, got %+v", det.PendingApprovals)
	}
	expAppr, _ := store.GetClaudeApproval(context.Background(), "appr-stuck")
	if expAppr.Status != "expired" || expAppr.DecidedAt == "" {
		t.Fatalf("expected approval expired with decidedAt, got %+v", expAppr)
	}

	// 2. P0-1: POST /api/v1/claude/approvals/{id}/decision returns 409 Conflict when NO live waiter exists!
	_, _ = store.CreateClaudeApproval(context.Background(), protocol.ClaudeApprovalDTO{
		ID: "appr-orphan-live", SessionID: sess.ID, MessageID: "cmsg-stuck", ToolCallID: "tc-2",
		HostID: "host-a", HostName: "Host A", ToolName: "run_host_action", Summary: "restart orphan", Status: "pending",
	}, now)
	decRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/approvals/appr-orphan-live/decision", protocol.ClaudeApprovalDecisionRequest{
		Decision: "approve",
	}, nil)
	if decRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on orphan approval without live waiter, got %d: %s", decRec.Code, decRec.Body.String())
	}
	afterOrphan, _ := store.GetClaudeApproval(context.Background(), "appr-orphan-live")
	if afterOrphan.Status != "expired" {
		t.Fatalf("expected orphan approval auto-expired in store, got %+v", afterOrphan)
	}
	audits, _ := store.ListAuditLogs(context.Background(), "", 20)
	foundBlockedAudit := false
	for _, a := range audits {
		if a.Action == "claude_approval_decision" && a.Result == protocol.AuditResultBlocked {
			foundBlockedAudit = true
			break
		}
	}
	if !foundBlockedAudit {
		t.Fatalf("expected blocked audit log entry for orphan approval decision, got %+v", audits)
	}

	// 3. P0-2: Run-ID scoped cancel map isolation + bulk cleanup cancellation.
	ctx1, cancel1 := context.WithCancel(context.Background())
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel1()
	defer cancel2()

	srv.registerClaudeSessionCancel("csess-race", "run-1", cancel1)
	srv.registerClaudeSessionCancel("csess-race", "run-2", cancel2)
	if ctx1.Err() == nil {
		t.Fatalf("expected run-2 registration to cancel run-1")
	}
	if ctx2.Err() != nil {
		t.Fatalf("run-2 should remain active")
	}
	// Stale defer from run-1 MUST NOT delete run-2's cancel handle!
	srv.unregisterClaudeSessionCancel("csess-race", "run-1")
	srv.cancelActiveClaudeSession("csess-race")
	if ctx2.Err() == nil {
		t.Fatalf("expected run-2 to be cancelled after stale run-1 unregister!")
	}

	// Bulk cleanup cancels matching active sessions.
	_, _ = store.CreateClaudeSession(context.Background(), protocol.ClaudeSessionSummaryDTO{
		ID: "csess-bulk-cancel", Title: "Bulk Cancel", ScopeType: "global", ScopeLabel: "全局",
	}, now)
	ctxBulk, cancelBulk := context.WithCancel(context.Background())
	defer cancelBulk()
	srv.registerClaudeSessionCancel("csess-bulk-cancel", "run-bulk", cancelBulk)
	cleanRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/sessions/cleanup", protocol.CleanupClaudeSessionsRequest{
		Mode:            "ids",
		SessionIDs:      []string{"csess-bulk-cancel"},
		ViaConfirmation: true,
	}, nil)
	if cleanRec.Code != http.StatusOK || ctxBulk.Err() == nil {
		t.Fatalf("expected bulk cleanup to cancel active session run, code=%d ctxErr=%v", cleanRec.Code, ctxBulk.Err())
	}

	// 4. P0-3 + P2: Legacy migration happens ONCE; clearApiKey=true NEVER resurrects old key; /test & /models both return 400 when key missing.
	keyBytes, _ := srv.btSecretKey()
	encLegacy, _ := btpanel.EncryptAPIKey(keyBytes, legacyKey)
	_, _ = store.UpsertPluginSettings(context.Background(), PluginSettingsRecord{
		PluginID:   "claude",
		Config:     map[string]string{"baseUrl": "https://legacy.example.com", "model": "claude-legacy-1"},
		SecretsEnc: map[string]string{"apiKey": encLegacy},
	}, now)

	get1 := doJSONReq(t, srv, http.MethodGet, "/api/v1/claude/config", nil, nil)
	var dto1 protocol.ClaudeConfigDTO
	_ = json.Unmarshal(get1.Body.Bytes(), &dto1)
	if !dto1.HasAPIKey || dto1.BaseURL != "https://legacy.example.com" {
		t.Fatalf("expected initial one-time legacy migration, got %+v", dto1)
	}
	clearRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{
		ClearAPIKey: true,
	}, nil)
	if clearRec.Code != http.StatusOK {
		t.Fatalf("clearApiKey PUT failed: %d %s", clearRec.Code, clearRec.Body.String())
	}
	get2 := doJSONReq(t, srv, http.MethodGet, "/api/v1/claude/config", nil, nil)
	var dto2 protocol.ClaudeConfigDTO
	_ = json.Unmarshal(get2.Body.Bytes(), &dto2)
	if dto2.HasAPIKey {
		t.Fatalf("clearApiKey=true MUST NOT resurrect legacy plugin_settings key! got %+v", dto2)
	}
	if testRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/config/test", map[string]any{}, nil); testRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on /config/test with missing API key, got %d: %s", testRec.Code, testRec.Body.String())
	}
	if modRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/config/models", map[string]any{}, nil); modRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on /config/models with missing API key, got %d: %s", modRec.Code, modRec.Body.String())
	}

	// 5. P0-4: Quoted/glob secret bypass rejection + read-only safe roots + raw docker inspect rejection.
	roRejects := []string{
		`cat /etc/o'h'p/docker.env`,
		`cat /etc/o"h"p/docker.env`,
		`cat /etc/o\hp/docker.env`,
		`cat /etc/o?p/docker.env`,
		`cat /e*c/shadow`,
		`cat /etc/passwd`,
		`head -n 5 /root/.bashrc`,
		`grep root /etc/shadow`,
		`docker inspect ohp-api`,
	}
	for _, cmd := range roRejects {
		if reason := validateReadOnlyInspectCommand(cmd); reason == "" {
			t.Errorf("validateReadOnlyInspectCommand MUST reject %q, but accepted it!", cmd)
		}
	}
	roAccepts := []string{
		`cat /var/log/syslog | tail -n 20`,
		`grep error /var/log/nginx/error.log`,
		`ps aux | grep nginx`,
		`head -n 30 /etc/nginx/nginx.conf`,
	}
	for _, cmd := range roAccepts {
		if reason := validateReadOnlyInspectCommand(cmd); reason != "" {
			t.Errorf("validateReadOnlyInspectCommand MUST accept %q, got rejected: %s", cmd, reason)
		}
	}
	dbgRejects := []string{
		`cat /etc/o'h'p/docker.env`,
		`cat /etc/o?p/docker.env`,
		`cat /etc/shadow`,
		`cat /root/.ssh/authorized_keys`,
		`cat /var/lib/ohp/*`,
	}
	for _, cmd := range dbgRejects {
		if reason := validateDebugShellCommand(cmd); reason == "" {
			t.Errorf("validateDebugShellCommand MUST reject %q, but accepted it!", cmd)
		}
	}

	// 6. P0-4: UTF-8 safe truncateHeadTail on multi-byte Chinese text.
	cnText := strings.Repeat("宿主机磁盘空间告警日志测试🚀", 200)
	for _, limit := range []int{199, 200, 201, 333, 511} {
		truncated, didTrunc := truncateHeadTail(cnText, limit)
		if !didTrunc {
			t.Fatalf("expected truncation at limit=%d", limit)
		}
		if !utf8.ValidString(truncated) {
			t.Fatalf("truncateHeadTail(limit=%d) produced invalid UTF-8 bytes!", limit)
		}
	}

	// 7. P0-4 + P1-6: Central disconnected gate blocks ALL read SSH tools while "api" tools still work,
	// AND ssh tools populate Command while open_web_ssh populates typed UIAction + localized ReasonLabel!
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-off-gate", Name: "Offline Gate"}, nil)
	rOnline := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-on-gate", Name: "Online Gate", IP: "10.0.0.10"}, nil)
	var cOnline protocol.RegisterHostResponse
	_ = json.Unmarshal(rOnline.Body.Bytes(), &cOnline)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID: "host-on-gate", CredentialID: cOnline.CredentialID, ProbeVersion: "0.3.2", Seq: 1, CollectedAt: now, PayloadDigest: "sha256:g1",
	}, probeHeaders(cOnline))

	for _, tc := range []struct {
		name string
		args string
	}{
		{"read_docker_logs", `{"hostId":"host-off-gate","container":"ohp-api"}`},
		{"inspect_docker", `{"hostId":"host-off-gate","container":"ohp-api"}`},
		{"list_host_processes", `{"hostId":"host-off-gate"}`},
		{"get_live_network", `{"hostId":"host-off-gate"}`},
		{"nginx_test", `{"hostId":"host-off-gate"}`},
		{"read_journalctl", `{"hostId":"host-off-gate","unit":"nginx.service"}`},
	} {
		r := srv.executeClaudeTool(context.Background(), tc.name, json.RawMessage(tc.args), ClaudeToolExecContext{})
		if r.Status != "blocked" || r.ExecutionMode != "ssh" || r.Command == "" {
			t.Fatalf("disconnected host MUST centrally block %s with ssh mode & command, got %+v", tc.name, r)
		}
	}
	// API tool get_host_detail still succeeds on disconnected host (shows frozen snapshot).
	if r := srv.executeClaudeTool(context.Background(), "get_host_detail", json.RawMessage(`{"hostId":"host-off-gate"}`), ClaudeToolExecContext{}); r.Status != "success" || r.ExecutionMode != "api" {
		t.Fatalf("expected get_host_detail (api) to succeed on disconnected host, got %+v", r)
	}
	// Online non-streaming ssh tool populates canonical Command even with nil OnChunk.
	if r := srv.executeClaudeTool(context.Background(), "read_docker_logs", json.RawMessage(`{"hostId":"host-on-gate","container":"ohp-api","tail":40}`), ClaudeToolExecContext{}); r.Status != "success" || r.Command != "docker logs --tail 40 ohp-api" {
		t.Fatalf("expected canonical Command on read_docker_logs, got %+v", r)
	}
	// open_web_ssh populates typed UIAction with localized ReasonLabel!
	ows := srv.executeClaudeTool(context.Background(), "open_web_ssh", json.RawMessage(`{"hostIds":["host-off-gate","host-missing"],"initialCommand":"htop"}`), ClaudeToolExecContext{})
	if ows.Status != "success" || ows.UIAction == nil || ows.UIAction.Type != "open_web_ssh" || ows.UIAction.InitialCommand != "htop" || len(ows.UIAction.Targets) != 2 {
		t.Fatalf("expected typed UIAction on open_web_ssh, got %+v", ows)
	}
	if ows.UIAction.Targets[0].Reason != "host_disconnected" || ows.UIAction.Targets[0].ReasonLabel != "主机当前断联" {
		t.Fatalf("expected localized reasonLabel for disconnected host, got %+v", ows.UIAction.Targets[0])
	}
	if ows.UIAction.Targets[1].Reason != "host_not_found" || ows.UIAction.Targets[1].ReasonLabel != "宿主机不存在" {
		t.Fatalf("expected localized reasonLabel for missing host, got %+v", ows.UIAction.Targets[1])
	}
}

func TestCompactJSONToolOutputAndLosslessRecentHistoryReplay(t *testing.T) {
	// 1. Machine-consumed JSON tool output is compact single-line JSON (no indentation bloat).
	store := NewMemStore()
	srv := NewServer(DefaultConfig(), store)
	now := time.Date(2026, 12, 3, 12, 30, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-compact", Name: "Compact Node", IP: "10.0.0.12"}, nil)
	hostsRes := srv.executeClaudeTool(context.Background(), "list_hosts", json.RawMessage(`{}`), ClaudeToolExecContext{})
	if hostsRes.Status != "success" || strings.Contains(hostsRes.Output, "\n  ") || !json.Valid([]byte(hostsRes.Output)) {
		t.Fatalf("expected compact valid JSON from list_hosts, got %q", hostsRes.Output)
	}

	// 2. buildAnthropicHistory replays a 6.5KB+ get_host_detail tool_result in a recent turn
	// (within last 8 persisted messages) 100% lossless, while an older turn (>8 messages back)
	// compacts at 4000 runes with the explicit anti-retraction note!
	olderPayload := `{"turn":"older","data":"` + strings.Repeat("O", 6800) + `","tail":"OLDER_TAIL_MARKER"}`
	recentPayload := `{"turn":"recent","data":"` + strings.Repeat("R", 6800) + `","tail":"RECENT_TAIL_MARKER"}`

	past := []protocol.ClaudeMessageDTO{
		// Turn 0 (older: 10 messages before end -> >8 messages back)
		{ID: "m0", Role: "user", Content: "check older host detail"},
		{
			ID:      "m1",
			Role:    "assistant",
			Content: "older analysis complete",
			ToolCalls: []protocol.ClaudeToolCallRecord{
				{
					ID:       "tc_older",
					ToolName: "get_host_detail",
					HostID:   "host-ubuntu-main",
					ArgsJSON: `{"hostId":"host-ubuntu-main"}`,
					Status:   "success",
					Output:   olderPayload,
				},
			},
		},
		// 4 filler turns (8 messages) to push Turn 0 strictly beyond the recent 8-message window
		{ID: "m2", Role: "user", Content: "filler 1"},
		{ID: "m3", Role: "assistant", Content: "reply 1"},
		{ID: "m4", Role: "user", Content: "filler 2"},
		{ID: "m5", Role: "assistant", Content: "reply 2"},
		{ID: "m6", Role: "user", Content: "filler 3"},
		{ID: "m7", Role: "assistant", Content: "reply 3"},
		// Recent turn (within last 8 messages)
		{ID: "m8", Role: "user", Content: "check recent host detail"},
		{
			ID:      "m9",
			Role:    "assistant",
			Content: "recent analysis complete",
			ToolCalls: []protocol.ClaudeToolCallRecord{
				{
					ID:       "tc_recent",
					ToolName: "get_host_detail",
					HostID:   "host-kra",
					ArgsJSON: `{"hostId":"host-kra"}`,
					Status:   "success",
					Output:   recentPayload,
				},
			},
		},
	}

	msgs := buildAnthropicHistory(past, "follow-up question", "")
	var olderResult, recentResult string
	for _, msg := range msgs {
		for _, blk := range msg.Content {
			if blk.Type == "tool_result" {
				switch blk.ToolUseID {
				case "tc_older":
					olderResult = blk.Content
				case "tc_recent":
					recentResult = blk.Content
				}
			}
		}
	}

	if !strings.Contains(recentResult, "RECENT_TAIL_MARKER") || !strings.Contains(recentResult, recentPayload) {
		t.Fatalf("expected 6.8KB recent get_host_detail tool_result to replay 100%% lossless, got len=%d", len(recentResult))
	}
	if strings.Contains(recentResult, "已压缩") || strings.Contains(recentResult, "已截断") {
		t.Fatalf("recent 6.8KB tool_result MUST NOT be truncated: %s", recentResult[len(recentResult)-120:])
	}

	if strings.Contains(olderResult, "OLDER_TAIL_MARKER") {
		t.Fatalf("expected older (>8 messages back) 6.8KB tool_result to be compacted at 4000 runes")
	}
	expectedNote := fmt.Sprintf("更早轮次输出已压缩以节省上下文，原长 %d 字符；该轮助手回复已基于完整输出生成，请勿仅因压缩而否定该轮结论", len([]rune(olderPayload)))
	if !strings.Contains(olderResult, expectedNote) {
		t.Fatalf("expected older compacted tool_result to contain anti-retraction note %q, got tail=%q", expectedNote, olderResult[len(olderResult)-200:])
	}
}

func TestClaudeCodeRunnerBridge_LiveMCPToolAndApprovalAndCompact(t *testing.T) {
	const (
		secretHex    = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		adminKey     = "ohp-admin-key-runner-bridge-test"
		runnerSecret = "ohp-runner-secret-test-998877"
		apiKey       = "sk-ant-runner-bridge-key-001"
	)

	var (
		mu                   sync.Mutex
		capturedRunToken     string
		nonMCPRouteStatus    int
		turn2SeenCLISessID   string
		compactSeenCLISessID string
		deletedCLISessCh     = make(chan string, 2)
		runCount             int
	)

	mockRunner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"cliVersion":"2.1.335 (Claude Code)"}`))
			return
		}
		if r.Header.Get(HeaderClaudeRunnerSecret) != runnerSecret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/sessions/") {
			sid := strings.TrimPrefix(r.URL.Path, "/v1/sessions/")
			deletedCLISessCh <- sid
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"removed":1}`))
			return
		}
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/runs/") && strings.HasSuffix(r.URL.Path, "/cancel") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/runs" {
			w.WriteHeader(http.StatusNotFound)
			return
		}

		var req claudeRunnerRunRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/x-ndjson")
		flusher, _ := w.(http.Flusher)
		writeLine := func(line string) {
			_, _ = io.WriteString(w, line+"\n")
			if flusher != nil {
				flusher.Flush()
			}
		}

		// Handle manual /compact request.
		if strings.TrimSpace(req.Prompt) == "/compact" {
			mu.Lock()
			compactSeenCLISessID = req.CLISessionID
			mu.Unlock()
			writeLine(`{"type":"system","subtype":"init","session_id":"cli-sess-uuid-001"}`)
			writeLine(`{"type":"system","subtype":"compact_boundary","session_id":"cli-sess-uuid-001","compact_metadata":{"trigger":"manual","pre_tokens":12760,"post_tokens":2926,"cumulative_dropped_tokens":9834,"duration_ms":8270}}`)
			writeLine(`{"type":"result","subtype":"success","is_error":false,"session_id":"cli-sess-uuid-001","result":"Compacted","usage":{"input_tokens":100,"cache_read_input_tokens":2826,"output_tokens":120}}`)
			return
		}

		mu.Lock()
		runCount++
		curRun := runCount
		mu.Unlock()

		if curRun == 1 {
			mu.Lock()
			capturedRunToken = req.MCPRunToken
			mu.Unlock()

			// Emit init + thinking + initial text before calling MCP tools.
			writeLine(`{"type":"system","subtype":"init","session_id":"cli-sess-uuid-001"}`)
			writeLine(`{"type":"stream_event","session_id":"cli-sess-uuid-001","event":{"type":"message_start","message":{"usage":{"input_tokens":500,"cache_creation_input_tokens":2000,"cache_read_input_tokens":10260}}}}`)
			writeLine(`{"type":"stream_event","session_id":"cli-sess-uuid-001","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"分析容器状态"}}}`)
			writeLine(`{"type":"stream_event","session_id":"cli-sess-uuid-001","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"开始执行修复"}}}`)

			// 1. Verify X-OHP-Run-Token is REJECTED on non-MCP admin routes (/api/v1/hosts -> 401)!
			hostsURL := strings.TrimSuffix(req.MCPURL, "/mcp") + "/hosts"
			nonMCPReq, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, hostsURL, nil)
			nonMCPReq.Header.Set(HeaderClaudeRunToken, req.MCPRunToken)
			if nonMCPResp, err := http.DefaultClient.Do(nonMCPReq); err == nil {
				mu.Lock()
				nonMCPRouteStatus = nonMCPResp.StatusCode
				mu.Unlock()
				_ = nonMCPResp.Body.Close()
			}

			// 2. Call back into ohp-api POST /api/v1/mcp using X-OHP-Run-Token for confirm_write action!
			callMCP := func(name string, args map[string]any) {
				payload, _ := json.Marshal(map[string]any{
					"jsonrpc": "2.0",
					"id":      1,
					"method":  "tools/call",
					"params": map[string]any{
						"name":      name,
						"arguments": args,
					},
				})
				mreq, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, req.MCPURL, bytes.NewReader(payload))
				mreq.Header.Set("Content-Type", "application/json")
				mreq.Header.Set(HeaderClaudeRunToken, req.MCPRunToken)
				mresp, err := http.DefaultClient.Do(mreq)
				if err != nil {
					t.Errorf("mock runner MCP call %s failed: %v", name, err)
					return
				}
				defer mresp.Body.Close()
				if mresp.StatusCode != http.StatusOK {
					raw, _ := io.ReadAll(mresp.Body)
					t.Errorf("mock runner MCP call %s returned %d: %s", name, mresp.StatusCode, string(raw))
				}
			}

			callMCP("run_host_action", map[string]any{
				"hostId":         "host-runner-1",
				"actionCode":     "docker_restart",
				"targetObjectId": "web",
			})
			callMCP("open_web_ssh", map[string]any{
				"hostId":         "host-runner-1",
				"initialCommand": "htop",
			})

			writeLine(`{"type":"stream_event","session_id":"cli-sess-uuid-001","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"容器已重启完成。"}}}`)
			writeLine(`{"type":"result","subtype":"success","is_error":false,"session_id":"cli-sess-uuid-001","result":"完成","usage":{"input_tokens":500,"cache_creation_input_tokens":2000,"cache_read_input_tokens":10260,"output_tokens":340}}`)
			return
		}

		// Turn 2: verify --resume received cli-sess-uuid-001!
		mu.Lock()
		turn2SeenCLISessID = req.CLISessionID
		mu.Unlock()
		writeLine(`{"type":"system","subtype":"init","session_id":"cli-sess-uuid-001"}`)
		writeLine(`{"type":"stream_event","session_id":"cli-sess-uuid-001","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"续聊成功！"}}}`)
		writeLine(`{"type":"result","subtype":"success","is_error":false,"session_id":"cli-sess-uuid-001","result":"续聊成功！","usage":{"input_tokens":200,"cache_read_input_tokens":13000,"output_tokens":80}}`)
	}))
	defer mockRunner.Close()

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = secretHex
	cfg.AdminKey = adminKey
	cfg.ClaudeRunnerURL = mockRunner.URL
	cfg.ClaudeRunnerSecret = runnerSecret
	srv := NewServer(cfg, store)
	fakeExec := &claudeTestFakeExecutor{}
	srv.SetExecutor(fakeExec)

	now := time.Date(2026, 12, 3, 14, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	httpSrv := httptest.NewServer(srv)
	defer httpSrv.Close()
	srv.cfg.InternalMCPURL = httpSrv.URL + "/api/v1/mcp"

	authHdr := map[string]string{HeaderAdminKey: adminKey}

	// Register online host with confirm_write policy.
	rReg := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-runner-1", Name: "Runner Node", IP: "10.0.0.21"}, authHdr)
	var reg protocol.RegisterHostResponse
	_ = json.Unmarshal(rReg.Body.Bytes(), &reg)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID: "host-runner-1", CredentialID: reg.CredentialID, ProbeVersion: "0.3.2", Seq: 1, CollectedAt: now, PayloadDigest: "sha256:run1",
	}, probeHeaders(reg))
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/hosts/host-runner-1/policy", protocol.UpdateClaudeHostPolicyRequest{
		PermissionTier: "confirm_write",
	}, authHdr)

	// Save config (runtimeMode defaults to "claude-code") and verify GET /config returns live runner health!
	ak := apiKey
	bu := "https://relay.example.com"
	putCfg := doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{
		BaseURL:      &bu,
		APIKey:       &ak,
		CustomModels: []string{"claude-sonnet-4-6"},
	}, authHdr)
	if putCfg.Code != http.StatusOK {
		t.Fatalf("PUT claude config failed: %d %s", putCfg.Code, putCfg.Body.String())
	}
	getCfg := doJSONReq(t, srv, http.MethodGet, "/api/v1/claude/config", nil, authHdr)
	var cfgDTO protocol.ClaudeConfigDTO
	_ = json.Unmarshal(getCfg.Body.Bytes(), &cfgDTO)
	if cfgDTO.RuntimeMode != "claude-code" || !cfgDTO.RunnerOnline || cfgDTO.RunnerCLIVersion != "2.1.335 (Claude Code)" {
		t.Fatalf("expected claude-code runner online with CLI version, got %+v", cfgDTO)
	}

	// Create session.
	sessRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/sessions", protocol.CreateClaudeSessionRequest{
		ScopeType: "host", ScopeTargetID: "host-runner-1", ScopeLabel: "Runner Node",
	}, authHdr)
	var sess protocol.ClaudeSessionDetailDTO
	_ = json.Unmarshal(sessRec.Body.Bytes(), &sess)

	// Helper to run an SSE turn against httpSrv with admin auth and auto-approve pending Diff card.
	runTurn := func(prompt string) (events []string, sawChunk bool, doneMsg protocol.ClaudeMessageDTO, doneSess protocol.ClaudeSessionSummaryDTO) {
		t.Helper()
		reqBody, _ := json.Marshal(protocol.SendClaudeMessageRequest{Content: prompt})
		req, _ := http.NewRequest(http.MethodPost, httpSrv.URL+"/api/v1/claude/sessions/"+sess.ID+"/messages", bytes.NewReader(reqBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(HeaderAdminKey, adminKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("SSE turn failed: err=%v resp=%v", err, resp)
		}
		defer resp.Body.Close()

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		curEvent := ""
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event: ") {
				curEvent = strings.TrimPrefix(line, "event: ")
			} else if strings.HasPrefix(line, "data: ") {
				data := strings.TrimPrefix(line, "data: ")
				events = append(events, curEvent)
				switch curEvent {
				case "tool_chunk":
					sawChunk = true
				case "approval_required":
					var p struct {
						Approval protocol.ClaudeApprovalDTO `json:"approval"`
					}
					if json.Unmarshal([]byte(data), &p) == nil && p.Approval.ID != "" {
						go func(aid string) {
							decBody, _ := json.Marshal(protocol.ClaudeApprovalDecisionRequest{Decision: "approve"})
							dreq, _ := http.NewRequest(http.MethodPost, httpSrv.URL+"/api/v1/claude/approvals/"+aid+"/decision", bytes.NewReader(decBody))
							dreq.Header.Set("Content-Type", "application/json")
							dreq.Header.Set(HeaderAdminKey, adminKey)
							if dresp, derr := http.DefaultClient.Do(dreq); derr == nil {
								_ = dresp.Body.Close()
							}
						}(p.Approval.ID)
					}
				case "done":
					var p struct {
						Message protocol.ClaudeMessageDTO        `json:"message"`
						Session protocol.ClaudeSessionSummaryDTO `json:"session"`
					}
					_ = json.Unmarshal([]byte(data), &p)
					doneMsg = p.Message
					doneSess = p.Session
				}
			}
		}
		return events, sawChunk, doneMsg, doneSess
	}

	// Turn 1: Live MCP tool_start + tool_chunk + approval_required/approve + tool_done + uiAction!
	events1, sawChunk1, msg1, sess1 := runTurn("重启 web 并打开 htop")
	if !sawChunk1 || msg1.Status != "done" || len(msg1.ToolCalls) != 2 {
		t.Fatalf("expected live chunks & 2 completed tool calls on Turn 1, sawChunk=%v msg=%+v events=%v", sawChunk1, msg1, events1)
	}
	if fakeExec.hostActionHits != 1 {
		t.Fatalf("expected approved run_host_action to execute once, got hits=%d", fakeExec.hostActionHits)
	}
	if msg1.ToolCalls[0].ExecutionMode != "ssh" || msg1.ToolCalls[0].Command != "docker_restart web" {
		t.Fatalf("expected ssh toolCall[0] with canonical command, got %+v", msg1.ToolCalls[0])
	}
	if msg1.ToolCalls[1].UIAction == nil || msg1.ToolCalls[1].UIAction.Type != "open_web_ssh" {
		t.Fatalf("expected typed open_web_ssh uiAction on toolCall[1], got %+v", msg1.ToolCalls[1])
	}
	if sess1.CLISessionID != "cli-sess-uuid-001" || sess1.LastContextTokens != 12760 {
		t.Fatalf("expected persisted cliSessionId & lastContextTokens=12760, got %+v", sess1)
	}

	mu.Lock()
	gotNonMCPStatus := nonMCPRouteStatus
	revokedToken := capturedRunToken
	mu.Unlock()
	if gotNonMCPStatus != http.StatusUnauthorized {
		t.Fatalf("expected X-OHP-Run-Token rejected with 401 on /api/v1/hosts, got %d", gotNonMCPStatus)
	}

	// Revoked X-OHP-Run-Token MUST return 401 on POST /api/v1/mcp immediately after Turn 1 finishes!
	revokedReq := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	revokedReq.Header.Set("Content-Type", "application/json")
	revokedReq.Header.Set(HeaderClaudeRunToken, revokedToken)
	revokedRec := httptest.NewRecorder()
	srv.ServeHTTP(revokedRec, revokedReq)
	if revokedRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected revoked X-OHP-Run-Token to return 401 on /api/v1/mcp, got %d: %s", revokedRec.Code, revokedRec.Body.String())
	}

	// Turn 2: verifies persisted cliSessionId is forwarded for --resume!
	_, _, msg2, _ := runTurn("刚才执行了什么？")
	if msg2.Status != "done" || !strings.Contains(msg2.Content, "续聊成功") {
		t.Fatalf("expected Turn 2 resume success, got %+v", msg2)
	}
	mu.Lock()
	gotTurn2CLI := turn2SeenCLISessID
	mu.Unlock()
	if gotTurn2CLI != "cli-sess-uuid-001" {
		t.Fatalf("expected Turn 2 to pass cliSessionId='cli-sess-uuid-001' for --resume, got %q", gotTurn2CLI)
	}

	// ProbeOnlyHandler (:19114) MUST return 404 for /compact!
	probeCompactReq := httptest.NewRequest(http.MethodPost, "/api/v1/claude/sessions/"+sess.ID+"/compact", nil)
	probeCompactRec := httptest.NewRecorder()
	srv.ProbeOnlyHandler().ServeHTTP(probeCompactRec, probeCompactReq)
	if probeCompactRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on ProbeOnlyHandler for /compact, got %d", probeCompactRec.Code)
	}

	// POST /api/v1/claude/sessions/{id}/compact returns preTokens/postTokens & updates session!
	compRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/sessions/"+sess.ID+"/compact", nil, authHdr)
	if compRec.Code != http.StatusOK {
		t.Fatalf("POST /compact failed: %d %s", compRec.Code, compRec.Body.String())
	}
	var compResp protocol.CompactClaudeSessionResponse
	_ = json.Unmarshal(compRec.Body.Bytes(), &compResp)
	if !compResp.OK || compResp.PreTokens != 12760 || compResp.PostTokens != 2926 || compResp.DroppedTokens != 9834 || compResp.DurationMs != 8270 {
		t.Fatalf("unexpected /compact response: %+v", compResp)
	}
	mu.Lock()
	gotCompactCLI := compactSeenCLISessID
	mu.Unlock()
	if gotCompactCLI != "cli-sess-uuid-001" {
		t.Fatalf("expected /compact to resume cliSessionId='cli-sess-uuid-001', got %q", gotCompactCLI)
	}
	afterComp, _ := store.GetClaudeSessionDetail(context.Background(), sess.ID)
	if afterComp.LastContextTokens != 2926 {
		t.Fatalf("expected session lastContextTokens updated to 2926 after /compact, got %d", afterComp.LastContextTokens)
	}

	// DELETE /api/v1/claude/sessions/{id} fires DELETE /v1/sessions/cli-sess-uuid-001 on ohp-claude!
	delRec := doJSONReq(t, srv, http.MethodDelete, "/api/v1/claude/sessions/"+sess.ID, nil, authHdr)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE session failed: %d %s", delRec.Code, delRec.Body.String())
	}
	select {
	case deletedCLI := <-deletedCLISessCh:
		if deletedCLI != "cli-sess-uuid-001" {
			t.Fatalf("expected DELETE /v1/sessions/cli-sess-uuid-001, got %q", deletedCLI)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for DELETE /v1/sessions/cli-sess-uuid-001 callback on ohp-claude")
	}
}

func TestClaudeNoHardcodedDefaultModel(t *testing.T) {
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	srv := NewServer(cfg, store)

	// Fresh config has no hardcoded defaultModel.
	getRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/claude/config", nil, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET config failed: %d %s", getRec.Code, getRec.Body.String())
	}
	var initDTO protocol.ClaudeConfigDTO
	_ = json.Unmarshal(getRec.Body.Bytes(), &initDTO)
	if initDTO.DefaultModel != "" {
		t.Fatalf("expected empty defaultModel on fresh config, got %q", initDTO.DefaultModel)
	}

	// Save API key without any model -> sending a message returns 400 (no hardcoded fallback).
	ak := "sk-ant-no-default-model-test-12345"
	bu := "https://api.example.com"
	putRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{
		BaseURL: &bu,
		APIKey:  &ak,
	}, nil)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT config failed: %d %s", putRec.Code, putRec.Body.String())
	}

	sessRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/sessions", protocol.CreateClaudeSessionRequest{
		ScopeType: "global", ScopeLabel: "全局运维",
	}, nil)
	var sess protocol.ClaudeSessionDetailDTO
	_ = json.Unmarshal(sessRec.Body.Bytes(), &sess)
	if sess.Model != "" {
		t.Fatalf("expected empty session model when none configured, got %q", sess.Model)
	}

	msgRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/sessions/"+sess.ID+"/messages", protocol.SendClaudeMessageRequest{
		Content: "hello",
	}, nil)
	if msgRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when no model fetched/configured, got %d %s", msgRec.Code, msgRec.Body.String())
	}

	// Explicit defaultModel="" clears a previously saved defaultModel while preserving customModels.
	oldDefault := "legacy-model-1"
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{
		DefaultModel: &oldDefault,
		CustomModels: []string{"my-custom-model"},
	}, nil)
	emptyDefault := ""
	clearRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{
		DefaultModel: &emptyDefault,
		CustomModels: []string{"my-custom-model"},
	}, nil)
	var clearedDTO protocol.ClaudeConfigDTO
	_ = json.Unmarshal(clearRec.Body.Bytes(), &clearedDTO)
	if clearedDTO.DefaultModel != "" || len(clearedDTO.CustomModels) != 1 || clearedDTO.CustomModels[0] != "my-custom-model" {
		t.Fatalf("expected defaultModel cleared and customModels preserved, got %+v", clearedDTO)
	}
}

func TestClaudeAPIFormat_OpenAIPersistenceValidationTestAndRunnerForwarding(t *testing.T) {
	const (
		secretHex    = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		runnerSecret = "ohp-runner-secret-openai-test"
		apiKey       = "sk-openai-test-key-778899"
	)

	var (
		mu                  sync.Mutex
		sawOpenAIChatPath   bool
		sawOpenAIModelsPath bool
		modelsHadAnthHeader bool
		runSeenAPIFormat    string
		compactSeenAPIFormat string
	)

	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			mu.Lock()
			sawOpenAIModelsPath = true
			modelsHadAnthHeader = r.Header.Get("anthropic-version") != ""
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4.1-mini","owned_by":"openai"}]}`))
		case "/v1/chat/completions":
			mu.Lock()
			sawOpenAIChatPath = true
			mu.Unlock()
			var body struct {
				Model  string `json:"model"`
				Stream bool   `json:"stream"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Stream {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"id\":\"chatcmpl-1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"OpenAI 直连正常\"},\"finish_reason\":null}]}\n\n")
				_, _ = io.WriteString(w, "data: {\"id\":\"chatcmpl-1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":6}}\n\n")
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"chatcmpl-test","model":"gpt-4.1-mini","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":8,"completion_tokens":2}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockOpenAI.Close()

	mockRunner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"cliVersion":"2.1.335 (Claude Code)"}`))
			return
		}
		if r.Header.Get(HeaderClaudeRunnerSecret) != runnerSecret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req claudeRunnerRunRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		if strings.TrimSpace(req.Prompt) == "/compact" {
			mu.Lock()
			compactSeenAPIFormat = req.APIFormat
			mu.Unlock()
			_, _ = io.WriteString(w, `{"type":"system","subtype":"compact_boundary","session_id":"cli-openai-1","compact_metadata":{"trigger":"manual","pre_tokens":4000,"post_tokens":900,"cumulative_dropped_tokens":3100,"duration_ms":500}}`+"\n")
			_, _ = io.WriteString(w, `{"type":"result","subtype":"success","is_error":false,"session_id":"cli-openai-1","result":"Compacted","usage":{"input_tokens":900,"output_tokens":50}}`+"\n")
			return
		}
		mu.Lock()
		runSeenAPIFormat = req.APIFormat
		mu.Unlock()
		_, _ = io.WriteString(w, `{"type":"system","subtype":"init","session_id":"cli-openai-1"}`+"\n")
		_, _ = io.WriteString(w, `{"type":"stream_event","session_id":"cli-openai-1","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"容器桥接正常"}}}`+"\n")
		_, _ = io.WriteString(w, `{"type":"result","subtype":"success","is_error":false,"session_id":"cli-openai-1","result":"容器桥接正常","usage":{"input_tokens":100,"output_tokens":20}}`+"\n")
	}))
	defer mockRunner.Close()

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = secretHex
	cfg.ClaudeRunnerURL = mockRunner.URL
	cfg.ClaudeRunnerSecret = runnerSecret
	srv := NewServer(cfg, store)

	// 1. Default apiFormat is "anthropic"; bogus apiFormat returns 400.
	getInit := doJSONReq(t, srv, http.MethodGet, "/api/v1/claude/config", nil, nil)
	var initDTO protocol.ClaudeConfigDTO
	_ = json.Unmarshal(getInit.Body.Bytes(), &initDTO)
	if initDTO.APIFormat != "anthropic" {
		t.Fatalf("expected default apiFormat='anthropic', got %q", initDTO.APIFormat)
	}
	bogus := "gemini"
	badPut := doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{APIFormat: &bogus}, nil)
	if badPut.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bogus apiFormat, got %d: %s", badPut.Code, badPut.Body.String())
	}

	// 2. Save apiFormat="openai" and verify persistence + TestConnection + ListModels!
	oa := "openai"
	bu := mockOpenAI.URL
	ak := apiKey
	bearer := "bearer"
	model := "gpt-4.1-mini"
	putOK := doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{
		APIFormat:      &oa,
		BaseURL:        &bu,
		APIKey:         &ak,
		AuthHeaderMode: &bearer,
		DefaultModel:   &model,
	}, nil)
	if putOK.Code != http.StatusOK {
		t.Fatalf("PUT openai config failed: %d %s", putOK.Code, putOK.Body.String())
	}
	var savedDTO protocol.ClaudeConfigDTO
	_ = json.Unmarshal(putOK.Body.Bytes(), &savedDTO)
	if savedDTO.APIFormat != "openai" {
		t.Fatalf("expected persisted apiFormat='openai', got %+v", savedDTO)
	}

	testRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/config/test", map[string]any{}, nil)
	var testResp protocol.TestClaudeConfigResponse
	_ = json.Unmarshal(testRec.Body.Bytes(), &testResp)
	if testRec.Code != http.StatusOK || !testResp.OK || testResp.Model != "gpt-4.1-mini" {
		t.Fatalf("expected openai TestConnection OK, got code=%d resp=%+v", testRec.Code, testResp)
	}
	modelsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/config/models", map[string]any{}, nil)
	var modelsResp protocol.ClaudeListModelsResponse
	_ = json.Unmarshal(modelsRec.Body.Bytes(), &modelsResp)
	if modelsRec.Code != http.StatusOK || !modelsResp.OK || len(modelsResp.Models) != 1 {
		t.Fatalf("expected openai ListModels OK, got code=%d resp=%+v", modelsRec.Code, modelsResp)
	}

	mu.Lock()
	gotChat, gotModels, hadAnth := sawOpenAIChatPath, sawOpenAIModelsPath, modelsHadAnthHeader
	mu.Unlock()
	if !gotChat || !gotModels || hadAnth {
		t.Fatalf("expected OpenAI paths without anthropic-version header, got chat=%v models=%v hadAnth=%v", gotChat, gotModels, hadAnth)
	}

	// 3. Runner mode forwards apiFormat="openai" on BOTH /v1/runs AND /compact!
	httpSrv := httptest.NewServer(srv)
	defer httpSrv.Close()
	srv.cfg.InternalMCPURL = httpSrv.URL + "/api/v1/mcp"

	sessRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/sessions", protocol.CreateClaudeSessionRequest{
		ScopeType: "global", ScopeLabel: "OpenAI Test",
	}, nil)
	var sess protocol.ClaudeSessionDetailDTO
	_ = json.Unmarshal(sessRec.Body.Bytes(), &sess)

	msgBody, _ := json.Marshal(protocol.SendClaudeMessageRequest{Content: "你好"})
	resp, err := http.Post(httpSrv.URL+"/api/v1/claude/sessions/"+sess.ID+"/messages", "application/json", bytes.NewReader(msgBody))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("runner openai SSE failed: err=%v resp=%v", err, resp)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	compRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/claude/sessions/"+sess.ID+"/compact", nil, nil)
	if compRec.Code != http.StatusOK {
		t.Fatalf("runner openai /compact failed: %d %s", compRec.Code, compRec.Body.String())
	}

	mu.Lock()
	gotRunFmt, gotCompFmt := runSeenAPIFormat, compactSeenAPIFormat
	mu.Unlock()
	if gotRunFmt != "openai" || gotCompFmt != "openai" {
		t.Fatalf("expected apiFormat='openai' forwarded to runner /v1/runs & /compact, got run=%q compact=%q", gotRunFmt, gotCompFmt)
	}

	// 4. Direct-API mode with apiFormat="openai" streams cleanly from /v1/chat/completions!
	direct := "direct-api"
	_ = doJSONReq(t, srv, http.MethodPut, "/api/v1/claude/config", protocol.UpdateClaudeConfigRequest{RuntimeMode: &direct}, nil)
	resp2, err := http.Post(httpSrv.URL+"/api/v1/claude/sessions/"+sess.ID+"/messages", "application/json", bytes.NewReader(msgBody))
	if err != nil || resp2.StatusCode != http.StatusOK {
		t.Fatalf("direct-api openai SSE failed: err=%v resp=%v", err, resp2)
	}
	rawSSE, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if !strings.Contains(string(rawSSE), "OpenAI 直连正常") {
		t.Fatalf("expected direct-api OpenAI SSE text_delta, got %s", string(rawSSE))
	}
}

func TestClaudeListCertificatesTool_ReadOnlySecurityBoundaryMCPAndObservationPreservation(t *testing.T) {
	// 1. Catalog invariant: list_certificates exists as read/api AND zero managed-certificate/ACME write tools exist.
	var foundListCerts *ClaudeToolSpec
	for _, sp := range claudeToolCatalog(true) {
		lowerName := strings.ToLower(sp.Name)
		if sp.Name == "list_certificates" {
			cp := sp
			foundListCerts = &cp
			continue
		}
		if strings.Contains(lowerName, "cert") || strings.Contains(lowerName, "acme") ||
			(sp.Domain != "bt_panel" && strings.Contains(lowerName, "ssl")) {
			t.Fatalf("SECURITY VIOLATION: unexpected certificate-related tool %q (domain=%q category=%q) exposed to Claude", sp.Name, sp.Domain, sp.Category)
		}
	}
	if foundListCerts == nil {
		t.Fatal("expected list_certificates in claudeToolCatalog")
	}
	if foundListCerts.Domain != "host_read" || foundListCerts.Category != "read" || foundListCerts.ExecutionMode != "api" || foundListCerts.DefaultMode != ClaudeToolModeAuto {
		t.Fatalf("expected list_certificates to be host_read/read/api/auto, got domain=%q category=%q mode=%q defaultMode=%q",
			foundListCerts.Domain, foundListCerts.Category, foundListCerts.ExecutionMode, foundListCerts.DefaultMode)
	}

	const (
		eabHMACSecret     = "c3VwZXItc2VjcmV0LWVhYi1obWFjLWtleS04ODk5"
		cfSecretToken     = "cf-claude-cert-secret-token-776655"
		shellSecretToken  = "custom-shell-secret-token-554433"
		shellBearerSecret = "BearerShellToken991122"
		customShellCmd    = "HOOK_TOKEN=" + shellSecretToken + " /usr/local/bin/reload-edge.sh --auth " + shellBearerSecret
	)

	srv, store, headers := newCertificatesTestServer(t)
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"obs.example.com": "zone-obs-1"})

	srv.SetACMEHTTPClient(ca.httpClient())
	srv.SetDNSProviderFactory(dnsSrv.providerFactory())
	srv.SetTXTLookup(func(_ context.Context, host string) ([]string, error) {
		return dnsSrv.txtValues(host), nil
	})

	// Local executor for online host file deploy + SSH runner stub for custom_shell failure testing.
	tmpDir := t.TempDir()
	localExec := NewLocalExecutor()
	sshExec := NewSSHExecutor(srv.cfg, store)
	sshExec.Runner = func(_ context.Context, _ []byte, _ string, args ...string) ([]byte, error) {
		remoteCmd := ""
		if len(args) > 0 {
			remoteCmd = args[len(args)-1]
		}
		if strings.Contains(remoteCmd, "reload-edge.sh") {
			return []byte("reloader failed with " + customShellCmd), fmt.Errorf("exit status 1")
		}
		return []byte("ok"), nil
	}
	srv.SetExecutor(&RouterExecutor{
		LocalHostID: "host-cert-online",
		Local:       localExec,
		Remote:      sshExec,
	})

	// Register online host with read-only probe Nginx TLS observation (6 days left, old cert domain).
	onlineReg := registerTestHostWithProbe(t, srv, store, headers, "host-cert-online", "Edge Online 01", "10.10.1.11", "root", now, false)
	probeDaysLeft := 6
	probeRep := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID:        "host-cert-online",
		CredentialID:  onlineReg.CredentialID,
		ProbeVersion:  "ohp-probe 0.4.0",
		BootID:        "boot-cert-1",
		Seq:           1,
		CollectedAt:   now,
		PayloadDigest: "digest-cert-online-1",
		Inventory: &protocol.ProbeInventory{
			NginxSites: []protocol.ProbeNginxSite{
				{
					Name:                  "api.obs.example.com",
					ServerNames:           []string{"api.obs.example.com"},
					ListenPorts:           []int{443},
					ConfigPath:            "/etc/nginx/conf.d/api.conf",
					TLSCertDomain:         "legacy.obs.example.com",
					TLSDaysLeft:           &probeDaysLeft,
					SSLCertificatePath:    filepath.Join(tmpDir, "fullchain.pem"),
					SSLCertificateKeyPath: filepath.Join(tmpDir, "privkey.pem"),
					Status:                "active",
				},
			},
		},
	}, probeHeaders(onlineReg))
	if probeRep.Code != http.StatusOK {
		t.Fatalf("probe report online host failed: %d %s", probeRep.Code, probeRep.Body.String())
	}

	// Register second online host (SSH custom_shell target) and third disconnected host (pending catchup target).
	_ = registerTestHostWithProbe(t, srv, store, headers, "host-cert-shell", "Edge Shell 02", "10.10.1.12", "ops", now, true)
	srv.SetClock(func() time.Time { return now.Add(-10 * time.Minute) })
	_ = registerTestHostWithProbe(t, srv, store, headers, "host-cert-offline", "Edge Offline 03", "10.10.1.13", "root", now.Add(-10*time.Minute), true)
	srv.SetClock(func() time.Time { return now })
	// Trigger disconnect sweep so host-cert-offline is disconnected.
	_, _ = srv.SweepNow(context.Background())

	// Seed RegisteredDomain & HostnameEndpoint with independent 7-day read-only HTTPS observation.
	dom, err := store.UpsertSyncedDomain(context.Background(), SyncedDomainUpsert{
		Domain:   "obs.example.com",
		Provider: "cloudflare",
		Status:   "active",
	}, now)
	if err != nil {
		t.Fatalf("seed registered domain: %v", err)
	}
	_, err = store.ApplyDiscoveryPlan(context.Background(), "host-cert-online", DiscoveryPlan{
		Endpoints: []protocol.HostnameEndpoint{
			{
				ID:                 "ep-api-obs",
				FQDN:               "api.obs.example.com",
				RegisteredDomainID: dom.ID,
				RecordType:         "A",
				ExpectedValue:      "10.10.1.11",
				LinkedHostID:       "host-cert-online",
			},
		},
	}, now)
	if err != nil {
		t.Fatalf("seed hostname endpoint: %v", err)
	}
	epDaysLeft := 7
	epExpAt := now.Add(7 * 24 * time.Hour)
	obsIP := "10.10.1.11"
	if _, err := store.RecordEndpointObservation(context.Background(), EndpointProbeObservation{
		EndpointID:     "ep-api-obs",
		ObservedValue:  &obsIP,
		DNSMatch:       true,
		DNSStatus:      "matched",
		ObservedFrom:   "control-plane",
		ObservedAt:     now,
		TLSStatus:      "expiring_soon",
		TLSIssuer:      "Legacy Observed CA",
		TLSExpiresAt:   &epExpAt,
		TLSDaysLeft:    &epDaysLeft,
		EndpointHealth: "degraded",
	}, now); err != nil {
		t.Fatalf("record endpoint observation: %v", err)
	}

	// Seed ACME account with EAB + DNS account with secret.
	acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:         "Custom EAB CA",
		CAProvider:   protocol.ACMECAProviderCustom,
		DirectoryURL: ca.directoryURL(),
		Email:        "cert-ops@obs.example.com",
		EABKID:       "eab-kid-claude-test",
		EABHMACKey:   eabHMACSecret,
	}, headers)
	if acmeRec.Code != http.StatusCreated {
		t.Fatalf("create acme account failed: %d %s", acmeRec.Code, acmeRec.Body.String())
	}
	var acmeResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)

	dnsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "Claude Cert CF",
		CloudflareAPIToken: cfSecretToken,
	}, headers)
	if dnsRec.Code != http.StatusCreated {
		t.Fatalf("create dns account failed: %d %s", dnsRec.Code, dnsRec.Body.String())
	}
	var dnsResp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)

	// Create & issue Certificate 1 (linked to dom.ID & ep-api-obs).
	autoRenew := true
	renewBefore := 30
	cert1Rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
		Name:                "Edge API Wildcard",
		ACMEAccountID:       acmeResp.Account.ID,
		Domains:             []string{"api.obs.example.com", "*.obs.example.com"},
		RegisteredDomainID:  dom.ID,
		HostnameEndpointID:  "ep-api-obs",
		KeyAlgorithm:        protocol.CertKeyAlgoEC256,
		ValidationMode:      protocol.CertValidationModeDirect,
		DefaultDNSAccountID: dnsResp.Account.ID,
		AutoRenew:           &autoRenew,
		RenewBeforeDays:     &renewBefore,
	}, headers)
	if cert1Rec.Code != http.StatusCreated {
		t.Fatalf("create cert1 failed: %d %s", cert1Rec.Code, cert1Rec.Body.String())
	}
	var cert1Resp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(cert1Rec.Body.Bytes(), &cert1Resp)
	cert1ID := cert1Resp.Certificate.ID

	issueRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert1ID+"/issue", protocol.IssueManagedCertificateRequest{
		Actor: "admin",
	}, headers)
	if issueRec.Code != http.StatusOK {
		t.Fatalf("issue cert1 failed: %d %s", issueRec.Code, issueRec.Body.String())
	}

	// Bind 3 deployment targets to cert1:
	//   (a) online local managed_host_file target -> succeeds!
	//   (b) online SSH custom_shell target -> fails with error echoing customShellCmd!
	//   (c) disconnected host target -> blocked_disconnected (needsCatchup=true)!
	t1Rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert1ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "Local Edge Nginx",
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     "host-cert-online",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:     filepath.Join(tmpDir, "fullchain.pem"),
			KeyPath:      filepath.Join(tmpDir, "privkey.pem"),
			ReloadAction: protocol.CertHostReloadNone,
		}),
	}, headers)
	if t1Rec.Code != http.StatusCreated {
		t.Fatalf("create target 1 failed: %d %s", t1Rec.Code, t1Rec.Body.String())
	}

	t2Rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert1ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:            "Custom Shell Hook",
		TargetType:      protocol.CertDeployTargetTypeManagedHostFile,
		HostID:          "host-cert-shell",
		ViaConfirmation: true,
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:           "/etc/caddy/certs/fullchain.pem",
			KeyPath:            "/etc/caddy/certs/privkey.pem",
			ReloadAction:       protocol.CertHostReloadCustomShell,
			CustomShellCommand: customShellCmd,
		}),
	}, headers)
	if t2Rec.Code != http.StatusCreated {
		t.Fatalf("create target 2 failed: %d %s", t2Rec.Code, t2Rec.Body.String())
	}

	t3Rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert1ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "Offline Edge Target",
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     "host-cert-offline",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:     "/etc/nginx/ssl/fullchain.pem",
			KeyPath:      "/etc/nginx/ssl/privkey.pem",
			ReloadAction: protocol.CertHostReloadNone,
		}),
	}, headers)
	if t3Rec.Code != http.StatusCreated {
		t.Fatalf("create target 3 failed: %d %s", t3Rec.Code, t3Rec.Body.String())
	}

	// Deploy cert1 to all targets: target 1 succeeds, target 2 fails, target 3 blocked_disconnected.
	depRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert1ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "admin",
	}, headers)
	if depRec.Code != http.StatusOK && depRec.Code != http.StatusConflict {
		t.Fatalf("deploy cert1 unexpected status: %d %s", depRec.Code, depRec.Body.String())
	}

	// Grab decrypted privkeyPEM & ACME account key PEM from store to assert ZERO leakage of any key lines.
	secKey, err := srv.btSecretKey()
	if err != nil {
		t.Fatalf("btSecretKey: %v", err)
	}
	storedCert1, err := store.GetManagedCertificate(context.Background(), cert1ID)
	if err != nil || storedCert1 == nil {
		t.Fatalf("load stored cert1: %v", err)
	}
	cert1PrivkeyPEM, err := btpanel.DecryptAPIKey(secKey, storedCert1.PrivkeyPEMEnc)
	if err != nil || !strings.Contains(cert1PrivkeyPEM, "PRIVATE KEY") {
		t.Fatalf("decrypt cert1 privkey: %v", err)
	}
	storedACME, err := store.GetACMEAccount(context.Background(), acmeResp.Account.ID)
	if err != nil || storedACME == nil {
		t.Fatalf("load stored acme: %v", err)
	}
	acmeAccountKeyPEM, err := btpanel.DecryptAPIKey(secKey, storedACME.AccountKeyEnc)
	if err != nil || !strings.Contains(acmeAccountKeyPEM, "PRIVATE KEY") {
		t.Fatalf("decrypt acme account key: %v", err)
	}

	// Create Certificate 2 in failed state with synthetic leaked secrets in LastError to verify defensive scrubbing.
	cert2Rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
		Name:                "Broken Billing Cert",
		ACMEAccountID:       acmeResp.Account.ID,
		Domains:             []string{"billing.obs.example.com"},
		KeyAlgorithm:        protocol.CertKeyAlgoEC256,
		ValidationMode:      protocol.CertValidationModeDirect,
		DefaultDNSAccountID: dnsResp.Account.ID,
	}, headers)
	if cert2Rec.Code != http.StatusCreated {
		t.Fatalf("create cert2 failed: %d %s", cert2Rec.Code, cert2Rec.Body.String())
	}
	var cert2Resp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(cert2Rec.Body.Bytes(), &cert2Resp)
	storedCert2, _ := store.GetManagedCertificate(context.Background(), cert2Resp.Certificate.ID)
	retryAt := now.Add(30 * time.Minute)
	storedCert2.Status = protocol.ManagedCertStatusFailed
	storedCert2.ConsecutiveFailures = 2
	storedCert2.NextRetryAt = &retryAt
	storedCert2.LastError = fmt.Sprintf("dns challenge failed with token=%s eab=%s key=%s", cfSecretToken, eabHMACSecret, cert1PrivkeyPEM)
	if _, err := store.UpdateManagedCertificateIssuanceState(context.Background(), *storedCert2, now); err != nil {
		t.Fatalf("seed failed cert2 state: %v", err)
	}

	// 2. Verify Observation Separation AFTER both issuance AND successful deployment:
	//    linked HostnameEndpoint & probe NginxSite read-only TLS observations MUST remain completely untouched!
	domainsRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/domains", nil, headers)
	if domainsRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/domains failed: %d %s", domainsRec.Code, domainsRec.Body.String())
	}
	var domainsPayload protocol.DomainsPayload
	if err := json.Unmarshal(domainsRec.Body.Bytes(), &domainsPayload); err != nil {
		t.Fatalf("unmarshal domains payload: %v", err)
	}
	var obsEndpoint *protocol.HostnameEndpoint
	for i := range domainsPayload.Endpoints {
		if domainsPayload.Endpoints[i].ID == "ep-api-obs" {
			obsEndpoint = &domainsPayload.Endpoints[i]
			break
		}
	}
	if obsEndpoint == nil || obsEndpoint.TLSDaysLeft == nil || *obsEndpoint.TLSDaysLeft != 7 || obsEndpoint.TLSStatus != "expiring_soon" || obsEndpoint.TLSIssuer != "Legacy Observed CA" {
		t.Fatalf("OBSERVATION VIOLATION: HostnameEndpoint TLS observation was mutated after cert issue+deploy: %+v", obsEndpoint)
	}

	hostDetailRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-cert-online/detail", nil, headers)
	if hostDetailRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/hosts/host-cert-online/detail failed: %d %s", hostDetailRec.Code, hostDetailRec.Body.String())
	}
	var hostBundle protocol.HostDetailBundle
	if err := json.Unmarshal(hostDetailRec.Body.Bytes(), &hostBundle); err != nil {
		t.Fatalf("unmarshal host detail: %v", err)
	}
	if len(hostBundle.NginxSites) != 1 || hostBundle.NginxSites[0].TLSDaysLeft == nil || *hostBundle.NginxSites[0].TLSDaysLeft != 6 || hostBundle.NginxSites[0].TLSCertDomain != "legacy.obs.example.com" {
		t.Fatalf("OBSERVATION VIOLATION: probe NginxSite TLS observation was mutated after cert issue+deploy: %+v", hostBundle.NginxSites)
	}

	// Helper asserting strict secret-free security boundary on any serialized output.
	assertNoSecretLeak := func(label, raw string) {
		t.Helper()
		forbiddenLiterals := []string{
			"PRIVATE KEY",
			"customShellCommand",
			"reload-edge.sh",
			"HOOK_TOKEN",
			shellSecretToken,
			shellBearerSecret,
			eabHMACSecret,
			cfSecretToken,
			"privkeyPem",
			"fullchainPem",
		}
		for _, bad := range forbiddenLiterals {
			if strings.Contains(raw, bad) {
				t.Fatalf("SECURITY VIOLATION (%s): output leaked forbidden string %q\noutput=%s", label, bad, raw)
			}
		}
		for _, pemText := range []string{cert1PrivkeyPEM, acmeAccountKeyPEM} {
			for _, line := range strings.Split(pemText, "\n") {
				trimmed := strings.TrimSpace(line)
				if len(trimmed) >= 24 && !strings.HasPrefix(trimmed, "-----") && strings.Contains(raw, trimmed) {
					t.Fatalf("SECURITY VIOLATION (%s): output leaked PEM key body line %q", label, trimmed)
				}
			}
		}
	}

	// 3. Enabled state via direct executeClaudeTool seam.
	execRes := srv.executeClaudeTool(context.Background(), "list_certificates", json.RawMessage(`{}`), ClaudeToolExecContext{})
	if execRes.Status != "success" || execRes.IsError || execRes.ExecutionMode != "api" || execRes.Category != "read" {
		t.Fatalf("unexpected executeClaudeTool(list_certificates) result: %+v", execRes)
	}
	assertNoSecretLeak("executeClaudeTool", execRes.Output)

	var toolOut struct {
		PluginEnabled bool                                   `json:"pluginEnabled"`
		Summary       protocol.ManagedCertificatesSummaryDTO `json:"summary"`
		Certificates  []struct {
			ID                  string                               `json:"id"`
			Name                string                               `json:"name"`
			Domains             []string                             `json:"domains"`
			Status              string                               `json:"status"`
			Issuer              string                               `json:"issuer"`
			NotBefore           string                               `json:"notBefore"`
			NotAfter            string                               `json:"notAfter"`
			DaysLeft            *int                                 `json:"daysLeft"`
			AutoRenew           bool                                 `json:"autoRenew"`
			RenewBeforeDays     int                                  `json:"renewBeforeDays"`
			LastIssuedAt        string                               `json:"lastIssuedAt"`
			LastError           string                               `json:"lastError"`
			ConsecutiveFailures int                                  `json:"consecutiveFailures"`
			NextRetryAt         string                               `json:"nextRetryAt"`
			TargetSummary       protocol.CertificateTargetSummaryDTO `json:"targetSummary"`
			Targets             []struct {
				ID             string `json:"id"`
				Name           string `json:"name"`
				TargetType     string `json:"targetType"`
				HostID         string `json:"hostId"`
				HostName       string `json:"hostName"`
				Enabled        bool   `json:"enabled"`
				Status         string `json:"status"`
				NeedsCatchup   bool   `json:"needsCatchup"`
				PendingCatchup bool   `json:"pendingCatchup"`
				LastDeployedAt string `json:"lastDeployedAt"`
				LastError      string `json:"lastError"`
			} `json:"targets"`
		} `json:"certificates"`
	}
	if err := json.Unmarshal([]byte(execRes.Output), &toolOut); err != nil {
		t.Fatalf("unmarshal list_certificates output: %v\nraw=%s", err, execRes.Output)
	}
	if !toolOut.PluginEnabled || toolOut.Summary.Total != 2 || toolOut.Summary.Issued != 1 || toolOut.Summary.IssueFailed != 1 || toolOut.Summary.PendingCatchup != 1 || toolOut.Summary.DeployFailed != 1 {
		t.Fatalf("unexpected list_certificates summary: enabled=%v summary=%+v", toolOut.PluginEnabled, toolOut.Summary)
	}
	if len(toolOut.Certificates) != 2 {
		t.Fatalf("expected 2 certificates, got %d", len(toolOut.Certificates))
	}

	var sawIssued, sawFailed bool
	for _, c := range toolOut.Certificates {
		if c.ID == cert1ID {
			sawIssued = true
			if c.Status != protocol.ManagedCertStatusIssued || c.DaysLeft == nil || *c.DaysLeft < 80 || c.Issuer == "" || c.NotBefore == "" || c.NotAfter == "" || c.LastIssuedAt == "" || !c.AutoRenew || c.RenewBeforeDays != 30 {
				t.Fatalf("unexpected issued cert metadata: %+v", c)
			}
			if len(c.Targets) != 3 {
				t.Fatalf("expected 3 targets on cert1, got %d: %+v", len(c.Targets), c.Targets)
			}
			var sawSynced, sawBlockedCatchup, sawFailedTarget bool
			for _, tgt := range c.Targets {
				switch tgt.HostID {
				case "host-cert-online":
					sawSynced = tgt.Status == protocol.CertDeployTargetStatusSynced && !tgt.NeedsCatchup && tgt.HostName == "Edge Online 01" && tgt.LastDeployedAt != ""
				case "host-cert-offline":
					sawBlockedCatchup = tgt.Status == protocol.CertDeployTargetStatusBlockedDisconnected && tgt.NeedsCatchup && tgt.PendingCatchup && tgt.HostName == "Edge Offline 03"
				case "host-cert-shell":
					sawFailedTarget = tgt.Status == protocol.CertDeployTargetStatusFailed && tgt.LastError != "" && tgt.HostName == "Edge Shell 02"
				}
			}
			if !sawSynced || !sawBlockedCatchup || !sawFailedTarget {
				t.Fatalf("unexpected targets on cert1: synced=%v catchup=%v failed=%v targets=%+v", sawSynced, sawBlockedCatchup, sawFailedTarget, c.Targets)
			}
		}
		if c.ID == cert2Resp.Certificate.ID {
			sawFailed = true
			if c.Status != protocol.ManagedCertStatusFailed || c.ConsecutiveFailures != 2 || c.NextRetryAt == "" || c.LastError == "" {
				t.Fatalf("unexpected failed cert2 metadata: %+v", c)
			}
		}
	}
	if !sawIssued || !sawFailed {
		t.Fatalf("missing expected certs in output: sawIssued=%v sawFailed=%v", sawIssued, sawFailed)
	}

	// 4. Enabled state via /api/v1/mcp (tools/list + tools/call).
	mcpListRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 10, "method": "tools/list",
	}, headers)
	if mcpListRec.Code != http.StatusOK || !strings.Contains(mcpListRec.Body.String(), `"list_certificates"`) {
		t.Fatalf("expected list_certificates in MCP tools/list: %d %s", mcpListRec.Code, mcpListRec.Body.String())
	}

	mcpCallRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 11, "method": "tools/call",
		"params": map[string]any{"name": "list_certificates", "arguments": map[string]any{}},
	}, headers)
	if mcpCallRec.Code != http.StatusOK || strings.Contains(mcpCallRec.Body.String(), `"isError":true`) || !strings.Contains(mcpCallRec.Body.String(), "Edge API Wildcard") {
		t.Fatalf("unexpected MCP tools/call list_certificates response: %d %s", mcpCallRec.Code, mcpCallRec.Body.String())
	}
	assertNoSecretLeak("mcp_tools_call", mcpCallRec.Body.String())

	// 5. Disabled state via BOTH executeClaudeTool AND MCP tools/call -> clean non-error disabled notice!
	disabled := false
	patchRec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/certificates", protocol.PatchPluginRequest{
		Enabled: &disabled,
	}, headers)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("disable certificates plugin failed: %d %s", patchRec.Code, patchRec.Body.String())
	}

	disExec := srv.executeClaudeTool(context.Background(), "list_certificates", json.RawMessage(`{}`), ClaudeToolExecContext{})
	if disExec.Status != "success" || disExec.IsError {
		t.Fatalf("expected non-error disabled notice from executeClaudeTool, got %+v", disExec)
	}
	if !strings.Contains(disExec.Output, `"pluginEnabled":false`) || strings.Contains(disExec.Output, "Edge API Wildcard") {
		t.Fatalf("expected clean disabled notice without cert data, got %s", disExec.Output)
	}

	disMCP := doJSONReq(t, srv, http.MethodPost, "/api/v1/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 12, "method": "tools/call",
		"params": map[string]any{"name": "list_certificates", "arguments": map[string]any{}},
	}, headers)
	if disMCP.Code != http.StatusOK || strings.Contains(disMCP.Body.String(), `"isError":true`) || !strings.Contains(disMCP.Body.String(), `pluginEnabled`) || strings.Contains(disMCP.Body.String(), "Edge API Wildcard") {
		t.Fatalf("expected non-error disabled notice from MCP tools/call, got %d %s", disMCP.Code, disMCP.Body.String())
	}
}
