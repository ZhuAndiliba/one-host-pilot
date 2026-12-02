import { computed, ref } from 'vue'
import { ApiError, ohpApi } from '@/lib/api'
import type {
  BtTestConnectionRequest,
  UpsertBtBindingRequest,
} from '@/lib/api'
import type {
  ActionFeedback,
  AuditLogEntry,
  AuditTargetType,
  BtPanelActionCode,
  BtProject,
  BusinessService,
  DeploymentInstance,
  DiscoverySyncResponse,
  DNSProviderAccountDTO,
  DNSProviderAccountMutationResponse,
  DNSProviderKind,
  DNSRecord,
  DNSRecordMutationResponse,
  DomainDNSRecordsResponse,
  FirewallRule,
  HostDetailBundle,
  HostProcess,
  HostProcessDetail,
  HostProcessListResponse,
  HostnameEndpoint,
  NetworkLiveResponse,
  NginxSite,
  PendingKernelAction,
  ProbeEndpointResponse,
  Project,
  RegisteredDomain,
  RegisterHostRequest,
  RemoteInstallProbeResponse,
  RotateCredentialResponse,
  ServerNode,
  SshKey,
  SyncDomainsRequest,
  SyncDomainsResponse,
  TestDNSProvidersRequest,
  TestDNSProvidersResponse,
  TestHostSSHRequest,
  UnmappedHostProcess,
  UpdateHostRequest,
  UpdatePluginSettingsRequest,
  UpsertDNSProviderAccountRequest,
  UpsertDNSRecordRequest,
  UpsertHostSSHConfigRequest,
} from '@/types/domain'

export type DataMode = 'live' | 'error'

const DEFAULT_ACTOR = 'lin-admin'
const DEFAULT_POLL_INTERVAL_MS = 10_000

const servers = ref<ServerNode[]>([])
const hostDetails = ref<Record<string, HostDetailBundle>>({})
const hostAuditLogsMap = ref<Record<string, AuditLogEntry[]>>({})
const projects = ref<Project[]>([])
const services = ref<BusinessService[]>([])
const unmappedHostProcesses = ref<UnmappedHostProcess[]>([])
const registeredDomains = ref<RegisteredDomain[]>([])
const hostnameEndpoints = ref<HostnameEndpoint[]>([])
const dnsAccounts = ref<DNSProviderAccountDTO[]>([])
const isLoadingDnsAccounts = ref<boolean>(false)
const auditLogs = ref<AuditLogEntry[]>([])

const pendingAction = ref<PendingKernelAction | null>(null)
const isExecutingAction = ref<boolean>(false)
const lastActionFeedback = ref<ActionFeedback | null>(null)

const dataMode = ref<DataMode>('live')
const hasInitialized = ref<boolean>(false)
const isLoading = ref<boolean>(false)
const isRefreshing = ref<boolean>(false)
const isDiscovering = ref<boolean>(false)
const isSyncingDomains = ref<boolean>(false)
const lastSyncedAt = ref<string | null>(null)
const apiError = ref<string | null>(null)
const loadingHostDetailIds = ref<Record<string, boolean>>({})
const hostDetailErrors = ref<Record<string, string | null>>({})
const activeHostDetailId = ref<string | null>(null)
const domainRecordsByDomain = ref<Record<string, DomainDNSRecordsResponse>>({})
const loadingDomainRecords = ref<Record<string, boolean>>({})
const domainRecordsError = ref<Record<string, string | null>>({})

let pollTimer: ReturnType<typeof setInterval> | null = null
let visibilityListenerAttached = false

