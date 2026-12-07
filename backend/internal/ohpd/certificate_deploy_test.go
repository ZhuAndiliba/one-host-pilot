package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

func mustMarshalTargetConfig(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal target config: %v", err)
	}
	return b
}

func seedIssuedCertForDeployTest(
	t *testing.T,
	srv *Server,
	headers map[string]string,
	ca *mockACMEServer,
	dnsSrv *mockMultiDNSHTTPServer,
	domain string,
) protocol.ManagedCertificateDTO {
	t.Helper()
	srv.SetACMEHTTPClient(ca.httpClient())
	srv.SetDNSProviderFactory(dnsSrv.providerFactory())
	srv.SetTXTLookup(func(_ context.Context, host string) ([]string, error) {
		return dnsSrv.txtValues(host), nil
	})

	acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:         "Deploy Test CA",
		CAProvider:   protocol.ACMECAProviderCustom,
		DirectoryURL: ca.directoryURL(),
		Email:        "deploy-test@example.test",
	}, headers)
	if acmeRec.Code != http.StatusCreated {
		t.Fatalf("seed acme account failed: %d %s", acmeRec.Code, acmeRec.Body.String())
	}
	var acmeResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)

	dnsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "Deploy Test CF",
		CloudflareAPIToken: "deploy-cf-token-secret-9999",
	}, headers)
	if dnsRec.Code != http.StatusCreated {
		t.Fatalf("seed dns account failed: %d %s", dnsRec.Code, dnsRec.Body.String())
	}
	var dnsResp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)

	certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
		Name:                domain,
		ACMEAccountID:       acmeResp.Account.ID,
		Domains:             []string{domain},
		KeyAlgorithm:        protocol.CertKeyAlgoEC256,
		ValidationMode:      protocol.CertValidationModeDirect,
		DefaultDNSAccountID: dnsResp.Account.ID,
	}, headers)
	if certRec.Code != http.StatusCreated {
		t.Fatalf("seed cert failed: %d %s", certRec.Code, certRec.Body.String())
	}
	var certResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)

	issueRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certResp.Certificate.ID+"/issue", protocol.IssueManagedCertificateRequest{
		Actor: "deploy-admin",
	}, headers)
	if issueRec.Code != http.StatusOK {
		t.Fatalf("issue cert failed: %d %s", issueRec.Code, issueRec.Body.String())
	}
	var issueResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(issueRec.Body.Bytes(), &issueResp)
	return *issueResp.Certificate
}

func registerTestHostWithProbe(
	t *testing.T,
	srv *Server,
	store Store,
	headers map[string]string,
	hostID, name, sshHost, sshUser string,
	now time.Time,
	reportProbe bool,
) protocol.RegisterHostResponse {
	t.Helper()
	regRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID:       hostID,
		Name:     name,
		Hostname: name,
		IP:       sshHost,
	}, headers)
	if regRec.Code != http.StatusCreated {
		t.Fatalf("register host %s failed: %d %s", hostID, regRec.Code, regRec.Body.String())
	}
	var regResp protocol.RegisterHostResponse
	_ = json.Unmarshal(regRec.Body.Bytes(), &regResp)

	if _, err := store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID:  hostID,
		SSHHost: sshHost,
		SSHPort: 22,
		SSHUser: sshUser,
	}, now); err != nil {
		t.Fatalf("upsert ssh config %s: %v", hostID, err)
	}

	if reportProbe {
		sendTestProbeReport(t, srv, regResp, "digest-"+hostID+"-1", 11)
	}
	return regResp
}

func sendTestProbeReport(t *testing.T, srv *Server, reg protocol.RegisterHostResponse, digest string, tlsDaysLeft int) {
	t.Helper()
	report := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		ProbeVersion:  "0.5.0",
		PayloadDigest: digest,
		Metrics: protocol.ProbeMetrics{
			CPUPct: protocol.Float64Ptr(12.5),
		},
		Inventory: &protocol.ProbeInventory{
			NginxSites: []protocol.ProbeNginxSite{
				{
					Name:                  "site.deploy.test",
					ServerNames:           []string{"site.deploy.test"},
					ListenPorts:           []int{443},
					ConfigPath:            "/etc/nginx/sites-enabled/site.deploy.test.conf",
					TLSCertDomain:         "site.deploy.test",
					TLSDaysLeft:           ptrInt(tlsDaysLeft),
					SSLCertificatePath:    "/etc/nginx/ssl/site.deploy.test/fullchain.pem",
					SSLCertificateKeyPath: "/etc/nginx/ssl/site.deploy.test/privkey.pem",
				},
			},
		},
	}
	probeReq := httptest.NewRequest(http.MethodPost, "/api/v1/probe/report", strings.NewReader(string(mustMarshalTargetConfig(t, report))))
	probeReq.Header.Set("Content-Type", "application/json")
	probeReq.Header.Set(protocol.HeaderProbeHostID, reg.HostID)
	probeReq.Header.Set(protocol.HeaderProbeCredID, reg.CredentialID)
	probeReq.Header.Set(protocol.HeaderAuthorization, "Bearer "+reg.Token)
	probeRec := httptest.NewRecorder()
	srv.ProbeOnlyHandler().ServeHTTP(probeRec, probeReq)
	if probeRec.Code != http.StatusOK {
		t.Fatalf("probe report for %s failed: %d %s", reg.HostID, probeRec.Code, probeRec.Body.String())
	}
}

func ptrFloat64(v float64) *float64 { return &v }
func ptrInt(v int) *int             { return &v }
func ptrBool(v bool) *bool          { return &v }

