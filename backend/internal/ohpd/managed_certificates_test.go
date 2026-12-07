package ohpd

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"one-host-pilot/backend/internal/dnsprovider"
	"one-host-pilot/backend/internal/protocol"
)

func seedTestACMEAndDNSAccounts(t *testing.T, srv *Server, headers map[string]string) (acmeID, dnsDefaultID, dnsDelegateID string) {
	t.Helper()
	srv.SetDNSProviderFactory(func(kind dnsprovider.ProviderKind, _ dnsProviderCreds) (dnsprovider.Provider, error) {
		return fakeSharedDNSProvider{kind: kind}, nil
	})

	acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		Name:       "LE Default",
		CAProvider: protocol.ACMECAProviderLetsEncrypt,
		Email:      "ops@example.com",
	}, headers)
	if acmeRec.Code != http.StatusCreated {
		t.Fatalf("seed acme account failed: %d %s", acmeRec.Code, acmeRec.Body.String())
	}
	var acmeResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)
	acmeID = acmeResp.Account.ID

	dns1 := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "Primary CF",
		CloudflareAPIToken: "cf-primary-secret-token-1234",
	}, headers)
	if dns1.Code != http.StatusCreated {
		t.Fatalf("seed default dns account failed: %d %s", dns1.Code, dns1.Body.String())
	}
	var dns1Resp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(dns1.Body.Bytes(), &dns1Resp)
	dnsDefaultID = dns1Resp.Account.ID

	dns2 := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:              "aliyun",
		Name:                  "Delegation Aliyun",
		AliyunAccessKeyID:     "LTAI5tDelegateKey123",
		AliyunAccessKeySecret: "DelegateSecret456789",
	}, headers)
	if dns2.Code != http.StatusCreated {
		t.Fatalf("seed delegate dns account failed: %d %s", dns2.Code, dns2.Body.String())
	}
	var dns2Resp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(dns2.Body.Bytes(), &dns2Resp)
	dnsDelegateID = dns2Resp.Account.ID

	return acmeID, dnsDefaultID, dnsDelegateID
}

