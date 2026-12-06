package ohpd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	onePanelTestAdmin  = "ohp-test-admin"
	onePanelTestKey    = "local-panel-test-key"
	onePanelTestHost   = "/api/v1/hosts/panel-host/one-panel/"
	onePanelTestConfig = "/api/v1/plugins/one-panel/settings?hostId=panel-host"
)

func newOnePanelTestRequest(t *testing.T) (*Server, func(string, string, any, int) *httptest.ResponseRecorder) {
	t.Helper()
	cfg := DefaultConfig()
	cfg.AdminKey = onePanelTestAdmin
	cfg.SecretKeyHex = testPluginSecretKeyHex
	srv := NewServer(cfg, NewMemStore())
	srv.SetClock(func() time.Time { return time.Unix(1796112000, 0) })
	if err := srv.SyncRegisteredPlugins(context.Background()); err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, body any, want int) *httptest.ResponseRecorder {
		t.Helper()
		rec := doJSONReq(t, srv, method, path, body, map[string]string{HeaderAdminKey: onePanelTestAdmin})
		if rec.Code != want {
			t.Fatalf("%s %s: got %d, want %d; body: %s", method, path, rec.Code, want, rec.Body)
		}
		return rec
	}
	request(http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID: "panel-host", Name: "Panel test host", Region: "test", IP: "192.0.2.1", OS: "Linux",
	}, http.StatusCreated)
	return srv, request
}

func TestOnePanelManifestRegistersBothHostTabs(t *testing.T) {
	plugin, ok := GetRegisteredPlugin(onePanelPluginID)
	if !ok {
		t.Fatal("1Panel plugin is not registered")
	}
	manifest := plugin.Manifest()
	if manifest.DefaultEnabled || manifest.Scope != PluginScopeHost ||
		strings.Join(manifest.Contributes.HostTabs, "/") != "1Panel/站点" {
		t.Fatalf("unexpected 1Panel manifest: %+v", manifest)
	}
}

func TestOnePanelUsesHostScopedCredentialsForReadOnlyConnection(t *testing.T) {
	for _, tt := range []struct {
		setting, version, path, token, signature, keyID string
	}{
		{"panelVersion", "v1.10.33-lts", "/api/v1/dashboard/base/os", "0a9677b3d78c67ffa77cee001bd3cb88", "", ""},
		{"panelVersion", "v2.4.2", "/api/v2/dashboard/base/os", "c0b7eee52e7a6fe9dcb3d052fb9bea0fd41a8ff72f42ec02e1ee8994fc8153d9", "hmac-sha256", "test-key-id"},
		{"apiVersion", "v2", "/api/v2/dashboard/base/os", "0a9677b3d78c67ffa77cee001bd3cb88", "", ""},
	} {
		t.Run(tt.version, func(t *testing.T) {
			panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.RequestURI() != tt.path {
					t.Errorf("unexpected panel request: %s %s", r.Method, r.URL)
					http.NotFound(w, r)
					return
				}
				for name, want := range map[string]string{
					"1Panel-Timestamp": "1796112000", "1Panel-Token": tt.token,
					"1Panel-Signature-Version": tt.signature, "1Panel-Key-ID": tt.keyID,
					"Authorization": "", "Cookie": "", "CurrentNode": "",
				} {
					if got := r.Header.Get(name); got != want {
						t.Errorf("%s: got %q, want %q", name, got, want)
					}
				}
				writeJSON(w, http.StatusOK, json.RawMessage(`{"code":200,"message":"","data":{"os":"linux","platform":"debian"}}`))
			}))
			defer panel.Close()

			srv, request := newOnePanelTestRequest(t)
			if got := doJSONReq(t, srv, http.MethodPost, onePanelTestHost+"test", nil, nil); got.Code != http.StatusUnauthorized {
				t.Fatalf("expected administrator gate, got %d", got.Code)
			}
			if got := doJSONReq(t, srv.ProbeOnlyHandler(), http.MethodPost, onePanelTestHost+"test", nil, nil); got.Code != http.StatusNotFound {
				t.Fatalf("unexpected probe route: %d", got.Code)
			}
			if got := request(http.MethodPost, onePanelTestHost+"test", nil, http.StatusForbidden); !strings.Contains(got.Body.String(), "plugin_disabled") {
				t.Fatalf("expected disabled plugin response: %s", got.Body)
			}
			enabled := true
			request(http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{Enabled: &enabled}, http.StatusOK)
			request(http.MethodPost, onePanelTestHost+"test", nil, http.StatusBadRequest)
			config := protocol.UpdatePluginSettingsRequest{
				Config:  map[string]string{"panelUrl": panel.URL, tt.setting: tt.version, "keyId": tt.keyID},
				Secrets: map[string]string{"apiKey": onePanelTestKey},
			}
			for _, got := range []*httptest.ResponseRecorder{
				request(http.MethodPut, onePanelTestConfig, config, http.StatusOK),
				request(http.MethodGet, onePanelTestConfig, nil, http.StatusOK),
			} {
				if strings.Contains(got.Body.String(), onePanelTestKey) || !strings.Contains(got.Body.String(), "loca...-key") {
					t.Fatalf("expected only a masked key in plugin settings: %s", got.Body)
				}
			}
			got := request(http.MethodPost, onePanelTestHost+"test", nil, http.StatusOK)
			var result struct {
				OK       bool   `json:"ok"`
				OS       string `json:"os"`
				Platform string `json:"platform"`
			}
			if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil || !result.OK || result.OS != "linux" || result.Platform != "debian" {
				t.Fatalf("unexpected connection response: %s (%v)", got.Body, err)
			}
			if strings.Contains(got.Body.String(), tt.token) {
				t.Fatal("panel signature must stay in the control plane")
			}
		})
	}
}

