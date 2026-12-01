<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch, type HTMLAttributes } from 'vue'
import { buildInkMarkerSweepPath, buildInkPillPath, type InkSeed } from '@/lib/ink'
import { cn } from '@/lib/utils'
import { useThemeStore } from '@/stores/theme'

export type InkBadgeStatus =
  | 'online'
  | 'degraded'
  | 'offline'
  | 'stale'
  | 'missing'
  | 'ok'
  | 'normal'
  | 'warn'
  | 'error'
  | 'danger'
  | 'unknown'
  | 'muted'
  | 'accent'

export interface InkBadgeProps {
  status?: InkBadgeStatus
  /** Explicit text label; overridden by default slot if provided */
  label?: string
  /** Show status indicator glyph before label */
  dot?: boolean
  size?: 'xs' | 'sm'
  /** Force dashed ink outline (auto-enabled for stale / missing / unknown) */
  dashed?: boolean
  seed?: InkSeed
  class?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<InkBadgeProps>(), {
  status: 'muted',
  dot: true,
  size: 'xs',
  dashed: undefined,
})

const { isLooseleaf } = useThemeStore()
const fallbackId = useId()
const hostRef = ref<HTMLElement | null>(null)
const box = ref({ width: 58, height: 20 })
let observer: ResizeObserver | null = null

function measure(el: HTMLElement) {
  const rect = el.getBoundingClientRect()
  const w = Math.max(24, Math.round(rect.width))
  const h = Math.max(16, Math.round(rect.height))
  if (w !== box.value.width || h !== box.value.height) {
    box.value = { width: w, height: h }
  }
}

onMounted(() => {
  if (!hostRef.value) return
  measure(hostRef.value)
  if (typeof ResizeObserver !== 'undefined') {
    observer = new ResizeObserver(() => {
      if (hostRef.value) measure(hostRef.value)
    })
    observer.observe(hostRef.value)
  }
})

watch(isLooseleaf, async (active) => {
  if (active) {
    await nextTick()
    if (hostRef.value) measure(hostRef.value)
  }
})

onBeforeUnmount(() => {
  observer?.disconnect()
  observer = null
})

interface StatusVisual {
  defaultLabel: string
  textColor: string
  bgColor: string
  borderColor: string
  dotStyle: 'solid' | 'ring' | 'hollow' | 'dash'
  autoDashed: boolean
}

