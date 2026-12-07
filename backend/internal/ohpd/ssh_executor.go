package ohpd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	defaultSSHBinary         = "/usr/bin/ssh"
	sshMissingConfigMessage  = "请先在「主机设置」中配置该主机的 SSH IP/端口并添加主控公钥"
	sshLocalHostTestMessage  = "当前主机为主控机本机，直接本地执行，无需 SSH"
	maxRemoteInstallOutBytes = 16 * 1024
)

var (
	sshHostRe              = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,252}$`)
	sshUserRe              = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9._-]{0,31}$`)
	probeIntervalRe        = regexp.MustCompile(`^\d{1,4}[smh]?$`)
	sshPermDeniedMethodsRe = regexp.MustCompile(`(?i)permission denied\s*\(([^)]+)\)`)
)

// SSHRunner invokes the local ssh binary (never a local shell) with optional stdin bytes.
type SSHRunner func(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error)

func defaultSSHRunner(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	out := newCappedBuffer(maxCapturedCommandBytes)
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	return out.Bytes(), err
}

// ShellQuote wraps s in POSIX single quotes, escaping embedded single quotes safely.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func shellJoin(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = ShellQuote(a)
	}
	return strings.Join(quoted, " ")
}

func sudoPrefix(user string) string {
	if strings.TrimSpace(user) == "root" {
		return ""
	}
	return "sudo -n "
}

// ValidateSSHTarget strictly validates sshHost, sshPort, and sshUser to prevent
// OpenSSH option injection (e.g. "-oProxyCommand=...") or command injection.
func ValidateSSHTarget(host string, port int, user string) error {
	h := strings.TrimSpace(host)
	u := strings.TrimSpace(user)
	if !sshHostRe.MatchString(h) {
		return fmt.Errorf("%w: invalid sshHost %q", ErrInvalidTarget, host)
	}
	if !sshUserRe.MatchString(u) {
		return fmt.Errorf("%w: invalid sshUser %q", ErrInvalidTarget, user)
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("%w: sshPort must be between 1 and 65535", ErrInvalidTarget)
	}
	return nil
}

func validateProbeServerURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("%w: serverUrl is required", ErrInvalidTarget)
	}
	if strings.ContainsAny(s, " \t\r\n'\"") {
		return "", fmt.Errorf("%w: serverUrl contains invalid whitespace or quote characters", ErrInvalidTarget)
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return "", fmt.Errorf("%w: serverUrl must be a valid http:// or https:// URL", ErrInvalidTarget)
	}
	return strings.TrimRight(s, "/"), nil
}

func redactSecret(text, secret string) string {
	if secret == "" || text == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "[REDACTED]")
}

// RouterExecutor routes local host execution to LocalExecutor and all remote hosts
// to SSHExecutor transparently.
type RouterExecutor struct {
	LocalHostID string
	Local       Executor
	Remote      Executor
}

func NewRouterExecutor(localHostID string, local, remote Executor) *RouterExecutor {
	return &RouterExecutor{
		LocalHostID: strings.TrimSpace(localHostID),
		Local:       local,
		Remote:      remote,
	}
}

func (r *RouterExecutor) pick(hostID string) Executor {
	if r.Local != nil && r.LocalHostID != "" && strings.TrimSpace(hostID) == r.LocalHostID {
		return r.Local
	}
	if r.Remote != nil {
		return r.Remote
	}
	return r.Local
}

func (r *RouterExecutor) RunHostAction(ctx context.Context, hostID string, req protocol.HostActionRequest) (ActionExecResult, error) {
	return r.pick(hostID).RunHostAction(ctx, hostID, req)
}

func (r *RouterExecutor) ReadSystemdUnitFile(ctx context.Context, hostID, unit string) (protocol.SystemdUnitFileResponse, error) {
	return r.pick(hostID).ReadSystemdUnitFile(ctx, hostID, unit)
}

func (r *RouterExecutor) WriteSystemdUnitFile(ctx context.Context, hostID, unit string, req protocol.UpdateSystemdUnitFileRequest) (UnitFileWriteResult, error) {
	return r.pick(hostID).WriteSystemdUnitFile(ctx, hostID, unit, req)
}

func (r *RouterExecutor) ReadDockerLogs(ctx context.Context, hostID, container string, tail int) (protocol.DockerLogsResponse, error) {
	return r.pick(hostID).ReadDockerLogs(ctx, hostID, container, tail)
}

func (r *RouterExecutor) InspectDockerContainer(ctx context.Context, hostID, container string) (protocol.DockerInspectSummary, error) {
	return r.pick(hostID).InspectDockerContainer(ctx, hostID, container)
}

func (r *RouterExecutor) ReadComposeFile(ctx context.Context, hostID, project string) (protocol.ComposeFileResponse, error) {
	return r.pick(hostID).ReadComposeFile(ctx, hostID, project)
}

func (r *RouterExecutor) WriteComposeFile(ctx context.Context, hostID, project string, req protocol.UpdateComposeFileRequest) (ComposeFileWriteResult, error) {
	return r.pick(hostID).WriteComposeFile(ctx, hostID, project, req)
}

func (r *RouterExecutor) ListHostProcesses(ctx context.Context, hostID string) (protocol.HostProcessListResponse, error) {
	return r.pick(hostID).ListHostProcesses(ctx, hostID)
}

func (r *RouterExecutor) InspectHostProcess(ctx context.Context, hostID string, pid int) (protocol.HostProcessDetail, error) {
	return r.pick(hostID).InspectHostProcess(ctx, hostID, pid)
}

func (r *RouterExecutor) ListListeningPortProcesses(ctx context.Context, hostID string) ([]protocol.ProbeListeningPort, error) {
	return r.pick(hostID).ListListeningPortProcesses(ctx, hostID)
}

func (r *RouterExecutor) ReadLiveNetworkState(ctx context.Context, hostID string) (protocol.NetworkLiveResponse, error) {
	return r.pick(hostID).ReadLiveNetworkState(ctx, hostID)
}

// SSHExecutor executes strictly validated Docker, systemd, Nginx, and UFW operations
// on remote managed hosts using the master Ed25519 SSH key via /usr/bin/ssh.
type SSHExecutor struct {
	Store              Store
	KeyPath            string
	KnownHostsPath     string
	SSHBinary          string
	Runner             SSHRunner
	AllowedPrefixes    []string
	CertBackupDir      string
	CustomShellTimeout time.Duration
	Now                func() time.Time
}

func NewSSHExecutor(cfg Config, store Store) *SSHExecutor {
	keyPath := strings.TrimSpace(cfg.MasterSSHKeyPath)
	if keyPath == "" {
		keyPath = DefaultMasterSSHKeyPath
	}
	knownHosts := strings.TrimSpace(cfg.MasterSSHKnownHosts)
	if knownHosts == "" {
		knownHosts = DefaultMasterSSHKnownHosts
	}
	return &SSHExecutor{
		Store:          store,
		KeyPath:        keyPath,
		KnownHostsPath: knownHosts,
		SSHBinary:      defaultSSHBinary,
		Runner:         defaultSSHRunner,
		AllowedPrefixes: []string{
			"/etc/systemd/system",
			"/lib/systemd/system",
			"/usr/lib/systemd/system",
		},
		Now: time.Now,
	}
}

