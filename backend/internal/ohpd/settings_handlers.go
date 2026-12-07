package ohpd

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"one-host-pilot/backend/internal/protocol"
)

var (
	distArtifactPattern = regexp.MustCompile(`^(ohp-probe|ohp-docker-ro-proxy)-linux-(amd64|arm64)$`)
	errPrivateKeyRefused = errors.New("refusing to expose private key or invalid SSH public key material")
)

var allowedSSHPublicKeyPrefixes = []string{
	"ssh-ed25519 ",
	"ssh-rsa ",
	"ecdsa-sha2-nistp256 ",
	"ecdsa-sha2-nistp384 ",
	"ecdsa-sha2-nistp521 ",
	"sk-ssh-ed25519@openssh.com ",
	"sk-ecdsa-sha2-nistp256@openssh.com ",
}

// isAllowedDistArtifact strictly allowlists downloadable probe artifacts from /install/bin/{filename}.
func isAllowedDistArtifact(name string) bool {
	if name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return false
	}
	if name == "sha256sums.txt" {
		return true
	}
	return distArtifactPattern.MatchString(name)
}

func formatAddPubkeyCommand(pubKey string) string {
	if pubKey == "" {
		return ""
	}
	return fmt.Sprintf(
		"mkdir -p ~/.ssh && chmod 700 ~/.ssh && (grep -qxF '%s' ~/.ssh/authorized_keys 2>/dev/null || printf '\\n%%s\\n' '%s' >> ~/.ssh/authorized_keys) && chmod 600 ~/.ssh/authorized_keys",
		pubKey, pubKey,
	)
}

// readMasterSSHPublicKey reads ONLY the configured .pub file and refuses any file
// containing PRIVATE KEY markers or non-public-key content.
// If the configured file does not exist yet, it returns ("", "", nil).
func (s *Server) readMasterSSHPublicKey() (string, string, error) {
	path := strings.TrimSpace(s.cfg.MasterSSHPubkeyPath)
	if path == "" {
		return "", "", nil
	}

	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", nil
		}
		return "", "", fmt.Errorf("open master ssh public key: %w", err)
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, 8192))
	if err != nil {
		return "", "", fmt.Errorf("read master ssh public key: %w", err)
	}

	text := strings.TrimSpace(string(raw))
	if text == "" {
		return "", "", nil
	}

	upper := strings.ToUpper(text)
	if strings.Contains(upper, "PRIVATE KEY") ||
		strings.Contains(upper, "BEGIN OPENSSH") ||
		strings.Contains(upper, "BEGIN RSA") ||
		strings.Contains(upper, "BEGIN EC") ||
		strings.Contains(upper, "BEGIN DSA") ||
		strings.Contains(upper, "BEGIN PGP") {
		return "", "", errPrivateKeyRefused
	}

	// An OpenSSH .pub file must be a single line with a recognized public key algorithm prefix
	// and no single quotes (which would break the idempotent shell snippet).
	if strings.ContainsAny(text, "\r\n'") {
		return "", "", errPrivateKeyRefused
	}

	validPrefix := false
	for _, prefix := range allowedSSHPublicKeyPrefixes {
		if strings.HasPrefix(text, prefix) {
			validPrefix = true
			break
		}
	}
	if !validPrefix {
		return "", "", errPrivateKeyRefused
	}

	return text, formatAddPubkeyCommand(text), nil
}

func (s *Server) listAvailableArtifacts() []string {
	dir := strings.TrimSpace(s.cfg.DistDir)
	if dir == "" {
		return []string{}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{}
	}
	artifacts := make([]string, 0, len(entries))
	for _, ent := range entries {
		name := ent.Name()
		if !isAllowedDistArtifact(name) {
			continue
		}
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		artifacts = append(artifacts, name)
	}
	sort.Strings(artifacts)
	return artifacts
}

// ============================================================================
// Master Direct Distribution & Kernel Info
// ============================================================================

func (s *Server) handleInstallProbeScript(w http.ResponseWriter, r *http.Request) {
	scriptPath := strings.TrimSpace(s.cfg.InstallScriptPath)
	if scriptPath == "" {
		scriptPath = DefaultInstallScriptPath
	}

	f, err := os.Open(scriptPath)
	if err != nil && errors.Is(err, os.ErrNotExist) && scriptPath == DefaultInstallScriptPath {
		// Fallback to relative path when running from repo root in local dev.
		f, err = os.Open("deploy/install-probe.sh")
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "probe install script not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to open probe install script")
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		writeError(w, http.StatusNotFound, "probe install script not found")
		return
	}

	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "install-probe.sh", info.ModTime(), f)
}

