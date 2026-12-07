import { computed, ref } from 'vue'
import { ApiError, ohpApi } from '@/lib/api'
import type {
  ACMEAccountDTO,
  ACMEAccountMutationResponse,
  ACMECAProvider,
  BtSiteType,
  CertDeployTargetStatus,
  CertDeployTargetType,
  CertDownloadPart,
  CertHostReloadAction,
  CertificateDeployTargetDTO,
  CertificateDeployTargetMutationResponse,
  CertificateRunDTO,
  CertKeyAlgorithm,
  DeployCertificateResponse,
  ManagedCertificateDetailPayload,
  ManagedCertificateDTO,
  ManagedCertificateMutationResponse,
  ManagedCertificatesSummaryDTO,
  ManagedCertStatus,
  UpsertACMEAccountRequest,
  UpsertCertificateDeployTargetRequest,
  UpsertManagedCertificateRequest,
  VerifyCNAMEDelegationRequest,
  VerifyCNAMEDelegationResponse,
} from '@/types/domain'
import { useOpsStore } from './ops'

const DEFAULT_ACTOR = 'admin'

const acmeAccounts = ref<ACMEAccountDTO[]>([])
const isLoadingAcmeAccounts = ref<boolean>(false)
const acmeLoadError = ref<string | null>(null)

const managedCertificates = ref<ManagedCertificateDTO[]>([])
const certificatesSummary = ref<ManagedCertificatesSummaryDTO>({
  total: 0,
  issued: 0,
  pending: 0,
  expiringSoon: 0,
  failed: 0,
  issueFailed: 0,
  pendingCatchup: 0,
  deployFailed: 0,
  attentionCount: 0,
})
const isLoadingCertificates = ref<boolean>(false)
const certificatesLoadError = ref<string | null>(null)
const issuingCertMap = ref<Record<string, boolean>>({})
const deployingCertMap = ref<Record<string, boolean>>({})
const deployingTargetMap = ref<Record<string, boolean>>({})
const activeCertificateTargets = ref<Record<string, CertificateDeployTargetDTO[]>>({})
const activeCertificateRuns = ref<Record<string, CertificateRunDTO[]>>({})

export const ACME_CA_META: Record<
  ACMECAProvider,
  {
    label: string
    shortLabel: string
    directoryUrl: string
    requiresEab: boolean
    badgeClass: string
    description: string
  }
> = {
  letsencrypt: {
    label: "Let's Encrypt 生产",
    shortLabel: "Let's Encrypt",
    directoryUrl: 'https://acme-v02.api.letsencrypt.org/directory',
    requiresEab: false,
    badgeClass:
      'border-[var(--ds-green-400)] bg-[var(--ds-green-100)] text-[var(--ds-green-900)]',
    description: '免费、受广泛信任的生产环境 CA，仅需邮箱即可创建。',
  },
  letsencrypt_staging: {
    label: "Let's Encrypt Staging",
    shortLabel: 'LE Staging',
    directoryUrl: 'https://acme-staging-v02.api.letsencrypt.org/directory',
    requiresEab: false,
    badgeClass:
      'border-[var(--ds-amber-400)] bg-[var(--ds-amber-100)] text-[var(--ds-amber-900)]',
    description: '高限额测试环境 CA，适合演练签发与排障（非浏览器受信任证书）。',
  },
  zerossl: {
    label: 'ZeroSSL (EAB)',
    shortLabel: 'ZeroSSL',
    directoryUrl: 'https://acme.zerossl.com/v2/DV90',
    requiresEab: true,
    badgeClass:
      'border-[var(--ds-blue-400)] bg-[var(--ds-blue-100)] text-[var(--ds-blue-900)]',
    description: '需在 ZeroSSL 控制台生成 EAB KID 与 EAB HMAC 密钥。',
  },
  google: {
    label: 'Google Trust Services (EAB)',
    shortLabel: 'Google GTS',
    directoryUrl: 'https://dv.acme-v02.api.pki.goog/directory',
    requiresEab: true,
    badgeClass:
      'border-[var(--ds-purple-400)] bg-[var(--ds-purple-100)] text-[var(--ds-purple-900)]',
    description: '需通过 Google Cloud Public CA 获取 EAB KID 与 EAB HMAC 密钥。',
  },
  custom: {
    label: '自定义 ACME CA',
    shortLabel: '自定义 CA',
    directoryUrl: '',
    requiresEab: false,
    badgeClass: 'border-border bg-muted/60 text-ink-2',
    description: '支持任意标准 RFC 8555 HTTPS Directory URL（如 Step-CA / 企业内网 CA）。',
  },
}

export const CERT_KEY_ALGO_META: Record<
  CertKeyAlgorithm,
  { label: string; shortLabel: string; description: string }
