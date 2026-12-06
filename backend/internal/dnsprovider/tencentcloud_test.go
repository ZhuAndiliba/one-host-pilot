package dnsprovider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTencentCloudTC3SignatureVector(t *testing.T) {
	// Independent TC3-HMAC-SHA256 reference test vector for dnspod/DescribeDomainList.
	auth, sig := SignTencentCloudTC3(
		"test-secret-id",
		"test-secret-key",
		"dnspod",
		"dnspod.tencentcloudapi.com",
		"DescribeDomainList",
		"application/json; charset=utf-8",
		[]byte(`{"Limit":1,"Offset":0}`),
		1551113065,
	)
	const wantSig = "f38e722310a01ecafc7dea9bf02726d341c83968b2a68c0c660d51de9e279392"
	if sig != wantSig {
		t.Fatalf("TC3 signature mismatch:\ngot:  %s\nwant: %s", sig, wantSig)
	}
	const wantAuth = "TC3-HMAC-SHA256 Credential=test-secret-id/2019-02-25/dnspod/tc3_request, SignedHeaders=content-type;host;x-tc-action, Signature=f38e722310a01ecafc7dea9bf02726d341c83968b2a68c0c660d51de9e279392"
	if auth != wantAuth {
		t.Fatalf("TC3 Authorization mismatch:\ngot:  %s\nwant: %s", auth, wantAuth)
	}
}

