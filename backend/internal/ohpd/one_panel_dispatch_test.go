package ohpd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

type onePanelDispatchFixture struct {
	server *Server
	store  *MemStore
	now    time.Time
	rev    string
}

func setupOnePanelDispatchTest(t *testing.T, panelURL string) onePanelDispatchFixture {
	t.Helper()
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.AdminKey, cfg.SecretKeyHex = onePanelTestAdmin, testPluginSecretKeyHex
	srv := NewServer(cfg, store)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })
	ctx := context.Background()
	if err := srv.SyncRegisteredPlugins(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetPluginEnabled(ctx, onePanelPluginID, true, "admin", now); err != nil {
		t.Fatal(err)
	}
	creds, err := GenerateCredential("panel-host")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := store.RegisterHost(ctx, protocol.RegisterHostRequest{ID: "panel-host", Name: "test"}, creds, now)
	if err != nil {
		t.Fatal(err)
	}
	report := protocol.ProbeReport{HostID: "panel-host", CredentialID: reg.CredentialID, Seq: 1, CollectedAt: now, PayloadDigest: "sha256:test"}
	if res := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", report, probeHeaders(reg)); res.Code != http.StatusOK {
		t.Fatalf("probe report: %d %s", res.Code, res.Body)
	}
	cfgRequest := protocol.UpdatePluginSettingsRequest{
		Config:  map[string]string{"panelUrl": panelURL, "apiVersion": "v1"},
		Secrets: map[string]string{"apiKey": "fixture-key"},
	}
	if res := onePanelAdminRequest(t, srv, http.MethodPut, onePanelTestConfig, cfgRequest); res.Code != http.StatusOK {
		t.Fatalf("save settings: %d %s", res.Code, res.Body)
	}
	rec, err := store.GetPluginSetting(ctx, onePanelPluginID, "panel-host")
	if err != nil {
		t.Fatal(err)
	}
	return onePanelDispatchFixture{srv, store, now, onePanelBindingRevision("panel-host", rec)}
}

func onePanelAdminRequest(t *testing.T, srv http.Handler, method, path string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	return doJSONReq(t, srv, method, path, payload, map[string]string{HeaderAdminKey: onePanelTestAdmin})
}

func (f onePanelDispatchFixture) appRestart() onePanelActionRequest {
	return onePanelActionRequest{Action: "app_restart", ID: 7, Name: "app", BindingRevision: f.rev, ViaConfirmation: true}
}

func awaitOnePanelValue[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting on 1Panel test synchronization")
		var zero T
		return zero
	}
}

func TestOnePanelOperationRechecksAfterTargetLookup(t *testing.T) {
	for _, scenario := range []struct {
		name   string
		status int
		code   string
	}{
		{"binding changed", http.StatusConflict, onePanelBindingChangedCode},
		{"plugin disabled", http.StatusForbidden, "plugin_disabled"},
		{"host disconnected", http.StatusConflict, ""},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			entered, resume := make(chan struct{}, 1), make(chan struct{})
			var release sync.Once
			unblock := func() { release.Do(func() { close(resume) }) }
			var writes atomic.Int32
			panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == "/api/v1/apps/installed/list" {
					entered <- struct{}{}
					<-resume
					writeJSON(w, http.StatusOK, json.RawMessage(`{"code":200,"data":[{"id":7,"name":"app","key":"nginx"}]}`))
					return
				}
				writes.Add(1)
				writeJSON(w, http.StatusOK, json.RawMessage(`{"code":200}`))
			}))
			defer panel.Close()
			defer unblock()
			f := setupOnePanelDispatchTest(t, panel.URL)
			var elapsed atomic.Int64
			f.server.SetClock(func() time.Time { return f.now.Add(time.Duration(elapsed.Load())) })
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				done <- onePanelAdminRequest(t, f.server, http.MethodPost, onePanelTestHost+"actions", f.appRestart())
			}()
			awaitOnePanelValue(t, entered)
			switch scenario.name {
			case "binding changed":
				p := protocol.UpdatePluginSettingsRequest{Secrets: map[string]string{"apiKey": "rotated-fixture-key"}}
				if res := onePanelAdminRequest(t, f.server, http.MethodPut, onePanelTestConfig, p); res.Code != http.StatusOK {
					t.Fatalf("rotate key during lookup: %d %s", res.Code, res.Body)
				}
			case "plugin disabled":
				if res := onePanelAdminRequest(t, f.server, http.MethodPatch, "/api/v1/plugins/one-panel", map[string]bool{"enabled": false}); res.Code != http.StatusOK {
					t.Fatalf("disable during lookup: %d %s", res.Code, res.Body)
				}
			case "host disconnected":
				elapsed.Store(int64(2 * f.server.cfg.DisconnectThreshold))
			}
			unblock()
			res := awaitOnePanelValue(t, done)
			var body struct {
				Error  string               `json:"error"`
				Result protocol.AuditResult `json:"result"`
			}
			if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || res.Code != scenario.status || body.Error != scenario.code || body.Result != protocol.AuditResultBlocked {
				t.Fatalf("deferred operation: %d %s (%v)", res.Code, res.Body, err)
			}
			if writes.Load() != 0 {
				t.Fatal("a stale request reached the upstream write endpoint")
			}
		})
	}
}

