<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertCircle,
  AlertTriangle,
  ArrowLeft,
  ArrowUpRight,
  Check,
  Clock,
  KeyRound,
  MessageSquare,
  Server,
  ShieldAlert,
  WifiOff,
} from 'lucide-vue-next'
import type { HostAnomaly, ServerNode } from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { useClaudeStore } from '@/stores/claude'
import { InkBadge, InkCard, MetricReading } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import {
  anomalyTabToDetailTab,
  formatClockOnly,
  formatSampleAge,
  type HostDetailTabId,
} from './hostFormat'

const props = defineProps<{
  host: ServerNode
  allServers: ServerNode[]
  activeTab: HostDetailTabId
}>()

const emit = defineEmits<{
  jumpAnomaly: [payload: { tab: HostDetailTabId; objectId: string }]
  switchHost: [hostId: string]
}>()

const route = useRoute()
const router = useRouter()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()
const claudeStore = useClaudeStore()

const isStale = computed(
  () => props.host.probeStatus === 'stale' || props.host.isRepeatedSample,
)
const isDisconnected = computed(() => props.host.probeStatus === 'disconnected')
const monitoringEnabled = computed(() => pluginStore.isEnabled('monitoring'))
const claudeEnabled = computed(() => pluginStore.isEnabled('claude'))

const probeBadgeStatus = computed(() => {
  if (props.host.probeStatus === 'disconnected') return 'offline'
  if (props.host.probeStatus === 'stale' || props.host.isRepeatedSample) return 'stale'
  return 'online'
})

const probeBadgeLabel = computed(() => {
  if (props.host.probeStatus === 'disconnected') return '探针断联'
  if (props.host.probeStatus === 'stale' || props.host.isRepeatedSample) return '重复旧样本'
  return '探针在线'
})

const memPercent = computed<number | null>(() => {
  const { memUsedGb, memTotalGb } = props.host.metrics
  if (memUsedGb === null || memTotalGb === null || memTotalGb <= 0) return null
  return Number(((memUsedGb / memTotalGb) * 100).toFixed(1))
})

const memSecondary = computed<string | null>(() => {
  const { memUsedGb, memTotalGb } = props.host.metrics
  if (memUsedGb === null || memTotalGb === null) return null
  return `${memUsedGb}/${memTotalGb}G`
})

const headerCardStatus = computed(() => {
  if (isDisconnected.value) return 'offline'
  if (isStale.value) return 'stale'
  if (props.host.anomalies.some((a) => a.severity === 'critical')) return 'danger'
  if (props.host.anomalies.length > 0) return 'warn'
  return 'ok'
})

function onHostSelectChange(event: Event) {
  const nextId = (event.target as HTMLSelectElement).value
  if (nextId && nextId !== props.host.id) {
    emit('switchHost', nextId)
  }
}

function goBackOverview() {
  router.push('/')
}

function openClaudeForHost() {
  claudeStore.openWithScope({
    type: 'host',
    targetId: props.host.id,
    label: props.host.name,
    sublabel: `${props.host.region} · ${props.host.ip}`,
    routePath: route.fullPath,
  })
}

function handleAnomalyClick(anomaly: HostAnomaly) {
  emit('jumpAnomaly', {
    tab: anomalyTabToDetailTab(anomaly.targetTab),
    objectId: anomaly.targetObjectId,
  })
}

function toggleAck(anomaly: HostAnomaly) {
  opsStore.acknowledgeAnomaly(props.host.id, anomaly.id)
}
</script>

