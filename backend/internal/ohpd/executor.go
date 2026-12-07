package ohpd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	DefaultSystemdBackupDir = "/var/lib/ohp/backups/systemd"
	DefaultComposeBackupDir = "/var/lib/ohp/backups/compose"
	DefaultEtcSystemdDir    = "/etc/systemd/system"
	MaxSystemdUnitFileBytes = 256 * 1024 // 256 KiB
	MaxComposeFileBytes     = 256 * 1024 // 256 KiB
	MaxDockerLogsBytes      = 256 * 1024 // 256 KiB
	MaxCommandOutputBytes   = 8 * 1024   // 8 KiB
	maxCapturedCommandBytes = 256 * 1024 // hard cap preventing child output OOM
)

type cappedBuffer struct {
	mu        sync.Mutex
	limit     int
	buf       bytes.Buffer
	truncated bool
}

func newCappedBuffer(limit int) *cappedBuffer {
	if limit <= 0 {
		limit = maxCapturedCommandBytes
	}
	return &cappedBuffer{limit: limit}
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			_, _ = b.buf.Write(p)
		} else {
			_, _ = b.buf.Write(p[:rem])
			b.truncated = true
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	// Always report full write so child processes never block or get SIGPIPE from buffer capping.
	return len(p), nil
}

func (b *cappedBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := append([]byte(nil), b.buf.Bytes()...)
	if b.truncated {
		out = append(out, []byte("\n... [output truncated]")...)
	}
	return out
}

