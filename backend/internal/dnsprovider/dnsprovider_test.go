package dnsprovider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHelpers_ComputeRRAndBuildFQDN(t *testing.T) {
	if got := ComputeRR("example.com", "example.com"); got != "@" {
		t.Fatalf("apex ComputeRR: got %q", got)
	}
	if got := ComputeRR("api.example.com.", "example.com"); got != "api" {
		t.Fatalf("sub ComputeRR: got %q", got)
	}
	if got := ComputeRR("*.sub.example.com", "example.com"); got != "*.sub" {
		t.Fatalf("wildcard ComputeRR: got %q", got)
	}
	if got := BuildFQDN("@", "example.com"); got != "example.com" {
		t.Fatalf("apex BuildFQDN: got %q", got)
	}
	if got := BuildFQDN("api", "example.com"); got != "api.example.com" {
		t.Fatalf("sub BuildFQDN: got %q", got)
	}
	if got := BuildFQDN("api.example.com", "example.com"); got != "api.example.com" {
		t.Fatalf("full BuildFQDN: got %q", got)
	}
}

func TestCloudflareClient_VerifyListZonesDNSSECRegistrarRecordsCRUDAndZeroTokenLeak(t *testing.T) {
	const secretToken = "cf_SUPER_SECRET_BEARER_TOKEN_987654321"
	var lastMethod, lastPath string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secretToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error with ` + secretToken + `"}]}`))
			return
		}
		lastMethod = r.Method
		lastPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zones" && r.URL.Query().Get("per_page") == "1":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"z1","name":"example.org"}],"result_info":{"page":1,"per_page":1,"count":1,"total_count":2,"total_pages":2}}`))

		case r.Method == http.MethodGet && r.URL.Path == "/zones" && r.URL.Query().Get("page") == "1":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"z1","name":"example.org","status":"active","name_servers":["ns1.cf.com","ns2.cf.com"],"account":{"id":"acc1"}}],"result_info":{"page":1,"per_page":50,"count":1,"total_count":2,"total_pages":2}}`))

		case r.Method == http.MethodGet && r.URL.Path == "/zones" && r.URL.Query().Get("page") == "2":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"z2","name":"external.org","status":"pending","name_servers":["ns1.cf.com"],"account":{"id":"acc1"}}],"result_info":{"page":2,"per_page":50,"count":1,"total_count":2,"total_pages":2}}`))

		case r.Method == http.MethodGet && r.URL.Path == "/zones/z1/dnssec":
			_, _ = w.Write([]byte(`{"success":true,"result":{"status":"active"}}`))

		case r.Method == http.MethodGet && r.URL.Path == "/zones/z2/dnssec":
			_, _ = w.Write([]byte(`{"success":true,"result":{"status":"disabled"}}`))

		case r.Method == http.MethodGet && r.URL.Path == "/accounts/acc1/registrar/domains/example.org":
			_, _ = w.Write([]byte(`{"success":true,"result":{"created_at":"2024-01-15T00:00:00Z","expires_at":"2027-01-15T00:00:00Z","auto_renew":true}}`))

		case r.Method == http.MethodGet && r.URL.Path == "/accounts/acc1/registrar/domains/external.org":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Registrar scope not granted"}]}`))

		case r.Method == http.MethodGet && r.URL.Path == "/zones/z1/dns_records" && r.URL.Query().Get("page") == "1":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"r1","type":"A","name":"example.org","content":"203.0.113.10","ttl":1,"proxied":true,"comment":"apex","modified_on":"2026-12-01T10:00:00Z"}],"result_info":{"page":1,"per_page":100,"count":1,"total_count":2,"total_pages":2}}`))

		case r.Method == http.MethodGet && r.URL.Path == "/zones/z1/dns_records" && r.URL.Query().Get("page") == "2":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"r2","type":"A","name":"media.example.org","content":"203.0.113.10","ttl":300,"proxied":false,"modified_on":"2026-12-01T11:00:00Z"}],"result_info":{"page":2,"per_page":100,"count":1,"total_count":2,"total_pages":2}}`))

		case r.Method == http.MethodPost && r.URL.Path == "/zones/z1/dns_records":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["name"] != "api.example.org" || body["type"] != "A" {
				t.Errorf("unexpected create body: %+v", body)
			}
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"r3","type":"A","name":"api.example.org","content":"1.2.3.4","ttl":1,"proxied":true,"comment":"edge"}}`))

		case r.Method == http.MethodPatch && r.URL.Path == "/zones/z1/dns_records/r3":
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"r3","type":"A","name":"api.example.org","content":"5.6.7.8","ttl":300,"proxied":false,"comment":"updated"}}`))

		case r.Method == http.MethodDelete && r.URL.Path == "/zones/z1/dns_records/r3":
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"r3"}}`))

		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":404,"message":"not found"}]}`))
		}
	}))
	defer ts.Close()

	client, err := NewCloudflareClient(secretToken)
	if err != nil {
		t.Fatalf("NewCloudflareClient: %v", err)
	}
	client.BaseURL = ts.URL

	// 1. VerifyCredentials
	vr := client.VerifyCredentials(context.Background())
	if !vr.OK || vr.ZoneCount != 2 {
		t.Fatalf("unexpected verify result: %+v", vr)
	}

	// 2. Paginated ListZones + DNSSEC + Registrar enrichment vs 403 graceful fallback
	zonesRes, err := client.ListZones(context.Background())
	if err != nil {
		t.Fatalf("ListZones: %v", err)
	}
	if len(zonesRes.Zones) != 2 || len(zonesRes.Warnings) != 0 {
		t.Fatalf("expected 2 zones and 0 warnings (403 registrar silently falls back), got zones=%d warnings=%v", len(zonesRes.Zones), zonesRes.Warnings)
	}
	z1, z2 := zonesRes.Zones[0], zonesRes.Zones[1]
	if z1.Registrar != "Cloudflare Registrar" || z1.ExpiresAt == nil || z1.ExpiresAt.Year() != 2027 || z1.AutoRenew == nil || !*z1.AutoRenew || z1.DNSSEC == nil || !*z1.DNSSEC {
		t.Fatalf("unexpected z1 enrichment: %+v", z1)
	}
	if z2.Registrar != "Cloudflare DNS" || z2.ExpiresAt != nil || z2.DNSSEC == nil || *z2.DNSSEC {
		t.Fatalf("unexpected z2 fallback: %+v", z2)
	}

	// 3. Paginated ListRecords
	recs, err := client.ListRecords(context.Background(), "z1", "example.org")
	if err != nil || len(recs) != 2 {
		t.Fatalf("expected 2 paginated records, got %d err=%v", len(recs), err)
	}
	if recs[0].RR != "@" || recs[0].Proxied == nil || !*recs[0].Proxied {
		t.Fatalf("unexpected apex record: %+v", recs[0])
	}
	if recs[1].RR != "media" || recs[1].FQDN != "media.example.org" {
		t.Fatalf("unexpected sub record: %+v", recs[1])
	}

	// 4. Create / Update / Delete CRUD
	created, err := client.CreateRecord(context.Background(), UpsertRecordInput{
		ZoneID:  "z1",
		Domain:  "example.org",
		RR:      "api",
		Type:    "A",
		Content: "1.2.3.4",
		Proxied: boolPtr(true),
		Remark:  "edge",
	})
	if err != nil || created.ProviderRecordID != "r3" || created.RR != "api" {
		t.Fatalf("CreateRecord failed: %+v err=%v", created, err)
	}
	updated, err := client.UpdateRecord(context.Background(), "z1", "example.org", "r3", UpsertRecordInput{
		RR:      "api",
		Type:    "A",
		Content: "5.6.7.8",
		TTL:     300,
		Proxied: boolPtr(false),
		Remark:  "updated",
	})
	if err != nil || updated.Content != "5.6.7.8" || lastMethod != http.MethodPatch {
		t.Fatalf("UpdateRecord failed: %+v method=%s err=%v", updated, lastMethod, err)
	}
	if err := client.DeleteRecord(context.Background(), "z1", "example.org", "r3"); err != nil || lastMethod != http.MethodDelete || lastPath != "/zones/z1/dns_records/r3" {
		t.Fatalf("DeleteRecord failed: method=%s path=%s err=%v", lastMethod, lastPath, err)
	}

	// 5. Security invariant: raw token NEVER leaks in error messages even if upstream echoes it.
	badClient, _ := NewCloudflareClient("wrong-token")
	badClient.BaseURL = ts.URL
	// Override server to echo wrong-token in error message
	echoTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":9109,"message":"Invalid token wrong-token"}]}`))
	}))
	defer echoTS.Close()
	badClient.BaseURL = echoTS.URL
	badVR := badClient.VerifyCredentials(context.Background())
	if badVR.OK || strings.Contains(badVR.Message, "wrong-token") {
		t.Fatalf("SECURITY VIOLATION: cloudflare token leaked in error: %+v", badVR)
	}
}

