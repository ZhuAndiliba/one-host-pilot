import type { InkBadgeStatus, InkCardStatus } from '@/components/looseleaf'
import type {
  BusinessService,
  DeploymentInstance,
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

export function getEntryCheckMeta(status: ServiceEntryCheck['status']): {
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
    default:
      return { label: '探测超时', badgeStatus: 'unknown' }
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
      return { label: '已退出', badgeStatus: 'danger', dotClass: 'bg-status-danger' }
    case 'failed':
      return { label: '已失败', badgeStatus: 'danger', dotClass: 'bg-status-danger' }
    case 'restarting':
      return { label: '重启循环', badgeStatus: 'warn', dotClass: 'bg-status-warn' }
    default:
      return { label: '未知/旧样本', badgeStatus: 'stale', dotClass: 'bg-status-stale' }
  }
}

export function getServiceCardStatus(service: BusinessService): InkCardStatus {
  if (service.entryCheck.status === 'fail' || service.runtimeRollupStatus === 'down') {
    return 'danger'
  }
  if (service.runtimeRollupStatus === 'degraded' || service.entryCheck.status === 'warn') {
    return 'degraded'
  }
  if (service.runtimeRollupStatus === 'unknown' || service.entryCheck.status === 'unknown') {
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
    if (check.url.startsWith('tcp://')) {
      return check.latencyMs !== null ? `TCP 连通 · ${check.latencyMs}ms` : 'TCP 探测超时'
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

export function formatIsoTime(iso?: string | null): string {
  if (!iso) return '缺测'
  if (iso.length >= 19 && iso.includes('T')) {
    return `${iso.slice(5, 10)} ${iso.slice(11, 19)}`
  }
  return iso
}
