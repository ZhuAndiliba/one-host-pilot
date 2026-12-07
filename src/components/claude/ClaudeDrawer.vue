<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch, type CSSProperties } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowUpRight,
  Ban,
  Brain,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Clock,
  Columns2,
  Compass,
  Copy,
  Database,
  Globe,
  GripHorizontal,
  History,
  Layers,
  LayoutGrid,
  Loader2,
  Lock,
  Maximize2,
  MessageSquarePlus,
  Minimize2,
  PanelRight,
  Pause,
  Pencil,
  PictureInPicture2,
  RefreshCw,
  Search,
  SendHorizontal,
  Server,
  Settings2,
  ShieldAlert,
  ShieldBan,
  ShieldCheck,
  Sparkles,
  Terminal,
  Trash2,
  Wrench,
  X,
  XCircle,
} from 'lucide-vue-next'
import { InkBadge, InkDivider } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import ThinkingEffortSlider from '@/components/claude/ThinkingEffortSlider.vue'
import { claudeApi } from '@/lib/claudeApi'
import { computeLineDiff, type LineDiffResult } from '@/lib/lineDiff'
import { registerOverlayEscape } from '@/lib/overlayStack'
import { scopeFromSession, useClaudeStore, useViewportXl } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { useThemeStore } from '@/stores/theme'
import type { ChatScope, ChatScopeType } from '@/types/domain'
import {
  CLAUDE_PERMISSION_TIERS,
  CLAUDE_THINKING_OPTIONS,
  type ClaudeApprovalDTO,
  type ClaudeCleanupMode,
  type ClaudeMessageDTO,
  type ClaudeOpenWebSshTarget,
  type ClaudePermissionsSummaryDTO,
  type ClaudeSessionSummaryDTO,
  type ClaudeThinkingEffort,
  type ClaudeToolCallRecord,
} from '@/types/claude'

const route = useRoute()
const router = useRouter()
const claudeStore = useClaudeStore()
const opsStore = useOpsStore()
const { isLooseleaf } = useThemeStore()

const showHistory = ref(false)
const historyFilter = ref<'all' | 'host'>('all')
const historyQuery = ref('')
const editingSessionId = ref<string | null>(null)
const editingTitleDraft = ref('')

// Inline cleanup confirmation state
const pendingCleanup = ref<{
  mode: ClaudeCleanupMode
  olderThanDays?: number
  hostId?: string
  label: string
} | null>(null)
const cleaningUp = ref(false)

// Chat composer state
const draft = ref('')
const messagesEl = ref<HTMLElement | null>(null)
const showThinkingPopover = ref(false)

// Per-message thinking collapse & per-tool output collapse state
const thinkingExpandedMap = ref<Record<string, boolean>>({})
const toolExpandedMap = ref<Record<string, boolean>>({})
const copiedCodeKey = ref<string | null>(null)
let copiedCodeTimer: ReturnType<typeof setTimeout> | null = null

// Compact permissions overview pill state (refreshed lazily when drawer opens)
const permissionsSummary = ref<ClaudePermissionsSummaryDTO | null>(null)
const loadingPermissionsSummary = ref(false)

async function refreshPermissionsSummary() {
  if (loadingPermissionsSummary.value) return
  loadingPermissionsSummary.value = true
  try {
    const data = await claudeApi.getPermissions()
    permissionsSummary.value = data.summary
  } catch {
    // Non-blocking: drawer remains usable even if permissions endpoint is unavailable
  } finally {
    loadingPermissionsSummary.value = false
  }
}

function handleOpenPermissionsCenter() {
  void router.push({
    path: '/plugins',
    query: { tab: 'settings', section: 'ai' },
  })
  if (!isDockedLayout.value && !isFloatingLayout.value) {
    claudeStore.closeDrawer()
  }
}

// Responsive check for docked side-by-side layout (xl >= 1280px, shared listener)
const isXlViewport = useViewportXl()

const isDockedLayout = computed<boolean>(
  () => claudeStore.dockMode.value === 'docked' && isXlViewport.value,
)

const isFloatingLayout = computed<boolean>(
  () => claudeStore.dockMode.value === 'floating',
)

// Floating window geometry, drag & resize state (persisted in localStorage)
const FLOAT_RECT_STORAGE_KEY = 'ohp_claude_float_rect'
const FLOAT_DEFAULT_W = 480
const FLOAT_DEFAULT_H = 660
const FLOAT_MIN_W = 360
const FLOAT_MAX_W = 900
const FLOAT_MIN_H = 380
const FLOAT_MINIMIZED_W = 300
const FLOAT_MINIMIZED_H = 54