> = {
  ec256: {
    label: 'ECDSA P-256（推荐）',
    shortLabel: 'ECDSA P-256',
    description: '现代 TLS 首选，握手更快且密钥体积更小。',
  },
  rsa2048: {
    label: 'RSA 2048',
    shortLabel: 'RSA 2048',
    description: '兼容老旧客户端与传统代理。',
  },
  rsa4096: {
    label: 'RSA 4096',
    shortLabel: 'RSA 4096',
    description: '高强度 RSA 密钥，签发耗时略长。',
  },
}

export function getAcmeCaLabel(provider: ACMECAProvider | string | undefined): string {
  if (!provider) return '—'
  return ACME_CA_META[provider as ACMECAProvider]?.label ?? provider
}

export function getAcmeCaShortLabel(provider: ACMECAProvider | string | undefined): string {
  if (!provider) return '—'
  return ACME_CA_META[provider as ACMECAProvider]?.shortLabel ?? provider
}

export function getAcmeCaBadgeClass(provider: ACMECAProvider | string | undefined): string {
  return ACME_CA_META[provider as ACMECAProvider]?.badgeClass ?? 'border-border bg-muted/60 text-ink-2'
}

export function getCertKeyAlgoLabel(algo: CertKeyAlgorithm | string): string {
  return CERT_KEY_ALGO_META[algo as CertKeyAlgorithm]?.shortLabel ?? algo
}

export function getCertStatusMeta(
  status: ManagedCertStatus | string,
): { label: string; variant: 'ok' | 'warn' | 'danger' | 'secondary' | 'outline' } {
  switch (status) {
    case 'issued':
      return { label: '已签发', variant: 'ok' }
    case 'renew_due':
      return { label: '待续期', variant: 'warn' }
    case 'issuing':
      return { label: '签发中', variant: 'outline' }
    case 'failed':
      return { label: '签发失败', variant: 'danger' }
    default:
      return { label: '待签发', variant: 'secondary' }
  }
}

export function computeAcmeChallengeFqdn(domain: string): string {
  const clean = domain.trim().toLowerCase().replace(/\.+$/, '')
  const stripped = clean.startsWith('*.') ? clean.slice(2) : clean
  return stripped ? `_acme-challenge.${stripped}` : '_acme-challenge'
}

export const CERT_DEPLOY_TARGET_TYPE_META: Record<
  CertDeployTargetType,
  { label: string; shortLabel: string; description: string }
> = {
  managed_host_file: {
    label: '受管主机文件下发',
    shortLabel: '主机文件',
    description: '经主控执行路由原子写入 fullchain.pem (0644) 与 privkey.pem (0600)，支持先备份、白名单重载与失败自动回滚。',
  },
  one_panel_site: {
    label: '1Panel 网站证书',
    shortLabel: '1Panel',
    description: '复用目标主机已配置的 1Panel 凭据（v1 / v2），按已有证书 ID 覆盖同步全部关联站点，或按指定 OpenResty 网站绑定上传（仅限网站证书，不触碰面板控制台 HTTPS）。',
  },
  bt_panel_site: {
    label: '宝塔面板网站 SSL',
    shortLabel: '宝塔站点',
    description:
      '复用目标主机已保存的宝塔面板凭据，通过 SetSSL / 13.x Docker 站点接口部署网站 SSL（绝不修改面板控制台 HTTPS）。',
  },
}

export const CERT_HOST_RELOAD_META: Record<
  CertHostReloadAction,
  { label: string; shortLabel: string; description: string; highRisk?: boolean }
> = {
  none: {
    label: '不重载服务（仅写入证书文件）',
    shortLabel: '仅写文件',
    description: '原子替换证书与私钥后不执行任何重启或重载动作。',
  },
  nginx_reload: {
    label: 'Nginx 配置校验并重载（nginx -t && nginx -s reload）',
    shortLabel: 'Nginx 重载',
    description: '先执行 nginx -t，若校验失败自动回滚备份证书与私钥。',
  },
  systemd_reload: {
    label: 'systemd 单元平滑重载（systemctl reload）',
    shortLabel: 'systemd reload',
    description: '仅允许合法 unit 名称，禁止操作核心服务 ohpd.service。',
  },
  systemd_restart: {
    label: 'systemd 单元重启（systemctl restart）',
    shortLabel: 'systemd restart',
    description: '仅允许合法 unit 名称，禁止操作核心服务 ohpd.service。',
  },
  docker_restart: {
    label: '重启 Docker 容器（docker restart）',
    shortLabel: 'Docker 重启',
    description: '严格校验容器名称后重启目标容器加载新证书。',
  },
  docker_nginx_reload: {
    label: 'Docker 容器内 Nginx 校验并重载',
    shortLabel: 'Docker Nginx',
    description: '执行 docker exec <container> nginx -t && nginx -s reload，失败自动回滚。',
  },
  custom_shell: {
    label: '自定义后置 Shell 命令（需二次确认）',
    shortLabel: '自定义 Shell',
    description: '以主机 sshUser 直接执行 sh -c <cmd>（绝不隐式套 sudo -n），60 秒超时与 8KB 输出截断，默认失败自动回滚。',
    highRisk: true,
  },
}