func TestCertificateDeployTargets_RoutesAuthProbeIsolationCRUDAndSafeDelete(t *testing.T) {
	srv, store, headers := newCertificatesTestServer(t)
	clock := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	// 1. Auth required & probe port strictly returns 404 on all deploy target routes.
	routes := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/certificates/cert-1/targets"},
		{http.MethodPost, "/api/v1/certificates/cert-1/targets"},
		{http.MethodPut, "/api/v1/certificates/cert-1/targets/tgt-1"},
		{http.MethodDelete, "/api/v1/certificates/cert-1/targets/tgt-1"},
		{http.MethodPost, "/api/v1/certificates/cert-1/deploy"},
		{http.MethodPost, "/api/v1/certificates/cert-1/targets/tgt-1/deploy"},
	}
	for _, rt := range routes {
		unauth := doJSONReq(t, srv, rt.method, rt.path, map[string]any{}, nil)
		if unauth.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 without auth for %s %s, got %d", rt.method, rt.path, unauth.Code)
		}
		probeReq := httptest.NewRequest(rt.method, rt.path, nil)
		probeRec := httptest.NewRecorder()
		srv.ProbeOnlyHandler().ServeHTTP(probeRec, probeReq)
		if probeRec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 on probeMux for %s %s, got %d", rt.method, rt.path, probeRec.Code)
		}
	}

	// 2. Seed issued cert and online host, track SSH calls to prove safe delete NEVER touches remote host.
	sshCalls := 0
	srv.SetSSHRunner(func(_ context.Context, _ []byte, _ string, _ ...string) ([]byte, error) {
		sshCalls++
		return []byte("ok"), nil
	})
	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"deploy.test": "zone-deploy-1"})
	cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "app.deploy.test")
	registerTestHostWithProbe(t, srv, store, headers, "host-online-1", "edge-hk-01", "203.0.113.10", "root", clock, true)

	// 3. Create target, read detail, update target, verify safe delete requires confirmation & never runs SSH.
	createRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "edge-hk-01 Nginx",
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     "host-online-1",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:     "/etc/nginx/ssl/app.deploy.test/fullchain.pem",
			KeyPath:      "/etc/nginx/ssl/app.deploy.test/privkey.pem",
			ReloadAction: protocol.CertHostReloadNginx,
		}),
		Actor: "deploy-admin",
	}, headers)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create target failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var createResp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(createRec.Body.Bytes(), &createResp)
	if !createResp.OK || createResp.Target == nil || createResp.Target.Status != protocol.CertDeployTargetStatusIdle {
		t.Fatalf("unexpected created target response: %+v", createResp)
	}
	targetID := createResp.Target.ID

	detailRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/certificates/"+cert.ID, nil, headers)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("GET cert detail failed: %d %s", detailRec.Code, detailRec.Body.String())
	}
	var detailPayload protocol.ManagedCertificateDetailPayload
	_ = json.Unmarshal(detailRec.Body.Bytes(), &detailPayload)
	if len(detailPayload.Targets) != 1 || detailPayload.Targets[0].ID != targetID || !detailPayload.Targets[0].NeedsSync {
		t.Fatalf("expected 1 target needing sync in detail payload, got %+v", detailPayload.Targets)
	}
	if detailPayload.Certificate.TargetSummary.Total != 1 || detailPayload.Certificate.TargetSummary.Enabled != 1 {
		t.Fatalf("unexpected targetSummary: %+v", detailPayload.Certificate.TargetSummary)
	}

	// Delete target without confirmation -> 400 blocked.
	delNoConfirm := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/"+cert.ID+"/targets/"+targetID, protocol.DeleteCertificateDeployTargetRequest{
		ViaConfirmation: false,
		Actor:           "deploy-admin",
	}, headers)
	if delNoConfirm.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting target without confirmation, got %d: %s", delNoConfirm.Code, delNoConfirm.Body.String())
	}

	// Delete target WITH confirmation -> 200 and ZERO SSH commands!
	delOK := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/"+cert.ID+"/targets/"+targetID, protocol.DeleteCertificateDeployTargetRequest{
		ViaConfirmation: true,
		Actor:           "deploy-admin",
	}, headers)
	if delOK.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting target with confirmation, got %d: %s", delOK.Code, delOK.Body.String())
	}
	if sshCalls != 0 {
		t.Fatalf("safe delete invariant violated: expected 0 SSH calls on target delete, got %d", sshCalls)
	}

	// Re-add target, then delete parent certificate -> cascades target cleanup with ZERO SSH commands!
	reAdd := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "edge-hk-01 Cascade",
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     "host-online-1",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:     "/etc/nginx/ssl/app.deploy.test/fullchain.pem",
			KeyPath:      "/etc/nginx/ssl/app.deploy.test/privkey.pem",
			ReloadAction: protocol.CertHostReloadNone,
		}),
	}, headers)
	if reAdd.Code != http.StatusCreated {
		t.Fatalf("re-add target failed: %d %s", reAdd.Code, reAdd.Body.String())
	}
	delCert := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/"+cert.ID, protocol.DeleteManagedCertificateRequest{
		ViaConfirmation: true,
		Actor:           "deploy-admin",
	}, headers)
	if delCert.Code != http.StatusOK {
		t.Fatalf("delete cert failed: %d %s", delCert.Code, delCert.Body.String())
	}
	if sshCalls != 0 {
		t.Fatalf("safe delete invariant violated: expected 0 SSH calls on cert delete, got %d", sshCalls)
	}
	leftoverTargets, err := store.ListCertificateDeployTargets(context.Background(), cert.ID)
	if err != nil || len(leftoverTargets) != 0 {
		t.Fatalf("expected 0 leftover targets after cert delete, got %d (err=%v)", len(leftoverTargets), err)
	}

	// 4. Disabling certificates plugin returns 403 plugin_disabled on target/deploy routes.
	dis := false
	if rec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/certificates", protocol.PatchPluginRequest{Enabled: &dis}, headers); rec.Code != http.StatusOK {
		t.Fatalf("disable certificates plugin failed: %d %s", rec.Code, rec.Body.String())
	}
	for _, rt := range routes {
		rec := doJSONReq(t, srv, rt.method, rt.path, map[string]any{}, headers)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "plugin_disabled") {
			t.Fatalf("expected 403 plugin_disabled for %s %s, got %d: %s", rt.method, rt.path, rec.Code, rec.Body.String())
		}
	}
}

func TestCertificateDeploy_PartialDisconnectProtectionAndObservationPreservation(t *testing.T) {
	srv, store, headers := newCertificatesTestServer(t)
	clock := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	var deployedHosts []string
	srv.SetSSHRunner(func(_ context.Context, _ []byte, _ string, args ...string) ([]byte, error) {
		for _, a := range args {
			if strings.Contains(a, "@") {
				deployedHosts = append(deployedHosts, a)
			}
		}
		return []byte("ok"), nil
	})

	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"multi.test": "zone-multi-1"})
	cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "site.multi.test")

	// Register two hosts: host-disc goes disconnected after clock advances, host-ok reports fresh probe.
	_ = registerTestHostWithProbe(t, srv, store, headers, "host-disc", "tokyo-db-01", "203.0.113.21", "root", clock, true)
	okReg := registerTestHostWithProbe(t, srv, store, headers, "host-ok", "hk-edge-01", "203.0.113.22", "root", clock, true)

	// Add targets for BOTH hosts.
	createTarget := func(hostID, name string) string {
		rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
			Name:       name,
			TargetType: protocol.CertDeployTargetTypeManagedHostFile,
			HostID:     hostID,
			Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
				CertPath:     "/etc/nginx/ssl/site.multi.test/fullchain.pem",
				KeyPath:      "/etc/nginx/ssl/site.multi.test/privkey.pem",
				ReloadAction: protocol.CertHostReloadNone,
			}),
		}, headers)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create target %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		var resp protocol.CertificateDeployTargetMutationResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		return resp.Target.ID
	}
	discTargetID := createTarget("host-disc", "Disconnected Tokyo")
	okTargetID := createTarget("host-ok", "Online HK")

	// Advance clock past disconnect threshold (180s) for host-disc, while keeping host-ok fresh!
	clock = clock.Add(5 * time.Minute)
	sendTestProbeReport(t, srv, okReg, "fresh-ok-digest", 11)

	// Manual deploy without confirmation -> 400 blocked.
	noConf := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: false,
		Actor:           "ops-admin",
	}, headers)
	if noConf.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 batch deploy without confirmation, got %d: %s", noConf.Code, noConf.Body.String())
	}

	// Single-target manual deploy to disconnected host -> 409 Conflict + blocked audit + blocked_disconnected status!
	singleDisc := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+discTargetID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "ops-admin",
	}, headers)
	if singleDisc.Code != http.StatusConflict {
		t.Fatalf("expected 409 single deploy to disconnected host, got %d: %s", singleDisc.Code, singleDisc.Body.String())
	}
	var singleDiscResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(singleDisc.Body.Bytes(), &singleDiscResp)
	if singleDiscResp.OK || singleDiscResp.BlockedCount != 1 || singleDiscResp.Target == nil || singleDiscResp.Target.Status != protocol.CertDeployTargetStatusBlockedDisconnected {
		t.Fatalf("unexpected single disconnected deploy response: %+v", singleDiscResp)
	}

	// Batch deploy to both targets: disconnected target is blocked (and NEVER dialed via SSH),
	// while online target succeeds and gets synced fingerprint!
	deployedHosts = nil
	batchRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "ops-admin",
	}, headers)
	if batchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for partial batch deploy, got %d: %s", batchRec.Code, batchRec.Body.String())
	}
	var batchResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(batchRec.Body.Bytes(), &batchResp)
	if batchResp.OK || batchResp.TotalTargets != 2 || batchResp.SucceededCount != 1 || batchResp.BlockedCount != 1 {
		t.Fatalf("expected partial batch deploy (1 ok, 1 blocked), got %+v", batchResp)
	}
	for _, h := range deployedHosts {
		if strings.Contains(h, "203.0.113.21") {
			t.Fatalf("disconnect write protection violated: dialed disconnected host %s", h)
		}
	}

	// Verify stored states: discTargetID = blocked_disconnected, okTargetID = synced with matching cert fingerprint.
	discRec, err := store.GetCertificateDeployTarget(context.Background(), cert.ID, discTargetID)
	if err != nil || discRec.Status != protocol.CertDeployTargetStatusBlockedDisconnected || discRec.LastDeployedFingerprint != "" {
		t.Fatalf("unexpected disconnected target state: %+v err=%v", discRec, err)
	}
	okRec, err := store.GetCertificateDeployTarget(context.Background(), cert.ID, okTargetID)
	if err != nil || okRec.Status != protocol.CertDeployTargetStatusSynced || okRec.LastDeployedFingerprint != cert.CertFingerprint {
		t.Fatalf("unexpected online target state: %+v err=%v", okRec, err)
	}

	// Verify blocked audit entry recorded for disconnected host & ZERO private key leakage anywhere.
	audits, err := store.ListAuditLogs(context.Background(), "host-disc", 20)
	if err != nil {
		t.Fatalf("list audits: %v", err)
	}
	foundBlockedAudit := false
	for _, a := range audits {
		if a.Action == "certificate_deploy" && a.Result == protocol.AuditResultBlocked {
			foundBlockedAudit = true
		}
		if strings.Contains(a.Detail, "PRIVATE KEY") {
			t.Fatalf("private key leaked into audit log: %s", a.Detail)
		}
	}
	if !foundBlockedAudit {
		t.Fatalf("expected blocked audit log for host-disc, got %+v", audits)
	}

	// Verify probe read-only Nginx TLS observation on host-ok was NOT overwritten (still 11 days left!).
	hostDetail, err := store.GetHostDetail(context.Background(), "host-ok", clock, 10)
	if err != nil || len(hostDetail.NginxSites) != 1 || hostDetail.NginxSites[0].TLSDaysLeft == nil || *hostDetail.NginxSites[0].TLSDaysLeft != 11 {
		t.Fatalf("probe read-only Nginx TLS observation was mutated! got %+v err=%v", hostDetail, err)
	}
}

