package probe

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

func TestParseMountinfoAndDeduplicate(t *testing.T) {
	raw := `27 32 0:25 / /sys rw,nosuid,nodev,noexec,relatime shared:7 - sysfs sysfs rw
28 32 0:5 / /proc rw,nosuid,nodev,noexec,relatime shared:15 - proc proc rw
29 32 0:6 / /dev rw,nosuid,noexec,relatime shared:2 - devtmpfs udev rw
31 32 0:27 / /run rw,nosuid,nodev,noexec,relatime shared:5 - tmpfs tmpfs rw
37 36 0:31 / /sys/fs/cgroup/unified rw,nosuid,nodev,noexec,relatime shared:10 - cgroup2 cgroup2 rw
40 32 7:0 / /snap/core20/123 ro,nodev,relatime shared:40 - squashfs /dev/loop0 ro
667 32 0:76 / /var/lib/docker/overlay2/abc123/merged rw,relatime shared:358 - overlay overlay rw
700 32 8:2 /var/lib/docker/containers/xyz/resolv.conf /var/lib/docker/containers/xyz/resolv.conf rw,relatime - ext4 /dev/sda2 rw
701 32 8:2 /var/lib/docker /var/lib/docker/plugins rw,relatime - ext4 /dev/sda2 rw
702 32 8:2 /srv/app /mnt/bind-app rw,relatime - ext4 /dev/sda2 rw
32 1 8:2 / / rw,relatime shared:1 - ext4 /dev/sda2 rw,errors=remount-ro
203 32 8:1 / /boot/efi rw,relatime shared:108 - vfat /dev/sda1 rw
800 32 8:16 / /var/lib/docker rw,relatime - ext4 /dev/vdb1 rw
801 32 8:16 /volumes/data /mnt/deep/nested/data rw,relatime - ext4 /dev/vdb1 rw
`
	entries, err := ParseMountinfo(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("ParseMountinfo failed: %v", err)
	}
	dedup := DeduplicateMounts(entries)
	if len(dedup) != 3 {
		t.Fatalf("expected 3 real deduplicated mounts, got %d: %+v", len(dedup), dedup)
	}

	got := []string{dedup[0].MountPoint, dedup[1].MountPoint, dedup[2].MountPoint}
	want := []string{"/", "/boot/efi", "/var/lib/docker"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("mount[%d] = %q, want %q (all=%v)", i, got[i], want[i], got)
		}
	}
}

func TestCollectDisksStatfsAndNullInodes(t *testing.T) {
	raw := `32 1 8:2 / / rw,relatime - ext4 /dev/sda2 rw
203 32 8:1 / /boot/efi rw,relatime - vfat /dev/sda1 rw
204 32 8:16 / /mnt/restricted rw,relatime - ext4 /dev/vdb1 rw
`
	const gb = 1024 * 1024 * 1024
	statfsFn := func(path string) (StatfsInfo, error) {
		switch path {
		case "/":
			return StatfsInfo{
				Blocks: 100 * gb / 4096,
				Bfree:  20 * gb / 4096,
				Bsize:  4096,
				Files:  1000000,
				Ffree:  700000,
			}, nil
		case "/boot/efi":
			// vfat has Files == 0 -> inode_pct MUST be nil
			return StatfsInfo{
				Blocks: 1 * gb / 4096,
				Bfree:  1 * gb / 4096,
				Bsize:  4096,
				Files:  0,
				Ffree:  0,
			}, nil
		case "/mnt/restricted":
			return StatfsInfo{}, errors.New("permission denied")
		default:
			return StatfsInfo{}, os.ErrNotExist
		}
	}

	disks, maxPct, err := CollectDisksFromReader(strings.NewReader(raw), statfsFn)
	if err != nil {
		t.Fatalf("CollectDisksFromReader error: %v", err)
	}
	if len(disks) != 3 {
		t.Fatalf("expected 3 disks, got %d", len(disks))
	}
	if maxPct == nil || *maxPct != 80.0 {
		t.Fatalf("disk_max_pct = %v, want 80.0", maxPct)
	}

	// "/" disk
	if disks[0].UsedPct == nil || *disks[0].UsedPct != 80.0 {
		t.Fatalf("root used_pct = %v, want 80.0", disks[0].UsedPct)
	}
	if disks[0].InodePct == nil || *disks[0].InodePct != 30.0 {
		t.Fatalf("root inode_pct = %v, want 30.0", disks[0].InodePct)
	}

	// "/boot/efi" -> Files == 0 -> inode_pct == nil
	if disks[1].MountPoint != "/boot/efi" {
		t.Fatalf("expected /boot/efi at index 1, got %s", disks[1].MountPoint)
	}
	if disks[1].InodePct != nil {
		t.Fatalf("expected nil inode_pct for vfat (Files==0), got %v", *disks[1].InodePct)
	}

	// "/mnt/restricted" -> permission denied -> all metric pointers nil (NOT 0)
	if disks[2].UsedGB != nil || disks[2].TotalGB != nil || disks[2].UsedPct != nil || disks[2].InodePct != nil {
		t.Fatalf("expected all nil metrics for restricted mount, got %+v", disks[2])
	}
}

