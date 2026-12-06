<script setup lang="ts">
import { ref, computed, watch, nextTick, onMounted, onUnmounted } from 'vue'
import { withBase } from 'vitepress'
import { observeActive, prefersReducedMotion } from './useTicker'

type PreviewTab = 'overview' | 'claude' | 'ssh' | 'topology'
type ApprovalState = 'pending' | 'approved' | 'rejected'
type ClaudePhase = 'idle' | 'prompt' | 'thinking' | 'inspecting' | 'ready'
type TopoPath = 'api' | 'app'

interface TermSegment {
  text: string
  cls?: string
}

interface TermLine {
  id: string
  segments: TermSegment[]
  blank?: boolean
}

interface SshStep {
  cmd: string
  outputs: TermSegment[][]
}

interface RenderedSshBlock {
  id: number
  typedCmd: string
  typing: boolean
  outputs: TermSegment[][]
}

const rootRef = ref<HTMLElement | null>(null)
const pipPreRef = ref<HTMLElement | null>(null)
const sshPreRef = ref<HTMLElement | null>(null)

const activePreview = ref<PreviewTab>('overview')
const isActive = ref(false)
const reducedMotion = ref(false)
const isPaused = computed(() => !isActive.value || reducedMotion.value)

// ==================== TAB 1: OVERVIEW LIVE TELEMETRY ====================
interface HostMetrics {
  hkCpu: number
  hkRam: number
  sgCpu: number
  sgRam: number
  tokyoCpu: number
  tokyoRam: number
}

// Curated gentle telemetry frames within realistic ranges:
// hk-edge-01 CPU 16–22%, sg-app-01 CPU 31–38%, tokyo-db-01 CPU 10–15%
const OVERVIEW_FRAMES: HostMetrics[] = [
  { hkCpu: 18, hkRam: 42, sgCpu: 34, sgRam: 61, tokyoCpu: 12, tokyoRam: 58 },
  { hkCpu: 21, hkRam: 43, sgCpu: 37, sgRam: 63, tokyoCpu: 14, tokyoRam: 59 },
  { hkCpu: 17, hkRam: 41, sgCpu: 32, sgRam: 60, tokyoCpu: 11, tokyoRam: 57 },
  { hkCpu: 22, hkRam: 44, sgCpu: 38, sgRam: 64, tokyoCpu: 15, tokyoRam: 60 },
  { hkCpu: 16, hkRam: 40, sgCpu: 31, sgRam: 59, tokyoCpu: 10, tokyoRam: 56 },
  { hkCpu: 19, hkRam: 42, sgCpu: 35, sgRam: 62, tokyoCpu: 13, tokyoRam: 58 },
]

const hostMetrics = ref<HostMetrics>({ ...OVERVIEW_FRAMES[0] })
const probeSyncFlash = ref(false)
let overviewFrameIdx = 0
let overviewIntervalId: number | null = null
let probeFlashTimerId: number | null = null

function stopOverviewLoop(): void {
  if (overviewIntervalId !== null && typeof window !== 'undefined') {
    window.clearInterval(overviewIntervalId)
    overviewIntervalId = null
  }
  if (probeFlashTimerId !== null && typeof window !== 'undefined') {
    window.clearTimeout(probeFlashTimerId)
    probeFlashTimerId = null
  }
  probeSyncFlash.value = false
}

function startOverviewLoop(): void {
  stopOverviewLoop()
  if (
    typeof window === 'undefined' ||
    !isActive.value ||
    reducedMotion.value ||
    activePreview.value !== 'overview'
  ) {
    return
  }

  overviewIntervalId = window.setInterval(() => {
    if (!isActive.value || reducedMotion.value || activePreview.value !== 'overview') {
      stopOverviewLoop()
      return
    }
    overviewFrameIdx = (overviewFrameIdx + 1) % OVERVIEW_FRAMES.length
    hostMetrics.value = { ...OVERVIEW_FRAMES[overviewFrameIdx] }
    probeSyncFlash.value = true
    if (probeFlashTimerId !== null) window.clearTimeout(probeFlashTimerId)
    probeFlashTimerId = window.setTimeout(() => {
      probeFlashTimerId = null
      probeSyncFlash.value = false
    }, 620)
  }, 2400)
}

// ==================== TAB 2: AI ASSISTANT + LIVE PIP TERMINAL ====================
const approvalState = ref<ApprovalState>('pending')
const claudePhase = ref<ClaudePhase>('ready')
const claudeElapsedMs = ref(420)
const claudePipTitle = ref('sg-app-01 · ssh_readonly_inspect')
const pipLines = ref<TermLine[]>([])
let claudePlaybackInterrupted = false

const CLAUDE_INSPECT_SCRIPT: { delay: number; elapsed: number; line: TermLine }[] = [
  {
    delay: 980,
    elapsed: 48,
    line: {
      id: 'i-1',
      segments: [
        { text: '[ssh] ', cls: 't-dim' },
        { text: '$ docker ps -a --filter name=billing-worker', cls: 't-cyan' },
      ],
    },
  },
  {
    delay: 1180,
    elapsed: 112,
    line: {
      id: 'i-2',
      segments: [{ text: 'NAMES            STATUS                      PORTS' }],
    },
  },
  {
    delay: 1320,
    elapsed: 158,
    line: {
      id: 'i-3',
      segments: [
        { text: 'billing-worker   ' },
        { text: 'Exited (137) 4 minutes ago', cls: 't-red' },
      ],
    },
  },
  {
    delay: 1420,
    elapsed: 175,
    line: { id: 'i-4', segments: [], blank: true },
  },
  {
    delay: 1540,
    elapsed: 224,
    line: {
      id: 'i-5',
      segments: [
        { text: '[ssh] ', cls: 't-dim' },
        {
          text: "$ docker inspect --format '{{.State.OOMKilled}}' billing-worker",
          cls: 't-cyan',
        },
      ],
    },
  },
  {
    delay: 1720,
    elapsed: 286,
    line: {
      id: 'i-6',
      segments: [{ text: 'true', cls: 't-amber' }],
    },
  },
  {
    delay: 1810,
    elapsed: 304,
    line: { id: 'i-7', segments: [], blank: true },
  },
  {
    delay: 1930,
    elapsed: 348,
    line: {
      id: 'i-8',
      segments: [
        { text: '[ssh] ', cls: 't-dim' },
        { text: '$ free -h | head -n 2', cls: 't-cyan' },
      ],
    },
  },
  {
    delay: 2090,
    elapsed: 382,
    line: {
      id: 'i-9',
      segments: [{ text: '               total    used    free   available' }],
    },
  },
  {
    delay: 2210,
    elapsed: 405,
    line: {
      id: 'i-10',
      segments: [
        { text: 'Mem:            15Gi   8.9Gi   1.4Gi       ' },
        { text: '6.2Gi', cls: 't-green' },
      ],
    },
  },
  {
    delay: 2300,
    elapsed: 414,
    line: { id: 'i-11', segments: [], blank: true },
  },
  {
    delay: 2390,
    elapsed: 420,
    line: {
      id: 'i-12',
      segments: [{ text: '✓ 排查完成 · 耗时 420ms · 已写入操作记录', cls: 't-green' }],
    },
  },
]

const APPROVAL_RESTART_LINES: TermLine[] = [
  { id: 'a-0', segments: [], blank: true },
  {
    id: 'a-1',
    segments: [
      { text: '[ssh] ', cls: 't-dim' },
      { text: '$ docker restart billing-worker', cls: 't-cyan' },
    ],
  },
  {
    id: 'a-2',
    segments: [{ text: 'billing-worker' }],
  },
  {
    id: 'a-3',
    segments: [{ text: '✓ Up 2s (healthy) · 已写入操作记录', cls: 't-green' }],
  },
]

const REJECT_AUDIT_LINES: TermLine[] = [
  { id: 'r-0', segments: [], blank: true },
  {
    id: 'r-1',
    segments: [{ text: '[audit] 写操作已拒绝 · 容器保持现状', cls: 't-amber' }],
  },
]

const claudeTimers = new Set<number>()

function clearClaudeTimers(): void {
  if (typeof window !== 'undefined') {
    for (const id of claudeTimers) {
      window.clearTimeout(id)
    }
  }
  claudeTimers.clear()
}

function scheduleClaude(fn: () => void, ms: number): void {
  if (typeof window === 'undefined') return
  const id = window.setTimeout(() => {
    claudeTimers.delete(id)
    fn()
  }, ms)
  claudeTimers.add(id)
}

function scrollPreToBottom(el: HTMLElement | null): void {
  nextTick(() => {
    if (el) {
      el.scrollTop = el.scrollHeight
    }
  })
}

function setClaudeCompletedState(): void {
  clearClaudeTimers()
  claudePlaybackInterrupted = false
  claudePhase.value = 'ready'
  claudeElapsedMs.value = 420
  const baseLines = CLAUDE_INSPECT_SCRIPT.map((item) => item.line)
  if (approvalState.value === 'approved') {
    claudePipTitle.value = 'sg-app-01 · docker restart'
    pipLines.value = [...baseLines, ...APPROVAL_RESTART_LINES]
  } else if (approvalState.value === 'rejected') {
    claudePipTitle.value = 'sg-app-01 · ssh_readonly_inspect'
    pipLines.value = [...baseLines, ...REJECT_AUDIT_LINES]
  } else {
    claudePipTitle.value = 'sg-app-01 · ssh_readonly_inspect'
    pipLines.value = baseLines
  }
  scrollPreToBottom(pipPreRef.value)
}

function startClaudePlayback(): void {
  clearClaudeTimers()
  approvalState.value = 'pending'
  claudePipTitle.value = 'sg-app-01 · ssh_readonly_inspect'

  if (typeof window === 'undefined' || reducedMotion.value) {
    setClaudeCompletedState()
    return
  }

  if (!isActive.value) {
    claudePlaybackInterrupted = true
    setClaudeCompletedState()
    return
  }

  claudePlaybackInterrupted = false
  claudePhase.value = 'idle'
  claudeElapsedMs.value = 0
  pipLines.value = []

  // Stage 1: User prompt appears
  scheduleClaude(() => {
    claudePhase.value = 'prompt'
  }, 110)

  // Stage 2: Zero-repaint shimmer thinking state
  scheduleClaude(() => {
    claudePhase.value = 'thinking'
  }, 360)

  // Stage 3: ssh_readonly_inspect activates & PiP streams line-by-line
  scheduleClaude(() => {
    claudePhase.value = 'inspecting'
  }, 940)

  for (const item of CLAUDE_INSPECT_SCRIPT) {
    scheduleClaude(() => {
      claudeElapsedMs.value = item.elapsed
      pipLines.value = [...pipLines.value, item.line]
      scrollPreToBottom(pipPreRef.value)
    }, item.delay)
  }

  // Stage 4: Assistant conclusion + approval card appears
  scheduleClaude(() => {
    claudeElapsedMs.value = 420
    claudePhase.value = 'ready'
  }, 2560)
}

