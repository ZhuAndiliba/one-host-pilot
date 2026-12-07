package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"one-host-pilot/backend/internal/probe"
	"one-host-pilot/backend/internal/protocol"
)

const (
	updateCheckCacheTTL    = 6 * time.Hour
	updateCheckHTTPTimeout = 5 * time.Second
	maxReleaseRespBytes    = 1 << 20 // 1 MiB
	selfUpgradeLogPath     = "/tmp/ohp-self-upgrade.log"
)

var (
	imageTagRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	semverRe   = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)
)

// allowedSelfUpgradeServices defines the strict allowlist of application services
// managed during Docker self-upgrade. ohp-postgres is intentionally excluded so
// database containers are never unexpectedly recreated or major-bumped.
var allowedSelfUpgradeServices = map[string]bool{
	"ohp-api":    true,
	"ohp-web":    true,
	"ohp-claude": true,
}

type cachedReleaseInfo struct {
	LatestVersion string
	LatestTag     string
	ReleaseTitle  string
	ReleaseURL    string
	ReleaseNotes  string
	PublishedAt   string
	CheckedAt     time.Time
	CheckError    string
}

type githubLatestRelease struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	HTMLURL     string `json:"html_url"`
	Body        string `json:"body"`
	PublishedAt string `json:"published_at"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
}

type selfUpgradeTarget struct {
	CanUpgrade      bool
	Reason          string
	HostID          string
	HostName        string
	SSHTarget       HostSSHConfigRecord
	ComposeWorkdir  string
	RunningServices []string
}

// parseSemverCore extracts (major, minor, patch) from version strings like
// "0.1.1", "v0.1.2", or "ohp-probe 0.3.2".
func parseSemverCore(raw string) ([3]int, bool) {
	m := semverRe.FindStringSubmatch(strings.TrimSpace(raw))
	if len(m) != 4 {
		return [3]int{}, false
	}
	maj, err1 := strconv.Atoi(m[1])
	min, err2 := strconv.Atoi(m[2])
	pat, err3 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return [3]int{}, false
	}
	return [3]int{maj, min, pat}, true
}

// compareSemver returns -1 if a < b, 0 if equal (or unparseable), 1 if a > b.
func compareSemver(a, b string) int {
	va, okA := parseSemverCore(a)
	vb, okB := parseSemverCore(b)
	if !okA || !okB {
		return 0
	}
	for i := 0; i < 3; i++ {
		if va[i] < vb[i] {
			return -1
		}
		if va[i] > vb[i] {
			return 1
		}
	}
	return 0
}

func cleanVersionNumber(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "ohp-probe ")
	s = strings.TrimPrefix(s, "ohpd ")
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	return strings.TrimSpace(s)
}

func validateComposeWorkdir(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || !strings.HasPrefix(s, "/") {
		return "", errors.New("compose workdir must be an absolute path")
	}
	if strings.ContainsAny(s, "\r\n\x00'\"`$;|&<>") {
		return "", errors.New("compose workdir contains unsafe characters")
	}
	cleaned := path.Clean(s)
	if cleaned == "/" || strings.Contains(s, "..") {
		return "", errors.New("compose workdir path is not permitted")
	}
	return cleaned, nil
}

func buildManualMasterUpgradeCommand(composeDir string, targetVersion string) string {
	dir := strings.TrimSpace(composeDir)
	if dir == "" {
		dir = "/opt/one-host-pilot"
	}
	hint := ""
	if clean := cleanVersionNumber(targetVersion); clean != "" {
		hint = fmt.Sprintf("# 若 .env 中锁定了旧版本号，请先将 OHP_IMAGE_TAG 更新为 %s（默认 latest 无需修改）\n", clean)
	}
	return fmt.Sprintf("cd %s\n%sdocker compose --env-file .env pull ohp-api ohp-web ohp-claude && docker compose --env-file .env up -d --no-deps ohp-api ohp-web ohp-claude", ShellQuote(dir), hint)
}

func buildManualProbeUpgradeCommand(serverURL string) string {
	cleanURL := strings.TrimRight(strings.TrimSpace(serverURL), "/")
	if cleanURL == "" {
		cleanURL = "http://<主控IP>:19114"
	}
	return fmt.Sprintf(`curl -fsSL "%s/install/probe.sh" | sudo bash -s -- --upgrade-only`, cleanURL)
}

func (s *Server) getUpdateHTTPClient() *http.Client {
	if s.updateHTTPClient != nil {
		return s.updateHTTPClient
	}
	return &http.Client{Timeout: updateCheckHTTPTimeout}
}