func TestManagedCertificates_CRUDAuthProbeIsolationAndRefProtection(t *testing.T) {
	srv, store, headers := newCertificatesTestServer(t)
	acmeID, dnsDefaultID, dnsDelegateID := seedTestACMEAndDNSAccounts(t, srv, headers)

	// 1. Auth required & probe port strictly returns 404 on all managed certificate routes.
	certRoutes := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/certificates"},
		{http.MethodPost, "/api/v1/certificates"},
		{http.MethodGet, "/api/v1/certificates/cert-1"},
		{http.MethodPut, "/api/v1/certificates/cert-1"},
		{http.MethodDelete, "/api/v1/certificates/cert-1"},
		{http.MethodPost, "/api/v1/certificates/cert-1/issue"},
		{http.MethodGet, "/api/v1/certificates/cert-1/runs"},
		{http.MethodGet, "/api/v1/certificates/cert-1/download"},
		{http.MethodPost, "/api/v1/certificates/cert-1/download"},
		{http.MethodPost, "/api/v1/certificates/verify-cname"},
	}
	for _, rt := range certRoutes {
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

	// 2. Reject invalid inputs cleanly (invalid domain, invalid key algorithm, missing CNAME target).
	for _, badReq := range []protocol.UpsertManagedCertificateRequest{
		{ACMEAccountID: acmeID, Domains: []string{"not a domain"}, DefaultDNSAccountID: dnsDefaultID},
		{ACMEAccountID: acmeID, Domains: []string{"*.com"}, DefaultDNSAccountID: dnsDefaultID},
		{ACMEAccountID: acmeID, Domains: []string{"app.example.com"}, KeyAlgorithm: "ed25519", DefaultDNSAccountID: dnsDefaultID},
		{ACMEAccountID: acmeID, Domains: []string{"app.example.com"}, ValidationMode: protocol.CertValidationModeCNAMEDelegation, DefaultDNSAccountID: dnsDefaultID},
		{ACMEAccountID: acmeID, Domains: []string{"app.example.com"}}, // missing DNS account
	} {
		rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", badReq, headers)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid cert req %+v, got %d: %s", badReq, rec.Code, rec.Body.String())
		}
	}

	// 3. Create managed certificate with multi-SAN + wildcard + per-domain CNAME delegation + domain/endpoint link.
	autoRenew := true
	renewDays := 30
	createRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
		Name:                "Core Edge Wildcard",
		ACMEAccountID:       acmeID,
		Domains:             []string{"Example.COM.", "*.example.com", "example.com", "shop.external.org"},
		RegisteredDomainID:  "dom-example",
		HostnameEndpointID:  "ep-api-example",
		KeyAlgorithm:        protocol.CertKeyAlgoEC256,
		ValidationMode:      protocol.CertValidationModeDirect,
		DefaultDNSAccountID: dnsDefaultID,
		ValidationRules: []protocol.CertificateDomainValidationRule{
			{
				Domain:               "shop.external.org",
				Mode:                 protocol.CertValidationModeCNAMEDelegation,
				DNSAccountID:         dnsDelegateID,
				DelegationTargetFQDN: "_acme-challenge.verify.delegate.cn",
			},
		},
		AutoRenew:       &autoRenew,
		RenewBeforeDays: &renewDays,
		Actor:           "cert-admin",
	}, headers)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/certificates failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var createResp protocol.ManagedCertificateMutationResponse
	if err := json.Unmarshal(createRec.Body.Bytes(), &createResp); err != nil || createResp.Certificate == nil {
		t.Fatalf("unmarshal create cert response: %v %s", err, createRec.Body.String())
	}
	cert := createResp.Certificate
	if cert.Status != protocol.ManagedCertStatusPending || cert.HasCertificate || cert.DaysLeft != nil {
		t.Fatalf("unexpected initial cert state: %+v", cert)
	}
	if len(cert.Domains) != 3 || cert.Domains[0] != "example.com" || cert.Domains[1] != "*.example.com" || cert.Domains[2] != "shop.external.org" {
		t.Fatalf("expected normalized deduplicated domains, got %v", cert.Domains)
	}
	if cert.RegisteredDomainID != "dom-example" || cert.HostnameEndpointID != "ep-api-example" {
		t.Fatalf("expected dual-track link IDs preserved, got %+v", cert)
	}

	// 4. Both default DNS account AND CNAME-delegation DNS account must be protected with 409 on delete!
	for _, accID := range []string{dnsDefaultID, dnsDelegateID} {
		delDNS := doJSONReq(t, srv, http.MethodDelete, "/api/v1/dns/accounts/"+accID, protocol.DeleteDNSProviderAccountRequest{
			ViaConfirmation: true,
			Actor:           "cert-admin",
		}, headers)
		if delDNS.Code != http.StatusConflict {
			t.Fatalf("expected 409 deleting referenced DNS account %s, got %d: %s", accID, delDNS.Code, delDNS.Body.String())
		}
		if !strings.Contains(delDNS.Body.String(), cert.ID) {
			t.Fatalf("expected 409 response to list referencing certificate %s: %s", cert.ID, delDNS.Body.String())
		}
	}

	// 5. ACME account must show certificateCount=1 and return 409 on delete while referenced.
	listACME := doJSONReq(t, srv, http.MethodGet, "/api/v1/certificates/acme-accounts", nil, headers)
	if listACME.Code != http.StatusOK {
		t.Fatalf("GET acme-accounts failed: %d", listACME.Code)
	}
	var acmePayload protocol.ACMEAccountsPayload
	_ = json.Unmarshal(listACME.Body.Bytes(), &acmePayload)
	if len(acmePayload.Accounts) != 1 || acmePayload.Accounts[0].CertificateCount != 1 {
		t.Fatalf("expected ACME account certificateCount=1, got %+v", acmePayload.Accounts)
	}
	delACME := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/acme-accounts/"+acmeID, protocol.DeleteACMEAccountRequest{
		ViaConfirmation: true,
	}, headers)
	if delACME.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting referenced ACME account, got %d: %s", delACME.Code, delACME.Body.String())
	}

	// 6. Update certificate to remove CNAME delegated domain -> dnsDelegateID becomes deletable while dnsDefaultID stays 409.
	updRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/"+cert.ID, protocol.UpsertManagedCertificateRequest{
		Name:                "Core Edge Updated",
		ACMEAccountID:       acmeID,
		Domains:             []string{"example.com", "*.example.com"},
		KeyAlgorithm:        protocol.CertKeyAlgoRSA2048,
		ValidationMode:      protocol.CertValidationModeDirect,
		DefaultDNSAccountID: dnsDefaultID,
		Actor:               "cert-admin",
	}, headers)
	if updRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/certificates/%s failed: %d %s", cert.ID, updRec.Code, updRec.Body.String())
	}
	delDelegateOK := doJSONReq(t, srv, http.MethodDelete, "/api/v1/dns/accounts/"+dnsDelegateID, protocol.DeleteDNSProviderAccountRequest{
		ViaConfirmation: true,
	}, headers)
	if delDelegateOK.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting now-unreferenced delegate DNS account, got %d: %s", delDelegateOK.Code, delDelegateOK.Body.String())
	}

	// 7. Disabling certificates plugin blocks managed certificate endpoints with 403 plugin_disabled and preserves data.
	dis := false
	_ = doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/certificates", protocol.PatchPluginRequest{Enabled: &dis}, headers)
	blockedList := doJSONReq(t, srv, http.MethodGet, "/api/v1/certificates", nil, headers)
	if blockedList.Code != http.StatusForbidden || !strings.Contains(blockedList.Body.String(), `"plugin_disabled"`) {
		t.Fatalf("expected 403 plugin_disabled on GET /api/v1/certificates, got %d: %s", blockedList.Code, blockedList.Body.String())
	}
	en := true
	_ = doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/certificates", protocol.PatchPluginRequest{Enabled: &en}, headers)

	// 8. Delete requires confirmation (blocked + audited when false), succeeds when true, and releases refs.
	delUnconfirmed := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/"+cert.ID, protocol.DeleteManagedCertificateRequest{
		ViaConfirmation: false,
		Actor:           "cert-admin",
	}, headers)
	if delUnconfirmed.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when deleting cert without confirmation, got %d: %s", delUnconfirmed.Code, delUnconfirmed.Body.String())
	}
	delConfirmed := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/"+cert.ID, protocol.DeleteManagedCertificateRequest{
		ViaConfirmation: true,
		Actor:           "cert-admin",
	}, headers)
	if delConfirmed.Code != http.StatusOK {
		t.Fatalf("expected 200 when deleting cert with confirmation, got %d: %s", delConfirmed.Code, delConfirmed.Body.String())
	}

	// Now default DNS account and ACME account can be deleted cleanly.
	if rec := doJSONReq(t, srv, http.MethodDelete, "/api/v1/dns/accounts/"+dnsDefaultID, protocol.DeleteDNSProviderAccountRequest{ViaConfirmation: true}, headers); rec.Code != http.StatusOK {
		t.Fatalf("expected default DNS account deletable after cert deletion, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/acme-accounts/"+acmeID, protocol.DeleteACMEAccountRequest{ViaConfirmation: true}, headers); rec.Code != http.StatusOK {
		t.Fatalf("expected ACME account deletable after cert deletion, got %d: %s", rec.Code, rec.Body.String())
	}

	// Verify audit logs recorded create, update, blocked delete, and confirmed delete.
	logs, _ := store.ListAuditLogs(context.Background(), "", 50)
	var sawBlockedDelete, sawSuccessDelete bool
	for _, l := range logs {
		if l.Action == "certificate_delete" && l.Result == protocol.AuditResultBlocked {
			sawBlockedDelete = true
		}
		if l.Action == "certificate_delete" && l.Result == protocol.AuditResultSuccess && l.ViaConfirmation {
			sawSuccessDelete = true
		}
	}
	if !sawBlockedDelete || !sawSuccessDelete {
		t.Fatalf("expected both blocked and confirmed certificate_delete audit logs, got blocked=%v success=%v", sawBlockedDelete, sawSuccessDelete)
	}
}

