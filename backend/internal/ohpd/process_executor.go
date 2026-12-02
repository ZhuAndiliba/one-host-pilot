package ohpd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"one-host-pilot/backend/internal/probe"
	"one-host-pilot/backend/internal/protocol"
)

const (
	maxLiveProcesses        = 500
	maxProcessChildren      = 50
	maxProcessEnvKeys       = 256
	processSSSplitSentinel  = "---OHP_SS_SPLIT---"
	networkLiveSplitMarker  = "---OHP_NET_SPLIT---"
	maxPID                  = 4194304
	processInspectCmdFormat = "pid=,ppid=,user:32=,stat=,pcpu=,pmem=,rss=,vsz=,nlwp=,etimes=,comm=,args="
)

var (
	// ErrProcessNotFound indicates the target PID does not exist (already exited).
	ErrProcessNotFound = errors.New("process not found")

	cgroupSystemdServiceRe = regexp.MustCompile(`([a-zA-Z0-9@._:-]+\.(?:service|scope))`)
	validEnvKeyRe          = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,127}$`)
)

// ValidateProcessPID parses and validates a PID string.
// For signaling actions, allowPID1 must be false (rejects PID <= 1).
func ValidateProcessPID(raw string, allowPID1 bool) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("%w: pid is required", ErrInvalidTarget)
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("%w: invalid pid %q", ErrInvalidTarget, raw)
		}
	}
	pid, err := strconv.Atoi(s)
	if err != nil || pid <= 0 || pid > maxPID {
		return 0, fmt.Errorf("%w: pid %q out of valid range", ErrInvalidTarget, raw)
	}
	if !allowPID1 && pid == 1 {
		return 0, fmt.Errorf("%w: 系统 1 号初始化进程 (init/systemd) 禁止终止", ErrActionRefused)
	}
	return pid, nil
}

// processProtectionReason returns a non-empty Chinese reason if terminating the
// process should be blocked to prevent host/control-plane lockout or instability.
func processProtectionReason(pid, ppid int, name, cmdline string, isKernel bool) string {
	if pid <= 1 {
		return "系统 1 号初始化进程 (init/systemd)，禁止终止"
	}
	if isKernel || pid == 2 || ppid == 2 {
		return "Linux 内核线程，禁止终止"
	}
	lowerName := strings.ToLower(strings.TrimSpace(name))
	lowerCmd := strings.ToLower(strings.TrimSpace(cmdline))

	switch lowerName {
	case "ohpd":
		return "OH Pilot 控制面主进程，禁止终止以防失联"
	case "ohp-probe":
		return "OH Pilot 只读探针进程，请在 systemd 页签操作"
	case "systemd", "init":
		return "系统核心初始化守护进程，禁止终止"
	case "systemd-journald", "systemd-udevd", "systemd-logind", "dbus-daemon":
		return "系统基础核心守护进程，禁止终止"
	case "sshd":
		if ppid <= 1 || strings.Contains(lowerCmd, "/usr/sbin/sshd") || (strings.HasPrefix(lowerCmd, "sshd:") && strings.Contains(lowerCmd, "[listener]")) {
			return "SSH 远程管理主守护进程，受防失联保护"
		}
	}
	return ""
}

func signalForProcessAction(action string) (sigName string, destructive bool, ok bool) {
	switch normalizeActionCode(action) {
	case "process_hup":
		return "HUP", false, true
	case "process_term":
		return "TERM", true, true
	case "process_kill":
		return "KILL", true, true
	default:
		return "", false, false
	}
}

func buildProcessListResponse(
	hostID string,
	source string,
	rawProcs []protocol.ProbeProcess,
	portsByPID map[int][]string,
	fetchedAt string,
	notice string,
) protocol.HostProcessListResponse {
	resp := protocol.HostProcessListResponse{
		HostID:    hostID,
		Source:    source,
		Processes: make([]protocol.HostProcess, 0, len(rawProcs)),
		FetchedAt: fetchedAt,
		Notice:    notice,
	}

	for _, p := range rawProcs {
		hp := protocol.HostProcess{
			PID:            p.PID,
			PPID:           p.PPID,
			User:           p.User,
			Name:           p.Name,
			State:          p.State,
			CPUPct:         p.CPUPct,
			MemPct:         p.MemPct,
			RSSMB:          p.RSSMB,
			VSZMB:          p.VSZMB,
			Threads:        p.Threads,
			ElapsedSec:     p.ElapsedSec,
			CommandLine:    p.CommandLine,
			ListeningPorts: []string{},
			IsKernelThread: p.IsKernelThread,
		}
		if lp := portsByPID[p.PID]; len(lp) > 0 {
			hp.ListeningPorts = lp
		}
		if reason := processProtectionReason(hp.PID, hp.PPID, hp.Name, hp.CommandLine, hp.IsKernelThread); reason != "" {
			hp.Protected = true
			hp.ProtectedReason = reason
		}

		resp.TotalCount++
		if len(hp.State) > 0 {
			switch hp.State[0] {
			case 'R':
				resp.RunningCount++
			case 'S', 'D', 'I':
				resp.SleepingCount++
			case 'Z':
				resp.ZombieCount++
			case 'T', 't':
				resp.StoppedCount++
			}
		}
		resp.Processes = append(resp.Processes, hp)
	}

	return resp
}

func indexListeningPortsByPID(ports []protocol.ProbeListeningPort) map[int][]string {
	tmp := make(map[int]map[string]struct{})
	for _, p := range ports {
		if p.PID == nil || *p.PID <= 0 {
			continue
		}
		pid := *p.PID
		label := fmt.Sprintf("%s:%d", p.Proto, p.Port)
		if tmp[pid] == nil {
			tmp[pid] = make(map[string]struct{})
		}
		tmp[pid][label] = struct{}{}
	}

	out := make(map[int][]string, len(tmp))
	for pid, set := range tmp {
		list := make([]string, 0, len(set))
		for k := range set {
			list = append(list, k)
		}
		sort.Strings(list)
		out[pid] = list
	}
	return out
}

func parseProcessChildren(raw string) []protocol.HostProcessChild {
	var out []protocol.HostProcessChild
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		name := fields[1]
		state := fields[2]
		var cpuPtr *float64
		if v, err := strconv.ParseFloat(fields[3], 64); err == nil && v >= 0 {
			r := float64(int(v*10+0.5)) / 10.0
			cpuPtr = protocol.Float64Ptr(r)
		}
		var rssPtr *float64
		if kb, err := strconv.ParseUint(fields[4], 10, 64); err == nil {
			mb := float64(int((float64(kb)/1024.0)*10+0.5)) / 10.0
			rssPtr = protocol.Float64Ptr(mb)
		}
		out = append(out, protocol.HostProcessChild{
			PID:    pid,
			Name:   name,
			State:  state,
			CPUPct: cpuPtr,
			RSSMB:  rssPtr,
		})
		if len(out) >= maxProcessChildren {
			break
		}
	}
	return out
}

// extractEnvKeysFromRawEnviron extracts strictly environment variable KEY names
// from NUL-delimited /proc/<pid>/environ bytes — NEVER values.
func extractEnvKeysFromRawEnviron(raw []byte) []string {
	if len(raw) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{})
	for _, entry := range strings.Split(string(raw), "\x00") {
		if entry == "" {
			continue
		}
		key := entry
		if eq := strings.IndexByte(entry, '='); eq >= 0 {
			key = entry[:eq]
		}
		key = strings.TrimSpace(key)
		if key == "" || !validEnvKeyRe.MatchString(key) {
			continue
		}
		seen[key] = struct{}{}
		if len(seen) >= maxProcessEnvKeys {
			break
		}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func parseEnvKeyLines(raw string) []string {
	seen := make(map[string]struct{})
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		key := strings.TrimSpace(scanner.Text())
		if eq := strings.IndexByte(key, '='); eq >= 0 {
			key = strings.TrimSpace(key[:eq])
		}
		if key == "" || !validEnvKeyRe.MatchString(key) {
			continue
		}
		seen[key] = struct{}{}
		if len(seen) >= maxProcessEnvKeys {
			break
		}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func extractSystemdUnitFromCgroup(cgroup string) string {
	matches := cgroupSystemdServiceRe.FindAllStringSubmatch(cgroup, -1)
	for _, m := range matches {
		if len(m) == 2 && strings.HasSuffix(m[1], ".service") {
			return m[1]
		}
	}
	return ""
}

func parseSingleProcessIdentity(raw string) (pid, ppid int, comm, cmdline string, ok bool) {
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		p, err1 := strconv.Atoi(fields[0])
		pp, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil || p <= 0 {
			continue
		}
		c := fields[2]
		args := ""
		if len(fields) > 3 {
			args = strings.Join(fields[3:], " ")
		}
		return p, pp, c, args, true
	}
	return 0, 0, "", "", false
}

func verifyProcessSignalTarget(
	pid, ppid int,
	liveComm, liveCmdline string,
	expectedName string,
	destructive bool,
	localSelfPID int,
) error {
	if expectedName != "" && !strings.EqualFold(strings.TrimSpace(liveComm), strings.TrimSpace(expectedName)) {
		return fmt.Errorf("%w: PID %d 当前进程名为 %q（与确认目标 %q 不一致，疑似 PID 已复用，操作已中止）", ErrActionRefused, pid, liveComm, expectedName)
	}
	isKernel := pid == 2 || ppid == 2 || (strings.HasPrefix(liveCmdline, "[") && strings.HasSuffix(liveCmdline, "]"))
	if isKernel {
		return fmt.Errorf("%w: Linux 内核线程 (PID %d) 禁止发送控制信号", ErrActionRefused, pid)
	}
	if localSelfPID > 0 && pid == localSelfPID && destructive {
		return fmt.Errorf("%w: 禁止终止当前控制面自身进程 (PID %d)", ErrActionRefused, pid)
	}
	if destructive {
		if reason := processProtectionReason(pid, ppid, liveComm, liveCmdline, isKernel); reason != "" {
			return fmt.Errorf("%w: %s (PID %d)", ErrActionRefused, reason, pid)
		}
	}
	return nil
}

// ============================================================================
// LocalExecutor: Process & Live Network/Firewall Operations
// ============================================================================

func (e *LocalExecutor) ListHostProcesses(ctx context.Context, hostID string) (protocol.HostProcessListResponse, error) {
	psCtx, cancelPS := context.WithTimeout(ctx, 10*time.Second)
	defer cancelPS()

	psOut, err := e.runner()(psCtx, "", "ps", "-eo", processInspectCmdFormat, "--sort=-pcpu,-rss")
	if err != nil {
		return protocol.HostProcessListResponse{}, fmt.Errorf("%w: ps failed: %v", ErrCommandFailed, err)
	}
	rawProcs := probe.ParsePSProcesses(string(psOut), maxLiveProcesses)

	ports, _ := e.ListListeningPortProcesses(ctx, hostID)
	portsByPID := indexListeningPortsByPID(ports)

	return buildProcessListResponse(
		hostID,
		"live",
		rawProcs,
		portsByPID,
		e.now().UTC().Format(time.RFC3339),
		"",
	), nil
}

func (e *LocalExecutor) InspectHostProcess(ctx context.Context, hostID string, pid int) (protocol.HostProcessDetail, error) {
	if pid <= 0 || pid > maxPID {
		return protocol.HostProcessDetail{}, fmt.Errorf("%w: invalid pid %d", ErrInvalidTarget, pid)
	}
	pidStr := strconv.Itoa(pid)

	psCtx, cancelPS := context.WithTimeout(ctx, 8*time.Second)
	defer cancelPS()
	psOut, err := e.runner()(psCtx, "", "ps", "-p", pidStr, "-o", processInspectCmdFormat)
	if err != nil {
		return protocol.HostProcessDetail{}, fmt.Errorf("%w: pid %d", ErrProcessNotFound, pid)
	}
	rawProcs := probe.ParsePSProcesses(string(psOut), 1)
	if len(rawProcs) == 0 {
		return protocol.HostProcessDetail{}, fmt.Errorf("%w: pid %d", ErrProcessNotFound, pid)
	}

	ports, _ := e.ListListeningPortProcesses(ctx, hostID)
	portsByPID := indexListeningPortsByPID(ports)
	listResp := buildProcessListResponse(hostID, "live", rawProcs, portsByPID, e.now().UTC().Format(time.RFC3339), "")
	hp := listResp.Processes[0]

	parentName := ""
	if hp.PPID > 0 {
		pCtx, cancelP := context.WithTimeout(ctx, 5*time.Second)
		pOut, pErr := e.runner()(pCtx, "", "ps", "-p", strconv.Itoa(hp.PPID), "-o", "comm=")
		cancelP()
		if pErr == nil {
			parentName = strings.TrimSpace(string(pOut))
		}
	}

	children := []protocol.HostProcessChild{}
	cCtx, cancelC := context.WithTimeout(ctx, 5*time.Second)
	cOut, cErr := e.runner()(cCtx, "", "ps", "--ppid", pidStr, "-o", "pid=,comm=,stat=,pcpu=,rss=", "--sort=-pcpu")
	cancelC()
	if cErr == nil {
		if parsed := parseProcessChildren(string(cOut)); len(parsed) > 0 {
			children = parsed
		}
	}

	procDir := filepath.Join("/proc", pidStr)
	cwd, _ := os.Readlink(filepath.Join(procDir, "cwd"))
	exe, _ := os.Readlink(filepath.Join(procDir, "exe"))

	cgroup := ""
	if cgBytes, cgErr := os.ReadFile(filepath.Join(procDir, "cgroup")); cgErr == nil {
		cgroup = truncateString(strings.TrimSpace(string(cgBytes)), 512)
		if hp.SystemdUnit == "" {
			hp.SystemdUnit = extractSystemdUnitFromCgroup(cgroup)
		}
	}

	var openFDs *int
	if entries, fdErr := os.ReadDir(filepath.Join(procDir, "fd")); fdErr == nil {
		openFDs = protocol.IntPtr(len(entries))
	}

	envKeys := []string{}
	if envBytes, envErr := os.ReadFile(filepath.Join(procDir, "environ")); envErr == nil {
		envKeys = extractEnvKeysFromRawEnviron(envBytes)
	}

	return protocol.HostProcessDetail{
		HostID:     hostID,
		Process:    hp,
		ParentName: parentName,
		Cwd:        strings.TrimSpace(cwd),
		Exe:        strings.TrimSpace(exe),
		Cgroup:     cgroup,
		OpenFDs:    openFDs,
		EnvKeys:    envKeys,
		Children:   children,
		FetchedAt:  e.now().UTC().Format(time.RFC3339),
	}, nil
}

func (e *LocalExecutor) ListListeningPortProcesses(ctx context.Context, _ string) ([]protocol.ProbeListeningPort, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	out, err := e.runner()(cmdCtx, "", "ss", "-tulnp")
	if err != nil {
		cmdCtx2, cancel2 := context.WithTimeout(ctx, 6*time.Second)
		defer cancel2()
		out, err = e.runner()(cmdCtx2, "", "ss", "-tlnp")
		if err != nil {
			return nil, fmt.Errorf("%w: ss -tulnp failed: %v", ErrCommandFailed, err)
		}
	}
	return probe.ParseSSTLNP(string(out), nil, false), nil
}

func (e *LocalExecutor) ReadLiveNetworkState(ctx context.Context, hostID string) (protocol.NetworkLiveResponse, error) {
	var (
		probeRules []protocol.ProbeFirewallRule
		ufwActive  bool
		defaultIn  string
		defaultOut string
		notice     string
	)

	ufwCtx, cancelUFW := context.WithTimeout(ctx, 8*time.Second)
	ufwOut, ufwErr := e.runner()(ufwCtx, "", "ufw", "status", "verbose")
	cancelUFW()
	if ufwErr == nil {
		probeRules, ufwActive, defaultIn, defaultOut = probe.ParseUFWStatusVerbose(string(ufwOut))
	} else {
		// Fallback to read-only UFW rule files if binary unavailable or restricted.
		fileRules, fileActive, fwState := probe.CollectUFWFromFiles("")
		if fwState.Status == protocol.CollectorStatusOK {
			probeRules = fileRules
			ufwActive = fileActive
		} else if fwState.Reason != "" {
			notice = fwState.Reason
		}
	}

	ssCtx, cancelSS := context.WithTimeout(ctx, 6*time.Second)
	ssOut, ssErr := e.runner()(ssCtx, "", "ss", "-tulnp")
	cancelSS()
	if ssErr != nil {
		ssCtx2, cancelSS2 := context.WithTimeout(ctx, 6*time.Second)
		ssOut, ssErr = e.runner()(ssCtx2, "", "ss", "-tlnp")
		cancelSS2()
	}

	var probePorts []protocol.ProbeListeningPort
	if ssErr == nil {
		probePorts = probe.ParseSSTLNP(string(ssOut), probeRules, ufwActive)
	}

	return protocol.NetworkLiveResponse{
		HostID:          hostID,
		ListeningPorts:  ConvertProbeListeningPorts(hostID, probePorts),
		FirewallRules:   ConvertProbeFirewallRules(hostID, probeRules),
		FirewallActive:  ufwActive,
		DefaultIncoming: defaultIn,
		DefaultOutgoing: defaultOut,
		Source:          "live",
		FetchedAt:       e.now().UTC().Format(time.RFC3339),
		Notice:          notice,
	}, nil
}

func (e *LocalExecutor) runLocalProcessAction(ctx context.Context, action string, req protocol.HostActionRequest) (ActionExecResult, error) {
	sigName, destructive, ok := signalForProcessAction(action)
	if !ok {
		return ActionExecResult{}, fmt.Errorf("%w: %q", ErrUnsupportedAction, action)
	}
	rawPID := ""
	if req.Params != nil {
		rawPID = req.Params["pid"]
	}
	if strings.TrimSpace(rawPID) == "" {
		rawPID = req.TargetObjectID
	}
	pid, err := ValidateProcessPID(rawPID, false)
	if err != nil {
		return ActionExecResult{}, err
	}

	pidStr := strconv.Itoa(pid)
	checkCtx, cancelCheck := context.WithTimeout(ctx, 6*time.Second)
	psOut, psErr := e.runner()(checkCtx, "", "ps", "-p", pidStr, "-o", "pid=,ppid=,comm=,args=")
	cancelCheck()
	if psErr != nil {
		return ActionExecResult{}, fmt.Errorf("%w: PID %d 不存在或已退出", ErrProcessNotFound, pid)
	}
	_, ppid, liveComm, liveCmdline, found := parseSingleProcessIdentity(string(psOut))
	if !found {
		return ActionExecResult{}, fmt.Errorf("%w: PID %d 不存在或已退出", ErrProcessNotFound, pid)
	}

	expectedName := ""
	if req.Params != nil {
		expectedName = strings.TrimSpace(req.Params["processName"])
	}
	if err := verifyProcessSignalTarget(pid, ppid, liveComm, liveCmdline, expectedName, destructive, os.Getpid()); err != nil {
		return ActionExecResult{}, err
	}

	killCtx, cancelKill := context.WithTimeout(ctx, 10*time.Second)
	defer cancelKill()
	out, err := e.runner()(killCtx, "", "kill", "-s", sigName, pidStr)
	snippet := truncateOutput(out)
	if err != nil {
		return ActionExecResult{Output: snippet}, fmt.Errorf("%w: kill -s %s %d: %v", ErrCommandFailed, sigName, pid, err)
	}
	return ActionExecResult{
		Output: fmt.Sprintf("已向进程 %s (PID %d) 发送 SIG%s 信号", liveComm, pid, sigName),
	}, nil
}

// ============================================================================
// SSHExecutor: Remote Process & Live Network/Firewall Operations
// ============================================================================

func (e *SSHExecutor) ListHostProcesses(ctx context.Context, hostID string) (protocol.HostProcessListResponse, error) {
	sshTarget, err := e.resolveTarget(ctx, hostID)
	if err != nil {
		return protocol.HostProcessListResponse{}, err
	}
	sudo := sudoPrefix(sshTarget.SSHUser)
	remoteCmd := fmt.Sprintf(
		`ps -eo %s --sort=-pcpu,-rss; printf '\n%s\n'; (%sss -tulnp 2>/dev/null || %sss -tlnp 2>/dev/null || true)`,
		ShellQuote(processInspectCmdFormat),
		processSSSplitSentinel,
		sudo, sudo,
	)

	cmdCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := e.runSSH(cmdCtx, sshTarget, nil, remoteCmd)
	if err != nil {
		return protocol.HostProcessListResponse{}, fmt.Errorf("%w: remote ps failed: %v", ErrCommandFailed, err)
	}

	parts := strings.SplitN(string(out), processSSSplitSentinel, 2)
	rawProcs := probe.ParsePSProcesses(parts[0], maxLiveProcesses)
	var ports []protocol.ProbeListeningPort
	if len(parts) == 2 {
		ports = probe.ParseSSTLNP(parts[1], nil, false)
	}

	return buildProcessListResponse(
		hostID,
		"live",
		rawProcs,
		indexListeningPortsByPID(ports),
		e.now().UTC().Format(time.RFC3339),
		"",
	), nil
}

func (e *SSHExecutor) InspectHostProcess(ctx context.Context, hostID string, pid int) (protocol.HostProcessDetail, error) {
	if pid <= 0 || pid > maxPID {
		return protocol.HostProcessDetail{}, fmt.Errorf("%w: invalid pid %d", ErrInvalidTarget, pid)
	}
	sshTarget, err := e.resolveTarget(ctx, hostID)
	if err != nil {
		return protocol.HostProcessDetail{}, err
	}
	sudo := sudoPrefix(sshTarget.SSHUser)

	// Security invariant: /proc/<pid>/environ is stripped to KEY names ONLY on the
	// remote host via `cut -d= -f1` so secret values never cross the SSH link.
	remoteCmd := fmt.Sprintf(
		`PID=%d; `+
			`printf '===PROC===\n'; ps -p "$PID" -o %s 2>/dev/null || exit 44; `+
			`PPID_VAL=$(ps -p "$PID" -o ppid= 2>/dev/null | tr -d ' '); `+
			`printf '===PARENT===\n'; [ -n "$PPID_VAL" ] && [ "$PPID_VAL" -gt 0 ] 2>/dev/null && ps -p "$PPID_VAL" -o comm= 2>/dev/null || true; `+
			`printf '===CHILDREN===\n'; ps --ppid "$PID" -o pid=,comm=,stat=,pcpu=,rss= --sort=-pcpu 2>/dev/null || true; `+
			`printf '===CWD===\n'; %sreadlink "/proc/$PID/cwd" 2>/dev/null || true; `+
			`printf '\n===EXE===\n'; %sreadlink "/proc/$PID/exe" 2>/dev/null || true; `+
			`printf '\n===CGROUP===\n'; %scat "/proc/$PID/cgroup" 2>/dev/null || true; `+
			`printf '\n===FDS===\n'; %sls -1 "/proc/$PID/fd" 2>/dev/null | wc -l || true; `+
			`printf '===ENVKEYS===\n'; %str '\0' '\n' < "/proc/$PID/environ" 2>/dev/null | cut -d= -f1 | sort -u | head -n %d || true; `+
			`printf '===SS===\n'; (%sss -tulnp 2>/dev/null || %sss -tlnp 2>/dev/null || true)`,
		pid,
		ShellQuote(processInspectCmdFormat),
		sudo, sudo, sudo, sudo, sudo, maxProcessEnvKeys, sudo, sudo,
	)

	cmdCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := e.runSSH(cmdCtx, sshTarget, nil, remoteCmd)
	if err != nil && !strings.Contains(string(out), "===PROC===") {
		return protocol.HostProcessDetail{}, fmt.Errorf("%w: remote inspect pid %d: %v", ErrCommandFailed, pid, err)
	}

	sections := parseLabeledSections(string(out))
	rawProcs := probe.ParsePSProcesses(sections["PROC"], 1)
	if len(rawProcs) == 0 {
		return protocol.HostProcessDetail{}, fmt.Errorf("%w: pid %d", ErrProcessNotFound, pid)
	}

	ports := probe.ParseSSTLNP(sections["SS"], nil, false)
	listResp := buildProcessListResponse(hostID, "live", rawProcs, indexListeningPortsByPID(ports), e.now().UTC().Format(time.RFC3339), "")
	hp := listResp.Processes[0]

	cgroup := truncateString(strings.TrimSpace(sections["CGROUP"]), 512)
	if hp.SystemdUnit == "" && cgroup != "" {
		hp.SystemdUnit = extractSystemdUnitFromCgroup(cgroup)
	}

	var openFDs *int
	if n, err := strconv.Atoi(strings.TrimSpace(sections["FDS"])); err == nil && n >= 0 {
		openFDs = protocol.IntPtr(n)
	}

	children := parseProcessChildren(sections["CHILDREN"])
	if children == nil {
		children = []protocol.HostProcessChild{}
	}

	return protocol.HostProcessDetail{
		HostID:     hostID,
		Process:    hp,
		ParentName: strings.TrimSpace(sections["PARENT"]),
		Cwd:        strings.TrimSpace(sections["CWD"]),
		Exe:        strings.TrimSpace(sections["EXE"]),
		Cgroup:     cgroup,
		OpenFDs:    openFDs,
		EnvKeys:    parseEnvKeyLines(sections["ENVKEYS"]),
		Children:   children,
		FetchedAt:  e.now().UTC().Format(time.RFC3339),
	}, nil
}

func (e *SSHExecutor) ListListeningPortProcesses(ctx context.Context, hostID string) ([]protocol.ProbeListeningPort, error) {
	sshTarget, err := e.resolveTarget(ctx, hostID)
	if err != nil {
		return nil, err
	}
	sudo := sudoPrefix(sshTarget.SSHUser)
	cmdCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := e.runSSH(cmdCtx, sshTarget, nil, fmt.Sprintf("(%sss -tulnp 2>/dev/null || %sss -tlnp)", sudo, sudo))
	if err != nil {
		return nil, fmt.Errorf("%w: remote ss -tulnp failed: %v", ErrCommandFailed, err)
	}
	return probe.ParseSSTLNP(string(out), nil, false), nil
}

func (e *SSHExecutor) ReadLiveNetworkState(ctx context.Context, hostID string) (protocol.NetworkLiveResponse, error) {
	sshTarget, err := e.resolveTarget(ctx, hostID)
	if err != nil {
		return protocol.NetworkLiveResponse{}, err
	}
	sudo := sudoPrefix(sshTarget.SSHUser)
	remoteCmd := fmt.Sprintf(
		`(%sufw status verbose 2>/dev/null || %sufw status 2>/dev/null || true); printf '\n%s\n'; (%sss -tulnp 2>/dev/null || %sss -tlnp 2>/dev/null || true)`,
		sudo, sudo, networkLiveSplitMarker, sudo, sudo,
	)

	cmdCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	out, err := e.runSSH(cmdCtx, sshTarget, nil, remoteCmd)
	if err != nil {
		return protocol.NetworkLiveResponse{}, fmt.Errorf("%w: remote live network query failed: %v", ErrCommandFailed, err)
	}

	parts := strings.SplitN(string(out), networkLiveSplitMarker, 2)
	probeRules, ufwActive, defaultIn, defaultOut := probe.ParseUFWStatusVerbose(parts[0])
	var probePorts []protocol.ProbeListeningPort
	if len(parts) == 2 {
		probePorts = probe.ParseSSTLNP(parts[1], probeRules, ufwActive)
	}

	return protocol.NetworkLiveResponse{
		HostID:          hostID,
		ListeningPorts:  ConvertProbeListeningPorts(hostID, probePorts),
		FirewallRules:   ConvertProbeFirewallRules(hostID, probeRules),
		FirewallActive:  ufwActive,
		DefaultIncoming: defaultIn,
		DefaultOutgoing: defaultOut,
		Source:          "live",
		FetchedAt:       e.now().UTC().Format(time.RFC3339),
	}, nil
}

func (e *SSHExecutor) runRemoteProcessAction(ctx context.Context, sshTarget HostSSHConfigRecord, action string, req protocol.HostActionRequest) (ActionExecResult, error) {
	sigName, destructive, ok := signalForProcessAction(action)
	if !ok {
		return ActionExecResult{}, fmt.Errorf("%w: %q", ErrUnsupportedAction, action)
	}
	rawPID := ""
	if req.Params != nil {
		rawPID = req.Params["pid"]
	}
	if strings.TrimSpace(rawPID) == "" {
		rawPID = req.TargetObjectID
	}
	pid, err := ValidateProcessPID(rawPID, false)
	if err != nil {
		return ActionExecResult{}, err
	}

	sudo := sudoPrefix(sshTarget.SSHUser)
	checkCtx, cancelCheck := context.WithTimeout(ctx, 8*time.Second)
	psOut, psErr := e.runSSH(checkCtx, sshTarget, nil, fmt.Sprintf("ps -p %d -o pid=,ppid=,comm=,args=", pid))
	cancelCheck()
	if psErr != nil {
		return ActionExecResult{}, fmt.Errorf("%w: 远程节点 PID %d 不存在或已退出", ErrProcessNotFound, pid)
	}
	_, ppid, liveComm, liveCmdline, found := parseSingleProcessIdentity(string(psOut))
	if !found {
		return ActionExecResult{}, fmt.Errorf("%w: 远程节点 PID %d 不存在或已退出", ErrProcessNotFound, pid)
	}

	expectedName := ""
	if req.Params != nil {
		expectedName = strings.TrimSpace(req.Params["processName"])
	}
	if err := verifyProcessSignalTarget(pid, ppid, liveComm, liveCmdline, expectedName, destructive, 0); err != nil {
		return ActionExecResult{}, err
	}

	killCtx, cancelKill := context.WithTimeout(ctx, 12*time.Second)
	defer cancelKill()
	out, err := e.runSSH(killCtx, sshTarget, nil, fmt.Sprintf("%skill -s %s %d", sudo, sigName, pid))
	snippet := truncateOutput(out)
	if err != nil {
		return ActionExecResult{Output: snippet}, fmt.Errorf("%w: remote kill -s %s %d: %v", ErrCommandFailed, sigName, pid, err)
	}
	return ActionExecResult{
		Output: fmt.Sprintf("已向远程进程 %s (PID %d) 发送 SIG%s 信号", liveComm, pid, sigName),
	}, nil
}

func parseLabeledSections(raw string) map[string]string {
	sections := make(map[string]string)
	current := ""
	var buf strings.Builder
	flush := func() {
		if current != "" {
			sections[current] = strings.TrimSpace(buf.String())
			buf.Reset()
		}
	}
	scanner := bufio.NewScanner(strings.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "===") && strings.HasSuffix(trimmed, "===") && len(trimmed) > 6 {
			flush()
			current = trimmed[3 : len(trimmed)-3]
			continue
		}
		if current != "" {
			if buf.Len() > 0 {
				buf.WriteByte('\n')
			}
			buf.WriteString(line)
		}
	}
	flush()
	return sections
}