func TestOnePanelListsAppsWithoutSyncAndReportsPositiveOpenRestyResponse(t *testing.T) {
	for _, tt := range []struct {
		name, version, response string
		responsive              bool
	}{
		{"v1 状态字段为字符串", "v1", `{"code":200,"data":{"active":"1"}}`, true},
		{"v2 状态字段为数字", "v2", `{"code":200,"data":{"active":2}}`, true},
		{"空状态不证明已响应", "v2", `{"code":200,"data":{"active":0}}`, false},
		{"状态接口不可用不影响应用名录", "v2", `{"code":404}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			items := make([]map[string]any, 0, 51)
			for id := 1; id < 50; id++ {
				items = append(items, map[string]any{"id": id, "key": "redis", "name": fmt.Sprintf("cache-%d", id)})
			}
			items = append(items,
				map[string]any{"id": 50, "key": "ollama", "name": "test-ollama"},
				map[string]any{"id": 51, "key": "openresty", "name": "test-web", "env": map[string]string{"password": "fixture-app-secret"}},
			)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.RequestURI() {
				case "GET /api/" + tt.version + "/apps/installed/list":
					writeJSON(w, http.StatusOK, map[string]any{"code": 200, "data": items})
				case "GET /api/" + tt.version + "/openresty/status":
					writeJSON(w, http.StatusOK, json.RawMessage(tt.response))
				default:
					t.Errorf("unexpected panel route: %s %s", r.Method, r.URL)
					http.NotFound(w, r)
				}
			}))
			defer upstream.Close()
			_, request := newOnePanelTestRequest(t)
			enabled := true
			request(http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{Enabled: &enabled}, http.StatusOK)
			request(http.MethodPut, onePanelTestConfig, protocol.UpdatePluginSettingsRequest{
				Config: map[string]string{"panelUrl": upstream.URL, "apiVersion": tt.version}, Secrets: map[string]string{"apiKey": onePanelTestKey},
			}, http.StatusOK)
			first := request(http.MethodGet, onePanelTestHost+"apps?page=1", nil, http.StatusOK)
			if !strings.Contains(first.Body.String(), `"appKey":"ollama"`) || strings.Contains(first.Body.String(), `"openRestyResponsive"`) {
				t.Fatalf("expected Ollama without querying or inferring its state: %s", first.Body)
			}
			got := request(http.MethodGet, onePanelTestHost+"apps?page=2", nil, http.StatusOK)
			var page struct {
				Total int `json:"total"`
				Items []struct {
					AppKey     string `json:"appKey"`
					Responsive *bool  `json:"openRestyResponsive"`
				} `json:"items"`
			}
			if err := json.Unmarshal(got.Body.Bytes(), &page); err != nil || page.Total != 51 || len(page.Items) != 1 || page.Items[0].AppKey != "openresty" {
				t.Fatalf("expected the OpenResty installation on page 2: %s (%v)", got.Body, err)
			}
			responsive := page.Items[0].Responsive
			if (tt.responsive && (responsive == nil || !*responsive)) || (!tt.responsive && responsive != nil) {
				t.Fatalf("expected only a confirmed OpenResty response to be reported: %s", got.Body)
			}
			if strings.Contains(got.Body.String(), "fixture-app-secret") {
				t.Fatalf("raw app configuration must not be returned: %s", got.Body)
			}
		})
	}
}

func TestOnePanelRequiresFreshCredentialsWhenRebinding(t *testing.T) {
	_, request := newOnePanelTestRequest(t)
	binding := func(address, apiVersion string, secrets map[string]string, status int) protocol.PluginSettingsDTO {
		t.Helper()
		got := request(http.MethodPut, onePanelTestConfig, protocol.UpdatePluginSettingsRequest{
			Config: map[string]string{"panelUrl": address, "apiVersion": apiVersion}, Secrets: secrets,
		}, status)
		if status != http.StatusOK {
			if !strings.Contains(got.Body.String(), "重新输入") {
				t.Fatalf("missing rebind guidance: %s", got.Body)
			}
			return protocol.PluginSettingsDTO{}
		}
		var result protocol.PluginSettingsDTO
		if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}

	const previousAddress = "https://panel.example.test"
	const newAddress = "https://new-panel.example.test"
	initial := binding(previousAddress+"/", "v1", map[string]string{"apiKey": onePanelTestKey}, http.StatusOK)
	sameOrigin := binding(previousAddress, "v2", nil, http.StatusOK)
	if sameOrigin.Config["apiVersion"] != "v2" || sameOrigin.SecretsMasked["apiKey"] != initial.SecretsMasked["apiKey"] {
		t.Fatalf("changing only the API generation must preserve the key: %+v", sameOrigin.Config)
	}
	binding(newAddress, "v2", nil, http.StatusBadRequest)
	binding(newAddress, "v2", map[string]string{"apiKey": "   "}, http.StatusBadRequest)
	got := request(http.MethodGet, onePanelTestConfig, nil, http.StatusOK)
	var persisted protocol.PluginSettingsDTO
	if err := json.Unmarshal(got.Body.Bytes(), &persisted); err != nil || persisted.Config["panelUrl"] != previousAddress || persisted.SecretsMasked["apiKey"] != initial.SecretsMasked["apiKey"] {
		t.Fatalf("refused rebind must preserve the complete existing binding: %s (%v)", got.Body, err)
	}
	updated := binding(newAddress, "v2", map[string]string{"apiKey": "new-panel-fixture-key"}, http.StatusOK)
	if updated.Config["panelUrl"] != newAddress || updated.SecretsMasked["apiKey"] == initial.SecretsMasked["apiKey"] {
		t.Fatal("address and replacement key must save together")
	}
}

func TestOnePanelUsesSettingsScopeValidationForHostRoutes(t *testing.T) {
	_, request := newOnePanelTestRequest(t)
	const hostID = "lab node"
	request(http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID: hostID, Name: "Existing lab node", Region: "test", IP: "192.0.2.2", OS: "Linux",
	}, http.StatusCreated)
	enabled := true
	request(http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{Enabled: &enabled}, http.StatusOK)
	settings := request(http.MethodGet, "/api/v1/plugins/one-panel/settings?hostId="+url.QueryEscape(hostID), nil, http.StatusBadRequest)
	query := request(http.MethodPost, "/api/v1/hosts/"+url.PathEscape(hostID)+"/one-panel/test", nil, http.StatusBadRequest)
	if !strings.Contains(query.Body.String(), "invalid hostId parameter") || query.Body.String() != settings.Body.String() {
		t.Fatalf("inconsistent host validation: settings=%s route=%s", settings.Body, query.Body)
	}
}

func TestOnePanelPaginatesWebsitesAndReadsFullSiteBindings(t *testing.T) {
	for _, panel := range []struct{ version, prefix string }{
		{"v1", "/api/v1"}, {"v2", "/api/v2"},
	} {
		t.Run(panel.version, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "POST " + panel.prefix + "/websites/search":
					var body struct {
						Page, PageSize int
						OrderBy, Order string
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.PageSize != 50 || body.OrderBy != "created_at" || body.Order != "descending" {
						t.Errorf("invalid website paging request: %+v, %v", body, err)
						http.Error(w, "invalid paging request", http.StatusBadRequest)
						return
					}
					var rows []map[string]any
					switch body.Page {
					case 1:
						rows = make([]map[string]any, 0, 50)
						for id := 1; id <= 50; id++ {
							rows = append(rows, map[string]any{"id": id, "primaryDomain": fmt.Sprintf("site-%d.example.test", id), "status": "Running"})
						}
					case 2:
						rows = []map[string]any{{"id": 73, "appInstallId": 17, "primaryDomain": "example.test", "alias": "fixture-site", "type": "static", "status": "Stopped", "protocol": "HTTP"}}
					default:
						t.Errorf("unexpected website page: %d", body.Page)
						http.Error(w, "unexpected page", http.StatusBadRequest)
						return
					}
					writeJSON(w, http.StatusOK, map[string]any{"code": 200, "data": map[string]any{"total": 51, "items": rows}})
				case "GET " + panel.prefix + "/websites/domains/73":
					writeJSON(w, http.StatusOK, json.RawMessage(`{"code":200,"data":[{"id":71,"websiteId":73,"domain":"www.example.test","port":80},{"id":72,"websiteId":73,"domain":"www.example.test","port":443,"ssl":true},{"id":73,"websiteId":73,"domain":"other.example.test","port":80}]}`))
				default:
					t.Errorf("unexpected panel request: %s %s", r.Method, r.URL)
					http.NotFound(w, r)
				}
			}))
			defer upstream.Close()
			_, request := newOnePanelTestRequest(t)
			enabled := true
			request(http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{Enabled: &enabled}, http.StatusOK)
			request(http.MethodPut, onePanelTestConfig, protocol.UpdatePluginSettingsRequest{
				Config: map[string]string{"panelUrl": upstream.URL, "apiVersion": panel.version, "panelVersion": "v1.10.33-lts"}, Secrets: map[string]string{"apiKey": onePanelTestKey},
			}, http.StatusOK)
			type website struct {
				ID            uint64 `json:"id"`
				PrimaryDomain string `json:"primaryDomain"`
				Status        string `json:"status"`
			}
			websites := func(path string, wantCount int) []website {
				t.Helper()
				response := request(http.MethodGet, onePanelTestHost+path, nil, http.StatusOK)
				var page struct {
					Total int       `json:"total"`
					Items []website `json:"items"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || page.Total != 51 || len(page.Items) != wantCount {
					t.Fatalf("unexpected website page: %s (%v)", response.Body, err)
				}
				return page.Items
			}
			first := websites("websites", 50)
			second := websites("websites?page=2", 1)[0]
			if first[0].ID != 1 || first[49].ID != 50 || second != (website{ID: 73, PrimaryDomain: "example.test", Status: "Stopped"}) {
				t.Fatalf("expected distinct website pages: page 1 starts at %d ends at %d, page 2=%+v", first[0].ID, first[49].ID, second)
			}
			got := request(http.MethodGet, onePanelTestHost+fmt.Sprintf("websites/%d/domains", second.ID), nil, http.StatusOK)
			var result struct {
				Items []struct {
					Domain string `json:"domain"`
					Port   int    `json:"port"`
				} `json:"items"`
			}
			if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil || len(result.Items) != 3 || result.Items[0].Domain != "www.example.test" || result.Items[0].Port != 80 || result.Items[1].Domain != "www.example.test" || result.Items[1].Port != 443 || result.Items[2].Domain != "other.example.test" {
				t.Fatalf("expected all bound domain/port pairs: %s (%v)", got.Body, err)
			}
			request(http.MethodGet, onePanelTestHost+"websites/0/domains", nil, http.StatusBadRequest)
		})
	}
}

