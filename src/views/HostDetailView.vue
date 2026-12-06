<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onBeforeUnmount, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ArrowLeft,
  Cpu,
  Crosshair,
  Globe,
  Layers,
  RefreshCw,
  ScrollText,
  ServerOff,
  Settings2,
  X,
} from 'lucide-vue-next'
import type { Component } from 'vue'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { useThemeStore } from '@/stores/theme'
import { getRegisteredHostTabByIdOrAlias, getRegisteredHostTabs } from '@/plugins/registry'
import type { RegisteredHostTab } from '@/plugins/types'
import { InkCard } from '@/components/looseleaf'
import { Button } from '@/components/ui'
import HostHeaderBar from '@/components/host/HostHeaderBar.vue'
import HostDetailNav from '@/components/host/HostDetailNav.vue'
import HostTabDisabledCard from '@/components/host/HostTabDisabledCard.vue'
import HostProjectsTab from '@/components/host/HostProjectsTab.vue'
import HostProcessesTab from '@/components/host/HostProcessesTab.vue'
import HostAuditTab from '@/components/host/HostAuditTab.vue'
import HostSettingsTab from '@/components/host/HostSettingsTab.vue'
import {
  HOST_TAB_DEFINITIONS,
  getTabDefinition,
  hostSitesSource,
  normalizeHostTab,
  type HostDetailTabId,
  type HostTabDefinition,
} from '@/components/host/hostFormat'

const HostSitesTab = defineAsyncComponent(() => import('@/components/host/HostSitesTab.vue'))

const route = useRoute()
const router = useRouter()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()
const { isLooseleaf } = useThemeStore()

const REGISTERED_PLUGIN_TABS = getRegisteredHostTabs()

const TAB_ICONS: Record<string, Component> = {
  projects: Layers,
  processes: Cpu,
  sites: Globe,
  audit: ScrollText,
  settings: Settings2,
  ...Object.fromEntries(REGISTERED_PLUGIN_TABS.map((tab) => [tab.id, tab.icon])),
}

const hostId = computed<string>(() => {
  const raw = route.params.hostId
  return typeof raw === 'string' ? raw : Array.isArray(raw) ? (raw[0] ?? '') : ''
})

const host = computed(() => opsStore.serverById(hostId.value))
const detail = computed(() => opsStore.hostDetailById(hostId.value))
const allServers = computed(() => opsStore.servers.value)
const isDetailLoading = computed(
  () =>
    !detail.value &&
    (!opsStore.hasInitialized.value || opsStore.isLoadingHostDetail(hostId.value)),
)
const detailError = computed(() => opsStore.getHostDetailError(hostId.value))

watch(
  hostId,
  (id) => {
    opsStore.setActiveHostDetailId(id || null)
    if (id) {
      void opsStore.fetchHostDetail(id)
    }
  },
  { immediate: true },
)

/** 当前解析后的目标栏目（无 ?tab= 时：0 绑定项目默认进入监控与磁盘，否则进入部署项目） */
const activeTab = computed<HostDetailTabId>(() => {
  const normalized = normalizeHostTab(route.query.tab)
  if (normalized) return normalized
  const h = host.value
  const hasProjects =
    (h?.hostedProjectIds.length ?? 0) > 0 ||
    (h ? opsStore.getHostServices(h.id).length > 0 : false)
  if (!hasProjects && pluginStore.isEnabled('monitoring')) {
    return 'disks'
  }
  return 'projects'
})

const activeTabDef = computed(() => getTabDefinition(activeTab.value))

const activePluginTab = computed<RegisteredHostTab | null>(
  () => getRegisteredHostTabByIdOrAlias(activeTab.value) ?? null,
)

const activePluginTabProps = computed<Record<string, unknown>>(() => {
  const tab = activePluginTab.value
  const h = host.value
  const d = detail.value
  if (!tab || !h || !d) return {}
  if (tab.getProps) {
    return tab.getProps({
      host: h,
      detail: d,
      focusId: focusId.value,
    })
  }
  return {
    host: h,
    detail: d,
    focusId: focusId.value,
  }
})

function isTabAvailable(tab: HostTabDefinition): boolean {
  return tab.pluginIds.length === 0 || tab.pluginIds.some(pluginStore.isEnabled)
}

const sitesSource = computed(() => hostSitesSource(route.query.tab, route.query.source))
const activeTabPluginIds = computed(() => sitesSource.value ? [sitesSource.value] : activeTabDef.value.pluginIds)
const isActiveTabDisabled = computed(() =>
  activeTabPluginIds.value.length > 0 && !activeTabPluginIds.value.some(pluginStore.isEnabled),
)
const visibleTabs = computed(() => HOST_TAB_DEFINITIONS.filter(isTabAvailable))