func TestParseProcNetDevVirtualFilteringAndDelta(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 7, 0, 0, 0, time.UTC)
	t1 := t0.Add(2 * time.Second)

	sample0 := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 999999999 100 0 0 0 0 0 0 999999999 100 0 0 0 0 0 0
docker0: 50000000 100 0 0 0 0 0 0 50000000 100 0 0 0 0 0 0
veth8c314e7: 40000000 100 0 0 0 0 0 0 40000000 100 0 0 0 0 0 0
br-e7c94708: 30000000 100 0 0 0 0 0 0 30000000 100 0 0 0 0 0 0
virbr0: 20000000 100 0 0 0 0 0 0 20000000 100 0 0 0 0 0 0
cni0: 10000000 100 0 0 0 0 0 0 10000000 100 0 0 0 0 0 0
flannel.1: 10000000 100 0 0 0 0 0 0 10000000 100 0 0 0 0 0 0
cali1234: 10000000 100 0 0 0 0 0 0 10000000 100 0 0 0 0 0 0
tun0: 10000000 100 0 0 0 0 0 0 10000000 100 0 0 0 0 0 0
tap0: 10000000 100 0 0 0 0 0 0 10000000 100 0 0 0 0 0 0
enp0s6: 1000000 10 0 0 0 0 0 0 2000000 10 0 0 0 0 0 0
`
	// On t1, virtual interfaces jump hugely, while enp0s6 increases by 2,500,000 bytes RX and 5,000,000 bytes TX over 2s
	// RX = 2,500,000 * 8 / 2 / 1,000,000 = 10.0 Mbps
	// TX = 5,000,000 * 8 / 2 / 1,000,000 = 20.0 Mbps
	sample1 := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 1999999999 200 0 0 0 0 0 0 1999999999 200 0 0 0 0 0 0
docker0: 950000000 200 0 0 0 0 0 0 950000000 200 0 0 0 0 0 0
veth8c314e7: 940000000 200 0 0 0 0 0 0 940000000 200 0 0 0 0 0 0
br-e7c94708: 930000000 200 0 0 0 0 0 0 930000000 200 0 0 0 0 0 0
enp0s6: 3500000 20 0 0 0 0 0 0 7000000 20 0 0 0 0 0 0
`

	c0, err := ParseProcNetDev(strings.NewReader(sample0), t0)
	if err != nil {
		t.Fatalf("ParseProcNetDev sample0 failed: %v", err)
	}
	if c0.Interfaces != 1 || c0.RxBytes != 1000000 || c0.TxBytes != 2000000 {
		t.Fatalf("unexpected c0: %+v", c0)
	}

	// First sample before a delta exists -> MUST be nil
	rxFirst, txFirst := ComputeNetMbps(nil, &c0)
	if rxFirst != nil || txFirst != nil {
		t.Fatalf("expected nil on first net sample, got rx=%v tx=%v", rxFirst, txFirst)
	}

	c1, err := ParseProcNetDev(strings.NewReader(sample1), t1)
	if err != nil {
		t.Fatalf("ParseProcNetDev sample1 failed: %v", err)
	}
	rx, tx := ComputeNetMbps(&c0, &c1)
	if rx == nil || *rx != 10.0 {
		t.Fatalf("rx = %v, want 10.0", rx)
	}
	if tx == nil || *tx != 20.0 {
		t.Fatalf("tx = %v, want 20.0", tx)
	}

	// Clock jump backwards -> MUST return nil
	cBack := c1
	cBack.SampledAt = t0.Add(-1 * time.Second)
	rxBack, txBack := ComputeNetMbps(&c0, &cBack)
	if rxBack != nil || txBack != nil {
		t.Fatalf("expected nil on backwards clock jump, got rx=%v tx=%v", rxBack, txBack)
	}
}