func TestOnePanelDistinguishesEmptySitesAndUpstreamFailures(t *testing.T) {
	for _, tt := range []struct {
		name, version, response, want string
		status                        int
	}{
		{"v1 未检测到 OpenResty", "v1.10.33-lts", `{"code":200,"data":{"total":0,"items":null}}`, `"openRestyNotDetected":true`, http.StatusOK},
		{"v2 无站点", "v2.4.2", `{"code":200,"data":{"total":0,"items":null}}`, `"items":[]`, http.StatusOK},
		{"应用码拒绝认证", "v2.4.2", `{"code":401,"message":"fixture-upstream-detail"}`, "拒绝 API 鉴权", http.StatusBadGateway},
		{"提前空页", "v2.4.2", `{"code":200,"data":{"total":1,"items":null}}`, "无法使用的结果", http.StatusBadGateway},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == "/api/v1/apps/installed/list" {
					writeJSON(w, http.StatusOK, json.RawMessage(`{"code":200,"data":[{"id":42,"name":"cache","key":"redis"}]}`))
					return
				}
				if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/websites/search") {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
					http.NotFound(w, r)
					return
				}
				writeJSON(w, http.StatusOK, json.RawMessage(tt.response))
			}))
			defer upstream.Close()
			_, request := newOnePanelTestRequest(t)
			enabled := true
			request(http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{Enabled: &enabled}, http.StatusOK)
			request(http.MethodPut, onePanelTestConfig, protocol.UpdatePluginSettingsRequest{
				Config: map[string]string{"panelUrl": upstream.URL, "panelVersion": tt.version}, Secrets: map[string]string{"apiKey": onePanelTestKey},
			}, http.StatusOK)
			got := request(http.MethodGet, onePanelTestHost+"websites", nil, tt.status)
			if !strings.Contains(got.Body.String(), tt.want) || strings.Contains(got.Body.String(), "fixture-upstream-detail") {
				t.Fatalf("unexpected result: %s", got.Body)
			}
		})
	}
}