function uid(prefix: string): string {
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`
}

function nowIso(): string {
  return new Date().toISOString()
}

function setFeedback(tone: ActionFeedback['tone'], message: string, detail?: string): void {
  const trimmedDetail = detail?.trim()
  lastActionFeedback.value = {
    id: uid('fb'),
    tone,
    message,
    detail: trimmedDetail ? trimmedDetail.slice(0, 600) : undefined,
    timestamp: nowIso(),
  }
}

function clearFeedback(): void {
  lastActionFeedback.value = null
}

function upsertAuditLogLocal(entry: AuditLogEntry): void {
  const deduped = auditLogs.value.filter((item) => item.id !== entry.id)
  auditLogs.value = [entry, ...deduped].slice(0, 200)

  if (entry.hostId) {
    const current = hostAuditLogsMap.value[entry.hostId] ?? []
    const nextHostLogs = [entry, ...current.filter((item) => item.id !== entry.id)].slice(0, 100)
    hostAuditLogsMap.value = {
      ...hostAuditLogsMap.value,
      [entry.hostId]: nextHostLogs,
    }
  }
}

function appendAuditLog(
  entry: Omit<AuditLogEntry, 'id' | 'timestamp'> & { timestamp?: string },
): AuditLogEntry {
  const created: AuditLogEntry = {
    ...entry,
    id: uid('aud'),
    timestamp: entry.timestamp ?? nowIso(),
  }
  upsertAuditLogLocal(created)
  return created
}

function upsertServerLocal(node: ServerNode): void {
  const idx = servers.value.findIndex((s) => s.id === node.id)
  if (idx === -1) {
    servers.value = [...servers.value, node]
  } else {
    const next = [...servers.value]
    next[idx] = node
    servers.value = next
  }
}

/* ============================================================================
 * 实时控制面数据同步（ohpd REST API）
 * ========================================================================== */

async function refreshHosts(): Promise<boolean> {
  try {
    const list = await ohpApi.listHosts()
    servers.value = list
    dataMode.value = 'live'
    apiError.value = null
    lastSyncedAt.value = nowIso()
    return true
  } catch (err) {
    dataMode.value = 'error'
    apiError.value = err instanceof Error ? err.message : '无法连接 ohpd 控制面'
    return false
  }
}

async function fetchHostDetail(
  hostId: string,
  options?: { silent?: boolean },
): Promise<HostDetailBundle | undefined> {
  if (!hostId) return undefined
  const silent = Boolean(options?.silent)
  if (!silent) {
    loadingHostDetailIds.value = { ...loadingHostDetailIds.value, [hostId]: true }
  }
  try {
    const bundle = await ohpApi.getHostDetail(hostId)
    const { host, auditLogs: detailLogs, ...detail } = bundle
    hostDetails.value = {
      ...hostDetails.value,
      [hostId]: detail,
    }
    if (host) {
      upsertServerLocal(host)
    }
    if (Array.isArray(detailLogs)) {
      hostAuditLogsMap.value = {
        ...hostAuditLogsMap.value,
        [hostId]: detailLogs,
      }
    }
    hostDetailErrors.value = { ...hostDetailErrors.value, [hostId]: null }
    dataMode.value = 'live'
    apiError.value = null
    lastSyncedAt.value = nowIso()
    return detail
  } catch (err) {
    const msg =
      err instanceof ApiError && err.status === 404
        ? '主机不存在于 ohpd 注册列表中'
        : err instanceof Error
          ? err.message
          : '加载单机详情失败'
    hostDetailErrors.value = { ...hostDetailErrors.value, [hostId]: msg }
    if (!(err instanceof ApiError && err.status === 404)) {
      dataMode.value = 'error'
      apiError.value = msg
    }
    return undefined
  } finally {
    if (!silent) {
      const next = { ...loadingHostDetailIds.value }
      delete next[hostId]
      loadingHostDetailIds.value = next
    }
  }
}

async function refreshAuditLogs(): Promise<boolean> {
  try {
    const logs = await ohpApi.listAudit({ limit: 150 })
    auditLogs.value = logs
    return true
  } catch {
    return false
  }
}

async function refreshServices(): Promise<boolean> {
  try {
    const payload = await ohpApi.listServices()
    projects.value = payload.projects
    services.value = payload.services
    return true
  } catch {
    return false
  }
}

async function refreshDnsAccounts(): Promise<boolean> {
  isLoadingDnsAccounts.value = true
  try {
    dnsAccounts.value = await ohpApi.listDnsAccounts()
    return true
  } catch {
    return false
  } finally {
    isLoadingDnsAccounts.value = false
  }
}

async function refreshDomains(): Promise<boolean> {
  try {
    const payload = await ohpApi.listDomains()
    registeredDomains.value = payload.domains
    hostnameEndpoints.value = payload.endpoints
    void refreshDnsAccounts()
    return true
  } catch {
    return false
  }
}

async function refreshAll(options?: { silent?: boolean; hostId?: string }): Promise<boolean> {
  if (isRefreshing.value) return dataMode.value === 'live'
  const silent = Boolean(options?.silent)
  isRefreshing.value = true
  if (!hasInitialized.value && !silent) {
    isLoading.value = true
  }

  try {
    const [hostsRes, auditRes, servicesRes, domainsRes] = await Promise.allSettled([
      ohpApi.listHosts(),
      ohpApi.listAudit({ limit: 150 }),
      ohpApi.listServices(),
      ohpApi.listDomains(),
    ])

    let firstError: string | null = null

    if (hostsRes.status === 'fulfilled') {
      servers.value = hostsRes.value
    } else {
      firstError = hostsRes.reason instanceof Error ? hostsRes.reason.message : '主机列表拉取失败'
    }

    if (auditRes.status === 'fulfilled') {
      auditLogs.value = auditRes.value
    } else if (!firstError) {
      firstError = auditRes.reason instanceof Error ? auditRes.reason.message : '审计日志拉取失败'
    }

    if (servicesRes.status === 'fulfilled') {
      projects.value = servicesRes.value.projects
      services.value = servicesRes.value.services
    } else if (!firstError) {
      firstError = servicesRes.reason instanceof Error ? servicesRes.reason.message : '服务列表拉取失败'
    }

    if (domainsRes.status === 'fulfilled') {
      registeredDomains.value = domainsRes.value.domains
      hostnameEndpoints.value = domainsRes.value.endpoints
      void refreshDnsAccounts()
    } else if (!firstError) {
      firstError = domainsRes.reason instanceof Error ? domainsRes.reason.message : '域名资产拉取失败'
    }

    const detailTarget = options?.hostId ?? activeHostDetailId.value
    if (detailTarget && hostsRes.status === 'fulfilled') {
      await fetchHostDetail(detailTarget, { silent: true })
    }

    if (hostsRes.status === 'fulfilled' && !firstError) {
      dataMode.value = 'live'
      apiError.value = null
      lastSyncedAt.value = nowIso()
      return true
    }

    if (hostsRes.status === 'rejected') {
      dataMode.value = 'error'
      apiError.value = firstError ?? 'ohpd 控制面暂不可达'
      return false
    }

    // Core hosts succeeded even if a secondary endpoint had a transient error
    dataMode.value = 'live'
    apiError.value = firstError
    lastSyncedAt.value = nowIso()
    return true
  } finally {
    hasInitialized.value = true
    isLoading.value = false
    isRefreshing.value = false
  }
}

function handleVisibilityChange(): void {
  if (typeof document !== 'undefined' && document.visibilityState === 'visible') {
    void refreshAll({ silent: true })
  }
}

function startPolling(intervalMs = DEFAULT_POLL_INTERVAL_MS): void {
  if (typeof window === 'undefined') return
  if (pollTimer === null) {
    pollTimer = setInterval(() => {
      if (typeof document !== 'undefined' && document.visibilityState !== 'visible') {
        return
      }
      void refreshAll({ silent: true })
    }, intervalMs)
  }
  if (!visibilityListenerAttached && typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', handleVisibilityChange)
    visibilityListenerAttached = true
  }
}

function stopPolling(): void {
  if (pollTimer !== null) {
    clearInterval(pollTimer)
    pollTimer = null
  }
  if (visibilityListenerAttached && typeof document !== 'undefined') {
    document.removeEventListener('visibilitychange', handleVisibilityChange)
    visibilityListenerAttached = false
  }
}

function setActiveHostDetailId(hostId: string | null): void {
  activeHostDetailId.value = hostId
}

function isLoadingHostDetail(hostId: string): boolean {
  return Boolean(loadingHostDetailIds.value[hostId])
}

function getHostDetailError(hostId: string): string | null {
  return hostDetailErrors.value[hostId] ?? null
}

/* ============================================================================
 * 内核确认机制（对接 POST /api/v1/hosts/:id/actions）
 * ========================================================================== */

function requestConfirm(action: Omit<PendingKernelAction, 'id'>): void {
  pendingAction.value = {
    ...action,
    id: uid('act'),
  }
}

async function confirmPendingAction(): Promise<boolean> {
  const action = pendingAction.value
  if (!action || isExecutingAction.value) return false
  isExecutingAction.value = true
  try {
    await action.execute()
    return true
  } finally {
    pendingAction.value = null
    isExecutingAction.value = false
  }
}

function cancelPendingAction(): void {
  if (isExecutingAction.value) return
  const action = pendingAction.value
  if (!action) return
  pendingAction.value = null
  setFeedback('warn', `已取消操作：${action.title}`)
}

function buildActionFeedbackDetail(output?: string, backupPath?: string): string | undefined {
  const parts: string[] = []
  if (backupPath?.trim()) {
    parts.push(`备份文件: ${backupPath.trim()}`)
  }
  if (output?.trim()) {
    parts.push(output.trim())
  }
  return parts.length > 0 ? parts.join('\n') : undefined
}

async function executeHostAction(params: {
  hostId: string
  targetType: AuditTargetType
  targetObjectId?: string
  targetLabel: string
  actionCode: string
  actionLabel: string
  reason?: string
  params?: Record<string, string>
}): Promise<boolean> {
  try {
    const resp = await ohpApi.postHostAction(params.hostId, {
      actor: DEFAULT_ACTOR,
      targetType: params.targetType,
      targetObjectId: params.targetObjectId,
      targetLabel: params.targetLabel,
      actionCode: params.actionCode,
      action: params.actionLabel,
      reason: params.reason,
      params: params.params,
      viaConfirmation: true,
    })

    if (resp.auditLog) {
      upsertAuditLogLocal(resp.auditLog)
    }

    const detail = buildActionFeedbackDetail(resp.output, resp.backupPath)
    if (resp.ok) {
      setFeedback('success', resp.message || `已完成：${params.actionLabel}`, detail)
    } else {
      setFeedback(
        'error',
        resp.message || `${params.hostId} 已拦截或执行失败「${params.actionLabel}」。`,
        detail,
      )
    }

    void refreshAuditLogs()
    void refreshHosts()
    void fetchHostDetail(params.hostId, { silent: true })
    return resp.ok
  } catch (err) {
    const msg = err instanceof Error ? err.message : '请求控制面失败'
    setFeedback('error', `执行「${params.actionLabel}」失败：${msg}`)
    return false
  }
}

/* ============================================================================
 * 查询与只读计算
 * ========================================================================== */

function serverById(id: string): ServerNode | undefined {
  return servers.value.find((s) => s.id === id)
}

function hostDetailById(hostId: string): HostDetailBundle | undefined {
  return hostDetails.value[hostId]
}

function projectById(id: string): Project | undefined {
  return projects.value.find((p) => p.id === id)
}

function serviceById(id: string): BusinessService | undefined {
  return services.value.find((s) => s.id === id)
}

function registeredDomainById(id: string): RegisteredDomain | undefined {
  return registeredDomains.value.find((d) => d.id === id)
}

function endpointById(id: string): HostnameEndpoint | undefined {
  return hostnameEndpoints.value.find((e) => e.id === id)
}

function getHostAuditLogs(hostId: string): AuditLogEntry[] {
  const merged = new Map<string, AuditLogEntry>()
  for (const item of auditLogs.value) {
    if (item.hostId === hostId) merged.set(item.id, item)
  }
  for (const item of hostAuditLogsMap.value[hostId] ?? []) {
    if (!merged.has(item.id)) merged.set(item.id, item)
  }
  return Array.from(merged.values()).sort((a, b) => b.timestamp.localeCompare(a.timestamp))
}

function getHostServices(hostId: string): BusinessService[] {
  return services.value.filter((svc) => svc.instances.some((inst) => inst.hostId === hostId))
}

function getHostEndpoints(hostId: string): HostnameEndpoint[] {
  return hostnameEndpoints.value.filter((ep) => ep.linkedHostId === hostId)
}

function getHostUnmappedProcesses(hostId: string): UnmappedHostProcess[] {
  return unmappedHostProcesses.value.filter((proc) => proc.hostId === hostId)
}

function getEndpointsByDomain(domainId: string): HostnameEndpoint[] {
  return hostnameEndpoints.value.filter((ep) => ep.registeredDomainId === domainId)
}

function getEndpointsByService(serviceId: string): HostnameEndpoint[] {
  return hostnameEndpoints.value.filter((ep) => ep.linkedServiceId === serviceId)
}

function getNginxSiteRef(
  hostId: string,
  siteId: string,
): { host: ServerNode; site: NginxSite } | undefined {
  const host = serverById(hostId)
  const detail = hostDetailById(hostId)
  if (!host || !detail) return undefined
  const site = detail.nginxSites.find((s) => s.id === siteId)
  if (!site) return undefined
  return { host, site }
}

const summaryStats = computed(() => {
  const allServers = servers.value
  let onlineServers = 0
  let staleServers = 0
  let disconnectedServers = 0
  let totalAnomalies = 0
  let criticalAnomalies = 0

  for (const srv of allServers) {
    if (srv.probeStatus === 'online') onlineServers += 1
    else if (srv.probeStatus === 'stale') staleServers += 1
    else disconnectedServers += 1

    totalAnomalies += srv.anomalies.length
    criticalAnomalies += srv.anomalies.filter((a) => a.severity === 'critical').length
  }

  const degradedServices = services.value.filter(
    (svc) =>
      svc.runtimeRollupStatus !== 'healthy' ||
      svc.entryCheck.status === 'fail' ||
      svc.entryCheck.status === 'warn',
  ).length

  const expiringDomains = registeredDomains.value.filter(
    (d) =>
      Boolean(d.expiresAt && d.expiresAt.trim().length > 0) &&
      (d.status === 'expiring_soon' || d.daysUntilExpiry <= 30),
  ).length

  const failingEndpoints = hostnameEndpoints.value.filter(
    (ep) => ep.endpointHealth === 'error' || ep.endpointHealth === 'degraded',
  ).length

  return {
    totalServers: allServers.length,
    onlineServers,
    staleServers,
    disconnectedServers,
    totalAnomalies,
    criticalAnomalies,
    degradedServices,
    expiringDomains,
    failingEndpoints,
  }
})

/* ============================================================================
 * 受内核确认保护的运维操作（经 ohpd 确认闸门 + PostgreSQL 审计流水）
 * ========================================================================== */

function requestAddSshKey(
  hostId: string,
  payload: {
    label: string
    owner: string
    keyType: SshKey['keyType']
    publicKeyPreview?: string
  },
): void {
  const host = serverById(hostId)
  if (!host) return

  const cleanLabel = payload.label.trim()
  const cleanOwner = payload.owner.trim() || DEFAULT_ACTOR
  if (!cleanLabel) return

  requestConfirm({
    title: `向 ${host.id} 写入 SSH 公钥`,
    description: `将公钥「${cleanLabel}」(${payload.keyType}) 追加到目标主机授权列表，归属人：${cleanOwner}。`,
    riskLevel: 'high',
    hostId,
    targetType: 'ssh_key',
    targetObjectId: cleanLabel,
    targetLabel: cleanLabel,
    actionCode: 'ssh.key.add',
    confirmButtonText: '确认写入公钥',
    commandPreview: `ohpd ssh-key append --host=${host.id} --label="${cleanLabel}" --type=${payload.keyType}`,
    impactSummary:
      '写入后持有对应私钥的终端即可通过 SSH 登录该节点，操作将经 ohpd 闸门校验并写入 PostgreSQL 审计日志。',
    execute: async () => {
      await executeHostAction({
        hostId,
        targetType: 'ssh_key',
        targetObjectId: cleanLabel,
        targetLabel: cleanLabel,
        actionCode: 'ssh.key.add',
        actionLabel: '新增 SSH 授权公钥',
        reason: `keyType=${payload.keyType}, owner=${cleanOwner}`,
      })
    },
  })
}

function requestRevokeSshKey(hostId: string, keyId: string): void {
  const host = serverById(hostId)
  const detail = hostDetailById(hostId)
  const key = detail?.sshKeys.find((k) => k.id === keyId)
  if (!host || !key || key.status === 'revoked') return

  requestConfirm({
    title: `吊销 ${host.id} 上的 SSH 公钥`,
    description: `立即吊销公钥「${key.label}」（归属：${key.owner}，指纹：${key.fingerprint.slice(0, 24)}...）。`,
    riskLevel: 'high',
    hostId,
    targetType: 'ssh_key',
    targetObjectId: key.id,
    targetLabel: key.label,
    actionCode: 'ssh.key.revoke',
    confirmButtonText: '确认吊销',
    commandPreview: `ohpd ssh-key revoke --host=${host.id} --fingerprint="${key.fingerprint}"`,
    impactSummary: '吊销后该私钥无法发起新的 SSH 会话（不影响已建立的现有连接）。',
    execute: async () => {
      await executeHostAction({
        hostId,
        targetType: 'ssh_key',
        targetObjectId: key.id,
        targetLabel: key.label,
        actionCode: 'ssh.key.revoke',
        actionLabel: '吊销 SSH 公钥',
        reason: `owner=${key.owner}`,
      })
    },
  })
}

function requestUfwAddRule(
  hostId: string,
  payload: {
    port: string
    proto: 'tcp' | 'udp' | 'any'
    ruleAction: 'allow' | 'deny' | 'limit'
    direction?: 'in' | 'out'
    source?: string
    comment?: string
    onSuccess?: () => void
  },
): void {
  const host = serverById(hostId)
  if (!host) return

  const port = payload.port.trim()
  const proto = payload.proto
  const direction = payload.direction === 'out' ? 'out' : 'in'
  const source = (payload.source ?? '').trim()
  const isSpecificSource =
    source !== '' &&
    !['any', 'anywhere', 'anywhere (v6)', '0.0.0.0/0', '::/0'].includes(source.toLowerCase())
  const comment = (payload.comment ?? '').trim()
  const actionCode =
    payload.ruleAction === 'allow'
      ? 'ufw_allow'
      : payload.ruleAction === 'limit'
        ? 'ufw_limit'
        : 'ufw_deny'
  const portSpec = proto === 'any' ? port : `${port}/${proto}`
  const verbLabel =
    payload.ruleAction === 'allow' ? '放行' : payload.ruleAction === 'limit' ? '限速' : '拒绝'
  const dirPrefix = direction === 'out' ? '出站 ' : ''
  const srcSuffix = isSpecificSource ? ` · 来源 ${source}` : ''
  const targetLabel = comment ? `${portSpec} (${comment})` : portSpec

  const actionParams: Record<string, string> = {
    port,
    proto,
    direction,
  }
  if (isSpecificSource) {
    actionParams.source = source
  }
  if (comment) {
    actionParams.comment = comment
  }

  let cmdPreview: string
  if (isSpecificSource) {
    cmdPreview = `ufw ${payload.ruleAction}${direction === 'out' ? ' out' : ''} from ${source} to any port ${port}${proto === 'any' ? '' : ` proto ${proto}`}${comment ? ` comment '${comment}'` : ''}`
  } else {
    cmdPreview = `ufw ${payload.ruleAction}${direction === 'out' ? ' out' : ''} ${portSpec}${comment ? ` comment '${comment}'` : ''}`
  }

  requestConfirm({
    title: `${verbLabel} UFW ${dirPrefix}端口 ${portSpec}`,
    description: `在 ${host.name} (${host.id}) 上通过原生 UFW 添加${dirPrefix}${verbLabel}规则 ${portSpec}${srcSuffix}${comment ? `（备注：${comment}）` : ''}。`,
    riskLevel: payload.ruleAction === 'deny' ? 'high' : 'medium',
    hostId,
    targetType: 'firewall',
    targetObjectId: portSpec,
    targetLabel,
    actionCode,
    confirmButtonText: `确认${verbLabel}端口`,
    commandPreview: cmdPreview,
    impactSummary:
      '操作经 ohpd 内核闸门执行并写入审计日志（SSH 管理端口受防锁死保护）。规则变更后将立即同步最新状态。',
    execute: async () => {
      const ok = await executeHostAction({
        hostId,
        targetType: 'firewall',
        targetObjectId: portSpec,
        targetLabel,
        actionCode,
        actionLabel: `${verbLabel} UFW 端口 ${portSpec}`,
        params: actionParams,
      })
      if (ok) {
        payload.onSuccess?.()
      }
    },
  })
}

function requestUfwDeleteRule(
  hostId: string,
  rule: FirewallRule,
  onSuccess?: () => void,
): void {
  const host = serverById(hostId)
  if (!host) return

  const cleanPortProto = rule.portProto.replace(/\s*\(v6\)\s*$/i, '').trim()
  const ruleAction =
    rule.action === 'deny' ? 'deny' : rule.action === 'limit' ? 'limit' : 'allow'
  const direction = rule.direction === 'out' ? 'out' : 'in'
  const rawSource = (rule.source ?? '').trim()
  const isSpecificSource =
    rawSource !== '' &&
    !['any', 'anywhere', 'anywhere (v6)', '0.0.0.0/0', '::/0'].includes(rawSource.toLowerCase())
  const targetLabel = rule.comment ? `${cleanPortProto} (${rule.comment})` : cleanPortProto

  const actionParams: Record<string, string> = {
    portProto: cleanPortProto,
    ruleAction,
    direction,
  }
  if (isSpecificSource) {
    actionParams.source = rawSource
  }

  const [portOnly, protoOnly] = cleanPortProto.split('/')
  const cmdPreview = isSpecificSource
    ? `ufw --force delete ${ruleAction}${direction === 'out' ? ' out' : ''} from ${rawSource} to any port ${portOnly}${protoOnly ? ` proto ${protoOnly}` : ''}`
    : `ufw --force delete ${ruleAction}${direction === 'out' ? ' out' : ''} ${cleanPortProto}`

  requestConfirm({
    title: `删除 UFW 规则 ${ruleAction} ${cleanPortProto}`,
    description: `在 ${host.name} (${host.id}) 上删除原生 UFW 防火墙规则：${direction.toUpperCase()} ${ruleAction} ${cleanPortProto}${isSpecificSource ? ` · 来源 ${rawSource}` : ''}${rule.comment ? `（备注：${rule.comment}）` : ''}。`,
    riskLevel: 'high',
    hostId,
    targetType: 'firewall',
    targetObjectId: cleanPortProto,
    targetLabel,
    actionCode: 'ufw_delete',
    confirmButtonText: '确认删除规则',
    commandPreview: cmdPreview,
    impactSummary:
      '删除放行或限速规则可能导致对应端口的访问立即中断（SSH 管理端口受防锁死保护）。变更后将立即同步规则表。',
    execute: async () => {
      const ok = await executeHostAction({
        hostId,
        targetType: 'firewall',
        targetObjectId: cleanPortProto,
        targetLabel,
        actionCode: 'ufw_delete',
        actionLabel: `删除 UFW 规则 ${cleanPortProto}`,
        params: actionParams,
      })
      if (ok) {
        onSuccess?.()
      }
    },
  })
}

function requestUfwServiceAction(
  hostId: string,
  verb: 'reload' | 'enable' | 'disable',
  onSuccess?: () => void,
): void {
  const host = serverById(hostId)
  if (!host) return

  const sshPort = hostDetailById(hostId)?.sshPolicy?.port
  const sshNote =
    typeof sshPort === 'number' && sshPort > 0 && sshPort !== 22
      ? `22/tcp 与 ${sshPort}/tcp`
      : '22/tcp'

  const metaMap: Record<
    'reload' | 'enable' | 'disable',
    {
      title: string
      description: string
      risk: 'medium' | 'high'
      buttonText: string
      cmd: string
      impact: string
      actionLabel: string
    }
  > = {
    reload: {
      title: `重载 ${host.name} UFW 防火墙规则`,
      description: `在 ${host.name} (${host.id}) 上重新加载 UFW 规则集，使最新配置生效。`,
      risk: 'medium',
      buttonText: '确认重载 UFW',
      cmd: 'ufw reload',
      impact: '重载会平滑刷新防火墙规则表，不会清除现有已保存规则，操作将写入审计日志。',
      actionLabel: '重载 UFW 防火墙',
    },
    enable: {
      title: `安全启用 ${host.name} UFW 防火墙`,
      description: `在 ${host.name} (${host.id}) 上启用原生 UFW 防火墙。启用前内核将自动放行 SSH 管理端口（${sshNote}），防止服务器失联。`,
      risk: 'high',
      buttonText: '安全启用 UFW',
      cmd: `ufw allow ${sshNote.replace(' 与 ', ' && ufw allow ')} && ufw --force enable`,
      impact:
        '启用后未在 UFW 放行列表中的入站端口将被拦截，请确认业务端口已添加到放行规则中（SSH 端口将由内核自动预放行）。',
      actionLabel: '安全启用 UFW 防火墙',
    },
    disable: {
      title: `停用 ${host.name} UFW 防火墙`,
      description: `在 ${host.name} (${host.id}) 上停用原生 UFW 防火墙（所有未受其他防火墙拦截的监听端口将直接暴露）。`,
      risk: 'high',
      buttonText: '确认停用 UFW',
      cmd: 'ufw disable',
      impact: '停用防火墙将撤销全部 UFW 入站限制规则，仅保留云厂商安全组或外部防火墙保护。',
      actionLabel: '停用 UFW 防火墙',
    },
  }

  const meta = metaMap[verb]
  const actionCode = `ufw_${verb}`

  requestConfirm({
    title: meta.title,
    description: meta.description,
    riskLevel: meta.risk,
    hostId,
    targetType: 'firewall',
    targetObjectId: 'ufw',
    targetLabel: `UFW (${host.id})`,
    actionCode,
    confirmButtonText: meta.buttonText,
    commandPreview: meta.cmd,
    impactSummary: meta.impact,
    execute: async () => {
      const ok = await executeHostAction({
        hostId,
        targetType: 'firewall',
        targetObjectId: 'ufw',
        targetLabel: `UFW (${host.id})`,
        actionCode,
        actionLabel: meta.actionLabel,
      })
      if (ok) {
        onSuccess?.()
      }
    },
  })
}

async function getHostProcesses(hostId: string): Promise<HostProcessListResponse> {
  return ohpApi.getHostProcesses(hostId)
}

async function inspectHostProcess(hostId: string, pid: number): Promise<HostProcessDetail> {
  return ohpApi.inspectHostProcess(hostId, pid)
}

async function getHostLiveNetwork(hostId: string): Promise<NetworkLiveResponse> {
  return ohpApi.getHostLiveNetwork(hostId)
}

function requestProcessSignal(
  hostId: string,
  proc: HostProcess,
  signal: 'hup' | 'term' | 'kill',
  onSuccess?: () => void,
): void {
  const host = serverById(hostId)
  if (!host) return

  const metaMap: Record<
    'hup' | 'term' | 'kill',
    {
      sig: string
      label: string
      risk: 'medium' | 'high'
      impact: string
      buttonText: string
    }
  > = {
    hup: {
      sig: 'SIGHUP',
      label: '发送重载信号 (SIGHUP)',
      risk: 'medium',
      buttonText: '确认发送 SIGHUP',
      impact:
        '向目标进程发送 SIGHUP 信号（常用于 nginx / sshd 等守护进程平滑重载配置；部分未捕获 SIGHUP 的普通进程可能会退出）。执行前内核会二次核对 PID 与进程名一致。',
    },
    term: {
      sig: 'SIGTERM',
      label: '优雅终止进程 (SIGTERM)',
      risk: 'high',
      buttonText: '确认优雅终止',
      impact:
        '发送 SIGTERM (15) 信号，允许进程清理连接与落盘数据后正常退出。若该进程由 systemd 或 Docker 托管，可能会被自动拉起。执行前内核会校验进程名防止 PID 复用误杀。',
    },
    kill: {
      sig: 'SIGKILL',
      label: '强制结束进程 (SIGKILL)',
      risk: 'high',
      buttonText: '确认强制结束',
      impact:
        '发送 SIGKILL (9) 信号立即由内核强行销毁进程，进程无法执行清理逻辑，可能导致未落盘数据丢失或连接中断。仅建议用于无响应或僵死进程。',
    },
  }

  const meta = metaMap[signal]
  const actionCode = `process_${signal}`
  const targetLabel = `${proc.name} (PID ${proc.pid})`

  requestConfirm({
    title: `${meta.label} · ${targetLabel}`,
    description: `将在 ${host.name} (${host.id}) 上对用户 ${proc.user} 的进程 ${proc.name} (PID ${proc.pid}) 执行 ${meta.sig}。`,
    riskLevel: meta.risk,
    hostId,
    targetType: 'process',
    targetObjectId: String(proc.pid),
    targetLabel,
    actionCode,
    confirmButtonText: meta.buttonText,
    commandPreview: `kill -s ${signal.toUpperCase()} ${proc.pid}  # ${proc.name}`,
    impactSummary: meta.impact,
    execute: async () => {
      const ok = await executeHostAction({
        hostId,
        targetType: 'process',
        targetObjectId: String(proc.pid),
        targetLabel,
        actionCode,
        actionLabel: `${meta.label} ${targetLabel}`,
        params: {
          pid: String(proc.pid),
          processName: proc.name,
        },
      })
      if (ok) {
        onSuccess?.()
      }
    },
  })
}