export function getDeployTargetTypeLabel(type: CertDeployTargetType | string): string {
  return CERT_DEPLOY_TARGET_TYPE_META[type as CertDeployTargetType]?.label ?? type
}

export function getDeployTargetTypeShortLabel(type: CertDeployTargetType | string): string {
  return CERT_DEPLOY_TARGET_TYPE_META[type as CertDeployTargetType]?.shortLabel ?? type
}

export function getHostReloadActionLabel(action: CertHostReloadAction | string | undefined): string {
  if (!action) return CERT_HOST_RELOAD_META.none.shortLabel
  return CERT_HOST_RELOAD_META[action as CertHostReloadAction]?.shortLabel ?? action
}

export function getBtSiteTypeLabel(siteType: BtSiteType | string | undefined): string {
  return siteType === 'docker' ? '13.x Docker 站点' : '经典站点'
}

export function getDeployTargetStatusMeta(
  status: CertDeployTargetStatus | string,
  needsSync = false,
): { label: string; variant: 'ok' | 'warn' | 'danger' | 'secondary' | 'outline' } {
  switch (status) {
    case 'synced':
      return needsSync
        ? { label: '证书已更新 · 待同步', variant: 'warn' }
        : { label: '已同步', variant: 'ok' }
    case 'blocked_disconnected':
      return { label: '断联待补发', variant: 'warn' }
    case 'pending_retry':
      return { label: '待补发', variant: 'warn' }
    case 'failed':
      return { label: '下发失败', variant: 'danger' }
    default:
      return needsSync
        ? { label: '待首次下发', variant: 'outline' }
        : { label: '未下发', variant: 'secondary' }
  }
}

export function isManagedCertExpiringSoon(cert: ManagedCertificateDTO): boolean {
  if (cert.status === 'renew_due') return true
  return cert.hasCertificate && cert.daysLeft !== null && cert.daysLeft <= cert.renewBeforeDays
}

export function isManagedCertNeedsAttention(cert: ManagedCertificateDTO): boolean {
  return (
    isManagedCertExpiringSoon(cert) ||
    cert.status === 'failed' ||
    cert.targetSummary.pendingCatchup > 0 ||
    cert.targetSummary.failed > 0
  )
}

const totalAlertCount = computed(() => {
  const s = certificatesSummary.value
  return s.attentionCount
})

function isIssuingCert(certId: string): boolean {
  return Boolean(issuingCertMap.value[certId])
}

function isDeployingCert(certId: string): boolean {
  return Boolean(deployingCertMap.value[certId])
}

function isDeployingTarget(targetId: string): boolean {
  return Boolean(deployingTargetMap.value[targetId])
}

async function refreshAcmeAccounts(): Promise<boolean> {
  isLoadingAcmeAccounts.value = true
  acmeLoadError.value = null
  try {
    acmeAccounts.value = await ohpApi.listAcmeAccounts()
    return true
  } catch (err) {
    acmeLoadError.value =
      err instanceof ApiError ? err.message : '无法加载 ACME 账户列表，请确认「自动证书」插件已启用。'
    return false
  } finally {
    isLoadingAcmeAccounts.value = false
  }
}

async function refreshCertificates(): Promise<boolean> {
  isLoadingCertificates.value = true
  certificatesLoadError.value = null
  try {
    const payload = await ohpApi.listManagedCertificates()
    managedCertificates.value = payload.certificates
    certificatesSummary.value = payload.summary
    return true
  } catch (err) {
    certificatesLoadError.value =
      err instanceof ApiError ? err.message : '无法加载托管证书列表，请确认「自动证书」插件已启用。'
    return false
  } finally {
    isLoadingCertificates.value = false
  }
}

async function loadCertificateDetail(certId: string): Promise<ManagedCertificateDetailPayload> {
  const detail = await ohpApi.getManagedCertificate(certId)
  activeCertificateTargets.value = {
    ...activeCertificateTargets.value,
    [certId]: detail.targets,
  }
  activeCertificateRuns.value = {
    ...activeCertificateRuns.value,
    [certId]: detail.runs,
  }
  const idx = managedCertificates.value.findIndex((c) => c.id === certId)
  if (idx >= 0) {
    const next = [...managedCertificates.value]
    next[idx] = detail.certificate
    managedCertificates.value = next
  }
  return detail
}