func TestAliyunRPCSignatureVector(t *testing.T) {
	// Official Aliyun RPC Signature 1.0 reference test vector (Alidns DescribeDomains).
	params := map[string]string{
		"Format":           "XML",
		"AccessKeyId":      "testid",
		"Action":           "DescribeDomainRecords",
		"SignatureMethod":  "HMAC-SHA1",
		"DomainName":       "example.com",
		"SignatureNonce":   "f59ed6a9-83fc-473b-9cc6-99c95df3856e",
		"SignatureVersion": "1.0",
		"Version":          "2015-01-09",
		"Timestamp":        "2016-03-24T16:41:54Z",
	}
	sig, canonical := SignAliyunRPC("GET", params, "testsecret")
	wantCanonical := "AccessKeyId=testid&Action=DescribeDomainRecords&DomainName=example.com&Format=XML&SignatureMethod=HMAC-SHA1&SignatureNonce=f59ed6a9-83fc-473b-9cc6-99c95df3856e&SignatureVersion=1.0&Timestamp=2016-03-24T16%3A41%3A54Z&Version=2015-01-09"
	if canonical != wantCanonical {
		t.Fatalf("canonical query mismatch:\ngot:  %s\nwant: %s", canonical, wantCanonical)
	}
	const wantSig = "uRpHwaSEt3J+6KQD//svCh/x+pI="
	if sig != wantSig {
		t.Fatalf("HMAC-SHA1 signature mismatch: got %q want %q", sig, wantSig)
	}
	// Verify RFC 3986 special encodings (+ -> %20, * -> %2A, ~ stays ~).
	if got := AliyunPercentEncode("a b*c~d"); got != "a%20b%2Ac~d" {
		t.Fatalf("AliyunPercentEncode mismatch: got %q", got)
	}
}

