import type { Component } from 'vue'
import type { InkBadgeStatus, InkCardStatus } from '@/components/looseleaf'
import {
  formatTimeShort,
  type HostDetailTabId,
} from '@/components/host/hostFormat'
import {
  getManagingPluginIdFromRegistry,
  getRuntimeProviderMeta as getRegisteredRuntimeProviderMeta,
} from '@/plugins/registry'
import type {
  BusinessService,
  DeploymentInstance,
  HostnameEndpoint,
  PluginId,
  Project,
  ServerNode,
  ServiceEntryCheck,
} from '@/types/domain'

export const TIER_LABELS: Record<BusinessService['tier'], string> = {
  critical: '核心业务',
  standard: '标准服务',
  edge: '边缘接入',
  batch: '异步批处理',
}

export const ENV_LABELS: Record<Project['environment'], string> = {
  production: '生产环境',
  staging: '预发环境',
  'shared-infra': '基础设施',
}

export interface RuntimeProviderMeta {
  label: string
  shortLabel: string
  pluginId: PluginId
  hostTab: HostDetailTabId
  targetObjectLabel: string
  badgeVariant: 'default' | 'secondary' | 'outline'
  icon?: Component
  supportsActions: boolean
  supportsLogs: boolean
}

export type ServiceRuntimeCategory = 'compose' | 'standalone_pool' | 'bt' | 'systemd'

export function getManagingPluginId(inst: DeploymentInstance): PluginId {
  return getManagingPluginIdFromRegistry(inst)
}

export function getRuntimeProviderMeta(inst: DeploymentInstance): RuntimeProviderMeta {
  const registered = getRegisteredRuntimeProviderMeta(inst.runtimeType)
  if (registered) {
    const label = registered.resolveLabel ? registered.resolveLabel(inst) : registered.label
    return {
      label,
      shortLabel: registered.shortLabel ?? label,
      pluginId: registered.pluginId,
      hostTab: registered.hostTabId,
      targetObjectLabel: registered.targetObjectLabel ?? label,
      badgeVariant: registered.badgeVariant ?? 'outline',
      icon: registered.icon,
      supportsActions: registered.supportsActions ?? true,
      supportsLogs: registered.supportsLogs ?? true,
    }
  }
  return {
    label: inst.runtimeType || 'systemd',
    shortLabel: inst.runtimeType || 'systemd',
    pluginId: getManagingPluginId(inst),
    hostTab: 'systemd',
    targetObjectLabel: '单元',
    badgeVariant: 'secondary',
    supportsActions: true,
    supportsLogs: true,
  }
}

export function getReplicaPoolStats(
  inst: DeploymentInstance,
): { poolSize: number; poolRunning: number } | null {
  const rawSize = inst.providerMeta?.poolSize
  if (!rawSize) return null
  const poolSize = Number.parseInt(rawSize, 10)
  if (!Number.isFinite(poolSize) || poolSize <= 0) return null

  const rawRunning = inst.providerMeta?.poolRunning
  if (rawRunning !== undefined && rawRunning !== '') {
    const parsed = Number.parseInt(rawRunning, 10)
    if (Number.isFinite(parsed) && parsed >= 0) {
      return { poolSize, poolRunning: Math.min(parsed, poolSize) }
    }
  }

  const ratioMatch = `${inst.processName ?? ''} ${inst.note ?? ''}`.match(/(\d+)\s*\/\s*(\d+)/)
  if (ratioMatch) {
    const parsed = Number.parseInt(ratioMatch[1] ?? '', 10)
    if (Number.isFinite(parsed) && parsed >= 0) {
      return { poolSize, poolRunning: Math.min(parsed, poolSize) }
    }
  }

  return {
    poolSize,
    poolRunning: inst.status === 'running' ? poolSize : 0,
  }
}

export function getHostRuntimeCategory(instances: DeploymentInstance[]): ServiceRuntimeCategory {
  if (
    instances.some((i) => {
      const provider = getRegisteredRuntimeProviderMeta(i.runtimeType)
      return (
        provider?.category === 'bt' ||
        (provider !== undefined && provider.pluginId !== 'docker' && provider.pluginId !== 'systemd')
      )
    })
  ) {
    return 'bt'
  }
  if (
    instances.some(
      (i) =>
        getRegisteredRuntimeProviderMeta(i.runtimeType)?.category === 'systemd' ||
        i.runtimeType === 'systemd',
    )
  ) {
    return 'systemd'
  }
  if (
    instances.some((i) => Boolean(i.providerMeta?.composeProject)) ||
    (instances.length > 1 && !instances.some((i) => Boolean(i.providerMeta?.poolSize)))
  ) {
    return 'compose'
  }
  return 'standalone_pool'
}