func TestManagedCertificates_VerifyCNAMEDelegationEndpoint(t *testing.T) {
	srv, _, headers := newCertificatesTestServer(t)

	srv.SetCNAMELookup(func(_ context.Context, host string) (string, error) {
		switch strings.ToLower(strings.TrimSuffix(host, ".")) {
		case "_acme-challenge.example.com":
			return "_acme-challenge.verify.delegate.cn.", nil
		case "_acme-challenge.mismatch.org":
			return "wrong.other.net.", nil
		default:
			return "", errors.New("no such host")
		}
	})

	// 1. Wildcard & apex match succeeds.
	okRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/verify-cname", protocol.VerifyCNAMEDelegationRequest{
		Domains:              []string{"*.example.com"},
		DelegationTargetFQDN: "_acme-challenge.verify.delegate.cn",
	}, headers)
	if okRec.Code != http.StatusOK {
		t.Fatalf("verify-cname matched request failed: %d %s", okRec.Code, okRec.Body.String())
	}
	var okResp protocol.VerifyCNAMEDelegationResponse
	_ = json.Unmarshal(okRec.Body.Bytes(), &okResp)
	if !okResp.OK || len(okResp.Results) != 1 || !okResp.Results[0].Matched {
		t.Fatalf("expected matched CNAME result, got %+v", okResp)
	}
	if okResp.Results[0].ChallengeFQDN != "_acme-challenge.example.com" {
		t.Fatalf("expected wildcard stripped challenge FQDN, got %q", okResp.Results[0].ChallengeFQDN)
	}
	if !strings.Contains(okResp.Results[0].Guidance, "_acme-challenge.example.com CNAME _acme-challenge.verify.delegate.cn") {
		t.Fatalf("expected exact CNAME guidance, got %q", okResp.Results[0].Guidance)
	}

	// 2. Batch check with mismatch and missing records reports exact mismatch & guidance.
	mixedRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/verify-cname", protocol.VerifyCNAMEDelegationRequest{
		Items: []protocol.VerifyCNAMEDelegationItemInput{
			{Domain: "mismatch.org", DelegationTargetFQDN: "_acme-challenge.verify.delegate.cn"},
			{Domain: "missing.org", DelegationTargetFQDN: "_acme-challenge.verify.delegate.cn"},
		},
	}, headers)
	if mixedRec.Code != http.StatusOK {
		t.Fatalf("verify-cname mixed request failed: %d %s", mixedRec.Code, mixedRec.Body.String())
	}
	var mixedResp protocol.VerifyCNAMEDelegationResponse
	_ = json.Unmarshal(mixedRec.Body.Bytes(), &mixedResp)
	if mixedResp.OK || len(mixedResp.Results) != 2 {
		t.Fatalf("expected ok=false with 2 results, got %+v", mixedResp)
	}
	if mixedResp.Results[0].Matched || mixedResp.Results[0].ObservedCNAME != "wrong.other.net" {
		t.Fatalf("expected mismatch observedCname='wrong.other.net', got %+v", mixedResp.Results[0])
	}
	if mixedResp.Results[1].Matched || !strings.Contains(mixedResp.Results[1].Guidance, "_acme-challenge.missing.org CNAME _acme-challenge.verify.delegate.cn") {
		t.Fatalf("expected missing guidance, got %+v", mixedResp.Results[1])
	}
}

