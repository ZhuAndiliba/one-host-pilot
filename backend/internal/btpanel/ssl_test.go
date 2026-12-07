package btpanel

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	testSSLFullchainPEM = "-----BEGIN CERTIFICATE-----\nMIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAt3stF0llch4inLine001\nMIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAt3stF0llch4inLine002\n-----END CERTIFICATE-----\n"
	testSSLPrivkeyPEM   = "-----BEGIN PRIVATE KEY-----\nMIGHAgEAMBMGByqGSM49AgEGCCqGSM49AwEHBG0wawIBAQQgSUPERSECRETKEY99\n887766554433221100AABBCCDDEEFFGGHHIIJJKKLLMMNNOOPPQQRRSSTTUUVVWW\n-----END PRIVATE KEY-----\n"
)

func expectedBaotaToken(apiKey string, unixSec int64) (string, string) {
	reqTime, _ := SignRequest(apiKey, unixSec)
	keySum := md5.Sum([]byte(apiKey))
	tokSum := md5.Sum([]byte(reqTime + hex.EncodeToString(keySum[:])))
	return reqTime, hex.EncodeToString(tokSum[:])
}

func TestDeploySiteSSL_ClassicSiteSignedPayload(t *testing.T) {
	const testKey = "baota-classic-ssl-secret-key-42"
	fixedNow := time.Unix(1735000123, 0).UTC()
	wantTime, wantToken := expectedBaotaToken(testKey, fixedNow.Unix())

	var seenPaths []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		pathWithQuery := r.URL.Path
		if r.URL.RawQuery != "" {
			pathWithQuery += "?" + r.URL.RawQuery
		}
		seenPaths = append(seenPaths, pathWithQuery)

		if strings.HasPrefix(r.URL.Path, "/config") {
			t.Errorf("forbidden panel console SSL endpoint called: %s", pathWithQuery)
		}
		if r.Form.Get("request_time") != wantTime {
			t.Errorf("request_time mismatch: got %q want %q", r.Form.Get("request_time"), wantTime)
		}
		if r.Form.Get("request_token") != wantToken {
			t.Errorf("request_token mismatch: got %q want %q", r.Form.Get("request_token"), wantToken)
		}
		if pathWithQuery != "/site?action=SetSSL" {
			t.Errorf("unexpected endpoint: got %q want /site?action=SetSSL", pathWithQuery)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Form.Get("type") != "1" {
			t.Errorf("expected type=1, got %q", r.Form.Get("type"))
		}
		if r.Form.Get("siteName") != "app.example.com" {
			t.Errorf("expected siteName=app.example.com, got %q", r.Form.Get("siteName"))
		}
		if r.Form.Get("csr") != strings.TrimSpace(testSSLFullchainPEM) {
			t.Errorf("csr payload mismatch")
		}
		if r.Form.Get("key") != strings.TrimSpace(testSSLPrivkeyPEM) {
			t.Errorf("key payload mismatch")
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":true,"msg":"证书配置成功"}`))
	}))
	defer ts.Close()

	client, err := NewClient(ts.URL, testKey, false, 5*time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	client.SetClock(func() time.Time { return fixedNow })

	res, err := client.DeploySiteSSL(context.Background(), DeploySiteSSLRequest{
		SiteName:     "app.example.com",
		SiteType:     SiteTypeClassic,
		FullchainPEM: testSSLFullchainPEM,
		PrivkeyPEM:   testSSLPrivkeyPEM,
	})
	if err != nil {
		t.Fatalf("DeploySiteSSL classic failed: %v", err)
	}
	if res.Endpoint != "/site?action=SetSSL" || res.SiteType != SiteTypeClassic || res.Message != "证书配置成功" {
		t.Fatalf("unexpected DeploySiteSSL result: %+v", res)
	}
	if len(seenPaths) != 1 {
		t.Fatalf("expected exactly 1 request, got %v", seenPaths)
	}
}

