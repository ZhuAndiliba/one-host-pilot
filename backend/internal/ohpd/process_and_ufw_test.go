package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

func TestUFW_LimitSourceDirectionEnableDisableReload(t *testing.T) {
	srv, _, captured := setupUFWTestServer(t, 2222, true)

	// 1. ufw_limit with source CIDR and comment
	rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ufw-1/actions", protocol.HostActionRequest{
		ActionCode:      "ufw_limit",
		TargetType:      "firewall",
		TargetLabel:     "2222/tcp",
		ViaConfirmation: true,
		Params: map[string]string{
			"port":    "2222",
			"proto":   "tcp",
			"source":  "10.0.0.0/8",
			"comment": "SSH rate limit",
		},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on ufw_limit, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. ufw_allow outbound with single IP source
	rec = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ufw-1/actions", protocol.HostActionRequest{
		ActionCode:      "ufw_allow",
		TargetType:      "firewall",
		TargetLabel:     "5432/tcp",
		ViaConfirmation: true,
		Params: map[string]string{
			"port":      "5432",
			"proto":     "tcp",
			"direction": "out",
			"source":    "192.168.1.50",
		},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on ufw_allow out+source, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. ufw_delete limit rule with source CIDR
	rec = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ufw-1/actions", protocol.HostActionRequest{
		ActionCode:      "ufw_delete",
		TargetType:      "firewall",
		TargetLabel:     "8080/tcp",
		ViaConfirmation: true,
		Params: map[string]string{
			"portProto":  "8080/tcp",
			"ruleAction": "limit",
			"source":     "10.0.0.0/8",
		},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on ufw_delete limit+source, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. ufw_enable MUST pre-allow BOTH port 22 and custom host SSH port 2222 BEFORE --force enable!
	rec = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ufw-1/actions", protocol.HostActionRequest{
		ActionCode:      "ufw_enable",
		TargetType:      "firewall",
		TargetLabel:     "ufw",
		ViaConfirmation: true,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on ufw_enable, got %d: %s", rec.Code, rec.Body.String())
	}

	// 5. ufw_reload & ufw_disable
	for _, code := range []string{"ufw_reload", "ufw_disable"} {
		rec = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ufw-1/actions", protocol.HostActionRequest{
			ActionCode:      code,
			TargetType:      "firewall",
			TargetLabel:     "ufw",
			ViaConfirmation: true,
		}, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 on %s, got %d: %s", code, rec.Code, rec.Body.String())
		}
	}

	expectedCalls := [][]string{
		{"ufw", "limit", "from", "10.0.0.0/8", "to", "any", "port", "2222", "proto", "tcp", "comment", "SSH rate limit"},
		{"ufw", "allow", "out", "from", "192.168.1.50", "to", "any", "port", "5432", "proto", "tcp"},
		{"ufw", "--force", "delete", "limit", "from", "10.0.0.0/8", "to", "any", "port", "8080", "proto", "tcp"},
		{"ufw", "allow", "22/tcp", "comment", "OH Pilot SSH guard"},
		{"ufw", "allow", "2222/tcp", "comment", "OH Pilot SSH guard"},
		{"ufw", "--force", "enable"},
		{"ufw", "reload"},
		{"ufw", "disable"},
	}
	if !reflect.DeepEqual(*captured, expectedCalls) {
		t.Fatalf("ufw argv mismatch:\ngot:  %#v\nwant: %#v", *captured, expectedCalls)
	}

	// 6. Invalid source/direction MUST be rejected with 400 and ZERO ufw calls.
	beforeCount := len(*captured)
	for _, params := range []map[string]string{
		{"port": "8080", "proto": "tcp", "source": "10.0.0.0/8;id"},
		{"port": "8080", "proto": "tcp", "source": "not-an-ip"},
		{"port": "8080", "proto": "tcp", "direction": "both"},
	} {
		bad := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ufw-1/actions", protocol.HostActionRequest{
			ActionCode:      "ufw_allow",
			TargetType:      "firewall",
			ViaConfirmation: true,
			Params:          params,
		}, nil)
		if bad.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid params %+v, got %d (%s)", params, bad.Code, bad.Body.String())
		}
	}
	if len(*captured) != beforeCount {
		t.Fatalf("expected 0 ufw invocations on invalid source/direction")
	}
}