function requestToggleFirewallRule(hostId: string, ruleId: string): void {
  const host = serverById(hostId)
  const detail = hostDetailById(hostId)
  const rule = detail?.firewallRules.find((r) => r.id === ruleId)
  if (!host || !rule) return

  const nextEnabled = !rule.enabled
  const verb = nextEnabled ? '启用' : '停用'
  const label = `${rule.portProto} (${rule.engine})`

  requestConfirm({
    title: `${verb}防火墙规则 ${rule.portProto}`,
    description: `在 ${host.id}（${rule.engine}）上${verb}规则：${rule.direction.toUpperCase()} ${rule.portProto} · 来源 ${rule.source} · 动作 ${rule.action}。`,
    riskLevel: 'high',
    hostId,
    targetType: 'firewall',
    targetObjectId: rule.id,
    targetLabel: label,
    actionCode: nextEnabled ? 'firewall.rule.enable' : 'firewall.rule.disable',
    confirmButtonText: `确认${verb}规则`,
    commandPreview: `ohpd fw ${nextEnabled ? 'enable' : 'disable'} --host=${host.id} --engine=${rule.engine} --rule=${rule.id}`,
    impactSummary: '规则状态变更需经控制面确认闸门校验并记录审计，请确认不会误封 SSH 管理端口。',
    execute: async () => {
      await executeHostAction({
        hostId,
        targetType: 'firewall',
        targetObjectId: rule.id,
        targetLabel: label,
        actionCode: nextEnabled ? 'firewall.rule.enable' : 'firewall.rule.disable',
        actionLabel: `${verb}防火墙规则`,
        reason: rule.comment || `${rule.portProto} -> ${rule.action}`,
      })
    },
  })
}