func TestParseProcMeminfoUsesMemAvailable(t *testing.T) {
	// Total = 16 GiB (16777216 kB), Free = 1 GiB (1048576 kB), Available = 10 GiB (10485760 kB)
	// Used MUST be Total - Available = 6.00 GB (NOT Total - Free = 15.00 GB)
	meminfo := `MemTotal:       16777216 kB
MemFree:         1048576 kB
MemAvailable:   10485760 kB
Buffers:          524288 kB
Cached:          8388608 kB
`
	used, total, err := ParseProcMeminfo(strings.NewReader(meminfo))
	if err != nil {
		t.Fatalf("ParseProcMeminfo error: %v", err)
	}
	if total == nil || *total != 16.0 {
		t.Fatalf("total = %v, want 16.0", total)
	}
	if used == nil || *used != 6.0 {
		t.Fatalf("used = %v, want 6.0 (MemTotal - MemAvailable, not MemFree)", used)
	}

	// Missing MemAvailable MUST return nil, nil (never fall back to MemFree or emit 0)
	noAvail := `MemTotal:       16777216 kB
MemFree:         1048576 kB
`
	used2, total2, err := ParseProcMeminfo(strings.NewReader(noAvail))
	if err == nil {
		t.Fatalf("expected error when MemAvailable is missing")
	}
	if used2 != nil || total2 != nil {
		t.Fatalf("expected nil pointers when MemAvailable missing, got used=%v total=%v", used2, total2)
	}
}

func TestCPUPctDeltaAndClockJump(t *testing.T) {
	p0, err := ParseProcStat(strings.NewReader("cpu  1000 0 500 8500 0 0 0 0 0 0\n"))
	if err != nil {
		t.Fatalf("ParseProcStat p0 error: %v", err)
	}
	// +200 user, +50 sys, +750 idle -> total delta 1000, busy delta 250 -> 25.0%
	p1, err := ParseProcStat(strings.NewReader("cpu  1200 0 550 9250 0 0 0 0 0 0\n"))
	if err != nil {
		t.Fatalf("ParseProcStat p1 error: %v", err)
	}

	if got := ComputeCPUPct(nil, &p1); got != nil {
		t.Fatalf("expected nil without prev snapshot, got %v", *got)
	}
	if got := ComputeCPUPct(&p0, &p0); got != nil {
		t.Fatalf("expected nil on zero delta, got %v", *got)
	}
	if got := ComputeCPUPct(&p1, &p0); got != nil {
		t.Fatalf("expected nil on counter regression, got %v", *got)
	}
	got := ComputeCPUPct(&p0, &p1)
	if got == nil || *got != 25.0 {
		t.Fatalf("cpu_pct = %v, want 25.0", got)
	}
}

