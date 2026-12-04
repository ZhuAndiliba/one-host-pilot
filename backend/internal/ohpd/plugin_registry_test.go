package ohpd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/protocol"
)

const testPluginSecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// ============================================================================
// Test helpers: synthetic community BackendPlugin & RuntimeProvider
// ============================================================================

type testCustomPlugin struct {
	manifest PluginManifest
	provider RuntimeProvider
}

func (p *testCustomPlugin) Manifest() PluginManifest {
	return p.manifest
}

func (p *testCustomPlugin) RegisterRoutes(mux *http.ServeMux, s *Server) {
	id := p.manifest.ID
	mux.HandleFunc("GET /api/v1/plugins/"+id+"/ping", func(w http.ResponseWriter, r *http.Request) {
		if !s.RequirePluginEnabled(w, r, id) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"pluginId": id,
		})
	})
}

func (p *testCustomPlugin) RuntimeProvider() RuntimeProvider {
	return p.provider
}

type testCustomRuntimeProvider struct {
	pluginID      string
	runtimeTypes  []string
	discoverCalls int
	lastActionReq RuntimeInstanceActionRequest
	lastLogsReq   RuntimeInstanceLogsRequest
}

func (p *testCustomRuntimeProvider) PluginID() string       { return p.pluginID }
func (p *testCustomRuntimeProvider) RuntimeTypes() []string { return p.runtimeTypes }

func (p *testCustomRuntimeProvider) DiscoverHostServices(
	_ context.Context,
	_ *Server,
	host protocol.ServerNode,
	_ protocol.HostDetailBundle,
	now time.Time,
) (RuntimeDiscoveryResult, error) {
	p.discoverCalls++
	ts := now.UTC().Format(time.RFC3339)
	inst := protocol.DeploymentInstance{
		ID:             "inst-pm2-web",
		ServiceID:      "svc-pm2-web",
		HostID:         host.ID,
		RuntimeType:    "pm2-app",
		TargetObjectID: "web-api",
		ProcessName:    "web-api",
		Status:         "running",
		Port:           4000,
		UpdatedAt:      ts,
		ManagedBy:      p.pluginID,
		ProviderMeta:   map[string]string{"pm2Id": "0"},
	}
	return RuntimeDiscoveryResult{
		Items: []RuntimeDiscoveredService{
			{
				Project: protocol.Project{
					ID:          "proj-pm2-web",
					Name:        "PM2 · web-api",
					Code:        "PM2-WEB",
					Owner:       p.pluginID,
					Environment: "production",
				},
				Service: protocol.BusinessService{
					ID:                  "svc-pm2-web",
					ProjectID:           "proj-pm2-web",
					Name:                "PM2 · web-api",
					Summary:             "PM2 纳管进程 web-api",
					Tier:                "standard",
					RuntimeRollupStatus: "healthy",
					EntryCheck:          protocol.ServiceEntryCheck{Status: "unknown", CheckedAt: ts},
					Instances:           []protocol.DeploymentInstance{inst},
					LinkedEndpointIDs:   []string{},
				},
				Instances:   []protocol.DeploymentInstance{inst},
				MatchPorts:  []int{4000},
				MatchTokens: []string{"web-api"},
			},
		},
	}, nil
}

func (p *testCustomRuntimeProvider) ExecuteInstanceAction(
	_ context.Context,
	_ *Server,
	req RuntimeInstanceActionRequest,
) (RuntimeInstanceActionResult, error) {
	p.lastActionReq = req
	return RuntimeInstanceActionResult{
		Output: "pm2 " + req.Verb + " " + req.TargetName + " ok",
	}, nil
}

func (p *testCustomRuntimeProvider) FetchInstanceLogs(
	_ context.Context,
	_ *Server,
	req RuntimeInstanceLogsRequest,
) (RuntimeInstanceLogsResult, error) {
	p.lastLogsReq = req
	return RuntimeInstanceLogsResult{
		HostID:      req.HostID,
		RuntimeType: req.RuntimeType,
		TargetName:  req.TargetName,
		Lines:       []string{"[pm2] web-api booted on :4000", "[pm2] ready"},
		Truncated:   false,
		FetchedAt:   "2026-12-03T12:00:00Z",
	}, nil
}

// ============================================================================
// Tests
// ============================================================================

