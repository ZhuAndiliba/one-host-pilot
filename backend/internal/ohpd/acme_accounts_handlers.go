package ohpd

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/protocol"
)

func normalizeACMECAProvider(raw string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return protocol.ACMECAProviderLetsEncrypt, true
	}
	switch v {
	case protocol.ACMECAProviderLetsEncrypt,
		protocol.ACMECAProviderLetsEncryptStaging,
		protocol.ACMECAProviderZeroSSL,
		protocol.ACMECAProviderGoogle,
		protocol.ACMECAProviderCustom:
		return v, true
	default:
		return "", false
	}
}

func defaultACMEDirectoryURL(caProvider string) string {
	switch caProvider {
	case protocol.ACMECAProviderLetsEncrypt:
		return protocol.ACMEDirectoryLetsEncrypt
	case protocol.ACMECAProviderLetsEncryptStaging:
		return protocol.ACMEDirectoryLetsEncryptStaging
	case protocol.ACMECAProviderZeroSSL:
		return protocol.ACMEDirectoryZeroSSL
	case protocol.ACMECAProviderGoogle:
		return protocol.ACMEDirectoryGoogle
	default:
		return ""
	}
}

func defaultACMEAccountName(caProvider string) string {
	switch caProvider {
	case protocol.ACMECAProviderLetsEncrypt:
		return "Let's Encrypt 默认账户"
	case protocol.ACMECAProviderLetsEncryptStaging:
		return "Let's Encrypt Staging"
	case protocol.ACMECAProviderZeroSSL:
		return "ZeroSSL 账户"
	case protocol.ACMECAProviderGoogle:
		return "Google Trust Services"
	default:
		return "自定义 ACME 账户"
	}
}

func caProviderRequiresEAB(caProvider string) bool {
	return caProvider == protocol.ACMECAProviderZeroSSL || caProvider == protocol.ACMECAProviderGoogle
}

func validateACMEHTTPSURL(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "", errors.New("ACME Directory URL 不能为空")
	}
	if len(clean) > 512 || strings.ContainsAny(clean, " \t\r\n") {
		return "", errors.New("ACME Directory URL 格式无效")
	}
	u, err := url.Parse(clean)
	if err != nil {
		return "", errors.New("ACME Directory URL 解析失败")
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return "", errors.New("ACME Directory URL 必须使用 https:// 协议")
	}
	if u.User != nil {
		return "", errors.New("ACME Directory URL 不允许包含内嵌凭据")
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return "", errors.New("ACME Directory URL 缺少有效主机名")
	}
	u.Scheme = "https"
	return u.String(), nil
}

func validateACMEEmail(raw string) (string, error) {
	email := strings.TrimSpace(raw)
	if email == "" {
		return "", errors.New("联系邮箱不能为空")
	}
	if len(email) > 254 || strings.ContainsAny(email, " \t\r\n<>") {
		return "", errors.New("联系邮箱格式无效")
	}
	parts := strings.Split(email, "@")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", errors.New("联系邮箱格式无效")
	}
	domain := parts[1]
	if !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", errors.New("联系邮箱域名格式无效")
	}
	return email, nil
}

func validateEABField(raw, label string) (string, error) {
	v := strings.TrimSpace(raw)
	if len(v) > 4096 || strings.ContainsAny(v, " \t\r\n") {
		return "", fmt.Errorf("%s 格式无效", label)
	}
	return v, nil
}

