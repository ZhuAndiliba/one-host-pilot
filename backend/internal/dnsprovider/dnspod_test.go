package dnsprovider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDNSPodClient_VerifyCredentialsAndZeroSecretLeak(t *testing.T) {
	const (
		tokenID = "123456"
		token   = "SUPER_SECRET_DNSPOD_TOKEN_887766"
	)

	mode := "ok"
	var gotUserAgent, gotLoginToken, gotFormat string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if err := r.ParseForm(); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gotUserAgent = r.Header.Get("User-Agent")
		gotLoginToken = r.PostForm.Get("login_token")
		gotFormat = r.PostForm.Get("format")

		w.Header().Set("Content-Type", "application/json")
		switch mode {
		case "ok":
			if gotLoginToken != tokenID+","+token {
				_, _ = w.Write([]byte(`{"status":{"code":"-1","message":"login failed"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":{"code":"1","message":"Action completed successful"},"info":{"domain_total":2,"all_total":2},"domains":[{"id":2001,"name":"legacy.cn","status":"enable"}]}`))
		case "empty":
			_, _ = w.Write([]byte(`{"status":{"code":"9","message":"没有任何域名"}}`))
		case "auth_error":
			_, _ = w.Write([]byte(`{"status":{"code":"-1","message":"invalid login_token ` + tokenID + `,` + token + `"}}`))
		}
	}))
	defer ts.Close()

	if _, err := NewDNSPodClient("", token); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty tokenID, got %v", err)
	}
	if _, err := NewDNSPodClient(tokenID, ""); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty token, got %v", err)
	}

	client, err := NewDNSPodClient(tokenID, token)
	if err != nil {
		t.Fatalf("NewDNSPodClient: %v", err)
	}
	client.BaseURL = ts.URL

	if client.Kind() != ProviderDNSPod {
		t.Fatalf("Kind() = %q, want %q", client.Kind(), ProviderDNSPod)
	}

	// 1. Valid credentials
	vr := client.VerifyCredentials(context.Background())
	if !vr.OK || vr.ZoneCount != 2 {
		t.Fatalf("expected OK verify with ZoneCount=2, got %+v", vr)
	}
	if gotFormat != "json" || gotLoginToken != tokenID+","+token || !strings.Contains(gotUserAgent, "OneHostPilot") {
		t.Fatalf("unexpected DNSPod form/UA: format=%q ua=%q", gotFormat, gotUserAgent)
	}

	// 2. Empty account (status.code == "9") still verifies OK with 0 zones
	mode = "empty"
	vrEmpty := client.VerifyCredentials(context.Background())
	if !vrEmpty.OK || vrEmpty.ZoneCount != 0 {
		t.Fatalf("expected OK verify with ZoneCount=0 on code 9, got %+v", vrEmpty)
	}

	// 3. Invalid token MUST NOT leak raw token or tokenID in error message
	mode = "auth_error"
	vrBad := client.VerifyCredentials(context.Background())
	if vrBad.OK || strings.Contains(vrBad.Message, token) || strings.Contains(vrBad.Message, tokenID) {
		t.Fatalf("SECURITY VIOLATION or unexpected verify result: %+v", vrBad)
	}
}