func (e *SSHExecutor) runner() SSHRunner {
	if e.Runner != nil {
		return e.Runner
	}
	return defaultSSHRunner
}

func (e *SSHExecutor) sshBin() string {
	if strings.TrimSpace(e.SSHBinary) != "" {
		return e.SSHBinary
	}
	return defaultSSHBinary
}

func (e *SSHExecutor) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *SSHExecutor) allowedPrefixes() []string {
	if len(e.AllowedPrefixes) > 0 {
		return e.AllowedPrefixes
	}
	return []string{"/etc/systemd/system", "/lib/systemd/system", "/usr/lib/systemd/system"}
}

func (e *SSHExecutor) buildSSHArgs(target HostSSHConfigRecord, remoteCmd string) []string {
	return []string{
		"-i", e.KeyPath,
		"-p", strconv.Itoa(target.SSHPort),
		"-o", "BatchMode=yes",
		"-o", "IdentitiesOnly=yes",
		"-o", "ConnectTimeout=8",
		"-o", "ServerAliveInterval=5",
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "UserKnownHostsFile=" + e.KnownHostsPath,
		"--",
		target.SSHUser + "@" + target.SSHHost,
		remoteCmd,
	}
}

func (e *SSHExecutor) runSSH(ctx context.Context, target HostSSHConfigRecord, stdin []byte, remoteCmd string) ([]byte, error) {
	if err := ValidateSSHTarget(target.SSHHost, target.SSHPort, target.SSHUser); err != nil {
		return nil, err
	}
	args := e.buildSSHArgs(target, remoteCmd)
	return e.runner()(ctx, stdin, e.sshBin(), args...)
}

func (e *SSHExecutor) resolveTarget(ctx context.Context, hostID string) (HostSSHConfigRecord, error) {
	rec, err := e.Store.GetHostSSHConfig(ctx, hostID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return HostSSHConfigRecord{}, fmt.Errorf("%w: %s", ErrInvalidTarget, sshMissingConfigMessage)
		}
		return HostSSHConfigRecord{}, fmt.Errorf("load host ssh config: %w", err)
	}
	if strings.TrimSpace(rec.SSHHost) == "" {
		return HostSSHConfigRecord{}, fmt.Errorf("%w: %s", ErrInvalidTarget, sshMissingConfigMessage)
	}
	if rec.SSHPort <= 0 {
		rec.SSHPort = 22
	}
	if strings.TrimSpace(rec.SSHUser) == "" {
		rec.SSHUser = "root"
	}
	if err := ValidateSSHTarget(rec.SSHHost, rec.SSHPort, rec.SSHUser); err != nil {
		return HostSSHConfigRecord{}, err
	}
	return *rec, nil
}

// RunHostAction executes validated Docker, systemd, Nginx, or UFW actions remotely over SSH.
func (e *SSHExecutor) RunHostAction(ctx context.Context, hostID string, req protocol.HostActionRequest) (ActionExecResult, error) {
	action := normalizeActionCode(req.ActionCode)
	if action == "" {
		action = normalizeActionCode(req.Action)
	}
	targetName := strings.TrimSpace(req.TargetObjectID)
	if targetName == "" {
		targetName = strings.TrimSpace(req.TargetLabel)
	}

	sshTarget, err := e.resolveTarget(ctx, hostID)
	if err != nil {
		return ActionExecResult{}, err
	}
	sudo := sudoPrefix(sshTarget.SSHUser)

	switch action {
	case "docker_restart", "docker_start", "docker_stop":
		if err := ValidateDockerContainerName(targetName); err != nil {
			return ActionExecResult{}, err
		}
		sub := strings.TrimPrefix(action, "docker_")
		cmdCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		out, err := e.runSSH(cmdCtx, sshTarget, nil, fmt.Sprintf("%sdocker %s %s", sudo, sub, ShellQuote(targetName)))
		snippet := truncateOutput(out)
		if err != nil {
			return ActionExecResult{Output: snippet}, fmt.Errorf("%w: remote docker %s %s: %v", ErrCommandFailed, sub, targetName, err)
		}
		return ActionExecResult{Output: snippet}, nil

	case "docker_update":
		if err := ValidateDockerContainerName(targetName); err != nil {
			return ActionExecResult{}, err
		}
		return e.runRemoteDockerUpdate(ctx, sshTarget, targetName)

	case "docker_compose_restart":
		if err := ValidateDockerContainerName(targetName); err != nil {
			return ActionExecResult{}, err
		}
		return e.runRemoteDockerComposeAction(ctx, sshTarget, targetName, false)

	case "docker_compose_update":
		if err := ValidateDockerContainerName(targetName); err != nil {
			return ActionExecResult{}, err
		}
		return e.runRemoteDockerComposeAction(ctx, sshTarget, targetName, true)

	case "systemd_restart", "systemd_reload", "systemd_start", "systemd_stop":
		if err := ValidateSystemdUnitName(targetName); err != nil {
			return ActionExecResult{}, err
		}
		if action == "systemd_stop" && targetName == "ohpd.service" {
			return ActionExecResult{}, fmt.Errorf("%w: 为防止控制面失联，禁止通过面板停止 ohpd.service", ErrActionRefused)
		}
		sub := strings.TrimPrefix(action, "systemd_")
		cmdCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		out, err := e.runSSH(cmdCtx, sshTarget, nil, fmt.Sprintf("%ssystemctl %s %s", sudo, sub, ShellQuote(targetName)))
		snippet := truncateOutput(out)
		if err != nil {
			return ActionExecResult{Output: snippet}, fmt.Errorf("%w: remote systemctl %s %s: %v", ErrCommandFailed, sub, targetName, err)
		}
		return ActionExecResult{Output: snippet}, nil

	case "nginx_reload":
		cmdCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		remoteCmd := fmt.Sprintf(
			`NGINX_BIN=$(command -v nginx 2>/dev/null || ([ -x /www/server/nginx/sbin/nginx ] && echo /www/server/nginx/sbin/nginx) || echo nginx); %s"$NGINX_BIN" -t && %s"$NGINX_BIN" -s reload`,
			sudo, sudo,
		)
		out, err := e.runSSH(cmdCtx, sshTarget, nil, remoteCmd)
		snippet := truncateOutput(out)
		if err != nil {
			return ActionExecResult{Output: snippet}, fmt.Errorf("%w: remote nginx reload failed: %v", ErrCommandFailed, err)
		}
		return ActionExecResult{Output: snippet}, nil

	case "ufw_allow", "ufw_deny", "ufw_limit", "ufw_delete", "ufw_reload", "ufw_enable", "ufw_disable":
		spec, err := BuildUFWCommand(action, req.Params, targetName, []int{22})
		if err != nil {
			return ActionExecResult{}, err
		}
		var outputs []string
		for _, preArgs := range spec.PreSteps {
			preCtx, cancelPre := context.WithTimeout(ctx, 18*time.Second)
			preOut, preErr := e.runSSH(preCtx, sshTarget, nil, fmt.Sprintf("%sufw %s", sudo, shellJoin(preArgs)))
			cancelPre()
			if s := truncateOutput(preOut); s != "" {
				outputs = append(outputs, s)
			}
			if preErr != nil {
				return ActionExecResult{Output: truncateString(strings.Join(outputs, "\n"), MaxCommandOutputBytes)},
					fmt.Errorf("%w: remote ufw %s: %v", ErrCommandFailed, strings.Join(preArgs, " "), preErr)
			}
		}
		cmdCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		out, err := e.runSSH(cmdCtx, sshTarget, nil, fmt.Sprintf("%sufw %s", sudo, shellJoin(spec.Args)))
		if s := truncateOutput(out); s != "" {
			outputs = append(outputs, s)
		}
		snippet := truncateString(strings.Join(outputs, "\n"), MaxCommandOutputBytes)
		if err != nil {
			return ActionExecResult{Output: snippet}, fmt.Errorf("%w: remote ufw %s: %v", ErrCommandFailed, strings.Join(spec.Args, " "), err)
		}
		return ActionExecResult{Output: snippet}, nil

	case "process_hup", "process_term", "process_kill":
		return e.runRemoteProcessAction(ctx, sshTarget, action, req)

	default:
		return ActionExecResult{}, fmt.Errorf("%w: %q", ErrUnsupportedAction, action)
	}
}