func TestPluginRegistry_PilotsRegisteredAndRoutesMounted(t *testing.T) {
	btPlug, ok := GetRegisteredPlugin("bt-panel")
	if !ok {
		t.Fatal("expected pilot plugin bt-panel to be registered via init()")
	}
	if btPlug.Manifest().Scope != PluginScopeHost || btPlug.Manifest().DefaultEnabled {
		t.Fatalf("unexpected bt-panel manifest: %+v", btPlug.Manifest())
	}
	if btPlug.RuntimeProvider() == nil {
		t.Fatal("expected bt-panel plugin to expose a non-nil RuntimeProvider")
	}

	webSSHPlug, ok := GetRegisteredPlugin("web-ssh")
	if !ok {
		t.Fatal("expected pilot plugin web-ssh to be registered via init()")
	}
	if webSSHPlug.Manifest().Scope != PluginScopeHost || !webSSHPlug.Manifest().DefaultEnabled {
		t.Fatalf("unexpected web-ssh manifest: %+v", webSSHPlug.Manifest())
	}
	if webSSHPlug.RuntimeProvider() != nil {
		t.Fatal("expected web-ssh RuntimeProvider to be nil")
	}

	for _, rt := range []string{"bt-project", "bt-site"} {
		rp, found := GetRuntimeProvider(rt)
		if !found || rp.PluginID() != "bt-panel" {
			t.Fatalf("expected runtime provider bt-panel for %q, got found=%v rp=%v", rt, found, rp)
		}
	}

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = testPluginSecretKeyHex
	srv := NewServer(cfg, store)

	// GET /api/v1/plugins preserves 11 built-in plugins and enriches pilot metadata.
	pRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins", nil, nil)
	if pRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/plugins failed: %d %s", pRec.Code, pRec.Body.String())
	}
	var plugins []protocol.PluginConfig
	if err := json.Unmarshal(pRec.Body.Bytes(), &plugins); err != nil {
		t.Fatalf("unmarshal plugins: %v", err)
	}
	if len(plugins) != 11 {
		t.Fatalf("expected 11 plugins, got %d", len(plugins))
	}
	foundBtMeta := false
	for _, p := range plugins {
		if p.ID == "bt-panel" && p.Scope == string(PluginScopeHost) && p.Version != "" {
			foundBtMeta = true
		}
	}
	if !foundBtMeta {
		t.Fatalf("expected bt-panel to include scope/version metadata in GET /api/v1/plugins: %+v", plugins)
	}

	// Pilot bt-panel route mounted automatically & enforces 403 plugin_disabled when disabled.
	btRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/srv-1/bt/binding", nil, nil)
	if btRec.Code != http.StatusForbidden || !strings.Contains(btRec.Body.String(), `"plugin_disabled"`) {
		t.Fatalf("expected 403 plugin_disabled on mounted bt-panel route, got %d: %s", btRec.Code, btRec.Body.String())
	}

	// Plugin routes MUST NOT be exposed on probe-only listener.
	probeReq := httptest.NewRequest(http.MethodGet, "/api/v1/hosts/srv-1/bt/binding", nil)
	probeRec := httptest.NewRecorder()
	srv.ProbeOnlyHandler().ServeHTTP(probeRec, probeReq)
	if probeRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for plugin route on probeMux, got %d", probeRec.Code)
	}
}