export const PORT_PILL_CLASS =
  'font-mono-num rounded border border-sky-200/90 bg-sky-50 px-1.5 py-0.5 text-[10.5px] font-semibold leading-none text-sky-700 dark:border-sky-800/70 dark:bg-sky-950/55 dark:text-sky-300'

export function getRuntimePillClass(
  category: ServiceRuntimeCategory,
  hasPool = false,
): string {
  switch (category) {
    case 'compose':
      return 'border-blue-200/90 bg-blue-50 text-blue-700 dark:border-blue-800/70 dark:bg-blue-950/55 dark:text-blue-300'
    case 'bt':
      return 'border-violet-200/90 bg-violet-50 text-violet-700 dark:border-violet-800/70 dark:bg-violet-950/55 dark:text-violet-300'
    case 'systemd':
      return 'border-amber-200/90 bg-amber-50 text-amber-700 dark:border-amber-800/70 dark:bg-amber-950/55 dark:text-amber-300'
    default:
      if (hasPool) {
        return 'border-cyan-200/90 bg-cyan-50 text-cyan-700 dark:border-cyan-800/70 dark:bg-cyan-950/55 dark:text-cyan-300'
      }
      return 'border-indigo-200/90 bg-indigo-50 text-indigo-700 dark:border-indigo-800/70 dark:bg-indigo-950/55 dark:text-indigo-300'
  }
}

export function getHostRuntimePill(instances: DeploymentInstance[]): string {
  const total = instances.length
  const running = instances.filter((i) => i.status === 'running').length
  const first = instances[0]
  if (!first) return '服务'

  const pool = total === 1 ? getReplicaPoolStats(first) : null
  if (pool) {
    return `工作池 · ${pool.poolRunning}/${pool.poolSize}`
  }

  const firstProvider = getRegisteredRuntimeProviderMeta(first.runtimeType)
  if (
    firstProvider &&
    firstProvider.pluginId !== 'docker' &&
    firstProvider.pluginId !== 'systemd'
  ) {
    const label = getRuntimeProviderMeta(first).label
    return total > 1 ? `${label} · ${running}/${total}` : label
  }

  if (firstProvider?.category === 'systemd' || first.runtimeType === 'systemd') {
    return `systemd · ${running}/${total}`
  }

  if (instances.some((i) => Boolean(i.providerMeta?.composeProject)) || total > 1) {
    return `Compose · ${running}/${total}`
  }

  return '独立容器'
}

