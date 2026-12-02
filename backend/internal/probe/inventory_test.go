package probe

import (
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

func TestParseSystemctlListUnitsFailedFirst(t *testing.T) {
	raw := `ssh.service          loaded active   running OpenBSD Secure Shell server
apt-daily.service    loaded inactive dead    Daily apt download activities
auditd.service       not-found inactive dead auditd.service
nginx.service        loaded failed   failed  A high performance web server
docker.service       loaded active   running Docker Application Container Engine
`
	units := ParseSystemctlListUnits(raw, 10)
	if len(units) != 3 {
		t.Fatalf("expected 3 units (excluding dead/not-found), got %d: %+v", len(units), units)
	}
	if units[0].Name != "nginx.service" || units[0].ActiveState != "failed" {
		t.Fatalf("expected failed nginx.service first, got %+v", units[0])
	}
	if units[1].Name != "docker.service" || units[2].Name != "ssh.service" {
		t.Fatalf("unexpected ordering: %+v", units)
	}
}

func TestParseDockerPS(t *testing.T) {
	raw := strings.Join([]string{
		"ca1be3a85856\tnew-api\tcalciumion/new-api:latest\trunning\tUp 2 weeks (healthy)\t0.0.0.0:65530->3000/tcp, :::65530->3000/tcp\tnew-api\t2026-11-16 22:16:08 -0500 EST",
		"deadbeef1234\tworker-broken\tapp/worker:v2\texited\tExited (1) 2 minutes ago (unhealthy)\t\tapp\t2026-11-20 10:00:00 -0500 EST",
	}, "\n")

	containers := ParseDockerPS(raw, 50)
	if len(containers) != 2 {
		t.Fatalf("expected 2 containers, got %d", len(containers))
	}
	// Unhealthy/exited first
	if containers[0].Name != "worker-broken" || containers[0].Health != "unhealthy" || containers[0].State != "exited" {
		t.Fatalf("unexpected first container: %+v", containers[0])
	}
	if containers[1].Name != "new-api" || containers[1].Health != "healthy" || containers[1].ComposeProject != "new-api" {
		t.Fatalf("unexpected second container: %+v", containers[1])
	}
	if len(containers[1].Ports) != 2 {
		t.Fatalf("expected 2 port mappings, got %v", containers[1].Ports)
	}
	if containers[1].CPUPct != nil || containers[1].MemMB != nil {
		t.Fatalf("expected nil cpu/mem pointers for ps-only collector")
	}
}

func TestParseSSTLNPAndUFW(t *testing.T) {
	ufwRaw := `Status: active

To                         Action      From
--                         ------      ----
22/tcp                     ALLOW       Anywhere
443/tcp                    ALLOW       Anywhere                  # HTTPS
20200:20300/tcp            LIMIT       Anywhere
`
	rules, active := ParseUFWStatus(ufwRaw)
	if !active || len(rules) != 3 {
		t.Fatalf("expected active UFW with 3 rules, got active=%v len=%d", active, len(rules))
	}
	if rules[1].Comment != "HTTPS" || rules[2].Action != "limit" {
		t.Fatalf("unexpected rules: %+v", rules)
	}

	ssRaw := `State     Recv-Q    Send-Q       Local Address:Port        Peer Address:Port    Process
LISTEN    0         128                0.0.0.0:22               0.0.0.0:*        users:(("sshd",pid=291829,fd=3))
LISTEN    0         200              127.0.0.1:5432             0.0.0.0:*        users:(("postgres",pid=3418435,fd=8))
LISTEN    0         511                   [::]:443                 [::]:*        users:(("nginx",pid=614,fd=7))
LISTEN    0         511                0.0.0.0:9999             0.0.0.0:*
`
	ports := ParseSSTLNP(ssRaw, rules, active)
	if len(ports) != 4 {
		t.Fatalf("expected 4 listening ports, got %d", len(ports))
	}

	// Port 22: public, allow, sshd pid 291829
	if ports[0].Port != 22 || ports[0].Exposure != "public" || ports[0].FirewallAction != "allow" || ports[0].ProcessName != "sshd" || ports[0].PID == nil || *ports[0].PID != 291829 {
		t.Fatalf("unexpected port 22: %+v", ports[0])
	}
	// Port 443: tcp6, public, allow
	if ports[1].Port != 443 || ports[1].Proto != "tcp6" || ports[1].FirewallAction != "allow" {
		t.Fatalf("unexpected port 443: %+v", ports[1])
	}
	// Port 5432: loopback, allow
	if ports[2].Port != 5432 || ports[2].Exposure != "loopback" || ports[2].FirewallAction != "allow" {
		t.Fatalf("unexpected port 5432: %+v", ports[2])
	}
	// Port 9999: no ufw rule -> deny, no pid visible -> nil
	if ports[3].Port != 9999 || ports[3].FirewallAction != "deny" || ports[3].PID != nil {
		t.Fatalf("unexpected port 9999: %+v", ports[3])
	}
}

func TestParseNginxConfig(t *testing.T) {
	conf := `server {
    listen 80;
    server_name app.example.com www.example.com;
    return 301 https://$host$request_uri;
}
server {
    listen 443 ssl http2;
    server_name app.example.com;
    ssl_certificate /etc/letsencrypt/live/app.example.com/fullchain.pem;
    location / {
        proxy_pass http://127.0.0.1:18080;
    }
}
`
	mockCert := func(path string) (string, *int) {
		if path != "/etc/letsencrypt/live/app.example.com/fullchain.pem" {
			t.Errorf("unexpected cert path: %s", path)
		}
		return "app.example.com", protocol.IntPtr(10)
	}

	site, ok := ParseNginxConfig("app.example.com.conf", conf, mockCert)
	if !ok {
		t.Fatalf("expected valid nginx site")
	}
	if site.Name != "app.example.com" {
		t.Fatalf("name = %q", site.Name)
	}
	if len(site.ServerNames) != 2 || site.ServerNames[0] != "app.example.com" || site.ServerNames[1] != "www.example.com" {
		t.Fatalf("server_names = %v", site.ServerNames)
	}
	if len(site.ListenPorts) != 2 || site.ListenPorts[0] != 80 || site.ListenPorts[1] != 443 {
		t.Fatalf("listen_ports = %v", site.ListenPorts)
	}
	if site.RootOrUpstream != "http://127.0.0.1:18080" {
		t.Fatalf("root_or_upstream = %q", site.RootOrUpstream)
	}
	if site.TLSDaysLeft == nil || *site.TLSDaysLeft != 10 || site.Status != "warn" {
		t.Fatalf("expected warn status for 10 days left, got status=%q days=%v", site.Status, site.TLSDaysLeft)
	}

	// Non-server helper config must be skipped
	_, helperOK := ParseNginxConfig("00_upstream.conf", "upstream backend { server 127.0.0.1:3000; }\n", nil)
	if helperOK {
		t.Fatalf("expected upstream-only file to be skipped")
	}
}

func TestParseSSHDConfigAndAuthorizedKeys(t *testing.T) {
	sshdConf := `# comment
Port 2222
Port 22
PermitRootLogin without-password
PasswordAuthentication no
PubkeyAuthentication yes
MaxAuthTries 4
Match User backup
    PasswordAuthentication yes
`
	policy := ParseSSHDConfig(sshdConf)
	if policy.Port != 2222 {
		t.Fatalf("port = %d, want 2222 (first match wins)", policy.Port)
	}
	if policy.PermitRootLogin != "prohibit-password" {
		t.Fatalf("permitRootLogin = %q, want prohibit-password", policy.PermitRootLogin)
	}
	if policy.PasswordAuth != false || policy.PubkeyAuth != true || policy.MaxAuthTries != 4 {
		t.Fatalf("unexpected policy: %+v", policy)
	}

	fakeBlob := base64.StdEncoding.EncodeToString([]byte("ssh-ed25519-dummy-public-key-blob"))
	authKeys := "# comment\nssh-ed25519 " + fakeBlob + " ops@macbook\n"
	keys := ParseAuthorizedKeys(authKeys, "root", "")
	if len(keys) != 1 {
		t.Fatalf("expected 1 ssh key, got %d", len(keys))
	}
	if keys[0].Label != "ops@macbook" || keys[0].KeyType != "ssh-ed25519" || !strings.HasPrefix(keys[0].Fingerprint, "SHA256:") {
		t.Fatalf("unexpected ssh key: %+v", keys[0])
	}
	if keys[0].AddedAt != "" {
		t.Fatalf("expected empty AddedAt when per-key creation time is unknown, got %q", keys[0].AddedAt)
	}
}

func TestCollectDockerContainersUnixSocket(t *testing.T) {
	dir := t.TempDir()
	sockPath := filepath.Join(dir, "docker-ro.sock")

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/containers/json":
				_, _ = w.Write([]byte(`[
					{
						"Id": "ca1be3a85856abcdef123456",
						"Names": ["/new-api"],
						"Image": "calciumion/new-api:latest",
						"State": "running",
						"Status": "Up 2 weeks (healthy)",
						"Created": 1794885368,
						"Ports": [{"IP":"0.0.0.0","PrivatePort":3000,"PublicPort":65530,"Type":"tcp"}],
						"Labels": {
							"com.docker.compose.project": "new-api",
							"com.docker.compose.service": "new-api",
							"com.docker.compose.project.working_dir": "/opt/new-api"
						}
					}
				]`))
			case "/containers/ca1be3a85856/json":
				_, _ = w.Write([]byte(`{"RestartCount":3,"State":{"StartedAt":"2026-11-16T22:16:08Z"}}`))
			default:
				w.WriteHeader(http.StatusForbidden)
			}
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	containers, state := CollectDockerContainers(context.Background(), sockPath)
	if state.Status != protocol.CollectorStatusOK {
		t.Fatalf("expected collectorStatus ok, got %+v", state)
	}
	if len(containers) != 1 {
		t.Fatalf("expected 1 container, got %d", len(containers))
	}
	c := containers[0]
	if c.ID != "ca1be3a85856" || c.Name != "new-api" || c.Health != "healthy" {
		t.Fatalf("unexpected container core fields: %+v", c)
	}
	if c.ComposeProject != "new-api" || c.ComposeService != "new-api" || c.ComposeWorkdir != "/opt/new-api" {
		t.Fatalf("unexpected compose labels: %+v", c)
	}
	if c.Restarts != 3 || c.StartedAt != "2026-11-16T22:16:08Z" {
		t.Fatalf("expected inspect restarts=3 and startedAt, got restarts=%d startedAt=%q", c.Restarts, c.StartedAt)
	}
	if len(c.Ports) != 1 || c.Ports[0] != "0.0.0.0:65530->3000/tcp" {
		t.Fatalf("unexpected ports: %v", c.Ports)
	}

	// Missing socket must report unavailable (NOT ok with 0 containers)
	missingContainers, missingState := CollectDockerContainers(context.Background(), filepath.Join(dir, "missing.sock"))
	if len(missingContainers) != 0 || missingState.Status != protocol.CollectorStatusUnavailable {
		t.Fatalf("expected unavailable for missing socket, got len=%d state=%+v", len(missingContainers), missingState)
	}
}

