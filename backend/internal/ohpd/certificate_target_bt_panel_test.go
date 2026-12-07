package ohpd

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/protocol"
)

func enablePluginForTest(t *testing.T, srv *Server, headers map[string]string, pluginID string, enabled bool) {
	t.Helper()
	rec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/"+pluginID, protocol.PatchPluginRequest{
		Enabled: &enabled,
		Actor:   "bt-cert-test",
	}, headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("set plugin %s enabled=%v failed: %d %s", pluginID, enabled, rec.Code, rec.Body.String())
	}
}

func bindHostBtPanelForTest(
	t *testing.T,
	srv *Server,
	headers map[string]string,
	hostID, panelURL, apiKey string,
	skipTLSVerify bool,
) {
	t.Helper()
	rec := doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/"+hostID+"/bt/binding", protocol.UpsertBtBindingRequest{
		PanelURL:      panelURL,
		APIKey:        apiKey,
		SkipTLSVerify: skipTLSVerify,
		Actor:         "bt-cert-test",
	}, headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("bind bt-panel for %s failed: %d %s", hostID, rec.Code, rec.Body.String())
	}
}

func computeExpectedBaotaSig(apiKey string, unixSec int64) (string, string) {
	reqTime, _ := btpanel.SignRequest(apiKey, unixSec)
	keySum := md5.Sum([]byte(apiKey))
	tokSum := md5.Sum([]byte(reqTime + hex.EncodeToString(keySum[:])))
	return reqTime, hex.EncodeToString(tokSum[:])
}

