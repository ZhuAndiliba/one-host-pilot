package ohpd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

func newAuthTestServer(t *testing.T, adminKey string) (*Server, *MemStore) {
	t.Helper()
	tmp := t.TempDir()
	distDir := filepath.Join(tmp, "dist")
	_ = os.MkdirAll(distDir, 0o755)
	_ = os.WriteFile(filepath.Join(distDir, "ohp-probe-linux-amd64"), []byte("ELF-PROBE"), 0o644)
	scriptPath := filepath.Join(tmp, "install-probe.sh")
	_ = os.WriteFile(scriptPath, []byte("#!/usr/bin/env bash\necho ok\n"), 0o755)
	pubPath := filepath.Join(tmp, "ohp_ed25519.pub")
	_ = os.WriteFile(pubPath, []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAuthTestPubKey ohp-master@test\n"), 0o644)

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.AdminKey = adminKey
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cfg.SessionTTL = 2 * time.Hour
	cfg.DistDir = distDir
	cfg.InstallScriptPath = scriptPath
	cfg.MasterSSHPubkeyPath = pubPath

	srv := NewServer(cfg, store)
	return srv, store
}

func doReqWithCookie(t *testing.T, h http.Handler, method, path string, body any, headers map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.RemoteAddr = "198.51.100.77:54321"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestAdminAuth_DefaultDenyPublicPathsAndProbeReportUnaffected(t *testing.T) {
	const adminKey = "ohp_TestAdminKey1234567890AB"
	srv, store := newAuthTestServer(t, adminKey)
	t0 := time.Date(2026, 12, 1, 21, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return t0 })

	// Seed a host & probe credential directly in store so we can test /api/v1/probe/report
	// without admin credentials.
	cred, err := GenerateCredential("host-auth-1")
	if err != nil {
		t.Fatalf("gen cred: %v", err)
	}
	reg, err := store.RegisterHost(context.Background(), protocol.RegisterHostRequest{
		ID:   "host-auth-1",
		Name: "Auth Test Host",
	}, cred, t0)
	if err != nil {
		t.Fatalf("register host: %v", err)
	}

	// 1. Unauthenticated protected endpoints MUST return 401.
	protectedPaths := []string{
		"/api/v1/hosts",
		"/api/v1/hosts/host-auth-1",
		"/api/v1/plugins",
		"/api/v1/kernel/info",
		"/api/v1/hosts/host-auth-1/bt/overview",
		"/api/v1/audit",
		"/api/v1/services",
		"/api/v1/domains",
	}
	for _, p := range protectedPaths {
		rec := doReqWithCookie(t, srv, http.MethodGet, p, nil, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for unauthenticated GET %s, got %d (%s)", p, rec.Code, rec.Body.String())
		}
	}

	// 2. Public endpoints succeed without admin cookie.
	if rec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/health", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/v1/health, got %d", rec.Code)
	}
	statusRec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/auth/status", nil, nil)
	if statusRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/v1/auth/status, got %d", statusRec.Code)
	}
	var st protocol.AuthStatusResponse
	_ = json.Unmarshal(statusRec.Body.Bytes(), &st)
	if !st.AuthEnabled || st.Authenticated {
		t.Fatalf("expected authEnabled=true authenticated=false, got %+v", st)
	}

	if rec := doReqWithCookie(t, srv, http.MethodGet, "/install/probe.sh", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /install/probe.sh, got %d", rec.Code)
	}
	if rec := doReqWithCookie(t, srv, http.MethodHead, "/install/bin/ohp-probe-linux-amd64", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on HEAD /install/bin/ohp-probe-linux-amd64, got %d", rec.Code)
	}

	// Probe report uses its own per-host bearer auth and succeeds without admin cookie.
	rep := protocol.ProbeReport{
		HostID:        "host-auth-1",
		CredentialID:  reg.CredentialID,
		Seq:           1,
		CollectedAt:   t0,
		PayloadDigest: "sha256:probe-ok",
	}
	repRec := doReqWithCookie(t, srv, http.MethodPost, "/api/v1/probe/report", rep, probeHeaders(reg))
	if repRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/v1/probe/report without admin cookie, got %d: %s", repRec.Code, repRec.Body.String())
	}

	// CORS preflight OPTIONS works cleanly with Allow-Credentials.
	optRec := doReqWithCookie(t, srv, http.MethodOptions, "/api/v1/hosts", nil, map[string]string{
		"Origin": "http://localhost:5173",
	})
	if optRec.Code != http.StatusNoContent || optRec.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("unexpected CORS preflight response: code=%d headers=%v", optRec.Code, optRec.Header())
	}
}

