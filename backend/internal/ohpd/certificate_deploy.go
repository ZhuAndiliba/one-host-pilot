package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/protocol"
)

// DecryptedCertificateBundle holds decrypted PEM material in memory only for
// the duration of a deployment operation. NEVER log or serialize PrivkeyPEM.
type DecryptedCertificateBundle struct {
	CertificateID string
	Name          string
	Domains       []string
	Fingerprint   string
	Serial        string
	Issuer        string
	NotBefore     *time.Time
	NotAfter      *time.Time
	FullchainPEM  string
	PrivkeyPEM    string
}

// CertificateDeployResult captures the sanitized outcome of deploying a
// managed certificate to a single target.
type CertificateDeployResult struct {
	Summary    string
	Output     string
	BackupPath string
	RolledBack bool
}

// CertificateTargetValidationResult is returned by adapter ValidateConfig.
type CertificateTargetValidationResult struct {
	NormalizedConfig     json.RawMessage
	RequiresConfirmation bool
	ConfirmationReason   string
	AuditDetail          string
	DestinationChanged   bool
}

// CertDeployBlockedError signals that a deployment adapter deliberately
// intercepted execution due to a safety guardrail (e.g. host disconnected or
// companion integration plugin disabled).
type CertDeployBlockedError struct {
	PluginID string
	Status   string
	HTTPCode int
	Message  string
}

func (e *CertDeployBlockedError) Error() string {
	if e == nil {
		return "certificate deployment blocked"
	}
	return e.Message
}

// CertificateTargetDeployer is the pluggable adapter interface for one
// certificate deployment target_type (managed_host_file, one_panel_site,
// bt_panel_site, or future adapters).
type CertificateTargetDeployer interface {
	TargetType() string
	ValidateConfig(
		ctx context.Context,
		s *Server,
		hostID string,
		rawConfig json.RawMessage,
		existingRawConfig json.RawMessage,
	) (CertificateTargetValidationResult, error)
	Deploy(
		ctx context.Context,
		s *Server,
		host *protocol.ServerNode,
		target CertificateDeployTargetRecord,
		bundle DecryptedCertificateBundle,
	) (CertificateDeployResult, error)
}

var (
	certDeployerMu       sync.RWMutex
	certDeployerRegistry = map[string]CertificateTargetDeployer{}
)

// RegisterCertificateTargetDeployer registers a deployment adapter for its
// TargetType (typically called from init() in target-specific files).
func RegisterCertificateTargetDeployer(d CertificateTargetDeployer) {
	if d == nil {
		return
	}
	tt := strings.ToLower(strings.TrimSpace(d.TargetType()))
	if tt == "" {
		return
	}
	certDeployerMu.Lock()
	certDeployerRegistry[tt] = d
	certDeployerMu.Unlock()
}

// LookupCertificateTargetDeployer returns the registered deployment adapter for targetType.
func LookupCertificateTargetDeployer(targetType string) (CertificateTargetDeployer, bool) {
	tt := strings.ToLower(strings.TrimSpace(targetType))
	certDeployerMu.RLock()
	d, ok := certDeployerRegistry[tt]
	certDeployerMu.RUnlock()
	return d, ok
}

// RegisteredCertificateTargetTypes returns sorted registered target types.
func RegisteredCertificateTargetTypes() []string {
	certDeployerMu.RLock()
	out := make([]string, 0, len(certDeployerRegistry))
	for k := range certDeployerRegistry {
		out = append(out, k)
	}
	certDeployerMu.RUnlock()
	sort.Strings(out)
	return out
}

// CertDeployOptions parameterizes reusable deployment entrypoints so both
// manual admin handlers and background automation (system:cert-renewer) share
// the exact same execution, disconnect guard, run history, and audit pipeline.
type CertDeployOptions struct {
	Action          string // protocol.CertRunActionDeploy | protocol.CertRunActionCatchupDeploy
	TriggerSource   string // "manual" | "system:cert-renewer"
	Actor           string // e.g. "admin" | "system:cert-renewer"
	ViaConfirmation bool
	SkipLock        bool // true when caller already holds s.tryAcquireCertLock(certID)
}

func summarizeCertTargets(targets []CertificateDeployTargetRecord, certFingerprint string) protocol.CertificateTargetSummaryDTO {
	var sum protocol.CertificateTargetSummaryDTO
	sum.Total = len(targets)
	fp := strings.TrimSpace(certFingerprint)
	for _, t := range targets {
		if !t.Enabled {
			continue
		}
		sum.Enabled++
		switch strings.TrimSpace(t.Status) {
		case protocol.CertDeployTargetStatusSynced:
			if fp == "" || strings.TrimSpace(t.LastDeployedFingerprint) == fp {
				sum.Synced++
			} else {
				sum.PendingCatchup++
			}
		case protocol.CertDeployTargetStatusBlockedDisconnected, protocol.CertDeployTargetStatusPendingRetry:
			sum.PendingCatchup++
		case protocol.CertDeployTargetStatusFailed:
			sum.Failed++
		}
	}
	return sum
}