func (e *SSHExecutor) runRemoteDockerUpdate(ctx context.Context, sshTarget HostSSHConfigRecord, container string) (ActionExecResult, error) {
	sudo := sudoPrefix(sshTarget.SSHUser)
	inspectCtx, cancelInspect := context.WithTimeout(ctx, 15*time.Second)
	defer cancelInspect()

	format := `{{index .Config.Labels "com.docker.compose.project.working_dir"}}` + "\t" +
		`{{index .Config.Labels "com.docker.compose.service"}}` + "\t" +
		`{{.Config.Image}}`
	rawInspect, err := e.runSSH(inspectCtx, sshTarget, nil, fmt.Sprintf("%sdocker inspect --format %s %s", sudo, ShellQuote(format), ShellQuote(container)))
	if err != nil {
		return ActionExecResult{Output: truncateOutput(rawInspect)}, fmt.Errorf("%w: remote docker inspect %s: %v", ErrCommandFailed, container, err)
	}

	parts := strings.Split(strings.TrimRight(string(rawInspect), "\r\n"), "\t")
	var workdir, service, image string
	if len(parts) > 0 {
		workdir = strings.TrimSpace(parts[0])
	}
	if len(parts) > 1 {
		service = strings.TrimSpace(parts[1])
	}
	if len(parts) > 2 {
		image = strings.TrimSpace(parts[2])
	}
	if workdir == "<no value>" {
		workdir = ""
	}
	if service == "<no value>" {
		service = ""
	}

	if workdir != "" && service != "" {
		if err := ValidateDockerContainerName(service); err != nil {
			return ActionExecResult{}, fmt.Errorf("%w: invalid compose service label %q", ErrInvalidTarget, service)
		}
		cleanDir := filepath.Clean(workdir)
		if !filepath.IsAbs(cleanDir) || strings.Contains(workdir, "..") {
			return ActionExecResult{}, fmt.Errorf("%w: invalid compose working_dir %q", ErrInvalidTarget, workdir)
		}

		pullCtx, cancelPull := context.WithTimeout(ctx, 5*time.Minute)
		defer cancelPull()
		pullOut, err := e.runSSH(pullCtx, sshTarget, nil, fmt.Sprintf("cd %s && %sdocker compose pull %s", ShellQuote(cleanDir), sudo, ShellQuote(service)))
		if err != nil {
			return ActionExecResult{Output: truncateOutput(pullOut)}, fmt.Errorf("%w: remote docker compose pull %s: %v", ErrCommandFailed, service, err)
		}

		upCtx, cancelUp := context.WithTimeout(ctx, 2*time.Minute)
		defer cancelUp()
		upOut, err := e.runSSH(upCtx, sshTarget, nil, fmt.Sprintf("cd %s && %sdocker compose up -d %s", ShellQuote(cleanDir), sudo, ShellQuote(service)))
		combined := joinOutputs(
			fmt.Sprintf("docker compose pull %s (in %s)", service, cleanDir), pullOut,
			fmt.Sprintf("docker compose up -d %s", service), upOut,
		)
		if err != nil {
			return ActionExecResult{Output: combined}, fmt.Errorf("%w: remote docker compose up -d %s: %v", ErrCommandFailed, service, err)
		}
		return ActionExecResult{Output: combined}, nil
	}

	if image == "" || !dockerImageRe.MatchString(image) {
		return ActionExecResult{}, fmt.Errorf("%w: unable to determine safe image reference for %q", ErrInvalidTarget, container)
	}
	pullCtx, cancelPull := context.WithTimeout(ctx, 5*time.Minute)
	defer cancelPull()
	pullOut, err := e.runSSH(pullCtx, sshTarget, nil, fmt.Sprintf("%sdocker pull %s", sudo, ShellQuote(image)))
	snippet := truncateOutput(pullOut)
	if err != nil {
		return ActionExecResult{Output: snippet}, fmt.Errorf("%w: remote docker pull %s: %v", ErrCommandFailed, image, err)
	}
	notice := fmt.Sprintf(
		"镜像 %s 已拉取完成。容器 %s 未检测到 Docker Compose 标签，为避免丢失原有启动参数与数据卷挂载，未自动重建容器；请人工核对运行参数后重建。",
		image, container,
	)
	if snippet != "" {
		notice = snippet + "\n\n" + notice
	}
	return ActionExecResult{Output: truncateString(notice, MaxCommandOutputBytes)}, nil
}

