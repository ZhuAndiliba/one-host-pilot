<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  HardDrive,
  Info,
} from 'lucide-vue-next'
import type { DiskMount, HostDetailBundle, ProbeSamplePoint, ServerNode } from '@/types/domain'
import { InkBadge, InkCard, MetricReading } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import {
  focusCardWrapperClass,
  formatClockOnly,
  formatFullLocalTime,
  formatSampleAge,
} from './hostFormat'

const props = defineProps<{
  host: ServerNode
  detail: HostDetailBundle
  focusId: string | null
}>()

const showAllSamples = ref(false)
const DEFAULT_SAMPLE_ROWS = 5

const isStale = computed(
  () => props.host.probeStatus === 'stale' || props.host.isRepeatedSample,
)
const isDisconnected = computed(() => props.host.probeStatus === 'disconnected')
const isNonFresh = computed(() => isStale.value || isDisconnected.value)

function isFatFilesystem(fsType: string | undefined): boolean {
  const f = (fsType ?? '').toLowerCase()
  return f === 'vfat' || f === 'fat32' || f === 'fat16' || f === 'msdos' || f === 'exfat'
}

function hasUnexpectedMissingField(disk: DiskMount): boolean {
  if (disk.usedPct === null) return true
  if (disk.inodePct === null && !isFatFilesystem(disk.fsType)) return true
  return false
}

function diskCardStatus(disk: DiskMount) {
  if (isDisconnected.value) return 'offline'
  if (isStale.value) return 'stale'
  if (disk.usedPct === null) return 'muted'
  if (disk.usedPct >= 90) return 'danger'
  if (disk.usedPct >= 80) return 'warn'
  return 'ok'
}

function diskBadgeStatus(disk: DiskMount) {
  if (disk.usedPct === null) return 'missing'
  if (isStale.value) return 'stale'
  if (disk.usedPct >= 90) return 'danger'
  if (disk.usedPct >= 80) return 'warn'
  return 'ok'
}

function diskBadgeLabel(disk: DiskMount): string {
  if (disk.usedPct === null) return '容量缺测'
  if (isStale.value) return '旧样本'
  if (disk.usedPct >= 90) return '高水位'
  if (disk.usedPct >= 80) return '接近阈值'
  return '正常'
}

function formatCapacityPair(usedGb: number | null, totalGb: number | null): string | null {
  if (usedGb === null || totalGb === null) return null
  return `${usedGb.toFixed(1)} / ${totalGb.toFixed(1)} GB`
}

/* ============================================================================
 * 轻量内联 SVG 趋势图（纯 Vue <svg>，零外部图表库依赖）
 * ========================================================================== */

const CHART_W = 320
const CHART_H = 84
const PAD_X = 4
const PAD_Y = 6

function buildPolyline(
  values: Array<number | null>,
  maxVal: number,
): { line: string; area: string; lastX: number; lastY: number } | null {
  const n = values.length
  if (n === 0 || maxVal <= 0) return null

  const innerW = CHART_W - PAD_X * 2
  const innerH = CHART_H - PAD_Y * 2
  const pts: Array<{ x: number; y: number }> = []

  for (let i = 0; i < n; i += 1) {
    const v = values[i]
    if (v === null || v === undefined || !Number.isFinite(v)) continue
    const clamped = Math.max(0, Math.min(maxVal, v))
    const x = n === 1 ? PAD_X + innerW / 2 : PAD_X + (i / (n - 1)) * innerW
    const y = PAD_Y + innerH - (clamped / maxVal) * innerH
    pts.push({ x: Number(x.toFixed(1)), y: Number(y.toFixed(1)) })
  }

  if (pts.length === 0) return null
  const line = pts.map((p) => `${p.x},${p.y}`).join(' ')
  const first = pts[0]!
  const last = pts[pts.length - 1]!
  const bottomY = CHART_H - PAD_Y
  const area = `${first.x},${bottomY} ${line} ${last.x},${bottomY}`
  return { line, area, lastX: last.x, lastY: last.y }
}