func TestCollectUFWFromFilesFallback(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ufw.conf"), []byte("ENABLED=yes\nLOGLEVEL=low\n"), 0o600); err != nil {
		t.Fatalf("write ufw.conf: %v", err)
	}
	userRules := `:ufw-user-input - [0:0]
### tuple ### allow tcp 22 0.0.0.0/0 any 0.0.0.0/0 in comment=535348
### tuple ### allow any 8888 0.0.0.0/0 any 0.0.0.0/0 in
### tuple ### limit tcp 39000:40000 0.0.0.0/0 any 10.0.0.0/8 in
`
	user6Rules := `:ufw6-user-input - [0:0]
### tuple ### allow tcp 443 ::/0 any ::/0 in
`
	if err := os.WriteFile(filepath.Join(dir, "user.rules"), []byte(userRules), 0o600); err != nil {
		t.Fatalf("write user.rules: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "user6.rules"), []byte(user6Rules), 0o600); err != nil {
		t.Fatalf("write user6.rules: %v", err)
	}

	rules, active, state := collectUFWFromFiles(dir)
	if !active || state.Status != protocol.CollectorStatusOK {
		t.Fatalf("expected active UFW ok, got active=%v state=%+v", active, state)
	}
	if len(rules) != 4 {
		t.Fatalf("expected 4 UFW rules, got %d: %+v", len(rules), rules)
	}
	if rules[0].PortProto != "22/tcp" || rules[0].Source != "Anywhere" || rules[0].Comment != "SSH" || !rules[0].Enabled {
		t.Fatalf("unexpected rule 0: %+v", rules[0])
	}
	if rules[1].PortProto != "8888" {
		t.Fatalf("unexpected rule 1: %+v", rules[1])
	}
	if rules[2].Action != "limit" || rules[2].PortProto != "39000:40000/tcp" || rules[2].Source != "10.0.0.0/8" {
		t.Fatalf("unexpected rule 2: %+v", rules[2])
	}
	if rules[3].PortProto != "443/tcp (v6)" || rules[3].Source != "Anywhere (v6)" {
		t.Fatalf("unexpected rule 3: %+v", rules[3])
	}

	// Missing UFW dir must report unavailable
	_, _, missState := collectUFWFromFiles(filepath.Join(dir, "nope"))
	if missState.Status != protocol.CollectorStatusUnavailable {
		t.Fatalf("expected unavailable for missing ufw dir, got %+v", missState)
	}
}