func (e *SSHExecutor) resolveRemoteComposeFilePath(ctx context.Context, sshTarget HostSSHConfigRecord, project string) (string, string, error) {
	if err := ValidateDockerContainerName(project); err != nil {
		return "", "", fmt.Errorf("%w: invalid compose project name %q", ErrInvalidTarget, project)
	}
	sudo := sudoPrefix(sshTarget.SSHUser)
	psCtx, cancelPS := context.WithTimeout(ctx, 10*time.Second)
	defer cancelPS()
	rawIDs, err := e.runSSH(psCtx, sshTarget, nil, fmt.Sprintf("%sdocker ps -a --filter %s --format '{{.ID}}'", sudo, ShellQuote("label=com.docker.compose.project="+project)))
	if err != nil {
		return "", "", fmt.Errorf("%w: remote docker ps for compose project %s: %v", ErrCommandFailed, project, err)
	}
	var firstCID string
	for _, line := range strings.Split(string(rawIDs), "\n") {
		if id := strings.TrimSpace(line); id != "" {
			firstCID = id
			break
		}
	}
	if firstCID == "" {
		return "", "", fmt.Errorf("%w: no containers found for compose project %q", ErrComposeFileNotFound, project)
	}

	inspCtx, cancelInsp := context.WithTimeout(ctx, 10*time.Second)
	defer cancelInsp()
	format := `{{index .Config.Labels "com.docker.compose.project.config_files"}}` + "\t" +
		`{{index .Config.Labels "com.docker.compose.project.working_dir"}}`
	rawLabels, err := e.runSSH(inspCtx, sshTarget, nil, fmt.Sprintf("%sdocker inspect --format %s %s", sudo, ShellQuote(format), ShellQuote(firstCID)))
	if err != nil {
		return "", "", fmt.Errorf("%w: remote docker inspect compose labels for %s: %v", ErrCommandFailed, project, err)
	}

	parts := strings.Split(strings.TrimRight(string(rawLabels), "\r\n"), "\t")
	var rawConfigFiles, rawWorkdir string
	if len(parts) > 0 {
		rawConfigFiles = strings.TrimSpace(parts[0])
	}
	if len(parts) > 1 {
		rawWorkdir = strings.TrimSpace(parts[1])
	}
	if rawConfigFiles == "<no value>" {
		rawConfigFiles = ""
	}
	if rawWorkdir == "<no value>" {
		rawWorkdir = ""
	}

	var cleanWorkdir string
	if rawWorkdir != "" {
		if strings.Contains(rawWorkdir, "..") || !filepath.IsAbs(filepath.Clean(rawWorkdir)) {
			return "", "", fmt.Errorf("%w: unsafe compose working_dir %q", ErrInvalidTarget, rawWorkdir)
		}
		cleanWorkdir = filepath.Clean(rawWorkdir)
	}

	var candidates []string
	if rawConfigFiles != "" {
		for _, part := range strings.Split(rawConfigFiles, ",") {
			p := strings.TrimSpace(part)
			if p == "" {
				continue
			}
			if !filepath.IsAbs(p) && cleanWorkdir != "" {
				p = filepath.Join(cleanWorkdir, p)
			}
			candidates = append(candidates, p)
		}
	}
	if cleanWorkdir != "" {
		for _, fallbackName := range []string{"docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml"} {
			candidates = append(candidates, filepath.Join(cleanWorkdir, fallbackName))
		}
	}

	for _, cand := range candidates {
		validPath, valErr := ValidateComposeFilePath(cand)
		if valErr != nil {
			continue
		}
		checkCtx, cancelCheck := context.WithTimeout(ctx, 8*time.Second)
		_, statErr := e.runSSH(checkCtx, sshTarget, nil, fmt.Sprintf("test -f %s", ShellQuote(validPath)))
		cancelCheck()
		if statErr == nil {
			wd := cleanWorkdir
			if wd == "" {
				wd = filepath.Dir(validPath)
			}
			return validPath, wd, nil
		}
	}
	return "", "", fmt.Errorf("%w: compose file for project %q not found on remote host", ErrComposeFileNotFound, project)
}

func (e *SSHExecutor) runRemoteDockerComposeAction(ctx context.Context, sshTarget HostSSHConfigRecord, project string, update bool) (ActionExecResult, error) {
	filePath, workdir, err := e.resolveRemoteComposeFilePath(ctx, sshTarget, project)
	if err != nil {
		return ActionExecResult{}, err
	}
	sudo := sudoPrefix(sshTarget.SSHUser)
	if !update {
		cmdCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		out, err := e.runSSH(cmdCtx, sshTarget, nil, fmt.Sprintf("cd %s && %sdocker compose -f %s restart", ShellQuote(workdir), sudo, ShellQuote(filePath)))
		snippet := truncateOutput(out)
		if err != nil {
			return ActionExecResult{Output: snippet}, fmt.Errorf("%w: remote docker compose restart %s: %v", ErrCommandFailed, project, err)
		}
		return ActionExecResult{Output: snippet}, nil
	}

	pullCtx, cancelPull := context.WithTimeout(ctx, 5*time.Minute)
	defer cancelPull()
	pullOut, err := e.runSSH(pullCtx, sshTarget, nil, fmt.Sprintf("cd %s && %sdocker compose -f %s pull", ShellQuote(workdir), sudo, ShellQuote(filePath)))
	if err != nil {
		return ActionExecResult{Output: truncateOutput(pullOut)}, fmt.Errorf("%w: remote docker compose pull %s: %v", ErrCommandFailed, project, err)
	}

	upCtx, cancelUp := context.WithTimeout(ctx, 2*time.Minute)
	defer cancelUp()
	upOut, err := e.runSSH(upCtx, sshTarget, nil, fmt.Sprintf("cd %s && %sdocker compose -f %s up -d", ShellQuote(workdir), sudo, ShellQuote(filePath)))
	combined := joinOutputs(
		fmt.Sprintf("docker compose -f %s pull", filePath), pullOut,
		fmt.Sprintf("docker compose -f %s up -d", filePath), upOut,
	)
	if err != nil {
		return ActionExecResult{Output: combined}, fmt.Errorf("%w: remote docker compose up -d %s: %v", ErrCommandFailed, project, err)
	}
	return ActionExecResult{Output: combined}, nil
}

func (e *SSHExecutor) ReadDockerLogs(ctx context.Context, hostID, container string, tail int) (protocol.DockerLogsResponse, error) {
	if err := ValidateDockerContainerName(container); err != nil {
		return protocol.DockerLogsResponse{}, err
	}
	if tail <= 0 {
		tail = 100
	}
	if tail > 500 {
		tail = 500
	}
	sshTarget, err := e.resolveTarget(ctx, hostID)
	if err != nil {
		return protocol.DockerLogsResponse{}, err
	}
	sudo := sudoPrefix(sshTarget.SSHUser)
	cmdCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := e.runSSH(cmdCtx, sshTarget, nil, fmt.Sprintf("%sdocker logs --tail %d --timestamps %s", sudo, tail, ShellQuote(container)))
	if err != nil {
		msg := strings.TrimSpace(string(raw))
		if strings.Contains(strings.ToLower(msg), "no such container") {
			return protocol.DockerLogsResponse{}, fmt.Errorf("%w: %s", ErrContainerNotFound, container)
		}
		return protocol.DockerLogsResponse{}, fmt.Errorf("%w: remote docker logs %s: %s (%v)", ErrCommandFailed, container, truncateString(msg, 240), err)
	}
	if len(raw) > MaxDockerLogsBytes {
		raw = raw[len(raw)-MaxDockerLogsBytes:]
		if idx := strings.IndexByte(string(raw), '\n'); idx >= 0 && idx+1 < len(raw) {
			raw = raw[idx+1:]
		}
	}
	lines := make([]string, 0)
	text := strings.TrimRight(string(raw), "\r\n")
	if text != "" {
		for _, line := range strings.Split(text, "\n") {
			lines = append(lines, strings.TrimRight(line, "\r"))
		}
	}
	return protocol.DockerLogsResponse{
		HostID:    hostID,
		Container: container,
		Tail:      tail,
		Lines:     lines,
		FetchedAt: e.now().UTC().Format(time.RFC3339),
	}, nil
}

