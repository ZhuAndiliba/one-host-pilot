package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"one-host-pilot/backend/internal/db"
	"one-host-pilot/backend/internal/dnsprovider"
	"one-host-pilot/backend/internal/protocol"
)

// TestPGStore_CertificatesACMEAndSharedDNS_Integration verifies migration 024,
// encrypted ACME accounts, certificates plugin sync/gating, and cross-plugin
// shared DNS account pool reference protection against a real PostgreSQL DB.
func TestPGStore_CertificatesACMEAndSharedDNS_Integration(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("OHP_DATABASE_URL"))
	if dsn == "" {
		t.Skip("OHP_DATABASE_URL not set; skipping live PostgreSQL certificates integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	t.Cleanup(pool.Close)

	// Run migrations twice to verify strict idempotency.
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate db (1st): %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate db (2nd): %v", err)
	}

	// Snapshot pre-existing plugin_configs rows so cleanup leaves shared test DB pristine.
	preExistingPlugins := make(map[string]bool)
	rows, err := pool.Query(ctx, `SELECT id, enabled FROM plugin_configs`)
	if err != nil {
		t.Fatalf("snapshot plugin_configs: %v", err)
	}
	for rows.Next() {
		var id string
		var en bool
		if scanErr := rows.Scan(&id, &en); scanErr == nil {
			preExistingPlugins[id] = en
		}
	}
	rows.Close()

	const testActor = "ohpd-cert-pg-test"
	var createdDNSAccountIDs []string
	var createdACMEAccountIDs []string
	certID1 := "test-pg-cert-" + NewID("c")
	certID2 := "test-pg-cert-" + NewID("c")

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		_, _ = pool.Exec(cleanCtx, `DELETE FROM dns_account_certificate_refs WHERE certificate_id IN ($1, $2)`, certID1, certID2)
		for _, id := range createdDNSAccountIDs {
			_, _ = pool.Exec(cleanCtx, `DELETE FROM dns_provider_accounts WHERE id = $1`, id)
		}
		for _, id := range createdACMEAccountIDs {
			_, _ = pool.Exec(cleanCtx, `DELETE FROM acme_accounts WHERE id = $1`, id)
		}
		_, _ = pool.Exec(cleanCtx, `DELETE FROM audit_logs WHERE actor = $1`, testActor)
		// Restore plugin_configs rows to pre-test snapshot.
		for _, p := range RegisteredPlugins() {
			id := p.Manifest().ID
			if origEn, existed := preExistingPlugins[id]; existed {
				_, _ = pool.Exec(cleanCtx, `UPDATE plugin_configs SET enabled = $2 WHERE id = $1`, id, origEn)
			} else {
				_, _ = pool.Exec(cleanCtx, `DELETE FROM plugin_configs WHERE id = $1`, id)
			}
		}
		if origDom, ok := preExistingPlugins[domainsPluginID]; ok {
			_, _ = pool.Exec(cleanCtx, `UPDATE plugin_configs SET enabled = $2 WHERE id = $1`, domainsPluginID, origDom)
		}
	})

	store := NewPGStore(pool)
	cfg := DefaultConfig()
	cfg.AdminKey = testCertAdminKey
	cfg.SecretKeyHex = testPluginSecretKeyHex
	srv := NewServer(cfg, store)
	clock := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })
	srv.SetDNSProviderFactory(func(kind dnsprovider.ProviderKind, _ dnsProviderCreds) (dnsprovider.Provider, error) {
		return fakeSharedDNSProvider{kind: kind}, nil
	})
	headers := map[string]string{HeaderAdminKey: testCertAdminKey}

	if err := srv.SyncRegisteredPlugins(ctx); err != nil {
		t.Fatalf("SyncRegisteredPlugins (1st): %v", err)
	}
	if on, err := store.IsPluginEnabled(ctx, certificatesPluginID); err != nil || !on {
		t.Fatalf("expected certificates plugin enabled after sync, got enabled=%v err=%v", on, err)
	}

	// 1. Disable domains while keeping certificates enabled -> shared DNS accounts remain usable in PGStore.
	dis := false
	if rec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/domains", protocol.PatchPluginRequest{Enabled: &dis, Actor: testActor}, headers); rec.Code != http.StatusOK {
		t.Fatalf("disable domains in PG failed: %d %s", rec.Code, rec.Body.String())
	}

	cfRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "PG Shared CF",
		CloudflareAPIToken: "pg-shared-cf-token-secret-7788",
		Actor:              testActor,
	}, headers)
	if cfRec.Code != http.StatusCreated {
		t.Fatalf("PG create shared DNS account failed: %d %s", cfRec.Code, cfRec.Body.String())
	}
	var cfResp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(cfRec.Body.Bytes(), &cfResp)
	if cfResp.Account == nil {
		t.Fatalf("missing created account: %s", cfRec.Body.String())
	}
	cfID := cfResp.Account.ID
	createdDNSAccountIDs = append(createdDNSAccountIDs, cfID)

	// Bind certificate & delegation references -> list returns certificateCount=2, delete returns 409 & ErrResourceInUse.
	if err := store.ReplaceCertificateDNSAccountRefs(ctx, certID1, "pg-app.example.com", []DNSAccountRefBinding{
		{AccountID: cfID, Usage: "default"},
	}, clock); err != nil {
		t.Fatalf("PG ReplaceCertificateDNSAccountRefs (1): %v", err)
	}
	if err := store.ReplaceCertificateDNSAccountRefs(ctx, certID2, "pg-delegated.org", []DNSAccountRefBinding{
		{AccountID: cfID, Usage: "cname_delegation"},
	}, clock); err != nil {
		t.Fatalf("PG ReplaceCertificateDNSAccountRefs (2): %v", err)
	}

	listDNS := doJSONReq(t, srv, http.MethodGet, "/api/v1/dns/accounts", nil, headers)
	if listDNS.Code != http.StatusOK {
		t.Fatalf("PG GET /api/v1/dns/accounts failed: %d %s", listDNS.Code, listDNS.Body.String())
	}
	var dnsPayload protocol.DNSProviderAccountsPayload
	_ = json.Unmarshal(listDNS.Body.Bytes(), &dnsPayload)
	foundCF := false
	for _, a := range dnsPayload.Accounts {
		if a.ID == cfID {
			foundCF = true
			if a.CertificateCount != 2 {
				t.Fatalf("expected PG certificateCount=2, got %d", a.CertificateCount)
			}
		}
	}
	if !foundCF {
		t.Fatalf("expected %s in PG list", cfID)
	}

	delConflict := doJSONReq(t, srv, http.MethodDelete, "/api/v1/dns/accounts/"+cfID, protocol.DeleteDNSProviderAccountRequest{
		Actor:           testActor,
		ViaConfirmation: true,
	}, headers)
	if delConflict.Code != http.StatusConflict {
		t.Fatalf("expected 409 in PG deleting referenced DNS account, got %d: %s", delConflict.Code, delConflict.Body.String())
	}
	if err := store.DeleteDNSProviderAccount(ctx, cfID, clock); !errors.Is(err, ErrResourceInUse) {
		t.Fatalf("expected ErrResourceInUse from PGStore.DeleteDNSProviderAccount, got %v", err)
	}

	// Unbind both -> confirmed delete succeeds in PG.
	if err := store.ReplaceCertificateDNSAccountRefs(ctx, certID1, "pg-app.example.com", nil, clock); err != nil {
		t.Fatalf("unbind cert1: %v", err)
	}
	if err := store.ReplaceCertificateDNSAccountRefs(ctx, certID2, "pg-delegated.org", nil, clock); err != nil {
		t.Fatalf("unbind cert2: %v", err)
	}
	delOK := doJSONReq(t, srv, http.MethodDelete, "/api/v1/dns/accounts/"+cfID, protocol.DeleteDNSProviderAccountRequest{
		Actor:           testActor,
		ViaConfirmation: true,
	}, headers)
	if delOK.Code != http.StatusOK {
		t.Fatalf("expected 200 in PG deleting unreferenced DNS account, got %d: %s", delOK.Code, delOK.Body.String())
	}

	// 2. Multi-ACME accounts in real PostgreSQL: encryption at rest, decryption helper, default switching, update & delete.
	const pgEABSecret = "PG-ZeroSSL-Real-EAB-Secret-Key-99001122"
	leRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Email: "pg-le@example.com",
		Actor: testActor,
	}, headers)
	if leRec.Code != http.StatusCreated {
		t.Fatalf("PG create LE ACME account failed: %d %s", leRec.Code, leRec.Body.String())
	}
	var leResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(leRec.Body.Bytes(), &leResp)
	createdACMEAccountIDs = append(createdACMEAccountIDs, leResp.Account.ID)

	zeroRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:       "PG ZeroSSL",
		CAProvider: protocol.ACMECAProviderZeroSSL,
		Email:      "pg-zero@example.com",
		EABKID:     "pg-kid-001",
		EABHMACKey: pgEABSecret,
		Actor:      testActor,
	}, headers)
	if zeroRec.Code != http.StatusCreated {
		t.Fatalf("PG create ZeroSSL ACME account failed: %d %s", zeroRec.Code, zeroRec.Body.String())
	}
	var zeroResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(zeroRec.Body.Bytes(), &zeroResp)
	createdACMEAccountIDs = append(createdACMEAccountIDs, zeroResp.Account.ID)

	// Inspect raw PostgreSQL columns directly: MUST be ciphertext ("v1:"), NEVER plaintext.
	var rawKeyEnc, rawEABEnc string
	if err := pool.QueryRow(ctx, `
		SELECT account_key_enc, eab_hmac_key_enc FROM acme_accounts WHERE id = $1
	`, zeroResp.Account.ID).Scan(&rawKeyEnc, &rawEABEnc); err != nil {
		t.Fatalf("query raw acme_accounts columns: %v", err)
	}
	if !strings.HasPrefix(rawKeyEnc, "v1:") || strings.Contains(rawKeyEnc, "PRIVATE KEY") {
		t.Fatalf("PG account_key_enc not encrypted: %q", rawKeyEnc)
	}
	if !strings.HasPrefix(rawEABEnc, "v1:") || strings.Contains(rawEABEnc, pgEABSecret) {
		t.Fatalf("PG eab_hmac_key_enc not encrypted: %q", rawEABEnc)
	}

	// Verify server decryption helper recovers valid signer and exact EAB HMAC key.
	storedZero, err := store.GetACMEAccount(ctx, zeroResp.Account.ID)
	if err != nil {
		t.Fatalf("PG GetACMEAccount: %v", err)
	}
	signer, decEAB, err := srv.decryptACMEAccountSecrets(storedZero)
	if err != nil || signer == nil || decEAB != pgEABSecret {
		t.Fatalf("PG decryptACMEAccountSecrets mismatch: signer=%v eab=%q err=%v", signer != nil, decEAB, err)
	}

	// Switch default to ZeroSSL + record registration URI + verify list ordering & delete.
	makeDefault := true
	updZero := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/acme-accounts/"+zeroResp.Account.ID, protocol.UpsertACMEAccountRequest{
		Name:      "PG ZeroSSL Default",
		IsDefault: &makeDefault,
		Actor:     testActor,
	}, headers)
	if updZero.Code != http.StatusOK {
		t.Fatalf("PG PUT ZeroSSL failed: %d %s", updZero.Code, updZero.Body.String())
	}
	if err := store.UpdateACMEAccountRegistration(ctx, zeroResp.Account.ID, "https://acme.zerossl.com/v2/DV90/account/42", protocol.ACMEAccountStatusRegistered, "", clock); err != nil {
		t.Fatalf("PG UpdateACMEAccountRegistration: %v", err)
	}

	listedACME, err := store.ListACMEAccounts(ctx)
	if err != nil || len(listedACME) < 2 {
		t.Fatalf("PG ListACMEAccounts failed: len=%d err=%v", len(listedACME), err)
	}
	if listedACME[0].ID != zeroResp.Account.ID || !listedACME[0].IsDefault || listedACME[0].Status != protocol.ACMEAccountStatusRegistered {
		t.Fatalf("expected ZeroSSL first as default registered account, got %+v", listedACME[0])
	}

	delACME := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/acme-accounts/"+leResp.Account.ID, protocol.DeleteACMEAccountRequest{
		Actor:           testActor,
		ViaConfirmation: true,
	}, headers)
	if delACME.Code != http.StatusOK {
		t.Fatalf("PG DELETE ACME account failed: %d %s", delACME.Code, delACME.Body.String())
	}
	if _, err := store.GetACMEAccount(ctx, leResp.Account.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after PG ACME delete, got %v", err)
	}
}

