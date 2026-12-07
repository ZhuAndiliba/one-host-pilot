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

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/dnsprovider"
	"one-host-pilot/backend/internal/protocol"
)

const (
	legacyAliyunAccountID       = "dnsacc-aliyun-default"
	legacyAliyunAccountName     = "阿里云默认账号"
	legacyCloudflareAccountID   = "dnsacc-cloudflare-default"
	legacyCloudflareAccountName = "Cloudflare 默认账号"
)

// ensureLegacyDNSAccountsMigrated seamlessly migrates any previously saved
// single-account credentials in plugin_settings ('domains') into named rows in
// dns_provider_accounts and backfills legacy registered_domains ownership.
func (s *Server) ensureLegacyDNSAccountsMigrated(ctx context.Context) error {
	s.dnsMigrateMu.Lock()
	defer s.dnsMigrateMu.Unlock()

	accounts, _, err := s.store.ListDNSProviderAccounts(ctx)
	if err != nil {
		return err
	}

	hasAliyun := false
	hasCloudflare := false
	for _, a := range accounts {
		switch a.Provider {
		case string(dnsprovider.ProviderAliyun):
			hasAliyun = true
		case string(dnsprovider.ProviderCloudflare):
			hasCloudflare = true
		}
	}
	if hasAliyun && hasCloudflare {
		return nil
	}

	legacy, err := s.store.GetPluginSettings(ctx, domainsPluginID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	if legacy == nil || len(legacy.SecretsEnc) == 0 {
		return nil
	}

	now := s.now().UTC()
	if !hasAliyun && strings.TrimSpace(legacy.SecretsEnc["aliyunAccessKeyId"]) != "" && strings.TrimSpace(legacy.SecretsEnc["aliyunAccessKeySecret"]) != "" {
		rec := DNSProviderAccountRecord{
			ID:       legacyAliyunAccountID,
			Provider: string(dnsprovider.ProviderAliyun),
			Name:     legacyAliyunAccountName,
			Enabled:  true,
			SecretsEnc: map[string]string{
				"aliyunAccessKeyId":     legacy.SecretsEnc["aliyunAccessKeyId"],
				"aliyunAccessKeySecret": legacy.SecretsEnc["aliyunAccessKeySecret"],
			},
			SecretsMasked: map[string]string{
				"aliyunAccessKeyId":     legacy.SecretsMasked["aliyunAccessKeyId"],
				"aliyunAccessKeySecret": legacy.SecretsMasked["aliyunAccessKeySecret"],
			},
		}
		if _, err := s.store.UpsertDNSProviderAccount(ctx, rec, now); err != nil {
			return fmt.Errorf("auto-migrate legacy aliyun account: %w", err)
		}
		_ = s.store.BackfillLegacyDomainAccount(ctx, string(dnsprovider.ProviderAliyun), legacyAliyunAccountID, legacyAliyunAccountName, now)
	}

	if !hasCloudflare && strings.TrimSpace(legacy.SecretsEnc["cloudflareApiToken"]) != "" {
		rec := DNSProviderAccountRecord{
			ID:       legacyCloudflareAccountID,
			Provider: string(dnsprovider.ProviderCloudflare),
			Name:     legacyCloudflareAccountName,
			Enabled:  true,
			SecretsEnc: map[string]string{
				"cloudflareApiToken": legacy.SecretsEnc["cloudflareApiToken"],
			},
			SecretsMasked: map[string]string{
				"cloudflareApiToken": legacy.SecretsMasked["cloudflareApiToken"],
			},
		}
		if _, err := s.store.UpsertDNSProviderAccount(ctx, rec, now); err != nil {
			return fmt.Errorf("auto-migrate legacy cloudflare account: %w", err)
		}
		_ = s.store.BackfillLegacyDomainAccount(ctx, string(dnsprovider.ProviderCloudflare), legacyCloudflareAccountID, legacyCloudflareAccountName, now)
	}

	return nil
}

func (s *Server) clearLegacyPluginSecretsForAccount(ctx context.Context, accountID string, now time.Time) {
	if accountID != legacyAliyunAccountID && accountID != legacyCloudflareAccountID {
		return
	}
	legacy, err := s.store.GetPluginSettings(ctx, domainsPluginID)
	if err != nil || legacy == nil {
		return
	}
	changed := false
	if accountID == legacyAliyunAccountID {
		for _, k := range []string{"aliyunAccessKeyId", "aliyunAccessKeySecret"} {
			if _, ok := legacy.SecretsEnc[k]; ok {
				delete(legacy.SecretsEnc, k)
				delete(legacy.SecretsMasked, k)
				changed = true
			}
		}
	}
	if accountID == legacyCloudflareAccountID {
		if _, ok := legacy.SecretsEnc["cloudflareApiToken"]; ok {
			delete(legacy.SecretsEnc, "cloudflareApiToken")
			delete(legacy.SecretsMasked, "cloudflareApiToken")
			changed = true
		}
	}
	if changed {
		_, _ = s.store.UpsertPluginSettings(ctx, *legacy, now)
	}
}

func (s *Server) decryptDNSAccountCreds(rec *DNSProviderAccountRecord) (dnsProviderCreds, error) {
	if rec == nil || len(rec.SecretsEnc) == 0 {
		return dnsProviderCreds{}, nil
	}
	var key []byte
	decryptField := func(name string) (string, error) {
		enc := strings.TrimSpace(rec.SecretsEnc[name])
		if enc == "" {
			return "", nil
		}
		if key == nil {
			k, err := s.btSecretKey()
			if err != nil {
				return "", fmt.Errorf("OHP_SECRET_KEY unavailable: %w", err)
			}
			key = k
		}
		return btpanel.DecryptAPIKey(key, enc)
	}

	cfTok, err := decryptField("cloudflareApiToken")
	if err != nil {
		return dnsProviderCreds{}, fmt.Errorf("decrypt cloudflareApiToken: %w", err)
	}
	aliAK, err := decryptField("aliyunAccessKeyId")
	if err != nil {
		return dnsProviderCreds{}, fmt.Errorf("decrypt aliyunAccessKeyId: %w", err)
	}
	aliSK, err := decryptField("aliyunAccessKeySecret")
	if err != nil {
		return dnsProviderCreds{}, fmt.Errorf("decrypt aliyunAccessKeySecret: %w", err)
	}
	tcSID, err := decryptField("tencentCloudSecretId")
	if err != nil {
		return dnsProviderCreds{}, fmt.Errorf("decrypt tencentCloudSecretId: %w", err)
	}
	tcSKey, err := decryptField("tencentCloudSecretKey")
	if err != nil {
		return dnsProviderCreds{}, fmt.Errorf("decrypt tencentCloudSecretKey: %w", err)
	}
	dpID, err := decryptField("dnspodTokenId")
	if err != nil {
		return dnsProviderCreds{}, fmt.Errorf("decrypt dnspodTokenId: %w", err)
	}
	dpTok, err := decryptField("dnspodToken")
	if err != nil {
		return dnsProviderCreds{}, fmt.Errorf("decrypt dnspodToken: %w", err)
	}
	return dnsProviderCreds{
		CloudflareAPIToken:    strings.TrimSpace(cfTok),
		AliyunAccessKeyID:     strings.TrimSpace(aliAK),
		AliyunAccessKeySecret: strings.TrimSpace(aliSK),
		TencentCloudSecretID:  strings.TrimSpace(tcSID),
		TencentCloudSecretKey: strings.TrimSpace(tcSKey),
		DNSPodTokenID:         strings.TrimSpace(dpID),
		DNSPodToken:           strings.TrimSpace(dpTok),
	}, nil
}

// requireDNSAccountPoolEnabled grants access to the shared DNS provider account
// pool whenever EITHER `domains` OR `certificates` is enabled. When both plugins
// are disabled, it writes HTTP 403 plugin_disabled and returns false.
func (s *Server) requireDNSAccountPoolEnabled(w http.ResponseWriter, r *http.Request) bool {
	domainsOn, err := s.store.IsPluginEnabled(r.Context(), domainsPluginID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to verify domains plugin state")
		return false
	}
	if domainsOn {
		return true
	}
	certsOn, err := s.store.IsPluginEnabled(r.Context(), certificatesPluginID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to verify certificates plugin state")
		return false
	}
	if certsOn {
		return true
	}
	writeJSON(w, http.StatusForbidden, map[string]any{
		"ok":        false,
		"error":     "plugin_disabled",
		"pluginId":  domainsPluginID,
		"pluginIds": []string{domainsPluginID, certificatesPluginID},
		"message":   "域名资产与自动证书插件均已停用，无法访问共享 DNS 账号池。",
	})
	return false
}

func formatDNSAccountCertRefSummary(refs []protocol.DNSAccountCertificateRef) string {
	if len(refs) == 0 {
		return ""
	}
	parts := make([]string, 0, len(refs))
	for _, ref := range refs {
		label := strings.TrimSpace(ref.CertificateName)
		if label == "" {
			label = ref.CertificateID
		} else if ref.CertificateID != "" {
			label = fmt.Sprintf("%s (%s)", label, ref.CertificateID)
		}
		if ref.Usage == "cname_delegation" {
			label += " [DNS 验证委派]"
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, "、")
}

// ============================================================================
// GET /api/v1/dns/accounts & GET /api/v1/domains/accounts
// ============================================================================

func (s *Server) handleListDNSProviderAccounts(w http.ResponseWriter, r *http.Request) {
	if !s.requireDNSAccountPoolEnabled(w, r) {
		return
	}
	if err := s.ensureLegacyDNSAccountsMigrated(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("migrate legacy dns accounts failed: %v", err))
		return
	}

	records, counts, err := s.store.ListDNSProviderAccounts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list dns provider accounts failed: %v", err))
		return
	}
	certCounts, err := s.store.CountDNSAccountCertificateRefs(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("count dns account certificate refs failed: %v", err))
		return
	}
	dtos := make([]protocol.DNSProviderAccountDTO, 0, len(records))
	for i := range records {
		dtos = append(dtos, records[i].ToDTO(counts[records[i].ID], certCounts[records[i].ID]))
	}
	writeJSON(w, http.StatusOK, protocol.DNSProviderAccountsPayload{
		Accounts: dtos,
	})
}

