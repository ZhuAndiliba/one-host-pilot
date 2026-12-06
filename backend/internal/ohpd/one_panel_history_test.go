package ohpd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

func TestOnePanelHistoryReadContracts(t *testing.T) {
	for _, version := range []string{"v1", "v2"} {
		t.Run(version, func(t *testing.T) {
			logRoute, backupRoute, backupName := "/websites/log/search", "/backups/record/search", "site-alias"
			backupMetadata := `"accountType":"S3","status":"Success"`
			if version == "v1" {
				logRoute, backupRoute, backupName = "/websites/log", "/settings/backup/record/search", "site.test"
				backupMetadata = `"source":"LOCAL"`
			}
			var calls atomic.Int32
			panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				path := strings.TrimPrefix(r.URL.Path, "/api/"+version)
				if r.Method != http.MethodPost || path == r.URL.Path || r.URL.RawQuery != "" {
					t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL)
					http.NotFound(w, r)
					return
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode upstream request: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				expect := func(key string, want any) {
					t.Helper()
					if body[key] != want {
						t.Errorf("%s: %s = %v, want %v", path, key, body[key], want)
					}
				}
				var data string
				switch path {
				case logRoute:
					expect("id", float64(12))
					expect("logType", "error.log")
					expect("page", float64(2))
					expect("pageSize", float64(100))
					if version == "v1" {
						expect("operate", "get")
					} else {
						expect("operate", nil)
					}
					data = `{"enable":true,"content":"log-test-line","end":false,"path":"private-marker/log"}`
				case "/cronjobs/search":
					expect("pageSize", float64(50))
					expect("orderBy", "name")
					data = `{"total":1,"items":[{"id":9,"name":"job-test","type":"shell","status":"Enable","command":"private-marker","secret":"private-marker"}]}`
				case "/cronjobs/search/records":
					expect("cronjobID", float64(9))
					now := time.Unix(1796112000, 0).UTC()
					expect("startTime", now.AddDate(0, 0, -30).Format(time.RFC3339))
					expect("endTime", now.Format(time.RFC3339))
					data = `{"total":1,"items":[{"id":1,"status":"Success","startTime":"2026-11-30 11:01:00","targetPath":"private-marker","message":"private-marker"}]}`
				case backupRoute, backupRoute + "/bycronjob":
					if path == backupRoute {
						expect("type", "website")
						expect("name", backupName)
					} else {
						expect("cronjobID", float64(9))
					}
					data = `{"total":1,"items":[{"id":5,"createdAt":"2026-12-01T00:00:00Z","fileName":"private-marker/backup-test.tar.gz","fileDir":"private-marker","accountName":"private-marker",` + backupMetadata + `}]}`
				default:
					t.Errorf("unexpected upstream route: %s", path)
					http.NotFound(w, r)
					return
				}
				writeJSON(w, http.StatusOK, json.RawMessage(`{"code":200,"data":`+data+`}`))
			}))
			defer panel.Close()

			srv, request := newOnePanelTestRequest(t)
			logs := onePanelTestHost + "websites/12/logs?kind=error&page=2&operate=delete"
			if got := doJSONReq(t, srv, http.MethodGet, logs, nil, nil); got.Code != http.StatusUnauthorized {
				t.Fatalf("history route must require an administrator, got %d", got.Code)
			}
			probe := doJSONReq(t, srv.ProbeOnlyHandler(), http.MethodGet, logs, nil, nil)
			if probe.Code != http.StatusNotFound {
				t.Fatalf("history route must not be on the probe listener, got %d", probe.Code)
			}
			request(http.MethodGet, logs, nil, http.StatusForbidden)
			enabled := true
			request(http.MethodPatch, "/api/v1/plugins/one-panel", protocol.PatchPluginRequest{Enabled: &enabled}, http.StatusOK)
			request(http.MethodPut, onePanelTestConfig, protocol.UpdatePluginSettingsRequest{
				Config: map[string]string{"panelUrl": panel.URL, "apiVersion": version}, Secrets: map[string]string{"apiKey": onePanelTestKey},
			}, http.StatusOK)

			for _, invalid := range []string{"websites/0/logs?kind=access", "websites/12/logs?kind=unknown", "websites/12/logs?kind=access&page=21", "cronjobs/0/runs", "website-backups"} {
				request(http.MethodGet, onePanelTestHost+invalid, nil, http.StatusBadRequest)
			}
			if calls.Load() != 0 {
				t.Fatal("invalid or disabled requests must not reach 1Panel")
			}
			for _, check := range []struct{ path, marker string }{
				{logs, "log-test-line"},
				{onePanelTestHost + "cronjobs", "job-test"},
				{onePanelTestHost + "cronjobs/9/runs", "Success"},
				{onePanelTestHost + "cronjobs/9/backups", "backup-test.tar.gz"},
				{onePanelTestHost + "website-backups?primaryDomain=site.test&alias=site-alias", "backup-test.tar.gz"},
			} {
				reply := request(http.MethodGet, check.path, nil, http.StatusOK)
				if reply.Header().Get("Cache-Control") != "no-store" || !strings.Contains(reply.Body.String(), check.marker) || strings.Contains(reply.Body.String(), "private-marker") {
					t.Errorf("expected allowlisted data and no caching for %s: %s", check.path, reply.Body)
				}
			}
			if calls.Load() != 5 {
				t.Fatalf("expected only five read calls, got %d", calls.Load())
			}
		})
	}
}
