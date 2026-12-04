<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch, type CSSProperties } from 'vue'
import { useRouter } from 'vue-router'
import { Terminal as XTerm } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import {
  BellOff,
  Eraser,
  GripHorizontal,
  Hand,
  Maximize2,
  Minimize2,
  Pause,
  Radio,
  Terminal as TerminalIcon,
  X,
} from 'lucide-vue-next'
import { useClaudeStore, useViewportXl } from '@/stores/claude'
import type { ClaudePipChunk } from '@/types/claude'

const router = useRouter()
const claudeStore = useClaudeStore()

const DEFAULT_WIDTH = 560
const DEFAULT_HEIGHT = 340
const MIN_WIDTH = 360
const MAX_WIDTH = 900
const MIN_HEIGHT = 220
const MAX_HEIGHT = 640

const terminalHostRef = ref<HTMLElement | null>(null)
const cardWidth = ref<number>(DEFAULT_WIDTH)
const cardHeight = ref<number>(DEFAULT_HEIGHT)
const customPos = ref<{ left: number; top: number } | null>(null)
const isDragging = ref(false)
const isResizing = ref(false)
const isXlViewport = useViewportXl()

let term: XTerm | null = null
let fitAddon: FitAddon | null = null
let resizeObserver: ResizeObserver | null = null
let fitTimer: ReturnType<typeof setTimeout> | null = null
let unsubscribeChunk: (() => void) | null = null
let lastWrittenSeq = 0

// Drag / resize scratch
let dragStartX = 0
let dragStartY = 0
let dragOriginLeft = 0
let dragOriginTop = 0
let resizeStartX = 0
let resizeStartY = 0
let resizeOriginW = DEFAULT_WIDTH
let resizeOriginH = DEFAULT_HEIGHT

const isOpen = computed(() => claudeStore.pipOpen.value)
const isMinimized = computed(() => claudeStore.pipMinimized.value)
const pipMode = computed(() => claudeStore.pipMode.value)
const isResponding = computed(() => claudeStore.isResponding.value)
const activeHostId = computed(() => claudeStore.pipActiveHostId.value)
const activeHostName = computed(
  () => claudeStore.pipActiveHostName.value || claudeStore.pipActiveHostId.value || 'ohpd',
)
const activeCommand = computed(() => claudeStore.pipActiveCommand.value)
const isLiveRunning = computed(() => isResponding.value || Boolean(activeCommand.value))

const floatingStyle = computed<CSSProperties>(() => {
  const shiftForDocked =
    claudeStore.isOpen.value && claudeStore.dockMode.value === 'docked' && isXlViewport.value
  const shiftForDrawer =
    claudeStore.isOpen.value && claudeStore.dockMode.value === 'drawer' && isXlViewport.value
  const rightOffset = shiftForDocked ? 456 : shiftForDrawer ? 516 : 16
  const maxAvailWidth =
    rightOffset > 16 ? `calc(100vw - ${rightOffset + 16}px)` : '92vw'
  const width = isMinimized.value ? 'auto' : `min(${cardWidth.value}px, ${maxAvailWidth})`
  const height = isMinimized.value ? 'auto' : `min(${cardHeight.value}px, 78vh)`
  if (customPos.value) {
    return {
      left: `${customPos.value.left}px`,
      top: `${customPos.value.top}px`,
      width,
      height,
    }
  }
  return {
    right: `${rightOffset}px`,
    bottom: '16px',
    width,
    height,
  }
})

function clampPosition(left: number, top: number, width: number, height: number) {
  if (typeof window === 'undefined') return { left, top }
  const margin = 8
  const maxLeft = Math.max(margin, window.innerWidth - Math.min(width, window.innerWidth - 16) - margin)
  const maxTop = Math.max(margin, window.innerHeight - Math.min(height, window.innerHeight - 16) - margin)
  return {
    left: Math.min(Math.max(margin, left), maxLeft),
    top: Math.min(Math.max(margin, top), maxTop),
  }
}

function fitTerminal() {
  if (!term || !fitAddon || !terminalHostRef.value) return
  const rect = terminalHostRef.value.getBoundingClientRect()
  if (rect.width < 40 || rect.height < 40) return
  try {
    fitAddon.fit()
  } catch {
    // ignore transient layout measurement errors
  }
}