func buildCertificateDeployTargetDTO(
	rec CertificateDeployTargetRecord,
	hostMap map[string]protocol.ServerNode,
	certFingerprint string,
) protocol.CertificateDeployTargetDTO {
	cfg := rec.ConfigJSON
	if len(cfg) == 0 {
		cfg = json.RawMessage(`{}`)
	}
	status := strings.TrimSpace(rec.Status)
	if status == "" {
		status = protocol.CertDeployTargetStatusIdle
	}
	fp := strings.TrimSpace(certFingerprint)
	needsSync := rec.Enabled && fp != "" && strings.TrimSpace(rec.LastDeployedFingerprint) != fp

	dto := protocol.CertificateDeployTargetDTO{
		ID:                      rec.ID,
		ManagedCertificateID:    rec.ManagedCertificateID,
		Name:                    rec.Name,
		Enabled:                 rec.Enabled,
		TargetType:              rec.TargetType,
		HostID:                  rec.HostID,
		Config:                  append(json.RawMessage(nil), cfg...),
		LastDeployedFingerprint: rec.LastDeployedFingerprint,
		NeedsSync:               needsSync,
		Status:                  status,
		LastDeployedAt:          formatTimestamp(rec.LastDeployedAt),
		LastError:               rec.LastError,
		CreatedAt:               rec.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:               rec.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if h, ok := hostMap[rec.HostID]; ok {
		dto.HostName = h.Name
		dto.HostProbeStatus = string(h.ProbeStatus)
	}
	return dto
}

func (s *Server) loadHostNodeMap(ctx context.Context, now time.Time) map[string]protocol.ServerNode {
	hostMap := make(map[string]protocol.ServerNode)
	if hosts, err := s.store.ListHosts(ctx, now); err == nil {
		for _, h := range hosts {
			hostMap[h.ID] = h
		}
	}
	return hostMap
}

func (s *Server) buildManagedCertificateDTOWithTargets(
	ctx context.Context,
	rec *ManagedCertificateRecord,
	now time.Time,
) (protocol.ManagedCertificateDTO, []protocol.CertificateDeployTargetDTO) {
	acmeMap, dnsMap := s.loadCertLookupMaps(ctx)
	dto := s.buildManagedCertificateDTO(rec, acmeMap, dnsMap, now)
	if rec == nil {
		return dto, []protocol.CertificateDeployTargetDTO{}
	}
	targets, err := s.store.ListCertificateDeployTargets(ctx, rec.ID)
	if err != nil {
		return dto, []protocol.CertificateDeployTargetDTO{}
	}
	dto.TargetSummary = summarizeCertTargets(targets, rec.CertFingerprint)
	hostMap := s.loadHostNodeMap(ctx, now)
	targetDTOs := make([]protocol.CertificateDeployTargetDTO, 0, len(targets))
	for _, t := range targets {
		targetDTOs = append(targetDTOs, buildCertificateDeployTargetDTO(t, hostMap, rec.CertFingerprint))
	}
	return dto, targetDTOs
}

func (s *Server) controlPlaneSecrets() []string {
	candidates := []string{
		s.cfg.SecretKeyHex,
		s.cfg.AdminKey,
		s.cfg.DatabaseURL,
		s.cfg.ClaudeRunnerSecret,
		os.Getenv("OHP_SECRET_KEY"),
		os.Getenv("OHP_ADMIN_KEY"),
		os.Getenv("OHP_DATABASE_URL"),
		os.Getenv("OHP_CLAUDE_RUNNER_SECRET"),
	}
	seen := make(map[string]struct{}, len(candidates))
	out := make([]string, 0, len(candidates))
	for _, c := range candidates {
		v := strings.TrimSpace(c)
		// Only scrub substantial secret strings (>=8 chars) to avoid mangling short test tokens.
		if len(v) < 8 {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func scrubPrivateKeyMaterial(text string, privkeyPEM string, extraSecrets ...string) string {
	if text == "" {
		return ""
	}
	secrets := make([]string, 0, 1+len(extraSecrets))
	secrets = append(secrets, privkeyPEM)
	secrets = append(secrets, extraSecrets...)
	cleaned := scrubCertSecretText(text, secrets...)
	// Also strip individual non-header body lines of privkeyPEM in case a command
	// echoed a partial fragment of the key.
	for _, line := range strings.Split(privkeyPEM, "\n") {
		trimmed := strings.TrimSpace(line)
		if len(trimmed) >= 24 && !strings.HasPrefix(trimmed, "-----") {
			cleaned = strings.ReplaceAll(cleaned, trimmed, "[REDACTED]")
		}
	}
	return cleaned
}

// ============================================================================
// GET /api/v1/certificates/{id}/targets
// ============================================================================

func (s *Server) handleListCertificateDeployTargets(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	certID := strings.TrimSpace(r.PathValue("id"))
	cert, err := s.store.GetManagedCertificate(r.Context(), certID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "managed certificate not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load managed certificate failed: %v", err))
		return
	}
	_, _ = s.SweepNow(r.Context())
	now := s.now().UTC()
	_, targetDTOs := s.buildManagedCertificateDTOWithTargets(r.Context(), cert, now)
	writeJSON(w, http.StatusOK, protocol.CertificateDeployTargetsPayload{
		CertificateID: cert.ID,
		Targets:       targetDTOs,
	})
}

// ============================================================================
// POST /api/v1/certificates/{id}/targets
// ============================================================================

func (s *Server) handleCreateCertificateDeployTarget(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	certID := strings.TrimSpace(r.PathValue("id"))

	release, locked := s.tryAcquireCertLock(certID)
	if !locked {
		writeJSON(w, http.StatusConflict, protocol.CertificateDeployTargetMutationResponse{
			OK:      false,
			Message: "该托管证书当前有签发或下发任务正在执行，请稍后再添加部署目标。",
		})
		return
	}
	defer release()

	cert, err := s.store.GetManagedCertificate(r.Context(), certID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "managed certificate not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load managed certificate failed: %v", err))
		return
	}

	var req protocol.UpsertCertificateDeployTargetRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	now := s.now().UTC()

	targetType := strings.ToLower(strings.TrimSpace(req.TargetType))
	deployer, ok := LookupCertificateTargetDeployer(targetType)
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("暂不支持的部署目标类型 %q", req.TargetType))
		return
	}

	hostID := strings.TrimSpace(req.HostID)
	if hostID == "" {
		writeError(w, http.StatusBadRequest, "请选择目标受管主机")
		return
	}
	host, err := s.store.GetHost(r.Context(), hostID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("所选目标受管主机 (%s) 不存在", hostID))
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	valRes, err := deployer.ValidateConfig(r.Context(), s, hostID, req.Config, nil)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = fmt.Sprintf("%s · %s", host.Name, targetType)
	}
	if len([]rune(name)) > 100 {
		writeError(w, http.StatusBadRequest, "部署目标名称不能超过 100 个字符")
		return
	}

	if valRes.RequiresConfirmation && !req.ViaConfirmation {
		msg := valRes.ConfirmationReason
		if msg == "" {
			msg = "保存包含高危配置的部署目标前需要完成二次确认，本次操作已取消。"
		}
		auditDetail := msg
		if valRes.AuditDetail != "" {
			auditDetail = fmt.Sprintf("%s（%s）", msg, valRes.AuditDetail)
		}
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          host.ID,
			TargetType:      "certificate",
			TargetLabel:     fmt.Sprintf("%s → %s", cert.Name, name),
			Action:          "certificate_target_create",
			Result:          protocol.AuditResultBlocked,
			Detail:          auditDetail,
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, protocol.CertificateDeployTargetMutationResponse{
			OK:       false,
			AuditLog: &auditEntry,
			Message:  msg,
		})
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	rec := CertificateDeployTargetRecord{
		ID:                   NewID("ctgt"),
		ManagedCertificateID: cert.ID,
		Name:                 name,
		Enabled:              enabled,
		TargetType:           targetType,
		HostID:               host.ID,
		ConfigJSON:           valRes.NormalizedConfig,
		Status:               protocol.CertDeployTargetStatusIdle,
	}
	saved, err := s.store.UpsertCertificateDeployTarget(r.Context(), rec, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save certificate deploy target failed: %v", err))
		return
	}

	detailText := fmt.Sprintf("已为托管证书「%s」新增部署目标「%s」（ID=%s，类型=%s，主机=%s，启用=%v）。",
		cert.Name, saved.Name, saved.ID, saved.TargetType, host.Name, saved.Enabled)
	if valRes.AuditDetail != "" {
		detailText += " " + valRes.AuditDetail
	}
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          host.ID,
		TargetType:      "certificate",
		TargetLabel:     fmt.Sprintf("%s → %s", cert.Name, saved.Name),
		Action:          "certificate_target_create",
		Result:          protocol.AuditResultSuccess,
		Detail:          detailText,
		ViaConfirmation: req.ViaConfirmation,
	})

	certDTO, _ := s.buildManagedCertificateDTOWithTargets(r.Context(), cert, now)
	hostMap := map[string]protocol.ServerNode{host.ID: *host}
	targetDTO := buildCertificateDeployTargetDTO(*saved, hostMap, cert.CertFingerprint)
	writeJSON(w, http.StatusCreated, protocol.CertificateDeployTargetMutationResponse{
		OK:          true,
		Target:      &targetDTO,
		Certificate: &certDTO,
		AuditLog:    &auditEntry,
		Message:     fmt.Sprintf("已添加部署目标「%s」", saved.Name),
	})
}

