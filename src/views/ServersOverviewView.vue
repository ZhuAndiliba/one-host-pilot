<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowDown,
  ArrowRight,
  ArrowUp,
  CheckCircle2,
  Clock,
  FolderKanban,
  RotateCcw,
  Search,
  WifiOff,
} from 'lucide-vue-next'
import { InkBadge, InkCard, InkDivider, MetricReading } from '@/components/looseleaf'
import type { InkCardStatus } from '@/components/looseleaf'
import { Badge, Button, Input } from '@/components/ui'
import PluginDisabledNotice from '@/components/kernel/PluginDisabledNotice.vue'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { useThemeStore } from '@/stores/theme'
import type { HostAnomaly, ProbeStatus, ServerNode } from '@/types/domain'

const router = useRouter()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()
const { isLooseleaf } = useThemeStore()

const searchQuery = ref('')
const selectedRegion = ref<string>('all')
const selectedProbeStatus = ref<'all' | ProbeStatus>('all')
const onlyAbnormal = ref(false)

const monitoringEnabled = computed(() => pluginStore.isEnabled('monitoring'))

const regions = computed<string[]>(() => {
  const seen = new Set<string>()
  for (const srv of opsStore.servers.value) {
    seen.add(srv.region)
  }
  return Array.from(seen)
})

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
  return `${memUsedGb.toFixed(1)}/${memTotalGb}G`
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

function formatClock(iso: string): string {
  // Display UTC/ISO HH:MM:SS consistently with deterministic mock timestamps
  return iso.length >= 19 ? iso.slice(11, 19) : iso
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
  onlyAbnormal.value = false
}

function handleResetDemo() {
  opsStore.resetDemoState()
}
</script>

