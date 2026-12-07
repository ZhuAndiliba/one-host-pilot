package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"one-host-pilot/backend/internal/db"
	"one-host-pilot/backend/internal/protocol"
)

type schedulerTestHarness struct {
	srv     *Server
	store   Store
	headers map[string]string
	ca      *mockACMEServer
	dnsSrv  *mockMultiDNSHTTPServer

	clockMu sync.Mutex
	clock   time.Time

	sshMu       sync.Mutex
	sshCommands []string
}

func newSchedulerTestHarness(t *testing.T, start time.Time) *schedulerTestHarness {
	t.Helper()
	srv, store, headers := newCertificatesTestServer(t)
	h := &schedulerTestHarness{
		srv:     srv,
		store:   store,
		headers: headers,
		ca:      newMockACMEServer(t),
		dnsSrv:  newMockMultiDNSHTTPServer(t, map[string]string{"sched.test": "zone-sched-1"}),
		clock:   start.UTC(),
	}
	srv.SetClock(h.now)
	h.ca.setNowFn(h.now)
	srv.SetACMEHTTPClient(h.ca.httpClient())
	srv.SetDNSProviderFactory(h.dnsSrv.providerFactory())
	srv.SetTXTLookup(func(_ context.Context, host string) ([]string, error) {
		return h.dnsSrv.txtValues(host), nil
	})
	srv.SetSSHRunner(func(_ context.Context, _ []byte, _ string, args ...string) ([]byte, error) {
		h.sshMu.Lock()
		h.sshCommands = append(h.sshCommands, strings.Join(args, " "))
		h.sshMu.Unlock()
		return []byte("ok\n"), nil
	})
	return h
}

func (h *schedulerTestHarness) now() time.Time {
	h.clockMu.Lock()
	defer h.clockMu.Unlock()
	return h.clock
}

func (h *schedulerTestHarness) advance(d time.Duration) time.Time {
	h.clockMu.Lock()
	h.clock = h.clock.Add(d)
	t := h.clock
	h.clockMu.Unlock()
	return t
}

func (h *schedulerTestHarness) sshCount() int {
	h.sshMu.Lock()
	defer h.sshMu.Unlock()
	return len(h.sshCommands)
}

func (h *schedulerTestHarness) seedAccounts(t *testing.T) (acmeID, dnsID string) {
	t.Helper()
	acmeRec := doJSONReq(t, h.srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:         "Scheduler Test CA",
		CAProvider:   protocol.ACMECAProviderCustom,
		DirectoryURL: h.ca.directoryURL(),
		Email:        "sched-test@example.test",
	}, h.headers)
	if acmeRec.Code != http.StatusCreated {
		t.Fatalf("seed acme account failed: %d %s", acmeRec.Code, acmeRec.Body.String())
	}
	var acmeResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)

	dnsRec := doJSONReq(t, h.srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "Scheduler Test CF",
		CloudflareAPIToken: "sched-cf-token-secret-12345",
	}, h.headers)
	if dnsRec.Code != http.StatusCreated {
		t.Fatalf("seed dns account failed: %d %s", dnsRec.Code, dnsRec.Body.String())
	}
	var dnsResp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)
	return acmeResp.Account.ID, dnsResp.Account.ID
}

func (h *schedulerTestHarness) createAndIssueCert(
	t *testing.T,
	acmeID, dnsID, domain string,
	autoRenew bool,
	renewBeforeDays int,
) protocol.ManagedCertificateDTO {
	t.Helper()
	certRec := doJSONReq(t, h.srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
		Name:                domain,
		ACMEAccountID:       acmeID,
		Domains:             []string{domain},
		KeyAlgorithm:        protocol.CertKeyAlgoEC256,
		ValidationMode:      protocol.CertValidationModeDirect,
		DefaultDNSAccountID: dnsID,
		AutoRenew:           ptrBool(autoRenew),
		RenewBeforeDays:     ptrInt(renewBeforeDays),
	}, h.headers)
	if certRec.Code != http.StatusCreated {
		t.Fatalf("create cert %s failed: %d %s", domain, certRec.Code, certRec.Body.String())
	}
	var certResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)

	issueRec := doJSONReq(t, h.srv, http.MethodPost, "/api/v1/certificates/"+certResp.Certificate.ID+"/issue", protocol.IssueManagedCertificateRequest{
		Actor: "admin",
	}, h.headers)
	if issueRec.Code != http.StatusOK {
		t.Fatalf("issue cert %s failed: %d %s", domain, issueRec.Code, issueRec.Body.String())
	}
	var issueResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(issueRec.Body.Bytes(), &issueResp)
	return *issueResp.Certificate
}

func (h *schedulerTestHarness) addHostFileTarget(
	t *testing.T,
	certID, hostID, name string,
	enabled bool,
) protocol.CertificateDeployTargetDTO {
	t.Helper()
	rec := doJSONReq(t, h.srv, http.MethodPost, "/api/v1/certificates/"+certID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       name,
		Enabled:    ptrBool(enabled),
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     hostID,
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:     "/etc/nginx/ssl/" + hostID + "/fullchain.pem",
			KeyPath:      "/etc/nginx/ssl/" + hostID + "/privkey.pem",
			ReloadAction: protocol.CertHostReloadNginx,
		}),
	}, h.headers)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create target %s failed: %d %s", name, rec.Code, rec.Body.String())
	}
	var resp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	return *resp.Target
}