// TestPGStore_ManagedCertificatesLifecycle_Integration verifies migration 025,
// managed certificate CRUD, dual-mode DNS-01/CNAME delegation refs, real ACME
// DNS-01 issuance with encrypted PEM columns in PostgreSQL, run history,
// audited PEM export, and cascading safe delete against a live PostgreSQL DB.
func TestPGStore_ManagedCertificatesLifecycle_Integration(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("OHP_DATABASE_URL"))
	if dsn == "" {
		t.Skip("OHP_DATABASE_URL not set; skipping live PostgreSQL managed certificates integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate db (1st): %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate db (2nd): %v", err)
	}

	preExistingPlugins := make(map[string]bool)
	rows, err := pool.Query(ctx, `SELECT id, enabled FROM plugin_configs`)
	if err != nil {
		t.Fatalf("snapshot plugin_configs: %v", err)
	}
	for rows.Next() {
		var id string
		var en bool
		if scanErr := rows.Scan(&id, &en); scanErr == nil {
			preExistingPlugins[id] = en
		}
	}
	rows.Close()

	const testActor = "ohpd-managed-cert-pg-test"
	var createdCertIDs []string
	var createdDNSAccountIDs []string
	var createdACMEAccountIDs []string

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		for _, id := range createdCertIDs {
			_, _ = pool.Exec(cleanCtx, `DELETE FROM dns_account_certificate_refs WHERE certificate_id = $1`, id)
			_, _ = pool.Exec(cleanCtx, `DELETE FROM managed_certificates WHERE id = $1`, id)
		}
		for _, id := range createdDNSAccountIDs {
			_, _ = pool.Exec(cleanCtx, `DELETE FROM dns_provider_accounts WHERE id = $1`, id)
		}
		for _, id := range createdACMEAccountIDs {
			_, _ = pool.Exec(cleanCtx, `DELETE FROM acme_accounts WHERE id = $1`, id)
		}
		_, _ = pool.Exec(cleanCtx, `DELETE FROM audit_logs WHERE actor = $1`, testActor)
		for _, p := range RegisteredPlugins() {
			id := p.Manifest().ID
			if origEn, existed := preExistingPlugins[id]; existed {
				_, _ = pool.Exec(cleanCtx, `UPDATE plugin_configs SET enabled = $2 WHERE id = $1`, id, origEn)
			} else {
				_, _ = pool.Exec(cleanCtx, `DELETE FROM plugin_configs WHERE id = $1`, id)
			}
		}
	})

	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{
		"pgcert.test":     "cf-zone-pg-1",
		"pgdelegate.test": "ali-zone-pg-2",
	})

	store := NewPGStore(pool)
	cfg := DefaultConfig()
	cfg.AdminKey = testCertAdminKey
	cfg.SecretKeyHex = testPluginSecretKeyHex
	srv := NewServer(cfg, store)
	clock := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })
	srv.SetACMEHTTPClient(ca.httpClient())
	srv.SetDNSProviderFactory(dnsSrv.providerFactory())
	srv.SetTXTLookup(func(_ context.Context, host string) ([]string, error) {
		return dnsSrv.txtValues(host), nil
	})
	srv.SetCNAMELookup(func(_ context.Context, host string) (string, error) {
		if strings.EqualFold(strings.TrimSuffix(host, "."), "_acme-challenge.ext.other.org") {
			return "_acme-challenge.ext.pgdelegate.test.", nil
		}
		return "", errors.New("not found")
	})
	headers := map[string]string{HeaderAdminKey: testCertAdminKey}

	if err := srv.SyncRegisteredPlugins(ctx); err != nil {
		t.Fatalf("SyncRegisteredPlugins: %v", err)
	}

	// 1. Seed ACME account + two shared DNS accounts (direct Cloudflare + CNAME delegation Aliyun).
	acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:         "PG Mock CA",
		CAProvider:   protocol.ACMECAProviderCustom,
		DirectoryURL: ca.directoryURL(),
		Email:        "pg-cert@pgcert.test",
		Actor:        testActor,
	}, headers)
	if acmeRec.Code != http.StatusCreated {
		t.Fatalf("PG create ACME account: %d %s", acmeRec.Code, acmeRec.Body.String())
	}
	var acmeResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)
	acmeID := acmeResp.Account.ID
	createdACMEAccountIDs = append(createdACMEAccountIDs, acmeID)

	cfRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "PG Direct CF",
		CloudflareAPIToken: "pg-direct-cf-token-1234",
		Actor:              testActor,
	}, headers)
	var cfResp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(cfRec.Body.Bytes(), &cfResp)
	cfID := cfResp.Account.ID
	createdDNSAccountIDs = append(createdDNSAccountIDs, cfID)

	aliRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:              "aliyun",
		Name:                  "PG Delegate Aliyun",
		AliyunAccessKeyID:     "LTAI5tPGDelegateKey",
		AliyunAccessKeySecret: "PGDelegateSecret9999",
		Actor:                 testActor,
	}, headers)
	var aliResp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(aliRec.Body.Bytes(), &aliResp)
	aliID := aliResp.Account.ID
	createdDNSAccountIDs = append(createdDNSAccountIDs, aliID)

	// 2. Create managed certificate referencing BOTH DNS accounts (direct + CNAME delegation).
	certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
		Name:                "PG Multi-SAN Delegated",
		ACMEAccountID:       acmeID,
		Domains:             []string{"app.pgcert.test", "ext.other.org"},
		KeyAlgorithm:        protocol.CertKeyAlgoEC256,
		ValidationMode:      protocol.CertValidationModeDirect,
		DefaultDNSAccountID: cfID,
		ValidationRules: []protocol.CertificateDomainValidationRule{
			{
				Domain:               "ext.other.org",
				Mode:                 protocol.CertValidationModeCNAMEDelegation,
				DNSAccountID:         aliID,
				DelegationTargetFQDN: "_acme-challenge.ext.pgdelegate.test",
			},
		},
		Actor: testActor,
	}, headers)
	if certRec.Code != http.StatusCreated {
		t.Fatalf("PG create managed cert: %d %s", certRec.Code, certRec.Body.String())
	}
	var certResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)
	certID := certResp.Certificate.ID
	createdCertIDs = append(createdCertIDs, certID)

	// Both DNS accounts and ACME account MUST return 409 in real PGStore while referenced!
	for _, id := range []string{cfID, aliID} {
		del := doJSONReq(t, srv, http.MethodDelete, "/api/v1/dns/accounts/"+id, protocol.DeleteDNSProviderAccountRequest{
			ViaConfirmation: true,
			Actor:           testActor,
		}, headers)
		if del.Code != http.StatusConflict {
			t.Fatalf("expected 409 deleting referenced DNS account %s in PG, got %d: %s", id, del.Code, del.Body.String())
		}
	}
	if delA := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/acme-accounts/"+acmeID, protocol.DeleteACMEAccountRequest{
		ViaConfirmation: true,
		Actor:           testActor,
	}, headers); delA.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting referenced ACME account in PG, got %d: %s", delA.Code, delA.Body.String())
	}

	// 3. Issue via ACME DNS-01 + CNAME delegation and inspect raw PostgreSQL columns directly!
	issueRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/issue", protocol.IssueManagedCertificateRequest{
		Actor: testActor,
	}, headers)
	if issueRec.Code != http.StatusOK {
		t.Fatalf("PG issue managed cert failed: %d %s", issueRec.Code, issueRec.Body.String())
	}

	var rawFullchainEnc, rawPrivkeyEnc, dbStatus string
	if err := pool.QueryRow(ctx, `
		SELECT status, fullchain_pem_enc, privkey_pem_enc
		FROM managed_certificates
		WHERE id = $1
	`, certID).Scan(&dbStatus, &rawFullchainEnc, &rawPrivkeyEnc); err != nil {
		t.Fatalf("query raw managed_certificates row: %v", err)
	}
	if dbStatus != protocol.ManagedCertStatusIssued {
		t.Fatalf("expected status=issued in PG, got %q", dbStatus)
	}
	if !strings.HasPrefix(rawFullchainEnc, "v1:") || strings.Contains(rawFullchainEnc, "BEGIN CERTIFICATE") {
		t.Fatalf("PG fullchain_pem_enc is not encrypted ciphertext: %q", rawFullchainEnc)
	}
	if !strings.HasPrefix(rawPrivkeyEnc, "v1:") || strings.Contains(rawPrivkeyEnc, "PRIVATE KEY") {
		t.Fatalf("PG privkey_pem_enc is not encrypted ciphertext: %q", rawPrivkeyEnc)
	}

	// Verify PGStore.UpsertManagedCertificate NEVER overwrites issuance-owned columns on update.
	pgStoredBefore, err := store.GetManagedCertificate(ctx, certID)
	if err != nil {
		t.Fatalf("PG GetManagedCertificate: %v", err)
	}
	pgConfigOnly := *pgStoredBefore
	pgConfigOnly.Name = "PG Multi-SAN Renamed"
	pgConfigOnly.Status = protocol.ManagedCertStatusPending
	pgConfigOnly.FullchainPEMEnc = ""
	pgConfigOnly.PrivkeyPEMEnc = ""
	pgConfigOnly.CertFingerprint = ""
	pgConfigOnly.CertNotAfter = nil
	pgAfterUpsert, err := store.UpsertManagedCertificate(ctx, pgConfigOnly, []DNSAccountRefBinding{
		{AccountID: cfID, Usage: "default"},
		{AccountID: aliID, Usage: protocol.CertValidationModeCNAMEDelegation},
	}, clock.Add(time.Second))
	if err != nil {
		t.Fatalf("PG UpsertManagedCertificate config update: %v", err)
	}
	if pgAfterUpsert.Name != "PG Multi-SAN Renamed" || pgAfterUpsert.Status != protocol.ManagedCertStatusIssued || pgAfterUpsert.FullchainPEMEnc != rawFullchainEnc || pgAfterUpsert.PrivkeyPEMEnc != rawPrivkeyEnc || pgAfterUpsert.CertFingerprint != pgStoredBefore.CertFingerprint {
		t.Fatalf("PG UpsertManagedCertificate overwrote issuance-owned columns! got %+v", pgAfterUpsert)
	}

	// Verify run persisted in PG.
	runsRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/certificates/"+certID+"/runs", nil, headers)
	if runsRec.Code != http.StatusOK {
		t.Fatalf("PG GET runs failed: %d %s", runsRec.Code, runsRec.Body.String())
	}
	var runsPayload protocol.CertificateRunsPayload
	_ = json.Unmarshal(runsRec.Body.Bytes(), &runsPayload)
	if len(runsPayload.Runs) != 1 || runsPayload.Runs[0].Status != protocol.CertRunStatusSuccess {
		t.Fatalf("expected 1 success run in PG, got %+v", runsPayload.Runs)
	}

	// 4. Audited PEM export in PG (POST + ViaConfirmation + Cache-Control: no-store).
	getPrivBlocked := doJSONReq(t, srv, http.MethodGet, "/api/v1/certificates/"+certID+"/download?part=privkey&actor="+testActor, nil, headers)
	if getPrivBlocked.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on GET privkey export in PG, got %d", getPrivBlocked.Code)
	}
	pkRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/download", protocol.DownloadCertificateRequest{
		Part:            "privkey",
		Actor:           testActor,
		ViaConfirmation: true,
	}, headers)
	if pkRec.Code != http.StatusOK || !strings.Contains(pkRec.Header().Get("Cache-Control"), "no-store") || !strings.Contains(pkRec.Body.String(), "PRIVATE KEY") {
		t.Fatalf("PG privkey export failed: code=%d cc=%q", pkRec.Code, pkRec.Header().Get("Cache-Control"))
	}

	// 5. Confirmed delete cascades runs and clears dns_account_certificate_refs so DNS + ACME accounts become deletable!
	delCert := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/"+certID, protocol.DeleteManagedCertificateRequest{
		ViaConfirmation: true,
		Actor:           testActor,
	}, headers)
	if delCert.Code != http.StatusOK {
		t.Fatalf("PG DELETE managed cert failed: %d %s", delCert.Code, delCert.Body.String())
	}
	var leftoverRuns, leftoverRefs int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM certificate_runs WHERE certificate_id = $1`, certID).Scan(&leftoverRuns)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM dns_account_certificate_refs WHERE certificate_id = $1`, certID).Scan(&leftoverRefs)
	if leftoverRuns != 0 || leftoverRefs != 0 {
		t.Fatalf("expected 0 leftover runs & refs in PG after cert delete, got runs=%d refs=%d", leftoverRuns, leftoverRefs)
	}
}

