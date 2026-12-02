package probe

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"one-host-pilot/backend/internal/protocol"
)

const defaultUFWDir = "/etc/ufw"

var (
	ssUsersRe = regexp.MustCompile(`users:\(\("([^"]+)",pid=(\d+)`)
	ufwLineRe = regexp.MustCompile(`^(\S+(?:\s+\(v6\))?)\s+(ALLOW|DENY|LIMIT|REJECT)(?:\s+(IN|OUT))?\s+(.+)$`)
)

// CollectNetworkInventory gathers read-only listening TCP sockets (`ss -tlnp`)
// and UFW firewall rules (`ufw status` with read-only fallback to `/etc/ufw/*.rules`),
// returning explicit CollectorState for both network and firewall.
func CollectNetworkInventory(ctx context.Context, ufwDir string) (
	[]protocol.ProbeListeningPort,
	[]protocol.ProbeFirewallRule,
	protocol.CollectorState,
	protocol.CollectorState,
) {
	if strings.TrimSpace(ufwDir) == "" {
		ufwDir = defaultUFWDir
	}
	rules, ufwActive, fwState := collectUFWRules(ctx, ufwDir)
	ports, netState := collectListeningPorts(ctx, rules, ufwActive)
	return ports, rules, netState, fwState
}

func collectListeningPorts(ctx context.Context, rules []protocol.ProbeFirewallRule, ufwActive bool) ([]protocol.ProbeListeningPort, protocol.CollectorState) {
	bin, err := exec.LookPath("ss")
	if err != nil {
		return nil, protocol.CollectorState{
			Status: protocol.CollectorStatusUnavailable,
			Reason: "ss binary not found",
		}
	}

	cctx, cancel := context.WithTimeout(ctx, inventoryCmdTimeout)
	defer cancel()

	out, err := exec.CommandContext(cctx, bin, "-tlnp").Output()
	if err != nil {
		status := protocol.CollectorStatusError
		if isPermissionErr(err) {
			status = protocol.CollectorStatusRestricted
		}
		return nil, protocol.CollectorState{
			Status: status,
			Reason: fmt.Sprintf("ss -tlnp failed: %v", err),
		}
	}
	return ParseSSTLNP(string(out), rules, ufwActive), protocol.CollectorState{Status: protocol.CollectorStatusOK}
}

// ParseSSTLNP parses output from `ss -tlnp`.
func ParseSSTLNP(raw string, rules []protocol.ProbeFirewallRule, ufwActive bool) []protocol.ProbeListeningPort {
	seen := make(map[string]struct{})
	var ports []protocol.ProbeListeningPort

	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "State") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		if fields[0] != "LISTEN" {
			continue
		}

		local := fields[3]
		addr, port, isV6, ok := parseSSLocalAddr(local)
		if !ok || port <= 0 {
			continue
		}

		proto := "tcp"
		if isV6 {
			proto = "tcp6"
		}

		dedupKey := proto + "|" + addr + "|" + strconv.Itoa(port)
		if _, exists := seen[dedupKey]; exists {
			continue
		}
		seen[dedupKey] = struct{}{}

		procName := ""
		var pidPtr *int
		if len(fields) >= 6 {
			procCol := strings.Join(fields[5:], " ")
			if m := ssUsersRe.FindStringSubmatch(procCol); len(m) == 3 {
				procName = m[1]
				if pid, err := strconv.Atoi(m[2]); err == nil && pid > 0 {
					pidPtr = protocol.IntPtr(pid)
				}
			}
		}

		exposure := classifyExposure(addr)
		fwAction := inferFirewallAction(port, exposure, rules, ufwActive)

		ports = append(ports, protocol.ProbeListeningPort{
			Proto:          proto,
			BindAddr:       addr,
			Port:           port,
			ProcessName:    procName,
			PID:            pidPtr,
			Exposure:       exposure,
			FirewallAction: fwAction,
		})
	}

	sort.Slice(ports, func(i, j int) bool {
		if ports[i].Port != ports[j].Port {
			return ports[i].Port < ports[j].Port
		}
		if ports[i].BindAddr != ports[j].BindAddr {
			return ports[i].BindAddr < ports[j].BindAddr
		}
		return ports[i].Proto < ports[j].Proto
	})
	return ports
}

