import type { InkBadgeStatus, InkCardStatus } from '@/components/looseleaf'
import type { BadgeVariant } from '@/components/ui'
import type {
  DNSProviderKind,
  EndpointDnsStatus,
  HostnameEndpoint,
  RegisteredDomain,
} from '@/types/domain'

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

export function isManagedDnsProvider(provider?: DNSProviderKind | string | null): provider is DNSProviderKind {
  return (
    provider === 'cloudflare' ||
    provider === 'aliyun' ||
    provider === 'tencentcloud' ||
    provider === 'dnspod'
  )
}

export function getDnsProviderLabel(provider?: DNSProviderKind | string | null): string {
  if (provider === 'cloudflare') return 'Cloudflare'
  if (provider === 'aliyun') return '阿里云'
  if (provider === 'tencentcloud') return '腾讯云 DNS'
  if (provider === 'dnspod') return 'DNSPod'
  return ''
}

export function getDnsProviderShortLabel(provider?: DNSProviderKind | string | null): string {
  if (provider === 'cloudflare') return 'CF'
  if (provider === 'aliyun') return '阿里云'
  if (provider === 'tencentcloud') return '腾讯云'
  if (provider === 'dnspod') return 'DNSPod'
  return ''
}

export function getDnsProviderBadgeClass(dom: Pick<RegisteredDomain, 'provider'>): string {
  if (dom.provider === 'cloudflare') {
    return 'border-[var(--ds-amber-400)] bg-[var(--ds-amber-100)] text-[var(--ds-amber-900)]'
  }
  if (dom.provider === 'aliyun') {
    return 'border-[var(--ds-green-400)] bg-[var(--ds-green-100)] text-[var(--ds-green-900)]'
  }
  if (dom.provider === 'tencentcloud') {
    return 'border-[var(--ds-blue-400)] bg-[var(--ds-blue-100)] text-[var(--ds-blue-900)]'
  }
  if (dom.provider === 'dnspod') {
    return 'border-[var(--ds-teal-400)] bg-[var(--ds-teal-100)] text-[var(--ds-teal-900)]'
  }
  return 'border-border bg-[var(--ds-gray-100)] text-ink-muted'
}