func TestManagedHostFile_PathValidationAndSymlinkEscapeGuardrails(t *testing.T) {
	srv, store, headers := newCertificatesTestServer(t)
	clock := time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"paths.test": "zone-paths-1"})
	cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "app.paths.test")
	_ = registerTestHostWithProbe(t, srv, store, headers, "host-local", "local-node", "127.0.0.1", "root", clock, true)

	// 1. Reject every invalid / dangerous path & same-path conflict at config save time.
	badConfigs := []struct {
		name string
		cfg  protocol.ManagedHostFileTargetConfig
	}{
		{"empty certPath", protocol.ManagedHostFileTargetConfig{CertPath: "", KeyPath: "/etc/ssl/a.key", ReloadAction: "none"}},
		{"empty keyPath", protocol.ManagedHostFileTargetConfig{CertPath: "/etc/ssl/a.pem", KeyPath: "", ReloadAction: "none"}},
		{"relative path", protocol.ManagedHostFileTargetConfig{CertPath: "etc/ssl/a.pem", KeyPath: "/etc/ssl/a.key", ReloadAction: "none"}},
		{"nul byte", protocol.ManagedHostFileTargetConfig{CertPath: "/etc/ssl/a\x00.pem", KeyPath: "/etc/ssl/a.key", ReloadAction: "none"}},
		{"dotdot traversal", protocol.ManagedHostFileTargetConfig{CertPath: "/etc/nginx/ssl/../systemd/a.pem", KeyPath: "/etc/ssl/a.key", ReloadAction: "none"}},
		{"non-canonical double slash", protocol.ManagedHostFileTargetConfig{CertPath: "/etc/ssl//a.pem", KeyPath: "/etc/ssl/a.key", ReloadAction: "none"}},
		{"same certPath and keyPath", protocol.ManagedHostFileTargetConfig{CertPath: "/etc/ssl/same.pem", KeyPath: "/etc/ssl/same.pem", ReloadAction: "none"}},
		{"/proc prefix", protocol.ManagedHostFileTargetConfig{CertPath: "/proc/self/environ", KeyPath: "/etc/ssl/a.key", ReloadAction: "none"}},
		{"/sys prefix", protocol.ManagedHostFileTargetConfig{CertPath: "/sys/kernel/cert.pem", KeyPath: "/etc/ssl/a.key", ReloadAction: "none"}},
		{"/dev prefix", protocol.ManagedHostFileTargetConfig{CertPath: "/dev/null", KeyPath: "/etc/ssl/a.key", ReloadAction: "none"}},
		{"/boot prefix", protocol.ManagedHostFileTargetConfig{CertPath: "/boot/cert.pem", KeyPath: "/etc/ssl/a.key", ReloadAction: "none"}},
		{"/etc/systemd prefix", protocol.ManagedHostFileTargetConfig{CertPath: "/etc/systemd/system/nginx.service", KeyPath: "/etc/ssl/a.key", ReloadAction: "none"}},
		{"/lib/systemd prefix", protocol.ManagedHostFileTargetConfig{CertPath: "/etc/ssl/a.pem", KeyPath: "/lib/systemd/system/x.service", ReloadAction: "none"}},
		{"/usr/lib/systemd prefix", protocol.ManagedHostFileTargetConfig{CertPath: "/etc/ssl/a.pem", KeyPath: "/usr/lib/systemd/system/x.service", ReloadAction: "none"}},
		{"/etc/pam.d prefix", protocol.ManagedHostFileTargetConfig{CertPath: "/etc/pam.d/common-auth", KeyPath: "/etc/ssl/a.key", ReloadAction: "none"}},
		{"/etc/sudoers exact", protocol.ManagedHostFileTargetConfig{CertPath: "/etc/sudoers", KeyPath: "/etc/ssl/a.key", ReloadAction: "none"}},
		{"/etc/sudoers.d sub", protocol.ManagedHostFileTargetConfig{CertPath: "/etc/ssl/a.pem", KeyPath: "/etc/sudoers.d/99-ohp", ReloadAction: "none"}},
		{"invalid systemd unit", protocol.ManagedHostFileTargetConfig{CertPath: "/etc/ssl/a.pem", KeyPath: "/etc/ssl/a.key", ReloadAction: "systemd_reload", SystemdUnit: "../evil.service"}},
		{"ohpd.service refused", protocol.ManagedHostFileTargetConfig{CertPath: "/etc/ssl/a.pem", KeyPath: "/etc/ssl/a.key", ReloadAction: "systemd_restart", SystemdUnit: "ohpd.service"}},
		{"invalid docker container", protocol.ManagedHostFileTargetConfig{CertPath: "/etc/ssl/a.pem", KeyPath: "/etc/ssl/a.key", ReloadAction: "docker_restart", DockerContainer: "web;id"}},
		{"empty custom shell", protocol.ManagedHostFileTargetConfig{CertPath: "/etc/ssl/a.pem", KeyPath: "/etc/ssl/a.key", ReloadAction: "custom_shell", CustomShellCommand: "   "}},
	}
	for _, tc := range badConfigs {
		rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
			Name:       tc.name,
			TargetType: protocol.CertDeployTargetTypeManagedHostFile,
			HostID:     "host-local",
			Config:     mustMarshalTargetConfig(t, tc.cfg),
		}, headers)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("case %q: expected 400, got %d: %s", tc.name, rec.Code, rec.Body.String())
		}
	}

	// 2. Real filesystem symlink escape checks via LocalExecutor.
	tmpRoot := t.TempDir()
	backupDir := t.TempDir()
	localExec := NewLocalExecutor()
	localExec.CertBackupDir = backupDir
	localExec.Now = func() time.Time { return clock }
	srv.SetExecutor(localExec)

	// 2a. Directory symlink escaping into /etc/systemd.
	escapeDir := filepath.Join(tmpRoot, "escape-dir")
	if err := os.Symlink("/etc/systemd", escapeDir); err != nil {
		t.Fatalf("create dir symlink: %v", err)
	}
	t1Rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "Dir Symlink Escape",
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     "host-local",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:     filepath.Join(escapeDir, "evil.pem"),
			KeyPath:      filepath.Join(tmpRoot, "ok.key"),
			ReloadAction: protocol.CertHostReloadNone,
		}),
	}, headers)
	if t1Rec.Code != http.StatusCreated {
		t.Fatalf("create dir symlink target: %d %s", t1Rec.Code, t1Rec.Body.String())
	}
	var t1Resp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(t1Rec.Body.Bytes(), &t1Resp)
	dep1 := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+t1Resp.Target.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "sec-test",
	}, headers)
	if dep1.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting dir symlink escape, got %d: %s", dep1.Code, dep1.Body.String())
	}

	// 2b. File symlink pointing directly to /etc/sudoers.
	escapeFile := filepath.Join(tmpRoot, "evil-link.pem")
	if err := os.Symlink("/etc/sudoers", escapeFile); err != nil {
		t.Fatalf("create file symlink: %v", err)
	}
	t2Rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "File Symlink Escape",
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     "host-local",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:     escapeFile,
			KeyPath:      filepath.Join(tmpRoot, "ok2.key"),
			ReloadAction: protocol.CertHostReloadNone,
		}),
	}, headers)
	var t2Resp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(t2Rec.Body.Bytes(), &t2Resp)
	dep2 := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+t2Resp.Target.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "sec-test",
	}, headers)
	if dep2.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting file symlink escape, got %d: %s", dep2.Code, dep2.Body.String())
	}
}

