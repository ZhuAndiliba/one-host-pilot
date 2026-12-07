<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowUpRight,
  CalendarClock,
  Clock,
  CloudDownload,
  Globe,
  PlugZap,
  RefreshCw,
  RotateCcw,
  Search,
  Server,
  Settings2,
  ShieldCheck,
} from 'lucide-vue-next'
import { InkBadge, InkCard, type InkCardStatus } from '@/components/looseleaf'
import { Badge, Button, Input, Select, Sheet, Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui'
import EndpointDetailPanel from '@/components/domains/EndpointDetailPanel.vue'
import RegisteredDomainDetailPanel from '@/components/domains/RegisteredDomainDetailPanel.vue'
import PluginSettingsSheet from '@/components/plugins/PluginSettingsSheet.vue'
import {
  evaluateCertificateObservationDrift,
  matchCertificatesForEndpoint,
  matchCertificatesForRegisteredDomain,
  type CertificateObservationDrift,
} from '@/components/certificates/certificateObservation'
import {
  cleanRegistrarDisplay,
  formatObservedTime,
  formatTlsDaysLeft,
  getDnsProviderBadgeClass,
  getDnsProviderShortLabel,
  getDomainDnsStatus,
  getEndpointAlertReason,
  getEndpointDnsStatusMeta,
  getEndpointHealthMeta,
  getEndpointSortPriority,
  hasKnownDomainExpiry,
  isDomainExpiringSoon,
  isEndpointAttention,
  type EndpointAlertReason,
} from '@/components/domains/domainFormat'
import { getCertStatusMeta, useCertificatesStore } from '@/stores/certificates'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import type { HostnameEndpoint, ManagedCertificateDTO, RegisteredDomain } from '@/types/domain'

const route = useRoute()
const router = useRouter()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()
const certStore = useCertificatesStore()

const isDomainsEnabled = computed(() => pluginStore.isEnabled('domains'))
const isCertificatesEnabled = computed(() => pluginStore.isEnabled('certificates'))
const hasPendingConfirm = computed(() => opsStore.pendingAction.value !== null)

type DomainsTab = 'domains' | 'endpoints'
type DomOwnershipFilter = 'all' | 'managed' | 'external' | 'expiring'
type EpHealthFilter = 'all' | 'attention' | 'ok'

const DOM_OWNERSHIP_FILTERS = new Set<DomOwnershipFilter>(['all', 'managed', 'external', 'expiring'])
const EP_HEALTH_FILTERS = new Set<EpHealthFilter>(['all', 'attention', 'ok'])

function readQueryString(val: unknown): string {
  if (typeof val === 'string') return val.trim()
  if (Array.isArray(val) && typeof val[0] === 'string') return val[0].trim()
  return ''
}

function parseDomFilter(raw: string): DomOwnershipFilter {
  return DOM_OWNERSHIP_FILTERS.has(raw as DomOwnershipFilter)
    ? (raw as DomOwnershipFilter)
    : 'all'
}

function parseEpFilter(raw: string): EpHealthFilter {
  return EP_HEALTH_FILTERS.has(raw as EpHealthFilter)
    ? (raw as EpHealthFilter)
    : 'all'
}

// 默认进入「我的域名」页签，第二页签「站点观测」
const activeTab = ref<DomainsTab>('domains')
const selectedDomainId = ref<string>('')
const selectedEndpointId = ref<string>('')
const detailDrawerOpen = ref<boolean>(false)
const providerConfigOpen = ref<boolean>(false)
const syncNeedsConfigHint = ref<string | null>(null)

const allDomains = computed(() => opsStore.registeredDomains.value)
const allEndpoints = computed(() => opsStore.hostnameEndpoints.value)
const dnsAccounts = computed(() => opsStore.dnsAccounts.value)
const allManagedCerts = computed(() => certStore.managedCertificates.value)

onMounted(() => {
  if (isDomainsEnabled.value) {
    void opsStore.refreshDnsAccounts()
  }
  if (isCertificatesEnabled.value && certStore.managedCertificates.value.length === 0) {
    void certStore.refreshCertificates()
  }
})

watch(isCertificatesEnabled, (enabled) => {
  if (enabled && certStore.managedCertificates.value.length === 0) {
    void certStore.refreshCertificates()
  }
})

interface DomainCertSummary {
  certCount: number
  primaryCert: ManagedCertificateDTO | null
  driftCount: number
  hasSevereDrift: boolean
}

const domainCertSummaryMap = computed<Record<string, DomainCertSummary>>(() => {
  if (!isCertificatesEnabled.value) return {}
  const map: Record<string, DomainCertSummary> = {}
  const certs = allManagedCerts.value
  for (const dom of allDomains.value) {
    const matched = matchCertificatesForRegisteredDomain(certs, dom)
    const eps = opsStore.getEndpointsByDomain(dom.id)
    let driftCount = 0
    let hasSevereDrift = false
    for (const ep of eps) {
      const epCert = matchCertificatesForEndpoint(certs, ep)[0]
      if (!epCert) continue
      const drift = evaluateCertificateObservationDrift(epCert, {
        daysLeft: ep.tlsDaysLeft,
        tlsStatus: ep.tlsStatus,
        expectedHostname: ep.fqdn,
      })
      if (drift.drifted) {
        driftCount += 1
        if (drift.severity === 'danger') hasSevereDrift = true
      }
    }
    map[dom.id] = {
      certCount: matched.length,
      primaryCert: matched[0] ?? null,
      driftCount,
      hasSevereDrift,
    }
  }
  return map
})

function requestManagedCertForDomain(dom: RegisteredDomain) {
  const query: Record<string, string> = {
    action: 'create',
    domain: dom.domain,
    registeredDomainId: dom.id,
    wildcard: '1',
    source: 'domains',
  }
  if (dom.providerAccountId) {
    query.dnsAccountId = dom.providerAccountId
  }
  void router.push({ path: '/certificates', query })
}

function goToManagedCertificate(certId: string) {
  void router.push({ path: '/certificates', query: { cert: certId } })
}

// 我的域名筛选
const domOwnershipFilter = ref<DomOwnershipFilter>('all')
const domAccountFilter = ref<string>('all')
const domSearchQuery = ref<string>('')

const hasDomFilters = computed(
  () =>
    domOwnershipFilter.value !== 'all' ||
    domAccountFilter.value !== 'all' ||
    domSearchQuery.value.trim() !== '',
)

function syncRouteQuery(options?: { clearSelection?: boolean }) {
  const nextQuery: Record<string, string> = {}
  for (const [k, v] of Object.entries(route.query)) {
    if (k === 'tab' || k === 'filter') continue
    if (options?.clearSelection && (k === 'domain' || k === 'endpoint')) continue
    const str = readQueryString(v)
    if (str) nextQuery[k] = str
  }

  const activeFilter =
    activeTab.value === 'endpoints' ? epHealthFilter.value : domOwnershipFilter.value

  if (activeTab.value === 'endpoints') {
    nextQuery.tab = 'endpoints'
  } else if (activeFilter !== 'all') {
    nextQuery.tab = 'domains'
  }

  if (activeFilter !== 'all') {
    nextQuery.filter = activeFilter
  }

  const changed =
    readQueryString(route.query.tab) !== (nextQuery.tab ?? '') ||
    readQueryString(route.query.filter) !== (nextQuery.filter ?? '') ||
    readQueryString(route.query.domain) !== (nextQuery.domain ?? '') ||
    readQueryString(route.query.endpoint) !== (nextQuery.endpoint ?? '')

  if (changed) {
    void router.replace({ query: nextQuery })
  }
}

function setDomOwnershipFilter(next: DomOwnershipFilter) {
  domOwnershipFilter.value = next
  syncRouteQuery()
}

function resetDomFilters() {
  domOwnershipFilter.value = 'all'
  domAccountFilter.value = 'all'
  domSearchQuery.value = ''
  syncRouteQuery()
}

const filteredDomains = computed<RegisteredDomain[]>(() => {
  const kw = domSearchQuery.value.trim().toLowerCase()
  return allDomains.value
    .filter((dom) => {
      const dns = getDomainDnsStatus(dom)
      if (domOwnershipFilter.value === 'managed' && !dns.managed) return false
      if (domOwnershipFilter.value === 'external' && dns.managed) return false
      if (domOwnershipFilter.value === 'expiring' && !isDomainExpiringSoon(dom)) return false
      if (domAccountFilter.value !== 'all' && dom.providerAccountId !== domAccountFilter.value) {
        return false
      }

      if (kw) {
        const hay = `${dom.domain} ${dom.registrar} ${dom.providerAccountName ?? ''} ${dom.nameservers.join(' ')} ${dns.badge} ${dns.hint}`.toLowerCase()
        if (!hay.includes(kw)) return false
      }
      return true
    })
    .sort((a, b) => {
      const aManaged = getDomainDnsStatus(a).managed ? 0 : 1
      const bManaged = getDomainDnsStatus(b).managed ? 0 : 1
      if (aManaged !== bManaged) return aManaged - bManaged
      return a.domain.localeCompare(b.domain)
    })
})

// 站点观测筛选
const epDomainFilter = ref<string>('all')
const epHealthFilter = ref<EpHealthFilter>('all')
const epSearchQuery = ref<string>('')

const hasEpFilters = computed(
  () =>
    epDomainFilter.value !== 'all' ||
    epHealthFilter.value !== 'all' ||
    epSearchQuery.value.trim() !== '',
)

function setEpHealthFilter(next: EpHealthFilter) {
  epHealthFilter.value = next
  syncRouteQuery()
}

function resetEpFilters() {
  epDomainFilter.value = 'all'
  epHealthFilter.value = 'all'
  epSearchQuery.value = ''
  syncRouteQuery()
}

const filteredEndpoints = computed<HostnameEndpoint[]>(() => {
  const kw = epSearchQuery.value.trim().toLowerCase()
  return allEndpoints.value
    .filter((ep) => {
      if (epDomainFilter.value !== 'all' && ep.registeredDomainId !== epDomainFilter.value) {
        return false
      }
      if (epHealthFilter.value === 'attention') {
        if (!isEndpointAttention(ep)) return false
      } else if (epHealthFilter.value === 'ok') {
        if (ep.endpointHealth !== 'ok') return false
      }

      if (kw) {
        const dom = opsStore.registeredDomainById(ep.registeredDomainId)
        const host = ep.linkedHostId ? opsStore.serverById(ep.linkedHostId) : undefined
        const dnsLabel = getEndpointDnsStatusMeta(ep).badgeLabel
        const reasonText = getEndpointAlertReason(ep).text
        const hay = `${ep.fqdn} ${ep.expectedValue} ${ep.observedValue ?? ''} ${dnsLabel} ${reasonText} ${dom?.domain ?? ''} ${host?.name ?? ''}`.toLowerCase()
        if (!hay.includes(kw)) return false
      }
      return true
    })
    .sort((a, b) => {
      const priorityDiff = getEndpointSortPriority(a) - getEndpointSortPriority(b)
      if (priorityDiff !== 0) return priorityDiff
      return a.fqdn.localeCompare(b.fqdn)
    })
})

interface EndpointCardView {
  ep: HostnameEndpoint
  health: ReturnType<typeof getEndpointHealthMeta>
  cardStatus: InkCardStatus
  reason: EndpointAlertReason
  reasonTooltip: string
  observedLabel: string
  compactProbe: string
  hostName: string
  managedCert: ManagedCertificateDTO | null
  certDrift: CertificateObservationDrift | null
}

const filteredEndpointCards = computed<EndpointCardView[]>(() =>
  filteredEndpoints.value.map((ep) => {
    const health = getEndpointHealthMeta(ep.endpointHealth)
    const reason = getEndpointAlertReason(ep)
    const managedCert = isCertificatesEnabled.value
      ? (matchCertificatesForEndpoint(allManagedCerts.value, ep)[0] ?? null)
      : null
    const certDrift = managedCert
      ? evaluateCertificateObservationDrift(managedCert, {
          daysLeft: ep.tlsDaysLeft,
          tlsStatus: ep.tlsStatus,
          expectedHostname: ep.fqdn,
        })
      : null

    const cardStatus: InkCardStatus =
      ep.endpointHealth === 'error'
        ? 'danger'
        : ep.endpointHealth === 'degraded'
          ? 'degraded'
          : reason.isAlert
            ? reason.tone === 'danger'
              ? 'danger'
              : 'degraded'
            : certDrift?.drifted
              ? certDrift.severity === 'danger'
                ? 'danger'
                : 'degraded'
              : health.cardStatus

    const observedLabel = ep.observedAt?.trim() ? formatObservedTime(ep.observedAt) : '尚未探测'
    const probeParts: string[] = []
    if (reason.isAlert) {
      if (ep.httpStatus !== null) probeParts.push(`HTTP ${ep.httpStatus}`)
      if (ep.tlsDaysLeft !== null && Number.isFinite(ep.tlsDaysLeft)) {
        probeParts.push(`TLS ${formatTlsDaysLeft(ep.tlsDaysLeft)}`)
      }
    }

    const hostName = ep.linkedHostId
      ? (opsStore.serverById(ep.linkedHostId)?.name ?? ep.linkedHostId)
      : '外部入口'

    return {
      ep,
      health,
      cardStatus,
      reason,
      reasonTooltip: reason.allReasons?.join('；') ?? reason.text,
      observedLabel,
      compactProbe: probeParts.join(' · '),
      hostName,
      managedCert,
      certDrift,
    }
  }),
)

const stats = computed(() => {
  const managedDomCount = allDomains.value.filter((d) => getDomainDnsStatus(d).managed).length
  const externalDomCount = allDomains.value.length - managedDomCount
  const expiringDomCount = allDomains.value.filter((d) => isDomainExpiringSoon(d)).length
  const epIssues = allEndpoints.value.filter((ep) => isEndpointAttention(ep)).length
  return {
    totalDomains: allDomains.value.length,
    managedDomCount,
    externalDomCount,
    expiringDomCount,
    totalEndpoints: allEndpoints.value.length,
    epIssues,
  }
})

const selectedDomain = computed<RegisteredDomain | undefined>(() =>
  selectedDomainId.value ? opsStore.registeredDomainById(selectedDomainId.value) : undefined,
)

const selectedEndpoint = computed<HostnameEndpoint | undefined>(() =>
  selectedEndpointId.value ? opsStore.endpointById(selectedEndpointId.value) : undefined,
)

// URL 双向同步：?tab=...&filter=... 与 ?domain=<id> / ?endpoint=<id> 深链
watch(
  () => route.query,
  (query) => {
    const qTab = readQueryString(query.tab)
    const qFilter = readQueryString(query.filter)
    const qDom = readQueryString(query.domain)
    const qEp = readQueryString(query.endpoint)

    // 无任何查询参数（如点击侧栏「域名资产」名称）时恢复全部未筛选默认视图
    if (!qTab && !qFilter && !qDom && !qEp) {
      activeTab.value = 'domains'
      domOwnershipFilter.value = 'all'
      epHealthFilter.value = 'all'
      if (detailDrawerOpen.value && !hasPendingConfirm.value) {
        detailDrawerOpen.value = false
      }
      return
    }

    if (qTab === 'endpoints') {
      activeTab.value = 'endpoints'
      epHealthFilter.value = parseEpFilter(qFilter)
    } else if (qTab === 'domains') {
      activeTab.value = 'domains'
      domOwnershipFilter.value = parseDomFilter(qFilter)
    } else if (qFilter) {
      if (qFilter === 'attention' || qFilter === 'ok') {
        activeTab.value = 'endpoints'
        epHealthFilter.value = qFilter
      } else {
        activeTab.value = 'domains'
        domOwnershipFilter.value = parseDomFilter(qFilter)
      }
    }

    if (qEp) {
      if (!qTab) activeTab.value = 'endpoints'
      if (allEndpoints.value.some((e) => e.id === qEp)) {
        activeTab.value = 'endpoints'
        selectedEndpointId.value = qEp
        detailDrawerOpen.value = true
      }
    } else if (qDom) {
      if (!qTab) activeTab.value = 'domains'
      if (allDomains.value.some((d) => d.id === qDom)) {
        activeTab.value = 'domains'
        selectedDomainId.value = qDom
        detailDrawerOpen.value = true
      }
    } else if (detailDrawerOpen.value && !hasPendingConfirm.value) {
      detailDrawerOpen.value = false
    }
  },
  { immediate: true },
)

watch(
  [allDomains, allEndpoints],
  () => {
    const qEp = readQueryString(route.query.endpoint)
    const qDom = readQueryString(route.query.domain)
    if (
      qEp &&
      (!detailDrawerOpen.value || selectedEndpointId.value !== qEp) &&
      allEndpoints.value.some((e) => e.id === qEp)
    ) {
      activeTab.value = 'endpoints'
      selectedEndpointId.value = qEp
      detailDrawerOpen.value = true
    } else if (
      qDom &&
      (!detailDrawerOpen.value || selectedDomainId.value !== qDom) &&
      allDomains.value.some((d) => d.id === qDom)
    ) {
      activeTab.value = 'domains'
      selectedDomainId.value = qDom
      detailDrawerOpen.value = true
    }
  },
)

function clearUrlSelection() {
  if (!route.query.domain && !route.query.endpoint) return
  const nextQuery = { ...route.query }
  delete nextQuery.domain
  delete nextQuery.endpoint
  if (activeTab.value === 'endpoints' && !readQueryString(nextQuery.tab)) {
    nextQuery.tab = 'endpoints'
  }
  void router.replace({ query: nextQuery })
}

function openDomainDrawer(dom: RegisteredDomain) {
  selectedDomainId.value = dom.id
  detailDrawerOpen.value = true
  const nextQuery = { ...route.query }
  delete nextQuery.endpoint
  nextQuery.domain = dom.id
  if (readQueryString(route.query.domain) !== dom.id || route.query.endpoint) {
    void router.replace({ query: nextQuery })
  }
}

function openEndpointDrawer(ep: HostnameEndpoint) {
  selectedEndpointId.value = ep.id
  detailDrawerOpen.value = true
  const nextQuery = { ...route.query }
  delete nextQuery.domain
  nextQuery.endpoint = ep.id
  if (activeTab.value === 'endpoints' && !readQueryString(nextQuery.tab)) {
    nextQuery.tab = 'endpoints'
  }
  if (
    readQueryString(route.query.endpoint) !== ep.id ||
    route.query.domain ||
    (activeTab.value === 'endpoints' && readQueryString(route.query.tab) !== 'endpoints')
  ) {
    void router.replace({ query: nextQuery })
  }
}

function handleDrawerOpenChange(open: boolean) {
  if (!open && hasPendingConfirm.value) return
  detailDrawerOpen.value = open
  if (!open) {
    clearUrlSelection()
  }
}

function handleTabChange(nextVal: string | number) {
  activeTab.value = nextVal === 'endpoints' ? 'endpoints' : 'domains'
  detailDrawerOpen.value = false
  syncRouteQuery({ clearSelection: true })
}

function jumpToRegisteredDomain(domainId: string) {
  const dom = opsStore.registeredDomainById(domainId)
  if (!dom) return
  activeTab.value = 'domains'
  selectedDomainId.value = dom.id
  detailDrawerOpen.value = true
  const nextQuery: Record<string, string> = { domain: dom.id }
  if (domOwnershipFilter.value !== 'all') {
    nextQuery.tab = 'domains'
    nextQuery.filter = domOwnershipFilter.value
  }
  void router.replace({ query: nextQuery })
}

function jumpToEndpoint(endpointId: string) {
  const ep = opsStore.endpointById(endpointId)
  if (!ep) return
  activeTab.value = 'endpoints'
  selectedEndpointId.value = ep.id
  detailDrawerOpen.value = true
  const nextQuery: Record<string, string> = { tab: 'endpoints', endpoint: ep.id }
  if (epHealthFilter.value !== 'all') {
    nextQuery.filter = epHealthFilter.value
  }
  void router.replace({ query: nextQuery })
}

function handleDiscover() {
  void opsStore.discoverHostAssets()
}

async function handleSyncProviders() {
  syncNeedsConfigHint.value = null
  const res = await opsStore.syncDomainsFromProviders()
  if (!res.ok && res.needsConfig) {
    syncNeedsConfigHint.value =
      res.error ?? '尚未配置域名商凭据，请先配置 Cloudflare、阿里云或腾讯云 / DNSPod。'
  }
}

function handleOpenProviderConfig() {
  syncNeedsConfigHint.value = null
  providerConfigOpen.value = true
}

function goToPlugins() {
  router.push('/plugins')
}

function formatNsCompact(nameservers: string[]): string {
  if (!nameservers || nameservers.length === 0) return ''
  if (nameservers.length === 1) return nameservers[0]
  return `${nameservers[0]} +${nameservers.length - 1}`
}
</script>

<template>
  <div class="mx-auto flex w-full max-w-[1440px] flex-col gap-3">
    <!-- 插件停用状态 -->
    <template v-if="!isDomainsEnabled">
      <header class="flex items-center gap-2 border-b border-border pb-3">
        <Globe class="h-4 w-4 text-ink-muted" />
        <h1 class="font-hand text-[18px] font-semibold tracking-tight text-ink">域名资产</h1>
        <InkBadge status="muted" label="已停用" size="xs" />
      </header>

      <div class="mx-auto mt-6 w-full max-w-lg">
        <InkCard seed="domains-plugin-disabled" status="muted" density="crisp" padding="md">
          <div class="flex flex-col gap-3">
            <div class="flex items-start gap-3">
              <div class="flex h-8 w-8 shrink-0 items-center justify-center rounded-md border border-border bg-muted/50 text-ink-muted">
                <PlugZap class="h-4 w-4" />
              </div>
              <div class="min-w-0">
                <h2 class="text-sm font-semibold text-ink">域名资产已停用</h2>
                <p class="mt-1 text-xs text-ink-muted">
                  插件已停用，历史数据已保留，主机上的服务不受影响。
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

    <!-- 正常视图 -->
    <template v-else>
      <!-- 紧凑页头 -->
      <header class="flex flex-wrap items-center justify-between gap-3 border-b border-border pb-3">
        <div class="flex flex-wrap items-center gap-2.5">
          <Globe class="h-4 w-4 text-foreground" />
          <h1 class="font-hand text-[18px] font-semibold tracking-tight text-ink">域名资产</h1>
          <span class="font-mono-num text-xs text-ink-muted">
            {{ stats.totalDomains }} 个域名 · {{ stats.totalEndpoints }} 个站点
          </span>
        </div>

        <div class="flex flex-wrap items-center gap-1.5">
          <Button
            size="xs"
            variant="outline"
            :disabled="opsStore.isSyncingDomains.value"
            @click="handleSyncProviders"
          >
            <RefreshCw v-if="opsStore.isSyncingDomains.value" class="h-3 w-3 animate-spin" />
            <CloudDownload v-else class="h-3 w-3" />
            <span>{{ opsStore.isSyncingDomains.value ? '同步中…' : '同步域名商' }}</span>
          </Button>

          <Button size="xs" variant="outline" @click="handleOpenProviderConfig">
            <Settings2 class="h-3 w-3" />
            <span>配置域名商</span>
          </Button>

          <Button
            size="xs"
            variant="outline"
            :disabled="opsStore.isDiscovering.value"
            @click="handleDiscover"
          >
            <RefreshCw class="h-3 w-3" :class="opsStore.isDiscovering.value ? 'animate-spin' : ''" />
            <span>{{ opsStore.isDiscovering.value ? '扫描中…' : '扫描主机站点' }}</span>
          </Button>
        </div>
      </header>

      <!-- 未配置域名商快捷提示 -->
      <div
        v-if="syncNeedsConfigHint"
        class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-[var(--ll-warn-border)] bg-status-warn-bg px-3 py-2 text-xs text-ink"
      >
        <div class="flex items-center gap-2">
          <AlertTriangle class="h-3.5 w-3.5 shrink-0 text-status-warn" />
          <span>{{ syncNeedsConfigHint }}</span>
        </div>
        <Button size="xs" variant="outline" @click="handleOpenProviderConfig">
          <Settings2 class="h-3 w-3" />
          <span>配置域名商</span>
        </Button>
      </div>

      <!-- 双页签：我的域名（默认） / 站点观测 -->
      <Tabs :model-value="activeTab" @update:model-value="handleTabChange">
        <TabsList variant="underline">
          <TabsTrigger value="domains">
            <span class="font-hand text-[13.5px]">我的域名</span>
            <Badge variant="secondary" size="xs" mono>{{ stats.totalDomains }}</Badge>
            <Badge v-if="stats.expiringDomCount > 0" variant="warn" size="xs" mono>
              {{ stats.expiringDomCount }} 临期
            </Badge>
          </TabsTrigger>

          <TabsTrigger value="endpoints">
            <span class="font-hand text-[13.5px]">站点观测</span>
            <Badge variant="secondary" size="xs" mono>{{ stats.totalEndpoints }}</Badge>
            <Badge v-if="stats.epIssues > 0" variant="danger" size="xs" mono>
              {{ stats.epIssues }} 异常
            </Badge>
          </TabsTrigger>
        </TabsList>

        <!-- ==================== 页签一：我的域名（3 列卡片网格） ==================== -->
        <TabsContent value="domains">
          <div class="space-y-3">
            <!-- 单行筛选条 -->
            <div v-if="allDomains.length > 0" class="flex flex-wrap items-center justify-between gap-2">
              <div
                role="group"
                aria-label="按 DNS 归属筛选"
                class="inline-flex h-7 items-center rounded-[6px] border border-border bg-[var(--ds-gray-100)] p-0.5"
              >
                <button
                  type="button"
                  class="inline-flex h-5.5 cursor-pointer items-center whitespace-nowrap rounded-[4px] px-2 text-[11px] font-medium transition-colors"
                  :class="
                    domOwnershipFilter === 'all'
                      ? 'bg-card text-foreground shadow-[var(--ds-shadow-small)]'
                      : 'text-muted-foreground hover:text-foreground'
                  "
                  @click="setDomOwnershipFilter('all')"
                >
                  全部 ({{ stats.totalDomains }})
                </button>
                <button
                  type="button"
                  class="inline-flex h-5.5 cursor-pointer items-center whitespace-nowrap rounded-[4px] px-2 text-[11px] font-medium transition-colors"
                  :class="
                    domOwnershipFilter === 'managed'
                      ? 'bg-card text-foreground shadow-[var(--ds-shadow-small)]'
                      : 'text-muted-foreground hover:text-foreground'
                  "
                  @click="setDomOwnershipFilter('managed')"
                >
                  已托管 ({{ stats.managedDomCount }})
                </button>
                <button
                  type="button"
                  class="inline-flex h-5.5 cursor-pointer items-center whitespace-nowrap rounded-[4px] px-2 text-[11px] font-medium transition-colors"
                  :class="
                    domOwnershipFilter === 'external'
                      ? 'bg-card text-foreground shadow-[var(--ds-shadow-small)]'
                      : 'text-muted-foreground hover:text-foreground'
                  "
                  @click="setDomOwnershipFilter('external')"
                >
                  DNS 在外部 ({{ stats.externalDomCount }})
                </button>
                <button
                  v-if="stats.expiringDomCount > 0 || domOwnershipFilter === 'expiring'"
                  type="button"
                  class="inline-flex h-5.5 cursor-pointer items-center whitespace-nowrap rounded-[4px] px-2 text-[11px] font-medium transition-colors"
                  :class="
                    domOwnershipFilter === 'expiring'
                      ? 'bg-status-warn-bg text-status-warn shadow-[var(--ds-shadow-small)]'
                      : 'text-muted-foreground hover:text-foreground'
                  "
                  @click="setDomOwnershipFilter('expiring')"
                >
                  即将到期 ({{ stats.expiringDomCount }})
                </button>
              </div>

              <div class="flex flex-wrap items-center gap-1.5">
                <Select
                  v-if="dnsAccounts.length >= 2"
                  v-model="domAccountFilter"
                  :options="[
                    { value: 'all', label: `全部账号 (${dnsAccounts.length})` },
                    ...dnsAccounts.map((acct) => ({
                      value: acct.id,
                      label: `${acct.name} (${getDnsProviderShortLabel(acct.provider) || acct.provider})`,
                    })),
                  ]"
                  aria-label="按域名商账号筛选"
                  size="sm"
                  class="min-w-[152px]"
                />

                <div class="relative w-48 sm:w-56">
                  <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" />
                  <Input v-model="domSearchQuery" size="sm" placeholder="搜索域名、账号或 NS…" class="pl-8" />
                </div>
                <Button v-if="hasDomFilters" size="xs" variant="ghost" @click="resetDomFilters">
                  <RotateCcw class="h-3 w-3" />
                  <span>重置</span>
                </Button>
              </div>
            </div>

            <!-- 空状态 -->
            <InkCard v-if="allDomains.length === 0" seed="domains-empty-live" density="crisp" padding="md">
              <div class="flex flex-col items-center justify-center gap-2.5 py-8 text-center">
                <p class="text-sm font-semibold text-ink">暂无域名记录</p>
                <p class="text-xs text-ink-muted">
                  配置 Cloudflare / 阿里云 / 腾讯云 / DNSPod 凭据后一键同步域名与解析。
                </p>
                <div class="flex items-center gap-2">
                  <Button size="xs" variant="default" @click="handleOpenProviderConfig">
                    <Settings2 class="h-3 w-3" />
                    <span>配置域名商</span>
                  </Button>
                  <Button size="xs" variant="outline" @click="handleDiscover">
                    <RefreshCw class="h-3 w-3" />
                    <span>扫描主机站点</span>
                  </Button>
                </div>
              </div>
            </InkCard>

            <InkCard v-else-if="filteredDomains.length === 0" seed="domains-empty-filter" density="crisp" padding="md">
              <div class="flex flex-col items-center justify-center gap-2 py-6 text-center">
                <p class="text-xs text-ink-muted">没有匹配的域名。</p>
                <Button size="xs" variant="outline" @click="resetDomFilters">清空筛选</Button>
              </div>
            </InkCard>

            <!-- 3 列域名卡片网格 -->
            <div v-else class="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
              <InkCard
                v-for="dom in filteredDomains"
                :key="dom.id"
                :seed="`dom-card-${dom.id}`"
                density="crisp"
                padding="none"
                interactive
                :selected="detailDrawerOpen && activeTab === 'domains' && selectedDomain?.id === dom.id"
                :status="isDomainExpiringSoon(dom) ? 'danger' : getDomainDnsStatus(dom).managed ? 'ok' : 'none'"
                role="button"
                tabindex="0"
                class="flex h-full flex-col [&>div:last-child]:flex [&>div:last-child]:h-full [&>div:last-child]:flex-1 [&>div:last-child]:flex-col"
                :class="!getDomainDnsStatus(dom).managed && !isDomainExpiringSoon(dom) ? 'opacity-78 hover:opacity-100 bg-card/80' : ''"
                @click="openDomainDrawer(dom)"
                @keydown.enter.prevent="openDomainDrawer(dom)"
                @keydown.space.prevent="openDomainDrawer(dom)"
              >
                <div class="flex flex-1 flex-col gap-2.5 p-3">
                  <!-- Header: 状态点 + 域名 + DNS 归属胶囊 -->
                  <div class="flex items-start justify-between gap-2">
                    <div class="flex min-w-0 items-center gap-1.5">
                      <span
                        class="h-2 w-2 shrink-0 rounded-full"
                        :class="
                          isDomainExpiringSoon(dom)
                            ? 'bg-status-danger'
                            : getDomainDnsStatus(dom).managed
                              ? 'bg-status-ok'
                              : 'bg-ink-faint'
                        "
                      />
                      <h3 class="font-mono-num truncate text-[14px] font-semibold text-ink" :title="dom.domain">
                        {{ dom.domain }}
                      </h3>
                    </div>

                    <span
                      class="inline-flex shrink-0 items-center rounded border px-1.5 py-0.5 text-[10.5px] font-medium leading-none"
                      :class="getDnsProviderBadgeClass(dom)"
                    >
                      {{ getDomainDnsStatus(dom).badge }}
                    </span>
                  </div>

                  <!-- 次行：所属账号 / 注册商 + 外部 DNS 说明 -->
                  <div class="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-[11.5px] text-ink-muted">
                    <span
                      v-if="getDomainDnsStatus(dom).managed && dom.providerAccountName"
                      class="rounded bg-muted/75 px-1.5 py-0.5 text-[10.5px] font-medium text-ink-2"
                    >
                      {{ dom.providerAccountName }}
                    </span>
                    <span v-if="cleanRegistrarDisplay(dom.registrar)">
                      {{ cleanRegistrarDisplay(dom.registrar) }}
                    </span>
                    <template v-if="!getDomainDnsStatus(dom).managed && getDomainDnsStatus(dom).hint">
                      <span v-if="cleanRegistrarDisplay(dom.registrar)" class="text-ink-faint">·</span>
                      <span class="text-ink-2">{{ getDomainDnsStatus(dom).hint }}</span>
                    </template>
                    <template v-if="hasKnownDomainExpiry(dom)">
                      <span class="text-ink-faint">·</span>
                      <span
                        class="font-mono-num inline-flex items-center gap-1"
                        :class="isDomainExpiringSoon(dom) ? 'font-semibold text-status-danger' : ''"
                      >
                        <CalendarClock class="h-3 w-3" />
                        剩 {{ dom.daysUntilExpiry }} 天
                      </span>
                    </template>
                  </div>

                  <!-- 真实 NS 摘要 & 托管证书联动状态 -->
                  <div class="min-h-0 flex-1 space-y-1.5">
                    <div
                      v-if="dom.nameservers.length > 0"
                      class="font-mono-num flex items-center gap-1.5 truncate rounded border border-border/60 bg-muted/25 px-2 py-1 text-[11px] text-ink-2"
                      :title="dom.nameservers.join(', ')"
                    >
                      <Server class="h-3 w-3 shrink-0 text-ink-faint" />
                      <span class="truncate">{{ formatNsCompact(dom.nameservers) }}</span>
                    </div>

                    <div
                      v-if="isCertificatesEnabled"
                      class="flex flex-wrap items-center justify-between gap-1.5 rounded border border-border/60 bg-muted/15 px-2 py-1 text-[10.5px]"
                    >
                      <template v-if="domainCertSummaryMap[dom.id]?.primaryCert">
                        <div class="flex min-w-0 flex-wrap items-center gap-1">
                          <ShieldCheck class="h-3 w-3 shrink-0 text-ink-muted" />
                          <button
                            type="button"
                            class="min-w-0 cursor-pointer truncate font-medium text-ink hover:text-marker hover:underline"
                            :title="`查看托管证书 ${domainCertSummaryMap[dom.id]?.primaryCert?.name}`"
                            @click.stop="goToManagedCertificate(domainCertSummaryMap[dom.id]!.primaryCert!.id)"
                          >
                            {{ domainCertSummaryMap[dom.id]!.primaryCert!.name }}
                          </button>
                          <Badge
                            :variant="getCertStatusMeta(domainCertSummaryMap[dom.id]!.primaryCert!.status).variant"
                            size="xs"
                          >
                            <template v-if="domainCertSummaryMap[dom.id]!.primaryCert!.daysLeft !== null">
                              {{
                                domainCertSummaryMap[dom.id]!.primaryCert!.daysLeft! < 0
                                  ? '已过期'
                                  : `剩 ${domainCertSummaryMap[dom.id]!.primaryCert!.daysLeft} 天`
                              }}
                            </template>
                            <template v-else>
                              {{ getCertStatusMeta(domainCertSummaryMap[dom.id]!.primaryCert!.status).label }}
                            </template>
                          </Badge>
                          <Badge
                            v-if="domainCertSummaryMap[dom.id]!.certCount > 1"
                            variant="secondary"
                            size="xs"
                            mono
                          >
                            +{{ domainCertSummaryMap[dom.id]!.certCount - 1 }}
                          </Badge>
                        </div>
                        <Badge
                          v-if="domainCertSummaryMap[dom.id]!.driftCount > 0"
                          :variant="domainCertSummaryMap[dom.id]!.hasSevereDrift ? 'danger' : 'warn'"
                          size="xs"
                        >
                          观测漂移 {{ domainCertSummaryMap[dom.id]!.driftCount }}
                        </Badge>
                      </template>
                      <template v-else>
                        <span class="inline-flex items-center gap-1 text-ink-muted">
                          <ShieldCheck class="h-3 w-3 shrink-0 text-ink-faint" />
                          <span>未绑定托管证书</span>
                        </span>
                        <button
                          type="button"
                          class="inline-flex cursor-pointer items-center gap-0.5 font-medium text-marker hover:text-ink hover:underline"
                          @click.stop="requestManagedCertForDomain(dom)"
                        >
                          <span>申请托管证书</span>
                          <ArrowUpRight class="h-3 w-3" />
                        </button>
                      </template>
                    </div>
                  </div>

                  <!-- Footer: 统计 + 操作入口 -->
                  <div class="mt-auto flex items-center justify-between gap-2 border-t border-border/60 pt-2 text-[11px]">
                    <div class="font-mono-num flex items-center gap-2 text-ink-muted">
                      <span v-if="getDomainDnsStatus(dom).managed" class="font-medium text-ink">
                        {{ dom.recordCount ?? 0 }} 条解析
                      </span>
                      <span v-if="opsStore.getEndpointsByDomain(dom.id).length > 0">
                        {{ opsStore.getEndpointsByDomain(dom.id).length }} 个站点
                      </span>
                    </div>

                    <span class="inline-flex items-center gap-0.5 font-medium text-marker">
                      {{ getDomainDnsStatus(dom).managed ? '管理解析 →' : '详情 →' }}
                    </span>
                  </div>
                </div>
              </InkCard>
            </div>
          </div>
        </TabsContent>

        <!-- ==================== 页签二：站点观测（3 列卡片网格） ==================== -->
        <TabsContent value="endpoints">
          <div class="space-y-3">
            <!-- 单行筛选条 -->
            <div v-if="allEndpoints.length > 0" class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex flex-wrap items-center gap-1.5">
                <div
                  role="group"
                  aria-label="按站点健康状态筛选"
                  class="inline-flex h-7 items-center rounded-[6px] border border-border bg-[var(--ds-gray-100)] p-0.5"
                >
                  <button
                    type="button"
                    class="inline-flex h-5.5 cursor-pointer items-center whitespace-nowrap rounded-[4px] px-2 text-[11px] font-medium transition-colors"
                    :class="
                      epHealthFilter === 'all'
                        ? 'bg-card text-foreground shadow-[var(--ds-shadow-small)]'
                        : 'text-muted-foreground hover:text-foreground'
                    "
                    @click="setEpHealthFilter('all')"
                  >
                    全部 ({{ stats.totalEndpoints }})
                  </button>
                  <button
                    type="button"
                    class="inline-flex h-5.5 cursor-pointer items-center whitespace-nowrap rounded-[4px] px-2 text-[11px] font-medium transition-colors"
                    :class="
                      epHealthFilter === 'attention'
                        ? 'bg-status-danger-bg text-status-danger shadow-[var(--ds-shadow-small)]'
                        : 'text-muted-foreground hover:text-foreground'
                    "
                    @click="setEpHealthFilter('attention')"
                  >
                    异常 / 告警 ({{ stats.epIssues }})
                  </button>
                  <button
                    type="button"
                    class="inline-flex h-5.5 cursor-pointer items-center whitespace-nowrap rounded-[4px] px-2 text-[11px] font-medium transition-colors"
                    :class="
                      epHealthFilter === 'ok'
                        ? 'bg-card text-foreground shadow-[var(--ds-shadow-small)]'
                        : 'text-muted-foreground hover:text-foreground'
                    "
                    @click="setEpHealthFilter('ok')"
                  >
                    正常
                  </button>
                </div>

                <Select
                  v-if="allDomains.length > 1"
                  v-model="epDomainFilter"
                  :options="[
                    { value: 'all', label: '全部域名' },
                    ...allDomains.map((dom) => ({ value: dom.id, label: dom.domain })),
                  ]"
                  aria-label="按所属域名筛选"
                  size="sm"
                  class="min-w-[152px]"
                />
              </div>

              <div class="flex items-center gap-1.5">
                <div class="relative w-48 sm:w-56">
                  <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" />
                  <Input v-model="epSearchQuery" size="sm" placeholder="搜索站点域名或 IP…" class="pl-8" />
                </div>
                <Button v-if="hasEpFilters" size="xs" variant="ghost" @click="resetEpFilters">
                  <RotateCcw class="h-3 w-3" />
                  <span>重置</span>
                </Button>
              </div>
            </div>

            <!-- 空状态 -->
            <InkCard v-if="allEndpoints.length === 0" seed="endpoints-empty-live" density="crisp" padding="md">
              <div class="flex flex-col items-center justify-center gap-2 py-8 text-center">
                <p class="text-sm font-semibold text-ink">暂无站点观测记录</p>
                <Button size="xs" variant="outline" :disabled="opsStore.isDiscovering.value" @click="handleDiscover">
                  <RefreshCw class="h-3 w-3" :class="opsStore.isDiscovering.value ? 'animate-spin' : ''" />
                  <span>扫描主机站点</span>
                </Button>
              </div>
            </InkCard>

            <InkCard v-else-if="filteredEndpoints.length === 0" seed="endpoints-empty-filter" density="crisp" padding="md">
              <div class="flex flex-col items-center justify-center gap-2 py-6 text-center">
                <p class="text-xs text-ink-muted">没有匹配的站点。</p>
                <Button size="xs" variant="outline" @click="resetEpFilters">清空筛选</Button>
              </div>
            </InkCard>

            <!-- 3 列站点卡片网格 -->
            <div v-else class="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
              <InkCard
                v-for="card in filteredEndpointCards"
                :key="card.ep.id"
                :seed="`ep-card-${card.ep.id}`"
                density="crisp"
                padding="none"
                interactive
                :selected="detailDrawerOpen && activeTab === 'endpoints' && selectedEndpoint?.id === card.ep.id"
                :status="card.cardStatus"
                role="button"
                tabindex="0"
                class="flex h-full flex-col [&>div:last-child]:flex [&>div:last-child]:h-full [&>div:last-child]:flex-1 [&>div:last-child]:flex-col"
                @click="openEndpointDrawer(card.ep)"
                @keydown.enter.prevent="openEndpointDrawer(card.ep)"
                @keydown.space.prevent="openEndpointDrawer(card.ep)"
              >
                <div class="flex flex-1 flex-col gap-2.5 p-3">
                  <!-- 首行视觉焦点：站点名 + 状态胶囊 + 具体告警原因（完整 IP 留到详情抽屉） -->
                  <div class="flex flex-col gap-1.5">
                    <div class="flex items-center justify-between gap-2">
                      <h3
                        class="font-mono-num min-w-0 flex-1 truncate text-[13.5px] font-semibold text-ink"
                        :title="card.ep.fqdn"
                      >
                        {{ card.ep.fqdn }}
                      </h3>

                      <InkBadge
                        :status="card.health.badgeStatus"
                        :label="card.health.label"
                        size="xs"
                        class="shrink-0 whitespace-nowrap"
                      />
                    </div>

                    <div
                      v-if="card.reason.isAlert"
                      class="flex min-w-0 items-center gap-1.5 rounded border px-2 py-1 text-[12px] leading-snug"
                      :class="
                        card.reason.tone === 'danger'
                          ? 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
                          : 'border-[var(--ll-warn-border)] bg-status-warn-bg text-status-warn'
                      "
                      :title="card.reasonTooltip"
                    >
                      <AlertTriangle class="h-3.5 w-3.5 shrink-0" />
                      <span class="min-w-0 flex-1 truncate font-medium">{{ card.reason.text }}</span>
                      <span
                        v-if="card.reason.extraCount"
                        class="font-mono-num shrink-0 whitespace-nowrap rounded border border-current/25 px-1 py-0.5 text-[10px] font-medium leading-none"
                      >
                        +{{ card.reason.extraCount }} 项
                      </span>
                    </div>

                    <p
                      v-else
                      class="flex min-w-0 items-center gap-1.5 text-[11.5px] leading-snug"
                      :class="card.reason.tone === 'ok' ? 'text-ink-2' : 'text-ink-muted'"
                      :title="card.reason.text"
                    >
                      <span
                        class="h-1.5 w-1.5 shrink-0 rounded-full"
                        :class="card.reason.tone === 'ok' ? 'bg-status-ok' : 'bg-ink-faint'"
                      />
                      <span class="font-mono-num min-w-0 flex-1 truncate">{{ card.reason.text }}</span>
                    </p>

                    <!-- 托管证书 vs 只读观测漂移高亮 -->
                    <div
                      v-if="isCertificatesEnabled && card.managedCert && card.certDrift?.drifted"
                      class="flex min-w-0 items-center gap-1.5 rounded border px-2 py-1 text-[11px] leading-snug"
                      :class="
                        card.certDrift.severity === 'danger'
                          ? 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
                          : 'border-[var(--ll-warn-border)] bg-status-warn-bg text-status-warn'
                      "
                      :title="card.certDrift.detail"
                    >
                      <ShieldCheck class="h-3.5 w-3.5 shrink-0" />
                      <span class="font-mono-num min-w-0 flex-1 truncate font-medium">
                        TLS 观测漂移 · 控制面
                        {{
                          card.managedCert.daysLeft === null
                            ? '未签发'
                            : card.managedCert.daysLeft < 0
                              ? `已过期 ${Math.abs(card.managedCert.daysLeft)} 天`
                              : `${card.managedCert.daysLeft} 天`
                        }}
                        / 观测
                        {{
                          card.ep.tlsDaysLeft === null
                            ? '缺测'
                            : card.ep.tlsDaysLeft < 0
                              ? `已过期 ${Math.abs(card.ep.tlsDaysLeft)} 天`
                              : `${card.ep.tlsDaysLeft} 天`
                        }}
                      </span>
                    </div>
                  </div>

                  <!-- 第二行：上次检查时间 +（告警卡）紧凑 HTTP/TLS 速览，绝不竖排挤压 -->
                  <div class="flex flex-wrap items-center justify-between gap-x-2 gap-y-1 text-[11px] text-ink-muted">
                    <div class="inline-flex shrink-0 items-center gap-1 whitespace-nowrap">
                      <Clock class="h-3 w-3 shrink-0 text-ink-faint" />
                      <span class="shrink-0 whitespace-nowrap">上次检查</span>
                      <span class="font-mono-num shrink-0 whitespace-nowrap text-ink-2">
                        {{ card.observedLabel }}
                      </span>
                    </div>

                    <span
                      v-if="card.compactProbe"
                      class="font-mono-num shrink-0 whitespace-nowrap text-[10.5px] text-ink-muted"
                    >
                      {{ card.compactProbe }}
                    </span>
                  </div>

                  <!-- 底栏：关联主机 + 记录类型 + 托管证书摘要 + 详情入口 -->
                  <div class="mt-auto flex items-center justify-between gap-2 border-t border-border/60 pt-2 text-[11px] text-ink-muted">
                    <div class="flex min-w-0 items-center gap-1.5">
                      <span class="truncate" :title="card.hostName">
                        {{ card.hostName }}
                      </span>
                      <Badge variant="outline" size="xs" mono class="shrink-0 whitespace-nowrap">
                        {{ card.ep.recordType }}
                      </Badge>
                      <Badge
                        v-if="isCertificatesEnabled && card.managedCert && !card.certDrift?.drifted && card.managedCert.daysLeft !== null"
                        variant="secondary"
                        size="xs"
                        mono
                        class="shrink-0 whitespace-nowrap"
                        :title="`托管证书：${card.managedCert.name}`"
                      >
                        证书 {{ card.managedCert.daysLeft }}d
                      </Badge>
                    </div>
                    <span class="shrink-0 whitespace-nowrap font-medium text-marker">详情 →</span>
                  </div>
                </div>
              </InkCard>
            </div>
          </div>
        </TabsContent>
      </Tabs>

      <!-- 统一右侧滑出详情抽屉（宽抽屉，容纳权威 DNS 解析表） -->
      <Sheet
        :open="
          detailDrawerOpen &&
          ((activeTab === 'domains' && Boolean(selectedDomain)) ||
            (activeTab === 'endpoints' && Boolean(selectedEndpoint)))
        "
        side="right"
        :size="activeTab === 'domains' ? 'xl' : 'lg'"
        :class="activeTab === 'domains' ? 'sm:max-w-2xl' : ''"
        :prevent-close="hasPendingConfirm"
        :title="
          activeTab === 'domains'
            ? (selectedDomain?.domain ?? '域名详情')
            : (selectedEndpoint?.fqdn ?? '站点详情')
        "
        @update:open="handleDrawerOpenChange"
      >
        <RegisteredDomainDetailPanel
          v-if="activeTab === 'domains' && selectedDomain"
          :domain="selectedDomain"
          @select-endpoint="jumpToEndpoint"
          @open-provider-config="handleOpenProviderConfig"
        />
        <EndpointDetailPanel
          v-else-if="activeTab === 'endpoints' && selectedEndpoint"
          :endpoint="selectedEndpoint"
          @select-domain="jumpToRegisteredDomain"
        />
      </Sheet>

      <!-- 全局域名商凭据配置抽屉 -->
      <PluginSettingsSheet
        :open="providerConfigOpen"
        plugin-id="domains"
        plugin-name="域名资产"
        @update:open="providerConfigOpen = $event"
      />
    </template>
  </div>
</template>