async function createAcmeAccount(
  payload: Omit<UpsertACMEAccountRequest, 'actor'>,
): Promise<ACMEAccountMutationResponse> {
  const opsStore = useOpsStore()
  const resp = await ohpApi.createAcmeAccount({
    ...payload,
    actor: DEFAULT_ACTOR,
  })
  await refreshAcmeAccounts()
  void opsStore.refreshAuditLogs()
  opsStore.setFeedback('success', resp.message || '已创建 ACME 账户')
  return resp
}

async function updateAcmeAccount(
  accountId: string,
  payload: Omit<UpsertACMEAccountRequest, 'actor'>,
): Promise<ACMEAccountMutationResponse> {
  const opsStore = useOpsStore()
  const resp = await ohpApi.updateAcmeAccount(accountId, {
    ...payload,
    actor: DEFAULT_ACTOR,
  })
  await refreshAcmeAccounts()
  void opsStore.refreshAuditLogs()
  opsStore.setFeedback('success', resp.message || '已更新 ACME 账户')
  return resp
}

function requestDeleteAcmeAccount(
  acct: ACMEAccountDTO,
  onDone?: (resp: ACMEAccountMutationResponse) => void,
): void {
  const opsStore = useOpsStore()
  const caLabel = getAcmeCaShortLabel(acct.caProvider)
  opsStore.requestConfirm({
    title: `删除 ACME 账户 · ${acct.name}`,
    description: `将移除 ${caLabel} 账户「${acct.name}」（${acct.email}）及其加密私钥与 EAB 密钥。`,
    riskLevel: 'high',
    hostId: 'global',
    targetType: 'certificate',
    targetObjectId: acct.id,
    targetLabel: `${acct.name} (${caLabel})`,
    actionCode: 'acme_account_delete',
    confirmButtonText: '确认删除账户',
    commandPreview: `删除 ACME 账户「${acct.name}」`,
    impactSummary:
      '若仍有托管证书引用此账户，控制面将拒绝删除；删除仅移除控制面记录，不会删除目标主机上已部署的现有证书文件。',
    execute: async () => {
      try {
        const resp = await ohpApi.deleteAcmeAccount(acct.id, {
          actor: DEFAULT_ACTOR,
          viaConfirmation: true,
        })
        await refreshAcmeAccounts()
        void opsStore.refreshAuditLogs()
        opsStore.setFeedback('success', resp.message || `已删除 ACME 账户「${acct.name}」`)
        onDone?.(resp)
      } catch (err) {
        const msg = err instanceof Error ? err.message : '删除 ACME 账户失败'
        opsStore.setFeedback('error', `删除 ACME 账户失败：${msg}`)
      }
    },
  })
}

async function createCertificate(
  payload: Omit<UpsertManagedCertificateRequest, 'actor'>,
): Promise<ManagedCertificateMutationResponse> {
  const opsStore = useOpsStore()
  const resp = await ohpApi.createManagedCertificate({
    ...payload,
    actor: DEFAULT_ACTOR,
  })
  await Promise.allSettled([
    refreshCertificates(),
    refreshAcmeAccounts(),
    opsStore.refreshDnsAccounts(),
  ])
  void opsStore.refreshAuditLogs()
  opsStore.setFeedback('success', resp.message || '已创建托管证书')
  return resp
}

async function updateCertificate(
  certId: string,
  payload: Omit<UpsertManagedCertificateRequest, 'actor'>,
): Promise<ManagedCertificateMutationResponse> {
  const opsStore = useOpsStore()
  const resp = await ohpApi.updateManagedCertificate(certId, {
    ...payload,
    actor: DEFAULT_ACTOR,
  })
  await Promise.allSettled([
    refreshCertificates(),
    refreshAcmeAccounts(),
    opsStore.refreshDnsAccounts(),
  ])
  void opsStore.refreshAuditLogs()
  opsStore.setFeedback('success', resp.message || '已更新托管证书')
  return resp
}

async function issueCertificate(
  cert: ManagedCertificateDTO,
  options: { forceReissue?: boolean; viaConfirmation?: boolean } = {},
): Promise<ManagedCertificateMutationResponse> {
  const opsStore = useOpsStore()
  issuingCertMap.value = { ...issuingCertMap.value, [cert.id]: true }
  try {
    const resp = await ohpApi.issueManagedCertificate(cert.id, {
      forceReissue: options.forceReissue,
      viaConfirmation: options.viaConfirmation,
      actor: DEFAULT_ACTOR,
    })
    await Promise.allSettled([refreshCertificates(), refreshAcmeAccounts(), loadCertificateDetail(cert.id)])
    void opsStore.refreshAuditLogs()
    if (resp.ok) {
      opsStore.setFeedback('success', resp.message || `托管证书「${cert.name}」签发成功`)
    } else {
      opsStore.setFeedback('error', resp.message || `托管证书「${cert.name}」签发失败`)
    }
    return resp
  } catch (err) {
    const msg = err instanceof Error ? err.message : '证书签发失败'
    opsStore.setFeedback('error', msg)
    throw err
  } finally {
    const next = { ...issuingCertMap.value }
    delete next[cert.id]
    issuingCertMap.value = next
  }
}