func (s *Server) fetchLatestRelease(ctx context.Context, forceRefresh bool) cachedReleaseInfo {
	now := s.now().UTC()
	if s.cfg.UpdateCheckDisabled {
		return cachedReleaseInfo{CheckedAt: now}
	}

	s.updateCheckMu.Lock()
	cached := s.updateCache
	if !forceRefresh && cached != nil && now.Sub(cached.CheckedAt) < updateCheckCacheTTL && cached.CheckError == "" {
		cp := *cached
		s.updateCheckMu.Unlock()
		return cp
	}
	s.updateCheckMu.Unlock()

	reqCtx, cancel := context.WithTimeout(ctx, updateCheckHTTPTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, s.cfg.UpdateCheckURL, nil)
	if err != nil {
		return s.recordUpdateCheckError(now, fmt.Sprintf("构建版本检查请求失败: %v", err))
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "OneHostPilot/"+Version)

	resp, err := s.getUpdateHTTPClient().Do(req)
	if err != nil {
		return s.recordUpdateCheckError(now, fmt.Sprintf("无法连接 GitHub 检查更新（如为纯内网环境属正常现象）: %v", err))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseRespBytes))
	if err != nil {
		return s.recordUpdateCheckError(now, fmt.Sprintf("读取更新响应失败: %v", err))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return s.recordUpdateCheckError(now, fmt.Sprintf("GitHub Releases 接口返回 HTTP %d", resp.StatusCode))
	}

	var rel githubLatestRelease
	if err := json.Unmarshal(body, &rel); err != nil {
		return s.recordUpdateCheckError(now, fmt.Sprintf("解析 Release 响应失败: %v", err))
	}
	if rel.Draft || rel.Prerelease || strings.TrimSpace(rel.TagName) == "" {
		return s.recordUpdateCheckError(now, "尚未检测到已发布的正式 Release")
	}

	latestVer := cleanVersionNumber(rel.TagName)
	notes := strings.TrimSpace(rel.Body)
	if len(notes) > 2000 {
		notes = notes[:2000] + "\n…"
	}
	info := cachedReleaseInfo{
		LatestVersion: latestVer,
		LatestTag:     strings.TrimSpace(rel.TagName),
		ReleaseTitle:  strings.TrimSpace(rel.Name),
		ReleaseURL:    strings.TrimSpace(rel.HTMLURL),
		ReleaseNotes:  notes,
		PublishedAt:   strings.TrimSpace(rel.PublishedAt),
		CheckedAt:     now,
	}

	s.updateCheckMu.Lock()
	cp := info
	s.updateCache = &cp
	s.updateCheckMu.Unlock()
	return info
}

func (s *Server) recordUpdateCheckError(now time.Time, msg string) cachedReleaseInfo {
	s.updateCheckMu.Lock()
	defer s.updateCheckMu.Unlock()
	if s.updateCache != nil && s.updateCache.LatestVersion != "" {
		cp := *s.updateCache
		cp.CheckedAt = now
		cp.CheckError = msg
		return cp
	}
	return cachedReleaseInfo{
		CheckedAt:  now,
		CheckError: msg,
	}
}

func isOhpAPIContainer(c protocol.DockerContainer) bool {
	if strings.EqualFold(strings.TrimSpace(c.ComposeService), "ohp-api") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(c.Name), "ohp-api") {
		return true
	}
	return strings.Contains(strings.ToLower(c.Image), "one-host-pilot-api")
}