function handleApproveRestart(): void {
  if (approvalState.value !== 'pending') return
  clearClaudeTimers()
  approvalState.value = 'approved'
  claudePipTitle.value = 'sg-app-01 · docker restart'

  // Ensure base diagnostic output is present before appending restart execution
  const baseLines = CLAUDE_INSPECT_SCRIPT.map((item) => item.line)
  if (reducedMotion.value || typeof window === 'undefined') {
    pipLines.value = [...baseLines, ...APPROVAL_RESTART_LINES]
    scrollPreToBottom(pipPreRef.value)
    return
  }

  // Immediately show command line, then stream real-time restart output
  pipLines.value = [...baseLines, APPROVAL_RESTART_LINES[0], APPROVAL_RESTART_LINES[1]]
  scrollPreToBottom(pipPreRef.value)

  scheduleClaude(() => {
    pipLines.value = [...pipLines.value, APPROVAL_RESTART_LINES[2]]
    scrollPreToBottom(pipPreRef.value)
  }, 240)

  scheduleClaude(() => {
    pipLines.value = [...pipLines.value, APPROVAL_RESTART_LINES[3]]
    scrollPreToBottom(pipPreRef.value)
  }, 540)
}

function handleRejectRestart(): void {
  if (approvalState.value !== 'pending') return
  clearClaudeTimers()
  approvalState.value = 'rejected'
  const baseLines = CLAUDE_INSPECT_SCRIPT.map((item) => item.line)
  pipLines.value = [...baseLines, ...REJECT_AUDIT_LINES]
  scrollPreToBottom(pipPreRef.value)
}

const claudeTraceLabel = computed(() => {
  if (claudePhase.value === 'inspecting') {
    return `sg-app-01 · ${claudeElapsedMs.value}ms · 实时输出中`
  }
  return `sg-app-01 · ${(claudeElapsedMs.value / 1000).toFixed(2)}s · 实时输出`
})

// ==================== TAB 3: WEB SSH LIVE TYPING & RTT ====================
const SSH_SCRIPT: SshStep[] = [
  {
    cmd: 'docker ps --format "table {{.Names}}\\t{{.Status}}\\t{{.Ports}}"',
    outputs: [
      [{ text: 'NAMES           STATUS                   PORTS' }],
      [
        { text: 'edge-nginx      ' },
        { text: 'Up 18 days (healthy)', cls: 't-green' },
        { text: '     0.0.0.0:80->80/tcp, 0.0.0.0:443->443/tcp' },
      ],
      [
        { text: 'billing-api     ' },
        { text: 'Up 18 days (healthy)', cls: 't-green' },
        { text: '     127.0.0.1:8080->8080/tcp' },
      ],
      [
        { text: 'redis-cache     ' },
        { text: 'Up 18 days (healthy)', cls: 't-green' },
        { text: '     127.0.0.1:6379->6379/tcp' },
      ],
    ],
  },
  {
    cmd: 'df -h / /data',
    outputs: [
      [{ text: 'Filesystem      Size  Used Avail Use% Mounted on' }],
      [{ text: '/dev/vda1        40G   12G   26G  31% /' }],
      [{ text: '/dev/vdb1       100G   38G   57G  40% /data' }],
    ],
  },
  {
    cmd: 'nginx -t && systemctl reload nginx',
    outputs: [
      [
        {
          text: 'nginx: the configuration file /etc/nginx/nginx.conf syntax is ok',
          cls: 't-cyan',
        },
      ],
      [
        {
          text: 'nginx: configuration file /etc/nginx/nginx.conf test is successful',
          cls: 't-green',
        },
      ],
    ],
  },
]

const RTT_CYCLE = [12, 11, 13, 12, 14, 11, 13, 12]
const sshRtt = ref(12)
const sshBlocks = ref<RenderedSshBlock[]>([])
const sshDone = ref(true)
let sshRttIdx = 0
let sshRttIntervalId: number | null = null
let sshPlaybackInterrupted = false
const sshTimers = new Set<number>()

function clearSshTimers(): void {
  if (typeof window !== 'undefined') {
    for (const id of sshTimers) {
      window.clearTimeout(id)
    }
  }
  sshTimers.clear()
}

function scheduleSsh(fn: () => void, ms: number): void {
  if (typeof window === 'undefined') return
  const id = window.setTimeout(() => {
    sshTimers.delete(id)
    fn()
  }, ms)
  sshTimers.add(id)
}

function stopSshRttLoop(): void {
  if (sshRttIntervalId !== null && typeof window !== 'undefined') {
    window.clearInterval(sshRttIntervalId)
    sshRttIntervalId = null
  }
}

function startSshRttLoop(): void {
  stopSshRttLoop()
  if (
    typeof window === 'undefined' ||
    !isActive.value ||
    reducedMotion.value ||
    activePreview.value !== 'ssh'
  ) {
    return
  }
  sshRttIntervalId = window.setInterval(() => {
    if (!isActive.value || reducedMotion.value || activePreview.value !== 'ssh') {
      stopSshRttLoop()
      return
    }
    sshRttIdx = (sshRttIdx + 1) % RTT_CYCLE.length
    sshRtt.value = RTT_CYCLE[sshRttIdx]
  }, 2100)
}

function setSshCompletedState(): void {
  clearSshTimers()
  sshPlaybackInterrupted = false
  sshBlocks.value = SSH_SCRIPT.map((step, idx) => ({
    id: idx,
    typedCmd: step.cmd,
    typing: false,
    outputs: step.outputs,
  }))
  sshDone.value = true
  scrollPreToBottom(sshPreRef.value)
}

function startSshPlayback(): void {
  clearSshTimers()

  if (typeof window === 'undefined' || reducedMotion.value) {
    setSshCompletedState()
    return
  }

  if (!isActive.value) {
    sshPlaybackInterrupted = true
    setSshCompletedState()
    return
  }

  sshPlaybackInterrupted = false
  sshBlocks.value = []
  sshDone.value = false

  let cursorMs = 210

  SSH_SCRIPT.forEach((step, stepIdx) => {
    const startMs = cursorMs
    scheduleSsh(() => {
      sshBlocks.value = [
        ...sshBlocks.value,
        { id: stepIdx, typedCmd: '', typing: true, outputs: [] },
      ]
      scrollPreToBottom(sshPreRef.value)
    }, startMs)

    // Smooth snappy terminal typing (~24ms per 2 chars)
    const chunkSize = step.cmd.length > 36 ? 3 : 2
    for (let pos = chunkSize; pos <= step.cmd.length + chunkSize - 1; pos += chunkSize) {
      const endPos = Math.min(pos, step.cmd.length)
      cursorMs += 24
      const snap = step.cmd.slice(0, endPos)
      const isLastChar = endPos >= step.cmd.length
      scheduleSsh(() => {
        const block = sshBlocks.value[stepIdx]
        if (!block) return
        block.typedCmd = snap
        if (isLastChar) block.typing = false
        scrollPreToBottom(sshPreRef.value)
      }, cursorMs)
    }

    // Brief pause before command outputs stream in
    cursorMs += 150
    step.outputs.forEach((lineSegs) => {
      scheduleSsh(() => {
        const block = sshBlocks.value[stepIdx]
        if (!block) return
        block.outputs = [...block.outputs, lineSegs]
        scrollPreToBottom(sshPreRef.value)
      }, cursorMs)
      cursorMs += 55
    })

    cursorMs += 200
  })

  scheduleSsh(() => {
    sshDone.value = true
    scrollPreToBottom(sshPreRef.value)
  }, cursorMs)
}

// ==================== TAB 4: DNS & SERVICE TOPOLOGY ====================
const hoveredPath = ref<TopoPath | null>(null)
const pinnedPath = ref<TopoPath | null>(null)
const activeTopoPath = computed<TopoPath | null>(() => hoveredPath.value ?? pinnedPath.value)

function togglePinnedPath(path: TopoPath): void {
  pinnedPath.value = pinnedPath.value === path ? null : path
}

function topoBoxClass(path: TopoPath, defaultActive = false) {
  const current = activeTopoPath.value
  return {
    active: current === path || (current === null && defaultActive),
    highlighted: current === path,
    dimmed: current !== null && current !== path,
  }
}

const topoPathSummary = computed(() => {
  if (activeTopoPath.value === 'api') {
    return 'api.demo-ops.dev → Edge Gateway → edge-nginx (hk-edge-01)'
  }
  if (activeTopoPath.value === 'app') {
    return 'app.cloud-site.cn → 宝塔 + Docker 混布 → gateway-worker.service (sg-app-01)'
  }
  return '悬停或点击任意节点，高亮上下游转发与主机落点链路'
})

// ==================== NAVIGATION & LIFECYCLE ====================
function selectTab(tab: PreviewTab): void {
  if (activePreview.value === tab) {
    if (tab === 'claude') startClaudePlayback()
    if (tab === 'ssh') startSshPlayback()
    return
  }
  activePreview.value = tab
}

function jumpToClaudeDiagnosis(): void {
  approvalState.value = 'pending'
  if (activePreview.value === 'claude') {
    startClaudePlayback()
  } else {
    activePreview.value = 'claude'
  }
}

watch(activePreview, (tab) => {
  stopOverviewLoop()
  clearClaudeTimers()
  clearSshTimers()
  stopSshRttLoop()
  hoveredPath.value = null

  if (tab === 'overview') {
    startOverviewLoop()
  } else if (tab === 'claude') {
    startClaudePlayback()
  } else if (tab === 'ssh') {
    startSshPlayback()
    startSshRttLoop()
  }
})

let stopObserveActive: (() => void) | null = null
let removeMotionListener: (() => void) | null = null

function handleVisibilityChange(active: boolean): void {
  isActive.value = active

  if (!active) {
    // Pause all periodic timers and in-flight scripted animations while off-screen/hidden
    stopOverviewLoop()
    stopSshRttLoop()
    if (claudeTimers.size > 0) {
      clearClaudeTimers()
      claudePlaybackInterrupted = true
    }
    if (sshTimers.size > 0) {
      clearSshTimers()
      sshPlaybackInterrupted = true
    }
    return
  }

  // Resume cleanly when visible again
  if (activePreview.value === 'overview') {
    startOverviewLoop()
  } else if (activePreview.value === 'claude' && claudePlaybackInterrupted) {
    if (approvalState.value === 'approved') {
      pipLines.value = [
        ...CLAUDE_INSPECT_SCRIPT.map((item) => item.line),
        ...APPROVAL_RESTART_LINES,
      ]
      claudePhase.value = 'ready'
      claudeElapsedMs.value = 420
      claudePlaybackInterrupted = false
    } else {
      startClaudePlayback()
    }
  } else if (activePreview.value === 'ssh') {
    if (sshPlaybackInterrupted) {
      startSshPlayback()
    }
    startSshRttLoop()
  }
}

