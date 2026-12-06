package onepanel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newDatabaseTestClient(t *testing.T, version string, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, version, "test-key", "", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func databaseTestResponse(w http.ResponseWriter, data string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"code":200,"data":%s}`, data)
}

func TestListDatabaseInstancesUsesCatalogIdentity(t *testing.T) {
	for _, tc := range []struct {
		version string
		engine  string
	}{
		{APIV1, "mariadb"},
		{APIV2, "postgresql"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			client := newDatabaseTestClient(t, tc.version, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.RequestURI() != "/api/"+tc.version+"/databases/db/list/"+tc.engine {
					t.Errorf("unexpected catalog request: %s %s", r.Method, r.URL.RequestURI())
					w.WriteHeader(http.StatusNotFound)
					return
				}
				databaseTestResponse(w, fmt.Sprintf(`[
					{"id":41,"database":"primary-db","type":%q,"from":"local","name":"not-the-instance-key","address":"internal-only","password":"must-not-forward"},
					{"id":42,"database":"remote-db","type":%q,"from":"remote","env":{"DB_PASSWORD":"must-not-forward"}}
				]`, tc.engine, tc.engine))
			})
			got, err := client.ListDatabaseInstances(t.Context(), tc.engine, 1)
			if err != nil {
				t.Fatal(err)
			}
			if got.Total != 2 || len(got.Items) != 2 ||
				got.Items[0] != (DatabaseInstance{ID: 41, Name: "primary-db", Engine: tc.engine, Scope: "local"}) ||
				got.Items[1] != (DatabaseInstance{ID: 42, Name: "remote-db", Engine: tc.engine, Scope: "remote"}) {
				t.Fatalf("unexpected instance catalog: %+v", got)
			}
			encoded, err := json.Marshal(got)
			if err != nil || strings.Contains(string(encoded), "must-not-forward") || strings.Contains(string(encoded), "internal-only") {
				t.Fatalf("instance projection exposed upstream details: %s (%v)", encoded, err)
			}
		})
	}
}

func TestListDatabasesScopesCatalogBeforePaging(t *testing.T) {
	client := newDatabaseTestClient(t, APIV2, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RawQuery != "" {
			t.Errorf("unexpected database catalog request: %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/api/v2/databases/db/list/mysql":
			databaseTestResponse(w, `[{"id":10,"database":"mysql-primary","type":"mysql","from":"local"},{"id":11,"database":"mysql-other","type":"mysql","from":"remote"}]`)
		case "/api/v2/databases/db/item/mysql":
			rows := []string{`{"id":60,"name":"sales","database":"mysql-other","from":"remote"}`}
			for i := 1; i <= 50; i++ {
				rows = append(rows, fmt.Sprintf(`{"id":%d,"name":"db_%d","database":"mysql-primary","from":"local"}`, i, i))
			}
			rows = append(rows,
				`{"id":71,"name":"sales","database":"mysql-primary","from":"local","username":"must-not-forward","password":"must-not-forward"}`,
				`{"id":72,"name":"external","database":"mysql-primary","from":"remote"}`,
				`{"id":73,"name":"-inventory","database":"mysql-primary","from":"local"}`,
			)
			databaseTestResponse(w, "["+strings.Join(rows, ",")+"]")
		default:
			t.Errorf("unexpected database catalog route: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	got, err := client.ListDatabases(t.Context(), "mysql", "mysql-primary", 2)
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 53 || len(got.Items) != 3 ||
		got.Items[0] != (Database{ID: 71, Name: "sales", Instance: "mysql-primary", Engine: "mysql", CanBackup: true}) ||
		got.Items[1].CanBackup || got.Items[2].CanBackup {
		t.Fatalf("unexpected database catalog: %+v", got)
	}
	encoded, err := json.Marshal(got)
	if err != nil || strings.Contains(string(encoded), "must-not-forward") || !strings.Contains(string(encoded), `"canBackup":true`) {
		t.Fatalf("unexpected database projection: %s (%v)", encoded, err)
	}
}

func assertDatabaseRequestBody(t *testing.T, r *http.Request, wantJSON string) {
	t.Helper()
	var got, want map[string]any
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
		t.Errorf("read %s body: %v", r.URL.Path, err)
		return
	}
	if err := json.Unmarshal([]byte(wantJSON), &want); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%s body = %v; want %s", r.URL.Path, got, wantJSON)
	}
}

func TestListDatabaseBackupsUsesAllThreeScopeKeys(t *testing.T) {
	for _, tc := range []struct {
		version, engine, historyPath, sourceKey string
	}{
		{APIV1, "mariadb", "/settings/backup/record/search", "source"},
		{APIV2, "postgresql", "/backups/record/search", "accountType"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			prefix := "/api/" + tc.version
			client := newDatabaseTestClient(t, tc.version, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.RequestURI() {
				case "GET " + prefix + "/databases/db/list/" + tc.engine:
					databaseTestResponse(w, fmt.Sprintf(`[{"id":10,"database":"primary","type":%q,"from":"local"}]`, tc.engine))
				case "GET " + prefix + "/databases/db/item/" + tc.engine:
					databaseTestResponse(w, `[{"id":16,"name":"inventory","database":"primary","from":"local"}]`)
				case "POST " + prefix + tc.historyPath:
					assertDatabaseRequestBody(t, r, fmt.Sprintf(`{"type":%q,"name":"primary","detailName":"inventory","page":2,"pageSize":50}`, tc.engine))
					databaseTestResponse(w, fmt.Sprintf(`{"total":51,"items":[{"id":100,"fileDir":"private-dir","fileName":"private-dir/inventory.sql.gz",%q:"LOCAL","message":"private-details"}]}`, tc.sourceKey))
				default:
					t.Errorf("unexpected history request: %s %s", r.Method, r.URL.RequestURI())
					w.WriteHeader(http.StatusNotFound)
				}
			})
			got, err := client.ListDatabaseBackups(t.Context(), tc.engine, "primary", 16, 2)
			if err != nil {
				t.Fatal(err)
			}
			if got.Total != 51 || len(got.Items) != 1 || got.Items[0] != (BackupRecord{ID: 100, FileName: "inventory.sql.gz", Source: "LOCAL"}) {
				t.Fatalf("unexpected backup history: %+v", got)
			}
		})
	}
}

func TestBackupDatabaseV1ConfirmsNewLocalRecordAfterOneWrite(t *testing.T) {
	var next atomic.Int32
	const oldRecord = `{"id":100,"source":"LOCAL","backupType":"LOCAL","fileName":"inventory_old.sql.gz"}`
	const newRecord = `{"id":101,"source":"LOCAL","backupType":"LOCAL","fileName":"inventory_new.sql.gz"}`
	client := newDatabaseTestClient(t, APIV1, func(w http.ResponseWriter, r *http.Request) {
		step := next.Add(1)
		request := r.Method + " " + r.URL.RequestURI()
		switch {
		case step == 1 && request == "GET /api/v1/databases/db/list/mariadb":
			databaseTestResponse(w, `[{"id":10,"database":"primary","type":"mariadb","from":"local"}]`)
		case step == 2 && request == "GET /api/v1/databases/db/item/mariadb":
			databaseTestResponse(w, `[{"id":16,"name":"inventory","database":"primary","from":"local","password":"must-not-forward"}]`)
		case (step == 3 || step == 5) && request == "POST /api/v1/settings/backup/record/search":
			assertDatabaseRequestBody(t, r, `{"type":"mariadb","name":"primary","detailName":"inventory","page":1,"pageSize":50}`)
			if step == 3 {
				databaseTestResponse(w, `{"total":1,"items":[`+oldRecord+`]}`)
			} else {
				databaseTestResponse(w, `{"total":2,"items":[`+newRecord+`,`+oldRecord+`]}`)
			}
		case step == 4 && request == "POST /api/v1/settings/backup/backup":
			assertDatabaseRequestBody(t, r, `{"type":"mariadb","name":"primary","detailName":"inventory"}`)
			databaseTestResponse(w, `null`)
		default:
			t.Errorf("unexpected request %d: %s", step, request)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	if err := client.BackupDatabase(t.Context(), DatabaseTarget{Engine: "mariadb", Instance: "primary", ID: 16, Name: "inventory"}); err != nil {
		t.Fatal(err)
	}
	if got := next.Load(); got != 5 {
		t.Fatalf("requests = %d, want two catalog reads, a baseline, one write and a result check", got)
	}
}

func TestBackupDatabaseV1RejectsUncertainResultsWithoutResubmission(t *testing.T) {
	const old = `{"id":100,"source":"LOCAL","fileName":"inventory_old.sql.gz"}`
	const current = `{"id":101,"source":"LOCAL","backupType":"LOCAL","fileName":"inventory_current.sql.gz"}`
	const other = `{"id":102,"source":"LOCAL","backupType":"LOCAL","fileName":"inventory_other.sql.gz"}`
	const baseline = `{"total":1,"items":[` + old + `]}`
	for _, tc := range []struct {
		name        string
		before      string
		after       string
		writeStatus int
		cancelCheck bool
		want        error
		requests    int32
	}{
		{name: "empty history can establish a baseline", before: `{"total":0,"items":null}`, after: `{"total":1,"items":[` + current + `]}`, requests: 5},
		{name: "acknowledgement with unchanged history", after: baseline, want: ErrBackupUnconfirmed, requests: 5},
		{name: "concurrent additions", after: `{"total":3,"items":[` + other + `,` + current + `,` + old + `]}`, want: ErrBackupUnconfirmed, requests: 5},
		{name: "concurrent additions and deletion", after: `{"total":2,"items":[` + other + `,` + current + `]}`, want: ErrBackupUnconfirmed, requests: 5},
		{name: "nonlocal source", after: `{"total":2,"items":[{"id":101,"source":"S3","fileName":"inventory_current.sql.gz"},` + old + `]}`, want: ErrBackupUnconfirmed, requests: 5},
		{name: "conflicting storage metadata", after: `{"total":2,"items":[{"id":101,"source":"LOCAL","backupType":"S3","fileName":"inventory_current.sql.gz"},` + old + `]}`, want: ErrBackupUnconfirmed, requests: 5},
		{name: "missing file name", after: `{"total":2,"items":[{"id":101,"source":"LOCAL"},` + old + `]}`, want: ErrBackupUnconfirmed, requests: 5},
		{name: "incomplete result page", after: `{"total":3,"items":[` + current + `,` + old + `]}`, want: ErrBackupUnconfirmed, requests: 5},
		{name: "duplicate record IDs", after: `{"total":3,"items":[` + current + `,` + old + `,` + old + `]}`, want: ErrBackupUnconfirmed, requests: 5},
		{name: "verification canceled", cancelCheck: true, want: ErrBackupUnconfirmed, requests: 5},
		{name: "ambiguous acknowledgement", writeStatus: http.StatusInternalServerError, want: ErrBackupUnconfirmed, requests: 4},
		{name: "incomplete preflight blocks submission", before: `{"total":2,"items":[` + old + `]}`, want: ErrResponse, requests: 3},
		{name: "omitted preflight items block submission", before: `{"total":0}`, want: ErrResponse, requests: 3},
		{name: "history beyond the verifiable limit blocks submission", before: `{"total":251,"items":[` + old + `]}`, want: ErrBackupHistoryFull, requests: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var next atomic.Int32
			client := newDatabaseTestClient(t, APIV1, func(w http.ResponseWriter, r *http.Request) {
				step := next.Add(1)
				request := r.Method + " " + r.URL.RequestURI()
				switch {
				case step == 1 && request == "GET /api/v1/databases/db/list/mysql":
					databaseTestResponse(w, `[{"id":10,"database":"primary","type":"mysql","from":"local"}]`)
				case step == 2 && request == "GET /api/v1/databases/db/item/mysql":
					databaseTestResponse(w, `[{"id":16,"name":"inventory","database":"primary","from":"local"}]`)
				case (step == 3 || step == 5) && step <= tc.requests && request == "POST /api/v1/settings/backup/record/search":
					assertDatabaseRequestBody(t, r, `{"type":"mysql","name":"primary","detailName":"inventory","page":1,"pageSize":50}`)
					if step == 3 {
						before := tc.before
						if before == "" {
							before = baseline
						}
						databaseTestResponse(w, before)
					} else if tc.cancelCheck {
						cancel()
					} else {
						databaseTestResponse(w, tc.after)
					}
				case step == 4 && step <= tc.requests && request == "POST /api/v1/settings/backup/backup":
					assertDatabaseRequestBody(t, r, `{"type":"mysql","name":"primary","detailName":"inventory"}`)
					if tc.writeStatus != 0 {
						http.Error(w, "private-panel-error", tc.writeStatus)
					} else {
						databaseTestResponse(w, `null`)
					}
				default:
					t.Errorf("unexpected request %d: %s", step, request)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			selection := DatabaseTarget{Engine: "mysql", Instance: "primary", ID: 16, Name: "inventory"}
			if err := client.BackupDatabase(ctx, selection); !errors.Is(err, tc.want) {
				t.Fatalf("backup error = %v, want %v", err, tc.want)
			}
			if got := next.Load(); got != tc.requests {
				t.Fatalf("requests = %d, want %d", got, tc.requests)
			}
		})
	}
}

func TestBackupDatabaseV1ChecksTheWholeSnapshotAcrossPages(t *testing.T) {
	var next atomic.Int32
	old := make([]string, 0, PageSize)
	for id := PageSize; id > 0; id-- {
		old = append(old, fmt.Sprintf(`{"id":%d,"source":"LOCAL","fileName":"inventory_%d.sql.gz"}`, id, id))
	}
	newRecord := fmt.Sprintf(`{"id":%d,"source":"LOCAL","backupType":"LOCAL","fileName":"inventory_new.sql.gz"}`, PageSize+1)
	client := newDatabaseTestClient(t, APIV1, func(w http.ResponseWriter, r *http.Request) {
		step := next.Add(1)
		request := r.Method + " " + r.URL.RequestURI()
		switch {
		case step == 1 && request == "GET /api/v1/databases/db/list/postgresql":
			databaseTestResponse(w, `[{"id":10,"database":"primary","type":"postgresql","from":"local"}]`)
		case step == 2 && request == "GET /api/v1/databases/db/item/postgresql":
			databaseTestResponse(w, `[{"id":16,"name":"inventory","database":"primary","from":"local"}]`)
		case step == 4 && request == "POST /api/v1/settings/backup/backup":
			assertDatabaseRequestBody(t, r, `{"type":"postgresql","name":"primary","detailName":"inventory"}`)
			databaseTestResponse(w, `null`)
		case (step == 3 || step == 5 || step == 6) && request == "POST /api/v1/settings/backup/record/search":
			page, total, items := 1, PageSize, strings.Join(old, ",")
			if step == 5 {
				total, items = PageSize+1, newRecord+","+strings.Join(old[:PageSize-1], ",")
			} else if step == 6 {
				page, total, items = 2, PageSize+1, old[PageSize-1]
			}
			assertDatabaseRequestBody(t, r, fmt.Sprintf(`{"type":"postgresql","name":"primary","detailName":"inventory","page":%d,"pageSize":%d}`, page, PageSize))
			databaseTestResponse(w, fmt.Sprintf(`{"total":%d,"items":[%s]}`, total, items))
		default:
			t.Errorf("unexpected request %d: %s", step, request)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	selection := DatabaseTarget{Engine: "postgresql", Instance: "primary", ID: 16, Name: "inventory"}
	if err := client.BackupDatabase(t.Context(), selection); err != nil {
		t.Fatal(err)
	}
	if got := next.Load(); got != 6 {
		t.Fatalf("requests = %d, want 6", got)
	}
}

func TestBackupDatabaseV1BlocksConcurrentCheckForSameTarget(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	checking, resume := make(chan struct{}), make(chan struct{})
	var next atomic.Int32
	client := newDatabaseTestClient(t, APIV1, func(w http.ResponseWriter, r *http.Request) {
		step := next.Add(1)
		request := r.Method + " " + r.URL.RequestURI()
		switch {
		case (step == 1 || step == 6) && request == "GET /api/v1/databases/db/list/mysql":
			databaseTestResponse(w, `[{"id":10,"database":"primary","type":"mysql","from":"local"}]`)
		case (step == 2 || step == 7) && request == "GET /api/v1/databases/db/item/mysql":
			databaseTestResponse(w, `[{"id":16,"name":"inventory","database":"primary","from":"local"}]`)
		case step == 3 && request == "POST /api/v1/settings/backup/record/search":
			databaseTestResponse(w, `{"total":0,"items":null}`)
		case (step == 4 || step == 9) && request == "POST /api/v1/settings/backup/backup":
			databaseTestResponse(w, `null`)
		case (step == 5 || step == 8) && request == "POST /api/v1/settings/backup/record/search":
			if step == 5 {
				close(checking)
				select {
				case <-resume:
				case <-ctx.Done():
					return
				}
			}
			databaseTestResponse(w, `{"total":1,"items":[{"id":100,"source":"LOCAL","fileName":"inventory_first.sql.gz"}]}`)
		case step == 10 && request == "POST /api/v1/settings/backup/record/search":
			databaseTestResponse(w, `{"total":2,"items":[{"id":101,"source":"LOCAL","fileName":"inventory_second.sql.gz"},{"id":100,"source":"LOCAL","fileName":"inventory_first.sql.gz"}]}`)
		default:
			t.Errorf("unexpected request %d: %s", step, request)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	otherClient, err := NewClient(client.origin+"/", APIV1, "different-test-key", "", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	selection := DatabaseTarget{Engine: "mysql", Instance: "primary", ID: 16, Name: "inventory"}
	finished := make(chan error, 1)
	go func() { finished <- client.BackupDatabase(ctx, selection) }()
	select {
	case <-checking:
	case err := <-finished:
		t.Fatalf("first backup finished before verification: %v", err)
	case <-ctx.Done():
		t.Fatal("first backup did not reach verification")
	}
	if err := otherClient.BackupDatabase(ctx, selection); !errors.Is(err, ErrOperationInProgress) {
		t.Fatalf("concurrent backup error = %v, want ErrOperationInProgress", err)
	}
	if got := next.Load(); got != 5 {
		t.Fatalf("concurrent backup made upstream requests: %d", got-5)
	}
	close(resume)
	if err := <-finished; err != nil {
		t.Fatalf("first backup failed: %v", err)
	}
	if err := otherClient.BackupDatabase(ctx, selection); err != nil {
		t.Fatalf("backup after lock release failed: %v", err)
	}
	if got := next.Load(); got != 10 {
		t.Fatalf("requests = %d, want 10", got)
	}
}

func TestBackupDatabaseWriteGuardErrorPassesThrough(t *testing.T) {
	blocked := errors.New("write blocked before dispatch")
	for _, version := range []string{APIV1, APIV2} {
		t.Run(version, func(t *testing.T) {
			var reads atomic.Int32
			prefix := "/api/" + version
			client := newDatabaseTestClient(t, version, func(w http.ResponseWriter, r *http.Request) {
				reads.Add(1)
				switch r.Method + " " + r.URL.RequestURI() {
				case "GET " + prefix + "/databases/db/list/mysql":
					databaseTestResponse(w, `[{"id":10,"database":"primary","type":"mysql","from":"local"}]`)
				case "GET " + prefix + "/databases/db/item/mysql":
					databaseTestResponse(w, `[{"id":16,"name":"inventory","database":"primary","from":"local"}]`)
				case "POST /api/v1/settings/backup/record/search":
					databaseTestResponse(w, `{"total":0,"items":null}`)
				default:
					t.Errorf("guarded backup reached an unexpected endpoint: %s %s", r.Method, r.URL.RequestURI())
					w.WriteHeader(http.StatusNotFound)
				}
			}).WithWriteGuard(func(context.Context) (func(), error) {
				return nil, blocked
			})
			selection := DatabaseTarget{Engine: "mysql", Instance: "primary", ID: 16, Name: "inventory"}
			if err := client.BackupDatabase(t.Context(), selection); err != blocked {
				t.Fatalf("guard error = %v, want original error %v", err, blocked)
			}
			want := int32(2)
			if version == APIV1 {
				want = 3
			}
			if got := reads.Load(); got != want {
				t.Fatalf("requests = %d, want %d preflight reads only", got, want)
			}
		})
	}
}

func TestBackupDatabaseRejectsUnverifiableOrUnsafeTarget(t *testing.T) {
	for _, tc := range []struct {
		name, instance, scope, items string
	}{
		{"remote instance", "primary", "remote", `[{"id":16,"name":"inventory","database":"primary","from":"local"}]`},
		{"remote row", "primary", "local", `[{"id":16,"name":"inventory","database":"primary","from":"remote"}]`},
		{"wrong instance", "primary", "local", `[{"id":16,"name":"inventory","database":"other","from":"local"}]`},
		{"missing id", "primary", "local", `[{"id":17,"name":"inventory","database":"primary","from":"local"}]`},
		{"unsafe instance name", "primary/nested", "local", `[{"id":16,"name":"inventory","database":"primary/nested","from":"local"}]`},
		{"unsafe database name", "primary", "local", `[{"id":16,"name":"-inventory","database":"primary","from":"local"}]`},
		{"same scoped name", "primary", "local", `[{"id":16,"name":"inventory","database":"primary","from":"local"},{"id":17,"name":"inventory","database":"primary","from":"local"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newDatabaseTestClient(t, APIV1, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.RequestURI() {
				case "GET /api/v1/databases/db/list/mysql":
					databaseTestResponse(w, fmt.Sprintf(`[{"id":10,"database":%q,"type":"mysql","from":%q}]`, tc.instance, tc.scope))
				case "GET /api/v1/databases/db/item/mysql":
					databaseTestResponse(w, tc.items)
				default:
					t.Errorf("unsafe target reached non-catalog endpoint: %s %s", r.Method, r.URL.RequestURI())
					w.WriteHeader(http.StatusNotFound)
				}
			})
			selection := DatabaseTarget{Engine: "mysql", Instance: tc.instance, ID: 16, Name: "inventory"}
			if err := client.BackupDatabase(t.Context(), selection); !errors.Is(err, ErrTarget) {
				t.Fatalf("backup error = %v, want ErrTarget", err)
			}
		})
	}
}

