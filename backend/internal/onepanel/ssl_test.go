package onepanel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testSSLCertPEM = "-----BEGIN CERTIFICATE-----\nMIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAtestcertpayload\n-----END CERTIFICATE-----\n"
	testSSLKeyPEM  = "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQCsecretkeyline\n-----END PRIVATE KEY-----\n"
)

func TestListWebsiteSSLsAuthModesAndSecretStripping(t *testing.T) {
	// Independent expected tokens for apiKey="local-panel-test-key" at unix ts=1796112000:
	// MD5("1panel" + "local-panel-test-key" + "1796112000") = 0a9677b3d78c67ffa77cee001bd3cb88
	// HMAC-SHA256(key="local-panel-test-key", msg="1panel:1796112000") = c0b7eee52e7a6fe9dcb3d052fb9bea0fd41a8ff72f42ec02e1ee8994fc8153d9
	fixedNow := func() time.Time { return time.Unix(1796112000, 0).UTC() }

	for _, tc := range []struct {
		name      string
		version   string
		keyID     string
		wantPath  string
		wantToken string
		wantSig   string
		wantKeyID string
	}{
		{
			name:      "v1 legacy MD5",
			version:   APIV1,
			keyID:     "ignored-on-v1",
			wantPath:  "/api/v1/websites/ssl/search",
			wantToken: "0a9677b3d78c67ffa77cee001bd3cb88",
			wantSig:   "",
			wantKeyID: "",
		},
		{
			name:      "v2 legacy MD5",
			version:   APIV2,
			keyID:     "",
			wantPath:  "/api/v2/websites/ssl/search",
			wantToken: "0a9677b3d78c67ffa77cee001bd3cb88",
			wantSig:   "",
			wantKeyID: "",
		},
		{
			name:      "v2 Key-ID HMAC-SHA256",
			version:   APIV2,
			keyID:     "test-key-id",
			wantPath:  "/api/v2/websites/ssl/search",
			wantToken: "c0b7eee52e7a6fe9dcb3d052fb9bea0fd41a8ff72f42ec02e1ee8994fc8153d9",
			wantSig:   "hmac-sha256",
			wantKeyID: "test-key-id",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const upstreamSecretKey = "-----BEGIN PRIVATE KEY-----\nUPSTREAM-SECRET-KEY-MUST-NEVER-LEAK\n-----END PRIVATE KEY-----"
			const upstreamCertPEM = "-----BEGIN CERTIFICATE-----\nUPSTREAM-RAW-PEM-MUST-NEVER-FORWARD\n-----END CERTIFICATE-----"

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != tc.wantPath {
					t.Errorf("unexpected request %s %s, want POST %s", r.Method, r.URL.Path, tc.wantPath)
					http.NotFound(w, r)
					return
				}
				if got := r.Header.Get("1Panel-Timestamp"); got != "1796112000" {
					t.Errorf("1Panel-Timestamp = %q, want 1796112000", got)
				}
				if got := r.Header.Get("1Panel-Token"); got != tc.wantToken {
					t.Errorf("1Panel-Token = %q, want %q", got, tc.wantToken)
				}
				if got := r.Header.Get("1Panel-Signature-Version"); got != tc.wantSig {
					t.Errorf("1Panel-Signature-Version = %q, want %q", got, tc.wantSig)
				}
				if got := r.Header.Get("1Panel-Key-ID"); got != tc.wantKeyID {
					t.Errorf("1Panel-Key-ID = %q, want %q", got, tc.wantKeyID)
				}
				body, _ := io.ReadAll(r.Body)
				if string(body) != `{"page":1,"pageSize":50}` {
					t.Errorf("request body = %s, want {\"page\":1,\"pageSize\":50}", body)
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code":    200,
					"message": "",
					"data": map[string]any{
						"total": 1,
						"items": []map[string]any{
							{
								"id":            12,
								"primaryDomain": "app.example.test",
								"domains":       "*.app.example.test, app.example.test , api.example.test",
								"privateKey":    upstreamSecretKey,
								"pem":           upstreamCertPEM,
								"type":          "Let's Encrypt E6",
								"provider":      "manual",
								"organization":  "Let's Encrypt",
								"status":        "ready",
								"startDate":     "2026-11-01T00:00:00Z",
								"expireDate":    "2027-01-30T00:00:00Z",
								"description":   "Prod edge wildcard",
								"autoRenew":     false,
								"shell":         "echo secret-shell-token",
								"acmeAccount":   map[string]any{"privateKey": "acme-secret-key"},
								"dnsAccount":    map[string]any{"authorization": map[string]string{"token": "dns-secret"}},
							},
						},
					},
				})
			}))
			defer srv.Close()

			client, err := NewClient(srv.URL, tc.version, "local-panel-test-key", tc.keyID, fixedNow)
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}

			page, err := client.ListWebsiteSSLs(context.Background(), 1)
			if err != nil {
				t.Fatalf("ListWebsiteSSLs: %v", err)
			}
			if page.Total != 1 || len(page.Items) != 1 {
				t.Fatalf("unexpected page: %+v", page)
			}
			item := page.Items[0]
			if item.ID != 12 || item.PrimaryDomain != "app.example.test" || item.Issuer != "Let's Encrypt E6" ||
				item.Provider != "manual" || item.Organization != "Let's Encrypt" ||
				item.ExpireDate != "2027-01-30T00:00:00Z" || item.Description != "Prod edge wildcard" {
				t.Fatalf("unexpected SSL metadata item: %+v", item)
			}
			wantDomains := []string{"app.example.test", "*.app.example.test", "api.example.test"}
			if strings.Join(item.Domains, ",") != strings.Join(wantDomains, ",") {
				t.Fatalf("Domains = %v, want %v", item.Domains, wantDomains)
			}

			serialized, err := json.Marshal(page)
			if err != nil {
				t.Fatalf("marshal WebsiteSSL page: %v", err)
			}
			out := string(serialized)
			for _, forbidden := range []string{
				"UPSTREAM-SECRET-KEY",
				"UPSTREAM-RAW-PEM",
				"privateKey",
				"\"pem\"",
				"acme-secret-key",
				"dns-secret",
				"secret-shell-token",
			} {
				if strings.Contains(out, forbidden) {
					t.Fatalf("serialized WebsiteSSL leaked forbidden content %q: %s", forbidden, out)
				}
			}
		})
	}
}