function requestSystemdAction(
  hostId: string,
  unitName: string,
  verb: 'reload' | 'restart' | 'start' | 'stop',
): void {
  const host = serverById(hostId)
  const detail = hostDetailById(hostId)
  const unit = detail?.systemdUnits.find((u) => u.name === unitName || u.id === unitName)
  if (!host || !unit) return

  const verbMeta: Record<
    'reload' | 'restart' | 'start' | 'stop',
    { label: string; risk: 'medium' | 'high'; impact: string }
  > = {
    reload: {
      label: '平滑重载',
      risk: 'medium',
      impact: '向主进程发送重载信号（SIGHUP），通常不中断已有连接，结果将写入审计日志。',
    },
    restart: {
      label: '重启',
      risk: 'high',
      impact: '重启期间该单元监听的本地端口会短暂中断，操作将经 ohpd 内核闸门执行并写入审计日志。',
    },
    start: {
      label: '启动',
      risk: 'medium',
      impact: '在目标主机上拉起该 systemd 服务单元，执行结果将写入审计日志。',
    },
    stop: {
      label: '停止',
      risk: 'high',
      impact: '停止该服务后其承接的本地端口与任务会立即中断，请确认不会影响关键控制面服务。',
    },
  }

  const meta = verbMeta[verb]
  const actionCode = `systemd_${verb}`

  requestConfirm({
    title: `${meta.label} systemd 单元 ${unit.name}`,
    description: `将在 ${host.name} (${host.id}) 上执行 systemctl ${verb} ${unit.name}。`,
    riskLevel: meta.risk,
    hostId,
    targetType: 'systemd',
    targetObjectId: unit.name,
    targetLabel: unit.name,
    actionCode,
    confirmButtonText: `确认${meta.label}`,
    commandPreview: `systemctl ${verb} ${unit.name}`,
    impactSummary: meta.impact,
    execute: async () => {
      await executeHostAction({
        hostId,
        targetType: 'systemd',
        targetObjectId: unit.name,
        targetLabel: unit.name,
        actionCode,
        actionLabel: `${meta.label} systemd 单元`,
      })
    },
  })
}

async function getSystemdUnitFile(hostId: string, unitName: string) {
  return ohpApi.getSystemdUnitFile(hostId, unitName)
}

function requestUpdateSystemdUnitFile(
  hostId: string,
  payload: {
    unit: string
    path: string
    effectiveWritePath: string
    backupDir: string
    content: string
    daemonReload: boolean
    restartUnit: boolean
    addedLines: number
    removedLines: number
    reason?: string
    onSuccess?: () => void
  },
): void {
  const host = serverById(hostId)
  if (!host) return

  const postSteps = [
    payload.daemonReload ? 'systemctl daemon-reload' : null,
    payload.restartUnit ? `systemctl restart ${payload.unit}` : null,
  ].filter(Boolean)

  requestConfirm({
    title: `保存 systemd 启动文件 ${payload.unit}`,
    description: `将修改后的单元配置写入 ${payload.effectiveWritePath}（差异：+${payload.addedLines} / -${payload.removedLines} 行）${postSteps.length > 0 ? `，随后执行 ${postSteps.join(' && ')}` : ''}。`,
    riskLevel: 'high',
    hostId,
    targetType: 'systemd',
    targetObjectId: payload.unit,
    targetLabel: `${payload.unit} (${payload.effectiveWritePath})`,
    actionCode: 'systemd_unit_file_update',
    confirmButtonText: '确认保存并应用',
    commandPreview: `write ${payload.effectiveWritePath}${postSteps.length > 0 ? ` && ${postSteps.join(' && ')}` : ''}`,
    impactSummary: `写入前将自动备份原文件到 ${payload.backupDir || '/var/lib/ohp/backups/systemd'}；若写入或 daemon-reload 失败将自动恢复原备份并记入审计日志。`,
    execute: async () => {
      try {
        const resp = await ohpApi.updateSystemdUnitFile(hostId, payload.unit, {
          content: payload.content,
          daemonReload: payload.daemonReload,
          restartUnit: payload.restartUnit,
          reason:
            payload.reason ??
            `+${payload.addedLines}/-${payload.removedLines} lines via unit file editor`,
          actor: DEFAULT_ACTOR,
          viaConfirmation: true,
        })

        if (resp.auditLog) {
          upsertAuditLogLocal(resp.auditLog)
        }

        const detail = buildActionFeedbackDetail(resp.output, resp.backupPath)
        if (resp.ok) {
          setFeedback('success', resp.message || `已保存 ${payload.unit} 启动文件。`, detail)
          payload.onSuccess?.()
        } else {
          setFeedback(
            'error',
            resp.message || `保存 ${payload.unit} 启动文件失败（已回滚或拦截）。`,
            detail,
          )
        }

        void refreshAuditLogs()
        void refreshHosts()
        void fetchHostDetail(hostId, { silent: true })
      } catch (err) {
        const msg = err instanceof Error ? err.message : '请求控制面失败'
        setFeedback('error', `保存 ${payload.unit} 启动文件失败：${msg}`)
      }
    },
  })
}

function requestReloadNginx(hostId: string, siteId?: string): void {
  const host = serverById(hostId)
  const detail = hostDetailById(hostId)
  if (!host || !detail) return

  const site = siteId ? detail.nginxSites.find((s) => s.id === siteId) : undefined
  const targetLabel = site ? `${site.name} (nginx)` : `${host.id} nginx.service`

  requestConfirm({
    title: `校验并重载 ${host.id} Nginx 配置`,
    description: site
      ? `先执行 nginx -t 校验站点 ${site.name} 所在配置，通过后平滑重载 worker 进程。`
      : `执行 nginx -t 语法校验并平滑重载 ${host.id} 的全部 Nginx 站点配置。`,
    riskLevel: 'medium',
    hostId,
    targetType: 'nginx',
    targetObjectId: site?.id ?? 'nginx.service',
    targetLabel,
    actionCode: 'nginx_reload',
    confirmButtonText: '校验并重载 Nginx',
    commandPreview: 'nginx -t && systemctl reload nginx',
    impactSummary: '采用平滑重载（reload），现有活跃 HTTP/TLS 连接不会被强制断开。',
    execute: async () => {
      await executeHostAction({
        hostId,
        targetType: 'nginx',
        targetObjectId: site?.id ?? 'nginx.service',
        targetLabel,
        actionCode: 'nginx_reload',
        actionLabel: '校验并重载 Nginx',
      })
    },
  })
}

function requestDockerAction(
  hostId: string,
  containerId: string,
  verb: 'restart' | 'stop' | 'start' | 'update',
): void {
  const host = serverById(hostId)
  const detail = hostDetailById(hostId)
  const ctr = detail?.dockerContainers.find((c) => c.id === containerId || c.name === containerId)
  if (!host || !ctr) return

  const hasCompose = Boolean(ctr.composeService && ctr.composeWorkdir)
  const actionCode = `docker_${verb}`

  const metaMap: Record<
    'restart' | 'stop' | 'start' | 'update',
    {
      title: string
      description: string
      risk: 'medium' | 'high'
      confirmText: string
      commandPreview: string
      impactSummary: string
      actionLabel: string
    }
  > = {
    restart: {
      title: `重启 Docker 容器 ${ctr.name}`,
      description: `在 ${host.name} (${host.id}) 上重启容器 ${ctr.name}（镜像：${ctr.image}，当前状态：${ctr.state}）。`,
      risk: 'high',
      confirmText: '确认重启容器',
      commandPreview: `docker restart ${ctr.name}`,
      impactSummary: '容器会重新拉起主进程并更新运行健康度，操作将经 ohpd 内核闸门执行并记录审计。',
      actionLabel: '重启 Docker 容器',
    },
    stop: {
      title: `停止 Docker 容器 ${ctr.name}`,
      description: `在 ${host.name} (${host.id}) 上停止容器 ${ctr.name}（镜像：${ctr.image}）。`,
      risk: 'high',
      confirmText: '确认停止容器',
      commandPreview: `docker stop ${ctr.name}`,
      impactSummary: '容器停止后对应端口与业务请求将不可用，操作将经 ohpd 内核闸门执行并写入审计日志。',
      actionLabel: '停止 Docker 容器',
    },
    start: {
      title: `启动 Docker 容器 ${ctr.name}`,
      description: `在 ${host.name} (${host.id}) 上启动容器 ${ctr.name}（镜像：${ctr.image}）。`,
      risk: 'medium',
      confirmText: '确认启动容器',
      commandPreview: `docker start ${ctr.name}`,
      impactSummary: '将重新启动该容器并恢复其映射端口与健康检查，结果写入审计日志。',
      actionLabel: '启动 Docker 容器',
    },
    update: {
      title: `拉取并更新容器 ${ctr.name}`,
      description: hasCompose
        ? `检测到 Compose 服务「${ctr.composeService}」（目录 ${ctr.composeWorkdir}），将拉取最新镜像并重建该服务容器。`
        : `该容器未绑定 Compose 工作目录，将拉取镜像 ${ctr.image}（仅拉取镜像，不会自动销毁重建非 Compose 容器）。`,
      risk: 'high',
      confirmText: hasCompose ? '确认拉取并重建' : '确认拉取最新镜像',
      commandPreview: hasCompose
        ? `cd ${ctr.composeWorkdir} && docker compose pull ${ctr.composeService} && docker compose up -d ${ctr.composeService}`
        : `docker pull ${ctr.image}`,
      impactSummary: hasCompose
        ? '拉取新镜像后将通过 docker compose up -d 重建该服务容器，耗时可能持续数十秒，期间服务会短暂切换。'
        : '仅执行 docker pull 拉取镜像到本地，不强制覆盖运行中的独立容器；后续可按需重启或手动重建。',
      actionLabel: hasCompose ? 'Compose 拉取并更新容器' : '拉取容器最新镜像',
    },
  }

  const meta = metaMap[verb]

  requestConfirm({
    title: meta.title,
    description: meta.description,
    riskLevel: meta.risk,
    hostId,
    targetType: 'docker',
    targetObjectId: ctr.name,
    targetLabel: ctr.name,
    actionCode,
    confirmButtonText: meta.confirmText,
    commandPreview: meta.commandPreview,
    impactSummary: meta.impactSummary,
    execute: async () => {
      await executeHostAction({
        hostId,
        targetType: 'docker',
        targetObjectId: ctr.name,
        targetLabel: ctr.name,
        actionCode,
        actionLabel: meta.actionLabel,
      })
    },
  })
}