func (e *SSHExecutor) InspectDockerContainer(ctx context.Context, hostID, container string) (protocol.DockerInspectSummary, error) {
	if err := ValidateDockerContainerName(container); err != nil {
		return protocol.DockerInspectSummary{}, err
	}
	sshTarget, err := e.resolveTarget(ctx, hostID)
	if err != nil {
		return protocol.DockerInspectSummary{}, err
	}
	sudo := sudoPrefix(sshTarget.SSHUser)
	cmdCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := e.runSSH(cmdCtx, sshTarget, nil, fmt.Sprintf("%sdocker inspect %s", sudo, ShellQuote(container)))
	if err != nil {
		msg := strings.TrimSpace(string(raw))
		if strings.Contains(strings.ToLower(msg), "no such object") || strings.Contains(strings.ToLower(msg), "no such container") {
			return protocol.DockerInspectSummary{}, fmt.Errorf("%w: %s", ErrContainerNotFound, container)
		}
		return protocol.DockerInspectSummary{}, fmt.Errorf("%w: remote docker inspect %s: %s (%v)", ErrCommandFailed, container, truncateString(msg, 240), err)
	}
	// Security invariant: parseDockerInspectSummary strips all env VALUES strictly on Go side.
	return parseDockerInspectSummary(hostID, container, raw)
}

func (e *SSHExecutor) ReadComposeFile(ctx context.Context, hostID, project string) (protocol.ComposeFileResponse, error) {
	sshTarget, err := e.resolveTarget(ctx, hostID)
	if err != nil {
		return protocol.ComposeFileResponse{}, err
	}
	filePath, _, err := e.resolveRemoteComposeFilePath(ctx, sshTarget, project)
	if err != nil {
		return protocol.ComposeFileResponse{}, err
	}
	sudo := sudoPrefix(sshTarget.SSHUser)
	cmdCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := e.runSSH(cmdCtx, sshTarget, nil, fmt.Sprintf("%shead -c %d %s", sudo, MaxComposeFileBytes+1, ShellQuote(filePath)))
	if err != nil {
		return protocol.ComposeFileResponse{}, fmt.Errorf("%w: read remote compose file %s: %v", ErrCommandFailed, filePath, err)
	}
	if len(raw) > MaxComposeFileBytes {
		return protocol.ComposeFileResponse{}, fmt.Errorf("%w: compose file exceeds 256KB limit", ErrInvalidTarget)
	}
	return protocol.ComposeFileResponse{
		HostID:    hostID,
		Project:   project,
		Path:      filePath,
		Content:   string(raw),
		Editable:  true,
		BackupDir: DefaultComposeBackupDir,
	}, nil
}

func (e *SSHExecutor) WriteComposeFile(ctx context.Context, hostID, project string, req protocol.UpdateComposeFileRequest) (ComposeFileWriteResult, error) {
	if err := ValidateDockerContainerName(project); err != nil {
		return ComposeFileWriteResult{}, fmt.Errorf("%w: invalid compose project name %q", ErrInvalidTarget, project)
	}
	if strings.TrimSpace(req.Content) == "" {
		return ComposeFileWriteResult{}, fmt.Errorf("%w: compose file content must not be empty", ErrInvalidTarget)
	}
	if len(req.Content) > MaxComposeFileBytes {
		return ComposeFileWriteResult{}, fmt.Errorf("%w: compose file content exceeds 256KB limit", ErrInvalidTarget)
	}

	sshTarget, err := e.resolveTarget(ctx, hostID)
	if err != nil {
		return ComposeFileWriteResult{}, err
	}
	filePath, workdir, err := e.resolveRemoteComposeFilePath(ctx, sshTarget, project)
	if err != nil {
		return ComposeFileWriteResult{}, err
	}

	sudo := sudoPrefix(sshTarget.SSHUser)
	stamp := e.now().UTC().Format("20060102-150405")
	backupPath := filepath.Join(DefaultComposeBackupDir, fmt.Sprintf("%s.%s.yml.bak", project, stamp))
	tmpPath := filePath + ".ohpd-tmp-" + stamp

	// 1. Backup existing file + atomic write via stdin.
	writeCmd := fmt.Sprintf(
		"%smkdir -p %s && %scp -p %s %s && %stee %s >/dev/null && %smv -f %s %s",
		sudo, ShellQuote(DefaultComposeBackupDir),
		sudo, ShellQuote(filePath), ShellQuote(backupPath),
		sudo, ShellQuote(tmpPath),
		sudo, ShellQuote(tmpPath), ShellQuote(filePath),
	)
	writeCtx, cancelWrite := context.WithTimeout(ctx, 20*time.Second)
	writeOut, writeErr := e.runSSH(writeCtx, sshTarget, []byte(req.Content), writeCmd)
	cancelWrite()
	if writeErr != nil {
		return ComposeFileWriteResult{
			Path:       filePath,
			BackupPath: backupPath,
			Output:     truncateOutput(writeOut),
		}, fmt.Errorf("%w: remote write compose file %s failed: %v", ErrCommandFailed, filePath, writeErr)
	}

	// 2. Validate YAML syntax via `docker compose -f <path> config -q`; auto-rollback on error!
	valCtx, cancelVal := context.WithTimeout(ctx, 25*time.Second)
	valOut, valErr := e.runSSH(valCtx, sshTarget, nil, fmt.Sprintf("cd %s && %sdocker compose -f %s config -q", ShellQuote(workdir), sudo, ShellQuote(filePath)))
	cancelVal()
	if valErr != nil {
		rbCtx, cancelRB := context.WithTimeout(context.Background(), 15*time.Second)
		_, _ = e.runSSH(rbCtx, sshTarget, nil, fmt.Sprintf("%scp -p %s %s", sudo, ShellQuote(backupPath), ShellQuote(filePath)))
		cancelRB()
		return ComposeFileWriteResult{
			Path:       filePath,
			BackupPath: backupPath,
			Output:     truncateOutput(valOut) + "\n已自动回滚至原 Compose 文件",
		}, fmt.Errorf("%w: remote docker compose config validation failed (rolled back): %v", ErrCommandFailed, valErr)
	}

	var applied bool
	var outputs []string
	if req.ApplyUp {
		upCtx, cancelUp := context.WithTimeout(ctx, 2*time.Minute)
		upOut, upErr := e.runSSH(upCtx, sshTarget, nil, fmt.Sprintf("cd %s && %sdocker compose -f %s up -d", ShellQuote(workdir), sudo, ShellQuote(filePath)))
		cancelUp()
		if s := truncateOutput(upOut); s != "" {
			outputs = append(outputs, s)
		}
		if upErr != nil {
			return ComposeFileWriteResult{
				Path:       filePath,
				BackupPath: backupPath,
				Applied:    false,
				Output:     truncateString(strings.Join(outputs, "\n"), MaxCommandOutputBytes),
			}, fmt.Errorf("%w: remote docker compose up -d failed: %v", ErrCommandFailed, upErr)
		}
		applied = true
	}

	return ComposeFileWriteResult{
		Path:       filePath,
		BackupPath: backupPath,
		Applied:    applied,
		Output:     truncateString(strings.Join(outputs, "\n"), MaxCommandOutputBytes),
	}, nil
}