func TestManagedCertificates_ConcurrencyMutexAndConfirmedForceReissue(t *testing.T) {
	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"mutex.test": "cf-zone-mu"})

	srv, store, headers := newCertificatesTestServer(t)
	srv.SetACMEHTTPClient(ca.httpClient())
	srv.SetDNSProviderFactory(dnsSrv.providerFactory())

	startedCh := make(chan struct{})
	releaseCh := make(chan struct{})
	blockOnce := true
	srv.SetTXTLookup(func(_ context.Context, host string) ([]string, error) {
		if blockOnce {
			blockOnce = false
			close(startedCh)
			<-releaseCh
		}
		return dnsSrv.txtValues(host), nil
	})

	acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		CAProvider:   protocol.ACMECAProviderCustom,
		DirectoryURL: ca.directoryURL(),
		Email:        "mu@mutex.test",
	}, headers)
	var acmeResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)

	dnsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "Mutex CF",
		CloudflareAPIToken: "cf-mutex-token",
	}, headers)
	var dnsResp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)

	certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
		Name:                "Mutex Cert",
		ACMEAccountID:       acmeResp.Account.ID,
		Domains:             []string{"app.mutex.test"},
		DefaultDNSAccountID: dnsResp.Account.ID,
	}, headers)
	var certResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)
	certID := certResp.Certificate.ID

	// Start first issuance in background goroutine and wait deterministically on channel.
	firstDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		firstDone <- doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/issue", protocol.IssueManagedCertificateRequest{
			Actor: "worker-1",
		}, headers)
	}()
	<-startedCh

	// Concurrent issue MUST immediately fail with 409 Conflict!
	conflictIssue := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/issue", protocol.IssueManagedCertificateRequest{
		Actor: "worker-2",
	}, headers)
	if conflictIssue.Code != http.StatusConflict {
		t.Fatalf("expected 409 on concurrent issuance, got %d: %s", conflictIssue.Code, conflictIssue.Body.String())
	}

	// Concurrent update while issuing MUST also fail with 409 Conflict to prevent lost-update races!
	conflictPut := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/"+certID, protocol.UpsertManagedCertificateRequest{
		Name:                "Clobber Attempt",
		ACMEAccountID:       acmeResp.Account.ID,
		Domains:             []string{"app.mutex.test"},
		DefaultDNSAccountID: dnsResp.Account.ID,
	}, headers)
	if conflictPut.Code != http.StatusConflict {
		t.Fatalf("expected 409 updating cert while issuing, got %d: %s", conflictPut.Code, conflictPut.Body.String())
	}

	// Concurrent delete while issuing MUST also fail with 409 Conflict!
	conflictDel := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/"+certID, protocol.DeleteManagedCertificateRequest{
		ViaConfirmation: true,
	}, headers)
	if conflictDel.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting cert while issuing, got %d: %s", conflictDel.Code, conflictDel.Body.String())
	}

	// Release first issuance -> succeeds.
	close(releaseCh)
	firstRec := <-firstDone
	if firstRec.Code != http.StatusOK {
		t.Fatalf("first issuance failed: %d %s", firstRec.Code, firstRec.Body.String())
	}
	var firstResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(firstRec.Body.Bytes(), &firstResp)
	firstFP := firstResp.Certificate.CertFingerprint

	// UpsertManagedCertificate on an existing issued cert must NEVER overwrite issuance-owned columns
	// even if caller passes empty PEMs / pending status.
	storedBeforeUpsert, err := store.GetManagedCertificate(context.Background(), certID)
	if err != nil {
		t.Fatalf("load issued cert before upsert: %v", err)
	}
	staleConfigOnly := *storedBeforeUpsert
	staleConfigOnly.Name = "Renamed Safely"
	staleConfigOnly.Status = protocol.ManagedCertStatusPending
	staleConfigOnly.FullchainPEMEnc = ""
	staleConfigOnly.PrivkeyPEMEnc = ""
	staleConfigOnly.CertFingerprint = ""
	staleConfigOnly.CertNotAfter = nil
	afterUpsert, err := store.UpsertManagedCertificate(context.Background(), staleConfigOnly, []DNSAccountRefBinding{
		{AccountID: dnsResp.Account.ID, Usage: "default"},
	}, storedBeforeUpsert.UpdatedAt.Add(time.Second))
	if err != nil {
		t.Fatalf("store.UpsertManagedCertificate: %v", err)
	}
	if afterUpsert.Name != "Renamed Safely" || afterUpsert.Status != protocol.ManagedCertStatusIssued || afterUpsert.CertFingerprint != firstFP || afterUpsert.FullchainPEMEnc != storedBeforeUpsert.FullchainPEMEnc || afterUpsert.PrivkeyPEMEnc != storedBeforeUpsert.PrivkeyPEMEnc {
		t.Fatalf("UpsertManagedCertificate overwrote issuance-owned columns! got %+v", afterUpsert)
	}

	// Non-forced reissue while cert still has ~90 days left -> 409 Conflict.
	nonForced := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/issue", protocol.IssueManagedCertificateRequest{}, headers)
	if nonForced.Code != http.StatusConflict {
		t.Fatalf("expected 409 for non-forced reissue on valid cert, got %d: %s", nonForced.Code, nonForced.Body.String())
	}

	// Force reissue WITHOUT confirmation -> 400 + blocked audit!
	unconfirmedForce := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/issue", protocol.IssueManagedCertificateRequest{
		ForceReissue:    true,
		ViaConfirmation: false,
		Actor:           "reissue-admin",
	}, headers)
	if unconfirmedForce.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unconfirmed force reissue, got %d: %s", unconfirmedForce.Code, unconfirmedForce.Body.String())
	}

	// Force reissue WITH confirmation -> 200 OK, new fingerprint, 2 runs in history, audited!
	confirmedForce := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/issue", protocol.IssueManagedCertificateRequest{
		ForceReissue:    true,
		ViaConfirmation: true,
		Actor:           "reissue-admin",
	}, headers)
	if confirmedForce.Code != http.StatusOK {
		t.Fatalf("expected 200 for confirmed force reissue, got %d: %s", confirmedForce.Code, confirmedForce.Body.String())
	}
	var secondResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(confirmedForce.Body.Bytes(), &secondResp)
	if secondResp.Certificate.CertFingerprint == "" || secondResp.Certificate.CertFingerprint == firstFP {
		t.Fatalf("expected brand-new cert fingerprint on force reissue, old=%q new=%q", firstFP, secondResp.Certificate.CertFingerprint)
	}

	runsRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/certificates/"+certID+"/runs", nil, headers)
	if runsRec.Code != http.StatusOK {
		t.Fatalf("GET runs failed: %d %s", runsRec.Code, runsRec.Body.String())
	}
	var runsPayload protocol.CertificateRunsPayload
	_ = json.Unmarshal(runsRec.Body.Bytes(), &runsPayload)
	if len(runsPayload.Runs) != 2 {
		t.Fatalf("expected 2 runs in history, got %d", len(runsPayload.Runs))
	}

	logs, _ := store.ListAuditLogs(context.Background(), "", 50)
	var sawBlockedForce, sawSuccessForce bool
	for _, l := range logs {
		if l.Action == "certificate_force_reissue" && l.Result == protocol.AuditResultBlocked {
			sawBlockedForce = true
		}
		if l.Action == "certificate_force_reissue" && l.Result == protocol.AuditResultSuccess && l.ViaConfirmation {
			sawSuccessForce = true
		}
	}
	if !sawBlockedForce || !sawSuccessForce {
		t.Fatalf("expected blocked and confirmed certificate_force_reissue audit logs, got blocked=%v success=%v", sawBlockedForce, sawSuccessForce)
	}
}