const focusId = computed<string | null>(() => {
  if (activeTab.value === 'sites' && (sitesSource.value || !pluginStore.isEnabled('nginx'))) return null
  const raw = route.query.focus
  if (typeof raw === 'string' && raw.trim().length > 0) {
    return raw.trim()
  }
  return null
})

/** 解析聚焦对象的可读标签 */
const focusDisplayLabel = computed<string>(() => {
  if (!focusId.value || !host.value || !detail.value) return focusId.value ?? ''
  const id = focusId.value

  const anom = host.value.anomalies.find((a) => a.targetObjectId === id)
  if (anom) return anom.targetLabel

  const disk = detail.value.disks.find((d) => d.id === id)
  if (disk) return `${disk.mountPoint} (${disk.device})`

  const unit = detail.value.systemdUnits.find((u) => u.id === id || u.name === id)
  if (unit) return unit.name

  const ctr = detail.value.dockerContainers.find((c) => c.id === id || c.name === id)
  if (ctr) return ctr.name

  const site = detail.value.nginxSites.find((s) => s.id === id || s.name === id)
  if (site) return site.name

  const port = detail.value.listeningPorts.find(
    (p) => p.id === id || `port-${p.proto}-${p.port}` === id || `port-${p.port}` === id,
  )
  if (port) return `${port.proto}:${port.port}${port.processName ? ` (${port.processName})` : ''}`

  if (id.startsWith('pid-')) {
    const pidNum = Number.parseInt(id.slice(4), 10)
    const proc = detail.value.processes?.find((p) => p.pid === pidNum)
    return proc ? `${proc.name} (PID ${proc.pid})` : `PID ${id.slice(4)}`
  }

  const fw = detail.value.firewallRules.find((r) => r.id === id)
  if (fw) return `${fw.engine} ${fw.portProto}`

  const key = detail.value.sshKeys.find((k) => k.id === id)
  if (key) return key.label

  const svc = opsStore.serviceById(id)
  if (svc) return svc.name

  return id
})

/** 各栏目的角标计数与告警态（核心栏目 + 已注册插件动态计数） */
const tabCounters = computed<
  Record<string, { count: number; alert: boolean; missing?: boolean }>
>(() => {
  const h = host.value
  const d = detail.value
  const base: Record<string, { count: number; alert: boolean; missing?: boolean }> = {
    projects: { count: 0, alert: false },
    processes: { count: 0, alert: false },
    audit: { count: 0, alert: false },
    settings: { count: 0, alert: false },
  }

  for (const tab of REGISTERED_PLUGIN_TABS) {
    base[tab.id] = { count: 0, alert: false }
  }

  if (!h || !d) {
    return base
  }

  const hostSvcs = opsStore.getHostServices(h.id)
  const hostAudits = opsStore.getHostAuditLogs(h.id).length

  base.projects = {
    count: hostSvcs.length,
    alert: hostSvcs.some((s) =>
      s.instances.some((i) => i.hostId === h.id && i.status !== 'running'),
    ),
  }
  base.processes = {
    count: d.processes?.length ?? 0,
    alert: (d.processes ?? []).some((p) => p.state?.startsWith('Z')),
  }
  base.audit = {
    count: hostAudits,
    alert: false,
  }

  if (pluginStore.isEnabled('nginx')) {
    const state = d.collectorStatus?.nginx
    const nginxProblems = d.nginxSites.filter((site) => site.status === 'error' || site.status === 'warn').length
    // 1Panel 站点按需读取，合并清单总数未知：此时角标只提示本机 Nginx 的异常站点数。
    // 本机 Nginx 缺测时照常标出，不能显示成「无异常」。
    base.sites = {
      count: pluginStore.isEnabled('one-panel') ? nginxProblems : d.nginxSites.length,
      alert: nginxProblems > 0,
      missing: Boolean(state && state.status !== 'ok'),
    }
  }

  for (const tab of REGISTERED_PLUGIN_TABS) {
    const res = tab.countFromDetail?.(d, h)
    if (res) {
      base[tab.id] = {
        count: res.count ?? 0,
        alert: Boolean(res.alert),
        ...(res.missing !== undefined ? { missing: res.missing } : {}),
      }
    }
  }

  return base
})

let scrollTimer: ReturnType<typeof setTimeout> | null = null