func (s *Server) handleInstallBin(w http.ResponseWriter, r *http.Request) {
	filename := strings.TrimSpace(r.PathValue("filename"))
	if !isAllowedDistArtifact(filename) {
		writeError(w, http.StatusBadRequest, "invalid artifact filename: not in strict distribution allowlist")
		return
	}

	distDir := strings.TrimSpace(s.cfg.DistDir)
	if distDir == "" {
		distDir = DefaultDistDir
	}

	fullPath := filepath.Join(distDir, filename)
	// Defense in depth: ensure resolved path remains strictly inside distDir and is a regular file (never follow symlinks).
	cleanDir := filepath.Clean(distDir)
	if filepath.Dir(fullPath) != cleanDir {
		writeError(w, http.StatusBadRequest, "invalid artifact path")
		return
	}

	linfo, err := os.Lstat(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "artifact not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to stat artifact")
		return
	}
	if !linfo.Mode().IsRegular() {
		writeError(w, http.StatusBadRequest, "artifact is not a regular file")
		return
	}

	f, err := os.Open(fullPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to open artifact")
		return
	}
	defer f.Close()

	if filename == "sha256sums.txt" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, filename, linfo.ModTime(), f)
}

func (s *Server) handleKernelInfo(w http.ResponseWriter, r *http.Request) {
	pubKey, addCmd, err := s.readMasterSSHPublicKey()
	if err != nil {
		if errors.Is(err, errPrivateKeyRefused) {
			writeError(w, http.StatusInternalServerError, "master SSH public key path rejected: refusing to serve non-public key material")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load master SSH public key")
		return
	}

	listenAddr := strings.TrimSpace(s.cfg.ListenAddr)
	if listenAddr == "" {
		listenAddr = DefaultListenAddr
	}

	retentionDays, retentionSource := s.effectiveMetricRetentionDays(r.Context())
	storageStats, statsErr := s.store.GetMetricStorageStats(r.Context())
	if statsErr != nil {
		s.logger.Printf("ohpd warn: get metric storage stats failed: %v", statsErr)
	}

	writeJSON(w, http.StatusOK, protocol.KernelInfoResponse{
		Version:                Version,
		MasterPublicKey:        pubKey,
		AddPubkeyCommand:       addCmd,
		StaleThresholdSec:      int(s.cfg.StaleThreshold.Seconds()),
		DisconnectThresholdSec: int(s.cfg.DisconnectThreshold.Seconds()),
		ReportIntervalSec:      s.cfg.ReportIntervalSec,
		AvailableArtifacts:     s.listAvailableArtifacts(),
		ListenAddr:             listenAddr,
		DefaultProbeServerURL:  s.effectiveProbeServerURL(),
		MetricRetentionDays:    retentionDays,
		MetricRetentionSource:  retentionSource,
		EnvMetricRetentionDays: s.cfg.MetricRetentionDays,
		DatabaseSizeBytes:      storageStats.DatabaseSizeBytes,
		MetricTableSizeBytes:   storageStats.MetricTableSizeBytes,
		MetricSnapshotRows:     storageStats.MetricSnapshotRows,
	})
}

func (s *Server) handleUpdateMetricRetention(w http.ResponseWriter, r *http.Request) {
	var req protocol.UpdateMetricRetentionRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.RetentionDays < 0 || req.RetentionDays > 3650 {
		writeError(w, http.StatusBadRequest, "历史采样保留天数需在 0 到 3650 之间（0 表示不自动清理）")
		return
	}

	now := s.now().UTC()
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}

	if err := s.store.SetMetricRetentionDaysOverride(r.Context(), req.RetentionDays, now); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("保存历史采样保留天数失败：%v", err))
		return
	}

	detail := fmt.Sprintf("已将历史采样保留天数更新为 %d 天（后台每小时自动分批清理，保留每台主机最新快照）。", req.RetentionDays)
	if req.RetentionDays == 0 {
		detail = "已关闭历史采样自动清理（保留天数设为 0）。"
	}
	auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		TargetType:      "system",
		TargetLabel:     "历史采样保留策略",
		Action:          "metric_retention_update",
		Result:          protocol.AuditResultSuccess,
		Detail:          detail,
		ViaConfirmation: true,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("写入审计日志失败：%v", err))
		return
	}

	writeJSON(w, http.StatusOK, protocol.UpdateMetricRetentionResponse{
		OK:                     true,
		MetricRetentionDays:    req.RetentionDays,
		MetricRetentionSource:  "db",
		EnvMetricRetentionDays: s.cfg.MetricRetentionDays,
		AuditLog:               auditEntry,
	})
}

