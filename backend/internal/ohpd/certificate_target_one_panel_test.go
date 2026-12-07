package ohpd

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

func saveHostOnePanelSettingsForTest(
	t *testing.T,
	srv *Server,
	headers map[string]string,
	hostID, panelURL, apiVersion, keyID, apiKey string,
) {
	t.Helper()
	enabled := true
	patchRec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{
		Enabled: &enabled,
	}, headers)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("enable one-panel plugin failed: %d %s", patchRec.Code, patchRec.Body.String())
	}
	cfg := map[string]string{
		"panelUrl":   panelURL,
		"apiVersion": apiVersion,
	}
	if keyID != "" {
		cfg["keyId"] = keyID
	}
	saveRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/plugins/one-panel/settings?hostId="+hostID, protocol.UpdatePluginSettingsRequest{
		Config:  cfg,
		Secrets: map[string]string{"apiKey": apiKey},
	}, headers)
	if saveRec.Code != http.StatusOK {
		t.Fatalf("save one-panel settings for %s failed: %d %s", hostID, saveRec.Code, saveRec.Body.String())
	}
}

func assertValidCertAndKeyMatch(t *testing.T, certPEM, keyPEM, expectedDomain string) {
	t.Helper()
	certBlock, _ := pem.Decode([]byte(certPEM))
	if certBlock == nil {
		t.Fatalf("uploaded certificate is not valid PEM")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		t.Fatalf("parse uploaded x509 cert: %v", err)
	}
	matched := false
	for _, san := range cert.DNSNames {
		if strings.EqualFold(san, expectedDomain) {
			matched = true
			break
		}
	}
	if !matched {
		t.Fatalf("uploaded cert SANs %v do not contain %q", cert.DNSNames, expectedDomain)
	}
	keyBlock, _ := pem.Decode([]byte(keyPEM))
	if keyBlock == nil {
		t.Fatalf("uploaded private key is not valid PEM")
	}
}