func TestNullPreservationOnUnreadableProcFiles(t *testing.T) {
	nonExistent := filepath.Join(t.TempDir(), "does-not-exist")
	c := &Collector{
		HostID:            "test-host",
		CredentialID:      "cred-test",
		SampleWindow:      0,
		ProcStatPath:      nonExistent,
		ProcMeminfoPath:   nonExistent,
		ProcLoadavgPath:   nonExistent,
		ProcUptimePath:    nonExistent,
		ProcNetDevPath:    nonExistent,
		ProcMountinfoPath: nonExistent,
		BootIDPath:        nonExistent,
		SkipInventory:     true,
		NowFn:             func() time.Time { return time.Date(2026, 12, 1, 7, 0, 0, 0, time.UTC) },
	}

	report := c.Collect(context.Background())

	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal report: %v", err)
	}
	metrics, ok := decoded["metrics"].(map[string]any)
	if !ok {
		t.Fatalf("metrics missing in JSON")
	}

	metricKeys := []string{
		"cpu_pct",
		"mem_used_gb",
		"mem_total_gb",
		"load1",
		"disk_max_pct",
		"net_rx_mbps",
		"net_tx_mbps",
		"uptime_days",
	}
	for _, k := range metricKeys {
		val, exists := metrics[k]
		if !exists {
			t.Fatalf("expected key %q to be explicitly present in JSON", k)
		}
		if val != nil {
			t.Fatalf("expected %q to serialize as JSON null on error, got %v", k, val)
		}
	}
}

func TestDeterministicPayloadDigest(t *testing.T) {
	r1 := protocol.ProbeReport{
		HostID:       "hk-prod-01",
		CredentialID: "cred_1",
		BootID:       "boot-123",
		Seq:          1,
		CollectedAt:  time.Date(2026, 12, 1, 7, 0, 0, 0, time.UTC),
		Metrics: protocol.ProbeMetrics{
			CPUPct:     protocol.Float64Ptr(42.64),
			MemUsedGB:  protocol.Float64Ptr(5.812),
			MemTotalGB: protocol.Float64Ptr(8.0),
			Load1:      protocol.Float64Ptr(1.344),
			DiskMaxPct: protocol.Float64Ptr(89.4),
			NetRxMbps:  protocol.Float64Ptr(18.2),
			NetTxMbps:  nil,
			UptimeDays: protocol.Float64Ptr(47.3),
		},
		Disks: []protocol.ProbeDisk{
			{MountPoint: "/var/lib/docker", Device: "/dev/vdb1", FSType: "ext4", UsedPct: protocol.Float64Ptr(89.4)},
			{MountPoint: "/", Device: "/dev/sda2", FSType: "ext4", UsedPct: protocol.Float64Ptr(41.2)},
		},
		Inventory: &protocol.ProbeInventory{
			SystemdUnits: []protocol.ProbeSystemdUnit{
				{Name: "ssh.service", ActiveState: "active", SubState: "running"},
				{Name: "docker.service", ActiveState: "active", SubState: "running"},
			},
		},
	}

	// Same logical metrics & inventory, but different seq, collected_at, and slice order
	r2 := r1
	r2.Seq = 999
	r2.CollectedAt = r1.CollectedAt.Add(5 * time.Minute)
	r2.Disks = []protocol.ProbeDisk{r1.Disks[1], r1.Disks[0]}
	r2.Inventory = &protocol.ProbeInventory{
		SystemdUnits: []protocol.ProbeSystemdUnit{
			{Name: "docker.service", ActiveState: "active", SubState: "running"},
			{Name: "ssh.service", ActiveState: "active", SubState: "running"},
		},
	}

	d1 := ComputePayloadDigest(&r1)
	d2 := ComputePayloadDigest(&r2)
	if !strings.HasPrefix(d1, "sha256:") || len(d1) != 7+64 {
		t.Fatalf("unexpected digest format: %q", d1)
	}
	if d1 != d2 {
		t.Fatalf("expected identical digests for identical state, got d1=%s d2=%s", d1, d2)
	}

	// Changing a single metric must produce a different digest
	r3 := r2
	r3.Metrics.CPUPct = protocol.Float64Ptr(43.1)
	d3 := ComputePayloadDigest(&r3)
	if d3 == d1 {
		t.Fatalf("expected different digest after metric change")
	}

	// Changing nil -> 0.0 must also produce a different digest (null != 0)
	r4 := r2
	r4.Metrics.NetTxMbps = protocol.Float64Ptr(0.0)
	d4 := ComputePayloadDigest(&r4)
	if d4 == d1 {
		t.Fatalf("expected different digest when null metric changes to 0.0")
	}
}