export function extractHostname(url?: string | null): string {
  const clean = (url ?? '').trim()
  if (!clean) return ''
  try {
    const parsed = new URL(clean)
    return parsed.host || clean
  } catch {
    return clean.replace(/^https?:\/\//i, '').split('/')[0] || clean
  }
}

export function getShortImageLabel(raw?: string | null): string {
  const clean = (raw ?? '').trim()
  if (!clean) return ''
  const withoutRegistry = clean.replace(/^docker\.io\/(library\/)?/, '')
  const digestIdx = withoutRegistry.indexOf('@sha256:')
  if (digestIdx !== -1) {
    return withoutRegistry.slice(0, digestIdx)
  }
  return withoutRegistry
}

export function getRollupMeta(status: BusinessService['runtimeRollupStatus']): {
  label: string
  badgeStatus: InkBadgeStatus
  cardStatus: InkCardStatus
} {
  switch (status) {
    case 'healthy':
      return { label: '全部运行', badgeStatus: 'ok', cardStatus: 'ok' }
    case 'degraded':
      return { label: '部分降级', badgeStatus: 'degraded', cardStatus: 'degraded' }
    case 'down':
      return { label: '实例中断', badgeStatus: 'danger', cardStatus: 'danger' }
    default:
      return { label: '状态未知', badgeStatus: 'unknown', cardStatus: 'stale' }
  }
}

export function getEntryCheckMeta(
  status: ServiceEntryCheck['status'],
  check?: ServiceEntryCheck,
): {
  label: string
  badgeStatus: InkBadgeStatus
} {
  switch (status) {
    case 'ok':
      return { label: '入口正常', badgeStatus: 'ok' }
    case 'warn':
      return { label: '入口告警', badgeStatus: 'warn' }
    case 'fail':
      return { label: '入口异常', badgeStatus: 'danger' }
    default: {
      const looksTimeout = Boolean(check?.note && /超时|timeout/i.test(check.note))
      return {
        label: looksTimeout ? '探测超时' : '未探测',
        badgeStatus: looksTimeout ? 'unknown' : 'muted',
      }
    }
  }
}

export function getInstanceStatusMeta(status: DeploymentInstance['status']): {
  label: string
  badgeStatus: InkBadgeStatus
  dotClass: string
} {
  switch (status) {
    case 'running':
      return { label: '运行中', badgeStatus: 'ok', dotClass: 'bg-status-ok' }
    case 'exited':
      return { label: '已停止', badgeStatus: 'danger', dotClass: 'bg-status-danger' }
    case 'failed':
      return { label: '已失败', badgeStatus: 'danger', dotClass: 'bg-status-danger' }
    case 'restarting':
      return { label: '重启中', badgeStatus: 'warn', dotClass: 'bg-status-warn' }
    default:
      return { label: '状态未知', badgeStatus: 'stale', dotClass: 'bg-status-stale' }
  }
}

export function getServiceCardStatus(service: BusinessService): InkCardStatus {
  if (service.entryCheck.status === 'fail' || service.runtimeRollupStatus === 'down') {
    return 'danger'
  }
  if (service.runtimeRollupStatus === 'degraded' || service.entryCheck.status === 'warn') {
    return 'degraded'
  }
  if (service.runtimeRollupStatus === 'unknown') {
    return 'stale'
  }
  return 'ok'
}

export function getRunningRatioText(service: BusinessService): string {
  const total = service.instances.length
  const running = service.instances.filter((i) => i.status === 'running').length
  return `${running}/${total} 运行`
}

export function getEntrySummaryText(check: ServiceEntryCheck): string {
  if (check.httpCode === null) {
    if (!check.url) return '内部服务'
    if (check.url.startsWith('tcp://')) {
      return check.latencyMs !== null ? `TCP 连通 · ${check.latencyMs}ms` : '尚未探测'
    }
    if (check.status === 'unknown') {
      return check.note && /超时|timeout/i.test(check.note) ? '超时 / 缺测' : '尚未主动 HTTP 探测'
    }
    return '超时 / 缺测'
  }
  const latencyPart = check.latencyMs !== null ? ` · ${check.latencyMs}ms` : ''
  return `HTTP ${check.httpCode}${latencyPart}`
}

/** 提取主机简短地域标签，如 "中国香港 · HK" -> "香港"，"日本东京 · TYO" -> "东京" */
export function getHostShortRegion(host?: ServerNode): string {
  if (!host) return '未知节点'
  const raw = host.region.split('·')[0]?.trim() || host.name
  return raw
    .replace(/^中国/, '')
    .replace(/^日本/, '')
    .replace(/^德国/, '')
    .trim()
}

/** 将 ISO 时间戳格式化为浏览器本地时间（MM-DD HH:mm），绝不裸切 UTC 字符串 */
export function formatIsoTime(iso?: string | null): string {
  if (!iso) return '—'
  return formatTimeShort(iso)
}

export interface HostServiceCardModel {
  key: string
  hostId: string
  service: BusinessService
  project?: Project
  hostInstances: DeploymentInstance[]
  uniqueHostCount: number
  otherHostNames: string[]
  runtimeCategory: ServiceRuntimeCategory
  runtimePill: string
  projectTag: string
  abnormalCount: number
  ports: number[]
  entryHost: string
  entryProbed: boolean
  entryHttpCode: number | null
  entryStatus: BusinessService['entryCheck']['status']
  workdir: string
  poolStats: { poolSize: number; poolRunning: number } | null
  statusDotClass: string
  statusText: string
  cardStatus: 'none' | 'ok' | 'degraded' | 'danger' | 'stale'
  firstInst: DeploymentInstance
}

export function buildHostServiceCard(params: {
  hostId: string
  service: BusinessService
  hostInstances: DeploymentInstance[]
  project?: Project
  linkedEndpoints: HostnameEndpoint[]
  resolveHostName: (hostId: string) => string
}): HostServiceCardModel {
  const { hostId, service, hostInstances, project, linkedEndpoints, resolveHostName } = params
  const allHostIds = Array.from(new Set(service.instances.map((i) => i.hostId)))
  const uniqueHostCount = allHostIds.length
  const otherHostNames = allHostIds
    .filter((id) => id !== hostId)
    .map((id) => resolveHostName(id))

  const runtimeCategory = getHostRuntimeCategory(hostInstances)
  const runtimePill = getHostRuntimePill(hostInstances)

  const projectTag =
    project?.name &&
    project.name.trim() !== service.name.trim() &&
    project.name.trim() !== '独立容器服务'
      ? project.name.trim()
      : ''

  const runningCnt = hostInstances.filter((i) => i.status === 'running').length
  const abnormalCnt = hostInstances.filter((i) => i.status !== 'running').length

  const ports = Array.from(
    new Set(hostInstances.map((i) => i.port).filter((p) => typeof p === 'number' && p > 0)),
  ).sort((a, b) => a - b)

  const entryHost = linkedEndpoints[0]?.fqdn || extractHostname(service.entryCheck.url)
  const entryProbed =
    service.entryCheck.httpCode !== null || service.entryCheck.status !== 'unknown'

  const workdir =
    hostInstances.find((i) => i.providerMeta?.composeWorkdir)?.providerMeta?.composeWorkdir ||
    hostInstances.find((i) => i.providerMeta?.path)?.providerMeta?.path ||
    ''

  const firstInst = hostInstances[0]!
  const poolStats = hostInstances.length === 1 ? getReplicaPoolStats(firstInst) : null

  let statusDotClass = 'bg-status-ok'
  let statusText = '全部运行'
  let cardStatus: HostServiceCardModel['cardStatus'] = 'none'

  if (service.entryCheck.status === 'fail' || runningCnt === 0) {
    if (hostInstances.every((i) => i.status === 'unknown')) {
      statusDotClass = 'bg-status-stale'
      statusText = '状态未知'
      cardStatus = 'stale'
    } else {
      statusDotClass = 'bg-status-danger'
      statusText = runningCnt === 0 ? '已停止' : '入口异常'
      cardStatus = 'danger'
    }
  } else if (abnormalCnt > 0 || service.entryCheck.status === 'warn') {
    statusDotClass = 'bg-status-warn'
    statusText = abnormalCnt > 0 ? '部分降级' : '入口告警'
    cardStatus = 'degraded'
  } else if (poolStats && poolStats.poolRunning < poolStats.poolSize) {
    statusDotClass = 'bg-status-warn'
    statusText = '部分降级'
    cardStatus = 'degraded'
  }

  return {
    key: `${hostId}::${service.id}`,
    hostId,
    service,
    project,
    hostInstances,
    uniqueHostCount,
    otherHostNames,
    runtimeCategory,
    runtimePill,
    projectTag,
    abnormalCount: abnormalCnt,
    ports,
    entryHost,
    entryProbed,
    entryHttpCode: service.entryCheck.httpCode,
    entryStatus: service.entryCheck.status,
    workdir,
    poolStats,
    statusDotClass,
    statusText,
    cardStatus,
    firstInst,
  }
}

export function sortHostServiceCards(cards: HostServiceCardModel[]): HostServiceCardModel[] {
  const rank: Record<ServiceRuntimeCategory, number> = {
    compose: 0,
    bt: 1,
    standalone_pool: 2,
    systemd: 3,
  }
  return [...cards].sort((a, b) => {
    const abDiff = (a.abnormalCount > 0 ? 0 : 1) - (b.abnormalCount > 0 ? 0 : 1)
    if (abDiff !== 0) return abDiff
    const rDiff = rank[a.runtimeCategory] - rank[b.runtimeCategory]
    if (rDiff !== 0) return rDiff
    return a.service.name.localeCompare(b.service.name, undefined, {
      numeric: true,
      sensitivity: 'base',
    })
  })
}

export function isServiceCardAttention(card: HostServiceCardModel): boolean {
  return (
    card.abnormalCount > 0 ||
    card.service.entryCheck.status === 'fail' ||
    card.service.entryCheck.status === 'warn' ||
    (card.poolStats !== null && card.poolStats.poolRunning < card.poolStats.poolSize)
  )
}

export function matchesServiceCardFilter(
  card: HostServiceCardModel,
  opts: {
    keyword: string
    runtime: 'all' | ServiceRuntimeCategory
    status?: 'all' | 'attention' | 'healthy'
    host?: ServerNode
  },
): boolean {
  if (opts.runtime !== 'all' && card.runtimeCategory !== opts.runtime) {
    return false
  }
  if (opts.status && opts.status !== 'all') {
    const attn = isServiceCardAttention(card)
    if (opts.status === 'attention' && !attn) return false
    if (opts.status === 'healthy' && attn) return false
  }
  const kw = opts.keyword.trim().toLowerCase()
  if (kw) {
    const instHaystack = card.hostInstances
      .map(
        (i) =>
          `${i.targetObjectId} ${i.processName} ${i.version} ${i.port > 0 ? i.port : ''} ${i.runtimeType} ${getRuntimeProviderMeta(i).label} ${i.providerMeta?.composeWorkdir ?? ''} ${i.providerMeta?.path ?? ''}`,
      )
      .join(' ')
    const haystack = `${card.service.name} ${card.service.id} ${card.project?.name ?? ''} ${card.entryHost} ${card.service.entryCheck.url} ${card.workdir} ${opts.host?.name ?? ''} ${opts.host?.ip ?? ''} ${instHaystack}`.toLowerCase()
    if (!haystack.includes(kw)) return false
  }
  return true
}
