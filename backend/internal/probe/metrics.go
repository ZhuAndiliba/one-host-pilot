package probe

import (
	"bufio"
	"errors"
	"io"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

// CPUCounters represents a snapshot of aggregate /proc/stat CPU jiffies.
type CPUCounters struct {
	Total uint64
	Idle  uint64
}

// NetCounters represents aggregate physical interface byte counters from /proc/net/dev.
type NetCounters struct {
	RxBytes    uint64
	TxBytes    uint64
	Interfaces int
	SampledAt  time.Time
}

// ParseProcStat extracts aggregate CPU jiffies from /proc/stat content.
func ParseProcStat(r io.Reader) (CPUCounters, error) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		// cpu user nice system idle [iowait irq softirq steal guest guest_nice]
		if len(fields) < 5 {
			return CPUCounters{}, errors.New("malformed cpu line in /proc/stat")
		}
		// Per Linux proc(5), guest and guest_nice are already included in user/nice,
		// so sum only the first 8 numeric fields (user..steal).
		maxCols := len(fields)
		if maxCols > 9 {
			maxCols = 9
		}
		var vals [8]uint64
		for i := 1; i < maxCols; i++ {
			v, err := strconv.ParseUint(fields[i], 10, 64)
			if err != nil {
				return CPUCounters{}, err
			}
			vals[i-1] = v
		}
		var total uint64
		for i := 0; i < maxCols-1; i++ {
			total += vals[i]
		}
		// idle + iowait
		idle := vals[3] + vals[4]
		return CPUCounters{Total: total, Idle: idle}, nil
	}
	if err := scanner.Err(); err != nil {
		return CPUCounters{}, err
	}
	return CPUCounters{}, errors.New("aggregate cpu line not found in /proc/stat")
}

// ComputeCPUPct calculates CPU utilization percentage from two snapshots.
// Returns nil if previous snapshot is missing, counters regressed (clock jump),
// or total delta is zero (insufficient window).
func ComputeCPUPct(prev *CPUCounters, curr *CPUCounters) *float64 {
	if prev == nil || curr == nil {
		return nil
	}
	if curr.Total <= prev.Total || curr.Idle < prev.Idle {
		return nil
	}
	totalDelta := curr.Total - prev.Total
	idleDelta := curr.Idle - prev.Idle
	if idleDelta > totalDelta {
		return nil
	}
	busy := float64(totalDelta - idleDelta)
	pct := (busy / float64(totalDelta)) * 100.0
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return protocol.Float64Ptr(round1(pct))
}

// ParseProcMeminfo reads /proc/meminfo and computes (MemUsedGB, MemTotalGB)
// using MemTotal - MemAvailable (NEVER MemTotal - MemFree).
// Returns (nil, nil) if either MemTotal or MemAvailable is missing or invalid.
func ParseProcMeminfo(r io.Reader) (usedGB *float64, totalGB *float64, err error) {
	var memTotalKB, memAvailKB uint64
	var hasTotal, hasAvail bool

	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "MemTotal:"):
			if v, ok := parseMeminfoKB(line); ok {
				memTotalKB = v
				hasTotal = true
			}
		case strings.HasPrefix(line, "MemAvailable:"):
			if v, ok := parseMeminfoKB(line); ok {
				memAvailKB = v
				hasAvail = true
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, nil, err
	}
	if !hasTotal || !hasAvail || memTotalKB == 0 {
		return nil, nil, errors.New("MemTotal or MemAvailable missing in /proc/meminfo")
	}

	var usedKB uint64
	if memTotalKB >= memAvailKB {
		usedKB = memTotalKB - memAvailKB
	}

	const kbPerGB = 1024.0 * 1024.0
	used := round2(float64(usedKB) / kbPerGB)
	total := round2(float64(memTotalKB) / kbPerGB)
	return protocol.Float64Ptr(used), protocol.Float64Ptr(total), nil
}

func parseMeminfoKB(line string) (uint64, bool) {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0, false
	}
	v, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// ParseProcLoadavg parses the 1-minute load average from /proc/loadavg.
func ParseProcLoadavg(r io.Reader) (*float64, error) {
	data, err := io.ReadAll(io.LimitReader(r, 4096))
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(string(data))
	if len(fields) < 1 {
		return nil, errors.New("empty /proc/loadavg")
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return nil, errors.New("invalid load1 in /proc/loadavg")
	}
	return protocol.Float64Ptr(round2(v)), nil
}