func TestTencentCloudClient_VerifyCredentialsAndZeroSecretLeak(t *testing.T) {
	const (
		secretID  = "AKIDTestTencentSecretId12345"
		secretKey = "SUPER_SECRET_TENCENT_KEY_998877"
	)

	mode := "ok"
	var gotVersion, gotTimestamp, gotAction string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotAction = r.Header.Get("X-TC-Action")
		gotVersion = r.Header.Get("X-TC-Version")
		gotTimestamp = r.Header.Get("X-TC-Timestamp")

		w.Header().Set("Content-Type", "application/json")
		switch mode {
		case "ok":
			wantAuth, _ := SignTencentCloudTC3(
				secretID, secretKey, "dnspod", r.Host, gotAction,
				r.Header.Get("Content-Type"), body, 1764637200,
			)
			if r.Header.Get("Authorization") != wantAuth {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"AuthFailure.SignatureFailure","Message":"bad sig"},"RequestId":"req-sig"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"Response":{"DomainCountInfo":{"DomainTotal":3,"AllTotal":3},"DomainList":[{"DomainId":101,"Name":"example.cn","Status":"ENABLE","EffectiveDNS":["f1g1ns1.dnspod.net","f1g1ns2.dnspod.net"]}],"RequestId":"req-1"}}`))
		case "empty":
			_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"ResourceNotFound.NoDataOfDomain","Message":"域名列表为空"},"RequestId":"req-empty"}}`))
		case "auth_error":
			_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"AuthFailure.SecretIdNotFound","Message":"invalid id ` + secretID + ` and key ` + secretKey + `"},"RequestId":"req-err"}}`))
		}
	}))
	defer ts.Close()

	if _, err := NewTencentCloudClient("", secretKey); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty secretID, got %v", err)
	}
	if _, err := NewTencentCloudClient(secretID, ""); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty secretKey, got %v", err)
	}

	client, err := NewTencentCloudClient(secretID, secretKey)
	if err != nil {
		t.Fatalf("NewTencentCloudClient: %v", err)
	}
	client.BaseURL = ts.URL
	client.Clock = func() time.Time { return time.Unix(1764637200, 0).UTC() }

	if client.Kind() != ProviderTencentCloud {
		t.Fatalf("Kind() = %q, want %q", client.Kind(), ProviderTencentCloud)
	}

	// 1. Valid credentials with domains
	vr := client.VerifyCredentials(context.Background())
	if !vr.OK || vr.ZoneCount != 3 {
		t.Fatalf("expected OK verify with ZoneCount=3, got %+v", vr)
	}
	if gotAction != "DescribeDomainList" || gotVersion != "2021-03-23" || gotTimestamp != "1764637200" {
		t.Fatalf("unexpected TC3 headers: action=%q version=%q ts=%q", gotAction, gotVersion, gotTimestamp)
	}

	// 2. Valid credentials with 0 domains (ResourceNotFound.NoDataOfDomain)
	mode = "empty"
	vrEmpty := client.VerifyCredentials(context.Background())
	if !vrEmpty.OK || vrEmpty.ZoneCount != 0 {
		t.Fatalf("expected OK verify with ZoneCount=0 on NoDataOfDomain, got %+v", vrEmpty)
	}

	// 3. Invalid credentials MUST NOT leak SecretId or SecretKey even if echoed in error message
	mode = "auth_error"
	vrBad := client.VerifyCredentials(context.Background())
	if vrBad.OK || strings.Contains(vrBad.Message, secretKey) || strings.Contains(vrBad.Message, secretID) || !strings.Contains(vrBad.Message, "AuthFailure.SecretIdNotFound") {
		t.Fatalf("unexpected bad verify or secret leak: %+v", vrBad)
	}

	// Keep json import used in later slices
	_ = json.Valid
}

func TestTencentCloudClient_ListZonesPaginationMissingFieldsAndEmpty(t *testing.T) {
	const (
		secretID  = "AKIDTestZones"
		secretKey = "SecretZonesKey"
	)

	emptyMode := false
	var offsets []int

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("X-TC-Action") != "DescribeDomainList" {
			t.Errorf("unexpected action %q", r.Header.Get("X-TC-Action"))
		}
		var req struct {
			Offset int `json:"Offset"`
			Limit  int `json:"Limit"`
		}
		_ = json.Unmarshal(body, &req)
		offsets = append(offsets, req.Offset)

		w.Header().Set("Content-Type", "application/json")
		if emptyMode {
			_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"ResourceNotFound.NoDataOfDomain","Message":"no domains"},"RequestId":"req-0"}}`))
			return
		}
		if req.Offset == 0 {
			_, _ = w.Write([]byte(`{"Response":{"DomainCountInfo":{"DomainTotal":2,"AllTotal":2},"DomainList":[{"DomainId":1001,"Name":"Alpha.CN","Status":"ENABLE","EffectiveDNS":["f1g1ns1.dnspod.net","f1g1ns2.dnspod.net"]}],"RequestId":"req-p1"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"Response":{"DomainCountInfo":{"DomainTotal":2,"AllTotal":2},"DomainList":[{"DomainId":1002,"Name":"beta.cn","Status":"PAUSE","EffectiveDNS":["ns3.dnsv5.com","ns4.dnsv5.com"]}],"RequestId":"req-p2"}}`))
	}))
	defer ts.Close()

	client, err := NewTencentCloudClient(secretID, secretKey)
	if err != nil {
		t.Fatalf("NewTencentCloudClient: %v", err)
	}
	client.BaseURL = ts.URL

	res, err := client.ListZones(context.Background())
	if err != nil {
		t.Fatalf("ListZones: %v", err)
	}
	if len(res.Zones) != 2 {
		t.Fatalf("expected 2 zones across pagination, got %d (offsets=%v)", len(res.Zones), offsets)
	}
	if len(offsets) != 2 || offsets[0] != 0 || offsets[1] != 1 {
		t.Fatalf("expected paginated offsets [0, 1], got %v", offsets)
	}
	z0 := res.Zones[0]
	if z0.Provider != ProviderTencentCloud || z0.ZoneID != "1001" || z0.Domain != "alpha.cn" || z0.Status != "active" || len(z0.Nameservers) != 2 {
		t.Fatalf("unexpected z0: %+v", z0)
	}
	// Honest missing data: registrar expiry / registeredAt / autoRenew / dnssec MUST remain nil!
	if z0.RegisteredAt != nil || z0.ExpiresAt != nil || z0.AutoRenew != nil || z0.DNSSEC != nil {
		t.Fatalf("missing fields must remain nil, got %+v", z0)
	}
	z1 := res.Zones[1]
	if z1.ZoneID != "1002" || z1.Domain != "beta.cn" || z1.Status != "paused" {
		t.Fatalf("unexpected z1: %+v", z1)
	}

	emptyMode = true
	emptyRes, err := client.ListZones(context.Background())
	if err != nil || len(emptyRes.Zones) != 0 {
		t.Fatalf("expected empty zones without error on NoDataOfDomain, got %+v err=%v", emptyRes, err)
	}
}