// sanitizeLocalShellEnv constructs a minimal safe environment for local custom
// shell hooks, strictly excluding all OHP_* control-plane secrets and database
// credentials from os.Environ().
func sanitizeLocalShellEnv(base []string) []string {
	allowed := map[string]bool{
		"PATH":    true,
		"HOME":    true,
		"USER":    true,
		"LOGNAME": true,
		"SHELL":   true,
		"LANG":    true,
		"LC_ALL":  true,
		"LC_CTYPE": true,
		"TERM":    true,
		"TZ":      true,
		"TMPDIR":  true,
	}
	out := make([]string, 0, len(allowed))
	hasPath := false
	for _, entry := range base {
		k, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(strings.TrimSpace(k))
		if strings.HasPrefix(upper, "OHP_") || !allowed[upper] {
			continue
		}
		if upper == "PATH" {
			hasPath = true
		}
		out = append(out, entry)
	}
	if !hasPath {
		out = append(out, "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	}
	return out
}

// runLocalCustomShell runs a local post-reload custom shell command with:
//   - sanitized environment (ZERO OHP_* / DB secrets inherited from ohpd),
//   - dedicated process group (Setpgid) + negative-PGID kill on cancel/timeout + WaitDelay,
//   - bounded stdout/stderr capture (cappedBuffer) to prevent OOM.
func runLocalCustomShell(ctx context.Context, command string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Env = sanitizeLocalShellEnv(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 3 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process != nil && cmd.Process.Pid > 0 {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			return cmd.Process.Kill()
		}
		return nil
	}
	out := newCappedBuffer(maxCapturedCommandBytes)
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	return out.Bytes(), err
}

var (
	ErrInvalidTarget          = errors.New("invalid target or parameter")
	ErrActionRefused          = errors.New("action refused by safety guardrail")
	ErrUnsupportedAction      = errors.New("unsupported action code")
	ErrUnitFileNotFound       = errors.New("systemd unit file not found")
	ErrContainerNotFound      = errors.New("docker container not found")
	ErrComposeFileNotFound    = errors.New("docker compose file not found")
	ErrCommandFailed          = errors.New("command execution failed")

	dockerNameRe  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	systemdUnitRe = regexp.MustCompile(`^[a-zA-Z0-9@._:-]+\.(service|timer|socket)$`)
	dockerImageRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/@-]{0,255}$`)
)

// ActionExecResult captures sanitized output from executing a host action.
type ActionExecResult struct {
	Output     string
	BackupPath string
}

// UnitFileWriteResult captures the outcome of writing a systemd unit file.
type UnitFileWriteResult struct {
	Path       string
	BackupPath string
	Reloaded   bool
	Restarted  bool
	Output     string
}

// ComposeFileWriteResult captures the outcome of validating and writing a Compose file.
type ComposeFileWriteResult struct {
	Path       string
	BackupPath string
	Applied    bool
	Output     string
}

// Executor abstracts host-side control-plane operations so LocalExecutor can be
// used for the main host today and SSHExecutor can plug in cleanly for remote
// managed hosts without changing HTTP or audit semantics.
type Executor interface {
	RunHostAction(ctx context.Context, hostID string, req protocol.HostActionRequest) (ActionExecResult, error)
	ReadSystemdUnitFile(ctx context.Context, hostID, unit string) (protocol.SystemdUnitFileResponse, error)
	WriteSystemdUnitFile(ctx context.Context, hostID, unit string, req protocol.UpdateSystemdUnitFileRequest) (UnitFileWriteResult, error)
	ReadDockerLogs(ctx context.Context, hostID, container string, tail int) (protocol.DockerLogsResponse, error)
	InspectDockerContainer(ctx context.Context, hostID, container string) (protocol.DockerInspectSummary, error)
	ReadComposeFile(ctx context.Context, hostID, project string) (protocol.ComposeFileResponse, error)
	WriteComposeFile(ctx context.Context, hostID, project string, req protocol.UpdateComposeFileRequest) (ComposeFileWriteResult, error)
	ListHostProcesses(ctx context.Context, hostID string) (protocol.HostProcessListResponse, error)
	InspectHostProcess(ctx context.Context, hostID string, pid int) (protocol.HostProcessDetail, error)
	ListListeningPortProcesses(ctx context.Context, hostID string) ([]protocol.ProbeListeningPort, error)
	ReadLiveNetworkState(ctx context.Context, hostID string) (protocol.NetworkLiveResponse, error)
}

// CommandRunner executes a single binary directly with explicit argv (never a shell).
type CommandRunner func(ctx context.Context, dir string, name string, args ...string) ([]byte, error)

// LocalExecutor executes strictly validated operations on the local main host
// using direct exec.CommandContext calls (zero shell interpolation).
type LocalExecutor struct {
	Runner             CommandRunner
	EtcSystemdDir      string
	AllowedPrefixes    []string
	BackupDir          string
	ComposeBackupDir   string
	CertBackupDir      string
	CustomShellTimeout time.Duration
	NginxBinary        string
	Now                func() time.Time
}

// NewLocalExecutor constructs a LocalExecutor with production host defaults.
func NewLocalExecutor() *LocalExecutor {
	return &LocalExecutor{
		Runner:        defaultCommandRunner,
		EtcSystemdDir: DefaultEtcSystemdDir,
		AllowedPrefixes: []string{
			"/etc/systemd/system",
			"/lib/systemd/system",
			"/usr/lib/systemd/system",
		},
		BackupDir:          DefaultSystemdBackupDir,
		ComposeBackupDir:   DefaultComposeBackupDir,
		CertBackupDir:      DefaultCertBackupDir,
		CustomShellTimeout: DefaultCertCustomShellTimeout,
		Now:                time.Now,
	}
}

// defaultCommandRunner ALWAYS runs exec.CommandContext directly — NEVER sh -c.
func defaultCommandRunner(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out := newCappedBuffer(maxCapturedCommandBytes)
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	return out.Bytes(), err
}

// ValidateDockerContainerName enforces the strict container/compose service allowlist regex.
func ValidateDockerContainerName(name string) error {
	if !dockerNameRe.MatchString(name) {
		return fmt.Errorf("%w: invalid docker target name %q", ErrInvalidTarget, name)
	}
	return nil
}

// ValidateSystemdUnitName enforces the strict systemd unit allowlist regex and
// rejects any traversal characters.
func ValidateSystemdUnitName(unit string) error {
	if unit == "" || len(unit) > 256 {
		return fmt.Errorf("%w: invalid systemd unit name %q", ErrInvalidTarget, unit)
	}
	if strings.HasPrefix(unit, "-") || strings.Contains(unit, "..") || strings.ContainsAny(unit, `/\`) {
		return fmt.Errorf("%w: invalid systemd unit name %q", ErrInvalidTarget, unit)
	}
	if !systemdUnitRe.MatchString(unit) {
		return fmt.Errorf("%w: invalid systemd unit name %q", ErrInvalidTarget, unit)
	}
	return nil
}

// ValidateSystemdUnitPath ensures a resolved systemd unit path stays strictly
// inside one of the allowed systemd unit directories and has an allowed suffix.
func ValidateSystemdUnitPath(rawPath string, allowedPrefixes []string) (string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return "", fmt.Errorf("%w: empty unit file path", ErrUnitFileNotFound)
	}
	if strings.Contains(trimmed, "..") || strings.ContainsRune(trimmed, '\x00') {
		return "", fmt.Errorf("%w: path traversal rejected: %q", ErrInvalidTarget, rawPath)
	}
	cleaned := filepath.Clean(trimmed)
	if !filepath.IsAbs(cleaned) || cleaned != trimmed {
		return "", fmt.Errorf("%w: non-canonical unit path rejected: %q", ErrInvalidTarget, rawPath)
	}
	if !(strings.HasSuffix(cleaned, ".service") || strings.HasSuffix(cleaned, ".timer") || strings.HasSuffix(cleaned, ".socket")) {
		return "", fmt.Errorf("%w: unsupported unit file suffix: %q", ErrInvalidTarget, cleaned)
	}

	allowed := false
	for _, prefix := range allowedPrefixes {
		cleanPrefix := filepath.Clean(prefix)
		if !strings.HasSuffix(cleanPrefix, string(os.PathSeparator)) {
			cleanPrefix += string(os.PathSeparator)
		}
		if strings.HasPrefix(cleaned, cleanPrefix) {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", fmt.Errorf("%w: unit path %q is outside allowed systemd directories", ErrInvalidTarget, cleaned)
	}
	return cleaned, nil
}

func normalizeActionCode(code string) string {
	c := strings.ToLower(strings.TrimSpace(code))
	switch c {
	case "docker_restart", "docker.restart", "docker.container.restart":
		return "docker_restart"
	case "docker_start", "docker.start", "docker.container.start":
		return "docker_start"
	case "docker_stop", "docker.stop", "docker.container.stop":
		return "docker_stop"
	case "docker_update", "docker.update", "docker.container.update":
		return "docker_update"
	case "docker_compose_restart", "docker.compose.restart":
		return "docker_compose_restart"
	case "docker_compose_update", "docker.compose.update":
		return "docker_compose_update"
	case "systemd_restart", "systemd.restart":
		return "systemd_restart"
	case "systemd_reload", "systemd.reload":
		return "systemd_reload"
	case "systemd_start", "systemd.start":
		return "systemd_start"
	case "systemd_stop", "systemd.stop":
		return "systemd_stop"
	case "nginx_reload", "nginx.reload":
		return "nginx_reload"
	case "ufw_allow", "ufw.allow":
		return "ufw_allow"
	case "ufw_deny", "ufw.deny":
		return "ufw_deny"
	case "ufw_limit", "ufw.limit":
		return "ufw_limit"
	case "ufw_delete", "ufw.delete":
		return "ufw_delete"
	case "ufw_reload", "ufw.reload":
		return "ufw_reload"
	case "ufw_enable", "ufw.enable":
		return "ufw_enable"
	case "ufw_disable", "ufw.disable":
		return "ufw_disable"
	case "process_hup", "process.hup", "process_reload", "process.reload":
		return "process_hup"
	case "process_term", "process.term":
		return "process_term"
	case "process_kill", "process.kill":
		return "process_kill"
	default:
		return c
	}
}

func (e *LocalExecutor) runner() CommandRunner {
	if e.Runner != nil {
		return e.Runner
	}
	return defaultCommandRunner
}

func (e *LocalExecutor) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *LocalExecutor) etcSystemdDir() string {
	if strings.TrimSpace(e.EtcSystemdDir) != "" {
		return filepath.Clean(e.EtcSystemdDir)
	}
	return DefaultEtcSystemdDir
}

func (e *LocalExecutor) backupDir() string {
	if strings.TrimSpace(e.BackupDir) != "" {
		return filepath.Clean(e.BackupDir)
	}
	return DefaultSystemdBackupDir
}

func (e *LocalExecutor) allowedPrefixes() []string {
	if len(e.AllowedPrefixes) > 0 {
		return e.AllowedPrefixes
	}
	return []string{"/etc/systemd/system", "/lib/systemd/system", "/usr/lib/systemd/system"}
}

func (e *LocalExecutor) resolveNginxBinary() string {
	if strings.TrimSpace(e.NginxBinary) != "" {
		return e.NginxBinary
	}
	if p, err := exec.LookPath("nginx"); err == nil && p != "" {
		return p
	}
	const baotaNginx = "/www/server/nginx/sbin/nginx"
	if _, err := os.Stat(baotaNginx); err == nil {
		return baotaNginx
	}
	return "nginx"
}

// RunHostAction validates and executes a single whitelisted control-plane action.
func (e *LocalExecutor) RunHostAction(ctx context.Context, _ string, req protocol.HostActionRequest) (ActionExecResult, error) {
	action := normalizeActionCode(req.ActionCode)
	if action == "" {
		action = normalizeActionCode(req.Action)
	}

	target := strings.TrimSpace(req.TargetObjectID)
	if target == "" {
		target = strings.TrimSpace(req.TargetLabel)
	}

	switch action {
	case "docker_restart", "docker_start", "docker_stop":
		if err := ValidateDockerContainerName(target); err != nil {
			return ActionExecResult{}, err
		}
		sub := strings.TrimPrefix(action, "docker_")
		cmdCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		out, err := e.runner()(cmdCtx, "", "docker", sub, target)
		snippet := truncateOutput(out)
		if err != nil {
			return ActionExecResult{Output: snippet}, fmt.Errorf("%w: docker %s %s: %v", ErrCommandFailed, sub, target, err)
		}
		return ActionExecResult{Output: snippet}, nil

	case "docker_update":
		if err := ValidateDockerContainerName(target); err != nil {
			return ActionExecResult{}, err
		}
		return e.runDockerUpdate(ctx, target)

	case "docker_compose_restart":
		if err := ValidateDockerContainerName(target); err != nil {
			return ActionExecResult{}, err
		}
		return e.runDockerComposeAction(ctx, target, false)

	case "docker_compose_update":
		if err := ValidateDockerContainerName(target); err != nil {
			return ActionExecResult{}, err
		}
		return e.runDockerComposeAction(ctx, target, true)

	case "systemd_restart", "systemd_reload", "systemd_start", "systemd_stop":
		if err := ValidateSystemdUnitName(target); err != nil {
			return ActionExecResult{}, err
		}
		if action == "systemd_stop" && target == "ohpd.service" {
			return ActionExecResult{}, fmt.Errorf("%w: 为防止控制面失联，禁止通过面板停止 ohpd.service（如需更新请使用 restart 或在宿主机本地操作）", ErrActionRefused)
		}
		sub := strings.TrimPrefix(action, "systemd_")
		cmdCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		out, err := e.runner()(cmdCtx, "", "systemctl", sub, target)
		snippet := truncateOutput(out)
		if err != nil {
			return ActionExecResult{Output: snippet}, fmt.Errorf("%w: systemctl %s %s: %v", ErrCommandFailed, sub, target, err)
		}
		return ActionExecResult{Output: snippet}, nil

	case "nginx_reload":
		nginxBin := e.resolveNginxBinary()
		testCtx, cancelTest := context.WithTimeout(ctx, 20*time.Second)
		defer cancelTest()
		testOut, err := e.runner()(testCtx, "", nginxBin, "-t")
		if err != nil {
			snippet := truncateOutput(testOut)
			return ActionExecResult{Output: snippet}, fmt.Errorf("%w: nginx -t failed (reload aborted): %v", ErrCommandFailed, err)
		}

		reloadCtx, cancelReload := context.WithTimeout(ctx, 20*time.Second)
		defer cancelReload()
		reloadOut, err := e.runner()(reloadCtx, "", nginxBin, "-s", "reload")
		combined := joinOutputs("nginx -t", testOut, "nginx -s reload", reloadOut)
		if err != nil {
			return ActionExecResult{Output: combined}, fmt.Errorf("%w: nginx -s reload failed: %v", ErrCommandFailed, err)
		}
		return ActionExecResult{Output: combined}, nil

	case "ufw_allow", "ufw_deny", "ufw_limit", "ufw_delete", "ufw_reload", "ufw_enable", "ufw_disable":
		spec, err := BuildUFWCommand(action, req.Params, target, []int{22})
		if err != nil {
			return ActionExecResult{}, err
		}
		var outputs []string
		for _, preArgs := range spec.PreSteps {
			preCtx, cancelPre := context.WithTimeout(ctx, 15*time.Second)
			preOut, preErr := e.runner()(preCtx, "", "ufw", preArgs...)
			cancelPre()
			if s := truncateOutput(preOut); s != "" {
				outputs = append(outputs, s)
			}
			if preErr != nil {
				return ActionExecResult{Output: truncateString(strings.Join(outputs, "\n"), MaxCommandOutputBytes)},
					fmt.Errorf("%w: ufw %s: %v", ErrCommandFailed, strings.Join(preArgs, " "), preErr)
			}
		}
		cmdCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		out, err := e.runner()(cmdCtx, "", "ufw", spec.Args...)
		if s := truncateOutput(out); s != "" {
			outputs = append(outputs, s)
		}
		snippet := truncateString(strings.Join(outputs, "\n"), MaxCommandOutputBytes)
		if err != nil {
			return ActionExecResult{Output: snippet}, fmt.Errorf("%w: ufw %s: %v", ErrCommandFailed, strings.Join(spec.Args, " "), err)
		}
		return ActionExecResult{Output: snippet}, nil

	case "process_hup", "process_term", "process_kill":
		return e.runLocalProcessAction(ctx, action, req)

	default:
		return ActionExecResult{}, fmt.Errorf("%w: %q", ErrUnsupportedAction, action)
	}
}

func (e *LocalExecutor) runDockerUpdate(ctx context.Context, container string) (ActionExecResult, error) {
	inspectCtx, cancelInspect := context.WithTimeout(ctx, 15*time.Second)
	defer cancelInspect()

	format := `{{index .Config.Labels "com.docker.compose.project.working_dir"}}` + "\t" +
		`{{index .Config.Labels "com.docker.compose.service"}}` + "\t" +
		`{{.Config.Image}}`
	rawInspect, err := e.runner()(inspectCtx, "", "docker", "inspect", "--format", format, container)
	if err != nil {
		return ActionExecResult{Output: truncateOutput(rawInspect)}, fmt.Errorf("%w: docker inspect %s: %v", ErrCommandFailed, container, err)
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
		if st, err := os.Stat(cleanDir); err != nil || !st.IsDir() {
			return ActionExecResult{}, fmt.Errorf("%w: compose working_dir %q does not exist", ErrInvalidTarget, cleanDir)
		}

		pullCtx, cancelPull := context.WithTimeout(ctx, 5*time.Minute)
		defer cancelPull()
		pullOut, err := e.runner()(pullCtx, cleanDir, "docker", "compose", "pull", service)
		if err != nil {
			return ActionExecResult{Output: truncateOutput(pullOut)}, fmt.Errorf("%w: docker compose pull %s: %v", ErrCommandFailed, service, err)
		}

		upCtx, cancelUp := context.WithTimeout(ctx, 2*time.Minute)
		defer cancelUp()
		upOut, err := e.runner()(upCtx, cleanDir, "docker", "compose", "up", "-d", service)
		combined := joinOutputs(
			fmt.Sprintf("docker compose pull %s (in %s)", service, cleanDir), pullOut,
			fmt.Sprintf("docker compose up -d %s", service), upOut,
		)
		if err != nil {
			return ActionExecResult{Output: combined}, fmt.Errorf("%w: docker compose up -d %s: %v", ErrCommandFailed, service, err)
		}
		return ActionExecResult{Output: combined}, nil
	}

	// Standalone container without Compose metadata: pull image ONLY so we never
	// silently drop custom docker run flags, volumes, or networks.
	if image == "" || !dockerImageRe.MatchString(image) {
		return ActionExecResult{}, fmt.Errorf("%w: unable to determine safe image reference for %q", ErrInvalidTarget, container)
	}
	pullCtx, cancelPull := context.WithTimeout(ctx, 5*time.Minute)
	defer cancelPull()
	pullOut, err := e.runner()(pullCtx, "", "docker", "pull", image)
	snippet := truncateOutput(pullOut)
	if err != nil {
		return ActionExecResult{Output: snippet}, fmt.Errorf("%w: docker pull %s: %v", ErrCommandFailed, image, err)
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

// resolveSystemdFragmentPath queries systemd for the authoritative unit file path
// and validates it against allowed directories.
func (e *LocalExecutor) resolveSystemdFragmentPath(ctx context.Context, unit string) (string, error) {
	if err := ValidateSystemdUnitName(unit); err != nil {
		return "", err
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := e.runner()(cmdCtx, "", "systemctl", "show", "-p", "FragmentPath", "--value", unit)
	if err != nil {
		return "", fmt.Errorf("%w: systemctl show %s: %v", ErrCommandFailed, unit, err)
	}
	rawPath := strings.TrimSpace(string(out))
	if rawPath == "" {
		return "", fmt.Errorf("%w: unit %s has no FragmentPath", ErrUnitFileNotFound, unit)
	}
	return ValidateSystemdUnitPath(rawPath, e.allowedPrefixes())
}

// ReadSystemdUnitFile validates unit name and path, then reads the unit file content.
func (e *LocalExecutor) ReadSystemdUnitFile(ctx context.Context, hostID, unit string) (protocol.SystemdUnitFileResponse, error) {
	resolvedPath, err := e.resolveSystemdFragmentPath(ctx, unit)
	if err != nil {
		return protocol.SystemdUnitFileResponse{}, err
	}

	info, err := os.Stat(resolvedPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return protocol.SystemdUnitFileResponse{}, fmt.Errorf("%w: %s", ErrUnitFileNotFound, resolvedPath)
		}
		return protocol.SystemdUnitFileResponse{}, fmt.Errorf("stat unit file: %w", err)
	}
	if info.Size() > MaxSystemdUnitFileBytes {
		return protocol.SystemdUnitFileResponse{}, fmt.Errorf("%w: unit file exceeds 256KB limit", ErrInvalidTarget)
	}

	raw, err := os.ReadFile(resolvedPath)
	if err != nil {
		return protocol.SystemdUnitFileResponse{}, fmt.Errorf("read unit file: %w", err)
	}

	return protocol.SystemdUnitFileResponse{
		HostID:    hostID,
		Unit:      unit,
		Path:      resolvedPath,
		Content:   string(raw),
		Editable:  true,
		BackupDir: e.backupDir(),
	}, nil
}

// WriteSystemdUnitFile backs up the existing unit, atomically writes the updated
// unit file (writing overrides to /etc/systemd/system when the unit lives in a
// vendor directory), optionally runs daemon-reload and restart, and automatically
// restores the backup if write or daemon-reload fails.
func (e *LocalExecutor) WriteSystemdUnitFile(
	ctx context.Context,
	_ string,
	unit string,
	req protocol.UpdateSystemdUnitFileRequest,
) (UnitFileWriteResult, error) {
	if err := ValidateSystemdUnitName(unit); err != nil {
		return UnitFileWriteResult{}, err
	}
	if strings.TrimSpace(req.Content) == "" {
		return UnitFileWriteResult{}, fmt.Errorf("%w: unit file content must not be empty", ErrInvalidTarget)
	}
	if len(req.Content) > MaxSystemdUnitFileBytes {
		return UnitFileWriteResult{}, fmt.Errorf("%w: unit file content exceeds 256KB limit", ErrInvalidTarget)
	}

	resolvedPath, err := e.resolveSystemdFragmentPath(ctx, unit)
	if err != nil {
		return UnitFileWriteResult{}, err
	}

	etcDir := e.etcSystemdDir()
	etcPrefix := etcDir + string(os.PathSeparator)

	var (
		targetPath    string
		backupSource  string
		hadOriginal   bool
		originalBytes []byte
		originalMode  os.FileMode = 0o644
		backupSuffix              = ".bak"
	)

	if strings.HasPrefix(resolvedPath, etcPrefix) {
		targetPath = resolvedPath
		backupSource = resolvedPath
		hadOriginal = true
	} else {
		// Vendor unit under /lib/systemd/system or /usr/lib/systemd/system:
		// NEVER mutate vendor file; write override copy into /etc/systemd/system/<unit>.
		targetPath = filepath.Join(etcDir, unit)
		if _, statErr := os.Stat(targetPath); statErr == nil {
			backupSource = targetPath
			hadOriginal = true
		} else {
			backupSource = resolvedPath
			hadOriginal = false
			backupSuffix = ".vendor.bak"
		}
	}

	// Re-validate final targetPath strictly under allowed directories.
	if _, err := ValidateSystemdUnitPath(targetPath, e.allowedPrefixes()); err != nil {
		return UnitFileWriteResult{}, err
	}

	srcInfo, err := os.Stat(backupSource)
	if err != nil {
		return UnitFileWriteResult{}, fmt.Errorf("stat backup source %s: %w", backupSource, err)
	}
	if hadOriginal {
		originalMode = srcInfo.Mode().Perm()
		if originalMode == 0 {
			originalMode = 0o644
		}
	}
	originalBytes, err = os.ReadFile(backupSource)
	if err != nil {
		return UnitFileWriteResult{}, fmt.Errorf("read backup source %s: %w", backupSource, err)
	}

	if err := os.MkdirAll(e.backupDir(), 0o750); err != nil {
		return UnitFileWriteResult{}, fmt.Errorf("ensure backup dir %s: %w", e.backupDir(), err)
	}
	stamp := e.now().UTC().Format("20060102-150405")
	backupPath := filepath.Join(e.backupDir(), fmt.Sprintf("%s.%s%s", unit, stamp, backupSuffix))
	if err := os.WriteFile(backupPath, originalBytes, 0o640); err != nil {
		return UnitFileWriteResult{}, fmt.Errorf("write backup file %s: %w", backupPath, err)
	}

	rollback := func() string {
		if hadOriginal {
			if rbErr := atomicWriteFile(targetPath, originalBytes, originalMode); rbErr != nil {
				return fmt.Sprintf("rollback restore failed: %v", rbErr)
			}
		} else {
			if rbErr := os.Remove(targetPath); rbErr != nil && !errors.Is(rbErr, os.ErrNotExist) {
				return fmt.Sprintf("rollback remove failed: %v", rbErr)
			}
		}
		rbCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = e.runner()(rbCtx, "", "systemctl", "daemon-reload")
		return "已自动回滚至原启动文件"
	}

	if err := atomicWriteFile(targetPath, []byte(req.Content), originalMode); err != nil {
		rbNote := rollback()
		return UnitFileWriteResult{
			Path:       targetPath,
			BackupPath: backupPath,
			Output:     rbNote,
		}, fmt.Errorf("%w: write unit file %s failed (%s): %v", ErrCommandFailed, targetPath, rbNote, err)
	}

	var (
		reloaded  bool
		restarted bool
		outputs   []string
	)

	if req.DaemonReload {
		reloadCtx, cancelReload := context.WithTimeout(ctx, 20*time.Second)
		defer cancelReload()
		out, err := e.runner()(reloadCtx, "", "systemctl", "daemon-reload")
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
			}, fmt.Errorf("%w: systemctl daemon-reload failed (%s): %v", ErrCommandFailed, rbNote, err)
		}
		reloaded = true
	}

	if req.RestartUnit {
		if unit == "ohpd.service" {
			outputs = append(outputs, "已保存并重载配置；为避免中断当前控制面连接，已跳过自动重启 ohpd.service，请按需在宿主机手动重启。")
		} else {
			restartCtx, cancelRestart := context.WithTimeout(ctx, 45*time.Second)
			defer cancelRestart()
			out, err := e.runner()(restartCtx, "", "systemctl", "restart", unit)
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
				}, fmt.Errorf("%w: systemctl restart %s failed: %v", ErrCommandFailed, unit, err)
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

func atomicWriteFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".ohpd-unit-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func truncateOutput(raw []byte) string {
	return truncateString(strings.TrimSpace(string(raw)), MaxCommandOutputBytes)
}

func truncateString(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + "\n... (output truncated)"
}

func joinOutputs(label1 string, out1 []byte, label2 string, out2 []byte) string {
	var parts []string
	if s := strings.TrimSpace(string(out1)); s != "" {
		parts = append(parts, fmt.Sprintf("[%s]\n%s", label1, s))
	}
	if s := strings.TrimSpace(string(out2)); s != "" {
		parts = append(parts, fmt.Sprintf("[%s]\n%s", label2, s))
	}
	return truncateString(strings.Join(parts, "\n\n"), MaxCommandOutputBytes)
}
