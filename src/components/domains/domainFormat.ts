import type { InkBadgeStatus, InkCardStatus } from '@/components/looseleaf'
import type { HostnameEndpoint, RegisteredDomain } from '@/types/domain'

export const PENDING_REGISTRAR_HINT = '待接入域名商插件（后续支持阿里云 / Cloudflare）'

/** 判断注册域是否已从域名商同步真实到期时间；空值绝不视为 0 天临期 */
export function hasKnownDomainExpiry(dom: RegisteredDomain): boolean {
  return Boolean(
    dom.expiresAt &&
      dom.expiresAt.trim().length > 0 &&
      typeof dom.daysUntilExpiry === 'number' &&
      Number.isFinite(dom.daysUntilExpiry),
  )
}

export function isDomainExpiringSoon(dom: RegisteredDomain): boolean {
  if (!hasKnownDomainExpiry(dom)) return false
  return dom.status === 'expiring_soon' || dom.daysUntilExpiry <= 30
}

export function formatTlsDaysLeft(days: number | null): string {
  if (days === null || !Number.isFinite(days)) return '缺测'
  if (days < 0) return '已过期'
  if (days >= 3650) {
    const years = (days / 365).toFixed(1).replace(/\.0$/, '')
    return `约 ${years} 年`
  }
  if (days >= 730) {
    const years = (days / 365).toFixed(1).replace(/\.0$/, '')
    return `约 ${years} 年`
  }
  return `${days} 天`
}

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
      return { label: '未探测', badgeStatus: 'muted', cardStatus: 'none' }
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
  if (!hasKnownDomainExpiry(dom)) {
    return {
      label: '自动发现 · 待接域名商',
      badgeStatus: 'muted',
      cardStatus: 'none',
    }
  }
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

/** 识别「DNS 指向正确但服务层站点异常（如 502）」典型错层场景；未探测状态不算故障 */
export function isDnsOkButSiteError(ep: HostnameEndpoint): boolean {
  return (
    ep.dnsMatch &&
    (ep.endpointHealth === 'error' ||
      (ep.httpStatus !== null && ep.httpStatus >= 500))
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
  if (ep.httpStatus === null) {
    return ep.endpointHealth === 'error' ? 'HTTP 超时 / 缺测' : '未探测'
  }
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