func parseSSLocalAddr(local string) (addr string, port int, isV6 bool, ok bool) {
	lastColon := strings.LastIndexByte(local, ':')
	if lastColon < 0 {
		return "", 0, false, false
	}
	hostPart := local[:lastColon]
	portPart := local[lastColon+1:]
	p, err := strconv.Atoi(portPart)
	if err != nil {
		return "", 0, false, false
	}

	// Strip interface zone suffix like 127.0.0.53%lo or [fe80::1%eth0]
	if strings.HasPrefix(hostPart, "[") && strings.HasSuffix(hostPart, "]") {
		hostPart = hostPart[1 : len(hostPart)-1]
		isV6 = true
	}
	if pct := strings.IndexByte(hostPart, '%'); pct >= 0 {
		hostPart = hostPart[:pct]
	}
	if strings.Contains(hostPart, ":") {
		isV6 = true
	}
	if hostPart == "*" || hostPart == "" {
		hostPart = "0.0.0.0"
	}
	return hostPart, p, isV6, true
}

func classifyExposure(addr string) string {
	switch addr {
	case "0.0.0.0", "::", "*":
		return "public"
	case "::1", "localhost":
		return "loopback"
	}
	ip := net.ParseIP(addr)
	if ip == nil {
		return "private"
	}
	if ip.IsLoopback() {
		return "loopback"
	}
	if ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return "private"
	}
	return "public"
}

func collectUFWRules(ctx context.Context, ufwDir string) ([]protocol.ProbeFirewallRule, bool, protocol.CollectorState) {
	// 1. Try `ufw status` first (succeeds when running with sufficient privileges).
	if bin, err := exec.LookPath("ufw"); err == nil {
		cctx, cancel := context.WithTimeout(ctx, inventoryCmdTimeout)
		out, runErr := exec.CommandContext(cctx, bin, "status").Output()
		cancel()
		if runErr == nil {
			rules, active := ParseUFWStatus(string(out))
			state := protocol.CollectorState{Status: protocol.CollectorStatusOK}
			if !active {
				state.Reason = "UFW is inactive"
			}
			return rules, active, state
		}
	}

	// 2. Non-root read-only fallback: parse /etc/ufw/ufw.conf + user.rules + user6.rules directly.
	return collectUFWFromFiles(ufwDir)
}

func collectUFWFromFiles(ufwDir string) ([]protocol.ProbeFirewallRule, bool, protocol.CollectorState) {
	confPath := filepath.Join(ufwDir, "ufw.conf")
	v4Path := filepath.Join(ufwDir, "user.rules")
	v6Path := filepath.Join(ufwDir, "user6.rules")

	confBytes, confErr := os.ReadFile(confPath)
	if confErr != nil {
		if isPermissionErr(confErr) {
			return nil, false, protocol.CollectorState{
				Status: protocol.CollectorStatusRestricted,
				Reason: "permission denied reading /etc/ufw/ufw.conf",
			}
		}
		if errors.Is(confErr, os.ErrNotExist) {
			return nil, false, protocol.CollectorState{
				Status: protocol.CollectorStatusUnavailable,
				Reason: "UFW configuration not found",
			}
		}
		return nil, false, protocol.CollectorState{
			Status: protocol.CollectorStatusError,
			Reason: fmt.Sprintf("read ufw.conf: %v", confErr),
		}
	}

	active := parseUFWConfEnabled(string(confBytes))

	v4Bytes, v4Err := os.ReadFile(v4Path)
	v6Bytes, v6Err := os.ReadFile(v6Path)

	if v4Err != nil && v6Err != nil {
		if isPermissionErr(v4Err) || isPermissionErr(v6Err) {
			return nil, active, protocol.CollectorState{
				Status: protocol.CollectorStatusRestricted,
				Reason: "permission denied reading /etc/ufw/user*.rules",
			}
		}
		if errors.Is(v4Err, os.ErrNotExist) && errors.Is(v6Err, os.ErrNotExist) {
			return nil, active, protocol.CollectorState{
				Status: protocol.CollectorStatusUnavailable,
				Reason: "UFW rule files not found",
			}
		}
		return nil, active, protocol.CollectorState{
			Status: protocol.CollectorStatusError,
			Reason: fmt.Sprintf("read UFW rules: %v", v4Err),
		}
	}

	var rules []protocol.ProbeFirewallRule
	if v4Err == nil {
		rules = append(rules, ParseUFWRulesFile(string(v4Bytes), false, active)...)
	}
	if v6Err == nil {
		rules = append(rules, ParseUFWRulesFile(string(v6Bytes), true, active)...)
	}

	state := protocol.CollectorState{Status: protocol.CollectorStatusOK}
	if !active {
		state.Reason = "UFW is inactive"
	}
	return rules, active, state
}

func parseUFWConfEnabled(raw string) bool {
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "ENABLED=") {
			v := strings.Trim(strings.TrimPrefix(line, "ENABLED="), `"' `)
			return strings.EqualFold(v, "yes") || strings.EqualFold(v, "true") || v == "1"
		}
	}
	return false
}

