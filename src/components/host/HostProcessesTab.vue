<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import {
  AlertTriangle,
  Box,
  Check,
  Cog,
  Copy,
  Cpu,
  FolderOpen,
  GitBranch,
  Info,
  KeyRound,
  Lock,
  Network,
  OctagonX,
  RefreshCw,
  RotateCw,
  Search,
  Skull,
  Sparkles,
  Terminal,
  Wrench,
} from 'lucide-vue-next'
import type {
  HostProcess,
  HostProcessDetail,
  HostProcessListResponse,
  ServerNode,
} from '@/types/domain'
import { useClaudeStore } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Input, Sheet } from '@/components/ui'
import {
  focusFrameClass,
  formatClockOnly,
  formatElapsedSeconds,
  formatMemoryMb,
  type HostDetailTabId,
} from './hostFormat'

const props = defineProps<{
  host: ServerNode
  focusId: string | null
}>()

const emit = defineEmits<{
  focusObject: [payload: { tab: HostDetailTabId; objectId: string }]
}>()

const opsStore = useOpsStore()
const claudeStore = useClaudeStore()
const hasPendingConfirm = computed(() => opsStore.pendingAction.value !== null)

function diagnoseProcess(proc: HostProcess) {
  claudeStore.askWithScope(
    {
      type: 'host',
      targetId: props.host.id,
      label: props.host.name,
      sublabel: `进程 · ${proc.name} (PID ${proc.pid})`,
      routePath: `/hosts/${props.host.id}?tab=processes&focus=pid-${proc.pid}`,
    },
    `请分析主机「${props.host.name}」(${props.host.id}) 上的进程 ${proc.name} (PID ${proc.pid}，用户：${proc.user}，状态：${proc.state}，CPU：${proc.cpuPct !== null ? `${proc.cpuPct.toFixed(1)}%` : '缺测'}，内存：${formatMemoryMb(proc.rssMb)}${proc.listeningPorts.length > 0 ? `，监听端口：${proc.listeningPorts.join(', ')}` : ''})。请判断该进程归属、资源占用是否异常及建议处理方式。`,
  )
}

type ProcessFilter = 'all' | 'listening' | 'heavy' | 'abnormal'
type ProcessSort = 'cpu' | 'mem' | 'pid' | 'elapsed' | 'name'

const loading = ref(false)
const loadError = ref<string | null>(null)
const listData = ref<HostProcessListResponse | null>(null)
const autoRefresh = ref(false)
let autoRefreshTimer: ReturnType<typeof setInterval> | null = null

const filterMode = ref<ProcessFilter>('all')
const showKernelThreads = ref(false)
const sortBy = ref<ProcessSort>('cpu')
const searchQuery = ref('')

// Process detail drawer state
const drawerOpen = ref(false)
const selectedPid = ref<number | null>(null)
const detailLoading = ref(false)
const detailError = ref<string | null>(null)
const detailData = ref<HostProcessDetail | null>(null)
const copiedCmd = ref(false)

async function loadProcesses(options?: { silent?: boolean }) {
  if (loading.value && !options?.silent) return
  if (!options?.silent) {
    loading.value = true
  }
  loadError.value = null
  try {
    listData.value = await opsStore.getHostProcesses(props.host.id)
  } catch (err) {
    loadError.value = err instanceof Error ? err.message : '加载主机进程列表失败'
  } finally {
    loading.value = false
  }
}

async function loadProcessDetail(pid: number) {
  selectedPid.value = pid
  drawerOpen.value = true
  detailLoading.value = true
  detailError.value = null
  try {
    detailData.value = await opsStore.inspectHostProcess(props.host.id, pid)
  } catch (err) {
    detailError.value = err instanceof Error ? err.message : `读取 PID ${pid} 详情失败`
    detailData.value = null
  } finally {
    detailLoading.value = false
  }
}

function stopAutoRefresh() {
  if (autoRefreshTimer !== null) {
    clearInterval(autoRefreshTimer)
    autoRefreshTimer = null
  }
}

watch(autoRefresh, (enabled) => {
  stopAutoRefresh()
  if (enabled) {
    autoRefreshTimer = setInterval(() => {
      if (typeof document !== 'undefined' && document.visibilityState !== 'visible') return
      void loadProcesses({ silent: true })
    }, 10_000)
  }
})

watch(
  () => props.host.id,
  () => {
    drawerOpen.value = false
    selectedPid.value = null
    detailData.value = null
    detailError.value = null
    searchQuery.value = ''
    filterMode.value = 'all'
    void loadProcesses()
  },
  { immediate: true },
)

