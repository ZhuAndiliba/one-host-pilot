package btpanel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	testCertPEM = "-----BEGIN CERTIFICATE-----\nMIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAtestcertdata1234567890\n-----END CERTIFICATE-----"
	testKeyPEM  = "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQCsecretkey998877\n-----END PRIVATE KEY-----"
)

func newTestClientForServer(t *testing.T, ts *httptest.Server) *Client {
	t.Helper()
	c, err := NewClient(ts.URL, "test-bt-api-key-12345678", false, 5*time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	c.SetClock(func() time.Time { return time.Unix(1700000123, 0).UTC() })
	return c
}

func TestGetSiteSSL(t *testing.T) {
	t.Parallel()

	t.Run("legacy enabled format and JSON redaction of PEM", func(t *testing.T) {
		t.Parallel()
		var gotSiteName string
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/site" || r.URL.Query().Get("action") != "GetSSL" {
				t.Errorf("unexpected endpoint: %s?%s", r.URL.Path, r.URL.RawQuery)
			}
			_ = r.ParseForm()
			gotSiteName = r.Form.Get("siteName")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":      true,
				"oid":         1,
				"csr":         testCertPEM,
				"key":         testKeyPEM,
				"httpTohttps": true,
				"cert_data": map[string]any{
					"issuer":   "Let's Encrypt R11",
					"notAfter": "2027-03-01",
					"endtime":  89,
					"subject":  "*.example.com",
				},
			})
		}))
		defer ts.Close()

		c := newTestClientForServer(t, ts)
		info, err := c.GetSiteSSL(context.Background(), "App.Example.COM")
		if err != nil {
			t.Fatalf("GetSiteSSL: %v", err)
		}
		if gotSiteName != "app.example.com" {
			t.Errorf("siteName sent = %q, want app.example.com", gotSiteName)
		}
		if !info.Status {
			t.Errorf("expected Status=true")
		}
		if info.CertPEM != testCertPEM || info.KeyPEM != testKeyPEM {
			t.Errorf("expected exact CertPEM and KeyPEM in struct")
		}
		if info.Issuer != "Let's Encrypt R11" || info.NotAfter != "2027-03-01" || info.Subject != "*.example.com" {
			t.Errorf("unexpected metadata: %+v", info)
		}

		// CertPEM and KeyPEM MUST NEVER serialize into JSON!
		serialized, err := json.Marshal(info)
		if err != nil {
			t.Fatalf("json.Marshal(info): %v", err)
		}
		jsonStr := string(serialized)
		if strings.Contains(jsonStr, "PRIVATE KEY") || strings.Contains(jsonStr, "secretkey998877") || strings.Contains(jsonStr, "BEGIN CERTIFICATE") {
			t.Fatalf("SiteSSLInfo JSON leaked cert/key material: %s", jsonStr)
		}
	})

	t.Run("baota 13 data envelope format", func(t *testing.T) {
		t.Parallel()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": true,
				"data": map[string]any{
					"status": true,
					"csr":    testCertPEM,
					"key":    testKeyPEM,
					"cert_data": map[string]any{
						"issuer_O": "ZeroSSL",
						"endtime":  "2027-06-15",
						"dns":      []string{"pilot.example.com", "*.example.com"},
					},
				},
			})
		}))
		defer ts.Close()

		c := newTestClientForServer(t, ts)
		info, err := c.GetSiteSSL(context.Background(), "pilot.example.com")
		if err != nil {
			t.Fatalf("GetSiteSSL 13.x: %v", err)
		}
		if !info.Status || info.Issuer != "ZeroSSL" || info.NotAfter != "2027-06-15" || info.Subject != "pilot.example.com" {
			t.Errorf("unexpected 13.x SSL info: %+v", info)
		}
	})

	t.Run("site exists with SSL disabled returns Status=false without error", func(t *testing.T) {
		t.Parallel()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":false,"oid":-1,"csr":"","key":"","type":-1,"httpTohttps":false,"cert_data":false}`))
		}))
		defer ts.Close()

		c := newTestClientForServer(t, ts)
		info, err := c.GetSiteSSL(context.Background(), "plain.example.com")
		if err != nil {
			t.Fatalf("expected nil error when site simply has SSL disabled, got %v", err)
		}
		if info.Status || info.CertPEM != "" || info.KeyPEM != "" {
			t.Errorf("expected disabled empty SiteSSLInfo, got %+v", info)
		}
	})

	t.Run("baota auth error and invalid site name", func(t *testing.T) {
		t.Parallel()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":false,"msg":"密钥校验失败"}`))
		}))
		defer ts.Close()

		c := newTestClientForServer(t, ts)
		if _, err := c.GetSiteSSL(context.Background(), "app.example.com"); !errors.Is(err, ErrPanelAPI) {
			t.Errorf("expected ErrPanelAPI, got %v", err)
		}

		for _, bad := range []string{"", "../etc/passwd", "foo bar.com", "a.com;id", "localhost", "127.0.0.1", ".example.com"} {
			if _, err := c.GetSiteSSL(context.Background(), bad); !errors.Is(err, ErrInvalidInput) {
				t.Errorf("expected ErrInvalidInput for siteName %q, got %v", bad, err)
			}
		}
	})
}

