package ohpd

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/dnsprovider"
	"one-host-pilot/backend/internal/protocol"
)

const testCertAdminKey = "cert-test-admin-key-2026"

func newCertificatesTestServer(t *testing.T) (*Server, *MemStore, map[string]string) {
	t.Helper()
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.AdminKey = testCertAdminKey
	cfg.SecretKeyHex = testPluginSecretKeyHex
	srv := NewServer(cfg, store)
	clock := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })
	if err := srv.SyncRegisteredPlugins(context.Background()); err != nil {
		t.Fatalf("SyncRegisteredPlugins: %v", err)
	}
	headers := map[string]string{HeaderAdminKey: testCertAdminKey}
	return srv, store, headers
}

type fakeSharedDNSProvider struct {
	kind dnsprovider.ProviderKind
}

func (f fakeSharedDNSProvider) Kind() dnsprovider.ProviderKind { return f.kind }
func (f fakeSharedDNSProvider) VerifyCredentials(_ context.Context) dnsprovider.VerifyResult {
	return dnsprovider.VerifyResult{
		OK:        true,
		ZoneCount: 2,
		LatencyMs: 12,
		Message:   "verified " + string(f.kind),
	}
}
func (f fakeSharedDNSProvider) ListZones(_ context.Context) (dnsprovider.ListZonesResult, error) {
	return dnsprovider.ListZonesResult{}, nil
}
func (f fakeSharedDNSProvider) ListRecords(_ context.Context, _, _ string) ([]dnsprovider.DNSRecord, error) {
	return nil, nil
}
func (f fakeSharedDNSProvider) CreateRecord(_ context.Context, _ dnsprovider.UpsertRecordInput) (dnsprovider.DNSRecord, error) {
	return dnsprovider.DNSRecord{}, nil
}
func (f fakeSharedDNSProvider) UpdateRecord(_ context.Context, _, _, _ string, _ dnsprovider.UpsertRecordInput) (dnsprovider.DNSRecord, error) {
	return dnsprovider.DNSRecord{}, nil
}
func (f fakeSharedDNSProvider) DeleteRecord(_ context.Context, _, _, _ string) error { return nil }

