import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ApiError } from '@/lib/http'
import { claudeApi } from '@/lib/claudeApi'
import { useOpsStore } from '@/stores/ops'
import type { ChatScope } from '@/types/domain'
import {
  CLAUDE_DEFAULTS,
  type ClaudeApprovalDTO,
  type ClaudeConfigDTO,
  type ClaudeDockMode,
  type ClaudeHostPolicyDTO,
  type ClaudeListModelsRequest,
  type ClaudeListModelsResponse,
  type ClaudeMessageDTO,
  type ClaudeModelInfo,
  type ClaudePipChunk,
  type ClaudePipMode,
  type ClaudeSessionDetailDTO,
  type ClaudeSessionSummaryDTO,
  type ClaudeSessionView,
  type ClaudeSseEvent,
  type ClaudeThinkingEffort,
  type ClaudeToolCallRecord,
  type CleanupClaudeSessionsRequest,
  type CleanupClaudeSessionsResponse,
  type CompactClaudeSessionResponse,
  type TestClaudeConfigRequest,
  type TestClaudeConfigResponse,
  type UpdateClaudeConfigRequest,
  type UpdateClaudeHostPolicyRequest,
} from '@/types/claude'

const DOCK_MODE_STORAGE_KEY = 'ohp_claude_dock_mode_v1'
const PIP_MODE_STORAGE_KEY = 'ohp_claude_pip_mode_v1'
const ACTIVE_SESSION_STORAGE_KEY = 'ohp_claude_active_session_v1'
const MAX_PIP_CHUNKS = 600
const MAX_INLINE_STREAM_OUTPUT = 16_384

const DEFAULT_GLOBAL_SCOPE: ChatScope = {
  type: 'global',
  label: '全局运维视角',
  sublabel: '全部服务器 · 服务 · 域名资产',
  routePath: '/',
}

function readStorage(key: string): string | null {
  if (typeof window === 'undefined') return null
  try {
    return window.localStorage.getItem(key)
  } catch {
    return null
  }
}

function writeStorage(key: string, value: string): void {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(key, value)
  } catch {
    // ignore storage quota errors
  }
}

function loadInitialDockMode(): ClaudeDockMode {
  const saved = readStorage(DOCK_MODE_STORAGE_KEY)
  if (saved === 'docked' || saved === 'floating' || saved === 'drawer') {
    return saved
  }
  return 'drawer'
}

function loadInitialPipMode(): ClaudePipMode {
  return readStorage(PIP_MODE_STORAGE_KEY) === 'quiet' ? 'quiet' : 'auto'
}