function summarizeSeries(values: Array<number | null>): {
  latest: number | null
  peak: number | null
} {
  let latest: number | null = null
  let peak: number | null = null
  for (const v of values) {
    if (v !== null && Number.isFinite(v)) {
      latest = v
      if (peak === null || v > peak) peak = v
    }
  }
  return { latest, peak }
}

const chronoSamples = computed<ProbeSamplePoint[]>(() => props.detail.sampleHistory)

const newestFirstSamples = computed<ProbeSamplePoint[]>(() =>
  [...props.detail.sampleHistory].reverse(),
)

const visibleSamples = computed<ProbeSamplePoint[]>(() =>
  showAllSamples.value
    ? newestFirstSamples.value
    : newestFirstSamples.value.slice(0, DEFAULT_SAMPLE_ROWS),
)

const cpuSeries = computed(() => {
  const vals = chronoSamples.value.map((p) => p.cpuPct)
  const stats = summarizeSeries(vals)
  return {
    ...stats,
    geom: buildPolyline(vals, 100),
  }
})

const memSeries = computed(() => {
  const vals = chronoSamples.value.map((p) => p.memPct)
  const stats = summarizeSeries(vals)
  return {
    ...stats,
    geom: buildPolyline(vals, 100),
  }
})

const netSeries = computed(() => {
  const rxVals = chronoSamples.value.map((p) => p.netRxMbps)
  const txVals = chronoSamples.value.map((p) => p.netTxMbps)
  const rxStats = summarizeSeries(rxVals)
  const txStats = summarizeSeries(txVals)
  const rawMax = Math.max(rxStats.peak ?? 0, txStats.peak ?? 0, 1)
  // Round ceiling cleanly so tiny traffic doesn't hug the top
  const maxScale = rawMax <= 10 ? Math.ceil(rawMax * 1.25) : Math.ceil((rawMax * 1.2) / 5) * 5
  return {
    rxLatest: rxStats.latest,
    txLatest: txStats.latest,
    peak: Math.max(rxStats.peak ?? 0, txStats.peak ?? 0),
    hasPeak: rxStats.peak !== null || txStats.peak !== null,
    maxScale,
    rxGeom: buildPolyline(rxVals, maxScale),
    txGeom: buildPolyline(txVals, maxScale),
  }
})

const timeRangeLabels = computed(() => {
  const list = chronoSamples.value
  if (list.length === 0) return { start: '', end: '' }
  return {
    start: formatClockOnly(list[0]!.at),
    end: formatClockOnly(list[list.length - 1]!.at),
  }
})

function fmt1(v: number | null): string {
  if (v === null || !Number.isFinite(v)) return '缺测'
  return v.toFixed(1)
}
</script>

