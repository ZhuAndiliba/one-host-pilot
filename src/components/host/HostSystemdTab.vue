<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  ChevronDown,
  ChevronRight,
  ExternalLink,
  FileCode2,
  Play,
  RefreshCw,
  RotateCcw,
  Sparkles,
  Square,
  Terminal,
} from 'lucide-vue-next'
import type { CollectorState, ServerNode, SystemdUnit } from '@/types/domain'
import { useClaudeStore } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Input } from '@/components/ui'
import CollectorStatusNotice from './CollectorStatusNotice.vue'
import SystemdUnitEditorSheet from './SystemdUnitEditorSheet.vue'
import {
  focusFrameClass,
  formatFullLocalTime,
  formatMemoryMb,
  formatSystemdSince,
} from './hostFormat'

const props = defineProps<{
  host: ServerNode
  units: SystemdUnit[]
  collectorState?: CollectorState
  focusId: string | null
}>()

const router = useRouter()
const opsStore = useOpsStore()
const claudeStore = useClaudeStore()

function diagnoseUnit(unit: SystemdUnit) {
  claudeStore.askWithScope(
    {
      type: 'host',
      targetId: props.host.id,
      label: props.host.name,
      sublabel: `systemd · ${unit.name}`,
      routePath: `/hosts/${props.host.id}?tab=systemd&focus=${encodeURIComponent(unit.id)}`,
    },
    `请排查主机「${props.host.name}」(${props.host.id}) 上的 systemd 单元 ${unit.name}（状态：${unit.activeState}/${unit.subState}，开机自启：${unit.enabled ? '是' : '否'}）。请查看其 unit 配置和最近 journalctl 日志，分析状态或潜在故障。`,
  )
}

type StatusFilter = 'all' | 'running' | 'abnormal'
const statusFilter = ref<StatusFilter>('all')
const showExited = ref(false)
const keyword = ref('')
const expandedIds = ref<Set<string>>(new Set())

const editorOpen = ref(false)
const editingUnitName = ref<string | null>(null)

const isCollectorDegraded = computed(
  () => Boolean(props.collectorState && props.collectorState.status !== 'ok'),
)

function isExitedOneshot(u: SystemdUnit): boolean {
  return u.activeState === 'active' && u.subState === 'exited'
}

const exitedCount = computed(() => props.units.filter(isExitedOneshot).length)
const runningCount = computed(
  () => props.units.filter((u) => u.activeState === 'active' && u.subState !== 'exited').length,
)
const abnormalCount = computed(
  () => props.units.filter((u) => u.activeState !== 'active').length,
)

// 聚焦时自动展开并确保不被筛选或 exited 折叠隐藏
watch(
  () => props.focusId,
  (id) => {
    if (!id) return
    const target = props.units.find((u) => u.id === id || u.name === id)
    if (target) {
      const next = new Set(expandedIds.value)
      next.add(target.id)
      expandedIds.value = next
      statusFilter.value = 'all'
      keyword.value = ''
      if (isExitedOneshot(target)) {
        showExited.value = true
      }
    }
  },
  { immediate: true },
)

