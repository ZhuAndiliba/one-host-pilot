import type { InkBadgeStatus, InkCardStatus } from '@/components/looseleaf'
import type { DNSProviderKind, HostnameEndpoint, RegisteredDomain } from '@/types/domain'

export const PENDING_REGISTRAR_HINT = '到期日未同步'

export interface DnsVendorInfo {
  key: 'cloudflare' | 'aliyun' | 'dnspod' | 'route53' | 'external'
  label: string
}

export interface DomainDnsStatus {
  managed: boolean
  badge: string
  tone: 'ok' | 'muted' | 'warn'
  hint: string
  vendor: DnsVendorInfo | null
}

export function getDnsProviderLabel(provider?: DNSProviderKind | string | null): string {
  if (provider === 'cloudflare') return 'Cloudflare'
  if (provider === 'aliyun') return '阿里云'
  return ''
}

export function getDnsProviderBadgeClass(dom: RegisteredDomain): string {
  if (dom.provider === 'cloudflare') {
    return 'border-orange-200/90 bg-orange-50 text-orange-700 dark:border-orange-800/70 dark:bg-orange-950/55 dark:text-orange-300'
  }
  if (dom.provider === 'aliyun') {
    return 'border-emerald-200/90 bg-emerald-50 text-emerald-700 dark:border-emerald-800/70 dark:bg-emerald-950/55 dark:text-emerald-300'
  }
  return 'border-border/80 bg-muted/60 text-ink-muted'
}

export function getDnsRecordTypeClass(type?: string | null): string {
  const upper = (type ?? '').trim().toUpperCase()
  switch (upper) {
    case 'A':
      return 'border-blue-200/90 bg-blue-50 text-blue-700 dark:border-blue-800/70 dark:bg-blue-950/55 dark:text-blue-300'
    case 'AAAA':
      return 'border-indigo-200/90 bg-indigo-50 text-indigo-700 dark:border-indigo-800/70 dark:bg-indigo-950/55 dark:text-indigo-300'
    case 'CNAME':
      return 'border-teal-200/90 bg-teal-50 text-teal-700 dark:border-teal-800/70 dark:bg-teal-950/55 dark:text-teal-300'
    case 'MX':
      return 'border-violet-200/90 bg-violet-50 text-violet-700 dark:border-violet-800/70 dark:bg-violet-950/55 dark:text-violet-300'
    case 'NS':
      return 'border-amber-200/90 bg-amber-50 text-amber-700 dark:border-amber-800/70 dark:bg-amber-950/55 dark:text-amber-300'
    default:
      return 'border-slate-200/90 bg-slate-100 text-slate-700 dark:border-slate-700/70 dark:bg-slate-800/70 dark:text-slate-300'
  }
}

export function detectDnsVendorFromNS(nameservers?: string[] | null): DnsVendorInfo | null {
  if (!Array.isArray(nameservers) || nameservers.length === 0) return null
  const normalized = nameservers
    .map((ns) => ns.trim().toLowerCase().replace(/\.$/, ''))
    .filter(Boolean)
  if (normalized.length === 0) return null

  if (normalized.some((ns) => ns.endsWith('.ns.cloudflare.com') || ns.endsWith('.cloudflare.com'))) {
    return { key: 'cloudflare', label: 'Cloudflare' }
  }
  if (
    normalized.some(
      (ns) =>
        ns.endsWith('.hichina.com') ||
        ns.endsWith('.alidns.com') ||
        ns.endsWith('.alibabadns.com'),
    )
  ) {
    return { key: 'aliyun', label: '阿里云' }
  }
  if (normalized.some((ns) => ns.endsWith('.dnspod.net') || ns.endsWith('.dnspod.com'))) {
    return { key: 'dnspod', label: 'DNSPod' }
  }
  if (normalized.some((ns) => ns.includes('.awsdns-'))) {
    return { key: 'route53', label: 'Route 53' }
  }
  return { key: 'external', label: '其他 DNS' }
}

export function isAliyunRegistrar(registrar?: string | null): boolean {
  if (!registrar) return false
  return /阿里云|万网|aliyun|hichina/i.test(registrar)
}

export function cleanRegistrarDisplay(registrar?: string | null): string {
  if (!registrar) return ''
  const trimmed = registrar.trim()
  if (!trimmed || /^待接入/.test(trimmed) || trimmed === '未接入') return ''
  return trimmed
}

export function cleanOwnerNote(note?: string | null): string {
  if (!note) return ''
  const trimmed = note.trim()
  if (!trimmed || /^由主宿主机 Nginx 站点自动发现/.test(trimmed)) return ''
  return trimmed
}