const STATUS_MAP: Record<InkBadgeStatus, StatusVisual> = {
  online: {
    defaultLabel: '在线',
    textColor: 'var(--ll-ok)',
    bgColor: 'var(--ll-ok-bg)',
    borderColor: 'var(--ll-ok-border)',
    dotStyle: 'solid',
    autoDashed: false,
  },
  ok: {
    defaultLabel: '正常',
    textColor: 'var(--ll-ok)',
    bgColor: 'var(--ll-ok-bg)',
    borderColor: 'var(--ll-ok-border)',
    dotStyle: 'solid',
    autoDashed: false,
  },
  normal: {
    defaultLabel: '正常',
    textColor: 'var(--ll-ok)',
    bgColor: 'var(--ll-ok-bg)',
    borderColor: 'var(--ll-ok-border)',
    dotStyle: 'solid',
    autoDashed: false,
  },
  degraded: {
    defaultLabel: '降级',
    textColor: 'var(--ll-warn)',
    bgColor: 'var(--ll-warn-bg)',
    borderColor: 'var(--ll-warn-border)',
    dotStyle: 'solid',
    autoDashed: false,
  },
  warn: {
    defaultLabel: '告警',
    textColor: 'var(--ll-warn)',
    bgColor: 'var(--ll-warn-bg)',
    borderColor: 'var(--ll-warn-border)',
    dotStyle: 'solid',
    autoDashed: false,
  },
  error: {
    defaultLabel: '异常',
    textColor: 'var(--ll-danger)',
    bgColor: 'var(--ll-danger-bg)',
    borderColor: 'var(--ll-danger-border)',
    dotStyle: 'solid',
    autoDashed: false,
  },
  danger: {
    defaultLabel: '异常',
    textColor: 'var(--ll-danger)',
    bgColor: 'var(--ll-danger-bg)',
    borderColor: 'var(--ll-danger-border)',
    dotStyle: 'solid',
    autoDashed: false,
  },
  stale: {
    defaultLabel: '旧样本',
    textColor: 'var(--ll-stale)',
    bgColor: 'var(--ll-stale-bg)',
    borderColor: 'var(--ll-stale-border)',
    dotStyle: 'ring',
    autoDashed: true,
  },
  offline: {
    defaultLabel: '断联',
    textColor: 'var(--ll-muted-state)',
    bgColor: 'var(--ll-muted-state-bg)',
    borderColor: 'var(--ll-muted-state-border)',
    dotStyle: 'hollow',
    autoDashed: false,
  },
  missing: {
    defaultLabel: '缺测',
    textColor: 'var(--ll-muted-state)',
    bgColor: 'var(--ll-muted-state-bg)',
    borderColor: 'var(--ll-muted-state-border)',
    dotStyle: 'dash',
    autoDashed: true,
  },
  unknown: {
    defaultLabel: '未知',
    textColor: 'var(--ll-muted-state)',
    bgColor: 'var(--ll-muted-state-bg)',
    borderColor: 'var(--ll-muted-state-border)',
    dotStyle: 'hollow',
    autoDashed: true,
  },
  muted: {
    defaultLabel: '停用',
    textColor: 'var(--ll-muted-state)',
    bgColor: 'var(--ll-muted-state-bg)',
    borderColor: 'var(--ll-muted-state-border)',
    dotStyle: 'hollow',
    autoDashed: false,
  },
  accent: {
    defaultLabel: '已标记',
    textColor: 'var(--ll-marker)',
    bgColor: 'var(--ll-marker-soft)',
    borderColor: 'var(--ll-marker-border)',
    dotStyle: 'solid',
    autoDashed: false,
  },
}

const visual = computed(() => STATUS_MAP[props.status])
const isDashed = computed(() => (props.dashed !== undefined ? props.dashed : visual.value.autoDashed))
const displayLabel = computed(() => props.label ?? visual.value.defaultLabel)
const resolvedSeed = computed(() => props.seed ?? `${props.status}:${props.label ?? fallbackId}`)

const pillPath = computed(() =>
  isLooseleaf.value
    ? buildInkPillPath({
        width: box.value.width,
        height: box.value.height,
        seed: resolvedSeed.value,
        inset: 1.5,
        jitter: 0.9,
      })
    : ''
)

const pillSecondaryPath = computed(() =>
  isLooseleaf.value
    ? buildInkPillPath({
        width: box.value.width,
        height: box.value.height,
        seed: `${resolvedSeed.value}:s2`,
        inset: 1.25,
        jitter: 1.05,
      })
    : ''
)

const markerSweepPath = computed(() =>
  isLooseleaf.value
    ? buildInkMarkerSweepPath({
        width: box.value.width,
        height: box.value.height,
        seed: `${resolvedSeed.value}:fill`,
        paddingX: 2,
        paddingY: 2.2,
        slant: 2.2,
        jitter: 0.7,
      })
    : ''
)
</script>