func TestOnePanelSiteTarget_EndToEndDeployModesAndAuthVersions(t *testing.T) {
	// Independent expected auth tokens for apiKey="local-panel-test-key" at unix ts=1796112000.
	const testAPIKey = "local-panel-test-key"
	fixedTime := time.Unix(1796112000, 0).UTC()

	for _, tc := range []struct {
		name      string
		version   string
		keyID     string
		prefix    string
		wantToken string
		wantSig   string
		wantKeyID string
	}{
		{
			name:      "API v1 legacy MD5",
			version:   "v1",
			keyID:     "",
			prefix:    "/api/v1",
			wantToken: "0a9677b3d78c67ffa77cee001bd3cb88",
			wantSig:   "",
			wantKeyID: "",
		},
		{
			name:      "API v2 legacy MD5",
			version:   "v2",
			keyID:     "",
			prefix:    "/api/v2",
			wantToken: "0a9677b3d78c67ffa77cee001bd3cb88",
			wantSig:   "",
			wantKeyID: "",
		},
		{
			name:      "API v2 Key-ID HMAC-SHA256",
			version:   "v2",
			keyID:     "test-key-id",
			prefix:    "/api/v2",
			wantToken: "c0b7eee52e7a6fe9dcb3d052fb9bea0fd41a8ff72f42ec02e1ee8994fc8153d9",
			wantSig:   "hmac-sha256",
			wantKeyID: "test-key-id",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var seenUploadPayload map[string]any
			var seenHTTPSPayload map[string]any
			var uploadCalls, httpsPostCalls int

			panelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Enforce auth headers on every single request.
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
				if strings.Contains(r.URL.Path, "/settings/ssl") || strings.Contains(r.URL.Path, "/apps/installed/search") {
					t.Errorf("forbidden 1Panel route called: %s %s", r.Method, r.URL.Path)
					http.Error(w, "forbidden", http.StatusForbidden)
					return
				}

				switch r.Method + " " + r.URL.Path {
				case "POST " + tc.prefix + "/websites/ssl/search":
					writeJSON(w, http.StatusOK, map[string]any{
						"code": 200,
						"data": map[string]any{
							"total": 1,
							"items": []map[string]any{
								{
									"id":            88,
									"primaryDomain": "panel.deploy.test",
									"domains":       "*.panel.deploy.test",
									"description":   "Original SSL Desc",
									"privateKey":    "OLD-UPSTREAM-PRIVKEY-SECRET",
									"pem":           "OLD-UPSTREAM-PEM-SECRET",
								},
							},
						},
					})
				case "POST " + tc.prefix + "/websites/ssl/upload":
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode upload body: %v", err)
					}
					mu.Lock()
					uploadCalls++
					seenUploadPayload = body
					mu.Unlock()
					writeJSON(w, http.StatusOK, map[string]any{"code": 200, "message": ""})
				case "GET " + tc.prefix + "/websites/19/https":
					writeJSON(w, http.StatusOK, map[string]any{
						"code": 200,
						"data": map[string]any{
							"enable":                true,
							"httpConfig":            "HTTPSOnly",
							"SSLProtocol":           []string{"TLSv1.3", "TLSv1.2"},
							"algorithm":             "ECDHE-ECDSA-AES256-GCM-SHA384",
							"hsts":                  true,
							"hstsIncludeSubDomains": true,
							"httpsPort":             "443,8443",
							"http3":                 true,
							"SSL": map[string]any{
								"id":         5,
								"privateKey": "OLD-SITE-PRIVKEY",
								"pem":        "OLD-SITE-PEM",
							},
						},
					})
				case "POST " + tc.prefix + "/websites/19/https":
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode https body: %v", err)
					}
					mu.Lock()
					httpsPostCalls++
					seenHTTPSPayload = body
					mu.Unlock()
					writeJSON(w, http.StatusOK, map[string]any{
						"code": 200,
						"data": map[string]any{
							"enable": true,
							"SSL":    map[string]any{"id": 99, "privateKey": "ECHOED-SECRET-MUST-NOT-LEAK"},
						},
					})
				default:
					t.Errorf("unexpected 1Panel route: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer panelSrv.Close()

			srv, store, headers := newCertificatesTestServer(t)
			srv.SetClock(func() time.Time { return fixedTime })
			ca := newMockACMEServer(t)
			dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"deploy.test": "zone-deploy-1"})

			cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "panel.deploy.test")
			registerTestHostWithProbe(t, srv, store, headers, "host-1p", "1p-node-01", "10.20.0.1", "root", fixedTime, true)
			saveHostOnePanelSettingsForTest(t, srv, headers, "host-1p", panelSrv.URL, tc.version, tc.keyID, testAPIKey)

			// 1. Create & deploy ssl_id overwrite target.
			createSSLRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
				Name:       "1Panel SSL #88",
				TargetType: protocol.CertDeployTargetTypeOnePanelSite,
				HostID:     "host-1p",
				Config: mustMarshalTargetConfig(t, protocol.OnePanelSiteTargetConfig{
					DeployMode:       protocol.CertOnePanelDeployModeSSLID,
					SSLID:            88,
					SSLPrimaryDomain: "panel.deploy.test",
					Description:      "Managed by OHP",
				}),
			}, headers)
			if createSSLRec.Code != http.StatusCreated {
				t.Fatalf("create ssl_id target failed: %d %s", createSSLRec.Code, createSSLRec.Body.String())
			}
			var createdSSL protocol.CertificateDeployTargetMutationResponse
			_ = json.Unmarshal(createSSLRec.Body.Bytes(), &createdSSL)

			deploySSLRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+createdSSL.Target.ID+"/deploy", protocol.DeployCertificateRequest{
				ViaConfirmation: true,
				Actor:           "ops-admin",
			}, headers)
			if deploySSLRec.Code != http.StatusOK {
				t.Fatalf("deploy ssl_id failed: %d %s", deploySSLRec.Code, deploySSLRec.Body.String())
			}
			var deploySSLResp protocol.DeployCertificateResponse
			_ = json.Unmarshal(deploySSLRec.Body.Bytes(), &deploySSLResp)
			if !deploySSLResp.OK || deploySSLResp.Target == nil || deploySSLResp.Target.Status != protocol.CertDeployTargetStatusSynced {
				t.Fatalf("unexpected ssl_id deploy resp: %+v", deploySSLResp)
			}

			mu.Lock()
			if uploadCalls != 1 || seenUploadPayload == nil {
				t.Fatalf("expected 1 upload call, got %d", uploadCalls)
			}
			if seenUploadPayload["type"] != "paste" || int(seenUploadPayload["sslID"].(float64)) != 88 ||
				seenUploadPayload["description"] != "Managed by OHP" {
				t.Fatalf("unexpected upload payload metadata: %+v", seenUploadPayload)
			}
			uploadedCert, _ := seenUploadPayload["certificate"].(string)
			uploadedKey, _ := seenUploadPayload["privateKey"].(string)
			mu.Unlock()
			assertValidCertAndKeyMatch(t, uploadedCert, uploadedKey, "panel.deploy.test")

			// 2. Create & deploy website_id bind target.
			createSiteRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
				Name:       "1Panel Site #19",
				TargetType: protocol.CertDeployTargetTypeOnePanelSite,
				HostID:     "host-1p",
				Config: mustMarshalTargetConfig(t, protocol.OnePanelSiteTargetConfig{
					DeployMode:  protocol.CertOnePanelDeployModeWebsiteID,
					WebsiteID:   19,
					WebsiteName: "panel.deploy.test",
				}),
			}, headers)
			if createSiteRec.Code != http.StatusCreated {
				t.Fatalf("create website_id target failed: %d %s", createSiteRec.Code, createSiteRec.Body.String())
			}
			var createdSite protocol.CertificateDeployTargetMutationResponse
			_ = json.Unmarshal(createSiteRec.Body.Bytes(), &createdSite)

			deploySiteRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+createdSite.Target.ID+"/deploy", protocol.DeployCertificateRequest{
				ViaConfirmation: true,
				Actor:           "ops-admin",
			}, headers)
			if deploySiteRec.Code != http.StatusOK {
				t.Fatalf("deploy website_id failed: %d %s", deploySiteRec.Code, deploySiteRec.Body.String())
			}
			var deploySiteResp protocol.DeployCertificateResponse
			_ = json.Unmarshal(deploySiteRec.Body.Bytes(), &deploySiteResp)
			if !deploySiteResp.OK || deploySiteResp.Target == nil || deploySiteResp.Target.Status != protocol.CertDeployTargetStatusSynced {
				t.Fatalf("unexpected website_id deploy resp: %+v", deploySiteResp)
			}

			mu.Lock()
			if httpsPostCalls != 1 || seenHTTPSPayload == nil {
				t.Fatalf("expected 1 https post call, got %d", httpsPostCalls)
			}
			if int(seenHTTPSPayload["websiteId"].(float64)) != 19 || seenHTTPSPayload["enable"] != true ||
				seenHTTPSPayload["type"] != "manual" || seenHTTPSPayload["importType"] != "paste" ||
				seenHTTPSPayload["httpConfig"] != "HTTPSOnly" || seenHTTPSPayload["hsts"] != true {
				t.Fatalf("unexpected website https payload: %+v", seenHTTPSPayload)
			}
			if tc.version == "v2" {
				if seenHTTPSPayload["http3"] != true || seenHTTPSPayload["hstsIncludeSubDomains"] != true {
					t.Fatalf("v2 https flags not preserved: %+v", seenHTTPSPayload)
				}
			}
			boundCert, _ := seenHTTPSPayload["certificate"].(string)
			boundKey, _ := seenHTTPSPayload["privateKey"].(string)
			mu.Unlock()
			assertValidCertAndKeyMatch(t, boundCert, boundKey, "panel.deploy.test")

			// Verify NO secret material leaked in responses, runs, or audit logs.
			runsRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/certificates/"+cert.ID+"/runs", nil, headers)
			audits, _ := store.ListAuditLogs(context.Background(), "host-1p", 50)
			auditJSON, _ := json.Marshal(audits)
			for _, blob := range []string{deploySSLRec.Body.String(), deploySiteRec.Body.String(), runsRec.Body.String(), string(auditJSON)} {
				for _, secret := range []string{testAPIKey, "BEGIN PRIVATE KEY", "BEGIN EC PRIVATE KEY", "ECHOED-SECRET", "OLD-UPSTREAM-PRIVKEY"} {
					if strings.Contains(blob, secret) {
						t.Fatalf("secret %q leaked into control-plane output: %s", secret, blob)
					}
				}
			}
		})
	}
}