function requestForceReissueCertificate(
  cert: ManagedCertificateDTO,
  onDone?: (resp: ManagedCertificateMutationResponse) => void,
): void {
  const opsStore = useOpsStore()
  opsStore.requestConfirm({
    title: `强制重签托管证书 · ${cert.name}`,
    description: `将为「${cert.name}」（${cert.domains.join(', ')}）生成全新私钥并通过 DNS-01 向 ACME CA 重新签发证书。`,
    riskLevel: 'medium',
    hostId: 'global',
    targetType: 'certificate',
    targetObjectId: cert.id,
    targetLabel: cert.name,
    actionCode: 'certificate_force_reissue',
    confirmButtonText: '确认强制重签',
    commandPreview: `ACME DNS-01 强制重签 ${cert.domains.join(', ')} (${getCertKeyAlgoLabel(cert.keyAlgorithm)})`,
    impactSummary:
      '强制重签会消耗 CA 签发限额并轮换证书私钥与指纹；重签不会自动覆写探针或主机名入口的只读 TLS 观测值。',
    execute: async () => {
      try {
        const resp = await issueCertificate(cert, {
          forceReissue: true,
          viaConfirmation: true,
        })
        onDone?.(resp)
      } catch {
        // feedback already set
      }
    },
  })
}

function requestDeleteCertificate(
  cert: ManagedCertificateDTO,
  onDone?: (resp: ManagedCertificateMutationResponse) => void,
): void {
  const opsStore = useOpsStore()
  opsStore.requestConfirm({
    title: `删除托管证书 · ${cert.name}`,
    description: `将从控制面删除托管证书「${cert.name}」（${cert.domains.join(', ')}）及其加密私钥与执行历史。`,
    riskLevel: 'high',
    hostId: 'global',
    targetType: 'certificate',
    targetObjectId: cert.id,
    targetLabel: cert.name,
    actionCode: 'certificate_delete',
    confirmButtonText: '确认删除证书',
    commandPreview: `删除托管证书「${cert.name}」（仅删除控制面记录）`,
    impactSummary:
      '此操作仅移除控制面数据库记录并解除对共享 DNS 账号的引用，绝不会删除任何目标主机磁盘上正在使用的证书文件或卸载面板站点 SSL。',
    execute: async () => {
      try {
        const resp = await ohpApi.deleteManagedCertificate(cert.id, {
          actor: DEFAULT_ACTOR,
          viaConfirmation: true,
        })
        await Promise.allSettled([
          refreshCertificates(),
          refreshAcmeAccounts(),
          opsStore.refreshDnsAccounts(),
        ])
        void opsStore.refreshAuditLogs()
        opsStore.setFeedback('success', resp.message || `已删除托管证书「${cert.name}」`)
        onDone?.(resp)
      } catch (err) {
        const msg = err instanceof Error ? err.message : '删除托管证书失败'
        opsStore.setFeedback('error', `删除托管证书失败：${msg}`)
      }
    },
  })
}

async function verifyCnameDelegation(
  payload: VerifyCNAMEDelegationRequest,
): Promise<VerifyCNAMEDelegationResponse> {
  return ohpApi.verifyCnameDelegation(payload)
}

async function downloadCertificatePem(
  cert: ManagedCertificateDTO,
  part: CertDownloadPart,
  viaConfirmation = false,
): Promise<void> {
  const opsStore = useOpsStore()
  try {
    const { blob, filename } = await ohpApi.downloadCertificateFile(
      cert.id,
      part,
      DEFAULT_ACTOR,
      viaConfirmation,
    )
    if (typeof window !== 'undefined' && typeof document !== 'undefined') {
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = filename
      document.body.appendChild(a)
      a.click()
      document.body.removeChild(a)
      setTimeout(() => URL.revokeObjectURL(url), 1000)
    }
    void opsStore.refreshAuditLogs()
    const partLabel =
      part === 'privkey'
        ? '私钥 privkey.pem（已写入操作审计）'
        : part === 'bundle'
          ? '证书与私钥打包文件（已写入操作审计）'
          : '公钥链 fullchain.pem'
    opsStore.setFeedback('success', `已导出「${cert.name}」的${partLabel}`)
  } catch (err) {
    const msg = err instanceof Error ? err.message : '导出证书文件失败'
    opsStore.setFeedback('error', `导出失败：${msg}`)
    throw err
  }
}

