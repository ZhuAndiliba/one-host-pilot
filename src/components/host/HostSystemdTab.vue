<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  ChevronDown,
  ChevronRight,
  Cog,
  ExternalLink,
  RefreshCw,
  RotateCcw,
  Terminal,
} from 'lucide-vue-next'
import type { ServerNode, SystemdUnit } from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { InkBadge, InkCard, MetricReading } from '@/components/looseleaf'
import { Badge, Button, Input } from '@/components/ui'
import { focusCardWrapperClass, formatTimeShort } from './hostFormat'

const props = defineProps<{
  host: ServerNode
  units: SystemdUnit[]
  focusId: string | null
}>()

const router = useRouter()
const opsStore = useOpsStore()

type StatusFilter = 'all' | 'abnormal' | 'active'
const statusFilter = ref<StatusFilter>('all')
const keyword = ref('')
const expandedIds = ref<Set<string>>(new Set())

// 聚焦时自动展开日志并确保不被筛选隐藏
watch(
  () => props.focusId,
  (id) => {
    if (!id) return
    if (props.units.some((u) => u.id === id || u.name === id)) {
      const next = new Set(expandedIds.value)
      next.add(id)
      expandedIds.value = next
      statusFilter.value = 'all'
      keyword.value = ''
    }
  },
  { immediate: true },
)

const abnormalCount = computed(
  () => props.units.filter((u) => u.activeState !== 'active').length,
)
const activeCount = computed(
  () => props.units.filter((u) => u.activeState === 'active').length,
)

const filteredUnits = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return props.units.filter((u) => {
    if (statusFilter.value === 'abnormal' && u.activeState === 'active') return false
    if (statusFilter.value === 'active' && u.activeState !== 'active') return false
    if (kw) {
      return (
        u.name.toLowerCase().includes(kw) ||
        u.description.toLowerCase().includes(kw) ||
        (u.linkedServiceId ?? '').toLowerCase().includes(kw)
      )
    }
    return true
  })
})

function toggleExpand(unitId: string) {
  const next = new Set(expandedIds.value)
  if (next.has(unitId)) next.delete(unitId)
  else next.add(unitId)
  expandedIds.value = next
}

function unitBadgeStatus(unit: SystemdUnit) {
  if (unit.activeState === 'active') return 'ok'
  if (unit.activeState === 'failed') return 'danger'
  if (unit.activeState === 'activating' || unit.activeState === 'deactivating') return 'warn'
  return 'muted'
}

function unitCardStatus(unit: SystemdUnit) {
  if (unit.activeState === 'failed') return 'danger'
  if (unit.activeState !== 'active') return 'warn'
  return 'none'
}

function requestReload(unit: SystemdUnit) {
  opsStore.requestSystemdAction(props.host.id, unit.name, 'reload')
}

function requestRestart(unit: SystemdUnit) {
  opsStore.requestSystemdAction(props.host.id, unit.name, 'restart')
}

function goService(serviceId: string) {
  router.push({ path: '/services', query: { service: serviceId } })
}

function linkedServiceName(serviceId: string | undefined): string {
  if (!serviceId) return ''
  return opsStore.serviceById(serviceId)?.name ?? serviceId
}
</script>