func TestOnePanelSiteTarget_HostOptionsStripsPrivateKeyAndRespectsGuards(t *testing.T) {
	const testAPIKey = "options-secret-api-key"
	const upstreamPrivKey = "-----BEGIN PRIVATE KEY-----\nTOP-SECRET-UPSTREAM-PRIVATE-KEY-12345\n-----END PRIVATE KEY-----"
	const upstreamPEM = "-----BEGIN CERTIFICATE-----\nUPSTREAM-RAW-CERT-PEM-12345\n-----END CERTIFICATE-----"

	var panelCalls atomic.Int32
	panelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panelCalls.Add(1)
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v2/websites/search":
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": map[string]any{
					"total": 2,
					"items": []map[string]any{
						{"id": 10, "primaryDomain": "shop.example.test", "alias": "shop", "type": "proxy", "status": "Running", "protocol": "HTTPS"},
						{"id": 11, "primaryDomain": "tcp.example.test", "alias": "tcp-l4", "type": "stream", "status": "Running", "protocol": "TCP"},
					},
				},
			})
		case "POST /api/v2/websites/ssl/search":
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": map[string]any{
					"total": 1,
					"items": []map[string]any{
						{
							"id":            77,
							"primaryDomain": "shop.example.test",
							"domains":       "www.shop.example.test",
							"privateKey":    upstreamPrivKey,
							"pem":           upstreamPEM,
							"type":          "Let's Encrypt E6",
							"provider":      "manual",
							"organization":  "Let's Encrypt",
							"status":        "ready",
							"startDate":     "2026-11-01T00:00:00Z",
							"expireDate":    "2027-01-30T00:00:00Z",
							"description":   "Shop Edge Cert",
							"autoRenew":     false,
							"acmeAccount":   map[string]any{"privateKey": "ACME-PRIVATE-KEY-SECRET"},
						},
					},
				},
			})
		default:
			t.Errorf("unexpected route: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer panelSrv.Close()

	now := time.Unix(1796112000, 0).UTC()
	srv, store, headers := newCertificatesTestServer(t)
	srv.SetClock(func() time.Time { return now })
	registerTestHostWithProbe(t, srv, store, headers, "host-opt", "opt-host", "10.20.0.2", "root", now, true)

	optPath := "/api/v1/certificates/hosts/host-opt/one-panel/options"

	// 1. Probe port must return 404.
	if rec := doJSONReq(t, srv.ProbeOnlyHandler(), http.MethodGet, optPath, nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("probe port must return 404, got %d", rec.Code)
	}
	// 2. Unauthenticated must return 401.
	if rec := doJSONReq(t, srv, http.MethodGet, optPath, nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth must return 401, got %d", rec.Code)
	}
	// 3. one-panel plugin disabled by default -> 403 plugin_disabled (zero upstream calls).
	recDisabled := doJSONReq(t, srv, http.MethodGet, optPath, nil, headers)
	if recDisabled.Code != http.StatusForbidden || !strings.Contains(recDisabled.Body.String(), `"plugin_disabled"`) || !strings.Contains(recDisabled.Body.String(), `"one-panel"`) {
		t.Fatalf("expected 403 plugin_disabled for one-panel, got %d %s", recDisabled.Code, recDisabled.Body.String())
	}
	if panelCalls.Load() != 0 {
		t.Fatalf("disabled one-panel must make 0 upstream calls, got %d", panelCalls.Load())
	}

	// 4. Enable one-panel without settings -> 200 configured=false.
	enable := true
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{Enabled: &enable}, headers)
	recUnconf := doJSONReq(t, srv, http.MethodGet, optPath, nil, headers)
	if recUnconf.Code != http.StatusOK {
		t.Fatalf("unconfigured host options: got %d %s", recUnconf.Code, recUnconf.Body.String())
	}
	var unconfResp protocol.CertificateOnePanelHostOptionsResponse
	_ = json.Unmarshal(recUnconf.Body.Bytes(), &unconfResp)
	if unconfResp.Configured || !unconfResp.PluginEnabled {
		t.Fatalf("expected configured=false pluginEnabled=true, got %+v", unconfResp)
	}

	// 5. Configure host 1Panel settings -> returns safe websites & SSL metadata, ZERO privateKey/pem!
	saveHostOnePanelSettingsForTest(t, srv, headers, "host-opt", panelSrv.URL, "v2", "kid-opt", testAPIKey)
	recOK := doJSONReq(t, srv, http.MethodGet, optPath, nil, headers)
	if recOK.Code != http.StatusOK {
		t.Fatalf("configured host options failed: %d %s", recOK.Code, recOK.Body.String())
	}
	rawBody := recOK.Body.String()
	for _, forbidden := range []string{
		"TOP-SECRET-UPSTREAM-PRIVATE-KEY",
		"UPSTREAM-RAW-CERT-PEM",
		"ACME-PRIVATE-KEY-SECRET",
		"privateKey",
		`"pem"`,
		testAPIKey,
	} {
		if strings.Contains(rawBody, forbidden) {
			t.Fatalf("host options response leaked forbidden content %q: %s", forbidden, rawBody)
		}
	}
	var okResp protocol.CertificateOnePanelHostOptionsResponse
	if err := json.Unmarshal(recOK.Body.Bytes(), &okResp); err != nil {
		t.Fatalf("unmarshal options resp: %v", err)
	}
	if !okResp.Configured || okResp.APIVersion != "v2" || len(okResp.Websites) != 2 || len(okResp.Certificates) != 1 {
		t.Fatalf("unexpected options resp: %+v", okResp)
	}
	if okResp.Certificates[0].ID != 77 || okResp.Certificates[0].PrimaryDomain != "shop.example.test" ||
		okResp.Certificates[0].ExpireDate != "2027-01-30T00:00:00Z" || okResp.Certificates[0].Description != "Shop Edge Cert" {
		t.Fatalf("unexpected SSL cert metadata: %+v", okResp.Certificates[0])
	}

	// 6. certificates plugin disabled -> 403 plugin_disabled (pluginId: certificates).
	disable := false
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/certificates", protocol.PatchPluginRequest{Enabled: &disable}, headers)
	recCertDis := doJSONReq(t, srv, http.MethodGet, optPath, nil, headers)
	if recCertDis.Code != http.StatusForbidden || !strings.Contains(recCertDis.Body.String(), `"certificates"`) {
		t.Fatalf("expected 403 for disabled certificates plugin, got %d %s", recCertDis.Code, recCertDis.Body.String())
	}
}