function requestRestartContainer(hostId: string, containerId: string): void {
  requestDockerAction(hostId, containerId, 'restart')
}

async function getDockerLogs(hostId: string, container: string, tail = 100) {
  return ohpApi.getDockerLogs(hostId, container, tail)
}

async function getDockerInspect(hostId: string, container: string) {
  return ohpApi.getDockerInspect(hostId, container)
}

async function getComposeFile(hostId: string, project: string) {
  return ohpApi.getComposeFile(hostId, project)
}

function requestComposeAction(
  hostId: string,
  project: string,
  verb: 'restart' | 'update',
  workdir?: string,
): void {
  const host = serverById(hostId)
  if (!host || !project) return

  const isUpdate = verb === 'update'
  const actionCode = isUpdate ? 'docker_compose_update' : 'docker_compose_restart'
  const actionLabel = isUpdate ? 'Compose 整组更新' : 'Compose 整组重启'

  requestConfirm({
    title: `${actionLabel}：${project}`,
    description: isUpdate
      ? `在 ${host.name} (${host.id}) 上对 Compose 项目「${project}」执行整组拉取镜像并重建（pull && up -d）${workdir ? `，工作目录：${workdir}` : ''}。`
      : `在 ${host.name} (${host.id}) 上重启 Compose 项目「${project}」下的全部容器${workdir ? `，工作目录：${workdir}` : ''}。`,
    riskLevel: 'high',
    hostId,
    targetType: 'docker',
    targetObjectId: project,
    targetLabel: `compose:${project}`,
    actionCode,
    confirmButtonText: isUpdate ? '确认整组拉取更新' : '确认整组重启',
    commandPreview: isUpdate
      ? `docker compose -p ${project} pull && docker compose -p ${project} up -d`
      : `docker compose -p ${project} restart`,
    impactSummary: isUpdate
      ? '将拉取该项目下最新镜像并重建有变更的容器，耗时可能持续数十秒，期间组内服务会短暂切换。'
      : '将依次重启该 Compose 项目下所有容器，期间对外端口会有短暂中断，结果写入审计日志。',
    execute: async () => {
      await executeHostAction({
        hostId,
        targetType: 'docker',
        targetObjectId: project,
        targetLabel: project,
        actionCode,
        actionLabel,
      })
    },
  })
}

function requestUpdateComposeFile(
  hostId: string,
  payload: {
    project: string
    path: string
    backupDir: string
    content: string
    applyUp: boolean
    addedLines: number
    removedLines: number
    reason?: string
    onSuccess?: () => void
  },
): void {
  const host = serverById(hostId)
  if (!host) return

  requestConfirm({
    title: `保存 Compose 配置 · ${payload.project}`,
    description: `将修改写入 ${payload.path}（差异：+${payload.addedLines} / -${payload.removedLines} 行）并执行语法校验${payload.applyUp ? '，校验通过后立即执行 docker compose up -d' : ''}。`,
    riskLevel: 'high',
    hostId,
    targetType: 'docker',
    targetObjectId: payload.project,
    targetLabel: `${payload.project} (${payload.path})`,
    actionCode: 'docker_compose_file_update',
    confirmButtonText: payload.applyUp ? '确认保存并应用' : '确认保存配置',
    commandPreview: `write ${payload.path} && docker compose -f ${payload.path} config -q${payload.applyUp ? ` && docker compose -f ${payload.path} up -d` : ''}`,
    impactSummary: `写入前将自动备份原文件至 ${payload.backupDir || '/var/lib/ohp/backups/compose'}；若 YAML 语法校验失败将自动恢复原备份并记入审计日志。`,
    execute: async () => {
      try {
        const resp = await ohpApi.updateComposeFile(hostId, payload.project, {
          content: payload.content,
          applyUp: payload.applyUp,
          reason:
            payload.reason ??
            `+${payload.addedLines}/-${payload.removedLines} lines via compose editor`,
          actor: DEFAULT_ACTOR,
          viaConfirmation: true,
        })

        if (resp.auditLog) {
          upsertAuditLogLocal(resp.auditLog)
        }

        const detail = buildActionFeedbackDetail(resp.output, resp.backupPath)
        if (resp.ok) {
          setFeedback('success', resp.message || `已保存 ${payload.project} Compose 配置。`, detail)
          payload.onSuccess?.()
        } else {
          setFeedback(
            'error',
            resp.message || `保存 ${payload.project} Compose 配置失败（已自动回滚或拦截）。`,
            detail,
          )
        }

        void refreshAuditLogs()
        void refreshHosts()
        void fetchHostDetail(hostId, { silent: true })
      } catch (err) {
        const msg = err instanceof Error ? err.message : '请求控制面失败'
        setFeedback('error', `保存 ${payload.project} Compose 配置失败：${msg}`)
      }
    },
  })
}

/* ============================================================================
 * 宝塔面板桥接插件操作（bt-panel）
 * ========================================================================== */

async function getBtBinding(hostId: string) {
  return ohpApi.getBtBinding(hostId)
}

async function saveBtBinding(
  hostId: string,
  payload: Omit<UpsertBtBindingRequest, 'actor'>,
) {
  const saved = await ohpApi.saveBtBinding(hostId, {
    ...payload,
    actor: DEFAULT_ACTOR,
  })
  setFeedback('success', `已保存 ${hostId} 的宝塔面板绑定配置（密钥已加密存储）。`)
  void refreshAuditLogs()
  void fetchHostDetail(hostId, { silent: true })
  return saved
}

async function testBtConnection(hostId: string, payload?: BtTestConnectionRequest) {
  return ohpApi.testBtConnection(hostId, payload)
}

async function getBtOverview(hostId: string) {
  return ohpApi.getBtOverview(hostId)
}

async function getBtProjectLogs(
  hostId: string,
  projectName: string,
  projectType = 'Node',
  tail = 100,
) {
  return ohpApi.getBtProjectLogs(hostId, projectName, projectType, tail)
}

async function discoverHostAssets(hostId?: string): Promise<DiscoverySyncResponse | null> {
  if (isDiscovering.value) return null

  let targets: ServerNode[] = []
  if (hostId) {
    const exact = serverById(hostId)
    if (exact) targets = [exact]
  } else {
    const online = servers.value.filter((s) => s.probeStatus === 'online')
    targets = online.length > 0 ? online : [...servers.value]
  }

  if (targets.length === 0) {
    setFeedback('warn', '当前没有已接入的主机可用于真机资产发现。')
    return null
  }

  isDiscovering.value = true
  try {
    let lastResp: DiscoverySyncResponse | null = null
    const succeededNames: string[] = []
    const syncedHostIds: string[] = []
    const failedMessages: string[] = []
    const warnings: string[] = []
    let totalServices = 0
    let totalInstances = 0
    let totalDomains = 0
    let totalEndpoints = 0
    let totalLinked = 0

    for (const target of targets) {
      try {
        const resp = await ohpApi.discoverHostAssets(target.id, DEFAULT_ACTOR)
        lastResp = resp
        if (resp.auditLog) {
          upsertAuditLogLocal(resp.auditLog)
        }
        succeededNames.push(target.name)
        syncedHostIds.push(target.id)
        totalServices += resp.servicesUpserted
        totalInstances += resp.instancesUpserted
        totalDomains += resp.domainsUpserted
        totalEndpoints += resp.endpointsUpserted
        totalLinked += resp.linkedEndpoints
        if (resp.warnings.length > 0) {
          warnings.push(...resp.warnings.map((w) => `${target.name}: ${w}`))
        }
      } catch (err) {
        const msg =
          err instanceof ApiError
            ? err.message
            : err instanceof Error
              ? err.message
              : '资产发现失败'
        failedMessages.push(`${target.name}: ${msg}`)
      }
    }

    if (syncedHostIds.length > 0) {
      await Promise.all([
        refreshHosts(),
        refreshServices(),
        refreshDomains(),
        refreshAuditLogs(),
        ...syncedHostIds.map((id) => fetchHostDetail(id, { silent: true })),
      ])
    }

    if (succeededNames.length === 0) {
      setFeedback('error', `真机资产发现失败：${failedMessages.join('；')}`)
      return null
    }

    const detailParts = [...warnings, ...failedMessages]
    const detail = detailParts.length > 0 ? detailParts.join('；') : undefined
    if (targets.length === 1) {
      setFeedback(
        'success',
        `已从 ${succeededNames[0]} 同步发现：${totalServices} 项服务、${totalInstances} 个实例、${totalDomains} 个注册域、${totalEndpoints} 条入口（已关联 ${totalLinked} 条）。`,
        detail,
      )
    } else {
      setFeedback(
        failedMessages.length > 0 ? 'warn' : 'success',
        `已同步 ${succeededNames.length} 台主机（${succeededNames.join('、')}）：发现 ${totalServices} 项服务、${totalInstances} 个实例、${totalDomains} 个注册域、${totalEndpoints} 条入口。`,
        detail,
      )
    }
    return lastResp
  } finally {
    isDiscovering.value = false
  }
}

function requestBtProjectAction(
  hostId: string,
  project: BtProject,
  verb: 'start' | 'stop' | 'restart',
  onSuccess?: () => void,
): void {
  const actionMap: Record<'start' | 'stop' | 'restart', BtPanelActionCode> = {
    start: 'bt_project_start',
    stop: 'bt_project_stop',
    restart: 'bt_project_restart',
  }
  const verbLabelMap: Record<'start' | 'stop' | 'restart', string> = {
    start: '启动',
    stop: '停止',
    restart: '重启',
  }
  const action = actionMap[verb]
  const verbLabel = verbLabelMap[verb]
  const projectType = project.projectType || 'Node'

  requestBtAction(hostId, {
    action,
    targetId: String(project.id || project.name),
    targetLabel: project.name,
    params: {
      name: project.name,
      projectType,
    },
    title: `${verbLabel}宝塔 ${projectType} 项目 ${project.name}`,
    description: `将通过宝塔面板 API ${verbLabel} ${projectType} 项目「${project.name}」${project.port ? `（端口 ${project.port}）` : ''}。`,
    riskLevel: verb === 'start' ? 'medium' : 'high',
    confirmButtonText: `确认${verbLabel}项目`,
    commandPreview: `bt ${action} --type=${projectType} --name=${project.name}`,
    impactSummary:
      verb === 'stop'
        ? '停止后该项目进程及对外端口将不可用，操作将写入审计日志。'
        : verb === 'restart'
          ? '重启期间该项目会有短暂中断，操作将经 ohpd 确认闸门执行并写入审计日志。'
          : '启动后将按宝塔项目配置拉起进程并恢复监听端口，结果写入审计日志。',
    onSuccess,
  })
}