func TestPluginRegistry_SyncRegisteredPluginsPreservesUserEnabledState(t *testing.T) {
	const customID = "demo-1panel"
	RegisterPlugin(&testCustomPlugin{
		manifest: PluginManifest{
			ID:                customID,
			Name:              "1Panel 桥接",
			ShortDesc:         "测试自动注册插件",
			Category:          "integration",
			CategoryLabel:     "第三方桥接",
			Scope:             PluginScopeHost,
			DefaultEnabled:    false,
			DisableImpactNote: "停用后隐藏入口",
			Contributes:       protocol.PluginContributions{HostTabs: []string{"1Panel"}},
			SortOrder:         50,
			Author:            "Community",
			Version:           "0.1.0",
		},
	})
	t.Cleanup(func() { UnregisterPlugin(customID) })

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = testPluginSecretKeyHex
	srv := NewServer(cfg, store)

	// 1. First SyncRegisteredPlugins auto-inserts demo-1panel with enabled=false.
	if err := srv.SyncRegisteredPlugins(context.Background()); err != nil {
		t.Fatalf("SyncRegisteredPlugins (1st): %v", err)
	}
	enabled, err := store.IsPluginEnabled(context.Background(), customID)
	if err != nil || enabled {
		t.Fatalf("expected auto-synced %s to start disabled (DefaultEnabled=false), got enabled=%v err=%v", customID, enabled, err)
	}

	// Mounted route blocks with 403 plugin_disabled while disabled.
	pingDis := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins/"+customID+"/ping", nil, nil)
	if pingDis.Code != http.StatusForbidden || !strings.Contains(pingDis.Body.String(), `"plugin_disabled"`) {
		t.Fatalf("expected 403 plugin_disabled for disabled custom plugin, got %d: %s", pingDis.Code, pingDis.Body.String())
	}

	// 2. User enables demo-1panel and bt-panel via PATCH /api/v1/plugins/{id}.
	en := true
	for _, pid := range []string{customID, "bt-panel"} {
		patchRec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/"+pid, protocol.PatchPluginRequest{Enabled: &en}, nil)
		if patchRec.Code != http.StatusOK {
			t.Fatalf("enable %s failed: %d %s", pid, patchRec.Code, patchRec.Body.String())
		}
	}

	// Mounted route now succeeds.
	pingEn := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins/"+customID+"/ping", nil, nil)
	if pingEn.Code != http.StatusOK {
		t.Fatalf("expected 200 for enabled custom plugin, got %d: %s", pingEn.Code, pingEn.Body.String())
	}

	// 3. Re-running SyncRegisteredPlugins MUST preserve user-toggled enabled=true (ON CONFLICT DO NOTHING).
	if err := srv.SyncRegisteredPlugins(context.Background()); err != nil {
		t.Fatalf("SyncRegisteredPlugins (2nd): %v", err)
	}
	for _, pid := range []string{customID, "bt-panel"} {
		stillEnabled, err := store.IsPluginEnabled(context.Background(), pid)
		if err != nil || !stillEnabled {
			t.Fatalf("SyncRegisteredPlugins MUST preserve user enabled=true for %s, got enabled=%v err=%v", pid, stillEnabled, err)
		}
	}
}