// ParseProcUptime parses uptime in days from /proc/uptime.
func ParseProcUptime(r io.Reader) (*float64, error) {
	data, err := io.ReadAll(io.LimitReader(r, 4096))
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(string(data))
	if len(fields) < 1 {
		return nil, errors.New("empty /proc/uptime")
	}
	sec, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 {
		return nil, errors.New("invalid uptime in /proc/uptime")
	}
	return protocol.Float64Ptr(round2(sec / 86400.0)), nil
}

// IsVirtualInterface reports whether iface should be excluded from physical
// network throughput calculations.
func IsVirtualInterface(iface string) bool {
	name := strings.TrimSpace(iface)
	if name == "" || name == "lo" {
		return true
	}
	virtualPrefixes := []string{
		"docker",
		"veth",
		"br-",
		"virbr",
		"cni",
		"flannel",
		"cali",
		"tun",
		"tap",
	}
	for _, p := range virtualPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// ParseProcNetDev sums rx/tx bytes across non-virtual interfaces from /proc/net/dev.
func ParseProcNetDev(r io.Reader, sampledAt time.Time) (NetCounters, error) {
	scanner := bufio.NewScanner(r)
	var out NetCounters
	out.SampledAt = sampledAt
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		if lineNum <= 2 {
			// Skip the two header lines.
			continue
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		iface := strings.TrimSpace(line[:colon])
		if IsVirtualInterface(iface) {
			continue
		}
		fields := strings.Fields(line[colon+1:])
		// Fields: rx_bytes rx_packets ... (8 rx fields), tx_bytes tx_packets ...
		if len(fields) < 10 {
			continue
		}
		rx, err1 := strconv.ParseUint(fields[0], 10, 64)
		tx, err2 := strconv.ParseUint(fields[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		out.RxBytes += rx
		out.TxBytes += tx
		out.Interfaces++
	}
	if err := scanner.Err(); err != nil {
		return NetCounters{}, err
	}
	if out.Interfaces == 0 {
		return NetCounters{}, errors.New("no non-virtual network interfaces found in /proc/net/dev")
	}
	return out, nil
}

// ComputeNetMbps computes RX and TX throughput in Mbps from two /proc/net/dev samples.
// Returns (nil, nil) on first sample, clock jump / non-positive dt, or counter regression.
func ComputeNetMbps(prev *NetCounters, curr *NetCounters) (rxMbps *float64, txMbps *float64) {
	if prev == nil || curr == nil {
		return nil, nil
	}
	if prev.Interfaces == 0 || curr.Interfaces == 0 {
		return nil, nil
	}
	dt := curr.SampledAt.Sub(prev.SampledAt).Seconds()
	if dt <= 0 {
		return nil, nil
	}
	if curr.RxBytes >= prev.RxBytes {
		rx := float64(curr.RxBytes-prev.RxBytes) * 8.0 / dt / 1_000_000.0
		rxMbps = protocol.Float64Ptr(round2(rx))
	}
	if curr.TxBytes >= prev.TxBytes {
		tx := float64(curr.TxBytes-prev.TxBytes) * 8.0 / dt / 1_000_000.0
		txMbps = protocol.Float64Ptr(round2(tx))
	}
	return rxMbps, txMbps
}

// ReadBootID reads /proc/sys/kernel/random/boot_id.
func ReadBootID(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// CollectHostMeta gathers read-only host identification metadata.
func CollectHostMeta() *protocol.ProbeHostMeta {
	meta := &protocol.ProbeHostMeta{}
	if hn, err := os.Hostname(); err == nil {
		meta.Hostname = strings.TrimSpace(hn)
	}
	meta.OS = readOSPrettyName("/etc/os-release")
	meta.Kernel = readKernelRelease()
	meta.IP = detectPrimaryIP()
	return meta
}

func readOSPrettyName(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			v := strings.TrimPrefix(line, "PRETTY_NAME=")
			return strings.Trim(v, `"'`)
		}
	}
	return ""
}

func readKernelRelease() string {
	var uts syscall.Utsname
	if err := syscall.Uname(&uts); err != nil {
		return ""
	}
	buf := make([]byte, 0, len(uts.Release))
	for _, b := range uts.Release {
		if b == 0 {
			break
		}
		buf = append(buf, byte(b))
	}
	return strings.TrimSpace(string(buf))
}

func detectPrimaryIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var fallback string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if IsVirtualInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() {
				continue
			}
			v4 := ipNet.IP.To4()
			if v4 != nil {
				if !v4.IsLinkLocalUnicast() {
					return v4.String()
				}
				if fallback == "" {
					fallback = v4.String()
				}
			}
		}
	}
	return fallback
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