func TestManagedHostFile_LocalExecutorAtomicPermsBackupAndRollbacks(t *testing.T) {
	srv, store, headers := newCertificatesTestServer(t)
	clock := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"local.test": "zone-local-1"})
	cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "edge.local.test")
	_ = registerTestHostWithProbe(t, srv, store, headers, "host-main", "main-node", "127.0.0.1", "root", clock, true)

	certDir := t.TempDir()
	backupDir := t.TempDir()
	certPath := filepath.Join(certDir, "fullchain.pem")
	keyPath := filepath.Join(certDir, "privkey.pem")
	if err := os.WriteFile(certPath, []byte("OLD-FULLCHAIN-PEM\n"), 0o644); err != nil {
		t.Fatalf("seed old cert: %v", err)
	}
	if err := os.WriteFile(keyPath, []byte("OLD-PRIVKEY-PEM\n"), 0o600); err != nil {
		t.Fatalf("seed old key: %v", err)
	}

	var ranCmds []string
	failNginxTest := false
	failDockerNginxTest := false
	localExec := NewLocalExecutor()
	localExec.CertBackupDir = backupDir
	localExec.NginxBinary = "nginx"
	localExec.Now = func() time.Time { return clock }
	localExec.Runner = func(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
		joined := name + " " + strings.Join(args, " ")
		ranCmds = append(ranCmds, joined)
		if name == "nginx" && len(args) == 1 && args[0] == "-t" && failNginxTest {
			return []byte("nginx: [emerg] SSL_CTX_use_certificate failed"), errors.New("exit status 1")
		}
		if name == "docker" && len(args) >= 4 && args[0] == "exec" && args[3] == "-t" && failDockerNginxTest {
			return []byte("container nginx -t syntax error"), errors.New("exit status 1")
		}
		return []byte("ok: " + joined), nil
	}
	srv.SetExecutor(NewRouterExecutor("host-main", localExec, srv.sshExec))

	// 1. nginx_reload failure on `nginx -t` MUST auto-rollback BOTH files to original contents!
	failNginxTest = true
	tgtRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "Main Nginx",
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     "host-main",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:     certPath,
			KeyPath:      keyPath,
			ReloadAction: protocol.CertHostReloadNginx,
		}),
	}, headers)
	if tgtRec.Code != http.StatusCreated {
		t.Fatalf("create local nginx target: %d %s", tgtRec.Code, tgtRec.Body.String())
	}
	var tgtResp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(tgtRec.Body.Bytes(), &tgtResp)
	targetID := tgtResp.Target.ID

	depFail := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+targetID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "local-admin",
	}, headers)
	if depFail.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on nginx -t failure, got %d: %s", depFail.Code, depFail.Body.String())
	}
	var depFailResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(depFail.Body.Bytes(), &depFailResp)
	if depFailResp.OK || len(depFailResp.Results) != 1 || !depFailResp.Results[0].RolledBack {
		t.Fatalf("expected rolledBack=true on nginx -t failure, got %+v", depFailResp)
	}
	gotCert, _ := os.ReadFile(certPath)
	gotKey, _ := os.ReadFile(keyPath)
	if string(gotCert) != "OLD-FULLCHAIN-PEM\n" || string(gotKey) != "OLD-PRIVKEY-PEM\n" {
		t.Fatalf("rollback did not restore original files! cert=%q key=%q", string(gotCert), string(gotKey))
	}

	// 2. nginx_reload succeeds -> verify exact 0644/0600 permissions, real PEM contents, backup files, and nginx commands!
	failNginxTest = false
	ranCmds = nil
	clock = clock.Add(time.Second)
	depOK := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+targetID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "local-admin",
	}, headers)
	if depOK.Code != http.StatusOK {
		t.Fatalf("expected 200 on local nginx deploy, got %d: %s", depOK.Code, depOK.Body.String())
	}

	certInfo, err := os.Stat(certPath)
	if err != nil || certInfo.Mode().Perm() != 0o644 {
		t.Fatalf("expected fullchain.pem mode 0644, got %o (err=%v)", certInfo.Mode().Perm(), err)
	}
	keyInfo, err := os.Stat(keyPath)
	if err != nil || keyInfo.Mode().Perm() != 0o600 {
		t.Fatalf("expected privkey.pem mode 0600, got %o (err=%v)", keyInfo.Mode().Perm(), err)
	}
	newCertBytes, _ := os.ReadFile(certPath)
	newKeyBytes, _ := os.ReadFile(keyPath)
	if !strings.Contains(string(newCertBytes), "BEGIN CERTIFICATE") || !strings.Contains(string(newKeyBytes), "PRIVATE KEY") {
		t.Fatalf("expected real PEM files on disk")
	}
	if len(ranCmds) != 2 || ranCmds[0] != "nginx -t" || ranCmds[1] != "nginx -s reload" {
		t.Fatalf("expected [nginx -t, nginx -s reload], got %v", ranCmds)
	}
	// Verify backups exist in backupDir with original content & 0600 key backup permission.
	bakEntries, err := os.ReadDir(backupDir)
	if err != nil || len(bakEntries) < 2 {
		t.Fatalf("expected backup files in %s, got %v (err=%v)", backupDir, bakEntries, err)
	}
	foundKeyBak := false
	for _, ent := range bakEntries {
		if strings.HasSuffix(ent.Name(), ".privkey.pem.bak") {
			foundKeyBak = true
			info, _ := ent.Info()
			if info.Mode().Perm() != 0o600 {
				t.Fatalf("expected key backup mode 0600, got %o", info.Mode().Perm())
			}
		}
	}
	if !foundKeyBak {
		t.Fatalf("expected privkey backup in %s", backupDir)
	}

	// 3. docker_nginx_reload failure auto-rolls back both files!
	// Write sentinel files first so we can verify rollback restores them.
	_ = os.WriteFile(certPath, []byte("PRE-DOCKER-CERT\n"), 0o644)
	_ = os.WriteFile(keyPath, []byte("PRE-DOCKER-KEY\n"), 0o600)
	updDocker := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/"+cert.ID+"/targets/"+targetID, protocol.UpsertCertificateDeployTargetRequest{
		Name:       "Docker Edge Nginx",
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     "host-main",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:        certPath,
			KeyPath:         keyPath,
			ReloadAction:    protocol.CertHostReloadDockerNginxReload,
			DockerContainer: "edge-nginx",
		}),
	}, headers)
	if updDocker.Code != http.StatusOK {
		t.Fatalf("update target to docker_nginx_reload: %d %s", updDocker.Code, updDocker.Body.String())
	}
	failDockerNginxTest = true
	ranCmds = nil
	clock = clock.Add(time.Second)
	depDockerFail := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+targetID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "local-admin",
	}, headers)
	if depDockerFail.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on docker_nginx_reload failure, got %d: %s", depDockerFail.Code, depDockerFail.Body.String())
	}
	afterCert, _ := os.ReadFile(certPath)
	afterKey, _ := os.ReadFile(keyPath)
	if string(afterCert) != "PRE-DOCKER-CERT\n" || string(afterKey) != "PRE-DOCKER-KEY\n" {
		t.Fatalf("docker_nginx_reload rollback failed: cert=%q key=%q", string(afterCert), string(afterKey))
	}
}