func generateEncryptedACMEAccountKey(secretKey []byte) (encPEM string, masked string, err error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("generate acme account key: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", "", fmt.Errorf("marshal acme account key: %w", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: der,
	})
	enc, err := btpanel.EncryptAPIKey(secretKey, string(pemBytes))
	if err != nil {
		return "", "", fmt.Errorf("encrypt acme account key: %w", err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return "", "", fmt.Errorf("marshal acme public key: %w", err)
	}
	sum := sha256.Sum256(spki)
	hexSum := hex.EncodeToString(sum[:])
	mask := fmt.Sprintf("ECDSA-P256 · sha256:%s...%s", hexSum[:6], hexSum[len(hexSum)-6:])
	return enc, mask, nil
}

// decryptACMEAccountSecrets decrypts the persisted ACME account private key and
// optional EAB HMAC key using OHP_SECRET_KEY for ACME client operations.
func (s *Server) decryptACMEAccountSecrets(rec *ACMEAccountRecord) (crypto.Signer, string, error) {
	if rec == nil {
		return nil, "", errors.New("acme account is nil")
	}
	key, err := s.btSecretKey()
	if err != nil {
		return nil, "", fmt.Errorf("OHP_SECRET_KEY unavailable: %w", err)
	}
	pemStr, err := btpanel.DecryptAPIKey(key, rec.AccountKeyEnc)
	if err != nil {
		return nil, "", fmt.Errorf("decrypt acme account private key: %w", err)
	}
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, "", errors.New("stored acme account private key is not valid PEM")
	}
	var signer crypto.Signer
	if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		s, ok := parsed.(crypto.Signer)
		if !ok {
			return nil, "", errors.New("stored acme account key is not a signer")
		}
		signer = s
	} else if ecKey, ecErr := x509.ParseECPrivateKey(block.Bytes); ecErr == nil {
		signer = ecKey
	} else {
		return nil, "", fmt.Errorf("parse acme account private key: %w", err)
	}

	var eabHMAC string
	if enc := strings.TrimSpace(rec.EABHMACKeyEnc); enc != "" {
		plain, err := btpanel.DecryptAPIKey(key, enc)
		if err != nil {
			return nil, "", fmt.Errorf("decrypt acme eab hmac key: %w", err)
		}
		eabHMAC = strings.TrimSpace(plain)
	}
	return signer, eabHMAC, nil
}

// ============================================================================
// GET /api/v1/certificates/acme-accounts
// ============================================================================

func (s *Server) handleListACMEAccounts(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	records, err := s.store.ListACMEAccounts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list acme accounts failed: %v", err))
		return
	}
	certCounts, err := s.store.CountACMEAccountCertificates(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("count acme account certificates failed: %v", err))
		return
	}
	dtos := make([]protocol.ACMEAccountDTO, 0, len(records))
	for i := range records {
		dtos = append(dtos, records[i].ToDTO(certCounts[records[i].ID]))
	}
	writeJSON(w, http.StatusOK, protocol.ACMEAccountsPayload{
		Accounts: dtos,
	})
}

// ============================================================================
// POST /api/v1/certificates/acme-accounts
// ============================================================================

