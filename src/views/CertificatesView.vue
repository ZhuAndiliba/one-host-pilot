<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowUpRight,
  CheckCircle2,
  Eye,
  KeyRound,
  Link2,
  Lock,
  Pencil,
  Play,
  PlugZap,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  ShieldCheck,
  Sparkles,
  Star,
  Trash2,
  X,
} from 'lucide-vue-next'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Input, Switch, Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui'
import DnsAccountManager from '@/components/dns/DnsAccountManager.vue'
import ManagedCertificateDetailSheet from '@/components/certificates/ManagedCertificateDetailSheet.vue'
import ManagedCertificateFormSheet from '@/components/certificates/ManagedCertificateFormSheet.vue'
import {
  certCoversHostname,
  evaluateCertificateObservationDrift,
  matchEndpointsForCertificate,
  type CertificateDeployTargetPrefill,
  type ManagedCertificateFormPrefill,
} from '@/components/certificates/certificateObservation'
import { formatTimeShort } from '@/components/host/hostFormat'
import {
  ACME_CA_META,
  getAcmeCaBadgeClass,
  getAcmeCaLabel,
  getBtSiteTypeLabel,
  getCertKeyAlgoLabel,
  getCertStatusMeta,
  getDeployTargetTypeShortLabel,
  isManagedCertExpiringSoon,
  isManagedCertNeedsAttention,
  useCertificatesStore,
} from '@/stores/certificates'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import type {
  ACMEAccountDTO,
  ACMECAProvider,
  BtSiteType,
  CertDeployTargetType,
  ManagedCertificateDTO,
} from '@/types/domain'

type CertWorkspaceTab = 'managed' | 'acme' | 'dns'
type CertStatusFilter =
  | 'all'
  | 'attention'
  | 'expiring'
  | 'issue_failed'
  | 'pending_catchup'
  | 'deploy_failed'
  | 'issued'
  | 'pending'

const route = useRoute()
const router = useRouter()
const pluginStore = usePluginStore()
const opsStore = useOpsStore()
const certStore = useCertificatesStore()

const isCertificatesEnabled = computed(() => pluginStore.isEnabled('certificates'))
const isDomainsEnabled = computed(() => pluginStore.isEnabled('domains'))
const acmeAccounts = computed(() => certStore.acmeAccounts.value)
const dnsAccounts = computed(() => opsStore.dnsAccounts.value)
const managedCertificates = computed(() => certStore.managedCertificates.value)
const certSummary = computed(() => certStore.certificatesSummary.value)

function parseTabQuery(raw: unknown): CertWorkspaceTab {
  const val = typeof raw === 'string' ? raw.trim() : Array.isArray(raw) ? String(raw[0] ?? '').trim() : ''
  if (val === 'dns' || val === 'acme' || val === 'managed') return val
  return 'managed'
}

function parseFilterQuery(raw: unknown): CertStatusFilter {
  const val = typeof raw === 'string' ? raw.trim() : Array.isArray(raw) ? String(raw[0] ?? '').trim() : ''
  if (
    val === 'attention' ||
    val === 'expiring' ||
    val === 'issue_failed' ||
    val === 'pending_catchup' ||
    val === 'deploy_failed' ||
    val === 'issued' ||
    val === 'pending'
  ) {
    return val
  }
  return 'all'
}

function setStatusFilter(next: CertStatusFilter) {
  statusFilter.value = next
  const query = { ...route.query }
  if (next === 'all') {
    delete query.filter
  } else {
    query.filter = next
  }
  if (route.query.filter !== query.filter) {
    void router.replace({ query })
  }
}

function toggleSummaryFilter(target: CertStatusFilter) {
  setStatusFilter(statusFilter.value === target ? 'all' : target)
}

const activeTab = ref<CertWorkspaceTab>(parseTabQuery(route.query.tab))
const statusFilter = ref<CertStatusFilter>(parseFilterQuery(route.query.filter))
const searchQuery = ref('')

watch(
  () => route.query.tab,
  (raw) => {
    const next = parseTabQuery(raw)
    if (next !== activeTab.value) {
      activeTab.value = next
    }
  },
)

watch(
  () => route.query.filter,
  (raw) => {
    statusFilter.value = parseFilterQuery(raw)
  },
)

function handleTabChange(next: string | number) {
  const tab = parseTabQuery(String(next))
  activeTab.value = tab
  if (route.query.tab !== tab) {
    void router.replace({ query: { ...route.query, tab } })
  }
}

// Managed Certificates Form, Detail Drawers & Cross-Page Prefill State
const formSheetOpen = ref(false)
const editingCert = ref<ManagedCertificateDTO | null>(null)
const formPrefill = ref<ManagedCertificateFormPrefill | null>(null)
const detailSheetOpen = ref(false)
const selectedCertId = ref<string | null>(null)
const pendingCertIdFromRoute = ref<string | null>(null)
const pendingBindTarget = ref<CertificateDeployTargetPrefill | null>(null)
const activeTargetPrefill = ref<CertificateDeployTargetPrefill | null>(null)

function readRouteQueryString(raw: unknown): string {
  if (typeof raw === 'string') return raw.trim()
  if (Array.isArray(raw) && typeof raw[0] === 'string') return raw[0].trim()
  return ''
}

function readRoutePositiveInt(raw: unknown): number | undefined {
  const str = readRouteQueryString(raw)
  if (!str) return undefined
  const num = Number(str)
  return Number.isSafeInteger(num) && num > 0 ? num : undefined
}

const selectedCert = computed<ManagedCertificateDTO | null>(() => {
  if (!selectedCertId.value) return null
  return managedCertificates.value.find((c) => c.id === selectedCertId.value) ?? null
})

// Compute per-cert read-only observation drift count (for badge on certificate list cards)
const certDriftCountMap = computed<Record<string, number>>(() => {
  const map: Record<string, number> = {}
  const endpoints = opsStore.hostnameEndpoints.value
  for (const cert of managedCertificates.value) {
    if (!cert.hasCertificate || cert.daysLeft === null) continue
    let count = 0
    for (const ep of matchEndpointsForCertificate(cert, endpoints)) {
      const drift = evaluateCertificateObservationDrift(cert, {
        daysLeft: ep.tlsDaysLeft,
        tlsStatus: ep.tlsStatus,
        expectedHostname: ep.fqdn,
      })
      if (drift.drifted) count += 1
    }
    if (count > 0) map[cert.id] = count
  }
  return map
})

const bindCandidateCerts = computed(() => {
  const bind = pendingBindTarget.value
  if (!bind) return []
  const sourceDomain = (bind.sourceDomain ?? '').trim().toLowerCase()
  return [...managedCertificates.value]
    .map((cert) => ({
      cert,
      domainMatched: Boolean(sourceDomain) && certCoversHostname(cert, sourceDomain),
    }))
    .sort((a, b) => {
      if (a.domainMatched !== b.domainMatched) return Number(b.domainMatched) - Number(a.domainMatched)
      const aIssued = a.cert.hasCertificate ? 1 : 0
      const bIssued = b.cert.hasCertificate ? 1 : 0
      if (aIssued !== bIssued) return bIssued - aIssued
      return a.cert.name.localeCompare(b.cert.name)
    })
})

const filteredCertificates = computed<ManagedCertificateDTO[]>(() => {
  const q = searchQuery.value.trim().toLowerCase()
  return managedCertificates.value.filter((cert) => {
    if (statusFilter.value === 'issued' && cert.status !== 'issued' && cert.status !== 'renew_due') return false
    if (statusFilter.value === 'pending' && cert.status !== 'pending' && cert.status !== 'issuing') return false
    if (statusFilter.value === 'expiring' && !isManagedCertExpiringSoon(cert)) return false
    if (statusFilter.value === 'issue_failed' && cert.status !== 'failed') return false
    if (statusFilter.value === 'pending_catchup' && cert.targetSummary.pendingCatchup === 0) return false
    if (statusFilter.value === 'deploy_failed' && cert.targetSummary.failed === 0) return false
    if (statusFilter.value === 'attention' && !isManagedCertNeedsAttention(cert)) return false
    if (!q) return true
    return (
      cert.name.toLowerCase().includes(q) ||
      cert.domains.some((d) => d.toLowerCase().includes(q)) ||
      (cert.acmeAccountName ?? '').toLowerCase().includes(q) ||
      (cert.defaultDnsAccountName ?? '').toLowerCase().includes(q)
    )
  })
})

