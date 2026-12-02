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

	"one-host-pilot/backend/internal/protocol"
)

func TestCrypto_AESGCMRoundTripAndMask(t *testing.T) {
	hexKey := strings.Repeat("ab", 32)
	key, err := ParseSecretKey(hexKey)
	if err != nil {
		t.Fatalf("ParseSecretKey failed: %v", err)
	}

	secret := "dU63ExampleSecretKey12345678ase5"
	enc, err := EncryptAPIKey(key, secret)
	if err != nil {
		t.Fatalf("EncryptAPIKey failed: %v", err)
	}
	if strings.Contains(enc, secret) {
		t.Fatalf("ciphertext must never contain plaintext")
	}

	dec, err := DecryptAPIKey(key, enc)
	if err != nil {
		t.Fatalf("DecryptAPIKey failed: %v", err)
	}
	if dec != secret {
		t.Fatalf("decrypted mismatch: got %q, want %q", dec, secret)
	}

	// Wrong key must fail decryption.
	wrongKey, _ := ParseSecretKey(strings.Repeat("cd", 32))
	if _, err := DecryptAPIKey(wrongKey, enc); err == nil {
		t.Fatalf("expected error decrypting with wrong key")
	}

	// Missing key returns ErrMissingSecretKey.
	if _, err := ParseSecretKey(""); !errors.Is(err, ErrMissingSecretKey) {
		t.Fatalf("expected ErrMissingSecretKey, got %v", err)
	}

	// Masking never exposes full key.
	if got := MaskAPIKey(secret); got != "dU63...ase5" {
		t.Fatalf("unexpected mask %q", got)
	}
	if got := MaskAPIKey("abcd"); got != "****" {
		t.Fatalf("unexpected short mask %q", got)
	}
}

func TestValidation_PanelURLAndPortSpec(t *testing.T) {
	if got, err := ValidatePanelURL("http://127.0.0.1:8888/"); err != nil || got != "http://127.0.0.1:8888" {
		t.Fatalf("expected normalized URL, got (%q, %v)", got, err)
	}
	for _, bad := range []string{"", "ftp://127.0.0.1:8888", "javascript:alert(1)", "http://"} {
		if _, err := ValidatePanelURL(bad); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("expected ErrInvalidInput for URL %q, got %v", bad, err)
		}
	}

	for _, good := range []string{"80", "5432", "8000:8100", "1:65535"} {
		if err := ValidatePortSpec(good); err != nil {
			t.Errorf("expected valid port %q, got %v", good, err)
		}
	}
	for _, bad := range []string{"", "0", "65536", "80;rm -rf /", "9000:8000", "80/tcp", "abc", "1:2:3"} {
		if err := ValidatePortSpec(bad); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("expected ErrInvalidInput for port %q, got %v", bad, err)
		}
	}
}

