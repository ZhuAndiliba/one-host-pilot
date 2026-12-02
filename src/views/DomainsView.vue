<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowUpRight,
  CalendarClock,
  CheckCircle2,
  Globe,
  Info,
  Lock,
  PlugZap,
  RefreshCw,
  RotateCcw,
  Search,
  ShieldCheck,
  XCircle,
} from 'lucide-vue-next'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Input, Sheet, Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui'
import EndpointDetailPanel from '@/components/domains/EndpointDetailPanel.vue'
import RegisteredDomainDetailPanel from '@/components/domains/RegisteredDomainDetailPanel.vue'
import {
  formatHttpSummary,
  formatTlsDaysLeft,
  getEndpointHealthMeta,
  getRegisteredDomainMeta,
  hasKnownDomainExpiry,
  isCutoverPropagationWatch,
  isDnsOkButSiteError,
  isDomainExpiringSoon,
  PENDING_REGISTRAR_HINT,
} from '@/components/domains/domainFormat'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { useThemeStore } from '@/stores/theme'
import type { HostnameEndpoint, RegisteredDomain } from '@/types/domain'

const route = useRoute()
const router = useRouter()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()
const { isLooseleaf } = useThemeStore()

// 尊重 domains 插件开关
const isDomainsEnabled = computed(() => pluginStore.isEnabled('domains'))
const disabledNotice = computed(() => pluginStore.getDisabledNotice('domains'))

// 响应式断点监测
const isDesktop = ref(
  typeof window !== 'undefined' ? window.matchMedia('(min-width: 1024px)').matches : true,
)
let mediaQuery: MediaQueryList | null = null

function handleMediaChange(e: MediaQueryListEvent) {
  isDesktop.value = e.matches
  if (e.matches) {
    mobileSheetOpen.value = false
  }
}

onMounted(() => {
  if (typeof window === 'undefined') return
  mediaQuery = window.matchMedia('(min-width: 1024px)')
  isDesktop.value = mediaQuery.matches
  mediaQuery.addEventListener('change', handleMediaChange)
})

onBeforeUnmount(() => {
  mediaQuery?.removeEventListener('change', handleMediaChange)
})

// 视图页签：'endpoints'（主机名入口，默认） | 'domains'（注册域）
const activeTab = ref<'endpoints' | 'domains'>('endpoints')
const selectedEndpointId = ref<string>('')
const selectedDomainId = ref<string>('')
const mobileSheetOpen = ref<boolean>(false)

const allEndpoints = computed(() => opsStore.hostnameEndpoints.value)
const allDomains = computed(() => opsStore.registeredDomains.value)

// 主机名入口筛选条件（独立保留，不被右侧选中打断）
const epDomainFilter = ref<string>('all')
const epDnsFilter = ref<'all' | 'match' | 'mismatch'>('all')
const epHealthFilter = ref<'all' | 'attention' | 'dns_ok_site_err' | 'tls_expiring' | 'ok'>('all')
const epSearchQuery = ref<string>('')

const hasEpFilters = computed(
  () =>
    epDomainFilter.value !== 'all' ||
    epDnsFilter.value !== 'all' ||
    epHealthFilter.value !== 'all' ||
    epSearchQuery.value.trim() !== '',
)

function resetEpFilters() {
  epDomainFilter.value = 'all'
  epDnsFilter.value = 'all'
  epHealthFilter.value = 'all'
  epSearchQuery.value = ''
}

const filteredEndpoints = computed<HostnameEndpoint[]>(() => {
  const kw = epSearchQuery.value.trim().toLowerCase()
  return allEndpoints.value.filter((ep) => {
    if (epDomainFilter.value !== 'all' && ep.registeredDomainId !== epDomainFilter.value) {
      return false
    }
    if (epDnsFilter.value === 'match' && !ep.dnsMatch) return false
    if (epDnsFilter.value === 'mismatch' && ep.dnsMatch) return false

    if (epHealthFilter.value === 'attention') {
      const hasIssue =
        ep.endpointHealth === 'error' ||
        ep.endpointHealth === 'degraded' ||
        ep.tlsStatus === 'expiring' ||
        ep.tlsStatus === 'error'
      if (!hasIssue) return false
    } else if (epHealthFilter.value === 'dns_ok_site_err') {
      if (!isDnsOkButSiteError(ep)) return false
    } else if (epHealthFilter.value === 'tls_expiring') {
      if (ep.tlsStatus !== 'expiring' && (ep.tlsDaysLeft === null || ep.tlsDaysLeft > 14)) {
        return false
      }
    } else if (epHealthFilter.value === 'ok') {
      if (ep.endpointHealth !== 'ok') return false
    }

    if (kw) {
      const dom = opsStore.registeredDomainById(ep.registeredDomainId)
      const host = ep.linkedHostId ? opsStore.serverById(ep.linkedHostId) : undefined
      const haystack = `${ep.fqdn} ${ep.expectedValue} ${ep.observedValue ?? ''} ${ep.diagnosticNote ?? ''} ${ep.singlePointDisclaimer} ${dom?.domain ?? ''} ${host?.name ?? ''} ${ep.linkedHostId ?? ''}`.toLowerCase()
      if (!haystack.includes(kw)) return false
    }
    return true
  })
})