func TestPluginSettings_ScopedEncryptedCRUDAuditAnd404Validation(t *testing.T) {
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = testPluginSecretKeyHex
	cfg.AdminKey = "super-admin-test-key"
	srv := NewServer(cfg, store)

	clock := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	adminHeaders := map[string]string{
		HeaderAdminKey: cfg.AdminKey,
	}

	// 1. Admin auth protection on GET / PUT / DELETE.
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		unauth := doJSONReq(t, srv, method, "/api/v1/plugins/bt-panel/settings", map[string]any{"settings": map[string]any{"a": 1}}, nil)
		if unauth.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 without admin key for %s /settings, got %d", method, unauth.Code)
		}
	}

	// 2. Unknown plugin returns 404 on GET / PUT / DELETE.
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		nf := doJSONReq(t, srv, method, "/api/v1/plugins/unknown-plugin-xyz/settings", map[string]any{"settings": map[string]any{"a": 1}}, adminHeaders)
		if nf.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for unknown plugin on %s, got %d: %s", method, nf.Code, nf.Body.String())
		}
	}

	// Invalid hostId query rejected with 400.
	badHost := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins/bt-panel/settings?hostId=../etc", nil, adminHeaders)
	if badHost.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for path-traversal hostId, got %d", badHost.Code)
	}

	// 3. Unconfigured global scope -> configured=false, scopeHostId="global", settings={}.
	emptyGet := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins/bt-panel/settings", nil, adminHeaders)
	if emptyGet.Code != http.StatusOK {
		t.Fatalf("GET unconfigured settings failed: %d %s", emptyGet.Code, emptyGet.Body.String())
	}
	var emptyDTO protocol.PluginSettingsDTO
	if err := json.Unmarshal(emptyGet.Body.Bytes(), &emptyDTO); err != nil {
		t.Fatalf("unmarshal empty DTO: %v", err)
	}
	if emptyDTO.PluginID != "bt-panel" || emptyDTO.ScopeHostID != "global" || emptyDTO.Configured || len(emptyDTO.Settings) != 0 {
		t.Fatalf("unexpected empty settings DTO: %+v", emptyDTO)
	}

	// 4. PUT global encrypted settings.
	globalSecret := "secret-global-token-998877"
	putGlobal := doJSONReq(t, srv, http.MethodPut, "/api/v1/plugins/bt-panel/settings", map[string]any{
		"settings": map[string]any{
			"endpoint":   "https://global.example.com",
			"apiToken":   globalSecret,
			"timeoutSec": 15,
		},
		"actor": "ops-tester",
	}, adminHeaders)
	if putGlobal.Code != http.StatusOK {
		t.Fatalf("PUT global settings failed: %d %s", putGlobal.Code, putGlobal.Body.String())
	}
	var savedGlobal protocol.PluginSettingsDTO
	if err := json.Unmarshal(putGlobal.Body.Bytes(), &savedGlobal); err != nil {
		t.Fatalf("unmarshal savedGlobal: %v", err)
	}
	if !savedGlobal.Configured || savedGlobal.ScopeHostID != "global" || savedGlobal.UpdatedBy != "ops-tester" || savedGlobal.UpdatedAt == "" {
		t.Fatalf("unexpected saved global DTO: %+v", savedGlobal)
	}
	if savedGlobal.Settings["endpoint"] != "https://global.example.com" || savedGlobal.Settings["apiToken"] != globalSecret {
		t.Fatalf("unexpected saved global settings payload: %+v", savedGlobal.Settings)
	}

	// Verify encrypted at rest with AES-256-GCM ("v1:" prefix, no raw plaintext stored).
	storedGlobal, err := store.GetPluginSetting(context.Background(), "bt-panel", "global")
	if err != nil {
		t.Fatalf("store.GetPluginSetting(global) failed: %v", err)
	}
	if !strings.HasPrefix(storedGlobal.EncryptedConfig, "v1:") || strings.Contains(storedGlobal.EncryptedConfig, globalSecret) {
		t.Fatalf("expected AES-256-GCM ciphertext in EncryptedConfig, got %q", storedGlobal.EncryptedConfig)
	}
	aesKey, _ := btpanel.ParseSecretKey(testPluginSecretKeyHex)
	decRaw, err := btpanel.DecryptAPIKey(aesKey, storedGlobal.EncryptedConfig)
	if err != nil || !strings.Contains(decRaw, globalSecret) {
		t.Fatalf("expected encrypted_config to decrypt cleanly, err=%v raw=%q", err, decRaw)
	}

	// 5. PUT per-host scoped settings (?hostId=host-alpha) independent from global.
	hostSecret := "secret-host-alpha-554433"
	putHost := doJSONReq(t, srv, http.MethodPut, "/api/v1/plugins/bt-panel/settings?hostId=host-alpha", map[string]any{
		"settings": map[string]any{
			"panelUrl": "https://10.0.0.10:8888",
			"apiToken": hostSecret,
		},
		"actor": "ops-tester",
	}, adminHeaders)
	if putHost.Code != http.StatusOK {
		t.Fatalf("PUT host settings failed: %d %s", putHost.Code, putHost.Body.String())
	}

	// GET host-alpha returns host settings; GET global still returns global settings.
	getHost := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins/bt-panel/settings?hostId=host-alpha", nil, adminHeaders)
	var hostDTO protocol.PluginSettingsDTO
	_ = json.Unmarshal(getHost.Body.Bytes(), &hostDTO)
	if !hostDTO.Configured || hostDTO.ScopeHostID != "host-alpha" || hostDTO.Settings["panelUrl"] != "https://10.0.0.10:8888" {
		t.Fatalf("unexpected host settings DTO: %+v", hostDTO)
	}
	getGlobal := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins/bt-panel/settings", nil, adminHeaders)
	var globalDTO protocol.PluginSettingsDTO
	_ = json.Unmarshal(getGlobal.Body.Bytes(), &globalDTO)
	if !globalDTO.Configured || globalDTO.ScopeHostID != "global" || globalDTO.Settings["endpoint"] != "https://global.example.com" {
		t.Fatalf("expected global settings unchanged after host PUT, got %+v", globalDTO)
	}

	// ListPluginSettings returns both scopes in deterministic order.
	listed, err := store.ListPluginSettings(context.Background(), "bt-panel")
	if err != nil || len(listed) != 2 || listed[0].ScopeHostID != "global" || listed[1].ScopeHostID != "host-alpha" {
		t.Fatalf("unexpected ListPluginSettings result: len=%d list=%+v err=%v", len(listed), listed, err)
	}

	// 6. DELETE per-host settings removes only host-alpha, keeps global intact, writes audit log.
	delRec := doJSONReq(t, srv, http.MethodDelete, "/api/v1/plugins/bt-panel/settings?hostId=host-alpha", map[string]any{"actor": "ops-tester"}, adminHeaders)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE host settings failed: %d %s", delRec.Code, delRec.Body.String())
	}
	var delResp protocol.DeletePluginSettingsResponse
	_ = json.Unmarshal(delRec.Body.Bytes(), &delResp)
	if !delResp.Deleted || delResp.PluginID != "bt-panel" || delResp.ScopeHostID != "host-alpha" {
		t.Fatalf("unexpected DELETE response: %+v", delResp)
	}

	// Host scope is now unconfigured, while global remains configured.
	getHostAfter := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins/bt-panel/settings?hostId=host-alpha", nil, adminHeaders)
	var hostAfterDTO protocol.PluginSettingsDTO
	_ = json.Unmarshal(getHostAfter.Body.Bytes(), &hostAfterDTO)
	if hostAfterDTO.Configured || len(hostAfterDTO.Settings) != 0 {
		t.Fatalf("expected host-alpha settings to be cleared, got %+v", hostAfterDTO)
	}
	if _, err := store.GetPluginSetting(context.Background(), "bt-panel", "global"); err != nil {
		t.Fatalf("expected global settings to survive deleting host-alpha scope: %v", err)
	}

	// Idempotent DELETE on already-deleted scope still returns 200 { deleted: true }.
	delAgain := doJSONReq(t, srv, http.MethodDelete, "/api/v1/plugins/bt-panel/settings?hostId=host-alpha", nil, adminHeaders)
	if delAgain.Code != http.StatusOK || !strings.Contains(delAgain.Body.String(), `"deleted":true`) {
		t.Fatalf("expected idempotent DELETE to return 200 deleted:true, got %d: %s", delAgain.Code, delAgain.Body.String())
	}

	// 7. Verify audit trail recorded save + delete and NEVER leaked raw secret values.
	audits, _ := store.ListAuditLogs(context.Background(), "", 30)
	sawSaveGlobal := false
	sawSaveHost := false
	sawDeleteHost := false
	for _, a := range audits {
		if strings.Contains(a.Detail, globalSecret) || strings.Contains(a.Detail, hostSecret) {
			t.Fatalf("SECURITY VIOLATION: raw setting secret leaked in audit log: %+v", a)
		}
		if a.Action == "plugin_settings_save" && a.TargetLabel == "bt-panel" && a.HostID == "global" {
			sawSaveGlobal = true
		}
		if a.Action == "plugin_settings_save" && a.TargetLabel == "bt-panel" && a.HostID == "host-alpha" {
			sawSaveHost = true
		}
		if a.Action == "plugin_settings_delete" && a.TargetLabel == "bt-panel" && a.HostID == "host-alpha" {
			sawDeleteHost = true
		}
	}
	if !sawSaveGlobal || !sawSaveHost || !sawDeleteHost {
		t.Fatalf("missing expected plugin_settings audit logs: saveGlobal=%v saveHost=%v deleteHost=%v", sawSaveGlobal, sawSaveHost, sawDeleteHost)
	}
}