func TestCertificateScheduler_WindowSkipAutoRenewAndSequentialTargetDeploy(t *testing.T) {
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	h := newSchedulerTestHarness(t, start)
	acmeID, dnsID := h.seedAccounts(t)

	// Register two online managed hosts with SSH configs.
	hostA := registerTestHostWithProbe(t, h.srv, h.store, h.headers, "host-renew-a", "Edge A", "10.10.0.1", "root", h.now(), true)
	hostB := registerTestHostWithProbe(t, h.srv, h.store, h.headers, "host-renew-b", "Edge B", "10.10.0.2", "root", h.now(), true)

	// Cert 1: autoRenew=true, default 30d window; Cert 2: autoRenew=true, custom 15d window;
	// Cert 3: autoRenew=false, 30d window (must NEVER auto-renew).
	cert30 := h.createAndIssueCert(t, acmeID, dnsID, "auto30.sched.test", true, 30)
	cert15 := h.createAndIssueCert(t, acmeID, dnsID, "auto15.sched.test", true, 15)
	certManual := h.createAndIssueCert(t, acmeID, dnsID, "manual.sched.test", false, 30)

	tgtA := h.addHostFileTarget(t, cert30.ID, hostA.HostID, "Edge A Nginx", true)
	tgtB := h.addHostFileTarget(t, cert30.ID, hostB.HostID, "Edge B Nginx", true)
	tgtDisabled := h.addHostFileTarget(t, cert30.ID, hostB.HostID, "Edge B Disabled", false)

	// Initial issuance created 3 ACME orders.
	if got := h.ca.getOrderCount(); got != 3 {
		t.Fatalf("expected 3 initial ACME orders, got %d", got)
	}

	// 1. Advance 50 days (40 days remaining > 30d & 15d windows): sweep MUST skip all certs.
	h.advance(50 * 24 * time.Hour)
	sendTestProbeReport(t, h.srv, hostA, "digest-a-50d", 40)
	sendTestProbeReport(t, h.srv, hostB, "digest-b-50d", 40)

	sweep1, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("RunCertificateSweepNow (day 50) failed: %v", err)
	}
	if sweep1.RenewedCount != 0 || sweep1.DeployedTargetCount != 0 {
		t.Fatalf("expected zero renewals/deploys outside window, got %+v", sweep1)
	}
	if got := h.ca.getOrderCount(); got != 3 {
		t.Fatalf("expected ACME order count unchanged (3), got %d", got)
	}

	// 2. Advance 15 more days (day 65 -> 25 days left: inside cert30's 30d window, OUTSIDE cert15's 15d window).
	h.advance(15 * 24 * time.Hour)
	sendTestProbeReport(t, h.srv, hostA, "digest-a-65d", 25)
	sendTestProbeReport(t, h.srv, hostB, "digest-b-65d", 25)

	sweep2, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("RunCertificateSweepNow (day 65) failed: %v", err)
	}
	if sweep2.RenewedCount != 1 {
		t.Fatalf("expected exactly 1 renewed cert (cert30), got %+v", sweep2)
	}
	if sweep2.DeployedTargetCount != 2 {
		t.Fatalf("expected 2 enabled targets deployed sequentially, got %+v", sweep2)
	}
	if got := h.ca.getOrderCount(); got != 4 {
		t.Fatalf("expected 4 total ACME orders, got %d", got)
	}

	// Verify cert30 has rotated fingerprint, 90 days left, and both enabled targets synced (disabled untouched).
	detailRec := doJSONReq(t, h.srv, http.MethodGet, "/api/v1/certificates/"+cert30.ID, nil, h.headers)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("GET cert30 detail failed: %d %s", detailRec.Code, detailRec.Body.String())
	}
	var detail protocol.ManagedCertificateDetailPayload
	_ = json.Unmarshal(detailRec.Body.Bytes(), &detail)
	if detail.Certificate.CertFingerprint == cert30.CertFingerprint {
		t.Fatalf("expected cert30 fingerprint to rotate after auto-renewal")
	}
	if detail.Certificate.Status != protocol.ManagedCertStatusIssued || detail.Certificate.DaysLeft == nil || *detail.Certificate.DaysLeft < 89 {
		t.Fatalf("expected renewed cert30 issued with ~90 days left, got status=%s daysLeft=%v", detail.Certificate.Status, detail.Certificate.DaysLeft)
	}
	targetMap := make(map[string]protocol.CertificateDeployTargetDTO)
	for _, tgt := range detail.Targets {
		targetMap[tgt.ID] = tgt
	}
	for _, id := range []string{tgtA.ID, tgtB.ID} {
		tgt := targetMap[id]
		if tgt.Status != protocol.CertDeployTargetStatusSynced || tgt.LastDeployedFingerprint != detail.Certificate.CertFingerprint || tgt.NeedsSync {
			t.Fatalf("expected target %s synced to renewed fingerprint, got %+v", id, tgt)
		}
	}
	if targetMap[tgtDisabled.ID].Status != protocol.CertDeployTargetStatusIdle || targetMap[tgtDisabled.ID].LastDeployedFingerprint != "" {
		t.Fatalf("expected disabled target untouched, got %+v", targetMap[tgtDisabled.ID])
	}

	// Verify run history & audit logs attribute automated renew + deploys to system:cert-renewer without confirmation.
	var sawAutoRenewRun, sawDeployARun, sawDeployBRun bool
	for _, run := range detail.Runs {
		if run.Action == protocol.CertRunActionRenew && run.Actor == CertRenewerActor && run.TriggerSource == CertRenewerActor && run.Status == protocol.CertRunStatusSuccess {
			sawAutoRenewRun = true
		}
		if run.Action == protocol.CertRunActionDeploy && run.TargetID == tgtA.ID && run.Actor == CertRenewerActor && run.Status == protocol.CertRunStatusSuccess {
			sawDeployARun = true
		}
		if run.Action == protocol.CertRunActionDeploy && run.TargetID == tgtB.ID && run.Actor == CertRenewerActor && run.Status == protocol.CertRunStatusSuccess {
			sawDeployBRun = true
		}
	}
	if !sawAutoRenewRun || !sawDeployARun || !sawDeployBRun {
		t.Fatalf("missing expected system:cert-renewer runs: renew=%v deployA=%v deployB=%v runs=%+v", sawAutoRenewRun, sawDeployARun, sawDeployBRun, detail.Runs)
	}

	audits, err := h.store.ListAuditLogs(context.Background(), "", 50)
	if err != nil {
		t.Fatalf("ListAuditLogs: %v", err)
	}
	var sawRenewAudit, sawDeployAAudit, sawDeployBAudit bool
	for _, a := range audits {
		if a.Actor != CertRenewerActor || a.ViaConfirmation {
			continue
		}
		if a.Action == "certificate_renew" && a.Result == protocol.AuditResultSuccess && a.TargetLabel == cert30.Name {
			sawRenewAudit = true
		}
		if a.Action == "certificate_deploy" && a.Result == protocol.AuditResultSuccess && a.HostID == hostA.HostID {
			sawDeployAAudit = true
		}
		if a.Action == "certificate_deploy" && a.Result == protocol.AuditResultSuccess && a.HostID == hostB.HostID {
			sawDeployBAudit = true
		}
	}
	if !sawRenewAudit || !sawDeployAAudit || !sawDeployBAudit {
		t.Fatalf("missing expected system:cert-renewer audit entries: renew=%v deployA=%v deployB=%v", sawRenewAudit, sawDeployAAudit, sawDeployBAudit)
	}

	// Verify cert15 & certManual were NOT renewed on day 65.
	cert15After, _ := h.store.GetManagedCertificate(context.Background(), cert15.ID)
	certManualAfter, _ := h.store.GetManagedCertificate(context.Background(), certManual.ID)
	if cert15After.CertFingerprint != cert15.CertFingerprint {
		t.Fatalf("expected cert15 (15d window) NOT renewed with 25 days remaining")
	}
	if certManualAfter.CertFingerprint != certManual.CertFingerprint {
		t.Fatalf("expected manual cert (autoRenew=false) NOT renewed")
	}

	// 3. Advance 15 more days (day 80 -> 10 days left for cert15 & certManual): cert15 renews, certManual still skipped!
	h.advance(15 * 24 * time.Hour)
	sweep3, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("RunCertificateSweepNow (day 80) failed: %v", err)
	}
	if sweep3.RenewedCount != 1 {
		t.Fatalf("expected cert15 renewed on day 80, got %+v", sweep3)
	}
	cert15Final, _ := h.store.GetManagedCertificate(context.Background(), cert15.ID)
	certManualFinal, _ := h.store.GetManagedCertificate(context.Background(), certManual.ID)
	if cert15Final.CertFingerprint == cert15.CertFingerprint {
		t.Fatalf("expected cert15 fingerprint to rotate inside its custom 15d renewal window")
	}
	if certManualFinal.CertFingerprint != certManual.CertFingerprint {
		t.Fatalf("expected certManual (autoRenew=false) NEVER auto-renewed")
	}
}

func TestCertificateScheduler_AutoIssuesNewPendingCertAndSkipsManualPending(t *testing.T) {
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	h := newSchedulerTestHarness(t, start)
	acmeID, dnsID := h.seedAccounts(t)

	hostA := registerTestHostWithProbe(t, h.srv, h.store, h.headers, "host-pending-a", "Edge Pending A", "10.10.6.1", "root", h.now(), true)

	// Create two brand-new unissued pending certs: one autoRenew=true, one autoRenew=false.
	createPending := func(domain string, autoRenew bool) protocol.ManagedCertificateDTO {
		t.Helper()
		rec := doJSONReq(t, h.srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
			Name:                domain,
			ACMEAccountID:       acmeID,
			Domains:             []string{domain},
			KeyAlgorithm:        protocol.CertKeyAlgoEC256,
			ValidationMode:      protocol.CertValidationModeDirect,
			DefaultDNSAccountID: dnsID,
			AutoRenew:           ptrBool(autoRenew),
			RenewBeforeDays:     ptrInt(30),
		}, h.headers)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create pending cert %s failed: %d %s", domain, rec.Code, rec.Body.String())
		}
		var resp protocol.ManagedCertificateMutationResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		if resp.Certificate == nil || resp.Certificate.Status != protocol.ManagedCertStatusPending {
			t.Fatalf("expected newly created pending cert, got %+v", resp.Certificate)
		}
		return *resp.Certificate
	}

	pendingAuto := createPending("pending-auto.sched.test", true)
	pendingManual := createPending("pending-manual.sched.test", false)
	tgtA := h.addHostFileTarget(t, pendingAuto.ID, hostA.HostID, "Edge Pending A Nginx", true)

	// Sweep should automatically issue pendingAuto (action="issue", actor="system:cert-renewer")
	// and deploy to its enabled target, while leaving pendingManual untouched.
	res, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("RunCertificateSweepNow failed: %v", err)
	}
	if res.RenewedCount != 1 || res.RenewalFailedCount != 0 || res.DeployedTargetCount != 1 {
		t.Fatalf("expected 1 auto-issued cert and 1 deployed target, got %+v", res)
	}

	detailRec := doJSONReq(t, h.srv, http.MethodGet, "/api/v1/certificates/"+pendingAuto.ID, nil, h.headers)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("GET pendingAuto detail failed: %d %s", detailRec.Code, detailRec.Body.String())
	}
	var detail protocol.ManagedCertificateDetailPayload
	_ = json.Unmarshal(detailRec.Body.Bytes(), &detail)
	if detail.Certificate.Status != protocol.ManagedCertStatusIssued || !detail.Certificate.HasCertificate || detail.Certificate.CertFingerprint == "" {
		t.Fatalf("expected pendingAuto to be issued, got %+v", detail.Certificate)
	}
	if len(detail.Targets) != 1 || detail.Targets[0].ID != tgtA.ID || detail.Targets[0].Status != protocol.CertDeployTargetStatusSynced || detail.Targets[0].LastDeployedFingerprint != detail.Certificate.CertFingerprint {
		t.Fatalf("expected target synced after auto-issue, got %+v", detail.Targets)
	}

	var sawIssueRun bool
	for _, run := range detail.Runs {
		if run.Action == protocol.CertRunActionIssue && run.Actor == CertRenewerActor && run.TriggerSource == CertRenewerActor && run.Status == protocol.CertRunStatusSuccess {
			sawIssueRun = true
		}
	}
	if !sawIssueRun {
		t.Fatalf("expected run with action=issue actor=%s, got %+v", CertRenewerActor, detail.Runs)
	}

	audits, err := h.store.ListAuditLogs(context.Background(), "", 50)
	if err != nil {
		t.Fatalf("ListAuditLogs: %v", err)
	}
	var sawIssueAudit bool
	for _, a := range audits {
		if a.Actor == CertRenewerActor && a.Action == "certificate_issue" && a.Result == protocol.AuditResultSuccess && !a.ViaConfirmation && a.TargetLabel == pendingAuto.Name {
			sawIssueAudit = true
		}
	}
	if !sawIssueAudit {
		t.Fatalf("expected certificate_issue success audit for %s with actor=%s", pendingAuto.Name, CertRenewerActor)
	}

	manualStored, _ := h.store.GetManagedCertificate(context.Background(), pendingManual.ID)
	if manualStored.Status != protocol.ManagedCertStatusPending || manualStored.CertFingerprint != "" {
		t.Fatalf("expected autoRenew=false pending cert to remain pending, got %+v", manualStored)
	}

	// Verify backoff applies if auto-issuing a newly created pending cert fails.
	h.ca.setFailNewOrder("temporary CA failure for new pending cert")
	pendingBackoff := createPending("pending-backoff.sched.test", true)
	failRes, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("RunCertificateSweepNow fail pass: %v", err)
	}
	if failRes.RenewalFailedCount != 1 {
		t.Fatalf("expected 1 failure for pendingBackoff, got %+v", failRes)
	}
	ordersAfterFail := h.ca.getOrderCount()
	// Inside backoff window: must skip!
	h.advance(10 * time.Minute)
	skipRes, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("RunCertificateSweepNow backoff skip pass: %v", err)
	}
	if skipRes.RenewalFailedCount != 0 || skipRes.RenewedCount != 0 || h.ca.getOrderCount() != ordersAfterFail {
		t.Fatalf("expected pendingBackoff skipped inside backoff window, got %+v orders=%d", skipRes, h.ca.getOrderCount())
	}
	// Past backoff window + CA recovered: issues cleanly!
	h.ca.setFailNewOrder("")
	h.advance(10 * time.Minute)
	okRes, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("RunCertificateSweepNow recovery pass: %v", err)
	}
	if okRes.RenewedCount != 1 {
		t.Fatalf("expected pendingBackoff auto-issued after backoff, got %+v", okRes)
	}
	backoffAfter, _ := h.store.GetManagedCertificate(context.Background(), pendingBackoff.ID)
	if backoffAfter.Status != protocol.ManagedCertStatusIssued {
		t.Fatalf("expected pendingBackoff status=issued after recovery, got %+v", backoffAfter)
	}
}