export function getDnsRecordTypeClass(type?: string | null): string {
  const upper = (type ?? '').trim().toUpperCase()
  switch (upper) {
    case 'A':
      return 'border-[var(--ds-blue-400)] bg-[var(--ds-blue-100)] text-[var(--ds-blue-900)]'
    case 'AAAA':
      return 'border-[var(--ds-purple-400)] bg-[var(--ds-purple-100)] text-[var(--ds-purple-900)]'
    case 'CNAME':
      return 'border-[var(--ds-teal-400)] bg-[var(--ds-teal-100)] text-[var(--ds-teal-900)]'
    case 'MX':
      return 'border-[var(--ds-pink-400)] bg-[var(--ds-pink-100)] text-[var(--ds-pink-900)]'
    case 'NS':
      return 'border-[var(--ds-amber-400)] bg-[var(--ds-amber-100)] text-[var(--ds-amber-900)]'
    default:
      return 'border-border bg-[var(--ds-gray-100)] text-ink-2'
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
  if (
    normalized.some(
      (ns) =>
        ns.endsWith('.dnspod.net') ||
        ns.endsWith('.dnspod.com') ||
        ns.endsWith('.dnsv1.com') ||
        ns.endsWith('.dnsv2.com') ||
        ns.endsWith('.dnsv3.com') ||
        ns.endsWith('.dnsv4.com') ||
        ns.endsWith('.dnsv5.com') ||
        ns.endsWith('.tdnsv1.com') ||
        ns.endsWith('.tdnsv2.com') ||
        ns.endsWith('.tdnsv3.com') ||
        ns.endsWith('.tdnsv4.com') ||
        ns.endsWith('.tdnsv5.com') ||
        ns.endsWith('.tencentyun.com'),
    )
  ) {
    return { key: 'dnspod', label: '腾讯云 / DNSPod' }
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
  if (dom.provider === 'tencentcloud') {
    return {
      managed: true,
      badge: '腾讯云 DNS',
      tone: dom.syncError ? 'warn' : 'ok',
      hint: '',
      vendor: vendor ?? { key: 'dnspod', label: '腾讯云 / DNSPod' },
    }
  }
  if (dom.provider === 'dnspod') {
    return {
      managed: true,
      badge: 'DNSPod',
      tone: dom.syncError ? 'warn' : 'ok',
      hint: '',
      vendor: vendor ?? { key: 'dnspod', label: 'DNSPod' },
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

export interface EndpointDnsStatusMeta {
  status: EndpointDnsStatus
  badgeLabel: string
  inlineLabel: string
  detailLabel: string
  badgeVariant: BadgeVariant
  cardStatus: InkCardStatus
  toneClass: string
  valueClass: string
  dnsReachable: boolean
  isIssue: boolean
  expectedLabel: string
  observedLabel: string
  expectedHint?: string
  alertBanner?: {
    tone: 'warn' | 'danger'
    text: string
  }
}

function isValidIpv4Literal(s: string): boolean {
  const v4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(s)
  if (!v4) return false
  return (
    Number(v4[1]) <= 255 &&
    Number(v4[2]) <= 255 &&
    Number(v4[3]) <= 255 &&
    Number(v4[4]) <= 255
  )
}

function isPrivateOrNonPublicIp(raw: string): boolean {
  const s = raw.trim().toLowerCase()
  if (!s) return false
  const v4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(s)
  if (v4) {
    const a = Number(v4[1])
    const b = Number(v4[2])
    const c = Number(v4[3])
    const d = Number(v4[4])
    if (a > 255 || b > 255 || c > 255 || d > 255) return false
    if (a === 10 || a === 127 || a === 0) return true
    if (a === 172 && b >= 16 && b <= 31) return true
    if (a === 192 && b === 168) return true
    if (a === 169 && b === 254) return true
    if (a === 100 && b >= 64 && b <= 127) return true
    return false
  }
  if (s === '::1' || s === '::' || s.startsWith('fc') || s.startsWith('fd') || s.startsWith('fe80:')) {
    return true
  }
  return false
}

/** 识别 Docker / 本机 / 局域网非公网主机名别名（与后端 dns_eval.go 保持一致） */
export function isNonPublicHostname(raw: string): boolean {
  const h = raw.trim().toLowerCase().replace(/\.+$/, '')
  if (!h) return false
  if (isValidIpv4Literal(h) || h.includes(':')) return false
  if (h === 'localhost' || !h.includes('.')) return true
  const nonPublicSuffixes = [
    '.localhost',
    '.internal',
    '.local',
    '.lan',
    '.home.arpa',
    '.localdomain',
  ]
  return nonPublicSuffixes.some((suffix) => h.endsWith(suffix))
}

export function isPrivateExpectedTarget(expected?: string | null): boolean {
  if (!expected) return false
  const parts = expected
    .split(',')
    .map((p) => p.trim())
    .filter(Boolean)
  return (
    parts.length > 0 &&
    parts.every((p) => isPrivateOrNonPublicIp(p) || isNonPublicHostname(p))
  )
}

export function resolveEndpointDnsStatus(ep: HostnameEndpoint): EndpointDnsStatus {
  if (ep.dnsStatus) return ep.dnsStatus
  const obs = ep.observedValue?.trim() ?? ''
  if (!obs) {
    return ep.observedAt?.trim() ? 'unresolved' : 'unknown'
  }
  if (ep.proxied) {
    return ep.dnsMatch ? 'proxied' : 'origin_exposed'
  }
  if (!ep.expectedValue?.trim() || isPrivateExpectedTarget(ep.expectedValue)) {
    return 'unverified'
  }
  return ep.dnsMatch ? 'matched' : 'mismatch'
}

export function getEndpointDnsStatusMeta(ep: HostnameEndpoint): EndpointDnsStatusMeta {
  const status = resolveEndpointDnsStatus(ep)
  const expectedIsPrivate = isPrivateExpectedTarget(ep.expectedValue)
  const expectedHasNonPublicHost = (ep.expectedValue ?? '')
    .split(',')
    .map((p) => p.trim())
    .filter(Boolean)
    .some((p) => isNonPublicHostname(p))
  const expectedLabel = ep.proxied ? '源站期望值（已开启代理）' : '期望值'
  const observedLabel = ep.proxied ? '当前解析（代理边缘）' : '当前解析'

  switch (status) {
    case 'proxied':
      return {
        status,
        badgeLabel: 'CDN 代理',
        inlineLabel: 'CDN 代理',
        detailLabel: '代理已生效',
        badgeVariant: 'ok',
        cardStatus: 'ok',
        toneClass: 'text-status-ok',
        valueClass: 'text-status-ok',
        dnsReachable: true,
        isIssue: false,
        expectedLabel,
        observedLabel,
        expectedHint: '已开启代理，公网返回边缘节点 IP 属正常现象',
      }
    case 'matched':
      return {
        status,
        badgeLabel: 'DNS 一致',
        inlineLabel: 'DNS 一致',
        detailLabel: '解析一致',
        badgeVariant: 'ok',
        cardStatus: 'ok',
        toneClass: 'text-status-ok',
        valueClass: 'text-status-ok',
        dnsReachable: true,
        isIssue: false,
        expectedLabel,
        observedLabel,
      }
    case 'unverified': {
      let expectedHint = '未配置公网期望值，仅检测可达性'
      if (expectedIsPrivate) {
        expectedHint = expectedHasNonPublicHost
          ? '非公网内网主机名，不参与公网 DNS 偏差校验'
          : '宿主机内网 IP，不参与公网 DNS 偏差校验'
      } else if (ep.recordType === 'CNAME' && ep.expectedValue?.trim()) {
        expectedHint = '当前解析为 IP，点击「立即探测」可执行 CNAME 校验'
      }
      return {
        status,
        badgeLabel: '已解析',
        inlineLabel: 'DNS 已解析',
        detailLabel: '已解析（未校验期望）',
        badgeVariant: 'outline',
        cardStatus: 'none',
        toneClass: 'text-ink-2',
        valueClass: 'text-ink',
        dnsReachable: true,
        isIssue: false,
        expectedLabel,
        observedLabel,
        expectedHint,
      }
    }
    case 'origin_exposed':
      return {
        status,
        badgeLabel: '源站直连',
        inlineLabel: '代理未生效',
        detailLabel: '代理未生效（直连源站）',
        badgeVariant: 'warn',
        cardStatus: 'warn',
        toneClass: 'text-status-warn',
        valueClass: 'text-status-warn',
        dnsReachable: false,
        isIssue: true,
        expectedLabel,
        observedLabel,
        expectedHint: '已开启代理，但公网直接解析到了源站 IP',
        alertBanner: {
          tone: 'warn',
          text: '已开启代理，但公网仍直接解析到源站 IP，请检查 DNS 缓存或 NS 托管状态',
        },
      }
    case 'unresolved':
      return {
        status,
        badgeLabel: '未解析',
        inlineLabel: 'DNS 未解析',
        detailLabel: '未解析到记录',
        badgeVariant: 'danger',
        cardStatus: 'danger',
        toneClass: 'text-status-danger',
        valueClass: 'text-status-danger',
        dnsReachable: false,
        isIssue: true,
        expectedLabel,
        observedLabel,
        expectedHint: expectedIsPrivate
          ? expectedHasNonPublicHost
            ? '非公网内网主机名，尚未同步公网解析记录'
            : '宿主机内网 IP，尚未同步公网解析记录'
          : undefined,
        alertBanner: {
          tone: 'danger',
          text: '未解析到公网 DNS 记录，域名可能尚未配置解析或记录已删除',
        },
      }
    case 'unknown':
      return {
        status,
        badgeLabel: '未探测',
        inlineLabel: 'DNS 未探测',
        detailLabel: '尚未探测',
        badgeVariant: 'muted',
        cardStatus: 'none',
        toneClass: 'text-ink-muted',
        valueClass: 'text-ink-faint',
        dnsReachable: false,
        isIssue: false,
        expectedLabel,
        observedLabel,
        expectedHint: expectedIsPrivate
          ? expectedHasNonPublicHost
            ? '非公网内网主机名，不参与公网 DNS 偏差校验'
            : '宿主机内网 IP，不参与公网 DNS 偏差校验'
          : undefined,
      }
    case 'mismatch':
    default:
      return {
        status: 'mismatch',
        badgeLabel: 'DNS 偏差',
        inlineLabel: 'DNS 偏差',
        detailLabel: '解析不符',
        badgeVariant: 'danger',
        cardStatus: 'danger',
        toneClass: 'text-status-danger',
        valueClass: 'text-status-danger',
        dnsReachable: false,
        isIssue: true,
        expectedLabel,
        observedLabel,
        alertBanner: {
          tone: 'warn',
          text: '公网 DNS 解析值与期望值不一致',
        },
      }
  }
}

/** 识别需要用户关注的站点（覆盖 ops.ts failingEndpoints 全部异常/告警项 + TLS 异常/临期） */
export function isEndpointAttention(ep: HostnameEndpoint): boolean {
  return (
    ep.endpointHealth === 'error' ||
    ep.endpointHealth === 'degraded' ||
    ep.tlsStatus === 'expiring' ||
    ep.tlsStatus === 'error' ||
    (ep.tlsDaysLeft !== null && Number.isFinite(ep.tlsDaysLeft) && ep.tlsDaysLeft < 0)
  )
}

export interface EndpointAlertReason {
  text: string
  tone: 'danger' | 'warn' | 'muted' | 'ok'
  isAlert: boolean
  extraCount?: number
  allReasons?: string[]
}

function formatDiagnosticNoteSummary(note?: string | null): string {
  const trimmed = (note ?? '').trim().replace(/[。；;]+$/, '')
  if (!trimmed) return ''
  if (/Nginx.*已停用|站点.*停用/.test(trimmed)) return '宿主机 Nginx 站点已停用'
  if (/Nginx.*异常/.test(trimmed)) return '宿主机 Nginx 站点异常'
  return trimmed.length > 30 ? `${trimmed.slice(0, 30)}…` : trimmed
}

/** 返回告警卡首行可直接展示的具体原因（不含原始 IP 列表） */
export function getEndpointAlertReason(ep: HostnameEndpoint): EndpointAlertReason {
  const dnsMeta = getEndpointDnsStatusMeta(ep)
  const effectiveDnsStatus = dnsMeta.status
  const issues: Array<{ text: string; tone: 'danger' | 'warn' }> = []

  if (ep.httpStatus !== null && ep.httpStatus >= 500) {
    issues.push({ text: `源站返回 HTTP ${ep.httpStatus}`, tone: 'danger' })
  }

  if (
    ep.endpointHealth === 'error' &&
    ep.httpStatus === null &&
    effectiveDnsStatus !== 'unresolved'
  ) {
    issues.push({ text: 'HTTP 探测不可达 / 超时', tone: 'danger' })
  }

  if (effectiveDnsStatus === 'unresolved') {
    issues.push({ text: '公网 DNS 未解析', tone: 'danger' })
  } else if (effectiveDnsStatus === 'origin_exposed') {
    issues.push({ text: 'CDN 代理未生效，直连源站', tone: 'warn' })
  } else if (effectiveDnsStatus === 'mismatch') {
    issues.push({ text: '公网 DNS 解析与期望值不符', tone: 'warn' })
  }

  if (
    ep.tlsStatus === 'error' ||
    (ep.tlsDaysLeft !== null && Number.isFinite(ep.tlsDaysLeft) && ep.tlsDaysLeft < 0)
  ) {
    issues.push({ text: 'TLS 证书已过期或异常', tone: 'danger' })
  } else if (ep.tlsStatus === 'expiring') {
    const daysText =
      ep.tlsDaysLeft !== null && Number.isFinite(ep.tlsDaysLeft)
        ? `TLS 证书剩余 ${formatTlsDaysLeft(ep.tlsDaysLeft)}`
        : 'TLS 证书临近过期'
    issues.push({ text: daysText, tone: 'warn' })
  }

  if (ep.httpStatus !== null && ep.httpStatus >= 400 && ep.httpStatus < 500) {
    issues.push({ text: `站点返回 HTTP ${ep.httpStatus}`, tone: 'warn' })
  }

  if (issues.length > 0) {
    const primary = issues[0]!
    return {
      text: primary.text,
      tone: primary.tone,
      isAlert: true,
      extraCount: issues.length > 1 ? issues.length - 1 : undefined,
      allReasons: issues.map((item) => item.text),
    }
  }

  if (ep.endpointHealth === 'error' || ep.endpointHealth === 'degraded') {
    const noteSummary = formatDiagnosticNoteSummary(ep.diagnosticNote)
    const fallbackText =
      noteSummary || (ep.endpointHealth === 'error' ? '站点健康探测异常' : '站点存在告警项')
    return {
      text: fallbackText,
      tone: ep.endpointHealth === 'error' ? 'danger' : 'warn',
      isAlert: true,
      allReasons: [fallbackText],
    }
  }

  if (ep.endpointHealth === 'unknown') {
    return {
      text: '尚未完成公网探测',
      tone: 'muted',
      isAlert: false,
    }
  }

  const tlsSummary =
    ep.tlsStatus === 'none' && ep.tlsDaysLeft === null
      ? '无 TLS'
      : `TLS ${formatTlsDaysLeft(ep.tlsDaysLeft)}`
  return {
    text: `${dnsMeta.badgeLabel} · ${formatHttpSummary(ep)} · ${tlsSummary}`,
    tone: 'ok',
    isAlert: false,
  }
}

/** 站点卡片排序权重：异常 (0) -> 告警/TLS/DNS 异常 (1) -> 未探测 (2) -> 正常 (3) */
export function getEndpointSortPriority(ep: HostnameEndpoint): number {
  const dnsMeta = getEndpointDnsStatusMeta(ep)
  if (ep.endpointHealth === 'error') return 0
  if (
    ep.endpointHealth === 'degraded' ||
    ep.tlsStatus === 'error' ||
    ep.tlsStatus === 'expiring' ||
    (ep.tlsDaysLeft !== null && Number.isFinite(ep.tlsDaysLeft) && ep.tlsDaysLeft < 0) ||
    dnsMeta.isIssue
  ) {
    return 1
  }
  if (ep.endpointHealth === 'unknown') return 2
  return 3
}

/** 识别「DNS 解析可达（含代理）但源站异常（如 502）」 */
export function isDnsOkButSiteError(ep: HostnameEndpoint): boolean {
  return (
    getEndpointDnsStatusMeta(ep).dnsReachable &&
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
