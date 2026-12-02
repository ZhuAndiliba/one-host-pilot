<script setup lang="ts">
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
  useId,
  watch,
  type ComponentPublicInstance,
  type HTMLAttributes,
} from 'vue'
import { Primitive, type PrimitiveProps } from 'reka-ui'
import { cva, type VariantProps } from 'class-variance-authority'
import { Loader2 } from 'lucide-vue-next'
import { buildInkDoubleRectPath } from '@/lib/ink'
import { cn } from '@/lib/utils'
import { THEME_SETTLED_EVENT, useThemeStore } from '@/stores/theme'

const looseleafButtonVariants = cva(
  'font-hand relative inline-flex shrink-0 items-center justify-center gap-1.5 rounded-[var(--ll-radius)] font-medium whitespace-nowrap transition-[background-color,color,transform,box-shadow] duration-120 select-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ll-marker)] disabled:pointer-events-none disabled:opacity-45 cursor-pointer',
  {
    variants: {
      variant: {
        default:
          'bg-[var(--ll-marker)] text-[var(--ll-marker-fg)] hover:bg-[var(--ll-marker-hover)] shadow-[var(--ll-shadow-sm)] hover:-translate-x-[0.5px] hover:-translate-y-[0.5px] hover:shadow-[var(--ll-shadow)] active:translate-x-[1.5px] active:translate-y-[1.5px] active:shadow-none',
        outline:
          'bg-surface text-ink hover:bg-surface-hover shadow-[var(--ll-shadow-sm)] hover:-translate-x-[0.5px] hover:-translate-y-[0.5px] hover:shadow-[var(--ll-shadow)] active:translate-x-[1.5px] active:translate-y-[1.5px] active:shadow-none',
        secondary:
          'bg-paper-2 text-ink hover:bg-surface-hover shadow-[var(--ll-shadow-sm)] hover:-translate-x-[0.5px] hover:-translate-y-[0.5px] hover:shadow-[var(--ll-shadow)] active:translate-x-[1.5px] active:translate-y-[1.5px] active:shadow-none',
        ghost:
          'bg-transparent text-ink-2 hover:bg-surface-hover hover:text-ink active:translate-y-[0.5px]',
        destructive:
          'bg-[var(--ll-danger)] text-[var(--destructive-foreground)] hover:opacity-92 shadow-[var(--ll-shadow-sm)] hover:-translate-x-[0.5px] hover:-translate-y-[0.5px] hover:shadow-[var(--ll-shadow)] active:translate-x-[1.5px] active:translate-y-[1.5px] active:shadow-none',
        'destructive-outline':
          'bg-surface text-status-danger hover:bg-status-danger-bg shadow-[var(--ll-shadow-sm)] hover:-translate-x-[0.5px] hover:-translate-y-[0.5px] hover:shadow-[var(--ll-shadow)] active:translate-x-[1.5px] active:translate-y-[1.5px] active:shadow-none',
        link: 'bg-transparent text-[var(--ll-marker)] underline decoration-wavy decoration-[1.2px] underline-offset-4 hover:opacity-85 px-0 h-auto',
      },
      size: {
        xs: 'h-6 px-2 text-[11px]',
        sm: 'h-7 px-2.5 text-xs',
        default: 'h-8 px-3 text-[13px]',
        lg: 'h-9 px-4 text-sm',
        icon: 'h-8 w-8 p-0',
        'icon-sm': 'h-7 w-7 p-0',
      },
    },
    defaultVariants: {
      variant: 'outline',
      size: 'default',
    },
  }
)

const shadcnButtonVariants = cva(
  'relative inline-flex shrink-0 items-center justify-center gap-1.5 rounded-md font-medium whitespace-nowrap transition-colors duration-150 select-none focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/40 focus-visible:ring-offset-1 disabled:pointer-events-none disabled:opacity-50 cursor-pointer',
  {
    variants: {
      variant: {
        default: 'bg-primary text-primary-foreground shadow-xs hover:bg-primary/90',
        outline:
          'border border-border bg-card text-foreground shadow-xs hover:bg-accent hover:text-accent-foreground',
        secondary:
          'bg-secondary text-secondary-foreground shadow-xs hover:bg-secondary/80',
        ghost:
          'bg-transparent text-muted-foreground hover:bg-accent hover:text-accent-foreground',
        destructive:
          'bg-destructive text-destructive-foreground shadow-xs hover:bg-destructive/90',
        'destructive-outline':
          'border border-[var(--ll-danger-border)] bg-card text-status-danger shadow-xs hover:bg-status-danger-bg',
        link: 'bg-transparent text-primary underline-offset-4 hover:underline px-0 h-auto',
      },
      size: {
        xs: 'h-6 px-2 text-[11px]',
        sm: 'h-7 px-2.5 text-xs',
        default: 'h-8 px-3 text-[13px]',
        lg: 'h-9 px-4 text-sm',
        icon: 'h-8 w-8 p-0',
        'icon-sm': 'h-7 w-7 p-0',
      },
    },
    defaultVariants: {
      variant: 'outline',
      size: 'default',
    },
  }
)

