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

	"one-host-pilot/backend/internal/protocol"
)

func TestPhase8_DiscoveryEngine_ConsolidatesPoolTriLinksAndHonestExpiry(t *testing.T) {
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	srv := NewServer(cfg, store)
	srv.SetExecutor(&fakeExecutor{})
	srv.SetDNSLookup(func(_ context.Context, host string) ([]string, error) {
		return []string{"1.2.3.4"}, nil
	})

	clock := time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	reg := registerTestHost(t, srv, "host-ubuntu-main", "主宿主机 (ubuntu)")

	// Mock Baota panel returning Node project `p`.
	btMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/project/nodejs/get_project_list":
			_, _ = w.Write([]byte(`{"data":[{"id":4,"name":"p","path":"/root","project_type":"Node","listen":[8912],"listen_ok":true,"project_config":{"project_script":"node /root/server.js","port":8912}}]}`))
		case "/project/go/get_project_list", "/project/other/get_project_list":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case "/data":
			_, _ = w.Write([]byte(`{"data":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer btMock.Close()

	// Enable bt-panel and bind host.
	en := true
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/bt-panel", protocol.PatchPluginRequest{Enabled: &en}, nil)
	doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/"+reg.HostID+"/bt/binding", protocol.UpsertBtBindingRequest{
		PanelURL: btMock.URL,
		APIKey:   "dU63DiscoverTestKey9988ase5",
	}, nil)

	// Send realistic probe snapshot with Compose stacks, 5 wk-browser-* pool replicas,
	// standalone 3proxy, and real + internal Nginx sites.
	tlsValid := 3650
	rep := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		PayloadDigest: "sha256:p8-discover",
		HostMeta:      &protocol.ProbeHostMeta{Hostname: "ubuntu", IP: "10.0.0.10"},
		Inventory: &protocol.ProbeInventory{
			DockerContainers: []protocol.ProbeDockerContainer{
				{ID: "c1", Name: "new-api", Image: "calciumion/new-api:latest", ComposeProject: "new-api", ComposeService: "new-api", ComposeWorkdir: "/opt/new-api", State: "running", Ports: []string{"0.0.0.0:65530->3000/tcp"}},
				{ID: "c2", Name: "libretv-direct-gateway-1", Image: "nginx:alpine", ComposeProject: "libretv-direct", ComposeService: "gateway", ComposeWorkdir: "/opt/libretv", State: "running", Ports: []string{"127.0.0.1:18080->80/tcp"}},
				{ID: "c3", Name: "nezha-dashboard", Image: "ghcr.io/nezhahq/nezha:latest", ComposeProject: "dashboard", ComposeService: "dashboard", ComposeWorkdir: "/opt/nezha/dashboard", State: "running", Ports: []string{"0.0.0.0:8008->8008/tcp"}},
				{ID: "p1", Name: "wk-browser-1", Image: "browser:1.0", State: "running"},
				{ID: "p2", Name: "wk-browser-2", Image: "browser:1.0", State: "running"},
				{ID: "p3", Name: "wk-browser-3", Image: "browser:1.0", State: "running"},
				{ID: "p4", Name: "wk-browser-4", Image: "browser:1.0", State: "running"},
				{ID: "p5", Name: "wk-browser-5", Image: "browser:1.0", State: "running"},
				{ID: "s1", Name: "3proxy", Image: "3proxy:latest", State: "running", Ports: []string{"0.0.0.0:1080->1080/tcp"}},
			},
			NginxSites: []protocol.ProbeNginxSite{
				{Name: "media.example.org", ServerNames: []string{"media.example.org"}, ListenPorts: []int{443}, RootOrUpstream: "http://127.0.0.1:18080", Status: "ok", TLSDaysLeft: &tlsValid, TLSCertDomain: "*.example.org", ConfigExcerpt: "proxy_pass http://127.0.0.1:18080;"},
				{Name: "api.example.net", ServerNames: []string{"api.example.net"}, ListenPorts: []int{443}, RootOrUpstream: "http://newapi_backend", Status: "ok", TLSDaysLeft: &tlsValid, ConfigExcerpt: "proxy_pass http://newapi_backend;"},
				{Name: "app.example.org", ServerNames: []string{"app.example.org"}, ListenPorts: []int{80}, RootOrUpstream: "/www/server/stop", Status: "stopped"},
				{Name: "0.default", ServerNames: []string{"0.default", "_"}, ListenPorts: []int{80}, Status: "ok"},
				{Name: "phpfpm_status", ServerNames: []string{"phpfpm_status", "127.0.0.1"}, ListenPorts: []int{80}, Status: "ok"},
				{Name: "cpa-local-proxy", ServerNames: []string{"cpa-local-proxy"}, ListenPorts: []int{80}, Status: "ok"},
			},
		},
	}
	doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", rep, probeHeaders(reg))

	// Run discovery twice to confirm idempotency!
	var syncResp protocol.DiscoverySyncResponse
	for i := 0; i < 2; i++ {
		rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/discover", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("discover run %d failed: %d %s", i+1, rec.Code, rec.Body.String())
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &syncResp)
	}
	if !syncResp.OK || syncResp.DomainsUpserted != 2 || syncResp.EndpointsUpserted != 3 || syncResp.LinkedEndpoints != 2 {
		t.Fatalf("unexpected discovery stats: %+v", syncResp)
	}

	// Verify /api/v1/services:
	// - 3 Compose stacks (new-api, libretv-direct, nezha-dashboard)
	// - 1 consolidated wk-browser pool (NOT 5 services!)
	// - 1 standalone 3proxy
	// - 1 Baota Node project `p` (runtimeType: bt-project, managedBy: bt-panel)
	svcRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/services", nil, nil)
	var svcs protocol.ServicesPayload
	_ = json.Unmarshal(svcRec.Body.Bytes(), &svcs)
	if len(svcs.Services) != 6 {
		t.Fatalf("expected 6 consolidated services (3 compose + 1 pool + 1 standalone + 1 bt-project), got %d", len(svcs.Services))
	}
	var foundPool, foundNezha, foundBtP bool
	for _, s := range svcs.Services {
		if s.ID == "svc-wk-browser" {
			foundPool = true
			if len(s.Instances) != 1 || !strings.Contains(s.Instances[0].ProcessName, "5 副本池") {
				t.Fatalf("expected consolidated 5-replica pool instance, got %+v", s.Instances)
			}
		}
		if s.ID == "svc-dashboard" && s.Name == "nezha-dashboard" {
			foundNezha = true
		}
		if s.ID == "svc-bt-p" {
			foundBtP = true
			if len(s.Instances) != 1 || s.Instances[0].RuntimeType != "bt-project" || s.Instances[0].ManagedBy != "bt-panel" || s.Instances[0].Port != 8912 {
				t.Fatalf("unexpected bt-project instance: %+v", s.Instances)
			}
		}
	}
	if !foundPool || !foundNezha || !foundBtP {
		t.Fatalf("missing expected services: pool=%v nezha=%v btP=%v", foundPool, foundNezha, foundBtP)
	}

	// Verify /api/v1/domains: honest empty expiresAt + skipped internal sites + tri-linking!
	domRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/domains", nil, nil)
	var doms protocol.DomainsPayload
	_ = json.Unmarshal(domRec.Body.Bytes(), &doms)
	if len(doms.Domains) != 2 || len(doms.Endpoints) != 3 {
		t.Fatalf("expected 2 root domains & 3 public endpoints, got %d domains, %d endpoints", len(doms.Domains), len(doms.Endpoints))
	}
	for _, d := range doms.Domains {
		if d.ExpiresAt != "" {
			t.Fatalf("expected honest empty expiresAt on discovered domain %s, got %q", d.Domain, d.ExpiresAt)
		}
		if !strings.Contains(d.Registrar, "待接入") {
			t.Fatalf("expected pending registrar note on %s, got %q", d.Domain, d.Registrar)
		}
	}
	epByFQDN := make(map[string]protocol.HostnameEndpoint)
	for _, ep := range doms.Endpoints {
		epByFQDN[ep.FQDN] = ep
	}
	if epByFQDN["media.example.org"].LinkedServiceID != "svc-libretv-direct" {
		t.Fatalf("expected media.example.org linked to svc-libretv-direct, got %q", epByFQDN["media.example.org"].LinkedServiceID)
	}
	if epByFQDN["api.example.net"].LinkedServiceID != "svc-new-api" {
		t.Fatalf("expected api.example.net linked to svc-new-api, got %q", epByFQDN["api.example.net"].LinkedServiceID)
	}
	if epByFQDN["app.example.org"].LinkedServiceID != "" {
		t.Fatalf("expected stopped app.example.org to remain unlinked, got %q", epByFQDN["app.example.org"].LinkedServiceID)
	}

	// Verify /api/v1/hosts reflects real projectCount > 0!
	hostRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID, nil, nil)
	var hostNode protocol.ServerNode
	_ = json.Unmarshal(hostRec.Body.Bytes(), &hostNode)
	if hostNode.ProjectCount < 4 || len(hostNode.HostedProjectIDs) != hostNode.ProjectCount {
		t.Fatalf("expected real projectCount >= 4 on host card, got count=%d ids=%v", hostNode.ProjectCount, hostNode.HostedProjectIDs)
	}
}

func TestPhase8_UnifiedInstanceControlAndPluginDegradation(t *testing.T) {
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	srv := NewServer(cfg, store)
	fakeExec := &fakeExecutor{}
	srv.SetExecutor(fakeExec)

	clock := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	reg := registerTestHost(t, srv, "host-ctrl", "Control Host")
	doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		PayloadDigest: "sha256:ctrl-online",
	}, probeHeaders(reg))

	btMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/project/nodejs/restart_project":
			_, _ = w.Write([]byte(`{"status":true,"msg":"重启成功"}`))
		case "/project/nodejs/get_project_log":
			_, _ = w.Write([]byte(`{"status":true,"data":"boot ok\nready\n"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer btMock.Close()

	en := true
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/bt-panel", protocol.PatchPluginRequest{Enabled: &en}, nil)
	doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/"+reg.HostID+"/bt/binding", protocol.UpsertBtBindingRequest{
		PanelURL: btMock.URL,
		APIKey:   "dU63CtrlTestKey9988ase5",
	}, nil)

	// Seed 3 instances: docker, systemd, bt-project.
	_, _ = store.ApplyDiscoveryPlan(context.Background(), reg.HostID, DiscoveryPlan{
		Projects: []protocol.Project{{ID: "proj-1", Name: "P1", Code: "P1"}},
		Services: []protocol.BusinessService{{ID: "svc-1", ProjectID: "proj-1", Name: "S1"}},
		Instances: []protocol.DeploymentInstance{
			{ID: "inst-dk", ServiceID: "svc-1", HostID: reg.HostID, RuntimeType: "docker", TargetObjectID: "new-api", ProcessName: "new-api", Status: "running", ManagedBy: "docker"},
			{ID: "inst-sd", ServiceID: "svc-1", HostID: reg.HostID, RuntimeType: "systemd", TargetObjectID: "nginx.service", ProcessName: "nginx.service", Status: "running", ManagedBy: "systemd"},
			{ID: "inst-bt", ServiceID: "svc-1", HostID: reg.HostID, RuntimeType: "bt-project", TargetObjectID: "p", ProcessName: "p", Status: "running", ManagedBy: "bt-panel", ProviderMeta: map[string]string{"projectType": "Node"}},
		},
	}, clock)

	// 1. Confirmed instance_restart routes cleanly to docker, systemd, and bt-project!
	for _, tc := range []struct {
		id           string
		wantExecCode string
	}{
		{"inst-dk", "docker_restart"},
		{"inst-sd", "systemd_restart"},
		{"inst-bt", ""},
	} {
		rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/actions", protocol.HostActionRequest{
			ActionCode:      "instance_restart",
			TargetObjectID:  tc.id,
			ViaConfirmation: true,
		}, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("instance_restart %s failed: %d %s", tc.id, rec.Code, rec.Body.String())
		}
		if tc.wantExecCode != "" && fakeExec.lastAction.ActionCode != tc.wantExecCode {
			t.Fatalf("expected executor action %s, got %s", tc.wantExecCode, fakeExec.lastAction.ActionCode)
		}
	}

	// 2. GET Baota project logs succeeds while bt-panel enabled.
	logRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/bt/projects/p/logs?type=Node&tail=20", nil, nil)
	if logRec.Code != http.StatusOK {
		t.Fatalf("GET bt project logs failed: %d %s", logRec.Code, logRec.Body.String())
	}

	// 3. Unconfirmed instance_restart -> HTTP 400 + blocked audit!
	unconfRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/actions", protocol.HostActionRequest{
		ActionCode:      "instance_restart",
		TargetObjectID:  "inst-bt",
		ViaConfirmation: false,
	}, nil)
	if unconfRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed instance_restart, got %d", unconfRec.Code)
	}

	// 4. Disable bt-panel -> bt-project action & logs return 403 plugin_disabled,
	// while /api/v1/services STILL preserves the bt-project instance!
	dis := false
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/bt-panel", protocol.PatchPluginRequest{Enabled: &dis}, nil)
	disAct := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/actions", protocol.HostActionRequest{
		ActionCode:      "instance_restart",
		TargetObjectID:  "inst-bt",
		ViaConfirmation: true,
	}, nil)
	if disAct.Code != http.StatusForbidden || !bytes.Contains(disAct.Body.Bytes(), []byte(`"plugin_disabled"`)) {
		t.Fatalf("expected 403 plugin_disabled for bt-project when bt-panel disabled, got %d: %s", disAct.Code, disAct.Body.String())
	}
	disLog := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/bt/projects/p/logs", nil, nil)
	if disLog.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on bt project logs when bt-panel disabled, got %d", disLog.Code)
	}
	svcRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/services", nil, nil)
	if !bytes.Contains(svcRec.Body.Bytes(), []byte(`"inst-bt"`)) {
		t.Fatalf("disabling bt-panel MUST preserve bt-project instances in /api/v1/services")
	}

	// 5. Re-enable bt-panel, disconnect host -> instance_restart returns HTTP 409!
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/bt-panel", protocol.PatchPluginRequest{Enabled: &en}, nil)
	clock = clock.Add(200 * time.Second)
	discRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/actions", protocol.HostActionRequest{
		ActionCode:      "instance_restart",
		TargetObjectID:  "inst-bt",
		ViaConfirmation: true,
	}, nil)
	if discRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on disconnected host instance_restart, got %d: %s", discRec.Code, discRec.Body.String())
	}
}