func TestCertificateScheduler_ExponentialBackoffAndRecovery(t *testing.T) {
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	h := newSchedulerTestHarness(t, start)
	acmeID, dnsID := h.seedAccounts(t)

	hostA := registerTestHostWithProbe(t, h.srv, h.store, h.headers, "host-backoff-a", "Edge Backoff", "10.10.1.1", "root", h.now(), true)
	cert := h.createAndIssueCert(t, acmeID, dnsID, "backoff.sched.test", true, 30)
	tgt := h.addHostFileTarget(t, cert.ID, hostA.HostID, "Edge Backoff Nginx", true)

	// Enter renewal window (day 65 -> 25 days left), simulate transient ACME outage.
	h.advance(65 * 24 * time.Hour)
	sendTestProbeReport(t, h.srv, hostA, "digest-backoff-65d", 25)
	h.ca.setFailNewOrder("upstream CA rate limit temporary 503")

	// Failure 1 -> consecutiveFailures=1, nextRetryAt = now + 15m.
	tFail1 := h.now()
	res1, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("sweep fail 1 error: %v", err)
	}
	if res1.RenewalFailedCount != 1 || res1.RenewedCount != 0 {
		t.Fatalf("expected 1 renewal failure, got %+v", res1)
	}
	ordersAfterFail1 := h.ca.getOrderCount()

	getDetail := func() protocol.ManagedCertificateDetailPayload {
		rec := doJSONReq(t, h.srv, http.MethodGet, "/api/v1/certificates/"+cert.ID, nil, h.headers)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET cert detail failed: %d %s", rec.Code, rec.Body.String())
		}
		var d protocol.ManagedCertificateDetailPayload
		_ = json.Unmarshal(rec.Body.Bytes(), &d)
		return d
	}

	d1 := getDetail()
	if d1.Certificate.Status != protocol.ManagedCertStatusFailed {
		t.Fatalf("expected failed status after renewal failure, got %s", d1.Certificate.Status)
	}
	if d1.Certificate.ConsecutiveFailures != 1 {
		t.Fatalf("expected consecutiveFailures=1, got %d", d1.Certificate.ConsecutiveFailures)
	}
	if d1.Certificate.CertFingerprint != cert.CertFingerprint || !d1.Certificate.HasCertificate {
		t.Fatalf("expected existing valid certificate metadata preserved on renewal failure")
	}
	wantRetry1 := tFail1.Add(15 * time.Minute).Format(time.RFC3339)
	if d1.Certificate.NextRetryAt != wantRetry1 {
		t.Fatalf("expected nextRetryAt=%s (15m backoff), got %q", wantRetry1, d1.Certificate.NextRetryAt)
	}

	// Verify failed run & failed audit recorded with actor = system:cert-renewer.
	var sawFailedRun bool
	for _, r := range d1.Runs {
		if r.Action == protocol.CertRunActionRenew && r.Actor == CertRenewerActor && r.Status == protocol.CertRunStatusFailed {
			sawFailedRun = true
		}
	}
	if !sawFailedRun {
		t.Fatalf("expected failed system:cert-renewer renew run, got %+v", d1.Runs)
	}

	// Inside 15m backoff window (14m59s): sweep MUST NOT re-order ACME!
	h.advance(14*time.Minute + 59*time.Second)
	resSkip1, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("sweep inside 15m window error: %v", err)
	}
	if resSkip1.RenewedCount != 0 || resSkip1.RenewalFailedCount != 0 {
		t.Fatalf("expected sweep inside 15m backoff window to skip, got %+v", resSkip1)
	}
	if got := h.ca.getOrderCount(); got != ordersAfterFail1 {
		t.Fatalf("expected ZERO ACME orders inside 15m backoff window (still %d), got %d", ordersAfterFail1, got)
	}

	// Advance past 15m (CA still failing) -> Failure 2 -> consecutiveFailures=2, nextRetryAt = now + 30m.
	h.advance(2 * time.Second)
	tFail2 := h.now()
	res2, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("sweep fail 2 error: %v", err)
	}
	if res2.RenewalFailedCount != 1 {
		t.Fatalf("expected 1 renewal failure on retry 2, got %+v", res2)
	}
	ordersAfterFail2 := h.ca.getOrderCount()
	if ordersAfterFail2 != ordersAfterFail1+1 {
		t.Fatalf("expected 1 new ACME order after backoff expired, got %d -> %d", ordersAfterFail1, ordersAfterFail2)
	}
	d2 := getDetail()
	if d2.Certificate.ConsecutiveFailures != 2 {
		t.Fatalf("expected consecutiveFailures=2, got %d", d2.Certificate.ConsecutiveFailures)
	}
	wantRetry2 := tFail2.Add(30 * time.Minute).Format(time.RFC3339)
	if d2.Certificate.NextRetryAt != wantRetry2 {
		t.Fatalf("expected nextRetryAt=%s (30m doubled backoff), got %q", wantRetry2, d2.Certificate.NextRetryAt)
	}

	// Inside 30m backoff window (29m): sweep MUST NOT re-order ACME!
	h.advance(29 * time.Minute)
	if _, err := h.srv.RunCertificateSweepNow(context.Background()); err != nil {
		t.Fatalf("sweep inside 30m window error: %v", err)
	}
	if got := h.ca.getOrderCount(); got != ordersAfterFail2 {
		t.Fatalf("expected ZERO ACME orders inside 30m backoff window, got %d", got)
	}

	// CA recovers; advance past 30m backoff -> retry succeeds, resets failures/nextRetryAt, and deploys target!
	h.ca.setFailNewOrder("")
	h.advance(2 * time.Minute)
	sendTestProbeReport(t, h.srv, hostA, "digest-backoff-recover", 25)

	resRecover, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("sweep recovery error: %v", err)
	}
	if resRecover.RenewedCount != 1 || resRecover.RenewalFailedCount != 0 || resRecover.DeployedTargetCount != 1 {
		t.Fatalf("expected recovery renew=1 deploy=1, got %+v", resRecover)
	}

	d3 := getDetail()
	if d3.Certificate.Status != protocol.ManagedCertStatusIssued {
		t.Fatalf("expected issued status after recovery, got %s", d3.Certificate.Status)
	}
	if d3.Certificate.ConsecutiveFailures != 0 || d3.Certificate.NextRetryAt != "" || d3.Certificate.LastError != "" {
		t.Fatalf("expected consecutiveFailures=0, nextRetryAt empty, lastError empty after recovery; got %+v", d3.Certificate)
	}
	if d3.Certificate.CertFingerprint == cert.CertFingerprint {
		t.Fatalf("expected rotated cert fingerprint after recovery")
	}
	if len(d3.Targets) != 1 || d3.Targets[0].ID != tgt.ID || d3.Targets[0].Status != protocol.CertDeployTargetStatusSynced || d3.Targets[0].LastDeployedFingerprint != d3.Certificate.CertFingerprint {
		t.Fatalf("expected target synced after recovery, got %+v", d3.Targets)
	}

	// Verify backoff cap never exceeds 24h for high failure streaks.
	if got := computeCertRetryBackoff(8); got != 24*time.Hour {
		t.Fatalf("expected backoff cap at 24h for 8 consecutive failures, got %v", got)
	}
	if got := computeCertRetryBackoff(20); got != 24*time.Hour {
		t.Fatalf("expected backoff cap at 24h for 20 consecutive failures, got %v", got)
	}
}