func TestListWebsiteSSLsValidationAndErrorScrubbing(t *testing.T) {
	for _, tc := range []struct {
		name       string
		statusCode int
		body       string
		wantErr    error
	}{
		{"non-200 business code with secret message", http.StatusOK, `{"code":401,"message":"denied for local-panel-test-key"}`, ErrAuth},
		{"non-200 business code 500", http.StatusOK, `{"code":500,"message":"internal error local-panel-test-key"}`, ErrResponse},
		{"HTTP 404 route", http.StatusNotFound, `not found`, ErrRoute},
		{"null items when total > 0", http.StatusOK, `{"code":200,"data":{"total":2,"items":null}}`, ErrResponse},
		{"missing id in item", http.StatusOK, `{"code":200,"data":{"total":1,"items":[{"id":0,"primaryDomain":"bad.test"}]}}`, ErrResponse},
		{"negative total", http.StatusOK, `{"code":200,"data":{"total":-1,"items":[]}}`, ErrResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			c, err := NewClient(srv.URL, APIV2, "local-panel-test-key", "", time.Now)
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.ListWebsiteSSLs(context.Background(), 1)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if strings.Contains(err.Error(), "local-panel-test-key") {
				t.Fatalf("error leaked API key: %v", err)
			}
		})
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid page must not trigger upstream call")
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, APIV1, "local-panel-test-key", "", time.Now)
	if _, err := c.ListWebsiteSSLs(context.Background(), 0); !errors.Is(err, ErrQuery) {
		t.Fatalf("page=0 err = %v, want ErrQuery", err)
	}
}

