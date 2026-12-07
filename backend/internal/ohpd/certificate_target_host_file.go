package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	DefaultCertBackupDir          = "/var/lib/ohp/backups/certificates"
	DefaultCertCustomShellTimeout = 60 * time.Second
	maxCertCustomShellCmdBytes    = 2048
	maxCertFilePathBytes          = 512
)

var forbiddenCertPathPrefixes = []string{
	"/proc",
	"/sys",
	"/dev",
	"/boot",
	"/etc/systemd",
	"/lib/systemd",
	"/usr/lib/systemd",
	"/etc/pam.d",
	"/etc/sudoers",
	"/etc/sudoers.d",
	"/etc/shadow",
	"/etc/passwd",
	"/etc/gshadow",
	"/etc/group",
	"/etc/ssh",
	"/run/systemd",
	"/sbin",
	"/usr/sbin",
	"/bin",
	"/usr/bin",
}

// CertificateFileDeployRequest carries validated parameters for atomic
// certificate file replacement and post-reload execution on a managed host.
type CertificateFileDeployRequest struct {
	TargetID           string
	CertPath           string
	KeyPath            string
	FullchainPEM       string
	PrivkeyPEM         string
	ReloadAction       string
	SystemdUnit        string
	DockerContainer    string
	CustomShellCommand string
	RollbackOnFailure  bool
}

// CertificateFileExecutor is implemented by LocalExecutor, SSHExecutor, and
// RouterExecutor to execute atomic managed_host_file certificate delivery while
// respecting OHP_LOCAL_HOST_ID=none routing.
type CertificateFileExecutor interface {
	DeployCertificateFiles(ctx context.Context, hostID string, req CertificateFileDeployRequest) (CertificateDeployResult, error)
}

func init() {
	RegisterCertificateTargetDeployer(managedHostFileDeployer{})
}

func isForbiddenCertPath(cleanPath string) bool {
	p := filepath.Clean(cleanPath)
	if p == "/" || p == "." {
		return true
	}
	check := func(candidate string) bool {
		for _, prefix := range forbiddenCertPathPrefixes {
			if candidate == prefix || strings.HasPrefix(candidate, prefix+"/") {
				return true
			}
		}
		return false
	}
	if check(p) {
		return true
	}
	// Handle macOS /private/etc -> /etc canonicalization in test environments.
	if strings.HasPrefix(p, "/private/") && check(strings.TrimPrefix(p, "/private")) {
		return true
	}
	return false
}

// ValidateCertificateFilePath enforces canonical absolute POSIX paths and
// blocks empty paths, NUL/control characters, `..` traversal, and dangerous
// system directories.
func ValidateCertificateFilePath(raw string) (string, error) {
	if strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("%w: 证书文件路径不能包含空字节", ErrInvalidTarget)
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 || raw[i] == 0x7f {
			return "", fmt.Errorf("%w: 证书文件路径包含非法控制字符", ErrInvalidTarget)
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%w: 证书文件路径不能为空", ErrInvalidTarget)
	}
	if len(trimmed) > maxCertFilePathBytes {
		return "", fmt.Errorf("%w: 证书文件路径长度不能超过 %d 字符", ErrInvalidTarget, maxCertFilePathBytes)
	}
	if strings.Contains(trimmed, "..") || strings.ContainsRune(trimmed, '\\') {
		return "", fmt.Errorf("%w: 拒绝包含相对穿越段的路径 %q", ErrInvalidTarget, trimmed)
	}
	cleaned := filepath.Clean(trimmed)
	if !filepath.IsAbs(cleaned) || cleaned != trimmed {
		return "", fmt.Errorf("%w: 必须使用规范绝对路径（已拒绝 %q）", ErrInvalidTarget, trimmed)
	}
	if isForbiddenCertPath(cleaned) {
		return "", fmt.Errorf("%w: 禁止写入系统敏感目录 %q", ErrInvalidTarget, cleaned)
	}
	return cleaned, nil
}

// ValidateCertificateFilePaths validates certPath and keyPath independently and
// rejects identical paths.
func ValidateCertificateFilePaths(certPath, keyPath string) (string, string, error) {
	cleanCert, err := ValidateCertificateFilePath(certPath)
	if err != nil {
		return "", "", fmt.Errorf("证书公钥链路径无效：%w", err)
	}
	cleanKey, err := ValidateCertificateFilePath(keyPath)
	if err != nil {
		return "", "", fmt.Errorf("证书私钥路径无效：%w", err)
	}
	if cleanCert == cleanKey {
		return "", "", fmt.Errorf("%w: 证书公钥链路径与私钥路径不能相同（%s）", ErrInvalidTarget, cleanCert)
	}
	return cleanCert, cleanKey, nil
}

