<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch, type HTMLAttributes } from 'vue'
import {
  buildInkDoubleRectPath,
  buildInkHatchPath,
  buildInkHighlightPath,
  INK_PRESETS,
  type InkDensity,
  type InkSeed,
} from '@/lib/ink'
import { cn } from '@/lib/utils'
import { THEME_SETTLED_EVENT, useThemeStore } from '@/stores/theme'

export type InkCardStatus =
  | 'none'
  | 'ok'
  | 'normal'
  | 'online'
  | 'warn'
  | 'degraded'
  | 'danger'
  | 'error'
  | 'stale'
  | 'offline'
  | 'muted'

export interface InkCardProps {
  /** Deterministic seed for hand-drawn SVG border path */
  seed?: InkSeed
  /** Stroke organic density preset */
  density?: InkDensity
  /** Border corner radius in px */
  radius?: number
  /** Optional semantic status ink bar on left or top edge */
  status?: InkCardStatus
  /** Position of the optional status ink bar */
  statusPosition?: 'left' | 'top'
  /** Compact internal padding preset */
  padding?: 'none' | 'xs' | 'sm' | 'md'
  /** Interactive hover ink intensification & pointer cursor */
  interactive?: boolean
  /** Highlight card as active/selected with marker ink */
  selected?: boolean
  /** Mark card as carrying stale sample data */
  stale?: boolean
  /** HTML element tag */
  as?: 'div' | 'section' | 'article' | 'aside'
  class?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<InkCardProps>(), {
  density: 'subtle',
  radius: 6,
  status: 'none',
  statusPosition: 'left',
  padding: 'sm',
  interactive: false,
  selected: false,
  stale: false,
  as: 'div',
})

const { isLooseleaf } = useThemeStore()
const fallbackId = useId()
const resolvedSeed = computed(() => props.seed ?? fallbackId)

const rootRef = ref<HTMLElement | null>(null)
const box = ref({ width: 320, height: 140 })

let observer: ResizeObserver | null = null
let rafId: number | null = null

function measure(el: HTMLElement) {
  const rect = el.getBoundingClientRect()
  const w = Math.max(24, Math.round(rect.width))
  const h = Math.max(24, Math.round(rect.height))
  if (w !== box.value.width || h !== box.value.height) {
    box.value = { width: w, height: h }
  }
}

function scheduleMeasure() {
  if (rootRef.value) measure(rootRef.value)
  if (typeof window === 'undefined') return
  if (rafId !== null) window.cancelAnimationFrame(rafId)
  rafId = window.requestAnimationFrame(() => {
    rafId = null
    if (rootRef.value) measure(rootRef.value)
  })
}

function handleThemeSettled() {
  if (isLooseleaf.value) {
    scheduleMeasure()
  }
}

onMounted(() => {
  if (!rootRef.value) return
  scheduleMeasure()
  if (typeof ResizeObserver !== 'undefined') {
    observer = new ResizeObserver(() => {
      if (rootRef.value) measure(rootRef.value)
    })
    observer.observe(rootRef.value)
  }
  if (typeof window !== 'undefined') {
    window.addEventListener(THEME_SETTLED_EVENT, handleThemeSettled)
  }
})