func TestCollectNginxSitesCollectorStateAndStoppedDetection(t *testing.T) {
	_, state := CollectNginxSites([]string{filepath.Join(t.TempDir(), "missing")})
	if state.Status != protocol.CollectorStatusUnavailable {
		t.Fatalf("expected unavailable for missing nginx dir, got %+v", state)
	}

	dir := t.TempDir()
	stoppedConf := `server {
    listen 80;
    listen 443 ssl http2;
    server_name app.example.org;
    root /www/dk_project/sites/stop;
    rewrite ^/(?!bt-stop\.html$).* /bt-stop.html last;
    location = /bt-stop.html {
        root /www/server/stop;
    }
}
`
	activeConf := `server {
    listen 443 ssl http2;
    server_name live.example.com;
    location / {
        proxy_pass http://127.0.0.1:18080;
    }
}
`
	stoppedPath := filepath.Join(dir, "app.example.org.conf")
	activePath := filepath.Join(dir, "live.example.com.conf")
	if err := os.WriteFile(stoppedPath, []byte(stoppedConf), 0o600); err != nil {
		t.Fatalf("write stopped conf: %v", err)
	}
	if err := os.WriteFile(activePath, []byte(activeConf), 0o600); err != nil {
		t.Fatalf("write active conf: %v", err)
	}

	sites, okState := CollectNginxSites([]string{dir})
	if okState.Status != protocol.CollectorStatusOK {
		t.Fatalf("expected collectorStatus ok, got %+v", okState)
	}
	if len(sites) != 2 {
		t.Fatalf("expected 2 sites, got %d", len(sites))
	}

	byName := map[string]protocol.ProbeNginxSite{}
	for _, s := range sites {
		byName[s.Name] = s
	}

	if s := byName["app.example.org"]; s.Status != "stopped" || s.ConfigPath != stoppedPath {
		t.Fatalf("expected stopped status and configPath=%q, got status=%q configPath=%q", stoppedPath, s.Status, s.ConfigPath)
	}
	if s := byName["live.example.com"]; s.Status != "ok" || s.ConfigPath != activePath {
		t.Fatalf("expected ok status and configPath=%q, got status=%q configPath=%q", activePath, s.Status, s.ConfigPath)
	}
}