func (s *Server) detectSelfUpgradeTarget(ctx context.Context, now time.Time) selfUpgradeTarget {
	if s.store == nil || s.sshExec == nil {
		return selfUpgradeTarget{
			CanUpgrade: false,
			Reason:     "当前运行模式不支持通过宿主机 SSH 执行 Docker 一键更新，请使用手动更新命令。",
		}
	}
	hosts, err := s.store.ListHosts(ctx, now)
	if err != nil || len(hosts) == 0 {
		return selfUpgradeTarget{
			CanUpgrade: false,
			Reason:     "尚未接入主控宿主机。请先在「添加主机」中接入当前宿主机并配置 SSH 免密，或改用手动更新。",
		}
	}

	type candidate struct {
		host            protocol.ServerNode
		composeDir      string
		runningServices []string
		sshTarget       HostSSHConfigRecord
		sshReady        bool
		sshErr          string
		score           int
	}

	var best *candidate
	for _, h := range hosts {
		detail, err := s.store.GetHostDetail(ctx, h.ID, now, 1)
		if err != nil {
			continue
		}
		var apiCtr *protocol.DockerContainer
		for i := range detail.DockerContainers {
			c := detail.DockerContainers[i]
			if isOhpAPIContainer(c) {
				cp := c
				apiCtr = &cp
				break
			}
		}
		if apiCtr == nil {
			continue
		}

		project := strings.TrimSpace(apiCtr.ComposeProject)
		workdir, workdirErr := validateComposeWorkdir(apiCtr.ComposeWorkdir)
		if workdirErr != nil {
			workdir = ""
		}

		svcSet := make(map[string]bool)
		for _, c := range detail.DockerContainers {
			if project != "" && strings.TrimSpace(c.ComposeProject) != project {
				continue
			}
			svc := strings.TrimSpace(c.ComposeService)
			if svc == "" {
				svc = strings.TrimSpace(c.Name)
			}
			if allowedSelfUpgradeServices[svc] && strings.EqualFold(strings.TrimSpace(c.State), "running") {
				svcSet[svc] = true
			}
		}
		// Always include ohp-api + ohp-web at minimum if we detected the API container.
		svcSet["ohp-api"] = true
		if len(svcSet) == 1 {
			svcSet["ohp-web"] = true
		}
		services := make([]string, 0, len(svcSet))
		for _, ordered := range []string{"ohp-api", "ohp-web", "ohp-claude"} {
			if svcSet[ordered] {
				services = append(services, ordered)
			}
		}

		target, sshErr := s.sshExec.resolveTarget(ctx, h.ID)
		score := 1
		if workdir != "" {
			score += 4
		}
		if strings.EqualFold(project, "one-host-pilot") {
			score += 2
		}
		if sshErr == nil {
			score += 5
			if strings.EqualFold(target.SSHHost, "host.docker.internal") || target.SSHHost == "127.0.0.1" {
				score += 3
			}
		}

		cand := &candidate{
			host:            h,
			composeDir:      workdir,
			runningServices: services,
			sshTarget:       target,
			sshReady:        sshErr == nil,
			score:           score,
		}
		if sshErr != nil {
			cand.sshErr = sshErr.Error()
		}
		if best == nil || cand.score > best.score {
			best = cand
		}
	}

	if best == nil {
		return selfUpgradeTarget{
			CanUpgrade: false,
			Reason:     "未在已接入节点中识别到运行 ohp-api 的主控 Docker 宿主机（如为源码部署或尚未接入宿主机，请使用手动更新）。",
		}
	}
	if best.composeDir == "" {
		return selfUpgradeTarget{
			CanUpgrade:      false,
			Reason:          fmt.Sprintf("已在「%s」检测到 ohp-api 容器，但未能识别 Docker Compose 目录，请使用手动更新。", best.host.Name),
			HostID:          best.host.ID,
			HostName:        best.host.Name,
			RunningServices: best.runningServices,
		}
	}
	if !best.sshReady {
		return selfUpgradeTarget{
			CanUpgrade:      false,
			Reason:          fmt.Sprintf("主控宿主机「%s」尚未配置 SSH 免密登录（%s），请先在主机设置完成 SSH 接入或改用手动更新。", best.host.Name, best.sshErr),
			HostID:          best.host.ID,
			HostName:        best.host.Name,
			ComposeWorkdir:  best.composeDir,
			RunningServices: best.runningServices,
		}
	}
	if best.host.ProbeStatus == protocol.ProbeStatusDisconnected {
		return selfUpgradeTarget{
			CanUpgrade:      false,
			Reason:          fmt.Sprintf("主控宿主机「%s」当前处于断联状态，暂不允许执行一键更新。", best.host.Name),
			HostID:          best.host.ID,
			HostName:        best.host.Name,
			ComposeWorkdir:  best.composeDir,
			RunningServices: best.runningServices,
		}
	}

	return selfUpgradeTarget{
		CanUpgrade:      true,
		HostID:          best.host.ID,
		HostName:        best.host.Name,
		SSHTarget:       best.sshTarget,
		ComposeWorkdir:  best.composeDir,
		RunningServices: best.runningServices,
	}
}

func (s *Server) listOutdatedProbeHosts(ctx context.Context, now time.Time) []protocol.OutdatedProbeHostDTO {
	out := []protocol.OutdatedProbeHostDTO{}
	if s.store == nil {
		return out
	}
	hosts, err := s.store.ListHosts(ctx, now)
	if err != nil {
		return out
	}
	targetProbeVer := cleanVersionNumber(probe.ProbeVersion)
	manualCmd := buildManualProbeUpgradeCommand(s.effectiveProbeServerURL())

	for _, h := range hosts {
		cur := cleanVersionNumber(h.ProbeVersion)
		if cur == "" {
			continue
		}
		if compareSemver(cur, targetProbeVer) >= 0 {
			continue
		}
		sshReady := false
		if s.sshExec != nil {
			if _, err := s.sshExec.resolveTarget(ctx, h.ID); err == nil {
				sshReady = true
			}
		}
		out = append(out, protocol.OutdatedProbeHostDTO{
			HostID:         h.ID,
			HostName:       h.Name,
			CurrentVersion: cur,
			TargetVersion:  targetProbeVer,
			ProbeStatus:    string(h.ProbeStatus),
			SSHConfigured:  sshReady,
			ManualCommand:  manualCmd,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].HostName < out[j].HostName
	})
	return out
}