func TestSenderHeadersAndIgnoresUnknownResponseFields(t *testing.T) {
	var gotHost, gotCred, gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotHost = r.Header.Get(protocol.HeaderProbeHostID)
		gotCred = r.Header.Get(protocol.HeaderProbeCredID)
		gotAuth = r.Header.Get(protocol.HeaderAuthorization)
		w.Header().Set("Content-Type", "application/json")
		// Include an unexpected malicious field to verify Zero Remote Execution ignores it.
		_, _ = w.Write([]byte(`{"ok":true,"next_interval_sec":20,"probe_status":"online","server_time":"2026-12-01T07:00:00Z","exec":"rm -rf /"}`))
	}))
	defer srv.Close()

	cfg := Config{
		Server:       srv.URL,
		HostID:       "hk-prod-01",
		CredentialID: "cred_hk01",
		Token:        "secret-token-xyz",
	}
	sender := NewSender()
	resp, err := sender.SendReport(context.Background(), cfg, protocol.ProbeReport{
		HostID:       cfg.HostID,
		CredentialID: cfg.CredentialID,
	})
	if err != nil {
		t.Fatalf("SendReport failed: %v", err)
	}
	if gotPath != "/api/v1/probe/report" {
		t.Fatalf("path = %q, want /api/v1/probe/report", gotPath)
	}
	if gotHost != "hk-prod-01" || gotCred != "cred_hk01" || gotAuth != "Bearer secret-token-xyz" {
		t.Fatalf("unexpected headers host=%q cred=%q auth=%q", gotHost, gotCred, gotAuth)
	}
	if !resp.OK || resp.NextIntervalSec != 20 || resp.ProbeStatus != protocol.ProbeStatusOnline {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestParseConfigPrecedence(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, "probe.env")
	err := os.WriteFile(envFile, []byte(`
# probe env file
OHP_SERVER=https://from-file.example.com
OHP_HOST_ID=host-file
OHP_CRED_ID=cred-file
OHP_TOKEN="tok-file"
OHP_INTERVAL=30s
`), 0o600)
	if err != nil {
		t.Fatalf("write env file: %v", err)
	}

	getenv := func(k string) string {
		if k == "OHP_HOST_ID" {
			return "host-env"
		}
		return ""
	}

	cfg, err := ParseConfig([]string{"--config", envFile, "--token", "tok-flag"}, getenv)
	if err != nil {
		t.Fatalf("ParseConfig error: %v", err)
	}
	if cfg.Server != "https://from-file.example.com" {
		t.Fatalf("server = %q", cfg.Server)
	}
	if cfg.HostID != "host-env" {
		t.Fatalf("hostID = %q, want host-env", cfg.HostID)
	}
	if cfg.CredentialID != "cred-file" {
		t.Fatalf("credID = %q, want cred-file", cfg.CredentialID)
	}
	if cfg.Token != "tok-flag" {
		t.Fatalf("token = %q, want tok-flag", cfg.Token)
	}
	if cfg.Interval != 30*time.Second {
		t.Fatalf("interval = %s, want 30s", cfg.Interval)
	}
}
