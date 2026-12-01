<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch, type HTMLAttributes } from 'vue'
import { cva, type VariantProps } from 'class-variance-authority'
import { buildInkMarkerSweepPath, buildInkPillPath } from '@/lib/ink'
import { cn } from '@/lib/utils'
import { useThemeStore } from '@/stores/theme'

const looseleafBadgeVariants = cva(
  'relative inline-flex shrink-0 items-center gap-1 rounded-[5px] font-medium leading-none whitespace-nowrap select-none',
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
        xs: 'h-[19px] px-2 text-[11px]',
        sm: 'h-[22px] px-2.5 text-xs',
      },
    },
    defaultVariants: {
      variant: 'secondary',
      size: 'xs',
    },
  }
)

const shadcnBadgeVariants = cva(
  'relative inline-flex shrink-0 items-center gap-1 rounded-md border font-medium leading-none whitespace-nowrap select-none',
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
        xs: 'h-[19px] px-1.5 text-[11px]',
        sm: 'h-[22px] px-2 text-xs',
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
const box = ref({ width: 52, height: 19 })
let observer: ResizeObserver | null = null

function measure(el: HTMLElement) {
  const rect = el.getBoundingClientRect()
  const w = Math.max(22, Math.round(rect.width))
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

const pillPath = computed(() =>
  isLooseleaf.value
    ? buildInkPillPath({
        width: box.value.width,
        height: box.value.height,
        seed: `badge:${props.variant}:${uid}`,
        inset: 1.4,
        jitter: 0.8,
      })
    : ''
)

const sweepPath = computed(() =>
  isLooseleaf.value
    ? buildInkMarkerSweepPath({
        width: box.value.width,
        height: box.value.height,
        seed: `badge:${props.variant}:${uid}:fill`,
        paddingX: 1.8,
        paddingY: 2,
        slant: 2,
        jitter: 0.65,
      })
    : ''
)
</script>

<template>
  <span
    ref="hostRef"
    :class="
      cn(
        isLooseleaf
          ? looseleafBadgeVariants({ variant, size })
          : shadcnBadgeVariants({ variant, size }),
        mono && 'font-mono-num',
        props.class
      )
    "
  >
    <svg
      v-if="isLooseleaf"
      aria-hidden="true"
      class="ll-ink-svg"
      :viewBox="`0 0 ${box.width} ${box.height}`"
      preserveAspectRatio="none"
    >
      <path :d="sweepPath" :fill="palette.bg" />
      <path
        :d="pillPath"
        fill="none"
        :stroke="palette.stroke"
        stroke-width="1.3"
        :stroke-dasharray="palette.dashed ? '3.5 2.5' : undefined"
        stroke-linecap="round"
        stroke-linejoin="round"
      />
    </svg>
    <span class="relative z-[1] inline-flex items-center gap-1">
      <slot />
    </span>
  </span>
</template>