const focusedPid = computed<number | null>(() => {
  if (!props.focusId) return null
  const m = props.focusId.match(/^pid-(\d+)$/)
  if (m) {
    const n = Number.parseInt(m[1] ?? '', 10)
    return Number.isFinite(n) ? n : null
  }
  const direct = Number.parseInt(props.focusId, 10)
  return Number.isFinite(direct) && String(direct) === props.focusId ? direct : null
})

watch(
  [focusedPid, () => listData.value?.processes.length],
  ([pid]) => {
    if (!pid) return
    const target = listData.value?.processes.find((p) => p.pid === pid)
    if (target) {
      filterMode.value = 'all'
      searchQuery.value = ''
      if (target.isKernelThread) {
        showKernelThreads.value = true
      }
      void nextTick(() => {
        const el = document.querySelector<HTMLElement>(`[data-focus-id="pid-${pid}"]`)
        el?.scrollIntoView({ behavior: 'smooth', block: 'center' })
      })
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  stopAutoRefresh()
})

const allProcesses = computed<HostProcess[]>(() => listData.value?.processes ?? [])

const kernelThreadCount = computed(
  () => allProcesses.value.filter((p) => p.isKernelThread).length,
)
const userProcessCount = computed(
  () => allProcesses.value.length - kernelThreadCount.value,
)
const listeningProcCount = computed(
  () => allProcesses.value.filter((p) => p.listeningPorts.length > 0).length,
)
const heavyProcCount = computed(
  () =>
    allProcesses.value.filter(
      (p) => !p.isKernelThread && ((p.cpuPct ?? 0) >= 5 || (p.rssMb ?? 0) >= 100),
    ).length,
)
const abnormalProcCount = computed(
  () =>
    allProcesses.value.filter((p) => {
      const ch = p.state?.[0]
      return ch === 'Z' || ch === 'T' || ch === 't' || ch === 'D'
    }).length,
)

const filteredProcesses = computed<HostProcess[]>(() => {
  const kw = searchQuery.value.trim().toLowerCase()
  const list = allProcesses.value.filter((p) => {
    if (!showKernelThreads.value && !kw && p.isKernelThread && p.pid !== focusedPid.value) {
      return false
    }
    if (filterMode.value === 'listening' && p.listeningPorts.length === 0) {
      return false
    }
    if (
      filterMode.value === 'heavy' &&
      !((p.cpuPct ?? 0) >= 5 || (p.rssMb ?? 0) >= 100)
    ) {
      return false
    }
    if (filterMode.value === 'abnormal') {
      const ch = p.state?.[0]
      if (!(ch === 'Z' || ch === 'T' || ch === 't' || ch === 'D')) return false
    }
    if (!kw) return true
    const haystack =
      `${p.pid} ${p.ppid} ${p.name} ${p.user} ${p.state} ${p.commandLine} ${p.listeningPorts.join(' ')} ${p.systemdUnit ?? ''} ${p.containerName ?? ''}`.toLowerCase()
    return haystack.includes(kw)
  })

  return [...list].sort((a, b) => {
    switch (sortBy.value) {
      case 'mem':
        return (b.rssMb ?? -1) - (a.rssMb ?? -1) || (b.cpuPct ?? -1) - (a.cpuPct ?? -1)
      case 'pid':
        return a.pid - b.pid
      case 'elapsed':
        return b.elapsedSec - a.elapsedSec
      case 'name':
        return a.name.localeCompare(b.name) || a.pid - b.pid
      case 'cpu':
      default:
        return (b.cpuPct ?? -1) - (a.cpuPct ?? -1) || (b.rssMb ?? -1) - (a.rssMb ?? -1)
    }
  })
})

function stateBadgeStatus(stat: string): 'ok' | 'warn' | 'danger' | 'muted' {
  const ch = stat?.[0]
  if (ch === 'R') return 'ok'
  if (ch === 'Z') return 'danger'
  if (ch === 'D' || ch === 'T' || ch === 't') return 'warn'
  return 'muted'
}

function stateLabel(stat: string): string {
  const ch = stat?.[0]
  if (ch === 'R') return '运行中'
  if (ch === 'S') return '休眠'
  if (ch === 'I') return '空闲'
  if (ch === 'D') return '磁盘等待'
  if (ch === 'Z') return '僵尸'
  if (ch === 'T' || ch === 't') return '已暂停'
  return stat || '未知'
}

function cpuToneClass(cpu: number | null): string {
  if (cpu === null) return 'text-ink-faint'
  if (cpu >= 50) return 'font-semibold text-status-danger'
  if (cpu >= 15) return 'font-semibold text-status-warn'
  if (cpu > 0) return 'text-ink'
  return 'text-ink-muted'
}

function handleDrawerOpenChange(open: boolean) {
  if (!open && hasPendingConfirm.value) return
  drawerOpen.value = open
}

function requestSignal(proc: HostProcess, sig: 'hup' | 'term' | 'kill') {
  if (proc.isKernelThread) return
  if (sig !== 'hup' && proc.protected) return
  opsStore.requestProcessSignal(props.host.id, proc, sig, () => {
    void loadProcesses({ silent: true })
    if (drawerOpen.value && selectedPid.value === proc.pid) {
      if (sig === 'hup') {
        void loadProcessDetail(proc.pid)
      } else {
        drawerOpen.value = false
      }
    }
  })
}

function jumpToPort(portSpec: string) {
  // e.g. "tcp:443" -> focus=port-tcp-443
  const clean = portSpec.replace(':', '-')
  drawerOpen.value = false
  emit('focusObject', { tab: 'network', objectId: `port-${clean}` })
}

function jumpToSystemd(unitName: string) {
  drawerOpen.value = false
  emit('focusObject', { tab: 'systemd', objectId: unitName })
}

function jumpToDocker(containerName: string) {
  drawerOpen.value = false
  emit('focusObject', { tab: 'docker', objectId: containerName })
}

async function copyCommandLine(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    copiedCmd.value = true
    setTimeout(() => {
      copiedCmd.value = false
    }, 1500)
  } catch {
    opsStore.setFeedback('warn', '剪贴板不可用，请手动选中命令行复制。')
  }
}