function requestDownloadCertificatePemWithConfirm(
  cert: ManagedCertificateDTO,
  part: 'privkey' | 'bundle',
  callbacks?: { onStart?: () => void; onFinish?: () => void },
) {
  const opsStore = useOpsStore()
  const isBundle = part === 'bundle'
  opsStore.requestConfirm({
    title: isBundle ? `下载证书与私钥打包 ZIP · ${cert.name}` : `导出证书私钥 privkey.pem · ${cert.name}`,
    description: isBundle
      ? `将导出托管证书「${cert.name}」的明文 fullchain.pem 与 privkey.pem 打包文件。`
      : `将导出托管证书「${cert.name}」的明文私钥文件 privkey.pem。`,
    riskLevel: 'high',
    hostId: 'global',
    targetType: 'certificate',
    targetObjectId: cert.id,
    targetLabel: cert.name,
    actionCode: isBundle ? 'certificate_export_bundle' : 'certificate_export_privkey',
    confirmButtonText: isBundle ? '确认导出打包 ZIP' : '确认导出私钥 PEM',
    commandPreview: `POST /api/v1/certificates/${cert.id}/download (part=${part}, viaConfirmation=true, Cache-Control: no-store)`,
    impactSummary:
      '导出内容包含明文 TLS 私钥材料，请妥善保管下载文件并在使用后及时清理；本次导出将强制写入操作审计日志（Cache-Control: no-store）。',
    execute: async () => {
      callbacks?.onStart?.()
      try {
        await downloadCertificatePem(cert, part, true)
      } catch {
        // feedback already set
      } finally {
        callbacks?.onFinish?.()
      }
    },
  })
}

async function createDeployTarget(
  cert: ManagedCertificateDTO,
  payload: Omit<UpsertCertificateDeployTargetRequest, 'actor'>,
): Promise<CertificateDeployTargetMutationResponse> {
  const opsStore = useOpsStore()
  const resp = await ohpApi.createCertificateDeployTarget(cert.id, {
    ...payload,
    actor: DEFAULT_ACTOR,
  })
  await Promise.allSettled([refreshCertificates(), loadCertificateDetail(cert.id)])
  void opsStore.refreshAuditLogs()
  opsStore.setFeedback('success', resp.message || '已添加证书部署目标')
  return resp
}

async function updateDeployTarget(
  cert: ManagedCertificateDTO,
  targetId: string,
  payload: Omit<UpsertCertificateDeployTargetRequest, 'actor'>,
): Promise<CertificateDeployTargetMutationResponse> {
  const opsStore = useOpsStore()
  const resp = await ohpApi.updateCertificateDeployTarget(cert.id, targetId, {
    ...payload,
    actor: DEFAULT_ACTOR,
  })
  await Promise.allSettled([refreshCertificates(), loadCertificateDetail(cert.id)])
  void opsStore.refreshAuditLogs()
  opsStore.setFeedback('success', resp.message || '已更新证书部署目标')
  return resp
}

function requestSaveDeployTargetWithConfirm(
  cert: ManagedCertificateDTO,
  mode: 'create' | 'edit',
  targetId: string | null,
  payload: Omit<UpsertCertificateDeployTargetRequest, 'actor' | 'viaConfirmation'>,
  customShellCommand: string,
  rollbackOnFailure: boolean,
  onDone?: (resp: CertificateDeployTargetMutationResponse) => void,
): void {
  const opsStore = useOpsStore()
  const targetLabel = `${cert.name} → ${payload.name?.trim() || payload.hostId}`
  opsStore.requestConfirm({
    title: `${mode === 'edit' ? '保存修改' : '新增'}自定义后置 Shell 部署目标`,
    description: `将${mode === 'edit' ? '更新' : '创建'}面向主机的自定义后置重载命令，并把完整命令文本写入操作审计。`,
    riskLevel: 'high',
    hostId: payload.hostId,
    targetType: 'certificate',
    targetObjectId: targetId || cert.id,
    targetLabel,
    actionCode: mode === 'edit' ? 'certificate_target_update' : 'certificate_target_create',
    confirmButtonText: '确认保存并记入审计',
    commandPreview: `sh -c ${JSON.stringify(customShellCommand)}`,
    impactSummary: rollbackOnFailure
      ? '执行时严格以目标主机配置的 sshUser 运行（绝不隐式套 sudo -n），强制 60 秒超时与 8KB 输出截断；若命令返回非零退出码将自动回滚备份证书与私钥。'
      : '执行时严格以目标主机配置的 sshUser 运行（绝不隐式套 sudo -n），强制 60 秒超时与 8KB 输出截断；注意：已关闭失败自动回滚，命令失败后新证书与私钥文件将保留在目标机上。',
    execute: async () => {
      try {
        const resp =
          mode === 'edit' && targetId
            ? await updateDeployTarget(cert, targetId, {
                ...payload,
                viaConfirmation: true,
              })
            : await createDeployTarget(cert, {
                ...payload,
                viaConfirmation: true,
              })
        onDone?.(resp)
      } catch (err) {
        const msg = err instanceof Error ? err.message : '保存部署目标失败'
        opsStore.setFeedback('error', `保存部署目标失败：${msg}`)
      }
    },
  })
}