const filteredUnits = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return props.units.filter((u) => {
    if (!showExited.value && !kw && statusFilter.value !== 'abnormal' && isExitedOneshot(u)) {
      return false
    }
    if (statusFilter.value === 'abnormal' && u.activeState === 'active') return false
    if (
      statusFilter.value === 'running' &&
      !(u.activeState === 'active' && u.subState !== 'exited')
    ) {
      return false
    }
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

function openUnitEditor(unit: SystemdUnit) {
  editingUnitName.value = unit.name
  editorOpen.value = true
}

function unitBadgeStatus(unit: SystemdUnit) {
  if (unit.activeState === 'active') {
    return unit.subState === 'exited' ? 'muted' : 'ok'
  }
  if (unit.activeState === 'failed') return 'danger'
  if (unit.activeState === 'activating' || unit.activeState === 'deactivating') return 'warn'
  return 'muted'
}

const SYSTEMD_ACTIVE_LABELS: Record<string, string> = {
  active: '已激活',
  reloading: '重载中',
  inactive: '未运行',
  failed: '已失败',
  activating: '启动中',
  deactivating: '停止中',
  maintenance: '维护中',
}

const SYSTEMD_SUB_LABELS: Record<string, string> = {
  running: '运行中',
  exited: '一次性已完成',
  dead: '已停止',
  failed: '已失败',
  waiting: '等待中',
  listening: '监听中',
  'auto-restart': '自动重启中',
  start: '正在启动',
  'start-pre': '启动准备中',
  'start-post': '启动收尾中',
  reload: '重载中',
  stop: '停止中',
  'stop-sigterm': '停止中',
  'stop-sigkill': '强制停止中',
  mounted: '已挂载',
  plugged: '已就绪',
}

function unitStateLabel(unit: SystemdUnit): string {
  const active: string = unit.activeState
  const sub: string = unit.subState
  if (active === 'active' && sub === 'running') return '运行中'
  if (active === 'active' && sub === 'exited') return '一次性已完成'
  if (active === 'active' && sub === 'waiting') return '等待中'
  if (active === 'active' && sub === 'listening') return '监听中'
  if (active === 'failed') return '已失败'
  if (active === 'inactive') return '未运行'
  return SYSTEMD_ACTIVE_LABELS[active] ?? SYSTEMD_SUB_LABELS[sub] ?? active
}

function unitStateDetail(unit: SystemdUnit): string {
  const activeText = SYSTEMD_ACTIVE_LABELS[unit.activeState] ?? unit.activeState
  const subText = SYSTEMD_SUB_LABELS[unit.subState] ?? unit.subState
  if (!subText || subText === activeText) return activeText
  if (unit.activeState === 'active' && (unit.subState === 'running' || unit.subState === 'exited')) {
    return subText
  }
  return `${activeText} · ${subText}`
}

function formatUnitMemory(unit: SystemdUnit): string {
  if (unit.subState === 'exited' || unit.memoryMb === null || unit.memoryMb <= 0) {
    return '—'
  }
  return formatMemoryMb(unit.memoryMb)
}

function requestSystemd(unit: SystemdUnit, verb: 'reload' | 'restart' | 'start' | 'stop') {
  opsStore.requestSystemdAction(props.host.id, unit.name, verb)
}

function goProcess(pid: number) {
  router.push({
    path: `/hosts/${props.host.id}`,
    query: { tab: 'processes', focus: `pid-${pid}` },
  })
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
    <CollectorStatusNotice
      v-if="isCollectorDegraded"
      :state="collectorState"
      label="systemd 服务单元"
    />

    <!-- 顶部筛选条 + 一次性脚本开关 -->
    <div
      v-if="units.length > 0 || !isCollectorDegraded"
      class="flex flex-wrap items-center justify-between gap-2"
    >
      <div class="flex flex-wrap items-center gap-1.5">
        <Button
          size="xs"
          :variant="statusFilter === 'all' ? 'default' : 'outline'"
          @click="statusFilter = 'all'"
        >
          常驻服务 ({{ runningCount + abnormalCount }})
        </Button>
        <Button
          size="xs"
          :variant="statusFilter === 'running' ? 'default' : 'outline'"
          @click="statusFilter = 'running'"
        >
          运行中 ({{ runningCount }})
        </Button>
        <Button
          v-if="abnormalCount > 0 || statusFilter === 'abnormal'"
          size="xs"
          :variant="statusFilter === 'abnormal' ? 'default' : 'outline'"
          @click="statusFilter = 'abnormal'"
        >
          异常 / 未运行 ({{ abnormalCount }})
        </Button>

        <button
          v-if="exitedCount > 0"
          type="button"
          class="inline-flex h-7 cursor-pointer items-center gap-1 rounded-md border px-2 text-[11px] font-medium transition-colors"
          :class="
            showExited
              ? 'border-primary bg-secondary text-foreground'
              : 'border-border bg-card text-muted-foreground hover:bg-accent hover:text-foreground'
          "
          @click="showExited = !showExited"
        >
          <span>{{ showExited ? '隐藏' : '显示' }}一次性脚本</span>
          <span class="font-mono-num">({{ exitedCount }})</span>
        </button>
      </div>

      <div class="w-full sm:w-60">
        <Input
          v-model="keyword"
          size="sm"
          placeholder="筛选单元名或描述…"
        />
      </div>
    </div>

    <InkCard
      v-if="filteredUnits.length === 0 && !isCollectorDegraded"
      :seed="`systemd-empty-${host.id}`"
      padding="md"
    >
      <p class="font-hand text-sm font-semibold text-ink-2">
        {{
          units.length === 0
            ? '当前主机未检测到托管的 systemd 服务单元'
            : '当前筛选条件下没有匹配的 systemd 单元'
        }}
      </p>
    </InkCard>

    <!-- 高密度紧凑表格 -->
    <InkCard
      v-else-if="filteredUnits.length > 0"
      :seed="`systemd-table-${host.id}`"
      density="crisp"
      padding="none"
    >
      <div class="overflow-x-auto">
        <table class="w-full min-w-[740px] border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-border bg-muted/40 text-[11px] text-ink-muted">
              <th class="py-2 pl-3 pr-2 font-medium">服务单元</th>
              <th class="py-2 px-2 font-medium">状态</th>
              <th class="py-2 px-2 font-medium">内存 / PID</th>
              <th class="py-2 px-2 font-medium">运行起始</th>
              <th class="py-2 pl-2 pr-3 text-right font-medium">操作</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border/60">
            <template v-for="unit in filteredUnits" :key="unit.id">
              <tr
                :data-focus-id="unit.id"
                class="cursor-pointer transition-colors hover:bg-surface-hover"
                :class="[
                  isExitedOneshot(unit) ? 'opacity-75' : '',
                  focusFrameClass(focusId === unit.id || focusId === unit.name),
                ]"
                @click="toggleExpand(unit.id)"
              >
                <!-- 单元名 + 简要描述 -->
                <td class="py-1.5 pl-3 pr-2">
                  <div class="flex items-start gap-1.5">
                    <span class="mt-0.5 text-ink-faint">
                      <ChevronDown v-if="expandedIds.has(unit.id)" class="h-3.5 w-3.5" />
                      <ChevronRight v-else class="h-3.5 w-3.5" />
                    </span>
                    <div class="min-w-0">
                      <div class="flex flex-wrap items-center gap-1.5">
                        <span class="font-mono-num font-medium text-ink">
                          {{ unit.name }}
                        </span>
                        <Badge
                          v-if="!unit.enabled"
                          variant="muted"
                          size="xs"
                          class="text-[10px]"
                        >
                          未自启
                        </Badge>
                      </div>
                      <p
                        v-if="unit.description"
                        class="max-w-[300px] truncate text-[11px] text-ink-muted"
                        :title="unit.description"
                      >
                        {{ unit.description }}
                      </p>
                    </div>
                  </div>
                </td>

                <!-- 状态 -->
                <td class="whitespace-nowrap py-1.5 px-2">
                  <InkBadge
                    :status="unitBadgeStatus(unit)"
                    :label="unitStateLabel(unit)"
                    size="xs"
                  />
                </td>

                <!-- 内存 / PID -->
                <td class="whitespace-nowrap py-1.5 px-2 font-mono-num text-[11px] text-ink-2">
                  <span>{{ formatUnitMemory(unit) }}</span>
                  <button
                    v-if="unit.pid"
                    type="button"
                    class="ml-1.5 cursor-pointer text-ink-faint underline decoration-dotted hover:text-marker"
                    :title="`在「进程」页签查看 PID ${unit.pid}`"
                    @click.stop="goProcess(unit.pid)"
                  >
                    #{{ unit.pid }}
                  </button>
                </td>

                <!-- 本地化起始时间 -->
                <td
                  class="whitespace-nowrap py-1.5 px-2 font-mono-num text-[11px] text-ink-muted"
                  :title="formatFullLocalTime(unit.since)"
                >
                  {{ formatSystemdSince(unit.since) }}
                </td>

                <!-- 操作按钮 -->
                <td class="whitespace-nowrap py-1.5 pl-2 pr-3 text-right" @click.stop>
                  <div class="inline-flex items-center justify-end gap-1">
                    <Button
                      size="xs"
                      variant="ghost"
                      class="h-6 px-1.5 text-[11px] text-marker hover:bg-marker/10 hover:text-marker"
                      :title="`让 Claude AI 诊断 ${unit.name}`"
                      aria-label="AI 诊断服务"
                      @click="diagnoseUnit(unit)"
                    >
                      <Sparkles class="h-3 w-3" />
                    </Button>
                    <Button
                      size="xs"
                      variant="outline"
                      class="h-6 px-2 text-[11px]"
                      title="查看并编辑 systemd 启动文件"
                      @click="openUnitEditor(unit)"
                    >
                      <FileCode2 class="h-3 w-3" />
                      编辑启动文件
                    </Button>
                    <Button
                      size="xs"
                      variant="outline"
                      class="h-6 px-2 text-[11px]"
                      @click="requestSystemd(unit, 'reload')"
                    >
                      <RefreshCw class="h-3 w-3" />
                      重载
                    </Button>
                    <Button
                      size="xs"
                      :variant="unit.activeState === 'failed' ? 'default' : 'outline'"
                      class="h-6 px-2 text-[11px]"
                      @click="requestSystemd(unit, 'restart')"
                    >
                      <RotateCcw class="h-3 w-3" />
                      重启
                    </Button>
                    <Button
                      v-if="unit.activeState !== 'active'"
                      size="xs"
                      variant="default"
                      class="h-6 px-2 text-[11px]"
                      @click="requestSystemd(unit, 'start')"
                    >
                      <Play class="h-3 w-3" />
                      启动
                    </Button>
                    <Button
                      v-else
                      size="xs"
                      variant="ghost"
                      class="h-6 px-1.5 text-[11px] text-status-danger hover:bg-status-danger-bg hover:text-status-danger disabled:cursor-not-allowed disabled:opacity-40"
                      :disabled="unit.name === 'ohpd.service'"
                      :title="
                        unit.name === 'ohpd.service'
                          ? '系统保护：禁止通过面板停止控制端主服务，避免失联'
                          : '停止该服务'
                      "
                      @click="requestSystemd(unit, 'stop')"
                    >
                      <Square class="h-3 w-3" />
                      停
                    </Button>
                  </div>
                </td>
              </tr>

              <!-- 展开详情（描述、关联服务、仅在有日志时显示日志块） -->
              <tr v-if="expandedIds.has(unit.id)" class="bg-muted/20">
                <td colspan="5" class="px-4 py-2.5">
                  <div class="space-y-2 text-[11px]">
                    <div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-ink-2">
                      <span>描述：{{ unit.description || '—' }}</span>
                      <span>
                        开机自启：<strong class="font-medium text-ink">{{ unit.enabled ? '是' : '否' }}</strong>
                      </span>
                      <span>
                        状态：<strong
                          class="font-medium text-ink"
                          :title="`${unit.activeState} / ${unit.subState}`"
                        >{{ unitStateDetail(unit) }}</strong>
                      </span>
                      <span v-if="unit.since">
                        起始时刻：<span class="font-mono-num text-ink">{{ formatFullLocalTime(unit.since) }}</span>
                      </span>
                      <Button
                        v-if="unit.linkedServiceId"
                        size="xs"
                        variant="ghost"
                        class="h-5 px-1.5 text-[11px] text-marker"
                        @click="goService(unit.linkedServiceId)"
                      >
                        关联服务 · {{ linkedServiceName(unit.linkedServiceId) }}
                        <ExternalLink class="h-3 w-3" />
                      </Button>
                    </div>

                    <div
                      v-if="unit.recentLogs.length > 0"
                      class="rounded-md border border-border bg-paper p-2"
                    >
                      <div class="mb-1 flex items-center justify-between text-[10.5px] text-ink-muted">
                        <span class="inline-flex items-center gap-1">
                          <Terminal class="h-3 w-3" />
                          journald 最近日志 ({{ unit.name }})
                        </span>
                        <span class="font-mono-num">{{ unit.recentLogs.length }} 行</span>
                      </div>
                      <pre class="overflow-x-auto whitespace-pre-wrap break-all font-mono-num text-[11px] leading-relaxed text-ink">{{ unit.recentLogs.join('\n') }}</pre>
                    </div>
                  </div>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
      </div>
    </InkCard>

    <!-- systemd 启动文件编辑器与 Diff 预览 -->
    <SystemdUnitEditorSheet
      v-model:open="editorOpen"
      :host="host"
      :unit-name="editingUnitName"
    />
  </div>
</template>