func TestOnePanelSiteTarget_SafetyGuardrails(t *testing.T) {
	var upstreamCalls atomic.Int32
	panelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v2/websites/ssl/search":
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": map[string]any{
					"total": 1,
					"items": []map[string]any{{"id": 31, "primaryDomain": "guard.deploy.test"}},
				},
			})
		case "POST /api/v2/websites/ssl/upload":
			writeJSON(w, http.StatusOK, map[string]any{"code": 200})
		default:
			t.Errorf("unexpected upstream route during guardrail test: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer panelSrv.Close()

	baseNow := time.Unix(1796112000, 0).UTC()
	var currentTime atomic.Int64
	currentTime.Store(baseNow.Unix())

	srv, store, headers := newCertificatesTestServer(t)
	srv.SetClock(func() time.Time { return time.Unix(currentTime.Load(), 0).UTC() })
	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"deploy.test": "zone-deploy-1"})

	cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "guard.deploy.test")
	regGuard := registerTestHostWithProbe(t, srv, store, headers, "host-guard", "guard-host", "10.20.0.3", "root", baseNow, true)
	saveHostOnePanelSettingsForTest(t, srv, headers, "host-guard", panelSrv.URL, "v2", "", "guard-api-key")

	createRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "Guard 1Panel Target",
		TargetType: protocol.CertDeployTargetTypeOnePanelSite,
		HostID:     "host-guard",
		Config: mustMarshalTargetConfig(t, protocol.OnePanelSiteTargetConfig{
			DeployMode: protocol.CertOnePanelDeployModeSSLID,
			SSLID:      31,
		}),
	}, headers)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create target failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var created protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)
	targetID := created.Target.ID

	// Guardrail 1: Disable one-panel plugin -> deploy returns 403 plugin_disabled + blocked audit + 0 upstream calls.
	disable := false
	if rec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{Enabled: &disable}, headers); rec.Code != http.StatusOK {
		t.Fatalf("disable one-panel: %d %s", rec.Code, rec.Body.String())
	}
	disDeploy := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+targetID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "ops-admin",
	}, headers)
	if disDeploy.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when one-panel disabled, got %d %s", disDeploy.Code, disDeploy.Body.String())
	}
	var disResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(disDeploy.Body.Bytes(), &disResp)
	if disResp.OK || disResp.Error != "plugin_disabled" || disResp.PluginID != onePanelPluginID ||
		disResp.Target == nil || disResp.Target.Status != protocol.CertDeployTargetStatusFailed ||
		disResp.AuditLog == nil || disResp.AuditLog.Result != protocol.AuditResultBlocked {
		t.Fatalf("unexpected disabled plugin deploy response: %+v", disResp)
	}
	if upstreamCalls.Load() != 0 {
		t.Fatalf("disabled one-panel must make 0 upstream calls, got %d", upstreamCalls.Load())
	}

	// Regression check: subsequent online probe heartbeats while one-panel is disabled
	// must NOT re-trigger catchup deploys or flood certificate_runs / audit_logs.
	runsBeforeHB, _ := store.ListCertificateRuns(context.Background(), cert.ID, 50)
	auditsBeforeHB, _ := store.ListAuditLogs(context.Background(), "host-guard", 50)
	currentTime.Store(baseNow.Add(15 * time.Second).Unix())
	sendTestProbeReport(t, srv, regGuard, "digest-host-guard-hb-2", 11)
	srv.WaitCertificateCatchups()
	runsAfterHB, _ := store.ListCertificateRuns(context.Background(), cert.ID, 50)
	auditsAfterHB, _ := store.ListAuditLogs(context.Background(), "host-guard", 50)
	if len(runsAfterHB) != len(runsBeforeHB) || len(auditsAfterHB) != len(auditsBeforeHB) {
		t.Fatalf("online heartbeat while one-panel disabled flooded runs/audits: runs %d->%d audits %d->%d",
			len(runsBeforeHB), len(runsAfterHB), len(auditsBeforeHB), len(auditsAfterHB))
	}
	if upstreamCalls.Load() != 0 {
		t.Fatalf("online heartbeat while one-panel disabled must make 0 upstream calls, got %d", upstreamCalls.Load())
	}

	// Re-enable one-panel plugin, then trigger host disconnect.
	enable := true
	if rec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{Enabled: &enable}, headers); rec.Code != http.StatusOK {
		t.Fatalf("re-enable one-panel: %d %s", rec.Code, rec.Body.String())
	}
	currentTime.Store(baseNow.Add(5 * time.Minute).Unix())

	// Guardrail 2: Host disconnected -> 409 + blocked audit + blocked_disconnected status + 0 upstream calls.
	discDeploy := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+targetID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "ops-admin",
	}, headers)
	if discDeploy.Code != http.StatusConflict {
		t.Fatalf("expected 409 when host disconnected, got %d %s", discDeploy.Code, discDeploy.Body.String())
	}
	var discResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(discDeploy.Body.Bytes(), &discResp)
	if discResp.OK || discResp.Target == nil || discResp.Target.Status != protocol.CertDeployTargetStatusBlockedDisconnected ||
		discResp.AuditLog == nil || discResp.AuditLog.Result != protocol.AuditResultBlocked {
		t.Fatalf("unexpected disconnected deploy response: %+v", discResp)
	}
	if upstreamCalls.Load() != 0 {
		t.Fatalf("disconnected host must make 0 upstream calls, got %d", upstreamCalls.Load())
	}

	// Register a second online host to verify partial batch deploy, observation preservation, and safe delete.
	currentTime.Store(baseNow.Add(6 * time.Minute).Unix())
	registerTestHostWithProbe(t, srv, store, headers, "host-online", "online-host", "10.20.0.4", "root", time.Unix(currentTime.Load(), 0).UTC(), true)
	saveHostOnePanelSettingsForTest(t, srv, headers, "host-online", panelSrv.URL, "v2", "", "guard-api-key")

	createOnlineRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "Online 1Panel Target",
		TargetType: protocol.CertDeployTargetTypeOnePanelSite,
		HostID:     "host-online",
		Config: mustMarshalTargetConfig(t, protocol.OnePanelSiteTargetConfig{
			DeployMode: protocol.CertOnePanelDeployModeSSLID,
			SSLID:      31,
		}),
	}, headers)
	var createdOnline protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(createOnlineRec.Body.Bytes(), &createdOnline)

	// Batch deploy: disconnected host-guard stays blocked_disconnected while online host-online succeeds!
	batchRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
		Actor:           "ops-admin",
	}, headers)
	if batchRec.Code != http.StatusOK {
		t.Fatalf("partial batch deploy expected 200, got %d %s", batchRec.Code, batchRec.Body.String())
	}
	var batchResp protocol.DeployCertificateResponse
	_ = json.Unmarshal(batchRec.Body.Bytes(), &batchResp)
	if batchResp.SucceededCount != 1 || batchResp.BlockedCount != 1 {
		t.Fatalf("expected succeeded=1 blocked=1, got %+v", batchResp)
	}

	// Read-only probe Nginx tlsDaysLeft must remain untouched (still 11).
	detailAfter, err := store.GetHostDetail(context.Background(), "host-online", time.Unix(currentTime.Load(), 0).UTC(), 10)
	if err != nil || len(detailAfter.NginxSites) == 0 || detailAfter.NginxSites[0].TLSDaysLeft == nil || *detailAfter.NginxSites[0].TLSDaysLeft != 11 {
		t.Fatalf("probe read-only TLS observation was mutated: %+v (%v)", detailAfter, err)
	}

	// Guardrail 3: Safe delete target & certificate -> ZERO upstream calls to 1Panel!
	callsBeforeDelete := upstreamCalls.Load()
	delTargetRec := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/"+cert.ID+"/targets/"+createdOnline.Target.ID, protocol.DeleteCertificateDeployTargetRequest{
		ViaConfirmation: true,
		Actor:           "ops-admin",
	}, headers)
	if delTargetRec.Code != http.StatusOK {
		t.Fatalf("delete target failed: %d %s", delTargetRec.Code, delTargetRec.Body.String())
	}
	delCertRec := doJSONReq(t, srv, http.MethodDelete, "/api/v1/certificates/"+cert.ID, protocol.DeleteManagedCertificateRequest{
		ViaConfirmation: true,
		Actor:           "ops-admin",
	}, headers)
	if delCertRec.Code != http.StatusOK {
		t.Fatalf("delete cert failed: %d %s", delCertRec.Code, delCertRec.Body.String())
	}
	if upstreamCalls.Load() != callsBeforeDelete {
		t.Fatalf("deleting target/certificate must NEVER call 1Panel; calls went from %d to %d", callsBeforeDelete, upstreamCalls.Load())
	}
}

