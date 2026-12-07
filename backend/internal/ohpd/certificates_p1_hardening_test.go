package ohpd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"one-host-pilot/backend/internal/protocol"
)

func TestACMEHTTPClient_RejectsNonHTTPSRedirectsAndMetadataSSRF(t *testing.T) {
	client := newDefaultACMEHTTPClient()

	// 1. Plaintext HTTP request must be rejected immediately by httpsOnlyRoundTripper.
	if _, err := client.Get("http://acme.example.test/directory"); err == nil || !strings.Contains(err.Error(), "https://") {
		t.Fatalf("expected https-only rejection for plaintext http URL, got %v", err)
	}

	// 2. Link-local cloud metadata IP (169.254.169.254) must be blocked by safeACMEDialContext.
	if _, err := client.Get("https://169.254.169.254/latest/meta-data/"); err == nil || !strings.Contains(err.Error(), "拦截") {
		t.Fatalf("expected metadata SSRF block for 169.254.169.254, got %v", err)
	}

	// 3. HTTPS -> HTTP redirect downgrade must be rejected by CheckRedirect.
	httpSink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("downgraded HTTP redirect target must never be reached")
		w.WriteHeader(http.StatusOK)
	}))
	defer httpSink.Close()

	httpsRedirector := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, httpSink.URL+"/leaked", http.StatusFound)
	}))
	defer httpsRedirector.Close()

	redirClient := httpsRedirector.Client()
	redirClient.Transport = httpsOnlyRoundTripper{base: redirClient.Transport}
	redirClient.CheckRedirect = client.CheckRedirect
	if _, err := redirClient.Get(httpsRedirector.URL + "/directory"); err == nil || !strings.Contains(err.Error(), "https://") {
		t.Fatalf("expected HTTPS->HTTP redirect downgrade rejection, got %v", err)
	}
}

func TestACMEAccounts_BuiltinCAPinnedDirectoryURL(t *testing.T) {
	srv, _, headers := newCertificatesTestServer(t)

	// Built-in CA rejects arbitrary custom DirectoryURL on create.
	badCreate := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:         "Spoofed LE",
		CAProvider:   protocol.ACMECAProviderLetsEncrypt,
		DirectoryURL: "https://evil.example/directory",
		Email:        "ops@example.com",
	}, headers)
	if badCreate.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting custom directoryUrl for letsencrypt, got %d: %s", badCreate.Code, badCreate.Body.String())
	}

	// Creating with default/pinned URL succeeds, and PUT rejects overriding DirectoryURL.
	okCreate := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:       "Pinned LE",
		CAProvider: protocol.ACMECAProviderLetsEncrypt,
		Email:      "ops@example.com",
	}, headers)
	if okCreate.Code != http.StatusCreated {
		t.Fatalf("create pinned LE failed: %d %s", okCreate.Code, okCreate.Body.String())
	}
	var created protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(okCreate.Body.Bytes(), &created)

	badUpdate := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/acme-accounts/"+created.Account.ID, protocol.UpsertACMEAccountRequest{
		DirectoryURL: "https://evil.example/directory",
	}, headers)
	if badUpdate.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting directoryUrl update for letsencrypt, got %d: %s", badUpdate.Code, badUpdate.Body.String())
	}
}

