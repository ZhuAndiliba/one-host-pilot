<script setup lang="ts">
import {
  computed,
  inject,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
  useId,
  watch,
  type ComponentPublicInstance,
  type ComputedRef,
  type HTMLAttributes,
} from 'vue'
import { TabsTrigger } from 'reka-ui'
import {
  buildInkMarkerSweepPath,
  buildInkRectPath,
  buildInkUnderlinePath,
} from '@/lib/ink'
import { cn } from '@/lib/utils'
import { THEME_SETTLED_EVENT, useThemeStore } from '@/stores/theme'

export interface TabsTriggerProps {
  value: string | number
  disabled?: boolean
  class?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<TabsTriggerProps>(), {
  disabled: false,
})

const { isLooseleaf } = useThemeStore()
const listVariant = inject<ComputedRef<'underline' | 'pill'>>(
  'll-tabs-list-variant',
  computed(() => 'underline')
)

const uid = useId()
const triggerRef = ref<ComponentPublicInstance | HTMLElement | null>(null)
const box = ref({ width: 76, height: 30 })
let observer: ResizeObserver | null = null
let rafId: number | null = null

function resolveEl(): HTMLElement | null {
  const raw = triggerRef.value
  if (!raw) return null
  if (raw instanceof HTMLElement) return raw
  const el = (raw as ComponentPublicInstance).$el
  return el instanceof HTMLElement ? el : null
}

