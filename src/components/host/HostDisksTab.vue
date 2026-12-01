<script setup lang="ts">
import { computed } from 'vue'
import { Activity, AlertTriangle, CheckCircle2, HardDrive, Info } from 'lucide-vue-next'
import type { DiskMount, HostDetailBundle, ServerNode } from '@/types/domain'
import { InkBadge, InkCard, MetricReading } from '@/components/looseleaf'
import { Badge } from '@/components/ui'
import { focusCardWrapperClass, formatClockOnly, formatSampleAge } from './hostFormat'

const props = defineProps<{
  host: ServerNode
  detail: HostDetailBundle
  focusId: string | null
}>()

const isStale = computed(
  () => props.host.probeStatus === 'stale' || props.host.isRepeatedSample,
)
const isDisconnected = computed(() => props.host.probeStatus === 'disconnected')
const isNonFresh = computed(() => isStale.value || isDisconnected.value)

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
</script>

<template>
  <div class="space-y-4">
    <!-- 1. 真实挂载点（已去重） -->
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
          探针已自动过滤 Docker overlay2、bind mount、/snap 与 tmpfs 重复挂载
        </span>
      </div>

      <div class="grid grid-cols-1 gap-2.5 md:grid-cols-2">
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
                    <Badge variant="secondary" size="xs">
                      真实挂载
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

              <!-- 读数：容量使用率 + Inode 占比（严禁 null 渲染为 0%） -->
              <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
                <div class="rounded-[4px] border border-ink-border-subtle bg-paper px-2.5 py-2">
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
                <div class="rounded-[4px] border border-ink-border-subtle bg-paper px-2.5 py-2">
                  <MetricReading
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

              <!-- 缺测特别提示或备注 -->
              <div
                v-if="disk.usedPct === null || disk.inodePct === null"
                class="flex items-start gap-1.5 rounded-[4px] border border-dashed border-[var(--ll-border)] bg-paper-2 px-2 py-1.5 text-[11px] text-ink-2"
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

    <!-- 2. 探针采样新鲜度与近期样本轨迹 -->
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
              探针采样轨迹与新鲜度检验
            </h3>
            <Badge variant="outline" size="xs" mono>
              {{ host.probeVersion }}
            </Badge>
          </div>
          <div class="flex flex-wrap items-center gap-2 font-mono-num text-[11px] text-ink-muted">
            <span>最近上报 {{ formatClockOnly(host.lastSampleAt) }}</span>
            <span>·</span>
            <span>内容最后变化 {{ formatClockOnly(host.lastSampleChangedAt) }}</span>
            <span>·</span>
            <span>距今 {{ formatSampleAge(host.sampleAgeSec) }}</span>
          </div>
        </div>
      </template>

      <div class="overflow-x-auto">
        <table class="w-full min-w-[540px] border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-[var(--ll-border)] text-[11px] text-ink-muted">
              <th class="py-1.5 pr-3 font-medium">采样时刻</th>
              <th class="py-1.5 px-3 font-medium">CPU</th>
              <th class="py-1.5 px-3 font-medium">内存</th>
              <th class="py-1.5 px-3 font-medium">网络入站 (Rx)</th>
              <th class="py-1.5 px-3 font-medium">网络出站 (Tx)</th>
              <th class="py-1.5 pl-3 text-right font-medium">样本判定</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-[var(--ll-border-subtle)]">
            <tr
              v-for="pt in detail.sampleHistory"
              :key="pt.at"
              class="transition-colors hover:bg-surface-hover"
              :class="pt.isRepeated ? 'll-stale-hatch' : ''"
            >
              <td class="py-1.5 pr-3 font-mono-num font-medium text-ink">
                {{ pt.at }}
              </td>
              <td class="py-1.5 px-3">
                <MetricReading
                  :value="pt.cpuPct"
                  unit="%"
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
                  layout="inline"
                  :stale="Boolean(pt.isRepeated)"
                  missing-text="缺测"
                />
              </td>
              <td class="py-1.5 px-3">
                <MetricReading
                  :value="pt.netTxMbps"
                  unit=" Mbps"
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
