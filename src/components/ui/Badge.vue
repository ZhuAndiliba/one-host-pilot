<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch, type HTMLAttributes } from 'vue'
import { cva, type VariantProps } from 'class-variance-authority'
import { buildInkPillFillPath, buildInkPillPath } from '@/lib/ink'
import { cn } from '@/lib/utils'
import { THEME_SETTLED_EVENT, useThemeStore } from '@/stores/theme'

const looseleafBadgeVariants = cva(
  'relative inline-flex shrink-0 items-center justify-center gap-1 rounded-[5px] font-medium leading-none whitespace-nowrap select-none',
  {
    variants: {
      variant: {
        default: 'text-[var(--ll-marker)]',
        secondary: 'text-ink-2',
        outline: 'text-ink-2',
        ok: 'text-status-ok',
        warn: 'text-status-warn',
        danger: 'text-status-danger',
        stale: 'text-status-stale',
        muted: 'text-status-muted',
      },
      size: {
        xs: 'min-h-[20px] px-2 py-0.5 text-[11px]',
        sm: 'min-h-[23px] px-2.5 py-0.5 text-xs',
      },
    },
    defaultVariants: {
      variant: 'secondary',
      size: 'xs',
    },
  }
)

const geistBadgeVariants = cva(
  'relative inline-flex shrink-0 items-center justify-center gap-1 rounded-full border font-medium leading-none whitespace-nowrap select-none tabular-nums',
  {
    variants: {
      variant: {
        default: 'border-transparent bg-primary text-primary-foreground',
        secondary: 'border-transparent bg-secondary text-secondary-foreground',
        outline: 'border-border bg-card text-foreground',
        ok: 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok',
        warn: 'border-[var(--ll-warn-border)] bg-status-warn-bg text-status-warn',
        danger: 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger',
        stale: 'border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg text-status-stale',
        muted: 'border-border bg-muted text-muted-foreground',
      },
      size: {
        xs: 'h-5 px-2 text-[11px]',
        sm: 'h-[22px] px-2.5 text-xs',
      },
    },
    defaultVariants: {
      variant: 'secondary',
      size: 'xs',
    },
  }
)

export type BadgeVariants = VariantProps<typeof looseleafBadgeVariants>

export interface BadgeProps {
  variant?: BadgeVariants['variant']
  size?: BadgeVariants['size']
  mono?: boolean
  class?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<BadgeProps>(), {
  variant: 'secondary',
  size: 'xs',
  mono: false,
})

const { isLooseleaf } = useThemeStore()
const uid = useId()
const hostRef = ref<HTMLElement | null>(null)
const box = ref({ width: 0, height: 0 })
const hasMeasured = ref(false)
let observer: ResizeObserver | null = null
let rafId: number | null = null

function measure(el: HTMLElement) {
  const rect = el.getBoundingClientRect()
  if (rect.width < 10 || rect.height < 10) return
  const w = Math.max(14, Math.round(rect.width))
  const h = Math.max(14, Math.round(rect.height))
  hasMeasured.value = true
  if (w !== box.value.width || h !== box.value.height) {
    box.value = { width: w, height: h }
  }
}

function scheduleMeasure() {
  if (typeof window === 'undefined') return
  if (rafId !== null) window.cancelAnimationFrame(rafId)
  rafId = window.requestAnimationFrame(() => {
    rafId = null
    if (hostRef.value) measure(hostRef.value)
  })
}

function handleThemeSettled() {
  if (hostRef.value) measure(hostRef.value)
}

onMounted(() => {
  if (hostRef.value) {
    measure(hostRef.value)
    if (typeof ResizeObserver !== 'undefined') {
      observer = new ResizeObserver(() => {
        if (hostRef.value) measure(hostRef.value)
      })
      observer.observe(hostRef.value)
    }
  }
  if (typeof window !== 'undefined') {
    window.addEventListener(THEME_SETTLED_EVENT, handleThemeSettled)
  }
})

watch(isLooseleaf, async () => {
  await nextTick()
  if (hostRef.value) measure(hostRef.value)
  scheduleMeasure()
})

onBeforeUnmount(() => {
  observer?.disconnect()
  observer = null
  if (rafId !== null && typeof window !== 'undefined') {
    window.cancelAnimationFrame(rafId)
    rafId = null
  }
  if (typeof window !== 'undefined') {
    window.removeEventListener(THEME_SETTLED_EVENT, handleThemeSettled)
  }
})

const palette = computed(() => {
  switch (props.variant) {
    case 'default':
      return { bg: 'var(--ll-marker-soft)', stroke: 'var(--ll-marker-border)', dashed: false }
    case 'outline':
      return { bg: 'var(--ll-surface)', stroke: 'var(--ll-border)', dashed: false }
    case 'ok':
      return { bg: 'var(--ll-ok-bg)', stroke: 'var(--ll-ok-border)', dashed: false }
    case 'warn':
      return { bg: 'var(--ll-warn-bg)', stroke: 'var(--ll-warn-border)', dashed: false }
    case 'danger':
      return { bg: 'var(--ll-danger-bg)', stroke: 'var(--ll-danger-border)', dashed: false }
    case 'stale':
      return { bg: 'var(--ll-stale-bg)', stroke: 'var(--ll-stale-border)', dashed: true }
    case 'muted':
      return { bg: 'var(--ll-muted-state-bg)', stroke: 'var(--ll-muted-state-border)', dashed: false }
    default:
      return { bg: 'var(--ll-paper-2)', stroke: 'var(--ll-border)', dashed: false }
  }
})

const showInkSvg = computed(() => isLooseleaf.value && hasMeasured.value)

const pillPath = computed(() =>
  showInkSvg.value
    ? buildInkPillPath({
        width: box.value.width,
        height: box.value.height,
        seed: `badge:${props.variant}:${uid}`,
        inset: 1.35,
        jitter: 0.5,
      })
    : ''
)

const fillPath = computed(() =>
  showInkSvg.value
    ? buildInkPillFillPath({
        width: box.value.width,
        height: box.value.height,
        seed: `badge:${props.variant}:${uid}`,
        inset: 1.35,
        jitter: 0.5,
      })
    : ''
)
</script>

<template>
  <span
    ref="hostRef"
    :style="
      isLooseleaf && !hasMeasured
        ? {
            backgroundColor: palette.bg,
            borderColor: palette.stroke,
          }
        : undefined
    "
    :class="
      cn(
        isLooseleaf
          ? [
              looseleafBadgeVariants({ variant, size }),
              !hasMeasured && ['border', palette.dashed && 'border-dashed'],
            ]
          : geistBadgeVariants({ variant, size }),
        mono && 'font-mono-num',
        props.class
      )
    "
  >
    <svg
      v-if="showInkSvg"
      aria-hidden="true"
      class="ll-ink-svg"
      :viewBox="`0 0 ${box.width} ${box.height}`"
      preserveAspectRatio="none"
    >
      <path :d="fillPath" :fill="palette.bg" />
      <path
        :d="pillPath"
        fill="none"
        :stroke="palette.stroke"
        stroke-width="1.25"
        vector-effect="non-scaling-stroke"
        :stroke-dasharray="palette.dashed ? '3.5 2.5' : undefined"
        stroke-linecap="round"
        stroke-linejoin="round"
      />
    </svg>
    <span class="relative z-[1] inline-flex items-center gap-1 leading-none">
      <slot />
    </span>
  </span>
</template>