const certFilterTabs = computed(() => [
  { key: 'all' as const, label: '全部', count: certSummary.value.total, tone: 'neutral' as const },
  {
    key: 'attention' as const,
    label: '需关注',
    count: certSummary.value.attentionCount,
    tone:
      certSummary.value.issueFailed > 0 || certSummary.value.deployFailed > 0
        ? ('danger' as const)
        : certSummary.value.attentionCount > 0
          ? ('warn' as const)
          : ('neutral' as const),
  },
  {
    key: 'expiring' as const,
    label: '即将到期',
    count: certSummary.value.expiringSoon,
    tone: certSummary.value.expiringSoon > 0 ? ('warn' as const) : ('neutral' as const),
  },
  {
    key: 'issue_failed' as const,
    label: '签发失败',
    count: certSummary.value.issueFailed,
    tone: certSummary.value.issueFailed > 0 ? ('danger' as const) : ('neutral' as const),
  },
  {
    key: 'pending_catchup' as const,
    label: '待补发',
    count: certSummary.value.pendingCatchup,
    tone: certSummary.value.pendingCatchup > 0 ? ('warn' as const) : ('neutral' as const),
  },
  {
    key: 'deploy_failed' as const,
    label: '下发失败',
    count: certSummary.value.deployFailed,
    tone: certSummary.value.deployFailed > 0 ? ('danger' as const) : ('neutral' as const),
  },
  { key: 'issued' as const, label: '已签发', count: certSummary.value.issued, tone: 'neutral' as const },
  { key: 'pending' as const, label: '待签发', count: certSummary.value.pending, tone: 'neutral' as const },
])

function hasCnameDelegation(cert: ManagedCertificateDTO): boolean {
  return (
    cert.validationMode === 'cname_delegation' ||
    cert.validationRules.some((r) => r.mode === 'cname_delegation')
  )
}

function openCreateCertSheet(prefill: ManagedCertificateFormPrefill | null = null) {
  editingCert.value = null
  formPrefill.value = prefill
  formSheetOpen.value = true
}

function openEditCertSheet(cert: ManagedCertificateDTO) {
  editingCert.value = cert
  formPrefill.value = null
  formSheetOpen.value = true
}

function openDetailCertSheet(
  cert: ManagedCertificateDTO,
  targetPrefill: CertificateDeployTargetPrefill | null = null,
) {
  selectedCertId.value = cert.id
  activeTargetPrefill.value = targetPrefill
  detailSheetOpen.value = true
}

function handleCertSaved(saved: ManagedCertificateDTO) {
  selectedCertId.value = saved.id
  formPrefill.value = null
  if (pendingBindTarget.value) {
    activeTargetPrefill.value = pendingBindTarget.value
    detailSheetOpen.value = true
  }
}

function handleCertDeleted(certId: string) {
  if (selectedCertId.value === certId) {
    selectedCertId.value = null
    detailSheetOpen.value = false
    activeTargetPrefill.value = null
  }
}

function handleTargetPrefillConsumed() {
  activeTargetPrefill.value = null
  pendingBindTarget.value = null
}

function dismissPendingBindTarget() {
  pendingBindTarget.value = null
  activeTargetPrefill.value = null
}

function openCreateCertForBindTarget() {
  const bind = pendingBindTarget.value
  if (!bind) return
  const domain = (bind.sourceDomain ?? '').trim().toLowerCase()
  const matchedDom = domain
    ? opsStore.registeredDomains.value.find(
        (d) => domain === d.domain.toLowerCase() || domain.endsWith(`.${d.domain.toLowerCase()}`),
      )
    : undefined
  openCreateCertSheet({
    name: domain || undefined,
    domains: domain ? [domain] : [],
    registeredDomainId: matchedDom?.id,
    defaultDnsAccountId: matchedDom?.providerAccountId,
    sourceLabel: `主机站点「${bind.hostName || bind.hostId}」绑定引导`,
  })
}

function consumeCrossPageRouteIntent() {
  if (!isCertificatesEnabled.value) return

  const action = readRouteQueryString(route.query.action)
  const certId = readRouteQueryString(route.query.cert)

  if (certId) {
    activeTab.value = 'managed'
    const existing = managedCertificates.value.find((c) => c.id === certId)
    if (existing) {
      openDetailCertSheet(existing)
      pendingCertIdFromRoute.value = null
    } else {
      pendingCertIdFromRoute.value = certId
    }
    const nextQuery = { ...route.query }
    delete nextQuery.cert
    void router.replace({ query: nextQuery })
    return
  }

  if (action === 'create') {
    activeTab.value = 'managed'
    const rawDomain = readRouteQueryString(route.query.domain)
    const rawDomains = readRouteQueryString(route.query.domains)
    const includeWildcard =
      readRouteQueryString(route.query.wildcard) === '1' ||
      readRouteQueryString(route.query.wildcard).toLowerCase() === 'true'
    const domainList: string[] = []
    if (rawDomains) {
      for (const item of rawDomains.split(/[\s,;]+/)) {
        const clean = item.trim().toLowerCase()
        if (clean && !domainList.includes(clean)) domainList.push(clean)
      }
    }
    if (rawDomain) {
      const clean = rawDomain.toLowerCase()
      if (!domainList.includes(clean)) domainList.push(clean)
      if (includeWildcard && !clean.startsWith('*.') && !domainList.includes(`*.${clean}`)) {
        domainList.push(`*.${clean}`)
      }
    }
    const registeredDomainId = readRouteQueryString(route.query.registeredDomainId) || undefined
    const hostnameEndpointId = readRouteQueryString(route.query.hostnameEndpointId) || undefined
    const defaultDnsAccountId = readRouteQueryString(route.query.dnsAccountId) || undefined
    const customName =
      readRouteQueryString(route.query.name) ||
      (rawDomain && includeWildcard ? `${rawDomain} 通配符证书` : rawDomain || undefined)
    const source = readRouteQueryString(route.query.source)

    openCreateCertSheet({
      name: customName,
      domains: domainList,
      registeredDomainId,
      hostnameEndpointId,
      defaultDnsAccountId,
      sourceLabel: source === 'domains' ? '域名资产' : undefined,
    })

    const nextQuery = { ...route.query }
    delete nextQuery.action
    delete nextQuery.domain
    delete nextQuery.domains
    delete nextQuery.wildcard
    delete nextQuery.registeredDomainId
    delete nextQuery.hostnameEndpointId
    delete nextQuery.dnsAccountId
    delete nextQuery.name
    delete nextQuery.source
    void router.replace({ query: nextQuery })
    return
  }

  if (action === 'bind_target') {
    activeTab.value = 'managed'
    const rawType = readRouteQueryString(route.query.targetType)
    const targetType: CertDeployTargetType =
      rawType === 'one_panel_site' || rawType === 'bt_panel_site' ? rawType : 'managed_host_file'
    const hostId = readRouteQueryString(route.query.hostId)
    const hostName = opsStore.serverById(hostId)?.name || readRouteQueryString(route.query.hostName) || hostId
    const sourceDomain =
      readRouteQueryString(route.query.domain) ||
      readRouteQueryString(route.query.websiteName) ||
      readRouteQueryString(route.query.siteName) ||
      undefined

    const sslCertificatePath =
      readRouteQueryString(route.query.sslCertificatePath) ||
      readRouteQueryString(route.query.certPath) ||
      undefined
    const sslCertificateKeyPath =
      readRouteQueryString(route.query.sslCertificateKeyPath) ||
      readRouteQueryString(route.query.keyPath) ||
      undefined
    const siteName = readRouteQueryString(route.query.siteName) || undefined
    const websiteId = readRoutePositiveInt(route.query.websiteId)
    const sslId = readRoutePositiveInt(route.query.sslId)
    const websiteName = readRouteQueryString(route.query.websiteName) || undefined
    const btSiteId = readRoutePositiveInt(route.query.siteId)
    const btProjectType = readRouteQueryString(route.query.projectType) || undefined
    const rawBtSiteType = readRouteQueryString(route.query.siteType).toLowerCase()
    const btSiteType: BtSiteType =
      rawBtSiteType === 'docker' || (btProjectType ?? '').toLowerCase().includes('docker')
        ? 'docker'
        : 'classic'

    let suggestedName = ''
    if (targetType === 'managed_host_file') {
      suggestedName = siteName ? `${hostName} · ${siteName}` : `${hostName} · Nginx`
    } else if (targetType === 'one_panel_site') {
      suggestedName = `${hostName} · 1Panel ${websiteName || (sslId ? `SSL #${sslId}` : websiteId ? `站点 #${websiteId}` : '网站')}`
    } else {
      suggestedName = `${hostName} · 宝塔 ${siteName || '站点'}`
    }

    pendingBindTarget.value = {
      hostId,
      hostName,
      targetType,
      suggestedName,
      sourceDomain,
      certPath: sslCertificatePath,
      keyPath: sslCertificateKeyPath,
      sourceNginxSiteName: targetType === 'managed_host_file' ? siteName : undefined,
      reloadAction: targetType === 'managed_host_file' ? 'nginx_reload' : undefined,
      onePanelDeployMode: sslId ? 'ssl_id' : 'website_id',
      websiteId,
      websiteName,
      sslId,
      btSiteName: targetType === 'bt_panel_site' ? siteName : undefined,
      btSiteType,
      btSiteId,
      btProjectType,
    }

    const nextQuery = { ...route.query }
    delete nextQuery.action
    delete nextQuery.targetType
    delete nextQuery.hostId
    delete nextQuery.hostName
    delete nextQuery.domain
    delete nextQuery.siteName
    delete nextQuery.sslCertificatePath
    delete nextQuery.sslCertificateKeyPath
    delete nextQuery.certPath
    delete nextQuery.keyPath
    delete nextQuery.websiteId
    delete nextQuery.websiteName
    delete nextQuery.sslId
    delete nextQuery.siteType
    delete nextQuery.siteId
    delete nextQuery.projectType
    void router.replace({ query: nextQuery })
  }
}