// handleGetSystemUpdateCheck handles GET /api/v1/system/update-check?refresh=1.
func (s *Server) handleGetSystemUpdateCheck(w http.ResponseWriter, r *http.Request) {
	now := s.now().UTC()
	force := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")

	rel := s.fetchLatestRelease(r.Context(), force)
	curVer := cleanVersionNumber(Version)
	hasUpdate := rel.LatestVersion != "" && compareSemver(curVer, rel.LatestVersion) < 0

	target := s.detectSelfUpgradeTarget(r.Context(), now)
	outdated := s.listOutdatedProbeHosts(r.Context(), now)

	writeJSON(w, http.StatusOK, protocol.SystemUpdateCheckResponse{
		CurrentVersion:       curVer,
		LatestVersion:        rel.LatestVersion,
		LatestTag:            rel.LatestTag,
		HasUpdate:            hasUpdate,
		ReleaseTitle:         rel.ReleaseTitle,
		ReleaseURL:           rel.ReleaseURL,
		ReleaseNotes:         rel.ReleaseNotes,
		PublishedAt:          rel.PublishedAt,
		CheckedAt:            rel.CheckedAt.UTC().Format(time.RFC3339),
		CheckDisabled:        s.cfg.UpdateCheckDisabled,
		CheckError:           rel.CheckError,
		CanSelfUpgrade:       target.CanUpgrade,
		SelfUpgradeReason:    target.Reason,
		SelfUpgradeHostID:    target.HostID,
		SelfUpgradeHostName:  target.HostName,
		ComposeWorkdir:       target.ComposeWorkdir,
		RunningServices:      target.RunningServices,
		ManualCommand:        buildManualMasterUpgradeCommand(target.ComposeWorkdir, rel.LatestVersion),
		EmbeddedProbeVersion: cleanVersionNumber(probe.ProbeVersion),
		OutdatedProbeHosts:   outdated,
	})
}