func TestUploadWebsiteSSLOverwriteAndWriteGuard(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		keyID   string
		descIn  string
		wantDec string
	}{
		{"v1 preserves existing description", APIV1, "", "", "Existing Panel Cert"},
		{"v2 legacy MD5 overrides description", APIV2, "", "Synced by OH Pilot", "Synced by OH Pilot"},
		{"v2 Key-ID HMAC-SHA256", APIV2, "kid-9", "", "Existing Panel Cert"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := "/api/" + tc.version
			var guardCalls, releaseCalls, uploadCalls atomic.Int32
			var seenSearch atomic.Bool

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case prefix + "/websites/ssl/search":
					if guardCalls.Load() != 0 {
						t.Errorf("writeGuard must NOT be called during read lookup")
					}
					seenSearch.Store(true)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"code": 200,
						"data": map[string]any{
							"total": 1,
							"items": []map[string]any{
								{
									"id":            42,
									"primaryDomain": "site.example.test",
									"description":   "Existing Panel Cert",
									"privateKey":    "OLD-UPSTREAM-PRIVATE-KEY",
									"pem":           "OLD-UPSTREAM-PEM",
								},
							},
						},
					})
				case prefix + "/websites/ssl/upload":
					if guardCalls.Load() != 1 || releaseCalls.Load() != 0 {
						t.Errorf("upload sent with guardCalls=%d releaseCalls=%d, want 1 and 0", guardCalls.Load(), releaseCalls.Load())
					}
					uploadCalls.Add(1)
					var payload struct {
						Type        string `json:"type"`
						SSLID       uint64 `json:"sslID"`
						Certificate string `json:"certificate"`
						PrivateKey  string `json:"privateKey"`
						Description string `json:"description"`
					}
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Errorf("decode upload body: %v", err)
					}
					if payload.Type != "paste" || payload.SSLID != 42 ||
						payload.Certificate != testSSLCertPEM || payload.PrivateKey != testSSLKeyPEM ||
						payload.Description != tc.wantDec {
						t.Errorf("unexpected upload payload: %+v", payload)
					}
					_, _ = w.Write([]byte(`{"code":200,"message":""}`))
				default:
					t.Errorf("unexpected route %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			c, err := NewClient(srv.URL, tc.version, "upload-api-key", tc.keyID, time.Now)
			if err != nil {
				t.Fatal(err)
			}
			guarded := c.WithWriteGuard(func(context.Context) (func(), error) {
				guardCalls.Add(1)
				return func() { releaseCalls.Add(1) }, nil
			})
			if err := guarded.UploadWebsiteSSL(context.Background(), 42, testSSLCertPEM, testSSLKeyPEM, tc.descIn); err != nil {
				t.Fatalf("UploadWebsiteSSL: %v", err)
			}
			if !seenSearch.Load() || uploadCalls.Load() != 1 || releaseCalls.Load() != 1 {
				t.Fatalf("search=%v uploads=%d releases=%d", seenSearch.Load(), uploadCalls.Load(), releaseCalls.Load())
			}
		})
	}
}