onMounted(() => {
  reducedMotion.value = prefersReducedMotion()

  if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)')
    const onMotionChange = (ev: MediaQueryListEvent) => {
      reducedMotion.value = ev.matches
      if (reducedMotion.value) {
        stopOverviewLoop()
        stopSshRttLoop()
        if (activePreview.value === 'claude') setClaudeCompletedState()
        if (activePreview.value === 'ssh') setSshCompletedState()
      } else if (isActive.value) {
        if (activePreview.value === 'overview') startOverviewLoop()
        if (activePreview.value === 'ssh') startSshRttLoop()
      }
    }
    if (typeof mq.addEventListener === 'function') {
      mq.addEventListener('change', onMotionChange)
      removeMotionListener = () => mq.removeEventListener('change', onMotionChange)
    }
  }

  if (rootRef.value) {
    stopObserveActive = observeActive(rootRef.value, handleVisibilityChange, {
      rootMargin: '60px 0px',
      threshold: 0.02,
    })
  }
})

onUnmounted(() => {
  stopOverviewLoop()
  clearClaudeTimers()
  clearSshTimers()
  stopSshRttLoop()
  if (stopObserveActive) {
    stopObserveActive()
    stopObserveActive = null
  }
  if (removeMotionListener) {
    removeMotionListener()
    removeMotionListener = null
  }
})
</script>