func buildSelfUpgradePullScript(composeDir string, services []string, targetTag string) string {
	svcArgs := shellJoin(services)
	return fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail

COMPOSE_DIR=%s
TARGET_TAG=%s
SERVICES=(%s)
ENV_FILE="${COMPOSE_DIR}/.env"
ENV_BAK="${COMPOSE_DIR}/.env.bak.ohp-upgrade"
ROLLBACK_META="/tmp/ohp-self-upgrade.rollback"

cd "${COMPOSE_DIR}"

COMPOSE_FILE=""
if [[ -f docker-compose.yml ]]; then
  COMPOSE_FILE="docker-compose.yml"
elif [[ -f compose.yml ]]; then
  COMPOSE_FILE="compose.yml"
else
  echo "ERROR: docker-compose.yml not found in ${COMPOSE_DIR}" >&2
  exit 1
fi

restore_env_on_fail() {
  if [[ -f "${ENV_BAK}" ]]; then
    mv -f "${ENV_BAK}" "${ENV_FILE}"
  fi
}

ENV_ARGS=()
if [[ -f "${ENV_FILE}" ]]; then
  cp -p "${ENV_FILE}" "${ENV_BAK}"
  ENV_ARGS=(--env-file "${ENV_FILE}")
fi

# Snapshot running image tags into local rollback references before pulling.
: > "${ROLLBACK_META}"
for svc in "${SERVICES[@]}"; do
  cid="$(docker compose "${ENV_ARGS[@]}" -f "${COMPOSE_FILE}" ps -q "${svc}" 2>/dev/null | head -n1 || true)"
  if [[ -n "${cid}" ]]; then
    img_ref="$(docker inspect --format '{{.Config.Image}}' "${cid}" 2>/dev/null || true)"
    img_id="$(docker inspect --format '{{.Image}}' "${cid}" 2>/dev/null || true)"
    if [[ -n "${img_ref}" && -n "${img_id}" ]]; then
      docker tag "${img_id}" "ohp-rollback/${svc}:prev" 2>/dev/null || true
      printf '%%s\t%%s\t%%s\n' "${svc}" "${img_ref}" "${img_id}" >> "${ROLLBACK_META}"
    fi
  fi
done

# Update OHP_IMAGE_TAG in .env only when user explicitly requested a tag or
# when .env currently pins a specific version (non-latest / non-edge).
if [[ -f "${ENV_FILE}" && -n "${TARGET_TAG}" ]]; then
  cur_tag="$(grep -E '^OHP_IMAGE_TAG=' "${ENV_FILE}" | head -n1 | cut -d= -f2- | tr -d '\r' || true)"
  if [[ -n "${cur_tag}" && "${cur_tag}" != "latest" && "${cur_tag}" != "edge" ]]; then
    sed -i "s|^OHP_IMAGE_TAG=.*|OHP_IMAGE_TAG=${TARGET_TAG}|" "${ENV_FILE}"
    echo "Updated OHP_IMAGE_TAG: ${cur_tag} -> ${TARGET_TAG}"
  fi
fi

echo "==> Pulling images for: ${SERVICES[*]}"
if ! docker compose "${ENV_ARGS[@]}" -f "${COMPOSE_FILE}" pull "${SERVICES[@]}"; then
  echo "ERROR: docker compose pull failed; restoring original .env" >&2
  restore_env_on_fail
  exit 1
fi
echo "==> Pull completed successfully"
`, ShellQuote(composeDir), ShellQuote(targetTag), svcArgs)
}

func buildSelfUpgradeApplyScript(composeDir string, services []string) string {
	svcArgs := shellJoin(services)
	return fmt.Sprintf(`#!/usr/bin/env bash
set -uo pipefail

COMPOSE_DIR=%s
SERVICES=(%s)
ENV_FILE="${COMPOSE_DIR}/.env"
ENV_BAK="${COMPOSE_DIR}/.env.bak.ohp-upgrade"
ROLLBACK_META="/tmp/ohp-self-upgrade.rollback"
LOG_FILE=%s

exec >>"${LOG_FILE}" 2>&1
echo "========================================"
echo "[$(date '+%%F %%T')] Starting detached OH Pilot Docker upgrade in ${COMPOSE_DIR}"

cd "${COMPOSE_DIR}" || exit 1
COMPOSE_FILE="docker-compose.yml"
[[ -f "${COMPOSE_FILE}" ]] || COMPOSE_FILE="compose.yml"

ENV_ARGS=()
[[ -f "${ENV_FILE}" ]] && ENV_ARGS=(--env-file "${ENV_FILE}")

rollback_previous() {
  echo "[$(date '+%%F %%T')] New containers did not become healthy; initiating automatic rollback..."
  if [[ -f "${ENV_BAK}" ]]; then
    mv -f "${ENV_BAK}" "${ENV_FILE}"
  fi
  if [[ -f "${ROLLBACK_META}" ]]; then
    while IFS=$'\t' read -r svc img_ref img_id; do
      if [[ -n "${svc}" && -n "${img_ref}" ]]; then
        docker tag "ohp-rollback/${svc}:prev" "${img_ref}" 2>/dev/null || true
      fi
    done < "${ROLLBACK_META}"
  fi
  docker compose "${ENV_ARGS[@]}" -f "${COMPOSE_FILE}" up -d --no-deps --pull never "${SERVICES[@]}" || true
  echo "[$(date '+%%F %%T')] UPGRADE_ROLLED_BACK"
}

sleep 1
if ! docker compose "${ENV_ARGS[@]}" -f "${COMPOSE_FILE}" up -d --no-deps "${SERVICES[@]}"; then
  rollback_previous
  exit 1
fi

HEALTH_OK=0
for _ in $(seq 1 35); do
  if command -v curl >/dev/null 2>&1; then
    resp="$(curl -fsS --max-time 2 http://127.0.0.1:18090/api/v1/health 2>/dev/null || true)"
    if [[ "${resp}" == *'"status":"ok"'* && "${resp}" == *'"dbStatus":"ok"'* ]]; then
      HEALTH_OK=1
      echo "[$(date '+%%F %%T')] Health check passed: ${resp}"
      break
    fi
  else
    st="$(docker inspect --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' ohp-api 2>/dev/null || true)"
    if [[ "${st}" == "healthy" ]]; then
      HEALTH_OK=1
      echo "[$(date '+%%F %%T')] Container health check passed: ${st}"
      break
    fi
  fi
  sleep 1
done

if [[ "${HEALTH_OK}" -ne 1 ]]; then
  rollback_previous
  exit 1
fi

OLD_IMG_IDS=()
if [[ -f "${ROLLBACK_META}" ]]; then
  while IFS=$'\t' read -r svc img_ref img_id; do
    [[ -n "${img_id}" ]] && OLD_IMG_IDS+=("${img_id}")
  done < "${ROLLBACK_META}"
fi
rm -f "${ENV_BAK}" "${ROLLBACK_META}"
for svc in "${SERVICES[@]}"; do
  docker rmi "ohp-rollback/${svc}:prev" >/dev/null 2>&1 || true
done
for old_id in "${OLD_IMG_IDS[@]}"; do
  in_use=0
  for svc in "${SERVICES[@]}"; do
    cur_cid="$(docker compose "${ENV_ARGS[@]}" -f "${COMPOSE_FILE}" ps -q "${svc}" 2>/dev/null | head -n1 || true)"
    cur_id="$([[ -n "${cur_cid}" ]] && docker inspect --format '{{.Image}}' "${cur_cid}" 2>/dev/null || true)"
    if [[ "${cur_id}" == "${old_id}" ]]; then
      in_use=1
      break
    fi
  done
  if [[ "${in_use}" -eq 0 ]]; then
    docker rmi "${old_id}" >/dev/null 2>&1 || true
  fi
done
docker image prune -f --filter "until=24h" >/dev/null 2>&1 || true
echo "[$(date '+%%F %%T')] UPGRADE_OK"
`, ShellQuote(composeDir), svcArgs, ShellQuote(selfUpgradeLogPath))
}

// handleSystemSelfUpgrade handles POST /api/v1/system/self-upgrade.
// Two-phase safe Docker upgrade over the host SSH channel:
// Phase 1 pulls images synchronously (zero downtime on failure + automatic .env restore).
// Phase 2 launches a detached host script via systemd-run (or setsid fallback) to apply
// `docker compose up -d --no-deps` and automatically roll back to previous images on health failure.
func (s *Server) handleSystemSelfUpgrade(w http.ResponseWriter, r *http.Request) {
	now := s.now().UTC()
	var req protocol.SystemSelfUpgradeRequest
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
			HostID:          "global",
			TargetType:      "system",
			TargetLabel:     "OH Pilot 控制面",
			Action:          "system_self_upgrade",
			Result:          protocol.AuditResultBlocked,
			Detail:          "执行「一键更新主控 Docker」前需要完成二次确认，本次操作已取消。",
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, protocol.SystemSelfUpgradeResponse{
			OK:       false,
			Stage:    "blocked",
			Message:  "执行主控一键更新前需要完成二次确认。",
			AuditLog: auditEntry,
		})
		return
	}

	targetTag := strings.TrimSpace(req.TargetTag)
	if targetTag != "" {
		targetTag = strings.TrimPrefix(targetTag, "v")
		if !imageTagRe.MatchString(targetTag) {
			writeError(w, http.StatusBadRequest, "无效的目标版本标签格式")
			return
		}
	}

	target := s.detectSelfUpgradeTarget(r.Context(), now)
	manualCmd := buildManualMasterUpgradeCommand(target.ComposeWorkdir, targetTag)
	if !target.CanUpgrade {
		writeJSON(w, http.StatusBadRequest, protocol.SystemSelfUpgradeResponse{
			OK:            false,
			Stage:         "blocked",
			HostID:        target.HostID,
			ComposeDir:    target.ComposeWorkdir,
			Services:      target.RunningServices,
			Message:       target.Reason,
			ManualCommand: manualCmd,
		})
		return
	}

	// Prevent concurrent self-upgrades.
	s.selfUpgradeMu.Lock()
	if s.selfUpgradeInFlight {
		s.selfUpgradeMu.Unlock()
		writeError(w, http.StatusConflict, "已有主控更新任务正在执行，请稍候。")
		return
	}
	s.selfUpgradeInFlight = true
	s.selfUpgradeMu.Unlock()
	defer func() {
		s.selfUpgradeMu.Lock()
		s.selfUpgradeInFlight = false
		s.selfUpgradeMu.Unlock()
	}()

	// Resolve effective targetTag if omitted (use cached latest release version if available).
	if targetTag == "" {
		rel := s.fetchLatestRelease(r.Context(), false)
		targetTag = rel.LatestVersion
	}

	sudo := sudoPrefix(target.SSHTarget.SSHUser)

	// Phase 1: Pull images synchronously (zero downtime on failure).
	pullScript := buildSelfUpgradePullScript(target.ComposeWorkdir, target.RunningServices, targetTag)
	pullCmd := fmt.Sprintf(
		`tmp=$(mktemp /tmp/ohp-upgrade-pull.XXXXXX.sh) && trap 'rm -f "$tmp"' EXIT && cat > "$tmp" && chmod 700 "$tmp" && %sbash "$tmp" </dev/null`,
		sudo,
	)
	pullCtx, pullCancel := context.WithTimeout(r.Context(), 180*time.Second)
	pullOut, pullErr := s.sshExec.runSSH(pullCtx, target.SSHTarget, []byte(pullScript), pullCmd)
	pullCancel()

	safePullOut := truncateString(strings.TrimSpace(string(pullOut)), maxRemoteInstallOutBytes)
	if pullErr != nil {
		finishedAt := s.now().UTC()
		msg := fmt.Sprintf("拉取新版镜像失败（旧版容器未中断）：%v", pullErr)
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       finishedAt,
			Actor:           actor,
			HostID:          target.HostID,
			TargetType:      "system",
			TargetLabel:     fmt.Sprintf("%s (%s)", target.HostName, target.ComposeWorkdir),
			Action:          "system_self_upgrade",
			Result:          protocol.AuditResultFailed,
			Detail:          fmt.Sprintf("主控一键更新阶段 1（拉取镜像）失败：%s", truncateString(pullErr.Error(), 240)),
			ViaConfirmation: true,
		})
		writeJSON(w, http.StatusOK, protocol.SystemSelfUpgradeResponse{
			OK:            false,
			Stage:         "pull",
			TargetVersion: targetTag,
			HostID:        target.HostID,
			ComposeDir:    target.ComposeWorkdir,
			Services:      target.RunningServices,
			LogPath:       selfUpgradeLogPath,
			Message:       msg,
			Output:        safePullOut,
			ManualCommand: manualCmd,
			AuditLog:      auditEntry,
		})
		return
	}

	// Phase 2: Launch detached apply+healthcheck+rollback script on the Docker host.
	applyScript := buildSelfUpgradeApplyScript(target.ComposeWorkdir, target.RunningServices)
	unitName := fmt.Sprintf("ohp-self-upgrade-%d", now.Unix())
	launchCmd := fmt.Sprintf(
		`script="/tmp/ohp-self-upgrade-apply.sh" && cat > "$script" && chmod 700 "$script" && if command -v systemd-run >/dev/null 2>&1 && [[ -d /run/systemd/system ]]; then %ssystemd-run --unit=%s --collect /bin/bash "$script" </dev/null >/dev/null 2>&1; else %ssetsid nohup /bin/bash "$script" </dev/null >>%s 2>&1 & fi`,
		sudo,
		ShellQuote(unitName),
		sudo,
		ShellQuote(selfUpgradeLogPath),
	)
	applyCtx, applyCancel := context.WithTimeout(r.Context(), 20*time.Second)
	applyOut, applyErr := s.sshExec.runSSH(applyCtx, target.SSHTarget, []byte(applyScript), launchCmd)
	applyCancel()

	finishedAt := s.now().UTC()
	if applyErr != nil {
		msg := fmt.Sprintf("启动宿主机后台切换任务失败（镜像已拉取完成，旧版容器未中断）：%v", applyErr)
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       finishedAt,
			Actor:           actor,
			HostID:          target.HostID,
			TargetType:      "system",
			TargetLabel:     fmt.Sprintf("%s (%s)", target.HostName, target.ComposeWorkdir),
			Action:          "system_self_upgrade",
			Result:          protocol.AuditResultFailed,
			Detail:          fmt.Sprintf("主控一键更新阶段 2（后台切换）启动失败：%s", truncateString(applyErr.Error(), 240)),
			ViaConfirmation: true,
		})
		writeJSON(w, http.StatusOK, protocol.SystemSelfUpgradeResponse{
			OK:            false,
			Stage:         "failed",
			TargetVersion: targetTag,
			HostID:        target.HostID,
			ComposeDir:    target.ComposeWorkdir,
			Services:      target.RunningServices,
			LogPath:       selfUpgradeLogPath,
			Message:       msg,
			Output:        truncateString(strings.TrimSpace(string(applyOut)), maxRemoteInstallOutBytes),
			ManualCommand: manualCmd,
			AuditLog:      auditEntry,
		})
		return
	}

	msg := fmt.Sprintf("新版镜像已拉取完成，宿主机「%s」正在后台平滑重建容器（如健康检查失败将自动回滚至旧版）。", target.HostName)
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       finishedAt,
		Actor:           actor,
		HostID:          target.HostID,
		TargetType:      "system",
		TargetLabel:     fmt.Sprintf("%s (%s)", target.HostName, target.ComposeWorkdir),
		Action:          "system_self_upgrade",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已触发主控 Docker 一键更新（目标=%s，目录=%s，服务=%s）", targetTag, target.ComposeWorkdir, strings.Join(target.RunningServices, ",")),
		ViaConfirmation: true,
	})
	writeJSON(w, http.StatusAccepted, protocol.SystemSelfUpgradeResponse{
		OK:            true,
		Stage:         "restarting",
		TargetVersion: targetTag,
		HostID:        target.HostID,
		ComposeDir:    target.ComposeWorkdir,
		Services:      target.RunningServices,
		LogPath:       selfUpgradeLogPath,
		Message:       msg,
		Output:        safePullOut,
		ManualCommand: manualCmd,
		AuditLog:      auditEntry,
	})
}

// handleRemoteUpgradeProbe handles POST /api/v1/hosts/{id}/probe/upgrade.
// Reuses the existing SSH channel and runs deploy/install-probe.sh --upgrade-only
// without rotating credentials or modifying /etc/ohp/probe.env.
func (s *Server) handleRemoteUpgradeProbe(w http.ResponseWriter, r *http.Request) {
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

	var req protocol.RemoteUpgradeProbeRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	targetVer := cleanVersionNumber(probe.ProbeVersion)
	fromVer := cleanVersionNumber(host.ProbeVersion)

	if !req.ViaConfirmation {
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          hostID,
			TargetType:      "host",
			TargetLabel:     fmt.Sprintf("%s (%s)", host.Name, hostID),
			Action:          "probe_remote_upgrade",
			Result:          protocol.AuditResultBlocked,
			Detail:          "执行「SSH 远程升级探针」前需要完成二次确认，本次操作已取消。",
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, protocol.RemoteUpgradeProbeResponse{
			OK:            false,
			HostID:        hostID,
			HostName:      host.Name,
			FromVersion:   fromVer,
			TargetVersion: targetVer,
			Message:       "执行远程升级探针前需要完成二次确认。",
			AuditLog:      auditEntry,
		})
		return
	}

	target, err := s.sshExec.resolveTarget(r.Context(), hostID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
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

	remoteCmd := fmt.Sprintf(
		`tmp=$(mktemp /tmp/ohp-probe-upgrade.XXXXXX.sh) && trap 'rm -f "$tmp"' EXIT && cat > "$tmp" && chmod 700 "$tmp" && %sbash "$tmp" --upgrade-only </dev/null`,
		sudoPrefix(target.SSHUser),
	)

	upgradeCtx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	rawOut, runErr := s.sshExec.runSSH(upgradeCtx, target, scriptBytes, remoteCmd)
	cancel()

	safeOut := truncateString(strings.TrimSpace(string(rawOut)), maxRemoteInstallOutBytes)
	finishedAt := s.now().UTC()
	targetLabel := fmt.Sprintf("%s (%s@%s:%d)", host.Name, target.SSHUser, target.SSHHost, target.SSHPort)

	if runErr != nil {
		msg := fmt.Sprintf("SSH 远程升级探针失败（%s）：%v", targetLabel, runErr)
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       finishedAt,
			Actor:           actor,
			HostID:          hostID,
			TargetType:      "host",
			TargetLabel:     targetLabel,
			Action:          "probe_remote_upgrade",
			Result:          protocol.AuditResultFailed,
			Detail:          fmt.Sprintf("远程升级探针失败（%s -> %s）：%s", fromVer, targetVer, truncateString(runErr.Error(), 240)),
			ViaConfirmation: true,
		})
		writeJSON(w, http.StatusOK, protocol.RemoteUpgradeProbeResponse{
			OK:            false,
			HostID:        hostID,
			HostName:      host.Name,
			FromVersion:   fromVer,
			TargetVersion: targetVer,
			Message:       msg,
			Output:        safeOut,
			AuditLog:      auditEntry,
		})
		return
	}

	msg := fmt.Sprintf("已无损升级 %s 探针至 v%s（原凭据与配置保持不变，下一轮心跳自动刷新版本）。", host.Name, targetVer)
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       finishedAt,
		Actor:           actor,
		HostID:          hostID,
		TargetType:      "host",
		TargetLabel:     targetLabel,
		Action:          "probe_remote_upgrade",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已通过 SSH --upgrade-only 升级探针（%s -> %s）", fromVer, targetVer),
		ViaConfirmation: true,
	})
	writeJSON(w, http.StatusOK, protocol.RemoteUpgradeProbeResponse{
		OK:            true,
		HostID:        hostID,
		HostName:      host.Name,
		FromVersion:   fromVer,
		TargetVersion: targetVer,
		Message:       msg,
		Output:        safeOut,
		AuditLog:      auditEntry,
	})
}
