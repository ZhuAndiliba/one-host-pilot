package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	onboardingMinAdminKeyLen = 8
	onboardingMaxAdminKeyLen = 256
	onboardingRunnerTimeout  = 900 * time.Millisecond
)

func formatOptionalRFC3339(ts *time.Time) *string {
	if ts == nil || ts.IsZero() {
		return nil
	}
	formatted := ts.UTC().Format(time.RFC3339)
	return &formatted
}

func sanitizeOnboardingSkippedSteps(raw []string) []string {
	if len(raw) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		v := strings.TrimSpace(item)
		if v == "" || len([]rune(v)) > 64 {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
		if len(out) >= 20 {
			break
		}
	}
	return out
}

func clampOnboardingStep(step int) int {
	if step < 1 {
		return 1
	}
	if step > 4 {
		return 4
	}
	return step
}

func (s *Server) buildOnboardingStatus(ctx context.Context, rec *SystemOnboardingRecord) protocol.OnboardingStatusResponse {
	if rec == nil {
		def := DefaultSystemOnboardingRecord()
		rec = &def
	}
	s.updateOnboardingCache(rec)

	now := s.now().UTC()
	envURL := s.envProbeServerURL()
	effectiveURL := strings.TrimRight(strings.TrimSpace(rec.ProbeServerURL), "/")
	if effectiveURL == "" {
		effectiveURL = envURL
	}

	source, _, _ := s.activeAdminKeySource()

	pingCtx, pingCancel := context.WithTimeout(ctx, 1*time.Second)
	dbOK := s.store.Ping(pingCtx) == nil
	pingCancel()

	var hostCount, onlineHostCount int
	if hosts, err := s.store.ListHosts(ctx, now); err == nil {
		hostCount = len(hosts)
		for _, h := range hosts {
			if h.ProbeStatus == protocol.ProbeStatusOnline {
				onlineHostCount++
			}
		}
	}

	pubKey, _, pubErr := s.readMasterSSHPublicKey()
	masterSSHOK := pubErr == nil && pubKey != ""
	if pubErr != nil {
		pubKey = ""
	}

	claudeRunnerOK := false
	if s.claudeRunnerBaseURL() != "" {
		runnerCtx, runnerCancel := context.WithTimeout(ctx, onboardingRunnerTimeout)
		claudeRunnerOK, _ = s.checkClaudeRunnerHealth(runnerCtx)
		runnerCancel()
	}

	updatedAt := rec.UpdatedAt.UTC()
	if updatedAt.IsZero() {
		updatedAt = now
	}

	skipped := rec.SkippedSteps
	if skipped == nil {
		skipped = []string{}
	} else {
		cp := make([]string, len(skipped))
		copy(cp, skipped)
		skipped = cp
	}

	return protocol.OnboardingStatusResponse{
		Completed:                   rec.CompletedAt != nil,
		CompletedAt:                 formatOptionalRFC3339(rec.CompletedAt),
		CurrentStep:                 clampOnboardingStep(rec.CurrentStep),
		ProbeServerURL:              effectiveURL,
		EnvProbeServerURL:           envURL,
		ProbeServerURLIsPlaceholder: isPlaceholderProbeURL(effectiveURL),
		AdminKeySource:              source,
		AdminKeyUpdatedAt:           formatOptionalRFC3339(rec.AdminKeyUpdatedAt),
		SkippedSteps:                skipped,
		HostCount:                   hostCount,
		OnlineHostCount:             onlineHostCount,
		MasterSSHPubkey:             pubKey,
		Checks: protocol.OnboardingChecksDTO{
			Database:     dbOK,
			MasterSSHKey: masterSSHOK,
			ClaudeRunner: claudeRunnerOK,
		},
		UpdatedAt: updatedAt.Format(time.RFC3339),
	}
}

func (s *Server) handleGetOnboardingStatus(w http.ResponseWriter, r *http.Request) {
	rec, err := s.store.GetSystemOnboarding(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load onboarding status failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, s.buildOnboardingStatus(r.Context(), rec))
}