<template>
  <div ref="rootRef" class="lp-showcase-outer" :class="{ 'is-paused': isPaused }">
    <div class="lp-window">
      <!-- Window Top Bar -->
      <div class="lp-window-bar">
        <div class="lp-window-dots" aria-hidden="true">
          <span />
          <span />
          <span />
        </div>

        <div class="lp-preview-tabs" role="tablist" aria-label="产品界面预览">
          <button
            type="button"
            role="tab"
            :aria-selected="activePreview === 'overview'"
            class="lp-ptab"
            :class="{ active: activePreview === 'overview' }"
            @click="selectTab('overview')"
          >
            服务器总览
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="activePreview === 'claude'"
            class="lp-ptab"
            :class="{ active: activePreview === 'claude' }"
            @click="selectTab('claude')"
          >
            AI 助手 + 终端直播
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="activePreview === 'ssh'"
            class="lp-ptab"
            :class="{ active: activePreview === 'ssh' }"
            @click="selectTab('ssh')"
          >
            Web SSH
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="activePreview === 'topology'"
            class="lp-ptab"
            :class="{ active: activePreview === 'topology' }"
            @click="selectTab('topology')"
          >
            DNS 与服务拓扑
          </button>
        </div>

        <div class="lp-window-meta">
          <span class="lp-probe-sync" :class="{ pulse: probeSyncFlash }">
            <i class="lp-sync-dot" aria-hidden="true" />
            <span>15s 探针同步</span>
          </span>
          <span class="lp-window-addr">ops.example.com</span>
        </div>
      </div>

      <!-- Window Body -->
      <div class="lp-window-body">
        <Transition name="lp-tab-fade" mode="out-in">
          <!-- TAB 1: SERVERS OVERVIEW -->
          <div v-if="activePreview === 'overview'" key="overview" class="lp-mock-shell">
            <aside class="lp-mock-sidebar">
              <div class="lp-mock-brand">
                <span class="lp-mock-logo-mark" aria-hidden="true">
                  <svg viewBox="14 13 100 100" fill="none">
                    <path
                      d="M64 18L99.8 38.7L81.6 49.2L64 39L46.4 49.2L28.2 38.7Z"
                      fill="currentColor"
                    />
                    <path
                      d="M24.2 45.6L42.3 56.1V76.5L60 86.7V107.7L24.2 87Z"
                      fill="currentColor"
                      fill-opacity="0.68"
                    />
                    <path
                      d="M103.8 45.6V87L68 107.7V86.7L85.7 76.5V56.1Z"
                      fill="currentColor"
                      fill-opacity="0.4"
                    />
                    <path
                      d="M64 46.5C64 56.5 71.5 64 81.5 64C71.5 64 64 71.5 64 81.5C64 71.5 56.5 64 46.5 64C56.5 64 64 56.5 64 46.5Z"
                      fill="currentColor"
                    />
                  </svg>
                </span>
                <span>OH Pilot</span>
              </div>
              <div class="lp-mock-nav">
                <div class="lp-mock-nav-item active">服务器总览</div>
                <button type="button" class="lp-mock-nav-item" @click="selectTab('topology')">
                  服务总览
                </button>
                <button type="button" class="lp-mock-nav-item" @click="selectTab('topology')">
                  域名资产
                </button>
                <div class="lp-mock-nav-item">插件与设置</div>
              </div>
              <button
                type="button"
                class="lp-mock-claude-btn"
                @click="selectTab('claude')"
              >
                <span class="lp-spark" />
                <span>AI 助手</span>
                <span class="lp-mini-tag">多模型</span>
              </button>
            </aside>

            <div class="lp-mock-main">
              <div class="lp-mock-kpi-bar">
                <div class="lp-kpi">
                  <span class="lp-kpi-label">纳管主机</span>
                  <span class="lp-kpi-val">3<small>/3 在线</small></span>
                </div>
                <div class="lp-kpi">
                  <span class="lp-kpi-label">运行容器</span>
                  <span class="lp-kpi-val">14<small> Docker</small></span>
                </div>
                <div class="lp-kpi">
                  <span class="lp-kpi-label">待处理告警</span>
                  <span class="lp-kpi-val text-amber">1<small> 容器退出</small></span>
                </div>
                <div class="lp-kpi">
                  <span class="lp-kpi-label">托管域名</span>
                  <span class="lp-kpi-val text-green">6<small> CF · 阿里云</small></span>
                </div>
              </div>

              <div class="lp-host-cards">
                <!-- Host 1 -->
                <div class="lp-host-card">
                  <div class="lp-hc-top">
                    <div class="lp-hc-name">
                      <span class="lp-status-dot green" />
                      <strong>hk-edge-01</strong>
                    </div>
                    <span class="lp-hc-tier tier-full">full_access</span>
                  </div>
                  <div class="lp-hc-meta">203.0.113.10 · Ubuntu 24.04 · aarch64</div>
                  <div class="lp-meters">
                    <div class="lp-meter">
                      <span>CPU</span>
                      <div class="lp-bar"><i :style="{ width: hostMetrics.hkCpu + '%' }" /></div>
                      <b>{{ hostMetrics.hkCpu }}%</b>
                    </div>
                    <div class="lp-meter">
                      <span>内存</span>
                      <div class="lp-bar"><i :style="{ width: hostMetrics.hkRam + '%' }" /></div>
                      <b>{{ hostMetrics.hkRam }}%</b>
                    </div>
                    <div class="lp-meter">
                      <span>磁盘</span>
                      <div class="lp-bar"><i style="width: 31%" /></div>
                      <b>31%</b>
                    </div>
                  </div>
                  <div class="lp-hc-foot">
                    <span class="lp-chip-ok">Docker 5/5</span>
                    <span class="lp-chip-ok">Nginx 3 站点</span>
                    <button type="button" class="lp-chip-act" @click="selectTab('ssh')">
                      Web SSH
                    </button>
                  </div>
                </div>

                <!-- Host 2 (clickable anomaly!) -->
                <div class="lp-host-card warn">
                  <div class="lp-hc-top">
                    <div class="lp-hc-name">
                      <span class="lp-status-dot green" />
                      <strong>sg-app-01</strong>
                    </div>
                    <span class="lp-hc-tier tier-confirm">confirm_write</span>
                  </div>
                  <div class="lp-hc-meta">198.51.100.24 · Debian 12 · x86_64</div>
                  <div class="lp-meters">
                    <div class="lp-meter">
                      <span>CPU</span>
                      <div class="lp-bar"><i :style="{ width: hostMetrics.sgCpu + '%' }" /></div>
                      <b>{{ hostMetrics.sgCpu }}%</b>
                    </div>
                    <div class="lp-meter">
                      <span>内存</span>
                      <div class="lp-bar"><i :style="{ width: hostMetrics.sgRam + '%' }" /></div>
                      <b>{{ hostMetrics.sgRam }}%</b>
                    </div>
                    <div class="lp-meter">
                      <span>/data</span>
                      <div class="lp-bar warn"><i style="width: 88%" /></div>
                      <b class="text-amber">88%</b>
                    </div>
                  </div>
                  <div class="lp-hc-foot">
                    <button
                      type="button"
                      class="lp-anomaly-pill"
                      @click="jumpToClaudeDiagnosis"
                      title="点击用 AI 运维助手排查"
                    >
                      <span class="lp-anomaly-dot" aria-hidden="true" />
                      <span>billing-worker 已退出 → AI 排查</span>
                    </button>
                  </div>
                </div>

                <!-- Host 3 (PostgreSQL + Redis production node) -->
                <div class="lp-host-card">
                  <div class="lp-hc-top">
                    <div class="lp-hc-name">
                      <span class="lp-status-dot green" />
                      <strong>tokyo-db-01</strong>
                    </div>
                    <span class="lp-hc-tier tier-ro">read_only</span>
                  </div>
                  <div class="lp-hc-meta">192.0.2.88 · Ubuntu 24.04 · PostgreSQL &amp; Redis</div>
                  <div class="lp-meters">
                    <div class="lp-meter">
                      <span>CPU</span>
                      <div class="lp-bar"><i :style="{ width: hostMetrics.tokyoCpu + '%' }" /></div>
                      <b>{{ hostMetrics.tokyoCpu }}%</b>
                    </div>
                    <div class="lp-meter">
                      <span>内存</span>
                      <div class="lp-bar"><i :style="{ width: hostMetrics.tokyoRam + '%' }" /></div>
                      <b>{{ hostMetrics.tokyoRam }}%</b>
                    </div>
                    <div class="lp-meter">
                      <span>/var/pg</span>
                      <div class="lp-bar"><i style="width: 44%" /></div>
                      <b>44%</b>
                    </div>
                  </div>
                  <div class="lp-hc-foot">
                    <span class="lp-chip-ok">PG 16 · Redis</span>
                    <span class="lp-chip-muted">UFW 已启用</span>
                    <button type="button" class="lp-chip-act" @click="selectTab('ssh')">
                      Web SSH
                    </button>
                  </div>
                </div>
              </div>
            </div>
          </div>

          <!-- TAB 2: AI ASSISTANT + LIVE PIP TERMINAL -->
          <div v-else-if="activePreview === 'claude'" key="claude" class="lp-mock-claude">
            <div class="lp-claude-chat">
              <div class="lp-claude-head">
                <div class="lp-claude-head-left">
                  <span class="lp-spark" />
                  <strong>AI 运维助手</strong>
                  <span class="lp-badge-green">Claude / DeepSeek / OpenAI / Ollama</span>
                </div>
                <div class="lp-claude-head-right">
                  <span class="lp-ctx-pill">8.1k ctx</span>
                  <span class="lp-effort-pill">深度思考 · high</span>
                  <button
                    type="button"
                    class="lp-replay-btn"
                    title="重新演练 AI 诊断流程"
                    @click="startClaudePlayback"
                  >
                    重演
                  </button>
                </div>
              </div>

              <div
                v-if="claudePhase !== 'idle'"
                class="lp-chat-user lp-stage-in"
              >
                排查 sg-app-01 上退出的 billing-worker 容器，确认原因后帮我重启。
              </div>

              <div class="lp-chat-assistant">
                <!-- Zero-repaint CSS mask-image shimmer sweep (transform: translateX) -->
                <div
                  v-if="claudePhase === 'thinking'"
                  class="lp-thinking-pill lp-stage-in"
                  role="status"
                  aria-live="polite"
                >
                  <span class="lp-thinking-dot" aria-hidden="true" />
                  <span class="lp-thinking-label">正在分析 sg-app-01 容器状态…</span>
                  <span class="lp-shimmer-mask" aria-hidden="true">
                    <span class="lp-shimmer-beam" />
                  </span>
                </div>

                <!-- Active / Completed Tool Trace -->
                <div
                  v-if="claudePhase === 'inspecting' || claudePhase === 'ready'"
                  class="lp-tool-trace lp-stage-in"
                  :class="{ running: claudePhase === 'inspecting' }"
                >
                  <span class="lp-trace-dot" :class="{ pulse: claudePhase === 'inspecting' }" />
                  <code>ssh_readonly_inspect</code>
                  <span class="lp-trace-meta">{{ claudeTraceLabel }}</span>
                </div>

                <!-- Conclusion + Approval Card -->
                <template v-if="claudePhase === 'ready'">
                  <p class="lp-stage-in">
                    已定位到 <code>billing-worker</code> 在 4 分钟前因 <strong>OOMKilled (Exit 137)</strong> 退出；当前内存余量 6.2 GB 充足，可安全重启。由于 <code>sg-app-01</code> 策略为 <code>confirm_write</code>，执行前需你确认：
                  </p>

                  <!-- Interactive Approval Card -->
                  <div class="lp-approval-card lp-stage-in" :class="approvalState">
                    <div class="lp-approval-head">
                      <span>写操作审批 · sg-app-01</span>
                      <code>docker restart billing-worker</code>
                    </div>
                    <div v-if="approvalState === 'pending'" class="lp-approval-actions">
                      <button
                        type="button"
                        class="lp-app-btn approve"
                        @click="handleApproveRestart"
                      >
                        批准执行
                      </button>
                      <button
                        type="button"
                        class="lp-app-btn reject"
                        @click="handleRejectRestart"
                      >
                        拒绝
                      </button>
                    </div>
                    <div v-else-if="approvalState === 'approved'" class="lp-approval-result ok">
                      <span>✓ 已通过审批并重启 billing-worker（Up 2s），已写入操作记录。</span>
                      <button type="button" class="lp-reset-link" @click="startClaudePlayback">
                        重演
                      </button>
                    </div>
                    <div v-else class="lp-approval-result denied">
                      <span>已拒绝该操作，容器状态保持不变并记入操作记录。</span>
                      <button type="button" class="lp-reset-link" @click="startClaudePlayback">
                        重演
                      </button>
                    </div>
                  </div>
                </template>
              </div>
            </div>

            <!-- Live Floating PiP Terminal -->
            <div class="lp-pip-terminal">
              <div class="lp-pip-bar">
                <span class="lp-live-pill"><i /> LIVE PiP</span>
                <span class="lp-pip-meta">
                  <span>{{ claudePipTitle }}</span>
                  <span class="lp-pip-ms">{{ claudeElapsedMs }}ms</span>
                </span>
              </div>
              <pre ref="pipPreRef" class="lp-term-code lp-pip-pre"><template
                v-if="pipLines.length === 0"
              ><span class="t-dim">[pip] 等待只读探测会话建立…</span></template><template
                v-for="line in pipLines"
                :key="line.id"
              ><span v-if="line.blank" class="lp-term-blank">{{ '\n' }}</span><span
                v-else
                class="lp-term-line"
              ><span
                v-for="(seg, idx) in line.segments"
                :key="idx"
                :class="seg.cls"
              >{{ seg.text }}</span>{{ '\n' }}</span></template></pre>
            </div>
          </div>

          <!-- TAB 3: WEB SSH TERMINAL -->
          <div v-else-if="activePreview === 'ssh'" key="ssh" class="lp-mock-ssh">
            <div class="lp-ssh-topbar">
              <div class="lp-ssh-tags">
                <span class="lp-badge-green">● 已连接 · root@hk-edge-01:22</span>
                <span class="lp-badge-slate">Ed25519 密钥登录</span>
                <span class="lp-badge-slate">@xterm/xterm</span>
              </div>
              <div class="lp-ssh-right">
                <button
                  type="button"
                  class="lp-replay-btn"
                  title="重演终端输入"
                  @click="startSshPlayback"
                >
                  重演
                </button>
                <span class="lp-ssh-rtt">RTT {{ sshRtt }}ms</span>
              </div>
            </div>
            <pre ref="sshPreRef" class="lp-term-code lp-term-lg lp-ssh-pre"><template
              v-for="(block, bIdx) in sshBlocks"
              :key="block.id"
            ><span v-if="bIdx > 0">{{ '\n' }}</span><span class="t-green">root@hk-edge-01</span>:<span class="t-blue">~</span># {{ block.typedCmd }}<span
              v-if="block.typing"
              class="lp-cursor"
            />{{ '\n' }}<template
              v-for="(outLine, lIdx) in block.outputs"
              :key="lIdx"
            ><span
              v-for="(seg, sIdx) in outLine"
              :key="sIdx"
              :class="seg.cls"
            >{{ seg.text }}</span>{{ '\n' }}</template></template><template v-if="sshDone"><span class="t-green">root@hk-edge-01</span>:<span class="t-blue">~</span># <span class="lp-cursor" /></template></pre>
          </div>

          <!-- TAB 4: MULTI-ACCOUNT DNS & SERVICE TOPOLOGY -->
          <div v-else key="topology" class="lp-mock-topo">
            <div class="lp-topo-status">
              <span class="lp-topo-status-dot" :class="{ lit: activeTopoPath !== null }" aria-hidden="true" />
              <span>{{ topoPathSummary }}</span>
            </div>

            <div class="lp-topo-flow">
              <!-- Column 1: Multi-account DNS -->
              <div class="lp-topo-col">
                <div class="lp-topo-label">多账号 DNS 管理</div>
                <div
                  class="lp-topo-box"
                  :class="topoBoxClass('api')"
                  tabindex="0"
                  role="button"
                  :aria-pressed="pinnedPath === 'api'"
                  @mouseenter="hoveredPath = 'api'"
                  @mouseleave="hoveredPath = null"
                  @focus="hoveredPath = 'api'"
                  @blur="hoveredPath = null"
                  @click="togglePinnedPath('api')"
                  @keydown.enter.prevent="togglePinnedPath('api')"
                  @keydown.space.prevent="togglePinnedPath('api')"
                >
                  <div class="lp-topo-row">
                    <strong>api.demo-ops.dev</strong>
                    <span class="lp-badge-amber">Cloudflare 小黄云</span>
                  </div>
                  <div class="lp-topo-sub">已开启 CDN 代理 · 源站 IP 未暴露 · SSL 剩余 78 天</div>
                </div>
                <div
                  class="lp-topo-box"
                  :class="topoBoxClass('app')"
                  tabindex="0"
                  role="button"
                  :aria-pressed="pinnedPath === 'app'"
                  @mouseenter="hoveredPath = 'app'"
                  @mouseleave="hoveredPath = null"
                  @focus="hoveredPath = 'app'"
                  @blur="hoveredPath = null"
                  @click="togglePinnedPath('app')"
                  @keydown.enter.prevent="togglePinnedPath('app')"
                  @keydown.space.prevent="togglePinnedPath('app')"
                >
                  <div class="lp-topo-row">
                    <strong>app.cloud-site.cn</strong>
                    <span class="lp-badge-blue">阿里云 DNS</span>
                  </div>
                  <div class="lp-topo-sub">多账号加密托管 · 在线编辑 A/CNAME/TXT · 一键切代理</div>
                </div>
              </div>

              <!-- Animated SVG Connector 1 (DNS -> Services) -->
              <div class="lp-topo-connector" aria-hidden="true">
                <svg
                  class="lp-topo-svg lp-topo-svg-h"
                  viewBox="0 0 72 200"
                  preserveAspectRatio="none"
                  fill="none"
                >
                  <!-- Subtle faint cross-topology hairline -->
                  <path
                    class="lp-topo-cross"
                    d="M 4 48 C 36 48, 36 152, 68 152"
                  />
                  <!-- Path A (top: api.demo-ops.dev -> Edge Gateway) -->
                  <g
                    class="lp-topo-lane lane-api"
                    :class="{
                      lit: activeTopoPath === 'api',
                      dim: activeTopoPath === 'app',
                    }"
                  >
                    <path class="lp-track-base" d="M 4 48 C 26 42, 46 42, 68 48" />
                    <path
                      class="lp-track-dash"
                      pathLength="100"
                      d="M 4 48 C 26 42, 46 42, 68 48"
                    />
                    <path
                      class="lp-track-halo"
                      pathLength="100"
                      d="M 4 48 C 26 42, 46 42, 68 48"
                    />
                    <path
                      class="lp-track-dot"
                      pathLength="100"
                      d="M 4 48 C 26 42, 46 42, 68 48"
                    />
                    <path class="lp-track-tip" d="M 63 44 L 68 48 L 63 52" />
                  </g>
                  <!-- Path B (bottom: app.cloud-site.cn -> 宝塔 + Docker 混布) -->
                  <g
                    class="lp-topo-lane lane-app"
                    :class="{
                      lit: activeTopoPath === 'app',
                      dim: activeTopoPath === 'api',
                    }"
                  >
                    <path class="lp-track-base" d="M 4 152 C 26 158, 46 158, 68 152" />
                    <path
                      class="lp-track-dash"
                      pathLength="100"
                      d="M 4 152 C 26 158, 46 158, 68 152"
                    />
                    <path
                      class="lp-track-halo delay-b"
                      pathLength="100"
                      d="M 4 152 C 26 158, 46 158, 68 152"
                    />
                    <path
                      class="lp-track-dot delay-b"
                      pathLength="100"
                      d="M 4 152 C 26 158, 46 158, 68 152"
                    />
                    <path class="lp-track-tip" d="M 63 148 L 68 152 L 63 156" />
                  </g>
                </svg>

                <!-- Compact vertical connector for <= 1024px stacked layout -->
                <svg class="lp-topo-svg lp-topo-svg-v" viewBox="0 0 120 34" fill="none">
                  <g
                    class="lp-topo-lane lane-api"
                    :class="{ lit: activeTopoPath === 'api', dim: activeTopoPath === 'app' }"
                  >
                    <path class="lp-track-base" d="M 38 3 L 38 30" />
                    <path class="lp-track-dot" pathLength="100" d="M 38 3 L 38 30" />
                    <path class="lp-track-tip" d="M 34 25 L 38 30 L 42 25" />
                  </g>
                  <g
                    class="lp-topo-lane lane-app"
                    :class="{ lit: activeTopoPath === 'app', dim: activeTopoPath === 'api' }"
                  >
                    <path class="lp-track-base" d="M 82 3 L 82 30" />
                    <path class="lp-track-dot delay-b" pathLength="100" d="M 82 3 L 82 30" />
                    <path class="lp-track-tip" d="M 78 25 L 82 30 L 86 25" />
                  </g>
                </svg>
              </div>

              <!-- Column 2: Services -->
              <div class="lp-topo-col">
                <div class="lp-topo-label">业务服务与站点</div>
                <div
                  class="lp-topo-box"
                  :class="topoBoxClass('api', true)"
                  tabindex="0"
                  role="button"
                  :aria-pressed="pinnedPath === 'api'"
                  @mouseenter="hoveredPath = 'api'"
                  @mouseleave="hoveredPath = null"
                  @focus="hoveredPath = 'api'"
                  @blur="hoveredPath = null"
                  @click="togglePinnedPath('api')"
                  @keydown.enter.prevent="togglePinnedPath('api')"
                  @keydown.space.prevent="togglePinnedPath('api')"
                >
                  <div class="lp-topo-row">
                    <strong>Edge Gateway</strong>
                    <span class="lp-badge-green">健康 2/2</span>
                  </div>
                  <div class="lp-topo-sub">跨机汇总 Docker Compose 与 systemd 运行状态</div>
                </div>
                <div
                  class="lp-topo-box"
                  :class="topoBoxClass('app')"
                  tabindex="0"
                  role="button"
                  :aria-pressed="pinnedPath === 'app'"
                  @mouseenter="hoveredPath = 'app'"
                  @mouseleave="hoveredPath = null"
                  @focus="hoveredPath = 'app'"
                  @blur="hoveredPath = null"
                  @click="togglePinnedPath('app')"
                  @keydown.enter.prevent="togglePinnedPath('app')"
                  @keydown.space.prevent="togglePinnedPath('app')"
                >
                  <div class="lp-topo-row">
                    <strong>宝塔 + Docker 混布</strong>
                    <span class="lp-badge-slate">按机桥接</span>
                  </div>
                  <div class="lp-topo-sub">同机上的宝塔站点与 Docker 容器同屏查看与跳转</div>
                </div>
              </div>

              <!-- Animated SVG Connector 2 (Services -> Target Hosts) -->
              <div class="lp-topo-connector" aria-hidden="true">
                <svg
                  class="lp-topo-svg lp-topo-svg-h"
                  viewBox="0 0 72 200"
                  preserveAspectRatio="none"
                  fill="none"
                >
                  <path
                    class="lp-topo-cross"
                    d="M 4 152 C 36 152, 36 48, 68 48"
                  />
                  <!-- Path A (top: Edge Gateway -> edge-nginx) -->
                  <g
                    class="lp-topo-lane lane-api"
                    :class="{
                      lit: activeTopoPath === 'api',
                      dim: activeTopoPath === 'app',
                    }"
                  >
                    <path class="lp-track-base" d="M 4 48 C 26 42, 46 42, 68 48" />
                    <path
                      class="lp-track-dash"
                      pathLength="100"
                      d="M 4 48 C 26 42, 46 42, 68 48"
                    />
                    <path
                      class="lp-track-halo delay-c"
                      pathLength="100"
                      d="M 4 48 C 26 42, 46 42, 68 48"
                    />
                    <path
                      class="lp-track-dot delay-c"
                      pathLength="100"
                      d="M 4 48 C 26 42, 46 42, 68 48"
                    />
                    <path class="lp-track-tip" d="M 63 44 L 68 48 L 63 52" />
                  </g>
                  <!-- Path B (bottom: 宝塔 + Docker 混布 -> gateway-worker.service) -->
                  <g
                    class="lp-topo-lane lane-app"
                    :class="{
                      lit: activeTopoPath === 'app',
                      dim: activeTopoPath === 'api',
                    }"
                  >
                    <path class="lp-track-base" d="M 4 152 C 26 158, 46 158, 68 152" />
                    <path
                      class="lp-track-dash"
                      pathLength="100"
                      d="M 4 152 C 26 158, 46 158, 68 152"
                    />
                    <path
                      class="lp-track-halo delay-d"
                      pathLength="100"
                      d="M 4 152 C 26 158, 46 158, 68 152"
                    />
                    <path
                      class="lp-track-dot delay-d"
                      pathLength="100"
                      d="M 4 152 C 26 158, 46 158, 68 152"
                    />
                    <path class="lp-track-tip" d="M 63 148 L 68 152 L 63 156" />
                  </g>
                </svg>

                <svg class="lp-topo-svg lp-topo-svg-v" viewBox="0 0 120 34" fill="none">
                  <g
                    class="lp-topo-lane lane-api"
                    :class="{ lit: activeTopoPath === 'api', dim: activeTopoPath === 'app' }"
                  >
                    <path class="lp-track-base" d="M 38 3 L 38 30" />
                    <path class="lp-track-dot delay-c" pathLength="100" d="M 38 3 L 38 30" />
                    <path class="lp-track-tip" d="M 34 25 L 38 30 L 42 25" />
                  </g>
                  <g
                    class="lp-topo-lane lane-app"
                    :class="{ lit: activeTopoPath === 'app', dim: activeTopoPath === 'api' }"
                  >
                    <path class="lp-track-base" d="M 82 3 L 82 30" />
                    <path class="lp-track-dot delay-d" pathLength="100" d="M 82 3 L 82 30" />
                    <path class="lp-track-tip" d="M 78 25 L 82 30 L 86 25" />
                  </g>
                </svg>
              </div>

              <!-- Column 3: Target Hosts & Nginx -->
              <div class="lp-topo-col">
                <div class="lp-topo-label">目标主机与 Nginx</div>
                <div
                  class="lp-topo-box"
                  :class="topoBoxClass('api')"
                  tabindex="0"
                  role="button"
                  :aria-pressed="pinnedPath === 'api'"
                  @mouseenter="hoveredPath = 'api'"
                  @mouseleave="hoveredPath = null"
                  @focus="hoveredPath = 'api'"
                  @blur="hoveredPath = null"
                  @click="togglePinnedPath('api')"
                  @keydown.enter.prevent="togglePinnedPath('api')"
                  @keydown.space.prevent="togglePinnedPath('api')"
                >
                  <div class="lp-topo-row">
                    <strong>edge-nginx</strong>
                    <span class="lp-badge-slate">hk-edge-01</span>
                  </div>
                  <div class="lp-topo-sub">
                    从域名直跳主机 Nginx 站点，改完自动 <code>nginx -t</code> 重载
                  </div>
                </div>
                <div
                  class="lp-topo-box"
                  :class="topoBoxClass('app')"
                  tabindex="0"
                  role="button"
                  :aria-pressed="pinnedPath === 'app'"
                  @mouseenter="hoveredPath = 'app'"
                  @mouseleave="hoveredPath = null"
                  @focus="hoveredPath = 'app'"
                  @blur="hoveredPath = null"
                  @click="togglePinnedPath('app')"
                  @keydown.enter.prevent="togglePinnedPath('app')"
                  @keydown.space.prevent="togglePinnedPath('app')"
                >
                  <div class="lp-topo-row">
                    <strong>gateway-worker.service</strong>
                    <span class="lp-badge-slate">sg-app-01</span>
                  </div>
                  <div class="lp-topo-sub">systemd 单元 · 日志查看与重启直达单机详情</div>
                </div>
              </div>
            </div>
          </div>
        </Transition>
      </div>

      <!-- Window Bottom Strip -->
      <div class="lp-window-foot">
        <span>点击上方页签或异常胶囊可直接交互预览</span>
        <a class="lp-foot-cta" :href="withBase('/demo/')" target="_self">
          打开完整可交互静态 Demo 面板 →
        </a>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* ==================== HERO PRODUCT SHOWCASE WINDOW (GEIST DARK CONSOLE) ==================== */
