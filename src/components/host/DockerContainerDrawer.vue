<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import {
  AlertTriangle,
  Download,
  FileCode2,
  FolderKanban,
  HardDrive,
  Info,
  KeyRound,
  Network,
  Play,
  RefreshCw,
  RotateCcw,
  Search,
  Square,
  Terminal,
} from 'lucide-vue-next'
import type {
  DockerContainer,
  DockerInspectSummary,
  DockerLogsResponse,
  ServerNode,
} from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { InkBadge } from '@/components/looseleaf'
import { Badge, Button, Input, Sheet } from '@/components/ui'
import {
  formatClockOnly,
  formatFullLocalTime,
  formatMemoryMb,
  formatUptimeSince,
} from './hostFormat'

const props = defineProps<{
  open: boolean
  host: ServerNode
  container: DockerContainer | null
}>()

const emit = defineEmits<{
  'update:open': [open: boolean]
  openCompose: [project: string]
}>()

const opsStore = useOpsStore()
const hasPendingConfirm = computed(() => opsStore.pendingAction.value !== null)

type DrawerTab = 'logs' | 'inspect'
const activeTab = ref<DrawerTab>('logs')

// Logs state
const tailLines = ref<50 | 100 | 300>(100)
const autoRefresh = ref(false)
const logFilter = ref('')
const logsLoading = ref(false)
const logsError = ref<string | null>(null)
const logsData = ref<DockerLogsResponse | null>(null)
const logViewerEl = ref<HTMLElement | null>(null)
let autoRefreshTimer: ReturnType<typeof setInterval> | null = null

// Inspect state
const inspectLoading = ref(false)
const inspectError = ref<string | null>(null)
const inspectData = ref<DockerInspectSummary | null>(null)

const filteredLogLines = computed<string[]>(() => {
  const all = logsData.value?.lines ?? []
  const kw = logFilter.value.trim().toLowerCase()
  if (!kw) return all
  return all.filter((line) => line.toLowerCase().includes(kw))
})

const splitInspectPorts = computed(() => {
  const raw = inspectData.value?.ports ?? props.container?.ports ?? []
  const published: string[] = []
  const internal: string[] = []
  const seenPublished = new Set<string>()
  const seenInternal = new Set<string>()

  for (const p of raw) {
    const clean = p.trim()
    if (!clean) continue
    const arrowIdx = clean.indexOf('->')
    if (arrowIdx !== -1) {
      const left = clean.slice(0, arrowIdx).trim()
      const right = clean.slice(arrowIdx + 2).trim()
      const lastColon = left.lastIndexOf(':')
      let hostAddr = ''
      let pubPort = left
      if (lastColon !== -1) {
        hostAddr = left.slice(0, lastColon).replace(/^\[|\]$/g, '')
        pubPort = left.slice(lastColon + 1)
      }
      const isWildcard = hostAddr === '' || hostAddr === '0.0.0.0' || hostAddr === '::'
      const normalized = isWildcard
        ? `:${pubPort}→${right}`
        : `${hostAddr}:${pubPort}→${right}`
      if (!seenPublished.has(normalized)) {
        seenPublished.add(normalized)
        published.push(normalized)
      }
    } else if (!seenInternal.has(clean)) {
      seenInternal.add(clean)
      internal.push(clean)
    }
  }
  return { published, internal }
})

function stateBadgeStatus(state: string) {
  if (state === 'running') return 'ok'
  if (state === 'restarting' || state === 'paused') return 'warn'
  return 'danger'
}

function stateLabel(state: string): string {
  switch (state.toLowerCase()) {
    case 'running':
      return '运行中'
    case 'exited':
      return '已退出'
    case 'restarting':
      return '重启中'
    case 'paused':
      return '已暂停'
    case 'created':
      return '已创建'
    case 'dead':
      return '已终止'
    default:
      return state
  }
}

function stopAutoRefresh() {
  if (autoRefreshTimer !== null) {
    clearInterval(autoRefreshTimer)
    autoRefreshTimer = null
  }
}

async function scrollLogsToBottom() {
  await nextTick()
  if (logViewerEl.value) {
    logViewerEl.value.scrollTop = logViewerEl.value.scrollHeight
  }
}