func TestManagedHostFile_SSHWhitelistReloadsAndDisableLocalExec(t *testing.T) {
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.AdminKey = testCertAdminKey
	cfg.SecretKeyHex = testPluginSecretKeyHex
	cfg.DisableLocalExec = true // Simulate OHP_LOCAL_HOST_ID=none!
	srv := NewServer(cfg, store)
	clock := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })
	headers := map[string]string{HeaderAdminKey: testCertAdminKey}
	if err := srv.SyncRegisteredPlugins(context.Background()); err != nil {
		t.Fatalf("sync plugins: %v", err)
	}

	type sshCall struct {
		stdin     string
		args      []string
		remoteCmd string
	}
	var calls []sshCall
	var failPattern string
	srv.SetSSHRunner(func(_ context.Context, stdin []byte, _ string, args ...string) ([]byte, error) {
		remoteCmd := ""
		if len(args) > 0 {
			remoteCmd = args[len(args)-1]
		}
		calls = append(calls, sshCall{
			stdin:     string(stdin),
			args:      append([]string{}, args...),
			remoteCmd: remoteCmd,
		})
		if failPattern != "" && strings.Contains(remoteCmd, failPattern) {
			return []byte("simulated remote reload error"), errors.New("exit status 1")
		}
		return []byte("remote ok"), nil
	})

	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"ssh.test": "zone-ssh-1"})
	cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "edge.ssh.test")
	// Even with ID = DefaultLocalHostID, DisableLocalExec=true MUST route to SSHExecutor!
	_ = registerTestHostWithProbe(t, srv, store, headers, DefaultLocalHostID, "remote-main", "203.0.113.40", "ops", clock, true)

	// 1. systemd_reload via SSH (validates unit name, sends PEM only via stdin, explicit chmod 0644/0600, atomic mv, symlink check).
	rec1 := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "SSH Systemd Caddy",
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     DefaultLocalHostID,
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:     "/etc/caddy/certs/edge.ssh.test.crt",
			KeyPath:      "/etc/caddy/certs/edge.ssh.test.key",
			ReloadAction: protocol.CertHostReloadSystemdReload,
			SystemdUnit:  "caddy.service",
		}),
	}, headers)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("create ssh systemd target: %d %s", rec1.Code, rec1.Body.String())
	}
	var resp1 protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(rec1.Body.Bytes(), &resp1)

	calls = nil
	dep1 := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+resp1.Target.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "ssh-admin",
	}, headers)
	if dep1.Code != http.StatusOK {
		t.Fatalf("ssh systemd deploy failed: %d %s", dep1.Code, dep1.Body.String())
	}
	if len(calls) != 3 {
		t.Fatalf("expected 3 SSH calls (cert, key, systemctl reload), got %d", len(calls))
	}
	if !strings.Contains(calls[0].stdin, "BEGIN CERTIFICATE") || !strings.Contains(calls[0].remoteCmd, "chmod 0644") || !strings.Contains(calls[0].remoteCmd, "_check_safe") || !strings.Contains(calls[0].remoteCmd, "mv -f") {
		t.Fatalf("unexpected cert write SSH call: %+v", calls[0])
	}
	if !strings.Contains(calls[1].stdin, "PRIVATE KEY") || strings.Contains(calls[1].remoteCmd, "PRIVATE KEY") || !strings.Contains(calls[1].remoteCmd, "chmod 0600") {
		t.Fatalf("privkey SSH call violated stdin/0600 invariant: %+v", calls[1])
	}
	if !strings.Contains(calls[2].remoteCmd, "systemctl reload 'caddy.service'") {
		t.Fatalf("expected systemctl reload 'caddy.service', got %q", calls[2].remoteCmd)
	}

	// 2. docker_restart + docker_nginx_reload failure rollback over SSH.
	updDocker := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/"+cert.ID+"/targets/"+resp1.Target.ID, protocol.UpsertCertificateDeployTargetRequest{
		Name:       "SSH Docker Nginx",
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     DefaultLocalHostID,
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:        "/etc/nginx/ssl/edge.ssh.test/fullchain.pem",
			KeyPath:         "/etc/nginx/ssl/edge.ssh.test/privkey.pem",
			ReloadAction:    protocol.CertHostReloadDockerNginxReload,
			DockerContainer: "openresty-1",
		}),
	}, headers)
	if updDocker.Code != http.StatusOK {
		t.Fatalf("update to docker_nginx_reload: %d %s", updDocker.Code, updDocker.Body.String())
	}
	calls = nil
	failPattern = "docker exec 'openresty-1' nginx -t"
	depDockerFail := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+resp1.Target.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "ssh-admin",
	}, headers)
	if depDockerFail.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on remote docker_nginx_reload failure, got %d: %s", depDockerFail.Code, depDockerFail.Body.String())
	}
	if len(calls) != 4 || !strings.Contains(calls[2].remoteCmd, "docker exec 'openresty-1' nginx -t") || !strings.Contains(calls[3].remoteCmd, ".fullchain.pem.bak") || !strings.Contains(calls[3].remoteCmd, ".privkey.pem.bak") {
		t.Fatalf("expected remote rollback after docker_nginx_reload failure, calls=%+v", calls)
	}

	// 3. docker_restart success over SSH.
	failPattern = ""
	updRestart := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/"+cert.ID+"/targets/"+resp1.Target.ID, protocol.UpsertCertificateDeployTargetRequest{
		Name:       "SSH Docker Restart",
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     DefaultLocalHostID,
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:        "/etc/nginx/ssl/edge.ssh.test/fullchain.pem",
			KeyPath:         "/etc/nginx/ssl/edge.ssh.test/privkey.pem",
			ReloadAction:    protocol.CertHostReloadDockerRestart,
			DockerContainer: "traefik-edge",
		}),
	}, headers)
	if updRestart.Code != http.StatusOK {
		t.Fatalf("update to docker_restart: %d %s", updRestart.Code, updRestart.Body.String())
	}
	calls = nil
	depRestart := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+resp1.Target.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "ssh-admin",
	}, headers)
	if depRestart.Code != http.StatusOK {
		t.Fatalf("ssh docker_restart failed: %d %s", depRestart.Code, depRestart.Body.String())
	}
	if len(calls) != 3 || !strings.Contains(calls[2].remoteCmd, "docker restart 'traefik-edge'") {
		t.Fatalf("expected docker restart 'traefik-edge', got %+v", calls)
	}
}