func TestCalculateDockerStatsCgroupV1AndV2AndNilPreservation(t *testing.T) {
	// 1. cgroup v1 (cache present alongside inactive_file):
	// cpuDelta = 500, sysDelta = 2000, online_cpus = 4 -> (500/2000)*4*100 = 100.0%
	// mem = (150 MiB - 50 MiB cache) = 100.0 MB
	const mib = 1024 * 1024
	v1 := DockerContainerStats{
		CPUStats: DockerCPUStats{
			CPUUsage:       DockerCPUUsage{TotalUsage: 1500},
			SystemCPUUsage: 12000,
			OnlineCPUs:     4,
		},
		PreCPUStats: DockerCPUStats{
			CPUUsage:       DockerCPUUsage{TotalUsage: 1000},
			SystemCPUUsage: 10000,
		},
		MemoryStats: DockerMemoryStats{
			Usage: 150 * mib,
			Stats: map[string]uint64{
				"cache":         50 * mib,
				"inactive_file": 20 * mib,
			},
		},
	}
	cpu1, mem1 := CalculateDockerStats(v1)
	if cpu1 == nil || *cpu1 != 100.0 {
		t.Fatalf("v1 cpu_pct = %v, want 100.0", cpu1)
	}
	if mem1 == nil || *mem1 != 100.0 {
		t.Fatalf("v1 mem_mb = %v, want 100.0", mem1)
	}

	// 2. cgroup v2 (only inactive_file, no cache; percpu_usage fallback for online_cpus):
	// cpuDelta = 125, sysDelta = 10000, 2 CPUs -> (125/10000)*2*100 = 2.5%
	// mem = (200 MiB - 75.5 MiB inactive_file) = 124.5 MB
	v2 := DockerContainerStats{
		CPUStats: DockerCPUStats{
			CPUUsage: DockerCPUUsage{
				TotalUsage:  2125,
				PercpuUsage: []uint64{1000, 1125},
			},
			SystemCPUUsage: 20000,
			OnlineCPUs:     0,
		},
		PreCPUStats: DockerCPUStats{
			CPUUsage:       DockerCPUUsage{TotalUsage: 2000},
			SystemCPUUsage: 10000,
		},
		MemoryStats: DockerMemoryStats{
			Usage: 200 * mib,
			Stats: map[string]uint64{
				"inactive_file": 75*mib + 512*1024,
			},
		},
	}
	cpu2, mem2 := CalculateDockerStats(v2)
	if cpu2 == nil || *cpu2 != 2.5 {
		t.Fatalf("v2 cpu_pct = %v, want 2.5", cpu2)
	}
	if mem2 == nil || *mem2 != 124.5 {
		t.Fatalf("v2 mem_mb = %v, want 124.5", mem2)
	}

	// 3. Invalid / unavailable stats (sysDelta <= 0, usage == 0) MUST return nil (NOT 0)
	invalid := DockerContainerStats{
		CPUStats: DockerCPUStats{
			CPUUsage:       DockerCPUUsage{TotalUsage: 100},
			SystemCPUUsage: 500,
		},
		PreCPUStats: DockerCPUStats{
			CPUUsage:       DockerCPUUsage{TotalUsage: 100},
			SystemCPUUsage: 500,
		},
		MemoryStats: DockerMemoryStats{Usage: 0},
	}
	cpuNil, memNil := CalculateDockerStats(invalid)
	if cpuNil != nil || memNil != nil {
		t.Fatalf("expected nil for invalid stats, got cpu=%v mem=%v", cpuNil, memNil)
	}

	// 4. Cache > Usage must clamp cleanly to 0.0 (not underflow uint64)
	clamped := DockerContainerStats{
		MemoryStats: DockerMemoryStats{
			Usage: 10 * mib,
			Stats: map[string]uint64{"cache": 20 * mib},
		},
	}
	_, memClamped := CalculateDockerStats(clamped)
	if memClamped == nil || *memClamped != 0.0 {
		t.Fatalf("expected clamped mem_mb=0.0, got %v", memClamped)
	}
}

