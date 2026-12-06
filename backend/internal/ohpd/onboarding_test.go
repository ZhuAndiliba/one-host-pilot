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
	"testing"
	"time"

	"one-host-pilot/backend/internal/db"
	"one-host-pilot/backend/internal/protocol"
	"one-host-pilot/backend/migrations"
)

func obStrPtr(v string) *string { return &v }
func obIntPtr(v int) *int       { return &v }

func newOnboardingTestServer(t *testing.T, adminKey, envProbeURL string) (*Server, *MemStore) {
	t.Helper()

	dir := t.TempDir()
	pubPath := filepath.Join(dir, "ohp_ed25519.pub")
	if err := os.WriteFile(pubPath, []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOhpOnboardingTestKey ohp-master\n"), 0o644); err != nil {
		t.Fatalf("write pubkey: %v", err)
	}
	keyPath := filepath.Join(dir, "ohp_ed25519")
	if err := os.WriteFile(keyPath, []byte("fake-test-key"), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	scriptPath := filepath.Join(dir, "install-probe.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/usr/bin/env bash\necho ok\n"), 0o644); err != nil {
		t.Fatalf("write install script: %v", err)
	}

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.AdminKey = adminKey
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cfg.SessionTTL = 2 * time.Hour
	cfg.MasterSSHPubkeyPath = pubPath
	cfg.MasterSSHKeyPath = keyPath
	cfg.MasterSSHKnownHosts = filepath.Join(dir, "known_hosts")
	cfg.DefaultProbeServerURL = envProbeURL
	cfg.InstallScriptPath = scriptPath
	cfg.DistDir = dir
	cfg.LocalHostID = "none"
	cfg.DisableLocalExec = true

	srv := NewServer(cfg, store)
	return srv, store
}

