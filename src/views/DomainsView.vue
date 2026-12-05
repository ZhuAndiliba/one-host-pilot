<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowUpRight,
  CalendarClock,
  CloudDownload,
  Globe,
  PlugZap,
  RefreshCw,
  RotateCcw,
  Search,
  Server,
  Settings2,
} from 'lucide-vue-next'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Input, Select, Sheet, Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui'
import EndpointDetailPanel from '@/components/domains/EndpointDetailPanel.vue'
import RegisteredDomainDetailPanel from '@/components/domains/RegisteredDomainDetailPanel.vue'
import PluginSettingsSheet from '@/components/plugins/PluginSettingsSheet.vue'
import {
  cleanRegistrarDisplay,
  formatHttpSummary,
  formatTlsDaysLeft,
  getDnsProviderBadgeClass,
  getDomainDnsStatus,
  getEndpointDnsStatusMeta,
  getEndpointHealthMeta,
  hasKnownDomainExpiry,
  isDnsOkButSiteError,
  isDomainExpiringSoon,
} from '@/components/domains/domainFormat'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import type { HostnameEndpoint, RegisteredDomain } from '@/types/domain'

const route = useRoute()
const router = useRouter()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()

const isDomainsEnabled = computed(() => pluginStore.isEnabled('domains'))
const hasPendingConfirm = computed(() => opsStore.pendingAction.value !== null)

// 默认进入「我的域名」页签，第二页签「站点观测」
const activeTab = ref<'domains' | 'endpoints'>('domains')
const selectedDomainId = ref<string>('')
const selectedEndpointId = ref<string>('')
const detailDrawerOpen = ref<boolean>(false)
const providerConfigOpen = ref<boolean>(false)
const syncNeedsConfigHint = ref<string | null>(null)

const allDomains = computed(() => opsStore.registeredDomains.value)
const allEndpoints = computed(() => opsStore.hostnameEndpoints.value)
const dnsAccounts = computed(() => opsStore.dnsAccounts.value)

onMounted(() => {
  if (isDomainsEnabled.value) {
    void opsStore.refreshDnsAccounts()
  }
})

// 我的域名筛选
const domOwnershipFilter = ref<'all' | 'managed' | 'external' | 'expiring'>('all')
const domAccountFilter = ref<string>('all')
const domSearchQuery = ref<string>('')

const hasDomFilters = computed(
  () =>
    domOwnershipFilter.value !== 'all' ||
    domAccountFilter.value !== 'all' ||
    domSearchQuery.value.trim() !== '',
)

