import type { InkBadgeStatus, InkCardStatus } from '@/components/looseleaf'
import type { HostnameEndpoint, RegisteredDomain } from '@/types/domain'

export function getEndpointHealthMeta(health: HostnameEndpoint['endpointHealth']): {
  label: string
  badgeStatus: InkBadgeStatus
  cardStatus: InkCardStatus
} {
  switch (health) {
    case 'ok':
      return { label: '入口正常', badgeStatus: 'ok', cardStatus: 'ok' }
    case 'degraded':
      return { label: '入口告警', badgeStatus: 'warn', cardStatus: 'degraded' }
    case 'error':
      return { label: '站点异常', badgeStatus: 'danger', cardStatus: 'danger' }
    default:
      return { label: '探测超时', badgeStatus: 'unknown', cardStatus: 'stale' }
  }
}

export function getTlsStatusMeta(status: HostnameEndpoint['tlsStatus']): {
  label: string
  badgeStatus: InkBadgeStatus
} {
  switch (status) {
    case 'valid':
      return { label: '证书有效', badgeStatus: 'ok' }
    case 'expiring':
      return { label: '即将到期', badgeStatus: 'warn' }
    case 'error':
      return { label: '证书异常', badgeStatus: 'danger' }
    default:
      return { label: '无 TLS', badgeStatus: 'muted' }
  }
}

export function getRegisteredDomainMeta(dom: RegisteredDomain): {
  label: string
  badgeStatus: InkBadgeStatus
  cardStatus: InkCardStatus
} {
  if (dom.status === 'expiring_soon' || dom.daysUntilExpiry <= 30) {
    return {
      label: dom.autoRenew ? '临近到期' : '临期 · 需手动续费',
      badgeStatus: 'danger',
      cardStatus: 'danger',
    }
  }
  if (dom.status === 'manual_renew' || !dom.autoRenew) {
    return {
      label: '手动续费',
      badgeStatus: 'warn',
      cardStatus: 'warn',
    }
  }
  return {
    label: '正常托管',
    badgeStatus: 'ok',
    cardStatus: 'ok',
  }
}

/** 识别「DNS 指向正确但服务层站点异常（如 502）」典型错层场景 */
export function isDnsOkButSiteError(ep: HostnameEndpoint): boolean {
  return (
    ep.dnsMatch &&
    (ep.endpointHealth === 'error' ||
      (ep.httpStatus !== null && ep.httpStatus >= 500) ||
      ep.httpStatus === null)
  )
}

/** 识别近期 DNS 切流/观察期单点生效入口（如 eu.edgecraft.dev） */
export function isCutoverPropagationWatch(ep: HostnameEndpoint): boolean {
  return (
    ep.dnsMatch &&
    ep.endpointHealth === 'ok' &&
    /切流|切换|扩散|TTL|全网/.test(`${ep.singlePointDisclaimer} ${ep.diagnosticNote ?? ''}`)
  )
}

export function formatHttpSummary(ep: HostnameEndpoint): string {
  if (ep.httpStatus === null) return 'HTTP 超时 / 缺测'
  const latency = ep.httpLatencyMs !== null ? ` · ${ep.httpLatencyMs}ms` : ''
  return `HTTP ${ep.httpStatus}${latency}`
}

export function formatObservedTime(iso?: string | null): string {
  if (!iso) return '缺测'
  if (iso.length >= 19 && iso.includes('T')) {
    return `${iso.slice(5, 10)} ${iso.slice(11, 19)}`
  }
  return iso
}
