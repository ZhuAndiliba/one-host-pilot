<script setup lang="ts">
import { ref, nextTick, onMounted, onUnmounted } from 'vue'
import OdometerText from './OdometerText.vue'

interface MetricItem {
  id: string
  start: string
  target: string
  label: string
  detail: string
  accent: 'green' | 'blue' | 'amber' | 'neutral'
}

const METRICS: readonly MetricItem[] = [
  {
    id: 'inbound-ports',
    start: '9 端口',
    target: '0 端口',
    label: '被管机免开入站端口',
    detail: '轻量探针主动上报，不增暴露面',
    accent: 'green',
  },
  {
    id: 'sync-cycle',
    start: '60s',
    target: '15s',
    label: '多机状态实时同步',
    detail: '离线或异常如实提示，绝不伪装 0%',
    accent: 'blue',
  },
  {
    id: 'ai-tools',
    start: '00 项',
    target: '34 项',
    label: '内置 AI 运维工具',
    detail: '查盘、看日志、改容器，写操作需你审批',
    accent: 'amber',
  },
  {
    id: 'plugins',
    start: '00 个',
    target: '12 个',
    label: '核心模块按需开关',
    detail: '不用的功能随时隐藏，不删已有数据',
    accent: 'neutral',
  },
]

const stripRef = ref<HTMLElement | null>(null)
// Initialize with real target values so SSR HTML & reduced-motion users always see truthful numbers.
const currentValues = ref<string[]>(METRICS.map((m) => m.target))
const isPriming = ref(false)
const hasRolled = ref(false)

let observer: IntersectionObserver | null = null
let timers: ReturnType<typeof setTimeout>[] = []

function clearTimers() {
  for (const t of timers) clearTimeout(t)
  timers = []
}

function triggerRoll() {
  if (hasRolled.value) return
  hasRolled.value = true
  if (observer) {
    observer.disconnect()
    observer = null
  }
  METRICS.forEach((metric, idx) => {
    const t = setTimeout(() => {
      currentValues.value[idx] = metric.target
    }, idx * 85)
    timers.push(t)
  })
}

onMounted(() => {
  if (typeof window === 'undefined') return
  const reduced =
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches

  if (reduced || typeof window.IntersectionObserver === 'undefined' || !stripRef.value) {
    hasRolled.value = true
    return
  }

  // Silently prime to starting placeholder values before scroll-into-view trigger.
  isPriming.value = true
  currentValues.value = METRICS.map((m) => m.start)

  nextTick(() => {
    isPriming.value = false
    const el = stripRef.value
    if (!el) {
      currentValues.value = METRICS.map((m) => m.target)
      hasRolled.value = true
      return
    }

    observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          // Wait a brief tick after priming so the browser commits the starting frame.
          const startTimer = setTimeout(() => {
            triggerRoll()
          }, 60)
          timers.push(startTimer)
        }
      },
      {
        threshold: 0.15,
        rootMargin: '0px 0px -16px 0px',
      },
    )
    observer.observe(el)
  })
})

onUnmounted(() => {
  if (observer) {
    observer.disconnect()
    observer = null
  }
  clearTimers()
})
</script>

<template>
  <section ref="stripRef" class="lp-strip" aria-label="核心架构指标">
    <div class="lp-container">
      <div class="lp-strip-grid">
        <div
          v-for="(item, idx) in METRICS"
          :key="item.id"
          class="lp-stat"
          :class="[`accent-${item.accent}`, { 'is-settled': hasRolled }]"
        >
          <div class="lp-stat-num">
            <OdometerText :value="currentValues[idx]" :instant="isPriming" />
          </div>
          <div class="lp-stat-label">{{ item.label }}</div>
          <div class="lp-stat-desc">{{ item.detail }}</div>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.lp-container {
  max-width: 1180px;
  margin: 0 auto;
  padding: 0 24px;
}

.lp-strip {
  border-top: 1px solid var(--lp-border);
  border-bottom: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
}

.lp-strip-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  border-left: 1px solid var(--lp-border);
  border-right: 1px solid var(--lp-border);
}

.lp-stat {
  position: relative;
  padding: 28px 20px;
  text-align: center;
  border-right: 1px solid var(--lp-border);
  transition: background 0.16s ease;
}

.lp-stat:last-child {
  border-right: none;
}

.lp-stat:hover {
  background: var(--lp-surface);
}

.lp-stat-num {
  font-family: var(--vp-font-family-mono);
  font-size: clamp(1.48rem, 2.3vw, 1.92rem);
  font-weight: 700;
  letter-spacing: -0.04em;
  line-height: 1.2;
  color: var(--lp-text);
  font-variant-numeric: tabular-nums lining-nums;
}

.lp-stat-label {
  margin-top: 8px;
  font-family: var(--vp-font-family-base);
  font-size: 0.87rem;
  font-weight: 600;
  letter-spacing: -0.015em;
  color: var(--lp-text);
}

.lp-stat-desc {
  margin-top: 4px;
  font-size: 0.77rem;
  line-height: 1.5;
  color: var(--lp-muted);
}

@media (max-width: 1024px) {
  .lp-strip-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .lp-stat:nth-child(2n) {
    border-right: none;
  }

  .lp-stat:nth-child(-n + 2) {
    border-bottom: 1px solid var(--lp-border);
  }
}

@media (max-width: 640px) {
  .lp-container {
    padding: 0 16px;
  }

  .lp-stat {
    padding: 20px 12px;
  }

  .lp-stat-num {
    font-size: 1.38rem;
  }

  .lp-stat-label {
    font-size: 0.82rem;
  }

  .lp-stat-desc {
    font-size: 0.72rem;
  }
}
</style>