// 注册域筛选条件
const domStatusFilter = ref<'all' | 'expiring' | 'manual' | 'active'>('all')
const domSearchQuery = ref<string>('')

const hasDomFilters = computed(
  () => domStatusFilter.value !== 'all' || domSearchQuery.value.trim() !== '',
)

function resetDomFilters() {
  domStatusFilter.value = 'all'
  domSearchQuery.value = ''
}

const filteredDomains = computed<RegisteredDomain[]>(() => {
  const kw = domSearchQuery.value.trim().toLowerCase()
  return allDomains.value.filter((dom) => {
    if (domStatusFilter.value === 'expiring') {
      if (!isDomainExpiringSoon(dom)) return false
    } else if (domStatusFilter.value === 'manual') {
      if (!hasKnownDomainExpiry(dom) || dom.autoRenew) return false
    } else if (domStatusFilter.value === 'active') {
      if (isDomainExpiringSoon(dom)) return false
    }

    if (kw) {
      const haystack = `${dom.domain} ${dom.registrar} ${dom.nameservers.join(' ')} ${dom.ownerNote ?? ''}`.toLowerCase()
      if (!haystack.includes(kw)) return false
    }
    return true
  })
})

// 顶部汇总统计
const stats = computed(() => {
  const epIssues = allEndpoints.value.filter(
    (ep) =>
      ep.endpointHealth === 'error' ||
      ep.endpointHealth === 'degraded' ||
      ep.tlsStatus === 'expiring' ||
      ep.tlsStatus === 'error',
  ).length
  const dnsOkSiteErrCount = allEndpoints.value.filter((ep) => isDnsOkButSiteError(ep)).length
  const expiringDomCount = allDomains.value.filter((d) => isDomainExpiringSoon(d)).length
  return {
    totalEndpoints: allEndpoints.value.length,
    epIssues,
    dnsOkSiteErrCount,
    totalDomains: allDomains.value.length,
    expiringDomCount,
  }
})

function handleDiscover() {
  void opsStore.discoverHostAssets()
}

// URL 查询参数双向同步：/domains?endpoint=<id> & /domains?domain=<id>
watch(
  () => [route.query.endpoint, route.query.domain] as const,
  ([rawEp, rawDom]) => {
    const qEp = typeof rawEp === 'string' ? rawEp : ''
    const qDom = typeof rawDom === 'string' ? rawDom : ''

    if (qEp && opsStore.endpointById(qEp)) {
      activeTab.value = 'endpoints'
      selectedEndpointId.value = qEp
      if (!isDesktop.value) {
        mobileSheetOpen.value = true
      }
      return
    }

    if (qDom && opsStore.registeredDomainById(qDom)) {
      activeTab.value = 'domains'
      selectedDomainId.value = qDom
      if (!isDesktop.value) {
        mobileSheetOpen.value = true
      }
      return
    }

    if (!selectedEndpointId.value && allEndpoints.value.length > 0) {
      selectedEndpointId.value = allEndpoints.value[0]!.id
    }
    if (!selectedDomainId.value && allDomains.value.length > 0) {
      selectedDomainId.value = allDomains.value[0]!.id
    }
  },
  { immediate: true },
)

const selectedEndpoint = computed<HostnameEndpoint | undefined>(() => {
  if (selectedEndpointId.value) {
    const exact = opsStore.endpointById(selectedEndpointId.value)
    if (exact) return exact
  }
  return filteredEndpoints.value[0] ?? allEndpoints.value[0]
})

const selectedDomain = computed<RegisteredDomain | undefined>(() => {
  if (selectedDomainId.value) {
    const exact = opsStore.registeredDomainById(selectedDomainId.value)
    if (exact) return exact
  }
  return filteredDomains.value[0] ?? allDomains.value[0]
})

const isSelectedEndpointOutsideFilter = computed(() => {
  if (!selectedEndpoint.value) return false
  return !filteredEndpoints.value.some((ep) => ep.id === selectedEndpoint.value!.id)
})

const isSelectedDomainOutsideFilter = computed(() => {
  if (!selectedDomain.value) return false
  return !filteredDomains.value.some((d) => d.id === selectedDomain.value!.id)
})

function syncUrlForEndpoint(endpointId: string) {
  const nextQuery = { ...route.query }
  delete nextQuery.domain
  nextQuery.endpoint = endpointId
  if (route.query.endpoint !== endpointId || route.query.domain) {
    router.replace({ query: nextQuery })
  }
}

function syncUrlForDomain(domainId: string) {
  const nextQuery = { ...route.query }
  delete nextQuery.endpoint
  nextQuery.domain = domainId
  if (route.query.domain !== domainId || route.query.endpoint) {
    router.replace({ query: nextQuery })
  }
}

function selectEndpoint(ep: HostnameEndpoint) {
  selectedEndpointId.value = ep.id
  if (!isDesktop.value) {
    mobileSheetOpen.value = true
  }
  syncUrlForEndpoint(ep.id)
}

function selectDomain(dom: RegisteredDomain) {
  selectedDomainId.value = dom.id
  if (!isDesktop.value) {
    mobileSheetOpen.value = true
  }
  syncUrlForDomain(dom.id)
}