func TestOnePanelSiteTarget_DispatchGateSerializesWithPluginToggleAndRebind(t *testing.T) {
	t.Run("rechecks plugin disable and binding change before write", func(t *testing.T) {
		for _, scenario := range []struct {
			name       string
			wantStatus int
			wantErr    string
		}{
			{"plugin disabled mid-flight", http.StatusForbidden, "plugin_disabled"},
			{"binding rotated mid-flight", http.StatusConflict, ""},
		} {
			t.Run(scenario.name, func(t *testing.T) {
				entered, resume := make(chan struct{}, 1), make(chan struct{})
				var once sync.Once
				unblock := func() { once.Do(func() { close(resume) }) }
				var uploadCalls atomic.Int32

				panelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case "/api/v2/websites/ssl/search":
						entered <- struct{}{}
						<-resume
						writeJSON(w, http.StatusOK, map[string]any{
							"code": 200,
							"data": map[string]any{
								"total": 1,
								"items": []map[string]any{{"id": 55, "primaryDomain": "gate.deploy.test"}},
							},
						})
					case "/api/v2/websites/ssl/upload":
						uploadCalls.Add(1)
						writeJSON(w, http.StatusOK, map[string]any{"code": 200})
					default:
						http.NotFound(w, r)
					}
				}))
				defer panelSrv.Close()
				defer unblock()

				now := time.Unix(1796112000, 0).UTC()
				srv, store, headers := newCertificatesTestServer(t)
				srv.SetClock(func() time.Time { return now })
				ca := newMockACMEServer(t)
				dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"deploy.test": "zone-deploy-1"})

				cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "gate.deploy.test")
				registerTestHostWithProbe(t, srv, store, headers, "host-gate", "gate-host", "10.20.0.5", "root", now, true)
				saveHostOnePanelSettingsForTest(t, srv, headers, "host-gate", panelSrv.URL, "v2", "", "initial-key")

				createRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
					Name:       "Gate SSL #55",
					TargetType: protocol.CertDeployTargetTypeOnePanelSite,
					HostID:     "host-gate",
					Config: mustMarshalTargetConfig(t, protocol.OnePanelSiteTargetConfig{
						DeployMode: protocol.CertOnePanelDeployModeSSLID,
						SSLID:      55,
					}),
				}, headers)
				var created protocol.CertificateDeployTargetMutationResponse
				_ = json.Unmarshal(createRec.Body.Bytes(), &created)

				done := make(chan *httptest.ResponseRecorder, 1)
				go func() {
					done <- doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+created.Target.ID+"/deploy", protocol.DeployCertificateRequest{
						ViaConfirmation: true,
						Actor:           "ops-admin",
					}, headers)
				}()

				awaitOnePanelValue(t, entered)
				if scenario.name == "plugin disabled mid-flight" {
					disable := false
					if rec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{Enabled: &disable}, headers); rec.Code != http.StatusOK {
						t.Fatalf("disable mid-flight failed: %d %s", rec.Code, rec.Body.String())
					}
				} else {
					if rec := doJSONReq(t, srv, http.MethodPut, "/api/v1/plugins/one-panel/settings?hostId=host-gate", protocol.UpdatePluginSettingsRequest{
						Secrets: map[string]string{"apiKey": "rotated-key"},
					}, headers); rec.Code != http.StatusOK {
						t.Fatalf("rotate key mid-flight failed: %d %s", rec.Code, rec.Body.String())
					}
				}
				unblock()

				res := awaitOnePanelValue(t, done)
				if res.Code != scenario.wantStatus {
					t.Fatalf("expected status %d, got %d %s", scenario.wantStatus, res.Code, res.Body.String())
				}
				var deployResp protocol.DeployCertificateResponse
				_ = json.Unmarshal(res.Body.Bytes(), &deployResp)
				if deployResp.OK || deployResp.AuditLog == nil || deployResp.AuditLog.Result != protocol.AuditResultBlocked {
					t.Fatalf("expected blocked deploy with blocked audit, got %+v", deployResp)
				}
				if scenario.wantErr != "" && (deployResp.Error != scenario.wantErr || deployResp.Target == nil || deployResp.Target.Status != protocol.CertDeployTargetStatusFailed) {
					t.Fatalf("expected error %q with target status failed, got error=%q target=%+v", scenario.wantErr, deployResp.Error, deployResp.Target)
				}
				if uploadCalls.Load() != 0 {
					t.Fatalf("stale write reached 1Panel upload endpoint: %d calls", uploadCalls.Load())
				}
			})
		}
	})

	t.Run("blocks concurrent plugin toggle and host rebind while upload is in-flight", func(t *testing.T) {
		entered, resume := make(chan struct{}, 1), make(chan struct{})
		var once sync.Once
		unblock := func() { once.Do(func() { close(resume) }) }

		panelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v2/websites/ssl/search":
				writeJSON(w, http.StatusOK, map[string]any{
					"code": 200,
					"data": map[string]any{
						"total": 1,
						"items": []map[string]any{{"id": 66, "primaryDomain": "lock.deploy.test"}},
					},
				})
			case "/api/v2/websites/ssl/upload":
				entered <- struct{}{}
				<-resume
				writeJSON(w, http.StatusOK, map[string]any{"code": 200})
			default:
				http.NotFound(w, r)
			}
		}))
		defer panelSrv.Close()
		defer unblock()

		now := time.Unix(1796112000, 0).UTC()
		srv, store, headers := newCertificatesTestServer(t)
		srv.SetClock(func() time.Time { return now })
		ca := newMockACMEServer(t)
		dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"deploy.test": "zone-deploy-1"})

		cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "lock.deploy.test")
		registerTestHostWithProbe(t, srv, store, headers, "host-lock", "lock-host", "10.20.0.6", "root", now, true)
		saveHostOnePanelSettingsForTest(t, srv, headers, "host-lock", panelSrv.URL, "v2", "", "lock-key")

		createRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
			Name:       "Lock SSL #66",
			TargetType: protocol.CertDeployTargetTypeOnePanelSite,
			HostID:     "host-lock",
			Config: mustMarshalTargetConfig(t, protocol.OnePanelSiteTargetConfig{
				DeployMode: protocol.CertOnePanelDeployModeSSLID,
				SSLID:      66,
			}),
		}, headers)
		var created protocol.CertificateDeployTargetMutationResponse
		_ = json.Unmarshal(createRec.Body.Bytes(), &created)

		done := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			done <- doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+created.Target.ID+"/deploy", protocol.DeployCertificateRequest{
				ViaConfirmation: true,
				Actor:           "ops-admin",
			}, headers)
		}()

		awaitOnePanelValue(t, entered)

		// While upload is in-flight, plugin toggle and host rebind must be rejected with 409 Conflict!
		disable := false
		if rec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{Enabled: &disable}, headers); rec.Code != http.StatusConflict {
			t.Fatalf("expected 409 for plugin toggle during cert upload, got %d %s", rec.Code, rec.Body.String())
		}
		if rec := doJSONReq(t, srv, http.MethodPut, "/api/v1/plugins/one-panel/settings?hostId=host-lock", protocol.UpdatePluginSettingsRequest{
			Secrets: map[string]string{"apiKey": "rotated-while-busy"},
		}, headers); rec.Code != http.StatusConflict {
			t.Fatalf("expected 409 for host rebind during cert upload, got %d %s", rec.Code, rec.Body.String())
		}

		unblock()
		if res := awaitOnePanelValue(t, done); res.Code != http.StatusOK {
			t.Fatalf("cert upload should succeed after unblock: %d %s", res.Code, res.Body.String())
		}

		// After completion, dispatch gate must be released cleanly.
		if rec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{Enabled: &disable}, headers); rec.Code != http.StatusOK {
			t.Fatalf("plugin toggle remained locked after cert upload finished: %d %s", rec.Code, rec.Body.String())
		}
	})
}