async function handleQuickIssue(cert: ManagedCertificateDTO) {
  if (certStore.isIssuingCert(cert.id)) return
  const sanSet = new Set(cert.certSans.map((s) => s.toLowerCase()))
  const domainsCovered =
    cert.hasCertificate &&
    cert.certSans.length > 0 &&
    cert.domains.every((d) => sanSet.has(d.toLowerCase()))
  if (
    domainsCovered &&
    cert.status === 'issued' &&
    cert.daysLeft !== null &&
    cert.daysLeft > cert.renewBeforeDays
  ) {
    certStore.requestForceReissueCertificate(cert)
    return
  }
  try {
    await certStore.issueCertificate(cert)
  } catch {
    // feedback handled by store
  }
}

// One-click quick default Let's Encrypt form
const quickEmail = ref('')
const quickSaving = ref(false)
const quickError = ref<string | null>(null)

// Full Multi-ACME Account form
const acmeFormMode = ref<'create' | 'edit' | null>(null)
const editingAcme = ref<ACMEAccountDTO | null>(null)
const acmeProvider = ref<ACMECAProvider>('letsencrypt')
const acmeName = ref('')
const acmeEmail = ref('')
const acmeDirectoryUrl = ref(ACME_CA_META.letsencrypt.directoryUrl)
const acmeEabKid = ref('')
const acmeEabHmacKey = ref('')
const acmeIsDefault = ref(false)
const acmeFormSaving = ref(false)
const acmeFormError = ref<string | null>(null)
const refreshingAll = ref(false)

const CA_PROVIDER_LIST: ACMECAProvider[] = [
  'letsencrypt',
  'letsencrypt_staging',
  'zerossl',
  'google',
  'custom',
]

const currentCaMeta = computed(() => ACME_CA_META[acmeProvider.value])
const showEabFields = computed(
  () =>
    acmeProvider.value === 'zerossl' ||
    acmeProvider.value === 'google' ||
    acmeProvider.value === 'custom',
)

function isValidHttpsUrl(raw: string): boolean {
  try {
    const parsed = new URL(raw.trim())
    return parsed.protocol === 'https:' && Boolean(parsed.hostname) && !parsed.username && !parsed.password
  } catch {
    return false
  }
}

function isValidEmail(raw: string): boolean {
  const v = raw.trim()
  if (!v || v.length > 254 || /\s/.test(v)) return false
  const parts = v.split('@')
  if (parts.length !== 2 || !parts[0] || !parts[1]) return false
  return parts[1].includes('.') && !parts[1].startsWith('.') && !parts[1].endsWith('.')
}

function closeAcmeForm() {
  acmeFormMode.value = null
  editingAcme.value = null
  acmeFormError.value = null
}

function openCreateAcmeForm(provider: ACMECAProvider = 'letsencrypt') {
  acmeFormMode.value = 'create'
  editingAcme.value = null
  acmeProvider.value = provider
  acmeName.value = ''
  acmeEmail.value = ''
  acmeDirectoryUrl.value = ACME_CA_META[provider].directoryUrl
  acmeEabKid.value = ''
  acmeEabHmacKey.value = ''
  acmeIsDefault.value = acmeAccounts.value.length === 0
  acmeFormError.value = null
}

function openEditAcmeForm(acct: ACMEAccountDTO) {
  acmeFormMode.value = 'edit'
  editingAcme.value = acct
  acmeProvider.value = acct.caProvider
  acmeName.value = acct.name
  acmeEmail.value = acct.email
  acmeDirectoryUrl.value = acct.directoryUrl
  acmeEabKid.value = acct.eabKid ?? ''
  acmeEabHmacKey.value = ''
  acmeIsDefault.value = acct.isDefault
  acmeFormError.value = null
}

function selectAcmeProvider(provider: ACMECAProvider) {
  acmeProvider.value = provider
  acmeDirectoryUrl.value = ACME_CA_META[provider].directoryUrl
  acmeFormError.value = null
}

async function handleQuickCreateLetsEncrypt() {
  quickError.value = null
  const email = quickEmail.value.trim()
  if (!isValidEmail(email)) {
    quickError.value = '请输入有效的联系邮箱（例如 ops@example.com）。'
    return
  }
  quickSaving.value = true
  try {
    await certStore.createAcmeAccount({
      caProvider: 'letsencrypt',
      email,
      isDefault: true,
    })
    quickEmail.value = ''
    closeAcmeForm()
  } catch (err) {
    quickError.value = err instanceof Error ? err.message : "创建默认 Let's Encrypt 账户失败"
  } finally {
    quickSaving.value = false
  }
}

async function handleSaveAcmeAccount() {
  acmeFormError.value = null
  const email = acmeEmail.value.trim()
  if (!isValidEmail(email)) {
    acmeFormError.value = '请填写有效的联系邮箱。'
    return
  }

  const isCreate = acmeFormMode.value !== 'edit' || !editingAcme.value
  const dirUrl =
    acmeProvider.value === 'custom'
      ? acmeDirectoryUrl.value.trim()
      : ACME_CA_META[acmeProvider.value].directoryUrl

  if (!isValidHttpsUrl(dirUrl)) {
    acmeFormError.value = 'ACME Directory URL 必须是合法的 https:// 地址（不允许明文 http:// 或内嵌凭据）。'
    return
  }

  const kid = acmeEabKid.value.trim()
  const hmac = acmeEabHmacKey.value.trim()
  const requiresEab = currentCaMeta.value.requiresEab
  const hadEab = Boolean(editingAcme.value?.eabKid || editingAcme.value?.hasEabHmacKey)
  const shouldClearEab = !isCreate && acmeProvider.value === 'custom' && hadEab && !kid && !hmac

  if (requiresEab) {
    if (isCreate && (!kid || !hmac)) {
      acmeFormError.value = `${currentCaMeta.value.shortLabel} 必须完整填写 EAB KID 与 EAB HMAC 密钥。`
      return
    }
    if (!isCreate && !kid) {
      acmeFormError.value = `${currentCaMeta.value.shortLabel} 必须保留有效的 EAB KID。`
      return
    }
  } else if (acmeProvider.value === 'custom') {
    const hadHmac = Boolean(editingAcme.value?.hasEabHmacKey)
    if (isCreate && Boolean(kid) !== Boolean(hmac)) {
      acmeFormError.value = '自定义 CA 如需 EAB 认证，请同时填写 EAB KID 与 EAB HMAC 密钥。'
      return
    }
    if (!isCreate && kid && !hmac && !hadHmac) {
      acmeFormError.value = '填写 EAB KID 时请同时提供 EAB HMAC 密钥。'
      return
    }
    if (!isCreate && !kid && hmac) {
      acmeFormError.value = '填写 EAB HMAC 密钥时请同时提供 EAB KID。'
      return
    }
  }

  acmeFormSaving.value = true
  try {
    const payload = {
      name: acmeName.value.trim() || undefined,
      caProvider: acmeProvider.value,
      directoryUrl: dirUrl,
      email,
      ...(shouldClearEab ? { clearEab: true } : {}),
      ...(!shouldClearEab && showEabFields.value && kid ? { eabKid: kid } : {}),
      ...(!shouldClearEab && showEabFields.value && hmac ? { eabHmacKey: hmac } : {}),
      isDefault: acmeIsDefault.value,
    }
    if (isCreate) {
      await certStore.createAcmeAccount(payload)
    } else {
      await certStore.updateAcmeAccount(editingAcme.value!.id, payload)
    }
    closeAcmeForm()
  } catch (err) {
    acmeFormError.value = err instanceof Error ? err.message : '保存 ACME 账户失败'
  } finally {
    acmeFormSaving.value = false
  }
}