func TestOnePanelRechecksEmptyV1SitesAfterOpenRestyIsDetected(t *testing.T) {
	const emptySites = `{"code":200,"data":{"total":0,"items":null}}`
	const restoredSites = `{"code":200,"data":{"total":1,"items":[{"id":73,"primaryDomain":"restored.example.test","status":"Running"}]}}`
	const installed = `{"code":200,"data":[{"id":42,"name":"web","key":"openresty"}]}`
	const missing = `{"code":200,"data":null}`
	for _, tt := range []struct {
		name, retry, secondInventory, want string
	}{
		{"站点在重查时可见", restoredSites, "", `"primaryDomain":"restored.example.test"`},
		{"安装记录稳定且站点为空", emptySites, installed, `"items":[]`},
		{"安装记录在重查期间消失", emptySites, missing, `"openRestyNotDetected":true`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var siteQueries, appQueries atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "POST /api/v1/websites/search":
					if siteQueries.Add(1) == 1 {
						writeJSON(w, http.StatusOK, json.RawMessage(emptySites))
						return
					}
					writeJSON(w, http.StatusOK, json.RawMessage(tt.retry))
				case "GET /api/v1/apps/installed/list":
					if appQueries.Add(1) == 1 {
						writeJSON(w, http.StatusOK, json.RawMessage(installed))
						return
					}
					if tt.secondInventory == "" {
						t.Error("a nonempty site result should not recheck the installation")
						http.NotFound(w, r)
						return
					}
					writeJSON(w, http.StatusOK, json.RawMessage(tt.secondInventory))
				default:
					t.Errorf("unexpected panel route: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer upstream.Close()
			_, request := newOnePanelTestRequest(t)
			enabled := true
			request(http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{Enabled: &enabled}, http.StatusOK)
			request(http.MethodPut, onePanelTestConfig, protocol.UpdatePluginSettingsRequest{
				Config: map[string]string{"panelUrl": upstream.URL, "apiVersion": "v1"}, Secrets: map[string]string{"apiKey": onePanelTestKey},
			}, http.StatusOK)
			got := request(http.MethodGet, onePanelTestHost+"websites", nil, http.StatusOK)
			if siteQueries.Load() != 2 || !strings.Contains(got.Body.String(), tt.want) ||
				(tt.secondInventory == installed && strings.Contains(got.Body.String(), `"openRestyNotDetected"`)) {
				t.Fatalf("unexpected result after confirming OpenResty availability: %s", got.Body)
			}
		})
	}
}