.lp-showcase-outer {
  position: relative;
  width: 100%;
  max-width: 1080px;
  margin-top: 44px;
  text-align: left;
  font-family: var(--vp-font-family-base);
}

.lp-showcase-outer button:focus-visible,
.lp-showcase-outer a:focus-visible,
.lp-showcase-outer [tabindex='0']:focus-visible {
  outline: none;
  box-shadow: var(--lp-focus-ring);
}

.lp-window {
  --lp-badge-green-bg: rgba(70, 167, 88, 0.14);
  --lp-badge-green-fg: #62c073;
  --lp-badge-green-border: rgba(98, 192, 115, 0.28);
  --lp-badge-blue-bg: rgba(82, 168, 255, 0.14);
  --lp-badge-blue-fg: #52a8ff;
  --lp-badge-blue-border: rgba(82, 168, 255, 0.28);
  --lp-badge-amber-bg: rgba(255, 178, 36, 0.14);
  --lp-badge-amber-fg: #ffb224;
  --lp-badge-amber-border: rgba(255, 178, 36, 0.28);
  --lp-badge-red-bg: rgba(255, 97, 102, 0.14);
  --lp-badge-red-fg: #ff6166;
  --lp-badge-red-border: rgba(255, 97, 102, 0.28);
  --lp-badge-slate-bg: rgba(255, 255, 255, 0.06);
  --lp-badge-slate-fg: #a1a1a1;
  --lp-badge-slate-border: rgba(255, 255, 255, 0.12);
  border-radius: 12px;
  border: 1px solid var(--lp-window-border);
  background: #131316;
  box-shadow: var(--lp-shadow-xl);
  overflow: hidden;
  color: #ededed;
}

