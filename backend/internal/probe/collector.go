package probe

import (
	"context"
	"os"
	"sync"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

// Collector gathers host metrics, deduplicated disks, and read-only inventory.
// Paths and callbacks can be overridden in tests to verify error / null behavior.
type Collector struct {
	HostID       string
	CredentialID string
	SampleWindow time.Duration

	ProcStatPath      string
	ProcMeminfoPath   string
	ProcLoadavgPath   string
	ProcUptimePath    string
	ProcNetDevPath    string
	ProcMountinfoPath string
	BootIDPath        string
	DockerSocketPath  string
	UFWDir            string
	NginxDirs         []string

	StatfsFn StatfsFunc
	NowFn    func() time.Time

	SkipInventory bool

	mu      sync.Mutex
	seq     int64
	prevCPU *CPUCounters
	prevNet *NetCounters
}

// NewCollector creates a Collector configured with standard Linux procfs paths.
func NewCollector(hostID, credID string, sampleWindow time.Duration) *Collector {
	return &Collector{
		HostID:            hostID,
		CredentialID:      credID,
		SampleWindow:      sampleWindow,
		ProcStatPath:      "/proc/stat",
		ProcMeminfoPath:   "/proc/meminfo",
		ProcLoadavgPath:   "/proc/loadavg",
		ProcUptimePath:    "/proc/uptime",
		ProcNetDevPath:    "/proc/net/dev",
		ProcMountinfoPath: "/proc/self/mountinfo",
		BootIDPath:        "/proc/sys/kernel/random/boot_id",
		DockerSocketPath:  os.Getenv("OHP_DOCKER_SOCK"),
		UFWDir:            defaultUFWDir,
		NginxDirs:         DefaultNginxDirs,
		StatfsFn:          DefaultStatfs,
		NowFn:             time.Now,
	}
}

func (c *Collector) now() time.Time {
	if c.NowFn != nil {
		return c.NowFn()
	}
	return time.Now()
}

// Collect gathers a complete ProbeReport. Every metric and inventory source is
// isolated so unreadable or missing sources produce null / empty instead of 0
// or aborting the report.
func (c *Collector) Collect(ctx context.Context) protocol.ProbeReport {
	c.mu.Lock()
	c.seq++
	seq := c.seq
	needPrime := c.prevCPU == nil && c.SampleWindow > 0
	prevCPU := c.prevCPU
	prevNet := c.prevNet
	c.mu.Unlock()

	// Prime CPU (and network) counters across SampleWindow on the very first
	// collection (e.g. --once / --dry-run) if no previous snapshot exists yet.
	if needPrime {
		if snap, err := c.readCPU(); err == nil {
			prevCPU = &snap
		}
		if netSnap, err := c.readNet(); err == nil {
			prevNet = &netSnap
		}
		timer := time.NewTimer(c.SampleWindow)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}

	var metrics protocol.ProbeMetrics

	// 1. CPU delta
	if currCPU, err := c.readCPU(); err == nil {
		metrics.CPUPct = ComputeCPUPct(prevCPU, &currCPU)
		c.mu.Lock()
		cp := currCPU
		c.prevCPU = &cp
		c.mu.Unlock()
	}

	// 2. Memory (MemTotal - MemAvailable)
	if f, err := os.Open(c.ProcMeminfoPath); err == nil {
		usedGB, totalGB, parseErr := ParseProcMeminfo(f)
		_ = f.Close()
		if parseErr == nil {
			metrics.MemUsedGB = usedGB
			metrics.MemTotalGB = totalGB
		}
	}

	// 3. Load1 & UptimeDays
	if f, err := os.Open(c.ProcLoadavgPath); err == nil {
		if load1, parseErr := ParseProcLoadavg(f); parseErr == nil {
			metrics.Load1 = load1
		}
		_ = f.Close()
	}
	if f, err := os.Open(c.ProcUptimePath); err == nil {
		if upDays, parseErr := ParseProcUptime(f); parseErr == nil {
			metrics.UptimeDays = upDays
		}
		_ = f.Close()
	}

	// 4. Network delta (filtering virtual interfaces)
	if currNet, err := c.readNet(); err == nil {
		rx, tx := ComputeNetMbps(prevNet, &currNet)
		metrics.NetRxMbps = rx
		metrics.NetTxMbps = tx
		c.mu.Lock()
		cp := currNet
		c.prevNet = &cp
		c.mu.Unlock()
	}

	// 5. Real deduplicated disks + disk_max_pct
	disks := []protocol.ProbeDisk{}
	if d, maxPct, err := CollectDisks(c.ProcMountinfoPath, c.StatfsFn); err == nil {
		if d != nil {
			disks = d
		}
		metrics.DiskMaxPct = maxPct
	}

	// 6. Read-only inventory (each collector isolated)
	var inventory *protocol.ProbeInventory
	if !c.SkipInventory {
		inventory = c.collectInventory(ctx)
	}

	report := protocol.ProbeReport{
		HostID:       c.HostID,
		CredentialID: c.CredentialID,
		ProbeVersion: ProbeVersion,
		BootID:       ReadBootID(c.BootIDPath),
		Seq:          seq,
		CollectedAt:  c.now().UTC(),
		HostMeta:     CollectHostMeta(),
		Metrics:      metrics,
		Disks:        disks,
		Inventory:    inventory,
	}
	report.PayloadDigest = ComputePayloadDigest(&report)
	return report
}

func (c *Collector) readCPU() (CPUCounters, error) {
	f, err := os.Open(c.ProcStatPath)
	if err != nil {
		return CPUCounters{}, err
	}
	defer f.Close()
	return ParseProcStat(f)
}

func (c *Collector) readNet() (NetCounters, error) {
	f, err := os.Open(c.ProcNetDevPath)
	if err != nil {
		return NetCounters{}, err
	}
	defer f.Close()
	return ParseProcNetDev(f, c.now())
}

func (c *Collector) collectInventory(ctx context.Context) *protocol.ProbeInventory {
	statuses := make(map[string]protocol.CollectorState, 6)
	inv := &protocol.ProbeInventory{
		CollectorStatuses: statuses,
	}

	inv.SystemdUnits, statuses["systemd"] = CollectSystemdUnits(ctx)
	inv.DockerContainers, statuses["docker"] = CollectDockerContainers(ctx, c.DockerSocketPath)
	inv.ListeningPorts, inv.FirewallRules, statuses["network"], statuses["firewall"] = CollectNetworkInventory(ctx, c.UFWDir)
	EnrichPortsWithInventory(inv.ListeningPorts, inv.DockerContainers, inv.SystemdUnits)
	inv.NginxSites, statuses["nginx"] = CollectNginxSites(c.NginxDirs)
	inv.SSHPolicy, inv.SSHKeys, statuses["ssh"] = CollectSSHInventory(ctx)
	inv.Processes, statuses["processes"] = CollectProcesses(ctx)

	return inv
}