func TestOnboarding_FreshFlowCompleteZeroHostsAndReopen(t *testing.T) {
	const adminKey = "ohp_EnvInitialKey123456"
	srv, store := newOnboardingTestServer(t, adminKey, "http://your-master-ip:19114")
	clock := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	// 1. Unauthenticated requests to onboarding endpoints are rejected with 401.
	for _, ep := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/onboarding/status"},
		{http.MethodPut, "/api/v1/onboarding/config"},
		{http.MethodPost, "/api/v1/onboarding/complete"},
		{http.MethodPost, "/api/v1/onboarding/reopen"},
	} {
		rec := doReqWithCookie(t, srv, ep.method, ep.path, nil, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 unauthenticated for %s %s, got %d", ep.method, ep.path, rec.Code)
		}
	}

	// 2. Login via env key and inspect fresh onboarding status.
	loginRec := doReqWithCookie(t, srv, http.MethodPost, "/api/v1/auth/login", protocol.AuthLoginRequest{Key: adminKey}, nil)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", loginRec.Code, loginRec.Body.String())
	}
	cookie := findCookie(loginRec.Result().Cookies(), SessionCookieName)
	if cookie == nil {
		t.Fatal("expected session cookie after login")
	}

	stRec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/onboarding/status", nil, nil, cookie)
	if stRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/onboarding/status failed: %d %s", stRec.Code, stRec.Body.String())
	}
	var st protocol.OnboardingStatusResponse
	if err := json.Unmarshal(stRec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if st.Completed || st.CompletedAt != nil {
		t.Fatalf("fresh onboarding must start incomplete, got completed=%v completedAt=%v", st.Completed, st.CompletedAt)
	}
	if st.CurrentStep != 1 {
		t.Fatalf("expected currentStep=1, got %d", st.CurrentStep)
	}
	if st.ProbeServerURL != "http://your-master-ip:19114" || !st.ProbeServerURLIsPlaceholder {
		t.Fatalf("expected placeholder probeServerUrl, got url=%q isPlaceholder=%v", st.ProbeServerURL, st.ProbeServerURLIsPlaceholder)
	}
	if st.EnvProbeServerURL != "http://your-master-ip:19114" {
		t.Fatalf("expected envProbeServerUrl, got %q", st.EnvProbeServerURL)
	}
	if st.AdminKeySource != "env" || st.AdminKeyUpdatedAt != nil {
		t.Fatalf("expected adminKeySource=env and nil adminKeyUpdatedAt, got source=%q updatedAt=%v", st.AdminKeySource, st.AdminKeyUpdatedAt)
	}
	if !st.Checks.Database || !st.Checks.MasterSSHKey || st.Checks.ClaudeRunner {
		t.Fatalf("unexpected checks: %+v", st.Checks)
	}
	if !strings.HasPrefix(st.MasterSSHPubkey, "ssh-ed25519 ") {
		t.Fatalf("expected masterSshPubkey, got %q", st.MasterSSHPubkey)
	}
	if st.HostCount != 0 || st.OnlineHostCount != 0 || st.SkippedSteps == nil || len(st.SkippedSteps) != 0 {
		t.Fatalf("unexpected initial counts/skippedSteps: %+v", st)
	}

	// 3. Completing while still on placeholder URL MUST fail with 400.
	badComplete := doReqWithCookie(t, srv, http.MethodPost, "/api/v1/onboarding/complete", nil, nil, cookie)
	if badComplete.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 completing with placeholder URL, got %d (%s)", badComplete.Code, badComplete.Body.String())
	}

	// 4. Reject explicit placeholder or non-http(s) URL in PUT /config.
	for _, invalidURL := range []string{"http://your-master-ip:19114", "ftp://203.0.113.10:19114", "not-a-url"} {
		badCfg := doReqWithCookie(t, srv, http.MethodPut, "/api/v1/onboarding/config", protocol.UpdateOnboardingConfigRequest{
			ProbeServerURL: obStrPtr(invalidURL),
		}, nil, cookie)
		if badCfg.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid probeServerUrl %q, got %d (%s)", invalidURL, badCfg.Code, badCfg.Body.String())
		}
	}

	// 5. Complete with valid probeServerUrl and 0 hosts (skippedSteps: ["hosts"]) — honors user decision A1!
	skipped := []string{"hosts", "hosts"}
	compRec := doReqWithCookie(t, srv, http.MethodPost, "/api/v1/onboarding/complete", protocol.CompleteOnboardingRequest{
		ProbeServerURL: obStrPtr("http://203.0.113.10:19114/"),
		SkippedSteps:   &skipped,
	}, nil, cookie)
	if compRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on complete with 0 hosts, got %d (%s)", compRec.Code, compRec.Body.String())
	}
	var comp protocol.OnboardingStatusResponse
	_ = json.Unmarshal(compRec.Body.Bytes(), &comp)
	if !comp.Completed || comp.CompletedAt == nil || comp.CurrentStep != 4 {
		t.Fatalf("expected completed=true step=4, got %+v", comp)
	}
	if comp.ProbeServerURL != "http://203.0.113.10:19114" || comp.ProbeServerURLIsPlaceholder {
		t.Fatalf("expected normalized probeServerUrl without trailing slash, got %+v", comp)
	}
	if len(comp.SkippedSteps) != 1 || comp.SkippedSteps[0] != "hosts" {
		t.Fatalf("expected deduplicated skippedSteps=[hosts], got %v", comp.SkippedSteps)
	}
	if comp.HostCount != 0 {
		t.Fatalf("expected hostCount=0, got %d", comp.HostCount)
	}

	// 6. Reopen onboarding -> completed=false, currentStep=1, preserves probeServerUrl and skippedSteps!
	reopenRec := doReqWithCookie(t, srv, http.MethodPost, "/api/v1/onboarding/reopen", nil, nil, cookie)
	if reopenRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on reopen, got %d (%s)", reopenRec.Code, reopenRec.Body.String())
	}
	var reopened protocol.OnboardingStatusResponse
	_ = json.Unmarshal(reopenRec.Body.Bytes(), &reopened)
	if reopened.Completed || reopened.CompletedAt != nil || reopened.CurrentStep != 1 {
		t.Fatalf("expected reopened incomplete state step=1, got %+v", reopened)
	}
	if reopened.ProbeServerURL != "http://203.0.113.10:19114" {
		t.Fatalf("reopen must preserve probeServerUrl, got %q", reopened.ProbeServerURL)
	}
	if len(reopened.SkippedSteps) != 1 || reopened.SkippedSteps[0] != "hosts" {
		t.Fatalf("reopen must preserve skippedSteps, got %v", reopened.SkippedSteps)
	}

	// Verify audit trail captured onboarding_complete and onboarding_reopen.
	audits, _ := store.ListAuditLogs(context.Background(), "", 20)
	var sawComplete, sawReopen bool
	for _, a := range audits {
		if a.Action == "onboarding_complete" {
			sawComplete = true
		}
		if a.Action == "onboarding_reopen" {
			sawReopen = true
		}
	}
	if !sawComplete || !sawReopen {
		t.Fatalf("expected onboarding_complete & onboarding_reopen audits, got complete=%v reopen=%v", sawComplete, sawReopen)
	}
}