func TestHostDetail_EnrichesListeningPortProcessNamesAndLiveNetwork(t *testing.T) {
	store := NewMemStore()
	cfg := DefaultConfig()
	srv := NewServer(cfg, store)
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return t0 })

	exec := NewLocalExecutor()
	exec.Runner = func(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
		switch name {
		case "ss":
			return []byte(`Netid   State    Recv-Q   Send-Q     Local Address:Port      Peer Address:Port  Process
tcp     LISTEN   0        511              0.0.0.0:443            0.0.0.0:*      users:(("nginx",pid=614,fd=7))
tcp     LISTEN   0        4096             0.0.0.0:8080           0.0.0.0:*      users:(("docker-proxy",pid=9100,fd=4))
`), nil
		case "ufw":
			return []byte(`Status: active
Logging: on (low)
Default: deny (incoming), allow (outgoing), disabled (routed)

To                         Action      From
--                         ------      ----
22/tcp                     ALLOW IN    Anywhere
443/tcp                    ALLOW IN    Anywhere                  # HTTPS
`), nil
		default:
			return nil, errors.New("unexpected command: " + name)
		}
	}
	srv.SetExecutor(exec)

	cred, _ := GenerateCredential("host-net-1")
	reg, _ := store.RegisterHost(context.Background(), protocol.RegisterHostRequest{ID: "host-net-1", Name: "Net Host"}, cred, t0)

	// Unprivileged probe reports ports WITHOUT processName or pid.
	rep := protocol.ProbeReport{
		HostID:        "host-net-1",
		CredentialID:  reg.CredentialID,
		Seq:           1,
		CollectedAt:   t0,
		PayloadDigest: "sha256:net-1",
		Inventory: &protocol.ProbeInventory{
			ListeningPorts: []protocol.ProbeListeningPort{
				{Proto: "tcp", BindAddr: "0.0.0.0", Port: 443, ProcessName: "", PID: nil, Exposure: "public", FirewallAction: "allow"},
				{Proto: "tcp", BindAddr: "0.0.0.0", Port: 8080, ProcessName: "", PID: nil, Exposure: "public", FirewallAction: "deny"},
			},
			SystemdUnits: []protocol.ProbeSystemdUnit{
				{Name: "nginx.service", ActiveState: "active", SubState: "running", PID: protocol.IntPtr(614)},
			},
			DockerContainers: []protocol.ProbeDockerContainer{
				{ID: "ctr123", Name: "api-server", State: "running", Ports: []string{"0.0.0.0:8080->3000/tcp"}},
			},
		},
	}
	if rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", rep, probeHeaders(reg)); rec.Code != http.StatusOK {
		t.Fatalf("probe report failed: %d %s", rec.Code, rec.Body.String())
	}

	// GET /detail MUST enrich missing processName, pid, containerName, and systemdUnit!
	detRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-net-1/detail", nil, nil)
	if detRec.Code != http.StatusOK {
		t.Fatalf("get host detail failed: %d %s", detRec.Code, detRec.Body.String())
	}
	var detail protocol.HostDetailBundle
	_ = json.Unmarshal(detRec.Body.Bytes(), &detail)
	if len(detail.ListeningPorts) != 2 {
		t.Fatalf("expected 2 ports, got %d", len(detail.ListeningPorts))
	}
	p443 := detail.ListeningPorts[0]
	if p443.ProcessName != "nginx" || p443.PID == nil || *p443.PID != 614 || p443.SystemdUnit != "nginx.service" {
		t.Fatalf("expected enriched nginx port 443, got %+v", p443)
	}
	p8080 := detail.ListeningPorts[1]
	if p8080.ProcessName != "docker-proxy" || p8080.PID == nil || *p8080.PID != 9100 || p8080.ContainerName != "api-server" {
		t.Fatalf("expected enriched docker port 8080, got %+v", p8080)
	}

	// GET /network/live returns live active state, default policy, ports, and rules.
	liveRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-net-1/network/live", nil, nil)
	if liveRec.Code != http.StatusOK {
		t.Fatalf("get live network failed: %d %s", liveRec.Code, liveRec.Body.String())
	}
	var live protocol.NetworkLiveResponse
	_ = json.Unmarshal(liveRec.Body.Bytes(), &live)
	if !live.FirewallActive || live.DefaultIncoming != "deny" || live.DefaultOutgoing != "allow" || len(live.FirewallRules) != 2 || len(live.ListeningPorts) != 2 {
		t.Fatalf("unexpected live network response: %+v", live)
	}
}

