<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ArrowLeft,
  Box,
  Cog,
  Cpu,
  Crosshair,
  Globe,
  HardDrive,
  KeyRound,
  Layers,
  Plug,
  RefreshCw,
  ScrollText,
  ServerOff,
  Settings2,
  Shield,
  X,
} from 'lucide-vue-next'
import type { Component } from 'vue'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { InkCard } from '@/components/looseleaf'
import { Badge, Button, Tabs, TabsList, TabsTrigger } from '@/components/ui'
import HostHeaderBar from '@/components/host/HostHeaderBar.vue'
import HostTabDisabledCard from '@/components/host/HostTabDisabledCard.vue'
import HostProjectsTab from '@/components/host/HostProjectsTab.vue'
import HostDisksTab from '@/components/host/HostDisksTab.vue'
import HostProcessesTab from '@/components/host/HostProcessesTab.vue'
import HostSystemdTab from '@/components/host/HostSystemdTab.vue'
import HostDockerTab from '@/components/host/HostDockerTab.vue'
import HostNetworkTab from '@/components/host/HostNetworkTab.vue'
import HostNginxTab from '@/components/host/HostNginxTab.vue'
import HostSshTab from '@/components/host/HostSshTab.vue'
import HostBtPanelTab from '@/components/host/HostBtPanelTab.vue'
import HostAuditTab from '@/components/host/HostAuditTab.vue'
import HostSettingsTab from '@/components/host/HostSettingsTab.vue'
import {
  HOST_TAB_DEFINITIONS,
  getTabDefinition,
  normalizeHostTab,
  type HostDetailTabId,
} from '@/components/host/hostFormat'

const route = useRoute()
const router = useRouter()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()