func TestCertificatesPlugin_RegisterAuthProbeIsolationAndDisable(t *testing.T) {
	plug, ok := GetRegisteredPlugin("certificates")
	if !ok {
		t.Fatal("expected certificates plugin to be registered via init()")
	}
	m := plug.Manifest()
	if m.ID != "certificates" || m.Scope != PluginScopeGlobal || !m.DefaultEnabled {
		t.Fatalf("unexpected certificates manifest: %+v", m)
	}
	if plug.RuntimeProvider() != nil {
		t.Fatal("expected certificates RuntimeProvider to be nil")
	}

	srv, store, headers := newCertificatesTestServer(t)

	// 1. Admin auth required on certificates and shared DNS routes.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/certificates/acme-accounts"},
		{http.MethodPost, "/api/v1/certificates/acme-accounts"},
		{http.MethodGet, "/api/v1/dns/accounts"},
		{http.MethodPost, "/api/v1/dns/accounts"},
		{http.MethodPost, "/api/v1/dns/providers/test"},
	} {
		unauth := doJSONReq(t, srv, tc.method, tc.path, map[string]any{}, nil)
		if unauth.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 without admin key for %s %s, got %d", tc.method, tc.path, unauth.Code)
		}
	}

	// 2. Probe-only listener MUST strictly return 404 for all certificates and shared DNS routes.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/certificates/acme-accounts"},
		{http.MethodPost, "/api/v1/certificates/acme-accounts"},
		{http.MethodPut, "/api/v1/certificates/acme-accounts/acme-1"},
		{http.MethodDelete, "/api/v1/certificates/acme-accounts/acme-1"},
		{http.MethodGet, "/api/v1/dns/accounts"},
		{http.MethodPost, "/api/v1/dns/accounts"},
		{http.MethodPost, "/api/v1/dns/providers/test"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		srv.ProbeOnlyHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 on probeMux for %s %s, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// 3. Seed an ACME account in store so we verify disabling preserves data.
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	if _, err := store.UpsertACMEAccount(context.Background(), ACMEAccountRecord{
		ID:               "acme-keep-1",
		Name:             "LE Keep",
		CAProvider:       protocol.ACMECAProviderLetsEncrypt,
		DirectoryURL:     protocol.ACMEDirectoryLetsEncrypt,
		Email:            "ops@example.com",
		AccountKeyEnc:    "v1:test-cipher",
		AccountKeyMasked: "ECDSA-P256 · sha256:abcd...1234",
		IsDefault:        true,
		Status:           protocol.ACMEAccountStatusReady,
	}, now); err != nil {
		t.Fatalf("seed acme account: %v", err)
	}

	// 4. Disabling certificates blocks all certificate routes with 403 plugin_disabled,
	// preserves stored data, and survives a second SyncRegisteredPlugins call.
	dis := false
	patchRec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/certificates", protocol.PatchPluginRequest{Enabled: &dis}, headers)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("disable certificates failed: %d %s", patchRec.Code, patchRec.Body.String())
	}
	if err := srv.SyncRegisteredPlugins(context.Background()); err != nil {
		t.Fatalf("second SyncRegisteredPlugins: %v", err)
	}
	if stillOn, err := store.IsPluginEnabled(context.Background(), "certificates"); err != nil || stillOn {
		t.Fatalf("SyncRegisteredPlugins must preserve user disabled state, got enabled=%v err=%v", stillOn, err)
	}

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/certificates/acme-accounts"},
		{http.MethodPost, "/api/v1/certificates/acme-accounts"},
		{http.MethodPut, "/api/v1/certificates/acme-accounts/acme-keep-1"},
		{http.MethodDelete, "/api/v1/certificates/acme-accounts/acme-keep-1"},
	} {
		rec := doJSONReq(t, srv, tc.method, tc.path, map[string]any{}, headers)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"plugin_disabled"`) || !strings.Contains(rec.Body.String(), `"certificates"`) {
			t.Fatalf("expected 403 plugin_disabled(certificates) for %s %s, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	kept, err := store.GetACMEAccount(context.Background(), "acme-keep-1")
	if err != nil || kept == nil || kept.Email != "ops@example.com" {
		t.Fatalf("disabling certificates plugin must preserve stored ACME accounts, got %+v err=%v", kept, err)
	}
}

func TestSharedDNSPool_IndependentOfDomainsAndDeleteProtection(t *testing.T) {
	srv, store, headers := newCertificatesTestServer(t)
	srv.SetDNSProviderFactory(func(kind dnsprovider.ProviderKind, _ dnsProviderCreds) (dnsprovider.Provider, error) {
		return fakeSharedDNSProvider{kind: kind}, nil
	})

	// 1. Disable `domains` while keeping `certificates` enabled.
	dis := false
	patchDom := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/domains", protocol.PatchPluginRequest{Enabled: &dis}, headers)
	if patchDom.Code != http.StatusOK {
		t.Fatalf("disable domains failed: %d %s", patchDom.Code, patchDom.Body.String())
	}

	// Domain-exclusive endpoint MUST still be blocked with 403 plugin_disabled.
	syncBlocked := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/sync", map[string]any{}, headers)
	if syncBlocked.Code != http.StatusForbidden || !strings.Contains(syncBlocked.Body.String(), `"plugin_disabled"`) {
		t.Fatalf("expected 403 on /api/v1/domains/sync when domains disabled, got %d: %s", syncBlocked.Code, syncBlocked.Body.String())
	}

	// 2. Shared DNS accounts MUST be fully usable across all 4 providers via BOTH /api/v1/dns/accounts and /api/v1/domains/accounts.
	createdIDs := make(map[string]string)
	for _, tc := range []struct {
		endpoint string
		req      protocol.UpsertDNSProviderAccountRequest
	}{
		{
			endpoint: "/api/v1/dns/accounts",
			req: protocol.UpsertDNSProviderAccountRequest{
				Provider:           "cloudflare",
				Name:               "Shared CF",
				CloudflareAPIToken: "cf-shared-secret-token-1111",
			},
		},
		{
			endpoint: "/api/v1/dns/accounts",
			req: protocol.UpsertDNSProviderAccountRequest{
				Provider:              "aliyun",
				Name:                  "Shared Aliyun",
				AliyunAccessKeyID:     "LTAI5tSharedAliKey",
				AliyunAccessKeySecret: "AliSharedSecretValue2222",
			},
		},
		{
			endpoint: "/api/v1/domains/accounts",
			req: protocol.UpsertDNSProviderAccountRequest{
				Provider:              "tencentcloud",
				Name:                  "Shared Tencent",
				TencentCloudSecretID:  "AKIDSharedTencentId3333",
				TencentCloudSecretKey: "SharedTencentSecret4444",
			},
		},
		{
			endpoint: "/api/v1/dns/accounts",
			req: protocol.UpsertDNSProviderAccountRequest{
				Provider:      "dnspod",
				Name:          "Shared DNSPod",
				DNSPodTokenID: "345678",
				DNSPodToken:   "dnspod-shared-secret-5555",
			},
		},
	} {
		rec := doJSONReq(t, srv, http.MethodPost, tc.endpoint, tc.req, headers)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST %s (%s) while domains disabled failed: %d %s", tc.endpoint, tc.req.Provider, rec.Code, rec.Body.String())
		}
		var resp protocol.DNSProviderAccountMutationResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Account == nil {
			t.Fatalf("unmarshal created account: %v %s", err, rec.Body.String())
		}
		createdIDs[tc.req.Provider] = resp.Account.ID
	}

	// Update + test connectivity via /api/v1/dns/accounts/{id} and /api/v1/dns/providers/test while domains disabled.
	cfID := createdIDs["cloudflare"]
	updRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/dns/accounts/"+cfID, protocol.UpsertDNSProviderAccountRequest{
		Name: "Shared CF Updated",
		Note: "Used by certificates",
	}, headers)
	if updRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/dns/accounts/%s failed: %d %s", cfID, updRec.Code, updRec.Body.String())
	}
	testAcct := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts/"+cfID+"/test", map[string]any{}, headers)
	if testAcct.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/dns/accounts/%s/test failed: %d %s", cfID, testAcct.Code, testAcct.Body.String())
	}
	testDraft := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/providers/test", protocol.TestDNSProvidersRequest{
		Provider:           "cloudflare",
		CloudflareAPIToken: "cf-draft-token-9999",
	}, headers)
	if testDraft.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/dns/providers/test failed: %d %s", testDraft.Code, testDraft.Body.String())
	}

	// 3. Disabling BOTH domains AND certificates blocks all shared DNS account routes with 403 plugin_disabled while preserving accounts.
	patchCert := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/certificates", protocol.PatchPluginRequest{Enabled: &dis}, headers)
	if patchCert.Code != http.StatusOK {
		t.Fatalf("disable certificates failed: %d %s", patchCert.Code, patchCert.Body.String())
	}
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/dns/accounts"},
		{http.MethodPost, "/api/v1/dns/accounts"},
		{http.MethodPut, "/api/v1/dns/accounts/" + cfID},
		{http.MethodDelete, "/api/v1/dns/accounts/" + cfID},
		{http.MethodPost, "/api/v1/dns/accounts/" + cfID + "/test"},
		{http.MethodPost, "/api/v1/dns/providers/test"},
		{http.MethodGet, "/api/v1/domains/accounts"},
		{http.MethodPost, "/api/v1/domains/accounts"},
		{http.MethodPut, "/api/v1/domains/accounts/" + cfID},
		{http.MethodDelete, "/api/v1/domains/accounts/" + cfID},
		{http.MethodPost, "/api/v1/domains/accounts/" + cfID + "/test"},
		{http.MethodPost, "/api/v1/domains/providers/test"},
	} {
		rec := doJSONReq(t, srv, tc.method, tc.path, map[string]any{}, headers)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"plugin_disabled"`) {
			t.Fatalf("expected 403 plugin_disabled when both plugins disabled for %s %s, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 4. Re-enable certificates ONLY (domains stays disabled) and verify certificate reference count & 409 delete protection.
	en := true
	if rec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/certificates", protocol.PatchPluginRequest{Enabled: &en}, headers); rec.Code != http.StatusOK {
		t.Fatalf("re-enable certificates failed: %d %s", rec.Code, rec.Body.String())
	}

	now := time.Date(2026, 12, 7, 10, 5, 0, 0, time.UTC)
	if err := store.ReplaceCertificateDNSAccountRefs(context.Background(), "cert-edge-1", "edge.example.com", []DNSAccountRefBinding{
		{AccountID: cfID, Usage: "default"},
	}, now); err != nil {
		t.Fatalf("bind cert default ref: %v", err)
	}
	if err := store.ReplaceCertificateDNSAccountRefs(context.Background(), "cert-delegated-2", "ext.other.org", []DNSAccountRefBinding{
		{AccountID: cfID, Usage: "cname_delegation"},
	}, now); err != nil {
		t.Fatalf("bind delegation ref: %v", err)
	}

	// List returns certificateCount == 2 on both /api/v1/dns/accounts and /api/v1/domains/accounts.
	for _, listPath := range []string{"/api/v1/dns/accounts", "/api/v1/domains/accounts"} {
		listRec := doJSONReq(t, srv, http.MethodGet, listPath, nil, headers)
		if listRec.Code != http.StatusOK {
			t.Fatalf("GET %s failed: %d %s", listPath, listRec.Code, listRec.Body.String())
		}
		var payload protocol.DNSProviderAccountsPayload
		if err := json.Unmarshal(listRec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal %s: %v", listPath, err)
		}
		found := false
		for _, a := range payload.Accounts {
			if a.ID == cfID {
				found = true
				if a.CertificateCount != 2 {
					t.Fatalf("expected certificateCount=2 on %s for %s, got %d", listPath, cfID, a.CertificateCount)
				}
			}
		}
		if !found {
			t.Fatalf("account %s missing from %s", cfID, listPath)
		}
	}

	// Deleting a referenced DNS account returns 409 Conflict with referencedByCertificates + blocked audit.
	conflictDel := doJSONReq(t, srv, http.MethodDelete, "/api/v1/dns/accounts/"+cfID, protocol.DeleteDNSProviderAccountRequest{
		Actor:           "cert-admin",
		ViaConfirmation: true,
	}, headers)
	if conflictDel.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting referenced DNS account, got %d: %s", conflictDel.Code, conflictDel.Body.String())
	}
	var conflictResp protocol.DNSProviderAccountMutationResponse
	if err := json.Unmarshal(conflictDel.Body.Bytes(), &conflictResp); err != nil {
		t.Fatalf("unmarshal 409 response: %v", err)
	}
	if conflictResp.OK || len(conflictResp.ReferencedByCertificates) != 2 {
		t.Fatalf("expected ok=false and 2 certificate refs, got %+v", conflictResp)
	}
	if conflictResp.AuditLog == nil || conflictResp.AuditLog.Result != protocol.AuditResultBlocked {
		t.Fatalf("expected blocked audit log on 409 conflict delete, got %+v", conflictResp.AuditLog)
	}

	// Unbind both references -> deleting without viaConfirmation returns 400; with viaConfirmation returns 200 + success audit.
	if err := store.ReplaceCertificateDNSAccountRefs(context.Background(), "cert-edge-1", "edge.example.com", nil, now); err != nil {
		t.Fatalf("unbind cert-edge-1: %v", err)
	}
	if err := store.ReplaceCertificateDNSAccountRefs(context.Background(), "cert-delegated-2", "ext.other.org", nil, now); err != nil {
		t.Fatalf("unbind cert-delegated-2: %v", err)
	}

	unconfDel := doJSONReq(t, srv, http.MethodDelete, "/api/v1/dns/accounts/"+cfID, protocol.DeleteDNSProviderAccountRequest{
		Actor:           "cert-admin",
		ViaConfirmation: false,
	}, headers)
	if unconfDel.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting unreferenced account without confirmation, got %d: %s", unconfDel.Code, unconfDel.Body.String())
	}

	okDel := doJSONReq(t, srv, http.MethodDelete, "/api/v1/dns/accounts/"+cfID, protocol.DeleteDNSProviderAccountRequest{
		Actor:           "cert-admin",
		ViaConfirmation: true,
	}, headers)
	if okDel.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting unreferenced account with confirmation, got %d: %s", okDel.Code, okDel.Body.String())
	}
	var okResp protocol.DNSProviderAccountMutationResponse
	if err := json.Unmarshal(okDel.Body.Bytes(), &okResp); err != nil {
		t.Fatalf("unmarshal ok delete: %v", err)
	}
	if !okResp.OK || okResp.AuditLog == nil || okResp.AuditLog.Result != protocol.AuditResultSuccess || !okResp.AuditLog.ViaConfirmation {
		t.Fatalf("expected confirmed success audit on delete, got %+v", okResp)
	}
}