function handleTabChange(nextVal: string | number) {
  const nextTab = nextVal === 'domains' ? 'domains' : 'endpoints'
  activeTab.value = nextTab
  if (nextTab === 'domains' && selectedDomain.value) {
    syncUrlForDomain(selectedDomain.value.id)
  } else if (nextTab === 'endpoints' && selectedEndpoint.value) {
    syncUrlForEndpoint(selectedEndpoint.value.id)
  }
}

/** 从入口详情跳至所属注册域（切页签并选中） */
function jumpToRegisteredDomain(domainId: string) {
  activeTab.value = 'domains'
  selectedDomainId.value = domainId
  if (!isDesktop.value) {
    mobileSheetOpen.value = true
  }
  syncUrlForDomain(domainId)
}

/** 从注册域详情跳至下属主机名入口（切页签并选中） */
function jumpToEndpoint(endpointId: string) {
  activeTab.value = 'endpoints'
  selectedEndpointId.value = endpointId
  if (!isDesktop.value) {
    mobileSheetOpen.value = true
  }
  syncUrlForEndpoint(endpointId)
}

function goToPlugins() {
  router.push('/plugins')
}

const epHealthOptions: Array<{
  value: 'all' | 'attention' | 'dns_ok_site_err' | 'tls_expiring' | 'ok'
  label: string
}> = [
  { value: 'all', label: '全部状态' },
  { value: 'attention', label: '异常 / 告警' },
  { value: 'dns_ok_site_err', label: 'DNS正常但站点异常' },
  { value: 'tls_expiring', label: '证书临期' },
  { value: 'ok', label: '全部正常' },
]

const domStatusOptions: Array<{
  value: 'all' | 'expiring' | 'manual' | 'active'
  label: string
}> = [
  { value: 'all', label: '全部注册域' },
  { value: 'expiring', label: '即将到期' },
  { value: 'manual', label: '手动续费' },
  { value: 'active', label: '托管正常' },
]
</script>