func TestRuntimeProvider_CustomPluginDiscoveryActionsAndLogsDispatch(t *testing.T) {
	const pluginID = "pm2-bridge"
	rp := &testCustomRuntimeProvider{
		pluginID:     pluginID,
		runtimeTypes: []string{"pm2-app"},
	}
	RegisterPlugin(&testCustomPlugin{
		manifest: PluginManifest{
			ID:                pluginID,
			Name:              "PM2 运行时",
			ShortDesc:         "PM2 进程发现与启停提供方",
			Category:          "integration",
			CategoryLabel:     "第三方桥接",
			Scope:             PluginScopeHost,
			DefaultEnabled:    false,
			DisableImpactNote: "停用后阻断 PM2 控制",
			Contributes:       protocol.PluginContributions{RuntimeProviders: []string{"pm2-app"}},
			SortOrder:         60,
		},
		provider: rp,
	})
	t.Cleanup(func() { UnregisterPlugin(pluginID) })

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = testPluginSecretKeyHex
	srv := NewServer(cfg, store)
	srv.SetExecutor(&fakeExecutor{})
	srv.SetDNSLookup(func(_ context.Context, _ string) ([]string, error) {
		return []string{"1.2.3.4"}, nil
	})
	clock := time.Date(2026, 12, 3, 13, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	if err := srv.SyncRegisteredPlugins(context.Background()); err != nil {
		t.Fatalf("SyncRegisteredPlugins failed: %v", err)
	}

	reg := registerTestHost(t, srv, "host-pm2", "PM2 Host")
	doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		PayloadDigest: "sha256:pm2-online",
	}, probeHeaders(reg))

	// 1. Discover while pm2-bridge is DISABLED -> provider must NOT be called.
	discOff := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/discover", nil, nil)
	if discOff.Code != http.StatusOK {
		t.Fatalf("discover while disabled failed: %d %s", discOff.Code, discOff.Body.String())
	}
	if rp.discoverCalls != 0 {
		t.Fatalf("expected 0 discover calls while pm2-bridge disabled, got %d", rp.discoverCalls)
	}

	// 2. Enable pm2-bridge -> discover invokes custom RuntimeProvider and saves pm2-app instance.
	en := true
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/"+pluginID, protocol.PatchPluginRequest{Enabled: &en}, nil)
	discOn := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/discover", nil, nil)
	if discOn.Code != http.StatusOK {
		t.Fatalf("discover while enabled failed: %d %s", discOn.Code, discOn.Body.String())
	}
	if rp.discoverCalls != 1 {
		t.Fatalf("expected 1 discover call while pm2-bridge enabled, got %d", rp.discoverCalls)
	}

	svcRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/services", nil, nil)
	if !bytes.Contains(svcRec.Body.Bytes(), []byte(`"inst-pm2-web"`)) || !bytes.Contains(svcRec.Body.Bytes(), []byte(`"pm2-app"`)) {
		t.Fatalf("expected discovered pm2-app instance in /api/v1/services, got: %s", svcRec.Body.String())
	}

	// 3. instance_restart dispatches through registered RuntimeProvider.ExecuteInstanceAction.
	actRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/actions", protocol.HostActionRequest{
		ActionCode:      "instance_restart",
		TargetObjectID:  "inst-pm2-web",
		ViaConfirmation: true,
	}, nil)
	if actRec.Code != http.StatusOK {
		t.Fatalf("instance_restart for pm2-app failed: %d %s", actRec.Code, actRec.Body.String())
	}
	if rp.lastActionReq.Verb != "restart" || rp.lastActionReq.RuntimeType != "pm2-app" || rp.lastActionReq.TargetName != "web-api" {
		t.Fatalf("unexpected ExecuteInstanceAction request: %+v", rp.lastActionReq)
	}

	// 4. GET /api/v1/hosts/{id}/instances/{instanceId}/logs dispatches through FetchInstanceLogs.
	logsRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/instances/inst-pm2-web/logs?tail=50", nil, nil)
	if logsRec.Code != http.StatusOK {
		t.Fatalf("GET instance logs failed: %d %s", logsRec.Code, logsRec.Body.String())
	}
	var logResp RuntimeInstanceLogsResult
	if err := json.Unmarshal(logsRec.Body.Bytes(), &logResp); err != nil {
		t.Fatalf("unmarshal logs response: %v", err)
	}
	if rp.lastLogsReq.Tail != 50 || len(logResp.Lines) != 2 || logResp.RuntimeType != "pm2-app" {
		t.Fatalf("unexpected FetchInstanceLogs result: req=%+v resp=%+v", rp.lastLogsReq, logResp)
	}

	// 5. Disable pm2-bridge -> both instance action and generic instance logs return 403 plugin_disabled,
	// while the discovered instance remains preserved in /api/v1/services.
	dis := false
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/"+pluginID, protocol.PatchPluginRequest{Enabled: &dis}, nil)
	actDis := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/actions", protocol.HostActionRequest{
		ActionCode:      "instance_restart",
		TargetObjectID:  "inst-pm2-web",
		ViaConfirmation: true,
	}, nil)
	if actDis.Code != http.StatusForbidden || !strings.Contains(actDis.Body.String(), `"plugin_disabled"`) {
		t.Fatalf("expected 403 plugin_disabled on disabled pm2-bridge action, got %d: %s", actDis.Code, actDis.Body.String())
	}
	logsDis := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/instances/inst-pm2-web/logs", nil, nil)
	if logsDis.Code != http.StatusForbidden || !strings.Contains(logsDis.Body.String(), `"plugin_disabled"`) {
		t.Fatalf("expected 403 plugin_disabled on disabled pm2-bridge logs, got %d: %s", logsDis.Code, logsDis.Body.String())
	}
	svcAfter := doJSONReq(t, srv, http.MethodGet, "/api/v1/services", nil, nil)
	if !bytes.Contains(svcAfter.Body.Bytes(), []byte(`"inst-pm2-web"`)) {
		t.Fatalf("disabling pm2-bridge MUST preserve discovered instances in /api/v1/services")
	}
}