function uid(prefix: string): string {
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`
}

function nowIso(): string {
  return new Date().toISOString()
}

export function scopeFromSession(
  s: Pick<
    ClaudeSessionSummaryDTO,
    'scopeType' | 'scopeTargetId' | 'scopeLabel' | 'scopeSublabel' | 'scopeRoutePath'
  >,
): ChatScope {
  return {
    type: s.scopeType,
    targetId: s.scopeTargetId,
    label: s.scopeLabel || DEFAULT_GLOBAL_SCOPE.label,
    sublabel: s.scopeSublabel || undefined,
    routePath: s.scopeRoutePath || '/',
  }
}

function toSessionView(detail: ClaudeSessionDetailDTO): ClaudeSessionView {
  return {
    ...detail,
    scope: scopeFromSession(detail),
  }
}

/* ============================================================================
 * Shared Lightweight Viewport & Countdown Utilities
 * ========================================================================== */

const viewportXl = ref<boolean>(
  typeof window !== 'undefined' ? window.innerWidth >= 1280 : true,
)
let viewportXlConsumers = 0

function syncViewportXl(): void {
  if (typeof window !== 'undefined') {
    viewportXl.value = window.innerWidth >= 1280
  }
}

export function useViewportXl() {
  onMounted(() => {
    syncViewportXl()
    if (typeof window !== 'undefined' && viewportXlConsumers === 0) {
      window.addEventListener('resize', syncViewportXl)
    }
    viewportXlConsumers += 1
  })
  onBeforeUnmount(() => {
    viewportXlConsumers = Math.max(0, viewportXlConsumers - 1)
    if (typeof window !== 'undefined' && viewportXlConsumers === 0) {
      window.removeEventListener('resize', syncViewportXl)
    }
  })
  return viewportXl
}

const sharedNowMs = ref<number>(Date.now())
let secondTickerConsumers = 0
let secondTickerId: ReturnType<typeof setInterval> | null = null

export function useSecondTicker() {
  onMounted(() => {
    sharedNowMs.value = Date.now()
    if (secondTickerConsumers === 0 && !secondTickerId) {
      secondTickerId = setInterval(() => {
        sharedNowMs.value = Date.now()
      }, 1000)
    }
    secondTickerConsumers += 1
  })
  onBeforeUnmount(() => {
    secondTickerConsumers = Math.max(0, secondTickerConsumers - 1)
    if (secondTickerConsumers === 0 && secondTickerId) {
      clearInterval(secondTickerId)
      secondTickerId = null
    }
  })
  return sharedNowMs
}

export function computeRemainingSeconds(
  expiresAt: string | undefined,
  fallbackSec: number,
  nowMs: number,
): number {
  if (expiresAt) {
    const exp = Date.parse(expiresAt)
    if (!Number.isNaN(exp)) {
      return Math.max(0, Math.floor((exp - nowMs) / 1000))
    }
  }
  return Math.max(0, fallbackSec)
}

export function formatRemainingCountdown(sec: number): string {
  const safe = Math.max(0, Math.floor(sec))
  const mins = Math.floor(safe / 60)
  const secs = safe % 60
  return `${String(mins).padStart(2, '0')}:${String(secs).padStart(2, '0')}`
}

/* ============================================================================
 * Singleton Reactive State
 * ========================================================================== */

const isOpen = ref<boolean>(false)
const dockMode = ref<ClaudeDockMode>(loadInitialDockMode())
const settingsSheetOpen = ref<boolean>(false)

const config = ref<ClaudeConfigDTO | null>(null)
const loadingConfig = ref<boolean>(false)
const configError = ref<string | null>(null)
const togglingKillSwitch = ref<boolean>(false)
const fetchedModels = ref<ClaudeModelInfo[]>([])
const fetchingModels = ref<boolean>(false)
const fetchModelsError = ref<string | null>(null)

const policies = ref<ClaudeHostPolicyDTO[]>([])
const loadingPolicies = ref<boolean>(false)
const policyByHostId = ref<Record<string, ClaudeHostPolicyDTO>>({})

const sessions = ref<ClaudeSessionSummaryDTO[]>([])
const sessionDetails = ref<Record<string, ClaudeSessionDetailDTO>>({})
const activeSessionId = ref<string>(readStorage(ACTIVE_SESSION_STORAGE_KEY) ?? '')
const pendingScope = ref<ChatScope | null>(null)
const draftModel = ref<string>('')
const draftThinkingEffort = ref<ClaudeThinkingEffort | ''>('')

const hasBootstrapped = ref<boolean>(false)
const loadingSessions = ref<boolean>(false)
const loadingActiveSession = ref<boolean>(false)
const sessionError = ref<string | null>(null)

const isResponding = ref<boolean>(false)
const streamingSessionId = ref<string | null>(null)
const decidingApprovalIds = ref<Record<string, boolean>>({})
const compactingSession = ref<boolean>(false)
const compactNotice = ref<string | null>(null)

// Live Terminal PiP State (「电子斗蛐蛐」悬浮实时终端)
const pipOpen = ref<boolean>(false)
const pipMode = ref<ClaudePipMode>(loadInitialPipMode())
const pipMinimized = ref<boolean>(false)
const pipActiveHostId = ref<string>('')
const pipActiveHostName = ref<string>('')
const pipActiveCommand = ref<string>('')
const pipActiveToolCallId = ref<string>('')
const pipLogSeq = ref<number>(0)
const pipChunks = ref<ClaudePipChunk[]>([])

type PipChunkListener = (chunk: ClaudePipChunk) => void
const pipListeners = new Set<PipChunkListener>()
const pipEmittedToolIds = new Set<string>()

let activeAbortController: AbortController | null = null
let cancelRequestedForRun = false
let pipDismissedForCurrentRun = false
let bootstrapPromise: Promise<void> | null = null

/* ============================================================================
 * Derived Computeds
 * ========================================================================== */

const sortedSessions = computed<ClaudeSessionSummaryDTO[]>(() =>
  [...sessions.value].sort((a, b) => b.updatedAt.localeCompare(a.updatedAt)),
)

const activeSession = computed<ClaudeSessionView | undefined>(() => {
  const id = activeSessionId.value
  if (!id) return undefined
  const detail = sessionDetails.value[id]
  if (detail) return toSessionView(detail)
  const summary = sessions.value.find((s) => s.id === id)
  if (!summary) return undefined
  return toSessionView({
    ...summary,
    messages: [],
    pendingApprovals: [],
  })
})

/**
 * 严格派生自当前激活会话原本绑定的 scope（或新建过程中的 pendingScope），绝不随外部页面路由被动串台。
 */
const activeScope = computed<ChatScope>(() => {
  if (activeSession.value) return activeSession.value.scope
  if (pendingScope.value) return pendingScope.value
  return DEFAULT_GLOBAL_SCOPE
})

const pendingApprovals = computed<ClaudeApprovalDTO[]>(() => {
  const active = activeSession.value
  if (!active) return []
  return active.pendingApprovals.filter((a) => a.status === 'pending')
})

const pendingApprovalsCount = computed<number>(() => {
  let total = 0
  const counted = new Set<string>()
  for (const detail of Object.values(sessionDetails.value)) {
    for (const appr of detail.pendingApprovals) {
      if (appr.status === 'pending' && !counted.has(appr.id)) {
        counted.add(appr.id)
        total += 1
      }
    }
  }
  return total
})

const availableModels = computed<string[]>(() => {
  const seen = new Set<string>()
  const list: string[] = []
  const add = (m?: string) => {
    const trimmed = m?.trim()
    if (!trimmed || seen.has(trimmed)) return
    seen.add(trimmed)
    list.push(trimmed)
  }
  const customModels = config.value?.customModels ?? []
  for (const cm of customModels) add(cm)
  for (const fm of fetchedModels.value) add(fm.id)
  add(config.value?.defaultModel)
  return list
})

const effectiveModel = computed<string>(
  () =>
    activeSession.value?.model ||
    draftModel.value ||
    availableModels.value[0] ||
    '',
)

const effectiveThinkingEffort = computed<ClaudeThinkingEffort>(
  () =>
    activeSession.value?.thinkingEffort ||
    draftThinkingEffort.value ||
    config.value?.thinkingEffort ||
    CLAUDE_DEFAULTS.thinkingEffort,
)

const isConfigured = computed<boolean>(() => Boolean(config.value?.configured))

/* ============================================================================
 * PiP Live Terminal Bus
 * ========================================================================== */

function formatChunkForTerminal(chunk: string, stream: 'stdout' | 'stderr' | 'meta' | 'banner'): string {
  if (!chunk) return ''
  const normalized = chunk.replace(/\r?\n/g, '\r\n')
  if (stream === 'banner' || stream === 'stdout') return normalized
  const hasAnsi = /\x1b\[/.test(normalized)
  if (hasAnsi) return normalized
  if (stream === 'stderr') return `\x1b[31m${normalized}\x1b[0m`
  return `\x1b[90m${normalized}\x1b[0m`
}

function pushPipChunk(entry: Omit<ClaudePipChunk, 'seq' | 'timestamp'>): ClaudePipChunk {
  const nextSeq = pipLogSeq.value + 1
  pipLogSeq.value = nextSeq
  const full: ClaudePipChunk = {
    ...entry,
    seq: nextSeq,
    timestamp: nowIso(),
  }
  const next = [...pipChunks.value, full]
  pipChunks.value = next.length > MAX_PIP_CHUNKS ? next.slice(next.length - MAX_PIP_CHUNKS) : next
  if (entry.toolCallId) {
    pipEmittedToolIds.add(entry.toolCallId)
  }
  for (const listener of pipListeners) {
    try {
      listener(full)
    } catch {
      // isolate subscriber errors
    }
  }
  return full
}

function onPipChunk(cb: PipChunkListener): () => void {
  pipListeners.add(cb)
  return () => {
    pipListeners.delete(cb)
  }
}

function setPipMode(mode: ClaudePipMode): void {
  pipMode.value = mode
  writeStorage(PIP_MODE_STORAGE_KEY, mode)
}

function openPip(options?: {
  hostId?: string
  hostName?: string
  command?: string
  toolCall?: ClaudeToolCallRecord
  sessionId?: string
}): void {
  pipDismissedForCurrentRun = false
  pipOpen.value = true
  pipMinimized.value = false

  if (options?.toolCall) {
    const tc = options.toolCall
    const hostId = tc.hostId || options.hostId || pipActiveHostId.value
    const hostName = tc.hostName || options.hostName || hostId || '控制端'
    const cmdLabel = tc.command || tc.summary || tc.toolName
    if (hostId) pipActiveHostId.value = hostId
    if (hostName) pipActiveHostName.value = hostName
    if (tc.status === 'running') {
      pipActiveCommand.value = cmdLabel
      pipActiveToolCallId.value = tc.id
    }
    // If this tool call hasn't been written into the PiP buffer yet (e.g. historical record), replay it
    if (tc.id && !pipEmittedToolIds.has(tc.id)) {
      pushPipChunk({
        sessionId: options.sessionId ?? activeSessionId.value,
        toolCallId: tc.id,
        hostId: hostId || '',
        hostName,
        stream: 'banner',
        command: cmdLabel,
        toolName: tc.toolName,
        chunk: `\r\n\x1b[1;36m$ [${hostName}] ${cmdLabel}\x1b[0m\r\n`,
      })
      const bodyStream =
        tc.status === 'error' || tc.status === 'blocked' || tc.status === 'rejected'
          ? 'stderr'
          : 'stdout'
      if (tc.output) {
        pushPipChunk({
          sessionId: options.sessionId ?? activeSessionId.value,
          toolCallId: tc.id,
          hostId: hostId || '',
          hostName,
          stream: bodyStream,
          chunk: formatChunkForTerminal(tc.output, bodyStream),
        })
      }
      if (tc.status !== 'running') {
        const dur = typeof tc.durationMs === 'number' ? ` (${tc.durationMs}ms)` : ''
        const prefix = tc.output && !tc.output.endsWith('\n') ? '\r\n' : ''
        const footer =
          tc.status === 'success'
            ? `${prefix}\x1b[32m✓ 完成${dur}\x1b[0m\r\n`
            : tc.status === 'rejected'
              ? `${prefix}\x1b[33m⊘ 已拒绝${dur}\x1b[0m\r\n`
              : tc.status === 'blocked'
                ? `${prefix}\x1b[31m✗ 已拦截${dur}\x1b[0m\r\n`
                : `${prefix}\x1b[31m✗ 执行失败${dur}\x1b[0m\r\n`
        pushPipChunk({
          sessionId: options.sessionId ?? activeSessionId.value,
          toolCallId: tc.id,
          hostId: hostId || '',
          hostName,
          stream: 'banner',
          chunk: footer,
        })
      }
    }
    return
  }

  if (options?.hostId) pipActiveHostId.value = options.hostId
  if (options?.hostName) pipActiveHostName.value = options.hostName
  if (options?.command) pipActiveCommand.value = options.command
}

function closePip(): void {
  pipOpen.value = false
  if (isResponding.value) {
    pipDismissedForCurrentRun = true
  }
}

function togglePip(): void {
  if (pipOpen.value) {
    closePip()
  } else {
    openPip()
  }
}

function togglePipMinimized(force?: boolean): void {
  pipMinimized.value = typeof force === 'boolean' ? force : !pipMinimized.value
}

function clearPipLogs(): void {
  pipChunks.value = []
  pipEmittedToolIds.clear()
}

/* ============================================================================
 * Drawer & Dock Mode Controls
 * ========================================================================== */

let lastSideDockMode: 'drawer' | 'docked' =
  dockMode.value === 'docked' ? 'docked' : 'drawer'

function setDockMode(mode: ClaudeDockMode): void {
  if (mode === 'drawer' || mode === 'docked') {
    lastSideDockMode = mode
  }
  dockMode.value = mode
  writeStorage(DOCK_MODE_STORAGE_KEY, mode)
}

function toggleDockMode(): void {
  setDockMode(dockMode.value === 'docked' ? 'drawer' : 'docked')
}

function toggleFloatingMode(): void {
  if (dockMode.value === 'floating') {
    setDockMode(lastSideDockMode)
  } else {
    lastSideDockMode = dockMode.value === 'docked' ? 'docked' : 'drawer'
    setDockMode('floating')
  }
}

function openDrawer(): void {
  isOpen.value = true
  void bootstrap()
}

function closeDrawer(): void {
  isOpen.value = false
}

function toggleDrawer(): void {
  isOpen.value = !isOpen.value
  if (isOpen.value) {
    void bootstrap()
  }
}

function openSettingsSheet(): void {
  settingsSheetOpen.value = true
  if (!config.value && !loadingConfig.value) {
    void loadConfig(true)
  }
}

function closeSettingsSheet(): void {
  settingsSheetOpen.value = false
}

/* ============================================================================
 * Config & Per-Host Policy Operations
 * ========================================================================== */

async function loadConfig(silent = false): Promise<ClaudeConfigDTO | null> {
  if (!silent) loadingConfig.value = true
  configError.value = null
  try {
    const dto = await claudeApi.getConfig()
    config.value = dto
    if (dto.hasApiKey && fetchedModels.value.length === 0 && !fetchingModels.value) {
      void fetchAvailableModels()
    }
    return dto
  } catch (err) {
    const msg = err instanceof Error ? err.message : '加载 Claude 配置失败'
    configError.value = msg
    return null
  } finally {
    if (!silent) loadingConfig.value = false
  }
}

async function saveConfig(payload: UpdateClaudeConfigRequest): Promise<ClaudeConfigDTO> {
  const prevApiFormat = config.value?.apiFormat
  const prevBaseUrl = config.value?.baseUrl
  const dto = await claudeApi.updateConfig(payload)
  config.value = dto
  configError.value = null
  if (
    (prevApiFormat && prevApiFormat !== dto.apiFormat) ||
    (prevBaseUrl && prevBaseUrl !== dto.baseUrl)
  ) {
    fetchedModels.value = []
    fetchModelsError.value = null
  }
  return dto
}

async function toggleGlobalWriteKillSwitch(next?: boolean): Promise<boolean> {
  if (togglingKillSwitch.value) return false
  togglingKillSwitch.value = true
  try {
    if (!config.value) {
      await loadConfig(true)
    }
    const target =
      typeof next === 'boolean' ? next : !Boolean(config.value?.globalWriteKillSwitch)
    // Only send globalWriteKillSwitch so backend preserves all existing settings & encrypted API key
    const dto = await claudeApi.updateConfig({ globalWriteKillSwitch: target })
    config.value = dto
    configError.value = null
    const ops = useOpsStore()
    ops.setFeedback(
      dto.globalWriteKillSwitch ? 'warn' : 'success',
      dto.globalWriteKillSwitch
        ? '已开启全局 AI 写权限急停：当前仅允许只读排查，所有写操作与临时调试已立即阻断。'
        : '已恢复全局 AI 写权限：各主机恢复按自身权限策略运行。',
    )
    void ops.refreshAuditLogs()
    return true
  } catch (err) {
    const msg = err instanceof Error ? err.message : '切换全局 AI 写权限急停开关失败'
    configError.value = msg
    useOpsStore().setFeedback('error', `切换写权限急停失败：${msg}`)
    return false
  } finally {
    togglingKillSwitch.value = false
  }
}

async function testConfig(payload?: TestClaudeConfigRequest): Promise<TestClaudeConfigResponse> {
  return claudeApi.testConfig(payload)
}

async function fetchAvailableModels(
  override?: ClaudeListModelsRequest,
): Promise<ClaudeListModelsResponse> {
  fetchingModels.value = true
  fetchModelsError.value = null
  try {
    const res = await claudeApi.listModels(override)
    if (res.ok) {
      fetchedModels.value = res.models
      if (res.models.length === 0) {
        fetchModelsError.value = res.message || '接口连通成功，但未返回任何模型。'
      }
    } else {
      fetchModelsError.value = res.message || '拉取模型列表失败'
    }
    return res
  } catch (err) {
    const msg = err instanceof Error ? err.message : '拉取模型列表失败'
    fetchModelsError.value = msg
    return { ok: false, models: [], message: msg }
  } finally {
    fetchingModels.value = false
  }
}

function upsertPolicyLocal(dto: ClaudeHostPolicyDTO): void {
  policyByHostId.value = {
    ...policyByHostId.value,
    [dto.hostId]: dto,
  }
  const idx = policies.value.findIndex((p) => p.hostId === dto.hostId)
  if (idx === -1) {
    policies.value = [...policies.value, dto]
  } else {
    const next = [...policies.value]
    next[idx] = dto
    policies.value = next
  }
}

async function loadPolicies(): Promise<ClaudeHostPolicyDTO[]> {
  loadingPolicies.value = true
  try {
    const items = await claudeApi.listPolicies()
    policies.value = items
    const nextMap: Record<string, ClaudeHostPolicyDTO> = { ...policyByHostId.value }
    for (const item of items) {
      nextMap[item.hostId] = item
    }
    policyByHostId.value = nextMap
    return items
  } finally {
    loadingPolicies.value = false
  }
}

async function loadHostPolicy(hostId: string): Promise<ClaudeHostPolicyDTO> {
  const dto = await claudeApi.getHostPolicy(hostId)
  upsertPolicyLocal(dto)
  return dto
}

async function saveHostPolicy(
  hostId: string,
  payload: UpdateClaudeHostPolicyRequest,
): Promise<ClaudeHostPolicyDTO> {
  const dto = await claudeApi.updateHostPolicy(hostId, payload)
  upsertPolicyLocal(dto)
  return dto
}

async function toggleHostDebugShell(
  hostId: string,
  enabled: boolean,
  ttlMinutes?: number,
): Promise<ClaudeHostPolicyDTO> {
  const dto = await claudeApi.toggleDebugShell(hostId, { enabled, ttlMinutes })
  upsertPolicyLocal(dto)
  return dto
}

/* ============================================================================
 * Sessions & History Operations
 * ========================================================================== */

function upsertSessionSummaryLocal(summary: ClaudeSessionSummaryDTO): void {
  const idx = sessions.value.findIndex((s) => s.id === summary.id)
  if (idx === -1) {
    sessions.value = [summary, ...sessions.value]
  } else {
    const next = [...sessions.value]
    next[idx] = summary
    sessions.value = next
  }
}

function setSessionDetailLocal(detail: ClaudeSessionDetailDTO): void {
  sessionDetails.value = {
    ...sessionDetails.value,
    [detail.id]: detail,
  }
  upsertSessionSummaryLocal({
    id: detail.id,
    title: detail.title,
    scopeType: detail.scopeType,
    scopeTargetId: detail.scopeTargetId,
    scopeLabel: detail.scopeLabel,
    scopeSublabel: detail.scopeSublabel,
    scopeRoutePath: detail.scopeRoutePath,
    model: detail.model,
    thinkingEffort: detail.thinkingEffort,
    cliSessionId: detail.cliSessionId,
    lastContextTokens: detail.lastContextTokens,
    messageCount: detail.messageCount,
    toolCallCount: detail.toolCallCount,
    totalInputTokens: detail.totalInputTokens,
    totalOutputTokens: detail.totalOutputTokens,
    createdAt: detail.createdAt,
    updatedAt: detail.updatedAt,
  })
}

function formatCompactTokens(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return '0'
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`
  return String(Math.round(n))
}

function buildCompactNotice(
  preTokens: number,
  postTokens: number,
  trigger?: 'auto' | 'manual',
): string {
  const prefix = trigger === 'auto' ? '已自动压缩上下文' : '已压缩上下文'
  if (preTokens > 0 && postTokens > 0) {
    return `${prefix}：${formatCompactTokens(preTokens)} → ${formatCompactTokens(postTokens)} tokens`
  }
  if (postTokens > 0) {
    return `${prefix}：当前 ${formatCompactTokens(postTokens)} tokens`
  }
  return `${prefix}完成`
}

function dismissCompactNotice(): void {
  compactNotice.value = null
}

function setActiveSessionId(id: string): void {
  activeSessionId.value = id
  writeStorage(ACTIVE_SESSION_STORAGE_KEY, id)
}

async function refreshSessions(params?: {
  scopeType?: string
  hostId?: string
  q?: string
  limit?: number
}): Promise<ClaudeSessionSummaryDTO[]> {
  loadingSessions.value = true
  sessionError.value = null
  try {
    const items = await claudeApi.listSessions(params)
    // Only overwrite full list when no narrow filter is passed
    if (!params?.scopeType && !params?.hostId && !params?.q) {
      sessions.value = items
    }
    return items
  } catch (err) {
    sessionError.value = err instanceof Error ? err.message : '加载会话列表失败'
    return sessions.value
  } finally {
    loadingSessions.value = false
  }
}

async function loadSessionDetail(sessionId: string, silent = false): Promise<ClaudeSessionDetailDTO | undefined> {
  if (!sessionId) return undefined
  if (!silent) loadingActiveSession.value = true
  try {
    const detail = await claudeApi.getSession(sessionId)
    setSessionDetailLocal(detail)
    return detail
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) {
      sessions.value = sessions.value.filter((s) => s.id !== sessionId)
      const nextMap = { ...sessionDetails.value }
      delete nextMap[sessionId]
      sessionDetails.value = nextMap
      if (activeSessionId.value === sessionId) {
        const fallback = sortedSessions.value[0]?.id ?? ''
        setActiveSessionId(fallback)
        if (fallback) {
          void loadSessionDetail(fallback, true)
        }
      }
    }
    return undefined
  } finally {
    if (!silent) loadingActiveSession.value = false
  }
}

async function bootstrap(): Promise<void> {
  if (hasBootstrapped.value) {
    // Refresh config silently if not loaded yet
    if (!config.value && !loadingConfig.value) {
      void loadConfig(true)
    }
    return
  }
  if (bootstrapPromise) return bootstrapPromise

  bootstrapPromise = (async () => {
    await Promise.allSettled([loadConfig(false), refreshSessions(), loadPolicies()])
    hasBootstrapped.value = true

    // Restore last active session or pick the latest one
    const savedId = activeSessionId.value
    const validSaved = savedId && sessions.value.some((s) => s.id === savedId)
    const targetId = validSaved ? savedId : (sortedSessions.value[0]?.id ?? '')
    if (targetId) {
      setActiveSessionId(targetId)
      if (!sessionDetails.value[targetId]) {
        await loadSessionDetail(targetId, false)
      }
    }
  })().finally(() => {
    bootstrapPromise = null
  })

  return bootstrapPromise
}

async function createSession(
  scope: ChatScope,
  initialTitle?: string,
  options?: { model?: string; thinkingEffort?: ClaudeThinkingEffort },
): Promise<ClaudeSessionView | undefined> {
  pendingScope.value = { ...scope }
  sessionError.value = null
  try {
    const created = await claudeApi.createSession({
      title: initialTitle?.trim() || undefined,
      scopeType: scope.type,
      scopeTargetId: scope.targetId,
      scopeLabel: scope.label,
      scopeSublabel: scope.sublabel,
      scopeRoutePath: scope.routePath ?? '/',
      model: options?.model || draftModel.value || config.value?.defaultModel || undefined,
      thinkingEffort:
        options?.thinkingEffort ||
        draftThinkingEffort.value ||
        config.value?.thinkingEffort ||
        undefined,
    })
    setSessionDetailLocal(created)
    setActiveSessionId(created.id)
    pendingScope.value = null
    draftModel.value = ''
    draftThinkingEffort.value = ''
    compactNotice.value = null
    return toSessionView(created)
  } catch (err) {
    const msg = err instanceof Error ? err.message : '创建排查会话失败'
    sessionError.value = msg
    useOpsStore().setFeedback('error', `创建 Claude 会话失败：${msg}`)
    return undefined
  }
}

async function selectSession(sessionId: string): Promise<ClaudeSessionView | undefined> {
  if (!sessionId) return undefined
  pendingScope.value = null
  draftModel.value = ''
  draftThinkingEffort.value = ''
  compactNotice.value = null
  setActiveSessionId(sessionId)
  const detail = await loadSessionDetail(sessionId, Boolean(sessionDetails.value[sessionId]))
  return detail ? toSessionView(detail) : activeSession.value
}

async function openWithScope(
  scope: ChatScope,
  options?: { forceNew?: boolean },
): Promise<ClaudeSessionView | undefined> {
  isOpen.value = true
  pendingScope.value = { ...scope }
  await bootstrap()

  if (!options?.forceNew) {
    const existing = sortedSessions.value.find(
      (s) => s.scopeType === scope.type && (s.scopeTargetId ?? '') === (scope.targetId ?? ''),
    )
    if (existing) {
      return selectSession(existing.id)
    }
  }
  return createSession(scope)
}

async function renameSession(sessionId: string, title: string): Promise<boolean> {
  const trimmed = title.trim()
  if (!trimmed) return false
  try {
    const updated = await claudeApi.updateSession(sessionId, { title: trimmed })
    upsertSessionSummaryLocal(updated)
    const detail = sessionDetails.value[sessionId]
    if (detail) {
      sessionDetails.value = {
        ...sessionDetails.value,
        [sessionId]: { ...detail, title: updated.title, updatedAt: updated.updatedAt },
      }
    }
    return true
  } catch (err) {
    const msg = err instanceof Error ? err.message : '重命名会话失败'
    useOpsStore().setFeedback('error', msg)
    return false
  }
}

async function updateSessionSettings(
  sessionId: string,
  payload: { model?: string; thinkingEffort?: ClaudeThinkingEffort },
): Promise<boolean> {
  const prevSummary = sessions.value.find((s) => s.id === sessionId)
  const prevDetail = sessionDetails.value[sessionId]
  // Optimistically update local session so UI reflects the selection immediately without local drift
  if (prevSummary) {
    upsertSessionSummaryLocal({
      ...prevSummary,
      model: payload.model ?? prevSummary.model,
      thinkingEffort: payload.thinkingEffort ?? prevSummary.thinkingEffort,
    })
  }
  if (prevDetail) {
    sessionDetails.value = {
      ...sessionDetails.value,
      [sessionId]: {
        ...prevDetail,
        model: payload.model ?? prevDetail.model,
        thinkingEffort: payload.thinkingEffort ?? prevDetail.thinkingEffort,
      },
    }
  }
  try {
    const updated = await claudeApi.updateSession(sessionId, payload)
    upsertSessionSummaryLocal(updated)
    const detail = sessionDetails.value[sessionId]
    if (detail) {
      sessionDetails.value = {
        ...sessionDetails.value,
        [sessionId]: {
          ...detail,
          model: updated.model,
          thinkingEffort: updated.thinkingEffort,
          updatedAt: updated.updatedAt,
        },
      }
    }
    return true
  } catch (err) {
    if (prevSummary) upsertSessionSummaryLocal(prevSummary)
    if (prevDetail) {
      sessionDetails.value = {
        ...sessionDetails.value,
        [sessionId]: prevDetail,
      }
    }
    const msg = err instanceof Error ? err.message : '更新会话模型参数失败'
    useOpsStore().setFeedback('error', msg)
    return false
  }
}

function setActiveModel(nextModel: string): void {
  const trimmed = nextModel.trim()
  if (!trimmed) return
  if (activeSession.value?.id) {
    draftModel.value = ''
    void updateSessionSettings(activeSession.value.id, { model: trimmed })
  } else {
    draftModel.value = trimmed
  }
}

function setActiveThinkingEffort(nextEffort: ClaudeThinkingEffort): void {
  if (activeSession.value?.id) {
    draftThinkingEffort.value = ''
    void updateSessionSettings(activeSession.value.id, { thinkingEffort: nextEffort })
  } else {
    draftThinkingEffort.value = nextEffort
  }
}

async function deleteSession(sessionId: string): Promise<void> {
  try {
    await claudeApi.deleteSession(sessionId)
    sessions.value = sessions.value.filter((s) => s.id !== sessionId)
    const nextMap = { ...sessionDetails.value }
    delete nextMap[sessionId]
    sessionDetails.value = nextMap
    if (activeSessionId.value === sessionId) {
      const nextId = sortedSessions.value[0]?.id ?? ''
      setActiveSessionId(nextId)
      if (nextId) {
        void loadSessionDetail(nextId, false)
      }
    }
  } catch (err) {
    const msg = err instanceof Error ? err.message : '删除会话失败'
    useOpsStore().setFeedback('error', `删除会话失败：${msg}`)
  }
}

async function cleanupSessions(
  payload: Omit<CleanupClaudeSessionsRequest, 'viaConfirmation'>,
): Promise<CleanupClaudeSessionsResponse | null> {
  try {
    const res = await claudeApi.cleanupSessions({
      ...payload,
      viaConfirmation: true,
    })
    await refreshSessions()
    // Prune local detail cache for deleted sessions
    const liveIds = new Set(sessions.value.map((s) => s.id))
    const nextDetails: Record<string, ClaudeSessionDetailDTO> = {}
    for (const [id, detail] of Object.entries(sessionDetails.value)) {
      if (liveIds.has(id)) nextDetails[id] = detail
    }
    sessionDetails.value = nextDetails
    if (activeSessionId.value && !liveIds.has(activeSessionId.value)) {
      const nextId = sortedSessions.value[0]?.id ?? ''
      setActiveSessionId(nextId)
      if (nextId) void loadSessionDetail(nextId, false)
    }
    useOpsStore().setFeedback(
      'success',
      `已清理 ${res.deletedCount} 条历史会话（系统运维审计日志已完整保留）。`,
    )
    return res
  } catch (err) {
    const msg = err instanceof Error ? err.message : '批量清理历史会话失败'
    useOpsStore().setFeedback('error', `清理历史会话失败：${msg}`)
    return null
  }
}

/* ============================================================================
 * Live SSE Streaming Execution, Interrupt & Diff Approval
 * ========================================================================== */

function mutateSessionDetail(
  sessionId: string,
  mutator: (detail: ClaudeSessionDetailDTO) => ClaudeSessionDetailDTO,
): void {
  const existing = sessionDetails.value[sessionId]
  if (!existing) return
  sessionDetails.value = {
    ...sessionDetails.value,
    [sessionId]: mutator(existing),
  }
}

async function sendMessage(
  rawContent: string,
  options?: {
    model?: string
    thinkingEffort?: ClaudeThinkingEffort
    contextHint?: string
  },
): Promise<ClaudeMessageDTO | undefined> {
  const content = rawContent.trim()
  if (!content) return undefined
  if (isResponding.value) {
    useOpsStore().setFeedback('warn', 'Claude 正在响应当前任务，请先中断或等待完成。')
    return undefined
  }

  await bootstrap()

  let targetSessionId = activeSessionId.value
  if (!targetSessionId || !sessionDetails.value[targetSessionId]) {
    if (targetSessionId && sessions.value.some((s) => s.id === targetSessionId)) {
      await loadSessionDetail(targetSessionId, false)
    }
  }
  if (!targetSessionId || !sessionDetails.value[targetSessionId]) {
    const created = await createSession(pendingScope.value ?? activeScope.value, undefined, {
      model: options?.model,
      thinkingEffort: options?.thinkingEffort,
    })
    if (!created) return undefined
    targetSessionId = created.id
  }

  const currentDetail = sessionDetails.value[targetSessionId]
  if (!currentDetail) return undefined

  const requestModel =
    options?.model || currentDetail.model || config.value?.defaultModel || undefined
  const requestThinking =
    options?.thinkingEffort ||
    currentDetail.thinkingEffort ||
    config.value?.thinkingEffort ||
    undefined

  const ts = nowIso()
  let userMsgId = uid('tmp-user')
  let assistantMsgId = uid('tmp-asst')

  const optimisticUser: ClaudeMessageDTO = {
    id: userMsgId,
    sessionId: targetSessionId,
    role: 'user',
    content,
    toolCalls: [],
    status: 'done',
    createdAt: ts,
  }

  const optimisticAssistant: ClaudeMessageDTO = {
    id: assistantMsgId,
    sessionId: targetSessionId,
    role: 'assistant',
    content: '',
    thinkingText: '',
    toolCalls: [],
    status: 'streaming',
    model: requestModel,
    thinkingEffort: requestThinking ?? '',
    createdAt: ts,
    streamPhase: 'connecting',
    streamPhaseStartedAt: Date.now(),
  }

  mutateSessionDetail(targetSessionId, (detail) => ({
    ...detail,
    messages: [...detail.messages, optimisticUser, optimisticAssistant],
    messageCount: detail.messageCount + 2,
    updatedAt: ts,
  }))

  isResponding.value = true
  streamingSessionId.value = targetSessionId
  cancelRequestedForRun = false
  pipDismissedForCurrentRun = false
  activeAbortController = new AbortController()

  let finalAssistantMessage: ClaudeMessageDTO | undefined
  let anyWriteExecuted = false
  const touchedWriteHostIds = new Set<string>()

  const updateAssistant = (updater: (msg: ClaudeMessageDTO) => ClaudeMessageDTO) => {
    mutateSessionDetail(targetSessionId, (detail) => ({
      ...detail,
      messages: detail.messages.map((m) => (m.id === assistantMsgId ? updater(m) : m)),
    }))
  }

  // Smooth 60fps adaptive streaming buffer: coalesces multi-delta network bursts
  // into fluid per-frame updates instead of synchronous Vue re-render spikes.
  let pendingThinking = ''
  let pendingText = ''
  let streamDrainHandle: number | ReturnType<typeof setTimeout> | null = null
  let streamDrainUsesRaf = false

  const cancelStreamDrain = () => {
    if (streamDrainHandle === null) return
    if (streamDrainUsesRaf && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(streamDrainHandle as number)
    } else {
      clearTimeout(streamDrainHandle as ReturnType<typeof setTimeout>)
    }
    streamDrainHandle = null
  }

  const takeSmoothSlice = (buf: string, flushAll: boolean): [string, string] => {
    if (flushAll || buf.length <= 24) return [buf, '']
    let step = Math.max(18, Math.ceil(buf.length / 4))
    if (step < buf.length) {
      const code = buf.charCodeAt(step - 1)
      // Avoid splitting a UTF-16 surrogate pair (e.g. emoji) across frames.
      if (code >= 0xd800 && code <= 0xdbff) {
        step += 1
      }
    }
    return [buf.slice(0, step), buf.slice(step)]
  }

  const drainStreamBuffers = (flushAll: boolean) => {
    if (!pendingThinking && !pendingText) return

    let thinkChunk = ''
    let textChunk = ''
    if (flushAll) {
      thinkChunk = pendingThinking
      textChunk = pendingText
      pendingThinking = ''
      pendingText = ''
    } else if (pendingThinking) {
      ;[thinkChunk, pendingThinking] = takeSmoothSlice(pendingThinking, false)
    } else if (pendingText) {
      ;[textChunk, pendingText] = takeSmoothSlice(pendingText, false)
    }

    if (thinkChunk || textChunk) {
      updateAssistant((m) => {
        const nextPhase: ClaudeMessageDTO['streamPhase'] = textChunk ? 'answering' : 'thinking'
        return {
          ...m,
          thinkingText: thinkChunk ? (m.thinkingText ?? '') + thinkChunk : m.thinkingText,
          content: textChunk ? m.content + textChunk : m.content,
          streamPhase: nextPhase,
          streamPhaseStartedAt:
            m.streamPhase === nextPhase ? (m.streamPhaseStartedAt ?? Date.now()) : Date.now(),
        }
      })
    }

    if (!flushAll && (pendingThinking || pendingText)) {
      scheduleStreamDrain()
    }
  }

  const scheduleStreamDrain = () => {
    if (streamDrainHandle !== null) return
    if (typeof requestAnimationFrame === 'function') {
      streamDrainUsesRaf = true
      streamDrainHandle = requestAnimationFrame(() => {
        streamDrainHandle = null
        drainStreamBuffers(false)
      })
    } else {
      streamDrainUsesRaf = false
      streamDrainHandle = setTimeout(() => {
        streamDrainHandle = null
        drainStreamBuffers(false)
      }, 16)
    }
  }

  const flushStreamBuffersNow = () => {
    cancelStreamDrain()
    drainStreamBuffers(true)
  }

  const handleEvent = (ev: ClaudeSseEvent) => {
    switch (ev.type) {
      case 'session_meta': {
        const prevUserId = userMsgId
        const prevAsstId = assistantMsgId
        if (ev.data.userMessageId) userMsgId = ev.data.userMessageId
        if (ev.data.assistantMessageId) assistantMsgId = ev.data.assistantMessageId
        mutateSessionDetail(targetSessionId, (detail) => ({
          ...detail,
          model: ev.data.model || detail.model,
          thinkingEffort:
            ev.data.thinkingEffort === 'off' ||
            ev.data.thinkingEffort === 'low' ||
            ev.data.thinkingEffort === 'medium' ||
            ev.data.thinkingEffort === 'high' ||
            ev.data.thinkingEffort === 'max'
              ? ev.data.thinkingEffort
              : detail.thinkingEffort,
          messages: detail.messages.map((m) => {
            if (m.id === prevUserId) return { ...m, id: userMsgId }
            if (m.id === prevAsstId) {
              return {
                ...m,
                id: assistantMsgId,
                model: ev.data.model || m.model,
                thinkingEffort: ev.data.thinkingEffort || m.thinkingEffort,
              }
            }
            return m
          }),
        }))
        break
      }

      case 'thinking_delta': {
        if (!ev.data.delta) break
        if (pendingText) {
          flushStreamBuffersNow()
        }
        pendingThinking += ev.data.delta
        scheduleStreamDrain()
        break
      }

      case 'text_delta': {
        if (!ev.data.delta) break
        pendingText += ev.data.delta
        scheduleStreamDrain()
        break
      }

      case 'tool_start': {
        flushStreamBuffersNow()
        updateAssistant((m) => {
          const resolvedOffset =
            typeof ev.data.textOffset === 'number' &&
            Number.isFinite(ev.data.textOffset) &&
            ev.data.textOffset >= 0
              ? Math.floor(ev.data.textOffset)
              : m.content.length
          const resolvedThinkingOffset =
            typeof ev.data.thinkingOffset === 'number' &&
            Number.isFinite(ev.data.thinkingOffset) &&
            ev.data.thinkingOffset >= 0
              ? Math.floor(ev.data.thinkingOffset)
              : (m.thinkingText ?? '').length
          const tc: ClaudeToolCallRecord = {
            id: ev.data.toolCallId,
            toolName: ev.data.toolName,
            category: ev.data.category,
            executionMode: ev.data.executionMode,
            command: ev.data.command || undefined,
            hostId: ev.data.hostId || undefined,
            hostName: ev.data.hostName || undefined,
            summary: ev.data.summary || ev.data.toolName,
            status: 'running',
            output: '',
            textOffset: resolvedOffset,
            thinkingOffset: resolvedThinkingOffset,
            startedAt: nowIso(),
          }
          const exists = m.toolCalls.some((item) => item.id === tc.id)
          return {
            ...m,
            streamPhase: 'tool',
            streamPhaseStartedAt:
              m.streamPhase === 'tool' ? (m.streamPhaseStartedAt ?? Date.now()) : Date.now(),
            toolCalls: exists
              ? m.toolCalls.map((item) =>
                  item.id === tc.id
                    ? {
                        ...item,
                        ...tc,
                        executionMode: tc.executionMode ?? item.executionMode,
                        textOffset: item.textOffset ?? tc.textOffset,
                        thinkingOffset: item.thinkingOffset ?? tc.thinkingOffset,
                      }
                    : item,
                )
              : [...m.toolCalls, tc],
          }
        })

        // Backend Single-Source-of-Truth: only executionMode === 'ssh' activates PiP
        if (ev.data.executionMode === 'ssh') {
          const hostId = ev.data.hostId ?? ''
          const hostName = ev.data.hostName || hostId || '控制端'
          const cmdText = ev.data.command || ev.data.summary || ev.data.toolName
          if (hostId) pipActiveHostId.value = hostId
          pipActiveHostName.value = hostName
          pipActiveCommand.value = cmdText
          pipActiveToolCallId.value = ev.data.toolCallId

          if (pipMode.value === 'auto' && !pipDismissedForCurrentRun) {
            pipOpen.value = true
          }
        }
        break
      }

      case 'tool_chunk': {
        const hostId = ev.data.hostId || pipActiveHostId.value || ''
        const hostName = ev.data.hostName || pipActiveHostName.value || hostId || '控制端'
        if (hostId) pipActiveHostId.value = hostId
        if (hostName) pipActiveHostName.value = hostName

        pushPipChunk({
          sessionId: targetSessionId,
          toolCallId: ev.data.toolCallId,
          hostId,
          hostName,
          stream: ev.data.stream,
          chunk: formatChunkForTerminal(ev.data.chunk, ev.data.stream),
        })

        if (pipMode.value === 'auto' && !pipDismissedForCurrentRun && !pipOpen.value) {
          pipOpen.value = true
        }

        // Keep bounded live preview inside tool card (body stdout/stderr only, never ANSI banners)
        if (ev.data.stream === 'stdout' || ev.data.stream === 'stderr') {
          updateAssistant((m) => ({
            ...m,
            toolCalls: m.toolCalls.map((tc) => {
              if (tc.id !== ev.data.toolCallId) return tc
              const combined = (tc.output ?? '') + ev.data.chunk
              return {
                ...tc,
                output:
                  combined.length > MAX_INLINE_STREAM_OUTPUT
                    ? combined.slice(combined.length - MAX_INLINE_STREAM_OUTPUT)
                    : combined,
              }
            }),
          }))
        }
        break
      }

      case 'approval_required': {
        const appr = ev.data.approval
        mutateSessionDetail(targetSessionId, (detail) => {
          const exists = detail.pendingApprovals.some((a) => a.id === appr.id)
          const nextApprovals = exists
            ? detail.pendingApprovals.map((a) => (a.id === appr.id ? appr : a))
            : [...detail.pendingApprovals, appr]
          return {
            ...detail,
            pendingApprovals: nextApprovals,
            messages: detail.messages.map((m) => {
              if (m.id !== assistantMsgId) return m
              return {
                ...m,
                toolCalls: m.toolCalls.map((tc) =>
                  tc.id === appr.toolCallId
                    ? {
                        ...tc,
                        status: 'pending_approval',
                        approvalId: appr.id,
                        diffBefore: appr.diffBefore ?? tc.diffBefore,
                        diffAfter: appr.diffAfter ?? tc.diffAfter,
                      }
                    : tc,
                ),
              }
            }),
          }
        })
        break
      }

      case 'approval_resolved': {
        const { approvalId, toolCallId, status } = ev.data
        mutateSessionDetail(targetSessionId, (detail) => ({
          ...detail,
          pendingApprovals: detail.pendingApprovals.map((a) =>
            a.id === approvalId ? { ...a, status, decidedAt: nowIso() } : a,
          ),
          messages: detail.messages.map((m) => {
            if (m.id !== assistantMsgId) return m
            return {
              ...m,
              toolCalls: m.toolCalls.map((tc) => {
                if (tc.id !== toolCallId) return tc
                return {
                  ...tc,
                  status:
                    status === 'approved'
                      ? 'running'
                      : status === 'rejected'
                        ? 'rejected'
                        : 'blocked',
                }
              }),
            }
          }),
        }))
        break
      }

      case 'tool_done': {
        flushStreamBuffersNow()
        const tc = ev.data.toolCall
        updateAssistant((m) => {
          const exists = m.toolCalls.some((item) => item.id === tc.id)
          const nextToolCalls = exists
            ? m.toolCalls.map((item) =>
                item.id === tc.id
                  ? {
                      ...tc,
                      executionMode: tc.executionMode ?? item.executionMode,
                      textOffset: tc.textOffset ?? item.textOffset,
                      thinkingOffset: tc.thinkingOffset ?? item.thinkingOffset,
                    }
                  : item,
              )
            : [...m.toolCalls, tc]
          const hasActiveTool = nextToolCalls.some(
            (item) => item.status === 'running' || item.status === 'pending_approval',
          )
          return {
            ...m,
            toolCalls: nextToolCalls,
            streamPhase: hasActiveTool ? 'tool' : 'analyzing',
            streamPhaseStartedAt: hasActiveTool
              ? (m.streamPhaseStartedAt ?? Date.now())
              : Date.now(),
          }
        })

        if (tc.category === 'write' || tc.category === 'debug') {
          anyWriteExecuted = true
          if (tc.hostId) touchedWriteHostIds.add(tc.hostId)
        }

        if (pipActiveToolCallId.value === tc.id) {
          pipActiveCommand.value = ''
          pipActiveToolCallId.value = ''
        }
        break
      }

      case 'context_compacted': {
        compactNotice.value = buildCompactNotice(
          ev.data.preTokens,
          ev.data.postTokens,
          ev.data.trigger,
        )
        if (ev.data.postTokens > 0) {
          mutateSessionDetail(targetSessionId, (detail) => ({
            ...detail,
            lastContextTokens: ev.data.postTokens,
          }))
          const existingSummary = sessions.value.find((s) => s.id === targetSessionId)
          if (existingSummary) {
            upsertSessionSummaryLocal({
              ...existingSummary,
              lastContextTokens: ev.data.postTokens,
            })
          }
        }
        break
      }

      case 'done': {
        flushStreamBuffersNow()
        finalAssistantMessage = ev.data.message
        mutateSessionDetail(targetSessionId, (detail) => ({
          ...detail,
          ...ev.data.session,
          messages: detail.messages.map((m) => (m.id === assistantMsgId ? ev.data.message : m)),
          pendingApprovals: detail.pendingApprovals.filter((a) => a.status === 'pending'),
        }))
        upsertSessionSummaryLocal(ev.data.session)
        pipActiveCommand.value = ''
        pipActiveToolCallId.value = ''
        break
      }

      case 'error': {
        flushStreamBuffersNow()
        updateAssistant((m) => ({
          ...m,
          status: 'error',
          errorMessage: ev.data.message || '执行过程中发生错误',
          streamPhase: undefined,
          streamPhaseStartedAt: undefined,
        }))
        pipActiveCommand.value = ''
        pipActiveToolCallId.value = ''
        break
      }
    }
  }

  try {
    await claudeApi.streamMessage(
      targetSessionId,
      {
        content,
        model: requestModel,
        thinkingEffort: requestThinking,
        contextHint: options?.contextHint,
      },
      handleEvent,
      activeAbortController.signal,
    )

    // Ensure message leaves streaming state if server closed stream cleanly without `done`
    updateAssistant((m) =>
      m.status === 'streaming'
        ? { ...m, status: cancelRequestedForRun ? 'cancelled' : 'done' }
        : m,
    )
  } catch (err) {
    const isAbort =
      cancelRequestedForRun ||
      (err instanceof DOMException && err.name === 'AbortError') ||
      (err instanceof Error && err.name === 'AbortError')

    if (isAbort) {
      updateAssistant((m) => ({
        ...m,
        status: 'cancelled',
        errorMessage: m.errorMessage || '已由管理员主动中断',
      }))
    } else {
      const errMsg = err instanceof Error ? err.message : '与 Claude 服务通信失败'
      updateAssistant((m) => ({
        ...m,
        status: 'error',
        errorMessage: errMsg,
      }))
    }
  } finally {
    flushStreamBuffersNow()
    activeAbortController = null
    isResponding.value = false
    streamingSessionId.value = null
    pipActiveCommand.value = ''
    pipActiveToolCallId.value = ''

    // Sync side effects quietly back into opsStore (audit logs + affected host details)
    if (anyWriteExecuted) {
      const ops = useOpsStore()
      void ops.refreshAuditLogs()
      for (const hid of touchedWriteHostIds) {
        void ops.fetchHostDetail(hid, { silent: true })
      }
    }
  }

  return finalAssistantMessage
}

async function compactActiveSession(): Promise<CompactClaudeSessionResponse | null> {
  const sid = activeSessionId.value
  const current = activeSession.value
  if (!sid || !current || compactingSession.value || isResponding.value) return null
  compactingSession.value = true
  compactNotice.value = null
  try {
    const res = await claudeApi.compactSession(sid)
    if (res.ok) {
      const notice = buildCompactNotice(res.preTokens, res.postTokens, 'manual')
      compactNotice.value = notice
      if (res.postTokens > 0) {
        mutateSessionDetail(sid, (detail) => ({
          ...detail,
          lastContextTokens: res.postTokens,
        }))
        const existingSummary = sessions.value.find((s) => s.id === sid)
        if (existingSummary) {
          upsertSessionSummaryLocal({
            ...existingSummary,
            lastContextTokens: res.postTokens,
          })
        }
      }
      await loadSessionDetail(sid, true)
      useOpsStore().setFeedback('success', notice)
    } else {
      const errMsg = res.message || '压缩会话上下文失败'
      useOpsStore().setFeedback('warn', errMsg)
    }
    return res
  } catch (err) {
    const msg = err instanceof Error ? err.message : '压缩会话上下文失败'
    useOpsStore().setFeedback('error', `压缩上下文失败：${msg}`)
    return null
  } finally {
    compactingSession.value = false
  }
}

async function cancelStreaming(): Promise<void> {
  const sid = streamingSessionId.value ?? activeSessionId.value
  cancelRequestedForRun = true
  if (sid) {
    // Fire server cancel first so backend kills active SSH / Anthropic request immediately
    void claudeApi.cancelSession(sid).catch(() => {
      // best-effort cancel
    })
  }
  if (activeAbortController) {
    try {
      activeAbortController.abort()
    } catch {
      // ignore
    }
  }
}

async function decideApproval(
  approvalId: string,
  decision: 'approve' | 'reject',
): Promise<boolean> {
  if (!approvalId || decidingApprovalIds.value[approvalId]) return false
  decidingApprovalIds.value = { ...decidingApprovalIds.value, [approvalId]: true }
  try {
    const res = await claudeApi.decideApproval(approvalId, decision)
    const updated = res.approval
    // Update approval status across any cached session containing it
    for (const [sid, detail] of Object.entries(sessionDetails.value)) {
      if (detail.pendingApprovals.some((a) => a.id === approvalId)) {
        mutateSessionDetail(sid, (d) => ({
          ...d,
          pendingApprovals: d.pendingApprovals.map((a) => (a.id === approvalId ? updated : a)),
          messages: d.messages.map((m) => ({
            ...m,
            toolCalls: m.toolCalls.map((tc) =>
              tc.approvalId === approvalId || tc.id === updated.toolCallId
                ? {
                    ...tc,
                    status: decision === 'approve' ? 'running' : 'rejected',
                  }
                : tc,
            ),
          })),
        }))
      }
    }
    return res.ok
  } catch (err) {
    const msg = err instanceof Error ? err.message : '提交审批决定失败'
    useOpsStore().setFeedback('error', `审批操作失败：${msg}`)
    return false
  } finally {
    const next = { ...decidingApprovalIds.value }
    delete next[approvalId]
    decidingApprovalIds.value = next
  }
}

async function askWithScope(
  scope: ChatScope,
  prompt: string,
  options?: {
    forceNew?: boolean
    contextHint?: string
    model?: string
    thinkingEffort?: ClaudeThinkingEffort
  },
): Promise<ClaudeMessageDTO | undefined> {
  isOpen.value = true
  if (isResponding.value) {
    useOpsStore().setFeedback('warn', 'Claude 正在处理当前任务，请先点击「中断」或等待完成后再发起新排查。')
    return undefined
  }
  const session = await openWithScope(scope, { forceNew: options?.forceNew })
  if (!session) return undefined
  return sendMessage(prompt, {
    model: options?.model,
    thinkingEffort: options?.thinkingEffort,
    contextHint: options?.contextHint,
  })
}

/* ============================================================================
 * Suggested Prompts
 * ========================================================================== */

function getSuggestedPrompts(scope?: ChatScope): string[] {
  const target = scope ?? activeScope.value
  if (target.type === 'host') {
    return [
      `全面巡检主机 ${target.label} 的负载、磁盘、异常容器与 systemd 服务`,
      `查看 ${target.label} 最近异常日志并给出根因定位与修复方案`,
      `检查 ${target.label} 的 Nginx 站点配置与监听端口健康状态`,
    ]
  }
  if (target.type === 'service') {
    return [
      `排查服务「${target.label}」各节点实例状态、容器日志与入口健康度`,
      `定位「${target.label}」当前存在的性能瓶颈或异常重启原因`,
      `检查「${target.label}」依赖端口与反向代理链路是否一致`,
    ]
  }
  if (target.type === 'domain') {
    return [
      `全链路排查 ${target.label} 的 DNS 解析、TLS 证书与后端 Nginx 站点`,
      `检查 ${target.label} 对应后端主机是否存在高负载或 5xx 异常`,
      `梳理 ${target.label} 当前的访问路径与单点风险`,
    ]
  }
  return [
    '汇总当前所有纳管主机的实时负载、探针状态与待处理异常',
    '排查当前存在磁盘高水位、容器异常或失败的 systemd 服务',
    '巡检所有对外域名入口的 TLS 有效期与 Nginx 后端连通性',
  ]
}

/* ============================================================================
 * Public Composable Store Export
 * ========================================================================== */

export function useClaudeStore() {
  return {
    // Core drawer, dock & settings sheet state
    isOpen,
    dockMode,
    setDockMode,
    toggleDockMode,
    toggleFloatingMode,
    openDrawer,
    closeDrawer,
    toggleDrawer,
    settingsSheetOpen,
    openSettingsSheet,
    closeSettingsSheet,

    // Config & Policies
    config,
    isConfigured,
    loadingConfig,
    configError,
    togglingKillSwitch,
    fetchedModels,
    fetchingModels,
    fetchModelsError,
    availableModels,
    draftModel,
    draftThinkingEffort,
    effectiveModel,
    effectiveThinkingEffort,
    setActiveModel,
    setActiveThinkingEffort,
    loadConfig,
    saveConfig,
    toggleGlobalWriteKillSwitch,
    testConfig,
    fetchAvailableModels,
    policies,
    loadingPolicies,
    policyByHostId,
    loadPolicies,
    loadHostPolicy,
    saveHostPolicy,
    toggleHostDebugShell,

    // Sessions & Active Chat
    sessions,
    sortedSessions,
    sessionDetails,
    activeSessionId,
    activeSession,
    activeScope,
    hasBootstrapped,
    loadingSessions,
    loadingActiveSession,
    sessionError,
    isResponding,
    streamingSessionId,
    compactingSession,
    compactNotice,
    pendingApprovals,
    pendingApprovalsCount,
    decidingApprovalIds,
    bootstrap,
    refreshSessions,
    loadSessionDetail,
    openWithScope,
    askWithScope,
    createSession,
    selectSession,
    renameSession,
    updateSessionSettings,
    deleteSession,
    cleanupSessions,
    compactActiveSession,
    dismissCompactNotice,
    sendMessage,
    cancelStreaming,
    decideApproval,
    getSuggestedPrompts,

    // Live Terminal PiP state & subscription
    pipOpen,
    pipMode,
    pipMinimized,
    pipActiveHostId,
    pipActiveHostName,
    pipActiveCommand,
    pipActiveToolCallId,
    pipLogSeq,
    pipChunks,
    onPipChunk,
    openPip,
    closePip,
    togglePip,
    setPipMode,
    togglePipMinimized,
    clearPipLogs,
  }
}