func TestCreateReverseProxySite(t *testing.T) {
	t.Parallel()

	t.Run("happy path AddSite then CreateProxy", func(t *testing.T) {
		t.Parallel()
		var steps []string
		var addWebname, addPath, addVersion, addPort, addPS string
		var proxySitename, proxyName, proxyDir, proxySite, proxyCache, proxyToDomain, proxySubfilter string

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			action := r.URL.Query().Get("action")
			steps = append(steps, r.URL.Path+"?action="+action)
			w.Header().Set("Content-Type", "application/json")

			switch action {
			case "AddSite":
				addWebname = r.Form.Get("webname")
				addPath = r.Form.Get("path")
				addVersion = r.Form.Get("version")
				addPort = r.Form.Get("port")
				addPS = r.Form.Get("ps")
				_, _ = w.Write([]byte(`{"siteStatus":true,"ftpStatus":false,"databaseStatus":false,"siteId":77}`))
			case "CreateProxy":
				proxySitename = r.Form.Get("sitename")
				proxyName = r.Form.Get("proxyname")
				proxyDir = r.Form.Get("proxydir")
				proxySite = r.Form.Get("proxysite")
				proxyCache = r.Form.Get("cache")
				proxyToDomain = r.Form.Get("todomain")
				proxySubfilter = r.Form.Get("subfilter")
				_, _ = w.Write([]byte(`{"status":true,"msg":"添加成功!"}`))
			default:
				t.Errorf("unexpected action %q", action)
			}
		}))
		defer ts.Close()

		c := newTestClientForServer(t, ts)
		res, err := c.CreateReverseProxySite(context.Background(), CreateReverseProxyRequest{
			Domain:       "pilot.example.com",
			ProxyURL:     "http://127.0.0.1:19113/",
			EnableWS:     true,
			DisableCache: true,
		})
		if err != nil {
			t.Fatalf("CreateReverseProxySite failed: %v", err)
		}

		if len(steps) != 2 || steps[0] != "/site?action=AddSite" || steps[1] != "/site?action=CreateProxy" {
			t.Fatalf("unexpected call sequence: %#v", steps)
		}
		if res.Domain != "pilot.example.com" || res.ProxyURL != "http://127.0.0.1:19113" || res.SitePath != "/www/wwwroot/pilot.example.com" {
			t.Errorf("unexpected result: %+v", res)
		}

		var webObj map[string]any
		if err := json.Unmarshal([]byte(addWebname), &webObj); err != nil || webObj["domain"] != "pilot.example.com" {
			t.Errorf("invalid webname JSON: %q", addWebname)
		}
		if addPath != "/www/wwwroot/pilot.example.com" || addVersion != "00" || addPort != "80" {
			t.Errorf("unexpected AddSite params: path=%q version=%q port=%q", addPath, addVersion, addPort)
		}
		if !strings.Contains(addPS, "http://127.0.0.1:19113") {
			t.Errorf("unexpected default ps note: %q", addPS)
		}
		if proxySitename != "pilot.example.com" || proxyName != "pilot_example_com" || proxyDir != "/" || proxySite != "http://127.0.0.1:19113" {
			t.Errorf("unexpected CreateProxy params: sitename=%q proxyname=%q dir=%q site=%q", proxySitename, proxyName, proxyDir, proxySite)
		}
		if proxyCache != "0" || proxyToDomain != "$host" || proxySubfilter != `[{"sub1":"","sub2":""}]` {
			t.Errorf("unexpected CreateProxy options: cache=%q todomain=%q subfilter=%q", proxyCache, proxyToDomain, proxySubfilter)
		}
	})

	t.Run("site already exists stops before CreateProxy", func(t *testing.T) {
		t.Parallel()
		var proxyCalled bool
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Query().Get("action") {
			case "AddSite":
				_, _ = w.Write([]byte(`{"status":false,"msg":"您添加的站点已存在!"}`))
			case "CreateProxy":
				proxyCalled = true
				_, _ = w.Write([]byte(`{"status":true}`))
			}
		}))
		defer ts.Close()

		c := newTestClientForServer(t, ts)
		_, err := c.CreateReverseProxySite(context.Background(), CreateReverseProxyRequest{
			Domain:   "dup.example.com",
			ProxyURL: "http://127.0.0.1:8080",
		})
		if !errors.Is(err, ErrPanelAPI) {
			t.Fatalf("expected ErrPanelAPI, got %v", err)
		}
		if !strings.Contains(err.Error(), "已存在") {
			t.Errorf("expected clear already-exists message, got %q", err.Error())
		}
		if proxyCalled {
			t.Errorf("CreateProxy must not be called when AddSite reports already exists")
		}
	})

	t.Run("AddSite returns siteStatus false", func(t *testing.T) {
		t.Parallel()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"siteStatus":false,"msg":"磁盘空间不足"}`))
		}))
		defer ts.Close()

		c := newTestClientForServer(t, ts)
		_, err := c.CreateReverseProxySite(context.Background(), CreateReverseProxyRequest{
			Domain:   "fail.example.com",
			ProxyURL: "http://127.0.0.1:8080",
		})
		if !errors.Is(err, ErrPanelAPI) || !strings.Contains(err.Error(), "磁盘空间不足") {
			t.Fatalf("expected ErrPanelAPI with reason, got %v", err)
		}
	})

	t.Run("CreateProxy failure reports partial creation state", func(t *testing.T) {
		t.Parallel()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Query().Get("action") {
			case "AddSite":
				_, _ = w.Write([]byte(`{"siteStatus":true,"siteId":12}`))
			case "CreateProxy":
				_, _ = w.Write([]byte(`{"status":false,"msg":"代理名称冲突"}`))
			}
		}))
		defer ts.Close()

		c := newTestClientForServer(t, ts)
		_, err := c.CreateReverseProxySite(context.Background(), CreateReverseProxyRequest{
			Domain:    "half.example.com",
			ProxyURL:  "http://127.0.0.1:9000",
			ProxyName: "custom_proxy_name_that_is_very_long_123456",
		})
		if !errors.Is(err, ErrPanelAPI) || !strings.Contains(err.Error(), "代理名称冲突") {
			t.Fatalf("expected CreateProxy ErrPanelAPI, got %v", err)
		}
	})

	t.Run("strict validation rejects bad domain and proxyUrl", func(t *testing.T) {
		t.Parallel()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Fatalf("HTTP call must not happen for invalid input")
		}))
		defer ts.Close()

		c := newTestClientForServer(t, ts)

		badDomains := []string{"", "../evil.com", "bad domain.com", "a.com;rm", "singlelabel", "127.0.0.1"}
		for _, d := range badDomains {
			if _, err := c.CreateReverseProxySite(context.Background(), CreateReverseProxyRequest{
				Domain:   d,
				ProxyURL: "http://127.0.0.1:19113",
			}); !errors.Is(err, ErrInvalidInput) {
				t.Errorf("expected ErrInvalidInput for domain %q, got %v", d, err)
			}
		}

		badProxies := []string{
			"",
			"ftp://127.0.0.1:19113",
			"http://",
			"http://:19113",
			"http://127.0.0.1:",
			"http://127.0.0.1:0",
			"http://127.0.0.1:70000",
			"http://127.0.0.1:abc",
			"http://127.0.0.1:19113\nadd_header X 1;",
			"http://127.0.0.1:19113;evil",
			"http://127.0.0.1:19113#frag",
		}
		for _, p := range badProxies {
			if _, err := c.CreateReverseProxySite(context.Background(), CreateReverseProxyRequest{
				Domain:   "ok.example.com",
				ProxyURL: p,
			}); !errors.Is(err, ErrInvalidInput) {
				t.Errorf("expected ErrInvalidInput for proxyURL %q, got %v", p, err)
			}
		}
	})
}

func TestSetSiteSSL(t *testing.T) {
	t.Parallel()

	t.Run("direct PEM deployment with ForceHTTPS", func(t *testing.T) {
		t.Parallel()
		var actions []string
		var gotType, gotSite, gotKey, gotCSR, gotHTTPS string

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			action := r.URL.Query().Get("action")
			actions = append(actions, action)
			w.Header().Set("Content-Type", "application/json")
			switch action {
			case "SetSSL":
				gotType = r.Form.Get("type")
				gotSite = r.Form.Get("siteName")
				gotKey = r.Form.Get("key")
				gotCSR = r.Form.Get("csr")
				_, _ = w.Write([]byte(`{"status":true,"msg":"部署成功"}`))
			case "HttpToHttps":
				gotHTTPS = r.Form.Get("siteName")
				_, _ = w.Write([]byte(`{"status":true,"msg":"强制HTTPS开启成功"}`))
			}
		}))
		defer ts.Close()

		c := newTestClientForServer(t, ts)
		msg, err := c.SetSiteSSL(context.Background(), SetSiteSSLRequest{
			SiteName:   "new.example.com",
			CertPEM:    testCertPEM,
			KeyPEM:     testKeyPEM,
			ForceHTTPS: true,
		})
		if err != nil {
			t.Fatalf("SetSiteSSL direct: %v", err)
		}
		if len(actions) != 2 || actions[0] != "SetSSL" || actions[1] != "HttpToHttps" {
			t.Fatalf("unexpected actions: %#v", actions)
		}
		if gotType != "1" || gotSite != "new.example.com" || gotKey != testKeyPEM || gotCSR != testCertPEM || gotHTTPS != "new.example.com" {
			t.Errorf("unexpected SetSSL/HttpToHttps form params")
		}
		if strings.Contains(msg, "PRIVATE KEY") || strings.Contains(msg, "secretkey998877") {
			t.Fatalf("SetSiteSSL message leaked private key: %q", msg)
		}
		if !strings.Contains(msg, "强制 HTTPS") {
			t.Errorf("expected ForceHTTPS note in message: %q", msg)
		}
	})

	t.Run("CopyFromSite zero-leak server-side copy + already-enabled HttpToHttps warning", func(t *testing.T) {
		t.Parallel()
		var actions []string
		var deployedKey, deployedCSR string

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			action := r.URL.Query().Get("action")
			actions = append(actions, action)
			w.Header().Set("Content-Type", "application/json")
			switch action {
			case "GetSSL":
				if r.Form.Get("siteName") != "wildcard.example.com" {
					t.Errorf("GetSSL siteName = %q, want wildcard.example.com", r.Form.Get("siteName"))
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": true,
					"csr":    testCertPEM,
					"key":    testKeyPEM,
				})
			case "SetSSL":
				deployedKey = r.Form.Get("key")
				deployedCSR = r.Form.Get("csr")
				_, _ = w.Write([]byte(`{"status":true,"msg":"保存成功"}`))
			case "HttpToHttps":
				_, _ = w.Write([]byte(`{"status":false,"msg":"当前已开启强制HTTPS"}`))
			}
		}))
		defer ts.Close()

		c := newTestClientForServer(t, ts)
		msg, err := c.SetSiteSSL(context.Background(), SetSiteSSLRequest{
			SiteName:     "pilot.example.com",
			CopyFromSite: "wildcard.example.com",
			ForceHTTPS:   true,
		})
		if err != nil {
			t.Fatalf("SetSiteSSL CopyFromSite: %v", err)
		}
		if len(actions) != 3 || actions[0] != "GetSSL" || actions[1] != "SetSSL" || actions[2] != "HttpToHttps" {
			t.Fatalf("unexpected actions: %#v", actions)
		}
		if deployedKey != testKeyPEM || deployedCSR != testCertPEM {
			t.Errorf("CopyFromSite did not forward exact PEM from source site")
		}
		if strings.Contains(msg, "PRIVATE KEY") || strings.Contains(msg, "secretkey998877") {
			t.Fatalf("CopyFromSite message leaked private key: %q", msg)
		}
		if !strings.Contains(msg, "wildcard.example.com") || !strings.Contains(msg, "已处于开启状态") {
			t.Errorf("unexpected summary message: %q", msg)
		}
	})

	t.Run("CopyFromSite fails clearly when source has no SSL", func(t *testing.T) {
		t.Parallel()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":false,"oid":-1,"csr":"","key":"","cert_data":false}`))
		}))
		defer ts.Close()

		c := newTestClientForServer(t, ts)
		_, err := c.SetSiteSSL(context.Background(), SetSiteSSLRequest{
			SiteName:     "target.example.com",
			CopyFromSite: "nossl.example.com",
		})
		if !errors.Is(err, ErrPanelAPI) || !strings.Contains(err.Error(), "nossl.example.com") {
			t.Fatalf("expected clear ErrPanelAPI for missing source SSL, got %v", err)
		}
	})

	t.Run("SetSSL error redacts echoed private key", func(t *testing.T) {
		t.Parallel()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": false,
				"msg":    "证书与私钥不匹配: " + testKeyPEM,
			})
		}))
		defer ts.Close()

		c := newTestClientForServer(t, ts)
		_, err := c.SetSiteSSL(context.Background(), SetSiteSSLRequest{
			SiteName: "bad.example.com",
			CertPEM:  testCertPEM,
			KeyPEM:   testKeyPEM,
		})
		if !errors.Is(err, ErrPanelAPI) {
			t.Fatalf("expected ErrPanelAPI, got %v", err)
		}
		if strings.Contains(err.Error(), "secretkey998877") || strings.Contains(err.Error(), "BEGIN PRIVATE KEY") {
			t.Fatalf("SetSSL error leaked private key: %s", err.Error())
		}
	})

	t.Run("HttpToHttps auth failure returns error", func(t *testing.T) {
		t.Parallel()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Query().Get("action") {
			case "SetSSL":
				_, _ = w.Write([]byte(`{"status":true}`))
			case "HttpToHttps":
				_, _ = w.Write([]byte(`{"status":false,"msg":"密钥校验失败"}`))
			}
		}))
		defer ts.Close()

		c := newTestClientForServer(t, ts)
		_, err := c.SetSiteSSL(context.Background(), SetSiteSSLRequest{
			SiteName:   "auth.example.com",
			CertPEM:    testCertPEM,
			KeyPEM:     testKeyPEM,
			ForceHTTPS: true,
		})
		if !errors.Is(err, ErrPanelAPI) || !strings.Contains(err.Error(), "密钥校验失败") {
			t.Fatalf("expected fatal auth error on HttpToHttps, got %v", err)
		}
	})

	t.Run("direct PEM validation rejects garbage", func(t *testing.T) {
		t.Parallel()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Fatalf("HTTP call must not happen on invalid PEM")
		}))
		defer ts.Close()

		c := newTestClientForServer(t, ts)
		if _, err := c.SetSiteSSL(context.Background(), SetSiteSSLRequest{
			SiteName: "ok.example.com",
			CertPEM:  "not-a-cert",
			KeyPEM:   testKeyPEM,
		}); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("expected ErrInvalidInput for invalid CertPEM, got %v", err)
		}
		if _, err := c.SetSiteSSL(context.Background(), SetSiteSSLRequest{
			SiteName: "ok.example.com",
			CertPEM:  testCertPEM,
			KeyPEM:   "not-a-key",
		}); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("expected ErrInvalidInput for invalid KeyPEM, got %v", err)
		}
	})
}