func TestACMEEngine_BatchedWildcardAndApexUnderCachingResolver(t *testing.T) {
	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"cache.test": "cf-zone-cache"})

	srv, _, headers := newCertificatesTestServer(t)
	srv.SetACMEHTTPClient(ca.httpClient())
	srv.SetDNSProviderFactory(dnsSrv.providerFactory())

	// Simulate a real caching recursive DNS resolver: once `_acme-challenge.cache.test`
	// is queried the FIRST time, subsequent queries return the exact cached TXT slice!
	// Sequential TXT presentation would deterministically fail here; batched presentation
	// creates BOTH TXT records before the first LookupTXT, so both tokens are cached together.
	var cacheMu sync.Mutex
	resolverCache := make(map[string][]string)
	srv.SetTXTLookup(func(_ context.Context, host string) ([]string, error) {
		key := strings.ToLower(strings.TrimSuffix(host, "."))
		cacheMu.Lock()
		defer cacheMu.Unlock()
		if cached, ok := resolverCache[key]; ok {
			return append([]string(nil), cached...), nil
		}
		vals := dnsSrv.txtValues(host)
		if len(vals) > 0 {
			resolverCache[key] = append([]string(nil), vals...)
		}
		return vals, nil
	})

	acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:         "Cache Test CA",
		CAProvider:   protocol.ACMECAProviderCustom,
		DirectoryURL: ca.directoryURL(),
		Email:        "cache@cache.test",
	}, headers)
	var acmeResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)

	dnsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "Cache CF",
		CloudflareAPIToken: "cf-cache-token-secret",
	}, headers)
	var dnsResp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)

	certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
		Name:                "Wildcard + Apex",
		ACMEAccountID:       acmeResp.Account.ID,
		Domains:             []string{"cache.test", "*.cache.test"},
		DefaultDNSAccountID: dnsResp.Account.ID,
	}, headers)
	var certResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)

	issueRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certResp.Certificate.ID+"/issue", protocol.IssueManagedCertificateRequest{}, headers)
	if issueRec.Code != http.StatusOK {
		t.Fatalf("wildcard + apex issuance failed under caching resolver: %d %s", issueRec.Code, issueRec.Body.String())
	}
	rem, created, deleted := dnsSrv.stats()
	if rem != 0 || created != 2 || deleted != 2 {
		t.Fatalf("expected 2 batched TXT records created & cleaned up, got rem=%d created=%d deleted=%d", rem, created, deleted)
	}
}

func TestLocalCustomShell_SanitizesEnvAndKillsGrandchildOnTimeout(t *testing.T) {
	const fakeSecret = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	t.Setenv("OHP_SECRET_KEY", fakeSecret)
	t.Setenv("OHP_ADMIN_KEY", "super-secret-admin-key")
	t.Setenv("OHP_DATABASE_URL", "postgres://user:pass@localhost/db")

	// 1. Subprocess must NOT see OHP_* environment variables.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := runLocalCustomShell(ctx, "env")
	if err != nil {
		t.Fatalf("runLocalCustomShell(env) failed: %v (out=%s)", err, string(out))
	}
	envText := string(out)
	for _, forbidden := range []string{"OHP_SECRET_KEY", fakeSecret, "OHP_ADMIN_KEY", "super-secret-admin-key", "OHP_DATABASE_URL"} {
		if strings.Contains(envText, forbidden) {
			t.Fatalf("local custom_shell leaked control-plane env %q in output:\n%s", forbidden, envText)
		}
	}

	// 2. Grandchild process holding stdout open must be killed with process group on timeout.
	start := time.Now()
	timeoutCtx, cancelTimeout := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancelTimeout()
	_, runErr := runLocalCustomShell(timeoutCtx, "sleep 30 & wait")
	elapsed := time.Since(start)
	if runErr == nil {
		t.Fatal("expected timeout error from hanging grandchild shell")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("grandchild shell hung past timeout (elapsed=%s)", elapsed)
	}
}