// ============================================================================
// POST /api/v1/dns/accounts & POST /api/v1/domains/accounts
// ============================================================================

func (s *Server) handleCreateDNSProviderAccount(w http.ResponseWriter, r *http.Request) {
	if !s.requireDNSAccountPoolEnabled(w, r) {
		return
	}
	_ = s.ensureLegacyDNSAccountsMigrated(r.Context())

	var req protocol.UpsertDNSProviderAccountRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if !isSupportedDNSProvider(provider) {
		writeError(w, http.StatusBadRequest, "provider must be cloudflare, aliyun, tencentcloud, or dnspod")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "账号名称不能为空")
		return
	}
	if len([]rune(name)) > 64 {
		writeError(w, http.StatusBadRequest, "账号名称不能超过 64 个字符")
		return
	}
	note := strings.TrimSpace(req.Note)
	if len([]rune(note)) > 200 {
		writeError(w, http.StatusBadRequest, "备注不能超过 200 个字符")
		return
	}

	key, err := s.btSecretKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "OHP_SECRET_KEY 未配置，无法加密凭据")
		return
	}

	encMap := make(map[string]string)
	maskedMap := make(map[string]string)
	switch provider {
	case string(dnsprovider.ProviderCloudflare):
		tok := strings.TrimSpace(req.CloudflareAPIToken)
		if tok == "" {
			writeError(w, http.StatusBadRequest, "请填写 Cloudflare API Token")
			return
		}
		enc, err := btpanel.EncryptAPIKey(key, tok)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "加密 Cloudflare API Token 失败")
			return
		}
		encMap["cloudflareApiToken"] = enc
		maskedMap["cloudflareApiToken"] = btpanel.MaskAPIKey(tok)

	case string(dnsprovider.ProviderAliyun):
		ak := strings.TrimSpace(req.AliyunAccessKeyID)
		sk := strings.TrimSpace(req.AliyunAccessKeySecret)
		if ak == "" || sk == "" {
			writeError(w, http.StatusBadRequest, "请填写阿里云 AccessKey ID 与 AccessKey Secret")
			return
		}
		encAK, err := btpanel.EncryptAPIKey(key, ak)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "加密 AccessKey ID 失败")
			return
		}
		encSK, err := btpanel.EncryptAPIKey(key, sk)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "加密 AccessKey Secret 失败")
			return
		}
		encMap["aliyunAccessKeyId"] = encAK
		encMap["aliyunAccessKeySecret"] = encSK
		maskedMap["aliyunAccessKeyId"] = btpanel.MaskAPIKey(ak)
		maskedMap["aliyunAccessKeySecret"] = btpanel.MaskAPIKey(sk)

	case string(dnsprovider.ProviderTencentCloud):
		sid := strings.TrimSpace(req.TencentCloudSecretID)
		skey := strings.TrimSpace(req.TencentCloudSecretKey)
		if sid == "" || skey == "" {
			writeError(w, http.StatusBadRequest, "请填写腾讯云 SecretId 与 SecretKey")
			return
		}
		encSID, err := btpanel.EncryptAPIKey(key, sid)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "加密腾讯云 SecretId 失败")
			return
		}
		encSKey, err := btpanel.EncryptAPIKey(key, skey)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "加密腾讯云 SecretKey 失败")
			return
		}
		encMap["tencentCloudSecretId"] = encSID
		encMap["tencentCloudSecretKey"] = encSKey
		maskedMap["tencentCloudSecretId"] = btpanel.MaskAPIKey(sid)
		maskedMap["tencentCloudSecretKey"] = btpanel.MaskAPIKey(skey)

	case string(dnsprovider.ProviderDNSPod):
		tid := strings.TrimSpace(req.DNSPodTokenID)
		tok := strings.TrimSpace(req.DNSPodToken)
		if tid == "" || tok == "" {
			writeError(w, http.StatusBadRequest, "请填写 DNSPod Token ID 与 Token")
			return
		}
		encTID, err := btpanel.EncryptAPIKey(key, tid)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "加密 DNSPod Token ID 失败")
			return
		}
		encTok, err := btpanel.EncryptAPIKey(key, tok)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "加密 DNSPod Token 失败")
			return
		}
		encMap["dnspodTokenId"] = encTID
		encMap["dnspodToken"] = encTok
		maskedMap["dnspodTokenId"] = btpanel.MaskAPIKey(tid)
		maskedMap["dnspodToken"] = btpanel.MaskAPIKey(tok)
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	now := s.now().UTC()

	saved, err := s.store.UpsertDNSProviderAccount(r.Context(), DNSProviderAccountRecord{
		ID:            NewID("dnsacc"),
		Provider:      provider,
		Name:          name,
		Note:          note,
		Enabled:       enabled,
		SecretsEnc:    encMap,
		SecretsMasked: maskedMap,
	}, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save dns provider account failed: %v", err))
		return
	}

	dto := saved.ToDTO(0, 0)
	var maskedPreview string
	switch provider {
	case string(dnsprovider.ProviderCloudflare):
		maskedPreview = dto.SecretsMasked["cloudflareApiToken"]
	case string(dnsprovider.ProviderAliyun):
		maskedPreview = dto.SecretsMasked["aliyunAccessKeyId"]
	case string(dnsprovider.ProviderTencentCloud):
		maskedPreview = dto.SecretsMasked["tencentCloudSecretId"]
	case string(dnsprovider.ProviderDNSPod):
		maskedPreview = dto.SecretsMasked["dnspodTokenId"]
	}
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          "global",
		TargetType:      "domain",
		TargetLabel:     fmt.Sprintf("%s (%s)", saved.Name, saved.Provider),
		Action:          "dns_account_create",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已新增 %s 域名商账号「%s」（ID=%s，密钥=%s）。", saved.Provider, saved.Name, saved.ID, maskedPreview),
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusCreated, protocol.DNSProviderAccountMutationResponse{
		OK:       true,
		Account:  &dto,
		AuditLog: &auditEntry,
		Message:  fmt.Sprintf("已添加账号「%s」", saved.Name),
	})
}