<template>
  <div class="space-y-3">
    <!-- Compact Filter & Status Toolbar -->
    <InkCard
      as="section"
      seed="servers-filter-bar"
      density="subtle"
      padding="xs"
      aria-label="服务器筛选栏"
    >
      <div class="flex flex-col gap-2 px-1 py-0.5">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <!-- Probe status quick filter pills -->
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              class="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md border px-2 text-xs font-medium transition-all"
              :class="
                selectedProbeStatus === 'all'
                  ? isLooseleaf
                    ? 'll-marker-highlight ll-ink-shadow-sm border-[1.5px] border-[var(--ll-border-strong)] font-semibold text-ink'
                    : 'border-primary bg-primary text-primary-foreground shadow-xs'
                  : 'border-border bg-secondary/70 text-ink-2 hover:bg-surface-hover hover:text-ink'
              "
              @click="selectedProbeStatus = 'all'"
            >
              <span>全部节点</span>
              <span class="font-mono-num text-[11px]">{{ opsStore.summaryStats.value.totalServers }}</span>
            </button>

            <button
              type="button"
              class="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[5px] border px-2 text-xs font-medium transition-all"
              :class="
                selectedProbeStatus === 'online'
                  ? 'll-ink-shadow-sm border-[1.5px] border-[var(--ll-ok-border)] bg-status-ok-bg font-semibold text-status-ok'
                  : 'border-[var(--ll-border-subtle)] bg-paper-2/70 text-ink-2 hover:border-[var(--ll-border)] hover:bg-surface-hover'
              "
              @click="selectedProbeStatus = selectedProbeStatus === 'online' ? 'all' : 'online'"
            >
              <span class="h-1.5 w-1.5 rounded-full bg-status-ok" aria-hidden="true" />
              <span>在线</span>
              <span class="font-mono-num text-[11px]">{{ opsStore.summaryStats.value.onlineServers }}</span>
            </button>

            <button
              type="button"
              class="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[5px] border px-2 text-xs font-medium transition-all"
              :class="
                selectedProbeStatus === 'stale'
                  ? 'll-ink-shadow-sm border-[1.5px] border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg font-semibold text-status-stale'
                  : 'border-[var(--ll-border-subtle)] bg-paper-2/70 text-ink-2 hover:border-[var(--ll-border)] hover:bg-surface-hover'
              "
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
              class="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[5px] border px-2 text-xs font-medium transition-all"
              :class="
                selectedProbeStatus === 'disconnected'
                  ? 'll-ink-shadow-sm border-[1.5px] border-[var(--ll-danger-border)] bg-status-danger-bg font-semibold text-status-danger'
                  : 'border-[var(--ll-border-subtle)] bg-paper-2/70 text-ink-2 hover:border-[var(--ll-border)] hover:bg-surface-hover'
              "
              @click="
                selectedProbeStatus =
                  selectedProbeStatus === 'disconnected' ? 'all' : 'disconnected'
              "
            >
              <span
                class="h-1.5 w-1.5 rounded-full border-[1.5px] border-status-muted"
                aria-hidden="true"
              />
              <span>断联</span>
              <span class="font-mono-num text-[11px]">
                {{ opsStore.summaryStats.value.disconnectedServers }}
              </span>
            </button>
          </div>

          <!-- Right action: reset mock dataset -->
          <Button
            variant="outline"
            size="xs"
            title="将所有主机状态、异常、服务与审计记录重置为初始原型数据"
            @click="handleResetDemo"
          >
            <RotateCcw class="h-3 w-3" />
            <span>重置原型数据</span>
          </Button>
        </div>

        <!-- Second compact row: search, region, abnormal toggle -->
        <div class="flex flex-wrap items-center gap-2">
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

          <select
            v-model="selectedRegion"
            aria-label="按地域筛选"
            class="ll-ink-shadow-sm h-7 cursor-pointer rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-surface px-2 text-xs text-ink focus:border-[var(--ll-marker)] focus:outline-none"
          >
            <option value="all">全部地域 ({{ regions.length }})</option>
            <option v-for="reg in regions" :key="reg" :value="reg">
              {{ reg }}
            </option>
          </select>

          <button
            type="button"
            class="ll-ink-press inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[var(--ll-radius)] border-[1.5px] px-2.5 text-xs font-medium"
            :class="
              onlyAbnormal
                ? 'll-ink-shadow-sm border-[var(--ll-danger-border)] bg-status-danger-bg font-semibold text-status-danger'
                : 'border-[var(--ll-border)] bg-surface text-ink-2 hover:bg-surface-hover'
            "
            @click="onlyAbnormal = !onlyAbnormal"
          >
            <AlertTriangle class="h-3 w-3" aria-hidden="true" />
            <span>仅看异常主机</span>
            <span class="font-mono-num text-[11px]">({{ abnormalHostCount }})</span>
          </button>

          <span class="font-mono-num ml-auto text-[11px] text-ink-muted">
            显示 {{ filteredServers.length }} / {{ opsStore.servers.value.length }} 台
          </span>
        </div>
      </div>
    </InkCard>

    <!-- Empty filter result -->
    <InkCard
      v-if="filteredServers.length === 0"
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

    <!-- Compact Multi-Column Server Grid (Nezha-style high-density scan) -->
    <section
      v-else
      aria-label="服务器列表"
      class="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3"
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
        class="flex flex-col"
        @click="openHost(srv)"
      >
        <!-- ① 节点信息 + ② 探针状态 -->
        <template #header>
          <div class="flex items-start justify-between gap-2">
            <div class="min-w-0 space-y-0.5">
              <div class="flex min-w-0 items-center gap-1.5">
                <h2 class="font-hand truncate text-[14.5px] font-semibold leading-tight text-ink">
                  {{ srv.name }}
                </h2>
                <span class="font-mono-num shrink-0 text-[11px] text-ink-muted">
                  {{ srv.id }}
                </span>
              </div>
              <div class="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-[11px] text-ink-muted">
                <span>{{ srv.region }}</span>
                <span aria-hidden="true">·</span>
                <span>{{ srv.os }}</span>
                <span aria-hidden="true">·</span>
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
                label="重复旧样本"
                size="xs"
              />
              <InkBadge
                v-else
                status="offline"
                label="断联"
                size="xs"
              />

              <span
                v-if="srv.probeStatus === 'disconnected'"
                class="inline-flex items-center gap-1 rounded-[3px] border-[1.5px] border-[var(--ll-danger-border)] bg-status-danger-bg px-1 py-[1px] text-[10px] font-semibold leading-none text-status-danger"
                title="探针断联不代表故障已恢复，断联前未确认异常仍保留"
              >
                <WifiOff class="h-2.5 w-2.5 shrink-0" aria-hidden="true" />
                断联≠恢复
              </span>
            </div>
          </div>
        </template>

        <div class="space-y-2.5">
          <!-- ③ 关键资源读数（受 monitoring 插件开关控制） -->
          <div v-if="monitoringEnabled" class="grid grid-cols-2 gap-x-3 gap-y-2">
            <MetricReading
              label="CPU"
              :value="srv.metrics.cpuPct"
              unit="%"
              :secondary="
                srv.metrics.load1 !== null ? `Load ${srv.metrics.load1.toFixed(2)}` : null
              "
              :stale="isStaleSample(srv)"
              stale-text="旧"
              missing-text="缺测"
            />

            <MetricReading
              label="内存"
              :value="getMemPercent(srv)"
              unit="%"
              :secondary="getMemSecondary(srv)"
              :stale="isStaleSample(srv)"
              stale-text="旧"
              missing-text="缺测"
            />

            <MetricReading
              label="磁盘峰值"
              :value="srv.metrics.diskMaxPct"
              unit="%"
              :warn-at="80"
              :danger-at="90"
              :stale="isStaleSample(srv)"
              stale-text="旧"
              missing-text="缺测"
            />

            <!-- 网络收发（区分下行/上行，null 独立显示缺测绝不为 0） -->
            <div class="flex min-w-0 flex-col justify-between gap-1">
              <div class="flex items-center justify-between gap-1">
                <span class="truncate text-[11px] text-ink-muted">网络收发</span>
                <span
                  v-if="isStaleSample(srv)"
                  class="shrink-0 rounded border border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg px-1 py-[1px] text-[10px] leading-none text-status-stale"
                >
                  旧
                </span>
              </div>
              <div class="flex flex-col gap-0.5">
                <div class="flex items-center justify-between gap-1 text-[11px]">
                  <span class="inline-flex items-center gap-0.5 text-ink-muted">
                    <ArrowDown class="h-2.5 w-2.5" aria-hidden="true" />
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
                    <ArrowUp class="h-2.5 w-2.5" aria-hidden="true" />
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

          <!-- ④ 采样时间（严格区分最近采样 vs 样本变化时间） -->
          <div class="flex flex-wrap items-center justify-between gap-x-2 gap-y-1 text-[11px] text-ink-muted">
            <div class="font-mono-num flex flex-wrap items-center gap-x-2 gap-y-0.5">
              <span class="inline-flex items-center gap-1" title="ohpd 最近一次收到探针回报时间">
                <Clock class="h-3 w-3 shrink-0" aria-hidden="true" />
                采样 {{ formatClock(srv.lastSampleAt) }}
              </span>
              <span
                title="采样内容实际发生变化的最后时刻"
                :class="
                  isStaleSample(srv)
                    ? 'font-medium text-status-stale'
                    : srv.probeStatus === 'disconnected'
                      ? 'font-medium text-status-danger'
                      : ''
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
              v-else-if="srv.probeStatus === 'disconnected'"
              class="font-mono-num text-[10px] font-medium text-status-danger"
            >
              失联 {{ formatAgeLabel(srv.sampleAgeSec) }}
            </span>
            <span v-else class="font-mono-num text-[10px] text-ink-faint">
              {{ formatAgeLabel(srv.sampleAgeSec) }}
            </span>
          </div>

          <!-- ⑤ 首要异常（点击直达目标对象，绝不让用户从概览重新找） -->
          <button
            v-if="getPrimaryAnomaly(srv)"
            type="button"
            class="group/anom ll-ink-shadow-sm ll-ink-press flex w-full cursor-pointer items-center justify-between gap-2 px-2 py-1.5 text-left text-xs"
            :class="[
              isLooseleaf
                ? 'rounded-[5px] border-[1.5px] border-l-[3.5px]'
                : 'rounded-md border border-l-[3px]',
              getPrimaryAnomaly(srv)!.severity === 'critical'
                ? 'border-[var(--ll-danger-border)] border-l-[var(--ll-danger-bar)] bg-status-danger-bg text-status-danger'
                : isLooseleaf
                  ? 'll-marker-highlight border-[var(--ll-warn-border)] border-l-[var(--ll-warn-bar)] text-ink'
                  : 'border-[var(--ll-warn-border)] border-l-[var(--ll-warn-bar)] bg-status-warn-bg text-status-warn',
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
            class="ll-stale-hatch ll-ink-shadow-sm ll-ink-press flex w-full cursor-pointer items-center justify-between gap-2 rounded-[5px] border-[1.5px] border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg px-2 py-1.5 text-left text-xs text-status-stale"
            @click.stop="openStaleMonitor(srv)"
          >
            <span class="truncate font-semibold">连续读到重复旧样本 · 排查探针采集</span>
            <ArrowRight class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          </button>

          <div
            v-else
            class="flex items-center gap-1.5 rounded-[5px] border border-[var(--ll-border-subtle)] bg-paper-2/50 px-2 py-1.5 text-[11px] text-ink-muted"
          >
            <CheckCircle2 class="h-3.5 w-3.5 shrink-0 text-status-ok" aria-hidden="true" />
            <span>无活跃异常</span>
          </div>
        </div>

        <!-- ⑥ 承载项目数（仅放数字，具体项目进入单机详情查看） -->
        <template #footer>
          <div class="flex items-center justify-between gap-2 text-[11px]">
            <span class="inline-flex items-center gap-1.5 text-ink-2">
              <FolderKanban class="h-3.5 w-3.5 text-ink-muted" aria-hidden="true" />
              <span v-if="srv.hostedProjectIds.length > 0">
                承载 <strong class="font-mono-num font-semibold text-ink">{{ srv.hostedProjectIds.length }}</strong> 个项目
              </span>
              <span v-else class="text-ink-muted">承载 <span class="font-mono-num">0</span> 个项目</span>
            </span>

            <span class="font-hand inline-flex items-center gap-0.5 text-[12px] font-semibold text-[var(--ll-marker)]">
              <span>进入单机</span>
              <ArrowRight class="h-3 w-3" aria-hidden="true" />
            </span>
          </div>
        </template>
      </InkCard>
    </section>
  </div>
</template>