function requestDeleteDeployTarget(
  cert: ManagedCertificateDTO,
  target: CertificateDeployTargetDTO,
  onDone?: (resp: CertificateDeployTargetMutationResponse) => void,
): void {
  const opsStore = useOpsStore()
  opsStore.requestConfirm({
    title: `删除证书部署目标 · ${target.name}`,
    description: `将从托管证书「${cert.name}」解绑并删除部署目标「${target.name}」。`,
    riskLevel: 'high',
    hostId: target.hostId,
    targetType: 'certificate',
    targetObjectId: target.id,
    targetLabel: `${cert.name} → ${target.name}`,
    actionCode: 'certificate_target_delete',
    confirmButtonText: '确认删除目标',
    commandPreview: `删除部署目标「${target.name}」（仅移除控制面记录）`,
    impactSummary:
      '此操作仅移除控制面部署目标记录，绝不会删除目标主机磁盘上已写入的证书或私钥文件，也不会卸载面板站点 SSL。',
    execute: async () => {
      try {
        const resp = await ohpApi.deleteCertificateDeployTarget(cert.id, target.id, {
          actor: DEFAULT_ACTOR,
          viaConfirmation: true,
        })
        await Promise.allSettled([refreshCertificates(), loadCertificateDetail(cert.id)])
        void opsStore.refreshAuditLogs()
        opsStore.setFeedback('success', resp.message || `已删除部署目标「${target.name}」`)
        onDone?.(resp)
      } catch (err) {
        const msg = err instanceof Error ? err.message : '删除部署目标失败'
        opsStore.setFeedback('error', `删除部署目标失败：${msg}`)
      }
    },
  })
}

async function deployCertificateNow(
  cert: ManagedCertificateDTO,
): Promise<DeployCertificateResponse> {
  const opsStore = useOpsStore()
  deployingCertMap.value = { ...deployingCertMap.value, [cert.id]: true }
  try {
    const resp = await ohpApi.deployManagedCertificate(cert.id, {
      actor: DEFAULT_ACTOR,
      viaConfirmation: true,
    })
    await Promise.allSettled([refreshCertificates(), loadCertificateDetail(cert.id)])
    void opsStore.refreshAuditLogs()
    if (resp.ok) {
      opsStore.setFeedback('success', resp.message || `托管证书「${cert.name}」已下发至全部启用目标`)
    } else if (resp.succeededCount > 0) {
      opsStore.setFeedback('warn', resp.message)
    } else {
      opsStore.setFeedback('error', resp.message || `托管证书「${cert.name}」下发未完成`)
    }
    return resp
  } catch (err) {
    const msg = err instanceof Error ? err.message : '批量下发证书失败'
    opsStore.setFeedback('error', msg)
    throw err
  } finally {
    const next = { ...deployingCertMap.value }
    delete next[cert.id]
    deployingCertMap.value = next
  }
}

async function deployTargetNow(
  cert: ManagedCertificateDTO,
  target: CertificateDeployTargetDTO,
): Promise<DeployCertificateResponse> {
  const opsStore = useOpsStore()
  deployingTargetMap.value = { ...deployingTargetMap.value, [target.id]: true }
  try {
    const resp = await ohpApi.deployCertificateTarget(cert.id, target.id, {
      actor: DEFAULT_ACTOR,
      viaConfirmation: true,
    })
    await Promise.allSettled([refreshCertificates(), loadCertificateDetail(cert.id)])
    void opsStore.refreshAuditLogs()
    if (resp.ok) {
      opsStore.setFeedback('success', resp.message || `已将证书下发至「${target.name}」`)
    } else {
      opsStore.setFeedback('error', resp.message || `目标「${target.name}」下发失败`)
    }
    return resp
  } catch (err) {
    const msg = err instanceof Error ? err.message : '单目标下发失败'
    opsStore.setFeedback('error', msg)
    throw err
  } finally {
    const next = { ...deployingTargetMap.value }
    delete next[target.id]
    deployingTargetMap.value = next
  }
}

function requestDeployCertificate(
  cert: ManagedCertificateDTO,
  enabledCount: number,
  onDone?: (resp: DeployCertificateResponse) => void,
): void {
  const opsStore = useOpsStore()
  opsStore.requestConfirm({
    title: `批量立即下发托管证书 · ${cert.name}`,
    description: `将当前已签发证书顺序下发至「${cert.name}」关联的 ${enabledCount} 个已启用部署目标并触发对应重载动作。`,
    riskLevel: 'medium',
    hostId: 'global',
    targetType: 'certificate',
    targetObjectId: cert.id,
    targetLabel: `${cert.name} (${enabledCount} 个目标)`,
    actionCode: 'certificate_deploy',
    confirmButtonText: '确认批量下发',
    commandPreview: `顺序下发 ${cert.name}（指纹 ${cert.certFingerprint?.slice(0, 12) || '—'}）至 ${enabledCount} 个启用目标`,
    impactSummary:
      '下发前会自动刷新各主机在线状态：断联主机将触发断联写保护并标为待补发，其余在线目标继续下发；写入前先备份旧文件，严禁修改探针或入口只读 TLS 观测。',
    execute: async () => {
      try {
        const resp = await deployCertificateNow(cert)
        onDone?.(resp)
      } catch {
        // feedback already set
      }
    },
  })
}