func TestOnboarding_DBAdminKeyOverrideRotationSessionAndForceEnvEscapeHatch(t *testing.T) {
	const (
		envKey  = "ohp_EnvBootstrapKey_1111"
		dbKey1  = "ohp_CustomDBKey_22222222"
		dbKey2  = "ohp_RotatedDBKey_3333333"
		shortKw = "1234567"
	)

	srv, store := newOnboardingTestServer(t, envKey, "http://203.0.113.10:19114")
	clock := time.Date(2026, 12, 6, 11, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	// 1. Login with initial .env key.
	loginRec := doReqWithCookie(t, srv, http.MethodPost, "/api/v1/auth/login", protocol.AuthLoginRequest{Key: envKey}, nil)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("initial env login failed: %d", loginRec.Code)
	}
	oldCookie := findCookie(loginRec.Result().Cookies(), SessionCookieName)
	if oldCookie == nil {
		t.Fatal("expected initial session cookie")
	}

	// 2. Reject short newAdminKey (< 8 chars).
	shortRec := doReqWithCookie(t, srv, http.MethodPut, "/api/v1/onboarding/config", protocol.UpdateOnboardingConfigRequest{
		NewAdminKey: obStrPtr(shortKw),
	}, nil, oldCookie)
	if shortRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for short newAdminKey, got %d", shortRec.Code)
	}

	// 3. During incomplete onboarding, setting newAdminKey succeeds without requiring currentAdminKey,
	//    persists PBKDF2-HMAC-SHA256 hash in DB, invalidates old cookie, and returns a fresh working cookie!
	putRec := doReqWithCookie(t, srv, http.MethodPut, "/api/v1/onboarding/config", protocol.UpdateOnboardingConfigRequest{
		NewAdminKey: obStrPtr(dbKey1),
		CurrentStep: obIntPtr(2),
	}, nil, oldCookie)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/onboarding/config rotate failed: %d %s", putRec.Code, putRec.Body.String())
	}
	if strings.Contains(putRec.Body.String(), dbKey1) || strings.Contains(putRec.Body.String(), "pbkdf2-sha256-v1") {
		t.Fatalf("SECURITY VIOLATION: admin key or hash leaked in onboarding response: %s", putRec.Body.String())
	}
	var st protocol.OnboardingStatusResponse
	_ = json.Unmarshal(putRec.Body.Bytes(), &st)
	if st.AdminKeySource != "db" || st.AdminKeyUpdatedAt == nil || st.CurrentStep != 2 {
		t.Fatalf("expected adminKeySource=db step=2, got %+v", st)
	}

	// Inspect stored hash format directly in store.
	storedRec, err := store.GetSystemOnboarding(context.Background())
	if err != nil {
		t.Fatalf("GetSystemOnboarding: %v", err)
	}
	if !strings.HasPrefix(storedRec.AdminKeyHash, "pbkdf2-sha256-v1$210000$") {
		t.Fatalf("unexpected PBKDF2 hash format: %q", storedRec.AdminKeyHash)
	}
	if strings.Contains(storedRec.AdminKeyHash, dbKey1) {
		t.Fatal("SECURITY VIOLATION: plaintext key stored in admin_key_hash")
	}

	// Old cookie MUST be rejected immediately after key rotation.
	if rec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/hosts", nil, nil, oldCookie); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for pre-rotation cookie, got %d", rec.Code)
	}

	// Fresh cookie returned by PUT /api/v1/onboarding/config MUST work immediately!
	newCookie := findCookie(putRec.Result().Cookies(), SessionCookieName)
	if newCookie == nil || newCookie.Value == "" || newCookie.Value == oldCookie.Value {
		t.Fatalf("expected fresh rotated session cookie, got %+v", newCookie)
	}
	if rec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/hosts", nil, nil, newCookie); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with rotated cookie, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Old .env key MUST fail login & header auth; new DB key MUST succeed.
	if rec := doReqWithCookie(t, srv, http.MethodPost, "/api/v1/auth/login", protocol.AuthLoginRequest{Key: envKey}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when logging in with overridden env key, got %d", rec.Code)
	}
	if rec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/hosts", nil, map[string]string{HeaderAdminKey: envKey}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with overridden env key header, got %d", rec.Code)
	}
	if rec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/hosts", nil, map[string]string{HeaderAdminKey: dbKey1}); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with new DB key header, got %d", rec.Code)
	}

	// 4. Complete onboarding -> post-completion key rotation MUST require valid currentAdminKey!
	compRec := doReqWithCookie(t, srv, http.MethodPost, "/api/v1/onboarding/complete", nil, nil, newCookie)
	if compRec.Code != http.StatusOK {
		t.Fatalf("complete onboarding failed: %d %s", compRec.Code, compRec.Body.String())
	}

	missingCur := doReqWithCookie(t, srv, http.MethodPut, "/api/v1/onboarding/config", protocol.UpdateOnboardingConfigRequest{
		NewAdminKey: obStrPtr(dbKey2),
	}, nil, newCookie)
	if missingCur.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when rotating post-completion without currentAdminKey, got %d", missingCur.Code)
	}

	wrongCur := doReqWithCookie(t, srv, http.MethodPut, "/api/v1/onboarding/config", protocol.UpdateOnboardingConfigRequest{
		CurrentAdminKey: obStrPtr(envKey),
		NewAdminKey:     obStrPtr(dbKey2),
	}, nil, newCookie)
	if wrongCur.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when rotating post-completion with wrong currentAdminKey, got %d", wrongCur.Code)
	}

	rot2 := doReqWithCookie(t, srv, http.MethodPut, "/api/v1/onboarding/config", protocol.UpdateOnboardingConfigRequest{
		CurrentAdminKey: obStrPtr(dbKey1),
		NewAdminKey:     obStrPtr(dbKey2),
	}, nil, newCookie)
	if rot2.Code != http.StatusOK {
		t.Fatalf("expected 200 when rotating post-completion with valid currentAdminKey, got %d (%s)", rot2.Code, rot2.Body.String())
	}
	cookie2 := findCookie(rot2.Result().Cookies(), SessionCookieName)
	if cookie2 == nil || cookie2.Value == newCookie.Value {
		t.Fatalf("expected second rotated session cookie, got %+v", cookie2)
	}
	if rec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/hosts", nil, nil, newCookie); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for old cookie after second rotation, got %d", rec.Code)
	}
	if rec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/hosts", nil, nil, cookie2); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for second rotated cookie, got %d", rec.Code)
	}

	// 5. Emergency escape hatch: OHP_FORCE_ENV_ADMIN_KEY=true restores env key immediately!
	t.Setenv("OHP_FORCE_ENV_ADMIN_KEY", "true")
	if rec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/hosts", nil, map[string]string{HeaderAdminKey: dbKey2}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for DB key when OHP_FORCE_ENV_ADMIN_KEY=true, got %d", rec.Code)
	}
	if rec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/hosts", nil, map[string]string{HeaderAdminKey: envKey}); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for env key when OHP_FORCE_ENV_ADMIN_KEY=true, got %d", rec.Code)
	}
	escStatusRec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/onboarding/status", nil, map[string]string{HeaderAdminKey: envKey})
	var escStatus protocol.OnboardingStatusResponse
	_ = json.Unmarshal(escStatusRec.Body.Bytes(), &escStatus)
	if escStatus.AdminKeySource != "env" {
		t.Fatalf("expected adminKeySource=env under OHP_FORCE_ENV_ADMIN_KEY=true, got %q", escStatus.AdminKeySource)
	}

	// Verify audit logs NEVER contain raw admin keys or PBKDF2 hashes.
	audits, _ := store.ListAuditLogs(context.Background(), "", 50)
	for _, a := range audits {
		for _, secret := range []string{envKey, dbKey1, dbKey2, storedRec.AdminKeyHash} {
			if strings.Contains(a.Detail, secret) {
				t.Fatalf("SECURITY VIOLATION: secret leaked in audit log: %+v", a)
			}
		}
	}
}