function requestInstanceAction(
  hostId: string,
  instance: DeploymentInstance,
  verb: 'start' | 'stop' | 'restart',
  onSuccess?: () => void,
): void {
  const host = serverById(hostId)
  if (!host) return

  const verbLabel = verb === 'start' ? '启动' : verb === 'stop' ? '停止' : '重启'
  const actionCode = `instance_${verb}`
  const targetLabel = instance.processName || instance.targetObjectId
  const providerLabel =
    instance.runtimeType === 'docker'
      ? 'Docker'
      : instance.runtimeType === 'systemd'
        ? 'systemd'
        : instance.runtimeType === 'bt-site'
          ? '宝塔站点'
          : `宝塔 ${instance.providerMeta?.projectType || '项目'}`

  requestConfirm({
    title: `${verbLabel}实例 ${targetLabel}（${providerLabel}）`,
    description: `在 ${host.name} (${host.id}) 上通过 ${providerLabel} 提供者${verbLabel}实例「${targetLabel}」${instance.port > 0 ? `（端口 :${instance.port}）` : ''}。`,
    riskLevel: verb === 'start' ? 'medium' : 'high',
    hostId,
    targetType: 'service',
    targetObjectId: instance.id,
    targetLabel,
    actionCode,
    confirmButtonText: `确认${verbLabel}实例`,
    commandPreview: `POST /api/v1/hosts/${host.id}/actions actionCode=${actionCode} instanceId=${instance.id} (${instance.runtimeType})`,
    impactSummary:
      verb === 'stop'
        ? '停止后该部署实例将中断服务响应；若对应运行时插件已停用，控制面将拒绝执行（HTTP 403）且不触碰真实进程。'
        : '操作将由 ohpd 按实例运行时提供者派发执行并写入 PostgreSQL 审计流水，完成后自动刷新实例运行状态。',
    execute: async () => {
      const ok = await executeHostAction({
        hostId,
        targetType: 'service',
        targetObjectId: instance.id,
        targetLabel,
        actionCode,
        actionLabel: `${verbLabel}部署实例 ${targetLabel}`,
      })
      void refreshServices()
      if (ok) {
        onSuccess?.()
      }
    },
  })
}

function requestDeleteBtBinding(hostId: string, panelUrl: string, onSuccess?: () => void): void {
  const host = serverById(hostId)
  if (!host) return

  requestConfirm({
    title: `解除 ${host.id} 的宝塔面板绑定`,
    description: `将移除该主机保存的宝塔面板连接地址（${panelUrl || '已配置地址'}）与加密 API 密钥。`,
    riskLevel: 'high',
    hostId,
    targetType: 'bt_panel',
    targetObjectId: hostId,
    targetLabel: panelUrl || hostId,
    actionCode: 'bt_binding_delete',
    confirmButtonText: '确认解除绑定',
    commandPreview: `DELETE /api/v1/hosts/${host.id}/bt/binding`,
    impactSummary:
      '仅移除 OH Pilot 中保存的桥接配置，不会影响宿主机上的宝塔面板本身及任何站点、防火墙或数据库。',
    execute: async () => {
      try {
        await ohpApi.deleteBtBinding(hostId, DEFAULT_ACTOR)
        setFeedback('success', `已解除 ${host.id} 的宝塔面板绑定。`)
        void refreshAuditLogs()
        void fetchHostDetail(hostId, { silent: true })
        onSuccess?.()
      } catch (err) {
        const msg = err instanceof Error ? err.message : '解除绑定失败'
        setFeedback('error', `解除宝塔面板绑定失败：${msg}`)
      }
    },
  })
}

function requestBtAction(
  hostId: string,
  payload: {
    action: BtPanelActionCode
    targetId?: string
    targetLabel: string
    params?: Record<string, string>
    title: string
    description: string
    riskLevel: 'medium' | 'high'
    confirmButtonText: string
    commandPreview?: string
    impactSummary: string
    onSuccess?: () => void
  },
): void {
  const host = serverById(hostId)
  if (!host) return

  requestConfirm({
    title: payload.title,
    description: payload.description,
    riskLevel: payload.riskLevel,
    hostId,
    targetType: 'bt_panel',
    targetObjectId: payload.targetId,
    targetLabel: payload.targetLabel,
    actionCode: payload.action,
    confirmButtonText: payload.confirmButtonText,
    commandPreview: payload.commandPreview,
    impactSummary: payload.impactSummary,
    execute: async () => {
      try {
        const resp = await ohpApi.runBtAction(hostId, {
          action: payload.action,
          targetId: payload.targetId,
          targetLabel: payload.targetLabel,
          params: payload.params,
          actor: DEFAULT_ACTOR,
          viaConfirmation: true,
        })

        if (resp.auditLog) {
          upsertAuditLogLocal(resp.auditLog)
        }

        const detail = buildActionFeedbackDetail(resp.output)
        if (resp.ok) {
          setFeedback('success', resp.message || `已完成：${payload.title}`, detail)
          payload.onSuccess?.()
        } else {
          setFeedback('error', resp.message || `操作被拦截或执行失败：${payload.title}`, detail)
        }

        void refreshAuditLogs()
        void fetchHostDetail(hostId, { silent: true })
      } catch (err) {
        const msg = err instanceof Error ? err.message : '请求宝塔面板桥接失败'
        setFeedback('error', `执行「${payload.title}」失败：${msg}`)
      }
    },
  })
}

/* ============================================================================
 * 内核信息、主机注册/设置/凭据轮换、主控 SSH 配置与全局插件配置
 * ========================================================================== */

async function getKernelInfo() {
  return ohpApi.getKernelInfo()
}

async function registerHost(payload: Omit<RegisterHostRequest, 'actor'>) {
  const resp = await ohpApi.registerHost({
    ...payload,
    actor: DEFAULT_ACTOR,
  })
  setFeedback('success', `已注册主机「${resp.name}」(${resp.hostId}) 并签发一次性探针凭据。`)
  void refreshHosts()
  void refreshAuditLogs()
  return resp
}

async function updateHostMeta(
  hostId: string,
  payload: Omit<UpdateHostRequest, 'actor'>,
) {
  const updated = await ohpApi.updateHost(hostId, {
    ...payload,
    actor: DEFAULT_ACTOR,
  })
  const idx = servers.value.findIndex((s) => s.id === hostId)
  if (idx !== -1) {
    servers.value = [
      ...servers.value.slice(0, idx),
      updated,
      ...servers.value.slice(idx + 1),
    ]
  }
  setFeedback('success', `已更新主机「${updated.name}」的基础信息。`)
  void refreshAuditLogs()
  void refreshHosts()
  void fetchHostDetail(hostId, { silent: true })
  return updated
}

async function listHostCredentials(hostId: string) {
  return ohpApi.listHostCredentials(hostId)
}

function requestRotateCredential(
  hostId: string,
  opts: {
    label?: string
    revokeExisting: boolean
    onRotated: (resp: RotateCredentialResponse) => void
  },
): void {
  const host = serverById(hostId)
  if (!host) return

  requestConfirm({
    title: `重新签发 ${host.name} 的探针凭据`,
    description: opts.revokeExisting
      ? `将为 ${host.id} 生成全新的 32 字节一次性探针 Token，并立即吊销旧的有效凭据。`
      : `将为 ${host.id} 增发一枚全新的 32 字节一次性探针 Token（保留现有凭据，便于无缝切换）。`,
    riskLevel: opts.revokeExisting ? 'high' : 'medium',
    hostId,
    targetType: 'host',
    targetObjectId: host.id,
    targetLabel: host.name,
    actionCode: 'credential_rotate',
    confirmButtonText: '确认重新签发',
    commandPreview: `POST /api/v1/hosts/${host.id}/credentials/rotate (revokeExisting=${opts.revokeExisting})`,
    impactSummary: opts.revokeExisting
      ? '旧凭据将立即失效，需在客户机执行新生成的安装命令以恢复探针上报；新 Token 仅本次明文展示一次。'
      : '新 Token 仅本次明文展示一次，控制面数据库仅存储其 SHA-256 哈希。',
    execute: async () => {
      try {
        const resp = await ohpApi.rotateHostCredential(hostId, {
          label: opts.label?.trim() || undefined,
          revokeExisting: opts.revokeExisting,
          actor: DEFAULT_ACTOR,
          viaConfirmation: true,
        })
        if (resp.auditLog) {
          upsertAuditLogLocal(resp.auditLog)
        }
        setFeedback('success', `已为 ${host.name} 签发新探针凭据 ${resp.credentialId}。`)
        void refreshAuditLogs()
        void refreshHosts()
        opts.onRotated(resp)
      } catch (err) {
        const msg = err instanceof Error ? err.message : '重新签发凭据失败'
        setFeedback('error', `重新签发探针凭据失败：${msg}`)
      }
    },
  })
}

function requestRevokeCredential(
  hostId: string,
  credentialId: string,
  label: string,
  onRevoked?: () => void,
): void {
  const host = serverById(hostId)
  if (!host) return

  requestConfirm({
    title: `吊销探针凭据 ${credentialId}`,
    description: `将立即吊销主机 ${host.name} (${host.id}) 的探针凭据「${label || credentialId}」。`,
    riskLevel: 'high',
    hostId,
    targetType: 'host',
    targetObjectId: credentialId,
    targetLabel: label ? `${credentialId} (${label})` : credentialId,
    actionCode: 'credential_revoke',
    confirmButtonText: '确认吊销凭据',
    commandPreview: `POST /api/v1/hosts/${host.id}/credentials/${credentialId}/revoke`,
    impactSummary: '使用该凭据的 ohp-probe 将立刻收到 HTTP 401 并停止上报，操作写入审计日志。',
    execute: async () => {
      try {
        await ohpApi.revokeHostCredential(hostId, credentialId, DEFAULT_ACTOR)
        setFeedback('success', `已吊销探针凭据 ${credentialId}。`)
        void refreshAuditLogs()
        void refreshHosts()
        onRevoked?.()
      } catch (err) {
        const msg = err instanceof Error ? err.message : '吊销凭据失败'
        setFeedback('error', `吊销探针凭据失败：${msg}`)
      }
    },
  })
}

async function getHostSshConfig(hostId: string) {
  return ohpApi.getHostSshConfig(hostId)
}

async function saveHostSshConfig(
  hostId: string,
  payload: Omit<UpsertHostSSHConfigRequest, 'actor'>,
) {
  const saved = await ohpApi.saveHostSshConfig(hostId, {
    ...payload,
    actor: DEFAULT_ACTOR,
  })
  setFeedback('success', `已保存 ${hostId} 的主控 SSH 运维接入配置。`)
  void refreshAuditLogs()
  return saved
}

async function testHostSsh(hostId: string, overrides?: TestHostSSHRequest) {
  const res = await ohpApi.testHostSsh(hostId, overrides)
  void refreshAuditLogs()
  return res
}