function resetDomFilters() {
  domOwnershipFilter.value = 'all'
  domAccountFilter.value = 'all'
  domSearchQuery.value = ''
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
const epHealthFilter = ref<'all' | 'attention' | 'ok'>('all')
const epSearchQuery = ref<string>('')

const hasEpFilters = computed(
  () =>
    epDomainFilter.value !== 'all' ||
    epHealthFilter.value !== 'all' ||
    epSearchQuery.value.trim() !== '',
)

function resetEpFilters() {
  epDomainFilter.value = 'all'
  epHealthFilter.value = 'all'
  epSearchQuery.value = ''
}

const filteredEndpoints = computed<HostnameEndpoint[]>(() => {
  const kw = epSearchQuery.value.trim().toLowerCase()
  return allEndpoints.value.filter((ep) => {
    if (epDomainFilter.value !== 'all' && ep.registeredDomainId !== epDomainFilter.value) {
      return false
    }
    if (epHealthFilter.value === 'attention') {
      const hasIssue =
        ep.endpointHealth === 'error' ||
        ep.endpointHealth === 'degraded' ||
        ep.tlsStatus === 'expiring' ||
        ep.tlsStatus === 'error'
      if (!hasIssue) return false
    } else if (epHealthFilter.value === 'ok') {
      if (ep.endpointHealth !== 'ok') return false
    }

    if (kw) {
      const dom = opsStore.registeredDomainById(ep.registeredDomainId)
      const host = ep.linkedHostId ? opsStore.serverById(ep.linkedHostId) : undefined
      const dnsLabel = getEndpointDnsStatusMeta(ep).badgeLabel
      const hay = `${ep.fqdn} ${ep.expectedValue} ${ep.observedValue ?? ''} ${dnsLabel} ${dom?.domain ?? ''} ${host?.name ?? ''}`.toLowerCase()
      if (!hay.includes(kw)) return false
    }
    return true
  })
})

const stats = computed(() => {
  const managedDomCount = allDomains.value.filter((d) => getDomainDnsStatus(d).managed).length
  const externalDomCount = allDomains.value.length - managedDomCount
  const expiringDomCount = allDomains.value.filter((d) => isDomainExpiringSoon(d)).length
  const epIssues = allEndpoints.value.filter(
    (ep) =>
      ep.endpointHealth === 'error' ||
      ep.endpointHealth === 'degraded' ||
      ep.tlsStatus === 'expiring' ||
      ep.tlsStatus === 'error',
  ).length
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

// URL 深链双向同步：?domain=<id> / ?endpoint=<id>
watch(
  () => [route.query.domain, route.query.endpoint] as const,
  ([rawDom, rawEp]) => {
    const qDom = typeof rawDom === 'string' ? rawDom : ''
    const qEp = typeof rawEp === 'string' ? rawEp : ''
    if (qEp && allEndpoints.value.some((e) => e.id === qEp)) {
      activeTab.value = 'endpoints'
      selectedEndpointId.value = qEp
      detailDrawerOpen.value = true
    } else if (qDom && allDomains.value.some((d) => d.id === qDom)) {
      activeTab.value = 'domains'
      selectedDomainId.value = qDom
      detailDrawerOpen.value = true
    }
  },
  { immediate: true },
)

watch(
  [allDomains, allEndpoints],
  () => {
    const qEp = typeof route.query.endpoint === 'string' ? route.query.endpoint : ''
    const qDom = typeof route.query.domain === 'string' ? route.query.domain : ''
    if (qEp && !selectedEndpointId.value && allEndpoints.value.some((e) => e.id === qEp)) {
      activeTab.value = 'endpoints'
      selectedEndpointId.value = qEp
      detailDrawerOpen.value = true
    } else if (qDom && !selectedDomainId.value && allDomains.value.some((d) => d.id === qDom)) {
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
  router.replace({ query: nextQuery })
}

function openDomainDrawer(dom: RegisteredDomain) {
  selectedDomainId.value = dom.id
  detailDrawerOpen.value = true
  const nextQuery = { ...route.query }
  delete nextQuery.endpoint
  nextQuery.domain = dom.id
  if (route.query.domain !== dom.id || route.query.endpoint) {
    router.replace({ query: nextQuery })
  }
}

function openEndpointDrawer(ep: HostnameEndpoint) {
  selectedEndpointId.value = ep.id
  detailDrawerOpen.value = true
  const nextQuery = { ...route.query }
  delete nextQuery.domain
  nextQuery.endpoint = ep.id
  if (route.query.endpoint !== ep.id || route.query.domain) {
    router.replace({ query: nextQuery })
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
  clearUrlSelection()
}

function jumpToRegisteredDomain(domainId: string) {
  const dom = opsStore.registeredDomainById(domainId)
  if (!dom) return
  activeTab.value = 'domains'
  openDomainDrawer(dom)
}

function jumpToEndpoint(endpointId: string) {
  const ep = opsStore.endpointById(endpointId)
  if (!ep) return
  activeTab.value = 'endpoints'
  openEndpointDrawer(ep)
}

function handleDiscover() {
  void opsStore.discoverHostAssets()
}

async function handleSyncProviders() {
  syncNeedsConfigHint.value = null
  const res = await opsStore.syncDomainsFromProviders()
  if (!res.ok && res.needsConfig) {
    syncNeedsConfigHint.value = res.error ?? '尚未配置域名商凭据，请先配置 Cloudflare 或阿里云。'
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
                  class="inline-flex h-5.5 cursor-pointer items-center rounded-[4px] px-2 text-[11px] font-medium transition-colors"
                  :class="
                    domOwnershipFilter === 'all'
                      ? 'bg-card text-foreground shadow-[var(--ds-shadow-small)]'
                      : 'text-muted-foreground hover:text-foreground'
                  "
                  @click="domOwnershipFilter = 'all'"
                >
                  全部 ({{ stats.totalDomains }})
                </button>
                <button
                  type="button"
                  class="inline-flex h-5.5 cursor-pointer items-center rounded-[4px] px-2 text-[11px] font-medium transition-colors"
                  :class="
                    domOwnershipFilter === 'managed'
                      ? 'bg-card text-foreground shadow-[var(--ds-shadow-small)]'
                      : 'text-muted-foreground hover:text-foreground'
                  "
                  @click="domOwnershipFilter = 'managed'"
                >
                  已托管 ({{ stats.managedDomCount }})
                </button>
                <button
                  type="button"
                  class="inline-flex h-5.5 cursor-pointer items-center rounded-[4px] px-2 text-[11px] font-medium transition-colors"
                  :class="
                    domOwnershipFilter === 'external'
                      ? 'bg-card text-foreground shadow-[var(--ds-shadow-small)]'
                      : 'text-muted-foreground hover:text-foreground'
                  "
                  @click="domOwnershipFilter = 'external'"
                >
                  DNS 在外部 ({{ stats.externalDomCount }})
                </button>
                <button
                  v-if="stats.expiringDomCount > 0"
                  type="button"
                  class="inline-flex h-5.5 cursor-pointer items-center rounded-[4px] px-2 text-[11px] font-medium transition-colors"
                  :class="
                    domOwnershipFilter === 'expiring'
                      ? 'bg-status-warn-bg text-status-warn shadow-[var(--ds-shadow-small)]'
                      : 'text-muted-foreground hover:text-foreground'
                  "
                  @click="domOwnershipFilter = 'expiring'"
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
                      label: `${acct.name} (${acct.provider === 'cloudflare' ? 'CF' : '阿里云'})`,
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
                <p class="text-xs text-ink-muted">配置 Cloudflare / 阿里云凭据后一键同步域名与解析。</p>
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

                  <!-- 真实 NS 摘要 -->
                  <div class="min-h-0 flex-1">
                    <div
                      v-if="dom.nameservers.length > 0"
                      class="font-mono-num flex items-center gap-1.5 truncate rounded border border-border/60 bg-muted/25 px-2 py-1 text-[11px] text-ink-2"
                      :title="dom.nameservers.join(', ')"
                    >
                      <Server class="h-3 w-3 shrink-0 text-ink-faint" />
                      <span class="truncate">{{ formatNsCompact(dom.nameservers) }}</span>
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
                    class="inline-flex h-5.5 cursor-pointer items-center rounded-[4px] px-2 text-[11px] font-medium transition-colors"
                    :class="
                      epHealthFilter === 'all'
                        ? 'bg-card text-foreground shadow-[var(--ds-shadow-small)]'
                        : 'text-muted-foreground hover:text-foreground'
                    "
                    @click="epHealthFilter = 'all'"
                  >
                    全部 ({{ stats.totalEndpoints }})
                  </button>
                  <button
                    type="button"
                    class="inline-flex h-5.5 cursor-pointer items-center rounded-[4px] px-2 text-[11px] font-medium transition-colors"
                    :class="
                      epHealthFilter === 'attention'
                        ? 'bg-status-danger-bg text-status-danger shadow-[var(--ds-shadow-small)]'
                        : 'text-muted-foreground hover:text-foreground'
                    "
                    @click="epHealthFilter = 'attention'"
                  >
                    异常 / 告警 ({{ stats.epIssues }})
                  </button>
                  <button
                    type="button"
                    class="inline-flex h-5.5 cursor-pointer items-center rounded-[4px] px-2 text-[11px] font-medium transition-colors"
                    :class="
                      epHealthFilter === 'ok'
                        ? 'bg-card text-foreground shadow-[var(--ds-shadow-small)]'
                        : 'text-muted-foreground hover:text-foreground'
                    "
                    @click="epHealthFilter = 'ok'"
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
                v-for="ep in filteredEndpoints"
                :key="ep.id"
                :seed="`ep-card-${ep.id}`"
                density="crisp"
                padding="none"
                interactive
                :selected="detailDrawerOpen && activeTab === 'endpoints' && selectedEndpoint?.id === ep.id"
                :status="getEndpointHealthMeta(ep.endpointHealth).cardStatus"
                role="button"
                tabindex="0"
                class="flex h-full flex-col [&>div:last-child]:flex [&>div:last-child]:h-full [&>div:last-child]:flex-1 [&>div:last-child]:flex-col"
                @click="openEndpointDrawer(ep)"
                @keydown.enter.prevent="openEndpointDrawer(ep)"
                @keydown.space.prevent="openEndpointDrawer(ep)"
              >
                <div class="flex flex-1 flex-col gap-2.5 p-3">
                  <div class="flex items-start justify-between gap-2">
                    <div class="min-w-0 flex-1">
                      <h3 class="font-mono-num truncate text-[13.5px] font-semibold text-ink" :title="ep.fqdn">
                        {{ ep.fqdn }}
                      </h3>
                      <div class="mt-1 flex flex-wrap items-center gap-1">
                        <Badge variant="outline" size="xs" mono>{{ ep.recordType }}</Badge>
                        <Badge :variant="getEndpointDnsStatusMeta(ep).badgeVariant" size="xs">
                          {{ getEndpointDnsStatusMeta(ep).badgeLabel }}
                        </Badge>
                        <Badge v-if="isDnsOkButSiteError(ep)" variant="danger" size="xs">
                          源站异常
                        </Badge>
                      </div>
                    </div>

                    <InkBadge
                      :status="getEndpointHealthMeta(ep.endpointHealth).badgeStatus"
                      :label="getEndpointHealthMeta(ep.endpointHealth).label"
                      size="xs"
                    />
                  </div>

                  <div class="font-mono-num flex-1 space-y-1 rounded border border-border/60 bg-muted/20 px-2 py-1.5 text-[11px] text-ink-2">
                    <div class="flex items-center justify-between gap-2">
                      <span class="text-ink-muted">观测值</span>
                      <span class="truncate">{{ ep.observedValue ?? '缺测' }}</span>
                    </div>
                    <div class="flex items-center justify-between gap-2">
                      <span class="text-ink-muted">TLS / HTTP</span>
                      <span class="truncate">
                        {{ formatTlsDaysLeft(ep.tlsDaysLeft) }} · {{ formatHttpSummary(ep) }}
                      </span>
                    </div>
                  </div>

                  <div class="mt-auto flex items-center justify-between gap-2 border-t border-border/60 pt-2 text-[11px] text-ink-muted">
                    <span class="truncate">
                      {{ ep.linkedHostId ? (opsStore.serverById(ep.linkedHostId)?.name ?? ep.linkedHostId) : '外部入口' }}
                    </span>
                    <span class="font-medium text-marker">详情 →</span>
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