func TestClient_SignatureReadOverviewAndAllWriteActions(t *testing.T) {
	const testKey = "test-baota-api-key-99887766"
	fixedNow := time.Unix(1700000123, 0).UTC()

	keySum := md5.Sum([]byte(testKey))
	tokSum := md5.Sum([]byte("1700000123" + hex.EncodeToString(keySum[:])))
	expectedToken := hex.EncodeToString(tokSum[:])

	var seenActions []string
	failDatabases := false

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		if gotTime := r.Form.Get("request_time"); gotTime != "1700000123" {
			t.Errorf("request_time mismatch: %q", gotTime)
		}
		if gotTok := r.Form.Get("request_token"); gotTok != expectedToken {
			t.Errorf("request_token mismatch: got %q want %q", gotTok, expectedToken)
		}

		key := r.URL.Path + "?" + r.URL.RawQuery
		seenActions = append(seenActions, key)
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.URL.Path == "/system" && r.URL.Query().Get("action") == "GetSystemTotal":
			_, _ = w.Write([]byte(`{"system":"Ubuntu 20.04.6 LTS","version":"11.0.0","memTotal":24000,"memRealUsed":7800}`))
		case r.URL.Path == "/data" && r.URL.Query().Get("table") == "sites":
			_, _ = w.Write([]byte(`{"data":[{"id":1,"name":"app.example.com","path":"/www/wwwroot/app","status":"1","ps":"主站","addtime":"2026-01-01","edate":"0000-00-00","project_type":"PHP"}]}`))
		case r.URL.Path == "/data" && r.URL.Query().Get("table") == "firewall":
			_, _ = w.Write([]byte(`{"data":[{"id":5,"port":"5432","ps":"PgSQL数据库端口放行","addtime":"2026-01-02","status":1}]}`))
		case r.URL.Path == "/data" && r.URL.Query().Get("table") == "crontab":
			_, _ = w.Write([]byte(`{"data":[{"id":9,"name":"每日备份","type":"day","where_hour":3,"where_minute":30,"status":1,"addtime":"2026-01-03","echo":"cron_abc"}]}`))
		case r.URL.Path == "/data" && r.URL.Query().Get("table") == "databases":
			if failDatabases {
				_, _ = w.Write([]byte(`{"status":false,"msg":"database plugin unavailable"}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":2,"name":"ohp","username":"ohp","type":"PostgreSQL","ps":"控制面库","addtime":"2026-01-04","backup_count":3}]}`))
		case r.URL.Path == "/site" && (r.URL.Query().Get("action") == "SiteStart" || r.URL.Query().Get("action") == "SiteStop"):
			if r.Form.Get("id") != "1" || r.Form.Get("name") != "app.example.com" {
				t.Errorf("unexpected site form: %v", r.Form)
			}
			_, _ = w.Write([]byte(`{"status":true,"msg":"操作成功"}`))
		case r.URL.Path == "/firewall" && r.URL.Query().Get("action") == "AddAcceptPort":
			if r.Form.Get("port") != "8080" || r.Form.Get("ps") != "测试端口" || r.Form.Get("type") != "port" {
				t.Errorf("unexpected firewall add form: %v", r.Form)
			}
			_, _ = w.Write([]byte(`{"status":true,"msg":"放行成功"}`))
		case r.URL.Path == "/firewall" && r.URL.Query().Get("action") == "DelAcceptPort":
			if r.Form.Get("id") != "5" || r.Form.Get("port") != "8080" {
				t.Errorf("unexpected firewall del form: %v", r.Form)
			}
			_, _ = w.Write([]byte(`{"status":true,"msg":"删除成功"}`))
		case r.URL.Path == "/crontab" && (r.URL.Query().Get("action") == "StartTask" || r.URL.Query().Get("action") == "set_cron_status"):
			if r.Form.Get("id") != "9" {
				t.Errorf("unexpected crontab form: %v", r.Form)
			}
			_, _ = w.Write([]byte(`{"status":true,"msg":"任务已触发"}`))
		case r.URL.Path == "/database" && r.URL.Query().Get("action") == "ToBackup":
			if r.Form.Get("id") != "2" {
				t.Errorf("unexpected db backup form: %v", r.Form)
			}
			_, _ = w.Write([]byte(`{"status":true,"msg":"备份成功"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client, err := NewClient(ts.URL, testKey, false, 5*time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	client.SetClock(func() time.Time { return fixedNow })

	// 1. Full overview succeeds with clean data.
	ov, err := client.FetchOverview(context.Background(), protocol.BtPanelBinding{HostID: "h1", Bound: true})
	if err != nil {
		t.Fatalf("FetchOverview: %v", err)
	}
	if ov.System == nil || ov.System.Version != "11.0.0" {
		t.Fatalf("unexpected system info: %+v", ov.System)
	}
	if len(ov.Sites) != 1 || len(ov.FirewallRules) != 1 || len(ov.Crontabs) != 1 || len(ov.Databases) != 1 {
		t.Fatalf("unexpected overview counts: %+v", ov)
	}
	if ov.Crontabs[0].Cycle != "每天 03:30" {
		t.Fatalf("expected synthesized cycle '每天 03:30', got %q", ov.Crontabs[0].Cycle)
	}
	if len(ov.Warnings) != 0 {
		t.Fatalf("expected 0 warnings, got %v", ov.Warnings)
	}

	// 2. Partial table failure surfaces in warnings without failing overview.
	failDatabases = true
	ov2, err := client.FetchOverview(context.Background(), protocol.BtPanelBinding{HostID: "h1", Bound: true})
	if err != nil {
		t.Fatalf("FetchOverview partial error: %v", err)
	}
	if len(ov2.Sites) != 1 || len(ov2.Databases) != 0 || len(ov2.Warnings) != 1 {
		t.Fatalf("expected graceful partial warning, got sites=%d dbs=%d warnings=%v", len(ov2.Sites), len(ov2.Databases), ov2.Warnings)
	}

	// 3. All 7 allowlisted write actions succeed cleanly.
	actions := []protocol.BtPanelActionRequest{
		{Action: "bt_site_start", TargetID: "1", TargetLabel: "app.example.com"},
		{Action: "bt_site_stop", TargetID: "1", TargetLabel: "app.example.com"},
		{Action: "bt_firewall_add", TargetLabel: "8080", Params: map[string]string{"port": "8080", "ps": "测试端口"}},
		{Action: "bt_firewall_del", TargetID: "5", TargetLabel: "8080", Params: map[string]string{"port": "8080"}},
		{Action: "bt_crontab_run", TargetID: "9", TargetLabel: "每日备份"},
		{Action: "bt_crontab_toggle", TargetID: "9", TargetLabel: "每日备份"},
		{Action: "bt_database_backup", TargetID: "2", TargetLabel: "ohp"},
	}
	for _, act := range actions {
		msg, err := client.ExecuteAction(context.Background(), act)
		if err != nil || msg == "" {
			t.Fatalf("action %s failed: msg=%q err=%v", act.Action, msg, err)
		}
	}

	// 4. Invalid port & unknown action are rejected before calling panel.
	if _, err := client.ExecuteAction(context.Background(), protocol.BtPanelActionRequest{
		Action: "bt_firewall_add",
		Params: map[string]string{"port": "80;id"},
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on port injection, got %v", err)
	}
	if _, err := client.ExecuteAction(context.Background(), protocol.BtPanelActionRequest{
		Action: "bt_rm_rf",
	}); !errors.Is(err, ErrUnsupportedAction) {
		t.Fatalf("expected ErrUnsupportedAction, got %v", err)
	}
}

func TestClient_Baota13DockerSitesFirewallNewAndPgSQLManager(t *testing.T) {
	const testKey = "test-bt13-key-1234567890"
	var lastActionPath string
	var lastFormData string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		lastActionPath = r.URL.Path + "?" + r.URL.RawQuery
		lastFormData = r.Form.Get("data")
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.URL.Path == "/system":
			_, _ = w.Write([]byte(`{"system":"Ubuntu 20.04.6 LTS","version":"13.0.0","memTotal":24000,"memRealUsed":8100}`))
		case r.URL.Path == "/data" && r.URL.Query().Get("table") == "sites":
			_, _ = w.Write([]byte(`{"data":[
				{"id":1,"name":"subpage.example.org","path":"/www/wwwroot/subpage","status":"1","ps":"PHP站","addtime":"2026-01-01 00:00:00","edate":"0000-00-00","project_type":"PHP"},
				{"id":2,"name":"p","path":"/www/wwwroot/p","status":"1","ps":"Node站","addtime":"2026-01-02 00:00:00","edate":"0000-00-00","project_type":"Node"}
			]}`))
		case r.URL.Path == "/mod/docker/com/get_site_list":
			_, _ = w.Write([]byte(`{"status":true,"msg":"","data":[
				{"id":10,"name":"api.example.net","type":"反向代理","proxy_pass":"http://127.0.0.1:3000","status":1,"remark":"API反代","addtime":1730000000,"edate":"0000-00-00"},
				{"id":11,"name":"app.example.org","type":"反向代理","proxy_pass":"http://127.0.0.1:4000","status":0,"remark":"已停用站点","addtime":1730000100,"edate":"0000-00-00"}
			]}`))
		case r.URL.Path == "/mod/docker/com/set_site_status":
			if r.Form.Get("id") != "11" || r.Form.Get("site_name") != "app.example.org" || r.Form.Get("status") != "1" {
				t.Errorf("unexpected docker set_site_status form: %v", r.Form)
			}
			_, _ = w.Write([]byte(`{"status":true,"msg":"设置运行状态成功"}`))
		case r.URL.Path == "/data" && r.URL.Query().Get("table") == "firewall":
			_, _ = w.Write([]byte(`{"data":[{"id":1,"port":"5432","ps":"PgSQL数据库端口放行","addtime":"2026-01-01","status":1}]}`))
		case r.URL.Path == "/safe/firewall/get_rules_list":
			_, _ = w.Write([]byte(`[
				{"id":101,"ports":"5432","protocol":"tcp","address":"","types":"accept","brief":"","addtime":"2026-02-01 10:00:00","status":0},
				{"id":102,"ports":"443","protocol":"tcp","address":"0.0.0.0/0","types":"accept","brief":"HTTPS","addtime":"2026-02-02 10:00:00","status":0}
			]`))
		case r.URL.Path == "/safe/firewall/create_rules":
			_, _ = w.Write([]byte(`{"status":true,"msg":"ADD_SUCCESS"}`))
		case r.URL.Path == "/safe/firewall/remove_rules":
			_, _ = w.Write([]byte(`{"status":true,"msg":"DEL_SUCCESS"}`))
		case r.URL.Path == "/data" && r.URL.Query().Get("table") == "crontab":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.URL.Path == "/data" && r.URL.Query().Get("table") == "databases":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.URL.Path == "/plugin" && r.URL.Query().Get("name") == "pgsql_manager" && r.URL.Query().Get("s") == "get_database_list":
			_, _ = w.Write([]byte(`{"status":true,"data":[{"database":"ohp","username":"ohp","password":"SUPER_SECRET_PASSWORD","listen_ip":"127.0.0.1/32"}]}`))
		case r.URL.Path == "/plugin" && r.URL.Query().Get("name") == "pgsql_manager" && r.URL.Query().Get("s") == "pgsql_back":
			if r.Form.Get("database") != "ohp" {
				t.Errorf("unexpected pgsql_back form: %v", r.Form)
			}
			_, _ = w.Write([]byte(`{"status":true,"data":"备份成功"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client, err := NewClient(ts.URL, testKey, false, 5*time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	ov, err := client.FetchOverview(context.Background(), protocol.BtPanelBinding{HostID: "h1", Bound: true})
	if err != nil {
		t.Fatalf("FetchOverview: %v", err)
	}

	// 1. Merged sites: 2 legacy + 2 Docker = 4 total, accurate stopped status & projectType.
	if len(ov.Sites) != 4 {
		t.Fatalf("expected 4 merged sites, got %d: %+v", len(ov.Sites), ov.Sites)
	}
	if ov.Sites[2].ProjectType != "Docker反代" || ov.Sites[2].Status != "1" {
		t.Fatalf("unexpected docker site[2]: %+v", ov.Sites[2])
	}
	if ov.Sites[3].Name != "app.example.org" || ov.Sites[3].Status != "0" {
		t.Fatalf("expected stopped docker site app.example.org, got %+v", ov.Sites[3])
	}

	// 2. Baota 13 firewall_new rules with legacy 5432 remark backfilled + protocol/types/source!
	if len(ov.FirewallRules) != 2 {
		t.Fatalf("expected 2 firewall_new rules, got %d", len(ov.FirewallRules))
	}
	if ov.FirewallRules[0].Port != "5432" || ov.FirewallRules[0].PS != "PgSQL数据库端口放行" || ov.FirewallRules[0].Protocol != "tcp" || ov.FirewallRules[0].Types != "accept" {
		t.Fatalf("expected backfilled 5432 remark & protocol/types, got %+v", ov.FirewallRules[0])
	}

	// 3. PgSQL databases merged without exposing password.
	if len(ov.Databases) != 1 || ov.Databases[0].Type != "PostgreSQL" || ov.Databases[0].Name != "ohp" {
		t.Fatalf("expected 1 PostgreSQL database 'ohp', got %+v", ov.Databases)
	}
	if strings.Contains(ov.Databases[0].PS, "SUPER_SECRET_PASSWORD") {
		t.Fatalf("password must never leak into PS")
	}

	// 4. Baota 13 write routing: Docker site start, firewall_new add/del, pgsql_back.
	if _, err := client.ExecuteAction(context.Background(), protocol.BtPanelActionRequest{
		Action:      "bt_site_start",
		TargetID:    "11",
		TargetLabel: "app.example.org",
		Params:      map[string]string{"projectType": "Docker反代", "name": "app.example.org"},
	}); err != nil || !strings.HasPrefix(lastActionPath, "/mod/docker/com/set_site_status") {
		t.Fatalf("docker site start routing failed: path=%q err=%v", lastActionPath, err)
	}

	if _, err := client.ExecuteAction(context.Background(), protocol.BtPanelActionRequest{
		Action:      "bt_firewall_add",
		TargetLabel: "8088",
		Params:      map[string]string{"port": "8088", "protocol": "tcp", "types": "accept", "ps": "测试服务"},
	}); err != nil || !strings.HasPrefix(lastActionPath, "/safe/firewall/create_rules") || !strings.Contains(lastFormData, `"ports":"8088"`) {
		t.Fatalf("firewall_new create_rules routing failed: path=%q data=%q err=%v", lastActionPath, lastFormData, err)
	}

	if _, err := client.ExecuteAction(context.Background(), protocol.BtPanelActionRequest{
		Action:      "bt_firewall_del",
		TargetID:    "101",
		TargetLabel: "5432",
		Params:      map[string]string{"port": "5432", "protocol": "tcp", "types": "accept", "address": ""},
	}); err != nil || !strings.HasPrefix(lastActionPath, "/safe/firewall/remove_rules") || !strings.Contains(lastFormData, `"id":"101"`) {
		t.Fatalf("firewall_new remove_rules routing failed: path=%q data=%q err=%v", lastActionPath, lastFormData, err)
	}

	if _, err := client.ExecuteAction(context.Background(), protocol.BtPanelActionRequest{
		Action:      "bt_database_backup",
		TargetLabel: "ohp",
		Params:      map[string]string{"dbType": "PostgreSQL", "name": "ohp"},
	}); err != nil || !strings.Contains(lastActionPath, "s=pgsql_back") {
		t.Fatalf("pgsql_back routing failed: path=%q err=%v", lastActionPath, err)
	}

	// Shell injection attempt in PgSQL database name MUST be rejected BEFORE calling panel.
	if _, err := client.ExecuteAction(context.Background(), protocol.BtPanelActionRequest{
		Action:      "bt_database_backup",
		TargetLabel: "ohp;rm -rf /",
		Params:      map[string]string{"dbType": "PostgreSQL", "name": "ohp;rm -rf /"},
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on pgsql db name injection, got %v", err)
	}
}

func TestNewClient_ReusesSharedBoundedTransport(t *testing.T) {
	c1, err := NewClient("http://127.0.0.1:8888", "key-one", false, 5*time.Second)
	if err != nil {
		t.Fatalf("NewClient c1: %v", err)
	}
	c2, err := NewClient("http://127.0.0.1:8888", "key-two", false, 10*time.Second)
	if err != nil {
		t.Fatalf("NewClient c2: %v", err)
	}
	c3, err := NewClient("https://127.0.0.1:8888", "key-three", true, 5*time.Second)
	if err != nil {
		t.Fatalf("NewClient c3: %v", err)
	}
	c4, err := NewClient("https://127.0.0.1:8888", "key-four", true, 5*time.Second)
	if err != nil {
		t.Fatalf("NewClient c4: %v", err)
	}

	if c1.httpClient.Transport != c2.httpClient.Transport {
		t.Fatalf("expected NewClient(skipTLS=false) to reuse sharedTransport pointer")
	}
	if c3.httpClient.Transport != c4.httpClient.Transport {
		t.Fatalf("expected NewClient(skipTLS=true) to reuse sharedInsecureTransport pointer")
	}
	if c1.httpClient.Transport == c3.httpClient.Transport {
		t.Fatalf("expected secure and insecure transports to remain distinct")
	}

	for _, tr := range []*http.Transport{
		c1.httpClient.Transport.(*http.Transport),
		c3.httpClient.Transport.(*http.Transport),
	} {
		if tr.MaxIdleConns != 8 || tr.MaxIdleConnsPerHost != 2 || tr.MaxConnsPerHost != 4 {
			t.Fatalf("unexpected transport bounds: MaxIdleConns=%d MaxIdleConnsPerHost=%d MaxConnsPerHost=%d",
				tr.MaxIdleConns, tr.MaxIdleConnsPerHost, tr.MaxConnsPerHost)
		}
		if tr.IdleConnTimeout != 15*time.Second || tr.ResponseHeaderTimeout != 10*time.Second {
			t.Fatalf("unexpected transport timeouts: IdleConnTimeout=%s ResponseHeaderTimeout=%s",
				tr.IdleConnTimeout, tr.ResponseHeaderTimeout)
		}
	}
}

func TestClient_Baota13ProjectsListActionAndLogs(t *testing.T) {
	const testKey = "test-bt13-proj-key-9988"
	var lastPath string
	var lastData string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		lastPath = r.URL.Path
		lastData = r.Form.Get("data")
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/project/nodejs/get_project_list":
			_, _ = w.Write([]byte(`{"data":[{"id":4,"name":"p","path":"/root","project_type":"Node","listen":[8912],"listen_ok":true,"addtime":"2026-11-20 07:28:24","project_config":{"project_script":"node /root/server.js","port":8912}}]}`))
		case "/project/go/get_project_list":
			_, _ = w.Write([]byte(`{"data":[{"id":7,"name":"api-gw","path":"/opt/api-gw","project_type":"Go","listen":[9001],"run":false,"addtime":"2026-11-21 10:00:00"}]}`))
		case "/project/other/get_project_list":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case "/project/python/get_project_list":
			_, _ = w.Write([]byte(`{"status":false,"msg":"在[python]模块中找不到[get_project_list]方法"}`))
		case "/project/nodejs/restart_project", "/project/nodejs/start_project", "/project/nodejs/stop_project":
			_, _ = w.Write([]byte(`{"status":true,"msg":"操作成功"}`))
		case "/project/nodejs/get_project_log":
			_, _ = w.Write([]byte(`{"status":true,"data":"line1 -&gt; ok\nline2\nline3\n"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client, err := NewClient(ts.URL, testKey, false, 5*time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	// 1. ListProjects merges Node + Go while gracefully ignoring python 404/false.
	projects, err := client.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("ListProjects failed: %v", err)
	}
	if len(projects) != 2 {
		t.Fatalf("expected 2 projects (Node p + Go api-gw), got %d: %+v", len(projects), projects)
	}
	if projects[0].Name != "p" || projects[0].RunStatus != "running" || projects[0].Port != "8912" || projects[0].RunCmd != "node /root/server.js" {
		t.Fatalf("unexpected Node project p: %+v", projects[0])
	}
	if projects[1].Name != "api-gw" || projects[1].ProjectType != "Go" || projects[1].RunStatus != "stopped" {
		t.Fatalf("unexpected Go project: %+v", projects[1])
	}

	// 2. ProjectAction & ExecuteAction routing.
	if msg, err := client.ExecuteAction(context.Background(), protocol.BtPanelActionRequest{
		Action:      "bt_project_restart",
		TargetLabel: "p",
		Params:      map[string]string{"projectType": "Node", "name": "p"},
	}); err != nil || msg != "操作成功" || lastPath != "/project/nodejs/restart_project" || !strings.Contains(lastData, `"project_name":"p"`) {
		t.Fatalf("bt_project_restart failed: msg=%q path=%q data=%q err=%v", msg, lastPath, lastData, err)
	}

	// 3. GetProjectLogs decodes HTML entities and respects tail.
	logsResp, err := client.GetProjectLogs(context.Background(), "h1", "Node", "p", 2)
	if err != nil {
		t.Fatalf("GetProjectLogs failed: %v", err)
	}
	if len(logsResp.Lines) != 2 || logsResp.Lines[0] != "line2" || logsResp.Lines[1] != "line3" {
		t.Fatalf("expected tail 2 lines [line2 line3], got %+v", logsResp.Lines)
	}
	logsAll, err := client.GetProjectLogs(context.Background(), "h1", "Node", "p", 10)
	if err != nil || len(logsAll.Lines) != 3 || logsAll.Lines[0] != "line1 -> ok" {
		t.Fatalf("expected HTML-unescaped log line 'line1 -> ok', got %+v err=%v", logsAll.Lines, err)
	}
}

func TestFetchOverview_ShortCircuitsOnAuthError(t *testing.T) {
	var hits int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":false,"msg":"密钥校验失败"}`))
	}))
	defer ts.Close()

	client, err := NewClient(ts.URL, "wrong-api-key-value", false, 5*time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	// 1. FetchOverview MUST stop after EXACTLY 1 HTTP request when GetSystemTotal fails auth.
	hits = 0
	ov, err := client.FetchOverview(context.Background(), protocol.BtPanelBinding{HostID: "host-kra", Bound: true})
	if err != nil {
		t.Fatalf("FetchOverview returned unexpected hard error: %v", err)
	}
	if hits != 1 {
		t.Fatalf("expected FetchOverview to short-circuit after EXACTLY 1 HTTP request, got %d", hits)
	}
	if len(ov.Warnings) != 1 || !strings.Contains(ov.Warnings[0], "密钥校验失败") {
		t.Fatalf("expected single auth warning, got %+v", ov.Warnings)
	}
	if ov.Sites == nil || ov.Projects == nil || ov.FirewallRules == nil || ov.Crontabs == nil || ov.Databases == nil {
		t.Fatalf("expected empty non-nil slices on short-circuit")
	}

	// 2. Individual multi-endpoint list methods MUST also stop after 1 HTTP request on auth error.
	for name, fn := range map[string]func() error{
		"ListSites":         func() error { _, e := client.ListSites(context.Background()); return e },
		"ListProjects":      func() error { _, e := client.ListProjects(context.Background()); return e },
		"ListFirewallRules": func() error { _, e := client.ListFirewallRules(context.Background()); return e },
		"ListDatabases":     func() error { _, e := client.ListDatabases(context.Background()); return e },
	} {
		hits = 0
		if e := fn(); e == nil || !strings.Contains(e.Error(), "密钥校验失败") {
			t.Fatalf("%s: expected auth error, got %v", name, e)
		}
		if hits != 1 {
			t.Fatalf("%s: expected EXACTLY 1 HTTP request on auth failure, got %d", name, hits)
		}
	}
}