// ParseUFWRulesFile parses `### tuple ###` directives from `/etc/ufw/user.rules`
// or `/etc/ufw/user6.rules`.
// Format:
//
//	### tuple ### <action> <proto> <dport> <dst> <sport> <src> <dir> [comment=<hex>]
func ParseUFWRulesFile(raw string, isV6 bool, enabled bool) []protocol.ProbeFirewallRule {
	var rules []protocol.ProbeFirewallRule
	const prefix = "### tuple ###"

	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(line, prefix))
		fields := strings.Fields(rest)
		// action proto dport dst sport src dir [comment=...]
		if len(fields) < 7 {
			continue
		}
		actionRaw := strings.ToLower(fields[0])
		proto := strings.ToLower(fields[1])
		dport := fields[2]
		// dst := fields[3]
		// sport := fields[4]
		src := fields[5]
		dir := strings.ToLower(fields[6])

		action := actionRaw
		if action == "reject" {
			action = "deny"
		}
		if action != "allow" && action != "deny" && action != "limit" {
			continue
		}

		direction := "in"
		if strings.HasPrefix(dir, "out") {
			direction = "out"
		}

		portProto := dport
		if proto != "" && proto != "any" {
			portProto = dport + "/" + proto
		}
		if isV6 {
			portProto += " (v6)"
		}

		source := src
		switch src {
		case "0.0.0.0/0", "any":
			source = "Anywhere"
		case "::/0":
			source = "Anywhere (v6)"
		}

		comment := ""
		for _, extra := range fields[7:] {
			if strings.HasPrefix(extra, "comment=") {
				hexStr := strings.TrimPrefix(extra, "comment=")
				if decoded, err := hex.DecodeString(hexStr); err == nil {
					comment = strings.TrimSpace(string(decoded))
				}
			}
		}

		rules = append(rules, protocol.ProbeFirewallRule{
			Engine:    "ufw",
			Direction: direction,
			PortProto: portProto,
			Source:    source,
			Action:    action,
			Comment:   comment,
			Enabled:   enabled,
		})
	}
	return rules
}

// ParseUFWStatus parses `ufw status` output into ProbeFirewallRule entries.
func ParseUFWStatus(raw string) ([]protocol.ProbeFirewallRule, bool) {
	var rules []protocol.ProbeFirewallRule
	active := false
	inTable := false

	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "Status:") {
			active = strings.Contains(strings.ToLower(line), "active") && !strings.Contains(strings.ToLower(line), "inactive")
			continue
		}
		if strings.HasPrefix(line, "--") {
			inTable = true
			continue
		}
		if !inTable {
			continue
		}
		m := ufwLineRe.FindStringSubmatch(line)
		if len(m) != 5 {
			continue
		}
		to := strings.TrimSpace(m[1])
		actionRaw := strings.ToLower(m[2])
		dirRaw := strings.ToLower(m[3])
		fromAndComment := strings.TrimSpace(m[4])

		direction := "in"
		if dirRaw == "out" {
			direction = "out"
		}

		action := actionRaw
		if action == "reject" {
			action = "deny"
		}

		source := fromAndComment
		comment := ""
		if idx := strings.Index(fromAndComment, "#"); idx >= 0 {
			source = strings.TrimSpace(fromAndComment[:idx])
			comment = strings.TrimSpace(fromAndComment[idx+1:])
		}

		rules = append(rules, protocol.ProbeFirewallRule{
			Engine:    "ufw",
			Direction: direction,
			PortProto: to,
			Source:    source,
			Action:    action,
			Comment:   comment,
			Enabled:   active,
		})
	}
	return rules, active
}

func inferFirewallAction(port int, exposure string, rules []protocol.ProbeFirewallRule, ufwActive bool) string {
	if exposure == "loopback" {
		return "allow"
	}
	if !ufwActive || len(rules) == 0 {
		return "allow"
	}
	for _, r := range rules {
		if r.Direction != "in" || !r.Enabled {
			continue
		}
		if ufwPortMatches(r.PortProto, port) {
			return r.Action
		}
	}
	return "deny"
}

func ufwPortMatches(portProto string, port int) bool {
	// Strip " (v6)" and "/tcp" or "/udp"
	s := strings.TrimSpace(strings.TrimSuffix(portProto, "(v6)"))
	s = strings.TrimSpace(s)
	if slash := strings.IndexByte(s, '/'); slash >= 0 {
		proto := strings.ToLower(s[slash+1:])
		if proto == "udp" {
			return false
		}
		s = s[:slash]
	}
	if colon := strings.IndexByte(s, ':'); colon >= 0 {
		lo, err1 := strconv.Atoi(s[:colon])
		hi, err2 := strconv.Atoi(s[colon+1:])
		return err1 == nil && err2 == nil && port >= lo && port <= hi
	}
	p, err := strconv.Atoi(s)
	return err == nil && p == port
}