async function handleSetDefaultAcme(acct: ACMEAccountDTO) {
  if (acct.isDefault) return
  try {
    await certStore.updateAcmeAccount(acct.id, {
      email: acct.email,
      isDefault: true,
    })
  } catch (err) {
    opsStore.setFeedback('error', err instanceof Error ? err.message : '设置默认 ACME 账户失败')
  }
}

function handleDeleteAcme(acct: ACMEAccountDTO) {
  certStore.requestDeleteAcmeAccount(acct, () => {
    if (editingAcme.value?.id === acct.id) {
      closeAcmeForm()
    }
  })
}

function acmeStatusMeta(status: string): { label: string; variant: 'ok' | 'secondary' | 'danger' } {
  if (status === 'registered') return { label: '已注册', variant: 'ok' }
  if (status === 'error') return { label: '异常', variant: 'danger' }
  return { label: '就绪', variant: 'secondary' }
}

async function refreshWorkspace() {
  if (!isCertificatesEnabled.value || refreshingAll.value) return
  refreshingAll.value = true
  try {
    await Promise.allSettled([
      certStore.refreshCertificates(),
      certStore.refreshAcmeAccounts(),
      opsStore.refreshDnsAccounts(),
    ])
  } finally {
    refreshingAll.value = false
  }
}

function goToPlugins() {
  void router.push('/plugins')
}

onMounted(() => {
  if (isCertificatesEnabled.value) {
    void refreshWorkspace()
    consumeCrossPageRouteIntent()
  }
})

watch(isCertificatesEnabled, (enabled) => {
  if (enabled) {
    void refreshWorkspace()
    consumeCrossPageRouteIntent()
  }
})

watch(
  () => route.query,
  () => {
    consumeCrossPageRouteIntent()
  },
)

watch(managedCertificates, (certs) => {
  if (!pendingCertIdFromRoute.value) return
  const found = certs.find((c) => c.id === pendingCertIdFromRoute.value)
  if (found) {
    openDetailCertSheet(found)
    pendingCertIdFromRoute.value = null
  }
})
</script>