func TestCertificateScheduler_DisconnectRecoveryAndSweepStaleFingerprintCatchup(t *testing.T) {
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	h := newSchedulerTestHarness(t, start)
	acmeID, dnsID := h.seedAccounts(t)

	// Track per-host SSH invocations.
	var deployMu sync.Mutex
	sshHitsByHost := map[string]int{}
	h.srv.SetSSHRunner(func(_ context.Context, _ []byte, _ string, args ...string) ([]byte, error) {
		deployMu.Lock()
		for _, a := range args {
			if strings.Contains(a, "10.10.2.1") {
				sshHitsByHost["host-catch-a"]++
			}
			if strings.Contains(a, "10.10.2.2") {
				sshHitsByHost["host-catch-b"]++
			}
		}
		deployMu.Unlock()
		return []byte("nginx syntax ok\n"), nil
	})
	getHostHits := func(hostID string) int {
		deployMu.Lock()
		defer deployMu.Unlock()
		return sshHitsByHost[hostID]
	}

	hostA := registerTestHostWithProbe(t, h.srv, h.store, h.headers, "host-catch-a", "Host A Disc", "10.10.2.1", "root", h.now(), true)
	hostB := registerTestHostWithProbe(t, h.srv, h.store, h.headers, "host-catch-b", "Host B Online", "10.10.2.2", "root", h.now(), true)

	cert := h.createAndIssueCert(t, acmeID, dnsID, "catchup.sched.test", true, 30)
	tgtA := h.addHostFileTarget(t, cert.ID, hostA.HostID, "Host A Nginx", true)
	tgtB := h.addHostFileTarget(t, cert.ID, hostB.HostID, "Host B Nginx", true)

	// Initial manual deploy while both hosts are online -> both synced to FP1.
	initDeploy := doJSONReq(t, h.srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "admin",
	}, h.headers)
	if initDeploy.Code != http.StatusOK {
		t.Fatalf("initial deploy failed: %d %s", initDeploy.Code, initDeploy.Body.String())
	}
	hitsABeforeRenew := getHostHits(hostA.HostID)
	hitsBBeforeRenew := getHostHits(hostB.HostID)

	// Advance 65 days: Host B sends fresh probe (online), Host A stays silent -> disconnected!
	h.advance(65 * 24 * time.Hour)
	sendTestProbeReport(t, h.srv, hostB, "digest-catch-b-65d", 11)

	resRenew, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("RunCertificateSweepNow (renewal with host A offline) failed: %v", err)
	}
	if resRenew.RenewedCount != 1 || resRenew.DeployedTargetCount != 1 || resRenew.BlockedTargetCount != 1 {
		t.Fatalf("expected renewed=1 deployed=1 blocked=1, got %+v", resRenew)
	}
	// Host A MUST NOT have received any SSH commands while disconnected!
	if got := getHostHits(hostA.HostID); got != hitsABeforeRenew {
		t.Fatalf("disconnect write protection violated: Host A SSH hits increased %d -> %d", hitsABeforeRenew, got)
	}
	if got := getHostHits(hostB.HostID); got <= hitsBBeforeRenew {
		t.Fatalf("expected Host B SSH hits to increase during renewal")
	}

	// Inspect detail: Host A blocked_disconnected (stale FP1), Host B synced (new FP2).
	detailRec := doJSONReq(t, h.srv, http.MethodGet, "/api/v1/certificates/"+cert.ID, nil, h.headers)
	var detail protocol.ManagedCertificateDetailPayload
	_ = json.Unmarshal(detailRec.Body.Bytes(), &detail)
	fp2 := detail.Certificate.CertFingerprint
	if fp2 == "" || fp2 == cert.CertFingerprint {
		t.Fatalf("expected rotated fingerprint fp2, got %q", fp2)
	}
	byID := map[string]protocol.CertificateDeployTargetDTO{}
	for _, tgt := range detail.Targets {
		byID[tgt.ID] = tgt
	}
	if byID[tgtA.ID].Status != protocol.CertDeployTargetStatusBlockedDisconnected || byID[tgtA.ID].LastDeployedFingerprint != cert.CertFingerprint || !byID[tgtA.ID].NeedsSync {
		t.Fatalf("expected Host A target blocked_disconnected with stale fp1, got %+v", byID[tgtA.ID])
	}
	if byID[tgtB.ID].Status != protocol.CertDeployTargetStatusSynced || byID[tgtB.ID].LastDeployedFingerprint != fp2 || byID[tgtB.ID].NeedsSync {
		t.Fatalf("expected Host B target synced to fp2, got %+v", byID[tgtB.ID])
	}

	// Verify blocked audit written with actor = system:cert-renewer.
	audits, _ := h.store.ListAuditLogs(context.Background(), hostA.HostID, 20)
	var sawBlockedAudit bool
	for _, a := range audits {
		if a.Actor == CertRenewerActor && a.Action == "certificate_deploy" && a.Result == protocol.AuditResultBlocked {
			sawBlockedAudit = true
		}
	}
	if !sawBlockedAudit {
		t.Fatalf("expected blocked audit for disconnected Host A with actor=%s, got %+v", CertRenewerActor, audits)
	}

	// Verify list summary reports pendingCatchup=1 while Host A is offline.
	listRec := doJSONReq(t, h.srv, http.MethodGet, "/api/v1/certificates", nil, h.headers)
	var listPayload protocol.ManagedCertificatesPayload
	_ = json.Unmarshal(listRec.Body.Bytes(), &listPayload)
	if listPayload.Summary.PendingCatchup != 1 {
		t.Fatalf("expected summary.PendingCatchup=1, got %+v", listPayload.Summary)
	}

	// Another sweep while Host A is STILL disconnected must NOT touch Host A or spam audits.
	auditsBeforeSecondSweep := len(audits)
	resStillDisc, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("second sweep while Host A disconnected failed: %v", err)
	}
	if resStillDisc.CatchupTargetCount != 0 || resStillDisc.BlockedTargetCount != 0 {
		t.Fatalf("expected no catchup/blocked spam while Host A still disconnected, got %+v", resStillDisc)
	}
	auditsAfterSecondSweep, _ := h.store.ListAuditLogs(context.Background(), hostA.HostID, 20)
	if len(auditsAfterSecondSweep) != auditsBeforeSecondSweep {
		t.Fatalf("expected no extra audits while Host A remains disconnected: %d -> %d", auditsBeforeSecondSweep, len(auditsAfterSecondSweep))
	}

	// Now Host A recovers and sends a valid probe report -> automatic catchup_deploy!
	h.advance(30 * time.Second)
	sendTestProbeReport(t, h.srv, hostA, "digest-catch-a-recovered", 11)

	if got := getHostHits(hostA.HostID); got <= hitsABeforeRenew {
		t.Fatalf("expected automatic catchup SSH deploy to Host A upon probe recovery")
	}

	detailAfterRec := doJSONReq(t, h.srv, http.MethodGet, "/api/v1/certificates/"+cert.ID, nil, h.headers)
	var detailAfter protocol.ManagedCertificateDetailPayload
	_ = json.Unmarshal(detailAfterRec.Body.Bytes(), &detailAfter)
	byIDAfter := map[string]protocol.CertificateDeployTargetDTO{}
	for _, tgt := range detailAfter.Targets {
		byIDAfter[tgt.ID] = tgt
	}
	if byIDAfter[tgtA.ID].Status != protocol.CertDeployTargetStatusSynced || byIDAfter[tgtA.ID].LastDeployedFingerprint != fp2 || byIDAfter[tgtA.ID].NeedsSync {
		t.Fatalf("expected Host A target automatically caught up to fp2 & synced, got %+v", byIDAfter[tgtA.ID])
	}

	var sawCatchupRun bool
	for _, r := range detailAfter.Runs {
		if r.TargetID == tgtA.ID && r.Action == protocol.CertRunActionCatchupDeploy && r.Actor == CertRenewerActor && r.Status == protocol.CertRunStatusSuccess && r.CertFingerprint == fp2 {
			sawCatchupRun = true
		}
	}
	if !sawCatchupRun {
		t.Fatalf("expected catchup_deploy success run for Host A with actor=%s, got %+v", CertRenewerActor, detailAfter.Runs)
	}

	auditsAfterRecover, _ := h.store.ListAuditLogs(context.Background(), hostA.HostID, 30)
	var sawCatchupAudit bool
	for _, a := range auditsAfterRecover {
		if a.Actor == CertRenewerActor && a.Action == "certificate_catchup_deploy" && a.Result == protocol.AuditResultSuccess && !a.ViaConfirmation {
			sawCatchupAudit = true
		}
	}
	if !sawCatchupAudit {
		t.Fatalf("expected certificate_catchup_deploy success audit for Host A, got %+v", auditsAfterRecover)
	}

	// Verify read-only probe Nginx TLS observation on Host A was NEVER overwritten (still 11 days).
	hostDetail, err := h.store.GetHostDetail(context.Background(), hostA.HostID, h.now(), 10)
	if err != nil || hostDetail == nil || len(hostDetail.NginxSites) != 1 || hostDetail.NginxSites[0].TLSDaysLeft == nil || *hostDetail.NginxSites[0].TLSDaysLeft != 11 {
		t.Fatalf("read-only observation separation violated on Host A: %+v", hostDetail)
	}

	// Verify list summary pendingCatchup drops back to 0.
	listAfterRec := doJSONReq(t, h.srv, http.MethodGet, "/api/v1/certificates", nil, h.headers)
	var listAfter protocol.ManagedCertificatesPayload
	_ = json.Unmarshal(listAfterRec.Body.Bytes(), &listAfter)
	if listAfter.Summary.PendingCatchup != 0 {
		t.Fatalf("expected summary.PendingCatchup=0 after recovery, got %+v", listAfter.Summary)
	}

	// Part 2: Manual force-reissue MUST NOT bypass manual Deploy confirmation for
	// synced or idle targets on subsequent online probe heartbeats or periodic sweeps.
	tgtIdle := h.addHostFileTarget(t, cert.ID, hostA.HostID, "Host A Idle Target", true)
	hitsABeforeForce := getHostHits(hostA.HostID)
	hitsBBeforeForce := getHostHits(hostB.HostID)

	forceRec := doJSONReq(t, h.srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/issue", protocol.IssueManagedCertificateRequest{
		ForceReissue:    true,
		ViaConfirmation: true,
		Actor:           "admin",
	}, h.headers)
	if forceRec.Code != http.StatusOK {
		t.Fatalf("force reissue failed: %d %s", forceRec.Code, forceRec.Body.String())
	}
	var forceResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(forceRec.Body.Bytes(), &forceResp)
	fp3 := forceResp.Certificate.CertFingerprint
	if fp3 == fp2 {
		t.Fatalf("expected new fingerprint fp3 on force reissue")
	}

	// Subsequent normal 15s probe heartbeats on already-online hosts MUST NOT auto-deploy.
	h.advance(15 * time.Second)
	sendTestProbeReport(t, h.srv, hostA, "digest-catch-a-hb-1", 11)
	sendTestProbeReport(t, h.srv, hostB, "digest-catch-b-hb-1", 11)
	h.advance(15 * time.Second)
	sendTestProbeReport(t, h.srv, hostA, "digest-catch-a-hb-2", 11)
	sendTestProbeReport(t, h.srv, hostB, "digest-catch-b-hb-2", 11)

	if getHostHits(hostA.HostID) != hitsABeforeForce || getHostHits(hostB.HostID) != hitsBBeforeForce {
		t.Fatalf("online heartbeats must NOT auto-deploy synced/idle targets after manual reissue: A=%d->%d B=%d->%d",
			hitsABeforeForce, getHostHits(hostA.HostID), hitsBBeforeForce, getHostHits(hostB.HostID))
	}

	// Periodic sweep MUST also leave synced and idle targets untouched until admin clicks confirmed Deploy.
	resNoAutoDeploy, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("RunCertificateSweepNow after manual reissue failed: %v", err)
	}
	if resNoAutoDeploy.RenewedCount != 0 || resNoAutoDeploy.CatchupTargetCount != 0 {
		t.Fatalf("expected 0 renewals and 0 auto-catchups for synced/idle targets after manual reissue, got %+v", resNoAutoDeploy)
	}
	if getHostHits(hostA.HostID) != hitsABeforeForce || getHostHits(hostB.HostID) != hitsBBeforeForce {
		t.Fatalf("sweep must NOT auto-deploy synced/idle targets after manual reissue: A=%d->%d B=%d->%d",
			hitsABeforeForce, getHostHits(hostA.HostID), hitsBBeforeForce, getHostHits(hostB.HostID))
	}

	detailFinalRec := doJSONReq(t, h.srv, http.MethodGet, "/api/v1/certificates/"+cert.ID, nil, h.headers)
	var detailFinal protocol.ManagedCertificateDetailPayload
	_ = json.Unmarshal(detailFinalRec.Body.Bytes(), &detailFinal)
	byIDFinal := map[string]protocol.CertificateDeployTargetDTO{}
	for _, tgt := range detailFinal.Targets {
		byIDFinal[tgt.ID] = tgt
	}
	for _, id := range []string{tgtA.ID, tgtB.ID} {
		tgt := byIDFinal[id]
		if tgt.Status != protocol.CertDeployTargetStatusSynced || tgt.LastDeployedFingerprint != fp2 || !tgt.NeedsSync {
			t.Fatalf("expected synced target %s to stay on fp2 (needsSync=true) without manual deploy, got %+v", id, tgt)
		}
	}
	if byIDFinal[tgtIdle.ID].Status != protocol.CertDeployTargetStatusIdle || byIDFinal[tgtIdle.ID].LastDeployedFingerprint != "" {
		t.Fatalf("expected idle target to remain idle without manual deploy, got %+v", byIDFinal[tgtIdle.ID])
	}
}

