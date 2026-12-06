package onepanel

import (
	"context"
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

func newActionTestServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	return s
}

func newActionTestClient(t *testing.T, address, version string) *Client {
	t.Helper()
	c, err := NewClient(address, version, "mock-key", "", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func checkActionTestRequest(t *testing.T, r *http.Request, method, body string) {
	t.Helper()
	got, err := io.ReadAll(r.Body)
	if err != nil || r.Method != method || string(got) != body {
		t.Errorf("%s %s body = %s, read err = %v; want %s with %s", r.Method, r.URL.Path, got, err, method, body)
	}
}

func TestSetWebsiteEnabledVerifiesTargetType(t *testing.T) {
	for _, tc := range []struct {
		label, version, name, primaryDomain, kind string
		enabled                                   bool
		want                                      error
	}{
		{"v1 uses options", APIV1, "site.test", "site.test", "", true, nil},
		{"v2 allows ordinary sites", APIV2, "site.test", "site.test", "static", true, nil},
		{"v2 preserves alias fallback", APIV2, "site", "", "subsite", false, nil},
		{"v2 refuses stream start", APIV2, "site.test", "site.test", "stream", true, ErrTarget},
		{"v2 refuses stream stop", APIV2, "site.test", "site.test", "stream", false, ErrTarget},
		{"v2 refuses missing type", APIV2, "site.test", "site.test", "", true, ErrTarget},
		{"v2 refuses unrecognized type", APIV2, "site.test", "site.test", "other", true, ErrTarget},
		{"v2 requires the current label", APIV2, "site", "site.test", "static", true, ErrTarget},
	} {
		t.Run(tc.label, func(t *testing.T) {
			var reads, writes atomic.Int32
			prefix := "/api/" + tc.version
			readPath := "/websites/search"
			if tc.version == APIV1 {
				readPath = "/websites/options"
			}
			// Early v2 can return no results for a valid alias-only target when filtered by name.
			needsUnfiltered := tc.version == APIV2 && tc.primaryDomain == ""
			s := newActionTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case prefix + readPath:
					read := reads.Add(1)
					row := fmt.Sprintf(`{"id":7,"primaryDomain":%q,"alias":"site"`, tc.primaryDomain)
					if tc.kind != "" {
						row += fmt.Sprintf(`,"type":%q`, tc.kind)
					}
					row += "}"
					if tc.version == APIV1 {
						checkActionTestRequest(t, r, http.MethodGet, "")
						fmt.Fprintf(w, `{"code":200,"data":[%s]}`, row)
					} else {
						if read == 1 {
							checkActionTestRequest(t, r, http.MethodPost, fmt.Sprintf(`{"page":1,"pageSize":50,"orderBy":"created_at","order":"descending","name":%q}`, tc.name))
							if needsUnfiltered {
								fmt.Fprint(w, `{"code":200,"data":{"total":0,"items":null}}`)
								return
							}
						} else {
							checkActionTestRequest(t, r, http.MethodPost, `{"page":1,"pageSize":50,"orderBy":"created_at","order":"descending"}`)
						}
						fmt.Fprintf(w, `{"code":200,"data":{"total":1,"items":[%s]}}`, row)
					}
				case prefix + "/websites/operate":
					writes.Add(1)
					operate := "stop"
					if tc.enabled {
						operate = "start"
					}
					checkActionTestRequest(t, r, http.MethodPost, fmt.Sprintf(`{"id":7,"operate":%q}`, operate))
					fmt.Fprint(w, `{"code":200}`)
				default:
					t.Errorf("unexpected website route %s", r.URL.Path)
					http.NotFound(w, r)
				}
			})
			c := newActionTestClient(t, s.URL, tc.version)
			if err := c.SetWebsiteEnabled(t.Context(), 7, tc.name, tc.enabled); err != tc.want {
				t.Fatalf("SetWebsiteEnabled error = %v, want %v", err, tc.want)
			}
			wantWrites := int32(0)
			if tc.want == nil {
				wantWrites = 1
			}
			wantReads := int32(1)
			if needsUnfiltered {
				wantReads = 2
			}
			if reads.Load() != wantReads || writes.Load() != wantWrites {
				t.Fatalf("read %d and wrote %d times; want %d reads and %d writes", reads.Load(), writes.Load(), wantReads, wantWrites)
			}
		})
	}
}