func TestUploadWebsiteSSLGuardBlocksAndMissingSSLReturnsErrTarget(t *testing.T) {
	var uploads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/websites/ssl/search":
			_, _ = w.Write([]byte(`{"code":200,"data":{"total":1,"items":[{"id":7,"primaryDomain":"found.test"}]}}`))
		case "/api/v2/websites/ssl/upload":
			uploads.Add(1)
			_, _ = w.Write([]byte(`{"code":200}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL, APIV2, "key-secret", "", time.Now)
	if err := c.UploadWebsiteSSL(context.Background(), 999, testSSLCertPEM, testSSLKeyPEM, ""); !errors.Is(err, ErrTarget) {
		t.Fatalf("missing sslID err = %v, want ErrTarget", err)
	}
	if uploads.Load() != 0 {
		t.Fatalf("missing sslID must not invoke upload; got %d", uploads.Load())
	}

	sentinel := errors.New("guard rejected")
	blocked := c.WithWriteGuard(func(context.Context) (func(), error) {
		return nil, sentinel
	})
	if err := blocked.UploadWebsiteSSL(context.Background(), 7, testSSLCertPEM, testSSLKeyPEM, ""); !errors.Is(err, sentinel) {
		t.Fatalf("blocked err = %v, want %v", err, sentinel)
	}
	if uploads.Load() != 0 {
		t.Fatalf("guard rejection must prevent upload; got %d", uploads.Load())
	}
}

func TestBindWebsiteSSLPreservesHTTPSConfigAndScrubsErrors(t *testing.T) {
	for _, tc := range []struct {
		name        string
		version     string
		getResp     string
		wantHTTP    string
		wantHSTS    bool
		wantHTTP3   bool
		wantV2Ports []int
	}{
		{
			name:    "v1 preserves existing HTTPS settings",
			version: APIV1,
			getResp: `{"code":200,"data":{"enable":true,"httpConfig":"HTTPSOnly","SSLProtocol":["TLSv1.3"],"algorithm":"ECDHE-ECDSA-AES256-GCM-SHA384","hsts":true,"SSL":{"id":3,"privateKey":"UPSTREAM-KEY","pem":"UPSTREAM-PEM"}}}`,
			wantHTTP: "HTTPSOnly",
			wantHSTS: true,
		},
		{
			name:        "v2 preserves HSTS includeSubDomains, http3, and httpsPorts",
			version:     APIV2,
			getResp:     `{"code":200,"data":{"enable":true,"httpConfig":"HTTPAlso","SSLProtocol":["TLSv1.2","TLSv1.3"],"algorithm":"EECDH+AESGCM","hsts":true,"hstsIncludeSubDomains":true,"httpsPort":"443,8443","http3":true,"SSL":{"id":9,"privateKey":"UPSTREAM-KEY","pem":"UPSTREAM-PEM"}}}`,
			wantHTTP:    "HTTPAlso",
			wantHSTS:    true,
			wantHTTP3:   true,
			wantV2Ports: []int{443, 8443},
		},
		{
			name:     "v2 enables HTTPS with safe defaults when previously disabled",
			version:  APIV2,
			getResp:  `{"code":200,"data":{"enable":false,"httpConfig":"","SSLProtocol":null,"algorithm":"","hsts":false}}`,
			wantHTTP: "HTTPToHTTPS",
			wantHSTS: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := "/api/" + tc.version
			var guardCalls, releaseCalls, postCalls atomic.Int32

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET " + prefix + "/websites/15/https":
					if guardCalls.Load() != 0 {
						t.Errorf("writeGuard must not run before GET https")
					}
					_, _ = w.Write([]byte(tc.getResp))
				case "POST " + prefix + "/websites/15/https":
					if guardCalls.Load() != 1 || releaseCalls.Load() != 0 {
						t.Errorf("POST https guard state mismatch: guard=%d release=%d", guardCalls.Load(), releaseCalls.Load())
					}
					postCalls.Add(1)
					var payload map[string]any
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Errorf("decode https payload: %v", err)
					}
					if int(payload["websiteId"].(float64)) != 15 || payload["enable"] != true ||
						payload["type"] != "manual" || payload["importType"] != "paste" ||
						payload["certificate"] != testSSLCertPEM || payload["privateKey"] != testSSLKeyPEM ||
						payload["httpConfig"] != tc.wantHTTP || payload["hsts"] != tc.wantHSTS {
						t.Errorf("unexpected website https payload: %+v", payload)
					}
					if tc.version == APIV2 && tc.wantHTTP3 {
						if payload["http3"] != true || payload["hstsIncludeSubDomains"] != true {
							t.Errorf("v2 flags not preserved: %+v", payload)
						}
						rawPorts, _ := payload["httpsPorts"].([]any)
						if len(rawPorts) != len(tc.wantV2Ports) {
							t.Errorf("v2 httpsPorts = %v, want %v", rawPorts, tc.wantV2Ports)
						}
					}
					// Simulate upstream echoing SSL with privateKey back in response data — must be discarded.
					_, _ = w.Write([]byte(`{"code":200,"data":{"enable":true,"SSL":{"id":99,"privateKey":"ECHOED-SECRET"}}}`))
				default:
					t.Errorf("unexpected route %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			c, err := NewClient(srv.URL, tc.version, "bind-api-key", "", time.Now)
			if err != nil {
				t.Fatal(err)
			}
			guarded := c.WithWriteGuard(func(context.Context) (func(), error) {
				guardCalls.Add(1)
				return func() { releaseCalls.Add(1) }, nil
			})
			if err := guarded.BindWebsiteSSL(context.Background(), 15, testSSLCertPEM, testSSLKeyPEM); err != nil {
				t.Fatalf("BindWebsiteSSL: %v", err)
			}
			if postCalls.Load() != 1 || releaseCalls.Load() != 1 {
				t.Fatalf("posts=%d releases=%d", postCalls.Load(), releaseCalls.Load())
			}
		})
	}

	// Upstream error echoing private key & api key must never leak either secret.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"code":200,"data":{"enable":false}}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"code":500,"message":"failed with %s and %s"}`, "bind-api-key", "secretkeyline")
	}))
	defer errSrv.Close()
	c, _ := NewClient(errSrv.URL, APIV2, "bind-api-key", "kid-1", time.Now)
	err := c.BindWebsiteSSL(context.Background(), 15, testSSLCertPEM, testSSLKeyPEM)
	if !errors.Is(err, ErrResponse) {
		t.Fatalf("err = %v, want ErrResponse", err)
	}
	if strings.Contains(err.Error(), "bind-api-key") || strings.Contains(err.Error(), "secretkeyline") {
		t.Fatalf("BindWebsiteSSL error leaked secret: %v", err)
	}

	// Malformed GET /websites/{id}/https shape (null or missing enable) must fail before POST.
	for _, rawResp := range []string{`{"code":200,"data":null}`, `{"code":200,"data":{}}`} {
		var postCount atomic.Int32
		badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(rawResp))
				return
			}
			postCount.Add(1)
			_, _ = w.Write([]byte(`{"code":200}`))
		}))
		bc, _ := NewClient(badSrv.URL, APIV2, "bind-api-key", "", time.Now)
		err := bc.BindWebsiteSSL(context.Background(), 15, testSSLCertPEM, testSSLKeyPEM)
		badSrv.Close()
		if !errors.Is(err, ErrResponse) || postCount.Load() != 0 {
			t.Fatalf("resp %s: err=%v posts=%d, want ErrResponse and 0 posts", rawResp, err, postCount.Load())
		}
	}

	// Input validation rejects invalid IDs and non-PEM material without network calls.
	if err := c.UploadWebsiteSSL(context.Background(), 0, testSSLCertPEM, testSSLKeyPEM, ""); !errors.Is(err, ErrQuery) {
		t.Fatalf("UploadWebsiteSSL sslID=0: got %v, want ErrQuery", err)
	}
	if err := c.UploadWebsiteSSL(context.Background(), 1, "not-a-pem", testSSLKeyPEM, ""); !errors.Is(err, ErrQuery) {
		t.Fatalf("UploadWebsiteSSL bad cert: got %v, want ErrQuery", err)
	}
	if err := c.UploadWebsiteSSL(context.Background(), 1, testSSLCertPEM, testSSLKeyPEM, "bad\ndesc"); !errors.Is(err, ErrQuery) {
		t.Fatalf("UploadWebsiteSSL control desc: got %v, want ErrQuery", err)
	}
	if err := c.BindWebsiteSSL(context.Background(), 0, testSSLCertPEM, testSSLKeyPEM); !errors.Is(err, ErrQuery) {
		t.Fatalf("BindWebsiteSSL websiteID=0: got %v, want ErrQuery", err)
	}
	if err := c.BindWebsiteSSL(context.Background(), 1, testSSLCertPEM, "not-a-key"); !errors.Is(err, ErrQuery) {
		t.Fatalf("BindWebsiteSSL bad key: got %v, want ErrQuery", err)
	}
}