func (s *Server) handleCreateACMEAccount(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}

	var req protocol.UpsertACMEAccountRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	caProvider, ok := normalizeACMECAProvider(req.CAProvider)
	if !ok {
		writeError(w, http.StatusBadRequest, "caProvider 必须为 letsencrypt、letsencrypt_staging、zerossl、google 或 custom")
		return
	}
	email, err := validateACMEEmail(req.Email)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = defaultACMEAccountName(caProvider)
	}
	if len([]rune(name)) > 64 {
		writeError(w, http.StatusBadRequest, "账户名称不能超过 64 个字符")
		return
	}

	rawDir := strings.TrimSpace(req.DirectoryURL)
	if caProvider != protocol.ACMECAProviderCustom {
		pinned := defaultACMEDirectoryURL(caProvider)
		if rawDir != "" && rawDir != pinned {
			writeError(w, http.StatusBadRequest, "内置 CA 账户不允许自定义 Directory URL，如需指定目录地址请选择 custom 类型")
			return
		}
		rawDir = pinned
	}
	directoryURL, err := validateACMEHTTPSURL(rawDir)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	eabKID, err := validateEABField(req.EABKID, "EAB KID")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	eabHMAC, err := validateEABField(req.EABHMACKey, "EAB HMAC 密钥")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if caProviderRequiresEAB(caProvider) {
		if eabKID == "" || eabHMAC == "" {
			writeError(w, http.StatusBadRequest, "ZeroSSL 与 Google Trust Services 必须完整填写 EAB KID 与 EAB HMAC 密钥")
			return
		}
	} else if (eabKID == "") != (eabHMAC == "") {
		writeError(w, http.StatusBadRequest, "填写 EAB 凭据时需同时提供 EAB KID 与 EAB HMAC 密钥")
		return
	}

	secretKey, err := s.btSecretKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "OHP_SECRET_KEY 未配置，无法加密 ACME 账户私钥")
		return
	}

	accountKeyEnc, accountKeyMasked, err := generateEncryptedACMEAccountKey(secretKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成并加密 ACME 账户私钥失败")
		return
	}

	var eabHMACEnc, eabHMACMasked string
	if eabHMAC != "" {
		enc, err := btpanel.EncryptAPIKey(secretKey, eabHMAC)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "加密 EAB HMAC 密钥失败")
			return
		}
		eabHMACEnc = enc
		eabHMACMasked = btpanel.MaskAPIKey(eabHMAC)
	}

	existingList, err := s.store.ListACMEAccounts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list existing acme accounts failed: %v", err))
		return
	}
	isDefault := len(existingList) == 0
	if req.IsDefault != nil {
		isDefault = *req.IsDefault
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	now := s.now().UTC()

	saved, err := s.store.UpsertACMEAccount(r.Context(), ACMEAccountRecord{
		ID:               NewID("acme"),
		Name:             name,
		CAProvider:       caProvider,
		DirectoryURL:     directoryURL,
		Email:            email,
		EABKID:           eabKID,
		EABHMACKeyEnc:    eabHMACEnc,
		EABHMACKeyMasked: eabHMACMasked,
		AccountKeyEnc:    accountKeyEnc,
		AccountKeyMasked: accountKeyMasked,
		IsDefault:        isDefault,
		Status:           protocol.ACMEAccountStatusReady,
	}, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save acme account failed: %v", err))
		return
	}

	dto := saved.ToDTO(0)
	detail := fmt.Sprintf("已新增 %s ACME 账户「%s」（ID=%s，邮箱=%s，私钥=%s）。", saved.CAProvider, saved.Name, saved.ID, saved.Email, saved.AccountKeyMasked)
	if saved.EABKID != "" {
		detail = fmt.Sprintf("已新增 %s ACME 账户「%s」（ID=%s，邮箱=%s，EAB=%s，私钥=%s）。", saved.CAProvider, saved.Name, saved.ID, saved.Email, saved.EABHMACKeyMasked, saved.AccountKeyMasked)
	}
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          "global",
		TargetType:      "certificate",
		TargetLabel:     fmt.Sprintf("%s (%s)", saved.Name, saved.CAProvider),
		Action:          "acme_account_create",
		Result:          protocol.AuditResultSuccess,
		Detail:          detail,
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusCreated, protocol.ACMEAccountMutationResponse{
		OK:       true,
		Account:  &dto,
		AuditLog: &auditEntry,
		Message:  fmt.Sprintf("已创建 ACME 账户「%s」", saved.Name),
	})
}

// ============================================================================
// PUT /api/v1/certificates/acme-accounts/{id}
// ============================================================================