.lp-window-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 16px;
  background: #18181b;
  border-bottom: 1px solid rgba(255, 255, 255, 0.12);
}

.lp-window-dots {
  display: flex;
  gap: 6px;
}

.lp-window-dots span {
  width: 9px;
  height: 9px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.16);
}

.lp-preview-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 3px;
  padding: 3px;
  border-radius: 8px;
  background: #131316;
  border: 1px solid rgba(255, 255, 255, 0.12);
}

.lp-ptab {
  padding: 4px 11px;
  border-radius: 6px;
  border: 1px solid transparent;
  background: transparent;
  color: #a1a1a1;
  font-size: 0.76rem;
  font-weight: 500;
  cursor: pointer;
  transition: background 0.14s ease, color 0.14s ease, border-color 0.14s ease;
}

.lp-ptab:hover {
  color: #ededed;
}

.lp-ptab.active {
  background: #ededed;
  color: #141417;
  font-weight: 600;
}

.lp-window-meta {
  display: inline-flex;
  align-items: center;
  gap: 10px;
}

.lp-probe-sync {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 2px 8px;
  border-radius: 999px;
  background: rgba(70, 167, 88, 0.08);
  border: 1px solid rgba(98, 192, 115, 0.2);
  font-family: var(--vp-font-family-mono);
  font-size: 0.68rem;
  color: #8fd39c;
  white-space: nowrap;
  transition: border-color 0.25s ease, background 0.25s ease, color 0.25s ease;
}

.lp-probe-sync.pulse {
  border-color: rgba(98, 192, 115, 0.45);
  background: rgba(70, 167, 88, 0.16);
  color: #b7ebbf;
}

.lp-sync-dot {
  position: relative;
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #46a758;
  flex-shrink: 0;
}

.lp-sync-dot::after {
  content: '';
  position: absolute;
  inset: -3px;
  border-radius: 999px;
  background: rgba(70, 167, 88, 0.45);
  animation: lpDotBreath 2.4s cubic-bezier(0.22, 1, 0.36, 1) infinite;
}

.lp-window-addr {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  color: #737373;
}

.lp-window-body {
  min-height: 376px;
  padding: 16px;
  background: #131316;
}

/* ==================== TAB TRANSITION ==================== */
.lp-tab-fade-enter-active,
.lp-tab-fade-leave-active {
  transition: opacity 0.2s cubic-bezier(0.22, 1, 0.36, 1), transform 0.2s cubic-bezier(0.22, 1, 0.36, 1);
}

.lp-tab-fade-enter-from {
  opacity: 0;
  transform: translateY(4px);
}

.lp-tab-fade-leave-to {
  opacity: 0;
  transform: translateY(-3px);
}

/* ==================== TAB 1: SERVERS OVERVIEW ==================== */
.lp-mock-shell {
  display: grid;
  grid-template-columns: 168px minmax(0, 1fr);
  gap: 14px;
}

.lp-mock-sidebar {
  display: flex;
  flex-direction: column;
  padding: 12px;
  border-radius: 8px;
  background: #18181b;
  border: 1px solid rgba(255, 255, 255, 0.12);
}

.lp-mock-brand {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 0.84rem;
  font-weight: 650;
  letter-spacing: -0.02em;
  color: #ededed;
  padding-bottom: 10px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.1);
}

.lp-mock-logo-mark {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 18px;
  height: 18px;
  border-radius: 4px;
  background: #ededed;
  color: #141417;
  flex-shrink: 0;
}

.lp-mock-logo-mark svg {
  width: 13px;
  height: 13px;
  display: block;
}

.lp-mock-nav {
  margin-top: 10px;
  display: flex;
  flex-direction: column;
  gap: 2px;
  flex: 1;
}

.lp-mock-nav-item {
  position: relative;
  width: 100%;
  text-align: left;
  padding: 6px 10px;
  border: none;
  border-radius: 6px;
  background: transparent;
  font-family: inherit;
  font-size: 0.77rem;
  color: #a1a1a1;
  cursor: pointer;
  transition: background 0.14s ease, color 0.14s ease;
}

.lp-mock-nav-item:hover {
  background: rgba(255, 255, 255, 0.05);
  color: #ededed;
}

.lp-mock-nav-item.active {
  background: #1a1a1a;
  color: #ededed;
  font-weight: 550;
}

.lp-mock-nav-item.active::before {
  content: '';
  position: absolute;
  left: 0;
  top: 6px;
  bottom: 6px;
  width: 2px;
  border-radius: 2px;
  background: #ededed;
}

.lp-mock-claude-btn {
  margin-top: 12px;
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 7px 10px;
  border-radius: 6px;
  border: 1px solid rgba(255, 255, 255, 0.16);
  background: #141414;
  color: #ededed;
  font-size: 0.75rem;
  font-weight: 550;
  cursor: pointer;
  transition: border-color 0.14s ease, background 0.14s ease;
}

.lp-mock-claude-btn:hover {
  border-color: rgba(255, 255, 255, 0.3);
  background: #1f1f1f;
}

.lp-spark {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #ededed;
  flex-shrink: 0;
}

.lp-mini-tag {
  margin-left: auto;
  padding: 1px 5px;
  border-radius: 4px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.64rem;
  background: rgba(255, 255, 255, 0.08);
  color: #a1a1a1;
  border: 1px solid rgba(255, 255, 255, 0.1);
}

.lp-mock-main {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.lp-mock-kpi-bar {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 1px;
  border-radius: 8px;
  overflow: hidden;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(255, 255, 255, 0.12);
}

.lp-kpi {
  padding: 10px 12px;
  background: #18181b;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.lp-kpi-label {
  font-size: 0.69rem;
  color: #737373;
}

.lp-kpi-val {
  font-family: var(--vp-font-family-mono);
  font-variant-numeric: tabular-nums;
  font-size: 1rem;
  font-weight: 650;
  color: #ededed;
}

.lp-kpi-val small {
  font-size: 0.69rem;
  font-weight: 450;
  color: #a1a1a1;
}

.lp-host-cards {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}

.lp-host-card {
  min-width: 0;
  padding: 13px;
  border-radius: 8px;
  background: #18181b;
  border: 1px solid rgba(255, 255, 255, 0.12);
  display: flex;
  flex-direction: column;
  gap: 9px;
}

.lp-host-card.warn {
  border-color: rgba(255, 178, 36, 0.38);
}

.lp-hc-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.lp-hc-name {
  display: flex;
  align-items: center;
  gap: 7px;
  font-size: 0.84rem;
  color: #ededed;
}

.lp-status-dot {
  position: relative;
  width: 7px;
  height: 7px;
  border-radius: 999px;
  flex-shrink: 0;
}

.lp-status-dot.green {
  background: #46a758;
}

.lp-status-dot.green::after {
  content: '';
  position: absolute;
  inset: -3px;
  border-radius: 999px;
  background: rgba(70, 167, 88, 0.42);
  animation: lpDotBreath 2.6s cubic-bezier(0.22, 1, 0.36, 1) infinite;
}

.lp-hc-tier {
  font-family: var(--vp-font-family-mono);
  font-size: 0.65rem;
  padding: 2px 6px;
  border-radius: 4px;
  border: 1px solid transparent;
}

.tier-full {
  background: rgba(70, 167, 88, 0.12);
  color: #62c073;
  border-color: rgba(98, 192, 115, 0.24);
}

.tier-confirm {
  background: rgba(82, 168, 255, 0.12);
  color: #52a8ff;
  border-color: rgba(82, 168, 255, 0.24);
}

.tier-ro {
  background: rgba(255, 255, 255, 0.06);
  color: #a1a1a1;
  border-color: rgba(255, 255, 255, 0.12);
}

.lp-hc-meta {
  font-family: var(--vp-font-family-mono);
  font-size: 0.68rem;
  color: #737373;
}

.lp-meters {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.lp-meter {
  display: grid;
  grid-template-columns: 36px 1fr 48px;
  align-items: center;
  gap: 8px;
  font-size: 0.7rem;
  color: #a1a1a1;
}

.lp-meter b {
  font-family: var(--vp-font-family-mono);
  font-variant-numeric: tabular-nums;
  text-align: right;
  font-weight: 550;
  color: #ededed;
}

.lp-bar {
  height: 4px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.1);
  overflow: hidden;
}

.lp-bar i {
  display: block;
  height: 100%;
  border-radius: 999px;
  background: #ededed;
  transition: width 0.7s cubic-bezier(0.22, 1, 0.36, 1);
}

.lp-bar.warn i {
  background: #ffb224;
}

.lp-hc-foot {
  margin-top: auto;
  padding-top: 6px;
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.lp-chip-ok,
.lp-chip-act,
.lp-chip-muted,
.lp-anomaly-pill {
  font-size: 0.67rem;
  padding: 3px 8px;
  border-radius: 5px;
  border: 1px solid transparent;
}

.lp-chip-ok {
  background: rgba(70, 167, 88, 0.12);
  color: #62c073;
  border-color: rgba(98, 192, 115, 0.24);
}

.lp-chip-act {
  background: #1a1a1a;
  color: #ededed;
  border-color: rgba(255, 255, 255, 0.16);
  cursor: pointer;
  transition: background 0.14s ease, border-color 0.14s ease;
}

.lp-chip-act:hover {
  background: #262626;
  border-color: rgba(255, 255, 255, 0.3);
}

.lp-chip-muted {
  background: rgba(255, 255, 255, 0.06);
  color: #a1a1a1;
  border-color: rgba(255, 255, 255, 0.12);
}

.lp-anomaly-pill {
  width: 100%;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  text-align: left;
  background: rgba(255, 178, 36, 0.12);
  color: #ffb224;
  border-color: rgba(255, 178, 36, 0.36);
  cursor: pointer;
  font-weight: 550;
  animation: lpAnomalyPulse 2.4s ease-in-out infinite;
  transition: background 0.14s ease, border-color 0.14s ease;
}

.lp-anomaly-pill:hover {
  background: rgba(255, 178, 36, 0.22);
  border-color: rgba(255, 178, 36, 0.56);
}

.lp-anomaly-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #ffb224;
  flex-shrink: 0;
}

/* ==================== TAB 2: AI ASSISTANT + LIVE PIP TERMINAL ==================== */
.lp-mock-claude {
  display: grid;
  grid-template-columns: minmax(0, 1.15fr) minmax(0, 0.85fr);
  gap: 14px;
  align-items: stretch;
}

.lp-claude-chat {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 14px;
  border-radius: 8px;
  background: #18181b;
  border: 1px solid rgba(255, 255, 255, 0.12);
}

.lp-claude-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding-bottom: 10px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.1);
  font-size: 0.8rem;
}