func TestACMEAccounts_QuickLetsEncryptMultiCAEncryptionAndValidation(t *testing.T) {
	srv, store, headers := newCertificatesTestServer(t)
	secretKey, err := btpanel.ParseSecretKey(testPluginSecretKeyHex)
	if err != nil {
		t.Fatalf("parse secret key: %v", err)
	}

	// 1. One-click default Let's Encrypt creation with ONLY email.
	quickRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Email: "ops@example.com",
		Actor: "cert-admin",
	}, headers)
	if quickRec.Code != http.StatusCreated {
		t.Fatalf("quick LE create failed: %d %s", quickRec.Code, quickRec.Body.String())
	}
	var quickResp protocol.ACMEAccountMutationResponse
	if err := json.Unmarshal(quickRec.Body.Bytes(), &quickResp); err != nil || quickResp.Account == nil {
		t.Fatalf("unmarshal quick LE create: %v %s", err, quickRec.Body.String())
	}
	leAcc := quickResp.Account
	if leAcc.CAProvider != protocol.ACMECAProviderLetsEncrypt ||
		leAcc.DirectoryURL != protocol.ACMEDirectoryLetsEncrypt ||
		leAcc.Email != "ops@example.com" ||
		leAcc.Name == "" ||
		!leAcc.IsDefault ||
		!leAcc.HasAccountKey ||
		leAcc.AccountKeyMasked == "" ||
		leAcc.Status != protocol.ACMEAccountStatusReady {
		t.Fatalf("unexpected quick LE account DTO: %+v", leAcc)
	}
	if strings.Contains(quickRec.Body.String(), "PRIVATE KEY") || strings.Contains(quickRec.Body.String(), "v1:") {
		t.Fatalf("SECURITY VIOLATION: response leaked raw private key or ciphertext: %s", quickRec.Body.String())
	}

	// Verify encrypted account private key decrypts to a valid ECDSA P-256 key.
	storedLE, err := store.GetACMEAccount(context.Background(), leAcc.ID)
	if err != nil {
		t.Fatalf("load stored LE account: %v", err)
	}
	if !strings.HasPrefix(storedLE.AccountKeyEnc, "v1:") || strings.Contains(storedLE.AccountKeyEnc, "PRIVATE KEY") {
		t.Fatalf("expected encrypted account_key_enc starting with v1:, got %q", storedLE.AccountKeyEnc)
	}
	leKeyPEM, err := btpanel.DecryptAPIKey(secretKey, storedLE.AccountKeyEnc)
	if err != nil {
		t.Fatalf("decrypt LE account key: %v", err)
	}
	block, _ := pem.Decode([]byte(leKeyPEM))
	if block == nil {
		t.Fatalf("decrypted account key is not valid PEM")
	}
	parsedKey, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatalf("parse decrypted PKCS8 key: %v", err)
	}
	ecKey, ok := parsedKey.(*ecdsa.PrivateKey)
	if !ok || ecKey.Curve != elliptic.P256() {
		t.Fatalf("expected ECDSA P-256 account key, got %T", parsedKey)
	}

	// 2. Let's Encrypt Staging.
	stagingRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:       "LE Staging Drill",
		CAProvider: protocol.ACMECAProviderLetsEncryptStaging,
		Email:      "staging@example.com",
	}, headers)
	if stagingRec.Code != http.StatusCreated {
		t.Fatalf("staging create failed: %d %s", stagingRec.Code, stagingRec.Body.String())
	}
	var stagingResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(stagingRec.Body.Bytes(), &stagingResp)
	if stagingResp.Account == nil || stagingResp.Account.DirectoryURL != protocol.ACMEDirectoryLetsEncryptStaging || stagingResp.Account.IsDefault {
		t.Fatalf("unexpected staging account: %+v", stagingResp.Account)
	}

	// 3. ZeroSSL & Google Trust Services require EAB KID + EAB HMAC Key.
	for _, ca := range []string{protocol.ACMECAProviderZeroSSL, protocol.ACMECAProviderGoogle} {
		badNoEAB := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
			CAProvider: ca,
			Email:      "eab@example.com",
		}, headers)
		if badNoEAB.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s without EAB, got %d: %s", ca, badNoEAB.Code, badNoEAB.Body.String())
		}
		badHalfEAB := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
			CAProvider: ca,
			Email:      "eab@example.com",
			EABKID:     "kid-only",
		}, headers)
		if badHalfEAB.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s without EAB HMAC key, got %d: %s", ca, badHalfEAB.Code, badHalfEAB.Body.String())
		}
	}

	const zeroSSLEABSecret = "ZeroSSL-Super-Secret-EAB-HMAC-Key-9876543210"
	const gtsEABSecret = "Google-GTS-Super-Secret-EAB-HMAC-Key-11223344"

	zeroRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:       "ZeroSSL Prod",
		CAProvider: protocol.ACMECAProviderZeroSSL,
		Email:      "zero@example.com",
		EABKID:     "zerossl-kid-01",
		EABHMACKey: zeroSSLEABSecret,
		Actor:      "cert-admin",
	}, headers)
	if zeroRec.Code != http.StatusCreated {
		t.Fatalf("ZeroSSL create failed: %d %s", zeroRec.Code, zeroRec.Body.String())
	}
	if strings.Contains(zeroRec.Body.String(), zeroSSLEABSecret) {
		t.Fatalf("SECURITY VIOLATION: ZeroSSL create response leaked plaintext EAB HMAC key")
	}
	var zeroResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(zeroRec.Body.Bytes(), &zeroResp)
	if zeroResp.Account == nil || zeroResp.Account.DirectoryURL != protocol.ACMEDirectoryZeroSSL ||
		!zeroResp.Account.HasEABHMACKey || zeroResp.Account.EABHMACKeyMasked == "" || zeroResp.Account.EABHMACKeyMasked == zeroSSLEABSecret {
		t.Fatalf("unexpected ZeroSSL DTO: %+v", zeroResp.Account)
	}
	storedZero, err := store.GetACMEAccount(context.Background(), zeroResp.Account.ID)
	if err != nil {
		t.Fatalf("load stored ZeroSSL account: %v", err)
	}
	decZeroEAB, err := btpanel.DecryptAPIKey(secretKey, storedZero.EABHMACKeyEnc)
	if err != nil || decZeroEAB != zeroSSLEABSecret {
		t.Fatalf("expected decrypted ZeroSSL EAB key to match, got %q err=%v", decZeroEAB, err)
	}

	gtsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:       "GTS Prod",
		CAProvider: protocol.ACMECAProviderGoogle,
		Email:      "gts@example.com",
		EABKID:     "gts-kid-01",
		EABHMACKey: gtsEABSecret,
	}, headers)
	if gtsRec.Code != http.StatusCreated {
		t.Fatalf("GTS create failed: %d %s", gtsRec.Code, gtsRec.Body.String())
	}
	if strings.Contains(gtsRec.Body.String(), gtsEABSecret) {
		t.Fatalf("SECURITY VIOLATION: GTS create response leaked plaintext EAB HMAC key")
	}
	var gtsResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(gtsRec.Body.Bytes(), &gtsResp)
	if gtsResp.Account == nil || gtsResp.Account.DirectoryURL != protocol.ACMEDirectoryGoogle {
		t.Fatalf("unexpected GTS DTO: %+v", gtsResp.Account)
	}

	// 4. Custom ACME directory MUST require https:// and reject non-HTTPS / malformed / credentialed URLs.
	for _, badURL := range []string{
		"",
		"http://acme.internal.test/directory",
		"ftp://acme.internal.test/directory",
		"not-a-valid-url",
		"https:///directory",
		"https://user:pass@acme.internal.test/directory",
	} {
		badRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
			Name:         "Bad Custom",
			CAProvider:   protocol.ACMECAProviderCustom,
			DirectoryURL: badURL,
			Email:        "custom@example.com",
		}, headers)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for custom directoryUrl %q, got %d: %s", badURL, badRec.Code, badRec.Body.String())
		}
	}

	// Invalid email rejected.
	badEmail := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Email: "not-an-email",
	}, headers)
	if badEmail.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid email, got %d: %s", badEmail.Code, badEmail.Body.String())
	}

	// Valid custom HTTPS directory succeeds.
	customRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:         "Internal StepCA",
		CAProvider:   protocol.ACMECAProviderCustom,
		DirectoryURL: "https://stepca.internal.example/acme/acme/directory",
		Email:        "pki@internal.example",
	}, headers)
	if customRec.Code != http.StatusCreated {
		t.Fatalf("custom HTTPS create failed: %d %s", customRec.Code, customRec.Body.String())
	}
	var customResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(customRec.Body.Bytes(), &customResp)
	customID := customResp.Account.ID

	// 5. PUT update: blank EAB secret retains existing ciphertext; setting isDefault switches default;
	// rotating EAB secret updates ciphertext; changing custom directoryUrl validates HTTPS and clears AccountURI.
	makeDefault := true
	updZero := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/acme-accounts/"+zeroResp.Account.ID, protocol.UpsertACMEAccountRequest{
		Name:      "ZeroSSL Primary",
		Email:     "zero-new@example.com",
		IsDefault: &makeDefault,
		Actor:     "cert-admin",
	}, headers)
	if updZero.Code != http.StatusOK {
		t.Fatalf("PUT ZeroSSL (retain EAB) failed: %d %s", updZero.Code, updZero.Body.String())
	}
	if strings.Contains(updZero.Body.String(), zeroSSLEABSecret) {
		t.Fatalf("SECURITY VIOLATION: PUT response leaked retained EAB secret")
	}
	afterZero, _ := store.GetACMEAccount(context.Background(), zeroResp.Account.ID)
	afterLE, _ := store.GetACMEAccount(context.Background(), leAcc.ID)
	if !afterZero.IsDefault || afterLE.IsDefault {
		t.Fatalf("expected default switched to ZeroSSL, got zero=%v le=%v", afterZero.IsDefault, afterLE.IsDefault)
	}
	if afterZero.EABHMACKeyEnc != storedZero.EABHMACKeyEnc || afterZero.AccountKeyEnc != storedZero.AccountKeyEnc {
		t.Fatalf("expected blank EAB update to retain encrypted secrets and account key")
	}

	// Rotate ZeroSSL EAB HMAC key.
	const rotatedZeroSecret = "ZeroSSL-Rotated-EAB-HMAC-Secret-55556666"
	rotRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/acme-accounts/"+zeroResp.Account.ID, protocol.UpsertACMEAccountRequest{
		EABHMACKey: rotatedZeroSecret,
		Actor:      "cert-admin",
	}, headers)
	if rotRec.Code != http.StatusOK {
		t.Fatalf("PUT ZeroSSL rotate EAB failed: %d %s", rotRec.Code, rotRec.Body.String())
	}
	if strings.Contains(rotRec.Body.String(), rotatedZeroSecret) {
		t.Fatalf("SECURITY VIOLATION: rotate response leaked plaintext EAB key")
	}
	afterRot, _ := store.GetACMEAccount(context.Background(), zeroResp.Account.ID)
	decRot, err := btpanel.DecryptAPIKey(secretKey, afterRot.EABHMACKeyEnc)
	if err != nil || decRot != rotatedZeroSecret {
		t.Fatalf("expected rotated EAB key decrypted, got %q err=%v", decRot, err)
	}

	// Seed registered AccountURI on custom CA, reject non-HTTPS update, accept HTTPS update and clear AccountURI.
	_ = store.UpdateACMEAccountRegistration(context.Background(), customID, "https://stepca.internal.example/acme/acct/1", protocol.ACMEAccountStatusRegistered, "", time.Now().UTC())
	badCustomUpd := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/acme-accounts/"+customID, protocol.UpsertACMEAccountRequest{
		DirectoryURL: "http://insecure.example/directory",
	}, headers)
	if badCustomUpd.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 updating custom directory to http://, got %d", badCustomUpd.Code)
	}
	goodCustomUpd := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/acme-accounts/"+customID, protocol.UpsertACMEAccountRequest{
		DirectoryURL: "https://stepca2.internal.example/acme/directory",
	}, headers)
	if goodCustomUpd.Code != http.StatusOK {
		t.Fatalf("expected 200 updating custom directory to https://, got %d: %s", goodCustomUpd.Code, goodCustomUpd.Body.String())
	}
	var customUpdResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(goodCustomUpd.Body.Bytes(), &customUpdResp)
	if customUpdResp.Account.AccountURI != "" || customUpdResp.Account.Status != protocol.ACMEAccountStatusReady {
		t.Fatalf("expected changing custom directory URL to clear accountUri & reset status=ready, got %+v", customUpdResp.Account)
	}

	// 6. GET list returns all 5 accounts without leaking any secret or private key.
	listRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/certificates/acme-accounts", nil, headers)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET acme-accounts failed: %d %s", listRec.Code, listRec.Body.String())
	}
	var listPayload protocol.ACMEAccountsPayload
	if err := json.Unmarshal(listRec.Body.Bytes(), &listPayload); err != nil {
		t.Fatalf("unmarshal acme-accounts: %v", err)
	}
	if len(listPayload.Accounts) != 5 {
		t.Fatalf("expected 5 ACME accounts, got %d", len(listPayload.Accounts))
	}
	for _, secret := range []string{leKeyPEM, zeroSSLEABSecret, rotatedZeroSecret, gtsEABSecret, "BEGIN PRIVATE KEY", "v1:"} {
		if strings.Contains(listRec.Body.String(), secret) {
			t.Fatalf("SECURITY VIOLATION: GET acme-accounts leaked secret material %q", secret)
		}
	}

	// 7. DELETE requires viaConfirmation=true and writes audit log.
	unconfDel := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/acme-accounts/"+customID, protocol.DeleteACMEAccountRequest{
		Actor:           "cert-admin",
		ViaConfirmation: false,
	}, headers)
	if unconfDel.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting ACME account without confirmation, got %d: %s", unconfDel.Code, unconfDel.Body.String())
	}
	confDel := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/acme-accounts/"+customID, protocol.DeleteACMEAccountRequest{
		Actor:           "cert-admin",
		ViaConfirmation: true,
	}, headers)
	if confDel.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting ACME account with confirmation, got %d: %s", confDel.Code, confDel.Body.String())
	}
	if _, err := store.GetACMEAccount(context.Background(), customID); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound after ACME delete, got %v", err)
	}

	// 8. Audit logs must NEVER contain raw private key or EAB HMAC secrets.
	audits, _ := store.ListAuditLogs(context.Background(), "", 200)
	auditRaw, _ := json.Marshal(audits)
	for _, secret := range []string{leKeyPEM, zeroSSLEABSecret, rotatedZeroSecret, gtsEABSecret, "PRIVATE KEY"} {
		if strings.Contains(string(auditRaw), secret) {
			t.Fatalf("SECURITY VIOLATION: audit_logs leaked secret %q", secret)
		}
	}

	// 9. Missing OHP_SECRET_KEY fails cleanly and never persists plaintext.
	noKeyStore := NewMemStore()
	noKeyCfg := DefaultConfig()
	noKeyCfg.AdminKey = testCertAdminKey
	noKeyCfg.SecretKeyHex = ""
	noKeySrv := NewServer(noKeyCfg, noKeyStore)
	_ = noKeySrv.SyncRegisteredPlugins(context.Background())
	noKeyRec := doJSONReq(t, noKeySrv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Email: "nokey@example.com",
	}, headers)
	if noKeyRec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 without OHP_SECRET_KEY, got %d: %s", noKeyRec.Code, noKeyRec.Body.String())
	}
	if list, _ := noKeyStore.ListACMEAccounts(context.Background()); len(list) != 0 {
		t.Fatalf("must not persist any ACME account when OHP_SECRET_KEY is missing, got %d", len(list))
	}
}