func TestManagedHostFile_CustomShellHardGuardrails(t *testing.T) {
	srv, store, headers := newCertificatesTestServer(t)
	clock := time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"shell.test": "zone-shell-1"})
	cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "caddy.shell.test")
	// Non-root sshUser="deploy" to prove NO implicit `sudo -n` is ever added to custom_shell!
	_ = registerTestHostWithProbe(t, srv, store, headers, "host-ssh-nonroot", "caddy-node", "203.0.113.55", "deploy", clock, true)
	_ = registerTestHostWithProbe(t, srv, store, headers, "host-local-shell", "local-shell", "127.0.0.1", "root", clock, true)

	const customCmd = "caddy reload --config /etc/caddy/Caddyfile && echo RELOAD_MARKER_7711"

	// 1. Creating custom_shell target WITHOUT viaConfirmation -> 400 + AuditResultBlocked, NOT saved!
	noConfCreate := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:            "Caddy Custom Shell",
		TargetType:      protocol.CertDeployTargetTypeManagedHostFile,
		HostID:          "host-ssh-nonroot",
		ViaConfirmation: false,
		Actor:           "shell-admin",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:           "/etc/caddy/ssl/fullchain.pem",
			KeyPath:            "/etc/caddy/ssl/privkey.pem",
			ReloadAction:       protocol.CertHostReloadCustomShell,
			CustomShellCommand: customCmd,
		}),
	}, headers)
	if noConfCreate.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 creating custom_shell without confirmation, got %d: %s", noConfCreate.Code, noConfCreate.Body.String())
	}
	savedTargets, _ := store.ListCertificateDeployTargets(context.Background(), cert.ID)
	if len(savedTargets) != 0 {
		t.Fatalf("expected 0 saved targets after unconfirmed custom_shell create, got %d", len(savedTargets))
	}

	// 2. Creating custom_shell WITH viaConfirmation -> 201 + FULL command text recorded in audit_logs!
	confCreate := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:            "Caddy Custom Shell",
		TargetType:      protocol.CertDeployTargetTypeManagedHostFile,
		HostID:          "host-ssh-nonroot",
		ViaConfirmation: true,
		Actor:           "shell-admin",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:           "/etc/caddy/ssl/fullchain.pem",
			KeyPath:            "/etc/caddy/ssl/privkey.pem",
			ReloadAction:       protocol.CertHostReloadCustomShell,
			CustomShellCommand: customCmd,
		}),
	}, headers)
	if confCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating custom_shell with confirmation, got %d: %s", confCreate.Code, confCreate.Body.String())
	}
	var createResp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(confCreate.Body.Bytes(), &createResp)
	if createResp.AuditLog == nil || !strings.Contains(createResp.AuditLog.Detail, customCmd) || !createResp.AuditLog.ViaConfirmation {
		t.Fatalf("expected full customShellCommand in confirmed audit log, got %+v", createResp.AuditLog)
	}
	sshTargetID := createResp.Target.ID

	// 2b. Updating custom_shell target WITHOUT viaConfirmation -> 400 rejected!
	noConfUpdate := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/"+cert.ID+"/targets/"+sshTargetID, protocol.UpsertCertificateDeployTargetRequest{
		Name:            "Caddy Custom Shell Updated",
		TargetType:      protocol.CertDeployTargetTypeManagedHostFile,
		HostID:          "host-ssh-nonroot",
		ViaConfirmation: false,
		Actor:           "shell-admin",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:           "/etc/caddy/ssl/fullchain.pem",
			KeyPath:            "/etc/caddy/ssl/privkey.pem",
			ReloadAction:       protocol.CertHostReloadCustomShell,
			CustomShellCommand: customCmd + " --force",
		}),
	}, headers)
	if noConfUpdate.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 updating custom_shell without confirmation, got %d: %s", noConfUpdate.Code, noConfUpdate.Body.String())
	}

	// 3. Execute custom_shell on non-root sshUser="deploy":
	//    - MUST run `sh -c '<cmd>'` with ZERO `sudo -n` or `sudo`!
	//    - MUST truncate >8KB output to MaxCommandOutputBytes!
	//    - MUST scrub any echoed private key lines!
	var customSSHArgs []string
	var customRemoteCmd string
	var hugeOutputMode bool
	var hangTimeoutMode bool
	srv.sshExec.CustomShellTimeout = 40 * time.Millisecond
	srv.SetSSHRunner(func(ctx context.Context, _ []byte, _ string, args ...string) ([]byte, error) {
		remoteCmd := args[len(args)-1]
		if strings.Contains(remoteCmd, "sh -c "+ShellQuote(customCmd)) {
			customSSHArgs = append([]string{}, args...)
			customRemoteCmd = remoteCmd
			if hangTimeoutMode {
				<-ctx.Done()
				return []byte("partial before timeout"), ctx.Err()
			}
			if hugeOutputMode {
				return []byte(strings.Repeat("A", MaxCommandOutputBytes+4096)), nil
			}
		}
		return []byte("ok"), nil
	})

	hugeOutputMode = true
	depHuge := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+sshTargetID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "shell-admin",
	}, headers)
	if depHuge.Code != http.StatusOK {
		t.Fatalf("expected 200 on ssh custom_shell deploy, got %d: %s", depHuge.Code, depHuge.Body.String())
	}
	if strings.Contains(customRemoteCmd, "sudo") {
		t.Fatalf("security invariant violation: custom_shell for non-root sshUser MUST NOT contain sudo, got %q", customRemoteCmd)
	}
	if !strings.Contains(customRemoteCmd, "sh -c "+ShellQuote(customCmd)) || !strings.Contains(customRemoteCmd, "timeout ") {
		t.Fatalf("expected remote timeout + sh -c <quoted cmd>, got %q", customRemoteCmd)
	}
	foundDeployUser := false
	for _, a := range customSSHArgs {
		if a == "deploy@203.0.113.55" {
			foundDeployUser = true
		}
	}
	if !foundDeployUser {
		t.Fatalf("expected SSH target deploy@203.0.113.55, got %v", customSSHArgs)
	}
	var depHugeResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(depHuge.Body.Bytes(), &depHugeResp)
	if depHugeResp.Run == nil || !strings.Contains(depHugeResp.Run.Output, "output truncated") || len(depHugeResp.Run.Output) > MaxCommandOutputBytes+64 {
		t.Fatalf("expected 8KB output truncation on custom_shell, len=%d", len(depHugeResp.Run.Output))
	}

	// 4. Timeout enforcement: custom_shell exceeds CustomShellTimeout -> fails with timeout & rolls back!
	hugeOutputMode = false
	hangTimeoutMode = true
	depTimeout := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+sshTargetID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "shell-admin",
	}, headers)
	if depTimeout.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on custom_shell timeout, got %d: %s", depTimeout.Code, depTimeout.Body.String())
	}
	var depTimeoutResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(depTimeout.Body.Bytes(), &depTimeoutResp)
	if depTimeoutResp.OK || len(depTimeoutResp.Results) != 1 || !depTimeoutResp.Results[0].RolledBack || !strings.Contains(depTimeoutResp.Message, "timed out") {
		t.Fatalf("expected timeout failure with auto-rollback, got %+v", depTimeoutResp)
	}

	// 5. Real disk test via LocalExecutor for custom_shell non-zero exit:
	//    5a. Default (rollbackOnFailure omitted/true) -> restores original files on disk!
	//    5b. Explicit rollbackOnFailure=false -> preserves NEW cert & key on disk while marking target failed!
	certDir := t.TempDir()
	backupDir := t.TempDir()
	certPath := filepath.Join(certDir, "fullchain.pem")
	keyPath := filepath.Join(certDir, "privkey.pem")
	_ = os.WriteFile(certPath, []byte("ORIG-SHELL-CERT\n"), 0o644)
	_ = os.WriteFile(keyPath, []byte("ORIG-SHELL-KEY\n"), 0o600)

	localExec := NewLocalExecutor()
	localExec.CertBackupDir = backupDir
	localExec.Now = func() time.Time { return clock }
	localExec.Runner = func(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
		if name == "sh" && len(args) == 2 && args[0] == "-c" {
			return []byte("custom reload exited 42"), errors.New("exit status 42")
		}
		return []byte("ok"), nil
	}
	srv.SetExecutor(NewRouterExecutor("host-local-shell", localExec, srv.sshExec))

	// 5a: Default rollbackOnFailure (true) -> restores ORIG files.
	locTgtRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:            "Local Shell Default Rollback",
		TargetType:      protocol.CertDeployTargetTypeManagedHostFile,
		HostID:          "host-local-shell",
		ViaConfirmation: true,
		Actor:           "shell-admin",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:           certPath,
			KeyPath:            keyPath,
			ReloadAction:       protocol.CertHostReloadCustomShell,
			CustomShellCommand: "exit 42",
		}),
	}, headers)
	if locTgtRec.Code != http.StatusCreated {
		t.Fatalf("create local shell target: %d %s", locTgtRec.Code, locTgtRec.Body.String())
	}
	var locTgtResp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(locTgtRec.Body.Bytes(), &locTgtResp)
	locTargetID := locTgtResp.Target.ID

	depRb := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+locTargetID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "shell-admin",
	}, headers)
	if depRb.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on failing custom_shell, got %d: %s", depRb.Code, depRb.Body.String())
	}
	var depRbResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(depRb.Body.Bytes(), &depRbResp)
	if !depRbResp.Results[0].RolledBack {
		t.Fatalf("expected default rollbackOnFailure=true to roll back, got %+v", depRbResp.Results[0])
	}
	cBytes, _ := os.ReadFile(certPath)
	kBytes, _ := os.ReadFile(keyPath)
	if string(cBytes) != "ORIG-SHELL-CERT\n" || string(kBytes) != "ORIG-SHELL-KEY\n" {
		t.Fatalf("expected original files restored after default rollback, got cert=%q key=%q", string(cBytes), string(kBytes))
	}

	// 5b: Opt-out rollbackOnFailure=false -> preserves NEW PEM files on disk & marks target failed!
	updNoRb := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/"+cert.ID+"/targets/"+locTargetID, protocol.UpsertCertificateDeployTargetRequest{
		Name:            "Local Shell No Rollback",
		TargetType:      protocol.CertDeployTargetTypeManagedHostFile,
		HostID:          "host-local-shell",
		ViaConfirmation: true,
		Actor:           "shell-admin",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:           certPath,
			KeyPath:            keyPath,
			ReloadAction:       protocol.CertHostReloadCustomShell,
			CustomShellCommand: "exit 42",
			RollbackOnFailure:  ptrBool(false),
		}),
	}, headers)
	if updNoRb.Code != http.StatusOK {
		t.Fatalf("update local shell target with rollbackOnFailure=false: %d %s", updNoRb.Code, updNoRb.Body.String())
	}
	clock = clock.Add(time.Second)
	depNoRb := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+locTargetID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "shell-admin",
	}, headers)
	if depNoRb.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on failing custom_shell (no rollback), got %d: %s", depNoRb.Code, depNoRb.Body.String())
	}
	var depNoRbResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(depNoRb.Body.Bytes(), &depNoRbResp)
	if depNoRbResp.Results[0].RolledBack || depNoRbResp.Target == nil || depNoRbResp.Target.Status != protocol.CertDeployTargetStatusFailed {
		t.Fatalf("expected rolledBack=false & status=failed, got %+v", depNoRbResp)
	}
	cAfter, _ := os.ReadFile(certPath)
	kAfter, _ := os.ReadFile(keyPath)
	if !strings.Contains(string(cAfter), "BEGIN CERTIFICATE") || !strings.Contains(string(kAfter), "PRIVATE KEY") {
		t.Fatalf("expected newly deployed PEM files preserved when rollbackOnFailure=false, got cert=%q key=%q", string(cAfter), string(kAfter))
	}
}