<template>
  <div class="space-y-2">
    <!-- 顶部粘性紧凑主机身份条 -->
    <div class="sticky top-[var(--sc-topbar-h,3rem)] z-20 -mx-1 bg-paper/86 px-1 pt-0.5 pb-1.5 backdrop-blur-[3px]">
      <InkCard
        :seed="`host-identity-${host.id}`"
        :status="headerCardStatus"
        status-position="left"
        density="crisp"
        :stale="isStale"
        padding="sm"
      >
        <div class="flex flex-col gap-2">
          <!-- 第一行：返回、核心身份、状态、右侧快捷切换与 Claude -->
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex min-w-0 flex-wrap items-center gap-2">
              <Button
                variant="outline"
                size="xs"
                class="shrink-0"
                @click="goBackOverview"
              >
                <ArrowLeft class="h-3 w-3" />
                服务器总览
              </Button>

              <div class="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5">
                <h1 class="font-hand truncate text-[16.5px] font-semibold tracking-tight text-ink">
                  {{ host.name }}
                </h1>
                <span class="font-mono-num text-xs font-medium text-ink-2">
                  {{ host.id }}
                </span>
                <span class="font-mono-num hidden text-xs text-ink-muted sm:inline">
                  {{ host.hostname }}
                </span>
              </div>

              <InkBadge
                :status="probeBadgeStatus"
                :label="probeBadgeLabel"
                :dashed="isStale"
                size="xs"
              />
            </div>

            <!-- 右侧操作：快捷切换主机 + 问 Claude -->
            <div class="flex flex-wrap items-center gap-1.5">
              <label class="inline-flex items-center gap-1 text-xs text-ink-muted">
                <Server class="h-3.5 w-3.5 shrink-0 text-ink-faint" />
                <span class="sr-only">快速切换主机</span>
                <select
                  :value="host.id"
                  aria-label="切换管理的主机"
                  class="ll-ink-shadow-sm h-7 max-w-[185px] rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-surface px-2 pr-6 text-xs text-ink focus:border-[var(--ll-marker)] focus:outline-none focus:ring-2 focus:ring-[var(--ll-marker-soft)]"
                  @change="onHostSelectChange"
                >
                  <option
                    v-for="item in allServers"
                    :key="item.id"
                    :value="item.id"
                  >
                    {{ item.name }} ({{ item.id }})
                    {{ item.probeStatus === 'disconnected' ? '· 断联' : item.probeStatus === 'stale' ? '· 旧样本' : item.anomalies.length > 0 ? `· ${item.anomalies.length}异常` : '' }}
                  </option>
                </select>
              </label>

              <Button
                v-if="claudeEnabled"
                size="xs"
                variant="default"
                @click="openClaudeForHost"
              >
                <MessageSquare class="h-3 w-3" />
                问 Claude 排查此主机
              </Button>
            </div>
          </div>

          <!-- 第二行：主机元数据（地域、系统与内核、IP、独立探针凭据、采样新鲜度） -->
          <div
            class="flex flex-wrap items-center gap-x-3.5 gap-y-1 border-t border-ink-border-subtle pt-1.5 text-[11px] text-ink-2"
          >
            <span class="inline-flex items-center gap-1">
              <span class="text-ink-muted">地域</span>
              <span class="font-medium text-ink">{{ host.region }}</span>
              <span class="text-ink-faint">({{ host.provider }})</span>
            </span>

            <span class="inline-flex items-center gap-1">
              <span class="text-ink-muted">系统</span>
              <span>{{ host.os }}</span>
              <span class="font-mono-num text-ink-muted">kernel {{ host.kernel }}</span>
            </span>

            <span class="inline-flex items-center gap-1">
              <span class="text-ink-muted">IP</span>
              <span class="font-mono-num font-medium text-ink">{{ host.ip }}</span>
            </span>

            <span
              class="inline-flex items-center gap-1"
              title="每台服务器独立的只读探针凭据标识"
            >
              <KeyRound class="h-3 w-3 text-ink-faint" />
              <span class="text-ink-muted">探针凭据</span>
              <span class="font-mono-num text-ink">{{ host.credentialId }}</span>
            </span>

            <span class="inline-flex items-center gap-1">
              <Clock class="h-3 w-3 text-ink-faint" />
              <span class="text-ink-muted">新鲜度</span>
              <span
                class="font-mono-num font-medium"
                :class="
                  isDisconnected
                    ? 'text-status-danger'
                    : isStale
                      ? 'text-status-stale'
                      : 'text-status-ok'
                "
              >
                {{ formatSampleAge(host.sampleAgeSec) }}
              </span>
              <span class="font-mono-num text-ink-muted">
                (上报 {{ formatClockOnly(host.lastSampleAt) }}
                <template v-if="host.lastSampleChangedAt !== host.lastSampleAt">
                  · 变更 {{ formatClockOnly(host.lastSampleChangedAt) }}
                </template>)
              </span>
            </span>
          </div>

          <!-- 第三行：紧凑实时资源读数（受 monitoring 插件开关控制） -->
          <div
            v-if="monitoringEnabled"
            class="grid grid-cols-2 gap-x-4 gap-y-1.5 border-t border-ink-border-subtle pt-1.5 sm:grid-cols-3 lg:grid-cols-6"
          >
            <MetricReading
              label="CPU"
              :value="host.metrics.cpuPct"
              unit="%"
              :stale="isStale || isDisconnected"
              :stale-text="isDisconnected ? '断联前' : '旧'"
              layout="stacked"
            />
            <MetricReading
              label="内存"
              :value="memPercent"
              unit="%"
              :secondary="memSecondary"
              :stale="isStale || isDisconnected"
              :stale-text="isDisconnected ? '断联前' : '旧'"
              layout="stacked"
            />
            <MetricReading
              label="最高磁盘"
              :value="host.metrics.diskMaxPct"
              unit="%"
              :warn-at="80"
              :danger-at="90"
              :stale="isStale || isDisconnected"
              :stale-text="isDisconnected ? '断联前' : '旧'"
              layout="stacked"
            />
            <MetricReading
              label="Load 1m"
              :value="host.metrics.load1"
              :decimals="2"
              :show-bar="false"
              :stale="isStale || isDisconnected"
              :stale-text="isDisconnected ? '断联前' : '旧'"
              layout="stacked"
            />
            <MetricReading
              label="网络入站"
              :value="host.metrics.netRxMbps"
              unit=" Mbps"
              :show-bar="false"
              :stale="isStale || isDisconnected"
              :stale-text="isDisconnected ? '断联前' : '旧'"
              layout="stacked"
            />
            <MetricReading
              label="网络出站"
              :value="host.metrics.netTxMbps"
              unit=" Mbps"
              :show-bar="false"
              :stale="isStale || isDisconnected"
              :stale-text="isDisconnected ? '断联前' : '旧'"
              layout="stacked"
            />
          </div>
          <div
            v-else
            class="flex items-center justify-between gap-2 border-t border-ink-border-subtle pt-1.5 text-[11px] text-ink-muted"
          >
            <span>「监控与磁盘」插件已停用，顶部指标读数摘要已隐藏（历史采集数据已保留）。</span>
            <router-link
              to="/plugins?highlight=monitoring"
              class="shrink-0 font-medium text-marker underline-offset-2 hover:underline"
            >
              前往启用
            </router-link>
          </div>
        </div>
      </InkCard>
    </div>

    <!-- 断联 / 重复旧样本 / 部分缺测 纸墨警示条 -->
    <div
      v-if="isDisconnected"
      class="ll-ink-shadow-sm flex items-start gap-2.5 rounded-[var(--ll-radius)] border-[1.5px] border-l-[4px] border-[var(--ll-danger-border)] border-l-[var(--ll-danger-bar)] bg-status-danger-bg px-3 py-2 text-xs text-ink"
      role="alert"
    >
      <WifiOff class="mt-0.5 h-4 w-4 shrink-0 text-status-danger" />
      <div class="min-w-0 flex-1 space-y-0.5 leading-relaxed">
        <p class="font-hand text-[13px] font-semibold text-status-danger">
          探针已断联，下方展示断联前最后快照，断联不等于故障恢复，写操作将被内核拦截
        </p>
        <p class="text-ink-2">
          {{
            host.probeNote ||
            `最后一次收到探针心跳于 ${formatClockOnly(host.lastSampleAt)}（${formatSampleAge(host.sampleAgeSec)}），断联前未确认异常将继续保留。`
          }}
        </p>
      </div>
    </div>

    <div
      v-else-if="isStale"
      class="ll-stale-hatch ll-ink-shadow-sm flex items-start gap-2.5 rounded-[var(--ll-radius)] border-[1.5px] border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg px-3 py-2 text-xs text-ink"
      role="status"
    >
      <AlertTriangle class="mt-0.5 h-4 w-4 shrink-0 text-status-stale" />
      <div class="min-w-0 flex-1 space-y-0.5 leading-relaxed">
        <p class="font-hand text-[13px] font-semibold text-status-stale">
          探针持续重复上报旧样本（样本内容自 <span class="font-mono-num">{{ formatClockOnly(host.lastSampleChangedAt) }}</span> 起未变化，已停滞 <span class="font-mono-num">{{ formatSampleAge(host.sampleAgeSec) }}</span>）
        </p>
        <p class="text-ink-2">
          {{
            host.probeNote ||
            '虽仍能收到心跳，但采集计数器已停滞。当前所有指标均标为旧样本（stale），不代表此刻真实状态。'
          }}
        </p>
      </div>
    </div>

    <div
      v-else-if="host.probeNote"
      class="ll-ink-shadow-sm flex items-start gap-2 rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-paper-2 px-3 py-1.5 text-xs text-ink-2"
    >
      <AlertCircle class="mt-0.5 h-3.5 w-3.5 shrink-0 text-ink-muted" />
      <p class="leading-relaxed">
        {{ host.probeNote }}
      </p>
    </div>

    <!-- 紧凑异常直达条 -->
    <div
      v-if="host.anomalies.length > 0"
      class="ll-ink-shadow rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-surface px-3 py-2"
    >
      <div class="mb-1.5 flex items-center justify-between gap-2">
        <div class="flex items-center gap-1.5 text-xs font-medium text-ink">
          <ShieldAlert class="h-3.5 w-3.5 text-status-danger" />
          <span class="font-hand text-[13.5px] font-semibold">当前主机待关注异常</span>
          <Badge variant="danger" size="xs" mono>
            {{ host.anomalies.length }}
          </Badge>
        </div>
        <span class="text-[11px] text-ink-muted">点击直达对应栏目与异常对象</span>
      </div>

      <div class="flex flex-col gap-1.5">
        <div
          v-for="anom in host.anomalies"
          :key="anom.id"
          class="flex flex-wrap items-center justify-between gap-2 rounded-[var(--ll-radius)] border-[1.5px] border-l-[3.5px] px-2.5 py-1.5 text-xs transition-all"
          :class="[
            anom.acknowledged
              ? 'border-[var(--ll-border-subtle)] border-l-[var(--ll-muted-state-bar)] bg-paper opacity-75'
              : anom.severity === 'critical'
                ? 'll-ink-shadow-sm border-[var(--ll-danger-border)] border-l-[var(--ll-danger-bar)] bg-status-danger-bg/70'
                : 'll-ink-shadow-sm border-[var(--ll-warn-border)] border-l-[var(--ll-warn-bar)] bg-status-warn-bg/70',
          ]"
        >
          <div class="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-0.5">
            <InkBadge
              :status="anom.severity === 'critical' ? 'danger' : 'warn'"
              :label="anom.severity === 'critical' ? '严重' : '告警'"
              size="xs"
            />
            <span class="font-medium text-ink">{{ anom.title }}</span>
            <Badge
              v-if="anom.persistedBeforeDisconnect"
              variant="danger"
              size="xs"
            >
              断联前遗留
            </Badge>
            <Badge v-if="anom.acknowledged" variant="muted" size="xs">
              已阅
            </Badge>
            <span class="truncate text-[11px] text-ink-muted">
              {{ anom.brief }}
            </span>
          </div>

          <div class="flex shrink-0 items-center gap-1.5">
            <Button
              size="xs"
              variant="ghost"
              class="h-6 px-1.5 text-[11px]"
              @click="toggleAck(anom)"
            >
              <Check class="h-3 w-3" />
              {{ anom.acknowledged ? '取消已阅' : '标为已阅' }}
            </Button>
            <Button
              size="xs"
              variant="outline"
              class="h-6 px-2 text-[11px]"
              @click="handleAnomalyClick(anom)"
            >
              定位 {{ anom.targetLabel }}
              <ArrowUpRight class="h-3 w-3" />
            </Button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
