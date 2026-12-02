package probe

import (
	"bufio"
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"one-host-pilot/backend/internal/protocol"
)

const (
	maxProbeProcesses      = 120
	maxProcessCommandRunes = 400
)

// CollectProcesses gathers a read-only snapshot of running host processes via
// `ps` (works unprivileged for non-root ohp-probe unless procfs hidepid=2 is
// enforced). Processes are sorted by CPU% descending, then RSS descending.
func CollectProcesses(ctx context.Context) ([]protocol.ProbeProcess, protocol.CollectorState) {
	bin, err := exec.LookPath("ps")
	if err != nil {
		return nil, protocol.CollectorState{
			Status: protocol.CollectorStatusUnavailable,
			Reason: "ps binary not found",
		}
	}

	cctx, cancel := context.WithTimeout(ctx, inventoryCmdTimeout)
	defer cancel()

	out, err := exec.CommandContext(
		cctx,
		bin,
		"-eo", "pid=,ppid=,user:32=,stat=,pcpu=,pmem=,rss=,vsz=,nlwp=,etimes=,comm=,args=",
		"--sort=-pcpu,-rss",
	).Output()
	if err != nil {
		status := protocol.CollectorStatusError
		if isPermissionErr(err) {
			status = protocol.CollectorStatusRestricted
		}
		return nil, protocol.CollectorState{
			Status: status,
			Reason: fmt.Sprintf("ps failed: %v", err),
		}
	}

	procs := ParsePSProcesses(string(out), maxProbeProcesses)
	return procs, protocol.CollectorState{Status: protocol.CollectorStatusOK}
}

// ParsePSProcesses parses output of:
//
//	ps -eo pid=,ppid=,user:32=,stat=,pcpu=,pmem=,rss=,vsz=,nlwp=,etimes=,comm=,args=
//
// If maxProcesses > 0, user-space processes are prioritized before kernel
// threads and capped to maxProcesses.
func ParsePSProcesses(raw string, maxProcesses int) []protocol.ProbeProcess {
	var parsed []protocol.ProbeProcess

	scanner := bufio.NewScanner(strings.NewReader(raw))
	// Raise line limit to safely handle long command lines (e.g. JVM / Node).
	scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		// Skip header if caller omitted `=` suffixes.
		if strings.HasPrefix(line, "PID ") || strings.HasPrefix(line, "PID\t") {
			continue
		}

		// Extract the first 11 whitespace-delimited columns and keep the rest as args.
		cols, rest := splitFirstNFields(line, 11)
		if len(cols) < 11 {
			continue
		}

		pid, err1 := strconv.Atoi(cols[0])
		ppid, err2 := strconv.Atoi(cols[1])
		if err1 != nil || err2 != nil || pid <= 0 {
			continue
		}

		user := cols[2]
		stat := cols[3]
		cpuPtr := parseNullableFloat1(cols[4])
		memPtr := parseNullableFloat1(cols[5])
		rssMB := parseKBToMBPtr(cols[6])
		vszMB := parseKBToMBPtr(cols[7])
		threads, _ := strconv.Atoi(cols[8])
		if threads <= 0 {
			threads = 1
		}
		elapsedSec, _ := strconv.ParseInt(cols[9], 10, 64)
		if elapsedSec < 0 {
			elapsedSec = 0
		}
		name := cols[10]
		cmdline := strings.TrimSpace(rest)
		if cmdline == "" {
			cmdline = name
		}

		isKernel := pid == 2 || ppid == 2 || (strings.HasPrefix(cmdline, "[") && strings.HasSuffix(cmdline, "]"))
		if runes := []rune(cmdline); len(runes) > maxProcessCommandRunes {
			cmdline = string(runes[:maxProcessCommandRunes]) + "…"
		}

		parsed = append(parsed, protocol.ProbeProcess{
			PID:            pid,
			PPID:           ppid,
			User:           user,
			Name:           name,
			State:          stat,
			CPUPct:         cpuPtr,
			MemPct:         memPtr,
			RSSMB:          rssMB,
			VSZMB:          vszMB,
			Threads:        threads,
			ElapsedSec:     elapsedSec,
			CommandLine:    cmdline,
			IsKernelThread: isKernel,
		})
	}

	if maxProcesses > 0 && len(parsed) > maxProcesses {
		sort.SliceStable(parsed, func(i, j int) bool {
			if parsed[i].IsKernelThread != parsed[j].IsKernelThread {
				return !parsed[i].IsKernelThread
			}
			ci := derefFloat(parsed[i].CPUPct)
			cj := derefFloat(parsed[j].CPUPct)
			if ci != cj {
				return ci > cj
			}
			ri := derefFloat(parsed[i].RSSMB)
			rj := derefFloat(parsed[j].RSSMB)
			if ri != rj {
				return ri > rj
			}
			return parsed[i].PID < parsed[j].PID
		})
		parsed = parsed[:maxProcesses]
	}

	return parsed
}

func splitFirstNFields(s string, n int) ([]string, string) {
	cols := make([]string, 0, n)
	i := 0
	L := len(s)
	for len(cols) < n {
		for i < L && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= L {
			break
		}
		start := i
		for i < L && s[i] != ' ' && s[i] != '\t' {
			i++
		}
		cols = append(cols, s[start:i])
	}
	for i < L && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return cols, s[i:]
}

func parseNullableFloat1(s string) *float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v < 0 {
		return nil
	}
	return protocol.Float64Ptr(round1(v))
}

func parseKBToMBPtr(s string) *float64 {
	kb, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return nil
	}
	return protocol.Float64Ptr(round1(float64(kb) / 1024.0))
}

func derefFloat(p *float64) float64 {
	if p == nil {
		return -1
	}
	return *p
}