async function loadLogs(options?: { silent?: boolean }) {
  if (!props.container) return
  if (!options?.silent) logsLoading.value = true
  logsError.value = null
  try {
    const res = await opsStore.getDockerLogs(props.host.id, props.container.name, tailLines.value)
    logsData.value = res
    if (!options?.silent) {
      await scrollLogsToBottom()
    }
  } catch (err) {
    logsError.value = err instanceof Error ? err.message : '拉取容器日志失败'
  } finally {
    if (!options?.silent) logsLoading.value = false
  }
}

async function loadInspect() {
  if (!props.container) return
  inspectLoading.value = true
  inspectError.value = null
  try {
    inspectData.value = await opsStore.getDockerInspect(props.host.id, props.container.name)
  } catch (err) {
    inspectError.value = err instanceof Error ? err.message : '拉取容器配置详情失败'
  } finally {
    inspectLoading.value = false
  }
}

watch(
  [() => props.open, () => props.container?.name],
  ([isOpen, nextName], [prevOpen, prevName]) => {
    if (!isOpen || !nextName) {
      autoRefresh.value = false
      stopAutoRefresh()
      return
    }
    if (!prevOpen || nextName !== prevName) {
      activeTab.value = 'logs'
      logFilter.value = ''
      logsData.value = null
      inspectData.value = null
      autoRefresh.value = false
      stopAutoRefresh()
      void loadLogs()
    }
  },
  { immediate: true },
)

watch(activeTab, (tab) => {
  if (!props.open || !props.container) return
  if (tab === 'inspect' && !inspectData.value && !inspectLoading.value) {
    void loadInspect()
  }
  if (tab !== 'logs') {
    stopAutoRefresh()
  } else if (autoRefresh.value) {
    startAutoRefresh()
  }
})

watch(tailLines, () => {
  if (props.open && props.container && activeTab.value === 'logs') {
    void loadLogs()
  }
})

function startAutoRefresh() {
  stopAutoRefresh()
  autoRefreshTimer = setInterval(() => {
    if (!props.open || !props.container || activeTab.value !== 'logs') {
      stopAutoRefresh()
      return
    }
    if (typeof document !== 'undefined' && document.visibilityState !== 'visible') return
    void loadLogs({ silent: true })
  }, 5000)
}

watch(autoRefresh, (enabled) => {
  if (enabled && props.open && activeTab.value === 'logs') {
    startAutoRefresh()
  } else {
    stopAutoRefresh()
  }
})

onBeforeUnmount(stopAutoRefresh)

function triggerAction(verb: 'restart' | 'stop' | 'start' | 'update') {
  if (!props.container) return
  opsStore.requestDockerAction(props.host.id, props.container.id, verb)
}

function handleOpenCompose() {
  const proj = props.container?.composeProject || inspectData.value?.composeProject
  if (!proj) return
  emit('openCompose', proj)
}

function handleOpenChange(next: boolean) {
  if (!next && hasPendingConfirm.value) return
  emit('update:open', next)
}
</script>

