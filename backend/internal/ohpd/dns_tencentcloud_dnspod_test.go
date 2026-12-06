package ohpd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"one-host-pilot/backend/internal/dnsprovider"
	"one-host-pilot/backend/internal/protocol"
)

func TestDNSHandlers_TencentCloudAndDNSPod_AccountsSyncCRUDConfirmMaskAndPluginGate(t *testing.T) {
	const (
		tcSecretID  = "AKIDTencentProd001"
		tcSecretKey = "TC_SUPER_SECRET_KEY_ABCDEF123456"
		dpTokenID   = "345678"
		dpToken     = "DP_SUPER_SECRET_TOKEN_XYZ987654"
	)

	var (
		tcCreatedRecord  bool
		tcUpdatedRecord  bool
		tcDeletedRecord  bool
		dpCreatedRecord  bool
		dpUpdatedRecord  bool
		dpDeletedRecord  bool
		tcLastCreateType string
		dpLastCreateType string
	)

	tcTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		action := r.Header.Get("X-TC-Action")
		auth := r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")

		if !strings.Contains(auth, "Credential="+tcSecretID+"/") {
			_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"AuthFailure.SecretIdNotFound","Message":"bad id WRONG_ID and key ` + tcSecretKey + `"},"RequestId":"tc-auth-err"}}`))
			return
		}

		var req map[string]any
		_ = json.Unmarshal(body, &req)

		switch action {
		case "DescribeDomainList":
			_, _ = w.Write([]byte(`{"Response":{"DomainCountInfo":{"DomainTotal":3,"AllTotal":3},"DomainList":[
				{"DomainId":5001,"Name":"tc-app.cn","Status":"ENABLE","EffectiveDNS":["f1g1ns1.dnspod.net","f1g1ns2.dnspod.net"]},
				{"DomainId":5002,"Name":"dp-legacy.cn","Status":"ENABLE","EffectiveDNS":["f1g1ns1.dnspod.net","f1g1ns2.dnspod.net"]},
				{"DomainId":5003,"Name":"tc-paused.cn","Status":"PAUSE","EffectiveDNS":["f1g1ns1.dnspod.net","f1g1ns2.dnspod.net"]}
			],"RequestId":"tc-dl"}}`))

		case "DescribeRecordList":
			if req["Domain"] == "tc-paused.cn" {
				_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"ResourceNotFound.NoDataOfRecord","Message":"empty"},"RequestId":"tc-rl-empty"}}`))
				return
			}
			if req["Domain"] != "tc-app.cn" {
				t.Errorf("TencentCloud account must NOT fetch records for non-authoritative domain %v", req["Domain"])
			}
			_, _ = w.Write([]byte(`{"Response":{"RecordCountInfo":{"TotalCount":1,"ListCount":1},"RecordList":[
				{"RecordId":6001,"Name":"www","Type":"A","Value":"203.0.113.50","TTL":600,"MX":0,"Line":"默认","Status":"ENABLE","Remark":"tc-web"}
			],"RequestId":"tc-rl"}}`))

		case "CreateRecord":
			tcCreatedRecord = true
			tcLastCreateType, _ = req["RecordType"].(string)
			_, _ = w.Write([]byte(`{"Response":{"RecordId":6002,"RequestId":"tc-cr"}}`))

		case "ModifyRecord":
			tcUpdatedRecord = true
			_, _ = w.Write([]byte(`{"Response":{"RecordId":6002,"RequestId":"tc-mod"}}`))

		case "DeleteRecord":
			tcDeletedRecord = true
			_, _ = w.Write([]byte(`{"Response":{"RequestId":"tc-del"}}`))

		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer tcTS.Close()

	dpTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		if r.PostForm.Get("login_token") != dpTokenID+","+dpToken {
			_, _ = w.Write([]byte(`{"status":{"code":"-1","message":"bad token ` + dpToken + `"}}`))
			return
		}

		switch r.URL.Path {
		case "/Domain.List":
			_, _ = w.Write([]byte(`{"status":{"code":"1","message":"ok"},"info":{"domain_total":2},"domains":[
				{"id":"7001","name":"dp-legacy.cn","status":"enable","dnspod_ns":["ns3.dnsv3.com","ns4.dnsv3.com"]},
				{"id":"7002","name":"tc-app.cn","status":"enable","dnspod_ns":["ns3.dnsv3.com","ns4.dnsv3.com"]}
			]}`))

		case "/Record.List":
			if r.PostForm.Get("domain_id") != "7001" {
				t.Errorf("DNSPod account must NOT fetch records for non-authoritative domain_id %q", r.PostForm.Get("domain_id"))
			}
			_, _ = w.Write([]byte(`{"status":{"code":"1","message":"ok"},"info":{"record_total":"1"},"records":[
				{"id":"8001","name":"api","type":"A","value":"198.51.100.70","ttl":"600","mx":"0","line":"默认","enabled":"1","remark":"dp-api"}
			]}`))

		case "/Record.Create":
			dpCreatedRecord = true
			dpLastCreateType = r.PostForm.Get("record_type")
			_, _ = w.Write([]byte(`{"status":{"code":"1","message":"ok"},"record":{"id":"8002","name":"_acme-challenge","status":"enable"}}`))

		case "/Record.Modify":
			dpUpdatedRecord = true
			_, _ = w.Write([]byte(`{"status":{"code":"1","message":"ok"},"record":{"id":"8002","name":"_acme-challenge","value":"dp-txt-v2","status":"enable"}}`))

		case "/Record.Remark":
			_, _ = w.Write([]byte(`{"status":{"code":"1","message":"ok"}}`))

		case "/Record.Remove":
			dpDeletedRecord = true
			_, _ = w.Write([]byte(`{"status":{"code":"1","message":"ok"}}`))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer dpTS.Close()

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	srv := NewServer(cfg, store)
	now := time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })
	srv.SetNSLookup(func(_ context.Context, domain string) ([]string, error) {
		switch strings.ToLower(domain) {
		case "tc-app.cn", "tc-paused.cn":
			return []string{"f1g1ns1.dnspod.net", "f1g1ns2.dnspod.net"}, nil
		case "dp-legacy.cn":
			return []string{"ns3.dnsv3.com", "ns4.dnsv3.com"}, nil
		default:
			return nil, nil
		}
	})
	srv.SetDNSProviderFactory(func(kind dnsprovider.ProviderKind, creds dnsProviderCreds) (dnsprovider.Provider, error) {
		switch kind {
		case dnsprovider.ProviderTencentCloud:
			c, err := dnsprovider.NewTencentCloudClient(creds.TencentCloudSecretID, creds.TencentCloudSecretKey)
			if err != nil {
				return nil, err
			}
			c.BaseURL = tcTS.URL
			return c, nil
		case dnsprovider.ProviderDNSPod:
			c, err := dnsprovider.NewDNSPodClient(creds.DNSPodTokenID, creds.DNSPodToken)
			if err != nil {
				return nil, err
			}
			c.BaseURL = dpTS.URL
			return c, nil
		default:
			return defaultDNSProviderFactory(kind, creds)
		}
	})

	// 0. NS suffix fallback check when zoneNS is empty
	if !isProviderAuthoritativeForNS("tencentcloud", []string{"f1g1ns1.dnspod.net"}, nil, "active") {
		t.Fatal("expected tencentcloud suffix fallback to accept dnspod.net")
	}
	if !isProviderAuthoritativeForNS("dnspod", []string{"ns3.dnsv5.com"}, nil, "active") {
		t.Fatal("expected dnspod suffix fallback to accept dnsv5.com")
	}
	if isProviderAuthoritativeForNS("tencentcloud", []string{"carol.ns.cloudflare.com"}, nil, "active") {
		t.Fatal("expected tencentcloud suffix fallback to reject cloudflare NS")
	}

	// 1. Pre-save inline draft connectivity test for both TencentCloud & DNSPod (including bad creds zero-leak)
	draftTC := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/providers/test", protocol.TestDNSProvidersRequest{
		Provider:              "tencentcloud",
		TencentCloudSecretID:  tcSecretID,
		TencentCloudSecretKey: tcSecretKey,
	}, nil)
	if draftTC.Code != http.StatusOK || !strings.Contains(draftTC.Body.String(), `"ok":true`) {
		t.Fatalf("draft test tencentcloud failed: %d %s", draftTC.Code, draftTC.Body.String())
	}
	if strings.Contains(draftTC.Body.String(), tcSecretKey) {
		t.Fatal("SECURITY VIOLATION: tencentcloud secret leaked in draft test response")
	}

	draftDP := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/providers/test", protocol.TestDNSProvidersRequest{
		Provider:      "dnspod",
		DNSPodTokenID: dpTokenID,
		DNSPodToken:   dpToken,
	}, nil)
	if draftDP.Code != http.StatusOK || !strings.Contains(draftDP.Body.String(), `"ok":true`) {
		t.Fatalf("draft test dnspod failed: %d %s", draftDP.Code, draftDP.Body.String())
	}
	if strings.Contains(draftDP.Body.String(), dpToken) {
		t.Fatal("SECURITY VIOLATION: dnspod token leaked in draft test response")
	}

	// Bad credentials test must redact BOTH SecretId and SecretKey
	draftTCBad := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/providers/test", protocol.TestDNSProvidersRequest{
		Provider:              "tencentcloud",
		TencentCloudSecretID:  "WRONG_ID",
		TencentCloudSecretKey: tcSecretKey,
	}, nil)
	if strings.Contains(draftTCBad.Body.String(), tcSecretKey) || strings.Contains(draftTCBad.Body.String(), "WRONG_ID") {
		t.Fatalf("SECURITY VIOLATION: tencentcloud secret/id leaked in failed draft test: %s", draftTCBad.Body.String())
	}

	// 2. Create accounts (reject missing creds, accept valid creds with encrypted storage + masked DTO)
	badCreateTC := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:             "tencentcloud",
		Name:                 "缺 Key",
		TencentCloudSecretID: tcSecretID,
	}, nil)
	if badCreateTC.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for incomplete tencentcloud creds, got %d", badCreateTC.Code)
	}
	badCreateDP := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:      "dnspod",
		Name:          "缺 Token",
		DNSPodTokenID: dpTokenID,
	}, nil)
	if badCreateDP.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for incomplete dnspod creds, got %d", badCreateDP.Code)
	}

	createAccount := func(req protocol.UpsertDNSProviderAccountRequest) protocol.DNSProviderAccountDTO {
		t.Helper()
		rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/accounts", req, nil)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST /domains/accounts (%s) failed: %d %s", req.Name, rec.Code, rec.Body.String())
		}
		for _, secret := range []string{tcSecretID, tcSecretKey, dpTokenID, dpToken} {
			if strings.Contains(rec.Body.String(), secret) {
				t.Fatalf("SECURITY VIOLATION: raw credential %q leaked in create response: %s", secret, rec.Body.String())
			}
		}
		var resp protocol.DNSProviderAccountMutationResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		if !resp.OK || resp.Account == nil {
			t.Fatalf("unexpected create resp: %+v", resp)
		}
		return *resp.Account
	}

	tcAcc := createAccount(protocol.UpsertDNSProviderAccountRequest{
		Provider:              "tencentcloud",
		Name:                  "腾讯云主号",
		Note:                  "CAM DNS 子账号",
		TencentCloudSecretID:  tcSecretID,
		TencentCloudSecretKey: tcSecretKey,
	})
	dpAcc := createAccount(protocol.UpsertDNSProviderAccountRequest{
		Provider:      "dnspod",
		Name:          "DNSPod 老账号",
		Note:          "存量 Token",
		DNSPodTokenID: dpTokenID,
		DNSPodToken:   dpToken,
	})
	if tcAcc.SecretsMasked["tencentCloudSecretId"] == "" || tcAcc.SecretsMasked["tencentCloudSecretKey"] == "" {
		t.Fatalf("expected masked tencentcloud secrets, got %+v", tcAcc.SecretsMasked)
	}
	if dpAcc.SecretsMasked["dnspodTokenId"] == "" || dpAcc.SecretsMasked["dnspodToken"] == "" {
		t.Fatalf("expected masked dnspod secrets, got %+v", dpAcc.SecretsMasked)
	}

	// Verify saved account connectivity via /accounts/{id}/test
	for _, id := range []string{tcAcc.ID, dpAcc.ID} {
		rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/accounts/"+id+"/test", map[string]any{}, nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
			t.Fatalf("test account %s failed: %d %s", id, rec.Code, rec.Body.String())
		}
		for _, secret := range []string{tcSecretKey, dpToken} {
			if strings.Contains(rec.Body.String(), secret) {
				t.Fatalf("SECURITY VIOLATION: raw secret leaked in /accounts/%s/test", id)
			}
		}
	}

	// Seed an existing real registrar on tc-app.cn to ensure DNS-only "腾讯云 DNS" never clobbers it.
	store.mu.Lock()
	store.domains["dom-tc-app-cn"] = protocol.RegisteredDomain{
		ID:        "dom-tc-app-cn",
		Domain:    "tc-app.cn",
		Registrar: "阿里云（万网）",
	}
	store.mu.Unlock()

	// 3. Sync both accounts -> authoritative NS intersection prevents cross-account hijacking!
	syncRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/sync", protocol.SyncDomainsRequest{Actor: "ops-admin"}, nil)
	if syncRec.Code != http.StatusOK {
		t.Fatalf("POST /domains/sync failed: %d %s", syncRec.Code, syncRec.Body.String())
	}
	var syncResp protocol.SyncDomainsResponse
	_ = json.Unmarshal(syncRec.Body.Bytes(), &syncResp)
	if !syncResp.OK || syncResp.AccountsSynced != 2 || syncResp.RecordsSynced != 2 {
		t.Fatalf("unexpected sync response: %+v", syncResp)
	}

	domTC, err := store.GetRegisteredDomain(context.Background(), "dom-tc-app-cn", now)
	if err != nil || domTC.Provider != "tencentcloud" || domTC.ProviderAccountID != tcAcc.ID || domTC.RecordCount != 1 {
		t.Fatalf("unexpected tc-app.cn ownership: %+v err=%v", domTC, err)
	}
	if domTC.Registrar != "阿里云（万网）" {
		t.Fatalf("real registrar must NOT be overwritten by generic '腾讯云 DNS', got %q", domTC.Registrar)
	}
	// Honest missing data: DNSPod/TencentCloud DNS API does not provide expiry -> ExpiresAt MUST stay empty!
	if domTC.ExpiresAt != "" || domTC.RegisteredAt != "" {
		t.Fatalf("expected missing dates to stay empty on tc-app.cn, got registered=%q expires=%q", domTC.RegisteredAt, domTC.ExpiresAt)
	}
	domTCPaused, err := store.GetRegisteredDomain(context.Background(), "dom-tc-paused-cn", now)
	if err != nil || domTCPaused.Status != "active" {
		t.Fatalf("paused zone must normalize to valid registered_domains status 'active', got %+v err=%v", domTCPaused, err)
	}

	domDP, err := store.GetRegisteredDomain(context.Background(), "dom-dp-legacy-cn", now)
	if err != nil || domDP.Provider != "dnspod" || domDP.ProviderAccountID != dpAcc.ID || domDP.RecordCount != 1 {
		t.Fatalf("unexpected dp-legacy.cn ownership: %+v err=%v", domDP, err)
	}

	// 4. Rename account with blank secrets retains encrypted credentials
	updTC := doJSONReq(t, srv, http.MethodPut, "/api/v1/domains/accounts/"+tcAcc.ID, protocol.UpsertDNSProviderAccountRequest{
		Name: "腾讯云主号（已重命名）",
		Note: "已核验",
	}, nil)
	if updTC.Code != http.StatusOK {
		t.Fatalf("PUT /domains/accounts/%s failed: %d %s", tcAcc.ID, updTC.Code, updTC.Body.String())
	}

	// 5. DNS record CRUD (including TXT + confirmation gate) on TencentCloud & DNSPod domains
	unconfirmed := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/"+domTC.ID+"/records", protocol.UpsertDNSRecordRequest{
		RR: "_acme-challenge", Type: "TXT", Content: "tok-1", TTL: 600, ViaConfirmation: false,
	}, nil)
	if unconfirmed.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed record create, got %d", unconfirmed.Code)
	}

	for _, tc := range []struct {
		name  string
		domID string
	}{
		{"tencentcloud", domTC.ID},
		{"dnspod", domDP.ID},
	} {
		cr := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/"+tc.domID+"/records", protocol.UpsertDNSRecordRequest{
			RR:              "_acme-challenge",
			Type:            "TXT",
			Content:         "acme-token-v1",
			TTL:             600,
			Line:            "default",
			Remark:          "acme",
			ViaConfirmation: true,
		}, nil)
		if cr.Code != http.StatusCreated {
			t.Fatalf("%s create TXT record failed: %d %s", tc.name, cr.Code, cr.Body.String())
		}
		var crResp protocol.DNSRecordMutationResponse
		_ = json.Unmarshal(cr.Body.Bytes(), &crResp)
		if !crResp.OK || crResp.Record == nil || crResp.Record.Type != "TXT" {
			t.Fatalf("%s unexpected create record resp: %+v", tc.name, crResp)
		}

		up := doJSONReq(t, srv, http.MethodPut, "/api/v1/domains/"+tc.domID+"/records/"+crResp.Record.ID, protocol.UpsertDNSRecordRequest{
			RR:              "_acme-challenge",
			Type:            "TXT",
			Content:         "acme-token-v2",
			TTL:             600,
			Line:            "默认",
			ViaConfirmation: true,
		}, nil)
		if up.Code != http.StatusOK {
			t.Fatalf("%s update TXT record failed: %d %s", tc.name, up.Code, up.Body.String())
		}

		del := doJSONReq(t, srv, http.MethodDelete, "/api/v1/domains/"+tc.domID+"/records/"+crResp.Record.ID, protocol.DeleteDNSRecordRequest{
			ViaConfirmation: true,
		}, nil)
		if del.Code != http.StatusOK {
			t.Fatalf("%s delete TXT record failed: %d %s", tc.name, del.Code, del.Body.String())
		}
	}
	if !tcCreatedRecord || !tcUpdatedRecord || !tcDeletedRecord || tcLastCreateType != "TXT" {
		t.Fatalf("tencentcloud CRUD flags mismatch: cr=%v up=%v del=%v type=%q", tcCreatedRecord, tcUpdatedRecord, tcDeletedRecord, tcLastCreateType)
	}
	if !dpCreatedRecord || !dpUpdatedRecord || !dpDeletedRecord || dpLastCreateType != "TXT" {
		t.Fatalf("dnspod CRUD flags mismatch: cr=%v up=%v del=%v type=%q", dpCreatedRecord, dpUpdatedRecord, dpDeletedRecord, dpLastCreateType)
	}

	// 6. Delete account requires secondary confirmation and detaches domains without deleting registered_domains
	unconfDel := doJSONReq(t, srv, http.MethodDelete, "/api/v1/domains/accounts/"+dpAcc.ID, protocol.DeleteDNSProviderAccountRequest{
		ViaConfirmation: false,
	}, nil)
	if unconfDel.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed dnspod account delete, got %d", unconfDel.Code)
	}
	confDel := doJSONReq(t, srv, http.MethodDelete, "/api/v1/domains/accounts/"+dpAcc.ID, protocol.DeleteDNSProviderAccountRequest{
		ViaConfirmation: true,
		Actor:           "ops-admin",
	}, nil)
	if confDel.Code != http.StatusOK {
		t.Fatalf("confirmed dnspod account delete failed: %d %s", confDel.Code, confDel.Body.String())
	}
	domDPAfterDel, err := store.GetRegisteredDomain(context.Background(), domDP.ID, now)
	if err != nil || domDPAfterDel.Provider != "" || domDPAfterDel.ProviderAccountID != "" || domDPAfterDel.RecordCount != 0 {
		t.Fatalf("expected dp-legacy.cn detached with 0 records, got %+v err=%v", domDPAfterDel, err)
	}

	// 7. Disabling domains plugin blocks endpoints with 403 plugin_disabled while preserving saved accounts
	dis := false
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/domains", protocol.PatchPluginRequest{Enabled: &dis}, nil)
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/domains/accounts"},
		{http.MethodPost, "/api/v1/domains/accounts"},
		{http.MethodPost, "/api/v1/domains/accounts/" + tcAcc.ID + "/test"},
		{http.MethodPost, "/api/v1/domains/sync"},
		{http.MethodGet, "/api/v1/domains/" + domTC.ID + "/records"},
	} {
		rec := doJSONReq(t, srv, tc.method, tc.path, map[string]any{}, nil)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"plugin_disabled"`) {
			t.Fatalf("expected 403 plugin_disabled for %s %s, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 8. Audit logs must NEVER contain raw secrets
	audits, _ := store.ListAuditLogs(context.Background(), "", 200)
	auditJSON, _ := json.Marshal(audits)
	for _, secret := range []string{tcSecretID, tcSecretKey, dpTokenID, dpToken} {
		if strings.Contains(string(auditJSON), secret) {
			t.Fatalf("SECURITY VIOLATION: raw credential %q leaked in audit_logs", secret)
		}
	}
}