func TestCertificateDeploy_ConcurrencyLockAndSystemRenewerEntrypoint(t *testing.T) {
	srv, store, headers := newCertificatesTestServer(t)
	clock := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })
	srv.SetSSHRunner(func(_ context.Context, _ []byte, _ string, _ ...string) ([]byte, error) {
		return []byte("ok"), nil
	})

	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"auto.test": "zone-auto-1"})
	cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "api.auto.test")
	_ = registerTestHostWithProbe(t, srv, store, headers, "host-auto-1", "auto-edge", "203.0.113.60", "root", clock, true)

	rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "Auto Edge Nginx",
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     "host-auto-1",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:     "/etc/nginx/ssl/api.auto.test/fullchain.pem",
			KeyPath:      "/etc/nginx/ssl/api.auto.test/privkey.pem",
			ReloadAction: protocol.CertHostReloadNone,
		}),
	}, headers)
	var createResp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &createResp)
	targetID := createResp.Target.ID

	// 1. Concurrency mutex: holding per-cert lock blocks concurrent target mutations & deploys with 409!
	release, ok := srv.tryAcquireCertLock(cert.ID)
	if !ok {
		t.Fatal("failed to acquire test lock")
	}
	if r := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/deploy", protocol.DeployCertificateRequest{ViaConfirmation: true}, headers); r.Code != http.StatusConflict {
		t.Fatalf("expected 409 on concurrent deploy, got %d", r.Code)
	}
	if r := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/"+cert.ID+"/targets/"+targetID, protocol.UpsertCertificateDeployTargetRequest{Name: "Busy"}, headers); r.Code != http.StatusConflict {
		t.Fatalf("expected 409 on concurrent target PUT, got %d", r.Code)
	}
	if r := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/"+cert.ID+"/targets/"+targetID, protocol.DeleteCertificateDeployTargetRequest{ViaConfirmation: true}, headers); r.Code != http.StatusConflict {
		t.Fatalf("expected 409 on concurrent target DELETE, got %d", r.Code)
	}
	release()

	// 2. Reusable automated catchup_deploy entrypoint (for background renewer & reconnect catchup).
	resp, code, err := srv.DeployCertificateTargets(context.Background(), cert.ID, []string{targetID}, CertDeployOptions{
		Action:          protocol.CertRunActionCatchupDeploy,
		TriggerSource:   "system:cert-renewer",
		Actor:           "system:cert-renewer",
		ViaConfirmation: false,
	})
	if err != nil || code != http.StatusOK || !resp.OK || resp.Run == nil {
		t.Fatalf("automated catchup_deploy failed: code=%d err=%v resp=%+v", code, err, resp)
	}
	if resp.Run.Action != protocol.CertRunActionCatchupDeploy || resp.Run.Actor != "system:cert-renewer" || resp.Run.TargetID != targetID {
		t.Fatalf("unexpected catchup run metadata: %+v", resp.Run)
	}
	if resp.AuditLog == nil || resp.AuditLog.Actor != "system:cert-renewer" || resp.AuditLog.Action != "certificate_catchup_deploy" {
		t.Fatalf("unexpected catchup audit log: %+v", resp.AuditLog)
	}
}