function scheduleFit() {
  if (fitTimer) clearTimeout(fitTimer)
  fitTimer = setTimeout(() => {
    fitTimer = null
    fitTerminal()
  }, 50)
}

function writeChunkToTerm(entry: ClaudePipChunk) {
  if (!term) return
  if (entry.seq <= lastWrittenSeq) return
  lastWrittenSeq = entry.seq
  if (entry.chunk) {
    term.write(entry.chunk)
  }
}

function replayBufferToTerm() {
  if (!term) return
  const chunks = claudeStore.pipChunks.value
  if (chunks.length === 0) {
    term.writeln('\x1b[90m# Claude 实时命令直播终端就绪（只读观察视图）\x1b[0m')
    term.writeln('\x1b[90m# 当 AI 执行受控巡检、写操作或临时调试命令时，此处将实时直播输出。\x1b[0m')
    return
  }
  for (const entry of chunks) {
    writeChunkToTerm(entry)
  }
}

function initXterm() {
  if (term || !terminalHostRef.value) return

  const instance = new XTerm({
    disableStdin: true,
    cursorBlink: false,
    cursorInactiveStyle: 'none',
    scrollback: 4000,
    convertEol: false,
    fontSize: 12,
    lineHeight: 1.32,
    fontFamily:
      "'Geist Mono Variable', ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
    allowProposedApi: false,
    theme: {
      background: '#0a0a0a',
      foreground: '#ededed',
      cursor: '#52a8ff',
      cursorAccent: '#0a0a0a',
      selectionBackground: 'rgba(82, 168, 255, 0.28)',
      black: '#484f58',
      red: '#ff7b72',
      green: '#3fb950',
      yellow: '#d29922',
      blue: '#58a6ff',
      magenta: '#bc8cff',
      cyan: '#39c5cf',
      white: '#b1bac4',
      brightBlack: '#6e7681',
      brightRed: '#ffa198',
      brightGreen: '#56d364',
      brightYellow: '#e3b341',
      brightBlue: '#79c0ff',
      brightMagenta: '#d2a8ff',
      brightCyan: '#56d4dd',
      brightWhite: '#f0f6fc',
    },
  })

  const fit = new FitAddon()
  instance.loadAddon(fit)
  instance.open(terminalHostRef.value)

  term = instance
  fitAddon = fit
  lastWrittenSeq = 0
  replayBufferToTerm()
  fitTerminal()

  if (typeof ResizeObserver !== 'undefined') {
    resizeObserver?.disconnect()
    resizeObserver = new ResizeObserver(() => {
      scheduleFit()
    })
    resizeObserver.observe(terminalHostRef.value)
  }
}

function disposeXterm() {
  if (fitTimer) {
    clearTimeout(fitTimer)
    fitTimer = null
  }
  resizeObserver?.disconnect()
  resizeObserver = null
  fitAddon = null
  if (term) {
    try {
      term.dispose()
    } catch {
      // ignore
    }
    term = null
  }
  lastWrittenSeq = 0
}

watch(
  [isOpen, isMinimized],
  async ([open, minimized]) => {
    if (open && !minimized) {
      await nextTick()
      if (!term) {
        initXterm()
      } else {
        // Catch up any chunks that arrived while minimized
        for (const entry of claudeStore.pipChunks.value) {
          writeChunkToTerm(entry)
        }
        scheduleFit()
      }
    } else if (!open) {
      disposeXterm()
    }
  },
  { immediate: true },
)

// Dragging handlers
function startDrag(event: PointerEvent) {
  const target = event.target as HTMLElement | null
  if (target?.closest('button, a, select, input')) return
  const cardEl = (event.currentTarget as HTMLElement)?.closest('[data-pip-root]') as HTMLElement | null
  if (!cardEl) return

  event.preventDefault()
  const rect = cardEl.getBoundingClientRect()
  isDragging.value = true
  dragStartX = event.clientX
  dragStartY = event.clientY
  dragOriginLeft = rect.left
  dragOriginTop = rect.top
  customPos.value = { left: rect.left, top: rect.top }
}