export function getDomainDnsStatus(dom: RegisteredDomain): DomainDnsStatus {
  const vendor = detectDnsVendorFromNS(dom.nameservers)
  if (dom.provider === 'aliyun') {
    return {
      managed: true,
      badge: '阿里云 DNS',
      tone: dom.syncError ? 'warn' : 'ok',
      hint: '',
      vendor: vendor ?? { key: 'aliyun', label: '阿里云' },
    }
  }
  if (dom.provider === 'cloudflare') {
    return {
      managed: true,
      badge: 'Cloudflare DNS',
      tone: dom.syncError ? 'warn' : 'ok',
      hint: '',
      vendor: vendor ?? { key: 'cloudflare', label: 'Cloudflare' },
    }
  }
  if (vendor) {
    if (isAliyunRegistrar(dom.registrar) && vendor.key !== 'aliyun') {
      return {
        managed: false,
        badge: 'DNS 不在阿里云',
        tone: 'muted',
        hint: `当前 NS 由 ${vendor.label} 托管`,
        vendor,
      }
    }
    return {
      managed: false,
      badge: `NS: ${vendor.label}`,
      tone: 'muted',
      hint: '未接入该 DNS 服务商',
      vendor,
    }
  }
  return {
    managed: false,
    badge: '未接入 DNS',
    tone: 'muted',
    hint: '',
    vendor: null,
  }
}

export function formatDnsTtl(ttl: number, provider?: DNSProviderKind | string | null): string {
  if (!Number.isFinite(ttl) || ttl <= 0) return '—'
  if (provider === 'cloudflare' && ttl === 1) return '自动'
  return `${ttl}s`
}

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
      return { label: '正常', badgeStatus: 'ok', cardStatus: 'ok' }
    case 'degraded':
      return { label: '告警', badgeStatus: 'warn', cardStatus: 'degraded' }
    case 'error':
      return { label: '异常', badgeStatus: 'danger', cardStatus: 'danger' }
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
      return { label: '有效', badgeStatus: 'ok' }
    case 'expiring':
      return { label: '临期', badgeStatus: 'warn' }
    case 'error':
      return { label: '异常', badgeStatus: 'danger' }
    default:
      return { label: '无 TLS', badgeStatus: 'muted' }
  }
}

export function getRegisteredDomainMeta(dom: RegisteredDomain): {
  label: string
  badgeStatus: InkBadgeStatus
  cardStatus: InkCardStatus
} {
  const dnsStatus = getDomainDnsStatus(dom)
  if (isDomainExpiringSoon(dom)) {
    return {
      label: dom.autoRenew ? '临近到期' : '临期 · 手动续费',
      badgeStatus: 'danger',
      cardStatus: 'danger',
    }
  }
  if (dom.syncError) {
    return {
      label: '同步告警',
      badgeStatus: 'warn',
      cardStatus: 'warn',
    }
  }
  if (dnsStatus.managed) {
    return {
      label: dnsStatus.badge,
      badgeStatus: 'ok',
      cardStatus: 'ok',
    }
  }
  return {
    label: dnsStatus.badge,
    badgeStatus: 'muted',
    cardStatus: 'none',
  }
}

/** 识别「DNS 指向正确但源站异常（如 502）」 */
export function isDnsOkButSiteError(ep: HostnameEndpoint): boolean {
  return (
    ep.dnsMatch &&
    (ep.endpointHealth === 'error' ||
      (ep.httpStatus !== null && ep.httpStatus >= 500))
  )
}

export function formatHttpSummary(ep: HostnameEndpoint): string {
  if (ep.httpStatus === null) {
    return ep.endpointHealth === 'error' ? 'HTTP 超时' : '未探测'
  }
  const latency = ep.httpLatencyMs !== null ? ` · ${ep.httpLatencyMs}ms` : ''
  return `HTTP ${ep.httpStatus}${latency}`
}

function pad2(n: number): string {
  return String(n).padStart(2, '0')
}

/** 将时间戳格式化为浏览器本地 MM-DD HH:mm:ss（绝不截取原始 UTC） */
export function formatObservedTime(iso?: string | null): string {
  if (!iso) return '缺测'
  const parsed = new Date(iso)
  if (!Number.isNaN(parsed.getTime())) {
    return `${pad2(parsed.getMonth() + 1)}-${pad2(parsed.getDate())} ${pad2(parsed.getHours())}:${pad2(parsed.getMinutes())}:${pad2(parsed.getSeconds())}`
  }
  return iso
}