// ============================================================================
// PUT /api/v1/certificates/{id}/targets/{targetId}
// ============================================================================

func (s *Server) handleUpdateCertificateDeployTarget(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	certID := strings.TrimSpace(r.PathValue("id"))
	targetID := strings.TrimSpace(r.PathValue("targetId"))

	release, locked := s.tryAcquireCertLock(certID)
	if !locked {
		writeJSON(w, http.StatusConflict, protocol.CertificateDeployTargetMutationResponse{
			OK:      false,
			Message: "该托管证书当前有签发或下发任务正在执行，请稍后再修改部署目标。",
		})
		return
	}
	defer release()

	cert, err := s.store.GetManagedCertificate(r.Context(), certID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "managed certificate not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load managed certificate failed: %v", err))
		return
	}
	existing, err := s.store.GetCertificateDeployTarget(r.Context(), certID, targetID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "certificate deploy target not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load certificate deploy target failed: %v", err))
		return
	}

	var req protocol.UpsertCertificateDeployTargetRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	now := s.now().UTC()

	targetType := strings.ToLower(strings.TrimSpace(req.TargetType))
	if targetType == "" {
		targetType = existing.TargetType
	}
	deployer, ok := LookupCertificateTargetDeployer(targetType)
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("暂不支持的部署目标类型 %q", targetType))
		return
	}

	hostID := strings.TrimSpace(req.HostID)
	if hostID == "" {
		hostID = existing.HostID
	}
	host, err := s.store.GetHost(r.Context(), hostID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("所选目标受管主机 (%s) 不存在", hostID))
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	rawCfg := req.Config
	trimmedCfg := bytesTrimSpace(rawCfg)
	if len(trimmedCfg) == 0 || string(trimmedCfg) == "null" {
		rawCfg = existing.ConfigJSON
	}
	valRes, err := deployer.ValidateConfig(r.Context(), s, hostID, rawCfg, existing.ConfigJSON)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = existing.Name
	}
	if len([]rune(name)) > 100 {
		writeError(w, http.StatusBadRequest, "部署目标名称不能超过 100 个字符")
		return
	}

	if valRes.RequiresConfirmation && !req.ViaConfirmation {
		msg := valRes.ConfirmationReason
		if msg == "" {
			msg = "修改包含高危配置的部署目标前需要完成二次确认，本次操作已取消。"
		}
		auditDetail := msg
		if valRes.AuditDetail != "" {
			auditDetail = fmt.Sprintf("%s（%s）", msg, valRes.AuditDetail)
		}
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          host.ID,
			TargetType:      "certificate",
			TargetLabel:     fmt.Sprintf("%s → %s", cert.Name, name),
			Action:          "certificate_target_update",
			Result:          protocol.AuditResultBlocked,
			Detail:          auditDetail,
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, protocol.CertificateDeployTargetMutationResponse{
			OK:       false,
			AuditLog: &auditEntry,
			Message:  msg,
		})
		return
	}

	enabled := existing.Enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	updatedRec := *existing
	updatedRec.Name = name
	updatedRec.Enabled = enabled
	updatedRec.TargetType = targetType
	updatedRec.HostID = host.ID
	updatedRec.ConfigJSON = valRes.NormalizedConfig

	saved, err := s.store.UpsertCertificateDeployTarget(r.Context(), updatedRec, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("update certificate deploy target failed: %v", err))
		return
	}

	// If destination changed (different host, target type, or paths), clear deployed
	// fingerprint so the new destination is explicitly flagged as needing sync.
	if host.ID != existing.HostID || targetType != existing.TargetType || valRes.DestinationChanged {
		resetRec, rErr := s.store.UpdateCertificateDeployTargetState(
			r.Context(),
			saved.ID,
			protocol.CertDeployTargetStatusIdle,
			"",
			"",
			nil,
			now,
		)
		if rErr != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("reset certificate deploy target state failed: %v", rErr))
			return
		}
		if resetRec != nil {
			saved = resetRec
		}
	}

	detailText := fmt.Sprintf("已更新托管证书「%s」的部署目标「%s」（ID=%s，类型=%s，主机=%s，启用=%v）。",
		cert.Name, saved.Name, saved.ID, saved.TargetType, host.Name, saved.Enabled)
	if valRes.AuditDetail != "" {
		detailText += " " + valRes.AuditDetail
	}
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          host.ID,
		TargetType:      "certificate",
		TargetLabel:     fmt.Sprintf("%s → %s", cert.Name, saved.Name),
		Action:          "certificate_target_update",
		Result:          protocol.AuditResultSuccess,
		Detail:          detailText,
		ViaConfirmation: req.ViaConfirmation,
	})

	certDTO, _ := s.buildManagedCertificateDTOWithTargets(r.Context(), cert, now)
	hostMap := map[string]protocol.ServerNode{host.ID: *host}
	targetDTO := buildCertificateDeployTargetDTO(*saved, hostMap, cert.CertFingerprint)
	writeJSON(w, http.StatusOK, protocol.CertificateDeployTargetMutationResponse{
		OK:          true,
		Target:      &targetDTO,
		Certificate: &certDTO,
		AuditLog:    &auditEntry,
		Message:     fmt.Sprintf("已更新部署目标「%s」", saved.Name),
	})
}

func bytesTrimSpace(raw json.RawMessage) []byte {
	return []byte(strings.TrimSpace(string(raw)))
}

// ============================================================================
// DELETE /api/v1/certificates/{id}/targets/{targetId}
// ============================================================================