func TestRemoteShellSafety_CheckSafeDirGuardAndAtomicRollback(t *testing.T) {
	tmp := t.TempDir()
	backupDir := filepath.Join(tmp, "backups")
	sslDir := filepath.Join(tmp, "ssl")
	if err := os.MkdirAll(sslDir, 0o755); err != nil {
		t.Fatal(err)
	}

	runSh := func(stdin, script string) ([]byte, error) {
		cmd := exec.Command("sh", "-c", script)
		cmd.Stdin = strings.NewReader(stdin)
		return cmd.CombinedOutput()
	}

	// 1. Directory target must be REJECTED (must not mv temp file inside directory).
	dirTarget := filepath.Join(sslDir, "existing-dir")
	if err := os.MkdirAll(dirTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	dirWriteCmd := buildRemoteAtomicCertWriteCmd("", backupDir, dirTarget, filepath.Join(backupDir, "d.bak"), dirTarget+".tmp", "0644", "022")
	if out, err := runSh("CERT-DATA", dirWriteCmd); err == nil {
		t.Fatalf("expected directory target to be rejected, succeeded with out=%s", string(out))
	}
	entries, _ := os.ReadDir(dirTarget)
	if len(entries) != 0 {
		t.Fatalf("directory target must remain untouched, found %d entries", len(entries))
	}

	// 2. Symlink escaping into forbidden /etc/systemd must be REJECTED by fail-closed _check_safe.
	evilLink := filepath.Join(sslDir, "evil-dir")
	if err := os.Symlink("/etc/systemd", evilLink); err != nil {
		t.Fatal(err)
	}
	evilTarget := filepath.Join(evilLink, "sub", "escape.pem")
	evilWriteCmd := buildRemoteAtomicCertWriteCmd("", backupDir, evilTarget, filepath.Join(backupDir, "e.bak"), evilTarget+".tmp", "0644", "022")
	if out, err := runSh("CERT-DATA", evilWriteCmd); err == nil {
		t.Fatalf("expected symlink escape to /etc/systemd to be rejected, succeeded with out=%s", string(out))
	}

	// 3. Valid write + atomic rollback preserves original content & mode (0640).
	certPath := filepath.Join(sslDir, "nested", "fullchain.pem")
	keyPath := filepath.Join(sslDir, "nested", "privkey.pem")
	if err := os.MkdirAll(filepath.Dir(certPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certPath, []byte("ORIG-CERT"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, []byte("ORIG-KEY"), 0o640); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(keyPath, 0o640)

	certBak := filepath.Join(backupDir, "t.fullchain.pem.bak")
	keyBak := filepath.Join(backupDir, "t.privkey.pem.bak")
	certTmp := certPath + ".ohpd-tmp-1"
	keyTmp := keyPath + ".ohpd-tmp-1"

	if out, err := runSh("NEW-CERT", buildRemoteAtomicCertWriteCmd("", backupDir, certPath, certBak, certTmp, "0644", "022")); err != nil {
		t.Fatalf("remote atomic cert write failed: %v\n%s", err, string(out))
	}
	if out, err := runSh("NEW-KEY", buildRemoteAtomicCertWriteCmd("", backupDir, keyPath, keyBak, keyTmp, "0600", "077")); err != nil {
		t.Fatalf("remote atomic key write failed: %v\n%s", err, string(out))
	}
	if out, err := runSh("", buildRemoteRollbackCmd("", certPath, certBak, certTmp, keyPath, keyBak, keyTmp, true)); err != nil {
		t.Fatalf("remote atomic rollback failed: %v\n%s", err, string(out))
	}
	gotCert, _ := os.ReadFile(certPath)
	gotKey, _ := os.ReadFile(keyPath)
	keyInfo, _ := os.Stat(keyPath)
	if string(gotCert) != "ORIG-CERT" || string(gotKey) != "ORIG-KEY" {
		t.Fatalf("rollback did not restore originals: cert=%q key=%q", string(gotCert), string(gotKey))
	}
	if keyInfo.Mode().Perm() != 0o640 {
		t.Fatalf("rollback did not preserve original key mode 0640, got %o", keyInfo.Mode().Perm())
	}
}

func TestReconcileOrphanedCertificateRunsAndPGFKHelper(t *testing.T) {
	store := NewMemStore()
	now := time.Now().UTC()
	_, _ = store.UpsertACMEAccount(context.Background(), ACMEAccountRecord{
		ID:            "acme-rec-1",
		Name:          "LE",
		CAProvider:    protocol.ACMECAProviderLetsEncrypt,
		DirectoryURL:  protocol.ACMEDirectoryLetsEncrypt,
		Email:         "ops@example.com",
		AccountKeyEnc: "enc",
		Status:        protocol.ACMEAccountStatusReady,
	}, now)
	_, _ = store.UpsertManagedCertificate(context.Background(), ManagedCertificateRecord{
		ID:             "cert-orphan-1",
		Name:           "Orphan Cert",
		ACMEAccountID:  "acme-rec-1",
		Domains:        []string{"orphan.example.com"},
		KeyAlgorithm:   protocol.CertKeyAlgoEC256,
		ValidationMode: protocol.CertValidationModeDirect,
		Status:         protocol.ManagedCertStatusIssuing,
	}, nil, now)
	_, _ = store.CreateCertificateRun(context.Background(), CertificateRunRecord{
		ID:            "crun-orphan-1",
		CertificateID: "cert-orphan-1",
		Action:        protocol.CertRunActionIssue,
		Status:        protocol.CertRunStatusRunning,
		StartedAt:     now.Add(-time.Minute),
	})

	fixedCerts, fixedRuns, err := store.ReconcileOrphanedCertificateRuns(context.Background(), now)
	if err != nil || fixedCerts != 1 || fixedRuns != 1 {
		t.Fatalf("expected (1,1,nil), got (%d,%d,%v)", fixedCerts, fixedRuns, err)
	}
	cert, _ := store.GetManagedCertificate(context.Background(), "cert-orphan-1")
	if cert.Status != protocol.ManagedCertStatusFailed || cert.ConsecutiveFailures < 1 {
		t.Fatalf("expected reconciled cert status=failed, got %+v", cert)
	}
	runs, _ := store.ListCertificateRuns(context.Background(), "cert-orphan-1", 10)
	if len(runs) != 1 || runs[0].Status != protocol.CertRunStatusFailed || runs[0].FinishedAt == nil {
		t.Fatalf("expected reconciled run status=failed with finishedAt, got %+v", runs)
	}

	if !isPGForeignKeyViolation(&pgconn.PgError{Code: "23503"}) || !isPGForeignKeyViolation(&pgconn.PgError{Code: "23001"}) {
		t.Fatal("expected isPGForeignKeyViolation to detect 23503 and 23001")
	}
	if isPGForeignKeyViolation(&pgconn.PgError{Code: "23505"}) {
		t.Fatal("unique violation 23505 must not match foreign key violation")
	}
}

func TestCertificatesP2_DedupDNSRefsSelfCNAMEAndAtomicMemRefs(t *testing.T) {
	// 1. Standard direct-mode cert must produce ONE ref binding (default), not duplicate default+direct.
	plans, cleanRules, dnsRefs, err := buildDomainValidationPlans(
		[]string{"app.example.com", "*.app.example.com"},
		protocol.CertValidationModeDirect,
		"dns-1",
		"",
		[]protocol.CertificateDomainValidationRule{
			{Domain: "app.example.com", Mode: protocol.CertValidationModeDirect, DNSAccountID: "dns-1"},
			{Domain: "APP.EXAMPLE.COM.", Mode: protocol.CertValidationModeDirect, DNSAccountID: "dns-1"},
		},
	)
	if err != nil {
		t.Fatalf("buildDomainValidationPlans failed: %v", err)
	}
	if len(plans) != 2 {
		t.Fatalf("expected 2 plans, got %d", len(plans))
	}
	if len(cleanRules) != 1 {
		t.Fatalf("expected deduplicated cleanRules len=1, got %d: %+v", len(cleanRules), cleanRules)
	}
	if len(dnsRefs) != 1 || dnsRefs[0].AccountID != "dns-1" || dnsRefs[0].Usage != "default" {
		t.Fatalf("expected single deduplicated default DNS ref, got %+v", dnsRefs)
	}

	// 2. Self-CNAME delegation must be rejected at config validation time.
	if _, _, _, err := buildDomainValidationPlans(
		[]string{"app.example.com"},
		protocol.CertValidationModeCNAMEDelegation,
		"dns-1",
		"_acme-challenge.app.example.com",
		nil,
	); err == nil || !strings.Contains(err.Error(), "自环") {
		t.Fatalf("expected self-CNAME delegation rejection, got %v", err)
	}

	// 3. MemStore.ReplaceCertificateDNSAccountRefs must remain atomic on missing account error.
	store := NewMemStore()
	now := time.Now().UTC()
	_, _ = store.UpsertDNSProviderAccount(context.Background(), DNSProviderAccountRecord{
		ID: "dns-ok", Provider: "cloudflare", Name: "OK", Enabled: true,
	}, now)
	if err := store.ReplaceCertificateDNSAccountRefs(context.Background(), "cert-a", "Cert A", []DNSAccountRefBinding{
		{AccountID: "dns-ok", Usage: "default"},
	}, now); err != nil {
		t.Fatalf("seed ref failed: %v", err)
	}
	if err := store.ReplaceCertificateDNSAccountRefs(context.Background(), "cert-a", "Cert A", []DNSAccountRefBinding{
		{AccountID: "dns-ok", Usage: "default"},
		{AccountID: "dns-missing", Usage: "cname_delegation"},
	}, now); err == nil {
		t.Fatal("expected error referencing nonexistent DNS account")
	}
	refs, _ := store.ListDNSAccountCertificateRefs(context.Background(), "dns-ok")
	if len(refs) != 1 || refs[0].CertificateID != "cert-a" {
		t.Fatalf("expected atomic rollback preserving original dns-ok ref, got %+v", refs)
	}
}