func TestBackupDatabaseRejectsRenameAfterConfirmation(t *testing.T) {
	for _, version := range []string{APIV1, APIV2} {
		t.Run(version, func(t *testing.T) {
			client := newDatabaseTestClient(t, version, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.RequestURI() {
				case "GET /api/" + version + "/databases/db/list/mysql":
					databaseTestResponse(w, `[{"id":10,"database":"primary","type":"mysql","from":"local"}]`)
				case "GET /api/" + version + "/databases/db/item/mysql":
					databaseTestResponse(w, `[{"id":16,"name":"new_inventory","database":"primary","from":"local"}]`)
				default:
					t.Errorf("renamed target reached non-catalog endpoint: %s %s", r.Method, r.URL.RequestURI())
					w.WriteHeader(http.StatusNotFound)
				}
			})
			selection := DatabaseTarget{Engine: "mysql", Instance: "primary", ID: 16, Name: "inventory"}
			if err := client.BackupDatabase(t.Context(), selection); !errors.Is(err, ErrTarget) {
				t.Fatalf("backup error = %v, want ErrTarget", err)
			}
		})
	}
}

func TestBackupDatabaseRequiresSafeConfirmedName(t *testing.T) {
	client := newDatabaseTestClient(t, APIV2, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("invalid selection reached panel: %s %s", r.Method, r.URL.RequestURI())
		w.WriteHeader(http.StatusNotFound)
	})
	for _, name := range []string{"", "-inventory", "invalid/name"} {
		selection := DatabaseTarget{Engine: "mysql", Instance: "primary", ID: 16, Name: name}
		if err := client.BackupDatabase(t.Context(), selection); !errors.Is(err, ErrQuery) {
			t.Errorf("invalid name error = %v, want ErrQuery", err)
		}
	}
}