func (s *Server) handleDeleteCertificateDeployTarget(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	certID := strings.TrimSpace(r.PathValue("id"))
	targetID := strings.TrimSpace(r.PathValue("targetId"))

	cert, err := s.store.GetManagedCertificate(r.Context(), certID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "managed certificate not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load managed certificate failed: %v", err))
		return
	}
	existing, err := s.store.GetCertificateDeployTarget(r.Context(), certID, targetID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "certificate deploy target not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load certificate deploy target failed: %v", err))
		return
	}

	var req protocol.DeleteCertificateDeployTargetRequest
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	now := s.now().UTC()

	if !req.ViaConfirmation {
		msg := "执行「删除证书部署目标」前需要完成二次确认，本次操作已取消。"
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          existing.HostID,
			TargetType:      "certificate",
			TargetLabel:     fmt.Sprintf("%s → %s", cert.Name, existing.Name),
			Action:          "certificate_target_delete",
			Result:          protocol.AuditResultBlocked,
			Detail:          msg,
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, protocol.CertificateDeployTargetMutationResponse{
			OK:       false,
			AuditLog: &auditEntry,
			Message:  msg,
		})
		return
	}

	release, locked := s.tryAcquireCertLock(cert.ID)
	if !locked {
		writeJSON(w, http.StatusConflict, protocol.CertificateDeployTargetMutationResponse{
			OK:      false,
			Message: "该托管证书正在签发或下发中，请等待任务完成后再删除部署目标。",
		})
		return
	}
	defer release()

	// Safe delete invariant: ONLY remove the control-plane DB record.
	// NEVER delete files on managed hosts or uninstall panel SSL!
	if err := s.store.DeleteCertificateDeployTarget(r.Context(), cert.ID, existing.ID); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "certificate deploy target not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("delete certificate deploy target failed: %v", err))
		return
	}

	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          existing.HostID,
		TargetType:      "certificate",
		TargetLabel:     fmt.Sprintf("%s → %s", cert.Name, existing.Name),
		Action:          "certificate_target_delete",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已删除托管证书「%s」的部署目标「%s」（ID=%s，主机=%s）；仅移除控制面记录，绝不删除目标主机磁盘上的证书文件。", cert.Name, existing.Name, existing.ID, existing.HostID),
		ViaConfirmation: true,
	})

	certDTO, _ := s.buildManagedCertificateDTOWithTargets(r.Context(), cert, now)
	hostMap := s.loadHostNodeMap(r.Context(), now)
	deletedDTO := buildCertificateDeployTargetDTO(*existing, hostMap, cert.CertFingerprint)
	writeJSON(w, http.StatusOK, protocol.CertificateDeployTargetMutationResponse{
		OK:          true,
		Target:      &deletedDTO,
		Certificate: &certDTO,
		AuditLog:    &auditEntry,
		Message:     fmt.Sprintf("已删除部署目标「%s」（仅删除控制面记录）", existing.Name),
	})
}

// ============================================================================
// POST /api/v1/certificates/{id}/deploy
// POST /api/v1/certificates/{id}/targets/{targetId}/deploy
// ============================================================================

func (s *Server) handleDeployManagedCertificate(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	extendCertWriteDeadline(w, certLongHandlerTimeout)
	certID := strings.TrimSpace(r.PathValue("id"))
	cert, err := s.store.GetManagedCertificate(r.Context(), certID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "managed certificate not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load managed certificate failed: %v", err))
		return
	}

	var req protocol.DeployCertificateRequest
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	now := s.now().UTC()

	if !req.ViaConfirmation {
		msg := "执行「立即下发托管证书」前需要完成二次确认，本次操作已取消。"
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          "global",
			TargetType:      "certificate",
			TargetLabel:     cert.Name,
			Action:          "certificate_deploy",
			Result:          protocol.AuditResultBlocked,
			Detail:          msg,
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, protocol.DeployCertificateResponse{
			OK:       false,
			AuditLog: &auditEntry,
			Results:  []protocol.CertificateDeployItemResult{},
			Message:  msg,
		})
		return
	}

	resp, httpCode, err := s.DeployCertificateTargets(r.Context(), cert.ID, nil, CertDeployOptions{
		Action:          protocol.CertRunActionDeploy,
		TriggerSource:   "manual",
		Actor:           actor,
		ViaConfirmation: true,
	})
	if err != nil && len(resp.Results) == 0 && resp.Message == "" {
		writeError(w, httpCode, err.Error())
		return
	}
	writeJSON(w, httpCode, resp)
}

func (s *Server) handleDeployCertificateTarget(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	extendCertWriteDeadline(w, certLongHandlerTimeout)
	certID := strings.TrimSpace(r.PathValue("id"))
	targetID := strings.TrimSpace(r.PathValue("targetId"))

	cert, err := s.store.GetManagedCertificate(r.Context(), certID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "managed certificate not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load managed certificate failed: %v", err))
		return
	}
	target, err := s.store.GetCertificateDeployTarget(r.Context(), certID, targetID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "certificate deploy target not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load certificate deploy target failed: %v", err))
		return
	}

	var req protocol.DeployCertificateRequest
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	now := s.now().UTC()

	if !req.ViaConfirmation {
		msg := "执行「单目标立即下发证书」前需要完成二次确认，本次操作已取消。"
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          target.HostID,
			TargetType:      "certificate",
			TargetLabel:     fmt.Sprintf("%s → %s", cert.Name, target.Name),
			Action:          "certificate_deploy",
			Result:          protocol.AuditResultBlocked,
			Detail:          msg,
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, protocol.DeployCertificateResponse{
			OK:       false,
			AuditLog: &auditEntry,
			Results:  []protocol.CertificateDeployItemResult{},
			Message:  msg,
		})
		return
	}

	resp, httpCode, err := s.DeployCertificateTargets(r.Context(), cert.ID, []string{target.ID}, CertDeployOptions{
		Action:          protocol.CertRunActionDeploy,
		TriggerSource:   "manual",
		Actor:           actor,
		ViaConfirmation: true,
	})
	if err != nil && len(resp.Results) == 0 && resp.Message == "" {
		writeError(w, httpCode, err.Error())
		return
	}
	writeJSON(w, httpCode, resp)
}

