package ohpd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"one-host-pilot/backend/internal/dnsprovider"
	"one-host-pilot/backend/internal/protocol"
)

func setupMockDNSProviders(t *testing.T, cfToken, aliAK, aliSK string) (*httptest.Server, *httptest.Server, *httptest.Server) {
	t.Helper()

	cfTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+cfToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"bad token"}]}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zones" && r.URL.Query().Get("per_page") == "1":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"cfz1","name":"example.org"}],"result_info":{"page":1,"per_page":1,"count":1,"total_count":1,"total_pages":1}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/zones":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"cfz1","name":"example.org","status":"active","name_servers":["carol.ns.cloudflare.com","jack.ns.cloudflare.com"],"account":{"id":"acc1"}}],"result_info":{"page":1,"per_page":50,"count":1,"total_count":1,"total_pages":1}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/zones/cfz1/dnssec":
			_, _ = w.Write([]byte(`{"success":true,"result":{"status":"active"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/accounts/acc1/registrar/domains/example.org":
			_, _ = w.Write([]byte(`{"success":true,"result":{"created_at":"2024-01-01T00:00:00Z","expires_at":"2027-06-01T00:00:00Z","auto_renew":true}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/zones/cfz1/dns_records":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"cfr1","type":"A","name":"media.example.org","content":"203.0.113.10","ttl":1,"proxied":true,"comment":"video"}],"result_info":{"page":1,"per_page":100,"count":1,"total_count":1,"total_pages":1}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/zones/cfz1/dns_records":
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"cfr2","type":"A","name":"api.example.org","content":"1.2.3.4","ttl":1,"proxied":true,"comment":"created"}}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/zones/cfz1/dns_records/cfr2":
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"cfr2","type":"A","name":"api.example.org","content":"5.6.7.8","ttl":300,"proxied":false,"comment":"updated"}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/zones/cfz1/dns_records/cfr2":
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"cfr2"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	aliDNSTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("AccessKeyId") != aliAK {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"Code":"InvalidAccessKeyId.NotFound","Message":"bad ak"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch q.Get("Action") {
		case "DescribeDomains":
			_, _ = w.Write([]byte(`{"TotalCount":1,"PageNumber":1,"PageSize":100,"Domains":{"Domain":[{"DomainId":"aliz1","DomainName":"example.net","AliDomain":true,"DnsServers":{"DnsServer":["dns29.hichina.com","dns30.hichina.com"]}}]}}`))
		case "DescribeDomainRecords":
			_, _ = w.Write([]byte(`{"TotalCount":1,"PageNumber":1,"PageSize":100,"DomainRecords":{"Record":[{"RecordId":"alir1","DomainName":"example.net","RR":"api","Type":"A","Value":"203.0.113.10","TTL":600,"Line":"default","Status":"ENABLE","Remark":"api"}]}}`))
		case "AddDomainRecord":
			_, _ = w.Write([]byte(`{"RecordId":"alir2"}`))
		case "UpdateDomainRecord", "UpdateDomainRecordRemark", "DeleteDomainRecord":
			_, _ = w.Write([]byte(`{"RecordId":"alir2"}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))

	aliDomTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"TotalItemNum":1,"CurrentPageNum":1,"TotalPageNum":1,"Data":{"Domain":[{"DomainName":"example.net","DomainStatus":"3","RegistrationDate":"2023-05-01 00:00:00","ExpirationDate":"2028-05-01 00:00:00"}]}}`))
	}))

	t.Cleanup(func() {
		cfTS.Close()
		aliDNSTS.Close()
		aliDomTS.Close()
	})
	return cfTS, aliDNSTS, aliDomTS
}