func (s *Server) handleUpdateACMEAccount(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}

	accountID := strings.TrimSpace(r.PathValue("id"))
	existing, err := s.store.GetACMEAccount(r.Context(), accountID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "acme account not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load acme account failed: %v", err))
		return
	}

	var req protocol.UpsertACMEAccountRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = existing.Name
	}
	if len([]rune(name)) > 64 {
		writeError(w, http.StatusBadRequest, "账户名称不能超过 64 个字符")
		return
	}

	email := existing.Email
	if strings.TrimSpace(req.Email) != "" {
		validEmail, err := validateACMEEmail(req.Email)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		email = validEmail
	}

	directoryURL := existing.DirectoryURL
	accountURI := existing.AccountURI
	status := existing.Status
	lastError := existing.LastError
	if rawDir := strings.TrimSpace(req.DirectoryURL); rawDir != "" {
		if existing.CAProvider != protocol.ACMECAProviderCustom {
			pinned := defaultACMEDirectoryURL(existing.CAProvider)
			if rawDir != pinned && rawDir != existing.DirectoryURL {
				writeError(w, http.StatusBadRequest, "内置 CA 账户不允许修改 Directory URL")
				return
			}
		} else {
			validatedDir, err := validateACMEHTTPSURL(rawDir)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			if validatedDir != existing.DirectoryURL {
				directoryURL = validatedDir
				// Directory changed -> clear previous registration URI so next issuance registers cleanly.
				accountURI = ""
				status = protocol.ACMEAccountStatusReady
				lastError = ""
			}
		}
	}

	eabKID := existing.EABKID
	eabHMACEnc := existing.EABHMACKeyEnc
	eabHMACMasked := existing.EABHMACKeyMasked
	rotatedEAB := false

	if req.ClearEAB {
		if caProviderRequiresEAB(existing.CAProvider) {
			writeError(w, http.StatusBadRequest, "ZeroSSL 与 Google Trust Services 必须保留 EAB 凭据")
			return
		}
		eabKID = ""
		eabHMACEnc = ""
		eabHMACMasked = ""
	} else {
		if rawKID := strings.TrimSpace(req.EABKID); rawKID != "" {
			validKID, err := validateEABField(rawKID, "EAB KID")
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			eabKID = validKID
		}
		if rawHMAC := strings.TrimSpace(req.EABHMACKey); rawHMAC != "" {
			validHMAC, err := validateEABField(rawHMAC, "EAB HMAC 密钥")
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			secretKey, err := s.btSecretKey()
			if err != nil {
				writeError(w, http.StatusInternalServerError, "OHP_SECRET_KEY 未配置，无法加密 EAB HMAC 密钥")
				return
			}
			enc, err := btpanel.EncryptAPIKey(secretKey, validHMAC)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "加密 EAB HMAC 密钥失败")
				return
			}
			eabHMACEnc = enc
			eabHMACMasked = btpanel.MaskAPIKey(validHMAC)
			rotatedEAB = true
		}
		if caProviderRequiresEAB(existing.CAProvider) && (eabKID == "" || eabHMACEnc == "") {
			writeError(w, http.StatusBadRequest, "ZeroSSL 与 Google Trust Services 必须完整配置 EAB KID 与 EAB HMAC 密钥")
			return
		}
		if !caProviderRequiresEAB(existing.CAProvider) && (eabKID == "") != (eabHMACEnc == "") {
			writeError(w, http.StatusBadRequest, "配置 EAB 凭据时需同时提供 EAB KID 与 EAB HMAC 密钥")
			return
		}
	}

	isDefault := existing.IsDefault
	if req.IsDefault != nil {
		isDefault = *req.IsDefault
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	now := s.now().UTC()

	saved, err := s.store.UpsertACMEAccount(r.Context(), ACMEAccountRecord{
		ID:               existing.ID,
		Name:             name,
		CAProvider:       existing.CAProvider,
		DirectoryURL:     directoryURL,
		Email:            email,
		EABKID:           eabKID,
		EABHMACKeyEnc:    eabHMACEnc,
		EABHMACKeyMasked: eabHMACMasked,
		AccountKeyEnc:    existing.AccountKeyEnc,
		AccountKeyMasked: existing.AccountKeyMasked,
		AccountURI:       accountURI,
		IsDefault:        isDefault,
		Status:           status,
		LastError:        lastError,
		CreatedAt:        existing.CreatedAt,
	}, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("update acme account failed: %v", err))
		return
	}

	certCount := 0
	if refs, rErr := s.store.ListACMEAccountCertificateRefs(r.Context(), saved.ID); rErr == nil {
		certCount = len(refs)
	}
	dto := saved.ToDTO(certCount)
	detail := fmt.Sprintf("已更新 %s ACME 账户「%s」（默认=%t）。", saved.CAProvider, saved.Name, saved.IsDefault)
	if rotatedEAB {
		detail = fmt.Sprintf("已更新 %s ACME 账户「%s」（默认=%t，已轮换 EAB HMAC 密钥=%s）。", saved.CAProvider, saved.Name, saved.IsDefault, saved.EABHMACKeyMasked)
	}
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          "global",
		TargetType:      "certificate",
		TargetLabel:     fmt.Sprintf("%s (%s)", saved.Name, saved.CAProvider),
		Action:          "acme_account_update",
		Result:          protocol.AuditResultSuccess,
		Detail:          detail,
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusOK, protocol.ACMEAccountMutationResponse{
		OK:       true,
		Account:  &dto,
		AuditLog: &auditEntry,
		Message:  fmt.Sprintf("已更新 ACME 账户「%s」", saved.Name),
	})
}