// DeployCertificateTargets is the shared orchestration entrypoint for manual
// batch/single-target deploy as well as automated renewal and reconnect catchup
// deployment (system:cert-renewer).
func (s *Server) DeployCertificateTargets(
	ctx context.Context,
	certID string,
	targetIDs []string,
	opts CertDeployOptions,
) (protocol.DeployCertificateResponse, int, error) {
	emptyResp := protocol.DeployCertificateResponse{
		OK:      false,
		Results: []protocol.CertificateDeployItemResult{},
	}

	enabled, err := s.store.IsPluginEnabled(ctx, certificatesPluginID)
	if err != nil {
		emptyResp.Message = fmt.Sprintf("检查自动证书插件状态失败: %v", err)
		return emptyResp, http.StatusInternalServerError, err
	}
	if !enabled {
		emptyResp.Error = "plugin_disabled"
		emptyResp.PluginID = certificatesPluginID
		emptyResp.Message = "插件「自动证书」当前已停用，已暂停证书下发。"
		return emptyResp, http.StatusForbidden, errors.New("plugin_disabled")
	}

	action := strings.TrimSpace(opts.Action)
	if action != protocol.CertRunActionCatchupDeploy {
		action = protocol.CertRunActionDeploy
	}
	triggerSource := strings.TrimSpace(opts.TriggerSource)
	if triggerSource == "" {
		triggerSource = "manual"
	}
	actor := strings.TrimSpace(opts.Actor)
	if actor == "" {
		actor = "admin"
	}
	auditAction := "certificate_deploy"
	if action == protocol.CertRunActionCatchupDeploy {
		auditAction = "certificate_catchup_deploy"
	}

	if !opts.SkipLock {
		release, locked := s.tryAcquireCertLock(certID)
		if !locked {
			emptyResp.Message = "该托管证书正在签发或下发中，请勿并发执行。"
			return emptyResp, http.StatusConflict, errors.New(emptyResp.Message)
		}
		defer release()
	}

	cert, err := s.store.GetManagedCertificate(ctx, certID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			emptyResp.Message = "托管证书不存在"
			return emptyResp, http.StatusNotFound, err
		}
		emptyResp.Message = fmt.Sprintf("读取托管证书失败: %v", err)
		return emptyResp, http.StatusInternalServerError, err
	}
	if strings.TrimSpace(cert.FullchainPEMEnc) == "" || strings.TrimSpace(cert.PrivkeyPEMEnc) == "" {
		emptyResp.Message = "该托管证书尚未签发，请先完成签发后再下发。"
		return emptyResp, http.StatusConflict, errors.New(emptyResp.Message)
	}

	secretKey, err := s.btSecretKey()
	if err != nil {
		emptyResp.Message = "OHP_SECRET_KEY 未配置，无法解密托管证书文件。"
		return emptyResp, http.StatusInternalServerError, err
	}
	fullchainPEM, err := btpanel.DecryptAPIKey(secretKey, cert.FullchainPEMEnc)
	if err != nil {
		emptyResp.Message = "解密证书公钥链 fullchain.pem 失败。"
		return emptyResp, http.StatusInternalServerError, err
	}
	privkeyPEM, err := btpanel.DecryptAPIKey(secretKey, cert.PrivkeyPEMEnc)
	if err != nil {
		emptyResp.Message = "解密证书私钥 privkey.pem 失败。"
		return emptyResp, http.StatusInternalServerError, err
	}

	bundle := DecryptedCertificateBundle{
		CertificateID: cert.ID,
		Name:          cert.Name,
		Domains:       append([]string{}, cert.Domains...),
		Fingerprint:   cert.CertFingerprint,
		Serial:        cert.CertSerial,
		Issuer:        cert.CertIssuer,
		NotBefore:     cert.CertNotBefore,
		NotAfter:      cert.CertNotAfter,
		FullchainPEM:  fullchainPEM,
		PrivkeyPEM:    privkeyPEM,
	}

	var selected []CertificateDeployTargetRecord
	singleMode := len(targetIDs) == 1
	if len(targetIDs) > 0 {
		for _, tid := range targetIDs {
			rec, gErr := s.store.GetCertificateDeployTarget(ctx, cert.ID, tid)
			if gErr != nil {
				if errors.Is(gErr, ErrNotFound) {
					emptyResp.Message = "证书部署目标不存在"
					return emptyResp, http.StatusNotFound, gErr
				}
				emptyResp.Message = fmt.Sprintf("读取部署目标失败: %v", gErr)
				return emptyResp, http.StatusInternalServerError, gErr
			}
			if !rec.Enabled {
				emptyResp.Message = fmt.Sprintf("部署目标「%s」已停用，请先启用后再执行下发。", rec.Name)
				return emptyResp, http.StatusBadRequest, errors.New(emptyResp.Message)
			}
			selected = append(selected, *rec)
		}
	} else {
		allTargets, lErr := s.store.ListCertificateDeployTargets(ctx, cert.ID)
		if lErr != nil {
			emptyResp.Message = fmt.Sprintf("读取部署目标列表失败: %v", lErr)
			return emptyResp, http.StatusInternalServerError, lErr
		}
		for _, rec := range allTargets {
			if rec.Enabled {
				selected = append(selected, rec)
			}
		}
		if len(selected) == 0 {
			if triggerSource == "manual" {
				emptyResp.Message = "当前托管证书没有已启用的部署目标。"
				return emptyResp, http.StatusBadRequest, errors.New(emptyResp.Message)
			}
			certDTO, _ := s.buildManagedCertificateDTOWithTargets(ctx, cert, s.now().UTC())
			return protocol.DeployCertificateResponse{
				OK:          true,
				Certificate: &certDTO,
				Results:     []protocol.CertificateDeployItemResult{},
				Message:     "无已启用的部署目标，跳过下发。",
			}, http.StatusOK, nil
		}
	}

	results := make([]protocol.CertificateDeployItemResult, 0, len(selected))
	var succeededCount, blockedCount, failedCount int

	for _, target := range selected {
		if ctxErr := ctx.Err(); ctxErr != nil {
			cancelAt := s.now().UTC()
			cancelMsg := fmt.Sprintf("证书下发已取消（%v）", ctxErr)
			item := s.finalizeCertificateDeployOutcome(ctx, certDeployOutcome{
				cert:            cert,
				target:          target,
				action:          action,
				auditAction:     auditAction,
				triggerSource:   triggerSource,
				actor:           actor,
				viaConfirmation: opts.ViaConfirmation,
				certFingerprint: bundle.Fingerprint,
				startedAt:       cancelAt,
				finishedAt:      cancelAt,
				targetStatus:    protocol.CertDeployTargetStatusPendingRetry,
				deployedFP:      target.LastDeployedFingerprint,
				targetErr:       cancelMsg,
				lastDeployedAt:  target.LastDeployedAt,
				runStatus:       protocol.CertRunStatusFailed,
				runSummary:      cancelMsg,
				runError:        cancelMsg,
				auditResult:     protocol.AuditResultFailed,
				auditDetail:     fmt.Sprintf("托管证书「%s」向目标「%s」下发因上下文取消中止：%v", cert.Name, target.Name, ctxErr),
				httpStatus:      http.StatusGatewayTimeout,
				message:         cancelMsg,
			})
			results = append(results, item)
			failedCount++
			continue
		}
		// Re-check certificates plugin gate before each target so mid-batch disablement
		// immediately halts remaining targets.
		stillEnabled, pErr := s.store.IsPluginEnabled(ctx, certificatesPluginID)
		if pErr != nil || !stillEnabled {
			blockAt := s.now().UTC()
			msg := "自动证书插件已停用，剩余目标已中止下发。"
			httpCode := http.StatusForbidden
			errCode := "plugin_disabled"
			pluginID := certificatesPluginID
			if pErr != nil {
				msg = fmt.Sprintf("复核自动证书插件状态失败：%v", pErr)
				httpCode = http.StatusServiceUnavailable
				errCode = ""
				pluginID = ""
			}
			item := s.finalizeCertificateDeployOutcome(ctx, certDeployOutcome{
				cert:            cert,
				target:          target,
				action:          action,
				auditAction:     auditAction,
				triggerSource:   triggerSource,
				actor:           actor,
				viaConfirmation: opts.ViaConfirmation,
				certFingerprint: bundle.Fingerprint,
				startedAt:       blockAt,
				finishedAt:      blockAt,
				targetStatus:    protocol.CertDeployTargetStatusPendingRetry,
				deployedFP:      target.LastDeployedFingerprint,
				targetErr:       msg,
				lastDeployedAt:  target.LastDeployedAt,
				runStatus:       protocol.CertRunStatusBlocked,
				runSummary:      msg,
				runError:        msg,
				auditResult:     protocol.AuditResultBlocked,
				auditDetail:     msg,
				blocked:         true,
				httpStatus:      httpCode,
				errCode:         errCode,
				pluginID:        pluginID,
				message:         msg,
			})
			results = append(results, item)
			blockedCount++
			continue
		}
		item := s.deploySingleTarget(ctx, cert, target, bundle, action, auditAction, triggerSource, actor, opts.ViaConfirmation)
		results = append(results, item)
		if item.OK {
			succeededCount++
		} else if item.Blocked {
			blockedCount++
		} else {
			failedCount++
		}
	}

	now := s.now().UTC()
	dtoCtx := ctx
	var cancelDTO context.CancelFunc
	if dtoCtx.Err() != nil {
		dtoCtx, cancelDTO = certPersistContext()
		defer cancelDTO()
	}
	certDTO, _ := s.buildManagedCertificateDTOWithTargets(dtoCtx, cert, now)

	resp := protocol.DeployCertificateResponse{
		OK:             failedCount == 0 && blockedCount == 0 && succeededCount == len(selected),
		Certificate:    &certDTO,
		TotalTargets:   len(selected),
		SucceededCount: succeededCount,
		BlockedCount:   blockedCount,
		FailedCount:    failedCount,
		Results:        results,
	}

	if singleMode && len(results) == 1 {
		item := results[0]
		resp.Error = item.Error
		resp.PluginID = item.PluginID
		resp.Target = item.Target
		resp.Run = item.Run
		resp.AuditLog = item.AuditLog
		resp.Message = item.Message
		return resp, item.HTTPStatus, nil
	}

	switch {
	case resp.OK:
		resp.Message = fmt.Sprintf("托管证书「%s」已成功下发至全部 %d 个启用目标。", cert.Name, succeededCount)
		return resp, http.StatusOK, nil
	case succeededCount > 0:
		resp.Message = fmt.Sprintf("托管证书「%s」部分完成下发：成功 %d 个，断联/护栏拦截 %d 个，失败 %d 个。",
			cert.Name, succeededCount, blockedCount, failedCount)
		return resp, http.StatusOK, nil
	case blockedCount > 0 && failedCount == 0:
		if len(results) > 0 {
			resp.Error = results[0].Error
			resp.PluginID = results[0].PluginID
		}
		resp.Message = formatAllBlockedDeployMessage(cert.Name, blockedCount, results)
		return resp, results[0].HTTPStatus, nil
	default:
		resp.Message = fmt.Sprintf("托管证书「%s」下发失败：成功 %d 个，拦截 %d 个，失败 %d 个。",
			cert.Name, succeededCount, blockedCount, failedCount)
		code := http.StatusBadGateway
		if len(results) > 0 && results[0].HTTPStatus == http.StatusBadRequest {
			code = http.StatusBadRequest
		}
		return resp, code, nil
	}
}

