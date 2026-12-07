import type {
  BtSiteType,
  CertDeployTargetType,
  CertHostReloadAction,
  CertOnePanelDeployMode,
  CertificateDeployTargetDTO,
  HostDetailBundle,
  HostnameEndpoint,
  ManagedCertificateDTO,
  NginxSite,
  RegisteredDomain,
  ServerNode,
} from '@/types/domain'

export interface ManagedCertificateFormPrefill {
  name?: string
  domains?: string[]
  registeredDomainId?: string
  hostnameEndpointId?: string
  defaultDnsAccountId?: string
  sourceLabel?: string
}

export interface CertificateDeployTargetPrefill {
  hostId: string
  hostName?: string
  targetType: CertDeployTargetType
  suggestedName?: string
  sourceDomain?: string
  certPath?: string
  keyPath?: string
  sourceNginxSiteName?: string
  reloadAction?: CertHostReloadAction
  onePanelDeployMode?: CertOnePanelDeployMode
  websiteId?: number
  websiteName?: string
  sslId?: number
  btSiteName?: string
  btSiteType?: BtSiteType
  btSiteId?: number
  btProjectType?: string
}

export type CertificateDriftKind =
  | 'aligned'
  | 'stale_live_cert'
  | 'validity_behind'
  | 'different_live_cert'
  | 'domain_mismatch'
  | 'live_tls_error'
  | 'missing_observation'
  | 'cert_unissued'

export interface CertificateObservationDrift {
  drifted: boolean
  severity: 'ok' | 'warn' | 'danger' | 'muted'
  kind: CertificateDriftKind
  label: string
  detail: string
  daysDiff: number | null
}

export interface ObservedNginxSiteRef {
  hostId: string
  hostName: string
  hostProbeStatus: ServerNode['probeStatus']
  site: NginxSite
  drift: CertificateObservationDrift
}

export interface ObservedEndpointRef {
  endpoint: HostnameEndpoint
  drift: CertificateObservationDrift
}

export function normalizeCertHost(raw: string | undefined | null): string {
  return (raw ?? '').trim().toLowerCase().replace(/\.+$/, '')
}

/**
 * RFC 6125 single-label wildcard + exact match:
 *   pattern "*.example.com" matches "api.example.com" (NOT "example.com" or "a.b.example.com").
 */
export function certPatternCoversHost(pattern: string, hostname: string): boolean {
  const p = normalizeCertHost(pattern)
  const h = normalizeCertHost(hostname)
  if (!p || !h) return false
  if (p === h) return true
  if (p.startsWith('*.')) {
    const base = p.slice(2)
    if (!base || !h.endsWith(`.${base}`)) return false
    const left = h.slice(0, -(base.length + 1))
    return left.length > 0 && !left.includes('.')
  }
  return false
}

export function certCoversHostname(
  cert: Pick<ManagedCertificateDTO, 'domains' | 'certSans'>,
  hostname: string,
): boolean {
  const h = normalizeCertHost(hostname)
  if (!h) return false
  const patterns = cert.certSans.length > 0 ? [...cert.domains, ...cert.certSans] : cert.domains
  return patterns.some((p) => certPatternCoversHost(p, h))
}

function certMatchRank(cert: ManagedCertificateDTO): number {
  let score = 0
  if (cert.hasCertificate) score += 100
  if (cert.status === 'issued') score += 40
  else if (cert.status === 'renew_due') score += 30
  else if (cert.status === 'failed') score += 10
  if (typeof cert.daysLeft === 'number') score += Math.min(Math.max(cert.daysLeft, 0), 90) / 100
  return score
}

export function matchCertificatesForEndpoint(
  certs: ManagedCertificateDTO[],
  endpoint: HostnameEndpoint,
): ManagedCertificateDTO[] {
  const fqdn = normalizeCertHost(endpoint.fqdn)
  const matches = certs.filter(
    (c) => c.hostnameEndpointId === endpoint.id || certCoversHostname(c, fqdn),
  )
  return matches.sort((a, b) => {
    const aDirect = a.hostnameEndpointId === endpoint.id ? 1 : 0
    const bDirect = b.hostnameEndpointId === endpoint.id ? 1 : 0
    if (aDirect !== bDirect) return bDirect - aDirect
    const aExact = a.domains.some((d) => normalizeCertHost(d) === fqdn) ? 1 : 0
    const bExact = b.domains.some((d) => normalizeCertHost(d) === fqdn) ? 1 : 0
    if (aExact !== bExact) return bExact - aExact
    return certMatchRank(b) - certMatchRank(a)
  })
}