function startResize(event: PointerEvent) {
  event.preventDefault()
  event.stopPropagation()
  const cardEl = (event.currentTarget as HTMLElement)?.closest('[data-pip-root]') as HTMLElement | null
  if (cardEl && !customPos.value) {
    const rect = cardEl.getBoundingClientRect()
    customPos.value = { left: rect.left, top: rect.top }
  }
  isResizing.value = true
  resizeStartX = event.clientX
  resizeStartY = event.clientY
  resizeOriginW = cardWidth.value
  resizeOriginH = cardHeight.value
}

function handlePointerMove(event: PointerEvent) {
  if (isDragging.value) {
    const dx = event.clientX - dragStartX
    const dy = event.clientY - dragStartY
    const w = isMinimized.value ? 260 : cardWidth.value
    const h = isMinimized.value ? 42 : cardHeight.value
    customPos.value = clampPosition(dragOriginLeft + dx, dragOriginTop + dy, w, h)
    return
  }
  if (isResizing.value) {
    const dx = event.clientX - resizeStartX
    const dy = event.clientY - resizeStartY
    cardWidth.value = Math.min(MAX_WIDTH, Math.max(MIN_WIDTH, Math.round(resizeOriginW + dx)))
    cardHeight.value = Math.min(MAX_HEIGHT, Math.max(MIN_HEIGHT, Math.round(resizeOriginH + dy)))
    scheduleFit()
  }
}

function handlePointerUp() {
  if (isDragging.value) isDragging.value = false
  if (isResizing.value) {
    isResizing.value = false
    scheduleFit()
  }
}

function handleWindowResize() {
  if (customPos.value) {
    const w = isMinimized.value ? 260 : cardWidth.value
    const h = isMinimized.value ? 42 : cardHeight.value
    customPos.value = clampPosition(customPos.value.left, customPos.value.top, w, h)
  }
  scheduleFit()
}

function handleClearScreen() {
  claudeStore.clearPipLogs()
  lastWrittenSeq = 0
  if (term) {
    term.reset()
    term.writeln('\x1b[90m# 已清屏 · 等待下一条 AI 执行流\x1b[0m')
  }
}

function handleToggleMode() {
  claudeStore.setPipMode(pipMode.value === 'auto' ? 'quiet' : 'auto')
}

function handleTakeoverSsh() {
  if (!activeHostId.value) return
  void router.push({
    path: `/hosts/${encodeURIComponent(activeHostId.value)}`,
    query: { tab: 'terminal' },
  })
}

function handleCancelRun() {
  void claudeStore.cancelStreaming()
}

onMounted(() => {
  unsubscribeChunk = claudeStore.onPipChunk((entry) => {
    writeChunkToTerm(entry)
  })
  if (typeof window !== 'undefined') {
    window.addEventListener('pointermove', handlePointerMove)
    window.addEventListener('pointerup', handlePointerUp)
    window.addEventListener('resize', handleWindowResize)
  }
})

onBeforeUnmount(() => {
  unsubscribeChunk?.()
  unsubscribeChunk = null
  disposeXterm()
  if (typeof window !== 'undefined') {
    window.removeEventListener('pointermove', handlePointerMove)
    window.removeEventListener('pointerup', handlePointerUp)
    window.removeEventListener('resize', handleWindowResize)
  }
})
</script>