func (e *SSHExecutor) resolveRemoteSystemdPath(ctx context.Context, sshTarget HostSSHConfigRecord, unit string) (string, error) {
	if err := ValidateSystemdUnitName(unit); err != nil {
		return "", err
	}
	sudo := sudoPrefix(sshTarget.SSHUser)
	cmdCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	out, err := e.runSSH(cmdCtx, sshTarget, nil, fmt.Sprintf("%ssystemctl show -p FragmentPath --value %s", sudo, ShellQuote(unit)))
	if err != nil {
		return "", fmt.Errorf("%w: remote systemctl show %s: %v", ErrCommandFailed, unit, err)
	}
	rawPath := strings.TrimSpace(string(out))
	if rawPath == "" {
		return "", fmt.Errorf("%w: unit %s has no FragmentPath", ErrUnitFileNotFound, unit)
	}
	return ValidateSystemdUnitPath(rawPath, e.allowedPrefixes())
}

func (e *SSHExecutor) ReadSystemdUnitFile(ctx context.Context, hostID, unit string) (protocol.SystemdUnitFileResponse, error) {
	sshTarget, err := e.resolveTarget(ctx, hostID)
	if err != nil {
		return protocol.SystemdUnitFileResponse{}, err
	}
	resolvedPath, err := e.resolveRemoteSystemdPath(ctx, sshTarget, unit)
	if err != nil {
		return protocol.SystemdUnitFileResponse{}, err
	}
	sudo := sudoPrefix(sshTarget.SSHUser)
	cmdCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	raw, err := e.runSSH(cmdCtx, sshTarget, nil, fmt.Sprintf("%shead -c %d %s", sudo, MaxSystemdUnitFileBytes+1, ShellQuote(resolvedPath)))
	if err != nil {
		return protocol.SystemdUnitFileResponse{}, fmt.Errorf("%w: read remote unit file %s: %v", ErrCommandFailed, resolvedPath, err)
	}
	if len(raw) > MaxSystemdUnitFileBytes {
		return protocol.SystemdUnitFileResponse{}, fmt.Errorf("%w: unit file exceeds 256KB limit", ErrInvalidTarget)
	}
	return protocol.SystemdUnitFileResponse{
		HostID:    hostID,
		Unit:      unit,
		Path:      resolvedPath,
		Content:   string(raw),
		Editable:  true,
		BackupDir: DefaultSystemdBackupDir,
	}, nil
}

func (e *SSHExecutor) WriteSystemdUnitFile(ctx context.Context, hostID, unit string, req protocol.UpdateSystemdUnitFileRequest) (UnitFileWriteResult, error) {
	if err := ValidateSystemdUnitName(unit); err != nil {
		return UnitFileWriteResult{}, err
	}
	if strings.TrimSpace(req.Content) == "" {
		return UnitFileWriteResult{}, fmt.Errorf("%w: unit file content must not be empty", ErrInvalidTarget)
	}
	if len(req.Content) > MaxSystemdUnitFileBytes {
		return UnitFileWriteResult{}, fmt.Errorf("%w: unit file content exceeds 256KB limit", ErrInvalidTarget)
	}

	sshTarget, err := e.resolveTarget(ctx, hostID)
	if err != nil {
		return UnitFileWriteResult{}, err
	}
	resolvedPath, err := e.resolveRemoteSystemdPath(ctx, sshTarget, unit)
	if err != nil {
		return UnitFileWriteResult{}, err
	}

	targetPath := resolvedPath
	backupSource := resolvedPath
	hadOriginal := true
	if !strings.HasPrefix(resolvedPath, DefaultEtcSystemdDir+"/") {
		targetPath = filepath.Join(DefaultEtcSystemdDir, unit)
		hadOriginal = false
	}
	if _, err := ValidateSystemdUnitPath(targetPath, e.allowedPrefixes()); err != nil {
		return UnitFileWriteResult{}, err
	}

	sudo := sudoPrefix(sshTarget.SSHUser)
	stamp := e.now().UTC().Format("20060102-150405")
	backupPath := filepath.Join(DefaultSystemdBackupDir, fmt.Sprintf("%s.%s.bak", unit, stamp))
	tmpPath := targetPath + ".ohpd-tmp-" + stamp

	writeCmd := fmt.Sprintf(
		"%smkdir -p %s && %scp -p %s %s && %stee %s >/dev/null && %schmod 0644 %s && %smv -f %s %s",
		sudo, ShellQuote(DefaultSystemdBackupDir),
		sudo, ShellQuote(backupSource), ShellQuote(backupPath),
		sudo, ShellQuote(tmpPath),
		sudo, ShellQuote(tmpPath),
		sudo, ShellQuote(tmpPath), ShellQuote(targetPath),
	)
	writeCtx, cancelWrite := context.WithTimeout(ctx, 20*time.Second)
	writeOut, writeErr := e.runSSH(writeCtx, sshTarget, []byte(req.Content), writeCmd)
	cancelWrite()
	if writeErr != nil {
		return UnitFileWriteResult{
			Path:       targetPath,
			BackupPath: backupPath,
			Output:     truncateOutput(writeOut),
		}, fmt.Errorf("%w: remote write unit file %s failed: %v", ErrCommandFailed, targetPath, writeErr)
	}

	rollback := func() string {
		rbCtx, cancelRB := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancelRB()
		if hadOriginal {
			_, _ = e.runSSH(rbCtx, sshTarget, nil, fmt.Sprintf("%scp -p %s %s && %ssystemctl daemon-reload", sudo, ShellQuote(backupPath), ShellQuote(targetPath), sudo))
		} else {
			_, _ = e.runSSH(rbCtx, sshTarget, nil, fmt.Sprintf("%srm -f %s && %ssystemctl daemon-reload", sudo, ShellQuote(targetPath), sudo))
		}
		return "已自动回滚至原启动文件"
	}

	var (
		reloaded  bool
		restarted bool
		outputs   []string
	)
	if req.DaemonReload {
		reloadCtx, cancelReload := context.WithTimeout(ctx, 20*time.Second)
		out, err := e.runSSH(reloadCtx, sshTarget, nil, sudo+"systemctl daemon-reload")
		cancelReload()
		if s := truncateOutput(out); s != "" {
			outputs = append(outputs, "systemctl daemon-reload:\n"+s)
		}
		if err != nil {
			rbNote := rollback()
			outputs = append(outputs, rbNote)
			return UnitFileWriteResult{
				Path:       targetPath,
				BackupPath: backupPath,
				Output:     truncateString(strings.Join(outputs, "\n"), MaxCommandOutputBytes),
			}, fmt.Errorf("%w: remote systemctl daemon-reload failed (%s): %v", ErrCommandFailed, rbNote, err)
		}
		reloaded = true
	}

	if req.RestartUnit {
		if unit == "ohpd.service" {
			outputs = append(outputs, "已保存并重载配置；为避免中断控制面连接，已跳过自动重启 ohpd.service。")
		} else {
			restartCtx, cancelRestart := context.WithTimeout(ctx, 45*time.Second)
			out, err := e.runSSH(restartCtx, sshTarget, nil, fmt.Sprintf("%ssystemctl restart %s", sudo, ShellQuote(unit)))
			cancelRestart()
			if s := truncateOutput(out); s != "" {
				outputs = append(outputs, fmt.Sprintf("systemctl restart %s:\n%s", unit, s))
			}
			if err != nil {
				return UnitFileWriteResult{
					Path:       targetPath,
					BackupPath: backupPath,
					Reloaded:   reloaded,
					Restarted:  false,
					Output:     truncateString(strings.Join(outputs, "\n"), MaxCommandOutputBytes),
				}, fmt.Errorf("%w: remote systemctl restart %s failed: %v", ErrCommandFailed, unit, err)
			}
			restarted = true
		}
	}

	return UnitFileWriteResult{
		Path:       targetPath,
		BackupPath: backupPath,
		Reloaded:   reloaded,
		Restarted:  restarted,
		Output:     truncateString(strings.Join(outputs, "\n"), MaxCommandOutputBytes),
	}, nil
}