export function matchCertificatesForRegisteredDomain(
  certs: ManagedCertificateDTO[],
  domain: RegisteredDomain,
): ManagedCertificateDTO[] {
  const apex = normalizeCertHost(domain.domain)
  const matches = certs.filter((c) => {
    if (c.registeredDomainId === domain.id) return true
    return c.domains.some((d) => {
      const norm = normalizeCertHost(d)
      return norm === apex || norm === `*.${apex}` || norm.endsWith(`.${apex}`)
    })
  })
  return matches.sort((a, b) => {
    const aDirect = a.registeredDomainId === domain.id ? 1 : 0
    const bDirect = b.registeredDomainId === domain.id ? 1 : 0
    if (aDirect !== bDirect) return bDirect - aDirect
    return certMatchRank(b) - certMatchRank(a)
  })
}

export function matchEndpointsForCertificate(
  cert: ManagedCertificateDTO,
  endpoints: HostnameEndpoint[],
): HostnameEndpoint[] {
  return endpoints.filter(
    (ep) => cert.hostnameEndpointId === ep.id || certCoversHostname(cert, ep.fqdn),
  )
}

/**
 * Pure read-only comparison between a control-plane ManagedCertificate and an
 * independent TLS observation (either HostnameEndpoint HTTPS probe or Host Nginx probe).
 * NEVER mutates either input.
 */
export function evaluateCertificateObservationDrift(
  cert: ManagedCertificateDTO,
  observed: {
    daysLeft: number | null | undefined
    tlsStatus?: string | null
    certDomain?: string | null
    expectedHostname?: string | null
  },
): CertificateObservationDrift {
  if (!cert.hasCertificate || cert.daysLeft === null || cert.daysLeft === undefined) {
    return {
      drifted: false,
      severity: 'muted',
      kind: 'cert_unissued',
      label: '托管证书未签发',
      detail: '控制面尚未签发证书，暂不执行有效期漂移对照。',
      daysDiff: null,
    }
  }

  const obsCertDomain = normalizeCertHost(observed.certDomain)
  const obsDays =
    typeof observed.daysLeft === 'number' && Number.isFinite(observed.daysLeft)
      ? observed.daysLeft
      : null
  const obsStatus = (observed.tlsStatus ?? '').trim().toLowerCase()

  // 1. Probe Nginx observed cert CN/SAN domain mismatch against managed certificate coverage.
  if (obsCertDomain) {
    const certPatterns =
      cert.certSans.length > 0 ? [...cert.domains, ...cert.certSans] : cert.domains
    const coveredByCert = certPatterns.some(
      (p) =>
        normalizeCertHost(p) === obsCertDomain ||
        certPatternCoversHost(p, obsCertDomain) ||
        certPatternCoversHost(obsCertDomain, p),
    )
    if (!coveredByCert) {
      return {
        drifted: true,
        severity: 'danger',
        kind: 'domain_mismatch',
        label: '证书主体不匹配',
        detail: `探针只读观测到的证书主体「${obsCertDomain}」不在托管证书覆盖域名范围内，可能仍指向旧证书或路径配置错误。`,
        daysDiff: obsDays !== null ? cert.daysLeft - obsDays : null,
      }
    }
  }

  // 2. Endpoint HTTPS probe reports expired / invalid while control plane holds a valid issued cert.
  if ((obsStatus === 'expired' || obsStatus === 'invalid') && cert.daysLeft > 0) {
    return {
      drifted: true,
      severity: 'danger',
      kind: 'live_tls_error',
      label: '线上证书异常漂移',
      detail: `控制面已签发有效证书（剩 ${cert.daysLeft} 天），但只读 HTTPS 观测仍报告「${obsStatus === 'expired' ? '已过期' : '证书无效'}」。`,
      daysDiff: obsDays !== null ? cert.daysLeft - obsDays : null,
    }
  }

  // 3. Observation missing (respects missing != 0 invariant).
  if (obsDays === null) {
    return {
      drifted: false,
      severity: 'muted',
      kind: 'missing_observation',
      label: '只读观测缺测',
      detail: '尚未采到线上或探针 TLS 剩余天数，不伪造零值，也不覆写观测。',
      daysDiff: null,
    }
  }

  const diff = cert.daysLeft - obsDays

  // 4. Classic drift: control plane renewed/issued fresh cert, live observation still returning expiring/old cert.
  if (
    diff >= 7 &&
    (obsDays <= 30 ||
      obsStatus === 'expiring' ||
      obsStatus === 'expiring_soon' ||
      obsStatus === 'expired')
  ) {
    return {
      drifted: true,
      severity: obsDays <= 14 ? 'danger' : 'warn',
      kind: 'stale_live_cert',
      label: '观测漂移 · 线上仍为旧证书',
      detail: `控制面已签发新证书（剩 ${cert.daysLeft} 天），但只读观测仍返回旧证书（剩 ${obsDays} 天，相差 ${diff} 天），请检查是否尚未下发、未重载服务或被上游代理缓存。`,
      daysDiff: diff,
    }
  }

  // 5. General significant validity divergence in either direction.
  if (Math.abs(diff) >= 10) {
    if (diff > 0) {
      return {
        drifted: true,
        severity: 'warn',
        kind: 'validity_behind',
        label: '观测漂移 · 新证书未生效',
        detail: `控制面证书有效期（剩 ${cert.daysLeft} 天）领先只读观测（剩 ${obsDays} 天）${diff} 天，新证书可能尚未完成下发或重载。`,
        daysDiff: diff,
      }
    }
    return {
      drifted: true,
      severity: 'warn',
      kind: 'different_live_cert',
      label: '观测漂移 · 线上为其他证书',
      detail: `只读观测到的线上证书剩余 ${obsDays} 天，与控制面托管证书（剩 ${cert.daysLeft} 天）相差 ${Math.abs(diff)} 天，线上当前可能生效着外部或其他来源证书。`,
      daysDiff: diff,
    }
  }

  return {
    drifted: false,
    severity: 'ok',
    kind: 'aligned',
    label: '观测一致',
    detail: `控制面证书（剩 ${cert.daysLeft} 天）与独立只读观测（剩 ${obsDays} 天）一致。`,
    daysDiff: diff,
  }
}