func TestOnePanelAllowsNoConflictingChangesDuringDispatch(t *testing.T) {
	entered, resume := make(chan struct{}, 1), make(chan struct{})
	var release sync.Once
	unblock := func() { release.Do(func() { close(resume) }) }
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/apps/installed/list":
			writeJSON(w, http.StatusOK, json.RawMessage(`{"code":200,"data":[{"id":7,"name":"app","key":"nginx"}]}`))
		case "/api/v1/apps/installed/op":
			entered <- struct{}{}
			<-resume
			writeJSON(w, http.StatusOK, json.RawMessage(`{"code":200}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer panel.Close()
	defer unblock()
	f := setupOnePanelDispatchTest(t, panel.URL)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- onePanelAdminRequest(t, f.server, http.MethodPost, onePanelTestHost+"actions", f.appRestart())
	}()
	awaitOnePanelValue(t, entered)
	for _, tc := range []struct {
		method, path string
		payload      any
	}{
		{http.MethodPut, onePanelTestConfig, protocol.UpdatePluginSettingsRequest{Secrets: map[string]string{"apiKey": "rotated-fixture-key"}}},
		{http.MethodDelete, onePanelTestConfig, nil},
		{http.MethodPatch, "/api/v1/plugins/one-panel", map[string]bool{"enabled": false}},
		{http.MethodPost, onePanelTestHost + "actions", f.appRestart()},
	} {
		if res := onePanelAdminRequest(t, f.server, tc.method, tc.path, tc.payload); res.Code != http.StatusConflict {
			t.Fatalf("during dispatch %s %s: %d %s", tc.method, tc.path, res.Code, res.Body)
		}
	}
	unblock()
	if res := awaitOnePanelValue(t, done); res.Code != http.StatusOK {
		t.Fatalf("original operation: %d %s", res.Code, res.Body)
	}
	if res := onePanelAdminRequest(t, f.server, http.MethodDelete, onePanelTestConfig, nil); res.Code != http.StatusOK {
		t.Fatalf("binding remained locked: %d %s", res.Code, res.Body)
	}
}

func TestOnePanelActionReplyExtendsListenerDeadline(t *testing.T) {
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/apps/installed/list" {
			writeJSON(w, http.StatusOK, json.RawMessage(`{"code":200,"data":[{"id":7,"name":"app","key":"nginx"}]}`))
			return
		}
		time.Sleep(200 * time.Millisecond)
		writeJSON(w, http.StatusOK, json.RawMessage(`{"code":200}`))
	}))
	defer panel.Close()
	f := setupOnePanelDispatchTest(t, panel.URL)
	server := httptest.NewUnstartedServer(f.server)
	server.Config.WriteTimeout = 100 * time.Millisecond
	server.Start()
	defer server.Close()

	body, err := json.Marshal(f.appRestart())
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, server.URL+onePanelTestHost+"actions", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(HeaderAdminKey, onePanelTestAdmin)
	req.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatalf("listener did not deliver the slower reply: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("slow mutation: %d", response.StatusCode)
	}
	var out struct {
		Result protocol.AuditResult `json:"result"`
	}
	if err := json.NewDecoder(response.Body).Decode(&out); err != nil || out.Result != protocol.AuditResultAccepted {
		t.Fatalf("expected accepted, not succeeded: %v %v", out, err)
	}
	entries, err := f.store.ListAuditLogs(context.Background(), "panel-host", 30)
	if err != nil {
		t.Fatal(err)
	}
	phases := map[string]protocol.AuditResult{}
	for _, entry := range entries {
		phases[entry.Action] = entry.Result
	}
	if phases["one_panel_app_restart_confirmed"] != protocol.AuditResultConfirmed || phases["one_panel_app_restart"] != protocol.AuditResultAccepted {
		t.Fatalf("missing separate audit phases: %v", phases)
	}
}

func TestOnePanelSubresourcesRequireTheSuppliedBindingRevision(t *testing.T) {
	var reads atomic.Int32
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		if r.URL.Path == "/api/v1/websites/domains/8" {
			writeJSON(w, http.StatusOK, json.RawMessage(`{"code":200,"data":[{"id":21,"domain":"site.test","port":80}]}`))
			return
		}
		if r.URL.Path == "/api/v1/websites/log" {
			writeJSON(w, http.StatusOK, json.RawMessage(`{"code":200,"data":{"enable":true,"end":true,"content":"fixture line"}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer panel.Close()
	f := setupOnePanelDispatchTest(t, panel.URL)
	target := onePanelTestHost + "websites/8"
	for _, path := range []string{target + "/domains", target + "/domains?bindingRevision=" + f.rev, target + "/logs?kind=access&bindingRevision=" + f.rev} {
		if res := onePanelAdminRequest(t, f.server, http.MethodGet, path, nil); res.Code != http.StatusOK {
			t.Fatalf("valid detail %s: %d %s", path, res.Code, res.Body)
		}
	}
	rotate := protocol.UpdatePluginSettingsRequest{Secrets: map[string]string{"apiKey": "replacement-fixture-key"}}
	if res := onePanelAdminRequest(t, f.server, http.MethodPut, onePanelTestConfig, rotate); res.Code != http.StatusOK {
		t.Fatalf("rotate fixture binding: %d %s", res.Code, res.Body)
	}
	for _, path := range []string{
		target + "/domains?bindingRevision=" + f.rev,
		target + "/logs?kind=access&bindingRevision=" + f.rev,
		target + "/domains?bindingRevision=",
		onePanelTestHost + "cronjobs/9/runs?bindingRevision=" + f.rev,
		onePanelTestHost + "databases/10/backups?engine=mysql&instance=test&bindingRevision=" + f.rev,
	} {
		checkOnePanelBindingConflict(t, onePanelAdminRequest(t, f.server, http.MethodGet, path, nil))
	}
	if res := onePanelAdminRequest(t, f.server, http.MethodDelete, onePanelTestConfig, nil); res.Code != http.StatusOK {
		t.Fatalf("clear fixture binding: %d %s", res.Code, res.Body)
	}
	checkOnePanelBindingConflict(t, onePanelAdminRequest(t, f.server, http.MethodGet, target+"/domains?bindingRevision="+f.rev, nil))
	if reads.Load() != 3 {
		t.Fatalf("stale detail reached upstream; got %d calls", reads.Load())
	}
}

func checkOnePanelBindingConflict(t *testing.T, res *httptest.ResponseRecorder) {
	t.Helper()
	var body struct{ Error string }
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || res.Code != http.StatusConflict || body.Error != onePanelBindingChangedCode {
		t.Fatalf("expected typed binding conflict: %d %s (%v)", res.Code, res.Body, err)
	}
}

func TestOnePanelActionAfterBindingDeletedReturnsBindingChangedAndAudits(t *testing.T) {
	var upstreamCalls atomic.Int32
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		http.NotFound(w, r)
	}))
	defer panel.Close()

	f := setupOnePanelDispatchTest(t, panel.URL)
	if res := onePanelAdminRequest(t, f.server, http.MethodDelete, onePanelTestConfig, nil); res.Code != http.StatusOK {
		t.Fatalf("delete binding: %d %s", res.Code, res.Body)
	}

	res := onePanelAdminRequest(t, f.server, http.MethodPost, onePanelTestHost+"actions", map[string]any{
		"action":          "app_restart",
		"id":              1,
		"bindingRevision": f.rev,
		"viaConfirmation": true,
	})
	var body struct {
		OK       bool                   `json:"ok"`
		Result   protocol.AuditResult   `json:"result"`
		Error    string                 `json:"error"`
		Message  string                 `json:"message"`
		AuditLog protocol.AuditLogEntry `json:"auditLog"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v (%s)", err, res.Body)
	}
	if res.Code != http.StatusConflict || body.Error != onePanelBindingChangedCode || body.Result != protocol.AuditResultBlocked || body.Message == "" {
		t.Fatalf("expected audited 409 binding_changed, got %d %+v", res.Code, body)
	}
	if body.AuditLog.Action != "one_panel_app_restart" || body.AuditLog.Result != protocol.AuditResultBlocked {
		t.Fatalf("unexpected audit log: %+v", body.AuditLog)
	}
	if upstreamCalls.Load() != 0 {
		t.Fatalf("action after deleted binding must not reach upstream, got %d calls", upstreamCalls.Load())
	}
}

func TestOnePanelDispatchGateReleaseIdempotent(t *testing.T) {
	var gate onePanelDispatchGate
	rel1, ok := gate.beginHost("host-a", true)
	if !ok {
		t.Fatal("first beginHost should succeed")
	}
	rel1()
	rel2, ok := gate.beginHost("host-a", true)
	if !ok {
		t.Fatal("second beginHost after release should succeed")
	}
	// Double-calling rel1 must NOT release rel2 or decrement dispatches negative.
	rel1()
	if _, busyOK := gate.beginToggle(); busyOK {
		t.Fatal("stale release must not clear active dispatch held by rel2")
	}
	rel2()
	rel2()
	relToggle, ok := gate.beginToggle()
	if !ok {
		t.Fatal("beginToggle should succeed after rel2 released")
	}
	relToggle()
	relToggle()
	if rel3, ok := gate.beginHost("host-a", true); !ok {
		t.Fatal("beginHost should succeed after toggle released")
	} else {
		rel3()
	}
}