func TestManagedCertificates_AuditedPEMExportAndNoPlaintextLeak(t *testing.T) {
	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"export.test": "cf-zone-exp"})

	srv, store, headers := newCertificatesTestServer(t)
	srv.SetACMEHTTPClient(ca.httpClient())
	srv.SetDNSProviderFactory(dnsSrv.providerFactory())
	srv.SetTXTLookup(func(_ context.Context, host string) ([]string, error) {
		return dnsSrv.txtValues(host), nil
	})

	acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		CAProvider:   protocol.ACMECAProviderCustom,
		DirectoryURL: ca.directoryURL(),
		Email:        "exp@export.test",
	}, headers)
	var acmeResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)

	dnsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "Export CF",
		CloudflareAPIToken: "cf-export-token",
	}, headers)
	var dnsResp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)

	certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
		Name:                "Export Cert",
		ACMEAccountID:       acmeResp.Account.ID,
		Domains:             []string{"web.export.test"},
		DefaultDNSAccountID: dnsResp.Account.ID,
	}, headers)
	var certResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)
	certID := certResp.Certificate.ID

	// Before issuance: GET privkey is 405, POST fullchain/privkey returns 409 Conflict.
	preGetPriv := doJSONReq(t, srv, http.MethodGet, "/api/v1/certificates/"+certID+"/download?part=privkey", nil, headers)
	if preGetPriv.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET privkey export, got %d: %s", preGetPriv.Code, preGetPriv.Body.String())
	}
	preExp := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/download", protocol.DownloadCertificateRequest{
		Part:            "privkey",
		ViaConfirmation: true,
	}, headers)
	if preExp.Code != http.StatusConflict {
		t.Fatalf("expected 409 exporting unissued certificate, got %d: %s", preExp.Code, preExp.Body.String())
	}

	// Issue certificate.
	issueRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/issue", protocol.IssueManagedCertificateRequest{}, headers)
	if issueRec.Code != http.StatusOK {
		t.Fatalf("issue failed: %d %s", issueRec.Code, issueRec.Body.String())
	}

	// Regular list, detail, and runs responses MUST NEVER expose PEM or PRIVATE KEY plaintext!
	for _, path := range []string{
		"/api/v1/certificates",
		"/api/v1/certificates/" + certID,
		"/api/v1/certificates/" + certID + "/runs",
	} {
		rec := doJSONReq(t, srv, http.MethodGet, path, nil, headers)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s failed: %d", path, rec.Code)
		}
		body := rec.Body.String()
		if strings.Contains(body, "PRIVATE KEY") || strings.Contains(body, "BEGIN CERTIFICATE") {
			t.Fatalf("GET %s leaked PEM material!", path)
		}
	}

	// 1. Download fullchain.pem
	fcRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/certificates/"+certID+"/download?part=fullchain", nil, headers)
	if fcRec.Code != http.StatusOK {
		t.Fatalf("download fullchain failed: %d %s", fcRec.Code, fcRec.Body.String())
	}
	if !strings.Contains(fcRec.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("expected Cache-Control: no-store on fullchain export, got %q", fcRec.Header().Get("Cache-Control"))
	}
	fcPEM := fcRec.Body.String()
	if !strings.Contains(fcPEM, "BEGIN CERTIFICATE") || strings.Contains(fcPEM, "PRIVATE KEY") {
		t.Fatalf("unexpected fullchain export content")
	}

	// 2. Download privkey.pem: GET rejected (405), unconfirmed POST rejected (400 + blocked audit), confirmed POST succeeds!
	getPrivBlocked := doJSONReq(t, srv, http.MethodGet, "/api/v1/certificates/"+certID+"/download?part=privkey&actor=sec-auditor", nil, headers)
	if getPrivBlocked.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on GET privkey export, got %d: %s", getPrivBlocked.Code, getPrivBlocked.Body.String())
	}
	unconfPriv := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/download", protocol.DownloadCertificateRequest{
		Part:            "privkey",
		Actor:           "sec-auditor",
		ViaConfirmation: false,
	}, headers)
	if unconfPriv.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed privkey export, got %d: %s", unconfPriv.Code, unconfPriv.Body.String())
	}
	pkRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/download", protocol.DownloadCertificateRequest{
		Part:            "privkey",
		Actor:           "sec-auditor",
		ViaConfirmation: true,
	}, headers)
	if pkRec.Code != http.StatusOK {
		t.Fatalf("download privkey failed: %d %s", pkRec.Code, pkRec.Body.String())
	}
	if !strings.Contains(pkRec.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("expected Cache-Control: no-store on privkey export, got %q", pkRec.Header().Get("Cache-Control"))
	}
	pkPEM := pkRec.Body.String()
	blk, _ := pem.Decode([]byte(pkPEM))
	if blk == nil || !strings.Contains(blk.Type, "PRIVATE KEY") {
		t.Fatalf("exported privkey is not valid PRIVATE KEY PEM")
	}
	if _, err := x509.ParsePKCS8PrivateKey(blk.Bytes); err != nil {
		t.Fatalf("exported privkey failed PKCS8 parse: %v", err)
	}

	// 3. POST download bundle.zip (requires confirmation & audited!)
	unconfZip := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/download", protocol.DownloadCertificateRequest{
		Part:            "bundle",
		Actor:           "bundle-auditor",
		ViaConfirmation: false,
	}, headers)
	if unconfZip.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed bundle export, got %d: %s", unconfZip.Code, unconfZip.Body.String())
	}
	zipRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certID+"/download", protocol.DownloadCertificateRequest{
		Part:            "bundle",
		Actor:           "bundle-auditor",
		ViaConfirmation: true,
	}, headers)
	if zipRec.Code != http.StatusOK {
		t.Fatalf("download bundle failed: %d %s", zipRec.Code, zipRec.Body.String())
	}
	if !strings.Contains(zipRec.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("expected Cache-Control: no-store on bundle export, got %q", zipRec.Header().Get("Cache-Control"))
	}
	zr, err := zip.NewReader(bytes.NewReader(zipRec.Body.Bytes()), int64(zipRec.Body.Len()))
	if err != nil {
		t.Fatalf("open exported zip bundle: %v", err)
	}
	zipFiles := make(map[string]string)
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open zip entry %s: %v", f.Name, err)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		zipFiles[f.Name] = string(b)
	}
	if zipFiles["fullchain.pem"] != fcPEM || zipFiles["privkey.pem"] != pkPEM {
		t.Fatalf("zip bundle contents mismatch: files=%v", len(zipFiles))
	}

	// 4. Invalid part rejected with 400.
	badPart := doJSONReq(t, srv, http.MethodGet, "/api/v1/certificates/"+certID+"/download?part=bad", nil, headers)
	if badPart.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid export part, got %d", badPart.Code)
	}

	// 5. Verify privkey & bundle exports were audited WITHOUT leaking key material.
	logs, _ := store.ListAuditLogs(context.Background(), "", 50)
	var sawPrivkeyAudit, sawBundleAudit bool
	for _, l := range logs {
		if strings.Contains(l.Detail, "PRIVATE KEY") || strings.Contains(l.Detail, pkPEM[:40]) {
			t.Fatalf("audit log leaked private key material: %+v", l)
		}
		if l.Action == "certificate_export_privkey" && l.Actor == "sec-auditor" && l.Result == protocol.AuditResultSuccess {
			sawPrivkeyAudit = true
		}
		if l.Action == "certificate_export_bundle" && l.Actor == "bundle-auditor" && l.Result == protocol.AuditResultSuccess {
			sawBundleAudit = true
		}
	}
	if !sawPrivkeyAudit || !sawBundleAudit {
		t.Fatalf("expected privkey & bundle export audit entries, got privkey=%v bundle=%v", sawPrivkeyAudit, sawBundleAudit)
	}
}