func TestOnePanelRejectsUnknownAPIGenerationsAndDoesNotFollowRedirects(t *testing.T) {
	var contacts atomic.Int32
	redirected := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("panel credentials must never follow redirects: %s", r.URL)
		w.WriteHeader(http.StatusOK)
	}))
	defer redirected.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contacts.Add(1)
		http.Redirect(w, r, redirected.URL, http.StatusFound)
	}))
	defer upstream.Close()

	srv, request := newOnePanelTestRequest(t)
	enabled := true
	request(http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{Enabled: &enabled}, http.StatusOK)
	unknown := protocol.UpdatePluginSettingsRequest{
		Config: map[string]string{"panelUrl": upstream.URL, "apiVersion": "v3", "panelVersion": "v2.4.2"}, Secrets: map[string]string{"apiKey": onePanelTestKey},
	}
	if resp := request(http.MethodPut, onePanelTestConfig, unknown, http.StatusBadRequest); !strings.Contains(resp.Body.String(), "API 代际") {
		t.Fatalf("an unknown API generation must be rejected when saved: %s", resp.Body)
	}
	// 旧版本可能已保存未知代际；读取时同样不得回退到旧字段。
	request(http.MethodPut, onePanelTestConfig, protocol.UpdatePluginSettingsRequest{
		Config: map[string]string{"panelUrl": upstream.URL, "apiVersion": "v2"}, Secrets: map[string]string{"apiKey": onePanelTestKey},
	}, http.StatusOK)
	rec, err := srv.store.GetPluginSetting(context.Background(), onePanelPluginID, "panel-host")
	if err != nil {
		t.Fatal(err)
	}
	rec.Config = unknown.Config
	if _, err := srv.store.UpsertPluginSetting(context.Background(), *rec, srv.now()); err != nil {
		t.Fatal(err)
	}
	resp := request(http.MethodGet, onePanelTestHost+"apps", nil, http.StatusBadRequest)
	if !strings.Contains(resp.Body.String(), "API 代际") || contacts.Load() != 0 {
		t.Fatalf("an unknown API generation must not fall back to an old setting: %s", resp.Body)
	}

	request(http.MethodPut, onePanelTestConfig, protocol.UpdatePluginSettingsRequest{
		Config: map[string]string{"panelUrl": upstream.URL, "apiVersion": "v2"},
	}, http.StatusOK)
	got := request(http.MethodPost, onePanelTestHost+"test", nil, http.StatusBadGateway)
	if !strings.Contains(got.Body.String(), "API 路径不可用") || contacts.Load() != 1 {
		t.Fatalf("redirect must be reported without a second request: %s", got.Body)
	}
	upstream.Close()
	got = request(http.MethodPost, onePanelTestHost+"test", nil, http.StatusBadGateway)
	if !strings.Contains(got.Body.String(), "无法连接") {
		t.Fatalf("network failures must not be reported as a version mismatch: %s", got.Body)
	}
}