// ============================================================================
// PUT /api/v1/dns/accounts/{id} & PUT /api/v1/domains/accounts/{id}
// ============================================================================

func (s *Server) handleUpdateDNSProviderAccount(w http.ResponseWriter, r *http.Request) {
	if !s.requireDNSAccountPoolEnabled(w, r) {
		return
	}
	_ = s.ensureLegacyDNSAccountsMigrated(r.Context())

	accountID := strings.TrimSpace(r.PathValue("id"))
	existing, err := s.store.GetDNSProviderAccount(r.Context(), accountID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "dns provider account not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load dns provider account failed: %v", err))
		return
	}

	var req protocol.UpsertDNSProviderAccountRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = existing.Name
	}
	if len([]rune(name)) > 64 {
		writeError(w, http.StatusBadRequest, "账号名称不能超过 64 个字符")
		return
	}
	note := strings.TrimSpace(req.Note)
	if len([]rune(note)) > 200 {
		writeError(w, http.StatusBadRequest, "备注不能超过 200 个字符")
		return
	}
	enabled := existing.Enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	nextEnc := make(map[string]string, len(existing.SecretsEnc))
	nextMasked := make(map[string]string, len(existing.SecretsMasked))
	for k, v := range existing.SecretsEnc {
		nextEnc[k] = v
	}
	for k, v := range existing.SecretsMasked {
		nextMasked[k] = v
	}

	var secretKey []byte
	encryptInto := func(field, plain string) error {
		if strings.TrimSpace(plain) == "" {
			return nil
		}
		if secretKey == nil {
			k, err := s.btSecretKey()
			if err != nil {
				return errors.New("OHP_SECRET_KEY 未配置，无法加密凭据")
			}
			secretKey = k
		}
		enc, err := btpanel.EncryptAPIKey(secretKey, plain)
		if err != nil {
			return fmt.Errorf("加密 %s 失败", field)
		}
		nextEnc[field] = enc
		nextMasked[field] = btpanel.MaskAPIKey(plain)
		return nil
	}

	rotated := []string{}
	switch existing.Provider {
	case string(dnsprovider.ProviderCloudflare):
		if tok := strings.TrimSpace(req.CloudflareAPIToken); tok != "" {
			if err := encryptInto("cloudflareApiToken", tok); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			rotated = append(rotated, "cloudflareApiToken")
		}
	case string(dnsprovider.ProviderAliyun):
		if ak := strings.TrimSpace(req.AliyunAccessKeyID); ak != "" {
			if err := encryptInto("aliyunAccessKeyId", ak); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			rotated = append(rotated, "aliyunAccessKeyId")
		}
		if sk := strings.TrimSpace(req.AliyunAccessKeySecret); sk != "" {
			if err := encryptInto("aliyunAccessKeySecret", sk); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			rotated = append(rotated, "aliyunAccessKeySecret")
		}
	case string(dnsprovider.ProviderTencentCloud):
		if sid := strings.TrimSpace(req.TencentCloudSecretID); sid != "" {
			if err := encryptInto("tencentCloudSecretId", sid); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			rotated = append(rotated, "tencentCloudSecretId")
		}
		if skey := strings.TrimSpace(req.TencentCloudSecretKey); skey != "" {
			if err := encryptInto("tencentCloudSecretKey", skey); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			rotated = append(rotated, "tencentCloudSecretKey")
		}
	case string(dnsprovider.ProviderDNSPod):
		if tid := strings.TrimSpace(req.DNSPodTokenID); tid != "" {
			if err := encryptInto("dnspodTokenId", tid); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			rotated = append(rotated, "dnspodTokenId")
		}
		if tok := strings.TrimSpace(req.DNSPodToken); tok != "" {
			if err := encryptInto("dnspodToken", tok); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			rotated = append(rotated, "dnspodToken")
		}
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	now := s.now().UTC()

	saved, err := s.store.UpsertDNSProviderAccount(r.Context(), DNSProviderAccountRecord{
		ID:            existing.ID,
		Provider:      existing.Provider,
		Name:          name,
		Note:          note,
		Enabled:       enabled,
		SecretsEnc:    nextEnc,
		SecretsMasked: nextMasked,
	}, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("update dns provider account failed: %v", err))
		return
	}

	_, counts, _ := s.store.ListDNSProviderAccounts(r.Context())
	certCounts, _ := s.store.CountDNSAccountCertificateRefs(r.Context())
	dto := saved.ToDTO(counts[saved.ID], certCounts[saved.ID])

	detail := fmt.Sprintf("已更新 %s 账号「%s」（启用=%t）。", saved.Provider, saved.Name, saved.Enabled)
	if len(rotated) > 0 {
		detail = fmt.Sprintf("已更新 %s 账号「%s」（启用=%t，已轮换密钥=[%s]）。", saved.Provider, saved.Name, saved.Enabled, strings.Join(rotated, ","))
	}
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          "global",
		TargetType:      "domain",
		TargetLabel:     fmt.Sprintf("%s (%s)", saved.Name, saved.Provider),
		Action:          "dns_account_update",
		Result:          protocol.AuditResultSuccess,
		Detail:          detail,
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusOK, protocol.DNSProviderAccountMutationResponse{
		OK:       true,
		Account:  &dto,
		AuditLog: &auditEntry,
		Message:  fmt.Sprintf("已更新账号「%s」", saved.Name),
	})
}