func TestOnePanelSiteTarget_ConfigValidationDestinationResetAndErrorPaths(t *testing.T) {
	now := time.Unix(1796112000, 0).UTC()
	srv, store, headers := newCertificatesTestServer(t)
	srv.SetClock(func() time.Time { return now })
	ca := newMockACMEServer(t)
	dnsSrv := newMockMultiDNSHTTPServer(t, map[string]string{"deploy.test": "zone-deploy-1"})

	cert := seedIssuedCertForDeployTest(t, srv, headers, ca, dnsSrv, "val.deploy.test")
	registerTestHostWithProbe(t, srv, store, headers, "host-val", "val-host", "10.20.0.7", "root", now, true)

	// Invalid configs must be rejected with 400.
	invalidCfgs := []protocol.OnePanelSiteTargetConfig{
		{DeployMode: "console_ssl", SSLID: 1},
		{DeployMode: protocol.CertOnePanelDeployModeSSLID, SSLID: 0},
		{DeployMode: protocol.CertOnePanelDeployModeWebsiteID, WebsiteID: 0},
		{DeployMode: protocol.CertOnePanelDeployModeSSLID, SSLID: 1, Description: "bad\nline"},
	}
	for _, cfg := range invalidCfgs {
		rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
			Name:       "Invalid",
			TargetType: protocol.CertDeployTargetTypeOnePanelSite,
			HostID:     "host-val",
			Config:     mustMarshalTargetConfig(t, cfg),
		}, headers)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("config %+v: expected 400, got %d %s", cfg, rec.Code, rec.Body.String())
		}
	}

	// Create valid target on host without 1Panel settings -> deploy fails cleanly with 400.
	enable := true
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{Enabled: &enable}, headers)

	createRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets", protocol.UpsertCertificateDeployTargetRequest{
		Name:       "Val SSL #10",
		TargetType: protocol.CertDeployTargetTypeOnePanelSite,
		HostID:     "host-val",
		Config: mustMarshalTargetConfig(t, protocol.OnePanelSiteTargetConfig{
			DeployMode: protocol.CertOnePanelDeployModeSSLID,
			SSLID:      10,
		}),
	}, headers)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create valid target failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var created protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)

	unconfDeploy := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+created.Target.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
	}, headers)
	if unconfDeploy.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unconfigured host 1Panel, got %d %s", unconfDeploy.Code, unconfDeploy.Body.String())
	}

	// Configure mock panel, succeed once (status=synced), then verify PUT updating
	// description keeps synced while changing sslId resets to idle.
	var failAuth atomic.Bool
	panelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failAuth.Load() {
			writeJSON(w, http.StatusOK, map[string]any{"code": 401, "message": "denied val-secret-key"})
			return
		}
		if r.URL.Path == "/api/v2/websites/ssl/search" {
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 200,
				"data": map[string]any{"total": 1, "items": []map[string]any{{"id": 10, "primaryDomain": "val.deploy.test"}}},
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"code": 200})
	}))
	defer panelSrv.Close()
	saveHostOnePanelSettingsForTest(t, srv, headers, "host-val", panelSrv.URL, "v2", "", "val-secret-key")

	okDeploy := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+created.Target.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
	}, headers)
	if okDeploy.Code != http.StatusOK {
		t.Fatalf("deploy failed: %d %s", okDeploy.Code, okDeploy.Body.String())
	}

	// Update description only -> stays synced.
	sameDestRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/"+cert.ID+"/targets/"+created.Target.ID, protocol.UpsertCertificateDeployTargetRequest{
		Name:       "Val SSL #10 Renamed",
		TargetType: protocol.CertDeployTargetTypeOnePanelSite,
		HostID:     "host-val",
		Config: mustMarshalTargetConfig(t, protocol.OnePanelSiteTargetConfig{
			DeployMode:  protocol.CertOnePanelDeployModeSSLID,
			SSLID:       10,
			Description: "Updated Note",
		}),
	}, headers)
	if sameDestRec.Code != http.StatusOK {
		t.Fatalf("update description failed: %d %s", sameDestRec.Code, sameDestRec.Body.String())
	}
	var sameDestResp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(sameDestRec.Body.Bytes(), &sameDestResp)
	if sameDestResp.Target.Status != protocol.CertDeployTargetStatusSynced {
		t.Fatalf("non-destination update should preserve synced, got %q", sameDestResp.Target.Status)
	}

	// Change sslId from 10 to 11 -> resets to idle & clears fingerprint.
	newDestRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/certificates/"+cert.ID+"/targets/"+created.Target.ID, protocol.UpsertCertificateDeployTargetRequest{
		Name:       "Val SSL #11",
		TargetType: protocol.CertDeployTargetTypeOnePanelSite,
		HostID:     "host-val",
		Config: mustMarshalTargetConfig(t, protocol.OnePanelSiteTargetConfig{
			DeployMode: protocol.CertOnePanelDeployModeSSLID,
			SSLID:      11,
		}),
	}, headers)
	if newDestRec.Code != http.StatusOK {
		t.Fatalf("update sslId failed: %d %s", newDestRec.Code, newDestRec.Body.String())
	}
	var newDestResp protocol.CertificateDeployTargetMutationResponse
	_ = json.Unmarshal(newDestRec.Body.Bytes(), &newDestResp)
	if newDestResp.Target.Status != protocol.CertDeployTargetStatusIdle || newDestResp.Target.LastDeployedFingerprint != "" || !newDestResp.Target.NeedsSync {
		t.Fatalf("changing sslId should reset deploy state, got %+v", newDestResp.Target)
	}

	// Upstream 401 auth error returns 502 and never leaks API key.
	failAuth.Store(true)
	authFailRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/certificates/"+cert.ID+"/targets/"+created.Target.ID+"/deploy", protocol.DeployCertificateRequest{
		ViaConfirmation: true,
	}, headers)
	if authFailRec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on upstream auth failure, got %d %s", authFailRec.Code, authFailRec.Body.String())
	}
	if strings.Contains(authFailRec.Body.String(), "val-secret-key") {
		t.Fatalf("auth failure leaked API key: %s", authFailRec.Body.String())
	}
}