func TestAdminAuth_LoginRateLimitCookieTamperExpiryBearerAndLogout(t *testing.T) {
	const adminKey = "ohp_SuperSecretAdminKey987654"
	srv, store := newAuthTestServer(t, adminKey)
	clock := time.Date(2026, 12, 1, 21, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	// 1. 10 failed login attempts return 401; the 11th returns 429 Too Many Requests.
	for i := 1; i <= 10; i++ {
		rec := doReqWithCookie(t, srv, http.MethodPost, "/api/v1/auth/login", protocol.AuthLoginRequest{
			Key: "wrong-key-attempt",
		}, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d (%s)", i, rec.Code, rec.Body.String())
		}
	}
	rateLimited := doReqWithCookie(t, srv, http.MethodPost, "/api/v1/auth/login", protocol.AuthLoginRequest{
		Key: adminKey, // even valid key is rate-limited until window expires
	}, nil)
	if rateLimited.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after 10 failures, got %d (%s)", rateLimited.Code, rateLimited.Body.String())
	}

	// 2. Advance past 5-minute window -> valid login succeeds and sets HttpOnly SameSite=Lax cookie.
	clock = clock.Add(6 * time.Minute)
	loginRec := doReqWithCookie(t, srv, http.MethodPost, "/api/v1/auth/login", protocol.AuthLoginRequest{
		Key: adminKey,
	}, nil)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid login, got %d (%s)", loginRec.Code, loginRec.Body.String())
	}
	sessionCookie := findCookie(loginRec.Result().Cookies(), SessionCookieName)
	if sessionCookie == nil || sessionCookie.Value == "" {
		t.Fatalf("expected %s cookie to be set", SessionCookieName)
	}
	if !sessionCookie.HttpOnly || sessionCookie.SameSite != http.SameSiteLaxMode || sessionCookie.Path != "/" {
		t.Fatalf("unexpected cookie flags: HttpOnly=%v SameSite=%v Path=%q", sessionCookie.HttpOnly, sessionCookie.SameSite, sessionCookie.Path)
	}

	// 3. Subsequent protected API calls succeed with cookie.
	if rec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/hosts", nil, nil, sessionCookie); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/v1/hosts with valid cookie, got %d", rec.Code)
	}
	stRec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/auth/status", nil, nil, sessionCookie)
	var st protocol.AuthStatusResponse
	_ = json.Unmarshal(stRec.Body.Bytes(), &st)
	if !st.AuthEnabled || !st.Authenticated || st.ExpiresAt == "" {
		t.Fatalf("expected authenticated status with expiresAt, got %+v", st)
	}

	// 4. Tampered cookie -> 401.
	tampered := &http.Cookie{Name: SessionCookieName, Value: sessionCookie.Value[:len(sessionCookie.Value)-2] + "ff"}
	if rec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/hosts", nil, nil, tampered); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for tampered cookie, got %d", rec.Code)
	}

	// 5. Expired cookie -> 401.
	clock = clock.Add(3 * time.Hour) // SessionTTL is 2h
	if rec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/hosts", nil, nil, sessionCookie); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for expired cookie, got %d", rec.Code)
	}

	// 6. Alternative Authorization: Bearer <OHP_ADMIN_KEY> & X-OHP-Admin-Key -> 200.
	if rec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/plugins", nil, map[string]string{
		"Authorization": "Bearer " + adminKey,
	}); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with Bearer admin key, got %d", rec.Code)
	}
	if rec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/kernel/info", nil, map[string]string{
		HeaderAdminKey: adminKey,
	}); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with X-OHP-Admin-Key header, got %d", rec.Code)
	}

	// 7. Re-login and logout -> clears cookie (MaxAge=-1), subsequent unauthenticated call -> 401.
	login2 := doReqWithCookie(t, srv, http.MethodPost, "/api/v1/auth/login", protocol.AuthLoginRequest{Key: adminKey}, nil)
	cookie2 := findCookie(login2.Result().Cookies(), SessionCookieName)
	logoutRec := doReqWithCookie(t, srv, http.MethodPost, "/api/v1/auth/logout", nil, nil, cookie2)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on logout, got %d", logoutRec.Code)
	}
	cleared := findCookie(logoutRec.Result().Cookies(), SessionCookieName)
	if cleared == nil || cleared.MaxAge >= 0 || cleared.Value != "" {
		t.Fatalf("expected logout to clear ohp_session cookie, got %+v", cleared)
	}
	if rec := doReqWithCookie(t, srv, http.MethodGet, "/api/v1/hosts", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", rec.Code)
	}

	// 8. Verify audit logs recorded auth_login (blocked & success) and auth_logout, with ZERO raw adminKey leaks!
	audits, _ := store.ListAuditLogs(context.Background(), "", 50)
	var sawBlocked, sawLoginOK, sawLogout bool
	for _, a := range audits {
		if strings.Contains(a.Detail, adminKey) {
			t.Fatalf("SECURITY VIOLATION: admin key leaked in audit log: %+v", a)
		}
		if a.Action == "auth_login" && a.Result == protocol.AuditResultBlocked {
			sawBlocked = true
		}
		if a.Action == "auth_login" && a.Result == protocol.AuditResultSuccess {
			sawLoginOK = true
		}
		if a.Action == "auth_logout" && a.Result == protocol.AuditResultSuccess {
			sawLogout = true
		}
	}
	if !sawBlocked || !sawLoginOK || !sawLogout {
		t.Fatalf("expected auth audit entries: blocked=%v loginOK=%v logout=%v", sawBlocked, sawLoginOK, sawLogout)
	}
}