func TestDeploySiteSSL_Baota13DockerSiteAndFallback(t *testing.T) {
	const testKey = "baota-docker-ssl-secret-key-88"
	fixedNow := time.Unix(1735000456, 0).UTC()
	wantTime, wantToken := expectedBaotaToken(testKey, fixedNow.Unix())

	t.Run("primary /mod/docker/com/set_site_ssl succeeds", func(t *testing.T) {
		var hits []string
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			pathWithQuery := r.URL.Path
			if r.URL.RawQuery != "" {
				pathWithQuery += "?" + r.URL.RawQuery
			}
			hits = append(hits, pathWithQuery)

			if r.Form.Get("request_time") != wantTime || r.Form.Get("request_token") != wantToken {
				t.Errorf("invalid Baota signature on %s", pathWithQuery)
			}
			if r.URL.Path != "/mod/docker/com/set_site_ssl" {
				t.Errorf("expected /mod/docker/com/set_site_ssl, got %s", pathWithQuery)
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if r.Form.Get("type") != "1" || r.Form.Get("site_name") != "api.docker.test" || r.Form.Get("id") != "19" {
				t.Errorf("unexpected docker SSL form params: type=%q site_name=%q id=%q",
					r.Form.Get("type"), r.Form.Get("site_name"), r.Form.Get("id"))
			}
			if r.Form.Get("csr") != strings.TrimSpace(testSSLFullchainPEM) || r.Form.Get("key") != strings.TrimSpace(testSSLPrivkeyPEM) {
				t.Errorf("docker SSL PEM mismatch")
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":true,"msg":"Docker站点SSL已生效"}`))
		}))
		defer ts.Close()

		client, err := NewClient(ts.URL, testKey, false, 5*time.Second)
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		client.SetClock(func() time.Time { return fixedNow })

		// Also verify ProjectType="Docker反代" infers docker siteType when SiteType is omitted.
		res, err := client.DeploySiteSSL(context.Background(), DeploySiteSSLRequest{
			SiteName:     "api.docker.test",
			SiteID:       19,
			ProjectType:  "Docker反代",
			FullchainPEM: testSSLFullchainPEM,
			PrivkeyPEM:   testSSLPrivkeyPEM,
		})
		if err != nil {
			t.Fatalf("DeploySiteSSL docker failed: %v", err)
		}
		if res.Endpoint != "/mod/docker/com/set_site_ssl" || res.SiteType != SiteTypeDocker || res.Message != "Docker站点SSL已生效" {
			t.Fatalf("unexpected docker result: %+v", res)
		}
		if len(hits) != 1 {
			t.Fatalf("expected exactly 1 call, got %v", hits)
		}
	})

	t.Run("docker endpoint 404 falls back cleanly to /site?action=SetSSL", func(t *testing.T) {
		var hits []string
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			pathWithQuery := r.URL.Path
			if r.URL.RawQuery != "" {
				pathWithQuery += "?" + r.URL.RawQuery
			}
			hits = append(hits, pathWithQuery)
			if r.URL.Path == "/mod/docker/com/set_site_ssl" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if pathWithQuery == "/site?action=SetSSL" {
				if r.Form.Get("siteName") != "proxy.docker.test" || r.Form.Get("type") != "1" {
					t.Errorf("unexpected fallback params: %v", r.Form)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"status":true,"msg":"兼容写入成功"}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer ts.Close()

		client, err := NewClient(ts.URL, testKey, false, 5*time.Second)
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		client.SetClock(func() time.Time { return fixedNow })

		res, err := client.DeploySiteSSL(context.Background(), DeploySiteSSLRequest{
			SiteName:     "proxy.docker.test",
			SiteType:     SiteTypeDocker,
			FullchainPEM: testSSLFullchainPEM,
			PrivkeyPEM:   testSSLPrivkeyPEM,
		})
		if err != nil {
			t.Fatalf("expected 404 fallback success, got %v", err)
		}
		if res.Endpoint != "/site?action=SetSSL" || len(hits) != 2 {
			t.Fatalf("unexpected fallback trace: res=%+v hits=%v", res, hits)
		}
	})

	t.Run("docker endpoint business error does NOT fall back", func(t *testing.T) {
		hits := 0
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":false,"msg":"站点不存在"}`))
		}))
		defer ts.Close()

		client, _ := NewClient(ts.URL, testKey, false, 5*time.Second)
		_, err := client.DeploySiteSSL(context.Background(), DeploySiteSSLRequest{
			SiteName:     "missing.docker.test",
			SiteType:     SiteTypeDocker,
			FullchainPEM: testSSLFullchainPEM,
			PrivkeyPEM:   testSSLPrivkeyPEM,
		})
		if err == nil || !errors.Is(err, ErrPanelAPI) {
			t.Fatalf("expected ErrPanelAPI, got %v", err)
		}
		if hits != 1 {
			t.Fatalf("must not retry/fallback on business error; got %d hits", hits)
		}
	})
}