<template>
  <div class="mx-auto flex w-full max-w-[1440px] flex-col gap-3">
    <!-- 插件停用状态 -->
    <template v-if="!isCertificatesEnabled">
      <header class="flex items-center gap-2 border-b border-border pb-3">
        <ShieldCheck class="h-4 w-4 text-ink-muted" />
        <h1 class="font-hand text-[18px] font-semibold tracking-tight text-ink">自动证书</h1>
        <InkBadge status="muted" label="已停用" size="xs" />
      </header>

      <div class="mx-auto mt-6 w-full max-w-lg">
        <InkCard seed="certificates-plugin-disabled" status="muted" density="crisp" padding="md">
          <div class="flex flex-col gap-3">
            <div class="flex items-start gap-3">
              <div class="flex h-8 w-8 shrink-0 items-center justify-center rounded-md border border-border bg-muted/50 text-ink-muted">
                <PlugZap class="h-4 w-4" />
              </div>
              <div class="min-w-0">
                <h2 class="text-sm font-semibold text-ink">自动证书已停用</h2>
                <p class="mt-1 text-xs text-ink-muted">
                  停用后顶层入口隐藏、全部证书接口拒绝访问且后台自动续期暂停；已保存的托管证书、ACME 账户、共享 DNS 账号与目标主机证书文件全部保留。
                </p>
              </div>
            </div>
            <div class="flex justify-end border-t border-border pt-2.5">
              <Button variant="default" size="xs" @click="goToPlugins">
                <span>前往插件与设置启用</span>
                <ArrowUpRight class="h-3.5 w-3.5" />
              </Button>
            </div>
          </div>
        </InkCard>
      </div>
    </template>

    <!-- 正常工作区 -->
    <template v-else>
      <header class="flex flex-wrap items-center justify-between gap-3 border-b border-border pb-3">
        <div class="flex flex-wrap items-center gap-2.5">
          <ShieldCheck class="h-4 w-4 text-foreground" />
          <h1 class="font-hand text-[18px] font-semibold tracking-tight text-ink">自动证书</h1>
          <span class="font-mono-num text-xs text-ink-muted">
            {{ certSummary.total }} 张托管证书 · {{ acmeAccounts.length }} 个 ACME 账户 · {{ dnsAccounts.length }} 个共享 DNS 账号
          </span>
          <Badge v-if="!isDomainsEnabled" variant="outline" size="xs">
            独立模式（域名资产已停用）
          </Badge>
        </div>

        <div class="flex flex-wrap items-center gap-1.5">
          <Button
            size="xs"
            variant="default"
            :disabled="acmeAccounts.length === 0 || dnsAccounts.length === 0"
            @click="handleTabChange('managed'); openCreateCertSheet()"
          >
            <Plus class="h-3 w-3" />
            <span>新建托管证书</span>
          </Button>
          <Button
            size="xs"
            variant="outline"
            :disabled="refreshingAll"
            @click="refreshWorkspace"
          >
            <RefreshCw class="h-3 w-3" :class="refreshingAll ? 'animate-spin' : ''" />
            <span>刷新</span>
          </Button>
        </div>
      </header>

      <!-- 首次使用快捷体验：填邮箱一键创建默认 Let's Encrypt 账户 -->
      <InkCard
        v-if="!certStore.isLoadingAcmeAccounts.value && acmeAccounts.length === 0"
        seed="cert-quick-le-onboarding"
        density="crisp"
        padding="md"
        status="ok"
      >
        <form
          class="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between"
          @submit.prevent="handleQuickCreateLetsEncrypt"
        >
          <div class="flex min-w-0 items-start gap-2.5">
            <div class="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-md border border-[var(--ds-green-400)] bg-[var(--ds-green-100)] text-[var(--ds-green-900)]">
              <Sparkles class="h-4 w-4" />
            </div>
            <div class="min-w-0 space-y-0.5">
              <h2 class="text-[13.5px] font-semibold text-ink">
                首次使用：填写邮箱一键创建默认 Let's Encrypt 账户
              </h2>
              <p class="text-xs text-ink-muted">
                控制面将自动在服务端生成 ECDSA P-256 账户私钥并以 OHP_SECRET_KEY 加密存储，接口绝不回显私钥明文。
              </p>
              <p v-if="quickError" class="text-[11px] text-status-danger">{{ quickError }}</p>
            </div>
          </div>

          <div class="flex flex-wrap items-center gap-2 lg:shrink-0">
            <Input
              v-model="quickEmail"
              type="email"
              size="sm"
              class="w-60"
              placeholder="输入通知邮箱，如 ops@example.com"
            />
            <Button type="submit" size="xs" variant="default" :disabled="quickSaving">
              <RefreshCw v-if="quickSaving" class="h-3 w-3 animate-spin" />
              <Sparkles v-else class="h-3 w-3" />
              <span>{{ quickSaving ? '创建中…' : "一键创建 Let's Encrypt" }}</span>
            </Button>
            <Button
              type="button"
              size="xs"
              variant="outline"
              @click="handleTabChange('acme'); openCreateAcmeForm('zerossl')"
            >
              <span>配置其他 CA</span>
            </Button>
          </div>
        </form>
      </InkCard>

      <!-- 主工作区页签 -->
      <Tabs :model-value="activeTab" @update:model-value="handleTabChange">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <TabsList>
            <TabsTrigger value="managed">
              <span>托管证书</span>
              <Badge variant="secondary" size="xs" mono class="ml-1.5">{{ certSummary.total }}</Badge>
            </TabsTrigger>
            <TabsTrigger value="acme">
              <span>ACME 账户</span>
              <Badge variant="secondary" size="xs" mono class="ml-1.5">{{ acmeAccounts.length }}</Badge>
            </TabsTrigger>
            <TabsTrigger value="dns">
              <span>共享 DNS 账号</span>
              <Badge variant="secondary" size="xs" mono class="ml-1.5">{{ dnsAccounts.length }}</Badge>
            </TabsTrigger>
          </TabsList>
        </div>

        <!-- ==================== Tab 1: 托管证书生命周期 ==================== -->
        <TabsContent value="managed" class="mt-3 space-y-3">
          <!-- 主机站点快捷绑定部署目标引导卡 -->
          <InkCard
            v-if="pendingBindTarget"
            seed="cert-quick-bind-guide"
            density="crisp"
            padding="sm"
            status="ok"
          >
            <div class="space-y-2.5 text-xs">
              <div class="flex flex-wrap items-start justify-between gap-2">
                <div class="min-w-0 space-y-1">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <Sparkles class="h-3.5 w-3.5 shrink-0 text-marker" />
                    <span class="font-semibold text-ink">快捷绑定证书部署目标</span>
                    <Badge variant="default" size="xs">
                      {{ getDeployTargetTypeShortLabel(pendingBindTarget.targetType) }}
                    </Badge>
                    <Badge variant="outline" size="xs" mono>
                      {{ pendingBindTarget.hostName || pendingBindTarget.hostId }}
                    </Badge>
                  </div>
                  <div class="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[11px] text-ink-2">
                    <span v-if="pendingBindTarget.sourceDomain" class="font-mono-num">
                      站点域名：<strong class="text-ink">{{ pendingBindTarget.sourceDomain }}</strong>
                    </span>
                    <template v-if="pendingBindTarget.targetType === 'managed_host_file'">
                      <span v-if="pendingBindTarget.certPath" class="font-mono-num">
                        fullchain：{{ pendingBindTarget.certPath }}
                      </span>
                      <span v-if="pendingBindTarget.keyPath" class="font-mono-num">
                        privkey：{{ pendingBindTarget.keyPath }}
                      </span>
                    </template>
                    <template v-else-if="pendingBindTarget.targetType === 'one_panel_site'">
                      <span v-if="pendingBindTarget.sslId" class="font-mono-num">
                        1Panel 证书 ID：#{{ pendingBindTarget.sslId }}
                      </span>
                      <span v-if="pendingBindTarget.websiteId" class="font-mono-num">
                        1Panel 网站 ID：#{{ pendingBindTarget.websiteId }}
                      </span>
                    </template>
                    <template v-else-if="pendingBindTarget.targetType === 'bt_panel_site'">
                      <span v-if="pendingBindTarget.btSiteName" class="font-mono-num">
                        宝塔站点：{{ pendingBindTarget.btSiteName }}（{{ getBtSiteTypeLabel(pendingBindTarget.btSiteType) }}）
                      </span>
                    </template>
                  </div>
                </div>

                <div class="flex shrink-0 items-center gap-1.5">
                  <Button
                    size="xs"
                    variant="outline"
                    :disabled="acmeAccounts.length === 0 || dnsAccounts.length === 0"
                    @click="openCreateCertForBindTarget"
                  >
                    <Plus class="h-3 w-3" />
                    <span>先新建托管证书</span>
                  </Button>
                  <button
                    type="button"
                    class="inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded text-ink-muted hover:bg-muted hover:text-ink"
                    aria-label="关闭快捷绑定引导"
                    @click="dismissPendingBindTarget"
                  >
                    <X class="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>

              <div v-if="bindCandidateCerts.length > 0" class="flex flex-wrap items-center gap-1.5 border-t border-border/70 pt-2">
                <span class="text-[11px] text-ink-muted">选择要绑定的托管证书：</span>
                <Button
                  v-for="item in bindCandidateCerts.slice(0, 6)"
                  :key="`bind-cand-${item.cert.id}`"
                  size="xs"
                  :variant="item.domainMatched ? 'default' : 'outline'"
                  class="h-6 px-2 text-[11px]"
                  @click="openDetailCertSheet(item.cert, pendingBindTarget)"
                >
                  <ShieldCheck class="h-3 w-3" />
                  <span>{{ item.cert.name }}</span>
                  <span v-if="item.domainMatched" class="opacity-85">· 域名匹配</span>
                </Button>
              </div>
              <p v-else class="border-t border-border/70 pt-2 text-[11px] text-ink-muted">
                当前尚无托管证书，请点击右侧「先新建托管证书」，保存后将自动打开预填充的部署目标表单。
              </p>
            </div>
          </InkCard>

          <!-- 汇总告警指标带（点击可按告警维度快速筛选） -->
          <div class="grid grid-cols-2 gap-2.5 sm:grid-cols-3 lg:grid-cols-5">
            <button
              type="button"
              class="cursor-pointer rounded-lg border bg-card px-3 py-2.5 text-left transition-colors hover:border-border/90 hover:bg-muted/20"
              :class="statusFilter === 'issued' ? 'border-[var(--ll-marker-border)] ring-1 ring-[var(--ll-marker-border)]' : 'border-border'"
              @click="toggleSummaryFilter('issued')"
            >
              <div class="text-[11px] text-ink-muted">已签发有效</div>
              <div class="font-mono-num mt-0.5 text-lg font-semibold text-ink">{{ certSummary.issued }}</div>
            </button>
            <button
              type="button"
              class="cursor-pointer rounded-lg border bg-card px-3 py-2.5 text-left transition-colors hover:border-border/90 hover:bg-muted/20"
              :class="statusFilter === 'expiring' ? 'border-[var(--ll-warn-border)] ring-1 ring-[var(--ll-warn-border)]' : 'border-border'"
              @click="toggleSummaryFilter('expiring')"
            >
              <div class="text-[11px] text-ink-muted">即将到期 / 待续期</div>
              <div
                class="font-mono-num mt-0.5 text-lg font-semibold"
                :class="certSummary.expiringSoon > 0 ? 'text-status-warn' : 'text-ink'"
              >
                {{ certSummary.expiringSoon }}
              </div>
            </button>
            <button
              type="button"
              class="cursor-pointer rounded-lg border bg-card px-3 py-2.5 text-left transition-colors hover:border-border/90 hover:bg-muted/20"
              :class="statusFilter === 'issue_failed' ? 'border-[var(--ll-danger-border)] ring-1 ring-[var(--ll-danger-border)]' : 'border-border'"
              @click="toggleSummaryFilter('issue_failed')"
            >
              <div class="text-[11px] text-ink-muted">签发 / 续期失败</div>
              <div
                class="font-mono-num mt-0.5 text-lg font-semibold"
                :class="certSummary.issueFailed > 0 ? 'text-status-danger' : 'text-ink'"
              >
                {{ certSummary.issueFailed }}
              </div>
            </button>
            <button
              type="button"
              class="cursor-pointer rounded-lg border bg-card px-3 py-2.5 text-left transition-colors hover:border-border/90 hover:bg-muted/20"
              :class="statusFilter === 'pending_catchup' ? 'border-[var(--ll-warn-border)] ring-1 ring-[var(--ll-warn-border)]' : 'border-border'"
              @click="toggleSummaryFilter('pending_catchup')"
            >
              <div class="text-[11px] text-ink-muted">待补发目标</div>
              <div
                class="font-mono-num mt-0.5 text-lg font-semibold"
                :class="certSummary.pendingCatchup > 0 ? 'text-status-warn' : 'text-ink'"
              >
                {{ certSummary.pendingCatchup }}
              </div>
            </button>
            <button
              type="button"
              class="cursor-pointer rounded-lg border bg-card px-3 py-2.5 text-left transition-colors hover:border-border/90 hover:bg-muted/20"
              :class="statusFilter === 'deploy_failed' ? 'border-[var(--ll-danger-border)] ring-1 ring-[var(--ll-danger-border)]' : 'border-border'"
              @click="toggleSummaryFilter('deploy_failed')"
            >
              <div class="text-[11px] text-ink-muted">下发失败目标</div>
              <div
                class="font-mono-num mt-0.5 text-lg font-semibold"
                :class="certSummary.deployFailed > 0 ? 'text-status-danger' : 'text-ink'"
              >
                {{ certSummary.deployFailed }}
              </div>
            </button>
          </div>

          <!-- 前置依赖提示（缺 ACME 或 DNS 账号时） -->
          <InkCard
            v-if="acmeAccounts.length === 0 || dnsAccounts.length === 0"
            seed="cert-prereq-banner"
            density="crisp"
            padding="sm"
          >
            <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
              <div class="flex items-center gap-2 text-ink-2">
                <CheckCircle2
                  class="h-4 w-4 shrink-0"
                  :class="acmeAccounts.length > 0 && dnsAccounts.length > 0 ? 'text-status-ok' : 'text-status-warn'"
                />
                <span>
                  申请托管证书前需要至少 1 个 ACME 账户与 1 个共享 DNS 账号。
                </span>
              </div>
              <div class="flex items-center gap-1.5">
                <Button v-if="acmeAccounts.length === 0" size="xs" variant="outline" @click="handleTabChange('acme')">
                  去配置 ACME 账户
                </Button>
                <Button v-if="dnsAccounts.length === 0" size="xs" variant="outline" @click="handleTabChange('dns')">
                  去接入共享 DNS 账号
                </Button>
              </div>
            </div>
          </InkCard>

          <!-- 搜索与筛选工具栏 -->
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-2">
              <div class="relative w-64 max-w-full">
                <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" />
                <Input
                  v-model="searchQuery"
                  size="sm"
                  class="pl-8"
                  placeholder="搜索证书名称、域名或账号…"
                />
              </div>
              <div
                role="group"
                aria-label="证书状态与告警筛选"
                class="inline-flex flex-wrap rounded-[6px] border border-border bg-[var(--ds-gray-100)] p-0.5 text-[11px]"
              >
                <button
                  v-for="tab in certFilterTabs"
                  :key="tab.key"
                  type="button"
                  class="inline-flex cursor-pointer items-center gap-1 rounded-[4px] px-2 py-1 font-medium transition-all"
                  :class="
                    statusFilter === tab.key
                      ? 'bg-card text-ink shadow-[var(--ds-shadow-small)]'
                      : 'text-ink-muted hover:text-ink'
                  "
                  @click="setStatusFilter(tab.key)"
                >
                  <span>{{ tab.label }}</span>
                  <span
                    v-if="tab.count > 0 || tab.key === 'all'"
                    class="font-mono-num text-[10px]"
                    :class="
                      tab.tone === 'danger'
                        ? 'font-semibold text-status-danger'
                        : tab.tone === 'warn'
                          ? 'font-semibold text-status-warn'
                          : 'text-ink-faint'
                    "
                  >
                    {{ tab.count }}
                  </span>
                </button>
              </div>
            </div>

            <Button
              size="xs"
              variant="default"
              :disabled="acmeAccounts.length === 0 || dnsAccounts.length === 0"
              @click="openCreateCertSheet()"
            >
              <Plus class="h-3 w-3" />
              <span>新建托管证书</span>
            </Button>
          </div>

          <div
            v-if="certStore.certificatesLoadError.value"
            class="flex items-start gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-xs text-status-danger"
          >
            <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
            <span>{{ certStore.certificatesLoadError.value }}</span>
          </div>

          <div
            v-if="certStore.isLoadingCertificates.value && managedCertificates.length === 0"
            class="flex items-center gap-2 py-8 text-xs text-ink-muted"
          >
            <RefreshCw class="h-3.5 w-3.5 animate-spin" />
            <span>正在加载托管证书…</span>
          </div>

          <InkCard
            v-else-if="filteredCertificates.length === 0"
            seed="certificates-empty"
            density="crisp"
            padding="md"
          >
            <div class="flex flex-col items-center justify-center gap-2 py-6 text-center text-xs">
              <ShieldCheck class="h-6 w-6 text-ink-faint" />
              <div class="font-medium text-ink">
                {{ managedCertificates.length === 0 ? '还没有托管证书' : '没有符合当前筛选条件的托管证书' }}
              </div>
              <p class="max-w-md text-ink-muted">
                创建托管证书后，控制面将通过多 CA DNS-01（支持直连与显式 CNAME 验证委派）完成自动签发、执行留痕与审计化 PEM 导出，且绝不覆盖探针或主机名入口的只读 TLS 观测。
              </p>
              <Button
                v-if="managedCertificates.length === 0 && acmeAccounts.length > 0 && dnsAccounts.length > 0"
                size="xs"
                variant="default"
                class="mt-1"
                @click="openCreateCertSheet()"
              >
                <Plus class="h-3 w-3" />
                <span>新建第一张托管证书</span>
              </Button>
            </div>
          </InkCard>

          <!-- 托管证书列表 -->
          <div v-else class="grid grid-cols-1 gap-3 lg:grid-cols-2">
            <InkCard
              v-for="cert in filteredCertificates"
              :key="cert.id"
              :seed="`managed-cert:${cert.id}`"
              density="crisp"
              padding="sm"
              :selected="selectedCertId === cert.id && detailSheetOpen"
            >
              <div class="flex h-full flex-col gap-2.5 text-xs">
                <div class="flex items-start justify-between gap-2">
                  <div class="min-w-0 flex-1 space-y-1">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <button
                        type="button"
                        class="min-w-0 cursor-pointer truncate text-left text-[13.5px] font-semibold text-ink hover:underline"
                        :title="cert.name"
                        @click="openDetailCertSheet(cert)"
                      >
                        {{ cert.name }}
                      </button>
                      <span
                        class="inline-flex shrink-0 items-center rounded border px-1.5 py-0.5 text-[10px] font-medium leading-none"
                        :class="getAcmeCaBadgeClass(cert.acmeCaProvider)"
                      >
                        {{ getAcmeCaLabel(cert.acmeCaProvider) }}
                      </span>
                      <Badge v-if="hasCnameDelegation(cert)" variant="default" size="xs">
                        <Link2 class="mr-0.5 h-2.5 w-2.5" />
                        CNAME 委派
                      </Badge>
                      <Badge v-if="certDriftCountMap[cert.id]" variant="warn" size="xs">
                        <AlertTriangle class="mr-0.5 h-2.5 w-2.5" />
                        观测漂移 {{ certDriftCountMap[cert.id] }}
                      </Badge>
                    </div>

                    <div class="flex flex-wrap items-center gap-1">
                      <Badge
                        v-for="dom in cert.domains.slice(0, 4)"
                        :key="dom"
                        :variant="dom.startsWith('*.') ? 'outline' : 'secondary'"
                        size="xs"
                        mono
                      >
                        {{ dom }}
                      </Badge>
                      <span v-if="cert.domains.length > 4" class="text-[10.5px] text-ink-muted">
                        +{{ cert.domains.length - 4 }} 个域名
                      </span>
                    </div>
                  </div>

                  <Badge :variant="getCertStatusMeta(cert.status).variant" size="xs" class="shrink-0">
                    {{ getCertStatusMeta(cert.status).label }}
                  </Badge>
                </div>

                <div class="grid grid-cols-2 gap-2 rounded-md border border-border/60 bg-muted/20 px-2.5 py-2 text-[11px]">
                  <div>
                    <div class="text-ink-muted">到期倒计时</div>
                    <div
                      class="font-mono-num mt-0.5 flex flex-wrap items-center gap-1 font-medium"
                      :class="
                        cert.daysLeft === null
                          ? 'text-ink-muted'
                          : cert.daysLeft < 0
                            ? 'text-status-danger'
                            : cert.daysLeft <= cert.renewBeforeDays
                              ? 'text-status-warn'
                              : 'text-ink'
                      "
                    >
                      <span>{{
                        cert.daysLeft === null
                          ? '尚未签发'
                          : cert.daysLeft < 0
                            ? `已过期 ${Math.abs(cert.daysLeft)} 天`
                            : `剩余 ${cert.daysLeft} 天`
                      }}</span>
                      <Badge :variant="cert.autoRenew ? 'outline' : 'secondary'" size="xs">
                        {{ cert.autoRenew ? `自动续期 · 提前 ${cert.renewBeforeDays} 天` : '手动续期' }}
                      </Badge>
                    </div>
                  </div>
                  <div>
                    <div class="text-ink-muted">算法 / 部署目标</div>
                    <div class="font-mono-num mt-0.5 flex flex-wrap items-center gap-1 text-ink">
                      <span>
                        {{ getCertKeyAlgoLabel(cert.keyAlgorithm) }} ·
                        {{ cert.targetSummary.total > 0 ? `${cert.targetSummary.synced}/${cert.targetSummary.total} 目标` : '仅托管' }}
                      </span>
                      <Badge v-if="cert.targetSummary.pendingCatchup > 0" variant="warn" size="xs" mono>
                        待补发 {{ cert.targetSummary.pendingCatchup }}
                      </Badge>
                      <Badge v-if="cert.targetSummary.failed > 0" variant="danger" size="xs" mono>
                        下发失败 {{ cert.targetSummary.failed }}
                      </Badge>
                    </div>
                  </div>
                  <div v-if="cert.lastError" class="col-span-2 space-y-0.5 text-status-danger">
                    <div class="truncate" :title="cert.lastError">
                      最近异常：{{ cert.lastError }}
                    </div>
                    <div
                      v-if="cert.consecutiveFailures > 0 || cert.nextRetryAt"
                      class="font-mono-num text-[10.5px] text-status-warn"
                    >
                      连续失败 {{ cert.consecutiveFailures }} 次
                      <template v-if="cert.nextRetryAt">
                        · 下次退避重试 {{ formatTimeShort(cert.nextRetryAt) }}
                      </template>
                    </div>
                  </div>
                </div>

                <div class="mt-auto flex flex-wrap items-center justify-between gap-2 border-t border-border/70 pt-2">
                  <span class="font-mono-num text-[10.5px] text-ink-faint">
                    {{
                      cert.lastIssuedAt
                        ? `签发于 ${formatTimeShort(cert.lastIssuedAt)}`
                        : `创建于 ${formatTimeShort(cert.createdAt)}`
                    }}
                  </span>

                  <div class="flex flex-wrap items-center gap-1">
                    <Button
                      size="xs"
                      variant="ghost"
                      class="h-6 gap-1 px-1.5 text-[11px]"
                      :disabled="certStore.isIssuingCert(cert.id)"
                      @click="handleQuickIssue(cert)"
                    >
                      <RefreshCw v-if="certStore.isIssuingCert(cert.id)" class="h-3 w-3 animate-spin" />
                      <RotateCcw v-else-if="cert.hasCertificate && cert.status === 'issued'" class="h-3 w-3" />
                      <Play v-else class="h-3 w-3" />
                      <span>
                        {{
                          certStore.isIssuingCert(cert.id)
                            ? '签发中…'
                            : cert.hasCertificate && cert.status === 'issued'
                              ? '重签'
                              : '签发'
                        }}
                      </span>
                    </Button>

                    <Button
                      v-if="pendingBindTarget"
                      size="xs"
                      variant="default"
                      class="h-6 gap-1 px-2 text-[11px]"
                      @click="openDetailCertSheet(cert, pendingBindTarget)"
                    >
                      <Link2 class="h-3 w-3" />
                      <span>绑定到此证书</span>
                    </Button>

                    <Button
                      size="xs"
                      variant="ghost"
                      class="h-6 gap-1 px-1.5 text-[11px]"
                      @click="openDetailCertSheet(cert)"
                    >
                      <Eye class="h-3 w-3" />
                      <span>详情 / 目标</span>
                    </Button>

                    <Button
                      size="xs"
                      variant="ghost"
                      class="h-6 gap-1 px-1.5 text-[11px]"
                      @click="openEditCertSheet(cert)"
                    >
                      <Pencil class="h-3 w-3" />
                      <span>编辑</span>
                    </Button>

                    <Button
                      size="xs"
                      variant="ghost"
                      class="h-6 gap-1 px-1.5 text-[11px] text-ink-muted hover:bg-status-danger-bg hover:text-status-danger"
                      @click="certStore.requestDeleteCertificate(cert, () => handleCertDeleted(cert.id))"
                    >
                      <Trash2 class="h-3 w-3" />
                      <span>删除</span>
                    </Button>
                  </div>
                </div>
              </div>
            </InkCard>
          </div>
        </TabsContent>

        <!-- ==================== Tab 2: 多 ACME 账户管理 ==================== -->
        <TabsContent value="acme" class="mt-3 space-y-3">
          <div class="flex items-center gap-2 rounded-md border border-border bg-muted/35 px-3 py-2 text-[11px] text-ink-2">
            <Lock class="h-3.5 w-3.5 shrink-0 text-ink-muted" />
            <span>
              支持 Let's Encrypt（生产 / Staging）、ZeroSSL（EAB）、Google Trust Services（EAB）及自定义 HTTPS Directory URL；账户私钥与 EAB HMAC 密钥全部加密落库，仅展示脱敏掩码。
            </span>
          </div>

          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="font-mono-num text-xs font-medium text-ink-2">
              已配置 <strong class="text-ink">{{ acmeAccounts.length }}</strong> 个 ACME 账户
            </span>

            <Button
              size="xs"
              variant="default"
              @click="acmeFormMode === 'create' ? closeAcmeForm() : openCreateAcmeForm('letsencrypt')"
            >
              <X v-if="acmeFormMode === 'create'" class="h-3 w-3" />
              <Plus v-else class="h-3 w-3" />
              <span>{{ acmeFormMode === 'create' ? '收起表单' : '添加 ACME 账户' }}</span>
            </Button>
          </div>

          <div
            v-if="certStore.acmeLoadError.value"
            class="flex items-start gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-xs text-status-danger"
          >
            <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
            <span>{{ certStore.acmeLoadError.value }}</span>
          </div>

          <!-- Add / Edit ACME Account Form -->
          <form
            v-if="acmeFormMode !== null"
            class="space-y-3 rounded-lg border border-[var(--ll-marker-border)] bg-card p-4 text-xs shadow-[var(--ll-shadow-sm)]"
            @submit.prevent="handleSaveAcmeAccount"
          >
            <div class="flex items-center justify-between gap-2">
              <span class="text-[13px] font-semibold text-ink">
                {{ acmeFormMode === 'edit' ? `编辑 ACME 账户 · ${editingAcme?.name}` : '添加 ACME 账户' }}
              </span>
              <button
                type="button"
                class="inline-flex h-5 w-5 cursor-pointer items-center justify-center rounded text-ink-muted hover:bg-muted hover:text-ink"
                aria-label="关闭 ACME 表单"
                @click="closeAcmeForm"
              >
                <X class="h-3.5 w-3.5" />
              </button>
            </div>

            <!-- CA Provider selector -->
            <div class="space-y-1.5">
              <span class="text-[11px] font-medium text-ink-muted">证书颁发机构（CA）</span>
              <div
                role="group"
                aria-label="选择 ACME CA"
                class="grid grid-cols-2 gap-1.5 rounded-[6px] border border-border bg-[var(--ds-gray-100)] p-1 sm:grid-cols-5"
              >
                <button
                  v-for="ca in CA_PROVIDER_LIST"
                  :key="ca"
                  type="button"
                  :disabled="acmeFormMode === 'edit'"
                  class="flex h-7 cursor-pointer items-center justify-center rounded-[4px] px-2 text-xs font-medium transition-all disabled:cursor-not-allowed disabled:opacity-65"
                  :class="
                    acmeProvider === ca
                      ? 'bg-card text-ink shadow-[var(--ds-shadow-small)]'
                      : 'text-ink-muted hover:text-ink'
                  "
                  @click="selectAcmeProvider(ca)"
                >
                  <span class="truncate">{{ ACME_CA_META[ca].shortLabel }}</span>
                </button>
              </div>
              <p class="text-[11px] text-ink-muted">{{ currentCaMeta.description }}</p>
            </div>

            <div class="grid gap-3 sm:grid-cols-2">
              <label class="block space-y-1">
                <span class="text-[11px] font-medium text-ink-muted">联系邮箱（必填）</span>
                <Input
                  v-model="acmeEmail"
                  type="email"
                  size="sm"
                  placeholder="例如：ops@example.com"
                />
              </label>

              <label class="block space-y-1">
                <span class="text-[11px] font-medium text-ink-muted">账户名称（留空自动生成）</span>
                <Input
                  v-model="acmeName"
                  size="sm"
                  :placeholder="`例如：${currentCaMeta.label}`"
                />
              </label>
            </div>

            <!-- Directory URL -->
            <label class="block space-y-1">
              <span class="text-[11px] font-medium text-ink-muted">
                ACME Directory URL（强制 https://）
              </span>
              <Input
                v-model="acmeDirectoryUrl"
                size="sm"
                mono
                :disabled="acmeProvider !== 'custom'"
                placeholder="https://acme.example.com/directory"
              />
            </label>

            <!-- EAB Credentials -->
            <div
              v-if="showEabFields"
              class="space-y-2.5 rounded-md border border-border/80 bg-muted/20 p-3"
            >
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span class="text-[11.5px] font-medium text-ink">
                  External Account Binding (EAB)
                  <span class="text-ink-muted">
                    {{ currentCaMeta.requiresEab ? '（必填）' : '（可选）' }}
                  </span>
                </span>
                <Badge
                  v-if="acmeFormMode === 'edit' && editingAcme?.hasEabHmacKey && editingAcme.eabHmacKeyMasked"
                  variant="secondary"
                  size="xs"
                  mono
                >
                  已保存 HMAC {{ editingAcme.eabHmacKeyMasked }}
                </Badge>
              </div>

              <div class="grid gap-2.5 sm:grid-cols-2">
                <label class="block space-y-1">
                  <span class="text-[11px] font-medium text-ink-muted">EAB KID</span>
                  <Input
                    v-model="acmeEabKid"
                    size="sm"
                    mono
                    placeholder="输入 EAB Key Identifier"
                  />
                </label>

                <label class="block space-y-1">
                  <span class="text-[11px] font-medium text-ink-muted">EAB HMAC 密钥</span>
                  <Input
                    v-model="acmeEabHmacKey"
                    type="password"
                    size="sm"
                    mono
                    :placeholder="
                      acmeFormMode === 'edit' && editingAcme?.hasEabHmacKey
                        ? '留空保持原 EAB HMAC 密钥不变'
                        : '输入 Base64URL EAB HMAC Key'
                    "
                  />
                </label>
              </div>
            </div>

            <div class="flex items-center justify-between rounded-md border border-border/80 bg-muted/25 px-3 py-2">
              <span class="text-xs font-medium text-ink">设为默认签发 ACME 账户</span>
              <Switch
                :model-value="acmeIsDefault"
                aria-label="设为默认 ACME 账户"
                @update:model-value="acmeIsDefault = $event"
              />
            </div>

            <p v-if="acmeFormError" class="text-[11px] text-status-danger">{{ acmeFormError }}</p>

            <div class="flex items-center justify-end gap-1.5 border-t border-border pt-2.5">
              <Button type="button" size="xs" variant="ghost" @click="closeAcmeForm">取消</Button>
              <Button type="submit" size="xs" variant="default" :disabled="acmeFormSaving">
                <RefreshCw v-if="acmeFormSaving" class="h-3 w-3 animate-spin" />
                <Save v-else class="h-3 w-3" />
                <span>{{ acmeFormSaving ? '保存中…' : '保存账户' }}</span>
              </Button>
            </div>
          </form>

          <!-- ACME Account Cards -->
          <div
            v-if="certStore.isLoadingAcmeAccounts.value && acmeAccounts.length === 0"
            class="flex items-center gap-2 py-6 text-xs text-ink-muted"
          >
            <RefreshCw class="h-3.5 w-3.5 animate-spin" />
            <span>正在加载 ACME 账户…</span>
          </div>

          <div
            v-else-if="acmeAccounts.length > 0"
            class="grid grid-cols-1 gap-3 lg:grid-cols-2"
          >
            <InkCard
              v-for="acct in acmeAccounts"
              :key="acct.id"
              :seed="`acme-acct:${acct.id}`"
              density="crisp"
              padding="sm"
              :selected="editingAcme?.id === acct.id"
            >
              <div class="flex h-full flex-col gap-2 text-xs">
                <div class="flex items-start justify-between gap-2">
                  <div class="min-w-0 flex-1 space-y-1">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <span
                        class="inline-flex shrink-0 items-center rounded border px-1.5 py-0.5 text-[10.5px] font-medium leading-none"
                        :class="getAcmeCaBadgeClass(acct.caProvider)"
                      >
                        {{ getAcmeCaLabel(acct.caProvider) }}
                      </span>
                      <span class="min-w-0 truncate text-[13px] font-semibold text-ink" :title="acct.name">
                        {{ acct.name }}
                      </span>
                      <Badge v-if="acct.isDefault" variant="ok" size="xs" class="shrink-0">
                        默认
                      </Badge>
                    </div>

                    <div class="font-mono-num truncate text-[11px] text-ink-2" :title="acct.email">
                      {{ acct.email }}
                    </div>
                  </div>

                  <Badge :variant="acmeStatusMeta(acct.status).variant" size="xs" class="shrink-0">
                    {{ acmeStatusMeta(acct.status).label }}
                  </Badge>
                </div>

                <div class="space-y-1 rounded-md border border-border/60 bg-muted/20 px-2.5 py-2 text-[11px]">
                  <div class="flex items-center gap-1.5 text-ink-muted">
                    <span class="shrink-0">Directory:</span>
                    <span class="font-mono-num min-w-0 truncate text-ink-2" :title="acct.directoryUrl">
                      {{ acct.directoryUrl }}
                    </span>
                  </div>
                  <div class="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-ink-muted">
                    <span class="inline-flex items-center gap-1">
                      <KeyRound class="h-3 w-3 text-ink-faint" />
                      <span class="font-mono-num text-ink-2">{{ acct.accountKeyMasked || '已加密存储' }}</span>
                    </span>
                    <span v-if="acct.eabKid" class="font-mono-num text-ink-2">
                      EAB: {{ acct.eabKid }} ({{ acct.eabHmacKeyMasked || '已加密' }})
                    </span>
                    <span class="font-mono-num text-ink-2">
                      关联 {{ acct.certificateCount }} 张证书
                    </span>
                  </div>
                  <p v-if="acct.lastError" class="break-words text-status-danger">
                    {{ acct.lastError }}
                  </p>
                </div>

                <div class="mt-auto flex flex-wrap items-center justify-between gap-2 border-t border-border/70 pt-2">
                  <span class="font-mono-num text-[10.5px] text-ink-faint">
                    创建于 {{ formatTimeShort(acct.createdAt) }}
                  </span>

                  <div class="flex flex-wrap items-center gap-1">
                    <Button
                      v-if="!acct.isDefault"
                      size="xs"
                      variant="ghost"
                      class="h-6 gap-1 px-1.5 text-[11px]"
                      @click="handleSetDefaultAcme(acct)"
                    >
                      <Star class="h-3 w-3" />
                      <span>设为默认</span>
                    </Button>

                    <Button
                      size="xs"
                      variant="ghost"
                      class="h-6 gap-1 px-1.5 text-[11px]"
                      @click="openEditAcmeForm(acct)"
                    >
                      <Pencil class="h-3 w-3" />
                      <span>编辑</span>
                    </Button>

                    <Button
                      size="xs"
                      variant="ghost"
                      class="h-6 gap-1 px-1.5 text-[11px] text-ink-muted hover:bg-status-danger-bg hover:text-status-danger"
                      @click="handleDeleteAcme(acct)"
                    >
                      <Trash2 class="h-3 w-3" />
                      <span>删除</span>
                    </Button>
                  </div>
                </div>
              </div>
            </InkCard>
          </div>
        </TabsContent>

        <!-- ==================== Tab 3: 共享 DNS 账号池 ==================== -->
        <TabsContent value="dns" class="mt-3 space-y-3">
          <DnsAccountManager
            :active="activeTab === 'dns'"
            :show-sync-action="isDomainsEnabled"
            layout="grid"
          />
        </TabsContent>
      </Tabs>

      <!-- 新建 / 编辑托管证书抽屉 -->
      <ManagedCertificateFormSheet
        :open="formSheetOpen"
        :editing-cert="editingCert"
        :prefill="formPrefill"
        :acme-accounts="acmeAccounts"
        :dns-accounts="dnsAccounts"
        @update:open="(v) => { formSheetOpen = v; if (!v) formPrefill = null }"
        @saved="handleCertSaved"
      />

      <!-- 托管证书详情与执行历史 / PEM 导出抽屉 -->
      <ManagedCertificateDetailSheet
        :open="detailSheetOpen"
        :cert="selectedCert"
        :initial-target-prefill="activeTargetPrefill"
        @update:open="(v) => { detailSheetOpen = v; if (!v) activeTargetPrefill = null }"
        @edit="(c) => { detailSheetOpen = false; openEditCertSheet(c) }"
        @deleted="handleCertDeleted"
        @target-prefill-consumed="handleTargetPrefillConsumed"
      />
    </template>
  </div>
</template>