const TAB_ICONS: Record<HostDetailTabId, Component> = {
  projects: Layers,
  disks: HardDrive,
  processes: Cpu,
  systemd: Cog,
  docker: Box,
  network: Shield,
  nginx: Globe,
  ssh: KeyRound,
  'bt-panel': Plug,
  audit: ScrollText,
  settings: Settings2,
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

/** 当前所访问栏目对应的插件是否已被停用（用于旧链接/异常直达降级） */
const disabledPluginId = computed(() => {
  const pid = activeTabDef.value.pluginId
  if (!pid) return null
  return pluginStore.isEnabled(pid) ? null : pid
})

/** 标签栏中可见的栏目：微内核栏目常驻，插件栏目停用即从标签栏撤掉 */
const visibleTabs = computed(() =>
  HOST_TAB_DEFINITIONS.filter(
    (tab) => tab.pluginId === null || pluginStore.isEnabled(tab.pluginId),
  ),
)

const focusId = computed<string | null>(() => {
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

/** 各栏目的角标计数与告警态 */
const tabCounters = computed<
  Record<HostDetailTabId, { count: number; alert: boolean; missing?: boolean }>
>(() => {
  const h = host.value
  const d = detail.value
  if (!h || !d) {
    return {
      projects: { count: 0, alert: false },
      disks: { count: 0, alert: false },
      processes: { count: 0, alert: false },
      systemd: { count: 0, alert: false },
      docker: { count: 0, alert: false },
      network: { count: 0, alert: false },
      nginx: { count: 0, alert: false },
      ssh: { count: 0, alert: false },
      'bt-panel': { count: 0, alert: false },
      audit: { count: 0, alert: false },
      settings: { count: 0, alert: false },
    }
  }

  const cs = d.collectorStatus
  const isMissing = (key: string) => Boolean(cs?.[key] && cs[key]!.status !== 'ok')

  const hostSvcs = opsStore.getHostServices(h.id)
  const failedUnits = d.systemdUnits.filter((u) => u.activeState !== 'active').length
  const badCtrs = d.dockerContainers.filter(
    (c) => c.state !== 'running' || c.health === 'unhealthy',
  ).length
  const badDisks = d.disks.filter((dk) => (dk.usedPct ?? 0) >= 90).length
  const badSites = d.nginxSites.filter(
    (s) => s.status === 'error' || s.status === 'warn',
  ).length
  const activeKeys = d.sshKeys.filter((k) => k.status === 'active').length
  const hostAudits = opsStore.getHostAuditLogs(h.id).length

  return {
    projects: {
      count: hostSvcs.length,
      alert: hostSvcs.some((s) =>
        s.instances.some((i) => i.hostId === h.id && i.status !== 'running'),
      ),
    },
    disks: {
      count: d.disks.length,
      alert: badDisks > 0 || h.probeStatus === 'stale',
    },
    processes: {
      count: d.processes?.length ?? 0,
      alert: (d.processes ?? []).some((p) => p.state?.startsWith('Z')),
    },
    systemd: {
      count: d.systemdUnits.length,
      alert: failedUnits > 0,
      missing: isMissing('systemd'),
    },
    docker: {
      count: d.dockerContainers.length,
      alert: badCtrs > 0,
      missing: isMissing('docker'),
    },
    network: {
      count: d.listeningPorts.length,
      alert: false,
      missing: isMissing('network') || isMissing('firewall'),
    },
    nginx: {
      count: d.nginxSites.length,
      alert: badSites > 0,
      missing: isMissing('nginx'),
    },
    ssh: {
      count: activeKeys,
      alert: false,
      missing: isMissing('ssh'),
    },
    'bt-panel': {
      count: 0,
      alert: false,
    },
    audit: {
      count: hostAudits,
      alert: false,
    },
    settings: {
      count: 0,
      alert: false,
    },
  }
})

let scrollTimer: ReturnType<typeof setTimeout> | null = null

function scrollToFocusedObject() {
  if (!focusId.value || disabledPluginId.value) return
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
  [hostId, activeTab, focusId, disabledPluginId, detail],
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
    query: { tab: activeTab.value },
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
  <div class="mx-auto w-full max-w-[1360px] space-y-3 pb-8">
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
          正在从 ohpd 加载主机 <span class="font-mono-num">{{ hostId }}</span> 的实时快照…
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
          <h1 class="font-hand text-base font-semibold text-ink">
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
          <h1 class="font-hand text-base font-semibold text-ink">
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

      <!-- 8 个单机栏目标签页（尊重插件开关；停用插件自动从标签栏撤掉） -->
      <section class="space-y-3">
        <Tabs
          :model-value="disabledPluginId ? '' : activeTab"
          @update:model-value="selectTab"
        >
          <TabsList
            variant="underline"
            class="scrollbar-thin w-full justify-start overflow-x-auto bg-transparent px-0.5"
          >
            <TabsTrigger
              v-for="tab in visibleTabs"
              :key="tab.id"
              :value="tab.id"
              class="gap-1.5 px-2.5 py-2 text-xs sm:px-3 sm:text-[13.5px]"
            >
              <component :is="TAB_ICONS[tab.id]" class="h-3.5 w-3.5 shrink-0" />
              <span class="font-hand">{{ tab.label }}</span>
              <Badge
                v-if="tabCounters[tab.id].missing && tabCounters[tab.id].count === 0"
                variant="warn"
                size="xs"
                class="h-4 px-1 text-[10px]"
              >
                缺测
              </Badge>
              <Badge
                v-else-if="tabCounters[tab.id].count > 0 || tabCounters[tab.id].alert"
                :variant="tabCounters[tab.id].alert ? 'danger' : 'secondary'"
                size="xs"
                mono
                class="h-4 px-1 text-[10px]"
              >
                {{ tabCounters[tab.id].count }}
              </Badge>
            </TabsTrigger>
          </TabsList>
        </Tabs>

        <!-- 异常直达聚焦提示条（荧光笔高亮 + 浓墨硬影） -->
        <div
          v-if="focusId && !disabledPluginId"
          class="ll-marker-highlight ll-ink-shadow-sm flex flex-wrap items-center justify-between gap-2 rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border-strong)] px-3 py-1.5 text-xs text-ink"
        >
          <div class="flex min-w-0 items-center gap-1.5">
            <Crosshair class="h-3.5 w-3.5 shrink-0 text-ink" />
            <span>
              已从异常直达定位至此对象：
              <strong class="font-mono-num font-semibold text-ink">{{ focusDisplayLabel }}</strong>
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
          v-if="disabledPluginId"
          :plugin-id="disabledPluginId"
          :tab-label="activeTabDef.label"
          @back-to-kernel="selectTab('projects')"
        />

        <!-- 8 个单机栏目内容面板 -->
        <template v-else>
          <HostProjectsTab
            v-if="activeTab === 'projects'"
            :host="host"
            :focus-id="focusId"
            @focus-object="handleFocusObject"
          />

          <HostDisksTab
            v-else-if="activeTab === 'disks'"
            :host="host"
            :detail="detail"
            :focus-id="focusId"
          />

          <HostProcessesTab
            v-else-if="activeTab === 'processes'"
            :host="host"
            :focus-id="focusId"
            @focus-object="handleFocusObject"
          />

          <HostSystemdTab
            v-else-if="activeTab === 'systemd'"
            :host="host"
            :units="detail.systemdUnits"
            :collector-state="detail.collectorStatus?.systemd"
            :focus-id="focusId"
          />

          <HostDockerTab
            v-else-if="activeTab === 'docker'"
            :host="host"
            :containers="detail.dockerContainers"
            :collector-state="detail.collectorStatus?.docker"
            :focus-id="focusId"
          />

          <HostNetworkTab
            v-else-if="activeTab === 'network'"
            :host="host"
            :ports="detail.listeningPorts"
            :rules="detail.firewallRules"
            :network-collector-state="detail.collectorStatus?.network"
            :firewall-collector-state="detail.collectorStatus?.firewall"
            :focus-id="focusId"
            @focus-object="handleFocusObject"
          />

          <HostNginxTab
            v-else-if="activeTab === 'nginx'"
            :host="host"
            :sites="detail.nginxSites"
            :collector-state="detail.collectorStatus?.nginx"
            :focus-id="focusId"
          />

          <HostSshTab
            v-else-if="activeTab === 'ssh'"
            :host="host"
            :ssh-policy="detail.sshPolicy"
            :ssh-keys="detail.sshKeys"
            :collector-state="detail.collectorStatus?.ssh"
            :focus-id="focusId"
          />

          <HostBtPanelTab
            v-else-if="activeTab === 'bt-panel'"
            :host="host"
            :focus-id="focusId"
          />

          <HostAuditTab
            v-else-if="activeTab === 'audit'"
            :host="host"
          />

          <HostSettingsTab
            v-else-if="activeTab === 'settings'"
            :host="host"
          />
        </template>
      </section>
    </template>
  </div>
</template>