<template>
  <div class="space-y-3">
    <!-- 顶部筛选条 -->
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex flex-wrap items-center gap-1.5">
        <Button
          size="xs"
          :variant="statusFilter === 'all' ? 'default' : 'outline'"
          @click="statusFilter = 'all'"
        >
          全部 ({{ units.length }})
        </Button>
        <Button
          size="xs"
          :variant="statusFilter === 'abnormal' ? 'default' : 'outline'"
          @click="statusFilter = 'abnormal'"
        >
          异常 / 未运行 ({{ abnormalCount }})
        </Button>
        <Button
          size="xs"
          :variant="statusFilter === 'active' ? 'default' : 'outline'"
          @click="statusFilter = 'active'"
        >
          运行中 ({{ activeCount }})
        </Button>
      </div>

      <div class="w-full sm:w-56">
        <Input
          v-model="keyword"
          size="sm"
          placeholder="筛选单元名或描述…"
        />
      </div>
    </div>

    <InkCard v-if="filteredUnits.length === 0" :seed="`systemd-empty-${host.id}`" padding="md">
      <p class="font-hand text-sm font-semibold text-ink-2">
        当前筛选条件下没有匹配的 systemd 单元
      </p>
    </InkCard>

    <div v-else class="space-y-2">
      <div
        v-for="unit in filteredUnits"
        :key="unit.id"
        :data-focus-id="unit.id"
        class="rounded-[var(--ll-radius)]"
        :class="focusCardWrapperClass(focusId === unit.id || focusId === unit.name)"
      >
        <InkCard
          :seed="`systemd-${host.id}-${unit.id}`"
          :status="unitCardStatus(unit)"
          :selected="focusId === unit.id || focusId === unit.name"
          status-position="left"
          padding="sm"
        >
          <div class="space-y-2">
            <!-- 主信息行 -->
            <div class="flex flex-wrap items-start justify-between gap-2">
              <div class="flex min-w-0 flex-1 items-start gap-2">
                <button
                  type="button"
                  class="mt-0.5 inline-flex h-5 w-5 shrink-0 cursor-pointer items-center justify-center rounded-[4px] border border-[var(--ll-border-subtle)] bg-paper text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink"
                  :aria-expanded="expandedIds.has(unit.id)"
                  :title="expandedIds.has(unit.id) ? '收起日志' : '展开最近日志'"
                  @click="toggleExpand(unit.id)"
                >
                  <ChevronDown v-if="expandedIds.has(unit.id)" class="h-3.5 w-3.5" />
                  <ChevronRight v-else class="h-3.5 w-3.5" />
                </button>

                <div class="min-w-0 flex-1">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <Cog class="h-3.5 w-3.5 shrink-0 text-ink-muted" />
                    <span class="font-mono-num text-[13px] font-semibold text-ink">
                      {{ unit.name }}
                    </span>
                    <InkBadge
                      :status="unitBadgeStatus(unit)"
                      :label="`${unit.activeState} (${unit.subState})`"
                      size="xs"
                    />
                    <Badge :variant="unit.enabled ? 'outline' : 'muted'" size="xs">
                      {{ unit.enabled ? '开机自启' : '未自启' }}
                    </Badge>
                  </div>
                  <p class="mt-0.5 text-xs text-ink-muted">
                    {{ unit.description }}
                  </p>
                </div>
              </div>

              <!-- 操作按钮组（走微内核二次确认） -->
              <div class="flex shrink-0 flex-wrap items-center gap-1.5">
                <Button
                  v-if="unit.linkedServiceId"
                  size="xs"
                  variant="ghost"
                  class="text-marker"
                  @click="goService(unit.linkedServiceId)"
                >
                  {{ linkedServiceName(unit.linkedServiceId) }}
                  <ExternalLink class="h-3 w-3" />
                </Button>
                <Button
                  size="xs"
                  variant="outline"
                  @click="requestReload(unit)"
                >
                  <RefreshCw class="h-3 w-3" />
                  重载配置
                </Button>
                <Button
                  size="xs"
                  :variant="unit.activeState === 'failed' ? 'default' : 'destructive-outline'"
                  @click="requestRestart(unit)"
                >
                  <RotateCcw class="h-3 w-3" />
                  重启服务
                </Button>
              </div>
            </div>

            <!-- 等宽运行读数行 -->
            <div class="flex flex-wrap items-center gap-x-4 gap-y-1 pl-7 text-[11px] text-ink-muted">
              <span>
                PID：<span class="font-mono-num text-ink-2">{{ unit.pid ?? '—' }}</span>
              </span>
              <MetricReading
                label="内存"
                :value="unit.memoryMb"
                unit=" MB"
                layout="inline"
                missing-text="缺测"
              />
              <span>
                状态变更：<span class="font-mono-num text-ink-2">{{ formatTimeShort(unit.since) }}</span>
              </span>
              <button
                type="button"
                class="inline-flex cursor-pointer items-center gap-1 text-marker underline-offset-2 hover:underline"
                @click="toggleExpand(unit.id)"
              >
                <Terminal class="h-3 w-3" />
                {{ expandedIds.has(unit.id) ? '收起 journald 日志' : `查看最近日志 (${unit.recentLogs.length})` }}
              </button>
            </div>

            <!-- 展开的最近日志区 -->
            <div
              v-if="expandedIds.has(unit.id)"
              class="ml-0 rounded-[var(--ll-radius)] border border-[var(--ll-border)] bg-paper-2 p-2.5 sm:ml-7"
            >
              <div class="mb-1 flex items-center justify-between text-[11px] text-ink-muted">
                <span>journald 最近日志片段 ({{ unit.name }})</span>
                <span class="font-mono-num">{{ unit.recentLogs.length }} 行</span>
              </div>
              <pre
                v-if="unit.recentLogs.length > 0"
                class="overflow-x-auto whitespace-pre-wrap break-all font-mono-num text-[11px] leading-relaxed text-ink"
              >{{ unit.recentLogs.join('\n') }}</pre>
              <p v-else class="text-xs text-ink-muted">暂无最近日志。</p>
            </div>
          </div>
        </InkCard>
      </div>
    </div>
  </div>
</template>