function loadInitialFloatRect(): { left: number; top: number; width: number; height: number } | null {
  if (typeof window === 'undefined') return null
  try {
    const raw = window.localStorage.getItem(FLOAT_RECT_STORAGE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<{ left: number; top: number; width: number; height: number }>
    if (
      typeof parsed.left === 'number' &&
      typeof parsed.top === 'number' &&
      typeof parsed.width === 'number' &&
      typeof parsed.height === 'number' &&
      Number.isFinite(parsed.left) &&
      Number.isFinite(parsed.top) &&
      Number.isFinite(parsed.width) &&
      Number.isFinite(parsed.height)
    ) {
      return {
        left: parsed.left,
        top: parsed.top,
        width: Math.min(FLOAT_MAX_W, Math.max(FLOAT_MIN_W, parsed.width)),
        height: Math.max(FLOAT_MIN_H, parsed.height),
      }
    }
  } catch {
    // ignore malformed saved rect
  }
  return null
}

const initialFloatRect = loadInitialFloatRect()
const floatWidth = ref<number>(initialFloatRect?.width ?? FLOAT_DEFAULT_W)
const floatHeight = ref<number>(initialFloatRect?.height ?? FLOAT_DEFAULT_H)
const floatPos = ref<{ left: number; top: number } | null>(
  initialFloatRect ? { left: initialFloatRect.left, top: initialFloatRect.top } : null,
)
const floatingMinimized = ref<boolean>(false)
const isDraggingFloat = ref<boolean>(false)
const isResizingFloat = ref<boolean>(false)

let floatDragStartX = 0
let floatDragStartY = 0
let floatDragOriginLeft = 0
let floatDragOriginTop = 0
let floatResizeStartX = 0
let floatResizeStartY = 0
let floatResizeOriginW = FLOAT_DEFAULT_W
let floatResizeOriginH = FLOAT_DEFAULT_H

function clampFloatPosition(left: number, top: number, width: number, height: number) {
  if (typeof window === 'undefined') return { left, top }
  const margin = 8
  const effW = Math.min(width, Math.max(260, window.innerWidth - margin * 2))
  const effH = Math.min(height, Math.max(54, window.innerHeight - margin * 2))
  const maxLeft = Math.max(margin, window.innerWidth - effW - margin)
  const maxTop = Math.max(margin, window.innerHeight - effH - margin)
  return {
    left: Math.round(Math.min(Math.max(margin, left), maxLeft)),
    top: Math.round(Math.min(Math.max(margin, top), maxTop)),
  }
}

function saveFloatRect() {
  if (typeof window === 'undefined' || !floatPos.value) return
  try {
    window.localStorage.setItem(
      FLOAT_RECT_STORAGE_KEY,
      JSON.stringify({
        left: floatPos.value.left,
        top: floatPos.value.top,
        width: floatWidth.value,
        height: floatHeight.value,
      }),
    )
  } catch {
    // ignore storage quota errors
  }
}

function clampExistingFloatPos() {
  if (!floatPos.value) return
  const w = floatingMinimized.value ? FLOAT_MINIMIZED_W : floatWidth.value
  const h = floatingMinimized.value ? FLOAT_MINIMIZED_H : floatHeight.value
  floatPos.value = clampFloatPosition(floatPos.value.left, floatPos.value.top, w, h)
}

const floatingPanelStyle = computed<CSSProperties>(() => {
  if (!isFloatingLayout.value) return {}
  const width = floatingMinimized.value
    ? `min(${FLOAT_MINIMIZED_W}px, 92vw)`
    : `min(${floatWidth.value}px, 94vw)`
  const height = floatingMinimized.value
    ? 'auto'
    : `min(${floatHeight.value}px, 88vh)`
  if (floatPos.value) {
    return {
      left: `${floatPos.value.left}px`,
      top: `${floatPos.value.top}px`,
      width,
      height,
    }
  }
  return {
    right: '20px',
    bottom: '20px',
    width,
    height,
  }
})

function startFloatDrag(event: PointerEvent) {
  if (!isFloatingLayout.value) return
  const target = event.target as HTMLElement | null
  if (target?.closest('button, a, select, input')) return
  const panelEl = (event.currentTarget as HTMLElement)?.closest('[data-claude-panel]') as HTMLElement | null
  if (!panelEl) return

  event.preventDefault()
  const rect = panelEl.getBoundingClientRect()
  isDraggingFloat.value = true
  floatDragStartX = event.clientX
  floatDragStartY = event.clientY
  floatDragOriginLeft = rect.left
  floatDragOriginTop = rect.top
  floatPos.value = { left: Math.round(rect.left), top: Math.round(rect.top) }
}

function startFloatResize(event: PointerEvent) {
  if (!isFloatingLayout.value || floatingMinimized.value) return
  event.preventDefault()
  event.stopPropagation()
  const panelEl = (event.currentTarget as HTMLElement)?.closest('[data-claude-panel]') as HTMLElement | null
  if (panelEl && !floatPos.value) {
    const rect = panelEl.getBoundingClientRect()
    floatPos.value = { left: Math.round(rect.left), top: Math.round(rect.top) }
  }
  isResizingFloat.value = true
  floatResizeStartX = event.clientX
  floatResizeStartY = event.clientY
  floatResizeOriginW = floatWidth.value
  floatResizeOriginH = floatHeight.value
}

function handleFloatPointerMove(event: PointerEvent) {
  if (isDraggingFloat.value) {
    const dx = event.clientX - floatDragStartX
    const dy = event.clientY - floatDragStartY
    const w = floatingMinimized.value ? FLOAT_MINIMIZED_W : floatWidth.value
    const h = floatingMinimized.value ? FLOAT_MINIMIZED_H : floatHeight.value
    floatPos.value = clampFloatPosition(floatDragOriginLeft + dx, floatDragOriginTop + dy, w, h)
    return
  }
  if (isResizingFloat.value && typeof window !== 'undefined') {
    const dx = event.clientX - floatResizeStartX
    const dy = event.clientY - floatResizeStartY
    const maxH = Math.max(FLOAT_MIN_H, Math.round(window.innerHeight * 0.92))
    floatWidth.value = Math.min(FLOAT_MAX_W, Math.max(FLOAT_MIN_W, Math.round(floatResizeOriginW + dx)))
    floatHeight.value = Math.min(maxH, Math.max(FLOAT_MIN_H, Math.round(floatResizeOriginH + dy)))
    clampExistingFloatPos()
  }
}

function handleFloatPointerUp() {
  if (isDraggingFloat.value || isResizingFloat.value) {
    isDraggingFloat.value = false
    isResizingFloat.value = false
    saveFloatRect()
  }
}

function handleToggleFloating() {
  floatingMinimized.value = false
  claudeStore.toggleFloatingMode()
  if (claudeStore.dockMode.value === 'floating') {
    clampExistingFloatPos()
  }
}

function handleToggleFloatMinimized() {
  floatingMinimized.value = !floatingMinimized.value
  if (!floatingMinimized.value) {
    clampExistingFloatPos()
    void scrollToBottom()
  }
}

const SCOPE_TYPE_LABELS: Record<ChatScopeType, string> = {
  global: '全局',
  host: '主机',
  service: '服务',
  domain: '入口/域名',
}

/**
 * 推导当前浏览页面对应的上下文范围（仅用于“以当前页新建会话”与防串台比对，
 * 绝不被动改写任何已有会话的 scope）。
 */
const currentPageScope = computed<ChatScope>(() => {
  if (route.name === 'host-detail') {
    const hostId = String(route.params.hostId ?? '')
    const host = opsStore.serverById(hostId)
    return {
      type: 'host',
      targetId: hostId,
      label: host ? host.name : hostId,
      sublabel: host ? `${host.id} · ${host.region}` : '单机节点',
      routePath: route.fullPath,
    }
  }

  if (route.name === 'services') {
    const serviceId = typeof route.query.service === 'string' ? route.query.service : ''
    if (serviceId) {
      const svc = opsStore.serviceById(serviceId)
      if (svc) {
        const proj = opsStore.projectById(svc.projectId)
        return {
          type: 'service',
          targetId: svc.id,
          label: svc.name,
          sublabel: proj ? `${proj.name} · 服务` : '服务',
          routePath: route.fullPath,
        }
      }
    }
    return {
      type: 'global',
      label: '全局运维视角',
      sublabel: '全部服务器 · 服务 · 域名资产',
      routePath: route.fullPath,
    }
  }

  if (route.name === 'domains') {
    const endpointId = typeof route.query.endpoint === 'string' ? route.query.endpoint : ''
    if (endpointId) {
      const ep = opsStore.endpointById(endpointId)
      if (ep) {
        return {
          type: 'domain',
          targetId: ep.id,
          label: ep.fqdn,
          sublabel: '站点入口',
          routePath: route.fullPath,
        }
      }
    }
    const domainId = typeof route.query.domain === 'string' ? route.query.domain : ''
    if (domainId) {
      const dom = opsStore.registeredDomainById(domainId)
      if (dom) {
        return {
          type: 'domain',
          targetId: dom.id,
          label: dom.domain,
          sublabel: '域名',
          routePath: route.fullPath,
        }
      }
    }
    return {
      type: 'global',
      label: '全局运维视角',
      sublabel: '域名资产与全局视角',
      routePath: route.fullPath,
    }
  }

  return {
    type: 'global',
    label: '全局运维视角',
    sublabel: '全部服务器 · 服务 · 域名资产',
    routePath: '/',
  }
})

const activeSession = computed(() => claudeStore.activeSession.value)
const activeScope = computed(() => claudeStore.activeScope.value)
const showThinkingSetting = computed(() => claudeStore.config.value?.showThinking !== false)
const globalKillSwitchOn = computed(() => Boolean(claudeStore.config.value?.globalWriteKillSwitch))
const lastContextTokens = computed(() => activeSession.value?.lastContextTokens ?? 0)
const canCompactSession = computed(
  () =>
    claudeStore.config.value?.runtimeMode === 'claude-code' &&
    Boolean(activeSession.value?.cliSessionId),
)
const compactNotice = computed(() => claudeStore.compactNotice.value)

const currentHostIdForFilter = computed<string>(() => {
  if (currentPageScope.value.type === 'host' && currentPageScope.value.targetId) {
    return currentPageScope.value.targetId
  }
  if (activeScope.value.type === 'host' && activeScope.value.targetId) {
    return activeScope.value.targetId
  }
  return ''
})

const activeHostPolicy = computed(() => {
  if (activeScope.value.type !== 'host' || !activeScope.value.targetId) return null
  return claudeStore.policyByHostId.value[activeScope.value.targetId] ?? null
})

const activeHostTierMeta = computed(() => {
  if (!activeHostPolicy.value) return null
  return (
    CLAUDE_PERMISSION_TIERS.find((t) => t.value === activeHostPolicy.value?.permissionTier) ?? null
  )
})

const isScopeMismatched = computed(() => {
  if (!activeSession.value) return false
  const a = activeScope.value
  const cur = currentPageScope.value
  return a.type !== cur.type || (a.targetId ?? '') !== (cur.targetId ?? '')
})

const filteredSessions = computed<ClaudeSessionSummaryDTO[]>(() => {
  const q = historyQuery.value.trim().toLowerCase()
  const hostId = currentHostIdForFilter.value
  return claudeStore.sortedSessions.value.filter((sess) => {
    if (historyFilter.value === 'host' && hostId) {
      if (sess.scopeType !== 'host' || sess.scopeTargetId !== hostId) return false
    }
    if (q) {
      const hay = `${sess.title} ${sess.scopeLabel} ${sess.scopeSublabel} ${sess.scopeTargetId ?? ''}`.toLowerCase()
      if (!hay.includes(q)) return false
    }
    return true
  })
})

const suggestedPrompts = computed(() => claudeStore.getSuggestedPrompts(activeScope.value))

// Active session model & thinking effort selection (store-owned SSOT)
const effectiveModel = claudeStore.effectiveModel
const effectiveThinking = claudeStore.effectiveThinkingEffort

const modelOptions = computed<string[]>(() => {
  const list = [...claudeStore.availableModels.value]
  if (effectiveModel.value && !list.includes(effectiveModel.value)) {
    list.unshift(effectiveModel.value)
  }
  return list
})

function handleModelChange(nextModel: string) {
  claudeStore.setActiveModel(nextModel)
}

function handleThinkingChange(nextEffort: ClaudeThinkingEffort) {
  claudeStore.setActiveThinkingEffort(nextEffort)
}

/* ============================================================================
 * Formatting & Safe Markdown + Code Block Renderer
 * ========================================================================== */

function hasScopePrefix(label: string): boolean {
  return /^(主机|服务|域名入口|注册域|入口|全局)[：:\s]/.test(label)
}

function shortScopeTag(scope: ChatScope): string {
  if (scope.type === 'global') return '全局'
  if (hasScopePrefix(scope.label)) return scope.label
  return `${SCOPE_TYPE_LABELS[scope.type]} · ${scope.label}`
}

function scopeIcon(type: ChatScopeType) {
  switch (type) {
    case 'host':
      return Server
    case 'service':
      return Layers
    case 'domain':
      return Globe
    default:
      return Compass
  }
}

function formatTimeShort(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso.slice(11, 16)
  const mm = String(d.getMonth() + 1).padStart(2, '0')
  const dd = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  const min = String(d.getMinutes()).padStart(2, '0')
  return `${mm}-${dd} ${hh}:${min}`
}

function formatTokens(n?: number): string {
  if (!n || n <= 0) return '0'
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`
  return String(n)
}

function escapeHtml(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

function formatInlineMarkdown(escaped: string): string {
  // 1. Protect inline code spans with placeholders so `**` inside code/globs is never mangled,
  //    while bold spans wrapping inline code (e.g. **`nginx` 配置**) still match cleanly.
  const codeSpans: string[] = []
  const withPlaceholders = escaped.replace(/`([^`]+)`/g, (_match, inner: string) => {
    const idx =
      codeSpans.push(
        `<code class="font-mono-num rounded border border-border bg-secondary px-1 py-[1px] text-[10.5px] text-ink">${inner}</code>`,
      ) - 1
    return `\u0000CODE_${idx}\u0000`
  })

  // 2. Apply bold across text with inline-code placeholders in place
  const formatted = withPlaceholders.replace(
    /\*\*((?:(?!\*\*).)+)\*\*/g,
    '<strong class="font-semibold text-ink">$1</strong>',
  )

  // 3. Restore protected inline code spans via replacer fn so `$` in code is never interpreted
  return formatted.replace(
    /\u0000CODE_(\d+)\u0000/g,
    (_match, idxStr: string) => codeSpans[Number(idxStr)] ?? '',
  )
}

type TableAlign = 'left' | 'center' | 'right'

interface RenderBlock {
  type: 'paragraph' | 'list' | 'ordered-list' | 'quote' | 'heading' | 'code' | 'table' | 'hr'
  lines: string[]
  headingLevel?: number
  start?: number
  lang?: string
  rawCode?: string
  headers?: string[]
  alignments?: TableAlign[]
  rows?: string[][]
}

function splitMarkdownTableRow(rawLine: string): string[] {
  let line = rawLine.trim()
  if (line.startsWith('|')) {
    line = line.slice(1)
  }
  // Strip trailing unescaped pipe
  if (line.endsWith('|') && !line.endsWith('\\|')) {
    line = line.slice(0, -1)
  }

  const cells: string[] = []
  let cur = ''
  let inCode = false
  for (let i = 0; i < line.length; i += 1) {
    const ch = line[i]!
    if (ch === '\\' && i + 1 < line.length && line[i + 1] === '|') {
      cur += '|'
      i += 1
      continue
    }
    if (ch === '`') {
      inCode = !inCode
      cur += ch
      continue
    }
    if (ch === '|' && !inCode) {
      cells.push(cur.trim())
      cur = ''
      continue
    }
    cur += ch
  }
  cells.push(cur.trim())
  return cells
}

function parseTableDelimiterRow(rawLine: string): TableAlign[] | null {
  const trimmed = rawLine.trim()
  if (!trimmed.includes('|')) return null
  const cells = splitMarkdownTableRow(trimmed)
  if (cells.length === 0) return null
  // Require >= 2 columns unless wrapped in explicit outer pipes `|---|`
  if (cells.length === 1 && !(trimmed.startsWith('|') && trimmed.endsWith('|'))) {
    return null
  }
  const alignments: TableAlign[] = []
  for (const cell of cells) {
    if (!/^:?-{1,}:?$/.test(cell)) return null
    const startsColon = cell.startsWith(':')
    const endsColon = cell.endsWith(':')
    if (startsColon && endsColon) {
      alignments.push('center')
    } else if (endsColon) {
      alignments.push('right')
    } else {
      alignments.push('left')
    }
  }
  return alignments
}

function isTableRowCandidate(trimmed: string): boolean {
  if (!trimmed || !trimmed.includes('|')) return false
  if (trimmed.startsWith('```')) return false
  if (/^#{1,4}\s+/.test(trimmed)) return false
  if (trimmed.startsWith('> ')) return false
  if (trimmed.startsWith('- ') || trimmed.startsWith('* ') || /^\d+\.\s+/.test(trimmed)) return false
  if (/^([-*_])\1{2,}$/.test(trimmed.replace(/\s+/g, ''))) return false
  return true
}

function tableAlignClass(align?: TableAlign): string {
  if (align === 'center') return 'text-center'
  if (align === 'right') return 'text-right font-mono-num'
  return 'text-left'
}

const parsedBlocksCache = new Map<string, RenderBlock[]>()
const MAX_PARSED_BLOCKS_CACHE = 240

function parseMessageBlocksCached(content: string, isStreaming: boolean): RenderBlock[] {
  if (!isStreaming) {
    const hit = parsedBlocksCache.get(content)
    if (hit) return hit
  }
  const parsed = parseMessageBlocks(content)
  if (!isStreaming) {
    if (parsedBlocksCache.size >= MAX_PARSED_BLOCKS_CACHE) {
      const oldestKey = parsedBlocksCache.keys().next().value
      if (oldestKey !== undefined) parsedBlocksCache.delete(oldestKey)
    }
    parsedBlocksCache.set(content, parsed)
  }
  return parsed
}

function parseMessageBlocks(content: string): RenderBlock[] {
  const rawLines = content.replace(/\r\n/g, '\n').split('\n')
  const blocks: RenderBlock[] = []
  let inCode = false
  let codeLang = ''
  let codeLines: string[] = []

  const flushCode = () => {
    blocks.push({
      type: 'code',
      lang: codeLang || 'text',
      lines: [],
      rawCode: codeLines.join('\n'),
    })
    inCode = false
    codeLang = ''
    codeLines = []
  }

  for (let i = 0; i < rawLines.length; i += 1) {
    const rawLine = rawLines[i]!
    const trimmed = rawLine.trim()
    if (trimmed.startsWith('```')) {
      if (inCode) {
        flushCode()
      } else {
        inCode = true
        codeLang = trimmed.slice(3).trim()
        codeLines = []
      }
      continue
    }

    if (inCode) {
      codeLines.push(rawLine)
      continue
    }

    if (!trimmed) continue

    // GFM Markdown Table: header line + delimiter line + 0..N body rows
    if (trimmed.includes('|') && i + 1 < rawLines.length) {
      const alignments = parseTableDelimiterRow(rawLines[i + 1]!)
      if (alignments) {
        const rawHeaders = splitMarkdownTableRow(trimmed)
        if (rawHeaders.length === alignments.length) {
          const headers = rawHeaders.map((cell) => formatInlineMarkdown(escapeHtml(cell)))
          const rows: string[][] = []
          let j = i + 2
          while (j < rawLines.length) {
            const rowTrimmed = rawLines[j]!.trim()
            if (!isTableRowCandidate(rowTrimmed)) break
            const rawCells = splitMarkdownTableRow(rowTrimmed)
            const normalized: string[] = []
            for (let c = 0; c < rawHeaders.length; c += 1) {
              normalized.push(formatInlineMarkdown(escapeHtml(rawCells[c] ?? '')))
            }
            rows.push(normalized)
            j += 1
          }
          blocks.push({
            type: 'table',
            lines: [],
            headers,
            alignments,
            rows,
          })
          i = j - 1
          continue
        }
      }
    }

    // Horizontal rule (`---`, `***`, `___`)
    if (/^([-*_])\1{2,}$/.test(trimmed.replace(/\s+/g, ''))) {
      blocks.push({ type: 'hr', lines: [] })
      continue
    }

    const headingMatch = trimmed.match(/^(#{1,4})\s+(.+)$/)
    if (headingMatch) {
      blocks.push({
        type: 'heading',
        headingLevel: headingMatch[1]!.length,
        lines: [formatInlineMarkdown(escapeHtml(headingMatch[2]!))],
      })
      continue
    }

    if (trimmed.startsWith('- ') || trimmed.startsWith('* ')) {
      const htmlLine = formatInlineMarkdown(escapeHtml(trimmed.slice(2)))
      const prev = blocks[blocks.length - 1]
      if (prev && prev.type === 'list') {
        prev.lines.push(htmlLine)
      } else {
        blocks.push({ type: 'list', lines: [htmlLine] })
      }
      continue
    }

    const orderedMatch = trimmed.match(/^(\d+)\.\s+(.+)$/)
    if (orderedMatch) {
      const itemNum = Number.parseInt(orderedMatch[1]!, 10)
      const htmlLine = formatInlineMarkdown(escapeHtml(orderedMatch[2]!))
      const prev = blocks[blocks.length - 1]
      if (prev && prev.type === 'ordered-list') {
        prev.lines.push(htmlLine)
      } else {
        blocks.push({
          type: 'ordered-list',
          start: Number.isFinite(itemNum) && itemNum > 0 ? itemNum : 1,
          lines: [htmlLine],
        })
      }
      continue
    }

    if (trimmed.startsWith('> ')) {
      const htmlLine = formatInlineMarkdown(escapeHtml(trimmed.slice(2)))
      const prev = blocks[blocks.length - 1]
      if (prev && prev.type === 'quote') {
        prev.lines.push(htmlLine)
      } else {
        blocks.push({ type: 'quote', lines: [htmlLine] })
      }
      continue
    }

    blocks.push({
      type: 'paragraph',
      lines: [formatInlineMarkdown(escapeHtml(trimmed))],
    })
  }

  if (inCode && codeLines.length > 0) {
    flushCode()
  }

  return blocks
}

async function copyCodeBlock(code: string, key: string) {
  if (!code) return
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(code)
    }
    copiedCodeKey.value = key
    if (copiedCodeTimer) clearTimeout(copiedCodeTimer)
    copiedCodeTimer = setTimeout(() => {
      copiedCodeKey.value = null
    }, 1800)
  } catch {
    // ignore clipboard restrictions
  }
}

/* ============================================================================
 * Interleaved Chronological Segments + Tool Calls & Diff Approvals Helpers
 * ========================================================================== */

type AssistantSegment =
  | { kind: 'thinking'; key: string; content: string; isLatest: boolean }
  | { kind: 'text'; key: string; content: string }
  | { kind: 'tools'; key: string; toolCalls: ClaudeToolCallRecord[] }

function buildAssistantSegments(msg: ClaudeMessageDTO): AssistantSegment[] {
  const content = msg.content ?? ''
  const thinking = msg.thinkingText ?? ''
  const toolCalls = msg.toolCalls ?? []

  if (toolCalls.length === 0) {
    const out: AssistantSegment[] = []
    if (thinking.trim().length > 0) {
      out.push({
        kind: 'thinking',
        key: `${msg.id}:think:0`,
        content: thinking.trim(),
        isLatest: true,
      })
    }
    if (content) {
      out.push({ kind: 'text', key: `${msg.id}:txt:0`, content })
    }
    return out
  }

  const hasThinkingOffsets = toolCalls.some(
    (tc) => typeof tc.thinkingOffset === 'number' && Number.isFinite(tc.thinkingOffset),
  )

  const groups: Array<{
    textOffset: number
    thinkingOffset: number
    toolCalls: ClaudeToolCallRecord[]
  }> = []
  let prevTextOffset = 0
  let prevThinkingOffset = 0
  for (const tc of toolCalls) {
    const rawText =
      typeof tc.textOffset === 'number' && Number.isFinite(tc.textOffset) ? tc.textOffset : 0
    const clampedText = Math.max(
      prevTextOffset,
      Math.min(content.length, Math.max(0, Math.floor(rawText))),
    )
    prevTextOffset = clampedText

    let clampedThink = prevThinkingOffset
    if (hasThinkingOffsets) {
      const rawThink =
        typeof tc.thinkingOffset === 'number' && Number.isFinite(tc.thinkingOffset)
          ? tc.thinkingOffset
          : prevThinkingOffset
      clampedThink = Math.max(
        prevThinkingOffset,
        Math.min(thinking.length, Math.max(0, Math.floor(rawThink))),
      )
      prevThinkingOffset = clampedThink
    }

    const last = groups[groups.length - 1]
    if (
      last &&
      last.textOffset === clampedText &&
      (!hasThinkingOffsets || last.thinkingOffset === clampedThink)
    ) {
      last.toolCalls.push(tc)
    } else {
      groups.push({
        textOffset: clampedText,
        thinkingOffset: clampedThink,
        toolCalls: [tc],
      })
    }
  }

  const segments: AssistantSegment[] = []
  let textCursor = 0
  let thinkCursor = 0

  // Legacy messages without thinkingOffset keep all thinking at top for backwards compatibility.
  if (!hasThinkingOffsets && thinking.trim().length > 0) {
    segments.push({
      kind: 'thinking',
      key: `${msg.id}:think:0`,
      content: thinking.trim(),
      isLatest: true,
    })
    thinkCursor = thinking.length
  }

  for (let i = 0; i < groups.length; i += 1) {
    const g = groups[i]!
    if (hasThinkingOffsets && g.thinkingOffset > thinkCursor) {
      const thinkSlice = thinking.slice(thinkCursor, g.thinkingOffset).trim()
      if (thinkSlice.length > 0) {
        segments.push({
          kind: 'thinking',
          key: `${msg.id}:think:${thinkCursor}`,
          content: thinkSlice,
          isLatest: false,
        })
      }
      thinkCursor = g.thinkingOffset
    }
    if (g.textOffset > textCursor) {
      const slice = content.slice(textCursor, g.textOffset)
      if (slice.trim().length > 0) {
        segments.push({ kind: 'text', key: `${msg.id}:txt:${textCursor}`, content: slice })
      }
      textCursor = g.textOffset
    }
    segments.push({
      kind: 'tools',
      key: `${msg.id}:tools:${i}:${g.textOffset}:${g.thinkingOffset}`,
      toolCalls: g.toolCalls,
    })
  }

  if (hasThinkingOffsets && thinkCursor < thinking.length) {
    const thinkTail = thinking.slice(thinkCursor).trim()
    if (thinkTail.length > 0) {
      segments.push({
        kind: 'thinking',
        key: `${msg.id}:think:${thinkCursor}`,
        content: thinkTail,
        isLatest: true,
      })
    }
  }
  if (textCursor < content.length) {
    const tail = content.slice(textCursor)
    if (tail.trim().length > 0) {
      segments.push({ kind: 'text', key: `${msg.id}:txt:${textCursor}`, content: tail })
    }
  }

  // Ensure exactly the last thinking segment carries isLatest=true.
  let lastThinkIdx = -1
  for (let i = 0; i < segments.length; i += 1) {
    if (segments[i]!.kind === 'thinking') lastThinkIdx = i
  }
  if (lastThinkIdx >= 0) {
    for (let i = 0; i < segments.length; i += 1) {
      const seg = segments[i]!
      if (seg.kind === 'thinking') {
        seg.isLatest = i === lastThinkIdx
      }
    }
  }

  return segments
}

function handleOpenWebSshTarget(target: ClaudeOpenWebSshTarget, initialCommand?: string) {
  const cleanCmd = initialCommand?.trim() ?? ''
  void router.push({
    path: `/hosts/${encodeURIComponent(target.hostId)}`,
    query: cleanCmd ? { tab: 'terminal', cmd: cleanCmd } : { tab: 'terminal' },
  })
  // Close overlay drawer on mobile/non-docked mode; keep docked split-pane open side-by-side
  if (!isDockedLayout.value) {
    claudeStore.closeDrawer()
  }
}

function toolStatusClass(status: ClaudeToolCallRecord['status']): string {
  switch (status) {
    case 'running':
      return 'text-[var(--ll-marker)]'
    case 'pending_approval':
    case 'rejected':
      return 'text-status-warn'
    case 'success':
      return 'text-status-ok'
    case 'blocked':
    case 'error':
      return 'text-status-danger'
  }
}

function isThinkingSegmentExpanded(
  msg: ClaudeMessageDTO,
  seg: Extract<AssistantSegment, { kind: 'thinking' }>,
): boolean {
  if (seg.key in thinkingExpandedMap.value) {
    return Boolean(thinkingExpandedMap.value[seg.key])
  }
  // Auto-open ONLY while this exact thinking segment is actively streaming;
  // once tools or answer text start, it folds cleanly IN PLACE instead of disappearing.
  return msg.status === 'streaming' && seg.isLatest && msg.streamPhase === 'thinking'
}

function hasActiveToolCall(msg: ClaudeMessageDTO): boolean {
  return msg.toolCalls.some(
    (tc) => tc.status === 'running' || tc.status === 'pending_approval',
  )
}

const streamClockMs = ref(Date.now())
let streamClockTimer: ReturnType<typeof setInterval> | null = null

function clearStreamClock() {
  if (streamClockTimer) {
    clearInterval(streamClockTimer)
    streamClockTimer = null
  }
}

watch(
  () => claudeStore.isResponding.value,
  (active) => {
    clearStreamClock()
    if (active) {
      streamClockMs.value = Date.now()
      streamClockTimer = setInterval(() => {
        streamClockMs.value = Date.now()
      }, 1000)
    }
  },
  { immediate: true },
)

function formatPhaseElapsed(startedAt?: number): string {
  if (!startedAt) return ''
  const sec = Math.floor((streamClockMs.value - startedAt) / 1000)
  if (sec < 1) return ''
  if (sec < 60) return `${sec}s`
  const min = Math.floor(sec / 60)
  return `${min}m ${sec % 60}s`
}

function toggleThinking(msgId: string, currentVal: boolean) {
  thinkingExpandedMap.value = {
    ...thinkingExpandedMap.value,
    [msgId]: !currentVal,
  }
}

function isToolExpanded(toolId: string): boolean {
  return Boolean(toolExpandedMap.value[toolId])
}

function toggleToolExpanded(toolId: string) {
  toolExpandedMap.value = {
    ...toolExpandedMap.value,
    [toolId]: !toolExpandedMap.value[toolId],
  }
}

function findApprovalForTool(toolCall: ClaudeToolCallRecord): ClaudeApprovalDTO | undefined {
  const approvals = activeSession.value?.pendingApprovals ?? []
  return approvals.find(
    (a) =>
      (toolCall.approvalId && a.id === toolCall.approvalId) ||
      a.toolCallId === toolCall.id,
  )
}

function getToolDiff(toolCall: ClaudeToolCallRecord, approval?: ClaudeApprovalDTO): LineDiffResult | null {
  const before = approval?.diffBefore ?? toolCall.diffBefore
  const after = approval?.diffAfter ?? toolCall.diffAfter
  if (!before && !after) return null
  return computeLineDiff(before ?? '', after ?? '')
}

const SENSITIVE_ARG_KEY_RE =
  /(?:^|_)(?:key_?pem|private_?key|api_?key|secret|password|passwd|token|credential|auth_?header)(?:$|_)/i
const PEM_PRIVATE_KEY_BLOCK_RE =
  /-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----/g
const PEM_CERT_BLOCK_RE =
  /-----BEGIN CERTIFICATE-----[\s\S]*?-----END CERTIFICATE-----/g

function redactSensitiveString(input: string): string {
  return input
    .replace(PEM_PRIVATE_KEY_BLOCK_RE, '[PEM PRIVATE KEY REDACTED]')
    .replace(PEM_CERT_BLOCK_RE, '[PEM CERTIFICATE]')
}

function redactSensitiveObject(val: unknown): unknown {
  if (typeof val === 'string') {
    return redactSensitiveString(val)
  }
  if (Array.isArray(val)) {
    return val.map((item) => redactSensitiveObject(item))
  }
  if (val && typeof val === 'object') {
    const out: Record<string, unknown> = {}
    for (const [k, v] of Object.entries(val as Record<string, unknown>)) {
      if (SENSITIVE_ARG_KEY_RE.test(k)) {
        out[k] = typeof v === 'string' && v.trim() ? '[REDACTED]' : ''
      } else if (/^cert_?pem$/i.test(k) && typeof v === 'string' && v.includes('BEGIN CERTIFICATE')) {
        out[k] = `[PEM 证书 · ${v.length} 字符]`
      } else {
        out[k] = redactSensitiveObject(v)
      }
    }
    return out
  }
  return val
}

function formatArgsPretty(raw?: string): string {
  if (!raw) return ''
  try {
    const parsed = JSON.parse(raw) as unknown
    return JSON.stringify(redactSensitiveObject(parsed), null, 2)
  } catch {
    return redactSensitiveString(raw)
  }
}

interface ToolDisplayMeta {
  label: string
  icon: typeof Wrench
}

const TOOL_DISPLAY_MAP: Record<string, ToolDisplayMeta> = {
  // Host Read
  list_hosts: { label: '查询主机列表', icon: Server },
  get_host_detail: { label: '查看主机详情', icon: Server },
  list_services: { label: '查询业务服务', icon: Layers },
  list_domains: { label: '查询域名列表', icon: Globe },
  list_certificates: { label: '查询托管证书', icon: ShieldCheck },
  read_docker_logs: { label: '查看容器日志', icon: Terminal },
  inspect_docker: { label: '检查容器配置', icon: Layers },
  read_compose_file: { label: '读取 Compose 配置', icon: Wrench },
  read_systemd_unit: { label: '读取 systemd 单元', icon: Wrench },
  read_journalctl: { label: '查看 systemd 日志', icon: Terminal },
  list_host_processes: { label: '查看主机进程', icon: Server },
  get_live_network: { label: '查看实时网络', icon: Compass },
  nginx_test: { label: '校验 Nginx 配置', icon: ShieldCheck },
  inspect_host_disk_usage: { label: '检查磁盘占用', icon: Server },
  open_web_ssh: { label: '打开交互式 SSH', icon: Terminal },
  // Host Ops
  run_host_action: { label: '执行主机运维动作', icon: Wrench },
  write_compose_file: { label: '修改 Compose 配置', icon: Wrench },
  write_systemd_unit: { label: '修改 systemd 单元', icon: Wrench },
  // DNS (5 new tools)
  list_dns_records: { label: '查询 DNS 解析记录', icon: Globe },
  probe_endpoint: { label: '公网站点探测', icon: Compass },
  create_dns_record: { label: '新增 DNS 记录', icon: Globe },
  update_dns_record: { label: '修改 DNS 记录', icon: Globe },
  delete_dns_record: { label: '删除 DNS 记录', icon: Globe },
  // Baota Panel (3 tools)
  bt_list_sites: { label: '查询宝塔网站列表', icon: Layers },
  bt_create_reverse_proxy_site: { label: '宝塔新建反代网站', icon: Layers },
  bt_set_site_ssl: { label: '宝塔部署 SSL 证书', icon: Lock },
  // 1Panel (7 new tools)
  onepanel_list_overview: { label: '查询 1Panel 资产概览', icon: LayoutGrid },
  onepanel_read_logs: { label: '读取 1Panel 站点/任务日志', icon: Terminal },
  onepanel_operate_app: { label: '1Panel 启停/重启应用', icon: LayoutGrid },
  onepanel_toggle_website: { label: '1Panel 启停网站', icon: Globe },
  onepanel_operate_cronjob: { label: '1Panel 管理/执行计划任务', icon: Clock },
  onepanel_manage_firewall: { label: '1Panel 管理防火墙规则', icon: ShieldCheck },
  onepanel_backup_database: { label: '1Panel 备份数据库', icon: Database },
  // SSH Channels
  ssh_readonly_inspect: { label: 'SSH 白名单巡检', icon: Terminal },
  ssh_debug_exec: { label: 'SSH 自由调试执行', icon: Terminal },
}

function getToolDisplayMeta(toolName: string): ToolDisplayMeta | null {
  return TOOL_DISPLAY_MAP[toolName] ?? null
}

interface ToolParamPreviewRow {
  label: string
  value: string
  mono?: boolean
}

function extractToolParamPreview(
  toolName: string,
  rawArgs?: string,
): ToolParamPreviewRow[] {
  if (!rawArgs) return []
  let obj: Record<string, unknown>
  try {
    const parsed = JSON.parse(rawArgs) as unknown
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return []
    obj = parsed as Record<string, unknown>
  } catch {
    return []
  }

  const str = (key: string): string => {
    const v = obj[key]
    return typeof v === 'string' ? v.trim() : typeof v === 'number' ? String(v) : ''
  }
  const rows: ToolParamPreviewRow[] = []

  if (
    toolName === 'create_dns_record' ||
    toolName === 'update_dns_record' ||
    toolName === 'delete_dns_record' ||
    toolName === 'list_dns_records'
  ) {
    const domain = str('domain') || str('domainId')
    if (domain) rows.push({ label: '域名', value: domain, mono: true })
    if (str('recordId')) rows.push({ label: '记录 ID', value: str('recordId'), mono: true })
    if (str('type')) rows.push({ label: '类型', value: str('type'), mono: true })
    if (str('name')) rows.push({ label: '主机记录', value: str('name'), mono: true })
    if (str('value')) rows.push({ label: '记录值', value: str('value'), mono: true })
    if (str('ttl')) rows.push({ label: 'TTL', value: `${str('ttl')}s`, mono: true })
    if (typeof obj.proxied === 'boolean') {
      rows.push({ label: '代理', value: obj.proxied ? '已开启 (Proxied)' : '仅 DNS' })
    }
    if (str('reason')) rows.push({ label: '原因', value: str('reason') })
    return rows
  }

  if (toolName === 'probe_endpoint') {
    const target = str('fqdn') || str('endpointId')
    if (target) rows.push({ label: '探测目标', value: target, mono: true })
    return rows
  }

  if (toolName === 'bt_list_sites') {
    if (str('hostId')) rows.push({ label: '主机', value: str('hostId'), mono: true })
    if (str('search')) rows.push({ label: '关键词', value: str('search') })
    return rows
  }

  if (toolName === 'bt_create_reverse_proxy_site') {
    if (str('domain')) rows.push({ label: '站点域名', value: str('domain'), mono: true })
    if (str('proxyUrl')) rows.push({ label: '反代上游', value: str('proxyUrl'), mono: true })
    if (str('proxyName')) rows.push({ label: '代理名称', value: str('proxyName'), mono: true })
    if (typeof obj.enableWs === 'boolean') {
      rows.push({ label: 'WebSocket', value: obj.enableWs ? '启用' : '关闭' })
    }
    if (typeof obj.disableCache === 'boolean') {
      rows.push({ label: '缓存', value: obj.disableCache ? '关闭缓存' : '默认' })
    }
    if (str('note')) rows.push({ label: '备注', value: str('note') })
    return rows
  }

  if (toolName === 'bt_set_site_ssl') {
    if (str('siteName')) rows.push({ label: '目标站点', value: str('siteName'), mono: true })
    const copyFrom = str('copyFromSite')
    if (copyFrom) {
      rows.push({ label: '证书来源', value: `服务端复用自 ${copyFrom}（私钥不回传）`, mono: true })
    } else if (str('certPem') || str('keyPem')) {
      rows.push({ label: '证书来源', value: '自定义 PEM 证书（私钥已自动脱敏）' })
    }
    if (typeof obj.forceHttps === 'boolean') {
      rows.push({ label: '强制 HTTPS', value: obj.forceHttps ? '开启' : '不开启' })
    }
    if (str('reason')) rows.push({ label: '原因', value: str('reason') })
    return rows
  }

  if (toolName === 'onepanel_list_overview') {
    if (str('hostId')) rows.push({ label: '主机', value: str('hostId'), mono: true })
    if (str('scope')) {
      const scopeLabels: Record<string, string> = {
        all: '全部资产',
        apps: '应用列表',
        websites: '网站列表',
        firewall: '防火墙规则',
        cronjobs: '计划任务',
        databases: '数据库与实例',
      }
      const s = str('scope')
      rows.push({ label: '查询范围', value: scopeLabels[s] ?? s })
    }
    if (str('engine')) rows.push({ label: '数据库引擎', value: str('engine'), mono: true })
    if (str('instance')) rows.push({ label: '实例名称', value: str('instance'), mono: true })
    if (str('page')) rows.push({ label: '页码', value: str('page'), mono: true })
    return rows
  }

  if (toolName === 'onepanel_read_logs') {
    if (str('hostId')) rows.push({ label: '主机', value: str('hostId'), mono: true })
    if (str('targetType')) {
      const t = str('targetType')
      rows.push({ label: '日志目标', value: t === 'website' ? '网站日志' : t === 'cronjob' ? '计划任务记录' : t })
    }
    if (str('id')) rows.push({ label: '目标 ID', value: str('id'), mono: true })
    if (str('logKind')) {
      const k = str('logKind')
      rows.push({ label: '日志类型', value: k === 'access' ? '访问日志 (access)' : k === 'error' ? '错误日志 (error)' : k })
    }
    if (str('page')) rows.push({ label: '页码', value: str('page'), mono: true })
    return rows
  }

  if (toolName === 'onepanel_operate_app') {
    if (str('hostId')) rows.push({ label: '主机', value: str('hostId'), mono: true })
    if (str('name')) rows.push({ label: '应用名称', value: str('name'), mono: true })
    if (str('id')) rows.push({ label: '应用 ID', value: str('id'), mono: true })
    if (str('action')) {
      const actionLabels: Record<string, string> = {
        start: '启动 (start)',
        stop: '停止 (stop)',
        restart: '重启 (restart)',
      }
      const a = str('action')
      rows.push({ label: '执行动作', value: actionLabels[a] ?? a })
    }
    if (str('reason')) rows.push({ label: '原因', value: str('reason') })
    return rows
  }

  if (toolName === 'onepanel_toggle_website') {
    if (str('hostId')) rows.push({ label: '主机', value: str('hostId'), mono: true })
    if (str('name')) rows.push({ label: '网站名称', value: str('name'), mono: true })
    if (str('id')) rows.push({ label: '网站 ID', value: str('id'), mono: true })
    if (typeof obj.enabled === 'boolean') {
      rows.push({ label: '目标状态', value: obj.enabled ? '启用网站' : '停用网站' })
    }
    if (str('reason')) rows.push({ label: '原因', value: str('reason') })
    return rows
  }

  if (toolName === 'onepanel_operate_cronjob') {
    if (str('hostId')) rows.push({ label: '主机', value: str('hostId'), mono: true })
    if (str('name')) rows.push({ label: '任务名称', value: str('name'), mono: true })
    if (str('id')) rows.push({ label: '任务 ID', value: str('id'), mono: true })
    if (str('action')) {
      const actionLabels: Record<string, string> = {
        enable: '启用任务',
        disable: '停用任务',
        run: '立即执行',
      }
      const a = str('action')
      rows.push({ label: '执行动作', value: actionLabels[a] ?? a })
    }
    if (str('reason')) rows.push({ label: '原因', value: str('reason') })
    return rows
  }

  if (toolName === 'onepanel_manage_firewall') {
    if (str('hostId')) rows.push({ label: '主机', value: str('hostId'), mono: true })
    if (str('action')) {
      const a = str('action')
      rows.push({ label: '规则动作', value: a === 'allow' ? '放行端口' : a === 'delete' ? '删除规则' : a })
    }
    const port = str('port')
    const protocol = str('protocol')
    if (port || protocol) {
      rows.push({
        label: '端口/协议',
        value: port && protocol ? `${port}/${protocol}` : port || protocol,
        mono: true,
      })
    }
    if (str('source')) rows.push({ label: '来源地址', value: str('source'), mono: true })
    if (str('ruleId')) rows.push({ label: '规则 ID', value: str('ruleId'), mono: true })
    if (str('reason')) rows.push({ label: '原因', value: str('reason') })
    return rows
  }

  if (toolName === 'onepanel_backup_database') {
    if (str('hostId')) rows.push({ label: '主机', value: str('hostId'), mono: true })
    if (str('engine')) rows.push({ label: '数据库引擎', value: str('engine'), mono: true })
    if (str('instance')) rows.push({ label: '数据库实例', value: str('instance'), mono: true })
    if (str('name')) rows.push({ label: '数据库名', value: str('name'), mono: true })
    if (str('id')) rows.push({ label: '数据库 ID', value: str('id'), mono: true })
    if (str('reason')) rows.push({ label: '原因', value: str('reason') })
    return rows
  }

  return rows
}

function toolCategoryBadge(cat: ClaudeToolCallRecord['category']): { label: string; cls: string } {
  if (cat === 'debug') {
    return {
      label: '调试',
      cls: 'border-[var(--ll-warn-border)] bg-status-warn-bg text-status-warn',
    }
  }
  if (cat === 'write') {
    return {
      label: '写操作',
      cls: 'border-[var(--ds-amber-400)] bg-[var(--ds-amber-100)] text-[var(--ds-amber-900)]',
    }
  }
  return {
    label: '只读',
    cls: 'border-border bg-muted/60 text-ink-muted',
  }
}

function toolStatusLabel(status: ClaudeToolCallRecord['status']): string {
  switch (status) {
    case 'running':
      return '执行中'
    case 'pending_approval':
      return '待审批'
    case 'success':
      return '成功'
    case 'rejected':
      return '已拒绝'
    case 'blocked':
      return '已拦截'
    case 'error':
      return '失败'
  }
}

function handleOpenToolInPip(tc: ClaudeToolCallRecord) {
  claudeStore.openPip({
    toolCall: tc,
    sessionId: activeSession.value?.id,
  })
}

/* ============================================================================
 * Navigation, History & Composer Actions
 * ========================================================================== */

let scrollRafId: number | null = null

function clearScrollRaf() {
  if (scrollRafId !== null && typeof cancelAnimationFrame === 'function') {
    cancelAnimationFrame(scrollRafId)
  }
  scrollRafId = null
}

async function scrollToBottom(force = true) {
  await nextTick()
  const el = messagesEl.value
  if (!el) return
  if (!force) {
    const distanceFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight
    if (distanceFromBottom > 160) return
  }
  el.scrollTop = el.scrollHeight
}

function scheduleScrollToBottom(force = false) {
  if (force) {
    clearScrollRaf()
    void scrollToBottom(true)
    return
  }
  if (scrollRafId !== null) return
  if (typeof requestAnimationFrame === 'function') {
    scrollRafId = requestAnimationFrame(() => {
      scrollRafId = null
      void scrollToBottom(false)
    })
  } else {
    void scrollToBottom(false)
  }
}

watch(
  () => [
    claudeStore.isOpen.value,
    claudeStore.activeSessionId.value,
    activeSession.value?.messages.length ?? 0,
  ],
  () => {
    if (claudeStore.isOpen.value) {
      scheduleScrollToBottom(true)
    }
  },
)

watch(
  () => [
    activeSession.value?.messages[activeSession.value.messages.length - 1]?.content.length ?? 0,
    activeSession.value?.messages[activeSession.value.messages.length - 1]?.thinkingText?.length ?? 0,
    activeSession.value?.messages[activeSession.value.messages.length - 1]?.streamPhase ?? '',
    activeSession.value?.messages[activeSession.value.messages.length - 1]?.toolCalls.length ?? 0,
    activeSession.value?.pendingApprovals.length ?? 0,
  ],
  () => {
    if (claudeStore.isOpen.value) {
      scheduleScrollToBottom(false)
    }
  },
)

watch(
  () => claudeStore.isOpen.value,
  (open) => {
    if (open) {
      void claudeStore.bootstrap()
      void refreshPermissionsSummary()
      if (!claudeStore.config.value && !claudeStore.loadingConfig.value) {
        void claudeStore.loadConfig(true)
      } else if (
        claudeStore.config.value?.hasApiKey &&
        claudeStore.fetchedModels.value.length === 0 &&
        !claudeStore.fetchingModels.value
      ) {
        void claudeStore.fetchAvailableModels()
      }
    } else {
      showThinkingPopover.value = false
    }
  },
)

async function handleCreateForCurrentPage() {
  await claudeStore.createSession(currentPageScope.value, undefined, {
    model: effectiveModel.value,
    thinkingEffort: effectiveThinking.value,
  })
  showHistory.value = false
}

async function handleSelectSession(sessionId: string) {
  if (editingSessionId.value === sessionId) return
  await claudeStore.selectSession(sessionId)
  showHistory.value = false
}

function startRename(sess: ClaudeSessionSummaryDTO) {
  editingSessionId.value = sess.id
  editingTitleDraft.value = sess.title
}

function cancelRename() {
  editingSessionId.value = null
  editingTitleDraft.value = ''
}

async function commitRename(sessionId: string) {
  const nextTitle = editingTitleDraft.value.trim()
  cancelRename()
  if (!nextTitle) return
  await claudeStore.renameSession(sessionId, nextTitle)
}

function requestCleanup(mode: ClaudeCleanupMode, label: string, olderThanDays?: number) {
  pendingCleanup.value = {
    mode,
    olderThanDays,
    hostId: mode === 'host' ? currentHostIdForFilter.value : undefined,
    label,
  }
}

async function confirmCleanup() {
  if (!pendingCleanup.value || cleaningUp.value) return
  cleaningUp.value = true
  try {
    await claudeStore.cleanupSessions({
      mode: pendingCleanup.value.mode,
      olderThanDays: pendingCleanup.value.olderThanDays,
      hostId: pendingCleanup.value.hostId,
    })
    pendingCleanup.value = null
  } finally {
    cleaningUp.value = false
  }
}

function handleJumpToOriginalScope() {
  const targetRoute = activeScope.value.routePath
  if (!targetRoute) return
  void router.push(targetRoute)
}

function handleOpenConfigPage() {
  claudeStore.openSettingsSheet()
}

async function handleRefreshModelsInDrawer() {
  if (claudeStore.fetchingModels.value) return
  const res = await claudeStore.fetchAvailableModels()
  if (res.ok && res.models.length > 0) {
    opsStore.setFeedback('success', `已拉取 ${res.models.length} 个可用模型。`)
  } else if (!res.ok) {
    opsStore.setFeedback('warn', res.message || '拉取模型失败，请检查 Claude 配置。')
  }
}

const activeThinkingMeta = computed(
  () =>
    CLAUDE_THINKING_OPTIONS.find((opt) => opt.value === effectiveThinking.value) ??
    CLAUDE_THINKING_OPTIONS[2]!,
)

function handleDocumentPointerDown(event: PointerEvent) {
  if (!showThinkingPopover.value) return
  const target = event.target as HTMLElement | null
  if (target?.closest('[data-thinking-popover]')) return
  showThinkingPopover.value = false
}

async function handleSend(preset?: string) {
  const text = (preset ?? draft.value).trim()
  if (!text || claudeStore.isResponding.value) return
  if (!effectiveModel.value) {
    opsStore.setFeedback('warn', '尚未获取模型，请先点击模型旁的刷新按钮拉取或在设置中添加自定义模型。')
    return
  }
  showThinkingPopover.value = false
  if (!preset) {
    draft.value = ''
  }
  await claudeStore.sendMessage(text, {
    model: effectiveModel.value,
    thinkingEffort: effectiveThinking.value,
  })
}

function handleKeydown(event: KeyboardEvent) {
  if (event.key === 'Enter' && !event.shiftKey) {
    event.preventDefault()
    void handleSend()
  }
}

let unregisterDrawerEsc: (() => void) | null = null
let unregisterThinkingEsc: (() => void) | null = null

function clearDrawerEsc() {
  if (unregisterDrawerEsc) {
    unregisterDrawerEsc()
    unregisterDrawerEsc = null
  }
}

function clearThinkingEsc() {
  if (unregisterThinkingEsc) {
    unregisterThinkingEsc()
    unregisterThinkingEsc = null
  }
}

watch(
  () => claudeStore.isOpen.value && !isDockedLayout.value && !isFloatingLayout.value,
  (active) => {
    clearDrawerEsc()
    if (active) {
      unregisterDrawerEsc = registerOverlayEscape('claude-drawer', () => {
        if (editingSessionId.value) {
          cancelRename()
          return
        }
        claudeStore.closeDrawer()
      })
    }
  },
  { immediate: true },
)

watch(isFloatingLayout, (floating) => {
  if (!floating) {
    floatingMinimized.value = false
  } else {
    clampExistingFloatPos()
  }
})

watch(
  () => claudeStore.isOpen.value && showThinkingPopover.value,
  (active) => {
    clearThinkingEsc()
    if (active) {
      unregisterThinkingEsc = registerOverlayEscape('claude-thinking-popover', () => {
        showThinkingPopover.value = false
      })
    }
  },
  { immediate: true },
)

onMounted(() => {
  if (typeof window !== 'undefined') {
    window.addEventListener('pointerdown', handleDocumentPointerDown)
    window.addEventListener('pointermove', handleFloatPointerMove)
    window.addEventListener('pointerup', handleFloatPointerUp)
    window.addEventListener('resize', clampExistingFloatPos)
  }
})

onBeforeUnmount(() => {
  clearThinkingEsc()
  clearDrawerEsc()
  clearStreamClock()
  clearScrollRaf()
  if (typeof window !== 'undefined') {
    window.removeEventListener('pointerdown', handleDocumentPointerDown)
    window.removeEventListener('pointermove', handleFloatPointerMove)
    window.removeEventListener('pointerup', handleFloatPointerUp)
    window.removeEventListener('resize', clampExistingFloatPos)
  }
  if (copiedCodeTimer) clearTimeout(copiedCodeTimer)
})
</script>

<template>
  <Teleport to="body">
    <!-- Backdrop overlay only in drawer (non-docked) mode -->
    <Transition
      enter-active-class="transition duration-150 ease-out"
      enter-from-class="opacity-0"
      enter-to-class="opacity-100"
      leave-active-class="transition duration-120 ease-in"
      leave-from-class="opacity-100"
      leave-to-class="opacity-0"
    >
      <div
        v-if="claudeStore.isOpen.value && !isDockedLayout && !isFloatingLayout"
        data-overlay-layer="true"
        class="fixed inset-0 z-[var(--z-assistant)] pointer-events-auto bg-black/35 backdrop-blur-[1px]"
        aria-hidden="true"
        @click="claudeStore.closeDrawer()"
      />
    </Transition>

    <!-- Main Unified Panel (Right Drawer Overlay, Right Docked Split Pane, OR Detachable Floating Window) -->
    <Transition
      :enter-active-class="isFloatingLayout ? 'transition duration-150 ease-out' : 'transition duration-180 ease-out'"
      :enter-from-class="isFloatingLayout ? 'scale-95 opacity-0' : 'translate-x-full'"
      :enter-to-class="isFloatingLayout ? 'scale-100 opacity-100' : 'translate-x-0'"
      :leave-active-class="isFloatingLayout ? 'transition duration-120 ease-in' : 'transition duration-140 ease-in'"
      :leave-from-class="isFloatingLayout ? 'scale-100 opacity-100' : 'translate-x-0'"
      :leave-to-class="isFloatingLayout ? 'scale-95 opacity-0' : 'translate-x-full'"
    >
      <aside
        v-if="claudeStore.isOpen.value"
        data-overlay-layer="true"
        data-claude-panel="true"
        role="complementary"
        aria-label="Claude AI 运维助手"
        :style="floatingPanelStyle"
        :class="[
          'fixed z-[var(--z-assistant)] pointer-events-auto flex flex-col overflow-hidden',
          isFloatingLayout
            ? [
                'rounded-xl',
                isDraggingFloat || isResizingFloat ? 'select-none' : '',
                isLooseleaf
                  ? 'border-[1.5px] border-[var(--ll-border-strong)] bg-paper text-ink shadow-[4px_4px_0_rgba(28,25,21,0.22)]'
                  : 'border border-border bg-card text-foreground shadow-[var(--ds-shadow-modal)]',
              ]
            : [
                'inset-y-0 right-0 h-dvh',
                isDockedLayout ? 'w-[440px]' : 'w-[500px] max-w-[95vw]',
                isLooseleaf
                  ? 'border-l-[1.5px] border-[var(--ll-border-strong)] bg-paper text-ink shadow-[-4px_0_0_rgba(28,25,21,0.16)]'
                  : 'border-l border-border bg-card text-foreground shadow-[var(--ds-shadow-modal)]',
              ],
        ]"
      >
        <!-- Top Header Bar (Draggable in Floating Mode) -->
        <header
          :class="[
            'flex shrink-0 items-center justify-between gap-2 px-3 py-2',
            floatingMinimized && isFloatingLayout
              ? ''
              : isLooseleaf
                ? 'border-b-[1.5px] border-[var(--ll-border)]'
                : 'border-b border-border',
            isLooseleaf ? 'bg-paper-2/85' : 'bg-card',
            isFloatingLayout ? 'cursor-grab select-none active:cursor-grabbing' : '',
          ]"
          @pointerdown="startFloatDrag"
          @dblclick="isFloatingLayout && handleToggleFloatMinimized()"
        >
          <div class="flex min-w-0 items-center gap-2">
            <GripHorizontal
              v-if="isFloatingLayout"
              class="h-3.5 w-3.5 shrink-0 text-ink-faint"
              aria-hidden="true"
            />
            <span
              :class="
                isLooseleaf
                  ? 'll-ink-shadow-sm inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-[5px] border-[1.5px] border-[var(--ll-border-strong)] bg-[var(--ll-marker-soft)] text-[var(--ll-marker)]'
                  : 'inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-md border border-border bg-secondary text-[var(--ll-marker)]'
              "
            >
              <Sparkles class="h-3.5 w-3.5" />
            </span>
            <div class="min-w-0">
              <div class="flex items-center gap-1.5">
                <h2 class="font-hand text-[14.5px] font-semibold leading-none text-ink">
                  Claude AI
                </h2>
                <span
                  v-if="claudeStore.isResponding.value"
                  class="inline-flex items-center gap-1 rounded-full border border-[var(--ds-green-400)] bg-[var(--ds-green-100)] px-1.5 py-0.5 text-[10px] font-medium text-[var(--ds-green-900)]"
                >
                  <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-[var(--ds-green-700)]" />
                  <span>运行中</span>
                </span>
                <Badge
                  v-else-if="claudeStore.pendingApprovalsCount.value > 0"
                  variant="warn"
                  size="xs"
                >
                  待审批 {{ claudeStore.pendingApprovalsCount.value }}
                </Badge>
              </div>
              <p class="mt-0.5 truncate text-[10.5px] text-ink-muted">
                {{ shortScopeTag(activeScope) }}
              </p>
            </div>
          </div>

          <!-- Header Action Controls -->
          <div class="flex shrink-0 items-center gap-1">
            <template v-if="!(isFloatingLayout && floatingMinimized)">
              <Button
                variant="ghost"
                size="icon-sm"
                class="h-7 w-7"
                title="以当前页面范围新建会话"
                aria-label="新建会话"
                @click="handleCreateForCurrentPage"
              >
                <MessageSquarePlus class="h-3.5 w-3.5" />
              </Button>

              <Button
                variant="ghost"
                size="xs"
                class="h-7 px-1.5"
                :class="showHistory ? 'bg-accent text-accent-foreground' : ''"
                title="查看历史会话与清理"
                @click="showHistory = !showHistory"
              >
                <History class="h-3.5 w-3.5" />
                <span class="font-mono-num text-[10.5px]">{{ claudeStore.sortedSessions.value.length }}</span>
              </Button>

              <Button
                variant="ghost"
                size="icon-sm"
                class="h-7 w-7"
                :class="claudeStore.pipOpen.value ? 'bg-accent text-[var(--ll-marker)]' : ''"
                title="打开/关闭悬浮实时终端窗"
                aria-label="悬浮实时终端"
                @click="claudeStore.togglePip()"
              >
                <Terminal class="h-3.5 w-3.5" />
              </Button>

              <Button
                variant="ghost"
                size="icon-sm"
                class="hidden h-7 w-7 xl:inline-flex"
                :class="claudeStore.dockMode.value === 'docked' ? 'bg-accent text-[var(--ll-marker)]' : ''"
                :title="
                  claudeStore.dockMode.value === 'docked'
                    ? '当前为右侧停靠分栏，点击切换浮层抽屉'
                    : '停靠到右侧并排操作'
                "
                aria-label="切换停靠或浮层模式"
                @click="claudeStore.toggleDockMode()"
              >
                <PanelRight v-if="claudeStore.dockMode.value === 'docked'" class="h-3.5 w-3.5" />
                <Columns2 v-else class="h-3.5 w-3.5" />
              </Button>
            </template>

            <Button
              variant="ghost"
              size="icon-sm"
              class="h-7 w-7"
              :class="isFloatingLayout ? 'bg-accent text-[var(--ll-marker)]' : ''"
              :title="
                isFloatingLayout
                  ? '当前为独立悬浮窗（可拖拽/缩放），点击收回侧边栏'
                  : '弹出为独立悬浮窗（可自由拖拽、缩放，不遮挡主页面操作）'
              "
              aria-label="切换独立悬浮窗模式"
              @click="handleToggleFloating"
            >
              <PictureInPicture2 class="h-3.5 w-3.5" />
            </Button>

            <Button
              v-if="isFloatingLayout"
              variant="ghost"
              size="icon-sm"
              class="h-7 w-7"
              :title="floatingMinimized ? '展开悬浮聊天窗' : '收起为迷你悬浮条'"
              :aria-label="floatingMinimized ? '展开悬浮聊天窗' : '收起为迷你悬浮条'"
              @click="handleToggleFloatMinimized"
            >
              <Maximize2 v-if="floatingMinimized" class="h-3.5 w-3.5" />
              <Minimize2 v-else class="h-3.5 w-3.5" />
            </Button>

            <Button
              v-if="!(isFloatingLayout && floatingMinimized)"
              variant="ghost"
              size="icon-sm"
              class="h-7 w-7"
              title="打开 Claude AI 配置"
              aria-label="打开 Claude 配置"
              @click="handleOpenConfigPage"
            >
              <Settings2 class="h-3.5 w-3.5" />
            </Button>

            <Button
              variant="ghost"
              size="icon-sm"
              class="h-7 w-7"
              :title="isFloatingLayout ? '关闭悬浮窗' : '关闭 (Esc)'"
              aria-label="关闭 Claude 面板"
              @click="claudeStore.closeDrawer()"
            >
              <X class="h-3.5 w-3.5" />
            </Button>
          </div>
        </header>

        <template v-if="!(isFloatingLayout && floatingMinimized)">

        <!-- Bound Context Scope Strip -->
        <div
          :class="
            isLooseleaf
              ? 'shrink-0 border-b-[1.5px] border-[var(--ll-border)] bg-paper-2/55 px-3 py-2'
              : 'shrink-0 border-b border-border bg-muted/35 px-3 py-2'
          "
        >
          <div class="flex flex-wrap items-center justify-between gap-1.5">
            <div class="flex min-w-0 flex-wrap items-center gap-1.5">
              <span
                class="inline-flex max-w-full items-center gap-1 rounded-md border border-border bg-card px-2 py-0.5 text-[11.5px] font-medium text-ink shadow-xs"
              >
                <component :is="scopeIcon(activeScope.type)" class="h-3 w-3 shrink-0 text-[var(--ll-marker)]" />
                <span class="truncate">{{ shortScopeTag(activeScope) }}</span>
              </span>

              <InkBadge
                v-if="activeHostTierMeta"
                :status="activeHostTierMeta.badgeStatus"
                :label="activeHostTierMeta.shortLabel"
                size="xs"
              />
              <span
                v-if="activeHostPolicy?.permissionTier === 'full_access'"
                class="inline-flex items-center rounded border border-[var(--ds-purple-400)] bg-[var(--ds-purple-100)] px-1.5 py-0.5 text-[10px] font-medium text-[var(--ds-purple-900)]"
              >
                全授权常开
              </span>
              <Badge
                v-else-if="activeHostPolicy?.debugShellActive"
                variant="warn"
                size="xs"
              >
                临时调试已开
              </Badge>

              <span
                v-if="lastContextTokens > 0"
                class="inline-flex items-center rounded border border-border bg-card px-1.5 py-0.5 font-mono-num text-[10px] font-medium text-ink-muted"
                :title="`当前会话上下文占用约 ${lastContextTokens.toLocaleString()} tokens`"
              >
                {{ formatTokens(lastContextTokens) }} ctx
              </span>

              <!-- Compact Clickable AI Permissions Overview Pill -->
              <button
                v-if="permissionsSummary && permissionsSummary.totalTools > 0"
                type="button"
                class="inline-flex cursor-pointer items-center gap-1 rounded-full border border-border bg-card px-2 py-0.5 font-mono-num text-[10px] font-medium text-ink-muted transition-colors hover:border-[var(--ll-marker)] hover:bg-[var(--ll-marker-soft)]/45 hover:text-ink"
                :title="`AI 能力权限：自动 ${permissionsSummary.autoTools} · 审批 ${permissionsSummary.confirmTools} · 禁用 ${permissionsSummary.deniedTools} · 自定义命令 ${permissionsSummary.customAllowCount} · 点击前往权限与白名单中心`"
                @click="handleOpenPermissionsCenter"
              >
                <ShieldCheck class="h-3 w-3 shrink-0 text-status-ok" />
                <span class="whitespace-nowrap">
                  自动 {{ permissionsSummary.autoTools }} · 审批 {{ permissionsSummary.confirmTools }}
                  <template v-if="permissionsSummary.customAllowCount > 0">
                    · 自定义命令 {{ permissionsSummary.customAllowCount }}
                  </template>
                </span>
              </button>
            </div>

            <div class="flex shrink-0 items-center gap-1.5">
              <button
                v-if="canCompactSession"
                type="button"
                :disabled="claudeStore.isResponding.value || claudeStore.compactingSession.value"
                title="压缩当前对话上下文，节省 tokens 并保留关键信息"
                class="inline-flex cursor-pointer items-center gap-1 rounded-full border border-border bg-card px-2 py-0.5 text-[10.5px] font-medium text-ink-2 transition-colors hover:border-[var(--ll-marker)] hover:bg-[var(--ll-marker-soft)]/50 hover:text-[var(--ll-marker)] disabled:cursor-not-allowed disabled:opacity-50"
                @click="claudeStore.compactActiveSession()"
              >
                <Loader2
                  v-if="claudeStore.compactingSession.value"
                  class="h-3 w-3 shrink-0 animate-spin"
                />
                <Minimize2 v-else class="h-3 w-3 shrink-0" />
                <span class="whitespace-nowrap">
                  {{ claudeStore.compactingSession.value ? '压缩中…' : '压缩' }}
                </span>
              </button>

              <button
                v-if="isScopeMismatched"
                type="button"
                class="inline-flex cursor-pointer items-center gap-1 rounded border border-[var(--ll-marker-border)] bg-[var(--ll-marker-soft)] px-1.5 py-0.5 text-[10.5px] font-medium text-[var(--ll-marker)] transition-opacity hover:opacity-90"
                @click="handleCreateForCurrentPage"
              >
                <MessageSquarePlus class="h-3 w-3" />
                <span>切到当前页</span>
              </button>

              <!-- 1-Click Global AI Write Kill Switch Pill -->
              <button
                type="button"
                :aria-pressed="globalKillSwitchOn"
                :disabled="claudeStore.togglingKillSwitch.value"
                :title="
                  globalKillSwitchOn
                    ? '全局 AI 写权限已急停，点击恢复按主机授权运行'
                    : '一键关闭全局 AI 写权限与临时调试，仅保留只读排查'
                "
                class="inline-flex cursor-pointer items-center gap-1 rounded-full border px-2 py-0.5 text-[10.5px] font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-55"
                :class="
                  globalKillSwitchOn
                    ? 'border-[var(--ds-red-700)] bg-[var(--ds-red-700)] text-white hover:bg-[var(--ds-red-800)]'
                    : 'border-border bg-card text-ink-muted hover:border-[var(--ds-amber-400)] hover:bg-[var(--ds-amber-100)] hover:text-[var(--ds-amber-900)]'
                "
                @click="claudeStore.toggleGlobalWriteKillSwitch()"
              >
                <Loader2
                  v-if="claudeStore.togglingKillSwitch.value"
                  class="h-3 w-3 shrink-0 animate-spin"
                />
                <ShieldBan v-else-if="globalKillSwitchOn" class="h-3 w-3 shrink-0" />
                <ShieldAlert v-else class="h-3 w-3 shrink-0" />
                <span class="whitespace-nowrap">
                  {{ globalKillSwitchOn ? '已急停 · 点击恢复' : '急停写权限' }}
                </span>
              </button>
            </div>
          </div>

          <!-- Anti-cross-talk mismatch notice -->
          <div
            v-if="isScopeMismatched"
            class="mt-1.5 flex items-center justify-between gap-2 rounded border border-dashed border-[var(--ll-warn-border)] bg-status-warn-bg px-2 py-1 text-[11px] text-status-warn"
          >
            <span class="min-w-0 truncate">
              当前浏览「{{ shortScopeTag(currentPageScope) }}」，本会话锁定原上下文
            </span>
            <button
              v-if="activeScope.routePath"
              type="button"
              class="inline-flex shrink-0 cursor-pointer items-center gap-0.5 font-medium underline underline-offset-2"
              @click="handleJumpToOriginalScope"
            >
              <span>回原页</span>
              <ArrowUpRight class="h-3 w-3" />
            </button>
          </div>

          <!-- Slim Crimson Kill Switch Active Banner -->
          <div
            v-if="globalKillSwitchOn"
            role="status"
            class="mt-1.5 flex items-center gap-1.5 rounded border border-[var(--ds-red-400)] bg-[var(--ds-red-100)] px-2 py-1 text-[11px] font-medium text-[var(--ds-red-900)]"
          >
            <ShieldBan class="h-3.5 w-3.5 shrink-0 text-[var(--ds-red-700)]" />
            <span class="leading-snug">
              全局 AI 写权限已急停：当前仅允许只读排查，所有写操作与临时调试均会被拦截
            </span>
          </div>

          <!-- Subtle Dismissible Context Compaction Banner -->
          <div
            v-if="compactNotice"
            role="status"
            class="mt-1.5 flex items-center justify-between gap-2 rounded border border-[var(--ll-ok-border)] bg-status-ok-bg px-2 py-1 text-[11px] font-medium text-status-ok"
          >
            <span class="inline-flex min-w-0 items-center gap-1.5">
              <CheckCircle2 class="h-3.5 w-3.5 shrink-0" />
              <span class="truncate">{{ compactNotice }}</span>
            </span>
            <button
              type="button"
              class="inline-flex h-4 w-4 shrink-0 cursor-pointer items-center justify-center rounded opacity-75 transition-opacity hover:opacity-100"
              aria-label="关闭压缩提示"
              @click="claudeStore.dismissCompactNotice()"
            >
              <X class="h-3 w-3" />
            </button>
          </div>
        </div>

        <!-- Collapsible Session History + Search + Batch Cleanup Drawer -->
        <div
          v-if="showHistory"
          :class="
            isLooseleaf
              ? 'shrink-0 space-y-2 border-b-[1.5px] border-[var(--ll-border)] bg-paper/95 px-3 py-2.5'
              : 'shrink-0 space-y-2 border-b border-border bg-muted/25 px-3 py-2.5'
          "
        >
          <!-- Filter & Search Row -->
          <div class="flex items-center gap-1.5">
            <div class="inline-flex shrink-0 rounded-md border border-border bg-card p-0.5 text-[11px]">
              <button
                type="button"
                class="cursor-pointer rounded px-2 py-0.5 font-medium transition-colors"
                :class="
                  historyFilter === 'all'
                    ? 'bg-primary text-primary-foreground'
                    : 'text-ink-muted hover:text-ink'
                "
                @click="historyFilter = 'all'"
              >
                全部
              </button>
              <button
                type="button"
                :disabled="!currentHostIdForFilter"
                class="cursor-pointer rounded px-2 py-0.5 font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-45"
                :class="
                  historyFilter === 'host'
                    ? 'bg-primary text-primary-foreground'
                    : 'text-ink-muted hover:text-ink'
                "
                @click="historyFilter = 'host'"
              >
                当前主机
              </button>
            </div>

            <div class="relative min-w-0 flex-1">
              <Search class="pointer-events-none absolute top-1/2 left-2 h-3 w-3 -translate-y-1/2 text-ink-faint" />
              <input
                v-model="historyQuery"
                type="text"
                placeholder="搜索会话标题或主机…"
                class="h-7 w-full rounded-md border border-input bg-card pr-2 pl-6 text-xs text-foreground placeholder:text-muted-foreground focus:border-ring focus:outline-none"
              />
            </div>
          </div>

          <!-- Session List -->
          <div class="max-h-52 space-y-1 overflow-y-auto pr-0.5">
            <div
              v-if="claudeStore.loadingSessions.value && filteredSessions.length === 0"
              class="py-3 text-center text-xs text-ink-muted"
            >
              正在加载历史会话…
            </div>
            <div
              v-else-if="filteredSessions.length === 0"
              class="py-3 text-center text-xs text-ink-muted"
            >
              没有匹配的会话记录。
            </div>

            <div
              v-for="sess in filteredSessions"
              :key="sess.id"
              role="button"
              tabindex="0"
              class="group flex cursor-pointer items-center justify-between gap-2 rounded-md border px-2 py-1.5 text-left transition-colors"
              :class="
                sess.id === claudeStore.activeSessionId.value
                  ? 'border-[var(--ll-marker)] bg-[var(--ll-marker-soft)]/50 text-ink'
                  : 'border-border bg-card hover:bg-accent/50'
              "
              @click="handleSelectSession(sess.id)"
              @keydown.enter="handleSelectSession(sess.id)"
            >
              <div class="min-w-0 flex-1 space-y-0.5">
                <!-- Inline Rename Input -->
                <div
                  v-if="editingSessionId === sess.id"
                  class="flex items-center gap-1"
                  @click.stop
                >
                  <input
                    v-model="editingTitleDraft"
                    type="text"
                    class="h-6 min-w-0 flex-1 rounded border border-ring bg-background px-1.5 text-xs text-foreground focus:outline-none"
                    @keydown.enter.prevent="commitRename(sess.id)"
                    @keydown.esc.prevent="cancelRename"
                  />
                  <button
                    type="button"
                    class="inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded bg-primary text-primary-foreground"
                    title="保存标题"
                    @click="commitRename(sess.id)"
                  >
                    <Check class="h-3 w-3" />
                  </button>
                  <button
                    type="button"
                    class="inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded border border-border text-ink-muted"
                    title="取消"
                    @click="cancelRename"
                  >
                    <X class="h-3 w-3" />
                  </button>
                </div>

                <!-- Normal Session Title -->
                <div v-else class="flex items-center gap-1.5">
                  <component
                    :is="scopeIcon(sess.scopeType)"
                    class="h-3 w-3 shrink-0 text-ink-muted"
                  />
                  <span class="truncate text-xs font-medium text-ink">{{ sess.title }}</span>
                </div>

                <div class="flex flex-wrap items-center gap-1.5 text-[10px] text-ink-muted">
                  <Badge variant="outline" size="xs" mono class="h-4 px-1 text-[10px]">
                    {{ shortScopeTag(scopeFromSession(sess)) }}
                  </Badge>
                  <span class="font-mono-num">{{ sess.messageCount }} 消息</span>
                  <span v-if="sess.toolCallCount > 0" class="font-mono-num">
                    · {{ sess.toolCallCount }} 工具
                  </span>
                  <span>·</span>
                  <span class="font-mono-num">{{ formatTimeShort(sess.updatedAt) }}</span>
                </div>
              </div>

              <div v-if="editingSessionId !== sess.id" class="flex shrink-0 items-center gap-0.5">
                <button
                  type="button"
                  class="inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded text-ink-faint opacity-70 hover:bg-accent hover:text-ink group-hover:opacity-100"
                  title="重命名会话"
                  aria-label="重命名会话"
                  @click.stop="startRename(sess)"
                >
                  <Pencil class="h-3 w-3" />
                </button>
                <button
                  type="button"
                  class="inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded text-ink-faint opacity-70 hover:bg-status-danger-bg hover:text-status-danger group-hover:opacity-100"
                  title="删除该会话"
                  aria-label="删除该会话"
                  @click.stop="claudeStore.deleteSession(sess.id)"
                >
                  <Trash2 class="h-3 w-3" />
                </button>
              </div>
            </div>
          </div>

          <!-- Batch Cleanup Controls + Inline Confirmation -->
          <div class="space-y-1.5 border-t border-border/70 pt-2">
            <div class="flex flex-wrap items-center justify-between gap-1.5">
              <span class="text-[10.5px] text-ink-muted">历史清理（保留系统审计日志）：</span>
              <div class="flex flex-wrap items-center gap-1">
                <button
                  type="button"
                  class="cursor-pointer rounded border border-border bg-card px-1.5 py-0.5 text-[10.5px] text-ink-2 hover:border-status-warn hover:text-status-warn"
                  @click="requestCleanup('older_than_days', '清理 7 天前的所有历史会话', 7)"
                >
                  清理 7 天前
                </button>
                <button
                  type="button"
                  class="cursor-pointer rounded border border-border bg-card px-1.5 py-0.5 text-[10.5px] text-ink-2 hover:border-status-warn hover:text-status-warn"
                  @click="requestCleanup('older_than_days', '清理 30 天前的所有历史会话', 30)"
                >
                  清理 30 天前
                </button>
                <button
                  type="button"
                  class="cursor-pointer rounded border border-[var(--ll-danger-border)] bg-status-danger-bg/60 px-1.5 py-0.5 text-[10.5px] text-status-danger hover:bg-status-danger-bg"
                  @click="requestCleanup('all', '清空全部对话历史记录')"
                >
                  清空全部
                </button>
              </div>
            </div>

            <!-- Inline Confirmation Strip -->
            <div
              v-if="pendingCleanup"
              class="rounded-md border border-[var(--ll-warn-border)] bg-status-warn-bg p-2 text-[11px] text-ink"
            >
              <p class="font-medium text-status-warn">
                确认{{ pendingCleanup.label }}？
              </p>
              <p class="mt-0.5 text-[10.5px] text-ink-muted">
                仅删除 AI 对话记录与工具快照，系统运维审计日志将完整保留，不受任何影响。
              </p>
              <div class="mt-2 flex items-center justify-end gap-1.5">
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  :disabled="cleaningUp"
                  @click="pendingCleanup = null"
                >
                  取消
                </Button>
                <Button
                  type="button"
                  variant="destructive"
                  size="xs"
                  :disabled="cleaningUp"
                  @click="confirmCleanup"
                >
                  <Loader2 v-if="cleaningUp" class="h-3 w-3 animate-spin" />
                  <span>确认清理</span>
                </Button>
              </div>
            </div>
          </div>
        </div>

        <!-- Messages Stream -->
        <div
          ref="messagesEl"
          class="ll-paper-canvas min-h-0 flex-1 space-y-3 overflow-y-auto px-3.5 py-3"
        >
          <!-- Setup guidance when API Key not configured yet -->
          <div
            v-if="claudeStore.hasBootstrapped.value && !claudeStore.isConfigured.value && !claudeStore.loadingConfig.value"
            class="space-y-2 rounded-lg border border-[var(--ll-warn-border)] bg-status-warn-bg/70 p-3 text-xs"
          >
            <div class="flex items-start gap-2">
              <AlertTriangle class="mt-0.5 h-4 w-4 shrink-0 text-status-warn" />
              <div class="min-w-0 space-y-1">
                <p class="font-semibold text-ink">尚未配置 Claude API Key</p>
                <p class="text-[11.5px] leading-relaxed text-ink-2">
                  配置 API Key（支持 Anthropic 或兼容中转）后即可开始排障、审批执行变更并实时查看终端输出。
                </p>
              </div>
            </div>
            <div class="flex justify-end">
              <Button type="button" size="xs" @click="handleOpenConfigPage">
                <Settings2 class="h-3 w-3" />
                <span>前往配置 Claude API</span>
              </Button>
            </div>
          </div>

          <!-- Loading active session spinner -->
          <div
            v-if="claudeStore.loadingActiveSession.value && (!activeSession || activeSession.messages.length === 0)"
            class="flex items-center justify-center gap-2 py-8 text-xs text-ink-muted"
          >
            <Loader2 class="h-4 w-4 animate-spin" />
            <span>正在加载会话记录…</span>
          </div>

          <!-- Empty State -->
          <div
            v-else-if="!activeSession || activeSession.messages.length === 0"
            class="space-y-3 rounded-lg border border-dashed border-border bg-card p-3.5 shadow-xs"
          >
            <div class="space-y-1">
              <p class="font-hand text-[14px] font-semibold text-ink">
                已就绪 · {{ shortScopeTag(activeScope) }}
              </p>
              <p class="text-[11.5px] leading-relaxed text-ink-muted">
                输入问题开始排障，或点击下方快捷提问。
              </p>
            </div>
            <InkDivider seed="claude-empty-div" label="快速开始排查" />
            <div class="flex flex-col gap-1.5">
              <button
                v-for="prompt in suggestedPrompts"
                :key="prompt"
                type="button"
                :disabled="claudeStore.isResponding.value"
                class="flex cursor-pointer items-center justify-between gap-2 rounded-md border border-border bg-muted/35 px-2.5 py-2 text-left text-xs text-ink-2 transition-colors hover:bg-accent hover:text-foreground disabled:opacity-50"
                @click="handleSend(prompt)"
              >
                <span>{{ prompt }}</span>
                <ArrowUpRight class="h-3.5 w-3.5 shrink-0 text-ink-muted" />
              </button>
            </div>
          </div>

          <!-- Message Thread -->
          <template v-else>
            <article
              v-for="msg in activeSession.messages"
              :key="msg.id"
              class="flex flex-col gap-1"
              :class="msg.role === 'user' ? 'items-end' : 'items-start'"
            >
              <div class="flex items-center gap-1.5 px-0.5 text-[10px] text-ink-muted">
                <span class="font-hand text-[11px] font-semibold text-ink-2">
                  {{ msg.role === 'user' ? '我' : 'Claude AI' }}
                </span>
                <span class="font-mono-num">{{ formatTimeShort(msg.createdAt) }}</span>
                <span v-if="msg.role === 'assistant' && msg.model" class="font-mono-num text-ink-faint">
                  · {{ msg.model }}
                </span>
              </div>

              <!-- User Bubble -->
              <div
                v-if="msg.role === 'user'"
                :class="
                  isLooseleaf
                    ? 'll-ink-shadow-sm max-w-[88%] whitespace-pre-wrap break-words rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-paper-2 px-3 py-2 text-xs leading-relaxed text-ink'
                    : 'max-w-[88%] whitespace-pre-wrap break-words rounded-lg bg-primary px-3 py-2 text-xs leading-relaxed text-primary-foreground shadow-xs'
                "
              >
                {{ msg.content }}
              </div>

              <!-- Assistant Card -->
              <div
                v-else
                :class="
                  isLooseleaf
                    ? 'll-surface-paper ll-ink-shadow w-full space-y-2.5 rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] px-3 py-2.5 text-xs leading-relaxed text-ink-2'
                    : 'w-full space-y-2.5 rounded-lg border border-border bg-card px-3 py-2.5 text-xs leading-relaxed text-ink-2 shadow-xs'
                "
              >
                <!-- Chronological Interleaved Segments (Thinking -> Tool Cards -> Thinking -> Markdown Text) -->
                <template
                  v-for="seg in buildAssistantSegments(msg)"
                  :key="seg.key"
                >
                  <!-- In-place Collapsible Thinking Segment (stays right where it happened; never teleports/disappears) -->
                  <div
                    v-if="seg.kind === 'thinking' && showThinkingSetting"
                    class="overflow-hidden rounded-md border border-border/80 bg-muted/35"
                  >
                    <button
                      type="button"
                      class="flex w-full cursor-pointer items-center justify-between gap-2 px-2.5 py-1.5 text-left text-[11px] font-medium text-ink-muted hover:text-ink"
                      @click="toggleThinking(seg.key, isThinkingSegmentExpanded(msg, seg))"
                    >
                      <span class="inline-flex items-center gap-1.5">
                        <Brain class="h-3.5 w-3.5 text-[var(--ll-marker)]" />
                        <span
                          v-if="msg.status === 'streaming' && seg.isLatest && msg.streamPhase === 'thinking'"
                        >
                          正在思考…
                        </span>
                        <span v-else>思考过程</span>
                        <Loader2
                          v-if="msg.status === 'streaming' && seg.isLatest && msg.streamPhase === 'thinking'"
                          class="h-3 w-3 animate-spin text-[var(--ll-marker)]"
                        />
                        <span v-else class="font-mono-num text-[10px] text-ink-faint">
                          ({{ seg.content.length }} 字)
                        </span>
                      </span>
                      <span class="inline-flex items-center gap-1.5">
                        <span
                          v-if="
                            msg.status === 'streaming' &&
                            seg.isLatest &&
                            msg.streamPhase === 'thinking' &&
                            formatPhaseElapsed(msg.streamPhaseStartedAt)
                          "
                          class="font-mono-num text-[10px] text-ink-faint"
                        >
                          {{ formatPhaseElapsed(msg.streamPhaseStartedAt) }}
                        </span>
                        <ChevronDown
                          v-if="isThinkingSegmentExpanded(msg, seg)"
                          class="h-3.5 w-3.5"
                        />
                        <ChevronRight v-else class="h-3.5 w-3.5" />
                      </span>
                    </button>

                    <div
                      v-if="isThinkingSegmentExpanded(msg, seg)"
                      class="max-h-48 overflow-y-auto whitespace-pre-wrap break-words border-t border-border/70 px-2.5 py-2 text-[11px] leading-relaxed text-ink-muted"
                    >
                      {{ seg.content }}
                    </div>
                  </div>

                  <!-- Tool Call Group Segment -->
                  <div v-else-if="seg.kind === 'tools'" class="space-y-2">
                    <div
                      v-for="tc in seg.toolCalls"
                      :key="tc.id"
                      class="overflow-hidden rounded-md border bg-muted/20"
                      :class="
                        tc.status === 'pending_approval'
                          ? 'border-[var(--ll-warn-border)]'
                          : tc.status === 'error' || tc.status === 'blocked'
                            ? 'border-[var(--ll-danger-border)]'
                            : 'border-border'
                      "
                    >
                      <!-- Tool Header: Clean 2-row layout (Line 1: Name/Category/Host + right actions; Line 2: Summary + unbroken status·ms) -->
                      <div class="space-y-1 px-2.5 py-2">
                        <div class="flex items-start justify-between gap-2">
                          <button
                            type="button"
                            class="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left"
                            @click="toggleToolExpanded(tc.id)"
                          >
                            <Loader2
                              v-if="tc.status === 'running'"
                              class="h-3.5 w-3.5 shrink-0 animate-spin text-[var(--ll-marker)]"
                            />
                            <Clock
                              v-else-if="tc.status === 'pending_approval'"
                              class="h-3.5 w-3.5 shrink-0 text-status-warn"
                            />
                            <CheckCircle2
                              v-else-if="tc.status === 'success'"
                              class="h-3.5 w-3.5 shrink-0 text-status-ok"
                            />
                            <Ban
                              v-else-if="tc.status === 'rejected'"
                              class="h-3.5 w-3.5 shrink-0 text-status-warn"
                            />
                            <ShieldBan
                              v-else-if="tc.status === 'blocked'"
                              class="h-3.5 w-3.5 shrink-0 text-status-danger"
                            />
                            <XCircle
                              v-else
                              class="h-3.5 w-3.5 shrink-0 text-status-danger"
                            />

                            <div class="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
                              <template v-if="getToolDisplayMeta(tc.toolName)">
                                <component
                                  :is="getToolDisplayMeta(tc.toolName)!.icon"
                                  class="h-3 w-3 shrink-0 text-ink-muted"
                                />
                                <span class="text-[11.5px] font-semibold text-ink">
                                  {{ getToolDisplayMeta(tc.toolName)!.label }}
                                </span>
                                <span class="rounded bg-muted/70 px-1 py-[0.5px] font-mono-num text-[9.5px] text-ink-muted">
                                  {{ tc.toolName }}
                                </span>
                              </template>
                              <span v-else class="font-mono-num text-[11px] font-semibold text-ink break-all">
                                {{ tc.toolName }}
                              </span>
                              <span
                                class="shrink-0 rounded border px-1 py-[0.5px] text-[9.5px] font-medium leading-tight"
                                :class="toolCategoryBadge(tc.category).cls"
                              >
                                {{ toolCategoryBadge(tc.category).label }}
                              </span>
                              <span
                                v-if="tc.hostName || tc.hostId"
                                class="max-w-[150px] shrink-0 truncate rounded bg-secondary px-1.5 py-[0.5px] font-mono-num text-[10px] text-ink-2"
                                :title="tc.hostName || tc.hostId"
                              >
                                {{ tc.hostName || tc.hostId }}
                              </span>
                            </div>
                          </button>

                          <div class="flex shrink-0 items-center gap-1">
                            <!-- Open in Live Terminal PiP (strictly driven by backend executionMode === 'ssh') -->
                            <button
                              v-if="tc.executionMode === 'ssh'"
                              type="button"
                              class="inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded border border-border bg-card px-1.5 text-[10.5px] font-medium text-ink-2 transition-colors hover:border-[var(--ll-marker)] hover:text-[var(--ll-marker)]"
                              title="在悬浮实时终端窗中查看/跟播输出"
                              @click="handleOpenToolInPip(tc)"
                            >
                              <Terminal class="h-3 w-3 shrink-0" />
                              <span class="whitespace-nowrap">直播终端</span>
                            </button>

                            <button
                              type="button"
                              class="inline-flex h-6 w-5 shrink-0 cursor-pointer items-center justify-center rounded text-ink-muted hover:bg-accent hover:text-ink"
                              :aria-label="isToolExpanded(tc.id) ? '收起工具输出' : '展开工具输出'"
                              @click="toggleToolExpanded(tc.id)"
                            >
                              <ChevronDown v-if="isToolExpanded(tc.id)" class="h-3.5 w-3.5" />
                              <ChevronRight v-else class="h-3.5 w-3.5" />
                            </button>
                          </div>
                        </div>

                        <!-- Row 2: Unbroken Status/Latency + Readable Summary (line-clamp-2 break-words, never mid-number truncate) -->
                        <button
                          type="button"
                          class="flex w-full cursor-pointer items-baseline justify-between gap-2 pl-5 text-left"
                          @click="toggleToolExpanded(tc.id)"
                        >
                          <p class="min-w-0 flex-1 line-clamp-2 break-words text-[11px] leading-snug text-ink-muted">
                            {{ tc.summary }}
                          </p>
                          <span
                            class="shrink-0 whitespace-nowrap font-mono-num text-[10px] font-medium"
                            :class="toolStatusClass(tc.status)"
                          >
                            {{ toolStatusLabel(tc.status) }}<template v-if="typeof tc.durationMs === 'number'"> · {{ tc.durationMs }}ms</template>
                          </span>
                        </button>
                      </div>

                      <!-- Interactive 1-Click Web SSH Launch Strip (typed backend uiAction) -->
                      <div
                        v-if="tc.uiAction?.type === 'open_web_ssh'"
                        class="space-y-1.5 border-t border-border/70 bg-card/85 px-2.5 py-2"
                      >
                        <div class="flex flex-wrap items-center justify-between gap-1.5">
                          <span class="inline-flex items-center gap-1 text-[11px] font-medium text-ink">
                            <Terminal class="h-3 w-3 text-[var(--ll-marker)]" />
                            <span>交互式 Web SSH 入口</span>
                          </span>
                          <span
                            v-if="tc.uiAction.initialCommand"
                            class="inline-flex items-center gap-1 rounded border border-border bg-secondary/80 px-1.5 py-0.5 font-mono-num text-[10px] text-ink-2"
                          >
                            <span>建议命令:</span>
                            <code class="font-semibold text-ink">{{ tc.uiAction.initialCommand }}</code>
                          </span>
                        </div>

                        <p
                          v-if="!tc.uiAction.webSshPluginEnabled"
                          class="text-[11px] text-status-warn"
                        >
                          「SSH 网页终端」插件当前未启用，请在插件设置中启用后使用。
                        </p>

                        <div
                          v-else-if="tc.uiAction.targets.length > 0"
                          class="flex flex-wrap items-center gap-1.5"
                        >
                          <template
                            v-for="target in tc.uiAction.targets"
                            :key="target.hostId"
                          >
                            <button
                              v-if="target.ready"
                              type="button"
                              :title="target.sshTarget ? `前往 ${target.sshTarget} 交互式终端` : `打开 ${target.hostName} SSH 终端`"
                              class="inline-flex cursor-pointer items-center gap-1.5 rounded-md border border-[var(--ll-marker-border)] bg-[var(--ll-marker-soft)] px-2 py-1 text-[11px] font-medium text-[var(--ll-marker)] transition-colors hover:bg-[var(--ll-marker)] hover:text-[var(--ll-marker-fg)]"
                              @click="handleOpenWebSshTarget(target, tc.uiAction.initialCommand)"
                            >
                              <Terminal class="h-3 w-3 shrink-0" />
                              <span>打开 {{ target.hostName }} SSH 终端</span>
                              <ArrowUpRight class="h-3 w-3 shrink-0 opacity-75" />
                            </button>

                            <span
                              v-else
                              class="inline-flex items-center gap-1 rounded-md border border-dashed border-border bg-muted/50 px-2 py-1 text-[11px] text-ink-muted"
                              :title="target.reasonLabel || target.reason || '暂不可用'"
                            >
                              <AlertTriangle class="h-3 w-3 shrink-0 text-status-warn" />
                              <span>{{ target.hostName }}</span>
                              <span v-if="target.reasonLabel || target.reason" class="text-[10px] opacity-80">({{ target.reasonLabel || target.reason }})</span>
                            </span>
                          </template>
                        </div>
                      </div>

                      <!-- Inline Diff Approval Card (when pending_approval or matching pending approval) -->
                      <div
                        v-if="
                          tc.status === 'pending_approval' ||
                          (findApprovalForTool(tc) && findApprovalForTool(tc)?.status === 'pending')
                        "
                        class="border-t border-[var(--ll-warn-border)] bg-status-warn-bg/50 p-2.5"
                      >
                        <div class="mb-2 flex items-center justify-between gap-2">
                          <span class="inline-flex items-center gap-1.5 text-[11.5px] font-semibold text-status-warn">
                            <ShieldAlert class="h-3.5 w-3.5 shrink-0" />
                            <span>写前审批 · 请确认以下变更</span>
                          </span>
                          <span
                            v-if="getToolDiff(tc, findApprovalForTool(tc))"
                            class="font-mono-num text-[10.5px]"
                          >
                            <span class="text-[var(--ds-green-900)]">
                              +{{ getToolDiff(tc, findApprovalForTool(tc))!.added }}
                            </span>
                            <span class="mx-1 text-ink-faint">/</span>
                            <span class="text-[var(--ds-red-900)]">
                              -{{ getToolDiff(tc, findApprovalForTool(tc))!.removed }}
                            </span>
                          </span>
                        </div>

                        <!-- Red / Green Unified Line Diff -->
                        <div
                          v-if="getToolDiff(tc, findApprovalForTool(tc))"
                          class="max-h-56 overflow-auto rounded-md border border-white/10 bg-[#131316] font-mono-num text-[11px] leading-[1.45] text-[#ededed]"
                        >
                          <div
                            v-for="(line, dIdx) in getToolDiff(tc, findApprovalForTool(tc))!.lines"
                            :key="dIdx"
                            class="flex px-2 whitespace-pre"
                            :class="
                              line.type === 'add'
                                ? 'bg-[#46a758]/20 text-[#62c073]'
                                : line.type === 'del'
                                  ? 'bg-[#e5484d]/20 text-[#ff6166]'
                                  : 'text-[#a1a1a1]'
                            "
                          >
                            <span class="w-8 shrink-0 select-none pr-2 text-right opacity-55">
                              {{ line.oldLine ?? '' }}
                            </span>
                            <span class="w-8 shrink-0 select-none pr-2 text-right opacity-55">
                              {{ line.newLine ?? '' }}
                            </span>
                            <span class="w-4 shrink-0 select-none font-bold">
                              {{ line.type === 'add' ? '+' : line.type === 'del' ? '-' : ' ' }}
                            </span>
                            <span class="flex-1">{{ line.text }}</span>
                          </div>
                        </div>

                        <!-- Readable Structured Parameter Preview (DNS / Baota, PEM-redacted) -->
                        <div
                          v-else-if="
                            extractToolParamPreview(
                              tc.toolName,
                              findApprovalForTool(tc)?.argsJson || tc.argsJson,
                            ).length > 0
                          "
                          class="space-y-1 rounded border border-border bg-card p-2 text-[11px]"
                        >
                          <div
                            v-for="row in extractToolParamPreview(
                              tc.toolName,
                              findApprovalForTool(tc)?.argsJson || tc.argsJson,
                            )"
                            :key="row.label"
                            class="flex items-baseline gap-2"
                          >
                            <span class="w-16 shrink-0 text-ink-muted">{{ row.label }}</span>
                            <span
                              class="min-w-0 flex-1 break-all text-ink"
                              :class="row.mono ? 'font-mono-num' : ''"
                            >
                              {{ row.value }}
                            </span>
                          </div>
                        </div>

                        <!-- Structured Action Payload fallback when no file diff (PEM-redacted) -->
                        <pre
                          v-else-if="findApprovalForTool(tc)?.argsJson || tc.argsJson"
                          class="max-h-40 overflow-auto whitespace-pre-wrap break-all rounded border border-border bg-card p-2 font-mono-num text-[11px] text-ink"
                        >{{ formatArgsPretty(findApprovalForTool(tc)?.argsJson || tc.argsJson) }}</pre>

                        <div
                          v-if="findApprovalForTool(tc)?.id || tc.approvalId"
                          class="mt-2.5 flex items-center justify-end gap-2"
                        >
                          <Button
                            type="button"
                            variant="destructive-outline"
                            size="xs"
                            :disabled="
                              Boolean(
                                claudeStore.decidingApprovalIds.value[
                                  findApprovalForTool(tc)?.id || tc.approvalId || ''
                                ],
                              )
                            "
                            @click="
                              claudeStore.decideApproval(
                                findApprovalForTool(tc)?.id || tc.approvalId || '',
                                'reject',
                              )
                            "
                          >
                            <Ban class="h-3 w-3" />
                            <span>拒绝</span>
                          </Button>
                          <Button
                            type="button"
                            variant="default"
                            size="xs"
                            :disabled="
                              Boolean(
                                claudeStore.decidingApprovalIds.value[
                                  findApprovalForTool(tc)?.id || tc.approvalId || ''
                                ],
                              )
                            "
                            @click="
                              claudeStore.decideApproval(
                                findApprovalForTool(tc)?.id || tc.approvalId || '',
                                'approve',
                              )
                            "
                          >
                            <Loader2
                              v-if="
                                claudeStore.decidingApprovalIds.value[
                                  findApprovalForTool(tc)?.id || tc.approvalId || ''
                                ]
                              "
                              class="h-3 w-3 animate-spin"
                            />
                            <Check v-else class="h-3 w-3" />
                            <span>批准执行</span>
                          </Button>
                        </div>
                      </div>

                      <!-- Collapsible Output & Backup Details -->
                      <div
                        v-if="isToolExpanded(tc.id)"
                        class="space-y-1.5 border-t border-border/70 bg-card/70 p-2"
                      >
                        <div v-if="tc.backupPath" class="flex items-center gap-1.5 text-[10.5px] text-status-ok">
                          <Wrench class="h-3 w-3 shrink-0" />
                          <span class="font-mono-num truncate">自动备份：{{ tc.backupPath }}</span>
                        </div>

                        <pre
                          v-if="tc.output"
                          class="max-h-52 overflow-auto whitespace-pre-wrap break-all rounded-md border border-white/10 bg-[#131316] p-2 font-mono-num text-[11px] leading-snug text-[#ededed]"
                        >{{ redactSensitiveString(tc.output) }}</pre>
                        <p v-else class="text-[11px] text-ink-faint">（暂无文本输出）</p>

                        <p v-if="tc.truncated" class="text-[10.5px] text-status-warn">
                          输出较长已自动截断保存；完整实时流可在悬浮终端或审计详情查看。
                        </p>
                      </div>
                    </div>
                  </div>

                  <!-- Markdown Text Segment -->
                  <div v-else-if="seg.kind === 'text'" class="space-y-1.5">
                    <template
                      v-for="(block, idx) in parseMessageBlocksCached(seg.content, msg.status === 'streaming')"
                      :key="`${seg.key}:${idx}`"
                    >
                      <h4
                        v-if="block.type === 'heading'"
                        :class="[
                          'pt-1 font-semibold text-ink',
                          (block.headingLevel ?? 3) <= 2 ? 'text-[13px]' : 'text-[12px]',
                        ]"
                        v-html="block.lines[0]"
                      />

                      <hr
                        v-else-if="block.type === 'hr'"
                        class="my-1.5 border-border/70"
                      />

                      <div
                        v-else-if="block.type === 'table'"
                        :class="
                          isLooseleaf
                            ? 'my-2 overflow-x-auto rounded-[5px] border-[1.5px] border-[var(--ll-border)] bg-surface'
                            : 'my-2 overflow-x-auto rounded-md border border-border bg-card'
                        "
                      >
                        <table class="w-full border-collapse text-left text-[11px] leading-snug">
                          <thead>
                            <tr
                              :class="
                                isLooseleaf
                                  ? 'border-b-[1.5px] border-[var(--ll-border)] bg-paper-2/80 text-ink'
                                  : 'border-b border-border bg-muted/60 text-ink'
                              "
                            >
                              <th
                                v-for="(cell, cIdx) in block.headers ?? []"
                                :key="cIdx"
                                class="whitespace-nowrap px-2.5 py-1.5 font-semibold"
                                :class="tableAlignClass(block.alignments?.[cIdx])"
                                v-html="cell"
                              />
                            </tr>
                          </thead>
                          <tbody class="divide-y divide-border/70">
                            <tr
                              v-for="(row, rIdx) in block.rows ?? []"
                              :key="rIdx"
                              class="transition-colors odd:bg-transparent even:bg-muted/20 hover:bg-accent/40"
                            >
                              <td
                                v-for="(cell, cIdx) in row"
                                :key="cIdx"
                                class="px-2.5 py-1.5 align-top text-ink-2"
                                :class="tableAlignClass(block.alignments?.[cIdx])"
                                v-html="cell"
                              />
                            </tr>
                          </tbody>
                        </table>
                      </div>

                      <div
                        v-else-if="block.type === 'code'"
                        class="overflow-hidden rounded-md border border-white/10 bg-[#131316] text-[#ededed]"
                      >
                        <div class="flex items-center justify-between border-b border-white/10 bg-[#1b1b1f] px-2.5 py-1 text-[10px] text-[#a1a1a1]">
                          <span class="font-mono-num">{{ block.lang }}</span>
                          <button
                            type="button"
                            class="inline-flex cursor-pointer items-center gap-1 rounded px-1.5 py-0.5 text-[10px] transition-colors hover:bg-white/10 hover:text-[#ededed]"
                            @click="copyCodeBlock(block.rawCode ?? '', `${seg.key}:${idx}`)"
                          >
                            <Check v-if="copiedCodeKey === `${seg.key}:${idx}`" class="h-3 w-3 text-[#62c073]" />
                            <Copy v-else class="h-3 w-3" />
                            <span>{{ copiedCodeKey === `${seg.key}:${idx}` ? '已复制' : '复制' }}</span>
                          </button>
                        </div>
                        <pre class="max-h-72 overflow-x-auto p-2.5 font-mono-num text-[11px] leading-relaxed"><code>{{ block.rawCode }}</code></pre>
                      </div>

                      <ul v-else-if="block.type === 'list'" class="list-disc space-y-1 pl-4">
                        <li v-for="(line, lIdx) in block.lines" :key="lIdx" v-html="line" />
                      </ul>

                      <ol
                        v-else-if="block.type === 'ordered-list'"
                        :start="block.start ?? 1"
                        class="list-decimal space-y-1 pl-5"
                      >
                        <li v-for="(line, lIdx) in block.lines" :key="lIdx" v-html="line" />
                      </ol>

                      <blockquote
                        v-else-if="block.type === 'quote'"
                        class="font-mono-num space-y-0.5 rounded-md border border-border border-l-2 border-l-[var(--ll-border-strong)] bg-muted/60 px-2.5 py-1.5 text-[11px] text-ink-2"
                      >
                        <div
                          v-for="(line, lIdx) in block.lines"
                          :key="lIdx"
                          class="break-all"
                          v-html="line"
                        />
                      </blockquote>

                      <p
                        v-else
                        v-for="(line, lIdx) in block.lines"
                        :key="lIdx"
                        class="break-words"
                        v-html="line"
                      />
                    </template>
                  </div>
                </template>

                <!-- Live waiting / analyzing / connecting indicator (eliminates dead gap after tools complete) -->
                <div
                  v-if="
                    msg.status === 'streaming' &&
                    !hasActiveToolCall(msg) &&
                    (
                      (msg.toolCalls.length > 0 && msg.streamPhase === 'analyzing') ||
                      (msg.streamPhase === 'thinking' && !showThinkingSetting) ||
                      (!msg.content && msg.toolCalls.length === 0 && !msg.thinkingText)
                    )
                  "
                  class="flex items-center justify-between gap-2 rounded-md border border-border/60 bg-muted/25 px-2.5 py-1.5 text-[11.5px] text-ink-muted"
                >
                  <span class="inline-flex items-center gap-2">
                    <Loader2 class="h-3.5 w-3.5 shrink-0 animate-spin text-[var(--ll-marker)]" />
                    <span v-if="msg.streamPhase === 'thinking'">
                      正在深度思考…
                    </span>
                    <span v-else-if="msg.toolCalls.length > 0">
                      工具执行完毕，正在分析结果并思考…
                    </span>
                    <span v-else>
                      正在分析上下文…
                    </span>
                  </span>
                  <span
                    v-if="formatPhaseElapsed(msg.streamPhaseStartedAt)"
                    class="shrink-0 font-mono-num text-[10.5px] text-ink-faint"
                  >
                    {{ formatPhaseElapsed(msg.streamPhaseStartedAt) }}
                  </span>
                </div>

                <!-- Error / Cancelled Banner -->
                <div
                  v-if="msg.status === 'error' || msg.status === 'cancelled'"
                  class="flex items-start gap-1.5 rounded-md border px-2.5 py-1.5 text-[11px]"
                  :class="
                    msg.status === 'cancelled'
                      ? 'border-[var(--ll-warn-border)] bg-status-warn-bg text-status-warn'
                      : 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
                  "
                >
                  <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
                  <span class="min-w-0 break-words">
                    {{ msg.errorMessage || (msg.status === 'cancelled' ? '已中断本次执行' : '执行出现错误') }}
                  </span>
                </div>

                <!-- Token stats footer -->
                <div
                  v-if="msg.status === 'done' && (msg.inputTokens || msg.outputTokens)"
                  class="flex items-center justify-end gap-2 border-t border-border/50 pt-1.5 font-mono-num text-[10px] text-ink-faint"
                >
                  <span>输入 {{ formatTokens(msg.inputTokens) }}</span>
                  <span>·</span>
                  <span>输出 {{ formatTokens(msg.outputTokens) }}</span>
                </div>
              </div>
            </article>
          </template>
        </div>

        <!-- Bottom Composer + Per-Session Model & Thinking Quick Selectors -->
        <div
          :class="
            isLooseleaf
              ? 'shrink-0 space-y-2 border-t-[1.5px] border-[var(--ll-border)] bg-paper-2/85 px-3 py-2.5'
              : 'shrink-0 space-y-2 border-t border-border bg-muted/30 px-3 py-2.5'
          "
        >
          <form class="flex items-end gap-2" @submit.prevent="handleSend()">
            <textarea
              v-model="draft"
              rows="2"
              placeholder="输入运维排查或修复指令（Enter 发送，Shift+Enter 换行）…"
              :disabled="claudeStore.isResponding.value"
              :class="
                isLooseleaf
                  ? 'll-ink-shadow-sm min-h-[52px] max-h-32 flex-1 resize-none rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-surface px-2.5 py-2 text-xs leading-relaxed text-ink placeholder:text-ink-faint focus:border-[var(--ll-marker)] focus:outline-none disabled:opacity-60'
                  : 'min-h-[52px] max-h-32 flex-1 resize-none rounded-md border border-input bg-card px-2.5 py-2 text-xs leading-relaxed text-foreground placeholder:text-muted-foreground shadow-xs focus:border-ring focus:outline-none focus:ring-2 focus:ring-ring/20 disabled:opacity-60'
              "
              @keydown="handleKeydown"
            />

            <!-- Interrupt button while streaming -->
            <Button
              v-if="claudeStore.isResponding.value"
              type="button"
              variant="destructive"
              size="default"
              class="h-[52px] shrink-0 px-3"
              title="立即中断当前 AI 执行与工具调用"
              @click="claudeStore.cancelStreaming()"
            >
              <Pause class="h-3.5 w-3.5" />
              <span>中断</span>
            </Button>

            <!-- Send button -->
            <Button
              v-else
              type="submit"
              variant="default"
              size="default"
              class="h-[52px] shrink-0 px-3"
              :disabled="!draft.trim()"
            >
              <SendHorizontal class="h-3.5 w-3.5" />
              <span>发送</span>
            </Button>
          </form>

          <!-- Composer Footer: Model + Live Refresh + Starry Thinking Effort Popover -->
          <div data-thinking-popover class="relative flex flex-wrap items-center justify-between gap-2 text-[11px]">
            <div class="flex min-w-0 flex-wrap items-center gap-1.5">
              <div class="inline-flex min-w-0 items-center gap-1">
                <select
                  :value="effectiveModel"
                  :disabled="claudeStore.isResponding.value"
                  aria-label="选择会话模型"
                  class="h-6 max-w-[175px] cursor-pointer truncate rounded border border-border bg-card px-1.5 font-mono-num text-[11px] text-ink focus:border-ring focus:outline-none disabled:opacity-50"
                  @change="handleModelChange(($event.target as HTMLSelectElement).value)"
                >
                  <option v-if="modelOptions.length === 0" value="" disabled>
                    {{ claudeStore.fetchingModels.value ? '正在获取模型…' : '暂无模型（点右侧拉取）' }}
                  </option>
                  <option v-for="m in modelOptions" :key="m" :value="m">
                    {{ m }}
                  </option>
                </select>
                <button
                  type="button"
                  :disabled="claudeStore.fetchingModels.value || claudeStore.isResponding.value"
                  class="inline-flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded border border-border bg-card text-ink-muted transition-colors hover:border-[var(--ll-marker)] hover:text-[var(--ll-marker)] disabled:cursor-not-allowed disabled:opacity-45"
                  title="在线拉取接口最新可用模型列表"
                  aria-label="拉取最新模型"
                  @click="handleRefreshModelsInDrawer"
                >
                  <RefreshCw
                    class="h-3 w-3"
                    :class="claudeStore.fetchingModels.value ? 'animate-spin text-[var(--ll-marker)]' : ''"
                  />
                </button>
              </div>

              <!-- Starry Thinking Effort Popover Trigger -->
              <button
                type="button"
                :disabled="claudeStore.isResponding.value"
                :aria-expanded="showThinkingPopover"
                :title="`思考：${activeThinkingMeta.label}（${activeThinkingMeta.hint}）`"
                class="inline-flex h-6 cursor-pointer items-center gap-1 rounded-full border px-2 text-[11px] font-medium transition-all disabled:cursor-not-allowed disabled:opacity-50"
                :class="
                  effectiveThinking === 'max' || effectiveThinking === 'high'
                    ? 'border-[var(--ds-blue-400)] bg-[var(--ds-blue-100)] text-[var(--ds-blue-900)] hover:border-[var(--ds-blue-700)]'
                    : effectiveThinking === 'medium' || effectiveThinking === 'low'
                      ? 'border-[var(--ds-gray-alpha-500)] bg-[var(--ds-gray-100)] text-foreground hover:border-[var(--ds-gray-alpha-600)]'
                      : 'border-border bg-card text-ink-muted hover:text-ink'
                "
                @click="showThinkingPopover = !showThinkingPopover"
              >
                <Sparkles class="h-3 w-3 shrink-0" />
                <span>思考 · {{ activeThinkingMeta.label }}</span>
              </button>
            </div>

            <span class="hidden text-[10px] text-ink-faint sm:inline">
              Ctrl/⌘+J 开关
            </span>

            <!-- Full-width Anchored Starry Effort Popover Card (never clips inside 440px docked pane) -->
            <Transition
              enter-active-class="transition duration-140 ease-out"
              enter-from-class="translate-y-1.5 scale-95 opacity-0"
              enter-to-class="translate-y-0 scale-100 opacity-100"
              leave-active-class="transition duration-100 ease-in"
              leave-from-class="translate-y-0 scale-100 opacity-100"
              leave-to-class="translate-y-1 scale-95 opacity-0"
            >
              <div
                v-if="showThinkingPopover"
                class="absolute inset-x-0 bottom-full z-20 mb-2 rounded-xl shadow-[var(--ds-shadow-menu)]"
              >
                <ThinkingEffortSlider
                  :model-value="effectiveThinking"
                  :model-label="effectiveModel"
                  compact
                  :disabled="claudeStore.isResponding.value"
                  @update:model-value="handleThinkingChange"
                />
              </div>
            </Transition>
          </div>
        </div>
        </template>

        <!-- Bottom-right resize grip in floating mode -->
        <div
          v-if="isFloatingLayout && !floatingMinimized"
          class="absolute right-0 bottom-0 z-10 h-4 w-4 cursor-nwse-resize"
          title="拖拽调整悬浮窗大小"
          aria-hidden="true"
          @pointerdown="startFloatResize"
        >
          <span class="pointer-events-none absolute right-1 bottom-1 block h-2 w-2 border-r-2 border-b-2 border-ink-faint/60" />
        </div>
      </aside>
    </Transition>
  </Teleport>
</template>