func formatAllBlockedDeployMessage(certName string, blockedCount int, results []protocol.CertificateDeployItemResult) string {
	var disconnectedCount, pluginDisabledCount, pendingRetryCount, otherCount int
	for _, item := range results {
		if !item.Blocked {
			continue
		}
		switch {
		case item.Error == "plugin_disabled" || strings.TrimSpace(item.PluginID) != "":
			pluginDisabledCount++
		case item.Status == protocol.CertDeployTargetStatusBlockedDisconnected:
			disconnectedCount++
		case item.Status == protocol.CertDeployTargetStatusPendingRetry:
			pendingRetryCount++
		default:
			otherCount++
		}
	}

	switch {
	case pluginDisabledCount == blockedCount:
		return fmt.Sprintf("托管证书「%s」全部 %d 个目标因关联插件停用已拦截，请启用对应插件后重新下发。", certName, blockedCount)
	case disconnectedCount == blockedCount:
		return fmt.Sprintf("托管证书「%s」全部 %d 个目标因受管主机断联已拦截，已标记待补发。", certName, blockedCount)
	case pendingRetryCount == blockedCount:
		return fmt.Sprintf("托管证书「%s」全部 %d 个目标因安全护栏暂缓，已标记待重试。", certName, blockedCount)
	default:
		parts := make([]string, 0, 4)
		if disconnectedCount > 0 {
			parts = append(parts, fmt.Sprintf("主机断联 %d 个（已标记待补发）", disconnectedCount))
		}
		if pluginDisabledCount > 0 {
			parts = append(parts, fmt.Sprintf("插件停用已拦截 %d 个", pluginDisabledCount))
		}
		if pendingRetryCount > 0 {
			parts = append(parts, fmt.Sprintf("护栏暂缓 %d 个（待重试）", pendingRetryCount))
		}
		if otherCount > 0 {
			parts = append(parts, fmt.Sprintf("其他护栏拦截 %d 个", otherCount))
		}
		if len(parts) == 0 {
			return fmt.Sprintf("托管证书「%s」全部 %d 个目标已被安全护栏拦截。", certName, blockedCount)
		}
		return fmt.Sprintf("托管证书「%s」全部 %d 个目标已被安全护栏拦截：%s。", certName, blockedCount, strings.Join(parts, "，"))
	}
}

type certDeployOutcome struct {
	cert            *ManagedCertificateRecord
	target          CertificateDeployTargetRecord
	host            *protocol.ServerNode
	hostMap         map[string]protocol.ServerNode
	certFingerprint string
	action          string
	auditAction     string
	triggerSource   string
	actor           string
	viaConfirmation bool
	startedAt       time.Time
	finishedAt      time.Time
	existingRun     *CertificateRunRecord

	targetStatus   string
	deployedFP     string
	lastDeployedAt *time.Time
	targetErr      string
	runStatus      string
	runSummary     string
	runOutput      string
	runError       string
	auditResult    protocol.AuditResult
	auditDetail    string
	ok             bool
	blocked        bool
	rolledBack     bool
	httpStatus     int
	errCode        string
	pluginID       string
	message        string
}