func (s *Server) handlePruneMetricSnapshots(w http.ResponseWriter, r *http.Request) {
	var req protocol.PruneMetricSnapshotsRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	now := s.now().UTC()
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}

	if !req.ViaConfirmation {
		_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			TargetType:      "system",
			TargetLabel:     "历史采样数据",
			Action:          "metric_snapshots_prune",
			Result:          protocol.AuditResultBlocked,
			Detail:          "执行「清理过期历史采样」前需要完成二次确认，本次操作已取消。",
			ViaConfirmation: false,
		})
		writeError(w, http.StatusBadRequest, "执行清理过期历史采样前需要完成二次确认")
		return
	}

	retentionDays, _ := s.effectiveMetricRetentionDays(r.Context())
	if retentionDays <= 0 {
		writeError(w, http.StatusBadRequest, "当前已关闭自动清理（保留天数为 0），请先设置保留天数后再执行清理")
		return
	}

	deleted, err := s.PruneMetricsNow(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("清理过期历史采样失败：%v", err))
		return
	}

	storageStats, statsErr := s.store.GetMetricStorageStats(r.Context())
	if statsErr != nil {
		s.logger.Printf("ohpd warn: refresh metric storage stats after prune failed: %v", statsErr)
	}

	detail := fmt.Sprintf("已清理 %d 条超过 %d 天的过期历史采样（保留每台主机最新快照），当前剩余 %d 条。", deleted, retentionDays, storageStats.MetricSnapshotRows)
	auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		TargetType:      "system",
		TargetLabel:     "历史采样数据",
		Action:          "metric_snapshots_prune",
		Result:          protocol.AuditResultSuccess,
		Detail:          detail,
		ViaConfirmation: true,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("写入审计日志失败：%v", err))
		return
	}

	writeJSON(w, http.StatusOK, protocol.PruneMetricSnapshotsResponse{
		OK:                   true,
		DeletedRows:          deleted,
		RetentionDays:        retentionDays,
		DatabaseSizeBytes:    storageStats.DatabaseSizeBytes,
		MetricTableSizeBytes: storageStats.MetricTableSizeBytes,
		MetricSnapshotRows:   storageStats.MetricSnapshotRows,
		AuditLog:             auditEntry,
	})
}

// ============================================================================
// Per-Host Metadata, Credentials & SSH Target Config
// ============================================================================

func (s *Server) handlePatchHost(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("id"))
	if hostID == "" {
		writeError(w, http.StatusBadRequest, "host id is required")
		return
	}

	var req protocol.UpdateHostRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	req.Name = strings.TrimSpace(req.Name)
	req.Region = strings.TrimSpace(req.Region)
	req.Provider = strings.TrimSpace(req.Provider)
	req.Role = strings.TrimSpace(req.Role)
	req.IP = strings.TrimSpace(req.IP)
	if req.Name == "" && req.Region == "" && req.Provider == "" && req.Role == "" && req.IP == "" {
		writeError(w, http.StatusBadRequest, "at least one metadata field (name, region, provider, role, ip) is required")
		return
	}
	if strings.TrimSpace(req.Actor) == "" {
		req.Actor = "admin"
	}

	updated, err := s.store.UpdateHostMeta(r.Context(), hostID, req, s.now().UTC())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("update host metadata failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleListHostCredentials(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("id"))
	if hostID == "" {
		writeError(w, http.StatusBadRequest, "host id is required")
		return
	}

	creds, err := s.store.ListHostCredentials(r.Context(), hostID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list host credentials failed: %v", err))
		return
	}
	if creds == nil {
		creds = []protocol.HostCredentialSummary{}
	}
	writeJSON(w, http.StatusOK, creds)
}