func TestBtPanelSite_ListHostSitesRouteAuthProbeAndPluginGuards(t *testing.T) {
	srv, store, headers := newCertificatesTestServer(t)
	clock := time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	registerTestHostWithProbe(t, srv, store, headers, "host-bt-list-1", "edge-bt-01", "203.0.113.41", "root", clock, true)

	sitesPath := "/api/v1/certificates/hosts/host-bt-list-1/bt-panel/sites"

	// 1. Admin auth required; probe port MUST strictly return 404.
	unauth := doJSONReq(t, srv, http.MethodGet, sitesPath, nil, nil)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", unauth.Code)
	}
	probeReq := httptest.NewRequest(http.MethodGet, sitesPath, nil)
	probeRec := httptest.NewRecorder()
	srv.ProbeOnlyHandler().ServeHTTP(probeRec, probeReq)
	if probeRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on probeMux for %s, got %d", sitesPath, probeRec.Code)
	}

	// 2. When bt-panel plugin is disabled (default false) -> 403 plugin_disabled (bt-panel),
	// even for an unknown host ID (plugin guard MUST run before host lookup).
	btDis := doJSONReq(t, srv, http.MethodGet, sitesPath, nil, headers)
	if btDis.Code != http.StatusForbidden || !strings.Contains(btDis.Body.String(), `"plugin_disabled"`) || !strings.Contains(btDis.Body.String(), `"bt-panel"`) {
		t.Fatalf("expected 403 plugin_disabled(bt-panel), got %d: %s", btDis.Code, btDis.Body.String())
	}
	btDisUnknownHost := doJSONReq(t, srv, http.MethodGet, "/api/v1/certificates/hosts/host-unknown-bt-disabled/bt-panel/sites", nil, headers)
	if btDisUnknownHost.Code != http.StatusForbidden || !strings.Contains(btDisUnknownHost.Body.String(), `"plugin_disabled"`) || !strings.Contains(btDisUnknownHost.Body.String(), `"bt-panel"`) {
		t.Fatalf("expected 403 plugin_disabled(bt-panel) for unknown host while bt-panel disabled, got %d: %s", btDisUnknownHost.Code, btDisUnknownHost.Body.String())
	}

	// 3. Enable bt-panel, unbound host returns 200 bound=false with empty sites.
	enablePluginForTest(t, srv, headers, btPluginID, true)
	unbound := doJSONReq(t, srv, http.MethodGet, sitesPath, nil, headers)
	if unbound.Code != http.StatusOK {
		t.Fatalf("expected 200 for unbound host, got %d: %s", unbound.Code, unbound.Body.String())
	}
	var unboundPayload protocol.CertificateHostBtPanelSitesPayload
	if err := json.Unmarshal(unbound.Body.Bytes(), &unboundPayload); err != nil {
		t.Fatalf("decode unbound payload: %v", err)
	}
	if !unboundPayload.PluginEnabled || unboundPayload.Bound || len(unboundPayload.Sites) != 0 {
		t.Fatalf("unexpected unbound payload: %+v", unboundPayload)
	}

	// 4. Bind host to local mock Baota HTTP server exposing classic + 13.x Docker sites.
	const btAPIKey = "bt-list-sites-secret-key-9911"
	wantTime, wantToken := computeExpectedBaotaSig(btAPIKey, clock.Unix())
	btMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("request_time") != wantTime || r.Form.Get("request_token") != wantToken {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":false,"msg":"密钥校验失败"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/data" && r.URL.Query().Get("table") == "sites":
			_, _ = w.Write([]byte(`{"data":[{"id":1,"name":"classic.bt.test","path":"/www/wwwroot/classic","status":"1","ps":"传统PHP站","project_type":"PHP"}]}`))
		case r.URL.Path == "/mod/docker/com/get_site_list":
			_, _ = w.Write([]byte(`{"status":true,"data":[{"id":12,"name":"docker.bt.test","type":"反向代理","proxy_pass":"http://127.0.0.1:8080","status":1,"remark":"Docker反代站"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer btMock.Close()

	bindHostBtPanelForTest(t, srv, headers, "host-bt-list-1", btMock.URL, btAPIKey, false)

	listRec := doJSONReq(t, srv, http.MethodGet, sitesPath, nil, headers)
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 listing host bt sites, got %d: %s", listRec.Code, listRec.Body.String())
	}
	if strings.Contains(listRec.Body.String(), btAPIKey) {
		t.Fatalf("bt API key leaked in sites listing response")
	}
	var payload protocol.CertificateHostBtPanelSitesPayload
	if err := json.Unmarshal(listRec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode sites payload: %v", err)
	}
	if !payload.Bound || len(payload.Sites) != 2 {
		t.Fatalf("expected 2 sites (classic + docker), got %+v", payload)
	}
	if payload.Sites[0].Name != "classic.bt.test" || payload.Sites[0].SiteType != protocol.BtSiteTypeClassic {
		t.Fatalf("expected site[0] classic, got %+v", payload.Sites[0])
	}
	if payload.Sites[1].Name != "docker.bt.test" || payload.Sites[1].SiteType != protocol.BtSiteTypeDocker || payload.Sites[1].ID != 12 {
		t.Fatalf("expected site[1] docker id=12, got %+v", payload.Sites[1])
	}

	// 5. Disabling certificates plugin blocks route with 403 plugin_disabled (certificates).
	enablePluginForTest(t, srv, headers, certificatesPluginID, false)
	certDis := doJSONReq(t, srv, http.MethodGet, sitesPath, nil, headers)
	if certDis.Code != http.StatusForbidden || !strings.Contains(certDis.Body.String(), `"plugin_disabled"`) || !strings.Contains(certDis.Body.String(), `"certificates"`) {
		t.Fatalf("expected 403 plugin_disabled(certificates), got %d: %s", certDis.Code, certDis.Body.String())
	}
}

func TestBtPanelSite_EndToEndClassicAndDockerDeployWithSignedAuthAndSkipTLS(t *testing.T) {
	srv, store, headers := newCertificatesTestServer(t)
	clock := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	enablePluginForTest(t, srv, headers, btPluginID, true)
	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"bttest.example": "zone-bt-1"})
	cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "app.bttest.example")

	// Extract decrypted PEM from store solely to assert exact byte parity sent to Baota HTTP server.
	storedCert, err := store.GetManagedCertificate(context.Background(), cert.ID)
	if err != nil {
		t.Fatalf("load stored cert: %v", err)
	}
	secretKey, err := srv.btSecretKey()
	if err != nil {
		t.Fatalf("btSecretKey: %v", err)
	}
	wantFullchain, err := btpanel.DecryptAPIKey(secretKey, storedCert.FullchainPEMEnc)
	if err != nil {
		t.Fatalf("decrypt fullchain: %v", err)
	}
	wantPrivkey, err := btpanel.DecryptAPIKey(secretKey, storedCert.PrivkeyPEMEnc)
	if err != nil {
		t.Fatalf("decrypt privkey: %v", err)
	}

	const btAPIKey = "bt-e2e-secret-api-key-77889900"
	wantTime, wantToken := computeExpectedBaotaSig(btAPIKey, clock.Unix())

	type recordedCall struct {
		pathWithQuery string
		siteName      string
		dockerSite    string
		siteID        string
		sslType       string
		csr           string
		key           string
		reqTime       string
		reqToken      string
	}
	var (
		mu    sync.Mutex
		calls []recordedCall
	)

	// Use HTTPS self-signed httptest.NewTLSServer to verify host_bt_bindings.SkipTLSVerify reuse too!
	btTLS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		pq := r.URL.Path
		if r.URL.RawQuery != "" {
			pq += "?" + r.URL.RawQuery
		}
		if strings.HasPrefix(r.URL.Path, "/config") || strings.Contains(strings.ToLower(pq), "closessl") {
			t.Errorf("FORBIDDEN panel console SSL or CloseSSL endpoint called: %s", pq)
		}
		mu.Lock()
		calls = append(calls, recordedCall{
			pathWithQuery: pq,
			siteName:      r.Form.Get("siteName"),
			dockerSite:    r.Form.Get("site_name"),
			siteID:        r.Form.Get("id"),
			sslType:       r.Form.Get("type"),
			csr:           r.Form.Get("csr"),
			key:           r.Form.Get("key"),
			reqTime:       r.Form.Get("request_time"),
			reqToken:      r.Form.Get("request_token"),
		})
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch pq {
		case "/site?action=SetSSL":
			_, _ = w.Write([]byte(`{"status":true,"msg":"传统站点 SSL 配置成功"}`))
		case "/mod/docker/com/set_site_ssl":
			_, _ = w.Write([]byte(`{"status":true,"msg":"Docker 站点 SSL 配置成功"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer btTLS.Close()

	registerTestHostWithProbe(t, srv, store, headers, "host-bt-e2e", "edge-bt-tls", "203.0.113.50", "root", clock, true)
	bindHostBtPanelForTest(t, srv, headers, "host-bt-e2e", btTLS.URL, btAPIKey, true)

	// 1. Create classic Baota site target.
	classicCreate := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "edge-bt-tls · 经典站点",
		TargetType: protocol.CertDeployTargetTypeBtPanelSite,
		HostID:     "host-bt-e2e",
		Config: mustMarshalTargetConfig(t, protocol.BtPanelSiteTargetConfig{
			SiteName:    "app.bttest.example",
			SiteType:    protocol.BtSiteTypeClassic,
			SiteID:      3,
			ProjectType: "PHP",
		}),
		Actor: "deploy-admin",
	}, headers)
	if classicCreate.Code != http.StatusCreated {
		t.Fatalf("create classic bt target failed: %d %s", classicCreate.Code, classicCreate.Body.String())
	}
	var classicCreateResp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(classicCreate.Body.Bytes(), &classicCreateResp)

	// 2. Create Baota 13.x Docker site target.
	dockerCreate := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "edge-bt-tls · Docker 站点",
		TargetType: protocol.CertDeployTargetTypeBtPanelSite,
		HostID:     "host-bt-e2e",
		Config: mustMarshalTargetConfig(t, protocol.BtPanelSiteTargetConfig{
			SiteName:    "docker.bttest.example",
			SiteType:    protocol.BtSiteTypeDocker,
			SiteID:      27,
			ProjectType: "Docker反代",
		}),
		Actor: "deploy-admin",
	}, headers)
	if dockerCreate.Code != http.StatusCreated {
		t.Fatalf("create docker bt target failed: %d %s", dockerCreate.Code, dockerCreate.Body.String())
	}
	var dockerCreateResp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(dockerCreate.Body.Bytes(), &dockerCreateResp)

	// 3. Batch deploy both targets end-to-end.
	deployRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "deploy-admin",
	}, headers)
	if deployRec.Code != http.StatusOK {
		t.Fatalf("batch deploy bt targets failed: %d %s", deployRec.Code, deployRec.Body.String())
	}
	var deployResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(deployRec.Body.Bytes(), &deployResp)
	if !deployResp.OK || deployResp.SucceededCount != 2 || deployResp.BlockedCount != 0 || deployResp.FailedCount != 0 {
		t.Fatalf("unexpected deploy response: %+v", deployResp)
	}
	// Never leak Baota API key or private key in response.
	for _, secret := range []string{btAPIKey, "BEGIN PRIVATE KEY", strings.TrimSpace(wantPrivkey)} {
		if strings.Contains(deployRec.Body.String(), secret) {
			t.Fatalf("deploy response leaked secret %q", secret)
		}
	}

	// Verify exact HTTP calls to Baota mock server (independent of random target ID sort order).
	mu.Lock()
	gotCalls := append([]recordedCall(nil), calls...)
	mu.Unlock()
	if len(gotCalls) != 2 {
		t.Fatalf("expected 2 Baota HTTP calls, got %d: %+v", len(gotCalls), gotCalls)
	}
	byPath := make(map[string]recordedCall, len(gotCalls))
	for _, c := range gotCalls {
		byPath[c.pathWithQuery] = c
	}

	cClassic, ok := byPath["/site?action=SetSSL"]
	if !ok || cClassic.sslType != "1" || cClassic.siteName != "app.bttest.example" {
		t.Fatalf("missing or unexpected classic call: %+v", byPath)
	}
	if cClassic.reqTime != wantTime || cClassic.reqToken != wantToken {
		t.Fatalf("classic signature mismatch: got (%q,%q) want (%q,%q)", cClassic.reqTime, cClassic.reqToken, wantTime, wantToken)
	}
	if cClassic.csr != strings.TrimSpace(wantFullchain) || cClassic.key != strings.TrimSpace(wantPrivkey) {
		t.Fatalf("classic PEM mismatch")
	}

	cDocker, ok := byPath["/mod/docker/com/set_site_ssl"]
	if !ok || cDocker.sslType != "1" || cDocker.dockerSite != "docker.bttest.example" || cDocker.siteID != "27" {
		t.Fatalf("missing or unexpected docker call: %+v", byPath)
	}
	if cDocker.reqTime != wantTime || cDocker.reqToken != wantToken {
		t.Fatalf("docker signature mismatch: got (%q,%q) want (%q,%q)", cDocker.reqTime, cDocker.reqToken, wantTime, wantToken)
	}
	if cDocker.csr != strings.TrimSpace(wantFullchain) || cDocker.key != strings.TrimSpace(wantPrivkey) {
		t.Fatalf("docker PEM mismatch")
	}

	// 4. Verify read-only probe Nginx TLS observation (11 days) was NOT overwritten!
	detailRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-bt-e2e/detail", nil, headers)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("host detail failed: %d", detailRec.Code)
	}
	var hostDetail protocol.HostDetailBundle
	_ = json.Unmarshal(detailRec.Body.Bytes(), &hostDetail)
	if len(hostDetail.NginxSites) == 0 || hostDetail.NginxSites[0].TLSDaysLeft == nil || *hostDetail.NginxSites[0].TLSDaysLeft != 11 {
		t.Fatalf("probe Nginx TLS observation must remain untouched (11 days), got %+v", hostDetail.NginxSites)
	}
}