<template>
  <div class="mx-auto flex w-full max-w-[1440px] flex-col gap-3">
    <!-- 尊重 domains 插件开关：停用时渲染清晰纸墨提示卡 -->
    <template v-if="!isDomainsEnabled">
      <header class="flex items-center gap-2 border-b border-[var(--ll-border-subtle)] pb-3">
        <Globe class="h-4 w-4 text-ink-muted" />
        <h1 class="font-hand text-[18px] font-semibold tracking-tight text-ink">域名资产</h1>
        <InkBadge status="muted" label="插件已停用" size="xs" />
      </header>

      <div class="mx-auto mt-6 w-full max-w-xl">
        <InkCard seed="domains-plugin-disabled" status="muted" density="crisp" padding="md">
          <div class="flex flex-col gap-3">
            <div class="flex items-start gap-3">
              <div
                class="ll-ink-shadow-sm flex h-9 w-9 shrink-0 items-center justify-center rounded-[6px] border-[1.5px] border-[var(--ll-border)] bg-paper-2 text-ink-muted"
              >
                <PlugZap class="h-4 w-4" />
              </div>
              <div class="min-w-0">
                <h2 class="font-hand text-[15px] font-semibold text-ink">
                  域名资产插件已停用
                </h2>
                <p class="mt-1 text-xs leading-relaxed text-ink-2">
                  历史注册域与主机名入口记录均已完整保留，未影响真实 DNS 解析记录、TLS 证书与源站站点运行。
                </p>
                <p class="mt-1 text-[11px] text-ink-muted">
                  {{ disabledNotice.description }}
                </p>
              </div>
            </div>

            <div class="grid grid-cols-2 gap-2 rounded-[5px] border border-dashed border-ink-border bg-paper-2/60 p-2.5 text-xs">
              <div>
                <div class="text-[11px] text-ink-muted">已保留注册域</div>
                <div class="font-mono-num mt-0.5 text-sm font-semibold text-ink">
                  {{ allDomains.length }} 个
                </div>
              </div>
              <div>
                <div class="text-[11px] text-ink-muted">已保留主机名入口</div>
                <div class="font-mono-num mt-0.5 text-sm font-semibold text-ink">
                  {{ allEndpoints.length }} 条
                </div>
              </div>
            </div>

            <div class="flex items-center justify-end gap-2 border-t border-ink-border-subtle pt-2.5">
              <Button variant="default" size="sm" @click="goToPlugins">
                <span>前往插件管理重新启用</span>
                <ArrowUpRight class="h-3.5 w-3.5" />
              </Button>
            </div>
          </div>
        </InkCard>
      </div>
    </template>

    <!-- 插件已启用：正常渲染「主机名入口」与「注册域」双页签工作台 -->
    <template v-else>
      <!-- 紧凑页头 -->
      <header class="flex flex-wrap items-end justify-between gap-3 border-b border-[var(--ll-border-subtle)] pb-3">
        <div class="min-w-0">
          <div class="flex items-center gap-2">
            <Globe class="h-4 w-4 text-marker" />
            <h1 class="font-hand text-[18px] font-semibold tracking-tight text-ink">域名资产</h1>
            <Badge variant="secondary" size="xs">主机名入口 × 注册域分离</Badge>
          </div>
          <p class="mt-1 text-xs text-ink-muted">
            分离呈现「主机名入口（单点 DNS 观测 + TLS + HTTP）」与「注册域（注册商与续费到期）」；DNS 匹配不代表站点无故障。
          </p>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <Button
            size="xs"
            variant="outline"
            :disabled="opsStore.isDiscovering.value"
            title="从已接入主机扫描 Nginx 域名、TLS 证书与上游服务关联并同步"
            @click="handleDiscover"
          >
            <RefreshCw
              class="h-3 w-3"
              :class="opsStore.isDiscovering.value ? 'animate-spin' : ''"
            />
            <span>{{ opsStore.isDiscovering.value ? '发现同步中…' : '从真机发现 / 同步' }}</span>
          </Button>

          <div
            :class="
              isLooseleaf
                ? 'll-ink-shadow-sm flex items-center gap-1.5 rounded-[5px] border-[1.5px] border-[var(--ll-border)] bg-surface px-2.5 py-1 text-xs'
                : 'flex items-center gap-1.5 rounded-md border border-border bg-card px-2.5 py-1 text-xs'
            "
          >
            <span class="text-ink-muted">主机名入口</span>
            <span class="font-mono-num font-semibold text-ink">{{ stats.totalEndpoints }}</span>
          </div>
          <div
            class="flex items-center gap-1.5 px-2.5 py-1 text-xs"
            :class="[
              isLooseleaf ? 'll-ink-shadow-sm rounded-[5px] border-[1.5px]' : 'rounded-md border',
              stats.dnsOkSiteErrCount > 0
                ? 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
                : 'border-border bg-card text-ink-2',
            ]"
          >
            <span>DNS正常但站点异常</span>
            <span class="font-mono-num font-semibold">{{ stats.dnsOkSiteErrCount }}</span>
          </div>
          <div
            :class="
              isLooseleaf
                ? 'll-ink-shadow-sm flex items-center gap-1.5 rounded-[5px] border-[1.5px] border-[var(--ll-border)] bg-surface px-2.5 py-1 text-xs'
                : 'flex items-center gap-1.5 rounded-md border border-border bg-card px-2.5 py-1 text-xs'
            "
          >
            <span class="text-ink-muted">注册域</span>
            <span class="font-mono-num font-semibold text-ink">{{ stats.totalDomains }}</span>
          </div>
          <div
            class="flex items-center gap-1.5 px-2.5 py-1 text-xs"
            :class="[
              isLooseleaf ? 'll-ink-shadow-sm rounded-[5px] border-[1.5px]' : 'rounded-md border',
              stats.expiringDomCount > 0
                ? 'border-[var(--ll-warn-border)] bg-status-warn-bg text-status-warn'
                : 'border-border bg-card text-ink-2',
            ]"
          >
            <span>注册域临期</span>
            <span class="font-mono-num font-semibold">{{ stats.expiringDomCount }}</span>
          </div>
        </div>
      </header>

      <!-- 双视图页签：主机名入口（默认） / 注册域 -->
      <Tabs :model-value="activeTab" @update:model-value="handleTabChange">
        <TabsList variant="underline">
          <TabsTrigger value="endpoints">
            <span class="font-hand text-[13.5px]">主机名入口</span>
            <Badge variant="secondary" size="xs" mono>{{ stats.totalEndpoints }}</Badge>
            <Badge v-if="stats.epIssues > 0" variant="danger" size="xs" mono>
              {{ stats.epIssues }} 需关注
            </Badge>
          </TabsTrigger>

          <TabsTrigger value="domains">
            <span class="font-hand text-[13.5px]">注册域</span>
            <Badge variant="secondary" size="xs" mono>{{ stats.totalDomains }}</Badge>
            <Badge v-if="stats.expiringDomCount > 0" variant="warn" size="xs" mono>
              {{ stats.expiringDomCount }} 临期
            </Badge>
          </TabsTrigger>
        </TabsList>

        <!-- ==================== 页签一：主机名入口 ==================== -->
        <TabsContent value="endpoints">
          <InkCard
            v-if="allEndpoints.length === 0"
            seed="endpoints-empty-live-full"
            density="crisp"
            padding="md"
          >
            <div class="flex flex-col items-center justify-center gap-2 py-8 text-center">
              <p class="font-hand text-sm font-semibold text-ink">当前暂无纳管主机名入口</p>
              <p class="max-w-md text-xs text-ink-muted">
                尚未在 ohpd 中登记需要观测的主机名入口；可点击下方按钮从真实主机的 Nginx 站点与 TLS 证书自动发现并建立关联。
              </p>
              <Button
                size="xs"
                variant="outline"
                :disabled="opsStore.isDiscovering.value"
                @click="handleDiscover"
              >
                <RefreshCw
                  class="h-3 w-3"
                  :class="opsStore.isDiscovering.value ? 'animate-spin' : ''"
                />
                <span>{{ opsStore.isDiscovering.value ? '发现同步中…' : '从真机发现 / 同步' }}</span>
              </Button>
            </div>
          </InkCard>

          <div
            v-else
            class="grid grid-cols-1 items-start gap-4 lg:grid-cols-[minmax(0,1fr)_420px] xl:grid-cols-[minmax(0,1fr)_460px]"
          >
            <!-- 中栏：紧凑筛选 + 主机名入口清单 -->
            <div class="flex min-w-0 flex-col gap-3">
              <InkCard seed="endpoints-filter-bar" padding="xs" density="subtle">
                <div class="flex flex-col gap-2">
                  <div class="flex flex-wrap items-center gap-2">
                    <div class="relative min-w-[180px] flex-1">
                      <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" />
                      <Input
                        v-model="epSearchQuery"
                        size="sm"
                        placeholder="搜索 FQDN、记录值、关联主机或诊断关键词…"
                        class="pl-8"
                      />
                    </div>

                    <select
                      v-model="epDomainFilter"
                      aria-label="按所属注册域筛选"
                      class="ll-ink-shadow-sm h-7 rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-surface px-2 text-xs text-ink focus:border-[var(--ll-marker)] focus:outline-none"
                    >
                      <option value="all">全部注册域 ({{ allDomains.length }})</option>
                      <option v-for="dom in allDomains" :key="dom.id" :value="dom.id">
                        {{ dom.domain }}
                      </option>
                    </select>

                    <select
                      v-model="epDnsFilter"
                      aria-label="按 DNS 匹配状态筛选"
                      class="ll-ink-shadow-sm h-7 rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-surface px-2 text-xs text-ink focus:border-[var(--ll-marker)] focus:outline-none"
                    >
                      <option value="all">全部 DNS 观测</option>
                      <option value="match">解析匹配</option>
                      <option value="mismatch">解析偏差</option>
                    </select>

                    <Button v-if="hasEpFilters" variant="ghost" size="xs" @click="resetEpFilters">
                      <RotateCcw class="h-3 w-3" />
                      <span>重置</span>
                    </Button>
                  </div>

                  <div class="flex flex-wrap items-center justify-between gap-2">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <button
                        v-for="opt in epHealthOptions"
                        :key="opt.value"
                        type="button"
                        class="cursor-pointer rounded-md border px-2 py-0.5 text-[11px] font-medium transition-all"
                        :class="
                          epHealthFilter === opt.value
                            ? isLooseleaf
                              ? 'll-marker-highlight ll-ink-shadow-sm border-[1.5px] border-[var(--ll-border-strong)] font-semibold text-ink'
                              : 'border-primary bg-primary text-primary-foreground shadow-xs'
                            : 'border-transparent bg-paper-2/70 text-ink-muted hover:border-[var(--ll-border)] hover:text-ink'
                        "
                        @click="epHealthFilter = opt.value"
                      >
                        {{ opt.label }}
                      </button>
                    </div>
                    <span class="font-mono-num text-[11px] text-ink-muted">
                      显示 {{ filteredEndpoints.length }} / {{ allEndpoints.length }} 条入口
                    </span>
                  </div>
                </div>
              </InkCard>

              <!-- 入口清单 -->
              <div v-if="filteredEndpoints.length > 0" class="flex flex-col gap-2">
                <InkCard
                  v-for="ep in filteredEndpoints"
                  :key="ep.id"
                  :seed="`ep-row-${ep.id}`"
                  :status="getEndpointHealthMeta(ep.endpointHealth).cardStatus"
                  :selected="selectedEndpoint?.id === ep.id"
                  :stale="ep.httpStatus === null && ep.endpointHealth === 'error'"
                  interactive
                  padding="sm"
                  role="button"
                  tabindex="0"
                  @click="selectEndpoint(ep)"
                  @keydown.enter.prevent="selectEndpoint(ep)"
                  @keydown.space.prevent="selectEndpoint(ep)"
                >
                  <div class="flex flex-col gap-2">
                    <!-- 顶行：FQDN + 所属注册域 + 综合健康 -->
                    <div class="flex flex-wrap items-center justify-between gap-2">
                      <div class="flex min-w-0 flex-wrap items-center gap-1.5">
                        <span class="font-mono-num truncate text-[13px] font-semibold text-ink">
                          {{ ep.fqdn }}
                        </span>
                        <Badge variant="outline" size="xs" mono>
                          {{ opsStore.registeredDomainById(ep.registeredDomainId)?.domain ?? ep.registeredDomainId }}
                        </Badge>
                      </div>

                      <div class="flex shrink-0 items-center gap-1.5">
                        <span
                          v-if="selectedEndpoint?.id === ep.id"
                          :class="
                            isLooseleaf
                              ? 'll-marker-highlight hidden rounded-[4px] border border-[var(--ll-border-strong)] px-1.5 py-0.5 text-[10px] font-semibold text-ink lg:inline-flex'
                              : 'hidden rounded-md border border-border bg-secondary px-1.5 py-0.5 text-[10px] font-medium text-foreground lg:inline-flex'
                          "
                        >
                          详情已展开
                        </span>
                        <InkBadge
                          :status="getEndpointHealthMeta(ep.endpointHealth).badgeStatus"
                          :label="getEndpointHealthMeta(ep.endpointHealth).label"
                          size="xs"
                        />
                      </div>
                    </div>

                    <!-- 中行：明确分离 解析层（DNS）vs 服务层（TLS & HTTP） -->
                    <div class="grid grid-cols-1 gap-1.5 sm:grid-cols-[minmax(0,1.25fr)_minmax(0,1fr)]">
                      <!-- 解析层 -->
                      <div class="flex items-center justify-between gap-2 rounded-[4px] bg-paper-2/55 px-2 py-1 text-[11px]">
                        <div class="flex min-w-0 items-center gap-1.5">
                          <Badge variant="secondary" size="xs" mono>{{ ep.recordType }}</Badge>
                          <span class="font-mono-num truncate text-ink-2" :title="ep.observedValue ?? '缺测'">
                            {{ ep.observedValue ?? '缺测' }}
                          </span>
                        </div>
                        <span
                          class="inline-flex shrink-0 items-center gap-0.5 font-medium"
                          :class="ep.dnsMatch ? 'text-status-ok' : 'text-status-danger'"
                        >
                          <CheckCircle2 v-if="ep.dnsMatch" class="h-3 w-3" />
                          <XCircle v-else class="h-3 w-3" />
                          <span>{{ ep.dnsMatch ? 'DNS 匹配' : 'DNS 偏差' }}</span>
                        </span>
                      </div>

                      <!-- 服务层 -->
                      <div class="flex items-center justify-between gap-2 rounded-[4px] bg-paper-2/55 px-2 py-1 text-[11px]">
                        <span
                          class="font-mono-num inline-flex items-center gap-1"
                          :class="
                            ep.tlsDaysLeft !== null && ep.tlsDaysLeft <= 14
                              ? 'font-semibold text-status-warn'
                              : 'text-ink-2'
                          "
                        >
                          <Lock class="h-3 w-3 shrink-0" />
                          <span :title="ep.tlsDaysLeft !== null ? `剩余 ${ep.tlsDaysLeft} 天` : undefined">
                            TLS {{ formatTlsDaysLeft(ep.tlsDaysLeft) }}
                          </span>
                        </span>

                        <span
                          class="font-mono-num font-medium"
                          :class="
                            ep.httpStatus === null
                              ? 'text-ink-faint'
                              : ep.httpStatus >= 500
                                ? 'text-status-danger'
                                : 'text-status-ok'
                          "
                        >
                          {{ formatHttpSummary(ep) }}
                        </span>
                      </div>
                    </div>

                    <!-- 关键诊断提示条：一眼区分 DNS 正确但 502 / 单点观测不代表全网生效 / 证书临期 -->
                    <div
                      v-if="isDnsOkButSiteError(ep) && ep.httpStatus !== null"
                      class="flex items-center gap-1.5 rounded-[4px] border border-[var(--ll-danger-border)] bg-status-danger-bg/80 px-2 py-1 text-[11px] font-medium text-status-danger"
                    >
                      <AlertTriangle class="h-3 w-3 shrink-0" />
                      <span class="truncate">
                        DNS 指向正确，但站点返回 HTTP {{ ep.httpStatus }} — {{ ep.diagnosticNote }}
                      </span>
                    </div>

                    <div
                      v-else-if="isCutoverPropagationWatch(ep)"
                      class="flex items-center gap-1.5 rounded-[4px] border border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg/75 px-2 py-1 text-[11px] text-status-stale"
                    >
                      <Info class="h-3 w-3 shrink-0" />
                      <span class="truncate">
                        单点观测已命中新记录，不代表全网已生效 — {{ ep.diagnosticNote }}
                      </span>
                    </div>

                    <div
                      v-else-if="ep.tlsStatus === 'expiring'"
                      class="flex items-center gap-1.5 rounded-[4px] border border-[var(--ll-warn-border)] bg-status-warn-bg/80 px-2 py-1 text-[11px] font-medium text-status-warn"
                    >
                      <AlertTriangle class="h-3 w-3 shrink-0" />
                      <span class="truncate">{{ ep.diagnosticNote }}</span>
                    </div>

                    <p v-else-if="ep.diagnosticNote" class="truncate text-[11px] text-ink-muted">
                      {{ ep.diagnosticNote }}
                    </p>
                  </div>
                </InkCard>
              </div>

              <InkCard
                v-else-if="allEndpoints.length === 0"
                seed="endpoints-empty-live"
                density="crisp"
                padding="md"
              >
                <div class="flex flex-col items-center justify-center gap-1.5 py-6 text-center">
                  <p class="font-hand text-sm font-semibold text-ink">当前暂无纳管主机名入口</p>
                  <p class="text-[11px] text-ink-muted">
                    尚未在 ohpd 中登记需要观测的主机名入口（FQDN / DNS / TLS / HTTP）。
                  </p>
                </div>
              </InkCard>

              <InkCard v-else seed="endpoints-empty-state" density="crisp" padding="md">
                <div class="flex flex-col items-center justify-center gap-2 py-6 text-center">
                  <p class="font-hand text-sm font-semibold text-ink">没有符合当前筛选条件的主机名入口</p>
                  <Button variant="outline" size="xs" @click="resetEpFilters">清空筛选条件</Button>
                </div>
              </InkCard>
            </div>

            <!-- 宽屏右栏：独立滚动的主机名入口详情 -->
            <aside
              class="hidden lg:sticky lg:top-[calc(var(--sc-topbar-h,3rem)+0.75rem)] lg:block lg:max-h-[calc(100dvh-var(--sc-topbar-h,3rem)-1.75rem)] lg:overflow-y-auto lg:pr-0.5"
              aria-label="主机名入口详情"
            >
              <InkCard
                v-if="selectedEndpoint"
                :seed="`ep-detail-shell-${selectedEndpoint.id}`"
                density="crisp"
                padding="md"
              >
                <EndpointDetailPanel
                  :endpoint="selectedEndpoint"
                  :outside-filter="isSelectedEndpointOutsideFilter"
                  @select-domain="jumpToRegisteredDomain"
                />
              </InkCard>
            </aside>
          </div>
        </TabsContent>

        <!-- ==================== 页签二：注册域 ==================== -->
        <TabsContent value="domains">
          <InkCard
            v-if="allDomains.length === 0"
            seed="domains-empty-live-full"
            density="crisp"
            padding="md"
          >
            <div class="flex flex-col items-center justify-center gap-2 py-8 text-center">
              <p class="font-hand text-sm font-semibold text-ink">当前暂无纳管注册域</p>
              <p class="max-w-md text-xs text-ink-muted">
                尚未在 ohpd 中录入主域名记录；可点击下方按钮从真实主机的 Nginx 站点中自动提取根域。
              </p>
              <Button
                size="xs"
                variant="outline"
                :disabled="opsStore.isDiscovering.value"
                @click="handleDiscover"
              >
                <RefreshCw
                  class="h-3 w-3"
                  :class="opsStore.isDiscovering.value ? 'animate-spin' : ''"
                />
                <span>{{ opsStore.isDiscovering.value ? '发现同步中…' : '从真机发现 / 同步' }}</span>
              </Button>
            </div>
          </InkCard>

          <div
            v-else
            class="grid grid-cols-1 items-start gap-4 lg:grid-cols-[minmax(0,1fr)_420px] xl:grid-cols-[minmax(0,1fr)_460px]"
          >
            <!-- 中栏：紧凑筛选 + 注册域清单 -->
            <div class="flex min-w-0 flex-col gap-3">
              <InkCard seed="domains-filter-bar" padding="xs" density="subtle">
                <div class="flex flex-col gap-2">
                  <div class="flex flex-wrap items-center gap-2">
                    <div class="relative min-w-[180px] flex-1">
                      <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" />
                      <Input
                        v-model="domSearchQuery"
                        size="sm"
                        placeholder="搜索注册域名、注册商、NS 服务器或备注…"
                        class="pl-8"
                      />
                    </div>
                    <Button v-if="hasDomFilters" variant="ghost" size="xs" @click="resetDomFilters">
                      <RotateCcw class="h-3 w-3" />
                      <span>重置</span>
                    </Button>
                  </div>

                  <div class="flex flex-wrap items-center justify-between gap-2">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <button
                        v-for="opt in domStatusOptions"
                        :key="opt.value"
                        type="button"
                        class="cursor-pointer rounded-md border px-2 py-0.5 text-[11px] font-medium transition-all"
                        :class="
                          domStatusFilter === opt.value
                            ? isLooseleaf
                              ? 'll-marker-highlight ll-ink-shadow-sm border-[1.5px] border-[var(--ll-border-strong)] font-semibold text-ink'
                              : 'border-primary bg-primary text-primary-foreground shadow-xs'
                            : 'border-transparent bg-paper-2/70 text-ink-muted hover:border-[var(--ll-border)] hover:text-ink'
                        "
                        @click="domStatusFilter = opt.value"
                      >
                        {{ opt.label }}
                      </button>
                    </div>
                    <span class="font-mono-num text-[11px] text-ink-muted">
                      显示 {{ filteredDomains.length }} / {{ allDomains.length }} 个注册域
                    </span>
                  </div>
                </div>
              </InkCard>

              <!-- 注册域清单 -->
              <div v-if="filteredDomains.length > 0" class="flex flex-col gap-2">
                <InkCard
                  v-for="dom in filteredDomains"
                  :key="dom.id"
                  :seed="`dom-row-${dom.id}`"
                  :status="getRegisteredDomainMeta(dom).cardStatus"
                  :selected="selectedDomain?.id === dom.id"
                  interactive
                  padding="sm"
                  role="button"
                  tabindex="0"
                  @click="selectDomain(dom)"
                  @keydown.enter.prevent="selectDomain(dom)"
                  @keydown.space.prevent="selectDomain(dom)"
                >
                  <div class="flex flex-col gap-2">
                    <div class="flex flex-wrap items-center justify-between gap-2">
                      <div class="flex min-w-0 flex-wrap items-center gap-1.5">
                        <span class="font-mono-num text-[14px] font-semibold text-ink">
                          {{ dom.domain }}
                        </span>
                        <template v-if="hasKnownDomainExpiry(dom)">
                          <Badge :variant="dom.autoRenew ? 'ok' : 'danger'" size="xs">
                            {{ dom.autoRenew ? '自动续费' : '手动续费' }}
                          </Badge>
                          <Badge :variant="dom.dnssec ? 'outline' : 'secondary'" size="xs">
                            <ShieldCheck v-if="dom.dnssec" class="h-3 w-3 text-status-ok" />
                            DNSSEC {{ dom.dnssec ? '开' : '关' }}
                          </Badge>
                        </template>
                      </div>

                      <div class="flex shrink-0 items-center gap-1.5">
                        <span
                          v-if="selectedDomain?.id === dom.id"
                          :class="
                            isLooseleaf
                              ? 'll-marker-highlight hidden rounded-[4px] border border-[var(--ll-border-strong)] px-1.5 py-0.5 text-[10px] font-semibold text-ink lg:inline-flex'
                              : 'hidden rounded-md border border-border bg-secondary px-1.5 py-0.5 text-[10px] font-medium text-foreground lg:inline-flex'
                          "
                        >
                          详情已展开
                        </span>
                        <InkBadge
                          :status="getRegisteredDomainMeta(dom).badgeStatus"
                          :label="getRegisteredDomainMeta(dom).label"
                          size="xs"
                        />
                      </div>
                    </div>

                    <div class="flex flex-wrap items-center justify-between gap-2 rounded-[4px] bg-paper-2/55 px-2.5 py-1.5 text-xs">
                      <div class="text-ink-2">
                        <span class="text-ink-muted">注册商：</span>{{ dom.registrar || '待接入域名商插件' }}
                      </div>

                      <div v-if="hasKnownDomainExpiry(dom)" class="flex items-center gap-2">
                        <span class="font-mono-num inline-flex items-center gap-1 text-[11px] text-ink-muted">
                          <CalendarClock class="h-3 w-3" />
                          到期 {{ dom.expiresAt }}
                        </span>
                        <span
                          class="font-mono-num rounded-[4px] px-1.5 py-0.5 text-[11px] font-semibold"
                          :class="
                            isDomainExpiringSoon(dom)
                              ? 'bg-status-danger-bg text-status-danger'
                              : 'bg-paper text-ink'
                          "
                        >
                          剩 {{ dom.daysUntilExpiry }} 天
                        </span>
                      </div>
                      <span v-else class="text-[11px] text-ink-muted">
                        {{ PENDING_REGISTRAR_HINT }}
                      </span>
                    </div>

                    <div class="flex flex-wrap items-center justify-between gap-2 text-[11px] text-ink-muted">
                      <span class="truncate">{{ dom.ownerNote ?? '无备注' }}</span>
                      <Badge variant="secondary" size="xs" mono>
                        {{ opsStore.getEndpointsByDomain(dom.id).length }} 个主机名入口
                      </Badge>
                    </div>
                  </div>
                </InkCard>
              </div>

              <InkCard
                v-else-if="allDomains.length === 0"
                seed="domains-empty-live"
                density="crisp"
                padding="md"
              >
                <div class="flex flex-col items-center justify-center gap-1.5 py-6 text-center">
                  <p class="font-hand text-sm font-semibold text-ink">当前暂无纳管注册域</p>
                  <p class="text-[11px] text-ink-muted">
                    尚未在 ohpd 中录入主域名注册商与续费到期记录。
                  </p>
                </div>
              </InkCard>

              <InkCard v-else seed="domains-empty-state" density="crisp" padding="md">
                <div class="flex flex-col items-center justify-center gap-2 py-6 text-center">
                  <p class="font-hand text-sm font-semibold text-ink">没有符合当前筛选条件的注册域</p>
                  <Button variant="outline" size="xs" @click="resetDomFilters">清空筛选条件</Button>
                </div>
              </InkCard>
            </div>

            <!-- 宽屏右栏：独立滚动的注册域详情 -->
            <aside
              class="hidden lg:sticky lg:top-[calc(var(--sc-topbar-h,3rem)+0.75rem)] lg:block lg:max-h-[calc(100dvh-var(--sc-topbar-h,3rem)-1.75rem)] lg:overflow-y-auto lg:pr-0.5"
              aria-label="注册域详情"
            >
              <InkCard
                v-if="selectedDomain"
                :seed="`dom-detail-shell-${selectedDomain.id}`"
                density="crisp"
                padding="md"
              >
                <RegisteredDomainDetailPanel
                  :domain="selectedDomain"
                  :outside-filter="isSelectedDomainOutsideFilter"
                  @select-endpoint="jumpToEndpoint"
                />
              </InkCard>
            </aside>
          </div>
        </TabsContent>
      </Tabs>

      <!-- 窄屏/移动端详情抽屉：根据当前页签展示对应详情，关闭后筛选保持原状 -->
      <Sheet
        :open="
          mobileSheetOpen &&
          !isDesktop &&
          ((activeTab === 'endpoints' && Boolean(selectedEndpoint)) ||
            (activeTab === 'domains' && Boolean(selectedDomain)))
        "
        side="right"
        size="lg"
        :title="
          activeTab === 'endpoints'
            ? (selectedEndpoint?.fqdn ?? '主机名入口详情')
            : (selectedDomain?.domain ?? '注册域详情')
        "
        :description="
          activeTab === 'endpoints'
            ? '单点 DNS 观测 · TLS 证书 · HTTP 探活'
            : '注册商 · 到期周期 · 下属主机名入口'
        "
        @update:open="mobileSheetOpen = $event"
      >
        <EndpointDetailPanel
          v-if="activeTab === 'endpoints' && selectedEndpoint"
          :endpoint="selectedEndpoint"
          :outside-filter="isSelectedEndpointOutsideFilter"
          @select-domain="jumpToRegisteredDomain"
        />
        <RegisteredDomainDetailPanel
          v-else-if="activeTab === 'domains' && selectedDomain"
          :domain="selectedDomain"
          :outside-filter="isSelectedDomainOutsideFilter"
          @select-endpoint="jumpToEndpoint"
        />
      </Sheet>
    </template>
  </div>
</template>
