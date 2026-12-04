<script setup lang="ts">
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  provide,
  ref,
  useId,
  watch,
  type ComponentPublicInstance,
  type HTMLAttributes,
} from 'vue'
import { TabsList } from 'reka-ui'
import { buildInkLinePath, buildInkRectPath } from '@/lib/ink'
import { cn } from '@/lib/utils'
import { THEME_SETTLED_EVENT, useThemeStore } from '@/stores/theme'

export interface TabsListProps {
  /** 'underline' = notebook/docs index tab bar (default); 'pill' = compact segmented strip */
  variant?: 'underline' | 'pill'
  loop?: boolean
  class?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<TabsListProps>(), {
  variant: 'underline',
  loop: true,
})

provide(
  'll-tabs-list-variant',
  computed(() => props.variant)
)

const { isLooseleaf } = useThemeStore()
const uid = useId()
const listRef = ref<ComponentPublicInstance | HTMLElement | null>(null)
const box = ref({ width: 320, height: 36 })
let observer: ResizeObserver | null = null
let rafId: number | null = null

function resolveEl(): HTMLElement | null {
  const raw = listRef.value
  if (!raw) return null
  if (raw instanceof HTMLElement) return raw
  const el = (raw as ComponentPublicInstance).$el
  return el instanceof HTMLElement ? el : null
}

function measure() {
  const el = resolveEl()
  if (!el) return
  const rect = el.getBoundingClientRect()
  const w = Math.max(40, Math.round(rect.width))
  const h = Math.max(24, Math.round(rect.height))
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

const underlineBasePath = computed(() =>
  isLooseleaf.value
    ? buildInkLinePath({
        length: box.value.width,
        seed: `tabslist:ul:${uid}`,
        orientation: 'horizontal',
        center: 3.5,
        padding: 1,
        density: 'subtle',
      })
    : ''
)

const underlineSecondaryPath = computed(() =>
  isLooseleaf.value
    ? buildInkLinePath({
        length: box.value.width,
        seed: `tabslist:ul2:${uid}`,
        orientation: 'horizontal',
        center: 4.2,
        padding: 3,
        density: 'subtle',
      })
    : ''
)

const pillFramePath = computed(() =>
  isLooseleaf.value
    ? buildInkRectPath({
        width: box.value.width,
        height: box.value.height,
        seed: `tabslist:pill:${uid}`,
        radius: 6,
        inset: 1.75,
        density: 'subtle',
        jitter: 0.95,
        overshoot: 1.4,
        segmentLength: 28,
      })
    : ''
)
</script>

<template>
  <TabsList
    ref="listRef"
    :loop="loop"
    :data-variant="variant"
    :class="
      cn(
        'group/tabs-list relative inline-flex max-w-full items-center overflow-x-auto overflow-y-hidden [scrollbar-width:none] [&::-webkit-scrollbar]:hidden',
        isLooseleaf
          ? variant === 'underline'
            ? 'w-full gap-1 pb-0.5'
            : 'gap-0.5 rounded-[var(--ll-radius)] bg-paper-2 p-1 shadow-[var(--ll-shadow-sm)]'
          : variant === 'underline'
            ? 'w-full gap-1 border-b border-border'
            : 'gap-0.5 rounded-[6px] border border-border bg-[var(--ds-gray-100)] p-0.5 text-muted-foreground',
        props.class
      )
    "
  >
    <!-- Looseleaf Mode: Hand-drawn wavy ink baseline or pill frame -->
    <template v-if="isLooseleaf">
      <svg
        v-if="variant === 'underline'"
        aria-hidden="true"
        class="pointer-events-none absolute inset-x-0 bottom-0 z-0 h-[7px] w-full overflow-visible"
        :viewBox="`0 0 ${box.width} 7`"
        preserveAspectRatio="none"
      >
        <path
          :d="underlineSecondaryPath"
          fill="none"
          stroke="var(--ll-border)"
          stroke-width="1"
          opacity="0.28"
          stroke-linecap="round"
        />
        <path
          :d="underlineBasePath"
          fill="none"
          stroke="var(--ll-border)"
          stroke-width="1.45"
          stroke-linecap="round"
        />
      </svg>

      <svg
        v-else
        aria-hidden="true"
        class="ll-ink-svg"
        :viewBox="`0 0 ${box.width} ${box.height}`"
        preserveAspectRatio="none"
      >
        <path
          :d="pillFramePath"
          fill="none"
          stroke="var(--ll-border)"
          stroke-width="1.45"
          stroke-linecap="round"
          stroke-linejoin="round"
        />
      </svg>
    </template>

    <slot />
  </TabsList>
</template>