func TestOnboarding_EffectiveProbeServerURLOverridesEnvInKernelInfoAndRemoteInstall(t *testing.T) {
	const adminKey = "ohp_ProbeURLTestKey1234"
	srv, store := newOnboardingTestServer(t, adminKey, "http://your-master-ip:19114")
	clock := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	authHdr := map[string]string{HeaderAdminKey: adminKey}

	// 1. Before DB override, /api/v1/kernel/info returns env default.
	kBeforeRec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/kernel/info", nil, authHdr)
	if kBeforeRec.Code != http.StatusOK {
		t.Fatalf("kernel/info failed: %d", kBeforeRec.Code)
	}
	var kBefore protocol.KernelInfoResponse
	_ = json.Unmarshal(kBeforeRec.Body.Bytes(), &kBefore)
	if kBefore.DefaultProbeServerURL != "http://your-master-ip:19114" {
		t.Fatalf("expected initial env URL in kernel/info, got %q", kBefore.DefaultProbeServerURL)
	}

	// 2. Save DB probeServerUrl override via PUT /api/v1/onboarding/config.
	putRec := doReqWithCookie(t, srv, http.MethodPut, "/api/v1/onboarding/config", protocol.UpdateOnboardingConfigRequest{
		ProbeServerURL: obStrPtr("https://probe.example.org/"),
	}, authHdr)
	if putRec.Code != http.StatusOK {
		t.Fatalf("update probeServerUrl failed: %d %s", putRec.Code, putRec.Body.String())
	}

	// 3. /api/v1/kernel/info now reflects the DB override (trailing slash trimmed).
	kAfterRec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/kernel/info", nil, authHdr)
	var kAfter protocol.KernelInfoResponse
	_ = json.Unmarshal(kAfterRec.Body.Bytes(), &kAfter)
	if kAfter.DefaultProbeServerURL != "https://probe.example.org" {
		t.Fatalf("expected DB-overridden URL in kernel/info, got %q", kAfter.DefaultProbeServerURL)
	}

	// 4. Remote probe install without explicit serverUrl uses DB-overridden probeServerUrl.
	cred, _ := GenerateCredential("host-remote-1")
	_, _ = store.RegisterHost(context.Background(), protocol.RegisterHostRequest{
		ID:   "host-remote-1",
		Name: "Remote Node",
		IP:   "203.0.113.55",
	}, cred, clock)
	_, _ = store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID:  "host-remote-1",
		SSHHost: "203.0.113.55",
		SSHPort: 22,
		SSHUser: "root",
	}, clock)

	var capturedCmd string
	srv.SetSSHRunner(func(_ context.Context, _ []byte, _ string, args ...string) ([]byte, error) {
		capturedCmd = strings.Join(args, " ")
		return []byte("installed"), nil
	})

	instRec := doReqWithCookie(t, srv, http.MethodPost, "/api/v1/hosts/host-remote-1/probe/remote-install", protocol.RemoteInstallProbeRequest{
		ViaConfirmation: true,
	}, authHdr)
	if instRec.Code != http.StatusOK {
		t.Fatalf("remote-install failed: %d %s", instRec.Code, instRec.Body.String())
	}
	if !strings.Contains(capturedCmd, "https://probe.example.org") {
		t.Fatalf("expected remote install command to use DB-overridden probeServerUrl, got cmd=%q", capturedCmd)
	}
}

