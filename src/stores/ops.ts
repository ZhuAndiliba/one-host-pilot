import { computed, ref } from 'vue'
import {
  INITIAL_AUDIT_LOGS,
  INITIAL_HOST_DETAILS,
  INITIAL_HOSTNAME_ENDPOINTS,
  INITIAL_PROJECTS,
  INITIAL_REGISTERED_DOMAINS,
  INITIAL_SERVERS,
  INITIAL_SERVICES,
  INITIAL_UNMAPPED_PROCESSES,
} from '../data/mockDataset'
import type {
  ActionFeedback,
  AuditLogEntry,
  BusinessService,
  HostDetailBundle,
  HostnameEndpoint,
  NginxSite,
  PendingKernelAction,
  Project,
  RegisteredDomain,
  ServerNode,
  SshKey,
  UnmappedHostProcess,
} from '../types/domain'

const OPS_STORAGE_KEY = 'sc_ops_state_v1'
const DEFAULT_ACTOR = 'lin-admin'

interface PersistedOpsSnapshot {
  version: 1
  servers: ServerNode[]
  hostDetails: Record<string, HostDetailBundle>
  projects: Project[]
  services: BusinessService[]
  unmappedHostProcesses: UnmappedHostProcess[]
  registeredDomains: RegisteredDomain[]
  hostnameEndpoints: HostnameEndpoint[]
  auditLogs: AuditLogEntry[]
}

function deepClone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T
}

function createInitialSnapshot(): PersistedOpsSnapshot {
  return {
    version: 1,
    servers: deepClone(INITIAL_SERVERS),
    hostDetails: deepClone(INITIAL_HOST_DETAILS),
    projects: deepClone(INITIAL_PROJECTS),
    services: deepClone(INITIAL_SERVICES),
    unmappedHostProcesses: deepClone(INITIAL_UNMAPPED_PROCESSES),
    registeredDomains: deepClone(INITIAL_REGISTERED_DOMAINS),
    hostnameEndpoints: deepClone(INITIAL_HOSTNAME_ENDPOINTS),
    auditLogs: deepClone(INITIAL_AUDIT_LOGS),
  }
}

function loadSnapshot(): PersistedOpsSnapshot {
  if (typeof window === 'undefined') return createInitialSnapshot()
  try {
    const raw = window.localStorage.getItem(OPS_STORAGE_KEY)
    if (!raw) return createInitialSnapshot()
    const parsed = JSON.parse(raw) as Partial<PersistedOpsSnapshot>
    if (
      parsed.version !== 1 ||
      !Array.isArray(parsed.servers) ||
      !parsed.hostDetails ||
      !Array.isArray(parsed.services) ||
      !Array.isArray(parsed.auditLogs)
    ) {
      return createInitialSnapshot()
    }
    return {
      version: 1,
      servers: parsed.servers,
      hostDetails: parsed.hostDetails,
      projects: Array.isArray(parsed.projects) ? parsed.projects : deepClone(INITIAL_PROJECTS),
      services: parsed.services,
      unmappedHostProcesses: Array.isArray(parsed.unmappedHostProcesses)
        ? parsed.unmappedHostProcesses
        : deepClone(INITIAL_UNMAPPED_PROCESSES),
      registeredDomains: Array.isArray(parsed.registeredDomains)
        ? parsed.registeredDomains
        : deepClone(INITIAL_REGISTERED_DOMAINS),
      hostnameEndpoints: Array.isArray(parsed.hostnameEndpoints)
        ? parsed.hostnameEndpoints
        : deepClone(INITIAL_HOSTNAME_ENDPOINTS),
      auditLogs: parsed.auditLogs,
    }
  } catch {
    return createInitialSnapshot()
  }
}

const initial = loadSnapshot()

const servers = ref<ServerNode[]>(initial.servers)
const hostDetails = ref<Record<string, HostDetailBundle>>(initial.hostDetails)
const projects = ref<Project[]>(initial.projects)
const services = ref<BusinessService[]>(initial.services)
const unmappedHostProcesses = ref<UnmappedHostProcess[]>(initial.unmappedHostProcesses)
const registeredDomains = ref<RegisteredDomain[]>(initial.registeredDomains)
const hostnameEndpoints = ref<HostnameEndpoint[]>(initial.hostnameEndpoints)
const auditLogs = ref<AuditLogEntry[]>(initial.auditLogs)