<template>
  <div class="space-y-4">
    <!-- 1. 实时趋势图（CPU / 内存 / 网络 RX & TX） -->
    <InkCard
      v-if="chronoSamples.length > 0"
      :seed="`probe-trends-${host.id}`"
      :status="isDisconnected ? 'offline' : isStale ? 'stale' : 'none'"
      :stale="isStale"
      padding="sm"
    >
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <Activity class="h-4 w-4 text-marker" />
            <h2 class="font-hand text-[14.5px] font-semibold text-ink">
              近期资源趋势
            </h2>
            <Badge variant="secondary" size="xs" mono>
              最近 {{ chronoSamples.length }} 个采样点
            </Badge>
          </div>
          <div class="font-mono-num flex flex-wrap items-center gap-2 text-[11px] text-ink-muted">
            <span :title="formatFullLocalTime(host.lastSampleAt)">
              {{ timeRangeLabels.start }} – {{ timeRangeLabels.end }}
            </span>
            <span>·</span>
            <span>更新于 {{ formatSampleAge(host.sampleAgeSec) }}</span>
          </div>
        </div>
      </template>

      <div class="grid grid-cols-1 gap-3 lg:grid-cols-3">
        <!-- CPU 趋势 -->
        <div class="rounded-md border border-border bg-paper px-3 py-2.5">
          <div class="mb-1.5 flex items-baseline justify-between gap-2 text-xs">
            <span class="font-medium text-ink">CPU 使用率</span>
            <div class="font-mono-num flex items-baseline gap-2 text-[11px]">
              <span class="font-semibold text-ink">
                {{ cpuSeries.latest !== null ? `${fmt1(cpuSeries.latest)}%` : '缺测' }}
              </span>
              <span class="text-ink-muted">
                峰值 {{ cpuSeries.peak !== null ? `${fmt1(cpuSeries.peak)}%` : '—' }}
              </span>
            </div>
          </div>
          <svg
            :viewBox="`0 0 ${CHART_W} ${CHART_H}`"
            class="h-[74px] w-full overflow-visible"
            role="img"
            aria-label="CPU 使用率趋势图"
          >
            <line :x1="PAD_X" :x2="CHART_W - PAD_X" :y1="CHART_H / 2" :y2="CHART_H / 2" stroke="currentColor" class="text-border" stroke-dasharray="3 3" stroke-width="0.75" />
            <line :x1="PAD_X" :x2="CHART_W - PAD_X" :y1="CHART_H - PAD_Y" :y2="CHART_H - PAD_Y" stroke="currentColor" class="text-border" stroke-width="0.75" />
            <template v-if="cpuSeries.geom">
              <polygon :points="cpuSeries.geom.area" fill="var(--ll-marker)" fill-opacity="0.12" />
              <polyline
                :points="cpuSeries.geom.line"
                fill="none"
                stroke="var(--ll-marker)"
                stroke-width="1.75"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
              <circle :cx="cpuSeries.geom.lastX" :cy="cpuSeries.geom.lastY" r="2.5" fill="var(--ll-marker)" />
            </template>
          </svg>
        </div>

        <!-- 内存趋势 -->
        <div class="rounded-md border border-border bg-paper px-3 py-2.5">
          <div class="mb-1.5 flex items-baseline justify-between gap-2 text-xs">
            <span class="font-medium text-ink">内存占用</span>
            <div class="font-mono-num flex items-baseline gap-2 text-[11px]">
              <span class="font-semibold text-ink">
                {{ memSeries.latest !== null ? `${fmt1(memSeries.latest)}%` : '缺测' }}
              </span>
              <span class="text-ink-muted">
                峰值 {{ memSeries.peak !== null ? `${fmt1(memSeries.peak)}%` : '—' }}
              </span>
            </div>
          </div>
          <svg
            :viewBox="`0 0 ${CHART_W} ${CHART_H}`"
            class="h-[74px] w-full overflow-visible"
            role="img"
            aria-label="内存占用趋势图"
          >
            <line :x1="PAD_X" :x2="CHART_W - PAD_X" :y1="CHART_H / 2" :y2="CHART_H / 2" stroke="currentColor" class="text-border" stroke-dasharray="3 3" stroke-width="0.75" />
            <line :x1="PAD_X" :x2="CHART_W - PAD_X" :y1="CHART_H - PAD_Y" :y2="CHART_H - PAD_Y" stroke="currentColor" class="text-border" stroke-width="0.75" />
            <template v-if="memSeries.geom">
              <polygon :points="memSeries.geom.area" fill="var(--ll-ok-bar)" fill-opacity="0.12" />
              <polyline
                :points="memSeries.geom.line"
                fill="none"
                stroke="var(--ll-ok-bar)"
                stroke-width="1.75"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
              <circle :cx="memSeries.geom.lastX" :cy="memSeries.geom.lastY" r="2.5" fill="var(--ll-ok-bar)" />
            </template>
          </svg>
        </div>

        <!-- 网络 RX / TX 趋势 -->
        <div class="rounded-md border border-border bg-paper px-3 py-2.5">
          <div class="mb-1.5 flex flex-wrap items-baseline justify-between gap-1 text-xs">
            <span class="font-medium text-ink">网络 RX / TX</span>
            <div class="font-mono-num flex items-baseline gap-2 text-[11px]">
              <span class="font-semibold text-status-ok">
                ↓{{ netSeries.rxLatest !== null ? fmt1(netSeries.rxLatest) : '缺测' }}
              </span>
              <span class="font-semibold text-[var(--ll-marker)]">
                ↑{{ netSeries.txLatest !== null ? fmt1(netSeries.txLatest) : '缺测' }}
              </span>
              <span class="text-ink-muted">
                峰值 {{ netSeries.hasPeak ? `${fmt1(netSeries.peak)}M` : '—' }}
              </span>
            </div>
          </div>
          <svg
            :viewBox="`0 0 ${CHART_W} ${CHART_H}`"
            class="h-[74px] w-full overflow-visible"
            role="img"
            aria-label="网络吞吐趋势图"
          >
            <line :x1="PAD_X" :x2="CHART_W - PAD_X" :y1="CHART_H / 2" :y2="CHART_H / 2" stroke="currentColor" class="text-border" stroke-dasharray="3 3" stroke-width="0.75" />
            <line :x1="PAD_X" :x2="CHART_W - PAD_X" :y1="CHART_H - PAD_Y" :y2="CHART_H - PAD_Y" stroke="currentColor" class="text-border" stroke-width="0.75" />
            <template v-if="netSeries.rxGeom">
              <polyline
                :points="netSeries.rxGeom.line"
                fill="none"
                stroke="var(--ll-ok-bar)"
                stroke-width="1.6"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </template>
            <template v-if="netSeries.txGeom">
              <polyline
                :points="netSeries.txGeom.line"
                fill="none"
                stroke="var(--ll-marker)"
                stroke-width="1.6"
                stroke-dasharray="4 2"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </template>
          </svg>
        </div>
      </div>
    </InkCard>

    <!-- 2. 真实挂载点（已去重） -->
    <div class="space-y-2.5">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-1.5">
          <HardDrive class="h-4 w-4 text-marker" />
          <h2 class="font-hand text-[14.5px] font-semibold text-ink">
            真实磁盘与挂载点（已去重）
          </h2>
          <Badge variant="secondary" size="xs" mono>
            {{ detail.disks.length }} 个挂载点
          </Badge>
        </div>
        <span class="inline-flex items-center gap-1 text-[11px] text-ink-muted">
          <CheckCircle2 class="h-3.5 w-3.5 text-status-ok" />
          已自动过滤 Docker overlay2、bind mount、/snap 与 tmpfs 重复挂载
        </span>
      </div>

      <InkCard
        v-if="detail.disks.length === 0"
        :seed="`disk-empty-${host.id}`"
        status="muted"
        padding="md"
      >
        <p class="text-xs text-ink-muted">当前暂无探针上报的磁盘挂载点数据。</p>
      </InkCard>

      <div v-else class="grid grid-cols-1 gap-2.5 md:grid-cols-2">
        <div
          v-for="disk in detail.disks"
          :key="disk.id"
          :data-focus-id="disk.id"
          class="rounded-[var(--ll-radius)]"
          :class="focusCardWrapperClass(focusId === disk.id)"
        >
          <InkCard
            :seed="`disk-${host.id}-${disk.id}`"
            :status="diskCardStatus(disk)"
            :selected="focusId === disk.id"
            status-position="left"
            :stale="isStale"
            padding="sm"
          >
            <div class="space-y-2.5">
              <!-- 挂载点头部 -->
              <div class="flex flex-wrap items-start justify-between gap-2">
                <div class="min-w-0">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <span class="font-mono-num text-sm font-semibold text-ink">
                      {{ disk.mountPoint }}
                    </span>
                    <Badge variant="outline" size="xs" mono>
                      {{ disk.fsType }}
                    </Badge>
                  </div>
                  <div class="mt-0.5 font-mono-num text-[11px] text-ink-muted">
                    设备：{{ disk.device }}
                  </div>
                </div>

                <InkBadge
                  :status="diskBadgeStatus(disk)"
                  :label="diskBadgeLabel(disk)"
                  :dashed="isStale || disk.usedPct === null"
                  size="xs"
                />
              </div>

              <!-- 读数：容量使用率 + Inode 占比（FAT 文件系统无 Inode 概念，展示不适用） -->
              <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
                <div class="rounded-md border border-border/70 bg-paper px-2.5 py-2">
                  <MetricReading
                    label="空间使用率"
                    :value="disk.usedPct"
                    unit="%"
                    :secondary="formatCapacityPair(disk.usedGb, disk.totalGb)"
                    :warn-at="80"
                    :danger-at="90"
                    :stale="isNonFresh"
                    :stale-text="isDisconnected ? '断联前' : '旧样本'"
                    missing-text="缺测"
                    :show-bar="true"
                  />
                </div>
                <div class="rounded-md border border-border/70 bg-paper px-2.5 py-2">
                  <div
                    v-if="disk.inodePct === null && isFatFilesystem(disk.fsType)"
                    class="flex h-full flex-col justify-between gap-1"
                  >
                    <span class="text-[11px] text-ink-muted">Inode 占比</span>
                    <span class="font-mono-num text-xs text-ink-faint">
                      不适用 ({{ disk.fsType }})
                    </span>
                  </div>
                  <MetricReading
                    v-else
                    label="Inode 占比"
                    :value="disk.inodePct"
                    unit="%"
                    :warn-at="75"
                    :danger-at="90"
                    :stale="isNonFresh"
                    :stale-text="isDisconnected ? '断联前' : '旧样本'"
                    missing-text="缺测"
                    :show-bar="true"
                  />
                </div>
              </div>

              <!-- 仅对非 FAT 的真正字段缺测显示提示 -->
              <div
                v-if="hasUnexpectedMissingField(disk)"
                class="flex items-start gap-1.5 rounded-md border border-dashed border-border bg-muted/40 px-2 py-1.5 text-[11px] text-ink-2"
              >
                <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0 text-status-warn" />
                <span>
                  该挂载点存在字段缺测（探针返回 <span class="font-mono-num">null</span>），面板按「缺测」原样呈现，绝不回填为 <span class="font-mono-num">0%</span>。
                </span>
              </div>

              <p
                v-if="disk.note"
                class="flex items-start gap-1.5 text-[11px] leading-relaxed text-ink-2"
              >
                <Info class="mt-0.5 h-3 w-3 shrink-0 text-ink-faint" />
                <span>{{ disk.note }}</span>
              </p>
            </div>
          </InkCard>
        </div>
      </div>
    </div>

    <!-- 3. 近期采样轨迹（最新优先 + 默认折叠至最近 5 条） -->
    <InkCard
      :seed="`probe-history-${host.id}`"
      :status="isDisconnected ? 'offline' : isStale ? 'stale' : 'none'"
      :stale="isStale"
      padding="sm"
    >
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <Activity class="h-4 w-4 text-marker" />
            <h3 class="font-hand text-[14.5px] font-semibold text-ink">
              探针采样明细（最新优先）
            </h3>
            <Badge variant="outline" size="xs" mono>
              v{{ host.probeVersion.replace(/^v/, '') }}
            </Badge>
          </div>
          <div class="flex flex-wrap items-center gap-2 font-mono-num text-[11px] text-ink-muted">
            <span :title="formatFullLocalTime(host.lastSampleAt)">
              最近上报 {{ formatClockOnly(host.lastSampleAt) }}
            </span>
            <template v-if="host.lastSampleChangedAt !== host.lastSampleAt">
              <span>·</span>
              <span :title="formatFullLocalTime(host.lastSampleChangedAt)">
                内容变化 {{ formatClockOnly(host.lastSampleChangedAt) }}
              </span>
            </template>
            <Button
              v-if="newestFirstSamples.length > DEFAULT_SAMPLE_ROWS"
              size="xs"
              variant="outline"
              class="h-6 px-2 text-[11px]"
              @click="showAllSamples = !showAllSamples"
            >
              <ChevronUp v-if="showAllSamples" class="h-3 w-3" />
              <ChevronDown v-else class="h-3 w-3" />
              {{
                showAllSamples
                  ? `收起至最近 ${DEFAULT_SAMPLE_ROWS} 条`
                  : `展开全部 ${newestFirstSamples.length} 条`
              }}
            </Button>
          </div>
        </div>
      </template>

      <div v-if="newestFirstSamples.length === 0" class="py-3 text-xs text-ink-muted">
        当前暂无历史采样点，等待探针持续上报。
      </div>

      <div v-else class="overflow-x-auto">
        <table class="w-full min-w-[540px] border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-border text-[11px] text-ink-muted">
              <th class="py-1.5 pr-3 font-medium">本地时刻</th>
              <th class="py-1.5 px-3 font-medium">CPU</th>
              <th class="py-1.5 px-3 font-medium">内存</th>
              <th class="py-1.5 px-3 font-medium">入站 (Rx)</th>
              <th class="py-1.5 px-3 font-medium">出站 (Tx)</th>
              <th class="py-1.5 pl-3 text-right font-medium">样本判定</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border/60">
            <tr
              v-for="pt in visibleSamples"
              :key="pt.at"
              class="transition-colors hover:bg-surface-hover"
              :class="pt.isRepeated ? 'll-stale-hatch' : ''"
            >
              <td
                class="py-1.5 pr-3 font-mono-num font-medium text-ink"
                :title="formatFullLocalTime(pt.at)"
              >
                {{ formatClockOnly(pt.at) }}
              </td>
              <td class="py-1.5 px-3">
                <MetricReading
                  :value="pt.cpuPct"
                  unit="%"
                  :decimals="1"
                  layout="row"
                  :stale="Boolean(pt.isRepeated)"
                  missing-text="缺测"
                  class="max-w-[130px]"
                />
              </td>
              <td class="py-1.5 px-3">
                <MetricReading
                  :value="pt.memPct"
                  unit="%"
                  :decimals="1"
                  layout="row"
                  :stale="Boolean(pt.isRepeated)"
                  missing-text="缺测"
                  class="max-w-[130px]"
                />
              </td>
              <td class="py-1.5 px-3">
                <MetricReading
                  :value="pt.netRxMbps"
                  unit=" Mbps"
                  :decimals="2"
                  layout="inline"
                  :stale="Boolean(pt.isRepeated)"
                  missing-text="缺测"
                />
              </td>
              <td class="py-1.5 px-3">
                <MetricReading
                  :value="pt.netTxMbps"
                  unit=" Mbps"
                  :decimals="2"
                  layout="inline"
                  :stale="Boolean(pt.isRepeated)"
                  missing-text="缺测"
                />
              </td>
              <td class="py-1.5 pl-3 text-right">
                <Badge v-if="pt.isRepeated" variant="stale" size="xs">
                  重复旧样本
                </Badge>
                <Badge
                  v-else-if="pt.cpuPct === null && pt.memPct === null"
                  variant="muted"
                  size="xs"
                >
                  失联无样本
                </Badge>
                <Badge
                  v-else-if="pt.netRxMbps === null || pt.netTxMbps === null"
                  variant="warn"
                  size="xs"
                >
                  部分缺测
                </Badge>
                <Badge v-else variant="ok" size="xs">
                  有效新样本
                </Badge>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </InkCard>
  </div>
</template>