func TestOnboarding_ClaudeRunnerCheckAndProbeOnlyIsolation(t *testing.T) {
	// Fake healthy claude runner for checks.claudeRunner = true.
	runnerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cliVersion": "2.1.336 (Claude Code)"})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer runnerSrv.Close()

	const adminKey = "ohp_IsoTestKey_99999"
	srv, _ := newOnboardingTestServer(t, adminKey, "http://203.0.113.10:19114")
	srv.cfg.ClaudeRunnerURL = runnerSrv.URL

	// 1. Main API sees checks.claudeRunner = true.
	stRec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/onboarding/status", nil, map[string]string{HeaderAdminKey: adminKey})
	if stRec.Code != http.StatusOK {
		t.Fatalf("status failed: %d", stRec.Code)
	}
	var st protocol.OnboardingStatusResponse
	_ = json.Unmarshal(stRec.Body.Bytes(), &st)
	if !st.Checks.ClaudeRunner {
		t.Fatalf("expected checks.claudeRunner=true, got %+v", st.Checks)
	}

	// 2. :19114 ProbeOnlyHandler MUST return 404 on ALL onboarding routes!
	probeH := srv.ProbeOnlyHandler()
	for _, ep := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/onboarding/status"},
		{http.MethodPut, "/api/v1/onboarding/config"},
		{http.MethodPost, "/api/v1/onboarding/complete"},
		{http.MethodPost, "/api/v1/onboarding/reopen"},
	} {
		rec := doReqWithCookie(t, probeH, ep.method, ep.path, nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 on ProbeOnlyHandler for %s %s, got %d", ep.method, ep.path, rec.Code)
		}
	}
}