.lp-claude-head-left,
.lp-claude-head-right {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 7px;
}

.lp-ctx-pill,
.lp-effort-pill {
  font-family: var(--vp-font-family-mono);
  font-size: 0.68rem;
  padding: 2px 8px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.14);
}

.lp-ctx-pill {
  background: rgba(255, 255, 255, 0.05);
  color: #a1a1a1;
}

.lp-effort-pill {
  background: #1a1a1a;
  color: #ededed;
}

.lp-replay-btn {
  padding: 2px 8px;
  border-radius: 5px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: rgba(255, 255, 255, 0.04);
  color: #a1a1a1;
  font-family: var(--vp-font-family-base);
  font-size: 0.69rem;
  font-weight: 500;
  cursor: pointer;
  transition: background 0.14s ease, border-color 0.14s ease, color 0.14s ease;
}

.lp-replay-btn:hover {
  background: rgba(255, 255, 255, 0.1);
  border-color: rgba(255, 255, 255, 0.28);
  color: #ededed;
}

.lp-chat-user {
  align-self: flex-end;
  padding: 9px 13px;
  border-radius: 8px;
  background: #ededed;
  color: #141417;
  font-size: 0.81rem;
  font-weight: 500;
  line-height: 1.5;
}

.lp-chat-assistant {
  display: flex;
  flex-direction: column;
  gap: 10px;
  font-size: 0.81rem;
  line-height: 1.65;
  color: #d4d4d4;
}

.lp-chat-assistant p {
  margin: 0;
}

.lp-chat-assistant code {
  font-family: var(--vp-font-family-mono);
  font-size: 0.75rem;
  padding: 1px 5px;
  border-radius: 4px;
  background: #1a1a1a;
  border: 1px solid rgba(255, 255, 255, 0.1);
  color: #ededed;
}

/* Zero-repaint CSS mask-image shimmer sweep (transform: translateX only) */
.lp-thinking-pill {
  position: relative;
  display: inline-flex;
  align-items: center;
  align-self: flex-start;
  gap: 8px;
  padding: 6px 12px;
  border-radius: 6px;
  background: rgba(255, 255, 255, 0.035);
  border: 1px solid rgba(255, 255, 255, 0.11);
  font-size: 0.75rem;
  color: #a8b0be;
  overflow: hidden;
}

.lp-thinking-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #52a8ff;
  flex-shrink: 0;
}

.lp-thinking-label {
  position: relative;
  z-index: 1;
}

.lp-shimmer-mask {
  position: absolute;
  inset: 0;
  pointer-events: none;
  mask-image: linear-gradient(90deg, transparent 0%, #000 14%, #000 86%, transparent 100%);
  -webkit-mask-image: linear-gradient(90deg, transparent 0%, #000 14%, #000 86%, transparent 100%);
}

.lp-shimmer-beam {
  position: absolute;
  top: 0;
  bottom: 0;
  left: 0;
  width: 46%;
  background: linear-gradient(
    90deg,
    transparent 0%,
    rgba(158, 203, 255, 0.2) 50%,
    transparent 100%
  );
  transform: translateX(-115%);
  animation: lpShimmerSweep 1.35s cubic-bezier(0.4, 0, 0.2, 1) infinite;
  will-change: transform;
}

.lp-tool-trace {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  align-self: flex-start;
  gap: 8px;
  padding: 5px 10px;
  border-radius: 6px;
  background: rgba(70, 167, 88, 0.08);
  border: 1px solid rgba(98, 192, 115, 0.24);
  font-size: 0.73rem;
  transition: border-color 0.2s ease, background 0.2s ease;
}

.lp-tool-trace.running {
  background: rgba(82, 168, 255, 0.09);
  border-color: rgba(82, 168, 255, 0.3);
}

.lp-trace-dot {
  position: relative;
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #46a758;
  flex-shrink: 0;
}

.lp-trace-dot.pulse {
  background: #52a8ff;
}

.lp-trace-dot.pulse::after {
  content: '';
  position: absolute;
  inset: -3px;
  border-radius: 999px;
  background: rgba(82, 168, 255, 0.45);
  animation: lpDotBreath 1.2s ease-out infinite;
}

.lp-trace-meta {
  font-family: var(--vp-font-family-mono);
  font-variant-numeric: tabular-nums;
  color: #a1a1a1;
  font-size: 0.7rem;
}

.lp-approval-card {
  padding: 12px;
  border-radius: 8px;
  border: 1px solid rgba(255, 178, 36, 0.34);
  background: rgba(255, 178, 36, 0.06);
  transition: border-color 0.2s ease, background 0.2s ease;
}

.lp-approval-card.approved {
  border-color: rgba(98, 192, 115, 0.34);
  background: rgba(70, 167, 88, 0.08);
}

.lp-approval-card.rejected {
  border-color: rgba(255, 255, 255, 0.16);
  background: rgba(255, 255, 255, 0.04);
}

.lp-approval-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  font-size: 0.75rem;
  font-weight: 600;
  color: #ffb224;
  margin-bottom: 9px;
}

.lp-approval-actions {
  display: flex;
  gap: 8px;
}

.lp-app-btn {
  padding: 5px 12px;
  border-radius: 6px;
  border: 1px solid transparent;
  font-size: 0.75rem;
  font-weight: 550;
  cursor: pointer;
  transition: background 0.14s ease, border-color 0.14s ease;
}

.lp-app-btn.approve {
  background: #ededed;
  color: #141417;
}

.lp-app-btn.approve:hover {
  background: #ffffff;
}

.lp-app-btn.reject {
  background: #141414;
  border-color: rgba(255, 255, 255, 0.16);
  color: #ededed;
}

.lp-app-btn.reject:hover {
  background: #1f1f1f;
  border-color: rgba(255, 255, 255, 0.3);
}

.lp-approval-result {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  font-size: 0.75rem;
}

.lp-approval-result.ok {
  color: #62c073;
}

.lp-approval-result.denied {
  color: #a1a1a1;
}

.lp-reset-link {
  border: none;
  background: transparent;
  color: #52a8ff;
  text-decoration: underline;
  font-size: 0.72rem;
  cursor: pointer;
  flex-shrink: 0;
}

.lp-pip-terminal {
  min-width: 0;
  display: flex;
  flex-direction: column;
  border-radius: 8px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: #131316;
  overflow: hidden;
}

.lp-pip-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 9px 12px;
  background: #18181b;
  border-bottom: 1px solid rgba(255, 255, 255, 0.12);
  font-family: var(--vp-font-family-mono);
  font-size: 0.71rem;
  color: #a1a1a1;
}

.lp-pip-meta {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.lp-pip-ms {
  font-variant-numeric: tabular-nums;
  color: #737373;
  flex-shrink: 0;
}

.lp-live-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: #62c073;
  font-weight: 600;
  flex-shrink: 0;
}

.lp-live-pill i {
  position: relative;
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #46a758;
}

.lp-live-pill i::after {
  content: '';
  position: absolute;
  inset: -3px;
  border-radius: 999px;
  background: rgba(70, 167, 88, 0.45);
  animation: lpDotBreath 2s ease-out infinite;
}

.lp-term-code {
  margin: 0;
  padding: 14px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  line-height: 1.65;
  color: #d4d4d4;
  overflow-x: auto;
  white-space: pre;
  color-scheme: dark;
}

.lp-term-code::-webkit-scrollbar {
  width: 6px;
  height: 6px;
}

.lp-term-code::-webkit-scrollbar-track {
  background: transparent;
}

.lp-term-code::-webkit-scrollbar-thumb {
  background: rgba(255, 255, 255, 0.14);
  border-radius: 999px;
}

.lp-term-code::-webkit-scrollbar-thumb:hover {
  background: rgba(255, 255, 255, 0.28);
}

.lp-term-code::-webkit-scrollbar-corner {
  background: transparent;
}

@supports not selector(::-webkit-scrollbar) {
  .lp-term-code {
    scrollbar-width: thin;
    scrollbar-color: rgba(255, 255, 255, 0.16) transparent;
  }
}

.lp-pip-pre {
  flex: 1;
  max-height: 318px;
  overflow-y: auto;
}

.lp-term-line {
  animation: lpLineIn 0.18s cubic-bezier(0.22, 1, 0.36, 1) both;
}

.lp-term-lg {
  font-size: 0.79rem;
  padding: 16px;
}

.lp-ssh-pre {
  min-height: 294px;
  max-height: 332px;
  overflow-y: auto;
}

.t-dim {
  color: #737373;
}
.t-cyan {
  color: #52a8ff;
}
.t-green {
  color: #62c073;
}
.t-amber {
  color: #ffb224;
}
.t-red {
  color: #ff6166;
}
.t-blue {
  color: #52a8ff;
}

.lp-stage-in {
  animation: lpStageFadeUp 0.24s cubic-bezier(0.22, 1, 0.36, 1) both;
}

/* ==================== TAB 3: WEB SSH ==================== */
.lp-mock-ssh {
  min-width: 0;
  border-radius: 8px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: #131316;
  overflow: hidden;
}

.lp-ssh-topbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 14px;
  background: #18181b;
  border-bottom: 1px solid rgba(255, 255, 255, 0.12);
}

.lp-ssh-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.lp-ssh-right {
  display: inline-flex;
  align-items: center;
  gap: 10px;
}

.lp-ssh-rtt {
  font-family: var(--vp-font-family-mono);
  font-variant-numeric: tabular-nums;
  font-size: 0.71rem;
  color: #62c073;
}

.lp-cursor {
  display: inline-block;
  width: 7px;
  height: 13px;
  background: #ededed;
  vertical-align: middle;
  animation: lpBlink 1.1s steps(1) infinite;
}

/* ==================== TAB 4: DNS & SERVICE TOPOLOGY ==================== */
.lp-mock-topo {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.lp-topo-status {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 11px;
  border-radius: 6px;
  background: #18181b;
  border: 1px solid rgba(255, 255, 255, 0.09);
  font-family: var(--vp-font-family-mono);
  font-size: 0.71rem;
  color: #9e9ea7;
}

.lp-topo-status-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #52525b;
  flex-shrink: 0;
  transition: background 0.18s ease, box-shadow 0.18s ease;
}

.lp-topo-status-dot.lit {
  background: #52a8ff;
  box-shadow: 0 0 8px rgba(82, 168, 255, 0.65);
}