func (s *Server) handleRotateHostCredential(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("id"))
	if hostID == "" {
		writeError(w, http.StatusBadRequest, "host id is required")
		return
	}

	var req protocol.RotateCredentialRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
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

	if !req.ViaConfirmation {
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          hostID,
			TargetType:      "host",
			TargetLabel:     fmt.Sprintf("%s (%s)", host.Name, hostID),
			Action:          "credential_rotate",
			Result:          protocol.AuditResultBlocked,
			Detail:          "执行「轮换探针凭据」前需要完成二次确认，本次操作已取消。",
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":       false,
			"error":    "viaConfirmation=true is required to rotate probe credentials",
			"auditLog": auditEntry,
		})
		return
	}

	cred, err := GenerateCredential(hostID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate new probe credential")
		return
	}

	resp, err := s.store.RotateHostCredential(r.Context(), hostID, strings.TrimSpace(req.Label), req.RevokeExisting, cred, actor, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("rotate credential failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetHostSSHConfig(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("id"))
	if hostID == "" {
		writeError(w, http.StatusBadRequest, "host id is required")
		return
	}

	host, err := s.store.GetHost(r.Context(), hostID, s.now().UTC())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	pubKey, addCmd, err := s.readMasterSSHPublicKey()
	if err != nil {
		if errors.Is(err, errPrivateKeyRefused) {
			writeError(w, http.StatusInternalServerError, "master SSH public key path rejected: refusing to serve non-public key material")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load master SSH public key")
		return
	}

	rec, err := s.store.GetHostSSHConfig(r.Context(), hostID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusOK, protocol.HostSSHConfig{
				HostID:           hostID,
				IsLocalHost:      s.isLocalHost(hostID),
				SSHHost:          host.IP,
				SSHPort:          22,
				SSHUser:          "root",
				PubkeyInstalled:  false,
				LastTestStatus:   "unknown",
				LastTestError:    "",
				LastTestedAt:     "",
				MasterPublicKey:  pubKey,
				AddPubkeyCommand: addCmd,
			})
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host ssh config failed: %v", err))
		return
	}

	sshHost := rec.SSHHost
	if sshHost == "" {
		sshHost = host.IP
	}
	sshPort := rec.SSHPort
	if sshPort <= 0 {
		sshPort = 22
	}
	sshUser := rec.SSHUser
	if sshUser == "" {
		sshUser = "root"
	}
	status := rec.LastTestStatus
	if status == "" {
		status = "unknown"
	}

	writeJSON(w, http.StatusOK, protocol.HostSSHConfig{
		HostID:           hostID,
		IsLocalHost:      s.isLocalHost(hostID),
		SSHHost:          sshHost,
		SSHPort:          sshPort,
		SSHUser:          sshUser,
		PubkeyInstalled:  rec.PubkeyInstalled,
		LastTestStatus:   status,
		LastTestError:    rec.LastTestError,
		LastTestedAt:     formatTimestamp(rec.LastTestedAt),
		MasterPublicKey:  pubKey,
		AddPubkeyCommand: addCmd,
	})
}

func (s *Server) handlePutHostSSHConfig(w http.ResponseWriter, r *http.Request) {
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

	var req protocol.UpsertHostSSHConfigRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	sshHost := strings.TrimSpace(req.SSHHost)
	if sshHost == "" {
		sshHost = strings.TrimSpace(host.IP)
	}
	sshUser := strings.TrimSpace(req.SSHUser)
	if sshUser == "" {
		sshUser = "root"
	}
	sshPort := req.SSHPort
	if sshPort == 0 {
		sshPort = 22
	}
	if sshPort < 1 || sshPort > 65535 {
		writeError(w, http.StatusBadRequest, "sshPort must be between 1 and 65535")
		return
	}
	if sshHost != "" {
		if err := ValidateSSHTarget(sshHost, sshPort, sshUser); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	} else if !sshUserRe.MatchString(sshUser) {
		writeError(w, http.StatusBadRequest, "invalid sshUser characters")
		return
	}

	pubKey, addCmd, err := s.readMasterSSHPublicKey()
	if err != nil {
		if errors.Is(err, errPrivateKeyRefused) {
			writeError(w, http.StatusInternalServerError, "master SSH public key path rejected: refusing to serve non-public key material")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load master SSH public key")
		return
	}

	saved, err := s.store.UpsertHostSSHConfig(r.Context(), HostSSHConfigRecord{
		HostID:          hostID,
		SSHHost:         sshHost,
		SSHPort:         sshPort,
		SSHUser:         sshUser,
		PubkeyInstalled: req.PubkeyInstalled,
		LastTestStatus:  "unknown",
	}, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save host ssh config failed: %v", err))
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          hostID,
		TargetType:      "host",
		TargetLabel:     fmt.Sprintf("%s (%s)", host.Name, hostID),
		Action:          "host_ssh_config_save",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已保存主控端 SSH 目标配置 %s@%s:%d（公钥已安装=%t）。", saved.SSHUser, saved.SSHHost, saved.SSHPort, saved.PubkeyInstalled),
		ViaConfirmation: false,
	})

	status := saved.LastTestStatus
	if status == "" {
		status = "unknown"
	}

	writeJSON(w, http.StatusOK, protocol.HostSSHConfig{
		HostID:           hostID,
		IsLocalHost:      s.isLocalHost(hostID),
		SSHHost:          saved.SSHHost,
		SSHPort:          saved.SSHPort,
		SSHUser:          saved.SSHUser,
		PubkeyInstalled:  saved.PubkeyInstalled,
		LastTestStatus:   status,
		LastTestError:    saved.LastTestError,
		LastTestedAt:     formatTimestamp(saved.LastTestedAt),
		MasterPublicKey:  pubKey,
		AddPubkeyCommand: addCmd,
	})
}