// ============================================================================
// HTTP Handlers: SSH Connectivity Test & One-Click Remote Probe Install
// ============================================================================

func (s *Server) isLocalHost(hostID string) bool {
	if s.cfg.DisableLocalExec {
		return false
	}
	localID := strings.TrimSpace(s.cfg.LocalHostID)
	if localID == "" || IsLocalHostDisabled(localID) {
		return false
	}
	return strings.TrimSpace(hostID) == localID
}

func cleanSSHTestError(rawErr string) string {
	normalized := strings.ReplaceAll(rawErr, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "warning: permanently added ") && strings.Contains(lower, "to the list of known hosts") {
			continue
		}
		kept = append(kept, trimmed)
	}
	cleaned := strings.Join(kept, " | ")
	if cleaned == "" {
		cleaned = strings.TrimSpace(rawErr)
	}
	return truncateString(cleaned, 300)
}

// formatSSHTestFailureMessage strips harmless OpenSSH known_hosts auto-add noise
// and turns raw ssh stderr into actionable Chinese diagnostics.
func formatSSHTestFailureMessage(rawErr string) string {
	cleanErr := cleanSSHTestError(rawErr)
	if cleanErr == "" {
		return "SSH 连通失败：未知错误"
	}
	lower := strings.ToLower(cleanErr)

	if m := sshPermDeniedMethodsRe.FindStringSubmatch(cleanErr); len(m) >= 2 {
		methods := strings.ToLower(m[1])
		if !strings.Contains(methods, "publickey") {
			return fmt.Sprintf("SSH 连通失败：目标机 SSH 服务端未开启公钥认证（仅允许密码登录），请在目标机执行 sshd -T | grep -E 'pubkeyauthentication|permitrootlogin' 检查，开启 PubkeyAuthentication yes 并重载 sshd 后重试。（原始信息：%s）", cleanErr)
		}
		return fmt.Sprintf("SSH 连通失败：目标机未接受主控公钥；请确认主控公钥已写入目标用户的 ~/.ssh/authorized_keys（目录 700 / 文件 600），或使用带 --ssh-pubkey 的探针命令一键写入。（原始信息：%s）", cleanErr)
	}

	if strings.Contains(lower, "remote host identification has changed") {
		return fmt.Sprintf("SSH 连通失败：目标主机 SSH 指纹已变更（可能重装过系统），请先清理主控 known_hosts 中的旧指纹后重试。（原始信息：%s）", cleanErr)
	}

	if strings.Contains(lower, "connection refused") ||
		strings.Contains(lower, "connection timed out") ||
		strings.Contains(lower, "operation timed out") ||
		strings.Contains(lower, "no route to host") {
		return fmt.Sprintf("SSH 连通失败：无法连接到目标主机的 SSH 端口，请检查 SSH 地址、端口、安全组/防火墙放行规则及目标机 sshd 服务状态。（原始信息：%s）", cleanErr)
	}

	return fmt.Sprintf("SSH 连通失败：%s", cleanErr)
}

func (s *Server) handleTestHostSSH(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("id"))
	if hostID == "" {
		writeError(w, http.StatusBadRequest, "host id is required")
		return
	}

	now := s.now().UTC()
	host, err := s.store.GetHost(r.Context(), hostID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	// Master host uses local direct execution (no SSH required).
	if s.isLocalHost(hostID) {
		writeJSON(w, http.StatusOK, protocol.TestHostSSHResponse{
			OK:             true,
			HostID:         hostID,
			SSHTarget:      "local",
			RemoteHostname: host.Hostname,
			RemoteOS:       host.OS,
			RemoteArch:     runtime.GOARCH,
			LatencyMs:      0,
			Message:        sshLocalHostTestMessage,
			TestedAt:       now.Format(time.RFC3339),
		})
		return
	}

	var req protocol.TestHostSSHRequest
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
	}

	existing, err := s.store.GetHostSSHConfig(r.Context(), hostID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host ssh config failed: %v", err))
		return
	}

	sshHost := strings.TrimSpace(req.SSHHost)
	if sshHost == "" && existing != nil {
		sshHost = strings.TrimSpace(existing.SSHHost)
	}
	if sshHost == "" {
		sshHost = strings.TrimSpace(host.IP)
	}
	sshPort := req.SSHPort
	if sshPort == 0 && existing != nil && existing.SSHPort > 0 {
		sshPort = existing.SSHPort
	}
	if sshPort == 0 {
		sshPort = 22
	}
	sshUser := strings.TrimSpace(req.SSHUser)
	if sshUser == "" && existing != nil && strings.TrimSpace(existing.SSHUser) != "" {
		sshUser = strings.TrimSpace(existing.SSHUser)
	}
	if sshUser == "" {
		sshUser = "root"
	}

	if err := ValidateSSHTarget(sshHost, sshPort, sshUser); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	target := HostSSHConfigRecord{
		HostID:  hostID,
		SSHHost: sshHost,
		SSHPort: sshPort,
		SSHUser: sshUser,
	}
	targetStr := fmt.Sprintf("%s@%s:%d", sshUser, sshHost, sshPort)

	infoCmd := `hostname; uname -m; . /etc/os-release 2>/dev/null && printf '%s\n' "$PRETTY_NAME" || uname -sr`
	start := time.Now()
	testCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	out, callErr := s.sshExec.runSSH(testCtx, target, nil, infoCmd)
	cancel()
	latencyMs := time.Since(start).Milliseconds()
	testedAt := s.now().UTC()

	if callErr != nil {
		errText := strings.TrimSpace(string(out))
		if errText == "" {
			errText = callErr.Error()
		}
		cleanErr := cleanSSHTestError(errText)
		diagMsg := formatSSHTestFailureMessage(errText)
		_ = s.store.UpdateHostSSHTestResult(r.Context(), hostID, sshHost, sshPort, sshUser, "error", cleanErr, false, testedAt)
		_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       testedAt,
			Actor:           "admin",
			HostID:          hostID,
			TargetType:      "host",
			TargetLabel:     targetStr,
			Action:          "ssh_test",
			Result:          protocol.AuditResultFailed,
			Detail:          fmt.Sprintf("主控 SSH 连通测试失败（%s）：%s", targetStr, cleanErr),
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusOK, protocol.TestHostSSHResponse{
			OK:        false,
			HostID:    hostID,
			SSHTarget: targetStr,
			LatencyMs: latencyMs,
			Message:   diagMsg,
			TestedAt:  testedAt.Format(time.RFC3339),
		})
		return
	}

	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	var remoteHostname, remoteArch, remoteOS string
	if len(lines) > 0 {
		remoteHostname = strings.TrimSpace(lines[0])
	}
	if len(lines) > 1 {
		remoteArch = strings.TrimSpace(lines[1])
	}
	if len(lines) > 2 {
		remoteOS = strings.TrimSpace(lines[2])
	}

	_ = s.store.UpdateHostSSHTestResult(r.Context(), hostID, sshHost, sshPort, sshUser, "ok", "", true, testedAt)
	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       testedAt,
		Actor:           "admin",
		HostID:          hostID,
		TargetType:      "host",
		TargetLabel:     targetStr,
		Action:          "ssh_test",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("主控 SSH 连通测试通过（%s，hostname=%s，arch=%s，%dms）。", targetStr, remoteHostname, remoteArch, latencyMs),
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusOK, protocol.TestHostSSHResponse{
		OK:             true,
		HostID:         hostID,
		SSHTarget:      targetStr,
		RemoteHostname: remoteHostname,
		RemoteOS:       remoteOS,
		RemoteArch:     remoteArch,
		LatencyMs:      latencyMs,
		Message:        fmt.Sprintf("SSH 连通正常（%s · %s · %dms）", remoteHostname, remoteArch, latencyMs),
		TestedAt:       testedAt.Format(time.RFC3339),
	})
}