watch(isLooseleaf, async (active) => {
  if (active) {
    await nextTick()
    scheduleMeasure()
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

const effectiveDensity = computed<InkDensity>(() =>
  props.selected && props.density === 'subtle' ? 'crisp' : props.density
)

const strokeWidth = computed(() => INK_PRESETS[effectiveDensity.value].strokeWidth)

const borderPaths = computed(() =>
  isLooseleaf.value
    ? buildInkDoubleRectPath({
        width: box.value.width,
        height: box.value.height,
        seed: resolvedSeed.value,
        radius: props.radius,
        density: effectiveDensity.value,
        inset: 2.75,
      })
    : null
)

/** Pre-drawn hover double-stroke variant (zero-rerender CSS opacity toggle) */
const hoverBorderPaths = computed(() =>
  isLooseleaf.value && props.interactive
    ? buildInkDoubleRectPath({
        width: box.value.width,
        height: box.value.height,
        seed: `${resolvedSeed.value}:hover`,
        radius: props.radius,
        density: 'crisp',
        inset: 2.75,
      })
    : null
)

const secondaryOpacity = computed(() => {
  if (props.selected || props.density === 'crisp' || props.density === 'sketch') {
    return 0.36
  }
  return 0.28
})

const primaryStrokeColor = computed(() => {
  if (props.selected) return 'var(--ll-marker)'
  if (props.density === 'crisp' || props.density === 'sketch') return 'var(--ll-border-strong)'
  return 'var(--ll-border)'
})

const statusBarColor = computed<string | null>(() => {
  switch (props.status) {
    case 'ok':
    case 'normal':
    case 'online':
      return 'var(--ll-ok-bar)'
    case 'warn':
    case 'degraded':
      return 'var(--ll-warn-bar)'
    case 'danger':
    case 'error':
      return 'var(--ll-danger-bar)'
    case 'stale':
      return 'var(--ll-stale-bar)'
    case 'offline':
    case 'muted':
      return 'var(--ll-muted-state-bar)'
    default:
      return null
  }
})

const statusBarPath = computed(() => {
  if (!isLooseleaf.value || !statusBarColor.value) return ''
  if (props.statusPosition === 'top') {
    return buildInkHighlightPath({
      width: Math.max(16, box.value.width - 16),
      height: 6,
      seed: `${resolvedSeed.value}:status`,
      variant: 'bracket-top',
      jitter: 0.95,
    })
  }
  return buildInkHighlightPath({
    width: 6,
    height: Math.max(16, box.value.height - 16),
    seed: `${resolvedSeed.value}:status`,
    variant: 'bracket-left',
    jitter: 0.95,
  })
})

const statusBarSecondaryPath = computed(() => {
  if (!isLooseleaf.value || !statusBarColor.value) return ''
  if (props.statusPosition === 'top') {
    return buildInkHighlightPath({
      width: Math.max(16, box.value.width - 16),
      height: 6,
      seed: `${resolvedSeed.value}:status2`,
      variant: 'bracket-top',
      jitter: 1.15,
    })
  }
  return buildInkHighlightPath({
    width: 6,
    height: Math.max(16, box.value.height - 16),
    seed: `${resolvedSeed.value}:status2`,
    variant: 'bracket-left',
    jitter: 1.15,
  })
})

const staleHatchPath = computed(() =>
  isLooseleaf.value && props.stale
    ? buildInkHatchPath({
        width: Math.max(24, box.value.width - 10),
        height: 7,
        seed: `${resolvedSeed.value}:stale`,
        spacing: 7,
        angleDeg: 52,
        inset: 0.5,
      })
    : ''
)

const paddingClass = computed(() => {
  switch (props.padding) {
    case 'none':
      return ''
    case 'xs':
      return 'p-2'
    case 'md':
      return 'p-4'
    default:
      return 'p-3'
  }
})

const statusInsetClass = computed(() => {
  if (!statusBarColor.value || props.padding === 'none') return ''
  return props.statusPosition === 'left' ? 'pl-4' : 'pt-3.5'
})
</script>

<template>
  <component
    :is="as"
    ref="rootRef"
    :class="
      cn(
        'group/ink-card relative min-w-0 transition-[background-color,border-color,transform,box-shadow] duration-150',
        isLooseleaf
          ? [
              'rounded-[var(--ll-radius)] bg-surface text-ink shadow-[var(--ll-shadow)]',
              interactive &&
                'cursor-pointer hover:-translate-x-[0.5px] hover:-translate-y-[0.5px] hover:bg-surface-hover hover:shadow-[var(--ll-shadow-hover)] active:translate-x-[1.5px] active:translate-y-[1.5px] active:shadow-none',
              selected &&
                'bg-[color-mix(in_srgb,var(--ll-surface)_91%,var(--ll-marker)_9%)] shadow-[var(--ll-shadow-hover)]',
            ]
          : [
              'overflow-hidden rounded-[var(--radius)] border border-border bg-card text-card-foreground shadow-[var(--ll-shadow)] transition-[border-color,box-shadow,transform,background-color] duration-150',
              stale && 'border-dashed border-[var(--ll-stale-border)]',
              (status === 'danger' || status === 'error') &&
                'border-[var(--ll-danger-border)]',
              (status === 'warn' || status === 'degraded') &&
                'border-[var(--ll-warn-border)]',
              interactive &&
                'cursor-pointer hover:-translate-y-[1px] hover:border-[var(--ll-marker-border)] hover:shadow-[var(--ll-shadow-hover)]',
              selected &&
                'border-[var(--ll-marker)] bg-[var(--ll-marker-soft)]/35 ring-1 ring-[var(--ll-marker)]/25',
            ],
        props.class
      )
    "
  >
    <!-- Looseleaf Mode: Hand-drawn stale hatch strip -->
    <svg
      v-if="isLooseleaf && stale && staleHatchPath"
      aria-hidden="true"
      class="pointer-events-none absolute inset-x-[5px] top-[4px] z-[1] h-[7px] w-[calc(100%-10px)] overflow-hidden rounded-t-[3px]"
      :viewBox="`0 0 ${Math.max(24, box.width - 10)} 7`"
      preserveAspectRatio="none"
    >
      <path
        :d="staleHatchPath"
        fill="none"
        stroke="var(--ll-stale-bar)"
        stroke-width="1.2"
        stroke-linecap="round"
        opacity="0.58"
      />
    </svg>

    <!-- shadcn Mode: Subtle restrained stale top strip -->
    <div
      v-else-if="!isLooseleaf && stale"
      aria-hidden="true"
      class="ll-stale-hatch pointer-events-none absolute inset-x-[1px] top-[1px] z-[1] h-1 rounded-t-[calc(var(--radius)-1px)]"
    />

    <!-- Looseleaf Mode: Deterministic Seeded Double-Pass SVG Ink Border -->
    <svg
      v-if="isLooseleaf && borderPaths"
      aria-hidden="true"
      class="ll-ink-svg"
      :viewBox="`0 0 ${box.width} ${box.height}`"
      preserveAspectRatio="none"
    >
      <!-- Secondary light sketch pass -->
      <path
        :d="borderPaths.secondary"
        fill="none"
        :stroke="primaryStrokeColor"
        :stroke-width="Math.max(1, strokeWidth - 0.35)"
        :stroke-dasharray="stale ? '6 3.5' : undefined"
        :opacity="secondaryOpacity"
        stroke-linecap="round"
        stroke-linejoin="round"
        class="transition-opacity duration-150"
        :class="interactive && !selected ? 'group-hover/ink-card:opacity-0' : ''"
      />
      <!-- Primary crisp ink pass -->
      <path
        :d="borderPaths.primary"
        fill="none"
        :stroke="primaryStrokeColor"
        :stroke-width="selected ? strokeWidth + 0.3 : strokeWidth"
        :stroke-dasharray="stale ? '6 3.5' : undefined"
        stroke-linecap="round"
        stroke-linejoin="round"
        class="transition-[stroke,opacity] duration-150"
        :class="interactive && !selected ? 'group-hover/ink-card:opacity-0' : ''"
      />

      <!-- Hover double-pass stroke for interactive cards -->
      <template v-if="interactive && hoverBorderPaths">
        <path
          :d="hoverBorderPaths.secondary"
          fill="none"
          :stroke="selected ? 'var(--ll-marker)' : 'var(--ll-border-strong)'"
          :stroke-width="strokeWidth - 0.25"
          stroke-linecap="round"
          stroke-linejoin="round"
          class="opacity-0 transition-opacity duration-150 group-hover/ink-card:opacity-35"
        />
        <path
          :d="hoverBorderPaths.primary"
          fill="none"
          :stroke="selected ? 'var(--ll-marker)' : 'var(--ll-border-strong)'"
          :stroke-width="strokeWidth + 0.2"
          stroke-linecap="round"
          stroke-linejoin="round"
          class="opacity-0 transition-opacity duration-150 group-hover/ink-card:opacity-100"
        />
      </template>
    </svg>

    <!-- Looseleaf Mode: Hand-Brushed Status Accent Bar -->
    <template v-if="isLooseleaf">
      <svg
        v-if="statusBarColor && statusBarPath && statusPosition === 'left'"
        aria-hidden="true"
        class="pointer-events-none absolute left-[4px] top-[8px] z-[1] h-[calc(100%-16px)] w-[6px] overflow-visible"
        :viewBox="`0 0 6 ${Math.max(16, box.height - 16)}`"
        preserveAspectRatio="none"
      >
        <path
          :d="statusBarSecondaryPath"
          fill="none"
          :stroke="statusBarColor"
          stroke-width="1.6"
          opacity="0.38"
          stroke-linecap="round"
        />
        <path
          :d="statusBarPath"
          fill="none"
          :stroke="statusBarColor"
          stroke-width="3"
          :stroke-dasharray="status === 'stale' ? '5 3' : undefined"
          stroke-linecap="round"
        />
      </svg>

      <svg
        v-if="statusBarColor && statusBarPath && statusPosition === 'top'"
        aria-hidden="true"
        class="pointer-events-none absolute left-[8px] top-[4px] z-[1] h-[6px] w-[calc(100%-16px)] overflow-visible"
        :viewBox="`0 0 ${Math.max(16, box.width - 16)} 6`"
        preserveAspectRatio="none"
      >
        <path
          :d="statusBarSecondaryPath"
          fill="none"
          :stroke="statusBarColor"
          stroke-width="1.5"
          opacity="0.38"
          stroke-linecap="round"
        />
        <path
          :d="statusBarPath"
          fill="none"
          :stroke="statusBarColor"
          stroke-width="2.8"
          :stroke-dasharray="status === 'stale' ? '5 3' : undefined"
          stroke-linecap="round"
        />
      </svg>
    </template>

    <!-- Built-in Theme Mode: Crisp 3px Straight Semantic Status Bar + Subtle Alert Tint -->
    <template v-else>
      <div
        v-if="status === 'danger' || status === 'error'"
        aria-hidden="true"
        class="pointer-events-none absolute inset-x-0 top-0 z-[0] h-10 bg-gradient-to-b from-status-danger-bg/65 to-transparent"
      />
      <div
        v-else-if="status === 'warn' || status === 'degraded'"
        aria-hidden="true"
        class="pointer-events-none absolute inset-x-0 top-0 z-[0] h-10 bg-gradient-to-b from-status-warn-bg/60 to-transparent"
      />
      <span
        v-if="statusBarColor && statusPosition === 'left'"
        aria-hidden="true"
        class="pointer-events-none absolute bottom-2 left-0 top-2 z-[1] w-[3px] rounded-r-full"
        :style="{ backgroundColor: statusBarColor }"
      />
      <span
        v-else-if="statusBarColor && statusPosition === 'top'"
        aria-hidden="true"
        class="pointer-events-none absolute inset-x-2 top-0 z-[1] h-[3px] rounded-b-full"
        :style="{ backgroundColor: statusBarColor }"
      />
    </template>

    <!-- Semantic DOM Content -->
    <div :class="cn('relative z-[2]', paddingClass, statusInsetClass)">
      <div v-if="$slots.header" class="mb-2">
        <slot name="header" />
      </div>
      <slot />
      <div v-if="$slots.footer" class="mt-2 border-t border-border pt-2">
        <slot name="footer" />
      </div>
    </div>
  </component>
</template>