func TestCertificateScheduler_PendingRetryNoHeartbeatFloodRetriedOnSweep(t *testing.T) {
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	h := newSchedulerTestHarness(t, start)
	acmeID, dnsID := h.seedAccounts(t)

	hostA := registerTestHostWithProbe(t, h.srv, h.store, h.headers, "host-retry-op", "OnePanel Online Host", "10.10.7.1", "root", h.now(), true)

	var uploadHits atomic.Int32
	mock1Panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/websites/ssl/search":
			_, _ = w.Write([]byte(`{"code":200,"data":{"total":1,"items":[{"id":88,"primaryDomain":"retry-op.sched.test","domains":"retry-op.sched.test","description":"SSL 88"}]}}`))
		case "/api/v2/websites/ssl/upload":
			uploadHits.Add(1)
			_, _ = w.Write([]byte(`{"code":200,"message":"success","data":{}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mock1Panel.Close()

	saveHostOnePanelSettingsForTest(t, h.srv, h.headers, hostA.HostID, mock1Panel.URL, "v2", "kid-retry", "retry-panel-secret-key")

	cert := h.createAndIssueCert(t, acmeID, dnsID, "retry-op.sched.test", true, 30)
	tgtRec := doJSONReq(t, h.srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "1Panel SSL #88",
		Enabled:    ptrBool(true),
		TargetType: protocol.CertDeployTargetTypeOnePanelSite,
		HostID:     hostA.HostID,
		Config: mustMarshalTargetConfig(t, protocol.OnePanelSiteTargetConfig{
			DeployMode: protocol.CertOnePanelDeployModeSSLID,
			SSLID:      88,
		}),
	}, h.headers)
	if tgtRec.Code != http.StatusCreated {
		t.Fatalf("create one_panel_site target failed: %d %s", tgtRec.Code, tgtRec.Body.String())
	}
	var tgtResp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(tgtRec.Body.Bytes(), &tgtResp)
	targetID := tgtResp.Target.ID

	// Hold 1Panel host write gate so manual deploy cleanly blocks with status=pending_retry.
	releaseBusy, ok := h.srv.onePanelDispatch.beginHost(hostA.HostID, true)
	if !ok {
		t.Fatalf("failed to acquire 1Panel host dispatch gate")
	}
	busyDep := doJSONReq(t, h.srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+targetID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "admin",
	}, h.headers)
	releaseBusy()
	if busyDep.Code != http.StatusConflict {
		t.Fatalf("expected 409 busy conflict, got %d: %s", busyDep.Code, busyDep.Body.String())
	}
	storedPending, err := h.store.GetCertificateDeployTarget(context.Background(), cert.ID, targetID)
	if err != nil || storedPending.Status != protocol.CertDeployTargetStatusPendingRetry {
		t.Fatalf("expected target status=pending_retry, got %+v err=%v", storedPending, err)
	}

	runsBeforeHeartbeats, _ := h.store.ListCertificateRuns(context.Background(), cert.ID, 50)
	auditsBeforeHeartbeats, _ := h.store.ListAuditLogs(context.Background(), hostA.HostID, 50)

	// Send 3 regular 15s probe heartbeats on this already-online host:
	// MUST NOT trigger catchup or append run/audit rows on heartbeats!
	for i := 0; i < 3; i++ {
		h.advance(15 * time.Second)
		sendTestProbeReport(t, h.srv, hostA, "digest-retry-hb-"+string(rune('1'+i)), 45)
	}
	if got := uploadHits.Load(); got != 0 {
		t.Fatalf("expected 0 1Panel uploads during online probe heartbeats for pending_retry target, got %d", got)
	}
	runsAfterHeartbeats, _ := h.store.ListCertificateRuns(context.Background(), cert.ID, 50)
	auditsAfterHeartbeats, _ := h.store.ListAuditLogs(context.Background(), hostA.HostID, 50)
	if len(runsAfterHeartbeats) != len(runsBeforeHeartbeats) || len(auditsAfterHeartbeats) != len(auditsBeforeHeartbeats) {
		t.Fatalf("online probe heartbeats flooded runs/audits for pending_retry target: runs %d->%d audits %d->%d",
			len(runsBeforeHeartbeats), len(runsAfterHeartbeats), len(auditsBeforeHeartbeats), len(auditsAfterHeartbeats))
	}

	// Periodic RunCertificateSweepNow MUST retry the pending_retry target and sync it cleanly.
	sweepRes, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("RunCertificateSweepNow failed: %v", err)
	}
	if sweepRes.CatchupTargetCount != 1 || sweepRes.BlockedTargetCount != 0 || sweepRes.FailedTargetCount != 0 {
		t.Fatalf("expected CatchupTargetCount=1 on sweep, got %+v", sweepRes)
	}
	if got := uploadHits.Load(); got != 1 {
		t.Fatalf("expected exactly 1 1Panel upload on sweep retry, got %d", got)
	}
	storedSynced, _ := h.store.GetCertificateDeployTarget(context.Background(), cert.ID, targetID)
	if storedSynced.Status != protocol.CertDeployTargetStatusSynced || storedSynced.LastDeployedFingerprint != cert.CertFingerprint {
		t.Fatalf("expected target synced after sweep retry, got %+v", storedSynced)
	}

	// Another sweep must be a no-op now that target is synced.
	sweepRes2, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("second RunCertificateSweepNow failed: %v", err)
	}
	if sweepRes2.CatchupTargetCount != 0 || uploadHits.Load() != 1 {
		t.Fatalf("expected idempotent second sweep with 0 catchups, got %+v hits=%d", sweepRes2, uploadHits.Load())
	}
}

func TestCertificateScheduler_PluginDisabledFreezeAndReenableResume(t *testing.T) {
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	h := newSchedulerTestHarness(t, start)
	acmeID, dnsID := h.seedAccounts(t)

	hostA := registerTestHostWithProbe(t, h.srv, h.store, h.headers, "host-freeze-a", "Freeze Host A", "10.10.3.1", "root", h.now(), true)
	hostB := registerTestHostWithProbe(t, h.srv, h.store, h.headers, "host-freeze-b", "Freeze Host B", "10.10.3.2", "root", h.now(), true)

	// Cert 1 will enter renewal window while plugin is disabled.
	certDue := h.createAndIssueCert(t, acmeID, dnsID, "due.sched.test", true, 30)
	// Cert 2 stays outside its 10d renewal window at day 65 so we can verify
	// sweep-driven catchup resumes cleanly after plugin re-enable.
	certCatch := h.createAndIssueCert(t, acmeID, dnsID, "catch.sched.test", true, 10)
	tgtCatchA := h.addHostFileTarget(t, certCatch.ID, hostA.HostID, "Freeze Host A Nginx", true)
	tgtCatchB := h.addHostFileTarget(t, certCatch.ID, hostB.HostID, "Freeze Host B Nginx", true)

	// Advance 55 days: certCatch has custom renewBeforeDays=40? Better: renew certCatch via manual force-reissue + deploy while Host A is offline!
	h.advance(10 * time.Minute) // Host A & Host B disconnect; refresh Host B only.
	sendTestProbeReport(t, h.srv, hostB, "digest-freeze-b-online", 20)
	depRec := doJSONReq(t, h.srv, http.MethodPost, "/api/v1/certificates/"+certCatch.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "admin",
	}, h.headers)
	if depRec.Code != http.StatusOK {
		t.Fatalf("partial deploy certCatch failed: %d %s", depRec.Code, depRec.Body.String())
	}
	// Confirm tgtCatchA is blocked_disconnected and tgtCatchB is synced.
	tA, _ := h.store.GetCertificateDeployTarget(context.Background(), certCatch.ID, tgtCatchA.ID)
	tB, _ := h.store.GetCertificateDeployTarget(context.Background(), certCatch.ID, tgtCatchB.ID)
	if tA.Status != protocol.CertDeployTargetStatusBlockedDisconnected || tB.Status != protocol.CertDeployTargetStatusSynced {
		t.Fatalf("unexpected pre-freeze target states: A=%+v B=%+v", tA, tB)
	}

	// Advance 65 days so certDue enters its 30d renewal window.
	h.advance(65 * 24 * time.Hour)
	ordersBeforeDisable := h.ca.getOrderCount()
	sshBeforeDisable := h.sshCount()

	// Disable certificates plugin!
	dis := false
	if rec := doJSONReq(t, h.srv, http.MethodPatch, "/api/v1/plugins/certificates", protocol.PatchPluginRequest{Enabled: &dis}, h.headers); rec.Code != http.StatusOK {
		t.Fatalf("disable certificates plugin failed: %d %s", rec.Code, rec.Body.String())
	}

	// 1. Synchronous sweep while disabled MUST skip immediately with ZERO ACME orders and ZERO SSH deploys.
	resFrozen, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("RunCertificateSweepNow while disabled returned error: %v", err)
	}
	if !resFrozen.SkippedPluginDisabled || resFrozen.RenewedCount != 0 || resFrozen.CatchupTargetCount != 0 {
		t.Fatalf("expected SkippedPluginDisabled=true with zero actions, got %+v", resFrozen)
	}
	if h.ca.getOrderCount() != ordersBeforeDisable || h.sshCount() != sshBeforeDisable {
		t.Fatalf("plugin disable freeze violated on sweep: orders %d->%d ssh %d->%d",
			ordersBeforeDisable, h.ca.getOrderCount(), sshBeforeDisable, h.sshCount())
	}

	// 2. Host A recovers and sends a probe report while certificates plugin is disabled -> MUST NOT catchup deploy!
	sendTestProbeReport(t, h.srv, hostA, "digest-freeze-a-recovered-while-disabled", 20)
	if h.sshCount() != sshBeforeDisable {
		t.Fatalf("plugin disable freeze violated on probe recovery: ssh count %d -> %d", sshBeforeDisable, h.sshCount())
	}
	tAFrozen, _ := h.store.GetCertificateDeployTarget(context.Background(), certCatch.ID, tgtCatchA.ID)
	if tAFrozen.Status != protocol.CertDeployTargetStatusBlockedDisconnected {
		t.Fatalf("expected target A to remain blocked_disconnected while plugin disabled, got %+v", tAFrozen)
	}

	// 3. Re-enable certificates plugin!
	en := true
	if rec := doJSONReq(t, h.srv, http.MethodPatch, "/api/v1/plugins/certificates", protocol.PatchPluginRequest{Enabled: &en}, h.headers); rec.Code != http.StatusOK {
		t.Fatalf("re-enable certificates plugin failed: %d %s", rec.Code, rec.Body.String())
	}

	// Normal heartbeat on already-online Host A does NOT trigger probe-recovery catchup
	// (Host A already transitioned disconnected -> online while plugin was disabled).
	sendTestProbeReport(t, h.srv, hostA, "digest-freeze-a-after-reenable", 20)
	tAStillBlocked, _ := h.store.GetCertificateDeployTarget(context.Background(), certCatch.ID, tgtCatchA.ID)
	if tAStillBlocked.Status != protocol.CertDeployTargetStatusBlockedDisconnected {
		t.Fatalf("expected normal online heartbeat after re-enable not to trigger probe-recovery catchup, got %+v", tAStillBlocked)
	}

	// Next periodic sweep resumes BOTH auto-renewal (certDue at 25d <= 30d) AND catchup_deploy (tgtCatchA)!
	sendTestProbeReport(t, h.srv, hostB, "digest-freeze-b-after-reenable", 20)
	resResumed, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("RunCertificateSweepNow after re-enable failed: %v", err)
	}
	if resResumed.SkippedPluginDisabled || resResumed.RenewedCount != 1 || resResumed.CatchupTargetCount != 1 {
		t.Fatalf("expected 1 renewal (certDue) and 1 catchup (tgtCatchA) after re-enable, got %+v", resResumed)
	}
	tAResumed, _ := h.store.GetCertificateDeployTarget(context.Background(), certCatch.ID, tgtCatchA.ID)
	if tAResumed.Status != protocol.CertDeployTargetStatusSynced || tAResumed.LastDeployedFingerprint != certCatch.CertFingerprint {
		t.Fatalf("expected target A caught up on sweep after plugin re-enable, got %+v", tAResumed)
	}
	certDueAfter, _ := h.store.GetManagedCertificate(context.Background(), certDue.ID)
	if certDueAfter.CertFingerprint == certDue.CertFingerprint {
		t.Fatalf("expected certDue renewed after plugin re-enable")
	}
}

func TestCertificateScheduler_ConcurrencyMutexAndAsyncProbeCatchup(t *testing.T) {
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	h := newSchedulerTestHarness(t, start)
	acmeID, dnsID := h.seedAccounts(t)

	hostA := registerTestHostWithProbe(t, h.srv, h.store, h.headers, "host-async-a", "Async Host A", "10.10.4.1", "root", h.now(), true)
	cert := h.createAndIssueCert(t, acmeID, dnsID, "async.sched.test", true, 30)
	tgtA := h.addHostFileTarget(t, cert.ID, hostA.HostID, "Async Host A Nginx", true)

	// 1. Holding per-cert mutex causes sweep to safely skip the busy cert without blocking or double-ordering.
	h.advance(65 * 24 * time.Hour)
	ordersBefore := h.ca.getOrderCount()
	release, locked := h.srv.tryAcquireCertLock(cert.ID)
	if !locked {
		t.Fatalf("failed to acquire cert lock")
	}
	resBusy, err := h.srv.RunCertificateSweepNow(context.Background())
	release()
	if err != nil {
		t.Fatalf("RunCertificateSweepNow while locked failed: %v", err)
	}
	if resBusy.RenewedCount != 0 || h.ca.getOrderCount() != ordersBefore {
		t.Fatalf("expected locked cert skipped during sweep, got %+v orders=%d", resBusy, h.ca.getOrderCount())
	}

	// 2. Now allow renewal while Host A is disconnected -> target A marked blocked_disconnected.
	resDisc, err := h.srv.RunCertificateSweepNow(context.Background())
	if err != nil {
		t.Fatalf("RunCertificateSweepNow failed: %v", err)
	}
	if resDisc.RenewedCount != 1 || resDisc.BlockedTargetCount != 1 {
		t.Fatalf("expected renewed=1 blocked=1, got %+v", resDisc)
	}

	// 3. Start background sweeper (enables async tracked probe-recovery catchup) and fire concurrent probe reports!
	bgCtx, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()
	h.srv.StartCertificateSweeper(bgCtx)

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sendTestProbeReport(t, h.srv, hostA, "digest-async-recover-"+string(rune('0'+idx)), 15)
		}(i)
	}
	wg.Wait()
	h.srv.WaitCertificateCatchups()
	bgCancel()

	latestCert, _ := h.store.GetManagedCertificate(context.Background(), cert.ID)
	latestTarget, _ := h.store.GetCertificateDeployTarget(context.Background(), cert.ID, tgtA.ID)
	if latestTarget.Status != protocol.CertDeployTargetStatusSynced || latestTarget.LastDeployedFingerprint != latestCert.CertFingerprint {
		t.Fatalf("expected target synced after async probe recovery, got %+v (cert fp=%s)", latestTarget, latestCert.CertFingerprint)
	}

	// Only a single catchup_deploy success run should be recorded despite 4 concurrent reports.
	runs, _ := h.store.ListCertificateRuns(context.Background(), cert.ID, 30)
	catchupSuccess := 0
	for _, r := range runs {
		if r.Action == protocol.CertRunActionCatchupDeploy && r.Status == protocol.CertRunStatusSuccess {
			catchupSuccess++
		}
	}
	if catchupSuccess != 1 {
		t.Fatalf("expected exactly 1 catchup_deploy run under concurrent reports, got %d (runs=%+v)", catchupSuccess, runs)
	}
}

func TestCertificateScheduler_SummaryAlertCounters(t *testing.T) {
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	h := newSchedulerTestHarness(t, start)
	acmeID, dnsID := h.seedAccounts(t)

	hostOnline := registerTestHostWithProbe(t, h.srv, h.store, h.headers, "host-sum-on", "Sum Online", "10.10.5.1", "root", h.now(), true)
	hostDisc := registerTestHostWithProbe(t, h.srv, h.store, h.headers, "host-sum-disc", "Sum Disc", "10.10.5.2", "root", h.now(), true)
	hostFail := registerTestHostWithProbe(t, h.srv, h.store, h.headers, "host-sum-fail", "Sum Fail", "10.10.5.3", "root", h.now(), true)

	// Fail SSH only on host-sum-fail to produce deployFailed=1.
	h.srv.SetSSHRunner(func(_ context.Context, _ []byte, _ string, args ...string) ([]byte, error) {
		for _, a := range args {
			if strings.Contains(a, "10.10.5.3") {
				return []byte("nginx: configuration file test failed"), errors.New("exit status 1")
			}
		}
		return []byte("ok\n"), nil
	})

	// 1. Healthy issued cert (90d left, 30d window).
	_ = h.createAndIssueCert(t, acmeID, dnsID, "healthy.sched.test", true, 30)
	// 2. Expiring soon cert (renewBeforeDays=90 -> immediately in renew_due window on day 0).
	_ = h.createAndIssueCert(t, acmeID, dnsID, "expiring.sched.test", false, 90)
	// 3. Pending catchup cert (1 target blocked_disconnected on hostDisc, 1 synced on hostOnline).
	certCatch := h.createAndIssueCert(t, acmeID, dnsID, "pendingcatch.sched.test", true, 30)
	_ = h.addHostFileTarget(t, certCatch.ID, hostOnline.HostID, "Online Target", true)
	_ = h.addHostFileTarget(t, certCatch.ID, hostDisc.HostID, "Disc Target", true)
	// 4. Deploy failed cert (1 target failed on hostFail).
	certDepFail := h.createAndIssueCert(t, acmeID, dnsID, "depfail.sched.test", true, 30)
	_ = h.addHostFileTarget(t, certDepFail.ID, hostFail.HostID, "Fail Target", true)
	// 5. Issue failed cert (ACME failure on initial issue).
	h.ca.setFailNewOrder("simulated CA rejection")
	failCertRec := doJSONReq(t, h.srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
		Name:                "issuefail.sched.test",
		ACMEAccountID:       acmeID,
		Domains:             []string{"issuefail.sched.test"},
		KeyAlgorithm:        protocol.CertKeyAlgoEC256,
		ValidationMode:      protocol.CertValidationModeDirect,
		DefaultDNSAccountID: dnsID,
	}, h.headers)
	var failCertResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(failCertRec.Body.Bytes(), &failCertResp)
	_ = doJSONReq(t, h.srv, http.MethodPost, "/api/v1/certificates/"+failCertResp.Certificate.ID+"/issue", protocol.IssueManagedCertificateRequest{
		Actor: "admin",
	}, h.headers)
	h.ca.setFailNewOrder("")

	// Advance 5m so hostDisc disconnects while hostOnline & hostFail stay online.
	h.advance(5 * time.Minute)
	sendTestProbeReport(t, h.srv, hostOnline, "sum-on-2", 60)
	sendTestProbeReport(t, h.srv, hostFail, "sum-fail-2", 60)

	_ = doJSONReq(t, h.srv, http.MethodPost, "/api/v1/certificates/"+certCatch.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "admin",
	}, h.headers)
	_ = doJSONReq(t, h.srv, http.MethodPost, "/api/v1/certificates/"+certDepFail.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "admin",
	}, h.headers)

	listRec := doJSONReq(t, h.srv, http.MethodGet, "/api/v1/certificates", nil, h.headers)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/certificates failed: %d %s", listRec.Code, listRec.Body.String())
	}
	var payload protocol.ManagedCertificatesPayload
	_ = json.Unmarshal(listRec.Body.Bytes(), &payload)
	s := payload.Summary
	if s.Total != 5 || s.Issued != 4 || s.Pending != 0 ||
		s.ExpiringSoon != 1 || s.Failed != 1 || s.IssueFailed != 1 ||
		s.PendingCatchup != 1 || s.DeployFailed != 1 || s.AttentionCount != 4 {
		t.Fatalf("unexpected alert summary counts: %+v", s)
	}
}

func TestPGStore_CertificateSchedulerAndCatchup_Integration(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("OHP_DATABASE_URL"))
	if dsn == "" {
		t.Skip("OHP_DATABASE_URL not set; skipping live PostgreSQL certificate scheduler integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	pool, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("db.Connect: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}

	preExistingPlugins := make(map[string]bool)
	if rows, qErr := pool.Query(ctx, `SELECT id, enabled FROM plugin_configs`); qErr == nil {
		for rows.Next() {
			var id string
			var en bool
			if err := rows.Scan(&id, &en); err == nil {
				preExistingPlugins[id] = en
			}
		}
		rows.Close()
	}

	testActor := "pg-sched-" + NewID("act")
	hostOnlineID := "test-pg-sched-on-" + NewID("h")
	hostDiscID := "test-pg-sched-disc-" + NewID("h")
	var createdCertIDs, createdDNSIDs, createdACMEIDs []string

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		for _, id := range createdCertIDs {
			_, _ = pool.Exec(cleanCtx, `DELETE FROM dns_account_certificate_refs WHERE certificate_id = $1`, id)
			_, _ = pool.Exec(cleanCtx, `DELETE FROM managed_certificates WHERE id = $1`, id)
		}
		for _, id := range createdDNSIDs {
			_, _ = pool.Exec(cleanCtx, `DELETE FROM dns_provider_accounts WHERE id = $1`, id)
		}
		for _, id := range createdACMEIDs {
			_, _ = pool.Exec(cleanCtx, `DELETE FROM acme_accounts WHERE id = $1`, id)
		}
		_, _ = pool.Exec(cleanCtx, `DELETE FROM hosts WHERE id IN ($1, $2)`, hostOnlineID, hostDiscID)
		_, _ = pool.Exec(cleanCtx, `DELETE FROM audit_logs WHERE actor = $1 OR host_id IN ($2, $3) OR target_label LIKE 'pgsched.%'`, testActor, hostOnlineID, hostDiscID)
		for _, p := range RegisteredPlugins() {
			id := p.Manifest().ID
			if origEn, existed := preExistingPlugins[id]; existed {
				_, _ = pool.Exec(cleanCtx, `UPDATE plugin_configs SET enabled = $2 WHERE id = $1`, id, origEn)
			} else {
				_, _ = pool.Exec(cleanCtx, `DELETE FROM plugin_configs WHERE id = $1`, id)
			}
		}
	})

	store := NewPGStore(pool)
	cfg := DefaultConfig()
	cfg.AdminKey = testCertAdminKey
	cfg.SecretKeyHex = testPluginSecretKeyHex
	cfg.DisableLocalExec = true
	srv := NewServer(cfg, store)

	var clockMu sync.Mutex
	clock := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return clock
	}
	srv.SetClock(nowFn)

	ca := newMockACMEServer(t)
	ca.setNowFn(nowFn)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"pgsched.test": "zone-pgsched-1"})
	srv.SetACMEHTTPClient(ca.httpClient())
	srv.SetDNSProviderFactory(dnsSrv.providerFactory())
	srv.SetTXTLookup(func(_ context.Context, host string) ([]string, error) {
		return dnsSrv.txtValues(host), nil
	})
	srv.SetSSHRunner(func(_ context.Context, _ []byte, _ string, _ ...string) ([]byte, error) {
		return []byte("pg sched ssh ok\n"), nil
	})
	headers := map[string]string{HeaderAdminKey: testCertAdminKey}

	if err := srv.SyncRegisteredPlugins(ctx); err != nil {
		t.Fatalf("SyncRegisteredPlugins: %v", err)
	}
	en := true
	_ = doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/certificates", protocol.PatchPluginRequest{Enabled: &en}, headers)

	onlineReg := registerTestHostWithProbe(t, srv, store, headers, hostOnlineID, "PG Sched Online", "203.0.113.81", "root", nowFn(), true)
	discReg := registerTestHostWithProbe(t, srv, store, headers, hostDiscID, "PG Sched Disc", "203.0.113.82", "root", nowFn(), true)

	acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:         "PG Sched CA",
		CAProvider:   protocol.ACMECAProviderCustom,
		DirectoryURL: ca.directoryURL(),
		Email:        "pg-sched@pgsched.test",
		Actor:        testActor,
	}, headers)
	var acmeResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)
	createdACMEIDs = append(createdACMEIDs, acmeResp.Account.ID)

	dnsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "PG Sched CF",
		CloudflareAPIToken: "pg-sched-cf-token-6666",
		Actor:              testActor,
	}, headers)
	var dnsResp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)
	createdDNSIDs = append(createdDNSIDs, dnsResp.Account.ID)

	certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
		Name:                "pgsched.pgsched.test",
		ACMEAccountID:       acmeResp.Account.ID,
		Domains:             []string{"pgsched.pgsched.test"},
		DefaultDNSAccountID: dnsResp.Account.ID,
		AutoRenew:           ptrBool(true),
		RenewBeforeDays:     ptrInt(30),
		Actor:               testActor,
	}, headers)
	var certResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)
	certID := certResp.Certificate.ID
	createdCertIDs = append(createdCertIDs, certID)

	// Initial issuance.
	issueRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/issue", protocol.IssueManagedCertificateRequest{Actor: testActor}, headers)
	if issueRec.Code != http.StatusOK {
		t.Fatalf("PG initial issue failed: %d %s", issueRec.Code, issueRec.Body.String())
	}
	var issueResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(issueRec.Body.Bytes(), &issueResp)
	fp1 := issueResp.Certificate.CertFingerprint

	addT := func(hID, name string) string {
		r := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
			Name:       name,
			TargetType: protocol.CertDeployTargetTypeManagedHostFile,
			HostID:     hID,
			Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
				CertPath:     "/etc/nginx/ssl/pgsched/fullchain.pem",
				KeyPath:      "/etc/nginx/ssl/pgsched/privkey.pem",
				ReloadAction: protocol.CertHostReloadNginx,
			}),
			Actor: testActor,
		}, headers)
		if r.Code != http.StatusCreated {
			t.Fatalf("PG create target %s failed: %d %s", name, r.Code, r.Body.String())
		}
		var resp protocol.CertificateDeployTargetMutationResponse
		_ = json.Unmarshal(r.Body.Bytes(), &resp)
		return resp.Target.ID
	}
	onlineTargetID := addT(hostOnlineID, "PG Online Target")
	discTargetID := addT(hostDiscID, "PG Disc Target")

	// Advance 65 days (inside 30d renewal window); fail ACME once to verify PG backoff persistence!
	clockMu.Lock()
	clock = clock.Add(65 * 24 * time.Hour)
	clockMu.Unlock()
	sendTestProbeReport(t, srv, onlineReg, "pg-sched-on-65d", 25)
	ca.setFailNewOrder("pg transient failure")

	failSweep, err := srv.RunCertificateSweepNow(ctx)
	if err != nil || failSweep.RenewalFailedCount != 1 {
		t.Fatalf("PG expected 1 renewal failure, got %+v err=%v", failSweep, err)
	}
	storedAfterFail, err := store.GetManagedCertificate(ctx, certID)
	if err != nil || storedAfterFail.ConsecutiveFailures != 1 || storedAfterFail.NextRetryAt == nil {
		t.Fatalf("PG expected persisted consecutive_failures=1 & next_retry_at, got %+v err=%v", storedAfterFail, err)
	}

	// Recover CA & advance 16m past 15m backoff -> renew succeeds, online target synced, disconnected target blocked_disconnected!
	ca.setFailNewOrder("")
	clockMu.Lock()
	clock = clock.Add(16 * time.Minute)
	clockMu.Unlock()
	sendTestProbeReport(t, srv, onlineReg, "pg-sched-on-65d-16m", 25)

	okSweep, err := srv.RunCertificateSweepNow(ctx)
	if err != nil || okSweep.RenewedCount != 1 || okSweep.DeployedTargetCount != 1 || okSweep.BlockedTargetCount != 1 {
		t.Fatalf("PG expected renew=1 deploy=1 blocked=1, got %+v err=%v", okSweep, err)
	}
	storedAfterRenew, _ := store.GetManagedCertificate(ctx, certID)
	if storedAfterRenew.ConsecutiveFailures != 0 || storedAfterRenew.NextRetryAt != nil || storedAfterRenew.CertFingerprint == fp1 {
		t.Fatalf("PG expected reset failures/retry & rotated fingerprint, got %+v", storedAfterRenew)
	}
	fp2 := storedAfterRenew.CertFingerprint

	onT, _ := store.GetCertificateDeployTarget(ctx, certID, onlineTargetID)
	discT, _ := store.GetCertificateDeployTarget(ctx, certID, discTargetID)
	if onT.Status != protocol.CertDeployTargetStatusSynced || onT.LastDeployedFingerprint != fp2 || discT.Status != protocol.CertDeployTargetStatusBlockedDisconnected {
		t.Fatalf("PG unexpected target states after renewal: on=%+v disc=%+v", onT, discT)
	}

	// Host Disc recovers with valid probe report -> PG automatic catchup_deploy!
	clockMu.Lock()
	clock = clock.Add(15 * time.Second)
	clockMu.Unlock()
	sendTestProbeReport(t, srv, discReg, "pg-sched-disc-recovered", 25)

	discAfter, err := store.GetCertificateDeployTarget(ctx, certID, discTargetID)
	if err != nil || discAfter.Status != protocol.CertDeployTargetStatusSynced || discAfter.LastDeployedFingerprint != fp2 {
		t.Fatalf("PG expected disconnected target caught up to fp2 after probe recovery, got %+v err=%v", discAfter, err)
	}
}