func TestDNSHandlers_PluginGateConfirmationGateSyncCRUDAndProbe(t *testing.T) {
	const (
		cfToken = "cf_live_test_secret_token_xyz123"
		aliAK   = "LTAI5tTestAliyunAK"
		aliSK   = "AliyunSuperSecretKey998877"
	)
	cfTS, aliDNSTS, aliDomTS := setupMockDNSProviders(t, cfToken, aliAK, aliSK)

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	srv := NewServer(cfg, store)

	now := time.Date(2026, 12, 2, 1, 30, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })
	srv.SetNSLookup(func(_ context.Context, domain string) ([]string, error) {
		switch strings.ToLower(domain) {
		case "example.org":
			return []string{"jack.ns.cloudflare.com", "carol.ns.cloudflare.com"}, nil
		case "example.net":
			return []string{"dns29.hichina.com", "dns30.hichina.com"}, nil
		default:
			return nil, nil
		}
	})
	srv.SetDNSProviderFactory(func(kind dnsprovider.ProviderKind, creds dnsProviderCreds) (dnsprovider.Provider, error) {
		switch kind {
		case dnsprovider.ProviderCloudflare:
			c, err := dnsprovider.NewCloudflareClient(creds.CloudflareAPIToken)
			if err != nil {
				return nil, err
			}
			c.BaseURL = cfTS.URL
			return c, nil
		case dnsprovider.ProviderAliyun:
			c, err := dnsprovider.NewAliyunClient(creds.AliyunAccessKeyID, creds.AliyunAccessKeySecret)
			if err != nil {
				return nil, err
			}
			c.DNSBaseURL = aliDNSTS.URL
			c.DomainBaseURL = aliDomTS.URL
			return c, nil
		default:
			return nil, ErrNotFound
		}
	})

	// Seed an existing endpoint belonging to example.org with stale expectedValue to verify authoritative alignment.
	store.mu.Lock()
	store.domains["dom-example-org"] = protocol.RegisteredDomain{ID: "dom-example-org", Domain: "example.org", OwnerNote: "用户手写备注"}
	store.endpoints["ep-media"] = protocol.HostnameEndpoint{
		ID:                 "ep-media",
		FQDN:               "media.example.org",
		RegisteredDomainID: "dom-example-org",
		RecordType:         "A",
		ExpectedValue:      "10.0.0.1",
	}
	store.mu.Unlock()

	// 1. Save encrypted credentials for domains plugin (AES-256-GCM) via PUT /api/v1/plugins/domains/settings.
	saveRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/plugins/domains/settings", protocol.UpdatePluginSettingsRequest{
		Config: map[string]string{"defaultProvider": "mixed"},
		Secrets: map[string]string{
			"cloudflareApiToken":    cfToken,
			"aliyunAccessKeyId":     aliAK,
			"aliyunAccessKeySecret": aliSK,
		},
	}, nil)
	if saveRec.Code != http.StatusOK {
		t.Fatalf("save domains settings failed: %d %s", saveRec.Code, saveRec.Body.String())
	}

	// 2. Test providers connectivity (both Cloudflare + Aliyun) — zero secret leak!
	testRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/providers/test", protocol.TestDNSProvidersRequest{}, nil)
	if testRec.Code != http.StatusOK {
		t.Fatalf("providers/test failed: %d %s", testRec.Code, testRec.Body.String())
	}
	if strings.Contains(testRec.Body.String(), cfToken) || strings.Contains(testRec.Body.String(), aliSK) {
		t.Fatalf("SECURITY VIOLATION: raw DNS provider secret leaked in test response!")
	}
	var testResp protocol.TestDNSProvidersResponse
	_ = json.Unmarshal(testRec.Body.Bytes(), &testResp)
	if !testResp.OK || len(testResp.Results) != 2 || !testResp.Results[0].OK || !testResp.Results[1].OK {
		t.Fatalf("expected both providers OK, got %+v", testResp)
	}

	// 3. Sync both providers -> populates 2 domains, 2 records, aligns ep-media expectedValue to 203.0.113.10, preserves ownerNote!
	syncRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/sync", protocol.SyncDomainsRequest{Actor: "lin-admin"}, nil)
	if syncRec.Code != http.StatusOK {
		t.Fatalf("domains/sync failed: %d %s", syncRec.Code, syncRec.Body.String())
	}
	var syncResp protocol.SyncDomainsResponse
	_ = json.Unmarshal(syncRec.Body.Bytes(), &syncResp)
	if !syncResp.OK || syncResp.DomainsSynced != 2 || syncResp.RecordsSynced != 2 || syncResp.EndpointsUpdated != 1 {
		t.Fatalf("unexpected sync response: %+v", syncResp)
	}

	// Verify ep-media was aligned to authoritative 203.0.113.10 and ownerNote preserved.
	epAfterSync, _ := store.GetHostnameEndpoint(context.Background(), "ep-media", now)
	if epAfterSync.ExpectedValue != "203.0.113.10" {
		t.Fatalf("expected ep-media expectedValue aligned to 203.0.113.10, got %q", epAfterSync.ExpectedValue)
	}
	domCC, _ := store.GetRegisteredDomain(context.Background(), "dom-example-org", now)
	if domCC.OwnerNote != "用户手写备注" || domCC.Provider != "cloudflare" || domCC.Registrar != "Cloudflare Registrar" {
		t.Fatalf("unexpected synced dom-example-org: %+v", domCC)
	}

	// 4. GET /api/v1/domains/{id}/records returns authoritative records.
	listRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/domains/dom-example-org/records", nil, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list records failed: %d %s", listRec.Code, listRec.Body.String())
	}
	var listResp protocol.DomainDNSRecordsResponse
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.Records) != 1 || listResp.Records[0].FQDN != "media.example.org" {
		t.Fatalf("unexpected domain records: %+v", listResp)
	}

	// 5. Confirmation gate: create/update/delete without viaConfirmation=true -> 400 + blocked audit!
	unconfCreate := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/dom-example-org/records", protocol.UpsertDNSRecordRequest{
		RR: "api", Type: "A", Content: "1.2.3.4", TTL: 1, ViaConfirmation: false,
	}, nil)
	if unconfCreate.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed create, got %d", unconfCreate.Code)
	}

	// 6. Confirmed Create -> Update -> Delete CRUD with full before/after audit logs!
	proxied := true
	createRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/dom-example-org/records", protocol.UpsertDNSRecordRequest{
		RR: "api", Type: "A", Content: "1.2.3.4", TTL: 1, Proxied: &proxied, Remark: "created", ViaConfirmation: true,
	}, nil)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("confirmed create failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var createResp protocol.DNSRecordMutationResponse
	_ = json.Unmarshal(createRec.Body.Bytes(), &createResp)
	if !createResp.OK || createResp.Record == nil || createResp.Record.ProviderRecordID != "cfr2" {
		t.Fatalf("unexpected createResp: %+v", createResp)
	}

	unconfUpd := doJSONReq(t, srv, http.MethodPut, "/api/v1/domains/dom-example-org/records/"+createResp.Record.ID, protocol.UpsertDNSRecordRequest{
		RR: "api", Type: "A", Content: "5.6.7.8", TTL: 300, ViaConfirmation: false,
	}, nil)
	if unconfUpd.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed update, got %d", unconfUpd.Code)
	}

	updRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/domains/dom-example-org/records/"+createResp.Record.ID, protocol.UpsertDNSRecordRequest{
		RR: "api", Type: "A", Content: "5.6.7.8", TTL: 300, Remark: "updated", ViaConfirmation: true,
	}, nil)
	if updRec.Code != http.StatusOK {
		t.Fatalf("confirmed update failed: %d %s", updRec.Code, updRec.Body.String())
	}
	var updResp protocol.DNSRecordMutationResponse
	_ = json.Unmarshal(updRec.Body.Bytes(), &updResp)
	if !updResp.OK || updResp.AuditLog == nil || !strings.Contains(updResp.AuditLog.Detail, "1.2.3.4") || !strings.Contains(updResp.AuditLog.Detail, "5.6.7.8") {
		t.Fatalf("expected old->new diff in update audit log, got %+v", updResp)
	}

	unconfDel := doJSONReq(t, srv, http.MethodDelete, "/api/v1/domains/dom-example-org/records/"+createResp.Record.ID, protocol.DeleteDNSRecordRequest{
		ViaConfirmation: false,
	}, nil)
	if unconfDel.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed delete, got %d", unconfDel.Code)
	}

	delRec := doJSONReq(t, srv, http.MethodDelete, "/api/v1/domains/dom-example-org/records/"+createResp.Record.ID, protocol.DeleteDNSRecordRequest{
		ViaConfirmation: true,
	}, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("confirmed delete failed: %d %s", delRec.Code, delRec.Body.String())
	}

	// 7. Real endpoint probe persists observation cleanly.
	obsVal := "203.0.113.10"
	tlsDays := 82
	httpCode := 200
	httpLat := 42
	tlsExp := now.Add(82 * 24 * time.Hour)
	srv.SetEndpointProber(func(_ context.Context, ep protocol.HostnameEndpoint, ts time.Time) EndpointProbeObservation {
		return EndpointProbeObservation{
			EndpointID:     ep.ID,
			ObservedValue:  &obsVal,
			DNSMatch:       true,
			ObservedFrom:   "ohpd-master",
			ObservedAt:     ts,
			TLSStatus:      "valid",
			TLSIssuer:      "Let's Encrypt",
			TLSExpiresAt:   &tlsExp,
			TLSDaysLeft:    &tlsDays,
			HTTPStatus:     &httpCode,
			HTTPLatencyMs:  &httpLat,
			EndpointHealth: "ok",
		}
	})
	probeRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/endpoints/ep-media/probe", map[string]any{}, nil)
	if probeRec.Code != http.StatusOK {
		t.Fatalf("endpoint probe failed: %d %s", probeRec.Code, probeRec.Body.String())
	}
	var probeResp protocol.ProbeEndpointResponse
	_ = json.Unmarshal(probeRec.Body.Bytes(), &probeResp)
	if !probeResp.OK || probeResp.Endpoint.EndpointHealth != "ok" || probeResp.Endpoint.HTTPStatus == nil || *probeResp.Endpoint.HTTPStatus != 200 {
		t.Fatalf("unexpected probeResp: %+v", probeResp)
	}

	// 8. Disabling `domains` plugin blocks ALL 7 endpoints with 403 plugin_disabled while PRESERVING settings & records!
	dis := false
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/domains", protocol.PatchPluginRequest{Enabled: &dis}, nil)
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/domains/providers/test"},
		{http.MethodPost, "/api/v1/domains/sync"},
		{http.MethodGet, "/api/v1/domains/dom-example-org/records"},
		{http.MethodPost, "/api/v1/domains/dom-example-org/records"},
		{http.MethodPut, "/api/v1/domains/dom-example-org/records/cfr1"},
		{http.MethodDelete, "/api/v1/domains/dom-example-org/records/cfr1"},
		{http.MethodPost, "/api/v1/domains/endpoints/ep-media/probe"},
	} {
		rec := doJSONReq(t, srv, tc.method, tc.path, map[string]any{}, nil)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"plugin_disabled"`) {
			t.Fatalf("expected 403 plugin_disabled for %s %s, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	// Stored settings and synced records MUST still exist after disabling plugin!
	if savedSet, err := store.GetPluginSettings(context.Background(), domainsPluginID); err != nil || savedSet.SecretsEnc["cloudflareApiToken"] == "" {
		t.Fatalf("disabling domains plugin must NEVER delete saved plugin settings")
	}
	if recs, err := store.ListDomainDNSRecords(context.Background(), "dom-example-org"); err != nil || len(recs) != 1 {
		t.Fatalf("disabling domains plugin must NEVER delete synced DNS records, got %d err=%v", len(recs), err)
	}
}

func TestDNSHandlers_PublicNSDelegationVerificationAndCrossProviderPreservation(t *testing.T) {
	const (
		cfToken = "cf_ns_delegation_token"
		aliAK   = "LTAI5tNSDelegationAK"
		aliSK   = "AliyunNSDelegationSecret"
	)

	// Aliyun returns BOTH example.net (real NS on hichina) and example.org (registered at 万网,
	// Aliyun returns placeholder dns21.hichina.com, while real public NS points to Cloudflare!).
	aliDNSTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("Action") {
		case "DescribeDomains":
			_, _ = w.Write([]byte(`{"TotalCount":2,"PageNumber":1,"PageSize":100,"Domains":{"Domain":[
				{"DomainId":"aliz-cn","DomainName":"example.net","AliDomain":true,"DnsServers":{"DnsServer":["dns29.hichina.com","dns30.hichina.com"]}},
				{"DomainId":"aliz-cc","DomainName":"example.org","AliDomain":true,"DnsServers":{"DnsServer":["dns21.hichina.com","dns22.hichina.com"]}}
			]}}`))
		case "DescribeDomainRecords":
			dom := r.URL.Query().Get("DomainName")
			if dom == "example.net" {
				_, _ = w.Write([]byte(`{"TotalCount":1,"PageNumber":1,"PageSize":100,"DomainRecords":{"Record":[{"RecordId":"ali-cn-1","DomainName":"example.net","RR":"api","Type":"A","Value":"203.0.113.10","TTL":600,"Status":"ENABLE"}]}}`))
				return
			}
			t.Errorf("Aliyun MUST NOT fetch DescribeDomainRecords for non-authoritative domain %s", dom)
			_, _ = w.Write([]byte(`{"TotalCount":0,"DomainRecords":{"Record":[]}}`))
		}
	}))
	defer aliDNSTS.Close()

	aliDomTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"TotalItemNum":2,"CurrentPageNum":1,"TotalPageNum":1,"Data":{"Domain":[
			{"DomainName":"example.net","DomainStatus":"3","ExpirationDate":"2028-05-01 00:00:00"},
			{"DomainName":"example.org","DomainStatus":"3","ExpirationDate":"2027-08-01 00:00:00"}
		]}}`))
	}))
	defer aliDomTS.Close()

	// Cloudflare is authoritative for example.org (DNS only -> returns Registrar="Cloudflare DNS" since 404 on registrar endpoint).
	cfTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zones":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"cfz-cc","name":"example.org","status":"active","name_servers":["carol.ns.cloudflare.com","jack.ns.cloudflare.com"],"account":{"id":"acc1"}}],"result_info":{"page":1,"per_page":50,"count":1,"total_count":1,"total_pages":1}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/zones/cfz-cc/dnssec":
			_, _ = w.Write([]byte(`{"success":true,"result":{"status":"disabled"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/accounts/acc1/registrar/domains/example.org":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":404,"message":"not registered here"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/zones/cfz-cc/dns_records":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"cf-cc-1","type":"A","name":"media.example.org","content":"203.0.113.10","ttl":1,"proxied":true}],"result_info":{"page":1,"per_page":100,"count":1,"total_count":1,"total_pages":1}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer cfTS.Close()

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	srv := NewServer(cfg, store)
	now := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })
	srv.SetNSLookup(func(_ context.Context, domain string) ([]string, error) {
		switch strings.ToLower(domain) {
		case "example.net":
			return []string{"dns29.hichina.com", "dns30.hichina.com"}, nil
		case "example.org":
			return []string{"jack.ns.cloudflare.com", "carol.ns.cloudflare.com"}, nil
		default:
			return nil, nil
		}
	})
	srv.SetDNSProviderFactory(func(kind dnsprovider.ProviderKind, creds dnsProviderCreds) (dnsprovider.Provider, error) {
		if kind == dnsprovider.ProviderAliyun {
			c, err := dnsprovider.NewAliyunClient(creds.AliyunAccessKeyID, creds.AliyunAccessKeySecret)
			if err != nil {
				return nil, err
			}
			c.DNSBaseURL = aliDNSTS.URL
			c.DomainBaseURL = aliDomTS.URL
			return c, nil
		}
		c, err := dnsprovider.NewCloudflareClient(creds.CloudflareAPIToken)
		if err != nil {
			return nil, err
		}
		c.BaseURL = cfTS.URL
		return c, nil
	})

	// Seed stale Aliyun binding & stale Aliyun record + legacy boilerplate ownerNote on example.org.
	store.mu.Lock()
	store.domains["dom-example-org"] = protocol.RegisteredDomain{
		ID:             "dom-example-org",
		Domain:         "example.org",
		Provider:       "aliyun",
		ProviderZoneID: "aliz-cc",
		Registrar:      "待接入（后续支持阿里云 / Cloudflare）",
		OwnerNote:      "由主宿主机 Nginx 站点自动发现；接入域名商插件后可同步到期日与续费状态。",
	}
	store.dnsRecords["dom-example-org"] = []protocol.DNSRecord{
		{ID: "dnsrec-aliyun-stale", RegisteredDomainID: "dom-example-org", Provider: "aliyun", ProviderRecordID: "stale", FQDN: "old.example.org", RR: "old", Type: "A", Content: "1.1.1.1"},
	}
	store.mu.Unlock()

	// 1. Configure ONLY Aliyun and sync.
	doJSONReq(t, srv, http.MethodPut, "/api/v1/plugins/domains/settings", protocol.UpdatePluginSettingsRequest{
		Secrets: map[string]string{
			"aliyunAccessKeyId":     aliAK,
			"aliyunAccessKeySecret": aliSK,
		},
	}, nil)
	syncAli := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/sync", protocol.SyncDomainsRequest{Provider: "aliyun"}, nil)
	if syncAli.Code != http.StatusOK {
		t.Fatalf("aliyun sync failed: %d %s", syncAli.Code, syncAli.Body.String())
	}

	// example.net -> provider=aliyun, 1 record, hichina NS.
	domCN, _ := store.GetRegisteredDomain(context.Background(), "dom-example-net", now)
	if domCN.Provider != "aliyun" || domCN.RecordCount != 1 || len(domCN.Nameservers) != 2 || domCN.Nameservers[0] != "dns29.hichina.com" {
		t.Fatalf("unexpected example.net after aliyun sync: %+v", domCN)
	}
	// example.org -> KEPT VISIBLE with registrar="阿里云（万网）", real Cloudflare NS, provider="" (stale cleared!), 0 stale Aliyun records, empty ownerNote!
	domCC, _ := store.GetRegisteredDomain(context.Background(), "dom-example-org", now)
	if domCC.Provider != "" || domCC.ProviderZoneID != "" || domCC.Registrar != "阿里云（万网）" || domCC.RecordCount != 0 || domCC.OwnerNote != "" || domCC.SyncError != "" {
		t.Fatalf("unexpected example.org after aliyun sync: %+v", domCC)
	}
	if len(domCC.Nameservers) != 2 || domCC.Nameservers[0] != "carol.ns.cloudflare.com" || domCC.Nameservers[1] != "jack.ns.cloudflare.com" {
		t.Fatalf("expected live Cloudflare NS on example.org, got %+v", domCC.Nameservers)
	}

	// 2. Now add Cloudflare token and sync Cloudflare -> binds provider="cloudflare", syncs CF record, AND preserves registrar="阿里云（万网）"!
	doJSONReq(t, srv, http.MethodPut, "/api/v1/plugins/domains/settings", protocol.UpdatePluginSettingsRequest{
		Secrets: map[string]string{
			"cloudflareApiToken": cfToken,
		},
	}, nil)
	syncCF := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/sync", protocol.SyncDomainsRequest{Provider: "cloudflare"}, nil)
	if syncCF.Code != http.StatusOK {
		t.Fatalf("cloudflare sync failed: %d %s", syncCF.Code, syncCF.Body.String())
	}
	domCCAfterCF, _ := store.GetRegisteredDomain(context.Background(), "dom-example-org", now)
	if domCCAfterCF.Provider != "cloudflare" || domCCAfterCF.ProviderZoneID != "cfz-cc" || domCCAfterCF.Registrar != "阿里云（万网）" || domCCAfterCF.RecordCount != 1 {
		t.Fatalf("expected cloudflare binding preserving registrar='阿里云（万网）' + 1 CF record, got %+v", domCCAfterCF)
	}

	// 3. Re-syncing Aliyun afterwards MUST NOT clobber active provider="cloudflare" or its CF records!
	syncAli2 := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/sync", protocol.SyncDomainsRequest{Provider: "aliyun"}, nil)
	if syncAli2.Code != http.StatusOK {
		t.Fatalf("second aliyun sync failed: %d %s", syncAli2.Code, syncAli2.Body.String())
	}
	domCCFinal, _ := store.GetRegisteredDomain(context.Background(), "dom-example-org", now)
	if domCCFinal.Provider != "cloudflare" || domCCFinal.ProviderZoneID != "cfz-cc" || domCCFinal.RecordCount != 1 {
		t.Fatalf("re-syncing non-authoritative aliyun must NEVER clobber active cloudflare provider/records: %+v", domCCFinal)
	}
}

func TestDNSProviderAccounts_CRUDMigrationAndMultiAccountExactNSRouting(t *testing.T) {
	const (
		legacyAliAK = "LTAI5tLegacyAK0001"
		legacyAliSK = "LegacyAliyunSecret0001"
		cf1Token    = "cf_token_account_one_secret_1111"
		cf2Token    = "cf_token_account_two_secret_2222"
		ali1AK      = "LTAI5tAliOneAK1111"
		ali1SK      = "AliOneSuperSecret1111"
		ali2AK      = "LTAI5tAliTwoAK2222"
		ali2SK      = "AliTwoSuperSecret2222"
	)

	var lastCFWriteAuth string
	var lastAliWriteAK string

	cfMultiTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		switch auth {
		case "Bearer " + cf1Token:
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/zones" && r.URL.Query().Get("per_page") == "1":
				_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"cf1-z1","name":"cf-one.example"}],"result_info":{"page":1,"per_page":1,"count":1,"total_count":2,"total_pages":2}}`))
			case r.Method == http.MethodGet && r.URL.Path == "/zones":
				// CF Account 1 owns cf-one.example (jack/carol) and ALSO has a stale/pending zone for cf-two.example with its own NS pair!
				_, _ = w.Write([]byte(`{"success":true,"result":[
					{"id":"cf1-z1","name":"cf-one.example","status":"active","name_servers":["carol.ns.cloudflare.com","jack.ns.cloudflare.com"],"account":{"id":"cfacc1"}},
					{"id":"cf1-z2-stale","name":"cf-two.example","status":"pending","name_servers":["carol.ns.cloudflare.com","jack.ns.cloudflare.com"],"account":{"id":"cfacc1"}}
				],"result_info":{"page":1,"per_page":50,"count":2,"total_count":2,"total_pages":1}}`))
			case r.Method == http.MethodGet && r.URL.Path == "/zones/cf1-z1/dnssec":
				_, _ = w.Write([]byte(`{"success":true,"result":{"status":"active"}}`))
			case r.Method == http.MethodGet && r.URL.Path == "/accounts/cfacc1/registrar/domains/cf-one.example":
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"success":false}`))
			case r.Method == http.MethodGet && r.URL.Path == "/zones/cf1-z1/dns_records":
				_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"cf1-r1","type":"A","name":"app.cf-one.example","content":"1.1.1.1","ttl":1,"proxied":true}],"result_info":{"page":1,"per_page":100,"count":1,"total_count":1,"total_pages":1}}`))
			default:
				if strings.HasSuffix(r.URL.Path, "/dns_records") && strings.Contains(r.URL.Path, "cf1-z2-stale") {
					t.Errorf("CF Account 1 must NOT fetch records for non-authoritative zone cf-two.example")
				}
				w.WriteHeader(http.StatusNotFound)
			}
		case "Bearer " + cf2Token:
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/zones" && r.URL.Query().Get("per_page") == "1":
				_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"cf2-z2","name":"cf-two.example"}],"result_info":{"page":1,"per_page":1,"count":1,"total_count":2,"total_pages":2}}`))
			case r.Method == http.MethodGet && r.URL.Path == "/zones":
				// CF Account 2 owns cf-two.example (gloria/osmar) and ALSO has a stale/pending zone for cf-one.example!
				_, _ = w.Write([]byte(`{"success":true,"result":[
					{"id":"cf2-z2","name":"cf-two.example","status":"active","name_servers":["gloria.ns.cloudflare.com","osmar.ns.cloudflare.com"],"account":{"id":"cfacc2"}},
					{"id":"cf2-z1-stale","name":"cf-one.example","status":"pending","name_servers":["gloria.ns.cloudflare.com","osmar.ns.cloudflare.com"],"account":{"id":"cfacc2"}}
				],"result_info":{"page":1,"per_page":50,"count":2,"total_count":2,"total_pages":1}}`))
			case r.Method == http.MethodGet && r.URL.Path == "/zones/cf2-z2/dnssec":
				_, _ = w.Write([]byte(`{"success":true,"result":{"status":"disabled"}}`))
			case r.Method == http.MethodGet && r.URL.Path == "/accounts/cfacc2/registrar/domains/cf-two.example":
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"success":false}`))
			case r.Method == http.MethodGet && r.URL.Path == "/zones/cf2-z2/dns_records":
				_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"cf2-r1","type":"A","name":"api.cf-two.example","content":"2.2.2.2","ttl":1,"proxied":false}],"result_info":{"page":1,"per_page":100,"count":1,"total_count":1,"total_pages":1}}`))
			case r.Method == http.MethodPost && r.URL.Path == "/zones/cf2-z2/dns_records":
				lastCFWriteAuth = auth
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"cf2-r2","type":"A","name":"new.cf-two.example","content":"2.2.2.9","ttl":300,"proxied":false}}`))
			case r.Method == http.MethodPatch && r.URL.Path == "/zones/cf2-z2/dns_records/cf2-r2":
				lastCFWriteAuth = auth
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"cf2-r2","type":"A","name":"new.cf-two.example","content":"2.2.2.10","ttl":600,"proxied":true}}`))
			case r.Method == http.MethodDelete && r.URL.Path == "/zones/cf2-z2/dns_records/cf2-r2":
				lastCFWriteAuth = auth
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"cf2-r2"}}`))
			default:
				if strings.HasSuffix(r.URL.Path, "/dns_records") && strings.Contains(r.URL.Path, "cf2-z1-stale") {
					t.Errorf("CF Account 2 must NOT fetch records for non-authoritative zone cf-one.example")
				}
				w.WriteHeader(http.StatusNotFound)
			}
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"bad token"}]}`))
		}
	}))
	defer cfMultiTS.Close()

	aliMultiDNSTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		ak := q.Get("AccessKeyId")
		action := q.Get("Action")
		w.Header().Set("Content-Type", "application/json")
		switch ak {
		case legacyAliAK:
			switch action {
			case "DescribeDomains":
				_, _ = w.Write([]byte(`{"TotalCount":1,"PageNumber":1,"PageSize":100,"Domains":{"Domain":[{"DomainId":"leg-z","DomainName":"legacy.cn","AliDomain":true,"DnsServers":{"DnsServer":["dns1.hichina.com","dns2.hichina.com"]}}]}}`))
			case "DescribeDomainRecords":
				_, _ = w.Write([]byte(`{"TotalCount":1,"PageNumber":1,"PageSize":100,"DomainRecords":{"Record":[{"RecordId":"leg-r1","DomainName":"legacy.cn","RR":"www","Type":"A","Value":"9.9.9.9","TTL":600,"Status":"ENABLE"}]}}`))
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		case ali1AK:
			switch action {
			case "DescribeDomains":
				_, _ = w.Write([]byte(`{"TotalCount":2,"PageNumber":1,"PageSize":100,"Domains":{"Domain":[
					{"DomainId":"ali1-z1","DomainName":"ali-one.cn","AliDomain":true,"DnsServers":{"DnsServer":["dns29.hichina.com","dns30.hichina.com"]}},
					{"DomainId":"ali1-z2-stale","DomainName":"ali-two.cn","AliDomain":true,"DnsServers":{"DnsServer":["dns29.hichina.com","dns30.hichina.com"]}}
				]}}`))
			case "DescribeDomainRecords":
				if q.Get("DomainName") != "ali-one.cn" {
					t.Errorf("Aliyun Account 1 must NOT fetch records for %s", q.Get("DomainName"))
				}
				_, _ = w.Write([]byte(`{"TotalCount":1,"PageNumber":1,"PageSize":100,"DomainRecords":{"Record":[{"RecordId":"ali1-r1","DomainName":"ali-one.cn","RR":"@","Type":"A","Value":"3.3.3.3","TTL":600,"Status":"ENABLE"}]}}`))
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		case ali2AK:
			switch action {
			case "DescribeDomains":
				_, _ = w.Write([]byte(`{"TotalCount":2,"PageNumber":1,"PageSize":100,"Domains":{"Domain":[
					{"DomainId":"ali2-z2","DomainName":"ali-two.cn","AliDomain":true,"DnsServers":{"DnsServer":["dns7.hichina.com","dns8.hichina.com"]}},
					{"DomainId":"ali2-z1-stale","DomainName":"ali-one.cn","AliDomain":true,"DnsServers":{"DnsServer":["dns7.hichina.com","dns8.hichina.com"]}}
				]}}`))
			case "DescribeDomainRecords":
				if q.Get("DomainName") != "ali-two.cn" {
					t.Errorf("Aliyun Account 2 must NOT fetch records for %s", q.Get("DomainName"))
				}
				_, _ = w.Write([]byte(`{"TotalCount":1,"PageNumber":1,"PageSize":100,"DomainRecords":{"Record":[{"RecordId":"ali2-r1","DomainName":"ali-two.cn","RR":"@","Type":"A","Value":"4.4.4.4","TTL":600,"Status":"ENABLE"}]}}`))
			case "AddDomainRecord":
				lastAliWriteAK = ak
				_, _ = w.Write([]byte(`{"RecordId":"ali2-r2"}`))
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		default:
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"Code":"InvalidAccessKeyId.NotFound","Message":"bad ak"}`))
		}
	}))
	defer aliMultiDNSTS.Close()

	aliMultiDomTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"TotalItemNum":0,"CurrentPageNum":1,"TotalPageNum":1,"Data":{"Domain":[]}}`))
	}))
	defer aliMultiDomTS.Close()

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	srv := NewServer(cfg, store)
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })
	srv.SetNSLookup(func(_ context.Context, domain string) ([]string, error) {
		switch strings.ToLower(domain) {
		case "legacy.cn":
			return []string{"dns1.hichina.com", "dns2.hichina.com"}, nil
		case "cf-one.example":
			return []string{"carol.ns.cloudflare.com", "jack.ns.cloudflare.com"}, nil
		case "cf-two.example":
			return []string{"gloria.ns.cloudflare.com", "osmar.ns.cloudflare.com"}, nil
		case "ali-one.cn":
			return []string{"dns29.hichina.com", "dns30.hichina.com"}, nil
		case "ali-two.cn":
			return []string{"dns7.hichina.com", "dns8.hichina.com"}, nil
		default:
			return nil, nil
		}
	})
	srv.SetDNSProviderFactory(func(kind dnsprovider.ProviderKind, creds dnsProviderCreds) (dnsprovider.Provider, error) {
		switch kind {
		case dnsprovider.ProviderCloudflare:
			c, err := dnsprovider.NewCloudflareClient(creds.CloudflareAPIToken)
			if err != nil {
				return nil, err
			}
			c.BaseURL = cfMultiTS.URL
			return c, nil
		case dnsprovider.ProviderAliyun:
			c, err := dnsprovider.NewAliyunClient(creds.AliyunAccessKeyID, creds.AliyunAccessKeySecret)
			if err != nil {
				return nil, err
			}
			c.DNSBaseURL = aliMultiDNSTS.URL
			c.DomainBaseURL = aliMultiDomTS.URL
			return c, nil
		default:
			return nil, ErrNotFound
		}
	})

	// 1. Seamless legacy auto-migration from plugin_settings + domain backfill + non-resurrection after delete!
	store.mu.Lock()
	store.domains["dom-legacy-cn"] = protocol.RegisteredDomain{
		ID:       "dom-legacy-cn",
		Domain:   "legacy.cn",
		Provider: "aliyun",
	}
	store.dnsRecords["dom-legacy-cn"] = []protocol.DNSRecord{
		{ID: "dnsrec-leg-1", RegisteredDomainID: "dom-legacy-cn", Provider: "aliyun", ProviderRecordID: "leg-r1", FQDN: "www.legacy.cn", RR: "www", Type: "A", Content: "9.9.9.9"},
	}
	store.mu.Unlock()

	doJSONReq(t, srv, http.MethodPut, "/api/v1/plugins/domains/settings", protocol.UpdatePluginSettingsRequest{
		Secrets: map[string]string{
			"aliyunAccessKeyId":     legacyAliAK,
			"aliyunAccessKeySecret": legacyAliSK,
		},
	}, nil)

	listLegacy := doJSONReq(t, srv, http.MethodGet, "/api/v1/domains/accounts", nil, nil)
	if listLegacy.Code != http.StatusOK {
		t.Fatalf("GET /domains/accounts failed: %d %s", listLegacy.Code, listLegacy.Body.String())
	}
	if strings.Contains(listLegacy.Body.String(), legacyAliSK) || strings.Contains(listLegacy.Body.String(), legacyAliAK) {
		t.Fatalf("SECURITY VIOLATION: raw legacy secrets leaked in accounts response")
	}
	var legacyAccs protocol.DNSProviderAccountsPayload
	_ = json.Unmarshal(listLegacy.Body.Bytes(), &legacyAccs)
	if len(legacyAccs.Accounts) != 1 || legacyAccs.Accounts[0].ID != legacyAliyunAccountID || legacyAccs.Accounts[0].DomainCount != 1 {
		t.Fatalf("expected auto-migrated legacy aliyun account with domainCount=1, got %+v", legacyAccs)
	}
	domLeg, _ := store.GetRegisteredDomain(context.Background(), "dom-legacy-cn", now)
	if domLeg.ProviderAccountID != legacyAliyunAccountID || domLeg.ProviderAccountName != legacyAliyunAccountName {
		t.Fatalf("expected backfilled providerAccountId/Name on legacy.cn, got %+v", domLeg)
	}

	// Unconfirmed delete MUST return 400 + blocked audit!
	unconfAccDel := doJSONReq(t, srv, http.MethodDelete, "/api/v1/domains/accounts/"+legacyAliyunAccountID, protocol.DeleteDNSProviderAccountRequest{
		ViaConfirmation: false,
	}, nil)
	if unconfAccDel.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed account delete, got %d", unconfAccDel.Code)
	}

	// Confirmed delete detaches legacy.cn & clears its records WITHOUT deleting registered_domains, AND prevents resurrection!
	confAccDel := doJSONReq(t, srv, http.MethodDelete, "/api/v1/domains/accounts/"+legacyAliyunAccountID, protocol.DeleteDNSProviderAccountRequest{
		ViaConfirmation: true,
		Actor:           "lin-admin",
	}, nil)
	if confAccDel.Code != http.StatusOK {
		t.Fatalf("confirmed account delete failed: %d %s", confAccDel.Code, confAccDel.Body.String())
	}
	domLegAfterDel, err := store.GetRegisteredDomain(context.Background(), "dom-legacy-cn", now)
	if err != nil || domLegAfterDel.Provider != "" || domLegAfterDel.ProviderAccountID != "" || domLegAfterDel.RecordCount != 0 {
		t.Fatalf("expected legacy.cn preserved but detached with 0 records, got %+v err=%v", domLegAfterDel, err)
	}
	listAfterDel := doJSONReq(t, srv, http.MethodGet, "/api/v1/domains/accounts", nil, nil)
	var afterDelAccs protocol.DNSProviderAccountsPayload
	_ = json.Unmarshal(listAfterDel.Body.Bytes(), &afterDelAccs)
	if len(afterDelAccs.Accounts) != 0 {
		t.Fatalf("deleted legacy account MUST NOT resurrect, got %+v", afterDelAccs.Accounts)
	}

	// 2. Create 2 Cloudflare accounts + 2 Aliyun accounts via POST /api/v1/domains/accounts!
	createAcc := func(req protocol.UpsertDNSProviderAccountRequest) protocol.DNSProviderAccountDTO {
		t.Helper()
		rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/accounts", req, nil)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST /domains/accounts (%s) failed: %d %s", req.Name, rec.Code, rec.Body.String())
		}
		for _, secret := range []string{req.CloudflareAPIToken, req.AliyunAccessKeyID, req.AliyunAccessKeySecret} {
			if secret != "" && strings.Contains(rec.Body.String(), secret) {
				t.Fatalf("SECURITY VIOLATION: raw secret leaked in create account response")
			}
		}
		var resp protocol.DNSProviderAccountMutationResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		if !resp.OK || resp.Account == nil {
			t.Fatalf("unexpected create account resp: %+v", resp)
		}
		return *resp.Account
	}

	cfAcc1 := createAcc(protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "CF 主号",
		CloudflareAPIToken: cf1Token,
	})
	cfAcc2 := createAcc(protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "CF 副号",
		Note:               "  ops-cf2@example.com / 备用账号  ",
		CloudflareAPIToken: cf2Token,
	})
	if cfAcc2.Note != "ops-cf2@example.com / 备用账号" {
		t.Fatalf("expected trimmed note on created account, got %q", cfAcc2.Note)
	}
	tooLongNoteRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/accounts", protocol.UpsertDNSProviderAccountRequest{
		Provider:           "cloudflare",
		Name:               "Too Long Note",
		Note:               strings.Repeat("备", 201),
		CloudflareAPIToken: cf2Token,
	}, nil)
	if tooLongNoteRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for >200 char note, got %d: %s", tooLongNoteRec.Code, tooLongNoteRec.Body.String())
	}
	aliAcc1 := createAcc(protocol.UpsertDNSProviderAccountRequest{
		Provider:              "aliyun",
		Name:                  "阿里云主号",
		AliyunAccessKeyID:     ali1AK,
		AliyunAccessKeySecret: ali1SK,
	})
	aliAcc2 := createAcc(protocol.UpsertDNSProviderAccountRequest{
		Provider:              "aliyun",
		Name:                  "阿里云副号",
		AliyunAccessKeyID:     ali2AK,
		AliyunAccessKeySecret: ali2SK,
	})

	// Test saved account connectivity via POST /api/v1/domains/accounts/{id}/test
	testCF2 := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/accounts/"+cfAcc2.ID+"/test", map[string]any{}, nil)
	if testCF2.Code != http.StatusOK || !strings.Contains(testCF2.Body.String(), `"ok":true`) {
		t.Fatalf("POST /domains/accounts/{id}/test failed: %d %s", testCF2.Code, testCF2.Body.String())
	}

	// 3. Sync ALL 4 accounts -> exact liveNS ∩ zoneNS routing prevents cross-account hijacking and record wiping!
	syncAll := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/sync", protocol.SyncDomainsRequest{Actor: "lin-admin"}, nil)
	if syncAll.Code != http.StatusOK {
		t.Fatalf("multi-account sync failed: %d %s", syncAll.Code, syncAll.Body.String())
	}
	var syncResp protocol.SyncDomainsResponse
	_ = json.Unmarshal(syncAll.Body.Bytes(), &syncResp)
	if !syncResp.OK || syncResp.AccountsSynced != 4 || syncResp.RecordsSynced != 4 {
		t.Fatalf("expected accountsSynced=4, recordsSynced=4, got %+v", syncResp)
	}

	assertDomainOwner := func(domain, wantProvider, wantAccID, wantAccName string, wantRecs int) protocol.RegisteredDomain {
		t.Helper()
		dom, err := store.GetRegisteredDomain(context.Background(), "dom-"+strings.ReplaceAll(domain, ".", "-"), now)
		if err != nil {
			t.Fatalf("get domain %s: %v", domain, err)
		}
		if dom.Provider != wantProvider || dom.ProviderAccountID != wantAccID || dom.ProviderAccountName != wantAccName || dom.RecordCount != wantRecs {
			t.Fatalf("domain %s ownership mismatch: got provider=%q acc=%q (%q) recs=%d, want provider=%q acc=%q (%q) recs=%d",
				domain, dom.Provider, dom.ProviderAccountID, dom.ProviderAccountName, dom.RecordCount,
				wantProvider, wantAccID, wantAccName, wantRecs)
		}
		return *dom
	}

	assertDomainOwner("cf-one.example", "cloudflare", cfAcc1.ID, "CF 主号", 1)
	domCF2 := assertDomainOwner("cf-two.example", "cloudflare", cfAcc2.ID, "CF 副号", 1)
	assertDomainOwner("ali-one.cn", "aliyun", aliAcc1.ID, "阿里云主号", 1)
	domAli2 := assertDomainOwner("ali-two.cn", "aliyun", aliAcc2.ID, "阿里云副号", 1)

	// Re-sync ONLY CF Account 1 -> MUST NOT hijack or purge CF Account 2's records!
	syncCF1Only := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/sync", protocol.SyncDomainsRequest{AccountID: cfAcc1.ID}, nil)
	if syncCF1Only.Code != http.StatusOK {
		t.Fatalf("single-account sync cfAcc1 failed: %d %s", syncCF1Only.Code, syncCF1Only.Body.String())
	}
	assertDomainOwner("cf-two.example", "cloudflare", cfAcc2.ID, "CF 副号", 1)

	// 4. PUT /api/v1/domains/accounts/{id} with BLANK secrets retains secrets, updates note, AND propagates renamed account name!
	updCF2 := doJSONReq(t, srv, http.MethodPut, "/api/v1/domains/accounts/"+cfAcc2.ID, protocol.UpsertDNSProviderAccountRequest{
		Name: "CF 副号（已重命名）", // blank CloudflareAPIToken -> retain existing cf2Token
		Note: "已更新备注说明",
	}, nil)
	if updCF2.Code != http.StatusOK {
		t.Fatalf("PUT rename cfAcc2 failed: %d %s", updCF2.Code, updCF2.Body.String())
	}
	var updCF2Resp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(updCF2.Body.Bytes(), &updCF2Resp)
	if updCF2Resp.Account == nil || updCF2Resp.Account.Note != "已更新备注说明" {
		t.Fatalf("expected updated note on cfAcc2, got %+v", updCF2Resp.Account)
	}
	// Verify clearing note works cleanly via PUT with empty Note!
	clearNoteCF2 := doJSONReq(t, srv, http.MethodPut, "/api/v1/domains/accounts/"+cfAcc2.ID, protocol.UpsertDNSProviderAccountRequest{
		Name: "CF 副号（已重命名）",
		Note: "",
	}, nil)
	if clearNoteCF2.Code != http.StatusOK {
		t.Fatalf("PUT clear note cfAcc2 failed: %d %s", clearNoteCF2.Code, clearNoteCF2.Body.String())
	}
	var clearedCF2Resp protocol.DNSProviderAccountMutationResponse
	_ = json.Unmarshal(clearNoteCF2.Body.Bytes(), &clearedCF2Resp)
	if clearedCF2Resp.Account == nil || clearedCF2Resp.Account.Note != "" {
		t.Fatalf("expected cleared note on cfAcc2, got %+v", clearedCF2Resp.Account)
	}
	assertDomainOwner("cf-two.example", "cloudflare", cfAcc2.ID, "CF 副号（已重命名）", 1)

	// 5. DNS record CRUD on cf-two.example MUST use cfAcc2's retained cf2Token (and ali-two.cn MUST use ali2AK)!
	createCF2Rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/"+domCF2.ID+"/records", protocol.UpsertDNSRecordRequest{
		RR: "new", Type: "A", Content: "2.2.2.9", TTL: 300, ViaConfirmation: true,
	}, nil)
	if createCF2Rec.Code != http.StatusCreated {
		t.Fatalf("create record on cf-two.example failed: %d %s", createCF2Rec.Code, createCF2Rec.Body.String())
	}
	if lastCFWriteAuth != "Bearer "+cf2Token {
		t.Fatalf("expected cf-two.example record write to use cfAcc2 token, got %q", lastCFWriteAuth)
	}
	var cf2Mut protocol.DNSRecordMutationResponse
	_ = json.Unmarshal(createCF2Rec.Body.Bytes(), &cf2Mut)

	delCF2Rec := doJSONReq(t, srv, http.MethodDelete, "/api/v1/domains/"+domCF2.ID+"/records/"+cf2Mut.Record.ID, protocol.DeleteDNSRecordRequest{
		ViaConfirmation: true,
	}, nil)
	if delCF2Rec.Code != http.StatusOK {
		t.Fatalf("delete record on cf-two.example failed: %d %s", delCF2Rec.Code, delCF2Rec.Body.String())
	}

	createAli2Rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/"+domAli2.ID+"/records", protocol.UpsertDNSRecordRequest{
		RR: "sub", Type: "A", Content: "4.4.4.9", TTL: 600, ViaConfirmation: true,
	}, nil)
	if createAli2Rec.Code != http.StatusCreated || lastAliWriteAK != ali2AK {
		t.Fatalf("expected ali-two.cn record write to use aliAcc2 AK (%q), got code=%d ak=%q body=%s", ali2AK, createAli2Rec.Code, lastAliWriteAK, createAli2Rec.Body.String())
	}

	// 6. Disabling cfAcc2 blocks record writes on cf-two.example (400), while re-enabling restores access.
	disAcc := false
	doJSONReq(t, srv, http.MethodPut, "/api/v1/domains/accounts/"+cfAcc2.ID, protocol.UpsertDNSProviderAccountRequest{
		Name:    "CF 副号（已重命名）",
		Enabled: &disAcc,
	}, nil)
	blockedWrite := doJSONReq(t, srv, http.MethodPost, "/api/v1/domains/"+domCF2.ID+"/records", protocol.UpsertDNSRecordRequest{
		RR: "blocked", Type: "A", Content: "2.2.2.8", TTL: 300, ViaConfirmation: true,
	}, nil)
	if blockedWrite.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 writing record on disabled account, got %d: %s", blockedWrite.Code, blockedWrite.Body.String())
	}

	// 7. Disabling `domains` plugin blocks ALL 5 /domains/accounts* endpoints with 403 plugin_disabled while preserving accounts!
	disPlugin := false
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/domains", protocol.PatchPluginRequest{Enabled: &disPlugin}, nil)
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/domains/accounts"},
		{http.MethodPost, "/api/v1/domains/accounts"},
		{http.MethodPut, "/api/v1/domains/accounts/" + cfAcc1.ID},
		{http.MethodDelete, "/api/v1/domains/accounts/" + cfAcc1.ID},
		{http.MethodPost, "/api/v1/domains/accounts/" + cfAcc1.ID + "/test"},
	} {
		rec := doJSONReq(t, srv, tc.method, tc.path, map[string]any{}, nil)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"plugin_disabled"`) {
			t.Fatalf("expected 403 plugin_disabled for %s %s, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	if accs, _, err := store.ListDNSProviderAccounts(context.Background()); err != nil || len(accs) != 4 {
		t.Fatalf("disabling domains plugin must NEVER delete saved DNS accounts, got %d err=%v", len(accs), err)
	}

	// 8. Verify zero raw secrets in ALL audit logs!
	audits, _ := store.ListAuditLogs(context.Background(), "", 200)
	auditJSON, _ := json.Marshal(audits)
	for _, secret := range []string{legacyAliSK, cf1Token, cf2Token, ali1SK, ali2SK} {
		if strings.Contains(string(auditJSON), secret) {
			t.Fatalf("SECURITY VIOLATION: raw secret leaked in audit_logs!")
		}
	}
}