type acmeDeleteInUseRaceStore struct {
	*MemStore
}

func (s *acmeDeleteInUseRaceStore) DeleteACMEAccount(_ context.Context, _ string) error {
	return ErrResourceInUse
}

func TestACMEAccountDelete_ErrResourceInUseRaceWritesBlockedAudit(t *testing.T) {
	baseStore := NewMemStore()
	raceStore := &acmeDeleteInUseRaceStore{MemStore: baseStore}
	cfg := DefaultConfig()
	cfg.AdminKey = testCertAdminKey
	cfg.SecretKeyHex = testPluginSecretKeyHex
	cfg.DisableLocalExec = true
	srv := NewServer(cfg, raceStore)
	if err := srv.SyncRegisteredPlugins(context.Background()); err != nil {
		t.Fatalf("SyncRegisteredPlugins: %v", err)
	}
	headers := map[string]string{HeaderAdminKey: testCertAdminKey}

	createRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:  "Race Test LE",
		Email: "race@example.com",
		Actor: "race-admin",
	}, headers)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create ACME account failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var created protocol.ACMEAccountMutationResponse
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil || created.Account == nil {
		t.Fatalf("decode create ACME account: %v body=%s", err, createRec.Body.String())
	}

	delRec := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/acme-accounts/"+created.Account.ID, protocol.DeleteACMEAccountRequest{
		Actor:           "race-admin",
		ViaConfirmation: true,
	}, headers)
	if delRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on ErrResourceInUse race, got %d: %s", delRec.Code, delRec.Body.String())
	}
	var delResp protocol.ACMEAccountMutationResponse
	if err := json.Unmarshal(delRec.Body.Bytes(), &delResp); err != nil {
		t.Fatalf("decode delete response: %v", err)
	}
	if delResp.OK {
		t.Fatalf("expected ok=false on 409 conflict")
	}
	if delResp.AuditLog == nil || delResp.AuditLog.Result != protocol.AuditResultBlocked || delResp.AuditLog.Action != "acme_account_delete" || !delResp.AuditLog.ViaConfirmation {
		t.Fatalf("expected AuditResultBlocked auditLog on ErrResourceInUse 409, got %+v", delResp.AuditLog)
	}

	audits, err := baseStore.ListAuditLogs(context.Background(), "global", 50)
	if err != nil {
		t.Fatalf("ListAuditLogs: %v", err)
	}
	var sawBlocked bool
	for _, a := range audits {
		if a.Action == "acme_account_delete" && a.Result == protocol.AuditResultBlocked && a.Actor == "race-admin" && a.ViaConfirmation {
			sawBlocked = true
			break
		}
	}
	if !sawBlocked {
		t.Fatalf("expected persisted blocked audit entry for acme_account_delete, got %+v", audits)
	}
}