func (s *Server) handlePutOnboardingConfig(w http.ResponseWriter, r *http.Request) {
	var req protocol.UpdateOnboardingConfigRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	cur, err := s.store.GetSystemOnboarding(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load onboarding status failed: %v", err))
		return
	}
	s.updateOnboardingCache(cur)

	now := s.now().UTC()
	next := *cloneOnboardingRecord(cur)
	probeURLChanged := false
	keyRotated := false

	if req.ProbeServerURL != nil {
		raw := strings.TrimSpace(*req.ProbeServerURL)
		if raw == "" {
			if next.ProbeServerURL != "" {
				next.ProbeServerURL = ""
				probeURLChanged = true
			}
		} else {
			cleaned, urlErr := validateProbeServerURL(raw)
			if urlErr != nil {
				writeError(w, http.StatusBadRequest, "探针上报地址必须是以 http:// 或 https:// 开头的有效地址")
				return
			}
			if isPlaceholderProbeURL(cleaned) {
				writeError(w, http.StatusBadRequest, "请填写真实可达的主控地址，不能保留 your-master-ip 占位符")
				return
			}
			if next.ProbeServerURL != cleaned {
				next.ProbeServerURL = cleaned
				probeURLChanged = true
			}
		}
	}

	if req.CurrentStep != nil {
		next.CurrentStep = clampOnboardingStep(*req.CurrentStep)
	}

	if req.SkippedSteps != nil {
		next.SkippedSteps = sanitizeOnboardingSkippedSteps(*req.SkippedSteps)
	}

	if req.NewAdminKey != nil {
		newKey := strings.TrimSpace(*req.NewAdminKey)
		if newKey != "" {
			if len(newKey) < onboardingMinAdminKeyLen || len(newKey) > onboardingMaxAdminKeyLen {
				writeError(w, http.StatusBadRequest, "新管理密钥长度需在 8 到 256 位之间")
				return
			}

			curKeyProvided := req.CurrentAdminKey != nil && strings.TrimSpace(*req.CurrentAdminKey) != ""
			if cur.CompletedAt != nil && s.adminAuthEnabled() {
				if !curKeyProvided {
					writeError(w, http.StatusBadRequest, "修改管理密钥时必须提供当前管理密钥")
					return
				}
				if !s.verifyAdminKey(*req.CurrentAdminKey) {
					writeError(w, http.StatusUnauthorized, "当前管理密钥错误")
					return
				}
			} else if curKeyProvided && s.adminAuthEnabled() {
				if !s.verifyAdminKey(*req.CurrentAdminKey) {
					writeError(w, http.StatusUnauthorized, "当前管理密钥错误")
					return
				}
			}

			hashed, hashErr := hashAdminKey(newKey)
			if hashErr != nil {
				writeError(w, http.StatusInternalServerError, "管理密钥加密失败")
				return
			}
			ts := now
			next.AdminKeyHash = hashed
			next.AdminKeyUpdatedAt = &ts
			keyRotated = true
		}
	}

	saved, err := s.store.UpsertSystemOnboarding(r.Context(), next, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save onboarding config failed: %v", err))
		return
	}
	s.updateOnboardingCache(saved)

	if keyRotated {
		if _, cookieErr := s.setSessionCookie(w, r, now); cookieErr != nil {
			writeError(w, http.StatusInternalServerError, "管理密钥已更新，但刷新会话失败，请重新登录")
			return
		}
		_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           "admin",
			HostID:          "global",
			TargetType:      "kernel",
			TargetLabel:     "admin-auth",
			Action:          "admin_key_rotate",
			Result:          protocol.AuditResultSuccess,
			Detail:          "已通过控制台更新数据库管理密钥并刷新会话签名。",
			ViaConfirmation: false,
		})
	}
	if probeURLChanged {
		_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           "admin",
			HostID:          "global",
			TargetType:      "kernel",
			TargetLabel:     "onboarding",
			Action:          "onboarding_config_update",
			Result:          protocol.AuditResultSuccess,
			Detail:          fmt.Sprintf("已更新默认探针上报地址为 %s。", saved.ProbeServerURL),
			ViaConfirmation: false,
		})
	}

	writeJSON(w, http.StatusOK, s.buildOnboardingStatus(r.Context(), saved))
}