func TestManagedHostFile_SSHKeyWriteFailureRollbackPreservesKeyPath(t *testing.T) {
	srv, store, headers := newCertificatesTestServer(t)
	clock := time.Date(2026, 12, 7, 15, 30, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	type sshCall struct {
		stdin     string
		remoteCmd string
	}
	var calls []sshCall
	srv.SetSSHRunner(func(_ context.Context, stdin []byte, _ string, args ...string) ([]byte, error) {
		remoteCmd := args[len(args)-1]
		calls = append(calls, sshCall{stdin: string(stdin), remoteCmd: remoteCmd})
		// Simulate keyWriteCmd failing before creating keyBackupPath (e.g. symlink check or sudo error).
		if strings.Contains(string(stdin), "PRIVATE KEY") {
			return []byte("symlink escape to forbidden path rejected"), errors.New("exit status 1")
		}
		return []byte("ok"), nil
	})

	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"keyfail.test": "zone-kf-1"})
	cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "app.keyfail.test")
	_ = registerTestHostWithProbe(t, srv, store, headers, "host-kf-1", "kf-edge", "203.0.113.88", "ops", clock, true)

	const certPath = "/etc/nginx/ssl/app.keyfail.test/fullchain.pem"
	const keyPath = "/etc/nginx/ssl/app.keyfail.test/privkey.pem"
	rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "SSH KeyFail Edge",
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     "host-kf-1",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:     certPath,
			KeyPath:      keyPath,
			ReloadAction: protocol.CertHostReloadNginx,
		}),
	}, headers)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create target failed: %d %s", rec.Code, rec.Body.String())
	}
	var createResp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &createResp)

	calls = nil
	depRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+createResp.Target.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "ssh-admin",
	}, headers)
	if depRec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on keyWriteCmd failure, got %d: %s", depRec.Code, depRec.Body.String())
	}

	// Expected calls: [0] certWriteCmd (ok), [1] keyWriteCmd (failed), [2] rollbackRemote(keyWritten=false).
	if len(calls) != 3 {
		t.Fatalf("expected 3 SSH calls (cert write, failed key write, rollback), got %d: %+v", len(calls), calls)
	}
	rbCmd := calls[2].remoteCmd
	// Rollback MUST restore certPath from certBackupPath, clean up temp files,
	// and MUST NEVER run `rm -f` on keyPath when keyWriteCmd did not complete!
	if !strings.Contains(rbCmd, ".fullchain.pem.bak") {
		t.Fatalf("expected rollback to restore certPath from backup, got: %s", rbCmd)
	}
	if strings.Contains(rbCmd, "rm -f "+ShellQuote(keyPath)) {
		t.Fatalf("regression: rollback MUST NOT rm -f pre-existing keyPath when keyWriteCmd failed before completion! got: %s", rbCmd)
	}
	if !strings.Contains(rbCmd, keyPath+".ohpd-tmp-") {
		t.Fatalf("expected rollback to clean up keyTmpPath, got: %s", rbCmd)
	}
}

func TestCertificateBatchDeploy_DistinguishesDisconnectedAndPluginDisabledMessages(t *testing.T) {
	srv, store, headers := newCertificatesTestServer(t)
	clock := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"batchmsg.test": "zone-bm-1"})

	hostOnlineA := registerTestHostWithProbe(t, srv, store, headers, "host-bm-on-a", "Online A", "203.0.113.91", "root", clock, true)
	hostOnlineB := registerTestHostWithProbe(t, srv, store, headers, "host-bm-on-b", "Online B", "203.0.113.92", "root", clock, true)
	_ = registerTestHostWithProbe(t, srv, store, headers, "host-bm-disc-a", "Disc A", "203.0.113.93", "root", clock, true)
	_ = registerTestHostWithProbe(t, srv, store, headers, "host-bm-disc-b", "Disc B", "203.0.113.94", "root", clock, true)

	// Advance 5m and refresh only Online A & Online B so Disc A & Disc B are disconnected.
	clock = clock.Add(5 * time.Minute)
	sendTestProbeReport(t, srv, hostOnlineA, "bm-on-a-2", 40)
	sendTestProbeReport(t, srv, hostOnlineB, "bm-on-b-2", 40)

	// Case 1: All batch targets blocked by disabled bt-panel plugin (bt-panel defaults to disabled).
	certPluginDis := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "plugindis.batchmsg.test")
	for _, tc := range []struct {
		hostID, name, site string
	}{
		{hostOnlineA.HostID, "BT Site A", "a.batchmsg.test"},
		{hostOnlineB.HostID, "BT Site B", "b.batchmsg.test"},
	} {
		rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certPluginDis.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
			Name:       tc.name,
			TargetType: protocol.CertDeployTargetTypeBtPanelSite,
			HostID:     tc.hostID,
			Config: mustMarshalTargetConfig(t, protocol.BtPanelSiteTargetConfig{
				SiteName: tc.site,
				SiteType: protocol.BtSiteTypeClassic,
			}),
		}, headers)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create bt target %s failed: %d %s", tc.name, rec.Code, rec.Body.String())
		}
	}

	btBatch := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certPluginDis.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "batch-admin",
	}, headers)
	if btBatch.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for all-plugin-disabled batch deploy, got %d: %s", btBatch.Code, btBatch.Body.String())
	}
	var btResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(btBatch.Body.Bytes(), &btResp)
	if btResp.BlockedCount != 2 || btResp.Error != "plugin_disabled" || btResp.PluginID != btPluginID {
		t.Fatalf("unexpected plugin-disabled batch response: %+v", btResp)
	}
	if !strings.Contains(btResp.Message, "插件停用已拦截") {
		t.Fatalf("expected plugin-disabled batch message to mention 插件停用已拦截, got %q", btResp.Message)
	}
	if strings.Contains(btResp.Message, "已标记待补发") {
		t.Fatalf("plugin-disabled batch message must NOT falsely claim 已标记待补发, got %q", btResp.Message)
	}
	for _, item := range btResp.Results {
		if item.Status != protocol.CertDeployTargetStatusFailed {
			t.Fatalf("expected plugin-disabled target status=failed, got %+v", item)
		}
	}

	// Case 2: All batch targets blocked by disconnected hosts -> 已标记待补发 (not 插件停用已拦截).
	certDisc := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "disc.batchmsg.test")
	for _, hostID := range []string{"host-bm-disc-a", "host-bm-disc-b"} {
		rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certDisc.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
			Name:       "File " + hostID,
			TargetType: protocol.CertDeployTargetTypeManagedHostFile,
			HostID:     hostID,
			Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
				CertPath:     "/etc/nginx/ssl/disc/fullchain.pem",
				KeyPath:      "/etc/nginx/ssl/disc/privkey.pem",
				ReloadAction: protocol.CertHostReloadNone,
			}),
		}, headers)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create disc target %s failed: %d %s", hostID, rec.Code, rec.Body.String())
		}
	}
	discBatch := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certDisc.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "batch-admin",
	}, headers)
	if discBatch.Code != http.StatusConflict {
		t.Fatalf("expected 409 for all-disconnected batch deploy, got %d: %s", discBatch.Code, discBatch.Body.String())
	}
	var discResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(discBatch.Body.Bytes(), &discResp)
	if !strings.Contains(discResp.Message, "已标记待补发") || strings.Contains(discResp.Message, "插件停用") {
		t.Fatalf("expected disconnected batch message to mention 已标记待补发 only, got %q", discResp.Message)
	}

	// Case 3: Mixed batch (1 disconnected target + 1 plugin-disabled target) -> distinguishes both.
	certMixed := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "mixed.batchmsg.test")
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certMixed.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "Mixed Disc Target",
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     "host-bm-disc-a",
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:     "/etc/nginx/ssl/mixed/fullchain.pem",
			KeyPath:      "/etc/nginx/ssl/mixed/privkey.pem",
			ReloadAction: protocol.CertHostReloadNone,
		}),
	}, headers)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certMixed.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "Mixed BT Target",
		TargetType: protocol.CertDeployTargetTypeBtPanelSite,
		HostID:     hostOnlineA.HostID,
		Config: mustMarshalTargetConfig(t, protocol.BtPanelSiteTargetConfig{
			SiteName: "mixed.batchmsg.test",
			SiteType: protocol.BtSiteTypeClassic,
		}),
	}, headers)
	mixedBatch := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certMixed.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "batch-admin",
	}, headers)
	var mixedResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(mixedBatch.Body.Bytes(), &mixedResp)
	if mixedResp.BlockedCount != 2 {
		t.Fatalf("expected mixed blockedCount=2, got %+v", mixedResp)
	}
	if !strings.Contains(mixedResp.Message, "已标记待补发") || !strings.Contains(mixedResp.Message, "插件停用已拦截") {
		t.Fatalf("expected mixed batch message to distinguish disconnected (已标记待补发) and plugin-disabled (插件停用已拦截), got %q", mixedResp.Message)
	}
}

// Sanity-check unused import guard if needed.
var _ = errors.New
