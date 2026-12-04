<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch, type HTMLAttributes } from 'vue'
import { buildInkHatchPath, buildInkRectPath } from '@/lib/ink'
import { cn } from '@/lib/utils'
import { THEME_SETTLED_EVENT, useThemeStore } from '@/stores/theme'

export type MetricReadingTone = 'auto' | 'normal' | 'ok' | 'warn' | 'danger' | 'muted'

export interface MetricReadingProps {
  /** Short metric name, e.g. CPU / 内存 / 磁盘 / 负载 */
  label?: string
  /** Numeric or formatted reading; null / undefined / NaN ALWAYS renders as missing, never 0% */
  value: number | string | null | undefined
  /** Unit suffix appended to numeric values, e.g. '%', 'GB', 'Mbps', 'ms' */
  unit?: string
  /** Fixed decimal places for numbers (default: integers stay whole, floats use 1 decimal) */
  decimals?: number
  /** Secondary aligned detail, e.g. '6.4/16G' */
  secondary?: string | null
  /** Explicit percentage [0-100] for progress bar; inferred from value when unit === '%' */
  percent?: number | null
  /** Force show/hide slim percentage bar (auto-shown when percent is provided or unit === '%') */
  showBar?: boolean
  /** Mark reading as repeated / stale sample */
  stale?: boolean
  /** Optional short badge/tag when stale is true (e.g. '旧') */
  staleText?: string
  /** Placeholder text when value is null / undefined / NaN (default '缺测'; pass '—' for compact tables) */
  missingText?: string
  /** Auto-tone percentage thresholds */
  warnAt?: number
  dangerAt?: number
  tone?: MetricReadingTone
  /** Visual layout density */
  layout?: 'stacked' | 'row' | 'inline'
  /** Enlarged high-contrast hero numeric reading */
  emphasis?: boolean
  align?: 'left' | 'right'
  title?: string
  class?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<MetricReadingProps>(), {
  missingText: '缺测',
  warnAt: 75,
  dangerAt: 90,
  tone: 'auto',
  layout: 'stacked',
  emphasis: false,
  align: 'left',
  stale: false,
  showBar: undefined,
})

const { isLooseleaf } = useThemeStore()
const uid = useId()
const barRef = ref<HTMLElement | null>(null)
const barWidth = ref(120)
let observer: ResizeObserver | null = null
let rafId: number | null = null

function measureBar() {
  if (!barRef.value) return
  const w = Math.max(24, Math.round(barRef.value.getBoundingClientRect().width))
  if (w !== barWidth.value) {
    barWidth.value = w
  }
}

function scheduleMeasureBar() {
  measureBar()
  if (typeof window === 'undefined') return
  if (rafId !== null) window.cancelAnimationFrame(rafId)
  rafId = window.requestAnimationFrame(() => {
    rafId = null
    measureBar()
  })
}

function handleThemeSettled() {
  if (isLooseleaf.value) {
    scheduleMeasureBar()
  }
}

function attachObserver() {
  observer?.disconnect()
  observer = null
  if (!barRef.value) return
  scheduleMeasureBar()
  if (typeof ResizeObserver !== 'undefined') {
    observer = new ResizeObserver(measureBar)
    observer.observe(barRef.value)
  }
}

onMounted(() => {
  attachObserver()
  if (typeof window !== 'undefined') {
    window.addEventListener(THEME_SETTLED_EVENT, handleThemeSettled)
  }
})
watch(barRef, attachObserver)
watch(isLooseleaf, async (active) => {
  if (active) {
    await nextTick()
    attachObserver()
  }
})
onBeforeUnmount(() => {
  observer?.disconnect()
  observer = null
  if (typeof window !== 'undefined') {
    if (rafId !== null) {
      window.cancelAnimationFrame(rafId)
      rafId = null
    }
    window.removeEventListener(THEME_SETTLED_EVENT, handleThemeSettled)
  }
})

const isMissing = computed(() => {
  if (props.value === null || props.value === undefined) return true
  if (typeof props.value === 'number') return !Number.isFinite(props.value)
  return props.value.trim() === ''
})

const numericValue = computed<number | null>(() => {
  if (isMissing.value) return null
  if (typeof props.value === 'number') return props.value
  return null
})