function requestRemoteInstallProbe(
  hostId: string,
  hostName: string,
  options: {
    serverUrl: string
    interval?: string
    noDockerRo: boolean
    onCompleted?: (resp: RemoteInstallProbeResponse) => void
  },
): void {
  const cleanUrl = options.serverUrl.trim().replace(/\/+$/, '')
  if (!cleanUrl) return

  requestConfirm({
    title: `通过 SSH 远程安装探针 · ${hostName}`,
    description: `将通过主控 SSH 公钥登录目标主机 ${hostName} (${hostId})，自动签发新探针凭据并从 ${cleanUrl} 下载安装只读 ohp-probe${options.noDockerRo ? '' : '（含 Docker 只读代理）'}。`,
    riskLevel: 'high',
    hostId,
    targetType: 'host',
    targetObjectId: hostId,
    targetLabel: hostName,
    actionCode: 'probe_remote_install',
    confirmButtonText: '确认远程安装探针',
    commandPreview: `ssh -> curl -fsSL "${cleanUrl}/install/probe.sh" | bash -s -- --server "${cleanUrl}" --host-id "${hostId}" --token [REDACTED]${options.noDockerRo ? ' --no-docker-ro' : ''}`,
    impactSummary:
      '将在目标主机创建只读非特权用户 ohp-probe 并启动 systemd 上报服务（0 监听端口），安装输出中的 Token 将自动脱敏，操作写入审计日志。',
    execute: async () => {
      try {
        const resp = await ohpApi.remoteInstallProbe(hostId, {
          serverUrl: cleanUrl,
          interval: options.interval,
          noDockerRo: options.noDockerRo,
          actor: DEFAULT_ACTOR,
          viaConfirmation: true,
        })
        if (resp.auditLog) {
          upsertAuditLogLocal(resp.auditLog)
        }
        if (resp.ok) {
          setFeedback(
            'success',
            resp.message || `已通过 SSH 在 ${hostName} 完成探针安装（凭据 ${resp.credentialId}），约 10–15 秒自动亮绿灯上线。`,
          )
        } else {
          setFeedback('error', resp.message || `在 ${hostName} 远程安装探针失败。`)
        }
        void refreshAuditLogs()
        void refreshHosts()
        void fetchHostDetail(hostId, { silent: true })
        options.onCompleted?.(resp)
      } catch (err) {
        const msg = err instanceof Error ? err.message : 'SSH 远程安装探针失败'
        setFeedback('error', `在 ${hostName} 远程安装探针失败：${msg}`)
      }
    },
  })
}

async function getPluginSettings(pluginId: string) {
  return ohpApi.getPluginSettings(pluginId)
}

async function savePluginSettings(
  pluginId: string,
  payload: Omit<UpdatePluginSettingsRequest, 'actor'>,
) {
  const saved = await ohpApi.savePluginSettings(pluginId, {
    ...payload,
    actor: DEFAULT_ACTOR,
  })
  setFeedback('success', `已保存插件「${pluginId}」的全局配置（密钥已加密存库）。`)
  void refreshAuditLogs()
  return saved
}

/* ============================================================================
 * 域名商（Cloudflare / 阿里云）同步、权威 DNS 解析记录 CRUD 与单点探活
 * ========================================================================== */

function buildRecordFqdn(rr: string, rootDomain: string): string {
  const cleanRR = rr.trim().replace(/\.$/, '')
  const cleanRoot = rootDomain.trim().replace(/\.$/, '')
  if (!cleanRR || cleanRR === '@' || cleanRR.toLowerCase() === cleanRoot.toLowerCase()) {
    return cleanRoot
  }
  if (cleanRR.toLowerCase().endsWith(`.${cleanRoot.toLowerCase()}`)) {
    return cleanRR
  }
  return `${cleanRR}.${cleanRoot}`
}

function formatProviderName(provider?: DNSProviderKind | string): string {
  if (provider === 'cloudflare') return 'Cloudflare'
  if (provider === 'aliyun') return '阿里云'
  return provider || '域名商'
}

async function createDnsAccount(
  payload: Omit<UpsertDNSProviderAccountRequest, 'actor'>,
): Promise<DNSProviderAccountMutationResponse> {
  const resp = await ohpApi.createDnsAccount({
    ...payload,
    actor: DEFAULT_ACTOR,
  })
  if (resp.auditLog) {
    upsertAuditLogLocal(resp.auditLog)
  }
  await refreshDnsAccounts()
  void refreshAuditLogs()
  setFeedback('success', resp.message || `已添加账号「${payload.name}」`)
  return resp
}

async function updateDnsAccount(
  accountId: string,
  payload: Omit<UpsertDNSProviderAccountRequest, 'actor'>,
): Promise<DNSProviderAccountMutationResponse> {
  const resp = await ohpApi.updateDnsAccount(accountId, {
    ...payload,
    actor: DEFAULT_ACTOR,
  })
  if (resp.auditLog) {
    upsertAuditLogLocal(resp.auditLog)
  }
  await Promise.all([refreshDnsAccounts(), refreshDomains()])
  void refreshAuditLogs()
  setFeedback('success', resp.message || `已更新账号「${payload.name}」`)
  return resp
}

async function testDnsAccount(
  accountId: string,
  payload?: TestDNSProvidersRequest,
): Promise<TestDNSProvidersResponse> {
  const resp = await ohpApi.testDnsAccount(accountId, payload)
  void refreshDnsAccounts()
  return resp
}

function requestDeleteDnsAccount(
  acct: DNSProviderAccountDTO,
  onDone?: (resp: DNSProviderAccountMutationResponse) => void,
): void {
  const providerLabel = formatProviderName(acct.provider)
  requestConfirm({
    title: `删除域名商账号 · ${acct.name}`,
    description: `将移除 ${providerLabel} 账号「${acct.name}」及其加密凭据。`,
    riskLevel: 'high',
    hostId: 'global',
    targetType: 'domain',
    targetObjectId: acct.id,
    targetLabel: `${acct.name} (${providerLabel})`,
    actionCode: 'dns_account_delete',
    confirmButtonText: '确认删除账号',
    commandPreview: `DELETE /api/v1/domains/accounts/${acct.id} (${providerLabel}: ${acct.name})`,
    impactSummary:
      acct.domainCount > 0
        ? `该账号当前关联 ${acct.domainCount} 个生效域名。删除后将解除绑定并清除缓存的权威解析记录，已录入的注册域本身会被保留，不影响真实公网解析。`
        : '删除后仅移除该账号的加密凭据，不影响真实公网解析。',
    execute: async () => {
      try {
        const resp = await ohpApi.deleteDnsAccount(acct.id, {
          actor: DEFAULT_ACTOR,
          viaConfirmation: true,
        })
        if (resp.auditLog) {
          upsertAuditLogLocal(resp.auditLog)
        }
        await Promise.all([refreshDnsAccounts(), refreshDomains()])
        void refreshAuditLogs()
        setFeedback('success', resp.message || `已删除域名商账号「${acct.name}」`)
        onDone?.(resp)
      } catch (err) {
        const msg = err instanceof Error ? err.message : '删除域名商账号失败'
        setFeedback('error', `删除账号失败：${msg}`)
      }
    },
  })
}

async function testDnsProviders(
  payload?: TestDNSProvidersRequest,
): Promise<TestDNSProvidersResponse> {
  return ohpApi.testDnsProviders(payload)
}

async function syncDomainsFromProviders(
  opts?: Omit<SyncDomainsRequest, 'actor'>,
): Promise<{
  ok: boolean
  resp?: SyncDomainsResponse
  error?: string
  needsConfig?: boolean
}> {
  if (isSyncingDomains.value) {
    return { ok: false, error: '域名商同步正在进行中' }
  }
  isSyncingDomains.value = true
  try {
    const resp = await ohpApi.syncDomains({
      provider: opts?.provider,
      accountId: opts?.accountId,
      domainId: opts?.domainId,
      actor: DEFAULT_ACTOR,
    })
    if (resp.auditLog) {
      upsertAuditLogLocal(resp.auditLog)
    }
    await Promise.all([refreshDomains(), refreshDnsAccounts()])
    void refreshAuditLogs()
    if (opts?.domainId) {
      void fetchDomainRecords(opts.domainId, { silent: true })
    }
    const providersText =
      resp.providersSynced.length > 0
        ? resp.providersSynced.map((p) => formatProviderName(p)).join(' + ')
        : '域名商'
    const accountText =
      typeof resp.accountsSynced === 'number' && resp.accountsSynced > 0
        ? `${resp.accountsSynced} 个账号 · `
        : ''
    const summary = `已同步 ${providersText}（${accountText}${resp.domainsSynced} 域名 · ${resp.recordsSynced} 条解析 · 更新 ${resp.endpointsUpdated} 站点）`
    const warningDetail = resp.warnings.length > 0 ? resp.warnings.join('\n') : undefined
    setFeedback(resp.warnings.length > 0 ? 'warn' : 'success', summary, warningDetail)
    return { ok: true, resp }
  } catch (err) {
    const msg = err instanceof Error ? err.message : '同步域名商失败'
    const needsConfig =
      (err instanceof ApiError && err.status === 400 && /凭据|配置|未配置|账号/.test(msg)) ||
      /尚未配置/.test(msg)
    setFeedback('error', `同步域名商失败：${msg}`)
    return { ok: false, error: msg, needsConfig }
  } finally {
    isSyncingDomains.value = false
  }
}

async function fetchDomainRecords(
  domainId: string,
  opts?: { live?: boolean; silent?: boolean },
): Promise<DomainDNSRecordsResponse | undefined> {
  if (!domainId) return undefined
  const silent = Boolean(opts?.silent)
  if (!silent) {
    loadingDomainRecords.value = { ...loadingDomainRecords.value, [domainId]: true }
  }
  try {
    const res = await ohpApi.listDomainRecords(domainId, { live: opts?.live })
    domainRecordsByDomain.value = {
      ...domainRecordsByDomain.value,
      [domainId]: res,
    }
    domainRecordsError.value = { ...domainRecordsError.value, [domainId]: null }
    if (opts?.live) {
      void refreshDomains()
    }
    return res
  } catch (err) {
    const msg = err instanceof Error ? err.message : '读取权威 DNS 解析记录失败'
    domainRecordsError.value = { ...domainRecordsError.value, [domainId]: msg }
    return undefined
  } finally {
    if (!silent) {
      const next = { ...loadingDomainRecords.value }
      delete next[domainId]
      loadingDomainRecords.value = next
    }
  }
}

function getDomainRecordsResponse(domainId: string): DomainDNSRecordsResponse | undefined {
  return domainRecordsByDomain.value[domainId]
}

function isLoadingDomainRecords(domainId: string): boolean {
  return Boolean(loadingDomainRecords.value[domainId])
}

function getDomainRecordsError(domainId: string): string | null {
  return domainRecordsError.value[domainId] ?? null
}

function requestCreateDnsRecord(
  domain: RegisteredDomain,
  input: Omit<UpsertDNSRecordRequest, 'actor' | 'viaConfirmation'>,
  onDone?: (resp: DNSRecordMutationResponse) => void,
): void {
  const cleanRR = input.rr.trim() || '@'
  const cleanType = input.type.trim().toUpperCase()
  const cleanContent = input.content.trim()
  const fqdn = buildRecordFqdn(cleanRR, domain.domain)
  const providerLabel = formatProviderName(domain.provider)
  const ttlText = domain.provider === 'cloudflare' && input.ttl === 1 ? '自动 (1)' : `${input.ttl}s`
  const extraParts: string[] = [`TTL=${ttlText}`]
  if (domain.provider === 'cloudflare' && typeof input.proxied === 'boolean') {
    extraParts.push(input.proxied ? '代理开启 (Proxied)' : '仅 DNS (DNS Only)')
  }
  if (input.priority !== undefined && input.priority !== null) {
    extraParts.push(`优先级=${input.priority}`)
  }
  if (domain.provider === 'aliyun' && input.line?.trim()) {
    extraParts.push(`线路=${input.line.trim()}`)
  }

  requestConfirm({
    title: `新增权威 DNS 记录 · ${fqdn}`,
    description: `将通过 ${providerLabel} API 在「${domain.domain}」下新增一条 ${cleanType} 解析记录。`,
    riskLevel: 'medium',
    hostId: 'global',
    targetType: 'domain',
    targetObjectId: domain.id,
    targetLabel: `${fqdn} (${cleanType})`,
    actionCode: 'dns_record_create',
    confirmButtonText: '确认新增解析记录',
    commandPreview: `${providerLabel} DNS CREATE ${fqdn} ${cleanType} "${cleanContent}" (${extraParts.join(', ')})`,
    impactSummary: `将在 ${providerLabel} 权威域名服务器立即创建记录：${fqdn} [${cleanType}] -> ${cleanContent}（${extraParts.join(' · ')}）。变更完成后同步本地缓存并写入审计日志。`,
    execute: async () => {
      try {
        const resp = await ohpApi.createDnsRecord(domain.id, {
          ...input,
          rr: cleanRR,
          type: cleanType,
          content: cleanContent,
          actor: DEFAULT_ACTOR,
          viaConfirmation: true,
        })
        if (resp.auditLog) {
          upsertAuditLogLocal(resp.auditLog)
        }
        setFeedback('success', resp.message || `已新增 DNS 记录：${fqdn} ${cleanType} -> ${cleanContent}`)
        await Promise.all([fetchDomainRecords(domain.id, { silent: true }), refreshDomains()])
        void refreshAuditLogs()
        onDone?.(resp)
      } catch (err) {
        const msg = err instanceof Error ? err.message : '新增 DNS 解析记录失败'
        setFeedback('error', `新增 DNS 解析记录失败：${msg}`)
      }
    },
  })
}