export type ButtonVariants = VariantProps<typeof looseleafButtonVariants>

export interface ButtonProps extends PrimitiveProps {
  variant?: ButtonVariants['variant']
  size?: ButtonVariants['size']
  type?: 'button' | 'submit' | 'reset'
  disabled?: boolean
  loading?: boolean
  class?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<ButtonProps>(), {
  as: 'button',
  variant: 'outline',
  size: 'default',
  type: 'button',
  disabled: false,
  loading: false,
})

const { isLooseleaf } = useThemeStore()
const uid = useId()
const primitiveRef = ref<ComponentPublicInstance | HTMLElement | null>(null)
const box = ref({ width: 84, height: 30 })
let observer: ResizeObserver | null = null
let rafId: number | null = null

const hasInkFrame = computed(
  () =>
    isLooseleaf.value &&
    !props.asChild &&
    props.variant !== 'ghost' &&
    props.variant !== 'link'
)

function resolveEl(): HTMLElement | null {
  const raw = primitiveRef.value
  if (!raw) return null
  if (raw instanceof HTMLElement) return raw
  const el = (raw as ComponentPublicInstance).$el
  return el instanceof HTMLElement ? el : null
}

function measure() {
  const el = resolveEl()
  if (!el) return
  const rect = el.getBoundingClientRect()
  const w = Math.max(22, Math.round(rect.width))
  const h = Math.max(20, Math.round(rect.height))
  if (w !== box.value.width || h !== box.value.height) {
    box.value = { width: w, height: h }
  }
}

function scheduleMeasure() {
  measure()
  if (typeof window === 'undefined') return
  if (rafId !== null) window.cancelAnimationFrame(rafId)
  rafId = window.requestAnimationFrame(() => {
    rafId = null
    measure()
  })
}

function handleThemeSettled() {
  if (hasInkFrame.value) {
    scheduleMeasure()
  }
}

onMounted(() => {
  const el = resolveEl()
  if (!el) return
  scheduleMeasure()
  if (typeof ResizeObserver !== 'undefined') {
    observer = new ResizeObserver(measure)
    observer.observe(el)
  }
  if (typeof window !== 'undefined') {
    window.addEventListener(THEME_SETTLED_EVENT, handleThemeSettled)
  }
})

watch(hasInkFrame, async (active) => {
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

const strokeColor = computed(() => {
  switch (props.variant) {
    case 'default':
      return 'var(--ll-border-strong)'
    case 'destructive':
    case 'destructive-outline':
      return 'var(--ll-danger-border)'
    case 'secondary':
      return 'var(--ll-border)'
    default:
      return 'var(--ll-border-strong)'
  }
})

const framePaths = computed(() =>
  hasInkFrame.value
    ? buildInkDoubleRectPath({
        width: box.value.width,
        height: box.value.height,
        seed: `btn:${props.variant}:${props.size}:${uid}`,
        radius: 6,
        inset: 1.85,
        density: 'crisp',
        jitter: 1.05,
        overshoot: 1.5,
        segmentLength: 24,
      })
    : null
)
</script>

<template>
  <Primitive
    ref="primitiveRef"
    :as="as"
    :as-child="asChild"
    :type="as === 'button' && !asChild ? type : undefined"
    :disabled="disabled || loading"
    :aria-busy="loading || undefined"
    :class="
      cn(
        isLooseleaf
          ? looseleafButtonVariants({ variant, size })
          : shadcnButtonVariants({ variant, size }),
        isLooseleaf &&
          asChild &&
          variant !== 'ghost' &&
          variant !== 'link' &&
          'border-[1.5px] border-[var(--ll-border-strong)]',
        props.class
      )
    "
  >
    <template v-if="asChild">
      <slot />
    </template>
    <template v-else>
      <svg
        v-if="hasInkFrame && framePaths"
        aria-hidden="true"
        class="ll-ink-svg"
        :viewBox="`0 0 ${box.width} ${box.height}`"
        preserveAspectRatio="none"
      >
        <path
          :d="framePaths.secondary"
          fill="none"
          :stroke="strokeColor"
          stroke-width="1.1"
          opacity="0.32"
          stroke-linecap="round"
          stroke-linejoin="round"
        />
        <path
          :d="framePaths.primary"
          fill="none"
          :stroke="strokeColor"
          stroke-width="1.55"
          stroke-linecap="round"
          stroke-linejoin="round"
        />
      </svg>
      <span class="relative z-[1] inline-flex items-center justify-center gap-1.5">
        <Loader2 v-if="loading" class="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
        <slot />
      </span>
    </template>
  </Primitive>
</template>