<template>
  <Sheet
    :open="open"
    :prevent-close="hasPendingConfirm"
    side="right"
    size="xl"
    body-class="flex flex-col gap-3 p-4 overflow-hidden"
    @update:open="handleOpenChange"
  >
    <template #header>
      <div v-if="container" class="space-y-1.5 pr-1">
        <div class="flex flex-wrap items-center gap-2">
          <h2 class="font-mono-num truncate text-[15px] font-semibold text-ink">
            {{ container.name }}
          </h2>
          <InkBadge
            :status="stateBadgeStatus(container.state)"
            :label="stateLabel(container.state)"
            size="xs"
          />
          <span
            v-if="container.state === 'running'"
            class="font-mono-num text-[11px] text-ink-muted"
            :title="formatFullLocalTime(container.startedAt)"
          >
            已运行 {{ formatUptimeSince(container.startedAt) }}
          </span>
          <span
            v-if="container.cpuPct !== null || container.memMb !== null"
            class="font-mono-num text-[11px] text-ink-2"
          >
            · CPU {{ container.cpuPct !== null ? `${container.cpuPct.toFixed(1)}%` : '—' }} ·
            内存 {{ container.memMb !== null ? formatMemoryMb(container.memMb) : '—' }}
          </span>
        </div>

        <p class="truncate font-mono-num text-[11px] text-ink-muted" :title="container.image">
          {{ container.image }}
        </p>

        <!-- 快捷受控操作条（启停统一收敛到抽屉内） -->
        <div class="flex flex-wrap items-center gap-1.5 pt-0.5">
          <Button
            v-if="container.state !== 'running'"
            size="xs"
            variant="default"
            class="h-6 px-2 text-[11px]"
            @click="triggerAction('start')"
          >
            <Play class="h-3 w-3" />
            启动
          </Button>
          <Button
            size="xs"
            variant="outline"
            class="h-6 px-2 text-[11px]"
            @click="triggerAction('restart')"
          >
            <RotateCcw class="h-3 w-3" />
            重启
          </Button>
          <Button
            size="xs"
            variant="outline"
            class="h-6 px-2 text-[11px]"
            @click="triggerAction('update')"
          >
            <Download class="h-3 w-3" />
            拉取更新
          </Button>
          <Button
            v-if="container.state === 'running'"
            size="xs"
            variant="destructive-outline"
            class="h-6 px-2 text-[11px]"
            @click="triggerAction('stop')"
          >
            <Square class="h-3 w-3" />
            停止
          </Button>
          <Button
            v-if="container.composeProject"
            size="xs"
            variant="ghost"
            class="h-6 px-2 text-[11px] text-marker"
            @click="handleOpenCompose"
          >
            <FileCode2 class="h-3 w-3" />
            编辑 Compose
          </Button>
        </div>
      </div>
    </template>

    <!-- 2 个子页签：实时日志 / 配置与挂载 -->
    <div class="flex shrink-0 flex-wrap items-center justify-between gap-2">
      <div
        role="tablist"
        aria-label="容器详情模块"
        class="inline-flex items-center gap-0.5 rounded-md border border-border bg-muted/50 p-0.5 text-xs"
      >
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'logs'"
          class="inline-flex h-6 cursor-pointer items-center gap-1.5 rounded px-2.5 text-[11.5px] font-medium transition-colors"
          :class="
            activeTab === 'logs'
              ? 'bg-card text-foreground shadow-xs'
              : 'text-muted-foreground hover:text-foreground'
          "
          @click="activeTab = 'logs'"
        >
          <Terminal class="h-3 w-3" />
          实时日志
        </button>
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'inspect'"
          class="inline-flex h-6 cursor-pointer items-center gap-1.5 rounded px-2.5 text-[11.5px] font-medium transition-colors"
          :class="
            activeTab === 'inspect'
              ? 'bg-card text-foreground shadow-xs'
              : 'text-muted-foreground hover:text-foreground'
          "
          @click="activeTab = 'inspect'"
        >
          <HardDrive class="h-3 w-3" />
          配置与挂载
        </button>
      </div>

      <span
        v-if="activeTab === 'logs' && logsData?.fetchedAt"
        class="font-mono-num text-[10.5px] text-ink-muted"
      >
        {{ filteredLogLines.length }} 行 · 更新于 {{ formatClockOnly(logsData.fetchedAt) }}
      </span>
    </div>

    <!-- 页签一：实时日志 -->
    <div v-if="activeTab === 'logs'" class="flex min-h-0 flex-1 flex-col gap-2">
      <div class="flex shrink-0 flex-wrap items-center gap-1.5">
        <div class="relative min-w-[160px] flex-1">
          <Search class="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" />
          <Input
            v-model="logFilter"
            size="sm"
            placeholder="关键词筛选日志…"
            class="pl-7"
          />
        </div>

        <select
          v-model.number="tailLines"
          aria-label="日志行数"
          class="h-7 rounded-md border border-border bg-card px-2 font-mono-num text-xs text-foreground focus:border-ring focus:outline-none"
        >
          <option :value="50">最近 50 行</option>
          <option :value="100">最近 100 行</option>
          <option :value="300">最近 300 行</option>
        </select>

        <button
          type="button"
          class="inline-flex h-7 cursor-pointer items-center gap-1 rounded-md border px-2 text-[11px] font-medium transition-colors"
          :class="
            autoRefresh
              ? 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok'
              : 'border-border bg-card text-muted-foreground hover:text-foreground'
          "
          @click="autoRefresh = !autoRefresh"
        >
          <span
            class="h-1.5 w-1.5 rounded-full"
            :class="autoRefresh ? 'animate-pulse bg-status-ok' : 'bg-ink-faint'"
          />
          5s 自动刷新
        </button>

        <Button
          size="xs"
          variant="outline"
          :disabled="logsLoading"
          @click="loadLogs()"
        >
          <RefreshCw class="h-3 w-3" :class="logsLoading ? 'animate-spin' : ''" />
          刷新
        </Button>
      </div>

      <div
        v-if="logsError"
        class="flex items-start gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-xs text-status-danger"
      >
        <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <span>{{ logsError }}</span>
      </div>

      <div
        ref="logViewerEl"
        class="min-h-0 flex-1 overflow-auto rounded-md border border-border bg-muted/40 p-3 font-mono-num text-[11px] leading-[1.55] text-ink"
      >
        <div v-if="logsLoading && !logsData" class="flex items-center gap-2 text-ink-muted">
          <RefreshCw class="h-3.5 w-3.5 animate-spin" />
          正在拉取容器日志…
        </div>
        <div v-else-if="filteredLogLines.length === 0" class="text-ink-muted">
          {{ (logsData?.lines.length ?? 0) === 0 ? '该容器暂无日志输出。' : '当前关键词下无匹配日志行。' }}
        </div>
        <pre v-else class="whitespace-pre-wrap break-all">{{ filteredLogLines.join('\n') }}</pre>
      </div>
    </div>

    <!-- 页签二：配置与挂载（Inspect） -->
    <div v-else class="min-h-0 flex-1 space-y-3 overflow-y-auto pr-0.5 text-xs">
      <div
        v-if="inspectLoading && !inspectData"
        class="flex items-center gap-2 rounded-md border border-border bg-muted/30 px-3 py-4 text-ink-muted"
      >
        <RefreshCw class="h-3.5 w-3.5 animate-spin" />
        正在加载容器 Inspect 摘要…
      </div>

      <div
        v-else-if="inspectError"
        class="space-y-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2.5 text-status-danger"
      >
        <div class="flex items-center gap-1.5 font-medium">
          <AlertTriangle class="h-3.5 w-3.5" />
          <span>读取容器配置失败</span>
        </div>
        <p class="font-mono-num text-[11px]">{{ inspectError }}</p>
        <Button size="xs" variant="outline" @click="loadInspect">重试</Button>
      </div>

      <template v-else-if="inspectData">
        <!-- 基本运行元数据 -->
        <div class="rounded-md border border-border bg-muted/25 p-3">
          <dl class="grid grid-cols-[88px_minmax(0,1fr)] gap-x-2 gap-y-1.5 text-[11.5px]">
            <dt class="text-ink-muted">容器 ID</dt>
            <dd class="font-mono-num text-ink">{{ inspectData.id.slice(0, 12) }}</dd>

            <dt class="text-ink-muted">运行状态</dt>
            <dd class="font-mono-num text-ink">
              {{ inspectData.status || inspectData.state }}
              <span v-if="inspectData.startedAt" class="ml-1 text-ink-muted">
                (启动于 {{ formatFullLocalTime(inspectData.startedAt) }})
              </span>
            </dd>

            <dt class="text-ink-muted">重启策略</dt>
            <dd class="font-mono-num text-ink">
              {{ inspectData.restartPolicy || 'no' }}
              <span class="ml-1.5 text-ink-muted">· 已重启 {{ inspectData.restartCount }} 次</span>
            </dd>

            <dt class="text-ink-muted">网络</dt>
            <dd class="flex flex-wrap gap-1">
              <Badge
                v-for="net in inspectData.networks"
                :key="net"
                variant="outline"
                size="xs"
                mono
              >
                <Network class="h-2.5 w-2.5" />
                {{ net }}
              </Badge>
              <span v-if="inspectData.networks.length === 0" class="text-ink-faint">—</span>
            </dd>

            <template v-if="inspectData.composeProject">
              <dt class="text-ink-muted">Compose</dt>
              <dd class="space-y-0.5 font-mono-num text-[11px] text-ink">
                <div class="flex flex-wrap items-center gap-1.5">
                  <FolderKanban class="h-3 w-3 text-ink-muted" />
                  <span>{{ inspectData.composeProject }}</span>
                  <span v-if="inspectData.composeService" class="text-ink-muted">
                    / {{ inspectData.composeService }}
                  </span>
                </div>
                <div v-if="inspectData.composeWorkdir" class="break-all text-ink-muted">
                  工作目录：{{ inspectData.composeWorkdir }}
                </div>
                <div v-if="inspectData.composeConfigFiles.length > 0" class="break-all text-ink-muted">
                  配置文件：{{ inspectData.composeConfigFiles.join(', ') }}
                </div>
              </dd>
            </template>
          </dl>
        </div>

        <!-- 完整端口映射（区分对外发布 vs 容器内部） -->
        <div class="space-y-1.5 rounded-md border border-border bg-card p-3">
          <div class="font-medium text-ink">端口映射</div>
          <div class="space-y-1.5 text-[11px]">
            <div class="flex flex-wrap items-center gap-1.5">
              <span class="text-ink-muted">对外发布：</span>
              <Badge
                v-for="p in splitInspectPorts.published"
                :key="p"
                variant="secondary"
                size="xs"
                mono
              >
                {{ p }}
              </Badge>
              <span v-if="splitInspectPorts.published.length === 0" class="text-ink-faint">无对外映射</span>
            </div>
            <div v-if="splitInspectPorts.internal.length > 0" class="flex flex-wrap items-center gap-1.5">
              <span class="text-ink-muted">容器内部：</span>
              <Badge
                v-for="p in splitInspectPorts.internal"
                :key="p"
                variant="outline"
                size="xs"
                mono
                class="opacity-75"
              >
                {{ p }}
              </Badge>
            </div>
          </div>
        </div>

        <!-- 卷与目录挂载 -->
        <div class="space-y-1.5 rounded-md border border-border bg-card p-3">
          <div class="flex items-center justify-between">
            <span class="font-medium text-ink">挂载卷与绑定目录</span>
            <Badge variant="secondary" size="xs" mono>{{ inspectData.mounts.length }}</Badge>
          </div>
          <p v-if="inspectData.mounts.length === 0" class="text-[11px] text-ink-muted">
            无持久化卷或目录挂载。
          </p>
          <div v-else class="divide-y divide-border/60 font-mono-num text-[11px]">
            <div
              v-for="(m, idx) in inspectData.mounts"
              :key="idx"
              class="flex flex-wrap items-center justify-between gap-2 py-1.5"
            >
              <div class="min-w-0 flex-1 break-all">
                <span class="text-ink-2">{{ m.source || '(anonymous)' }}</span>
                <span class="mx-1 text-ink-faint">→</span>
                <span class="font-medium text-ink">{{ m.destination }}</span>
              </div>
              <div class="flex shrink-0 items-center gap-1">
                <Badge variant="outline" size="xs">{{ m.type }}</Badge>
                <Badge :variant="m.rw ? 'secondary' : 'ok'" size="xs" mono>
                  {{ m.rw ? 'RW' : 'RO' }}
                </Badge>
              </div>
            </div>
          </div>
        </div>

        <!-- 脱敏环境变量键名 -->
        <div class="space-y-1.5 rounded-md border border-border bg-card p-3">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="inline-flex items-center gap-1.5 font-medium text-ink">
              <KeyRound class="h-3.5 w-3.5 text-ink-muted" />
              环境变量键名
              <Badge variant="secondary" size="xs" mono>{{ inspectData.envKeys.length }}</Badge>
            </span>
            <span class="inline-flex items-center gap-1 text-[10.5px] text-ink-muted">
              <Info class="h-3 w-3 shrink-0" />
              仅展示环境变量名，值已在服务端脱敏
            </span>
          </div>
          <div v-if="inspectData.envKeys.length === 0" class="text-[11px] text-ink-muted">
            无显式环境变量。
          </div>
          <div v-else class="flex flex-wrap gap-1">
            <Badge
              v-for="k in inspectData.envKeys"
              :key="k"
              variant="outline"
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
</template>