// TestPGStore_CertificateDeployTargets_Integration verifies migration 026,
// target CRUD, config-upsert state preservation, deploy fingerprint tracking,
// partial disconnect blocking, per-target run history, and ON DELETE CASCADE
// against a real PostgreSQL 18 database.
func TestPGStore_CertificateDeployTargets_Integration(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("OHP_DATABASE_URL"))
	if dsn == "" {
		t.Skip("OHP_DATABASE_URL not set; skipping live PostgreSQL deploy targets integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate db (1st): %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate db (2nd): %v", err)
	}

	preExistingPlugins := make(map[string]bool)
	rows, err := pool.Query(ctx, `SELECT id, enabled FROM plugin_configs`)
	if err != nil {
		t.Fatalf("snapshot plugin_configs: %v", err)
	}
	for rows.Next() {
		var id string
		var en bool
		if scanErr := rows.Scan(&id, &en); scanErr == nil {
			preExistingPlugins[id] = en
		}
	}
	rows.Close()

	const testActor = "ohpd-deploy-target-pg-test"
	hostOnlineID := "test-pg-deploy-online-" + NewID("h")
	hostDiscID := "test-pg-deploy-disc-" + NewID("h")
	var createdCertIDs []string
	var createdDNSAccountIDs []string
	var createdACMEAccountIDs []string

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		for _, id := range createdCertIDs {
			_, _ = pool.Exec(cleanCtx, `DELETE FROM dns_account_certificate_refs WHERE certificate_id = $1`, id)
			_, _ = pool.Exec(cleanCtx, `DELETE FROM managed_certificates WHERE id = $1`, id)
		}
		for _, id := range createdDNSAccountIDs {
			_, _ = pool.Exec(cleanCtx, `DELETE FROM dns_provider_accounts WHERE id = $1`, id)
		}
		for _, id := range createdACMEAccountIDs {
			_, _ = pool.Exec(cleanCtx, `DELETE FROM acme_accounts WHERE id = $1`, id)
		}
		_, _ = pool.Exec(cleanCtx, `DELETE FROM hosts WHERE id IN ($1, $2)`, hostOnlineID, hostDiscID)
		_, _ = pool.Exec(cleanCtx, `DELETE FROM audit_logs WHERE actor = $1`, testActor)
		for _, p := range RegisteredPlugins() {
			id := p.Manifest().ID
			if origEn, existed := preExistingPlugins[id]; existed {
				_, _ = pool.Exec(cleanCtx, `UPDATE plugin_configs SET enabled = $2 WHERE id = $1`, id, origEn)
			} else {
				_, _ = pool.Exec(cleanCtx, `DELETE FROM plugin_configs WHERE id = $1`, id)
			}
		}
	})

	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"pgdeploy.test": "cf-zone-pgdeploy"})

	store := NewPGStore(pool)
	cfg := DefaultConfig()
	cfg.AdminKey = testCertAdminKey
	cfg.SecretKeyHex = testPluginSecretKeyHex
	cfg.DisableLocalExec = true
	srv := NewServer(cfg, store)
	clock := time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })
	srv.SetACMEHTTPClient(ca.httpClient())
	srv.SetDNSProviderFactory(dnsSrv.providerFactory())
	srv.SetTXTLookup(func(_ context.Context, host string) ([]string, error) {
		return dnsSrv.txtValues(host), nil
	})
	srv.SetSSHRunner(func(_ context.Context, _ []byte, _ string, _ ...string) ([]byte, error) {
		return []byte("pg ssh ok"), nil
	})
	headers := map[string]string{HeaderAdminKey: testCertAdminKey}

	if err := srv.SyncRegisteredPlugins(ctx); err != nil {
		t.Fatalf("SyncRegisteredPlugins: %v", err)
	}

	// Register online & soon-disconnected hosts in real PG.
	onlineReg := registerTestHostWithProbe(t, srv, store, headers, hostOnlineID, "PG Online Edge", "203.0.113.71", "root", clock, true)
	_ = registerTestHostWithProbe(t, srv, store, headers, hostDiscID, "PG Disc Edge", "203.0.113.72", "root", clock, true)

	// Seed ACME, DNS & issued cert in real PG.
	acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:         "PG Deploy CA",
		CAProvider:   protocol.ACMECAProviderCustom,
		DirectoryURL: ca.directoryURL(),
		Email:        "pg-deploy@pgdeploy.test",
		Actor:        testActor,
	}, headers)
	var acmeResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)
	createdACMEAccountIDs = append(createdACMEAccountIDs, acmeResp.Account.ID)

	dnsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "PG Deploy CF",
		CloudflareAPIToken: "pg-deploy-cf-token-5555",
		Actor:              testActor,
	}, headers)
	var dnsResp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)
	createdDNSAccountIDs = append(createdDNSAccountIDs, dnsResp.Account.ID)

	certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
		Name:                "PG Deployed Cert",
		ACMEAccountID:       acmeResp.Account.ID,
		Domains:             []string{"edge.pgdeploy.test"},
		DefaultDNSAccountID: dnsResp.Account.ID,
		Actor:               testActor,
	}, headers)
	var certResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)
	certID := certResp.Certificate.ID
	createdCertIDs = append(createdCertIDs, certID)

	issueRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/issue", protocol.IssueManagedCertificateRequest{Actor: testActor}, headers)
	if issueRec.Code != http.StatusOK {
		t.Fatalf("PG issue cert failed: %d %s", issueRec.Code, issueRec.Body.String())
	}
	var issueResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(issueRec.Body.Bytes(), &issueResp)
	certFP := issueResp.Certificate.CertFingerprint

	// Create 2 targets in PG.
	createT := func(hID, name string) string {
		r := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
			Name:       name,
			TargetType: protocol.CertDeployTargetTypeManagedHostFile,
			HostID:     hID,
			Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
				CertPath:     "/etc/nginx/ssl/edge.pgdeploy.test/fullchain.pem",
				KeyPath:      "/etc/nginx/ssl/edge.pgdeploy.test/privkey.pem",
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
	onlineTargetID := createT(hostOnlineID, "PG Online Nginx")
	discTargetID := createT(hostDiscID, "PG Disconnected Nginx")

	// Advance clock so hostDiscID disconnects, keep hostOnlineID fresh.
	clock = clock.Add(5 * time.Minute)
	sendTestProbeReport(t, srv, onlineReg, "pg-online-digest-2", 22)

	// Batch deploy -> online target synced with fingerprint, disconnected target blocked_disconnected!
	depRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           testActor,
	}, headers)
	if depRec.Code != http.StatusOK {
		t.Fatalf("PG partial batch deploy failed: %d %s", depRec.Code, depRec.Body.String())
	}

	// Verify ListCertificateDeployTargetsByHost & state persistence in PG.
	byHost, err := store.ListCertificateDeployTargetsByHost(ctx, hostOnlineID)
	if err != nil || len(byHost) != 1 || byHost[0].Status != protocol.CertDeployTargetStatusSynced || byHost[0].LastDeployedFingerprint != certFP {
		t.Fatalf("PG ListCertificateDeployTargetsByHost online mismatch: %+v err=%v", byHost, err)
	}
	discTargets, err := store.ListCertificateDeployTargetsByHost(ctx, hostDiscID)
	if err != nil || len(discTargets) != 1 || discTargets[0].Status != protocol.CertDeployTargetStatusBlockedDisconnected {
		t.Fatalf("PG ListCertificateDeployTargetsByHost disconnected mismatch: %+v err=%v", discTargets, err)
	}

	// Verify PGStore.UpsertCertificateDeployTarget preserves runtime status & fingerprint on non-dest rename.
	updName := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/"+certID+"/targets/"+onlineTargetID, protocol.UpsertCertificateDeployTargetRequest{
		Name:       "PG Online Nginx Renamed",
		TargetType: protocol.CertDeployTargetTypeManagedHostFile,
		HostID:     hostOnlineID,
		Config: mustMarshalTargetConfig(t, protocol.ManagedHostFileTargetConfig{
			CertPath:     "/etc/nginx/ssl/edge.pgdeploy.test/fullchain.pem",
			KeyPath:      "/etc/nginx/ssl/edge.pgdeploy.test/privkey.pem",
			ReloadAction: protocol.CertHostReloadNginx,
		}),
		Actor: testActor,
	}, headers)
	if updName.Code != http.StatusOK {
		t.Fatalf("PG rename target failed: %d %s", updName.Code, updName.Body.String())
	}
	afterRename, err := store.GetCertificateDeployTarget(ctx, certID, onlineTargetID)
	if err != nil || afterRename.Name != "PG Online Nginx Renamed" || afterRename.Status != protocol.CertDeployTargetStatusSynced || afterRename.LastDeployedFingerprint != certFP {
		t.Fatalf("PG UpsertCertificateDeployTarget overwrote deploy state! got %+v err=%v", afterRename, err)
	}

	// Verify runs include target_id in PG.
	runs, err := store.ListCertificateRuns(ctx, certID, 20)
	if err != nil || len(runs) < 3 {
		t.Fatalf("expected >=3 runs (issue + 2 deploys) in PG, got %d (err=%v)", len(runs), err)
	}
	foundTargetRun := false
	for _, r := range runs {
		if r.TargetID == discTargetID && r.Status == protocol.CertRunStatusBlocked {
			foundTargetRun = true
		}
	}
	if !foundTargetRun {
		t.Fatalf("expected blocked run with target_id=%s in PG, got %+v", discTargetID, runs)
	}

	// Delete parent certificate -> verify ON DELETE CASCADE cleans up certificate_deploy_targets!
	delCert := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/"+certID, protocol.DeleteManagedCertificateRequest{
		ViaConfirmation: true,
		Actor:           testActor,
	}, headers)
	if delCert.Code != http.StatusOK {
		t.Fatalf("PG delete cert failed: %d %s", delCert.Code, delCert.Body.String())
	}
	var remainingTargets int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM certificate_deploy_targets WHERE managed_certificate_id = $1`, certID).Scan(&remainingTargets)
	if remainingTargets != 0 {
		t.Fatalf("expected 0 remaining targets after PG cert delete cascade, got %d", remainingTargets)
	}
}