function requestUpdateDnsRecord(
  domain: RegisteredDomain,
  existing: DNSRecord,
  input: Omit<UpsertDNSRecordRequest, 'actor' | 'viaConfirmation'>,
  onDone?: (resp: DNSRecordMutationResponse) => void,
): void {
  const cleanRR = input.rr.trim() || '@'
  const cleanType = input.type.trim().toUpperCase()
  const cleanContent = input.content.trim()
  const fqdn = buildRecordFqdn(cleanRR, domain.domain)
  const providerLabel = formatProviderName(domain.provider)
  const oldTtl = domain.provider === 'cloudflare' && existing.ttl === 1 ? '自动 (1)' : `${existing.ttl}s`
  const newTtl = domain.provider === 'cloudflare' && input.ttl === 1 ? '自动 (1)' : `${input.ttl}s`

  requestConfirm({
    title: `修改权威 DNS 记录 · ${fqdn}`,
    description: `将通过 ${providerLabel} API 更新「${domain.domain}」下的 ${cleanType} 解析记录，公网解析将随 TTL 逐步生效。`,
    riskLevel: 'medium',
    hostId: 'global',
    targetType: 'domain',
    targetObjectId: existing.id,
    targetLabel: `${fqdn} (${cleanType})`,
    actionCode: 'dns_record_update',
    confirmButtonText: '确认修改解析记录',
    commandPreview: `${providerLabel} DNS UPDATE ${fqdn} [${existing.type} -> ${cleanType}]\n  旧值: ${existing.content} (TTL ${oldTtl})\n  新值: ${cleanContent} (TTL ${newTtl})`,
    impactSummary: `将把 ${fqdn}（${existing.type} -> ${cleanType}）的解析值由「${existing.content}」（TTL ${oldTtl}）修改为「${cleanContent}」（TTL ${newTtl}）。操作将记录修改前后对比至审计日志。`,
    execute: async () => {
      try {
        const resp = await ohpApi.updateDnsRecord(domain.id, existing.id, {
          ...input,
          rr: cleanRR,
          type: cleanType,
          content: cleanContent,
          actor: DEFAULT_ACTOR,
          viaConfirmation: true,
        })
        if (resp.auditLog) {
          upsertAuditLogLocal(resp.auditLog)
        }
        setFeedback('success', resp.message || `已更新 DNS 记录：${fqdn} ${cleanType} -> ${cleanContent}`)
        await Promise.all([fetchDomainRecords(domain.id, { silent: true }), refreshDomains()])
        void refreshAuditLogs()
        onDone?.(resp)
      } catch (err) {
        const msg = err instanceof Error ? err.message : '修改 DNS 解析记录失败'
        setFeedback('error', `修改 DNS 解析记录失败：${msg}`)
      }
    },
  })
}

function requestDeleteDnsRecord(
  domain: RegisteredDomain,
  existing: DNSRecord,
  onDone?: (resp: DNSRecordMutationResponse) => void,
): void {
  const providerLabel = formatProviderName(domain.provider)
  const ttlText = domain.provider === 'cloudflare' && existing.ttl === 1 ? '自动 (1)' : `${existing.ttl}s`

  requestConfirm({
    title: `删除权威 DNS 记录 · ${existing.fqdn}`,
    description: `将通过 ${providerLabel} API 永久删除「${existing.fqdn}」的 ${existing.type} 解析记录，依赖该域名的流量或校验将立即受影响。`,
    riskLevel: 'high',
    hostId: 'global',
    targetType: 'domain',
    targetObjectId: existing.id,
    targetLabel: `${existing.fqdn} (${existing.type})`,
    actionCode: 'dns_record_delete',
    confirmButtonText: '确认永久删除',
    commandPreview: `${providerLabel} DNS DELETE ${existing.fqdn} ${existing.type} "${existing.content}" (TTL ${ttlText})`,
    impactSummary: `高风险变更：将从 ${providerLabel} 权威 DNS 中删除 ${existing.fqdn} [${existing.type}] -> ${existing.content}（TTL ${ttlText}）。删除前的完整记录值会写入审计日志以便手动回滚。`,
    execute: async () => {
      try {
        const resp = await ohpApi.deleteDnsRecord(domain.id, existing.id, {
          actor: DEFAULT_ACTOR,
          viaConfirmation: true,
        })
        if (resp.auditLog) {
          upsertAuditLogLocal(resp.auditLog)
        }
        setFeedback('success', resp.message || `已删除 DNS 记录：${existing.fqdn} (${existing.type})`)
        await Promise.all([fetchDomainRecords(domain.id, { silent: true }), refreshDomains()])
        void refreshAuditLogs()
        onDone?.(resp)
      } catch (err) {
        const msg = err instanceof Error ? err.message : '删除 DNS 解析记录失败'
        setFeedback('error', `删除 DNS 解析记录失败：${msg}`)
      }
    },
  })
}

/* ============================================================================
 * 辅助交互（兼容服务备注、实时单点探测与异常本地已阅标记）
 * ========================================================================== */

function updateServiceNote(serviceId: string, note: string): void {
  const svc = serviceById(serviceId)
  if (!svc) return
  svc.opsNote = note.trim()
  setFeedback('success', `已更新「${svc.name}」的当前会话备注。`)
}

async function refreshEndpointObservation(
  endpointId: string,
): Promise<ProbeEndpointResponse | null> {
  const existing = endpointById(endpointId)
  try {
    const resp = await ohpApi.probeEndpoint(endpointId)
    if (resp.endpoint) {
      const idx = hostnameEndpoints.value.findIndex((e) => e.id === resp.endpoint.id)
      if (idx === -1) {
        hostnameEndpoints.value = [...hostnameEndpoints.value, resp.endpoint]
      } else {
        hostnameEndpoints.value = [
          ...hostnameEndpoints.value.slice(0, idx),
          resp.endpoint,
          ...hostnameEndpoints.value.slice(idx + 1),
        ]
      }
    }
    setFeedback(
      resp.ok ? 'success' : 'warn',
      resp.message || `已完成 ${resp.endpoint?.fqdn ?? existing?.fqdn ?? endpointId} 的控制面单点实时探测。`,
    )
    return resp
  } catch (err) {
    const msg = err instanceof Error ? err.message : '单点探测请求失败'
    setFeedback('error', `探测 ${existing?.fqdn ?? endpointId} 失败：${msg}`)
    return null
  }
}

function acknowledgeAnomaly(hostId: string, anomalyId: string): void {
  const host = serverById(hostId)
  const anomaly = host?.anomalies.find((a) => a.id === anomalyId)
  if (!host || !anomaly) return
  anomaly.acknowledged = !anomaly.acknowledged
  setFeedback(
    'success',
    `${anomaly.acknowledged ? '已标为已阅' : '已恢复未确认'}：${anomaly.title}`,
  )
}

export function useOpsStore() {
  return {
    // 响应式领域数据（严格源自 ohpd 实时 API）
    servers,
    hostDetails,
    projects,
    services,
    unmappedHostProcesses,
    registeredDomains,
    hostnameEndpoints,
    dnsAccounts,
    isLoadingDnsAccounts,
    auditLogs,
    // 实时连接与同步状态
    dataMode,
    hasInitialized,
    isLoading,
    isRefreshing,
    isDiscovering,
    isSyncingDomains,
    lastSyncedAt,
    apiError,
    activeHostDetailId,
    // 内核确认与反馈状态
    pendingAction,
    isExecutingAction,
    lastActionFeedback,
    summaryStats,
    // 同步与轮询控制
    refreshAll,
    refreshHosts,
    fetchHostDetail,
    refreshAuditLogs,
    refreshServices,
    refreshDomains,
    refreshDnsAccounts,
    startPolling,
    stopPolling,
    setActiveHostDetailId,
    isLoadingHostDetail,
    getHostDetailError,
    // 查询方法
    serverById,
    hostDetailById,
    projectById,
    serviceById,
    registeredDomainById,
    endpointById,
    getHostAuditLogs,
    getHostServices,
    getHostEndpoints,
    getHostUnmappedProcesses,
    getEndpointsByDomain,
    getEndpointsByService,
    getNginxSiteRef,
    // 确认与审计方法
    requestConfirm,
    confirmPendingAction,
    cancelPendingAction,
    setFeedback,
    clearFeedback,
    appendAuditLog,
    // 业务交互操作
    requestAddSshKey,
    requestRevokeSshKey,
    requestToggleFirewallRule,
    requestUfwAddRule,
    requestUfwDeleteRule,
    requestUfwServiceAction,
    getHostProcesses,
    inspectHostProcess,
    getHostLiveNetwork,
    requestProcessSignal,
    requestSystemdAction,
    getSystemdUnitFile,
    requestUpdateSystemdUnitFile,
    requestReloadNginx,
    requestDockerAction,
    requestRestartContainer,
    getDockerLogs,
    getDockerInspect,
    getComposeFile,
    requestComposeAction,
    requestUpdateComposeFile,
    getBtBinding,
    saveBtBinding,
    testBtConnection,
    getBtOverview,
    getBtProjectLogs,
    discoverHostAssets,
    requestDeleteBtBinding,
    requestBtAction,
    requestBtProjectAction,
    requestInstanceAction,
    getKernelInfo,
    registerHost,
    updateHostMeta,
    listHostCredentials,
    requestRotateCredential,
    requestRevokeCredential,
    getHostSshConfig,
    saveHostSshConfig,
    testHostSsh,
    requestRemoteInstallProbe,
    getPluginSettings,
    savePluginSettings,
    createDnsAccount,
    updateDnsAccount,
    testDnsAccount,
    requestDeleteDnsAccount,
    testDnsProviders,
    syncDomainsFromProviders,
    fetchDomainRecords,
    getDomainRecordsResponse,
    isLoadingDomainRecords,
    getDomainRecordsError,
    requestCreateDnsRecord,
    requestUpdateDnsRecord,
    requestDeleteDnsRecord,
    updateServiceNote,
    refreshEndpointObservation,
    acknowledgeAnomaly,
  }
}