func TestProbeOnlyHandler_IsolatesAdminRoutes(t *testing.T) {
	srv, store := newAuthTestServer(t, "ohp_AdminSecretKey")
	t0 := time.Date(2026, 12, 1, 21, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return t0 })

	cred, _ := GenerateCredential("host-probe-only")
	reg, _ := store.RegisterHost(context.Background(), protocol.RegisterHostRequest{
		ID:   "host-probe-only",
		Name: "Probe Only Host",
	}, cred, t0)

	h := srv.ProbeOnlyHandler()

	// Allowed probe-only routes succeed.
	if rec := doReqWithCookie(t, h, http.MethodGet, "/api/v1/health", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on probe-only /api/v1/health, got %d", rec.Code)
	}
	if rec := doReqWithCookie(t, h, http.MethodGet, "/install/probe.sh", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on probe-only /install/probe.sh, got %d", rec.Code)
	}
	if rec := doReqWithCookie(t, h, http.MethodHead, "/install/bin/ohp-probe-linux-amd64", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on probe-only /install/bin/ohp-probe-linux-amd64, got %d", rec.Code)
	}
	repRec := doReqWithCookie(t, h, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID:        "host-probe-only",
		CredentialID:  reg.CredentialID,
		Seq:           1,
		CollectedAt:   t0,
		PayloadDigest: "sha256:po-1",
	}, probeHeaders(reg))
	if repRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on probe-only /api/v1/probe/report, got %d", repRec.Code)
	}

	// Admin routes MUST return 404 (not registered at all on ProbeOnlyHandler).
	for _, adminPath := range []string{"/api/v1/hosts", "/api/v1/plugins", "/api/v1/kernel/info", "/api/v1/auth/login", "/api/v1/onboarding/status"} {
		rec := doReqWithCookie(t, h, http.MethodGet, adminPath, nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for %s on ProbeOnlyHandler, got %d", adminPath, rec.Code)
		}
	}
}

func TestAdminKeyHash_PBKDF2FormatAndVerify(t *testing.T) {
	h1, err := hashAdminKey("ohp_SecretKey_Alpha99")
	if err != nil {
		t.Fatalf("hashAdminKey: %v", err)
	}
	h2, err := hashAdminKey("ohp_SecretKey_Alpha99")
	if err != nil {
		t.Fatalf("hashAdminKey 2: %v", err)
	}
	if h1 == h2 {
		t.Fatal("expected distinct random salts for identical keys")
	}
	parts := strings.Split(h1, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256-v1" || parts[1] != "210000" || len(parts[2]) != 32 || len(parts[3]) != 64 {
		t.Fatalf("unexpected PBKDF2 hash format: %q", h1)
	}
	if !verifyAdminKeyHash(h1, "ohp_SecretKey_Alpha99") {
		t.Fatal("expected valid key to verify")
	}
	if verifyAdminKeyHash(h1, "ohp_SecretKey_Wrong99") {
		t.Fatal("expected wrong key to fail verification")
	}
	if verifyAdminKeyHash("invalid-hash", "ohp_SecretKey_Alpha99") {
		t.Fatal("expected malformed hash to fail verification")
	}
}