func TestAliyunClient_VerifyListZonesExpiryEnrichmentRAMFallbackCRUDAndZeroSecretLeak(t *testing.T) {
	const ak = "LTAI5tTestAccessKeyId"
	const sk = "SUPER_SECRET_ALIYUN_KEY_998877"

	domainAPIForbidden := false
	var lastAction string

	dnsTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		// Verify signature on every request against sk!
		gotSig := q.Get("Signature")
		params := make(map[string]string, len(q))
		for k := range q {
			if k != "Signature" {
				params[k] = q.Get(k)
			}
		}
		wantSig, _ := SignAliyunRPC(http.MethodGet, params, sk)
		if gotSig != wantSig {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"Code":"SignatureDoesNotMatch","Message":"bad sig"}`))
			return
		}

		lastAction = q.Get("Action")
		w.Header().Set("Content-Type", "application/json")
		switch lastAction {
		case "DescribeDomains":
			if q.Get("PageSize") == "1" {
				_, _ = w.Write([]byte(`{"TotalCount":2,"PageNumber":1,"PageSize":1,"Domains":{"Domain":[{"DomainId":"d1","DomainName":"example.net","AliDomain":true}]}}`))
				return
			}
			_, _ = w.Write([]byte(`{"TotalCount":2,"PageNumber":1,"PageSize":100,"Domains":{"Domain":[
				{"DomainId":"d1","DomainName":"example.net","AliDomain":true,"DnsServers":{"DnsServer":["dns1.hichina.com","dns2.hichina.com"]}},
				{"DomainId":"d2","DomainName":"other.cn","AliDomain":false,"DnsServers":{"DnsServer":["dns1.hichina.com"]}}
			]}}`))

		case "DescribeDomainRecords":
			_, _ = w.Write([]byte(`{"TotalCount":2,"PageNumber":1,"PageSize":100,"DomainRecords":{"Record":[
				{"RecordId":"ar1","DomainName":"example.net","RR":"api","Type":"A","Value":"203.0.113.10","TTL":600,"Line":"default","Status":"ENABLE","Remark":"主入口","UpdateTimestamp":1764580000000},
				{"RecordId":"ar2","DomainName":"example.net","RR":"@","Type":"MX","Value":"mx.example.com","TTL":600,"Priority":10,"Line":"default","Status":"DISABLE"}
			]}}`))

		case "AddDomainRecord":
			if q.Get("TTL") == "60" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"Code":"InvalidTTL","Message":"TTL must be >= 600 on free plan"}`))
				return
			}
			_, _ = w.Write([]byte(`{"RecordId":"ar3"}`))

		case "UpdateDomainRecord", "UpdateDomainRecordRemark", "DeleteDomainRecord":
			_, _ = w.Write([]byte(`{"RecordId":"ar3"}`))

		default:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"Code":"InvalidAction","Message":"unknown action"}`))
		}
	}))
	defer dnsTS.Close()

	domainTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if domainAPIForbidden {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"Code":"NoPermission","Message":"RAM user has no permission ` + sk + `"}`))
			return
		}
		_, _ = w.Write([]byte(`{"TotalItemNum":1,"CurrentPageNum":1,"TotalPageNum":1,"Data":{"Domain":[
			{"DomainName":"example.net","DomainStatus":"3","RegistrationDate":"2023-05-01 00:00:00","ExpirationDate":"2028-05-01 00:00:00"}
		]}}`))
	}))
	defer domainTS.Close()

	client, err := NewAliyunClient(ak, sk)
	if err != nil {
		t.Fatalf("NewAliyunClient: %v", err)
	}
	client.DNSBaseURL = dnsTS.URL
	client.DomainBaseURL = domainTS.URL
	client.Clock = func() time.Time { return time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC) }
	client.Nonce = func() string { return "fixed-test-nonce" }

	// 1. VerifyCredentials with Domain API authorized
	vr := client.VerifyCredentials(context.Background())
	if !vr.OK || vr.ZoneCount != 2 || !vr.DomainAPIOK {
		t.Fatalf("unexpected aliyun verify: %+v", vr)
	}

	// 2. ListZones enriches matching domain expiry from Domain API
	res, err := client.ListZones(context.Background())
	if err != nil || len(res.Zones) != 2 || len(res.Warnings) != 0 {
		t.Fatalf("ListZones failed: zones=%d warnings=%v err=%v", len(res.Zones), res.Warnings, err)
	}
	if res.Zones[0].Registrar != "阿里云（万网）" || res.Zones[0].ExpiresAt == nil || res.Zones[0].ExpiresAt.Year() != 2028 {
		t.Fatalf("expected enriched expiry 2028 on example.net, got %+v", res.Zones[0])
	}
	if res.Zones[1].ExpiresAt != nil || res.Zones[1].Registrar != "阿里云 DNS" {
		t.Fatalf("expected nil expiry on non-registrar other.cn, got %+v", res.Zones[1])
	}

	// 3. RAM Forbidden on Domain API -> graceful warning, still returns all DNS zones, ZERO secret leak!
	domainAPIForbidden = true
	resNoDom, err := client.ListZones(context.Background())
	if err != nil || len(resNoDom.Zones) != 2 || len(resNoDom.Warnings) != 1 {
		t.Fatalf("expected graceful fallback on Domain API 403, got zones=%d warnings=%v err=%v", len(resNoDom.Zones), resNoDom.Warnings, err)
	}
	if strings.Contains(resNoDom.Warnings[0], sk) {
		t.Fatalf("SECURITY VIOLATION: aliyun secret leaked in warning: %q", resNoDom.Warnings[0])
	}

	// 4. ListRecords
	recs, err := client.ListRecords(context.Background(), "d1", "example.net")
	if err != nil || len(recs) != 2 {
		t.Fatalf("ListRecords failed: len=%d err=%v", len(recs), err)
	}
	if recs[0].FQDN != "api.example.net" || recs[0].Remark != "主入口" || recs[0].Status != "active" {
		t.Fatalf("unexpected record[0]: %+v", recs[0])
	}
	if recs[1].RR != "@" || recs[1].Status != "paused" || recs[1].Priority == nil || *recs[1].Priority != 10 {
		t.Fatalf("unexpected record[1]: %+v", recs[1])
	}

	// 5. CRUD + clean Aliyun TTL error propagation
	if _, err := client.CreateRecord(context.Background(), UpsertRecordInput{
		ZoneID: "d1", Domain: "example.net", RR: "test", Type: "A", Content: "1.2.3.4", TTL: 60,
	}); err == nil || !strings.Contains(err.Error(), "InvalidTTL") {
		t.Fatalf("expected InvalidTTL error from Aliyun, got %v", err)
	}

	created, err := client.CreateRecord(context.Background(), UpsertRecordInput{
		ZoneID: "d1", Domain: "example.net", RR: "api", Type: "A", Content: "1.2.3.4", TTL: 600, Remark: "edge",
	})
	if err != nil || created.ProviderRecordID != "ar3" || created.FQDN != "api.example.net" {
		t.Fatalf("CreateRecord failed: %+v err=%v", created, err)
	}
	if _, err := client.UpdateRecord(context.Background(), "d1", "example.net", "ar3", UpsertRecordInput{
		RR: "api", Type: "A", Content: "5.6.7.8", TTL: 600,
	}); err != nil {
		t.Fatalf("UpdateRecord failed: %v", err)
	}
	if err := client.DeleteRecord(context.Background(), "d1", "example.net", "ar3"); err != nil || lastAction != "DeleteDomainRecord" {
		t.Fatalf("DeleteRecord failed: lastAction=%s err=%v", lastAction, err)
	}
}