func TestCollectDockerContainersConcurrentStatsAndStoppedNil(t *testing.T) {
	dir := t.TempDir()
	sockPath := filepath.Join(dir, "docker-ro.sock")

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	var statsCalls atomic.Int32
	var activeStats atomic.Int32
	var maxConcurrent atomic.Int32

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/containers/json":
				_, _ = w.Write([]byte(`[
					{"Id":"run000000001","Names":["/app-1"],"Image":"app:1","State":"running","Status":"Up 1h"},
					{"Id":"run000000002","Names":["/app-2"],"Image":"app:2","State":"running","Status":"Up 1h"},
					{"Id":"run000000003","Names":["/app-3"],"Image":"app:3","State":"running","Status":"Up 1h"},
					{"Id":"stp000000004","Names":["/stopped-1"],"Image":"app:4","State":"exited","Status":"Exited (0) 2h ago"}
				]`))
			case "/containers/run000000001/json", "/containers/run000000002/json", "/containers/run000000003/json", "/containers/stp000000004/json":
				_, _ = w.Write([]byte(`{"RestartCount":0,"State":{"StartedAt":"2026-12-01T00:00:00Z"}}`))
			case "/containers/run000000001/stats", "/containers/run000000002/stats", "/containers/run000000003/stats":
				if r.URL.Query().Get("stream") != "false" {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				statsCalls.Add(1)
				cur := activeStats.Add(1)
				for {
					prev := maxConcurrent.Load()
					if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
						break
					}
				}
				time.Sleep(30 * time.Millisecond)
				activeStats.Add(-1)
				_, _ = w.Write([]byte(`{
					"cpu_stats":{"cpu_usage":{"total_usage":1100},"system_cpu_usage":11000,"online_cpus":2},
					"precpu_stats":{"cpu_usage":{"total_usage":1000},"system_cpu_usage":10000},
					"memory_stats":{"usage":104857600,"stats":{"inactive_file":20971520}}
				}`))
			default:
				w.WriteHeader(http.StatusForbidden)
			}
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	containers, state := CollectDockerContainers(context.Background(), sockPath)
	if state.Status != protocol.CollectorStatusOK {
		t.Fatalf("expected ok state, got %+v", state)
	}
	if len(containers) != 4 {
		t.Fatalf("expected 4 containers, got %d", len(containers))
	}
	if got := statsCalls.Load(); got != 3 {
		t.Fatalf("expected stats called only for 3 running containers, got %d", got)
	}
	if maxConcurrent.Load() < 2 {
		t.Fatalf("expected concurrent stats fetching, maxConcurrent=%d", maxConcurrent.Load())
	}

	byName := map[string]protocol.ProbeDockerContainer{}
	for _, c := range containers {
		byName[c.Name] = c
	}
	for _, name := range []string{"app-1", "app-2", "app-3"} {
		c := byName[name]
		// (100/1000)*2*100 = 20.0%, (100 MiB - 20 MiB) = 80.0 MB
		if c.CPUPct == nil || *c.CPUPct != 20.0 {
			t.Fatalf("%s cpu_pct = %v, want 20.0", name, c.CPUPct)
		}
		if c.MemMB == nil || *c.MemMB != 80.0 {
			t.Fatalf("%s mem_mb = %v, want 80.0", name, c.MemMB)
		}
	}
	// Exited container MUST retain nil cpu_pct & mem_mb
	stopped := byName["stopped-1"]
	if stopped.CPUPct != nil || stopped.MemMB != nil {
		t.Fatalf("expected nil cpu/mem for stopped container, got cpu=%v mem=%v", stopped.CPUPct, stopped.MemMB)
	}
}

