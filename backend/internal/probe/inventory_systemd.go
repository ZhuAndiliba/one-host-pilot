package probe

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"math"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	maxSystemdUnits     = 60
	inventoryCmdTimeout = 5 * time.Second
)

// CollectSystemdUnits collects read-only systemd service status along with an
// explicit CollectorState (never breaks the report on error).
func CollectSystemdUnits(ctx context.Context) ([]protocol.ProbeSystemdUnit, protocol.CollectorState) {
	bin, err := exec.LookPath("systemctl")
	if err != nil {
		return nil, protocol.CollectorState{
			Status: protocol.CollectorStatusUnavailable,
			Reason: "systemctl binary not found",
		}
	}

	cctx, cancel := context.WithTimeout(ctx, inventoryCmdTimeout)
	defer cancel()

	cmd := exec.CommandContext(cctx, bin,
		"list-units",
		"--type=service",
		"--all",
		"--no-pager",
		"--no-legend",
		"--plain",
	)
	out, err := cmd.Output()
	if err != nil {
		status := protocol.CollectorStatusError
		if isPermissionErr(err) {
			status = protocol.CollectorStatusRestricted
		}
		return nil, protocol.CollectorState{
			Status: status,
			Reason: fmt.Sprintf("systemctl list-units failed: %v", err),
		}
	}

	units := ParseSystemctlListUnits(string(out), maxSystemdUnits)
	if len(units) > 0 {
		enrichSystemdUnits(ctx, bin, units)
	}
	return units, protocol.CollectorState{Status: protocol.CollectorStatusOK}
}

// ParseSystemctlListUnits parses output from
// `systemctl list-units --type=service --all --no-pager --no-legend --plain`,
// placing failed units first, then activating/deactivating, then active running,
// capped to maxUnits.
func ParseSystemctlListUnits(raw string, maxUnits int) []protocol.ProbeSystemdUnit {
	var parsed []protocol.ProbeSystemdUnit
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		name := fields[0]
		loadState := fields[1]
		activeState := fields[2]
		subState := fields[3]
		if loadState == "not-found" || !strings.HasSuffix(name, ".service") {
			continue
		}
		desc := ""
		if len(fields) > 4 {
			desc = strings.Join(fields[4:], " ")
		}

		// Keep failed, transitioning, and active services; drop inactive/dead noise
		// unless it's failed.
		if activeState == "inactive" && subState == "dead" {
			continue
		}

		parsed = append(parsed, protocol.ProbeSystemdUnit{
			Name:        name,
			Description: desc,
			ActiveState: activeState,
			SubState:    subState,
		})
	}

	sort.Slice(parsed, func(i, j int) bool {
		pi := systemdPriority(parsed[i])
		pj := systemdPriority(parsed[j])
		if pi != pj {
			return pi < pj
		}
		return parsed[i].Name < parsed[j].Name
	})

	if maxUnits > 0 && len(parsed) > maxUnits {
		parsed = parsed[:maxUnits]
	}
	return parsed
}

func systemdPriority(u protocol.ProbeSystemdUnit) int {
	switch u.ActiveState {
	case "failed":
		return 0
	case "activating", "deactivating":
		return 1
	case "active":
		if u.SubState == "running" {
			return 2
		}
		return 3
	default:
		return 4
	}
}

func enrichSystemdUnits(ctx context.Context, bin string, units []protocol.ProbeSystemdUnit) {
	if len(units) == 0 {
		return
	}
	args := make([]string, 0, len(units)+3)
	args = append(args,
		"show",
		"--property=Id,UnitFileState,MainPID,MemoryCurrent,ActiveEnterTimestamp",
		"--no-pager",
	)
	for _, u := range units {
		args = append(args, u.Name)
	}

	cctx, cancel := context.WithTimeout(ctx, inventoryCmdTimeout)
	defer cancel()

	out, err := exec.CommandContext(cctx, bin, args...).Output()
	if err != nil {
		return
	}

	propsByID := parseSystemctlShow(out)
	for i := range units {
		p, ok := propsByID[units[i].Name]
		if !ok {
			continue
		}
		ufs := strings.TrimSpace(p["UnitFileState"])
		units[i].Enabled = ufs == "enabled" || ufs == "enabled-runtime" || ufs == "static" || ufs == "generated"

		if pidStr := strings.TrimSpace(p["MainPID"]); pidStr != "" {
			if pid, err := strconv.Atoi(pidStr); err == nil && pid > 0 {
				units[i].PID = protocol.IntPtr(pid)
			}
		}

		if memStr := strings.TrimSpace(p["MemoryCurrent"]); memStr != "" && memStr != "[not set]" {
			if memBytes, err := strconv.ParseUint(memStr, 10, 64); err == nil && memBytes != math.MaxUint64 {
				units[i].MemoryMB = protocol.Float64Ptr(round1(float64(memBytes) / (1024.0 * 1024.0)))
			}
		}

		if ts := strings.TrimSpace(p["ActiveEnterTimestamp"]); ts != "" {
			units[i].Since = ts
		}
	}
}

func parseSystemctlShow(raw []byte) map[string]map[string]string {
	res := make(map[string]map[string]string)
	blocks := bytes.Split(raw, []byte("\n\n"))
	for _, block := range blocks {
		kv := make(map[string]string)
		scanner := bufio.NewScanner(bytes.NewReader(block))
		for scanner.Scan() {
			line := scanner.Text()
			idx := strings.IndexByte(line, '=')
			if idx <= 0 {
				continue
			}
			kv[line[:idx]] = line[idx+1:]
		}
		if id := strings.TrimSpace(kv["Id"]); id != "" {
			res[id] = kv
		}
	}
	return res
}