func TestSetCronjobEnabledChecksFreshState(t *testing.T) {
	for _, version := range []string{APIV1, APIV2} {
		t.Run(version, func(t *testing.T) {
			var reads, writes atomic.Int32
			var status atomic.Value
			status.Store("Disable")
			prefix := "/api/" + version
			s := newActionTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case prefix + "/cronjobs/search":
					reads.Add(1)
					checkActionTestRequest(t, r, http.MethodPost, `{"page":1,"pageSize":50,"info":"report","orderBy":"name","order":"ascending"}`)
					fmt.Fprintf(w, `{"code":200,"data":{"total":1,"items":[{"id":9,"name":"report","status":%q}]}}`, status.Load())
				case prefix + "/cronjobs/status":
					next := "Enable"
					if writes.Add(1) == 2 {
						next = "Disable"
					}
					checkActionTestRequest(t, r, http.MethodPost, fmt.Sprintf(`{"id":9,"status":%q}`, next))
					status.Store(next)
					fmt.Fprint(w, `{"code":200}`)
				default:
					t.Errorf("unexpected cronjob route %s", r.URL.Path)
					http.NotFound(w, r)
				}
			})
			c := newActionTestClient(t, s.URL, version)
			for _, step := range []struct {
				enabled bool
				want    error
			}{{true, nil}, {true, ErrStateChanged}, {false, nil}, {false, ErrStateChanged}} {
				if err := c.SetCronjobEnabled(t.Context(), 9, "report", step.enabled); err != step.want {
					t.Fatalf("SetCronjobEnabled(%t) error = %v, want %v", step.enabled, err, step.want)
				}
			}
			if reads.Load() != 4 || writes.Load() != 2 {
				t.Fatalf("got %d reads and %d writes; want four fresh reads and two transitions", reads.Load(), writes.Load())
			}
		})
	}
}

func TestCronjobActionsRequireExistingTarget(t *testing.T) {
	for _, tc := range []struct {
		label, item string
		runError    error
	}{
		{"missing status", `{"id":9,"name":"report"}`, nil},
		{"unknown status", `{"id":9,"name":"report","status":"enable"}`, nil},
		{"changed name", `{"id":9,"name":"usage report","status":"Disable"}`, ErrTarget},
		{"different id", `{"id":10,"name":"report","status":"Disable"}`, ErrTarget},
	} {
		t.Run(tc.label, func(t *testing.T) {
			var runs atomic.Int32
			s := newActionTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v2/cronjobs/search":
					fmt.Fprintf(w, `{"code":200,"data":{"total":1,"items":[%s]}}`, tc.item)
				case "/api/v2/cronjobs/handle":
					runs.Add(1)
					checkActionTestRequest(t, r, http.MethodPost, `{"id":9}`)
					fmt.Fprint(w, `{"code":200}`)
				default:
					t.Errorf("unexpected cronjob route %s", r.URL.Path)
					http.NotFound(w, r)
				}
			})
			c := newActionTestClient(t, s.URL, APIV2)
			if err := c.SetCronjobEnabled(t.Context(), 9, "report", true); err != ErrTarget {
				t.Fatalf("SetCronjobEnabled error = %v, want ErrTarget", err)
			}
			if err := c.RunCronjob(t.Context(), 9, "report"); err != tc.runError {
				t.Fatalf("RunCronjob error = %v, want %v", err, tc.runError)
			}
			if (tc.runError == nil && runs.Load() != 1) || (tc.runError != nil && runs.Load() != 0) {
				t.Fatalf("unexpected number of runs: %d", runs.Load())
			}
		})
	}
}

func TestSetCronjobEnabledSerializesSharedOrigin(t *testing.T) {
	var reads, writes atomic.Int32
	var enabled atomic.Bool
	readStarted, finishRead := make(chan struct{}), make(chan struct{})
	writeStarted, finishWrite := make(chan struct{}), make(chan struct{})
	s := newActionTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/cronjobs/search", "/api/v2/cronjobs/search":
			if reads.Add(1) == 1 {
				close(readStarted)
				select {
				case <-finishRead:
				case <-r.Context().Done():
					return
				}
			}
			status := "Disable"
			if enabled.Load() {
				status = "Enable"
			}
			fmt.Fprintf(w, `{"code":200,"data":{"total":1,"items":[{"id":9,"name":"report","status":%q}]}}`, status)
		case "/api/v1/cronjobs/status", "/api/v2/cronjobs/status":
			if writes.Add(1) == 1 {
				close(writeStarted)
				select {
				case <-finishWrite:
				case <-r.Context().Done():
					return
				}
			}
			enabled.Store(true)
			fmt.Fprint(w, `{"code":200}`)
		default:
			t.Errorf("unexpected cronjob route %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	first := newActionTestClient(t, s.URL, APIV1)
	second := newActionTestClient(t, s.URL+"/", APIV2)
	done := make(chan error, 1)
	go func() { done <- first.SetCronjobEnabled(ctx, 9, "report", true) }()

	assertBusy := func(started <-chan struct{}, phase string) {
		t.Helper()
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatalf("timed out waiting for first %s", phase)
		}
		if err := second.SetCronjobEnabled(ctx, 9, "report", true); err != ErrOperationInProgress {
			t.Fatalf("overlapping change during %s returned %v, want ErrOperationInProgress", phase, err)
		}
	}
	assertBusy(readStarted, "lookup")
	close(finishRead)
	assertBusy(writeStarted, "write")
	close(finishWrite)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for first change to complete")
	}
	if err := second.SetCronjobEnabled(ctx, 9, "report", true); err != ErrStateChanged {
		t.Fatalf("next change error = %v, want ErrStateChanged", err)
	}
	if reads.Load() != 2 || writes.Load() != 1 {
		t.Fatalf("got %d reads and %d writes; only one write may be scheduled", reads.Load(), writes.Load())
	}
}

