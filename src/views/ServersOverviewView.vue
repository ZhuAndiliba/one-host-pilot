<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowDown,
  ArrowRight,
  ArrowUp,
  CheckCircle2,
  Clock,
  FolderKanban,
  Plus,
  RefreshCw,
  Search,
} from 'lucide-vue-next'
import { InkBadge, InkCard, InkDivider, MetricReading } from '@/components/looseleaf'
import type { InkCardStatus } from '@/components/looseleaf'
import { Badge, Button, Input, Select } from '@/components/ui'
import AddHostDialog from '@/components/host/AddHostDialog.vue'
import PluginDisabledNotice from '@/components/kernel/PluginDisabledNotice.vue'
import { useClaudeStore } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { useThemeStore } from '@/stores/theme'
import { formatClockOnly, formatFullLocalTime } from '@/components/host/hostFormat'
import type { HostAnomaly, ProbeStatus, ServerNode } from '@/types/domain'

const route = useRoute()
const router = useRouter()
const claudeStore = useClaudeStore()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()
const { isLooseleaf } = useThemeStore()

const isClaudeDocked = computed(
  () => claudeStore.isOpen.value && claudeStore.dockMode.value === 'docked',
)

const searchQuery = ref('')
const selectedRegion = ref<string>('all')
const selectedProbeStatus = ref<'all' | ProbeStatus>('all')
const onlyAbnormal = ref(false)
const addHostOpen = ref(false)

watch(
  () => route.query.filter,
  (raw) => {
    const value = Array.isArray(raw) ? raw[0] : raw
    onlyAbnormal.value = value === 'abnormal'
  },
  { immediate: true },
)

function setOnlyAbnormal(next: boolean) {
  onlyAbnormal.value = next
  const currentRaw = route.query.filter
  const currentVal = Array.isArray(currentRaw) ? currentRaw[0] : currentRaw
  const desired = next ? 'abnormal' : undefined
  if (currentVal === desired) return
  const nextQuery = { ...route.query }
  if (desired) {
    nextQuery.filter = desired
  } else {
    delete nextQuery.filter
  }
  router.replace({ query: nextQuery })
}

const monitoringEnabled = computed(() => pluginStore.isEnabled('monitoring'))

const regions = computed<string[]>(() => {
  const seen = new Set<string>()
  for (const srv of opsStore.servers.value) {
    seen.add(srv.region)
  }
  return Array.from(seen)
})

const regionOptions = computed(() => [
  { value: 'all', label: `全部地域 (${regions.value.length})` },
  ...regions.value.map((reg) => ({ value: reg, label: reg })),
])

const abnormalHostCount = computed(
  () =>
    opsStore.servers.value.filter(
      (srv) => srv.anomalies.length > 0 || srv.probeStatus !== 'online',
    ).length,
)

const filteredServers = computed<ServerNode[]>(() => {
  const q = searchQuery.value.trim().toLowerCase()
  return opsStore.servers.value.filter((srv) => {
    if (selectedProbeStatus.value !== 'all' && srv.probeStatus !== selectedProbeStatus.value) {
      return false
    }
    if (selectedRegion.value !== 'all' && srv.region !== selectedRegion.value) {
      return false
    }
    if (onlyAbnormal.value && srv.anomalies.length === 0 && srv.probeStatus === 'online') {
      return false
    }
    if (!q) return true
    const haystack = [
      srv.name,
      srv.id,
      srv.hostname,
      srv.ip,
      srv.region,
      srv.os,
      srv.role,
    ]
      .join(' ')
      .toLowerCase()
    return haystack.includes(q)
  })
})

function isStaleSample(srv: ServerNode): boolean {
  return srv.probeStatus === 'stale' || srv.isRepeatedSample
}

function getCardStatus(srv: ServerNode): InkCardStatus {
  if (srv.probeStatus === 'disconnected') return 'offline'
  if (isStaleSample(srv)) return 'stale'
  if (srv.anomalies.some((a) => a.severity === 'critical')) return 'danger'
  if (srv.anomalies.some((a) => a.severity === 'warning')) return 'warn'
  return 'online'
}

function getMemPercent(srv: ServerNode): number | null {
  const { memUsedGb, memTotalGb } = srv.metrics
  if (memUsedGb === null || memTotalGb === null || memTotalGb <= 0) return null
  return Number(((memUsedGb / memTotalGb) * 100).toFixed(1))
}