// ============================================================================
// DELETE /api/v1/dns/accounts/{id} & DELETE /api/v1/domains/accounts/{id}
// ============================================================================

func (s *Server) handleDeleteDNSProviderAccount(w http.ResponseWriter, r *http.Request) {
	if !s.requireDNSAccountPoolEnabled(w, r) {
		return
	}
	_ = s.ensureLegacyDNSAccountsMigrated(r.Context())

	accountID := strings.TrimSpace(r.PathValue("id"))
	existing, err := s.store.GetDNSProviderAccount(r.Context(), accountID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "dns provider account not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load dns provider account failed: %v", err))
		return
	}

	var req protocol.DeleteDNSProviderAccountRequest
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

	// Reference protection: refuse deleting any shared DNS account still referenced
	// by managed certificates or DNS validation delegation rules.
	certRefs, err := s.store.ListDNSAccountCertificateRefs(r.Context(), existing.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("check dns account certificate references failed: %v", err))
		return
	}
	if len(certRefs) > 0 {
		refSummary := formatDNSAccountCertRefSummary(certRefs)
		msg := fmt.Sprintf("该 DNS 账号仍被 %d 条托管证书或 DNS 验证委派规则引用（%s），请先解绑后再删除。", len(certRefs), refSummary)
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          "global",
			TargetType:      "domain",
			TargetLabel:     fmt.Sprintf("%s (%s)", existing.Name, existing.Provider),
			Action:          "dns_account_delete",
			Result:          protocol.AuditResultBlocked,
			Detail:          msg,
			ViaConfirmation: req.ViaConfirmation,
		})
		writeJSON(w, http.StatusConflict, protocol.DNSProviderAccountMutationResponse{
			OK:                       false,
			ReferencedByCertificates: certRefs,
			AuditLog:                 &auditEntry,
			Message:                  msg,
		})
		return
	}

	if !req.ViaConfirmation {
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          "global",
			TargetType:      "domain",
			TargetLabel:     fmt.Sprintf("%s (%s)", existing.Name, existing.Provider),
			Action:          "dns_account_delete",
			Result:          protocol.AuditResultBlocked,
			Detail:          "执行「删除域名商账号」前需要完成二次确认，本次操作已取消。",
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, protocol.DNSProviderAccountMutationResponse{
			OK:       false,
			AuditLog: &auditEntry,
			Message:  "执行「删除域名商账号」前需要完成二次确认，本次操作已取消。",
		})
		return
	}

	if err := s.store.DeleteDNSProviderAccount(r.Context(), existing.ID, now); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "dns provider account not found")
			return
		}
		if errors.Is(err, ErrResourceInUse) {
			latestRefs, _ := s.store.ListDNSAccountCertificateRefs(r.Context(), existing.ID)
			msg := "该 DNS 账号仍被托管证书或 DNS 验证委派规则引用，请先解绑后再删除。"
			if len(latestRefs) > 0 {
				msg = fmt.Sprintf("该 DNS 账号仍被 %d 条托管证书或 DNS 验证委派规则引用（%s），请先解绑后再删除。", len(latestRefs), formatDNSAccountCertRefSummary(latestRefs))
			}
			auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
				ID:              NewID("aud"),
				CreatedAt:       now,
				Actor:           actor,
				HostID:          "global",
				TargetType:      "domain",
				TargetLabel:     fmt.Sprintf("%s (%s)", existing.Name, existing.Provider),
				Action:          "dns_account_delete",
				Result:          protocol.AuditResultBlocked,
				Detail:          msg,
				ViaConfirmation: req.ViaConfirmation,
			})
			writeJSON(w, http.StatusConflict, protocol.DNSProviderAccountMutationResponse{
				OK:                       false,
				ReferencedByCertificates: latestRefs,
				AuditLog:                 &auditEntry,
				Message:                  msg,
			})
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("delete dns provider account failed: %v", err))
		return
	}
	s.clearLegacyPluginSecretsForAccount(r.Context(), existing.ID, now)

	dto := existing.ToDTO(0, 0)
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          "global",
		TargetType:      "domain",
		TargetLabel:     fmt.Sprintf("%s (%s)", existing.Name, existing.Provider),
		Action:          "dns_account_delete",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已删除 %s 账号「%s」（ID=%s），已解绑其关联域名并清理对应缓存记录。", existing.Provider, existing.Name, existing.ID),
		ViaConfirmation: true,
	})

	writeJSON(w, http.StatusOK, protocol.DNSProviderAccountMutationResponse{
		OK:       true,
		Account:  &dto,
		AuditLog: &auditEntry,
		Message:  fmt.Sprintf("已删除账号「%s」", existing.Name),
	})
}