export function matchNginxSitesForCertificate(
  cert: ManagedCertificateDTO,
  targets: CertificateDeployTargetDTO[],
  hostDetails: Record<string, HostDetailBundle>,
  hosts: ServerNode[],
): ObservedNginxSiteRef[] {
  const hostMap = new Map(hosts.map((h) => [h.id, h]))
  const targetCertPathsByHost = new Map<string, Set<string>>()
  const targetSiteNamesByHost = new Map<string, Set<string>>()

  for (const t of targets) {
    if (t.targetType !== 'managed_host_file') continue
    if (t.config.certPath) {
      const set = targetCertPathsByHost.get(t.hostId) ?? new Set<string>()
      set.add(t.config.certPath.trim())
      targetCertPathsByHost.set(t.hostId, set)
    }
    if (t.config.sourceNginxSiteName) {
      const set = targetSiteNamesByHost.get(t.hostId) ?? new Set<string>()
      set.add(t.config.sourceNginxSiteName.trim().toLowerCase())
      targetSiteNamesByHost.set(t.hostId, set)
    }
  }

  const results: ObservedNginxSiteRef[] = []
  const seenKey = new Set<string>()

  for (const [hostId, detail] of Object.entries(hostDetails)) {
    const host = hostMap.get(hostId)
    const pathSet = targetCertPathsByHost.get(hostId)
    const nameSet = targetSiteNamesByHost.get(hostId)

    for (const site of detail.nginxSites ?? []) {
      const candidates = [site.name, ...(site.serverNames ?? [])].filter(Boolean)
      const matchedByDomain = candidates.some((c) => certCoversHostname(cert, c))
      const matchedByEndpoint =
        Boolean(cert.hostnameEndpointId) &&
        (site.linkedEndpointIds ?? []).includes(cert.hostnameEndpointId!)
      const matchedByPath =
        Boolean(site.sslCertificatePath) && Boolean(pathSet?.has(site.sslCertificatePath!.trim()))
      const matchedBySiteName = Boolean(nameSet?.has(site.name.trim().toLowerCase()))

      if (!matchedByDomain && !matchedByEndpoint && !matchedByPath && !matchedBySiteName) {
        continue
      }

      const key = `${hostId}:${site.id}`
      if (seenKey.has(key)) continue
      seenKey.add(key)

      results.push({
        hostId,
        hostName: host?.name ?? hostId,
        hostProbeStatus: host?.probeStatus ?? 'online',
        site,
        drift: evaluateCertificateObservationDrift(cert, {
          daysLeft: site.tlsDaysLeft,
          certDomain: site.tlsCertDomain,
          expectedHostname: site.serverNames[0] || site.name,
        }),
      })
    }
  }

  return results.sort((a, b) => {
    const aDrift = a.drift.drifted ? 1 : 0
    const bDrift = b.drift.drifted ? 1 : 0
    if (aDrift !== bDrift) return bDrift - aDrift
    return `${a.hostName}:${a.site.name}`.localeCompare(`${b.hostName}:${b.site.name}`)
  })
}