func TestBtPanelSite_GuardrailsPluginDisabledDisconnectedUpstreamScrubAndSafeDelete(t *testing.T) {
	srv, store, headers := newCertificatesTestServer(t)
	clock := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	enablePluginForTest(t, srv, headers, btPluginID, true)
	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"guard.test": "zone-bt-guard"})
	cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "site.guard.test")

	storedCert, _ := store.GetManagedCertificate(context.Background(), cert.ID)
	secretKey, _ := srv.btSecretKey()
	wantPrivkey, _ := btpanel.DecryptAPIKey(secretKey, storedCert.PrivkeyPEMEnc)

	const btAPIKey = "bt-guardrail-secret-key-AABB1122"
	var (
		mu             sync.Mutex
		baotaCallCount int
		failUpstream   bool
	)
	btMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		baotaCallCount++
		shouldFail := failUpstream
		mu.Unlock()
		if strings.Contains(strings.ToLower(r.URL.RawQuery), "closessl") || strings.HasPrefix(r.URL.Path, "/config") {
			t.Errorf("FORBIDDEN Baota endpoint called: %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		if shouldFail {
			// Echo both Baota API key AND private key fragment to verify end-to-end scrubbing!
			keyLines := strings.Split(strings.TrimSpace(wantPrivkey), "\n")
			midLine := ""
			if len(keyLines) > 1 {
				midLine = strings.TrimSpace(keyLines[1])
			}
			_, _ = w.Write([]byte(`{"status":false,"msg":"Nginx reload failed apiKey=` + btAPIKey + ` priv=` + midLine + `"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":true,"msg":"ok"}`))
	}))
	defer btMock.Close()

	registerTestHostWithProbe(t, srv, store, headers, "host-bt-guard", "edge-guard-01", "203.0.113.60", "root", clock, true)
	bindHostBtPanelForTest(t, srv, headers, "host-bt-guard", btMock.URL, btAPIKey, false)

	createRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "edge-guard-01 · site.guard.test",
		TargetType: protocol.CertDeployTargetTypeBtPanelSite,
		HostID:     "host-bt-guard",
		Config: mustMarshalTargetConfig(t, protocol.BtPanelSiteTargetConfig{
			SiteName: "site.guard.test",
			SiteType: protocol.BtSiteTypeClassic,
		}),
		Actor: "guard-admin",
	}, headers)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create bt target failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var createResp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(createRec.Body.Bytes(), &createResp)
	targetID := createResp.Target.ID

	// 1. Upstream failure bubbles error cleanly AND scrubs Baota API key + cert private key across response, run, target, and audit logs.
	mu.Lock()
	failUpstream = true
	mu.Unlock()

	failRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+targetID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "guard-admin",
	}, headers)
	if failRec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on Baota upstream failure, got %d: %s", failRec.Code, failRec.Body.String())
	}
	var failResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(failRec.Body.Bytes(), &failResp)
	if failResp.OK || failResp.Run == nil || failResp.Run.Status != protocol.CertRunStatusFailed {
		t.Fatalf("expected failed run on upstream error, got %+v", failResp)
	}
	if !strings.Contains(failResp.Message, "Nginx reload failed") {
		t.Fatalf("expected upstream error message to bubble, got %q", failResp.Message)
	}

	keyLines := strings.Split(strings.TrimSpace(wantPrivkey), "\n")
	midKeyLine := strings.TrimSpace(keyLines[1])
	auditRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/audit?limit=20", nil, headers)
	runsRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/certificates/"+cert.ID+"/runs", nil, headers)
	for label, body := range map[string]string{
		"deployResp": failRec.Body.String(),
		"auditLogs":  auditRec.Body.String(),
		"certRuns":   runsRec.Body.String(),
	} {
		for _, forbidden := range []string{btAPIKey, midKeyLine, "BEGIN PRIVATE KEY"} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("%s leaked secret %q: %s", label, forbidden, body)
			}
		}
	}

	// 2. Guardrail: bt-panel plugin disabled -> 403 plugin_disabled + blocked audit + ZERO Baota HTTP calls!
	mu.Lock()
	failUpstream = false
	beforeDisabledHits := baotaCallCount
	mu.Unlock()
	enablePluginForTest(t, srv, headers, btPluginID, false)

	disRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+targetID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "guard-admin",
	}, headers)
	if disRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when bt-panel disabled, got %d: %s", disRec.Code, disRec.Body.String())
	}
	if !strings.Contains(disRec.Body.String(), `"plugin_disabled"`) || !strings.Contains(disRec.Body.String(), `"bt-panel"`) {
		t.Fatalf("expected plugin_disabled(bt-panel) payload, got %s", disRec.Body.String())
	}
	var disResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(disRec.Body.Bytes(), &disResp)
	if disResp.OK || disResp.BlockedCount != 1 || disResp.AuditLog == nil || disResp.AuditLog.Result != protocol.AuditResultBlocked {
		t.Fatalf("expected blocked audit on bt-panel disabled, got %+v", disResp)
	}
	if disResp.Run == nil || disResp.Run.Status != protocol.CertRunStatusBlocked {
		t.Fatalf("expected blocked run on bt-panel disabled, got %+v", disResp.Run)
	}
	mu.Lock()
	afterDisabledHits := baotaCallCount
	mu.Unlock()
	if afterDisabledHits != beforeDisabledHits {
		t.Fatalf("bt-panel disabled MUST send 0 requests to Baota, got +%d", afterDisabledHits-beforeDisabledHits)
	}

	// 3. Guardrail: host disconnected -> 409 + blocked audit + blocked_disconnected + ZERO Baota HTTP calls!
	enablePluginForTest(t, srv, headers, btPluginID, true)
	clock = clock.Add(10 * time.Minute) // exceed disconnect threshold (180s)

	discRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+targetID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "guard-admin",
	}, headers)
	if discRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on disconnected host, got %d: %s", discRec.Code, discRec.Body.String())
	}
	var discResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(discRec.Body.Bytes(), &discResp)
	if discResp.OK || discResp.AuditLog == nil || discResp.AuditLog.Result != protocol.AuditResultBlocked {
		t.Fatalf("expected blocked audit on disconnected host, got %+v", discResp)
	}
	if discResp.Target == nil || discResp.Target.Status != protocol.CertDeployTargetStatusBlockedDisconnected {
		t.Fatalf("expected target status blocked_disconnected, got %+v", discResp.Target)
	}
	mu.Lock()
	afterDiscHits := baotaCallCount
	mu.Unlock()
	if afterDiscHits != afterDisabledHits {
		t.Fatalf("disconnected host MUST send 0 requests to Baota, got +%d", afterDiscHits-afterDisabledHits)
	}

	// 4. Guardrail: deleting target NEVER calls Baota (never closes/uninstalls site SSL)!
	delRec := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/"+cert.ID+"/targets/"+targetID, protocol.DeleteCertificateDeployTargetRequest{
		ViaConfirmation: true,
		Actor:           "guard-admin",
	}, headers)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete bt target failed: %d %s", delRec.Code, delRec.Body.String())
	}
	mu.Lock()
	afterDeleteHits := baotaCallCount
	mu.Unlock()
	if afterDeleteHits != afterDiscHits {
		t.Fatalf("safe delete invariant violated: expected 0 Baota calls on target delete, got +%d", afterDeleteHits-afterDiscHits)
	}

	// 5. Re-attach a bt_panel_site target and delete parent managed certificate -> cascades cleanly with 0 Baota calls!
	reAdd := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "cascade-bt-site",
		TargetType: protocol.CertDeployTargetTypeBtPanelSite,
		HostID:     "host-bt-guard",
		Config: mustMarshalTargetConfig(t, protocol.BtPanelSiteTargetConfig{
			SiteName: "site.guard.test",
			SiteType: protocol.BtSiteTypeDocker,
		}),
	}, headers)
	if reAdd.Code != http.StatusCreated {
		t.Fatalf("re-add bt target failed: %d %s", reAdd.Code, reAdd.Body.String())
	}
	delCert := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/"+cert.ID, protocol.DeleteManagedCertificateRequest{
		ViaConfirmation: true,
		Actor:           "guard-admin",
	}, headers)
	if delCert.Code != http.StatusOK {
		t.Fatalf("delete parent cert failed: %d %s", delCert.Code, delCert.Body.String())
	}
	mu.Lock()
	afterCertDelHits := baotaCallCount
	mu.Unlock()
	if afterCertDelHits != afterDeleteHits {
		t.Fatalf("safe delete invariant violated: expected 0 Baota calls on cert delete, got +%d", afterCertDelHits-afterDeleteHits)
	}
}