function scrollToFocusedObject() {
  if (!focusId.value || isActiveTabDisabled.value) return
  if (scrollTimer) {
    clearTimeout(scrollTimer)
    scrollTimer = null
  }
  const targetId = focusId.value
  nextTick(() => {
    const tryScroll = () => {
      const escaped =
        typeof CSS !== 'undefined' && typeof CSS.escape === 'function'
          ? CSS.escape(targetId)
          : targetId.replace(/"/g, '\\"')
      const el = document.querySelector<HTMLElement>(`[data-focus-id="${escaped}"]`)
      if (el) {
        el.scrollIntoView({ behavior: 'smooth', block: 'center' })
      }
    }
    tryScroll()
    scrollTimer = setTimeout(tryScroll, 120)
  })
}

watch(
  [hostId, activeTab, focusId, isActiveTabDisabled, detail],
  () => {
    scrollToFocusedObject()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  opsStore.setActiveHostDetailId(null)
  if (scrollTimer) {
    clearTimeout(scrollTimer)
    scrollTimer = null
  }
})

function retryLoadDetail() {
  if (hostId.value) {
    void opsStore.fetchHostDetail(hostId.value)
  }
}

function selectTab(nextTab: string | number) {
  const normalized = normalizeHostTab(String(nextTab)) ?? 'projects'
  const nextQuery: Record<string, string> = { tab: normalized }
  router.replace({
    path: `/hosts/${hostId.value}`,
    query: nextQuery,
  })
}

function handleFocusObject(payload: { tab: HostDetailTabId; objectId: string }) {
  router.push({
    path: `/hosts/${hostId.value}`,
    query: {
      tab: payload.tab,
      focus: payload.objectId,
    },
  })
}

function handleSwitchHost(nextHostId: string) {
  router.push({
    path: `/hosts/${nextHostId}`,
    query: { tab: activeTab.value, ...(sitesSource.value ? { source: sitesSource.value } : {}) },
  })
}

function handleSitesSourceChange(next: string) {
  if (next === 'one-panel' || !sitesSource.value) return
  const nextQuery: Record<string, string> = {}
  for (const [key, val] of Object.entries(route.query)) {
    if (key === 'source' || typeof val !== 'string') continue
    nextQuery[key] = key === 'tab' && val === 'one-panel-websites' ? 'sites' : val
  }
  nextQuery.tab = 'sites'
  void router.replace({
    path: `/hosts/${hostId.value}`,
    query: nextQuery,
  })
}

function clearFocus() {
  const nextQuery: Record<string, string> = {}
  if (typeof route.query.tab === 'string') {
    nextQuery.tab = route.query.tab
  }
  router.replace({
    path: `/hosts/${hostId.value}`,
    query: nextQuery,
  })
}
</script>

<template>
  <div class="mx-auto w-full max-w-[1440px] space-y-3 pb-8">
    <!-- 加载中 / 连接异常 / 未找到主机的兜底卡片 -->
    <InkCard
      v-if="isDetailLoading"
      seed="host-detail-loading"
      status="muted"
      density="crisp"
      padding="md"
    >
      <div class="flex items-center gap-2 text-xs text-ink-muted">
        <RefreshCw class="h-4 w-4 animate-spin text-marker" />
        <span class="font-hand text-sm font-semibold text-ink">
          正在加载主机 <span class="font-mono-num">{{ hostId }}</span> 数据…
        </span>
      </div>
    </InkCard>

    <InkCard
      v-else-if="(!host || !detail) && opsStore.dataMode.value === 'error' && detailError"
      seed="host-detail-error"
      status="danger"
      density="crisp"
      padding="md"
    >
      <div class="space-y-3">
        <div class="flex items-center gap-2">
          <ServerOff class="h-5 w-5 text-status-danger" />
          <h1 class="font-hand text-base font-semibold tracking-tight text-ink">
            加载主机 <span class="font-mono-num text-sm">{{ hostId }}</span> 失败
          </h1>
        </div>
        <p class="font-mono-num text-xs text-ink-muted">{{ detailError }}</p>
        <div class="flex flex-wrap items-center gap-1.5">
          <Button size="sm" variant="outline" @click="retryLoadDetail">
            <RefreshCw class="h-3.5 w-3.5" />
            重试加载
          </Button>
          <Button size="sm" @click="router.push('/')">
            <ArrowLeft class="h-3.5 w-3.5" />
            返回服务器总览
          </Button>
        </div>
      </div>
    </InkCard>

    <InkCard v-else-if="!host || !detail" seed="host-not-found" status="warn" density="crisp" padding="md">
      <div class="space-y-3">
        <div class="flex items-center gap-2">
          <ServerOff class="h-5 w-5 text-status-warn" />
          <h1 class="font-hand text-base font-semibold tracking-tight text-ink">
            未找到主机 <span class="font-mono-num text-sm">{{ hostId || '未知节点' }}</span>
          </h1>
        </div>
        <p class="text-xs text-ink-muted">
          该主机标识不存在于当前注册列表中。你可以返回服务器总览，或直接切换至下方在线/纳管主机：
        </p>
        <div class="flex flex-wrap items-center gap-1.5">
          <Button size="sm" @click="router.push('/')">
            <ArrowLeft class="h-3.5 w-3.5" />
            返回服务器总览
          </Button>
          <Button
            v-for="srv in allServers"
            :key="srv.id"
            size="xs"
            variant="outline"
            @click="router.push(`/hosts/${srv.id}`)"
          >
            {{ srv.name }} ({{ srv.id }})
          </Button>
        </div>
      </div>
    </InkCard>

    <template v-else>
      <!-- 顶部粘性主机身份条 + 断联/旧样本警示 + 异常直达条 -->
      <HostHeaderBar
        :host="host"
        :all-servers="allServers"
        :active-tab="activeTab"
        @jump-anomaly="handleFocusObject"
        @switch-host="handleSwitchHost"
      />

      <!-- 左侧轻量分组折叠导航 + 右侧主内容区（尊重插件开关；窄屏自动降级为单行横滑条） -->
      <div class="flex flex-col gap-4 lg:flex-row lg:items-start">
        <HostDetailNav
          :tabs="visibleTabs"
          :active-tab="isActiveTabDisabled ? '' : activeTab"
          :icons="TAB_ICONS"
          :counters="tabCounters"
          @select="selectTab"
        />

        <section class="min-w-0 flex-1 space-y-3">
          <!-- 异常直达聚焦提示条（纸墨荧光笔 / Geist 蓝色 Note） -->
        <div
          v-if="focusId && !isActiveTabDisabled"
          class="flex flex-wrap items-center justify-between gap-2 px-3 py-1.5 text-xs"
          :class="
            isLooseleaf
              ? 'll-marker-highlight ll-ink-shadow-sm rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border-strong)] text-ink'
              : 'rounded-lg border border-[var(--ds-blue-400)] bg-[var(--ds-blue-100)] text-[var(--ds-blue-900)]'
          "
        >
          <div class="flex min-w-0 items-center gap-1.5">
            <Crosshair class="h-3.5 w-3.5 shrink-0" />
            <span>
              已从异常直达定位至此对象：
              <strong class="font-mono-num font-semibold">{{ focusDisplayLabel }}</strong>
            </span>
          </div>
          <div class="flex shrink-0 items-center gap-1.5">
            <Button
              size="xs"
              variant="ghost"
              class="h-6 px-2 text-[11px]"
              @click="scrollToFocusedObject"
            >
              重新定位
            </Button>
            <Button
              size="xs"
              variant="outline"
              class="h-6 px-2 text-[11px]"
              @click="clearFocus"
            >
              <X class="h-3 w-3" />
              关闭聚焦
            </Button>
          </div>
        </div>

        <!-- 若通过旧链接/异常直达访问已停用插件栏目，展示清晰的纸墨降级提示卡 -->
        <HostTabDisabledCard
          v-if="isActiveTabDisabled"
          :plugin-ids="activeTabPluginIds"
          :tab-label="activeTabDef.label"
          @back-to-kernel="selectTab('projects')"
        />

        <!-- 核心常驻栏目与已注册插件动态页签面板 -->
        <template v-else>
          <HostProjectsTab
            v-if="activeTab === 'projects'"
            :host="host"
            :focus-id="focusId"
            @focus-object="handleFocusObject"
          />

          <HostSitesTab
            v-else-if="activeTab === 'sites'"
            :key="host.id"
            :host="host"
            :nginx-sites="detail.nginxSites"
            :collector-state="detail.collectorStatus?.nginx"
            :focus-id="focusId"
            :default-source="sitesSource"
            @source-change="handleSitesSourceChange"
          />

          <HostProcessesTab
            v-else-if="activeTab === 'processes'"
            :host="host"
            :focus-id="focusId"
            @focus-object="handleFocusObject"
          />

          <HostAuditTab
            v-else-if="activeTab === 'audit'"
            :host="host"
          />

          <HostSettingsTab
            v-else-if="activeTab === 'settings'"
            :host="host"
          />

          <component
            :is="activePluginTab.component"
            v-else-if="activePluginTab"
            v-bind="activePluginTabProps"
            @focus-object="handleFocusObject"
          />
        </template>
        </section>
      </div>
    </template>
  </div>
</template>