.lp-topo-flow {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 72px minmax(0, 1fr) 72px minmax(0, 1fr);
  gap: 0;
  align-items: stretch;
  padding: 6px 2px 8px;
}

.lp-topo-col {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.lp-topo-label {
  font-family: var(--vp-font-family-mono);
  font-size: 0.7rem;
  font-weight: 600;
  letter-spacing: 0.04em;
  color: #737373;
  text-transform: uppercase;
  line-height: 1.4;
}

.lp-topo-box {
  flex: 1;
  padding: 13px;
  border-radius: 8px;
  background: #18181b;
  border: 1px solid rgba(255, 255, 255, 0.12);
  cursor: pointer;
  transition:
    border-color 0.2s ease,
    background 0.2s ease,
    opacity 0.2s ease,
    box-shadow 0.2s ease;
}

.lp-topo-box.active {
  border-color: rgba(255, 255, 255, 0.34);
  background: #16181e;
}

.lp-topo-box.highlighted {
  border-color: rgba(82, 168, 255, 0.62);
  background: rgba(82, 168, 255, 0.07);
  box-shadow: 0 0 0 1px rgba(82, 168, 255, 0.18);
}

.lp-topo-box.dimmed {
  opacity: 0.4;
}

.lp-topo-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 0.83rem;
  color: #ededed;
  margin-bottom: 6px;
}

.lp-topo-sub {
  font-size: 0.73rem;
  line-height: 1.55;
  color: #a1a1a1;
}

.lp-topo-sub code {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  padding: 1px 4px;
  border-radius: 4px;
  background: #1a1a1a;
  color: #ededed;
}

/* Inline Animated SVG Flow Connectors */
.lp-topo-connector {
  display: flex;
  align-items: stretch;
  justify-content: center;
  padding-top: 26px;
}

.lp-topo-svg {
  display: block;
  overflow: visible;
}

.lp-topo-svg-h {
  width: 72px;
  height: 100%;
  min-height: 170px;
}

.lp-topo-svg-v {
  display: none;
  width: 120px;
  height: 34px;
}

.lp-topo-cross {
  stroke: rgba(255, 255, 255, 0.06);
  stroke-width: 1;
  stroke-dasharray: 2 5;
  vector-effect: non-scaling-stroke;
}

.lp-topo-lane {
  transition: opacity 0.2s ease;
}

.lp-topo-lane.dim {
  opacity: 0.2;
}

.lp-track-base {
  stroke: rgba(255, 255, 255, 0.15);
  stroke-width: 1.25;
  stroke-dasharray: 3 4;
  vector-effect: non-scaling-stroke;
  transition: stroke 0.2s ease;
}

.lp-topo-lane.lit .lp-track-base {
  stroke: rgba(82, 168, 255, 0.45);
}

.lp-track-dash {
  stroke: rgba(158, 203, 255, 0.28);
  stroke-width: 1.25;
  stroke-dasharray: 4 10;
  vector-effect: non-scaling-stroke;
  animation: lpDashScroll 1.8s linear infinite;
}

.lp-topo-lane.lit .lp-track-dash {
  stroke: rgba(82, 168, 255, 0.75);
}

.lp-track-halo {
  stroke: rgba(82, 168, 255, 0.34);
  stroke-width: 7;
  stroke-linecap: round;
  stroke-dasharray: 2 118;
  stroke-dashoffset: 122;
  vector-effect: non-scaling-stroke;
  animation: lpPacketTravel 2.4s cubic-bezier(0.4, 0, 0.2, 1) infinite;
}

.lp-track-dot {
  stroke: #9ecbff;
  stroke-width: 2.8;
  stroke-linecap: round;
  stroke-dasharray: 1.5 118.5;
  stroke-dashoffset: 122;
  vector-effect: non-scaling-stroke;
  animation: lpPacketTravel 2.4s cubic-bezier(0.4, 0, 0.2, 1) infinite;
}

.lane-app .lp-track-halo {
  stroke: rgba(98, 192, 115, 0.34);
}

.lane-app .lp-track-dot {
  stroke: #68c77a;
}

.lp-topo-lane.lit .lp-track-halo {
  stroke: rgba(82, 168, 255, 0.52);
  animation-duration: 1.55s;
}

.lp-topo-lane.lit .lp-track-dot {
  stroke: #ffffff;
  animation-duration: 1.55s;
}

.delay-b {
  animation-delay: -0.9s;
}

.delay-c {
  animation-delay: -0.55s;
}

.delay-d {
  animation-delay: -1.45s;
}

.lp-track-tip {
  stroke: rgba(255, 255, 255, 0.35);
  stroke-width: 1.3;
  stroke-linecap: round;
  stroke-linejoin: round;
  vector-effect: non-scaling-stroke;
  transition: stroke 0.2s ease;
}

.lp-topo-lane.lit .lp-track-tip {
  stroke: #9ecbff;
}

/* ==================== WINDOW FOOTER ==================== */
.lp-window-foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 16px;
  background: #18181b;
  border-top: 1px solid rgba(255, 255, 255, 0.12);
  font-size: 0.76rem;
  color: #a1a1a1;
}

.lp-foot-cta {
  color: #ededed !important;
  font-weight: 550;
  text-decoration: none;
}

.lp-foot-cta:hover {
  text-decoration: underline;
}

/* ==================== SHARED GEIST BADGES ==================== */
.lp-badge-green,
.lp-badge-blue,
.lp-badge-amber,
.lp-badge-slate {
  display: inline-flex;
  align-items: center;
  font-family: var(--vp-font-family-mono);
  font-size: 0.68rem;
  font-weight: 550;
  padding: 2px 8px;
  border-radius: 999px;
  border: 1px solid transparent;
  white-space: nowrap;
}

.lp-badge-green {
  background: var(--lp-badge-green-bg);
  color: var(--lp-badge-green-fg);
  border-color: var(--lp-badge-green-border);
}

.lp-badge-blue {
  background: var(--lp-badge-blue-bg);
  color: var(--lp-badge-blue-fg);
  border-color: var(--lp-badge-blue-border);
}

.lp-badge-amber {
  background: var(--lp-badge-amber-bg);
  color: var(--lp-badge-amber-fg);
  border-color: var(--lp-badge-amber-border);
}

.lp-badge-slate {
  background: var(--lp-badge-slate-bg);
  color: var(--lp-badge-slate-fg);
  border-color: var(--lp-badge-slate-border);
}

.text-amber {
  color: #ffb224 !important;
}

.text-green {
  color: #62c073 !important;
}

/* ==================== KEYFRAMES & PAUSE / REDUCED MOTION ==================== */
@keyframes lpDotBreath {
  0% {
    transform: scale(0.85);
    opacity: 0.75;
  }
  70% {
    transform: scale(1.9);
    opacity: 0;
  }
  100% {
    transform: scale(1.9);
    opacity: 0;
  }
}

@keyframes lpAnomalyPulse {
  0%,
  100% {
    border-color: rgba(255, 178, 36, 0.34);
    background: rgba(255, 178, 36, 0.12);
  }
  50% {
    border-color: rgba(255, 178, 36, 0.62);
    background: rgba(255, 178, 36, 0.19);
  }
}

@keyframes lpShimmerSweep {
  0% {
    transform: translateX(-115%);
  }
  100% {
    transform: translateX(315%);
  }
}

@keyframes lpBlink {
  50% {
    opacity: 0;
  }
}

@keyframes lpStageFadeUp {
  from {
    opacity: 0;
    transform: translateY(4px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}

@keyframes lpLineIn {
  from {
    opacity: 0;
  }
  to {
    opacity: 1;
  }
}

@keyframes lpDashScroll {
  from {
    stroke-dashoffset: 28;
  }
  to {
    stroke-dashoffset: 0;
  }
}

@keyframes lpPacketTravel {
  0% {
    stroke-dashoffset: 122;
    opacity: 0;
  }
  10% {
    opacity: 1;
  }
  86% {
    opacity: 1;
  }
  100% {
    stroke-dashoffset: 18;
    opacity: 0;
  }
}

/* Pause continuous animations when off-screen, hidden, or reduced-motion */
.lp-showcase-outer.is-paused .lp-sync-dot::after,
.lp-showcase-outer.is-paused .lp-status-dot.green::after,
.lp-showcase-outer.is-paused .lp-anomaly-pill,
.lp-showcase-outer.is-paused .lp-shimmer-beam,
.lp-showcase-outer.is-paused .lp-trace-dot.pulse::after,
.lp-showcase-outer.is-paused .lp-live-pill i::after,
.lp-showcase-outer.is-paused .lp-cursor,
.lp-showcase-outer.is-paused .lp-track-dash,
.lp-showcase-outer.is-paused .lp-track-halo,
.lp-showcase-outer.is-paused .lp-track-dot {
  animation-play-state: paused;
}

@media (prefers-reduced-motion: reduce) {
  .lp-sync-dot::after,
  .lp-status-dot.green::after,
  .lp-anomaly-pill,
  .lp-shimmer-beam,
  .lp-trace-dot.pulse::after,
  .lp-live-pill i::after,
  .lp-cursor,
  .lp-track-dash,
  .lp-track-halo,
  .lp-track-dot,
  .lp-stage-in,
  .lp-term-line {
    animation: none !important;
  }

  .lp-track-halo,
  .lp-track-dot {
    opacity: 0;
  }

  .lp-bar i,
  .lp-tab-fade-enter-active,
  .lp-tab-fade-leave-active {
    transition: none !important;
  }
}

/* ==================== RESPONSIVE ==================== */
@media (max-width: 1024px) {
  .lp-mock-shell {
    grid-template-columns: 1fr;
  }
  .lp-mock-sidebar {
    display: none;
  }
  .lp-host-cards {
    grid-template-columns: 1fr;
  }
  .lp-mock-claude {
    grid-template-columns: 1fr;
  }
  .lp-topo-flow {
    grid-template-columns: 1fr;
    gap: 4px;
  }
  .lp-topo-connector {
    padding-top: 0;
  }
  .lp-topo-svg-h {
    display: none;
  }
  .lp-topo-svg-v {
    display: block;
  }
}

@media (max-width: 640px) {
  .lp-window-bar {
    padding: 10px 12px;
    gap: 8px;
  }
  .lp-window-addr {
    display: none;
  }
  .lp-window-body {
    min-height: 340px;
    padding: 12px;
  }
  .lp-ptab {
    padding: 4px 8px;
    font-size: 0.72rem;
  }
  .lp-mock-kpi-bar {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .lp-term-code {
    padding: 12px;
    font-size: 0.7rem;
  }
  .lp-term-lg {
    padding: 12px;
    font-size: 0.72rem;
  }
  .lp-window-foot {
    padding: 10px 12px;
  }
}
</style>