func TestACMEAccountUpdate_ReturnsRealCertificateCountAndClearsCustomEAB(t *testing.T) {
	srv, _, headers := newCertificatesTestServer(t)

	acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:         "Custom StepCA With EAB",
		CAProvider:   protocol.ACMECAProviderCustom,
		DirectoryURL: "https://stepca.internal.example/acme/directory",
		Email:        "pki@internal.example",
		EABKID:       "custom-kid-001",
		EABHMACKey:   "Custom-EAB-HMAC-Secret-Value-9999",
		Actor:        "cert-admin",
	}, headers)
	if acmeRec.Code != http.StatusCreated {
		t.Fatalf("create custom ACME account failed: %d %s", acmeRec.Code, acmeRec.Body.String())
	}
	var acmeResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)
	acmeID := acmeResp.Account.ID

	dnsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "CF For Count Test",
		CloudflareAPIToken: "cf-token-count-test-123456",
		Actor:              "cert-admin",
	}, headers)
	if dnsRec.Code != http.StatusCreated {
		t.Fatalf("create DNS account failed: %d %s", dnsRec.Code, dnsRec.Body.String())
	}
	var dnsResp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)

	for _, domain := range []string{"one.count.example", "two.count.example"} {
		certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
			Name:                domain,
			ACMEAccountID:       acmeID,
			Domains:             []string{domain},
			DefaultDNSAccountID: dnsResp.Account.ID,
			Actor:               "cert-admin",
		}, headers)
		if certRec.Code != http.StatusCreated {
			t.Fatalf("create cert %s failed: %d %s", domain, certRec.Code, certRec.Body.String())
		}
	}

	updRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/acme-accounts/"+acmeID, protocol.UpsertACMEAccountRequest{
		Name:     "Custom StepCA No EAB",
		ClearEAB: true,
		Actor:    "cert-admin",
	}, headers)
	if updRec.Code != http.StatusOK {
		t.Fatalf("PUT ACME account failed: %d %s", updRec.Code, updRec.Body.String())
	}
	var updResp protocol.ACMEAccountMutationResponse
	if err := json.Unmarshal(updRec.Body.Bytes(), &updResp); err != nil || updResp.Account == nil {
		t.Fatalf("decode PUT ACME account response: %v body=%s", err, updRec.Body.String())
	}
	if updResp.Account.CertificateCount != 2 {
		t.Fatalf("expected PUT response certificateCount=2, got %d", updResp.Account.CertificateCount)
	}
	if updResp.Account.EABKID != "" || updResp.Account.HasEABHMACKey || updResp.Account.EABHMACKeyMasked != "" {
		t.Fatalf("expected EAB credentials cleared on custom CA, got %+v", updResp.Account)
	}
}