function requestDeployTarget(
  cert: ManagedCertificateDTO,
  target: CertificateDeployTargetDTO,
  onDone?: (resp: DeployCertificateResponse) => void,
): void {
  const opsStore = useOpsStore()
  const reloadLabel = getHostReloadActionLabel(target.config.reloadAction)
  const btSiteName = target.config.siteName || target.name
  const btSiteTypeLabel = getBtSiteTypeLabel(target.config.siteType)
  const cmdPreview =
    target.targetType === 'managed_host_file'
      ? `写入 ${target.config.certPath || 'fullchain.pem'} (0644) & ${target.config.keyPath || 'privkey.pem'} (0600) → ${reloadLabel}`
      : target.targetType === 'one_panel_site'
        ? target.config.deployMode === 'website_id'
          ? `1Panel 网站 SSL API → 绑定上传网站 #${target.config.websiteId ?? '—'}${target.config.websiteName ? ` (${target.config.websiteName})` : ''}`
          : `1Panel 网站 SSL API → 覆盖更新证书 #${target.config.sslId ?? '—'}${target.config.sslPrimaryDomain ? ` (${target.config.sslPrimaryDomain})` : ''} 并同步关联站点`
        : target.targetType === 'bt_panel_site'
          ? `宝塔 API (${target.config.siteType === 'docker' ? '/mod/docker/com/set_site_ssl' : '/site?action=SetSSL'}) → ${btSiteTypeLabel}「${btSiteName}」`
          : `下发证书至 ${target.name}`
  const impactSummary =
    target.targetType === 'one_panel_site'
      ? '直接复用该主机已保存的 1Panel 凭据，仅调用网站 SSL 接口（绝不触碰 1Panel 面板自身控制台 HTTPS）；若 1Panel 插件停用将返回 403 拦截，若主机断联将触发断联写保护返回 409 并标为待补发。'
      : target.targetType === 'bt_panel_site'
        ? '复用目标主机已加密保存的宝塔凭据，仅部署网站 SSL（绝不修改宝塔面板自身控制台 HTTPS）；若 bt-panel 插件已停用将返回 403 拦截，若目标主机断联将触发断联写保护返回 409 并标为待补发。'
        : '写入前自动备份已有证书与私钥并原子替换；若目标主机当前断联，将被断联写保护拦截并返回 409 且记入 blocked 审计。'
  opsStore.requestConfirm({
    title: `立即下发证书 · ${target.name}`,
    description: `将托管证书「${cert.name}」下发至「${target.hostName || target.hostId}」的目标「${target.name}」。`,
    riskLevel: target.config.reloadAction === 'custom_shell' ? 'high' : 'medium',
    hostId: target.hostId,
    targetType: 'certificate',
    targetObjectId: target.id,
    targetLabel: `${cert.name} → ${target.name}`,
    actionCode: 'certificate_deploy',
    confirmButtonText:
      target.status === 'blocked_disconnected' || target.status === 'pending_retry'
        ? '确认立即补发'
        : '确认立即下发',
    commandPreview: cmdPreview,
    impactSummary,
    execute: async () => {
      try {
        const resp = await deployTargetNow(cert, target)
        onDone?.(resp)
      } catch {
        // feedback already set
      }
    },
  })
}

export function useCertificatesStore() {
  return {
    acmeAccounts,
    isLoadingAcmeAccounts,
    acmeLoadError,
    managedCertificates,
    certificatesSummary,
    totalAlertCount,
    isLoadingCertificates,
    certificatesLoadError,
    activeCertificateTargets,
    activeCertificateRuns,
    isIssuingCert,
    isDeployingCert,
    isDeployingTarget,
    refreshAcmeAccounts,
    refreshCertificates,
    loadCertificateDetail,
    createAcmeAccount,
    updateAcmeAccount,
    requestDeleteAcmeAccount,
    createCertificate,
    updateCertificate,
    issueCertificate,
    requestForceReissueCertificate,
    requestDeleteCertificate,
    createDeployTarget,
    updateDeployTarget,
    requestSaveDeployTargetWithConfirm,
    requestDeleteDeployTarget,
    requestDeployCertificate,
    requestDeployTarget,
    verifyCnameDelegation,
    downloadCertificatePem,
    requestDownloadCertificatePemWithConfirm,
  }
}