func TestProcesses_ListInspectAndSafeSignals(t *testing.T) {
	store := NewMemStore()
	cfg := DefaultConfig()
	srv := NewServer(cfg, store)
	t0 := time.Date(2026, 12, 2, 10, 30, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return t0 })

	var killCalls [][]string
	exec := NewLocalExecutor()
	exec.Runner = func(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
		switch name {
		case "ps":
			joined := strings.Join(args, " ")
			isIdentityCheck := strings.Contains(joined, "pid=,ppid=,comm=,args=")
			if strings.Contains(joined, "-p 4242") {
				if isIdentityCheck {
					return []byte("4242 1 node /usr/bin/node /opt/app/worker.js\n"), nil
				}
				return []byte(" 4242    1 www-data             Ssl   4.5  1.2 102400 500000  4   600 node            /usr/bin/node /opt/app/worker.js\n"), nil
			}
			if strings.Contains(joined, "-p 500") {
				if isIdentityCheck {
					return []byte("500 1 sshd /usr/sbin/sshd -D\n"), nil
				}
				return []byte("  500    1 root                 Ss    0.1  0.2   8192  64000  1 86400 sshd            /usr/sbin/sshd -D\n"), nil
			}
			if strings.Contains(joined, "-p 600") {
				if isIdentityCheck {
					return []byte("600 1 ohpd /usr/local/bin/ohpd serve\n"), nil
				}
				return []byte("  600    1 root                 Ssl   0.2  0.5  20480 200000  6 86400 ohpd            /usr/local/bin/ohpd serve\n"), nil
			}
			if strings.Contains(joined, "-p 700") {
				if isIdentityCheck {
					return []byte("700 2 kworker/0:1 [kworker/0:1]\n"), nil
				}
				return []byte("  700    2 root                 S     0.0  0.0      0      0  1 86400 kworker/0:1     [kworker/0:1]\n"), nil
			}
			if strings.Contains(joined, "-p 99999") {
				return nil, errors.New("exit status 1")
			}
			if strings.Contains(joined, "-p 1 -o comm=") {
				return []byte("systemd\n"), nil
			}
			if strings.Contains(joined, "--ppid 4242") {
				return []byte(" 4243 node S 0.5 20480\n"), nil
			}
			return []byte(`    1     0 root                 Ss    0.0  0.1  12288  168000  1  86400 systemd         /sbin/init
  500     1 root                 Ss    0.1  0.2   8192   64000  1  86400 sshd            /usr/sbin/sshd -D
  600     1 root                 Ssl   0.2  0.5  20480  200000  6  86400 ohpd            /usr/local/bin/ohpd serve
 4242     1 www-data             R     4.5  1.2 102400  500000  4    600 node            /usr/bin/node /opt/app/worker.js
`), nil
		case "ss":
			return []byte(`Netid   State    Recv-Q   Send-Q     Local Address:Port      Peer Address:Port  Process
tcp     LISTEN   0        511              0.0.0.0:3000           0.0.0.0:*      users:(("node",pid=4242,fd=18))
`), nil
		case "kill":
			killCalls = append(killCalls, append([]string{name}, args...))
			return []byte(""), nil
		default:
			return nil, errors.New("unexpected command: " + name)
		}
	}
	srv.SetExecutor(exec)

	cred, _ := GenerateCredential("host-proc-1")
	reg, _ := store.RegisterHost(context.Background(), protocol.RegisterHostRequest{ID: "host-proc-1", Name: "Proc Host"}, cred, t0)
	rep := protocol.ProbeReport{
		HostID:        "host-proc-1",
		CredentialID:  reg.CredentialID,
		Seq:           1,
		CollectedAt:   t0,
		PayloadDigest: "sha256:proc-1",
		Inventory: &protocol.ProbeInventory{
			SystemdUnits: []protocol.ProbeSystemdUnit{
				{Name: "ohpd.service", ActiveState: "active", SubState: "running", PID: protocol.IntPtr(600)},
			},
		},
	}
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", rep, probeHeaders(reg))

	// 1. List processes: verifies counts, listening port attachment, systemd link, and protected flags.
	listRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-proc-1/processes", nil, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list processes failed: %d %s", listRec.Code, listRec.Body.String())
	}
	var listResp protocol.HostProcessListResponse
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if listResp.TotalCount != 4 || listResp.RunningCount != 1 {
		t.Fatalf("unexpected process counts: %+v", listResp)
	}
	byPID := map[int]protocol.HostProcess{}
	for _, p := range listResp.Processes {
		byPID[p.PID] = p
	}
	if !byPID[500].Protected || !byPID[600].Protected || byPID[600].SystemdUnit != "ohpd.service" {
		t.Fatalf("expected sshd(500) and ohpd(600) protected + systemd unit linked: sshd=%+v ohpd=%+v", byPID[500], byPID[600])
	}
	if byPID[4242].Protected || len(byPID[4242].ListeningPorts) != 1 || byPID[4242].ListeningPorts[0] != "tcp:3000" {
		t.Fatalf("unexpected worker 4242: %+v", byPID[4242])
	}

	// 2. Inspect process 4242
	inspRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-proc-1/processes/4242", nil, nil)
	if inspRec.Code != http.StatusOK {
		t.Fatalf("inspect process failed: %d %s", inspRec.Code, inspRec.Body.String())
	}
	var insp protocol.HostProcessDetail
	_ = json.Unmarshal(inspRec.Body.Bytes(), &insp)
	if insp.ParentName != "systemd" || len(insp.Children) != 1 || insp.Children[0].PID != 4243 {
		t.Fatalf("unexpected process inspect: %+v", insp)
	}

	// 3. Valid process_term and process_hup on worker 4242
	termRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-proc-1/actions", protocol.HostActionRequest{
		ActionCode:      "process_term",
		TargetType:      "process",
		TargetObjectID:  "4242",
		TargetLabel:     "node (PID 4242)",
		ViaConfirmation: true,
		Params:          map[string]string{"pid": "4242", "processName": "node"},
	}, nil)
	if termRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on process_term, got %d: %s", termRec.Code, termRec.Body.String())
	}
	// SIGHUP is allowed on sshd (non-destructive reload)
	hupRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-proc-1/actions", protocol.HostActionRequest{
		ActionCode:      "process_hup",
		TargetType:      "process",
		TargetObjectID:  "500",
		TargetLabel:     "sshd (PID 500)",
		ViaConfirmation: true,
		Params:          map[string]string{"pid": "500", "processName": "sshd"},
	}, nil)
	if hupRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on process_hup sshd, got %d: %s", hupRec.Code, hupRec.Body.String())
	}

	expectedKills := [][]string{
		{"kill", "-s", "TERM", "4242"},
		{"kill", "-s", "HUP", "500"},
	}
	if !reflect.DeepEqual(killCalls, expectedKills) {
		t.Fatalf("kill argv mismatch:\ngot:  %#v\nwant: %#v", killCalls, expectedKills)
	}

	// 4. Safety guardrails MUST block protected processes, PID 1, kernel thread, PID reuse mismatch, and injection.
	beforeKills := len(killCalls)
	guardCases := []struct {
		name       string
		action     string
		params     map[string]string
		wantStatus int
	}{
		{"pid 1 blocked", "process_kill", map[string]string{"pid": "1"}, http.StatusConflict},
		{"sshd kill blocked", "process_kill", map[string]string{"pid": "500", "processName": "sshd"}, http.StatusConflict},
		{"ohpd term blocked", "process_term", map[string]string{"pid": "600", "processName": "ohpd"}, http.StatusConflict},
		{"kernel thread blocked", "process_term", map[string]string{"pid": "700", "processName": "kworker/0:1"}, http.StatusConflict},
		{"pid reuse name mismatch", "process_term", map[string]string{"pid": "4242", "processName": "python3"}, http.StatusConflict},
		{"nonexistent pid 404", "process_term", map[string]string{"pid": "99999"}, http.StatusNotFound},
		{"injection pid 400", "process_kill", map[string]string{"pid": "4242;id"}, http.StatusBadRequest},
	}
	for _, tc := range guardCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-proc-1/actions", protocol.HostActionRequest{
				ActionCode:      tc.action,
				TargetType:      "process",
				ViaConfirmation: true,
				Params:          tc.params,
			}, nil)
			if rec.Code != tc.wantStatus {
				t.Fatalf("%s: expected %d, got %d (%s)", tc.name, tc.wantStatus, rec.Code, rec.Body.String())
			}
		})
	}
	if len(killCalls) != beforeKills {
		t.Fatalf("expected ZERO extra kill calls on blocked cases, got %#v", killCalls[beforeKills:])
	}
}

func TestExtractEnvKeys_NeverLeaksValues(t *testing.T) {
	raw := []byte("DB_PASSWORD=SUPER_SECRET_123\x00APP_ENV=production\x00API_KEY=sk-live-secret\x00")
	keys := extractEnvKeysFromRawEnviron(raw)
	joined := strings.Join(keys, ",")
	if strings.Contains(joined, "SUPER_SECRET_123") || strings.Contains(joined, "sk-live-secret") {
		t.Fatalf("SECURITY VIOLATION: env values leaked: %v", keys)
	}
	want := []string{"API_KEY", "APP_ENV", "DB_PASSWORD"}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("env keys mismatch: got %v want %v", keys, want)
	}
}