func (s *Server) handleCompleteOnboarding(w http.ResponseWriter, r *http.Request) {
	var req protocol.CompleteOnboardingRequest
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodyBytes))
		if err != nil {
			writeError(w, http.StatusBadRequest, "read request body failed")
			return
		}
		if len(strings.TrimSpace(string(raw))) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil && !errors.Is(err, io.EOF) {
				writeError(w, http.StatusBadRequest, "invalid JSON payload")
				return
			}
		}
	}

	cur, err := s.store.GetSystemOnboarding(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load onboarding status failed: %v", err))
		return
	}
	s.updateOnboardingCache(cur)

	now := s.now().UTC()
	next := *cloneOnboardingRecord(cur)

	if req.ProbeServerURL != nil {
		raw := strings.TrimSpace(*req.ProbeServerURL)
		if raw != "" {
			cleaned, urlErr := validateProbeServerURL(raw)
			if urlErr != nil {
				writeError(w, http.StatusBadRequest, "探针上报地址必须是以 http:// 或 https:// 开头的有效地址")
				return
			}
			if isPlaceholderProbeURL(cleaned) {
				writeError(w, http.StatusBadRequest, "完成初始化前请先配置有效的主控探针上报地址（不能保留 your-master-ip 占位符）")
				return
			}
			next.ProbeServerURL = cleaned
		}
	}

	if req.SkippedSteps != nil {
		next.SkippedSteps = sanitizeOnboardingSkippedSteps(*req.SkippedSteps)
	}

	effectiveURL := strings.TrimRight(strings.TrimSpace(next.ProbeServerURL), "/")
	if effectiveURL == "" {
		effectiveURL = s.envProbeServerURL()
	}
	if _, urlErr := validateProbeServerURL(effectiveURL); urlErr != nil || isPlaceholderProbeURL(effectiveURL) {
		writeError(w, http.StatusBadRequest, "完成初始化前请先配置有效的主控探针上报地址（不能保留 your-master-ip 占位符）")
		return
	}

	ts := now
	next.CompletedAt = &ts
	next.CurrentStep = 4

	saved, err := s.store.UpsertSystemOnboarding(r.Context(), next, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("complete onboarding failed: %v", err))
		return
	}
	s.updateOnboardingCache(saved)

	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           "admin",
		HostID:          "global",
		TargetType:      "kernel",
		TargetLabel:     "onboarding",
		Action:          "onboarding_complete",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已完成首次初始化引导（探针上报地址：%s）。", effectiveURL),
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusOK, s.buildOnboardingStatus(r.Context(), saved))
}

func (s *Server) handleReopenOnboarding(w http.ResponseWriter, r *http.Request) {
	cur, err := s.store.GetSystemOnboarding(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load onboarding status failed: %v", err))
		return
	}

	now := s.now().UTC()
	next := *cloneOnboardingRecord(cur)
	next.CompletedAt = nil
	next.CurrentStep = 1

	saved, err := s.store.UpsertSystemOnboarding(r.Context(), next, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("reopen onboarding failed: %v", err))
		return
	}
	s.updateOnboardingCache(saved)

	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           "admin",
		HostID:          "global",
		TargetType:      "kernel",
		TargetLabel:     "onboarding",
		Action:          "onboarding_reopen",
		Result:          protocol.AuditResultSuccess,
		Detail:          "已重新打开初始化引导（既有主机与配置均已保留）。",
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusOK, s.buildOnboardingStatus(r.Context(), saved))
}