const activeDrawerProcess = computed<HostProcess | null>(() => {
  if (detailData.value) return detailData.value.process
  if (selectedPid.value !== null) {
    return allProcesses.value.find((p) => p.pid === selectedPid.value) ?? null
  }
  return null
})
</script>

<template>
  <div class="space-y-3">
    <!-- 顶部统计条 + 刷新控制 -->
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex flex-wrap items-center gap-1.5">
        <span
          class="font-mono-num inline-flex h-7 items-center gap-1.5 rounded-md border border-border bg-muted/40 px-2.5 text-[11.5px] text-ink-2"
        >
          <Cpu class="h-3.5 w-3.5 text-marker" />
          <span class="font-medium text-ink">{{ listData?.totalCount ?? 0 }} 进程</span>
          <span class="text-ink-faint">·</span>
          <span class="text-status-ok">运行 {{ listData?.runningCount ?? 0 }}</span>
          <span class="text-ink-faint">·</span>
          <span>休眠 {{ listData?.sleepingCount ?? 0 }}</span>
          <template v-if="(listData?.zombieCount ?? 0) > 0">
            <span class="text-ink-faint">·</span>
            <span class="font-semibold text-status-danger">僵尸 {{ listData?.zombieCount }}</span>
          </template>
        </span>

        <Badge
          v-if="listData"
          :variant="listData.source === 'live' ? 'ok' : 'outline'"
          size="xs"
        >
          {{ listData.source === 'live' ? '实时采集' : '探针快照' }}
        </Badge>

        <span
          v-if="listData?.fetchedAt"
          class="font-mono-num text-[11px] text-ink-muted"
        >
          更新于 {{ formatClockOnly(listData.fetchedAt) }}
        </span>
      </div>

      <div class="flex flex-wrap items-center gap-1.5">
        <button
          type="button"
          class="inline-flex h-7 cursor-pointer items-center gap-1 rounded-md border px-2 text-[11px] font-medium transition-colors"
          :class="
            autoRefresh
              ? 'border-primary bg-secondary text-foreground'
              : 'border-border bg-card text-muted-foreground hover:bg-accent hover:text-foreground'
          "
          @click="autoRefresh = !autoRefresh"
        >
          <RotateCw class="h-3 w-3" :class="autoRefresh ? 'animate-spin' : ''" />
          <span>{{ autoRefresh ? '自动刷新中 (10s)' : '自动刷新' }}</span>
        </button>

        <Button
          size="xs"
          variant="outline"
          class="h-7"
          :disabled="loading"
          @click="loadProcesses()"
        >
          <RefreshCw class="h-3 w-3" :class="loading ? 'animate-spin' : ''" />
          <span>{{ loading ? '刷新中…' : '立即刷新' }}</span>
        </Button>
      </div>
    </div>

    <!-- 降级/提示条 -->
    <div
      v-if="listData?.notice"
      class="flex items-start gap-2 rounded-md border border-dashed border-border bg-muted/35 px-3 py-2 text-xs text-ink-2"
    >
      <Info class="mt-0.5 h-3.5 w-3.5 shrink-0 text-ink-muted" />
      <span>{{ listData.notice }}</span>
    </div>

    <InkCard
      v-if="loadError"
      :seed="`proc-err-${host.id}`"
      status="danger"
      density="crisp"
      padding="sm"
    >
      <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
        <div class="flex items-center gap-1.5 text-status-danger">
          <AlertTriangle class="h-4 w-4 shrink-0" />
          <span>{{ loadError }}</span>
        </div>
        <Button size="xs" variant="outline" @click="loadProcesses()">重试</Button>
      </div>
    </InkCard>

    <!-- 筛选、排序与搜索工具栏 -->
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex flex-wrap items-center gap-1.5">
        <Button
          size="xs"
          :variant="filterMode === 'all' ? 'default' : 'outline'"
          @click="filterMode = 'all'"
        >
          全部 ({{ showKernelThreads ? allProcesses.length : userProcessCount }})
        </Button>
        <Button
          size="xs"
          :variant="filterMode === 'listening' ? 'default' : 'outline'"
          @click="filterMode = 'listening'"
        >
          <Network class="h-3 w-3" />
          监听端口 ({{ listeningProcCount }})
        </Button>
        <Button
          size="xs"
          :variant="filterMode === 'heavy' ? 'default' : 'outline'"
          @click="filterMode = 'heavy'"
        >
          高占用 ({{ heavyProcCount }})
        </Button>
        <Button
          v-if="abnormalProcCount > 0 || filterMode === 'abnormal'"
          size="xs"
          :variant="filterMode === 'abnormal' ? 'default' : 'outline'"
          @click="filterMode = 'abnormal'"
        >
          异常/僵尸 ({{ abnormalProcCount }})
        </Button>

        <button
          v-if="kernelThreadCount > 0"
          type="button"
          class="inline-flex h-7 cursor-pointer items-center gap-1 rounded-md border px-2 text-[11px] font-medium transition-colors"
          :class="
            showKernelThreads
              ? 'border-primary bg-secondary text-foreground'
              : 'border-border bg-card text-muted-foreground hover:bg-accent hover:text-foreground'
          "
          @click="showKernelThreads = !showKernelThreads"
        >
          <span>{{ showKernelThreads ? '隐藏' : '显示' }}内核线程</span>
          <span class="font-mono-num">({{ kernelThreadCount }})</span>
        </button>
      </div>

      <div class="flex flex-wrap items-center gap-1.5">
        <select
          v-model="sortBy"
          aria-label="排序方式"
          class="h-7 rounded-md border border-border bg-card px-2 text-xs text-foreground focus:border-ring focus:outline-none"
        >
          <option value="cpu">按 CPU 降序</option>
          <option value="mem">按内存降序</option>
          <option value="pid">按 PID 升序</option>
          <option value="elapsed">按运行时长</option>
          <option value="name">按进程名</option>
        </select>

        <div class="relative w-full sm:w-64">
          <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" />
          <Input
            v-model="searchQuery"
            size="sm"
            placeholder="搜索 PID、进程名、用户、端口或命令…"
            class="pl-8"
          />
        </div>
      </div>
    </div>

    <!-- 空状态 / 加载状态 -->
    <InkCard
      v-if="loading && allProcesses.length === 0"
      :seed="`proc-loading-${host.id}`"
      density="crisp"
      padding="md"
    >
      <div class="flex items-center gap-2 text-xs text-ink-muted">
        <RefreshCw class="h-3.5 w-3.5 animate-spin text-marker" />
        <span>正在采集 {{ host.name }} 的实时进程列表…</span>
      </div>
    </InkCard>

    <InkCard
      v-else-if="filteredProcesses.length === 0"
      :seed="`proc-empty-${host.id}`"
      density="crisp"
      padding="md"
    >
      <p class="text-xs text-ink-muted">
        {{
          allProcesses.length === 0
            ? '当前主机尚未获取到进程数据，请确认探针在线或已配置主控 SSH。'
            : '当前筛选条件下没有匹配的进程。'
        }}
      </p>
    </InkCard>

    <!-- 高密度进程列表表格 -->
    <InkCard
      v-else
      :seed="`proc-table-${host.id}`"
      density="crisp"
      padding="none"
    >
      <div class="overflow-x-auto">
        <table class="w-full min-w-[880px] border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-border bg-muted/40 text-[11px] text-ink-muted">
              <th class="py-2 pl-3 pr-2 font-medium">PID / PPID</th>
              <th class="py-2 px-2 font-medium">进程与命令行</th>
              <th class="py-2 px-2 font-medium">用户</th>
              <th class="py-2 px-2 font-medium">状态</th>
              <th class="py-2 px-2 text-right font-medium">CPU</th>
              <th class="py-2 px-2 text-right font-medium">内存 (RSS)</th>
              <th class="py-2 px-2 font-medium">监听端口</th>
              <th class="py-2 px-2 text-right font-medium">运行时长</th>
              <th class="py-2 pl-2 pr-3 text-right font-medium">操作</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border/60">
            <tr
              v-for="proc in filteredProcesses"
              :key="proc.pid"
              :data-focus-id="`pid-${proc.pid}`"
              class="cursor-pointer transition-colors hover:bg-surface-hover"
              :class="[
                proc.isKernelThread ? 'opacity-75' : '',
                focusFrameClass(focusedPid === proc.pid),
              ]"
              @click="loadProcessDetail(proc.pid)"
            >
              <!-- PID / PPID -->
              <td class="whitespace-nowrap py-1.5 pl-3 pr-2 font-mono-num">
                <div class="font-semibold text-ink">{{ proc.pid }}</div>
                <div class="text-[10.5px] text-ink-faint">PPID {{ proc.ppid }}</div>
              </td>

              <!-- 进程名 + 关联徽标 + 命令行摘要 -->
              <td class="max-w-[340px] py-1.5 px-2">
                <div class="flex flex-wrap items-center gap-1">
                  <span class="font-mono-num font-semibold text-ink">{{ proc.name }}</span>

                  <Badge
                    v-if="proc.protected"
                    variant="outline"
                    size="xs"
                    class="h-4 px-1 text-[10px] font-normal text-ink-muted"
                    :title="proc.protectedReason || '系统关键进程受保护'"
                  >
                    <Lock class="h-2.5 w-2.5" />
                    保护
                  </Badge>

                  <button
                    v-if="proc.containerName"
                    type="button"
                    class="inline-flex cursor-pointer items-center gap-0.5 rounded border border-border bg-muted/50 px-1 py-0 font-mono-num text-[10px] text-ink-2 hover:border-ring hover:text-ink"
                    :title="`跳转 Docker 容器 ${proc.containerName}`"
                    @click.stop="jumpToDocker(proc.containerName)"
                  >
                    <Box class="h-2.5 w-2.5 text-marker" />
                    {{ proc.containerName }}
                  </button>

                  <button
                    v-if="proc.systemdUnit"
                    type="button"
                    class="inline-flex cursor-pointer items-center gap-0.5 rounded border border-border bg-muted/50 px-1 py-0 font-mono-num text-[10px] text-ink-2 hover:border-ring hover:text-ink"
                    :title="`跳转 systemd 单元 ${proc.systemdUnit}`"
                    @click.stop="jumpToSystemd(proc.systemdUnit)"
                  >
                    <Cog class="h-2.5 w-2.5 text-ink-muted" />
                    {{ proc.systemdUnit }}
                  </button>
                </div>
                <p
                  class="mt-0.5 truncate font-mono-num text-[11px] text-ink-muted"
                  :title="proc.commandLine"
                >
                  {{ proc.commandLine }}
                </p>
              </td>

              <!-- 用户 -->
              <td class="whitespace-nowrap py-1.5 px-2 font-mono-num text-[11px] text-ink-2">
                {{ proc.user }}
              </td>

              <!-- 状态 -->
              <td class="whitespace-nowrap py-1.5 px-2">
                <InkBadge
                  :status="stateBadgeStatus(proc.state)"
                  :label="`${stateLabel(proc.state)} (${proc.state})`"
                  size="xs"
                />
              </td>

              <!-- CPU -->
              <td class="whitespace-nowrap py-1.5 px-2 text-right font-mono-num text-[11.5px]">
                <span :class="cpuToneClass(proc.cpuPct)">
                  {{ proc.cpuPct !== null ? `${proc.cpuPct.toFixed(1)}%` : '—' }}
                </span>
              </td>

              <!-- 内存 -->
              <td class="whitespace-nowrap py-1.5 px-2 text-right font-mono-num text-[11.5px] text-ink-2">
                <div>{{ formatMemoryMb(proc.rssMb) }}</div>
                <div v-if="proc.memPct !== null && proc.memPct > 0" class="text-[10px] text-ink-faint">
                  {{ proc.memPct.toFixed(1) }}%
                </div>
              </td>

              <!-- 监听端口 -->
              <td class="py-1.5 px-2" @click.stop>
                <div v-if="proc.listeningPorts.length > 0" class="flex flex-wrap gap-1">
                  <button
                    v-for="lp in proc.listeningPorts.slice(0, 3)"
                    :key="lp"
                    type="button"
                    class="inline-flex cursor-pointer items-center gap-0.5 rounded border border-border bg-paper px-1.5 py-0.5 font-mono-num text-[10.5px] font-medium text-ink transition-colors hover:border-ring hover:bg-accent hover:text-marker"
                    :title="`点击跳转到「网络与防火墙」查看 ${lp}`"
                    @click="jumpToPort(lp)"
                  >
                    {{ lp }}
                  </button>
                  <Badge
                    v-if="proc.listeningPorts.length > 3"
                    variant="secondary"
                    size="xs"
                    mono
                  >
                    +{{ proc.listeningPorts.length - 3 }}
                  </Badge>
                </div>
                <span v-else class="text-[11px] text-ink-faint">—</span>
              </td>

              <!-- 运行时长 -->
              <td class="whitespace-nowrap py-1.5 px-2 text-right font-mono-num text-[11px] text-ink-muted">
                {{ formatElapsedSeconds(proc.elapsedSec) }}
              </td>

              <!-- 受控操作 -->
              <td class="whitespace-nowrap py-1.5 pl-2 pr-3 text-right" @click.stop>
                <div class="inline-flex items-center justify-end gap-1">
                  <Button
                    size="xs"
                    variant="ghost"
                    class="h-6 px-1.5 text-[11px] text-marker hover:bg-marker/10 hover:text-marker"
                    :title="`让 Claude AI 分析进程 ${proc.name} (PID ${proc.pid})`"
                    aria-label="AI 分析进程"
                    @click="diagnoseProcess(proc)"
                  >
                    <Sparkles class="h-3 w-3" />
                  </Button>
                  <Button
                    size="xs"
                    variant="outline"
                    class="h-6 px-2 text-[11px]"
                    title="查看进程完整命令行、目录、子进程与环境变量键名"
                    @click="loadProcessDetail(proc.pid)"
                  >
                    <Terminal class="h-3 w-3" />
                    详情
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    class="h-6 px-1.5 text-[11px] text-ink-2 disabled:opacity-40"
                    :disabled="Boolean(proc.isKernelThread)"
                    :title="proc.isKernelThread ? '内核线程禁止发送信号' : '发送 SIGHUP 重载信号'"
                    @click="requestSignal(proc, 'hup')"
                  >
                    <RotateCw class="h-3 w-3" />
                    HUP
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    class="h-6 px-1.5 text-[11px] text-status-warn hover:bg-status-warn-bg hover:text-status-warn disabled:opacity-35"
                    :disabled="Boolean(proc.protected)"
                    :title="proc.protectedReason || '发送 SIGTERM (15) 优雅终止进程'"
                    @click="requestSignal(proc, 'term')"
                  >
                    <OctagonX class="h-3 w-3" />
                    终止
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    class="h-6 px-1.5 text-[11px] text-status-danger hover:bg-status-danger-bg hover:text-status-danger disabled:opacity-35"
                    :disabled="Boolean(proc.protected)"
                    :title="proc.protectedReason || '发送 SIGKILL (9) 强制结束进程'"
                    @click="requestSignal(proc, 'kill')"
                  >
                    <Skull class="h-3 w-3" />
                    强杀
                  </Button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </InkCard>

    <!-- 右侧进程详情抽屉 -->
    <Sheet
      :open="drawerOpen"
      :prevent-close="hasPendingConfirm"
      side="right"
      size="lg"
      :title="activeDrawerProcess ? `${activeDrawerProcess.name} · PID ${activeDrawerProcess.pid}` : `进程详情 · PID ${selectedPid ?? ''}`"
      :description="activeDrawerProcess ? `用户 ${activeDrawerProcess.user} · ${stateLabel(activeDrawerProcess.state)} (${activeDrawerProcess.state}) · 运行 ${formatElapsedSeconds(activeDrawerProcess.elapsedSec)}` : undefined"
      @update:open="handleDrawerOpenChange"
    >
      <div class="space-y-4 text-xs">
        <div v-if="detailLoading" class="flex items-center gap-2 py-4 text-ink-muted">
          <RefreshCw class="h-4 w-4 animate-spin text-marker" />
          <span>正在实时读取进程详情…</span>
        </div>

        <div
          v-else-if="detailError"
          class="flex items-center justify-between gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-status-danger"
        >
          <span>{{ detailError }}</span>
          <Button
            v-if="selectedPid !== null"
            size="xs"
            variant="outline"
            @click="loadProcessDetail(selectedPid)"
          >
            重试
          </Button>
        </div>

        <template v-else-if="detailData">
          <!-- 受控操作栏 + 保护提示 -->
          <div class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-muted/35 p-2.5">
            <div class="flex flex-wrap items-center gap-1.5">
              <Button
                size="xs"
                variant="outline"
                @click="diagnoseProcess(detailData.process)"
              >
                <Sparkles class="h-3 w-3 text-marker" />
                <span>AI 分析进程</span>
              </Button>
              <Button
                size="xs"
                variant="outline"
                :disabled="Boolean(detailData.process.isKernelThread)"
                @click="requestSignal(detailData.process, 'hup')"
              >
                <RotateCw class="h-3 w-3" />
                发送 SIGHUP
              </Button>
              <Button
                size="xs"
                variant="outline"
                class="text-status-warn hover:border-status-warn"
                :disabled="Boolean(detailData.process.protected)"
                :title="detailData.process.protectedReason"
                @click="requestSignal(detailData.process, 'term')"
              >
                <OctagonX class="h-3 w-3" />
                优雅终止 (SIGTERM)
              </Button>
              <Button
                size="xs"
                variant="outline"
                class="text-status-danger hover:border-status-danger"
                :disabled="Boolean(detailData.process.protected)"
                :title="detailData.process.protectedReason"
                @click="requestSignal(detailData.process, 'kill')"
              >
                <Skull class="h-3 w-3" />
                强制结束 (SIGKILL)
              </Button>
            </div>
            <Button
              size="xs"
              variant="ghost"
              @click="loadProcessDetail(detailData.process.pid)"
            >
              <RefreshCw class="h-3 w-3" />
              刷新
            </Button>
          </div>

          <div
            v-if="detailData.process.protected"
            class="flex items-start gap-2 rounded-md border border-dashed border-border bg-paper-2 px-3 py-2 text-[11.5px] text-ink-2"
          >
            <Lock class="mt-0.5 h-3.5 w-3.5 shrink-0 text-marker" />
            <span>{{ detailData.process.protectedReason || '该进程属于系统关键保护对象，已禁用终止与强杀操作。' }}</span>
          </div>

          <!-- 资源与身份网格 -->
          <div class="grid grid-cols-2 gap-2 sm:grid-cols-3">
            <div class="rounded-md border border-border bg-paper px-2.5 py-2">
              <div class="text-[10.5px] text-ink-muted">CPU / 线程</div>
              <div class="mt-0.5 font-mono-num text-sm font-semibold text-ink">
                {{ detailData.process.cpuPct !== null ? `${detailData.process.cpuPct.toFixed(1)}%` : '—' }}
                <span class="text-[11px] font-normal text-ink-muted">· {{ detailData.process.threads }} 线程</span>
              </div>
            </div>
            <div class="rounded-md border border-border bg-paper px-2.5 py-2">
              <div class="text-[10.5px] text-ink-muted">物理内存 (RSS)</div>
              <div class="mt-0.5 font-mono-num text-sm font-semibold text-ink">
                {{ formatMemoryMb(detailData.process.rssMb) }}
                <span v-if="detailData.process.memPct !== null" class="text-[11px] font-normal text-ink-muted">
                  ({{ detailData.process.memPct.toFixed(1) }}%)
                </span>
              </div>
            </div>
            <div class="rounded-md border border-border bg-paper px-2.5 py-2">
              <div class="text-[10.5px] text-ink-muted">虚拟内存 / FD</div>
              <div class="mt-0.5 font-mono-num text-sm font-semibold text-ink">
                {{ formatMemoryMb(detailData.process.vszMb) }}
                <span v-if="detailData.openFds !== null" class="text-[11px] font-normal text-ink-muted">
                  · {{ detailData.openFds }} FD
                </span>
              </div>
            </div>
          </div>

          <!-- 完整命令行 -->
          <div class="space-y-1">
            <div class="flex items-center justify-between">
              <span class="font-medium text-ink">完整命令行</span>
              <Button
                size="xs"
                variant="ghost"
                class="h-6 px-1.5 text-[11px]"
                @click="copyCommandLine(detailData.process.commandLine)"
              >
                <Check v-if="copiedCmd" class="h-3 w-3 text-status-ok" />
                <Copy v-else class="h-3 w-3" />
                <span>{{ copiedCmd ? '已复制' : '复制' }}</span>
              </Button>
            </div>
            <pre class="overflow-x-auto whitespace-pre-wrap break-all rounded-md border border-border bg-paper-2 p-2.5 font-mono-num text-[11px] leading-relaxed text-ink">{{ detailData.process.commandLine }}</pre>
          </div>

          <!-- 路径与运行时归属 -->
          <div class="space-y-1.5 rounded-md border border-border bg-paper p-2.5">
            <dl class="grid grid-cols-[84px_minmax(0,1fr)] gap-x-2 gap-y-1.5 text-[11.5px]">
              <dt class="text-ink-muted">父进程</dt>
              <dd class="font-mono-num text-ink">
                <button
                  v-if="detailData.process.ppid > 0"
                  type="button"
                  class="cursor-pointer text-left underline decoration-dotted hover:text-marker"
                  @click="loadProcessDetail(detailData.process.ppid)"
                >
                  PID {{ detailData.process.ppid }}{{ detailData.parentName ? ` (${detailData.parentName})` : '' }}
                </button>
                <span v-else>0 (内核)</span>
              </dd>

              <template v-if="detailData.exe">
                <dt class="inline-flex items-center gap-1 text-ink-muted">
                  <Wrench class="h-3 w-3" />
                  可执行路径
                </dt>
                <dd class="break-all font-mono-num text-ink">{{ detailData.exe }}</dd>
              </template>

              <template v-if="detailData.cwd">
                <dt class="inline-flex items-center gap-1 text-ink-muted">
                  <FolderOpen class="h-3 w-3" />
                  工作目录
                </dt>
                <dd class="break-all font-mono-num text-ink">{{ detailData.cwd }}</dd>
              </template>

              <template v-if="detailData.process.systemdUnit">
                <dt class="text-ink-muted">systemd 单元</dt>
                <dd>
                  <Button
                    size="xs"
                    variant="outline"
                    class="h-5 px-1.5 font-mono-num text-[11px]"
                    @click="jumpToSystemd(detailData.process.systemdUnit)"
                  >
                    <Cog class="h-3 w-3" />
                    {{ detailData.process.systemdUnit }}
                  </Button>
                </dd>
              </template>

              <template v-if="detailData.process.containerName">
                <dt class="text-ink-muted">Docker 容器</dt>
                <dd>
                  <Button
                    size="xs"
                    variant="outline"
                    class="h-5 px-1.5 font-mono-num text-[11px]"
                    @click="jumpToDocker(detailData.process.containerName)"
                  >
                    <Box class="h-3 w-3 text-marker" />
                    {{ detailData.process.containerName }}
                  </Button>
                </dd>
              </template>

              <template v-if="detailData.cgroup">
                <dt class="text-ink-muted">Cgroup</dt>
                <dd class="break-all font-mono-num text-[11px] text-ink-2">{{ detailData.cgroup }}</dd>
              </template>
            </dl>
          </div>

          <!-- 监听端口 -->
          <div class="space-y-1.5">
            <div class="flex items-center gap-1.5 font-medium text-ink">
              <Network class="h-3.5 w-3.5 text-marker" />
              <span>关联监听端口 ({{ detailData.process.listeningPorts.length }})</span>
            </div>
            <div v-if="detailData.process.listeningPorts.length === 0" class="text-[11px] text-ink-muted">
              该进程当前未直接监听 TCP/UDP 端口。
            </div>
            <div v-else class="flex flex-wrap gap-1.5">
              <Button
                v-for="lp in detailData.process.listeningPorts"
                :key="lp"
                size="xs"
                variant="outline"
                class="font-mono-num"
                @click="jumpToPort(lp)"
              >
                {{ lp }}
              </Button>
            </div>
          </div>

          <!-- 子进程列表 -->
          <div v-if="detailData.children.length > 0" class="space-y-1.5">
            <div class="flex items-center gap-1.5 font-medium text-ink">
              <GitBranch class="h-3.5 w-3.5 text-marker" />
              <span>直接子进程 ({{ detailData.children.length }})</span>
            </div>
            <div class="divide-y divide-border/60 rounded-md border border-border bg-paper">
              <button
                v-for="child in detailData.children"
                :key="child.pid"
                type="button"
                class="flex w-full cursor-pointer items-center justify-between gap-2 px-2.5 py-1.5 text-left transition-colors hover:bg-surface-hover"
                @click="loadProcessDetail(child.pid)"
              >
                <div class="flex items-center gap-2 font-mono-num">
                  <span class="font-semibold text-ink">#{{ child.pid }}</span>
                  <span class="text-ink-2">{{ child.name }}</span>
                  <Badge variant="outline" size="xs" mono>{{ child.state }}</Badge>
                </div>
                <div class="font-mono-num text-[11px] text-ink-muted">
                  CPU {{ child.cpuPct !== null ? `${child.cpuPct.toFixed(1)}%` : '—' }} · {{ formatMemoryMb(child.rssMb) }}
                </div>
              </button>
            </div>
          </div>

          <!-- 环境变量键名（严格脱敏，仅键名） -->
          <div class="space-y-1.5">
            <div class="flex items-center justify-between">
              <span class="inline-flex items-center gap-1.5 font-medium text-ink">
                <KeyRound class="h-3.5 w-3.5 text-ink-muted" />
                环境变量键名 ({{ detailData.envKeys.length }})
              </span>
              <span class="text-[10.5px] text-ink-muted">仅展示变量名，不回显密钥值</span>
            </div>
            <div v-if="detailData.envKeys.length === 0" class="text-[11px] text-ink-muted">
              未读取到环境变量键名（或权限受限）。
            </div>
            <div v-else class="flex flex-wrap gap-1 rounded-md border border-border bg-paper p-2">
              <Badge
                v-for="k in detailData.envKeys"
                :key="k"
                variant="secondary"
                size="xs"
                mono
              >
                {{ k }}
              </Badge>
            </div>
          </div>
        </template>
      </div>
    </Sheet>
  </div>
</template>