<template>
  <Teleport to="body">
    <Transition
      enter-active-class="transition duration-150 ease-out"
      enter-from-class="translate-y-2 scale-95 opacity-0"
      enter-to-class="translate-y-0 scale-100 opacity-100"
      leave-active-class="transition duration-120 ease-in"
      leave-from-class="translate-y-0 scale-100 opacity-100"
      leave-to-class="translate-y-2 scale-95 opacity-0"
    >
      <div
        v-if="isOpen"
        data-pip-root
        data-overlay-layer="true"
        role="region"
        aria-label="Claude 实时执行终端"
        class="fixed z-[var(--z-pip)] pointer-events-auto select-none"
        :style="floatingStyle"
      >
        <!-- Minimized sleek floating pill -->
        <div
          v-if="isMinimized"
          class="flex cursor-grab items-center gap-2 rounded-full border border-white/12 bg-[#0a0a0a]/95 px-3 py-1.5 text-xs text-[#ededed] shadow-[var(--ds-shadow-modal)] backdrop-blur-md active:cursor-grabbing"
          @pointerdown="startDrag"
        >
          <span
            class="inline-block h-2 w-2 shrink-0 rounded-full"
            :class="isLiveRunning ? 'animate-pulse bg-[#62c073]' : 'bg-[#666666]'"
          />
          <span class="font-mono-num text-[11px] font-semibold tracking-wide">
            {{ isLiveRunning ? 'LIVE' : 'IDLE' }}
          </span>
          <span class="text-[#666666]">·</span>
          <span class="max-w-[180px] truncate text-[11.5px] text-[#ededed]">
            Claude → {{ activeHostName }}
          </span>
          <button
            v-if="isResponding"
            type="button"
            class="inline-flex h-5 cursor-pointer items-center gap-1 rounded-full bg-[#e5484d]/20 px-1.5 text-[10.5px] font-medium text-[#ff6166] transition-colors hover:bg-[#e5484d]/35"
            title="中断当前 AI 执行"
            @click="handleCancelRun"
          >
            <Pause class="h-2.5 w-2.5" />
            <span>中断</span>
          </button>
          <button
            type="button"
            class="inline-flex h-5 w-5 cursor-pointer items-center justify-center rounded-full text-[#a1a1a1] transition-colors hover:bg-white/10 hover:text-[#ededed]"
            title="展开悬浮终端"
            aria-label="展开悬浮终端"
            @click="claudeStore.togglePipMinimized(false)"
          >
            <Maximize2 class="h-3 w-3" />
          </button>
          <button
            type="button"
            class="inline-flex h-5 w-5 cursor-pointer items-center justify-center rounded-full text-[#a1a1a1] transition-colors hover:bg-white/10 hover:text-[#ededed]"
            title="关闭悬浮终端"
            aria-label="关闭悬浮终端"
            @click="claudeStore.closePip()"
          >
            <X class="h-3 w-3" />
          </button>
        </div>

        <!-- Expanded Draggable & Resizable Live Terminal Window -->
        <div
          v-else
          class="flex h-full w-full flex-col overflow-hidden rounded-xl border border-white/12 bg-[#0a0a0a] text-[#ededed] shadow-[var(--ds-shadow-modal)]"
        >
          <!-- Draggable Header Bar -->
          <div
            class="flex shrink-0 cursor-grab items-center justify-between gap-2 border-b border-white/12 bg-[#141414] px-2.5 py-1.5 active:cursor-grabbing"
            @pointerdown="startDrag"
          >
            <div class="flex min-w-0 items-center gap-2">
              <GripHorizontal class="h-3.5 w-3.5 shrink-0 text-[#666666]" aria-hidden="true" />
              <span
                class="inline-flex shrink-0 items-center gap-1 rounded px-1.5 py-0.5 font-mono-num text-[10px] font-semibold tracking-wide"
                :class="
                  isLiveRunning
                    ? 'bg-[#46a758]/15 text-[#62c073] ring-1 ring-[#46a758]/30'
                    : 'bg-white/6 text-[#a1a1a1] ring-1 ring-white/12'
                "
              >
                <span
                  class="inline-block h-1.5 w-1.5 rounded-full"
                  :class="isLiveRunning ? 'animate-pulse bg-[#62c073]' : 'bg-[#666666]'"
                />
                <span>{{ isLiveRunning ? 'LIVE' : 'IDLE' }}</span>
              </span>

              <span
                class="inline-flex min-w-0 items-center gap-1 rounded bg-white/6 px-1.5 py-0.5 font-mono-num text-[11px] text-[#52a8ff]"
              >
                <TerminalIcon class="h-3 w-3 shrink-0" />
                <span class="truncate">{{ activeHostName }}</span>
              </span>
            </div>

            <div class="flex shrink-0 items-center gap-1">
              <!-- Auto-follow vs Quiet toggle -->
              <button
                type="button"
                class="inline-flex h-6 cursor-pointer items-center gap-1 rounded border px-1.5 text-[10.5px] font-medium transition-colors"
                :class="
                  pipMode === 'auto'
                    ? 'border-[#52a8ff]/40 bg-[#52a8ff]/15 text-[#52a8ff] hover:bg-[#52a8ff]/25'
                    : 'border-white/12 bg-white/6 text-[#a1a1a1] hover:text-[#ededed]'
                "
                :title="
                  pipMode === 'auto'
                    ? '当前为自动跟播模式：AI 执行命令时自动弹出此窗，点击切换安静模式'
                    : '当前为安静模式：不自动弹出此窗，点击切换自动跟播'
                "
                @click="handleToggleMode"
              >
                <Radio v-if="pipMode === 'auto'" class="h-3 w-3" />
                <BellOff v-else class="h-3 w-3" />
                <span class="hidden sm:inline">{{ pipMode === 'auto' ? '自动跟播' : '安静模式' }}</span>
              </button>

              <!-- Interrupt running AI execution -->
              <button
                v-if="isResponding"
                type="button"
                class="inline-flex h-6 cursor-pointer items-center gap-1 rounded border border-[#e5484d]/40 bg-[#e5484d]/15 px-1.5 text-[10.5px] font-medium text-[#ff6166] transition-colors hover:bg-[#e5484d]/30"
                title="中断 AI 当前执行"
                @click="handleCancelRun"
              >
                <Pause class="h-3 w-3" />
                <span>中断</span>
              </button>

              <!-- Take over SSH in Web SSH Terminal -->
              <button
                v-if="activeHostId"
                type="button"
                class="inline-flex h-6 cursor-pointer items-center gap-1 rounded border border-[#ffb224]/35 bg-[#ffb224]/10 px-1.5 text-[10.5px] font-medium text-[#ffb224] transition-colors hover:bg-[#ffb224]/20"
                :title="`打开主机 ${activeHostName} 的交互式 Web SSH 终端接管操作`"
                @click="handleTakeoverSsh"
              >
                <Hand class="h-3 w-3" />
                <span>接管 SSH</span>
              </button>

              <!-- Clear screen -->
              <button
                type="button"
                class="inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded text-[#a1a1a1] transition-colors hover:bg-white/10 hover:text-[#ededed]"
                title="清屏"
                aria-label="清屏"
                @click="handleClearScreen"
              >
                <Eraser class="h-3.5 w-3.5" />
              </button>

              <!-- Minimize -->
              <button
                type="button"
                class="inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded text-[#a1a1a1] transition-colors hover:bg-white/10 hover:text-[#ededed]"
                title="最小化为悬浮胶囊"
                aria-label="最小化悬浮终端"
                @click="claudeStore.togglePipMinimized(true)"
              >
                <Minimize2 class="h-3.5 w-3.5" />
              </button>

              <!-- Close -->
              <button
                type="button"
                class="inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded text-[#a1a1a1] transition-colors hover:bg-white/10 hover:text-[#ededed]"
                title="关闭悬浮终端"
                aria-label="关闭悬浮终端"
                @click="claudeStore.closePip()"
              >
                <X class="h-3.5 w-3.5" />
              </button>
            </div>
          </div>

          <!-- Active command sub-bar -->
          <div
            v-if="activeCommand"
            class="flex shrink-0 items-center gap-1.5 border-b border-white/12 bg-[#0a0a0a] px-3 py-1 font-mono-num text-[11px] text-[#52a8ff]"
          >
            <span class="shrink-0 text-[#666666]">$</span>
            <span class="truncate">{{ activeCommand }}</span>
          </div>

          <!-- Read-only xterm.js viewport -->
          <div class="relative min-h-0 flex-1 bg-[#0a0a0a] p-1.5 select-text">
            <div ref="terminalHostRef" class="h-full w-full overflow-hidden" />

            <!-- Bottom-right resize grip -->
            <div
              class="absolute right-0 bottom-0 flex h-4 w-4 cursor-nwse-resize items-end justify-end p-0.5 text-[#666666] hover:text-[#ededed]"
              title="拖拽调整终端窗大小"
              @pointerdown="startResize"
            >
              <svg class="h-2.5 w-2.5" viewBox="0 0 10 10" fill="none" aria-hidden="true">
                <path
                  d="M9 1L1 9M9 5L5 9"
                  stroke="currentColor"
                  stroke-width="1.3"
                  stroke-linecap="round"
                />
              </svg>
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>