// ============================================================================
// POST /api/v1/dns/accounts/{id}/test & POST /api/v1/domains/accounts/{id}/test
// ============================================================================

func (s *Server) handleTestDNSProviderAccount(w http.ResponseWriter, r *http.Request) {
	if !s.requireDNSAccountPoolEnabled(w, r) {
		return
	}
	_ = s.ensureLegacyDNSAccountsMigrated(r.Context())

	accountID := strings.TrimSpace(r.PathValue("id"))
	acct, err := s.store.GetDNSProviderAccount(r.Context(), accountID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "dns provider account not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load dns provider account failed: %v", err))
		return
	}

	var req protocol.TestDNSProvidersRequest
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
	}

	item := s.testSavedDNSAccount(r.Context(), acct, req)
	writeJSON(w, http.StatusOK, protocol.TestDNSProvidersResponse{
		OK:      item.OK,
		Results: []protocol.DNSProviderTestItem{item},
	})
}

func (s *Server) testSavedDNSAccount(ctx context.Context, acct *DNSProviderAccountRecord, overrides protocol.TestDNSProvidersRequest) protocol.DNSProviderTestItem {
	creds, err := s.decryptDNSAccountCreds(acct)
	if err != nil {
		return protocol.DNSProviderTestItem{
			Provider:    acct.Provider,
			AccountID:   acct.ID,
			AccountName: acct.Name,
			Configured:  true,
			OK:          false,
			Message:     "解密账号凭据失败",
		}
	}

	hasOverride := false
	if v := strings.TrimSpace(overrides.CloudflareAPIToken); v != "" {
		creds.CloudflareAPIToken = v
		hasOverride = true
	}
	if v := strings.TrimSpace(overrides.AliyunAccessKeyID); v != "" {
		creds.AliyunAccessKeyID = v
		hasOverride = true
	}
	if v := strings.TrimSpace(overrides.AliyunAccessKeySecret); v != "" {
		creds.AliyunAccessKeySecret = v
		hasOverride = true
	}
	if v := strings.TrimSpace(overrides.TencentCloudSecretID); v != "" {
		creds.TencentCloudSecretID = v
		hasOverride = true
	}
	if v := strings.TrimSpace(overrides.TencentCloudSecretKey); v != "" {
		creds.TencentCloudSecretKey = v
		hasOverride = true
	}
	if v := strings.TrimSpace(overrides.DNSPodTokenID); v != "" {
		creds.DNSPodTokenID = v
		hasOverride = true
	}
	if v := strings.TrimSpace(overrides.DNSPodToken); v != "" {
		creds.DNSPodToken = v
		hasOverride = true
	}

	kind := dnsprovider.ProviderKind(acct.Provider)
	prov, err := s.dnsProviderFactory(kind, creds)
	if err != nil {
		msg := scrubCredsFromError(err, creds)
		if !hasOverride {
			_ = s.store.UpdateDNSProviderAccountTestResult(ctx, acct.ID, s.now().UTC(), false, msg)
		}
		return protocol.DNSProviderTestItem{
			Provider:    acct.Provider,
			AccountID:   acct.ID,
			AccountName: acct.Name,
			Configured:  true,
			OK:          false,
			Message:     msg,
		}
	}

	testCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	vr := prov.VerifyCredentials(testCtx)
	cancel()

	if !hasOverride {
		_ = s.store.UpdateDNSProviderAccountTestResult(ctx, acct.ID, s.now().UTC(), vr.OK, vr.Message)
	}

	item := protocol.DNSProviderTestItem{
		Provider:    acct.Provider,
		AccountID:   acct.ID,
		AccountName: acct.Name,
		Configured:  true,
		OK:          vr.OK,
		ZoneCount:   vr.ZoneCount,
		LatencyMs:   vr.LatencyMs,
		Message:     vr.Message,
	}
	if kind == dnsprovider.ProviderAliyun {
		b := vr.DomainAPIOK
		item.DomainAPIOK = &b
	}
	return item
}