func TestParseSSTLNP_TCPUDPAndEnrichPortsWithInventory(t *testing.T) {
	ufwRaw := `Status: active
Logging: on (low)
Default: deny (incoming), allow (outgoing), disabled (routed)

To                         Action      From
--                         ------      ----
80/tcp                     ALLOW IN    Anywhere
53/udp                     ALLOW IN    Anywhere
`
	rules, active, defIn, defOut := ParseUFWStatusVerbose(ufwRaw)
	if !active || defIn != "deny" || defOut != "allow" || len(rules) != 2 {
		t.Fatalf("unexpected verbose ufw parse: active=%v in=%q out=%q rules=%+v", active, defIn, defOut, rules)
	}

	ssRaw := `Netid   State    Recv-Q   Send-Q     Local Address:Port      Peer Address:Port  Process
udp     UNCONN   0        0          127.0.0.53%lo:53             0.0.0.0:*      users:(("systemd-resolve",pid=493,fd=12))
udp     UNCONN   0        0                0.0.0.0:53             0.0.0.0:*      users:(("coredns",pid=900,fd=5))
udp     UNCONN   0        0             10.0.0.2:41234           8.8.8.8:53     users:(("dig",pid=999,fd=4))
tcp     LISTEN   0        511              0.0.0.0:80             0.0.0.0:*      users:(("nginx",pid=2306553,fd=20),("nginx",pid=614,fd=20))
tcp     LISTEN   0        4096             0.0.0.0:8080           0.0.0.0:*
`
	ports := ParseSSTLNP(ssRaw, rules, active)
	if len(ports) != 4 {
		t.Fatalf("expected 4 listening ports (ignoring connected UDP socket), got %d: %+v", len(ports), ports)
	}

	EnrichPortsWithInventory(
		ports,
		[]protocol.ProbeDockerContainer{
			{Name: "web-api", State: "running", Ports: []string{"0.0.0.0:8080->3000/tcp"}},
		},
		[]protocol.ProbeSystemdUnit{
			{Name: "nginx.service", PID: protocol.IntPtr(614)},
		},
	)

	var foundUDP53, foundNginx, foundDocker *protocol.ProbeListeningPort
	for i := range ports {
		p := &ports[i]
		if p.Proto == "udp" && p.BindAddr == "0.0.0.0" && p.Port == 53 {
			foundUDP53 = p
		}
		if p.Proto == "tcp" && p.Port == 80 {
			foundNginx = p
		}
		if p.Proto == "tcp" && p.Port == 8080 {
			foundDocker = p
		}
	}
	if foundUDP53 == nil || foundUDP53.FirewallAction != "allow" || foundUDP53.ProcessName != "coredns" {
		t.Fatalf("unexpected udp:53 port: %+v", foundUDP53)
	}
	if foundNginx == nil || foundNginx.PID == nil || *foundNginx.PID != 614 || foundNginx.SystemdUnit != "nginx.service" {
		t.Fatalf("expected nginx master PID 614 + systemd unit, got %+v", foundNginx)
	}
	if foundDocker == nil || foundDocker.ContainerName != "web-api" || foundDocker.ProcessName != "docker-proxy" {
		t.Fatalf("expected docker container enrichment on 8080, got %+v", foundDocker)
	}
}