func TestSetCronjobEnabledSerializesAcrossPanelAddresses(t *testing.T) {
	// 同一面板可经 IP 和域名分别绑定；地址不同也不能同时启停同一任务。
	release := make(chan struct{})
	started := make(chan struct{})
	var writes atomic.Int32
	s := newActionTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/cronjobs/search":
			select {
			case <-started:
			default:
				close(started)
			}
			<-release
			fmt.Fprint(w, `{"code":200,"data":{"total":1,"items":[{"id":9,"name":"report","status":"Disable"}]}}`)
		case "/api/v1/cronjobs/status":
			writes.Add(1)
			fmt.Fprint(w, `{"code":200}`)
		default:
			http.NotFound(w, r)
		}
	})
	byAddress := newActionTestClient(t, s.URL, APIV1)
	byOtherAddress := newActionTestClient(t, strings.Replace(s.URL, "127.0.0.1", "localhost", 1), APIV1)
	if panelOriginKey(byAddress.origin) == panelOriginKey(byOtherAddress.origin) {
		t.Fatal("fixture must use two different addresses")
	}
	done := make(chan error, 1)
	go func() { done <- byAddress.SetCronjobEnabled(t.Context(), 9, "report", true) }()
	<-started
	if err := byOtherAddress.SetCronjobEnabled(t.Context(), 9, "report", true); err != ErrOperationInProgress {
		t.Fatalf("other address = %v, want ErrOperationInProgress", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if writes.Load() != 1 {
		t.Fatalf("got %d writes, want 1", writes.Load())
	}
}

func TestWithWriteGuardScopesWrites(t *testing.T) {
	var writes, guardedWrites atomic.Int32
	var held atomic.Bool
	s := newActionTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/apps/installed/list":
			if held.Load() {
				t.Error("guard held during target lookup")
			}
			fmt.Fprint(w, `{"code":200,"data":[{"id":7,"name":"app","key":"nginx"}]}`)
		case "/api/v2/apps/installed/op":
			checkActionTestRequest(t, r, http.MethodPost, `{"installId":7,"operate":"start"}`)
			if held.Load() {
				guardedWrites.Add(1)
			}
			if writes.Add(1) == 3 {
				w.Header().Set("Location", "/not-followed")
				w.WriteHeader(http.StatusTemporaryRedirect)
				return
			}
			fmt.Fprint(w, `{"code":200}`)
		default:
			t.Errorf("unexpected or replayed request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	ctx := t.Context()
	base := newActionTestClient(t, s.URL, APIV2)
	denial := errors.New("mock guard refused the write")
	blocked := base.WithWriteGuard(func(got context.Context) (func(), error) {
		if got != ctx {
			t.Error("guard did not receive the action context")
		}
		return nil, denial
	})
	if err := blocked.OperateApp(ctx, 7, "app", "start"); err != denial || writes.Load() != 0 {
		t.Fatalf("rejected write error = %v, writes = %d; want original error and no writes", err, writes.Load())
	}
	if err := base.OperateApp(ctx, 7, "app", "start"); err != nil {
		t.Fatalf("guard affected original client: %v", err)
	}

	var guards, releases int
	allowed := blocked.WithWriteGuard(func(context.Context) (func(), error) {
		guards++
		if held.Swap(true) {
			t.Error("previous guard not released")
		}
		return func() {
			releases++
			held.Store(false)
		}, nil
	})
	if err := allowed.writeJSON(ctx, "/apps/installed/op", make(chan struct{})); err != ErrQuery {
		t.Fatalf("unencodable write error = %v, want ErrQuery", err)
	}
	if err := allowed.writeJSON(ctx, "/invalid/%", struct{}{}); err != ErrAddress {
		t.Fatalf("invalid local request error = %v, want ErrAddress", err)
	}
	if guards != 0 {
		t.Fatal("guard called before local request preparation was complete")
	}
	for i, want := range []error{nil, ErrRoute} {
		if err := allowed.OperateApp(ctx, 7, "app", "start"); err != want {
			t.Fatalf("guarded write error = %v, want %v", err, want)
		}
		if held.Load() || guards != i+1 || releases != i+1 {
			t.Fatalf("guard not released once for completed write: calls=%d releases=%d", guards, releases)
		}
	}
	if writes.Load() != 3 || guardedWrites.Load() != 2 {
		t.Fatalf("got %d writes (%d guarded), want three writes (two guarded)", writes.Load(), guardedWrites.Load())
	}
}

func TestPanelOriginKeyUsesEffectivePort(t *testing.T) {
	for _, origins := range [][2]string{
		{"http://PANEL.test", "http://panel.test:80"},
		{"https://panel.test:0443", "https://panel.test"},
	} {
		if panelOriginKey(origins[0]) != panelOriginKey(origins[1]) {
			t.Errorf("equivalent origins should share a cronjob key: %s, %s", origins[0], origins[1])
		}
	}
	if panelOriginKey("https://panel.test") == panelOriginKey("http://panel.test") {
		t.Fatal("different origins should not share a cronjob key")
	}
}