<template>
  <span
    ref="hostRef"
    :style="
      isLooseleaf
        ? { color: visual.textColor }
        : {
            color: visual.textColor,
            backgroundColor: visual.bgColor,
            borderColor: visual.borderColor,
          }
    "
    :class="
      cn(
        'relative inline-flex shrink-0 items-center gap-1.5 font-medium leading-none whitespace-nowrap select-none',
        isLooseleaf
          ? 'rounded-[5px]'
          : ['rounded-md border', isDashed && 'border-dashed'],
        size === 'xs' ? 'h-5 px-2 text-[11px]' : 'h-6 px-2.5 text-xs',
        props.class
      )
    "
  >
    <!-- Looseleaf Mode: Hand-Drawn Pill SVG -->
    <svg
      v-if="isLooseleaf"
      aria-hidden="true"
      class="ll-ink-svg"
      :viewBox="`0 0 ${box.width} ${box.height}`"
      preserveAspectRatio="none"
    >
      <!-- Hand-brushed highlighter wash fill -->
      <path :d="markerSweepPath" :fill="visual.bgColor" />
      <!-- Secondary light pen pass -->
      <path
        :d="pillSecondaryPath"
        fill="none"
        :stroke="visual.borderColor"
        stroke-width="1"
        opacity="0.28"
        :stroke-dasharray="isDashed ? '3.5 2.5' : undefined"
        stroke-linecap="round"
        stroke-linejoin="round"
      />
      <!-- Primary hand-drawn pill ink stroke -->
      <path
        :d="pillPath"
        fill="none"
        :stroke="visual.borderColor"
        stroke-width="1.35"
        :stroke-dasharray="isDashed ? '3.5 2.5' : undefined"
        stroke-linecap="round"
        stroke-linejoin="round"
      />
    </svg>

    <!-- Status Indicator Dot -->
    <span
      v-if="dot"
      aria-hidden="true"
      class="relative z-[1] inline-flex shrink-0 items-center justify-center"
    >
      <template v-if="isLooseleaf">
        <!-- Hand-inked solid dot -->
        <svg
          v-if="visual.dotStyle === 'solid'"
          class="h-2 w-2 overflow-visible"
          viewBox="0 0 8 8"
        >
          <path
            d="M 4.1 1.4 C 5.8 1.2 6.8 2.5 6.6 4.1 C 6.4 5.8 5.2 6.7 3.7 6.5 C 2.1 6.3 1.2 5.1 1.5 3.6 C 1.7 2.1 2.8 1.5 4.1 1.4 Z"
            fill="currentColor"
          />
        </svg>
        <!-- Hand-inked dashed ring (stale) -->
        <svg
          v-else-if="visual.dotStyle === 'ring'"
          class="h-2.5 w-2.5 overflow-visible"
          viewBox="0 0 10 10"
        >
          <path
            d="M 5.1 1.3 C 7.2 1.2 8.8 2.8 8.6 5.1 C 8.4 7.3 6.8 8.7 4.8 8.6 C 2.6 8.4 1.3 6.8 1.5 4.8 C 1.7 2.7 3.2 1.4 5.1 1.3"
            fill="none"
            stroke="currentColor"
            stroke-width="1.35"
            stroke-dasharray="2.4 1.8"
            stroke-linecap="round"
          />
        </svg>
        <!-- Hand-inked hollow circle (offline/muted/unknown) -->
        <svg
          v-else-if="visual.dotStyle === 'hollow'"
          class="h-2 w-2 overflow-visible"
          viewBox="0 0 8 8"
        >
          <path
            d="M 4.2 1.3 C 5.9 1.2 6.8 2.6 6.6 4.2 C 6.4 5.8 5.1 6.8 3.6 6.6 C 2.0 6.4 1.2 5.0 1.4 3.5 C 1.6 2.0 2.9 1.3 4.2 1.3"
            fill="none"
            stroke="currentColor"
            stroke-width="1.4"
            stroke-linecap="round"
          />
        </svg>
        <!-- Hand-inked dash (missing) -->
        <svg
          v-else
          class="h-2 w-2.5 overflow-visible"
          viewBox="0 0 10 8"
        >
          <path
            d="M 1.2 4.3 Q 5.1 3.3 8.8 4.1"
            fill="none"
            stroke="currentColor"
            stroke-width="1.5"
            stroke-linecap="round"
          />
        </svg>
      </template>

      <!-- shadcn Mode: Crisp Geometric Status Indicator -->
      <template v-else>
        <span
          v-if="visual.dotStyle === 'solid'"
          class="h-1.5 w-1.5 rounded-full bg-current"
        />
        <span
          v-else-if="visual.dotStyle === 'ring'"
          class="h-2 w-2 rounded-full border border-dashed border-current"
        />
        <span
          v-else-if="visual.dotStyle === 'hollow'"
          class="h-1.5 w-1.5 rounded-full border-[1.5px] border-current"
        />
        <span
          v-else
          class="h-[1.5px] w-2 rounded-full bg-current"
        />
      </template>
    </span>

    <span class="relative z-[1]">
      <slot>{{ displayLabel }}</slot>
    </span>
  </span>
</template>
