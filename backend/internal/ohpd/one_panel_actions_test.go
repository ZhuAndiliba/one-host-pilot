package ohpd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

func TestOnePanelOperations(t *testing.T) {
	for _, version := range []string{"v1", "v2"} {
		t.Run(version, func(t *testing.T) {
			type panelCall struct {
				Method, Path string
				Body         map[string]any
			}
			writes := make(chan panelCall, 12)
			var reads atomic.Int32
			var scheduleEnabled atomic.Bool
			prefix := "/api/" + version
			panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasPrefix(r.URL.Path, prefix) {
					t.Errorf("wrong version: %s", r.URL.Path)
				}
				path := strings.TrimPrefix(r.URL.Path, prefix)
				var body map[string]any
				if r.Method == http.MethodPost && json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Error("expected JSON request")
				}
				var response json.RawMessage
				switch path {
				case "/apps/installed/list":
					reads.Add(1)
					response = []byte(`{"code":200,"data":[{"id":7,"name":"app","key":"nginx"}]}`)
				case "/websites/options":
					reads.Add(1)
					if version != "v1" || r.Method != http.MethodGet {
						t.Errorf("wrong options request: %s %s", version, r.Method)
					}
					response = []byte(`{"code":200,"data":[{"id":8,"primaryDomain":"site.test","alias":"site"}]}`)
				case "/websites/search":
					reads.Add(1)
					if version != "v2" || r.Method != http.MethodPost || body["name"] != "site.test" {
						t.Errorf("wrong site search request: %s %s %v", version, r.Method, body)
					}
					response = []byte(`{"code":200,"data":{"total":1,"items":[{"id":8,"primaryDomain":"site.test","alias":"site","type":"static"}]}}`)
				case "/cronjobs/search":
					reads.Add(1)
					if body["info"] != "job" {
						t.Errorf("unexpected cronjob lookup: %v", body)
					}
					status := "Disable"
					if scheduleEnabled.Load() {
						status = "Enable"
					}
					response = []byte(`{"code":200,"data":{"total":1,"items":[{"id":9,"name":"job","status":"` + status + `","secret":"never-expose"}]}}`)
				case "/apps/installed/op", "/websites/operate", "/cronjobs/status", "/cronjobs/handle":
					if path == "/cronjobs/status" {
						scheduleEnabled.Store(body["status"] == "Enable")
					}
					writes <- panelCall{r.Method, path, body}
					response = []byte(`{"code":200,"message":"never-expose"}`)
				default:
					t.Errorf("unexpected upstream route %s", path)
					http.NotFound(w, r)
					return
				}
				writeJSON(w, http.StatusOK, response)
			}))
			defer panel.Close()

			store := NewMemStore()
			cfg := DefaultConfig()
			cfg.AdminKey, cfg.SecretKeyHex = onePanelTestAdmin, testPluginSecretKeyHex
			srv := NewServer(cfg, store)
			now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			srv.SetClock(func() time.Time { return now })
			if err := srv.SyncRegisteredPlugins(context.Background()); err != nil {
				t.Fatal(err)
			}
			cred, err := GenerateCredential("panel-host")
			if err != nil {
				t.Fatal(err)
			}
			reg, err := store.RegisterHost(context.Background(), protocol.RegisterHostRequest{ID: "panel-host", Name: "test"}, cred, now)
			if err != nil {
				t.Fatal(err)
			}
			admin := map[string]string{HeaderAdminKey: cfg.AdminKey}
			call := func(method, path string, payload any, status int) *httptest.ResponseRecorder {
				t.Helper()
				res := doJSONReq(t, srv, method, path, payload, admin)
				if res.Code != status {
					t.Fatalf("%s %s status %d, want %d: %s", method, path, res.Code, status, res.Body)
				}
				return res
			}
			actionPath := onePanelTestHost + "actions"
			req := onePanelActionRequest{Action: "app_start", ID: 7, Name: "app", ViaConfirmation: true}
			if got := doJSONReq(t, srv, http.MethodPost, actionPath, req, nil); got.Code != http.StatusUnauthorized {
				t.Fatalf("expected administrator gate, got %d", got.Code)
			}
			if got := doJSONReq(t, srv.ProbeOnlyHandler(), http.MethodPost, actionPath, req, nil); got.Code != http.StatusNotFound {
				t.Fatalf("action on probe listener, got %d", got.Code)
			}
			call(http.MethodPost, actionPath, req, http.StatusForbidden)
			call(http.MethodPatch, "/api/v1/plugins/one-panel", map[string]any{"enabled": true}, http.StatusOK)
			call(http.MethodPost, actionPath, req, http.StatusConflict)
			report := protocol.ProbeReport{HostID: "panel-host", CredentialID: reg.CredentialID, Seq: 1, CollectedAt: now, PayloadDigest: "sha256:test"}
			if res := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", report, probeHeaders(reg)); res.Code != http.StatusOK {
				t.Fatalf("probe report failed: %d %s", res.Code, res.Body)
			}
			req.ViaConfirmation = false
			call(http.MethodPost, actionPath, req, http.StatusBadRequest)
			config := protocol.UpdatePluginSettingsRequest{Config: map[string]string{"panelUrl": panel.URL, "apiVersion": version}, Secrets: map[string]string{"apiKey": "example-test-key"}}
			call(http.MethodPut, onePanelTestConfig, config, http.StatusOK)
			req.ViaConfirmation = true
			call(http.MethodPost, actionPath, req, http.StatusConflict)
			if reads.Load() != 0 || len(writes) != 0 {
				t.Fatal("blocked requests must not reach panel")
			}

			var catalog struct {
				BindingRevision string `json:"bindingRevision"`
			}
			if err := json.Unmarshal(call(http.MethodGet, onePanelTestHost+"apps", nil, http.StatusOK).Body.Bytes(), &catalog); err != nil || catalog.BindingRevision == "" {
				t.Fatalf("missing revision, %v", err)
			}
			req.BindingRevision, req.Name = catalog.BindingRevision, "different-app"
			call(http.MethodPost, actionPath, req, http.StatusConflict)
			if len(writes) != 0 {
				t.Fatal("stale object identity must not trigger a write")
			}

			for _, tc := range []struct {
				action, name, path string
				id                 uint64
				body               map[string]any
			}{
				{"app_start", "app", "/apps/installed/op", 7, map[string]any{"installId": float64(7), "operate": "start"}},
				{"app_stop", "app", "/apps/installed/op", 7, map[string]any{"installId": float64(7), "operate": "stop"}},
				{"app_restart", "app", "/apps/installed/op", 7, map[string]any{"installId": float64(7), "operate": "restart"}},
				{"site_enable", "site.test", "/websites/operate", 8, map[string]any{"id": float64(8), "operate": "start"}},
				{"site_disable", "site.test", "/websites/operate", 8, map[string]any{"id": float64(8), "operate": "stop"}},
				{"task_enable", "job", "/cronjobs/status", 9, map[string]any{"id": float64(9), "status": "Enable"}},
				{"task_disable", "job", "/cronjobs/status", 9, map[string]any{"id": float64(9), "status": "Disable"}},
				{"task_run", "job", "/cronjobs/handle", 9, map[string]any{"id": float64(9)}},
			} {
				req.Action, req.Name, req.ID = tc.action, tc.name, tc.id
				res := call(http.MethodPost, actionPath, req, http.StatusOK)
				if strings.Contains(res.Body.String(), "never-expose") || !strings.Contains(res.Body.String(), `"viaConfirmation":true`) {
					t.Fatalf("unexpected audit or unsafe response: %s", res.Body)
				}
				select {
				case got := <-writes:
					want := panelCall{http.MethodPost, tc.path, tc.body}
					if !reflect.DeepEqual(got, want) {
						t.Errorf("panel call = %+v, want %+v", got, want)
					}
				default:
					t.Fatal("no fixed action reached 1Panel")
				}
			}

			config.Secrets["apiKey"] = "rotated-key"
			call(http.MethodPut, onePanelTestConfig, config, http.StatusOK)
			call(http.MethodPost, actionPath, req, http.StatusConflict)
			if len(writes) != 0 {
				t.Fatal("an old confirmation must not run after a connection change")
			}
		})
	}
}