func (s *Server) finalizeCertificateDeployOutcome(_ context.Context, in certDeployOutcome) protocol.CertificateDeployItemResult {
	persistCtx, cancelPersist := certPersistContext()
	defer cancelPersist()

	hostID := in.target.HostID
	hostName := ""
	auditTargetLabel := fmt.Sprintf("%s → %s", in.cert.Name, in.target.Name)
	if in.host != nil {
		hostID = in.host.ID
		hostName = in.host.Name
		auditTargetLabel = fmt.Sprintf("%s → %s (%s)", in.cert.Name, in.target.Name, in.host.Name)
	}

	updatedTarget, tErr := s.store.UpdateCertificateDeployTargetState(
		persistCtx, in.target.ID, in.targetStatus, in.deployedFP, in.targetErr, in.lastDeployedAt, in.finishedAt,
	)
	if tErr != nil && s.logger != nil {
		s.logger.Printf("ohpd warn: persist deploy target state %s: %v", in.target.ID, tErr)
	}

	var run CertificateRunRecord
	if in.existingRun != nil {
		run = *in.existingRun
		run.Status = in.runStatus
		run.Summary = in.runSummary
		run.Output = in.runOutput
		run.ErrorMessage = in.runError
		run.CertFingerprint = in.certFingerprint
		run.FinishedAt = &in.finishedAt
		if _, rErr := s.store.UpdateCertificateRun(persistCtx, run); rErr != nil && s.logger != nil {
			s.logger.Printf("ohpd warn: persist certificate deploy run %s: %v", run.ID, rErr)
		}
	} else {
		run = CertificateRunRecord{
			ID:              NewID("crun"),
			CertificateID:   in.cert.ID,
			TargetID:        in.target.ID,
			TargetName:      in.target.Name,
			Action:          in.action,
			TriggerSource:   in.triggerSource,
			Actor:           in.actor,
			Status:          in.runStatus,
			Summary:         in.runSummary,
			Output:          in.runOutput,
			ErrorMessage:    in.runError,
			CertFingerprint: in.certFingerprint,
			StartedAt:       in.startedAt,
			FinishedAt:      &in.finishedAt,
		}
		if _, rErr := s.store.CreateCertificateRun(persistCtx, run); rErr != nil && s.logger != nil {
			s.logger.Printf("ohpd warn: create certificate deploy run %s: %v", run.ID, rErr)
		}
	}

	auditEntry, aErr := s.store.AppendAuditLog(persistCtx, AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       in.finishedAt,
		Actor:           in.actor,
		HostID:          hostID,
		TargetType:      "certificate",
		TargetLabel:     auditTargetLabel,
		Action:          in.auditAction,
		Result:          in.auditResult,
		Detail:          in.auditDetail,
		ViaConfirmation: in.viaConfirmation,
	})
	if aErr != nil && s.logger != nil {
		s.logger.Printf("ohpd warn: append certificate deploy audit log %s: %v", in.target.ID, aErr)
	}

	runDTO := run.ToDTO()
	var tDTO *protocol.CertificateDeployTargetDTO
	if updatedTarget != nil {
		d := buildCertificateDeployTargetDTO(*updatedTarget, in.hostMap, in.certFingerprint)
		tDTO = &d
	}

	return protocol.CertificateDeployItemResult{
		TargetID:   in.target.ID,
		TargetName: in.target.Name,
		HostID:     hostID,
		HostName:   hostName,
		OK:         in.ok,
		Error:      in.errCode,
		PluginID:   in.pluginID,
		Blocked:    in.blocked,
		RolledBack: in.rolledBack,
		HTTPStatus: in.httpStatus,
		Status:     in.targetStatus,
		Message:    in.message,
		Target:     tDTO,
		Run:        &runDTO,
		AuditLog:   &auditEntry,
	}
}