// ============================================================================
// DELETE /api/v1/certificates/acme-accounts/{id}
// ============================================================================

func (s *Server) handleDeleteACMEAccount(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}

	accountID := strings.TrimSpace(r.PathValue("id"))
	existing, err := s.store.GetACMEAccount(r.Context(), accountID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "acme account not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load acme account failed: %v", err))
		return
	}

	var req protocol.DeleteACMEAccountRequest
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
		msg := "执行「删除 ACME 账户」前需要完成二次确认，本次操作已取消。"
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          "global",
			TargetType:      "certificate",
			TargetLabel:     fmt.Sprintf("%s (%s)", existing.Name, existing.CAProvider),
			Action:          "acme_account_delete",
			Result:          protocol.AuditResultBlocked,
			Detail:          msg,
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, protocol.ACMEAccountMutationResponse{
			OK:       false,
			AuditLog: &auditEntry,
			Message:  msg,
		})
		return
	}

	refs, err := s.store.ListACMEAccountCertificateRefs(r.Context(), existing.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("check acme account certificate refs failed: %v", err))
		return
	}
	if len(refs) > 0 {
		msg := fmt.Sprintf("ACME 账户「%s」仍被 %d 张托管证书引用（%s），请先切换证书的 ACME 账户或删除关联证书后再试。", existing.Name, len(refs), formatDNSAccountCertRefSummary(refs))
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          "global",
			TargetType:      "certificate",
			TargetLabel:     fmt.Sprintf("%s (%s)", existing.Name, existing.CAProvider),
			Action:          "acme_account_delete",
			Result:          protocol.AuditResultBlocked,
			Detail:          msg,
			ViaConfirmation: true,
		})
		writeJSON(w, http.StatusConflict, protocol.ACMEAccountMutationResponse{
			OK:                       false,
			ReferencedByCertificates: refs,
			AuditLog:                 &auditEntry,
			Message:                  msg,
		})
		return
	}

	if err := s.store.DeleteACMEAccount(r.Context(), existing.ID); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "acme account not found")
			return
		}
		if errors.Is(err, ErrResourceInUse) {
			refs, _ = s.store.ListACMEAccountCertificateRefs(r.Context(), existing.ID)
			msg := fmt.Sprintf("ACME 账户「%s」仍被托管证书引用，无法删除。", existing.Name)
			if len(refs) > 0 {
				msg = fmt.Sprintf("ACME 账户「%s」仍被 %d 张托管证书引用（%s），请先切换证书的 ACME 账户或删除关联证书后再试。", existing.Name, len(refs), formatDNSAccountCertRefSummary(refs))
			}
			auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
				ID:              NewID("aud"),
				CreatedAt:       now,
				Actor:           actor,
				HostID:          "global",
				TargetType:      "certificate",
				TargetLabel:     fmt.Sprintf("%s (%s)", existing.Name, existing.CAProvider),
				Action:          "acme_account_delete",
				Result:          protocol.AuditResultBlocked,
				Detail:          msg,
				ViaConfirmation: true,
			})
			writeJSON(w, http.StatusConflict, protocol.ACMEAccountMutationResponse{
				OK:                       false,
				ReferencedByCertificates: refs,
				AuditLog:                 &auditEntry,
				Message:                  msg,
			})
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("delete acme account failed: %v", err))
		return
	}

	dto := existing.ToDTO(0)
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          "global",
		TargetType:      "certificate",
		TargetLabel:     fmt.Sprintf("%s (%s)", existing.Name, existing.CAProvider),
		Action:          "acme_account_delete",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已删除 %s ACME 账户「%s」（ID=%s）。", existing.CAProvider, existing.Name, existing.ID),
		ViaConfirmation: true,
	})

	writeJSON(w, http.StatusOK, protocol.ACMEAccountMutationResponse{
		OK:       true,
		Account:  &dto,
		AuditLog: &auditEntry,
		Message:  fmt.Sprintf("已删除 ACME 账户「%s」", existing.Name),
	})
}