func TestParsePSProcesses(t *testing.T) {
	raw := `    1     0 root                 Ss    0.0  0.1  12288  168000  1  86400 systemd         /sbin/init
    2     0 root                 S     0.0  0.0      0       0  1  86400 kthreadd        [kthreadd]
  614     1 root                 Ss    0.2  0.4  20480  120000  1   3600 nginx           nginx: master process /usr/sbin/nginx
 9001   614 www-data             R     8.5  1.2 102400  512000  4    120 node            /usr/bin/node /opt/app/server.js --port 3000
`
	procs := ParsePSProcesses(raw, 10)
	if len(procs) != 4 {
		t.Fatalf("expected 4 processes, got %d", len(procs))
	}
	if !procs[1].IsKernelThread {
		t.Fatalf("expected kthreadd to be marked as kernel thread: %+v", procs[1])
	}
	if procs[3].PID != 9001 || procs[3].User != "www-data" || procs[3].CPUPct == nil || *procs[3].CPUPct != 8.5 || procs[3].RSSMB == nil || *procs[3].RSSMB != 100.0 || procs[3].Threads != 4 {
		t.Fatalf("unexpected node process parse: %+v", procs[3])
	}
	if procs[3].CommandLine != "/usr/bin/node /opt/app/server.js --port 3000" {
		t.Fatalf("unexpected cmdline: %q", procs[3].CommandLine)
	}
}