func TestDNSPodClient_ListZonesPaginationNSInfoMissingFieldsAndEmpty(t *testing.T) {
	const (
		tokenID = "654321"
		token   = "DNSPodZonesSecret"
	)

	emptyMode := false
	var offsets []string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/Domain.List":
			offsets = append(offsets, r.PostForm.Get("offset"))
			if emptyMode {
				_, _ = w.Write([]byte(`{"status":{"code":"9","message":"no domains"}}`))
				return
			}
			if r.PostForm.Get("offset") == "0" {
				// Numeric ID & domain_total, no NS inline -> enriched via Domain.Info
				_, _ = w.Write([]byte(`{"status":{"code":"1","message":"ok"},"info":{"domain_total":2},"domains":[{"id":3001,"name":"Legacy-One.CN","status":"enable"}]}`))
				return
			}
			// String ID & domain_total, inline effective_dns
			_, _ = w.Write([]byte(`{"status":{"code":"1","message":"ok"},"info":{"domain_total":"2"},"domains":[{"id":"3002","name":"legacy-two.cn","status":"pause","effective_dns":["ns3.dnsv3.com","ns4.dnsv3.com"]}]}`))

		case "/Domain.Info":
			if r.PostForm.Get("domain_id") == "3001" {
				_, _ = w.Write([]byte(`{"status":{"code":"1","message":"ok"},"domain":{"id":"3001","name":"legacy-one.cn","dnspod_ns":["f1g1ns1.dnspod.net","f1g1ns2.dnspod.net"]}}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":{"code":"6","message":"not found"}}`))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client, err := NewDNSPodClient(tokenID, token)
	if err != nil {
		t.Fatalf("NewDNSPodClient: %v", err)
	}
	client.BaseURL = ts.URL

	res, err := client.ListZones(context.Background())
	if err != nil {
		t.Fatalf("ListZones: %v", err)
	}
	if len(res.Zones) != 2 {
		t.Fatalf("expected 2 zones across pages, got %d (offsets=%v)", len(res.Zones), offsets)
	}
	if len(offsets) != 2 || offsets[0] != "0" || offsets[1] != "1" {
		t.Fatalf("expected paginated offsets [0, 1], got %v", offsets)
	}
	z0 := res.Zones[0]
	if z0.Provider != ProviderDNSPod || z0.ZoneID != "3001" || z0.Domain != "legacy-one.cn" || z0.Status != "active" || len(z0.Nameservers) != 2 || z0.Nameservers[0] != "f1g1ns1.dnspod.net" {
		t.Fatalf("unexpected z0: %+v", z0)
	}
	// Honest missing data: registration/expiry/autoRenew/dnssec MUST remain nil!
	if z0.RegisteredAt != nil || z0.ExpiresAt != nil || z0.AutoRenew != nil || z0.DNSSEC != nil {
		t.Fatalf("missing fields must remain nil, got %+v", z0)
	}
	z1 := res.Zones[1]
	if z1.ZoneID != "3002" || z1.Domain != "legacy-two.cn" || z1.Status != "paused" || len(z1.Nameservers) != 2 {
		t.Fatalf("unexpected z1: %+v", z1)
	}

	emptyMode = true
	emptyRes, err := client.ListZones(context.Background())
	if err != nil || len(emptyRes.Zones) != 0 {
		t.Fatalf("expected empty zones on code 9 without error, got %+v err=%v", emptyRes, err)
	}
}

func TestDNSPodClient_RecordsPaginationCRUDTXTAndErrors(t *testing.T) {
	var _ Provider = (*DNSPodClient)(nil)

	const (
		tokenID = "778899"
		token   = "SUPER_SECRET_DNSPOD_REC_TOKEN"
	)

	var (
		lastPath     string
		createForm   map[string]string
		modifyForm   map[string]string
		deleteForm   map[string]string
		remarkCalled     bool
		lastRemarkValue  string
		emptyRecords     bool
	)

	copyForm := func(r *http.Request) map[string]string {
		out := make(map[string]string, len(r.PostForm))
		for k := range r.PostForm {
			out[k] = r.PostForm.Get(k)
		}
		return out
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		lastPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")

		switch lastPath {
		case "/Record.List":
			if emptyRecords {
				_, _ = w.Write([]byte(`{"status":{"code":"10","message":"记录列表为空"}}`))
				return
			}
			if r.PostForm.Get("offset") == "0" {
				_, _ = w.Write([]byte(`{"status":{"code":"1","message":"ok"},"info":{"record_total":"2"},"records":[{"id":"8001","name":"api","type":"A","value":"198.51.100.10","ttl":"600","mx":"0","line":"默认","enabled":"1","remark":"主站","updated_on":"2026-12-01 09:00:00"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":{"code":"1","message":"ok"},"info":{"record_total":2},"records":[{"id":8002,"name":"@","type":"MX","value":"mx.legacy.cn","ttl":600,"mx":10,"line":"默认","enabled":"0","remark":"","updated_on":"2026-12-01 09:30:00"}]}`))

		case "/Record.Create":
			createForm = copyForm(r)
			if r.PostForm.Get("ttl") == "10" {
				_, _ = w.Write([]byte(`{"status":{"code":"26","message":"TTL too small for ` + token + `"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":{"code":"1","message":"ok"},"record":{"id":"8003","name":"_acme-challenge","status":"enable"}}`))

		case "/Record.Modify":
			modifyForm = copyForm(r)
			_, _ = w.Write([]byte(`{"status":{"code":"1","message":"ok"},"record":{"id":8003,"name":"_acme-challenge","value":"updated-txt","status":"enable"}}`))

		case "/Record.Remark":
			remarkCalled = true
			lastRemarkValue = r.PostForm.Get("remark")
			_, _ = w.Write([]byte(`{"status":{"code":"1","message":"ok"}}`))

		case "/Record.Remove":
			deleteForm = copyForm(r)
			_, _ = w.Write([]byte(`{"status":{"code":"1","message":"ok"}}`))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client, err := NewDNSPodClient(tokenID, token)
	if err != nil {
		t.Fatalf("NewDNSPodClient: %v", err)
	}
	client.BaseURL = ts.URL

	// 1. Paginated ListRecords
	recs, err := client.ListRecords(context.Background(), "3001", "legacy.cn")
	if err != nil || len(recs) != 2 {
		t.Fatalf("ListRecords failed: len=%d err=%v", len(recs), err)
	}
	if recs[0].ProviderRecordID != "8001" || recs[0].FQDN != "api.legacy.cn" || recs[0].Status != "active" || recs[0].Remark != "主站" || recs[0].UpdatedAt == nil {
		t.Fatalf("unexpected recs[0]: %+v", recs[0])
	}
	if recs[1].ProviderRecordID != "8002" || recs[1].RR != "@" || recs[1].Status != "paused" || recs[1].Priority == nil || *recs[1].Priority != 10 {
		t.Fatalf("unexpected recs[1]: %+v", recs[1])
	}

	// 2. Empty record list (code 10) returns empty slice, nil err
	emptyRecords = true
	noRecs, err := client.ListRecords(context.Background(), "3001", "legacy.cn")
	if err != nil || len(noRecs) != 0 {
		t.Fatalf("expected empty records on code 10 without error, got %+v err=%v", noRecs, err)
	}
	emptyRecords = false

	// 3. Upstream error + secret redaction
	_, err = client.CreateRecord(context.Background(), UpsertRecordInput{
		ZoneID: "3001", Domain: "legacy.cn", RR: "bad", Type: "A", Content: "1.2.3.4", TTL: 10,
	})
	if !errors.Is(err, ErrProviderAPI) || !strings.Contains(err.Error(), "code 26") || strings.Contains(err.Error(), token) {
		t.Fatalf("unexpected TTL error or token leak: %v", err)
	}

	// 4. CreateRecord TXT (_acme-challenge) with "default" -> "默认" and remark
	created, err := client.CreateRecord(context.Background(), UpsertRecordInput{
		ZoneID:  "3001",
		Domain:  "legacy.cn",
		RR:      "_acme-challenge",
		Type:    "TXT",
		Content: "dns01-challenge-token",
		TTL:     600,
		Line:    "default",
		Remark:  "acme",
	})
	if err != nil {
		t.Fatalf("CreateRecord TXT failed: %v", err)
	}
	if created.ProviderRecordID != "8003" || created.FQDN != "_acme-challenge.legacy.cn" || created.Line != "默认" || !remarkCalled {
		t.Fatalf("unexpected created TXT record: %+v remarkCalled=%v", created, remarkCalled)
	}
	if createForm["domain_id"] != "3001" || createForm["sub_domain"] != "_acme-challenge" || createForm["record_type"] != "TXT" || createForm["record_line"] != "默认" || createForm["value"] != "dns01-challenge-token" {
		t.Fatalf("unexpected Record.Create form: %+v", createForm)
	}

	// 5. UpdateRecord with empty Remark clears remark via Record.Remark
	remarkCalled = false
	updated, err := client.UpdateRecord(context.Background(), "3001", "legacy.cn", "8003", UpsertRecordInput{
		RR:      "_acme-challenge",
		Type:    "TXT",
		Content: "updated-txt",
		TTL:     600,
		Remark:  "",
	})
	if err != nil {
		t.Fatalf("UpdateRecord failed: %v", err)
	}
	if updated.ProviderRecordID != "8003" || updated.Content != "updated-txt" || modifyForm["record_id"] != "8003" || !remarkCalled || lastRemarkValue != "" {
		t.Fatalf("unexpected UpdateRecord result: %+v form=%+v remarkCalled=%v lastRemark=%q", updated, modifyForm, remarkCalled, lastRemarkValue)
	}

	// 5b. Non-MX record (SRV) with Priority MUST NOT send mx parameter
	if _, err := client.CreateRecord(context.Background(), UpsertRecordInput{
		ZoneID:   "3001",
		Domain:   "legacy.cn",
		RR:       "_sip._tcp",
		Type:     "SRV",
		Content:  "10 60 5060 sip.legacy.cn",
		TTL:      600,
		Priority: intPtr(10),
	}); err != nil {
		t.Fatalf("CreateRecord SRV failed: %v", err)
	}
	if _, hasMX := createForm["mx"]; hasMX {
		t.Fatalf("SRV record must NOT send mx parameter, got %+v", createForm)
	}

	// 6. DeleteRecord
	if err := client.DeleteRecord(context.Background(), "3001", "legacy.cn", "8003"); err != nil {
		t.Fatalf("DeleteRecord failed: %v", err)
	}
	if lastPath != "/Record.Remove" || deleteForm["record_id"] != "8003" || deleteForm["domain_id"] != "3001" {
		t.Fatalf("unexpected DeleteRecord: path=%q form=%+v", lastPath, deleteForm)
	}
}