const pendingAction = ref<PendingKernelAction | null>(null)
const lastActionFeedback = ref<ActionFeedback | null>(null)

function persistState(): void {
  if (typeof window === 'undefined') return
  try {
    const snapshot: PersistedOpsSnapshot = {
      version: 1,
      servers: servers.value,
      hostDetails: hostDetails.value,
      projects: projects.value,
      services: services.value,
      unmappedHostProcesses: unmappedHostProcesses.value,
      registeredDomains: registeredDomains.value,
      hostnameEndpoints: hostnameEndpoints.value,
      auditLogs: auditLogs.value.slice(0, 200),
    }
    window.localStorage.setItem(OPS_STORAGE_KEY, JSON.stringify(snapshot))
  } catch {
    // 忽略浏览器存储配额或隐私模式异常
  }
}

function uid(prefix: string): string {
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`
}

function nowIso(): string {
  return new Date().toISOString()
}

function shortTimeLabel(iso: string): string {
  return iso.slice(11, 19)
}

function setFeedback(tone: ActionFeedback['tone'], message: string): void {
  lastActionFeedback.value = {
    id: uid('fb'),
    tone,
    message,
    timestamp: nowIso(),
  }
}

function clearFeedback(): void {
  lastActionFeedback.value = null
}

function appendAuditLog(
  entry: Omit<AuditLogEntry, 'id' | 'timestamp'> & { timestamp?: string },
): AuditLogEntry {
  const created: AuditLogEntry = {
    ...entry,
    id: uid('aud'),
    timestamp: entry.timestamp ?? nowIso(),
  }
  auditLogs.value = [created, ...auditLogs.value].slice(0, 200)
  persistState()
  return created
}

function recomputeServiceRollup(service: BusinessService): void {
  if (service.instances.length === 0) {
    service.runtimeRollupStatus = 'unknown'
    return
  }
  const statuses = service.instances.map((i) => i.status)
  const runningCount = statuses.filter((s) => s === 'running').length
  const failedCount = statuses.filter(
    (s) => s === 'failed' || s === 'exited' || s === 'restarting',
  ).length
  const unknownCount = statuses.filter((s) => s === 'unknown').length

  if (runningCount === statuses.length) {
    service.runtimeRollupStatus = 'healthy'
  } else if (runningCount > 0) {
    service.runtimeRollupStatus = 'degraded'
  } else if (unknownCount === statuses.length) {
    service.runtimeRollupStatus = 'unknown'
  } else if (failedCount > 0) {
    service.runtimeRollupStatus = 'down'
  } else {
    service.runtimeRollupStatus = 'unknown'
  }
}

function generateMockFingerprint(seedText: string): string {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789'
  let hash = 2166136261
  for (let i = 0; i < seedText.length; i += 1) {
    hash ^= seedText.charCodeAt(i)
    hash = Math.imul(hash, 16777619)
  }
  let out = ''
  for (let i = 0; i < 43; i += 1) {
    hash = Math.imul(hash ^ (i + 17), 16777619)
    out += alphabet[Math.abs(hash) % alphabet.length]
  }
  return `SHA256:${out}`
}

/* ============================================================================
 * 内核确认机制
 * ========================================================================== */

function requestConfirm(action: Omit<PendingKernelAction, 'id'>): void {
  pendingAction.value = {
    ...action,
    id: uid('act'),
  }
}

function confirmPendingAction(): boolean {
  const action = pendingAction.value
  if (!action) return false
  pendingAction.value = null
  action.execute()
  persistState()
  return true
}

function cancelPendingAction(): void {
  const action = pendingAction.value
  if (!action) return
  pendingAction.value = null
  setFeedback('warn', `已取消操作：${action.title}`)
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
  return auditLogs.value.filter((item) => item.hostId === hostId)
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
    (svc) => svc.runtimeRollupStatus !== 'healthy' || svc.entryCheck.status !== 'ok',
  ).length

  const expiringDomains = registeredDomains.value.filter(
    (d) => d.status === 'expiring_soon' || d.daysUntilExpiry <= 30,
  ).length

  const failingEndpoints = hostnameEndpoints.value.filter(
    (ep) => ep.endpointHealth === 'error' || ep.endpointHealth === 'degraded' || ep.endpointHealth === 'unknown',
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
 * 受内核确认保护的运维操作（原型模拟 + 完整审计）
 * ========================================================================== */

function ensureHostReachable(hostId: string, actionLabel: string, targetType: AuditLogEntry['targetType'], targetLabel: string): boolean {
  const host = serverById(hostId)
  if (!host) return false
  if (host.probeStatus === 'disconnected') {
    appendAuditLog({
      actor: DEFAULT_ACTOR,
      hostId,
      targetType,
      targetLabel,
      action: actionLabel,
      result: 'blocked',
      detail: `目标节点 ${host.name} (${host.id}) 当前处于探针断联状态，内核拒绝下发变更操作，请先排查主机连通性。`,
      viaConfirmation: true,
    })
    setFeedback('error', `${host.id} 处于断联状态，已拦截「${actionLabel}」并记入审计日志。`)
    return false
  }
  return true
}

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
  const detail = hostDetailById(hostId)
  if (!host || !detail) return

  const cleanLabel = payload.label.trim()
  const cleanOwner = payload.owner.trim() || DEFAULT_ACTOR
  if (!cleanLabel) return

  requestConfirm({
    title: `向 ${host.id} 写入 SSH 公钥`,
    description: `将公钥「${cleanLabel}」(${payload.keyType}) 追加到目标主机授权列表，归属人：${cleanOwner}。`,
    riskLevel: 'high',
    hostId,
    targetType: 'ssh_key',
    targetLabel: cleanLabel,
    actionCode: 'ssh.key.add',
    confirmButtonText: '确认写入公钥',
    commandPreview: `ohpd ssh-key append --host=${host.id} --label="${cleanLabel}" --type=${payload.keyType}`,
    impactSummary: '写入后持有对应私钥的终端即可通过 SSH 登录该节点，操作将强制记录到全局与单机审计日志。',
    execute: () => {
      if (!ensureHostReachable(hostId, '写入 SSH 公钥', 'ssh_key', cleanLabel)) return
      const fp = generateMockFingerprint(`${hostId}:${cleanLabel}:${payload.publicKeyPreview ?? Date.now()}`)
      const created: SshKey = {
        id: uid('ssh'),
        label: cleanLabel,
        fingerprint: fp,
        keyType: payload.keyType,
        owner: cleanOwner,
        addedAt: nowIso(),
        lastUsedAt: null,
        status: 'active',
      }
      detail.sshKeys.unshift(created)
      appendAuditLog({
        actor: DEFAULT_ACTOR,
        hostId,
        targetType: 'ssh_key',
        targetLabel: cleanLabel,
        action: '新增 SSH 授权公钥',
        result: 'success',
        detail: `已向 ${host.id} 写入 ${payload.keyType} 公钥（归属：${cleanOwner}，指纹：${fp.slice(0, 22)}...）。`,
        viaConfirmation: true,
      })
      setFeedback('success', `已向 ${host.id} 添加 SSH 公钥「${cleanLabel}」。`)
    },
  })
}

function requestRevokeSshKey(hostId: string, keyId: string): void {
  const host = serverById(hostId)
  const detail = hostDetailById(hostId)
  const key = detail?.sshKeys.find((k) => k.id === keyId)
  if (!host || !detail || !key || key.status === 'revoked') return

  requestConfirm({
    title: `吊销 ${host.id} 上的 SSH 公钥`,
    description: `立即吊销公钥「${key.label}」（归属：${key.owner}，指纹：${key.fingerprint.slice(0, 24)}...）。`,
    riskLevel: 'high',
    hostId,
    targetType: 'ssh_key',
    targetLabel: key.label,
    actionCode: 'ssh.key.revoke',
    confirmButtonText: '确认吊销',
    commandPreview: `ohpd ssh-key revoke --host=${host.id} --fingerprint="${key.fingerprint}"`,
    impactSummary: '吊销后该私钥无法发起新的 SSH 会话（不影响已建立的现有连接）。',
    execute: () => {
      if (!ensureHostReachable(hostId, '吊销 SSH 公钥', 'ssh_key', key.label)) return
      key.status = 'revoked'
      appendAuditLog({
        actor: DEFAULT_ACTOR,
        hostId,
        targetType: 'ssh_key',
        targetLabel: key.label,
        action: '吊销 SSH 公钥',
        result: 'success',
        detail: `已从 ${host.id} 吊销 ${key.owner} 的公钥 ${key.label}。`,
        viaConfirmation: true,
      })
      setFeedback('success', `已吊销 ${host.id} 的 SSH 公钥「${key.label}」。`)
    },
  })
}

function requestToggleFirewallRule(hostId: string, ruleId: string): void {
  const host = serverById(hostId)
  const detail = hostDetailById(hostId)
  const rule = detail?.firewallRules.find((r) => r.id === ruleId)
  if (!host || !detail || !rule) return

  const nextEnabled = !rule.enabled
  const verb = nextEnabled ? '启用' : '停用'

  requestConfirm({
    title: `${verb}防火墙规则 ${rule.portProto}`,
    description: `在 ${host.id}（${rule.engine}）上${verb}规则：${rule.direction.toUpperCase()} ${rule.portProto} · 来源 ${rule.source} · 动作 ${rule.action}。`,
    riskLevel: 'high',
    hostId,
    targetType: 'firewall',
    targetLabel: `${rule.portProto} (${rule.engine})`,
    actionCode: nextEnabled ? 'firewall.rule.enable' : 'firewall.rule.disable',
    confirmButtonText: `确认${verb}规则`,
    commandPreview: `ohpd fw ${nextEnabled ? 'enable' : 'disable'} --host=${host.id} --engine=${rule.engine} --rule=${rule.id}`,
    impactSummary: `规则状态变更立即生效，请确认不会误封 SSH 管理端口或业务回源流量。`,
    execute: () => {
      if (!ensureHostReachable(hostId, `${verb}防火墙规则`, 'firewall', `${rule.portProto} (${rule.engine})`)) {
        return
      }
      rule.enabled = nextEnabled
      appendAuditLog({
        actor: DEFAULT_ACTOR,
        hostId,
        targetType: 'firewall',
        targetLabel: `${rule.portProto} (${rule.engine})`,
        action: `${verb}防火墙规则`,
        result: 'success',
        detail: `已${verb} ${host.id} 上 ${rule.engine} 规则「${rule.comment}」（${rule.portProto} / ${rule.source} -> ${rule.action}）。`,
        viaConfirmation: true,
      })
      setFeedback('success', `已${verb} ${host.id} 防火墙规则 ${rule.portProto}。`)
    },
  })
}

function requestSystemdAction(hostId: string, unitName: string, verb: 'reload' | 'restart'): void {
  const host = serverById(hostId)
  const detail = hostDetailById(hostId)
  const unit = detail?.systemdUnits.find((u) => u.name === unitName || u.id === unitName)
  if (!host || !detail || !unit) return

  const verbLabel = verb === 'reload' ? '平滑重载' : '重启'

  requestConfirm({
    title: `${verbLabel} systemd 单元 ${unit.name}`,
    description: `将在 ${host.name} (${host.id}) 上执行 systemctl ${verb} ${unit.name}。`,
    riskLevel: verb === 'restart' ? 'high' : 'medium',
    hostId,
    targetType: 'systemd',
    targetLabel: unit.name,
    actionCode: `systemd.${verb}`,
    confirmButtonText: `确认${verbLabel}`,
    commandPreview: `systemctl ${verb} ${unit.name}`,
    impactSummary:
      verb === 'restart'
        ? '重启期间该单元监听的本地端口会短暂中断，关联 Nginx 反代或服务实例将重新建立连接。'
        : '向主进程发送重载信号（SIGHUP），通常不中断已有连接。',
    execute: () => {
      if (!ensureHostReachable(hostId, `${verbLabel} systemd 单元`, 'systemd', unit.name)) return
      const ts = nowIso()
      const wasFailed = unit.activeState === 'failed'
      unit.activeState = 'active'
      unit.subState = 'running'
      unit.pid = unit.pid ?? Math.floor(20000 + Math.random() * 15000)
      unit.memoryMb = unit.memoryMb ?? 186
      unit.since = ts
      unit.recentLogs.push(
        `${shortTimeLabel(ts)} ${host.id} systemd[1]: ${verb === 'reload' ? 'Reloaded' : 'Started'} ${unit.name} via ohpd (${DEFAULT_ACTOR}).`,
      )

      // 同步移除该 unit 对应的异常
      host.anomalies = host.anomalies.filter(
        (a) => !(a.targetTab === 'systemd' && a.targetObjectId === unit.id),
      )

      // 同步更新关联服务实例状态
      if (unit.linkedServiceId) {
        const svc = serviceById(unit.linkedServiceId)
        if (svc) {
          for (const inst of svc.instances) {
            if (inst.hostId === hostId && inst.targetObjectId === unit.id) {
              inst.status = 'running'
              inst.updatedAt = ts
              inst.note = `已于 ${shortTimeLabel(ts)} 经内核确认${verbLabel}恢复运行。`
            }
          }
          recomputeServiceRollup(svc)

          // 若是 sg-app-01 上的 edgecraft-console.service 从 failed 恢复，联动恢复 502 Nginx 与域名入口
          if (wasFailed && unit.id === 'edgecraft-console.service') {
            const site = detail.nginxSites.find((s) => s.id === 'ngx-sg-console')
            if (site) {
              site.status = 'ok'
              site.httpCheckCode = 200
            }
            host.anomalies = host.anomalies.filter((a) => a.id !== 'anom-sg-nginx-502')
            svc.entryCheck = {
              ...svc.entryCheck,
              status: 'ok',
              httpCode: 200,
              latencyMs: 31,
              checkedAt: ts,
              note: '上游 edgecraft-console.service 已重启恢复，Nginx 返回 HTTP 200。',
            }
            const ep = endpointById('ep-console-edge')
            if (ep) {
              ep.httpStatus = 200
              ep.httpLatencyMs = 31
              ep.endpointHealth = 'ok'
              ep.observedAt = ts
              ep.diagnosticNote = '服务已恢复，DNS 与 HTTP 200 均正常。'
            }
          }
        }
      }

      appendAuditLog({
        actor: DEFAULT_ACTOR,
        hostId,
        targetType: 'systemd',
        targetLabel: unit.name,
        action: `${verbLabel} systemd 单元`,
        result: 'success',
        detail: `已在 ${host.id} 完成 systemctl ${verb} ${unit.name}，当前状态 active (running)。`,
        viaConfirmation: true,
      })
      setFeedback('success', `已在 ${host.id} ${verbLabel} ${unit.name}。`)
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
    targetLabel,
    actionCode: 'nginx.reload',
    confirmButtonText: '校验并重载 Nginx',
    commandPreview: `nginx -t && systemctl reload nginx`,
    impactSummary: '采用平滑重载（reload），现有活跃 HTTP/TLS 连接不会被强制断开。',
    execute: () => {
      if (!ensureHostReachable(hostId, '重载 Nginx 配置', 'nginx', targetLabel)) return
      const ts = nowIso()
      const nginxUnit = detail.systemdUnits.find((u) => u.name === 'nginx.service')
      if (nginxUnit) {
        nginxUnit.recentLogs.push(
          `${shortTimeLabel(ts)} ${host.id} nginx: configuration file /etc/nginx/nginx.conf test is successful; reloaded by ${DEFAULT_ACTOR}.`,
        )
      }
      appendAuditLog({
        actor: DEFAULT_ACTOR,
        hostId,
        targetType: 'nginx',
        targetLabel,
        action: '校验并重载 Nginx',
        result: 'success',
        detail: `nginx -t 语法校验通过，已在 ${host.id} 平滑重载配置。`,
        viaConfirmation: true,
      })
      setFeedback('success', `${host.id} Nginx 配置校验通过并已完成平滑重载。`)
    },
  })
}

function requestRestartContainer(hostId: string, containerId: string): void {
  const host = serverById(hostId)
  const detail = hostDetailById(hostId)
  const ctr = detail?.dockerContainers.find((c) => c.id === containerId)
  if (!host || !detail || !ctr) return

  requestConfirm({
    title: `重启 Docker 容器 ${ctr.name}`,
    description: `在 ${host.name} (${host.id}) 上重启容器 ${ctr.name}（镜像：${ctr.image}，当前状态：${ctr.state}）。`,
    riskLevel: 'high',
    hostId,
    targetType: 'docker',
    targetLabel: ctr.name,
    actionCode: 'docker.container.restart',
    confirmButtonText: '确认重启容器',
    commandPreview: `docker restart ${ctr.name}`,
    impactSummary: '容器会重新拉起主进程并更新运行健康度；若为 OOM 退出容器，建议同步检查内存限制。',
    execute: () => {
      if (!ensureHostReachable(hostId, '重启 Docker 容器', 'docker', ctr.name)) return
      const ts = nowIso()
      ctr.state = 'running'
      ctr.health = 'healthy'
      ctr.restarts += 1
      ctr.startedAt = ts
      ctr.cpuPct = 11.4
      ctr.memMb = ctr.memMb && ctr.memMb > 0 ? ctr.memMb : 468
      ctr.recentLogs.push(
        `${shortTimeLabel(ts)} [container] restarted via ohpd (${DEFAULT_ACTOR}); healthcheck passed.`,
      )

      // 清理对应容器异常
      host.anomalies = host.anomalies.filter(
        (a) => !(a.targetTab === 'docker' && a.targetObjectId === ctr.id),
      )

      // 联动更新对应服务实例及聚合健康度
      if (ctr.linkedServiceId) {
        const svc = serviceById(ctr.linkedServiceId)
        if (svc) {
          for (const inst of svc.instances) {
            if (inst.hostId === hostId && inst.targetObjectId === ctr.id) {
              inst.status = 'running'
              inst.updatedAt = ts
              inst.note = `已于 ${shortTimeLabel(ts)} 经确认重启并恢复 healthy。`
            }
          }
          recomputeServiceRollup(svc)
          if (svc.id === 'svc-prod-api') {
            svc.entryCheck = {
              ...svc.entryCheck,
              status: 'ok',
              httpCode: 200,
              latencyMs: 26,
              checkedAt: ts,
              note: '香港 Docker 与东京 systemd 双实例均已恢复运行，入口 HTTP 200。',
            }
          } else if (svc.id === 'svc-edge-worker') {
            svc.entryCheck = {
              ...svc.entryCheck,
              status: 'ok',
              httpCode: 200,
              latencyMs: 22,
              checkedAt: ts,
              note: 'edgecraft-worker 容器已重启恢复健康检查。',
            }
          }
        }
      }

      appendAuditLog({
        actor: DEFAULT_ACTOR,
        hostId,
        targetType: 'docker',
        targetLabel: ctr.name,
        action: '重启 Docker 容器',
        result: 'success',
        detail: `已在 ${host.id} 重启容器 ${ctr.name}，当前状态 running (healthy)。`,
        viaConfirmation: true,
      })
      setFeedback('success', `已在 ${host.id} 重启容器 ${ctr.name}。`)
    },
  })
}

/* ============================================================================
 * 低风险直操（非破坏性备注、确认标记、单点观测刷新，同样记录审计）
 * ========================================================================== */

function updateServiceNote(serviceId: string, note: string): void {
  const svc = serviceById(serviceId)
  if (!svc) return
  svc.opsNote = note.trim()
  appendAuditLog({
    actor: DEFAULT_ACTOR,
    targetType: 'service',
    targetLabel: svc.name,
    action: '更新服务运维备注',
    result: 'success',
    detail: svc.opsNote ? `已更新备注：${svc.opsNote}` : '已清空服务运维备注。',
    viaConfirmation: false,
  })
  setFeedback('success', `已保存「${svc.name}」的运维备注。`)
}

function refreshEndpointObservation(endpointId: string): HostnameEndpoint | undefined {
  const ep = endpointById(endpointId)
  if (!ep) return undefined
  const ts = nowIso()
  ep.observedAt = ts

  const linkedHost = ep.linkedHostId ? serverById(ep.linkedHostId) : undefined
  const linkedSite =
    ep.linkedHostId && ep.linkedNginxSiteId
      ? getNginxSiteRef(ep.linkedHostId, ep.linkedNginxSiteId)?.site
      : undefined

  if (linkedHost?.probeStatus === 'disconnected') {
    ep.httpStatus = null
    ep.httpLatencyMs = null
    ep.endpointHealth = 'unknown'
  } else if (linkedSite) {
    ep.httpStatus = linkedSite.httpCheckCode ?? ep.httpStatus
    if (ep.httpStatus === 200) {
      const baseLatency = ep.httpLatencyMs ?? 45
      ep.httpLatencyMs = Math.max(12, baseLatency + Math.floor(Math.random() * 9) - 4)
      ep.endpointHealth = ep.tlsStatus === 'expiring' ? 'degraded' : 'ok'
    } else if (ep.httpStatus && ep.httpStatus >= 500) {
      ep.httpLatencyMs = 15 + Math.floor(Math.random() * 8)
      ep.endpointHealth = 'error'
    }
  }

  appendAuditLog({
    actor: DEFAULT_ACTOR,
    hostId: ep.linkedHostId,
    targetType: 'endpoint',
    targetLabel: ep.fqdn,
    action: '刷新单点 DNS / HTTP 观测',
    result: 'success',
    detail: `主控单点观测完成：${ep.recordType} -> ${ep.observedValue ?? '缺测'}，HTTP ${ep.httpStatus ?? '超时/缺测'}（单点观测不代表全网生效）。`,
    viaConfirmation: false,
  })
  setFeedback('success', `已刷新 ${ep.fqdn} 单点观测结果（HTTP ${ep.httpStatus ?? '超时'}）。`)
  return ep
}

function acknowledgeAnomaly(hostId: string, anomalyId: string): void {
  const host = serverById(hostId)
  const anomaly = host?.anomalies.find((a) => a.id === anomalyId)
  if (!host || !anomaly) return
  anomaly.acknowledged = !anomaly.acknowledged
  appendAuditLog({
    actor: DEFAULT_ACTOR,
    hostId,
    targetType: 'host',
    targetLabel: anomaly.targetLabel,
    action: anomaly.acknowledged ? '确认已知异常' : '取消异常确认标记',
    result: 'success',
    detail: `${anomaly.acknowledged ? '标记已阅' : '恢复未确认'}：${anomaly.title}`,
    viaConfirmation: false,
  })
  persistState()
}

function resetDemoState(): void {
  const fresh = createInitialSnapshot()
  servers.value = fresh.servers
  hostDetails.value = fresh.hostDetails
  projects.value = fresh.projects
  services.value = fresh.services
  unmappedHostProcesses.value = fresh.unmappedHostProcesses
  registeredDomains.value = fresh.registeredDomains
  hostnameEndpoints.value = fresh.hostnameEndpoints
  auditLogs.value = fresh.auditLogs
  pendingAction.value = null
  if (typeof window !== 'undefined') {
    try {
      window.localStorage.removeItem(OPS_STORAGE_KEY)
    } catch {
      // ignore
    }
  }
  setFeedback('success', '已恢复原型初始仿真数据与审计日志。')
}

export function useOpsStore() {
  return {
    // 响应式领域数据
    servers,
    hostDetails,
    projects,
    services,
    unmappedHostProcesses,
    registeredDomains,
    hostnameEndpoints,
    auditLogs,
    // 内核确认与反馈状态
    pendingAction,
    lastActionFeedback,
    summaryStats,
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
    clearFeedback,
    appendAuditLog,
    // 业务交互操作
    requestAddSshKey,
    requestRevokeSshKey,
    requestToggleFirewallRule,
    requestSystemdAction,
    requestReloadNginx,
    requestRestartContainer,
    updateServiceNote,
    refreshEndpointObservation,
    acknowledgeAnomaly,
    resetDemoState,
  }
}
