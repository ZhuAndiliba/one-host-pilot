<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertCircle,
  AlertTriangle,
  ArrowDown,
  ArrowLeft,
  ArrowUp,
  ArrowUpRight,
  Check,
  Clock,
  Server,
  ShieldAlert,
  Sparkles,
  WifiOff,
} from 'lucide-vue-next'
import type { HostAnomaly, ServerNode } from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { useClaudeStore } from '@/stores/claude'
import { useThemeStore } from '@/stores/theme'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Select } from '@/components/ui'
import {
  anomalyTabToDetailTab,
  formatClockOnly,
  formatFullLocalTime,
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
const { isLooseleaf } = useThemeStore()

const isStale = computed(
  () => props.host.probeStatus === 'stale' || props.host.isRepeatedSample,
)
const isDisconnected = computed(() => props.host.probeStatus === 'disconnected')
const monitoringEnabled = computed(() => pluginStore.isEnabled('monitoring'))

const probeBadgeStatus = computed(() => {
  if (props.host.probeStatus === 'disconnected') return 'offline'
  if (props.host.probeStatus === 'stale' || props.host.isRepeatedSample) return 'stale'
  return 'online'
})

const probeBadgeLabel = computed(() => {
  if (props.host.probeStatus === 'disconnected') return '探针断联'
  if (props.host.probeStatus === 'stale' || props.host.isRepeatedSample) return '重复旧样本'
  return '在线'
})

const memPercent = computed<number | null>(() => {
  const { memUsedGb, memTotalGb } = props.host.metrics
  if (memUsedGb === null || memTotalGb === null || memTotalGb <= 0) return null
  return Number(((memUsedGb / memTotalGb) * 100).toFixed(1))
})

const memSecondary = computed<string | null>(() => {
  const { memUsedGb, memTotalGb } = props.host.metrics
  if (memUsedGb === null || memTotalGb === null) return null
  return `${memUsedGb.toFixed(1)}/${memTotalGb.toFixed(1)}G`
})

const headerCardStatus = computed(() => {
  if (isDisconnected.value) return 'offline'
  if (isStale.value) return 'stale'
  if (props.host.anomalies.some((a) => a.severity === 'critical')) return 'danger'
  if (props.host.anomalies.length > 0) return 'warn'
  return 'ok'
})

function fmtPct(v: number | null): string {
  if (v === null || !Number.isFinite(v)) return '缺测'
  return `${Number.isInteger(v) ? v : v.toFixed(1)}%`
}

function fmtNum(v: number | null, digits = 2): string {
  if (v === null || !Number.isFinite(v)) return '缺测'
  return v.toFixed(digits)
}

function pctToneClass(v: number | null, warnAt = 75, dangerAt = 90): string {
  if (v === null) return 'text-ink-faint'
  if (isStale.value || isDisconnected.value) return 'text-status-stale'
  if (v >= dangerAt) return 'text-status-danger'
  if (v >= warnAt) return 'text-status-warn'
  return 'text-ink'
}

const hostSwitchOptions = computed(() =>
  props.allServers.map((item) => {
    const suffix =
      item.probeStatus === 'disconnected'
        ? ' · 断联'
        : item.probeStatus === 'stale'
          ? ' · 旧样本'
          : item.anomalies.length > 0
            ? ` · ${item.anomalies.length}异常`
            : ''
    return {
      value: item.id,
      label: `${item.name} (${item.id})${suffix}`,
    }
  }),
)

function onHostSelectChange(nextId: string) {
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

function askClaudeAboutAnomaly(anomaly: HostAnomaly) {
  claudeStore.askWithScope(
    {
      type: 'host',
      targetId: props.host.id,
      label: props.host.name,
      sublabel: `${anomaly.targetLabel} · ${props.host.ip}`,
      routePath: route.fullPath,
    },
    `请排查主机「${props.host.name}」(${props.host.id}) 上的异常：${anomaly.title}（对象：${anomaly.targetLabel}，摘要：${anomaly.brief}）。先用只读工具核查日志和状态，再给出根因与修复建议。`,
  )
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
    <!-- 顶部精简主机身份条（桌面端吸顶，移动端自然滚动避免占用首屏高度） -->
    <div
      :class="
        isLooseleaf
          ? 'lg:sticky lg:top-[var(--sc-topbar-h,3rem)] lg:z-20 -mx-1 bg-paper/90 px-1 pt-0.5 pb-1 backdrop-blur-[3px]'
          : 'lg:sticky lg:top-[var(--sc-topbar-h,3rem)] lg:z-20 -mx-1 bg-background/85 px-1 pt-0.5 pb-1 backdrop-blur-md'
      "
    >
      <InkCard
        :seed="`host-identity-${host.id}`"
        :status="headerCardStatus"
        status-position="left"
        density="crisp"
        :stale="isStale"
        padding="xs"
      >
        <div class="flex flex-col gap-1.5 px-1 py-0.5">
          <!-- 第一行：返回 + 身份 + 元数据摘要 + 右侧操作 -->
          <div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5">
            <div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
              <Button
                variant="ghost"
                size="xs"
                class="h-6 shrink-0 px-1.5 text-ink-muted hover:text-ink"
                @click="goBackOverview"
              >
                <ArrowLeft class="h-3.5 w-3.5" />
                <span class="hidden sm:inline">总览</span>
              </Button>

              <h1 class="font-hand truncate text-[15.5px] font-semibold tracking-tight text-ink">
                {{ host.name }}
              </h1>
              <span class="font-mono-num text-xs text-ink-muted">{{ host.ip }}</span>

              <InkBadge
                :status="probeBadgeStatus"
                :label="probeBadgeLabel"
                :dashed="isStale"
                size="xs"
              />

              <span class="hidden items-center gap-1.5 text-[11px] text-ink-muted md:inline-flex">
                <span>·</span>
                <span>{{ host.os || '—' }}</span>
                <span v-if="host.kernel" class="font-mono-num text-ink-faint">
                  ({{ host.kernel }})
                </span>
                <span>·</span>
                <span
                  class="font-mono-num inline-flex items-center gap-1"
                  :title="`最近上报：${formatFullLocalTime(host.lastSampleAt)}${host.lastSampleChangedAt !== host.lastSampleAt ? ` · 内容变化：${formatFullLocalTime(host.lastSampleChangedAt)}` : ''}`"
                >
                  <Clock class="h-3 w-3 text-ink-faint" />
                  <span
                    :class="
                      isDisconnected
                        ? 'text-status-danger'
                        : isStale
                          ? 'text-status-stale'
                          : 'text-ink-2'
                    "
                  >
                    {{ formatSampleAge(host.sampleAgeSec) }}
                  </span>
                </span>
              </span>
            </div>

            <!-- 右侧操作：多机时显示切换器 + 问 Claude -->
            <div class="flex shrink-0 flex-wrap items-center gap-1.5">
              <div
                v-if="allServers.length > 1"
                class="inline-flex items-center gap-1 text-xs text-ink-muted"
              >
                <Server class="h-3.5 w-3.5 shrink-0 text-ink-faint" aria-hidden="true" />
                <Select
                  :model-value="host.id"
                  :options="hostSwitchOptions"
                  aria-label="切换管理的主机"
                  size="xs"
                  class="min-w-[168px] max-w-[210px]"
                  @update:model-value="onHostSelectChange"
                />
              </div>

              <Button
                size="xs"
                variant="outline"
                class="h-6 px-2 text-[11px]"
                @click="openClaudeForHost"
              >
                <Sparkles class="h-3 w-3" :class="isLooseleaf ? 'text-marker' : 'text-foreground'" />
                <span>问 AI</span>
              </Button>
            </div>
          </div>

          <!-- 第二行：超紧凑单行内联资源读数条 -->
          <div
            v-if="monitoringEnabled"
            class="flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-border/70 pt-1.5 text-[11.5px]"
          >
            <span class="inline-flex items-baseline gap-1">
              <span class="text-ink-muted">CPU</span>
              <span class="font-mono-num font-semibold" :class="pctToneClass(host.metrics.cpuPct)">
                {{ fmtPct(host.metrics.cpuPct) }}
              </span>
            </span>

            <span class="inline-flex items-baseline gap-1">
              <span class="text-ink-muted">内存</span>
              <span class="font-mono-num font-semibold" :class="pctToneClass(memPercent)">
                {{ fmtPct(memPercent) }}
              </span>
              <span v-if="memSecondary" class="font-mono-num text-[10.5px] text-ink-muted">
                ({{ memSecondary }})
              </span>
            </span>

            <span class="inline-flex items-baseline gap-1">
              <span class="text-ink-muted">磁盘峰值</span>
              <span
                class="font-mono-num font-semibold"
                :class="pctToneClass(host.metrics.diskMaxPct, 80, 90)"
              >
                {{ fmtPct(host.metrics.diskMaxPct) }}
              </span>
            </span>

            <span class="inline-flex items-baseline gap-1">
              <span class="text-ink-muted">Load</span>
              <span class="font-mono-num font-medium text-ink">
                {{ fmtNum(host.metrics.load1, 2) }}
              </span>
            </span>

            <span class="inline-flex items-center gap-1.5">
              <span class="text-ink-muted">网络</span>
              <span class="font-mono-num inline-flex items-center gap-0.5 text-ink">
                <ArrowDown class="h-2.5 w-2.5 text-ink-muted" />
                {{ host.metrics.netRxMbps !== null ? `${host.metrics.netRxMbps.toFixed(1)}` : '缺测' }}
              </span>
              <span class="text-ink-faint">/</span>
              <span class="font-mono-num inline-flex items-center gap-0.5 text-ink">
                <ArrowUp class="h-2.5 w-2.5 text-ink-muted" />
                {{ host.metrics.netTxMbps !== null ? `${host.metrics.netTxMbps.toFixed(1)}` : '缺测' }}
              </span>
              <span class="font-mono-num text-[10px] text-ink-muted">Mbps</span>
            </span>

            <span
              v-if="host.metrics.uptimeDays !== null"
              class="font-mono-num hidden text-[11px] text-ink-muted sm:inline"
            >
              运行 {{ Math.floor(host.metrics.uptimeDays) }} 天
            </span>
          </div>

          <div
            v-else
            class="flex items-center justify-between gap-2 border-t border-border/70 pt-1 text-[11px] text-ink-muted"
          >
            <span>「监控与磁盘」插件已停用，顶部指标摘要已隐藏。</span>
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

    <!-- 断联 / 重复旧样本 / 探针说明提示条 -->
    <div
      v-if="isDisconnected"
      :class="
        isLooseleaf
          ? 'll-ink-shadow-sm flex items-center gap-2 rounded-[var(--ll-radius)] border-[1.5px] border-l-[4px] border-[var(--ll-danger-border)] border-l-[var(--ll-danger-bar)] bg-status-danger-bg px-3 py-2 text-xs text-status-danger'
          : 'flex items-center gap-2 rounded-lg border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-xs text-status-danger'
      "
      role="alert"
    >
      <WifiOff class="h-3.5 w-3.5 shrink-0" />
      <span class="font-medium">
        探针已断联，展示断联前快照，暂不可执行写操作（上次心跳 {{ formatClockOnly(host.lastSampleAt) }}）
      </span>
    </div>

    <div
      v-else-if="isStale"
      :class="
        isLooseleaf
          ? 'll-stale-hatch ll-ink-shadow-sm flex items-center gap-2 rounded-[var(--ll-radius)] border-[1.5px] border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg px-3 py-2 text-xs text-status-stale'
          : 'flex items-center gap-2 rounded-lg border border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg px-3 py-2 text-xs text-status-stale'
      "
      role="status"
    >
      <AlertTriangle class="h-3.5 w-3.5 shrink-0" />
      <span class="font-medium">
        探针数据已停滞 {{ formatSampleAge(host.sampleAgeSec) }}，上次更新 {{ formatClockOnly(host.lastSampleChangedAt) }}
      </span>
    </div>

    <div
      v-else-if="host.probeNote"
      :class="
        isLooseleaf
          ? 'flex items-start gap-2 rounded-md border border-border bg-muted/40 px-3 py-1.5 text-xs text-ink-2'
          : 'flex items-start gap-2 rounded-lg border border-border bg-card px-3 py-2 text-xs text-muted-foreground'
      "
    >
      <AlertCircle class="mt-0.5 h-3.5 w-3.5 shrink-0 text-ink-muted" />
      <p class="leading-relaxed">
        {{ host.probeNote }}
      </p>
    </div>

    <!-- 紧凑异常直达条 -->
    <div
      v-if="host.anomalies.length > 0"
      :class="
        isLooseleaf
          ? 'll-ink-shadow rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-surface px-3 py-2'
          : 'rounded-lg border border-border bg-card px-3 py-2.5 shadow-[var(--ds-shadow-small)]'
      "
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
          :class="
            isLooseleaf
              ? [
                  'flex flex-wrap items-center justify-between gap-2 rounded-md border border-l-[3px] px-2.5 py-1.5 text-xs transition-all',
                  anom.acknowledged
                    ? 'border-border border-l-[var(--ll-muted-state-bar)] bg-muted/30 opacity-75'
                    : anom.severity === 'critical'
                      ? 'border-[var(--ll-danger-border)] border-l-[var(--ll-danger-bar)] bg-status-danger-bg/70'
                      : 'border-[var(--ll-warn-border)] border-l-[var(--ll-warn-bar)] bg-status-warn-bg/70',
                ]
              : [
                  'flex flex-wrap items-center justify-between gap-2 rounded-lg border px-2.5 py-1.5 text-xs transition-colors duration-150',
                  anom.acknowledged
                    ? 'border-border bg-background opacity-75'
                    : anom.severity === 'critical'
                      ? 'border-[var(--ll-danger-border)] bg-status-danger-bg/80'
                      : 'border-[var(--ll-warn-border)] bg-status-warn-bg/80',
                ]
          "
        >
          <div class="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-0.5">
            <InkBadge
              :status="anom.severity === 'critical' ? 'danger' : 'warn'"
              :label="anom.severity === 'critical' ? '严重' : '告警'"
              size="xs"
            />
            <span class="font-medium text-ink">{{ anom.title }}</span>
            <Badge v-if="anom.persistedBeforeDisconnect" variant="danger" size="xs">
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
              :class="
                isLooseleaf
                  ? 'h-6 px-1.5 text-[11px] text-marker hover:bg-marker/10 hover:text-marker'
                  : 'h-6 px-1.5 text-[11px] text-foreground hover:bg-[var(--ds-gray-alpha-100)] hover:text-foreground'
              "
              :title="`让 Claude AI 排查「${anom.title}」`"
              @click="askClaudeAboutAnomaly(anom)"
            >
              <Sparkles class="h-3 w-3" />
              <span>AI 排查</span>
            </Button>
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