func (s *Server) acquireHostDeployLock(ctx context.Context, hostID string) (func(), error) {
	key := strings.TrimSpace(hostID)
	if key == "" {
		return func() {}, nil
	}
	s.certHostDeployMu.Lock()
	if s.certHostDeployLocks == nil {
		s.certHostDeployLocks = make(map[string]chan struct{})
	}
	sem, ok := s.certHostDeployLocks[key]
	if !ok {
		sem = make(chan struct{}, 1)
		s.certHostDeployLocks[key] = sem
	}
	s.certHostDeployMu.Unlock()

	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Server) deploySingleTarget(
	ctx context.Context,
	cert *ManagedCertificateRecord,
	target CertificateDeployTargetRecord,
	bundle DecryptedCertificateBundle,
	action, auditAction, triggerSource, actor string,
	viaConfirmation bool,
) protocol.CertificateDeployItemResult {
	startedAt := s.now().UTC()

	base := certDeployOutcome{
		cert:            cert,
		target:          target,
		certFingerprint: bundle.Fingerprint,
		action:          action,
		auditAction:     auditAction,
		triggerSource:   triggerSource,
		actor:           actor,
		viaConfirmation: viaConfirmation,
		startedAt:       startedAt,
		deployedFP:      target.LastDeployedFingerprint,
		lastDeployedAt:  target.LastDeployedAt,
	}

	// Always refresh host freshness before EVERY target write and fail closed if
	// freshness sweep cannot verify disconnect state.
	if _, sweepErr := s.SweepNow(ctx); sweepErr != nil {
		msg := fmt.Sprintf("刷新受管主机在线新鲜度失败，已按安全策略中止下发：%v", sweepErr)
		out := base
		out.finishedAt = s.now().UTC()
		out.targetStatus = protocol.CertDeployTargetStatusPendingRetry
		out.targetErr = msg
		out.runStatus = protocol.CertRunStatusFailed
		out.runSummary = msg
		out.runError = msg
		out.auditResult = protocol.AuditResultFailed
		out.auditDetail = msg
		out.httpStatus = http.StatusServiceUnavailable
		out.message = msg
		return s.finalizeCertificateDeployOutcome(ctx, out)
	}

	host, hostErr := s.store.GetHost(ctx, target.HostID, startedAt)
	if hostErr != nil {
		msg := fmt.Sprintf("目标受管主机 (%s) 不存在或无法读取：%v", target.HostID, hostErr)
		out := base
		out.finishedAt = s.now().UTC()
		out.targetStatus = protocol.CertDeployTargetStatusFailed
		out.targetErr = msg
		out.runStatus = protocol.CertRunStatusFailed
		out.runSummary = msg
		out.runError = msg
		out.auditResult = protocol.AuditResultFailed
		out.auditDetail = msg
		out.httpStatus = http.StatusBadRequest
		out.message = msg
		return s.finalizeCertificateDeployOutcome(ctx, out)
	}

	base.host = host
	base.hostMap = map[string]protocol.ServerNode{host.ID: *host}

	// Disconnect write protection: NEVER touch a disconnected host; mark as
	// blocked_disconnected for automatic/manual catchup when it reconnects.
	if host.ProbeStatus == protocol.ProbeStatusDisconnected {
		msg := fmt.Sprintf("受管主机「%s」当前处于断联状态，已依据断联写保护拦截下发并标记目标「%s」为待补发。", host.Name, target.Name)
		out := base
		out.finishedAt = s.now().UTC()
		out.targetStatus = protocol.CertDeployTargetStatusBlockedDisconnected
		out.targetErr = msg
		out.runStatus = protocol.CertRunStatusBlocked
		out.runSummary = msg
		out.runError = msg
		out.auditResult = protocol.AuditResultBlocked
		out.auditDetail = msg
		out.blocked = true
		out.httpStatus = http.StatusConflict
		out.message = msg
		return s.finalizeCertificateDeployOutcome(ctx, out)
	}

	deployer, ok := LookupCertificateTargetDeployer(target.TargetType)
	if !ok {
		msg := fmt.Sprintf("未注册部署目标类型 %q 的执行适配器", target.TargetType)
		out := base
		out.finishedAt = s.now().UTC()
		out.targetStatus = protocol.CertDeployTargetStatusFailed
		out.targetErr = msg
		out.runStatus = protocol.CertRunStatusFailed
		out.runSummary = msg
		out.runError = msg
		out.auditResult = protocol.AuditResultFailed
		out.auditDetail = msg
		out.httpStatus = http.StatusBadRequest
		out.message = msg
		return s.finalizeCertificateDeployOutcome(ctx, out)
	}

	run := CertificateRunRecord{
		ID:              NewID("crun"),
		CertificateID:   cert.ID,
		TargetID:        target.ID,
		TargetName:      target.Name,
		Action:          action,
		TriggerSource:   triggerSource,
		Actor:           actor,
		Status:          protocol.CertRunStatusRunning,
		Summary:         fmt.Sprintf("正在向「%s」（%s）下发证书…", target.Name, host.Name),
		CertFingerprint: bundle.Fingerprint,
		StartedAt:       startedAt,
	}
	_, _ = s.store.CreateCertificateRun(ctx, run)

	// Serialize host-level file/panel reloads across different managed certificates
	// (1Panel already serializes via onePanelDispatch).
	if target.TargetType != protocol.CertDeployTargetTypeOnePanelSite {
		releaseHostLock, lockErr := s.acquireHostDeployLock(ctx, host.ID)
		if lockErr != nil {
			msg := fmt.Sprintf("等待受管主机「%s」下发互斥锁时上下文已取消：%v", host.Name, lockErr)
			out := base
			out.finishedAt = s.now().UTC()
			out.existingRun = &run
			out.targetStatus = protocol.CertDeployTargetStatusPendingRetry
			out.targetErr = msg
			out.runStatus = protocol.CertRunStatusFailed
			out.runSummary = msg
			out.runError = msg
			out.auditResult = protocol.AuditResultFailed
			out.auditDetail = msg
			out.httpStatus = http.StatusGatewayTimeout
			out.message = msg
			return s.finalizeCertificateDeployOutcome(ctx, out)
		}
		defer releaseHostLock()
	}

	res, deployErr := deployer.Deploy(ctx, s, host, target, bundle)
	finishedAt := s.now().UTC()
	cpSecrets := s.controlPlaneSecrets()
	cleanOutput := truncateString(scrubPrivateKeyMaterial(res.Output, bundle.PrivkeyPEM, cpSecrets...), MaxCommandOutputBytes)
	cleanSummary := scrubPrivateKeyMaterial(res.Summary, bundle.PrivkeyPEM, cpSecrets...)

	out := base
	out.finishedAt = finishedAt
	out.existingRun = &run
	out.runOutput = cleanOutput

	if deployErr != nil {
		cleanErr := scrubPrivateKeyMaterial(deployErr.Error(), bundle.PrivkeyPEM, cpSecrets...)

		var blockedErr *CertDeployBlockedError
		if errors.As(deployErr, &blockedErr) {
			nextStatus := strings.TrimSpace(blockedErr.Status)
			if nextStatus == "" {
				nextStatus = protocol.CertDeployTargetStatusFailed
			}
			httpCode := blockedErr.HTTPCode
			if httpCode == 0 {
				httpCode = http.StatusConflict
			}
			errCode := ""
			blockedPluginID := strings.TrimSpace(blockedErr.PluginID)
			if blockedPluginID != "" && httpCode == http.StatusForbidden {
				errCode = "plugin_disabled"
			}
			out.targetStatus = nextStatus
			out.targetErr = cleanErr
			out.runStatus = protocol.CertRunStatusBlocked
			out.runSummary = cleanErr
			out.runError = cleanErr
			out.auditResult = protocol.AuditResultBlocked
			out.auditDetail = cleanErr
			out.blocked = true
			out.rolledBack = res.RolledBack
			out.httpStatus = httpCode
			out.errCode = errCode
			out.pluginID = blockedPluginID
			out.message = cleanErr
			return s.finalizeCertificateDeployOutcome(ctx, out)
		}

		httpCode := http.StatusBadGateway
		if errors.Is(deployErr, ErrInvalidTarget) || errors.Is(deployErr, ErrActionRefused) {
			httpCode = http.StatusBadRequest
		}
		summary := cleanSummary
		if summary == "" {
			if res.RolledBack {
				summary = fmt.Sprintf("下发至「%s」失败，已自动回滚备份证书与私钥", target.Name)
			} else {
				summary = fmt.Sprintf("下发至「%s」失败", target.Name)
			}
		}
		out.targetStatus = protocol.CertDeployTargetStatusFailed
		out.targetErr = cleanErr
		out.runStatus = protocol.CertRunStatusFailed
		out.runSummary = summary
		out.runError = cleanErr
		out.auditResult = protocol.AuditResultFailed
		out.auditDetail = fmt.Sprintf("%s：%s", summary, cleanErr)
		out.rolledBack = res.RolledBack
		out.httpStatus = httpCode
		out.message = cleanErr
		return s.finalizeCertificateDeployOutcome(ctx, out)
	}

	// Success! Record synced fingerprint & timestamp. Never mutate probe/endpoint observations.
	fpShort := bundle.Fingerprint
	if len(fpShort) > 16 {
		fpShort = fpShort[:16]
	}
	summary := cleanSummary
	if summary == "" {
		summary = fmt.Sprintf("已成功下发证书（指纹=%s）至「%s」", fpShort, target.Name)
	}
	out.targetStatus = protocol.CertDeployTargetStatusSynced
	out.deployedFP = bundle.Fingerprint
	out.lastDeployedAt = &finishedAt
	out.targetErr = ""
	out.runStatus = protocol.CertRunStatusSuccess
	out.runSummary = summary
	out.runError = ""
	out.auditResult = protocol.AuditResultSuccess
	out.auditDetail = fmt.Sprintf("已将托管证书「%s」（指纹=%s）下发至目标「%s」（主机=%s）：%s", cert.Name, fpShort, target.Name, host.Name, summary)
	out.ok = true
	out.httpStatus = http.StatusOK
	out.message = summary
	return s.finalizeCertificateDeployOutcome(ctx, out)
}