func TestDeploySiteSSL_ValidationAndSecretScrubbing(t *testing.T) {
	const testKey = "baota-super-secret-apikey-XYZ987654"
	fixedNow := time.Unix(1735000789, 0).UTC()
	_, wantToken := expectedBaotaToken(testKey, fixedNow.Unix())
	keyHash := md5Hex(testKey)

	hits := 0
	var mode string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		switch mode {
		case "json_false":
			w.Header().Set("Content-Type", "application/json")
			// Upstream maliciously/accidentally echoes API key, key hash, request token, and privkey!
			_, _ = w.Write([]byte(`{"status":false,"msg":"cert mismatch api=` + testKey + ` hash=` + keyHash + ` tok=` + wantToken + ` key=` + strings.ReplaceAll(strings.TrimSpace(testSSLPrivkeyPEM), "\n", "\\n") + `"}`))
		case "negative_status":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":-1,"message":{"result":"invalid key fragment 887766554433221100AABBCCDDEEFFGGHHIIJJKKLLMMNNOOPPQQRRSSTTUUVVWW for ` + testKey + `"}}`))
		case "http_500":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`internal error echoing ` + testKey + ` and ` + testSSLPrivkeyPEM))
		case "non_json":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><body>Login required ` + testKey + `</body></html>`))
		}
	}))
	defer ts.Close()

	client, err := NewClient(ts.URL, testKey, false, 5*time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	client.SetClock(func() time.Time { return fixedNow })

	// 1. Invalid inputs rejected BEFORE hitting HTTP server.
	invalidCases := []struct {
		name string
		req  DeploySiteSSLRequest
	}{
		{"empty siteName", DeploySiteSSLRequest{SiteType: SiteTypeClassic, FullchainPEM: testSSLFullchainPEM, PrivkeyPEM: testSSLPrivkeyPEM}},
		{"injection siteName", DeploySiteSSLRequest{SiteName: "a.com;rm -rf /", SiteType: SiteTypeClassic, FullchainPEM: testSSLFullchainPEM, PrivkeyPEM: testSSLPrivkeyPEM}},
		{"invalid siteType", DeploySiteSSLRequest{SiteName: "a.com", SiteType: "panel_console", FullchainPEM: testSSLFullchainPEM, PrivkeyPEM: testSSLPrivkeyPEM}},
		{"negative siteID", DeploySiteSSLRequest{SiteName: "a.com", SiteType: SiteTypeDocker, SiteID: -1, FullchainPEM: testSSLFullchainPEM, PrivkeyPEM: testSSLPrivkeyPEM}},
		{"missing fullchain", DeploySiteSSLRequest{SiteName: "a.com", SiteType: SiteTypeClassic, PrivkeyPEM: testSSLPrivkeyPEM}},
		{"non-pem fullchain", DeploySiteSSLRequest{SiteName: "a.com", SiteType: SiteTypeClassic, FullchainPEM: "not-a-cert", PrivkeyPEM: testSSLPrivkeyPEM}},
		{"missing privkey", DeploySiteSSLRequest{SiteName: "a.com", SiteType: SiteTypeClassic, FullchainPEM: testSSLFullchainPEM}},
		{"non-pem privkey", DeploySiteSSLRequest{SiteName: "a.com", SiteType: SiteTypeClassic, FullchainPEM: testSSLFullchainPEM, PrivkeyPEM: "not-a-key"}},
	}
	for _, tc := range invalidCases {
		if _, err := client.DeploySiteSSL(context.Background(), tc.req); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: expected ErrInvalidInput, got %v", tc.name, err)
		}
	}
	if hits != 0 {
		t.Fatalf("invalid inputs must not invoke Baota HTTP API, got %d hits", hits)
	}

	// 2. Upstream errors bubble cleanly AND scrub API key, MD5 hash, token, and private key lines.
	for _, m := range []string{"json_false", "negative_status", "http_500", "non_json"} {
		mode = m
		res, err := client.DeploySiteSSL(context.Background(), DeploySiteSSLRequest{
			SiteName:     "app.example.com",
			SiteType:     SiteTypeClassic,
			FullchainPEM: testSSLFullchainPEM,
			PrivkeyPEM:   testSSLPrivkeyPEM,
		})
		if err == nil {
			t.Fatalf("mode %s: expected error, got nil (res=%+v)", m, res)
		}
		combined := err.Error() + " " + res.Message
		for _, forbidden := range []string{
			testKey,
			keyHash,
			wantToken,
			"BEGIN PRIVATE KEY",
			"SUPERSECRETKEY99",
			"887766554433221100AABBCCDDEEFFGGHHIIJJKKLLMMNNOOPPQQRRSSTTUUVVWW",
		} {
			if strings.Contains(combined, forbidden) {
				t.Fatalf("mode %s leaked secret %q in output: %s", m, forbidden, combined)
			}
		}
	}
}

func TestParseBaotaSSLResponse_NestedAndStringErrors(t *testing.T) {
	failCases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "baota 13.x top status 0 with nested data.status=false",
			body: `{"status":0,"data":{"status":false,"msg":"证书与私钥不匹配"}}`,
			want: "证书与私钥不匹配",
		},
		{
			name: "nested message.status=false",
			body: `{"message":{"status":false,"msg":"站点不存在"}}`,
			want: "站点不存在",
		},
		{
			name: "top string false",
			body: `{"status":"false","msg":"配置失败"}`,
			want: "配置失败",
		},
		{
			name: "nested numeric negative status",
			body: `{"status":0,"data":{"status":-1,"result":"nginx reload error"}}`,
			want: "nginx reload error",
		},
	}
	for _, tc := range failCases {
		t.Run(tc.name, func(t *testing.T) {
			msg, err := parseBaotaSSLResponse([]byte(tc.body))
			if !errors.Is(err, ErrPanelAPI) {
				t.Fatalf("expected ErrPanelAPI for %s, got msg=%q err=%v", tc.body, msg, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}

	// Valid Baota 13.x top-level status=0 success must still pass.
	if msg, err := parseBaotaSSLResponse([]byte(`{"status":0,"msg":"ok"}`)); err != nil || msg != "ok" {
		t.Fatalf("expected status=0 ok to succeed, got msg=%q err=%v", msg, err)
	}
}