func (s *Server) handleRemoteInstallProbe(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("id"))
	if hostID == "" {
		writeError(w, http.StatusBadRequest, "host id is required")
		return
	}

	now := s.now().UTC()
	host, err := s.store.GetHost(r.Context(), hostID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	var req protocol.RemoteInstallProbeRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}

	if !req.ViaConfirmation {
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          hostID,
			TargetType:      "host",
			TargetLabel:     fmt.Sprintf("%s (%s)", host.Name, hostID),
			Action:          "probe_remote_install",
			Result:          protocol.AuditResultBlocked,
			Detail:          "执行「SSH 远程安装探针」前需要完成二次确认，本次操作已取消。",
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":       false,
			"error":    "viaConfirmation=true is required for remote probe installation",
			"auditLog": auditEntry,
		})
		return
	}

	if s.isLocalHost(hostID) {
		writeError(w, http.StatusBadRequest, "主控本机无需通过 SSH 远程安装探针")
		return
	}

	// NOTE: Intentionally permitted even when host.ProbeStatus == 'disconnected',
	// because brand-new remote hosts start disconnected until the probe is installed!
	target, err := s.sshExec.resolveTarget(r.Context(), hostID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	rawServerURL := strings.TrimSpace(req.ServerURL)
	if rawServerURL == "" {
		rawServerURL = s.effectiveProbeServerURL()
	}
	serverURL, err := validateProbeServerURL(rawServerURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	interval := strings.TrimSpace(req.Interval)
	if interval == "" {
		interval = "15s"
	}
	if !probeIntervalRe.MatchString(interval) {
		writeError(w, http.StatusBadRequest, "invalid probe interval format (expected e.g. 15s)")
		return
	}

	scriptPath := strings.TrimSpace(s.cfg.InstallScriptPath)
	if scriptPath == "" {
		scriptPath = DefaultInstallScriptPath
	}
	scriptBytes, err := os.ReadFile(scriptPath)
	if err != nil && errors.Is(err, os.ErrNotExist) && scriptPath == DefaultInstallScriptPath {
		scriptBytes, err = os.ReadFile("deploy/install-probe.sh")
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load deploy/install-probe.sh")
		return
	}

	cred, err := GenerateCredential(hostID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate probe credential")
		return
	}
	if _, err := s.store.RotateHostCredential(r.Context(), hostID, "SSH 远程安装自动签发", true, cred, actor, now); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("rotate probe credential failed: %v", err))
		return
	}

	installFlags := fmt.Sprintf(
		"--server %s --host-id %s --cred-id %s --token %s --interval %s",
		ShellQuote(serverURL),
		ShellQuote(hostID),
		ShellQuote(cred.CredentialID),
		ShellQuote(cred.Token),
		ShellQuote(interval),
	)
	if req.NoDockerRo {
		installFlags += " --no-docker-ro"
	}
	// Write stdin to a temporary script file and execute with </dev/null so child
	// commands (e.g. systemctl) can never consume FD 0 and truncate the script.
	remoteCmd := fmt.Sprintf(
		`tmp=$(mktemp /tmp/ohp-install.XXXXXX.sh) && trap 'rm -f "$tmp"' EXIT && cat > "$tmp" && chmod 700 "$tmp" && %sbash "$tmp" %s </dev/null`,
		sudoPrefix(target.SSHUser),
		installFlags,
	)

	installCtx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	rawOut, runErr := s.sshExec.runSSH(installCtx, target, scriptBytes, remoteCmd)
	cancel()

	// SECURITY CRITICAL: scrub any occurrence of cred.Token before returning or logging.
	safeOut := truncateString(redactSecret(strings.TrimSpace(string(rawOut)), cred.Token), maxRemoteInstallOutBytes)
	finishedAt := s.now().UTC()
	targetLabel := fmt.Sprintf("%s (%s@%s:%d)", host.Name, target.SSHUser, target.SSHHost, target.SSHPort)

	if runErr != nil {
		safeErr := redactSecret(runErr.Error(), cred.Token)
		msg := fmt.Sprintf("SSH 远程安装探针失败（%s）：%s", targetLabel, safeErr)
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       finishedAt,
			Actor:           actor,
			HostID:          hostID,
			TargetType:      "host",
			TargetLabel:     targetLabel,
			Action:          "probe_remote_install",
			Result:          protocol.AuditResultFailed,
			Detail:          fmt.Sprintf("通过 SSH 向 %s 安装只读探针失败（cred=%s，server=%s）：%s", targetLabel, cred.CredentialID, serverURL, truncateString(safeErr, 240)),
			ViaConfirmation: true,
		})
		writeJSON(w, http.StatusOK, protocol.RemoteInstallProbeResponse{
			OK:           false,
			HostID:       hostID,
			CredentialID: cred.CredentialID,
			ServerURL:    serverURL,
			Message:      msg,
			Output:       safeOut,
			AuditLog:     auditEntry,
		})
		return
	}

	msg := fmt.Sprintf("已通过 SSH 在 %s 上完成只读探针安装与启动（凭据 %s，上报地址 %s）。", targetLabel, cred.CredentialID, serverURL)
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       finishedAt,
		Actor:           actor,
		HostID:          hostID,
		TargetType:      "host",
		TargetLabel:     targetLabel,
		Action:          "probe_remote_install",
		Result:          protocol.AuditResultSuccess,
		Detail:          msg,
		ViaConfirmation: true,
	})

	writeJSON(w, http.StatusOK, protocol.RemoteInstallProbeResponse{
		OK:           true,
		HostID:       hostID,
		CredentialID: cred.CredentialID,
		ServerURL:    serverURL,
		Message:      msg,
		Output:       safeOut,
		AuditLog:     auditEntry,
	})
}