const formattedValue = computed(() => {
  if (isMissing.value) return props.missingText
  if (typeof props.value === 'string') {
    return props.unit ? `${props.value}${props.unit}` : props.value
  }
  const num = props.value as number
  const formatted =
    props.decimals !== undefined
      ? num.toFixed(props.decimals)
      : Number.isInteger(num)
        ? String(num)
        : num.toFixed(1)
  return props.unit ? `${formatted}${props.unit}` : formatted
})

const resolvedPercent = computed<number | null>(() => {
  if (isMissing.value) return null
  if (props.percent !== undefined) {
    if (props.percent === null || !Number.isFinite(props.percent)) return null
    return Math.min(100, Math.max(0, props.percent))
  }
  if (props.unit === '%' && numericValue.value !== null) {
    return Math.min(100, Math.max(0, numericValue.value))
  }
  return null
})

const shouldRenderBar = computed(() => {
  if (props.layout === 'inline') return false
  if (props.showBar !== undefined) return props.showBar
  return props.percent !== undefined || props.unit === '%'
})

const effectiveTone = computed<'normal' | 'ok' | 'warn' | 'danger' | 'stale' | 'muted'>(() => {
  if (isMissing.value) return 'muted'
  if (props.stale) return 'stale'
  if (props.tone !== 'auto') return props.tone
  const pct = resolvedPercent.value
  if (pct !== null) {
    if (pct >= props.dangerAt) return 'danger'
    if (pct >= props.warnAt) return 'warn'
  }
  return 'normal'
})

const valueColorClass = computed(() => {
  switch (effectiveTone.value) {
    case 'ok':
      return 'text-status-ok'
    case 'warn':
      return 'text-status-warn'
    case 'danger':
      return 'text-status-danger'
    case 'stale':
      return 'text-status-stale'
    case 'muted':
      return 'text-ink-faint'
    default:
      return 'text-ink'
  }
})

const barFillColor = computed(() => {
  switch (effectiveTone.value) {
    case 'ok':
      return 'var(--ll-ok-bar)'
    case 'warn':
      return 'var(--ll-warn-bar)'
    case 'danger':
      return 'var(--ll-danger-bar)'
    case 'stale':
      return 'var(--ll-stale-bar)'
    case 'muted':
      return 'var(--ll-muted-state-bar)'
    default:
      return isLooseleaf.value ? 'var(--ll-marker)' : 'var(--ds-gray-1000)'
  }
})

const barHeight = computed(() => (props.layout === 'row' ? 8 : 7))
const barSeed = computed(() => `metric:${props.label ?? uid}`)

const barFramePath = computed(() =>
  isLooseleaf.value
    ? buildInkRectPath({
        width: barWidth.value,
        height: barHeight.value,
        seed: barSeed.value,
        radius: 2.5,
        inset: 1.1,
        density: 'subtle',
        jitter: 0.65,
        overshoot: 0.85,
        segmentLength: 26,
      })
    : ''
)

const fillPx = computed(() => {
  if (resolvedPercent.value === null) return 0
  const innerW = Math.max(0, barWidth.value - 3)
  if (resolvedPercent.value <= 0) return 0
  return Math.max(2.5, (innerW * resolvedPercent.value) / 100)
})

const barHatchPath = computed(() => {
  if (!isLooseleaf.value || fillPx.value < 2) return ''
  return buildInkHatchPath({
    width: Math.max(4, fillPx.value),
    height: Math.max(3, barHeight.value - 2.4),
    seed: `${barSeed.value}:fill`,
    spacing: props.stale ? 5.5 : 4.2,
    angleDeg: 54,
    inset: 0.4,
    jitter: 0.55,
  })
})

const computedTitle = computed(() => {
  if (props.title) return props.title
  if (isMissing.value) return `${props.label ? `${props.label}：` : ''}暂无有效样本（缺测，非 0）`
  if (props.stale) return `${props.label ? `${props.label}：` : ''}${formattedValue.value}（旧样本，非最新采集）`
  return undefined
})
</script>