func TestTencentCloudClient_RecordsPaginationCRUDTXTAndErrors(t *testing.T) {
	var _ Provider = (*TencentCloudClient)(nil)

	const (
		secretID  = "AKIDTestRecords"
		secretKey = "SUPER_SECRET_REC_KEY_112233"
	)

	var (
		lastAction     string
		lastCreateBody map[string]any
		lastModifyBody map[string]any
		lastDeleteBody map[string]any
		emptyRecords   bool
	)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		lastAction = r.Header.Get("X-TC-Action")
		w.Header().Set("Content-Type", "application/json")

		var req map[string]any
		_ = json.Unmarshal(body, &req)

		switch lastAction {
		case "DescribeRecordList":
			if emptyRecords {
				_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"ResourceNotFound.NoDataOfRecord","Message":"记录列表为空"},"RequestId":"req-empty"}}`))
				return
			}
			offset := int(req["Offset"].(float64))
			if offset == 0 {
				_, _ = w.Write([]byte(`{"Response":{"RecordCountInfo":{"TotalCount":2,"ListCount":1},"RecordList":[{"RecordId":9001,"Name":"api","Type":"A","Value":"203.0.113.10","TTL":600,"MX":0,"Line":"默认","Status":"ENABLE","Remark":"主入口","UpdatedOn":"2026-12-01 10:00:00"}],"RequestId":"req-r1"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"Response":{"RecordCountInfo":{"TotalCount":2,"ListCount":1},"RecordList":[{"RecordId":9002,"Name":"@","Type":"MX","Value":"mx.example.cn","TTL":600,"MX":10,"Line":"默认","Status":"DISABLE","Remark":"","UpdatedOn":"2026-12-01 11:00:00"}],"RequestId":"req-r2"}}`))

		case "CreateRecord":
			lastCreateBody = req
			if ttl, _ := req["TTL"].(float64); ttl == 10 {
				_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"InvalidParameter.RecordTtlInvalid","Message":"TTL too small ` + secretKey + `"},"RequestId":"req-badttl"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"Response":{"RecordId":9003,"RequestId":"req-cr"}}`))

		case "ModifyRecord":
			lastModifyBody = req
			_, _ = w.Write([]byte(`{"Response":{"RecordId":9003,"RequestId":"req-mod"}}`))

		case "DeleteRecord":
			lastDeleteBody = req
			_, _ = w.Write([]byte(`{"Response":{"RequestId":"req-del"}}`))

		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer ts.Close()

	client, err := NewTencentCloudClient(secretID, secretKey)
	if err != nil {
		t.Fatalf("NewTencentCloudClient: %v", err)
	}
	client.BaseURL = ts.URL

	// 1. Paginated ListRecords
	recs, err := client.ListRecords(context.Background(), "1001", "example.cn")
	if err != nil || len(recs) != 2 {
		t.Fatalf("ListRecords failed: len=%d err=%v", len(recs), err)
	}
	if recs[0].ProviderRecordID != "9001" || recs[0].FQDN != "api.example.cn" || recs[0].Status != "active" || recs[0].Remark != "主入口" || recs[0].UpdatedAt == nil {
		t.Fatalf("unexpected recs[0]: %+v", recs[0])
	}
	if recs[1].ProviderRecordID != "9002" || recs[1].RR != "@" || recs[1].Status != "paused" || recs[1].Priority == nil || *recs[1].Priority != 10 {
		t.Fatalf("unexpected recs[1]: %+v", recs[1])
	}

	// 2. Empty record list (ResourceNotFound.NoDataOfRecord) returns empty slice, nil err
	emptyRecords = true
	noRecs, err := client.ListRecords(context.Background(), "1001", "example.cn")
	if err != nil || len(noRecs) != 0 {
		t.Fatalf("expected empty records without error, got %+v err=%v", noRecs, err)
	}
	emptyRecords = false

	// 3. Upstream error propagation + secret redaction
	_, err = client.CreateRecord(context.Background(), UpsertRecordInput{
		ZoneID: "1001", Domain: "example.cn", RR: "bad", Type: "A", Content: "1.2.3.4", TTL: 10,
	})
	if !errors.Is(err, ErrProviderAPI) || !strings.Contains(err.Error(), "InvalidParameter.RecordTtlInvalid") || strings.Contains(err.Error(), secretKey) {
		t.Fatalf("unexpected TTL error or secret leak: %v", err)
	}

	// 4. CreateRecord with TXT (_acme-challenge) and "default" line normalized to "默认"
	created, err := client.CreateRecord(context.Background(), UpsertRecordInput{
		ZoneID:  "1001",
		Domain:  "example.cn",
		RR:      "_acme-challenge.api.example.cn",
		Type:    "TXT",
		Content: "acme-validation-token-xyz",
		TTL:     600,
		Line:    "default",
		Remark:  "acme",
	})
	if err != nil {
		t.Fatalf("CreateRecord TXT failed: %v", err)
	}
	if created.ProviderRecordID != "9003" || created.RR != "_acme-challenge.api" || created.FQDN != "_acme-challenge.api.example.cn" || created.Type != "TXT" || created.Line != "默认" {
		t.Fatalf("unexpected created TXT record: %+v", created)
	}
	if lastCreateBody["SubDomain"] != "_acme-challenge.api" || lastCreateBody["RecordType"] != "TXT" || lastCreateBody["RecordLine"] != "默认" || lastCreateBody["Value"] != "acme-validation-token-xyz" {
		t.Fatalf("unexpected CreateRecord payload: %+v", lastCreateBody)
	}

	// 5. UpdateRecord (ModifyRecord) with empty Remark MUST send explicit Remark="" to allow clearing
	updated, err := client.UpdateRecord(context.Background(), "1001", "example.cn", "9003", UpsertRecordInput{
		RR:      "_acme-challenge.api",
		Type:    "TXT",
		Content: "acme-validation-token-updated",
		TTL:     600,
		Remark:  "",
	})
	if err != nil {
		t.Fatalf("UpdateRecord failed: %v", err)
	}
	if updated.ProviderRecordID != "9003" || updated.Content != "acme-validation-token-updated" || lastAction != "ModifyRecord" {
		t.Fatalf("unexpected updated record: %+v lastAction=%q", updated, lastAction)
	}
	if gotID, _ := lastModifyBody["RecordId"].(float64); gotID != 9003 {
		t.Fatalf("expected numeric RecordId=9003 in ModifyRecord payload, got %+v", lastModifyBody)
	}
	if remVal, exists := lastModifyBody["Remark"]; !exists || remVal != "" {
		t.Fatalf("expected explicit empty Remark in ModifyRecord payload to support clearing, got %+v", lastModifyBody)
	}

	// 5b. Non-MX record (SRV) with Priority MUST NOT send MX parameter
	if _, err := client.CreateRecord(context.Background(), UpsertRecordInput{
		ZoneID:   "1001",
		Domain:   "example.cn",
		RR:       "_sip._tcp",
		Type:     "SRV",
		Content:  "10 60 5060 sip.example.cn",
		TTL:      600,
		Priority: intPtr(10),
	}); err != nil {
		t.Fatalf("CreateRecord SRV failed: %v", err)
	}
	if _, hasMX := lastCreateBody["MX"]; hasMX {
		t.Fatalf("SRV record must NOT send MX parameter, got %+v", lastCreateBody)
	}

	// 6. DeleteRecord
	if err := client.DeleteRecord(context.Background(), "1001", "example.cn", "9003"); err != nil {
		t.Fatalf("DeleteRecord failed: %v", err)
	}
	if lastAction != "DeleteRecord" {
		t.Fatalf("expected DeleteRecord action, got %q", lastAction)
	}
	if gotID, _ := lastDeleteBody["RecordId"].(float64); gotID != 9003 || lastDeleteBody["Domain"] != "example.cn" {
		t.Fatalf("unexpected DeleteRecord payload: %+v", lastDeleteBody)
	}
}