func TestOnboarding_Migration021EmbeddedAndLegacyAutoComplete(t *testing.T) {
	files, err := db.ListMigrations(migrations.FS)
	if err != nil {
		t.Fatalf("ListMigrations: %v", err)
	}
	found := false
	for _, f := range files {
		if f == "021_system_onboarding.sql" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected 021_system_onboarding.sql in embedded migrations, got %v", files)
	}

	rawSQL, err := fs.ReadFile(migrations.FS, "021_system_onboarding.sql")
	if err != nil {
		t.Fatalf("read 021_system_onboarding.sql: %v", err)
	}
	sqlText := string(rawSQL)
	if !strings.Contains(sqlText, "CASE WHEN EXISTS (SELECT 1 FROM hosts LIMIT 1) THEN NOW() ELSE NULL END") {
		t.Fatalf("migration 021 missing legacy host auto-complete guard:\n%s", sqlText)
	}

	// If a live PostgreSQL URL is provided, execute migration 021 inside rolled-back
	// pg_temp schemas to verify BOTH empty DB (completed_at IS NULL) and legacy DB
	// with >=1 host (completed_at IS NOT NULL) with ZERO side effects!
	dsn := strings.TrimSpace(os.Getenv("OHP_DATABASE_URL"))
	if dsn == "" {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	defer pool.Close()

	runScenario := func(name string, seedHost bool) {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatalf("%s: begin tx: %v", name, err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		if _, err := tx.Exec(ctx, `CREATE TEMP TABLE hosts (id TEXT PRIMARY KEY) ON COMMIT DROP`); err != nil {
			t.Fatalf("%s: create temp hosts: %v", name, err)
		}
		if _, err := tx.Exec(ctx, `SET LOCAL search_path TO pg_temp`); err != nil {
			t.Fatalf("%s: set search_path: %v", name, err)
		}
		if seedHost {
			if _, err := tx.Exec(ctx, `INSERT INTO hosts (id) VALUES ('existing-prod-host')`); err != nil {
				t.Fatalf("%s: insert temp host: %v", name, err)
			}
		}
		if _, err := tx.Exec(ctx, sqlText); err != nil {
			t.Fatalf("%s: exec 021 migration: %v", name, err)
		}
		// Run a second time to assert idempotency.
		if _, err := tx.Exec(ctx, sqlText); err != nil {
			t.Fatalf("%s: re-exec 021 migration: %v", name, err)
		}

		var completedAt *time.Time
		if err := tx.QueryRow(ctx, `SELECT completed_at FROM system_onboarding WHERE id = 1`).Scan(&completedAt); err != nil {
			t.Fatalf("%s: query completed_at: %v", name, err)
		}
		if seedHost && completedAt == nil {
			t.Fatalf("%s: expected completed_at IS NOT NULL when hosts table has >= 1 row", name)
		}
		if !seedHost && completedAt != nil {
			t.Fatalf("%s: expected completed_at IS NULL on fresh empty hosts table, got %v", name, completedAt)
		}
	}

	runScenario("fresh-empty-db", false)
	runScenario("legacy-db-with-host", true)
}