<template>
  <!-- Ultra-compact single row: Label | progress bar | aligned tabular value -->
  <div
    v-if="layout === 'row'"
    :title="computedTitle"
    :class="cn('flex items-center gap-2 min-w-0', props.class)"
  >
    <span
      v-if="label"
      class="w-9 shrink-0 truncate text-[11px] text-ink-muted"
    >
      {{ label }}
    </span>

    <div
      v-if="shouldRenderBar"
      ref="barRef"
      :class="
        isLooseleaf
          ? ['relative h-[8px] flex-1 rounded-[2px] bg-paper-2/80', isMissing && 'opacity-75']
          : [
              'relative h-1.5 flex-1 overflow-hidden rounded-full',
              isMissing
                ? 'border border-dashed border-[var(--ds-gray-alpha-400)] bg-[var(--ds-gray-100)]'
                : 'bg-[var(--ds-gray-200)]',
            ]
      "
    >
      <svg
        v-if="isLooseleaf"
        aria-hidden="true"
        class="block h-full w-full overflow-visible"
        :viewBox="`0 0 ${barWidth} ${barHeight}`"
        preserveAspectRatio="none"
      >
        <!-- Hand-drawn marker wash + diagonal pen hatch fill -->
        <g v-if="resolvedPercent !== null && fillPx > 0" :opacity="stale ? 0.72 : 1">
          <rect
            x="1.5"
            y="1.2"
            :width="fillPx"
            :height="Math.max(2, barHeight - 2.4)"
            rx="1"
            :fill="barFillColor"
            opacity="0.32"
          />
          <g transform="translate(1.5, 1.2)">
            <path
              :d="barHatchPath"
              fill="none"
              :stroke="barFillColor"
              stroke-width="1.55"
              stroke-linecap="round"
            />
          </g>
          <!-- Crisp vertical pen stop mark at fill tip -->
          <line
            :x1="1.5 + fillPx"
            y1="1.4"
            :x2="1.5 + fillPx"
            :y2="barHeight - 1.4"
            :stroke="barFillColor"
            stroke-width="1.35"
            stroke-linecap="round"
          />
        </g>

        <!-- Hand-drawn trough outline -->
        <path
          :d="barFramePath"
          fill="none"
          :stroke="isMissing ? 'var(--ll-ink-faint)' : 'var(--ll-border)'"
          stroke-width="1.15"
          :stroke-dasharray="isMissing ? '3.5 2.5' : undefined"
          stroke-linecap="round"
          stroke-linejoin="round"
        />
      </svg>

      <!-- Geist Mode: Smooth crisp progress bar -->
      <div
        v-else-if="resolvedPercent !== null && resolvedPercent > 0"
        class="h-full rounded-full transition-[width] duration-200"
        :class="stale ? 'opacity-65' : ''"
        :style="{
          width: `${resolvedPercent}%`,
          backgroundColor: barFillColor,
        }"
      />
    </div>

    <div class="flex shrink-0 items-baseline gap-1">
      <span
        v-if="stale && !isMissing"
        class="inline-block h-1.5 w-1.5 shrink-0 self-center rounded-full border border-dashed border-status-stale"
        title="旧样本"
      />
      <span
        :class="
          cn(
            'font-mono-num text-xs font-medium leading-none tracking-tight',
            align === 'right' ? 'text-right' : '',
            isMissing && 'border-b border-dashed border-[var(--ll-ink-faint)] pb-[1px]',
            valueColorClass
          )
        "
      >
        {{ formattedValue }}
      </span>
      <span
        v-if="secondary && !isMissing"
        class="font-mono-num text-[11px] text-ink-muted"
      >
        {{ secondary }}
      </span>
    </div>
  </div>

  <!-- Inline key/value cell without progress bar -->
  <div
    v-else-if="layout === 'inline'"
    :title="computedTitle"
    :class="cn('inline-flex items-baseline gap-1.5 min-w-0', props.class)"
  >
    <span v-if="label" class="shrink-0 text-[11px] text-ink-muted">
      {{ label }}
    </span>
    <span
      :class="
        cn(
          'font-mono-num text-xs font-medium leading-none',
          isMissing && 'border-b border-dashed border-[var(--ll-ink-faint)] pb-[1px]',
          valueColorClass
        )
      "
    >
      {{ formattedValue }}
    </span>
    <span
      v-if="stale && !isMissing && staleText"
      :class="
        isLooseleaf
          ? 'rounded border border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg px-1 py-0.5 text-[10px] leading-none text-status-stale'
          : 'rounded-full border border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg px-1.5 py-0.5 text-[10px] leading-none text-status-stale'
      "
    >
      {{ staleText }}
    </span>
    <span
      v-if="secondary && !isMissing"
      class="font-mono-num truncate text-[11px] text-ink-muted"
    >
      {{ secondary }}
    </span>
  </div>

  <!-- Stacked metric cell: label + aligned tabular value & progress bar below -->
  <div
    v-else
    :title="computedTitle"
    :class="cn('flex flex-col gap-1 min-w-0', props.class)"
  >
    <div class="flex items-baseline justify-between gap-1.5 min-w-0">
      <div class="flex items-center gap-1 min-w-0">
        <span v-if="label" class="truncate text-[11px] text-ink-muted">
          {{ label }}
        </span>
        <span
          v-if="stale && !isMissing"
          :class="
            isLooseleaf
              ? 'shrink-0 rounded border border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg px-1 py-[1px] text-[10px] leading-none text-status-stale'
              : 'shrink-0 rounded-full border border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg px-1.5 py-[1px] text-[10px] leading-none text-status-stale'
          "
        >
          {{ staleText || '旧样本' }}
        </span>
      </div>

      <span
        :class="
          cn(
            'font-mono-num shrink-0 leading-none tracking-tight',
            emphasis ? 'text-[18px] font-bold' : 'text-xs font-semibold',
            isMissing && 'border-b border-dashed border-[var(--ll-ink-faint)] pb-[1px]',
            valueColorClass
          )
        "
      >
        {{ formattedValue }}
      </span>
    </div>

    <div
      v-if="shouldRenderBar"
      ref="barRef"
      :class="
        isLooseleaf
          ? [
              'relative h-[7px] w-full rounded-[2px] bg-paper-2/80',
              isMissing ? 'opacity-75' : '',
              stale && !isMissing ? 'll-stale-hatch' : '',
            ]
          : [
              'relative w-full overflow-hidden rounded-full',
              emphasis ? 'h-1.5' : 'h-1',
              isMissing
                ? 'border border-dashed border-[var(--ds-gray-alpha-400)] bg-[var(--ds-gray-100)]'
                : 'bg-[var(--ds-gray-200)]',
            ]
      "
    >
      <svg
        v-if="isLooseleaf"
        aria-hidden="true"
        class="block h-full w-full overflow-visible"
        :viewBox="`0 0 ${barWidth} ${barHeight}`"
        preserveAspectRatio="none"
      >
        <g v-if="resolvedPercent !== null && fillPx > 0" :opacity="stale ? 0.72 : 1">
          <rect
            x="1.5"
            y="1.2"
            :width="fillPx"
            :height="Math.max(2, barHeight - 2.4)"
            rx="1"
            :fill="barFillColor"
            opacity="0.32"
          />
          <g transform="translate(1.5, 1.2)">
            <path
              :d="barHatchPath"
              fill="none"
              :stroke="barFillColor"
              stroke-width="1.5"
              stroke-linecap="round"
            />
          </g>
          <line
            :x1="1.5 + fillPx"
            y1="1.3"
            :x2="1.5 + fillPx"
            :y2="barHeight - 1.3"
            :stroke="barFillColor"
            stroke-width="1.3"
            stroke-linecap="round"
          />
        </g>

        <path
          :d="barFramePath"
          fill="none"
          :stroke="isMissing ? 'var(--ll-ink-faint)' : 'var(--ll-border)'"
          stroke-width="1.15"
          :stroke-dasharray="isMissing ? '3.5 2.5' : undefined"
          stroke-linecap="round"
          stroke-linejoin="round"
        />
      </svg>

      <!-- Geist Mode: Smooth crisp progress bar -->
      <div
        v-else-if="resolvedPercent !== null && resolvedPercent > 0"
        class="h-full rounded-full transition-[width] duration-200"
        :class="stale ? 'opacity-65' : ''"
        :style="{
          width: `${resolvedPercent}%`,
          backgroundColor: barFillColor,
        }"
      />
    </div>

    <div
      v-if="secondary && !isMissing"
      class="font-mono-num truncate text-[11px] leading-none text-ink-muted"
      :class="align === 'right' ? 'text-right' : 'text-left'"
    >
      {{ secondary }}
    </div>
  </div>
</template>