function measure() {
  const el = resolveEl()
  if (!el) return
  const rect = el.getBoundingClientRect()
  const w = Math.max(28, Math.round(rect.width))
  const h = Math.max(22, Math.round(rect.height))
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
  if (isLooseleaf.value) {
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

const seed = computed(() => `tab:${props.value}:${uid}`)

const markerSweepPath = computed(() =>
  isLooseleaf.value
    ? buildInkMarkerSweepPath({
        width: box.value.width,
        height: box.value.height,
        seed: `${seed.value}:hi`,
        paddingX: 3,
        paddingY: 3.5,
        slant: 3.2,
        jitter: 0.9,
      })
    : ''
)

const underlinePaths = computed(() =>
  isLooseleaf.value
    ? buildInkUnderlinePath({
        width: box.value.width,
        height: 8,
        seed: `${seed.value}:ul`,
        density: 'crisp',
        double: true,
      })
    : { primary: '', secondary: '' }
)

const activePillPath = computed(() =>
  isLooseleaf.value
    ? buildInkRectPath({
        width: box.value.width,
        height: box.value.height,
        seed: `${seed.value}:pill`,
        radius: 4.5,
        inset: 1.5,
        density: 'subtle',
        jitter: 0.85,
        overshoot: 1.2,
        segmentLength: 22,
      })
    : ''
)
</script>

<template>
  <TabsTrigger
    ref="triggerRef"
    :value="value"
    :disabled="disabled"
    :class="
      cn(
        isLooseleaf
          ? [
              'group/tab font-hand relative inline-flex shrink-0 cursor-pointer items-center justify-center gap-1.5 whitespace-nowrap px-3 py-1.5 text-[13px] font-medium text-ink-muted transition-colors duration-150 select-none hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-[var(--ll-marker)] disabled:pointer-events-none disabled:opacity-45',
              'group-data-[variant=underline]/tabs-list:pb-2 group-data-[variant=underline]/tabs-list:data-[state=active]:font-semibold group-data-[variant=underline]/tabs-list:data-[state=active]:text-ink',
              'group-data-[variant=pill]/tabs-list:rounded-[5px] group-data-[variant=pill]/tabs-list:py-1 group-data-[variant=pill]/tabs-list:text-xs group-data-[variant=pill]/tabs-list:data-[state=active]:bg-surface group-data-[variant=pill]/tabs-list:data-[state=active]:font-semibold group-data-[variant=pill]/tabs-list:data-[state=active]:text-ink group-data-[variant=pill]/tabs-list:data-[state=active]:shadow-[var(--ll-shadow-sm)]',
            ]
          : [
              'group/tab relative inline-flex shrink-0 cursor-pointer items-center justify-center gap-1.5 whitespace-nowrap font-medium text-muted-foreground transition-colors duration-150 select-none hover:text-foreground focus-visible:outline-none focus-visible:shadow-[var(--ds-focus-ring)] disabled:pointer-events-none disabled:opacity-50',
              'group-data-[variant=underline]/tabs-list:px-3 group-data-[variant=underline]/tabs-list:py-2 group-data-[variant=underline]/tabs-list:text-[13px] group-data-[variant=underline]/tabs-list:after:pointer-events-none group-data-[variant=underline]/tabs-list:after:absolute group-data-[variant=underline]/tabs-list:after:inset-x-0 group-data-[variant=underline]/tabs-list:after:bottom-0 group-data-[variant=underline]/tabs-list:after:h-[2px] group-data-[variant=underline]/tabs-list:after:bg-transparent group-data-[variant=underline]/tabs-list:after:transition-colors group-data-[variant=underline]/tabs-list:data-[state=active]:font-medium group-data-[variant=underline]/tabs-list:data-[state=active]:text-foreground group-data-[variant=underline]/tabs-list:data-[state=active]:after:bg-foreground',
              'group-data-[variant=pill]/tabs-list:rounded-[4px] group-data-[variant=pill]/tabs-list:px-2.5 group-data-[variant=pill]/tabs-list:py-1 group-data-[variant=pill]/tabs-list:text-xs group-data-[variant=pill]/tabs-list:data-[state=active]:bg-card group-data-[variant=pill]/tabs-list:data-[state=active]:font-medium group-data-[variant=pill]/tabs-list:data-[state=active]:text-foreground group-data-[variant=pill]/tabs-list:data-[state=active]:shadow-[var(--ds-shadow-small)]',
            ],
        props.class
      )
    "
  >
    <!-- Looseleaf Mode: Hand-Drawn Underline / Pill Highlight -->
    <template v-if="isLooseleaf">
      <template v-if="listVariant === 'underline'">
        <svg
          aria-hidden="true"
          class="ll-ink-svg opacity-0 transition-opacity duration-150 group-data-[state=active]/tab:opacity-100"
          :viewBox="`0 0 ${box.width} ${box.height}`"
          preserveAspectRatio="none"
        >
          <path :d="markerSweepPath" fill="var(--ll-hi-soft)" />
        </svg>
        <svg
          aria-hidden="true"
          class="pointer-events-none absolute inset-x-0 bottom-0 z-[2] h-[7px] w-full overflow-visible opacity-0 transition-opacity duration-150 group-data-[state=active]/tab:opacity-100"
          :viewBox="`0 0 ${box.width} 8`"
          preserveAspectRatio="none"
        >
          <path
            v-if="underlinePaths.secondary"
            :d="underlinePaths.secondary"
            fill="none"
            stroke="var(--ll-marker)"
            stroke-width="1.35"
            opacity="0.48"
            stroke-linecap="round"
          />
          <path
            :d="underlinePaths.primary"
            fill="none"
            stroke="var(--ll-marker)"
            stroke-width="2.35"
            stroke-linecap="round"
          />
        </svg>
      </template>

      <svg
        v-else
        aria-hidden="true"
        class="ll-ink-svg opacity-0 transition-opacity duration-150 group-data-[state=active]/tab:opacity-100"
        :viewBox="`0 0 ${box.width} ${box.height}`"
        preserveAspectRatio="none"
      >
        <path :d="markerSweepPath" fill="var(--ll-hi-soft)" opacity="0.65" />
        <path
          :d="activePillPath"
          fill="none"
          stroke="var(--ll-border-strong)"
          stroke-width="1.4"
          stroke-linecap="round"
          stroke-linejoin="round"
        />
      </svg>
    </template>

    <span class="relative z-[1] inline-flex items-center gap-1.5">
      <slot />
    </span>
  </TabsTrigger>
</template>