function getMemSecondary(srv: ServerNode): string | null {
  const { memUsedGb, memTotalGb } = srv.metrics
  if (memUsedGb === null || memTotalGb === null) return null
  return `${memUsedGb.toFixed(1)}/${memTotalGb.toFixed(1)}G`
}

function getPrimaryAnomaly(srv: ServerNode): HostAnomaly | undefined {
  if (srv.anomalies.length === 0) return undefined
  const weight: Record<HostAnomaly['severity'], number> = {
    critical: 3,
    warning: 2,
    info: 1,
  }
  return [...srv.anomalies].sort((a, b) => weight[b.severity] - weight[a.severity])[0]
}

const isCompactFleet = computed(() => opsStore.servers.value.length <= 2)
const isSingleHost = computed(() => opsStore.servers.value.length <= 1)

const serverGridClass = computed(() => {
  const count = filteredServers.value.length
  if (count <= 1) return 'grid grid-cols-1 gap-3 max-w-2xl'
  if (count === 2) return 'grid grid-cols-1 gap-3 md:grid-cols-2 max-w-5xl'
  return isClaudeDocked.value
    ? 'grid grid-cols-1 gap-3 md:grid-cols-2 2xl:grid-cols-3'
    : 'grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3'
})

function formatClock(iso: string): string {
  return formatClockOnly(iso)
}

function formatAgeLabel(ageSec: number): string {
  if (ageSec < 60) return `${ageSec}s 前`
  const mins = Math.round(ageSec / 60)
  if (mins < 60) return `${mins}m`
  const hrs = Math.floor(mins / 60)
  const rem = mins % 60
  return rem > 0 ? `${hrs}h ${rem}m` : `${hrs}h`
}

function openHost(srv: ServerNode) {
  router.push(`/hosts/${srv.id}`)
}

function openAnomaly(srv: ServerNode, anomaly: HostAnomaly) {
  router.push({
    path: `/hosts/${srv.id}`,
    query: {
      tab: anomaly.targetTab,
      focus: anomaly.targetObjectId,
    },
  })
}

function openStaleMonitor(srv: ServerNode) {
  router.push({
    path: `/hosts/${srv.id}`,
    query: { tab: 'monitoring' },
  })
}

function clearFilters() {
  searchQuery.value = ''
  selectedRegion.value = 'all'
  selectedProbeStatus.value = 'all'
  setOnlyAbnormal(false)
}

function handleRefresh() {
  void pluginStore.hydratePlugins()
  void opsStore.refreshAll()
}
</script>