// validateLocalCertPathSymlinks checks ancestor directories and existing target
// symlinks on the local filesystem so symlinks cannot escape into forbidden
// system directories.
func validateLocalCertPathSymlinks(targetPath string) error {
	clean, err := ValidateCertificateFilePath(targetPath)
	if err != nil {
		return err
	}

	// Walk up to the deepest existing ancestor and resolve symlinks.
	dir := filepath.Dir(clean)
	var suffixParts []string
	cur := dir
	for {
		if _, statErr := os.Lstat(cur); statErr == nil {
			resolvedAncestor, evalErr := filepath.EvalSymlinks(cur)
			if evalErr != nil {
				return fmt.Errorf("%w: 无法解析目标目录符号链接 %q: %v", ErrInvalidTarget, cur, evalErr)
			}
			// Reconstruct full resolved path from resolvedAncestor + uncreated suffix + filename.
			parts := make([]string, 0, len(suffixParts)+2)
			parts = append(parts, resolvedAncestor)
			for i := len(suffixParts) - 1; i >= 0; i-- {
				parts = append(parts, suffixParts[i])
			}
			parts = append(parts, filepath.Base(clean))
			resolvedFull := filepath.Clean(filepath.Join(parts...))
			if isForbiddenCertPath(resolvedFull) {
				return fmt.Errorf("%w: 目录符号链接逃逸至危险系统目录 %q", ErrInvalidTarget, resolvedFull)
			}
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		suffixParts = append(suffixParts, filepath.Base(cur))
		cur = parent
	}

	// If targetPath itself already exists, inspect without following symlink first.
	info, lstatErr := os.Lstat(clean)
	if lstatErr == nil {
		if info.IsDir() {
			return fmt.Errorf("%w: 目标路径 %q 是目录而非文件", ErrInvalidTarget, clean)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if resolved, evalErr := filepath.EvalSymlinks(clean); evalErr == nil {
				if isForbiddenCertPath(resolved) {
					return fmt.Errorf("%w: 目标符号链接 %q 指向危险系统路径 %q", ErrInvalidTarget, clean, resolved)
				}
				if st, sErr := os.Stat(resolved); sErr == nil && st.IsDir() {
					return fmt.Errorf("%w: 目标符号链接 %q 指向目录", ErrInvalidTarget, clean)
				}
			} else {
				// Broken symlink: inspect raw link target to block forbidden destinations.
				if linkDest, rErr := os.Readlink(clean); rErr == nil {
					if !filepath.IsAbs(linkDest) {
						linkDest = filepath.Join(filepath.Dir(clean), linkDest)
					}
					linkDest = filepath.Clean(linkDest)
					if isForbiddenCertPath(linkDest) {
						return fmt.Errorf("%w: 目标符号链接 %q 指向危险系统路径 %q", ErrInvalidTarget, clean, linkDest)
					}
				}
			}
		}
	}
	return nil
}

func normalizeManagedHostFileConfig(raw json.RawMessage) (protocol.ManagedHostFileTargetConfig, error) {
	var cfg protocol.ManagedHostFileTargetConfig
	if len(bytesTrimSpace(raw)) == 0 {
		return cfg, fmt.Errorf("%w: 缺少受管主机文件下发配置", ErrInvalidTarget)
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("%w: 受管主机文件下发配置 JSON 无效: %v", ErrInvalidTarget, err)
	}

	cleanCert, cleanKey, err := ValidateCertificateFilePaths(cfg.CertPath, cfg.KeyPath)
	if err != nil {
		return cfg, err
	}
	cfg.CertPath = cleanCert
	cfg.KeyPath = cleanKey
	cfg.SourceNginxSiteName = strings.TrimSpace(cfg.SourceNginxSiteName)

	reloadAction := strings.ToLower(strings.TrimSpace(cfg.ReloadAction))
	if reloadAction == "" {
		reloadAction = protocol.CertHostReloadNone
	}
	cfg.ReloadAction = reloadAction

	// Default RollbackOnFailure to true when omitted.
	rollback := true
	if cfg.RollbackOnFailure != nil {
		rollback = *cfg.RollbackOnFailure
	}
	cfg.RollbackOnFailure = &rollback

	switch reloadAction {
	case protocol.CertHostReloadNone, protocol.CertHostReloadNginx:
		cfg.SystemdUnit = ""
		cfg.DockerContainer = ""
		cfg.CustomShellCommand = ""
	case protocol.CertHostReloadSystemdReload, protocol.CertHostReloadSystemdRestart:
		unit := strings.TrimSpace(cfg.SystemdUnit)
		if err := ValidateSystemdUnitName(unit); err != nil {
			return cfg, fmt.Errorf("systemd 单元名无效：%w", err)
		}
		if unit == "ohpd.service" {
			return cfg, fmt.Errorf("%w: 为防止控制面失联，禁止在证书下发目标中操作核心服务 ohpd.service", ErrActionRefused)
		}
		cfg.SystemdUnit = unit
		cfg.DockerContainer = ""
		cfg.CustomShellCommand = ""
	case protocol.CertHostReloadDockerRestart, protocol.CertHostReloadDockerNginxReload:
		container := strings.TrimSpace(cfg.DockerContainer)
		if err := ValidateDockerContainerName(container); err != nil {
			return cfg, fmt.Errorf("Docker 容器名无效：%w", err)
		}
		cfg.DockerContainer = container
		cfg.SystemdUnit = ""
		cfg.CustomShellCommand = ""
	case protocol.CertHostReloadCustomShell:
		cmd := strings.TrimSpace(cfg.CustomShellCommand)
		if cmd == "" {
			return cfg, fmt.Errorf("%w: 选择自定义后置 Shell 重载时必须填写命令文本", ErrInvalidTarget)
		}
		if len(cmd) > maxCertCustomShellCmdBytes {
			return cfg, fmt.Errorf("%w: 自定义后置 Shell 命令长度不能超过 %d 字节", ErrInvalidTarget, maxCertCustomShellCmdBytes)
		}
		if strings.ContainsRune(cmd, '\x00') {
			return cfg, fmt.Errorf("%w: 自定义后置 Shell 命令不能包含空字节", ErrInvalidTarget)
		}
		cfg.CustomShellCommand = cmd
		cfg.SystemdUnit = ""
		cfg.DockerContainer = ""
	default:
		return cfg, fmt.Errorf("%w: 不支持的重载动作 %q", ErrInvalidTarget, cfg.ReloadAction)
	}

	return cfg, nil
}

type managedHostFileDeployer struct{}

func (managedHostFileDeployer) TargetType() string {
	return protocol.CertDeployTargetTypeManagedHostFile
}

func (managedHostFileDeployer) ValidateConfig(
	_ context.Context,
	_ *Server,
	_ string,
	rawConfig json.RawMessage,
	existingRawConfig json.RawMessage,
) (CertificateTargetValidationResult, error) {
	cfg, err := normalizeManagedHostFileConfig(rawConfig)
	if err != nil {
		return CertificateTargetValidationResult{}, err
	}
	normBytes, err := json.Marshal(cfg)
	if err != nil {
		return CertificateTargetValidationResult{}, fmt.Errorf("marshal managed_host_file config: %w", err)
	}

	destChanged := false
	if len(bytesTrimSpace(existingRawConfig)) > 0 {
		var prev protocol.ManagedHostFileTargetConfig
		if json.Unmarshal(existingRawConfig, &prev) == nil {
			if prev.CertPath != cfg.CertPath || prev.KeyPath != cfg.KeyPath {
				destChanged = true
			}
		}
	}

	res := CertificateTargetValidationResult{
		NormalizedConfig:   normBytes,
		DestinationChanged: destChanged,
		AuditDetail: fmt.Sprintf("certPath=%s, keyPath=%s, reloadAction=%s",
			cfg.CertPath, cfg.KeyPath, cfg.ReloadAction),
	}

	if cfg.ReloadAction == protocol.CertHostReloadCustomShell {
		rollback := cfg.RollbackOnFailure == nil || *cfg.RollbackOnFailure
		res.RequiresConfirmation = true
		res.ConfirmationReason = "保存或修改包含自定义后置 Shell 命令的证书部署目标前需要完成二次确认，本次操作已取消。"
		// Security invariant: audit log MUST record the full custom shell command text.
		res.AuditDetail = fmt.Sprintf(
			"certPath=%s, keyPath=%s, reloadAction=custom_shell, rollbackOnFailure=%v, customShellCommand=%s",
			cfg.CertPath, cfg.KeyPath, rollback, cfg.CustomShellCommand,
		)
	}

	return res, nil
}

func (managedHostFileDeployer) Deploy(
	ctx context.Context,
	s *Server,
	host *protocol.ServerNode,
	target CertificateDeployTargetRecord,
	bundle DecryptedCertificateBundle,
) (CertificateDeployResult, error) {
	cfg, err := normalizeManagedHostFileConfig(target.ConfigJSON)
	if err != nil {
		return CertificateDeployResult{}, err
	}
	fileExec, ok := s.executor.(CertificateFileExecutor)
	if !ok || fileExec == nil {
		return CertificateDeployResult{}, fmt.Errorf("%w: 当前执行器不支持受管主机证书文件下发", ErrUnsupportedAction)
	}
	rollback := cfg.RollbackOnFailure == nil || *cfg.RollbackOnFailure
	return fileExec.DeployCertificateFiles(ctx, host.ID, CertificateFileDeployRequest{
		TargetID:           target.ID,
		CertPath:           cfg.CertPath,
		KeyPath:            cfg.KeyPath,
		FullchainPEM:       bundle.FullchainPEM,
		PrivkeyPEM:         bundle.PrivkeyPEM,
		ReloadAction:       cfg.ReloadAction,
		SystemdUnit:        cfg.SystemdUnit,
		DockerContainer:    cfg.DockerContainer,
		CustomShellCommand: cfg.CustomShellCommand,
		RollbackOnFailure:  rollback,
	})
}

// ============================================================================
// RouterExecutor Certificate File Routing (respects OHP_LOCAL_HOST_ID=none)
// ============================================================================

func (r *RouterExecutor) DeployCertificateFiles(
	ctx context.Context,
	hostID string,
	req CertificateFileDeployRequest,
) (CertificateDeployResult, error) {
	chosen := r.pick(hostID)
	if chosen == nil {
		return CertificateDeployResult{}, fmt.Errorf("%w: 本机执行已禁用且未配置远程 SSH 执行器", ErrActionRefused)
	}
	fe, ok := chosen.(CertificateFileExecutor)
	if !ok {
		return CertificateDeployResult{}, fmt.Errorf("%w: 选中的执行器不支持证书文件下发", ErrUnsupportedAction)
	}
	return fe.DeployCertificateFiles(ctx, hostID, req)
}

// ============================================================================
// LocalExecutor Atomic Certificate File Delivery & Guardrails
// ============================================================================

func (e *LocalExecutor) certBackupDir() string {
	if strings.TrimSpace(e.CertBackupDir) != "" {
		return filepath.Clean(e.CertBackupDir)
	}
	return DefaultCertBackupDir
}

func (e *LocalExecutor) customShellTimeout() time.Duration {
	if e.CustomShellTimeout > 0 {
		return e.CustomShellTimeout
	}
	return DefaultCertCustomShellTimeout
}

func atomicWriteFileSecure(path string, data []byte, mode os.FileMode, prefix string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, prefix)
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

	// Explicitly set target file mode BEFORE writing bytes (critical for 0600 privkey).
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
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

func (e *LocalExecutor) DeployCertificateFiles(
	ctx context.Context,
	_ string,
	req CertificateFileDeployRequest,
) (CertificateDeployResult, error) {
	certPath, keyPath, err := ValidateCertificateFilePaths(req.CertPath, req.KeyPath)
	if err != nil {
		return CertificateDeployResult{}, err
	}
	if err := validateLocalCertPathSymlinks(certPath); err != nil {
		return CertificateDeployResult{}, err
	}
	if err := validateLocalCertPathSymlinks(keyPath); err != nil {
		return CertificateDeployResult{}, err
	}

	// Validate reload parameters BEFORE writing any files.
	if err := validateCertReloadRequest(req); err != nil {
		return CertificateDeployResult{}, err
	}

	backupDir := e.certBackupDir()
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return CertificateDeployResult{}, fmt.Errorf("create certificate backup dir %s: %w", backupDir, err)
	}
	stamp := e.now().UTC().Format("20060102-150405.000000000")
	slug := slugify(req.TargetID)
	if slug == "" {
		slug = "cert"
	}
	certBackupPath := filepath.Join(backupDir, fmt.Sprintf("%s.%s.fullchain.pem.bak", slug, stamp))
	keyBackupPath := filepath.Join(backupDir, fmt.Sprintf("%s.%s.privkey.pem.bak", slug, stamp))

	var (
		hadCert       bool
		origCertBytes []byte
		origCertMode  os.FileMode = 0o644
		hadKey        bool
		origKeyBytes  []byte
		origKeyMode   os.FileMode = 0o600
	)

	// 1. Backup existing target files before replacing.
	if info, statErr := os.Stat(certPath); statErr == nil {
		raw, rErr := os.ReadFile(certPath)
		if rErr != nil {
			return CertificateDeployResult{}, fmt.Errorf("read existing cert for backup %s: %w", certPath, rErr)
		}
		hadCert = true
		origCertBytes = raw
		if m := info.Mode().Perm(); m != 0 {
			origCertMode = m
		}
		if wErr := os.WriteFile(certBackupPath, raw, 0o644); wErr != nil {
			return CertificateDeployResult{}, fmt.Errorf("write cert backup %s: %w", certBackupPath, wErr)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return CertificateDeployResult{}, fmt.Errorf("stat existing cert %s: %w", certPath, statErr)
	}

	if info, statErr := os.Stat(keyPath); statErr == nil {
		raw, rErr := os.ReadFile(keyPath)
		if rErr != nil {
			return CertificateDeployResult{}, fmt.Errorf("read existing key for backup %s: %w", keyPath, rErr)
		}
		hadKey = true
		origKeyBytes = raw
		if m := info.Mode().Perm(); m != 0 {
			origKeyMode = m
		}
		if wErr := os.WriteFile(keyBackupPath, raw, 0o600); wErr != nil {
			return CertificateDeployResult{}, fmt.Errorf("write key backup %s: %w", keyBackupPath, wErr)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return CertificateDeployResult{}, fmt.Errorf("stat existing key %s: %w", keyPath, statErr)
	}

	rollbackFiles := func(keyWritten bool) (string, bool) {
		var errs []string
		if hadCert {
			if rbErr := atomicWriteFileSecure(certPath, origCertBytes, origCertMode, ".ohpd-cert-rb-*"); rbErr != nil {
				errs = append(errs, fmt.Sprintf("restore cert failed: %v", rbErr))
			}
		} else {
			if rbErr := os.Remove(certPath); rbErr != nil && !errors.Is(rbErr, os.ErrNotExist) {
				errs = append(errs, fmt.Sprintf("remove new cert failed: %v", rbErr))
			}
		}
		if keyWritten {
			if hadKey {
				if rbErr := atomicWriteFileSecure(keyPath, origKeyBytes, origKeyMode, ".ohpd-key-rb-*"); rbErr != nil {
					errs = append(errs, fmt.Sprintf("restore key failed: %v", rbErr))
				}
			} else {
				if rbErr := os.Remove(keyPath); rbErr != nil && !errors.Is(rbErr, os.ErrNotExist) {
					errs = append(errs, fmt.Sprintf("remove new key failed: %v", rbErr))
				}
			}
		}
		if len(errs) > 0 {
			return "回滚备份时发生错误: " + strings.Join(errs, "; "), false
		}
		return "已自动回滚备份证书与私钥", true
	}

	// 2. Atomically write fullchain.pem (0644) and privkey.pem (0600).
	if err := atomicWriteFileSecure(certPath, []byte(req.FullchainPEM), 0o644, ".ohpd-cert-*"); err != nil {
		rbNote, rbOK := rollbackFiles(false)
		return CertificateDeployResult{
			BackupPath: backupDir,
			RolledBack: rbOK,
			Output:     rbNote,
		}, fmt.Errorf("%w: atomic write fullchain %s failed (%s): %v", ErrCommandFailed, certPath, rbNote, err)
	}
	if err := atomicWriteFileSecure(keyPath, []byte(req.PrivkeyPEM), 0o600, ".ohpd-key-*"); err != nil {
		rbNote, rbOK := rollbackFiles(true)
		return CertificateDeployResult{
			BackupPath: backupDir,
			RolledBack: rbOK,
			Output:     rbNote,
		}, fmt.Errorf("%w: atomic write privkey %s failed (%s): %v", ErrCommandFailed, keyPath, rbNote, err)
	}

	// 3. Execute configured reload action.
	var outputs []string
	outputs = append(outputs, fmt.Sprintf("[files] atomically deployed fullchain=%s (0644) & privkey=%s (0600)", certPath, keyPath))
	if hadCert || hadKey {
		outputs = append(outputs, fmt.Sprintf("[backup] saved backups in %s", backupDir))
	}

	reloadOut, reloadErr, alwaysRollback := e.runLocalCertReload(ctx, req)
	if reloadOut != "" {
		outputs = append(outputs, reloadOut)
	}
	if reloadErr != nil {
		shouldRollback := alwaysRollback || req.RollbackOnFailure
		if shouldRollback {
			rbNote, rbOK := rollbackFiles(true)
			outputs = append(outputs, "[rollback] "+rbNote)
			return CertificateDeployResult{
				Summary:    fmt.Sprintf("重载失败，%s", rbNote),
				Output:     truncateString(strings.Join(outputs, "\n"), MaxCommandOutputBytes),
				BackupPath: backupDir,
				RolledBack: rbOK,
			}, fmt.Errorf("%w: %v（%s）", ErrCommandFailed, reloadErr, rbNote)
		}
		outputs = append(outputs, "[rollback] 未回滚（目标已关闭失败自动回滚，新证书与私钥文件已保留）")
		return CertificateDeployResult{
			Summary:    "自定义后置命令失败（已按目标配置保留新证书文件，未回滚）",
			Output:     truncateString(strings.Join(outputs, "\n"), MaxCommandOutputBytes),
			BackupPath: backupDir,
			RolledBack: false,
		}, fmt.Errorf("%w: %v", ErrCommandFailed, reloadErr)
	}

	return CertificateDeployResult{
		Summary:    certReloadSuccessSummary(req),
		Output:     truncateString(strings.Join(outputs, "\n"), MaxCommandOutputBytes),
		BackupPath: backupDir,
	}, nil
}

func (e *LocalExecutor) runLocalCertReload(ctx context.Context, req CertificateFileDeployRequest) (output string, err error, alwaysRollback bool) {
	switch req.ReloadAction {
	case protocol.CertHostReloadNone, "":
		return "", nil, false

	case protocol.CertHostReloadNginx:
		nginxBin := e.resolveNginxBinary()
		testCtx, cancelTest := context.WithTimeout(ctx, 20*time.Second)
		defer cancelTest()
		testOut, testErr := e.runner()(testCtx, "", nginxBin, "-t")
		if testErr != nil {
			return joinOutputs("nginx -t", testOut, "", nil), fmt.Errorf("nginx -t failed: %v", testErr), true
		}
		reloadCtx, cancelReload := context.WithTimeout(ctx, 20*time.Second)
		defer cancelReload()
		reloadOut, reloadErr := e.runner()(reloadCtx, "", nginxBin, "-s", "reload")
		combined := joinOutputs("nginx -t", testOut, "nginx -s reload", reloadOut)
		if reloadErr != nil {
			return combined, fmt.Errorf("nginx -s reload failed: %v", reloadErr), true
		}
		return combined, nil, true

	case protocol.CertHostReloadSystemdReload, protocol.CertHostReloadSystemdRestart:
		sub := "reload"
		if req.ReloadAction == protocol.CertHostReloadSystemdRestart {
			sub = "restart"
		}
		cmdCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		out, runErr := e.runner()(cmdCtx, "", "systemctl", sub, req.SystemdUnit)
		snippet := truncateOutput(out)
		if runErr != nil {
			return snippet, fmt.Errorf("systemctl %s %s failed: %v", sub, req.SystemdUnit, runErr), false
		}
		return snippet, nil, false

	case protocol.CertHostReloadDockerRestart:
		cmdCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		out, runErr := e.runner()(cmdCtx, "", "docker", "restart", req.DockerContainer)
		snippet := truncateOutput(out)
		if runErr != nil {
			return snippet, fmt.Errorf("docker restart %s failed: %v", req.DockerContainer, runErr), false
		}
		return snippet, nil, false

	case protocol.CertHostReloadDockerNginxReload:
		testCtx, cancelTest := context.WithTimeout(ctx, 20*time.Second)
		defer cancelTest()
		testOut, testErr := e.runner()(testCtx, "", "docker", "exec", req.DockerContainer, "nginx", "-t")
		if testErr != nil {
			return joinOutputs("docker exec nginx -t", testOut, "", nil), fmt.Errorf("docker exec %s nginx -t failed: %v", req.DockerContainer, testErr), true
		}
		reloadCtx, cancelReload := context.WithTimeout(ctx, 20*time.Second)
		defer cancelReload()
		reloadOut, reloadErr := e.runner()(reloadCtx, "", "docker", "exec", req.DockerContainer, "nginx", "-s", "reload")
		combined := joinOutputs("docker exec nginx -t", testOut, "docker exec nginx -s reload", reloadOut)
		if reloadErr != nil {
			return combined, fmt.Errorf("docker exec %s nginx -s reload failed: %v", req.DockerContainer, reloadErr), true
		}
		return combined, nil, true

	case protocol.CertHostReloadCustomShell:
		// Security invariant: run via `sh -c <cmd>` with NO implicit sudo,
		// sanitized environment (zero OHP_* secrets), process-group kill on timeout,
		// strict timeout, and 8KB output truncation!
		timeout := e.customShellTimeout()
		cmdCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		var (
			out    []byte
			runErr error
		)
		if e.Runner != nil {
			out, runErr = e.Runner(cmdCtx, "", "sh", "-c", req.CustomShellCommand)
		} else {
			out, runErr = runLocalCustomShell(cmdCtx, req.CustomShellCommand)
		}
		snippet := truncateOutput(out)
		if runErr != nil {
			if errors.Is(cmdCtx.Err(), context.DeadlineExceeded) {
				return snippet, fmt.Errorf("custom shell command timed out after %s", timeout), false
			}
			return snippet, fmt.Errorf("custom shell command failed: %v", runErr), false
		}
		return snippet, nil, false

	default:
		return "", fmt.Errorf("%w: %q", ErrUnsupportedAction, req.ReloadAction), false
	}
}

// ============================================================================
// SSHExecutor Remote Atomic Certificate File Delivery & Guardrails
// ============================================================================

func (e *SSHExecutor) certBackupDir() string {
	if strings.TrimSpace(e.CertBackupDir) != "" {
		return filepath.Clean(e.CertBackupDir)
	}
	return DefaultCertBackupDir
}

func (e *SSHExecutor) customShellTimeout() time.Duration {
	if e.CustomShellTimeout > 0 {
		return e.CustomShellTimeout
	}
	return DefaultCertCustomShellTimeout
}

func buildRemoteSafePathCheckFn(sudo string) string {
	// Walk up to the deepest existing ancestor, canonicalize strictly via realpath / readlink -f
	// (fail-closed if neither succeeds — NEVER fall back to raw unresolved $1), then verify both
	// reconstructed path and any existing target symlink against forbidden system prefixes.
	return fmt.Sprintf(
		`_check_safe() { _p="$1"; _cur="$_p"; _sfx=""; while [ -n "$_cur" ] && [ "$_cur" != "/" ] && ! %stest -e "$_cur" && ! %stest -L "$_cur"; do _b="${_cur##*/}"; _sfx="/$_b$_sfx"; _next="${_cur%%/*}"; [ -z "$_next" ] && _next="/"; _cur="$_next"; done; _base=$(%srealpath -- "$_cur" 2>/dev/null || %sreadlink -f -- "$_cur" 2>/dev/null) || { echo "path canonicalization failed (fail-closed): $_p" >&2; return 1; }; [ -n "$_base" ] || { echo "empty canonical path rejected: $_p" >&2; return 1; }; if [ "$_base" = "/" ]; then _r="$_sfx"; else _r="$_base$_sfx"; fi; [ -z "$_r" ] && _r="/"; if %stest -L "$_p"; then _lt=$(%srealpath -- "$_p" 2>/dev/null || %sreadlink -f -- "$_p" 2>/dev/null) || { echo "broken or unreadable symlink rejected (fail-closed): $_p" >&2; return 1; }; _r="$_lt"; fi; case "$_r" in /|/proc|/proc/*|/sys|/sys/*|/dev|/dev/*|/boot|/boot/*|/etc/systemd|/etc/systemd/*|/lib/systemd|/lib/systemd/*|/usr/lib/systemd|/usr/lib/systemd/*|/etc/pam.d|/etc/pam.d/*|/etc/sudoers|/etc/sudoers/*|/etc/sudoers.d|/etc/sudoers.d/*|/etc/shadow|/etc/shadow/*|/etc/passwd|/etc/passwd/*|/etc/gshadow|/etc/gshadow/*|/etc/group|/etc/group/*|/etc/ssh|/etc/ssh/*|/run/systemd|/run/systemd/*|/bin|/bin/*|/sbin|/sbin/*|/usr/bin|/usr/bin/*|/usr/sbin|/usr/sbin/*) echo "symlink escape to forbidden path rejected: $_r" >&2; return 1;; esac; }`,
		sudo, sudo, sudo, sudo, sudo, sudo, sudo,
	)
}

func buildRemoteAtomicCertWriteCmd(sudo, backupDir, targetPath, backupPath, tmpPath, mode, umaskVal string) string {
	parentDir := filepath.Dir(targetPath)
	return fmt.Sprintf(
		`%s; _check_safe %s && _check_safe %s && (if %stest -d %s; then echo "target path is a directory: %s" >&2; exit 1; fi) && %smkdir -p %s && %schmod 0700 %s && %smkdir -p %s && (if %stest -f %s; then %scp -p %s %s; fi) && (umask %s && %sinstall -m %s /dev/null %s && ((%stee %s >/dev/null && %schmod %s %s && %smv -f %s %s) || { %srm -f %s; exit 1; }))`,
		buildRemoteSafePathCheckFn(sudo),
		ShellQuote(parentDir), ShellQuote(targetPath),
		sudo, ShellQuote(targetPath), targetPath,
		sudo, ShellQuote(backupDir),
		sudo, ShellQuote(backupDir),
		sudo, ShellQuote(parentDir),
		sudo, ShellQuote(targetPath), sudo, ShellQuote(targetPath), ShellQuote(backupPath),
		umaskVal, sudo, mode, ShellQuote(tmpPath),
		sudo, ShellQuote(tmpPath),
		sudo, mode, ShellQuote(tmpPath),
		sudo, ShellQuote(tmpPath), ShellQuote(targetPath),
		sudo, ShellQuote(tmpPath),
	)
}

func buildRemoteRollbackCmd(sudo, certPath, certBackupPath, certTmpPath, keyPath, keyBackupPath, keyTmpPath string, keyWritten bool) string {
	cleanupTmp := fmt.Sprintf(`%srm -f %s %s`, sudo, ShellQuote(certTmpPath), ShellQuote(keyTmpPath))
	certRbTmp := certTmpPath + ".rb"
	keyRbTmp := keyTmpPath + ".rb"
	// Atomic restore preserving original backup mode via cp -p + mv -f.
	certRestore := fmt.Sprintf(
		`(if %stest -f %s; then %scp -p %s %s && %smv -f %s %s; else %srm -f %s; fi)`,
		sudo, ShellQuote(certBackupPath), sudo, ShellQuote(certBackupPath), ShellQuote(certRbTmp), sudo, ShellQuote(certRbTmp), ShellQuote(certPath), sudo, ShellQuote(certPath),
	)
	var keyRestore string
	if keyWritten {
		keyRestore = fmt.Sprintf(
			`(if %stest -f %s; then %scp -p %s %s && %smv -f %s %s; else %srm -f %s; fi)`,
			sudo, ShellQuote(keyBackupPath), sudo, ShellQuote(keyBackupPath), ShellQuote(keyRbTmp), sudo, ShellQuote(keyRbTmp), ShellQuote(keyPath), sudo, ShellQuote(keyPath),
		)
	} else {
		// keyWriteCmd did not complete: restore ONLY if keyBackupPath was created,
		// and NEVER remove an untouched pre-existing keyPath on the managed host!
		keyRestore = fmt.Sprintf(
			`(if %stest -f %s; then %scp -p %s %s && %smv -f %s %s; fi)`,
			sudo, ShellQuote(keyBackupPath), sudo, ShellQuote(keyBackupPath), ShellQuote(keyRbTmp), sudo, ShellQuote(keyRbTmp), ShellQuote(keyPath),
		)
	}
	// Run certRestore and keyRestore independently so cert restore failure never skips key restore.
	return fmt.Sprintf(`%s; _rb_rc=0; %s || _rb_rc=1; %s || _rb_rc=1; %srm -f %s %s; exit "$_rb_rc"`,
		cleanupTmp, certRestore, keyRestore, sudo, ShellQuote(certRbTmp), ShellQuote(keyRbTmp))
}

func (e *SSHExecutor) DeployCertificateFiles(
	ctx context.Context,
	hostID string,
	req CertificateFileDeployRequest,
) (CertificateDeployResult, error) {
	certPath, keyPath, err := ValidateCertificateFilePaths(req.CertPath, req.KeyPath)
	if err != nil {
		return CertificateDeployResult{}, err
	}
	if err := validateCertReloadRequest(req); err != nil {
		return CertificateDeployResult{}, err
	}

	sshTarget, err := e.resolveTarget(ctx, hostID)
	if err != nil {
		return CertificateDeployResult{}, err
	}

	sudo := sudoPrefix(sshTarget.SSHUser)
	backupDir := e.certBackupDir()
	stamp := e.now().UTC().Format("20060102-150405.000000000")
	slug := slugify(req.TargetID)
	if slug == "" {
		slug = "cert"
	}
	certBackupPath := filepath.Join(backupDir, fmt.Sprintf("%s.%s.fullchain.pem.bak", slug, stamp))
	keyBackupPath := filepath.Join(backupDir, fmt.Sprintf("%s.%s.privkey.pem.bak", slug, stamp))
	certTmpPath := certPath + ".ohpd-tmp-" + stamp
	keyTmpPath := keyPath + ".ohpd-tmp-" + stamp

	rollbackRemote := func(keyWritten bool) (string, bool) {
		rbCtx, cancelRB := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancelRB()
		rbCmd := buildRemoteRollbackCmd(sudo, certPath, certBackupPath, certTmpPath, keyPath, keyBackupPath, keyTmpPath, keyWritten)
		if _, rbErr := e.runSSH(rbCtx, sshTarget, nil, rbCmd); rbErr != nil {
			return fmt.Sprintf("远程回滚失败: %v", rbErr), false
		}
		return "已自动回滚备份证书与私钥", true
	}

	// 1. Atomically write fullchain.pem (0644) via stdin (never pass PEM in argv).
	certWriteCmd := buildRemoteAtomicCertWriteCmd(sudo, backupDir, certPath, certBackupPath, certTmpPath, "0644", "022")
	wCertCtx, cancelCert := context.WithTimeout(ctx, 25*time.Second)
	certOut, certErr := e.runSSH(wCertCtx, sshTarget, []byte(req.FullchainPEM), certWriteCmd)
	cancelCert()
	if certErr != nil {
		return CertificateDeployResult{
			BackupPath: backupDir,
			Output:     truncateOutput(certOut),
		}, fmt.Errorf("%w: remote write fullchain %s failed: %v", ErrCommandFailed, certPath, certErr)
	}

	// 2. Atomically write privkey.pem (0600) via stdin (never pass private key in argv).
	keyWriteCmd := buildRemoteAtomicCertWriteCmd(sudo, backupDir, keyPath, keyBackupPath, keyTmpPath, "0600", "077")
	wKeyCtx, cancelKey := context.WithTimeout(ctx, 25*time.Second)
	keyOut, keyErr := e.runSSH(wKeyCtx, sshTarget, []byte(req.PrivkeyPEM), keyWriteCmd)
	cancelKey()
	if keyErr != nil {
		rbNote, rbOK := rollbackRemote(false)
		return CertificateDeployResult{
			BackupPath: backupDir,
			RolledBack: rbOK,
			Output:     truncateString(strings.TrimSpace(string(keyOut))+"\n"+rbNote, MaxCommandOutputBytes),
		}, fmt.Errorf("%w: remote write privkey %s failed (%s): %v", ErrCommandFailed, keyPath, rbNote, keyErr)
	}

	var outputs []string
	outputs = append(outputs, fmt.Sprintf("[files] atomically deployed fullchain=%s (0644) & privkey=%s (0600) on %s@%s",
		certPath, keyPath, sshTarget.SSHUser, sshTarget.SSHHost))

	// 3. Execute reload action.
	reloadOut, reloadErr, alwaysRollback := e.runRemoteCertReload(ctx, sshTarget, sudo, req)
	if reloadOut != "" {
		outputs = append(outputs, reloadOut)
	}
	if reloadErr != nil {
		shouldRollback := alwaysRollback || req.RollbackOnFailure
		if shouldRollback {
			rbNote, rbOK := rollbackRemote(true)
			outputs = append(outputs, "[rollback] "+rbNote)
			return CertificateDeployResult{
				Summary:    fmt.Sprintf("远程重载失败，%s", rbNote),
				Output:     truncateString(strings.Join(outputs, "\n"), MaxCommandOutputBytes),
				BackupPath: backupDir,
				RolledBack: rbOK,
			}, fmt.Errorf("%w: %v（%s）", ErrCommandFailed, reloadErr, rbNote)
		}
		outputs = append(outputs, "[rollback] 未回滚（目标已关闭失败自动回滚，新证书与私钥文件已保留）")
		return CertificateDeployResult{
			Summary:    "自定义后置命令失败（已按目标配置保留新证书文件，未回滚）",
			Output:     truncateString(strings.Join(outputs, "\n"), MaxCommandOutputBytes),
			BackupPath: backupDir,
			RolledBack: false,
		}, fmt.Errorf("%w: %v", ErrCommandFailed, reloadErr)
	}

	return CertificateDeployResult{
		Summary:    certReloadSuccessSummary(req),
		Output:     truncateString(strings.Join(outputs, "\n"), MaxCommandOutputBytes),
		BackupPath: backupDir,
	}, nil
}

func (e *SSHExecutor) runRemoteCertReload(
	ctx context.Context,
	sshTarget HostSSHConfigRecord,
	sudo string,
	req CertificateFileDeployRequest,
) (output string, err error, alwaysRollback bool) {
	switch req.ReloadAction {
	case protocol.CertHostReloadNone, "":
		return "", nil, false

	case protocol.CertHostReloadNginx:
		cmdCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		remoteCmd := fmt.Sprintf(
			`NGINX_BIN=$(command -v nginx 2>/dev/null || ([ -x /www/server/nginx/sbin/nginx ] && echo /www/server/nginx/sbin/nginx) || echo nginx); %s"$NGINX_BIN" -t && %s"$NGINX_BIN" -s reload`,
			sudo, sudo,
		)
		out, runErr := e.runSSH(cmdCtx, sshTarget, nil, remoteCmd)
		snippet := truncateOutput(out)
		if runErr != nil {
			return snippet, fmt.Errorf("remote nginx -t / reload failed: %v", runErr), true
		}
		return snippet, nil, true

	case protocol.CertHostReloadSystemdReload, protocol.CertHostReloadSystemdRestart:
		sub := "reload"
		if req.ReloadAction == protocol.CertHostReloadSystemdRestart {
			sub = "restart"
		}
		cmdCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		out, runErr := e.runSSH(cmdCtx, sshTarget, nil, fmt.Sprintf("%ssystemctl %s %s", sudo, sub, ShellQuote(req.SystemdUnit)))
		snippet := truncateOutput(out)
		if runErr != nil {
			return snippet, fmt.Errorf("remote systemctl %s %s failed: %v", sub, req.SystemdUnit, runErr), false
		}
		return snippet, nil, false

	case protocol.CertHostReloadDockerRestart:
		cmdCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		out, runErr := e.runSSH(cmdCtx, sshTarget, nil, fmt.Sprintf("%sdocker restart %s", sudo, ShellQuote(req.DockerContainer)))
		snippet := truncateOutput(out)
		if runErr != nil {
			return snippet, fmt.Errorf("remote docker restart %s failed: %v", req.DockerContainer, runErr), false
		}
		return snippet, nil, false

	case protocol.CertHostReloadDockerNginxReload:
		cmdCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		remoteCmd := fmt.Sprintf(
			`%sdocker exec %s nginx -t && %sdocker exec %s nginx -s reload`,
			sudo, ShellQuote(req.DockerContainer),
			sudo, ShellQuote(req.DockerContainer),
		)
		out, runErr := e.runSSH(cmdCtx, sshTarget, nil, remoteCmd)
		snippet := truncateOutput(out)
		if runErr != nil {
			return snippet, fmt.Errorf("remote docker exec %s nginx reload failed: %v", req.DockerContainer, runErr), true
		}
		return snippet, nil, true

	case protocol.CertHostReloadCustomShell:
		// Security invariant: run strictly as host sshUser via `sh -c <cmd>`
		// with ZERO implicit `sudo -n`, remote timeout guard when available,
		// local 60s timeout, and 8KB output truncation!
		timeout := e.customShellTimeout()
		cmdCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		secs := int(math.Ceil(timeout.Seconds()))
		if secs < 1 {
			secs = 1
		}
		quoted := ShellQuote(req.CustomShellCommand)
		remoteCmd := fmt.Sprintf("if command -v timeout >/dev/null 2>&1; then timeout %d sh -c %s; else sh -c %s; fi", secs, quoted, quoted)
		out, runErr := e.runSSH(cmdCtx, sshTarget, nil, remoteCmd)
		snippet := truncateOutput(out)
		if runErr != nil {
			if errors.Is(cmdCtx.Err(), context.DeadlineExceeded) {
				return snippet, fmt.Errorf("remote custom shell command timed out after %s", timeout), false
			}
			return snippet, fmt.Errorf("remote custom shell command failed: %v", runErr), false
		}
		return snippet, nil, false

	default:
		return "", fmt.Errorf("%w: %q", ErrUnsupportedAction, req.ReloadAction), false
	}
}

func validateCertReloadRequest(req CertificateFileDeployRequest) error {
	switch req.ReloadAction {
	case "", protocol.CertHostReloadNone, protocol.CertHostReloadNginx:
		return nil
	case protocol.CertHostReloadSystemdReload, protocol.CertHostReloadSystemdRestart:
		if err := ValidateSystemdUnitName(req.SystemdUnit); err != nil {
			return err
		}
		if req.SystemdUnit == "ohpd.service" {
			return fmt.Errorf("%w: 为防止控制面失联，禁止在证书下发中操作 ohpd.service", ErrActionRefused)
		}
		return nil
	case protocol.CertHostReloadDockerRestart, protocol.CertHostReloadDockerNginxReload:
		return ValidateDockerContainerName(req.DockerContainer)
	case protocol.CertHostReloadCustomShell:
		if strings.TrimSpace(req.CustomShellCommand) == "" || strings.ContainsRune(req.CustomShellCommand, '\x00') {
			return fmt.Errorf("%w: invalid custom shell command", ErrInvalidTarget)
		}
		return nil
	default:
		return fmt.Errorf("%w: unsupported reload action %q", ErrInvalidTarget, req.ReloadAction)
	}
}

func certReloadSuccessSummary(req CertificateFileDeployRequest) string {
	switch req.ReloadAction {
	case protocol.CertHostReloadNginx:
		return fmt.Sprintf("证书已原子写入 %s 与 %s，并完成 nginx -t && nginx -s reload", req.CertPath, req.KeyPath)
	case protocol.CertHostReloadSystemdReload:
		return fmt.Sprintf("证书已原子写入并完成 systemctl reload %s", req.SystemdUnit)
	case protocol.CertHostReloadSystemdRestart:
		return fmt.Sprintf("证书已原子写入并完成 systemctl restart %s", req.SystemdUnit)
	case protocol.CertHostReloadDockerRestart:
		return fmt.Sprintf("证书已原子写入并完成 docker restart %s", req.DockerContainer)
	case protocol.CertHostReloadDockerNginxReload:
		return fmt.Sprintf("证书已原子写入并完成容器 %s 内 nginx -t && nginx -s reload", req.DockerContainer)
	case protocol.CertHostReloadCustomShell:
		return fmt.Sprintf("证书已原子写入 %s 与 %s，并执行自定义后置命令成功", req.CertPath, req.KeyPath)
	default:
		return fmt.Sprintf("证书已原子写入 %s（0644）与 %s（0600），未执行服务重载", req.CertPath, req.KeyPath)
	}
}