func TestManagedCertificates_NeverOverwritesReadOnlyTLSObservations(t *testing.T) {
	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"obs.test": "cf-zone-obs"})

	srv, store, headers := newCertificatesTestServer(t)
	srv.SetACMEHTTPClient(ca.httpClient())
	srv.SetDNSProviderFactory(dnsSrv.providerFactory())
	srv.SetTXTLookup(func(_ context.Context, host string) ([]string, error) {
		return dnsSrv.txtValues(host), nil
	})

	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

	// 1. Register a managed host & ingest a probe Nginx site with a 7-day expiring local cert observation.
	regRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID:       "host-obs-1",
		Name:     "obs-node-1",
		Hostname: "obs-node-1.local",
		IP:       "198.51.100.10",
	}, headers)
	if regRec.Code != http.StatusCreated {
		t.Fatalf("register host failed: %d %s", regRec.Code, regRec.Body.String())
	}
	var regResp protocol.RegisterHostResponse
	_ = json.Unmarshal(regRec.Body.Bytes(), &regResp)

	probeDaysLeft := 7
	probeReport := protocol.ProbeReport{
		HostID:        "host-obs-1",
		CredentialID:  regResp.CredentialID,
		ProbeVersion:  "ohp-probe 0.4.0",
		BootID:        "boot-obs-1",
		Seq:           1,
		CollectedAt:   now,
		PayloadDigest: "digest-obs-1",
		Metrics:       protocol.ProbeMetrics{},
		Inventory: &protocol.ProbeInventory{
			NginxSites: []protocol.ProbeNginxSite{
				{
					Name:                  "app.obs.test",
					ServerNames:           []string{"app.obs.test"},
					ListenPorts:           []int{443},
					ConfigPath:            "/etc/nginx/conf.d/app.conf",
					TLSCertDomain:         "old.obs.test",
					TLSDaysLeft:           &probeDaysLeft,
					SSLCertificatePath:    "/etc/nginx/ssl/old-fullchain.pem",
					SSLCertificateKeyPath: "/etc/nginx/ssl/old-privkey.pem",
					Status:                "active",
				},
			},
		},
	}
	repRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", probeReport, probeHeaders(regResp))
	if repRec.Code != http.StatusOK {
		t.Fatalf("probe report failed: %d %s", repRec.Code, repRec.Body.String())
	}

	// 2. Seed a RegisteredDomain + HostnameEndpoint with an independent 5-day read-only HTTPS TLS observation.
	dom, err := store.UpsertSyncedDomain(context.Background(), SyncedDomainUpsert{
		Domain:   "obs.test",
		Provider: "cloudflare",
		Status:   "active",
	}, now)
	if err != nil {
		t.Fatalf("seed registered domain: %v", err)
	}
	_, err = store.ApplyDiscoveryPlan(context.Background(), "host-obs-1", DiscoveryPlan{
		Endpoints: []protocol.HostnameEndpoint{
			{
				ID:                 "ep-app-obs",
				FQDN:               "app.obs.test",
				RegisteredDomainID: dom.ID,
				RecordType:         "A",
				ExpectedValue:      "198.51.100.10",
				LinkedHostID:       "host-obs-1",
			},
		},
	}, now)
	if err != nil {
		t.Fatalf("seed hostname endpoint: %v", err)
	}
	epDaysLeft := 5
	epExpAt := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	obsIP := "198.51.100.10"
	if _, err := store.RecordEndpointObservation(context.Background(), EndpointProbeObservation{
		EndpointID:     "ep-app-obs",
		ObservedValue:  &obsIP,
		DNSMatch:       true,
		DNSStatus:      "matched",
		ObservedFrom:   "control-plane",
		ObservedAt:     now,
		TLSStatus:      "expiring_soon",
		TLSIssuer:      "Legacy External CA",
		TLSExpiresAt:   &epExpAt,
		TLSDaysLeft:    &epDaysLeft,
		EndpointHealth: "degraded",
	}, now); err != nil {
		t.Fatalf("record endpoint observation: %v", err)
	}

	// 3. Create & issue a brand-new 90-day ManagedCertificate linked to dom.ID & ep-app-obs.
	acmeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/acme-accounts", protocol.UpsertACMEAccountRequest{
		CAProvider:   protocol.ACMECAProviderCustom,
		DirectoryURL: ca.directoryURL(),
		Email:        "obs@obs.test",
	}, headers)
	var acmeResp protocol.ACMEAccountMutationResponse
	_ = json.Unmarshal(acmeRec.Body.Bytes(), &acmeResp)

	dnsRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/dns/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "Obs CF",
		CloudflareAPIToken: "cf-obs-token",
	}, headers)
	var dnsResp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(dnsRec.Body.Bytes(), &dnsResp)

	certRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates", protocol.UpsertManagedCertificateRequest{
		Name:                "Obs Managed Cert",
		ACMEAccountID:       acmeResp.Account.ID,
		Domains:             []string{"app.obs.test"},
		RegisteredDomainID:  dom.ID,
		HostnameEndpointID:  "ep-app-obs",
		DefaultDNSAccountID: dnsResp.Account.ID,
	}, headers)
	var certResp protocol.ManagedCertificateMutationResponse
	_ = json.Unmarshal(certRec.Body.Bytes(), &certResp)

	issueRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+certResp.Certificate.ID+"/issue", protocol.IssueManagedCertificateRequest{}, headers)
	if issueRec.Code != http.StatusOK {
		t.Fatalf("issue managed cert failed: %d %s", issueRec.Code, issueRec.Body.String())
	}

	// 4. Explicitly assert BOTH HostnameEndpoint TLS observation AND probe Nginx TLS observation are UNCHANGED!
	domainsRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/domains", nil, headers)
	if domainsRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/domains failed: %d", domainsRec.Code)
	}
	var domPayload protocol.DomainsPayload
	_ = json.Unmarshal(domainsRec.Body.Bytes(), &domPayload)
	var foundEP *protocol.HostnameEndpoint
	for i := range domPayload.Endpoints {
		if domPayload.Endpoints[i].ID == "ep-app-obs" {
			foundEP = &domPayload.Endpoints[i]
			break
		}
	}
	if foundEP == nil {
		t.Fatalf("expected endpoint ep-app-obs in /api/v1/domains")
	}
	if foundEP.TLSStatus != "expiring_soon" || foundEP.TLSIssuer != "Legacy External CA" || foundEP.TLSDaysLeft == nil || *foundEP.TLSDaysLeft != 5 || foundEP.TLSExpiresAt == nil || *foundEP.TLSExpiresAt != "2026-12-12T10:00:00Z" {
		t.Fatalf("HostnameEndpoint read-only TLS observation was mutated! got %+v", foundEP)
	}

	hostDetailRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-obs-1/detail", nil, headers)
	if hostDetailRec.Code != http.StatusOK {
		t.Fatalf("GET host detail failed: %d", hostDetailRec.Code)
	}
	var detail protocol.HostDetailBundle
	_ = json.Unmarshal(hostDetailRec.Body.Bytes(), &detail)
	if len(detail.NginxSites) != 1 {
		t.Fatalf("expected 1 probe nginx site, got %d", len(detail.NginxSites))
	}
	site := detail.NginxSites[0]
	if site.TLSDaysLeft == nil || *site.TLSDaysLeft != 7 || site.TLSCertDomain != "old.obs.test" || site.SSLCertificatePath != "/etc/nginx/ssl/old-fullchain.pem" || site.SSLCertificateKeyPath != "/etc/nginx/ssl/old-privkey.pem" {
		t.Fatalf("Probe Nginx read-only TLS observation was mutated! got %+v", site)
	}
}