<template>
  <div class="space-y-3">
    <!-- Compact Filter & Status Toolbar (collapses cleanly when <= 2 hosts) -->
    <InkCard
      as="section"
      seed="servers-filter-bar"
      density="subtle"
      padding="xs"
      aria-label="服务器筛选栏"
    >
      <div class="flex flex-col gap-2 px-1 py-0.5">
        <!-- Single compact row when 1 host -->
        <div v-if="isSingleHost" class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-2 text-xs text-ink-2">
            <span class="font-medium text-ink">受管主机</span>
            <Badge variant="secondary" size="xs" mono>
              {{ opsStore.summaryStats.value.onlineServers }}/{{ opsStore.summaryStats.value.totalServers }} 在线
            </Badge>
            <Badge
              v-if="opsStore.summaryStats.value.staleServers > 0"
              variant="stale"
              size="xs"
              mono
            >
              旧样本 {{ opsStore.summaryStats.value.staleServers }}
            </Badge>
            <Badge
              v-if="opsStore.summaryStats.value.disconnectedServers > 0"
              variant="danger"
              size="xs"
              mono
            >
              断联 {{ opsStore.summaryStats.value.disconnectedServers }}
            </Badge>
            <Badge
              v-if="opsStore.summaryStats.value.totalAnomalies > 0"
              variant="warn"
              size="xs"
              mono
            >
              {{ opsStore.summaryStats.value.totalAnomalies }} 项异常
            </Badge>
            <button
              v-if="onlyAbnormal || abnormalHostCount > 0"
              type="button"
              class="inline-flex h-6 cursor-pointer items-center gap-1 border px-2 text-[11px] font-medium transition-colors"
              :class="[
                isLooseleaf ? 'rounded-md' : 'rounded-full',
                onlyAbnormal
                  ? 'border-[var(--ll-danger-border)] bg-status-danger-bg font-semibold text-status-danger'
                  : 'border-border bg-card text-ink-2 hover:border-[var(--ds-gray-alpha-600)] hover:text-ink',
              ]"
              @click="setOnlyAbnormal(!onlyAbnormal)"
            >
              <AlertTriangle class="h-3 w-3" aria-hidden="true" />
              <span>仅看异常主机</span>
              <span class="font-mono-num">({{ abnormalHostCount }})</span>
            </button>
          </div>

          <div class="flex items-center gap-2">
            <span
              v-if="opsStore.dataMode.value === 'error'"
              class="text-[11px] font-medium text-status-danger"
            >
              控制端连接异常
            </span>
            <span
              v-else-if="opsStore.lastSyncedAt.value"
              class="font-mono-num hidden text-[11px] text-ink-muted sm:inline"
              :title="formatFullLocalTime(opsStore.lastSyncedAt.value)"
            >
              同步 {{ formatClock(opsStore.lastSyncedAt.value) }}
            </span>
            <Button
              variant="outline"
              size="xs"
              :disabled="opsStore.isRefreshing.value"
              title="从控制端立即刷新实时主机数据"
              @click="handleRefresh"
            >
              <RefreshCw
                class="h-3 w-3"
                :class="opsStore.isRefreshing.value ? 'animate-spin' : ''"
              />
              <span>刷新</span>
            </Button>
            <Button
              size="xs"
              title="添加主机并生成探针安装命令"
              @click="addHostOpen = true"
            >
              <Plus class="h-3 w-3" />
              <span>添加主机</span>
            </Button>
          </div>
        </div>

        <!-- Multi-host toolbar (compact single row for 2 hosts, 2 rows for >= 3 hosts) -->
        <template v-else>
          <div class="flex flex-wrap items-center justify-between gap-2">
            <!-- Probe status quick filter pills -->
            <div class="flex flex-wrap items-center gap-1.5">
              <button
                type="button"
                class="inline-flex h-7 cursor-pointer items-center gap-1.5 border px-2.5 text-xs font-medium transition-colors"
                :class="
                  selectedProbeStatus === 'all' && !onlyAbnormal
                    ? isLooseleaf
                      ? 'll-marker-highlight ll-ink-shadow-sm rounded-md border-[1.5px] border-[var(--ll-border-strong)] font-semibold text-ink'
                      : 'rounded-full border-primary bg-primary text-primary-foreground'
                    : isLooseleaf
                      ? 'rounded-md border-border bg-secondary/70 text-ink-2 hover:bg-surface-hover hover:text-ink'
                      : 'rounded-full border-border bg-card text-ink-2 hover:border-[var(--ds-gray-alpha-600)] hover:text-ink'
                "
                @click="
                  selectedProbeStatus = 'all';
                  setOnlyAbnormal(false)
                "
              >
                <span>全部节点</span>
                <span class="font-mono-num text-[11px]">{{ opsStore.summaryStats.value.totalServers }}</span>
              </button>

              <button
                type="button"
                class="inline-flex h-7 cursor-pointer items-center gap-1.5 border px-2.5 text-xs font-medium transition-colors"
                :class="[
                  isLooseleaf ? 'rounded-md' : 'rounded-full',
                  selectedProbeStatus === 'online'
                    ? 'border-[var(--ll-ok-border)] bg-status-ok-bg font-semibold text-status-ok'
                    : isLooseleaf
                      ? 'border-border bg-secondary/40 text-ink-2 hover:bg-surface-hover'
                      : 'border-border bg-card text-ink-2 hover:border-[var(--ds-gray-alpha-600)] hover:text-ink',
                ]"
                @click="selectedProbeStatus = selectedProbeStatus === 'online' ? 'all' : 'online'"
              >
                <span class="h-1.5 w-1.5 rounded-full bg-status-ok" aria-hidden="true" />
                <span>在线</span>
                <span class="font-mono-num text-[11px]">{{ opsStore.summaryStats.value.onlineServers }}</span>
              </button>

              <button
                type="button"
                class="inline-flex h-7 cursor-pointer items-center gap-1.5 border px-2.5 text-xs font-medium transition-colors"
                :class="[
                  isLooseleaf ? 'rounded-md' : 'rounded-full',
                  selectedProbeStatus === 'stale'
                    ? 'border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg font-semibold text-status-stale'
                    : isLooseleaf
                      ? 'border-border bg-secondary/40 text-ink-2 hover:bg-surface-hover'
                      : 'border-border bg-card text-ink-2 hover:border-[var(--ds-gray-alpha-600)] hover:text-ink',
                ]"
                @click="selectedProbeStatus = selectedProbeStatus === 'stale' ? 'all' : 'stale'"
              >
                <span
                  class="h-2 w-2 rounded-full border border-dashed border-status-stale"
                  aria-hidden="true"
                />
                <span>旧样本</span>
                <span class="font-mono-num text-[11px]">{{ opsStore.summaryStats.value.staleServers }}</span>
              </button>

              <button
                type="button"
                class="inline-flex h-7 cursor-pointer items-center gap-1.5 border px-2.5 text-xs font-medium transition-colors"
                :class="[
                  isLooseleaf ? 'rounded-md' : 'rounded-full',
                  selectedProbeStatus === 'disconnected'
                    ? 'border-[var(--ll-danger-border)] bg-status-danger-bg font-semibold text-status-danger'
                    : isLooseleaf
                      ? 'border-border bg-secondary/40 text-ink-2 hover:bg-surface-hover'
                      : 'border-border bg-card text-ink-2 hover:border-[var(--ds-gray-alpha-600)] hover:text-ink',
                ]"
                @click="
                  selectedProbeStatus =
                    selectedProbeStatus === 'disconnected' ? 'all' : 'disconnected'
                "
              >
                <span
                  class="h-1.5 w-1.5 rounded-full border border-status-muted"
                  aria-hidden="true"
                />
                <span>断联</span>
                <span class="font-mono-num text-[11px]">
                  {{ opsStore.summaryStats.value.disconnectedServers }}
                </span>
              </button>

              <button
                v-if="isCompactFleet && (onlyAbnormal || abnormalHostCount > 0)"
                type="button"
                class="inline-flex h-7 cursor-pointer items-center gap-1.5 border px-2.5 text-xs font-medium transition-colors"
                :class="[
                  isLooseleaf ? 'rounded-md' : 'rounded-full',
                  onlyAbnormal
                    ? 'border-[var(--ll-danger-border)] bg-status-danger-bg font-semibold text-status-danger'
                    : 'border-border bg-card text-ink-2 hover:border-[var(--ds-gray-alpha-600)] hover:text-ink',
                ]"
                @click="setOnlyAbnormal(!onlyAbnormal)"
              >
                <AlertTriangle class="h-3 w-3" aria-hidden="true" />
                <span>仅看异常主机</span>
                <span class="font-mono-num text-[11px]">({{ abnormalHostCount }})</span>
              </button>
            </div>

            <!-- Right action: manual refresh from control plane -->
            <div class="flex items-center gap-2">
              <span
                v-if="opsStore.dataMode.value === 'error'"
                class="text-[11px] font-medium text-status-danger"
              >
                控制端连接异常
              </span>
              <span
                v-else-if="opsStore.lastSyncedAt.value"
                class="font-mono-num hidden text-[11px] text-ink-muted sm:inline"
                :title="formatFullLocalTime(opsStore.lastSyncedAt.value)"
              >
                同步 {{ formatClock(opsStore.lastSyncedAt.value) }}
              </span>
              <Button
                variant="outline"
                size="xs"
                :disabled="opsStore.isRefreshing.value"
                title="从控制端立即刷新实时主机数据"
                @click="handleRefresh"
              >
                <RefreshCw
                  class="h-3 w-3"
                  :class="opsStore.isRefreshing.value ? 'animate-spin' : ''"
                />
                <span>刷新</span>
              </Button>
              <Button
                size="xs"
                title="添加主机并生成探针安装命令"
                @click="addHostOpen = true"
              >
                <Plus class="h-3 w-3" />
                <span>添加主机</span>
              </Button>
            </div>
          </div>

          <!-- Second compact row: search, region, abnormal toggle (only shown when >= 3 hosts) -->
          <div v-if="!isCompactFleet" class="flex flex-wrap items-center gap-2">
            <div class="relative min-w-[200px] flex-1 sm:max-w-[280px]">
              <Search
                class="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint"
                aria-hidden="true"
              />
              <Input
                v-model="searchQuery"
                size="sm"
                placeholder="搜索主机名 / ID / IP / 地域 / 系统…"
                class="pl-7"
              />
            </div>

            <Select
              v-model="selectedRegion"
              :options="regionOptions"
              aria-label="按地域筛选"
              size="sm"
              class="min-w-[152px]"
            />

            <button
              type="button"
              class="inline-flex h-7 cursor-pointer items-center gap-1.5 border px-2.5 text-xs font-medium transition-colors"
              :class="[
                isLooseleaf ? 'rounded-md' : 'rounded-full',
                onlyAbnormal
                  ? 'border-[var(--ll-danger-border)] bg-status-danger-bg font-semibold text-status-danger'
                  : 'border-border bg-card text-ink-2 hover:border-[var(--ds-gray-alpha-600)] hover:text-ink',
              ]"
              @click="setOnlyAbnormal(!onlyAbnormal)"
            >
              <AlertTriangle class="h-3 w-3" aria-hidden="true" />
              <span>仅看异常主机</span>
              <span class="font-mono-num text-[11px]">({{ abnormalHostCount }})</span>
            </button>

            <span class="font-mono-num ml-auto text-[11px] text-ink-muted">
              显示 {{ filteredServers.length }} / {{ opsStore.servers.value.length }} 台
            </span>
          </div>
        </template>
      </div>
    </InkCard>

    <!-- Loading / Error / Empty states -->
    <InkCard
      v-if="!opsStore.hasInitialized.value && opsStore.isLoading.value"
      seed="servers-loading"
      status="muted"
      density="crisp"
      padding="md"
      class="text-center"
    >
      <p class="font-hand text-sm font-semibold text-ink">正在加载实时主机数据…</p>
    </InkCard>

    <InkCard
      v-else-if="opsStore.servers.value.length === 0 && opsStore.dataMode.value === 'error'"
      seed="servers-api-error"
      status="danger"
      density="crisp"
      padding="md"
      class="text-center"
    >
      <p class="font-hand text-sm font-semibold text-status-danger">无法连接控制端</p>
      <p v-if="opsStore.apiError.value" class="mt-1 font-mono-num text-xs text-ink-muted">
        {{ opsStore.apiError.value }}
      </p>
      <Button variant="outline" size="xs" class="mt-2.5" @click="handleRefresh">
        <RefreshCw class="h-3 w-3" />
        重试连接
      </Button>
    </InkCard>

    <InkCard
      v-else-if="opsStore.servers.value.length === 0"
      seed="servers-empty-live"
      status="muted"
      density="crisp"
      padding="md"
      class="text-center"
    >
      <p class="font-hand text-sm font-semibold text-ink">当前暂无已注册主机</p>
      <p class="mt-1 text-xs text-ink-muted">
        点击下方按钮添加第一台主机，按引导安装探针后即可开始监控。
      </p>
      <Button size="xs" class="mt-3" @click="addHostOpen = true">
        <Plus class="h-3 w-3" />
        <span>添加主机</span>
      </Button>
    </InkCard>

    <InkCard
      v-else-if="filteredServers.length === 0"
      seed="servers-empty"
      status="muted"
      density="crisp"
      padding="md"
      class="text-center"
    >
      <p class="font-hand text-sm font-semibold text-ink">当前筛选条件下没有匹配的服务器节点</p>
      <Button variant="outline" size="xs" class="mt-2.5" @click="clearFilters">
        清空筛选条件
      </Button>
    </InkCard>

    <!-- Compact Multi-Column Server Grid (scales cleanly from 1 host to fleet) -->
    <section
      v-else
      aria-label="服务器列表"
      :class="serverGridClass"
    >
      <InkCard
        v-for="srv in filteredServers"
        :key="srv.id"
        :seed="`server-card:${srv.id}`"
        :status="getCardStatus(srv)"
        :stale="isStaleSample(srv)"
        density="crisp"
        interactive
        padding="sm"
        as="article"
        class="h-full"
        @click="openHost(srv)"
      >
        <!-- ① 节点信息 + ② 探针状态 -->
        <template #header>
          <div class="flex items-start justify-between gap-2">
            <div class="min-w-0 flex-1 space-y-0.5">
              <div class="flex min-w-0 items-center gap-1.5">
                <h2 class="font-hand truncate text-[14.5px] font-semibold leading-tight tracking-tight text-ink">
                  {{ srv.name }}
                </h2>
                <span class="font-mono-num shrink-0 text-[11px] text-ink-muted">
                  {{ srv.id }}
                </span>
              </div>
              <div
                class="min-h-[16px] truncate text-[11px] text-ink-muted"
                :title="`${srv.region} · ${srv.os} · ${srv.ip}`"
              >
                <span>{{ srv.region }}</span>
                <span class="mx-1" aria-hidden="true">·</span>
                <span>{{ srv.os }}</span>
                <span class="mx-1" aria-hidden="true">·</span>
                <span class="font-mono-num text-ink-2">{{ srv.ip }}</span>
              </div>
            </div>

            <!-- ② 探针状态 -->
            <div class="flex shrink-0 flex-col items-end gap-1">
              <InkBadge
                v-if="srv.probeStatus === 'online'"
                status="online"
                label="在线"
                size="xs"
              />
              <InkBadge
                v-else-if="srv.probeStatus === 'stale'"
                status="stale"
                label="旧样本"
                size="xs"
              />
              <InkBadge
                v-else
                status="offline"
                label="断联"
                size="xs"
              />
            </div>
          </div>
        </template>

        <div class="flex flex-1 flex-col gap-2.5">
          <!-- ③ 关键资源读数（Geist 2×2 Swiss 细线网格 / 纸墨子瓦片） -->
          <div
            v-if="monitoringEnabled"
            :class="
              isLooseleaf
                ? 'grid grid-cols-2 gap-2'
                : 'grid grid-cols-2 gap-px overflow-hidden rounded-md border border-border bg-border'
            "
          >
            <div
              class="flex min-h-[68px] flex-col justify-between p-2"
              :class="
                isLooseleaf
                  ? 'rounded-md border border-border/70 bg-muted/35'
                  : 'bg-[var(--ds-surface-tile)]'
              "
            >
              <MetricReading
                label="CPU"
                :value="srv.metrics.cpuPct"
                unit="%"
                emphasis
                :secondary="
                  srv.metrics.load1 !== null ? `Load ${srv.metrics.load1.toFixed(2)}` : null
                "
                :stale="isStaleSample(srv)"
                stale-text="旧"
                missing-text="缺测"
              />
            </div>

            <div
              class="flex min-h-[68px] flex-col justify-between p-2"
              :class="
                isLooseleaf
                  ? 'rounded-md border border-border/70 bg-muted/35'
                  : 'bg-[var(--ds-surface-tile)]'
              "
            >
              <MetricReading
                label="内存"
                :value="getMemPercent(srv)"
                unit="%"
                emphasis
                :secondary="getMemSecondary(srv)"
                :stale="isStaleSample(srv)"
                stale-text="旧"
                missing-text="缺测"
              />
            </div>

            <div
              class="flex min-h-[68px] flex-col justify-between p-2"
              :class="
                isLooseleaf
                  ? 'rounded-md border border-border/70 bg-muted/35'
                  : 'bg-[var(--ds-surface-tile)]'
              "
            >
              <MetricReading
                label="磁盘峰值"
                :value="srv.metrics.diskMaxPct"
                unit="%"
                emphasis
                :warn-at="80"
                :danger-at="90"
                :stale="isStaleSample(srv)"
                stale-text="旧"
                missing-text="缺测"
              />
            </div>

            <!-- 网络收发（区分下行/上行，null 独立显示缺测绝不为 0） -->
            <div
              class="flex min-h-[68px] min-w-0 flex-col justify-between gap-1 p-2"
              :class="
                isLooseleaf
                  ? 'rounded-md border border-border/70 bg-muted/35'
                  : 'bg-[var(--ds-surface-tile)]'
              "
            >
              <div class="flex items-center justify-between gap-1">
                <span class="truncate text-[11px] text-ink-muted">网络收发</span>
                <span
                  v-if="isStaleSample(srv)"
                  class="shrink-0 rounded border border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg px-1 py-[1px] text-[10px] leading-none text-status-stale"
                >
                  旧
                </span>
              </div>
              <div class="flex flex-col gap-1">
                <div class="flex items-center justify-between gap-1 text-[11px]">
                  <span class="inline-flex items-center gap-0.5 text-ink-muted">
                    <ArrowDown class="h-2.5 w-2.5 text-[var(--ds-blue-900)]" aria-hidden="true" />
                    收
                  </span>
                  <MetricReading
                    layout="inline"
                    :value="srv.metrics.netRxMbps"
                    unit=" Mbps"
                    :stale="isStaleSample(srv)"
                    missing-text="缺测"
                  />
                </div>
                <div class="flex items-center justify-between gap-1 text-[11px]">
                  <span class="inline-flex items-center gap-0.5 text-ink-muted">
                    <ArrowUp class="h-2.5 w-2.5 text-[var(--ds-green-900)]" aria-hidden="true" />
                    发
                  </span>
                  <MetricReading
                    layout="inline"
                    :value="srv.metrics.netTxMbps"
                    unit=" Mbps"
                    :stale="isStaleSample(srv)"
                    missing-text="缺测"
                  />
                </div>
              </div>
            </div>
          </div>

          <!-- Monitoring plugin disabled notice inside card -->
          <div v-else @click.stop>
            <PluginDisabledNotice
              plugin-id="monitoring"
              compact
              :show-plugins-link="false"
            />
          </div>

          <InkDivider :seed="`srv-div:${srv.id}`" tone="subtle" />

          <!-- ④ 采样时间（在线单行显示；仅 stale / disconnected 展开最近收到 vs 内容变化） -->
          <div class="flex min-h-[20px] flex-wrap items-center justify-between gap-x-2 gap-y-1 text-[11px] text-ink-muted">
            <template v-if="srv.probeStatus === 'online' && !isStaleSample(srv)">
              <span
                class="font-mono-num inline-flex items-center gap-1.5 text-ink-muted"
                :title="`最近采样：${formatFullLocalTime(srv.lastSampleAt)}`"
              >
                <span class="relative flex h-2 w-2" aria-hidden="true">
                  <span class="absolute inline-flex h-full w-full animate-ping rounded-full bg-[var(--ll-ok-bar)] opacity-55" />
                  <span class="relative inline-flex h-2 w-2 rounded-full bg-[var(--ll-ok-bar)]" />
                </span>
                <span class="font-medium text-status-ok">在线</span>
                <span>· {{ formatAgeLabel(srv.sampleAgeSec) }}</span>
              </span>
              <span
                class="font-mono-num text-[10.5px] text-ink-faint"
                :title="formatFullLocalTime(srv.lastSampleAt)"
              >
                {{ formatClock(srv.lastSampleAt) }}
              </span>
            </template>

            <template v-else>
              <div class="font-mono-num flex flex-wrap items-center gap-x-2 gap-y-0.5">
                <span
                  class="inline-flex items-center gap-1"
                  :title="`最近收到探针上报：${formatFullLocalTime(srv.lastSampleAt)}`"
                >
                  <Clock class="h-3 w-3 shrink-0" aria-hidden="true" />
                  收到 {{ formatClock(srv.lastSampleAt) }}
                </span>
                <span
                  :title="`采样内容最后变更：${formatFullLocalTime(srv.lastSampleChangedAt)}`"
                  :class="
                    isStaleSample(srv)
                      ? 'font-medium text-status-stale'
                      : 'font-medium text-status-danger'
                  "
                >
                  变化 {{ formatClock(srv.lastSampleChangedAt) }}
                </span>
              </div>

              <span
                v-if="isStaleSample(srv)"
                class="font-mono-num text-[10px] font-medium text-status-stale"
              >
                停滞 {{ formatAgeLabel(srv.sampleAgeSec) }}
              </span>
              <span
                v-else
                class="font-mono-num text-[10px] font-medium text-status-danger"
              >
                失联 {{ formatAgeLabel(srv.sampleAgeSec) }}
              </span>
            </template>
          </div>

          <!-- ⑤ 首要异常（统一最小高度，确保同行卡片底栏像素级对齐） -->
          <button
            v-if="getPrimaryAnomaly(srv)"
            type="button"
            class="group/anom mt-auto flex min-h-[50px] w-full cursor-pointer items-center justify-between gap-2 px-2.5 py-1.5 text-left text-xs transition-colors"
            :class="[
              isLooseleaf
                ? 'll-ink-shadow-sm ll-ink-press rounded-[5px] border-[1.5px] border-l-[3.5px]'
                : 'rounded-md border',
              getPrimaryAnomaly(srv)!.severity === 'critical'
                ? isLooseleaf
                  ? 'border-[var(--ll-danger-border)] border-l-[var(--ll-danger-bar)] bg-status-danger-bg text-status-danger'
                  : 'border-[var(--ds-red-400)] bg-[var(--ds-red-100)] text-[var(--ds-red-900)] hover:bg-[var(--ds-red-200)]'
                : isLooseleaf
                  ? 'll-marker-highlight border-[var(--ll-warn-border)] border-l-[var(--ll-warn-bar)] text-ink'
                  : 'border-[var(--ds-amber-400)] bg-[var(--ds-amber-100)] text-[var(--ds-amber-900)] hover:bg-[var(--ds-amber-200)]',
            ]"
            @click.stop="openAnomaly(srv, getPrimaryAnomaly(srv)!)"
          >
            <div class="min-w-0 flex-1 space-y-0.5">
              <div class="flex items-center gap-1.5">
                <AlertTriangle
                  class="h-3 w-3 shrink-0"
                  :class="getPrimaryAnomaly(srv)!.severity === 'critical' ? '' : 'text-status-warn'"
                  aria-hidden="true"
                />
                <span class="truncate font-semibold">
                  {{ getPrimaryAnomaly(srv)!.title }}
                </span>
                <span
                  v-if="getPrimaryAnomaly(srv)!.persistedBeforeDisconnect"
                  class="shrink-0 rounded border border-current/45 px-1 py-[1px] text-[10px] font-medium leading-none"
                >
                  断联前
                </span>
              </div>
              <div class="font-mono-num truncate pl-4.5 text-[10px] opacity-85">
                直达 {{ getPrimaryAnomaly(srv)!.targetLabel }}
              </div>
            </div>

            <div class="flex shrink-0 items-center gap-1">
              <Badge
                v-if="srv.anomalies.length > 1"
                :variant="getPrimaryAnomaly(srv)!.severity === 'critical' ? 'danger' : 'warn'"
                size="xs"
                mono
              >
                +{{ srv.anomalies.length - 1 }}
              </Badge>
              <ArrowRight
                class="h-3.5 w-3.5 shrink-0 transition-transform group-hover/anom:translate-x-0.5"
                aria-hidden="true"
              />
            </div>
          </button>

          <button
            v-else-if="isStaleSample(srv)"
            type="button"
            class="mt-auto flex min-h-[50px] w-full cursor-pointer items-center justify-between gap-2 border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg px-2.5 py-1.5 text-left text-xs text-status-stale transition-colors"
            :class="
              isLooseleaf
                ? 'll-stale-hatch ll-ink-shadow-sm ll-ink-press rounded-[5px] border-[1.5px]'
                : 'rounded-md border hover:bg-muted/60'
            "
            @click.stop="openStaleMonitor(srv)"
          >
            <span class="truncate font-semibold">连续读到旧样本 · 排查探针采集</span>
            <ArrowRight class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          </button>

          <div
            v-else
            class="mt-auto flex min-h-[50px] items-center gap-1.5 rounded-[5px] border border-[var(--ll-border-subtle)] bg-paper-2/50 px-2.5 py-1.5 text-[11px] text-ink-muted"
          >
            <CheckCircle2 class="h-3.5 w-3.5 shrink-0 text-status-ok" aria-hidden="true" />
            <span>无活跃异常</span>
          </div>
        </div>

        <!-- ⑥ 承载项目数 / 快捷进入提示 -->
        <template #footer>
          <div class="flex items-center justify-between gap-2 text-[11px]">
            <span v-if="srv.hostedProjectIds.length > 0" class="inline-flex items-center gap-1.5 text-ink-2">
              <FolderKanban class="h-3.5 w-3.5 text-ink-muted" aria-hidden="true" />
              <span>
                承载 <strong class="font-mono-num font-semibold text-ink">{{ srv.hostedProjectIds.length }}</strong> 个项目
              </span>
            </span>
            <span v-else class="text-ink-muted">
              点击查看监控、容器与服务
            </span>

            <span class="font-hand inline-flex items-center gap-0.5 text-[12px] font-semibold text-[var(--ll-marker)]">
              <span>进入单机</span>
              <ArrowRight class="h-3 w-3" aria-hidden="true" />
            </span>
          </div>
        </template>
      </InkCard>
    </section>

    <AddHostDialog v-model:open="addHostOpen" />
  </div>
</template>