func TestDatabaseTargetAuditLabelUsesOnlyValidatedIdentifiers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target DatabaseTarget
		want   string
	}{
		{"valid", DatabaseTarget{Engine: "postgresql", Instance: "primary-db", ID: 16, Name: "inventory_1"}, "postgresql/primary-db/inventory_1"},
		{"unknown engine", DatabaseTarget{Engine: "unlisted-engine", Instance: "primary-db", ID: 16, Name: "inventory"}, "database #16"},
		{"invalid instance", DatabaseTarget{Engine: "mysql", Instance: "invalid/instance", ID: 16, Name: "inventory"}, "database #16"},
		{"invalid name", DatabaseTarget{Engine: "mariadb", Instance: "primary-db", ID: 16, Name: "invalid\nname"}, "database #16"},
		{"invalid id", DatabaseTarget{Engine: "postgresql", Instance: "primary-db", ID: 1 << 63, Name: "inventory"}, "database"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.target.AuditLabel(); got != tc.want {
				t.Fatalf("audit label = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBackupDatabaseRejectsUnexpectedEngine(t *testing.T) {
	client := newDatabaseTestClient(t, APIV2, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/api/v2/databases/db/list/mysql" {
			t.Errorf("unexpected request for invalid engine: %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
			return
		}
		databaseTestResponse(w, `[{"id":10,"database":"primary","type":"mariadb","from":"local"}]`)
	})
	selection := DatabaseTarget{Engine: "mysql", Instance: "primary", ID: 16, Name: "inventory"}
	if err := client.BackupDatabase(t.Context(), selection); !errors.Is(err, ErrResponse) {
		t.Fatalf("engine mismatch error = %v, want ErrResponse", err)
	}
	selection.Engine = "mysql-cluster"
	if err := client.BackupDatabase(t.Context(), selection); !errors.Is(err, ErrQuery) {
		t.Fatalf("unsupported engine error = %v, want ErrQuery", err)
	}
}

func TestBackupDatabaseV2RequiresMatchingLocalRecordOutcome(t *testing.T) {
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	for _, tc := range []struct {
		name, engine, account string
		status                []string
		ambiguousSubmission   bool
		want                  error
	}{
		{name: "waits for its own success", engine: "postgresql", account: "LOCAL", status: []string{"Waiting", "Success"}},
		{name: "record confirms failure after ambiguous acknowledgement", engine: "mysql", account: "LOCAL", status: []string{"Failed"}, ambiguousSubmission: true, want: ErrBackupFailed},
		{name: "nonlocal record cannot confirm local success", engine: "mysql", account: "S3", status: []string{"Success"}, want: ErrBackupUnconfirmed},
		{name: "missing record before cancellation is not success", engine: "postgresql", account: "LOCAL", status: []string{""}, want: ErrBackupUnconfirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var next atomic.Int32
			var submittedTask atomic.Pointer[string]
			client := newDatabaseTestClient(t, APIV2, func(w http.ResponseWriter, r *http.Request) {
				step := next.Add(1)
				request := r.Method + " " + r.URL.RequestURI()
				switch {
				case step == 1 && request == "GET /api/v2/databases/db/list/"+tc.engine:
					databaseTestResponse(w, fmt.Sprintf(`[{"id":10,"database":"primary","type":%q,"from":"local"}]`, tc.engine))
				case step == 2 && request == "GET /api/v2/databases/db/item/"+tc.engine:
					databaseTestResponse(w, `[{"id":16,"name":"inventory","database":"primary","from":"local"}]`)
				case step == 3 && request == "POST /api/v2/backups/backup":
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("read backup body: %v", err)
					}
					taskID, _ := body["taskID"].(string)
					if !uuid.MatchString(taskID) || !reflect.DeepEqual(body, map[string]any{
						"type": tc.engine, "name": "primary", "detailName": "inventory", "taskID": taskID,
					}) {
						t.Errorf("unexpected backup body: %v", body)
					}
					submittedTask.Store(&taskID)
					if tc.ambiguousSubmission {
						http.Error(w, "private-panel-error", http.StatusInternalServerError)
						return
					}
					// Agent helper.Success has no data field.
					_, _ = fmt.Fprint(w, `{"code":200,"message":""}`)
				case step >= 4 && int(step)-4 < len(tc.status) && request == "POST /api/v2/backups/record/search":
					assertDatabaseRequestBody(t, r, fmt.Sprintf(`{"type":%q,"name":"primary","detailName":"inventory","page":1,"pageSize":50}`, tc.engine))
					other := `{"id":100,"taskID":"7da91d8a-fa67-4de6-8c11-b9cef39f3e90","status":"Success","downloadAccountID":1,"accountType":"LOCAL","fileName":"inventory_old.sql.gz"}`
					if tc.status[step-4] == "" {
						databaseTestResponse(w, `{"total":1,"items":[`+other+`]}`)
						cancel()
						return
					}
					current := fmt.Sprintf(`{"id":101,"taskID":%q,"status":%q,"downloadAccountID":1,"accountType":%q,"fileName":"inventory_20260203101112a1b2c.sql.gz","message":"private-panel-error"}`,
						*submittedTask.Load(), tc.status[step-4], tc.account)
					databaseTestResponse(w, `{"total":2,"items":[`+other+`,`+current+`]}`)
				default:
					t.Errorf("unexpected request %d: %s", step, request)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			selection := DatabaseTarget{Engine: tc.engine, Instance: "primary", ID: 16, Name: "inventory"}
			err := client.BackupDatabase(ctx, selection)
			if !errors.Is(err, tc.want) || err != nil && strings.Contains(err.Error(), "private-panel-error") {
				t.Fatalf("backup error = %v, want %v with no upstream error detail", err, tc.want)
			}
			if got := int(next.Load()); got != 3+len(tc.status) {
				t.Fatalf("requests = %d, want %d", got, 3+len(tc.status))
			}
		})
	}
}