func TestBtPanelSite_ValidationDestinationResetUnboundAndBatchMixedDisconnect(t *testing.T) {
	srv, store, headers := newCertificatesTestServer(t)
	clock := time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	enablePluginForTest(t, srv, headers, btPluginID, true)
	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"batch.bt.test": "zone-batch-bt"})
	cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "batch.bt.test")

	registerTestHostWithProbe(t, srv, store, headers, "host-bt-online", "edge-bt-on", "203.0.113.71", "root", clock, true)
	registerTestHostWithProbe(t, srv, store, headers, "host-bt-offline", "edge-bt-off", "203.0.113.72", "root", clock, false)
	registerTestHostWithProbe(t, srv, store, headers, "host-bt-unbound", "edge-bt-unbound", "203.0.113.73", "root", clock, true)

	var (
		mu          sync.Mutex
		onlineHits  int
		offlineHits int
	)
	onlineBT := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		onlineHits++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":true,"msg":"ok"}`))
	}))
	defer onlineBT.Close()

	offlineBT := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		offlineHits++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":true,"msg":"should never be called"}`))
	}))
	defer offlineBT.Close()

	bindHostBtPanelForTest(t, srv, headers, "host-bt-online", onlineBT.URL, "bt-online-key-1111", false)
	bindHostBtPanelForTest(t, srv, headers, "host-bt-offline", offlineBT.URL, "bt-offline-key-2222", false)

	// 1. Invalid target configs are rejected with 400.
	for _, cfg := range []protocol.BtPanelSiteTargetConfig{
		{SiteName: "", SiteType: protocol.BtSiteTypeClassic},
		{SiteName: "bad;site", SiteType: protocol.BtSiteTypeClassic},
		{SiteName: "ok.bt.test", SiteType: "panel_console"},
		{SiteName: "ok.bt.test", SiteType: protocol.BtSiteTypeDocker, SiteID: -5},
	} {
		badRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
			TargetType: protocol.CertDeployTargetTypeBtPanelSite,
			HostID:     "host-bt-online",
			Config:     mustMarshalTargetConfig(t, cfg),
		}, headers)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid config %+v, got %d: %s", cfg, badRec.Code, badRec.Body.String())
		}
	}

	// 2. Unbound host target deploys -> 400 Bad Request with clear error.
	unboundTargetRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "unbound-bt",
		TargetType: protocol.CertDeployTargetTypeBtPanelSite,
		HostID:     "host-bt-unbound",
		Config: mustMarshalTargetConfig(t, protocol.BtPanelSiteTargetConfig{
			SiteName: "batch.bt.test",
			SiteType: protocol.BtSiteTypeClassic,
		}),
	}, headers)
	if unboundTargetRec.Code != http.StatusCreated {
		t.Fatalf("create unbound bt target failed: %d %s", unboundTargetRec.Code, unboundTargetRec.Body.String())
	}
	var unboundTargetResp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(unboundTargetRec.Body.Bytes(), &unboundTargetResp)
	unboundDeploy := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+unboundTargetResp.Target.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
	}, headers)
	if unboundDeploy.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when host has no bt binding, got %d: %s", unboundDeploy.Code, unboundDeploy.Body.String())
	}
	// Disable unbound target before testing batch online+offline behavior.
	disabled := false
	disUnbound := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/"+cert.ID+"/targets/"+unboundTargetResp.Target.ID, protocol.UpsertCertificateDeployTargetRequest{
		Enabled: &disabled,
	}, headers)
	if disUnbound.Code != http.StatusOK {
		t.Fatalf("disable unbound target failed: %d %s", disUnbound.Code, disUnbound.Body.String())
	}

	// 3. Batch deploy with 1 online + 1 disconnected host: online succeeds, disconnected blocked_disconnected with 0 Baota calls.
	onRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "online-bt",
		TargetType: protocol.CertDeployTargetTypeBtPanelSite,
		HostID:     "host-bt-online",
		Config: mustMarshalTargetConfig(t, protocol.BtPanelSiteTargetConfig{
			SiteName: "batch.bt.test",
			SiteType: protocol.BtSiteTypeClassic,
		}),
	}, headers)
	var onResp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(onRec.Body.Bytes(), &onResp)

	offRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "offline-bt",
		TargetType: protocol.CertDeployTargetTypeBtPanelSite,
		HostID:     "host-bt-offline",
		Config: mustMarshalTargetConfig(t, protocol.BtPanelSiteTargetConfig{
			SiteName: "batch.bt.test",
			SiteType: protocol.BtSiteTypeDocker,
		}),
	}, headers)
	if offRec.Code != http.StatusCreated {
		t.Fatalf("create offline bt target failed: %d", offRec.Code)
	}

	batchRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "batch-admin",
	}, headers)
	if batchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 partial batch deploy, got %d: %s", batchRec.Code, batchRec.Body.String())
	}
	var batchResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(batchRec.Body.Bytes(), &batchResp)
	if batchResp.SucceededCount != 1 || batchResp.BlockedCount != 1 || batchResp.FailedCount != 0 {
		t.Fatalf("expected 1 succeeded + 1 blocked, got %+v", batchResp)
	}
	mu.Lock()
	gotOn, gotOff := onlineHits, offlineHits
	mu.Unlock()
	if gotOn != 1 || gotOff != 0 {
		t.Fatalf("expected onlineHits=1 offlineHits=0, got %d/%d", gotOn, gotOff)
	}

	// 4. Updating online target's siteName resets synced state back to idle + needsSync=true.
	updRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/"+cert.ID+"/targets/"+onResp.Target.ID, protocol.UpsertCertificateDeployTargetRequest{
		Config: mustMarshalTargetConfig(t, protocol.BtPanelSiteTargetConfig{
			SiteName: "v2.batch.bt.test",
			SiteType: protocol.BtSiteTypeDocker,
		}),
	}, headers)
	if updRec.Code != http.StatusOK {
		t.Fatalf("update bt target failed: %d %s", updRec.Code, updRec.Body.String())
	}
	var updResp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(updRec.Body.Bytes(), &updResp)
	if updResp.Target == nil || updResp.Target.Status != protocol.CertDeployTargetStatusIdle || !updResp.Target.NeedsSync {
		t.Fatalf("expected destination change to reset target to idle/needsSync, got %+v", updResp.Target)
	}
}
