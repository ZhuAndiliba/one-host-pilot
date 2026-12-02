<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch, type HTMLAttributes } from 'vue'
import { buildInkLinePath, type InkDensity, type InkSeed } from '@/lib/ink'
import { cn } from '@/lib/utils'
import { THEME_SETTLED_EVENT, useThemeStore } from '@/stores/theme'

export interface InkDividerProps {
  seed?: InkSeed
  orientation?: 'horizontal' | 'vertical'
  dashed?: boolean
  tone?: 'subtle' | 'default' | 'strong'
  density?: InkDensity
  /** Optional short Chinese section caption (horizontal only) */
  label?: string
  class?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<InkDividerProps>(), {
  orientation: 'horizontal',
  dashed: false,
  tone: 'default',
  density: 'subtle',
})

const { isLooseleaf } = useThemeStore()
const fallbackId = useId()
const resolvedSeed = computed(() => props.seed ?? props.label ?? fallbackId)

const hostRef = ref<HTMLElement | null>(null)
const length = ref(props.orientation === 'horizontal' ? 320 : 28)

let observer: ResizeObserver | null = null
let rafId: number | null = null

function updateLength(el: HTMLElement) {
  const rect = el.getBoundingClientRect()
  const measured = Math.round(props.orientation === 'horizontal' ? rect.width : rect.height)
  if (measured > 4 && measured !== length.value) {
    length.value = measured
  }
}

function scheduleMeasure() {
  if (hostRef.value) updateLength(hostRef.value)
  if (typeof window === 'undefined') return
  if (rafId !== null) window.cancelAnimationFrame(rafId)
  rafId = window.requestAnimationFrame(() => {
    rafId = null
    if (hostRef.value) updateLength(hostRef.value)
  })
}

function handleThemeSettled() {
  if (isLooseleaf.value) {
    scheduleMeasure()
  }
}

onMounted(() => {
  if (!hostRef.value) return
  scheduleMeasure()
  if (typeof ResizeObserver !== 'undefined') {
    observer = new ResizeObserver(() => {
      if (hostRef.value) updateLength(hostRef.value)
    })
    observer.observe(hostRef.value)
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

const strokeColor = computed(() => {
  switch (props.tone) {
    case 'subtle':
      return 'var(--ll-border-subtle)'
    case 'strong':
      return 'var(--ll-border-strong)'
    default:
      return 'var(--ll-border)'
  }
})

const strokeWidth = computed(() => {
  switch (props.tone) {
    case 'subtle':
      return 1.2
    case 'strong':
      return 1.75
    default:
      return 1.45
  }
})

const linePath = computed(() =>
  isLooseleaf.value
    ? buildInkLinePath({
        length: length.value,
        seed: resolvedSeed.value,
        orientation: props.orientation,
        center: 4,
        padding: 1.5,
        density: props.density,
      })
    : ''
)

const secondaryLinePath = computed(() =>
  isLooseleaf.value && props.tone !== 'subtle' && !props.dashed
    ? buildInkLinePath({
        length: length.value,
        seed: `${resolvedSeed.value}:s2`,
        orientation: props.orientation,
        center: 4.5,
        padding: 3,
        density: props.density,
      })
    : ''
)
</script>

<template>
  <!-- Horizontal with caption label -->
  <div
    v-if="orientation === 'horizontal' && label"
    role="separator"
    aria-orientation="horizontal"
    :class="cn('flex items-center gap-2.5 select-none', props.class)"
  >
    <span
      :class="
        isLooseleaf
          ? 'font-hand shrink-0 text-[11px] font-semibold tracking-wide text-ink-2'
          : 'shrink-0 text-[11px] font-medium text-muted-foreground'
      "
    >
      {{ label }}
    </span>
    <div ref="hostRef" :class="isLooseleaf ? 'relative h-2 flex-1' : 'flex-1'">
      <svg
        v-if="isLooseleaf"
        aria-hidden="true"
        class="block h-full w-full overflow-visible"
        :viewBox="`0 0 ${length} 8`"
        preserveAspectRatio="none"
      >
        <path
          v-if="secondaryLinePath"
          :d="secondaryLinePath"
          fill="none"
          :stroke="strokeColor"
          :stroke-width="Math.max(0.9, strokeWidth - 0.4)"
          opacity="0.28"
          stroke-linecap="round"
        />
        <path
          :d="linePath"
          fill="none"
          :stroke="strokeColor"
          :stroke-width="strokeWidth"
          :stroke-dasharray="dashed ? '5 3.5' : undefined"
          stroke-linecap="round"
        />
      </svg>
      <div
        v-else
        class="w-full border-t"
        :class="dashed ? 'border-dashed' : 'border-solid'"
        :style="{ borderColor: strokeColor }"
      />
    </div>
  </div>

  <!-- Plain horizontal separator -->
  <div
    v-else-if="orientation === 'horizontal'"
    ref="hostRef"
    role="separator"
    aria-orientation="horizontal"
    :class="cn(isLooseleaf ? 'relative h-2 w-full shrink-0' : 'w-full shrink-0 py-0.5', props.class)"
  >
    <svg
      v-if="isLooseleaf"
      aria-hidden="true"
      class="block h-full w-full overflow-visible"
      :viewBox="`0 0 ${length} 8`"
      preserveAspectRatio="none"
    >
      <path
        v-if="secondaryLinePath"
        :d="secondaryLinePath"
        fill="none"
        :stroke="strokeColor"
        :stroke-width="Math.max(0.9, strokeWidth - 0.4)"
        opacity="0.28"
        stroke-linecap="round"
      />
      <path
        :d="linePath"
        fill="none"
        :stroke="strokeColor"
        :stroke-width="strokeWidth"
        :stroke-dasharray="dashed ? '5 3.5' : undefined"
        stroke-linecap="round"
      />
    </svg>
    <div
      v-else
      class="w-full border-t"
      :class="dashed ? 'border-dashed' : 'border-solid'"
      :style="{ borderColor: strokeColor }"
    />
  </div>

  <!-- Vertical separator -->
  <div
    v-else
    ref="hostRef"
    role="separator"
    aria-orientation="vertical"
    :class="
      cn(
        isLooseleaf
          ? 'relative inline-block h-full min-h-4 w-2 shrink-0 self-stretch'
          : 'inline-block h-full min-h-4 shrink-0 self-stretch border-l',
        !isLooseleaf && (dashed ? 'border-dashed' : 'border-solid'),
        props.class
      )
    "
    :style="!isLooseleaf ? { borderColor: strokeColor } : undefined"
  >
    <svg
      v-if="isLooseleaf"
      aria-hidden="true"
      class="block h-full w-full overflow-visible"
      :viewBox="`0 0 8 ${length}`"
      preserveAspectRatio="none"
    >
      <path
        v-if="secondaryLinePath"
        :d="secondaryLinePath"
        fill="none"
        :stroke="strokeColor"
        :stroke-width="Math.max(0.9, strokeWidth - 0.4)"
        opacity="0.28"
        stroke-linecap="round"
      />
      <path
        :d="linePath"
        fill="none"
        :stroke="strokeColor"
        :stroke-width="strokeWidth"
        :stroke-dasharray="dashed ? '4 3' : undefined"
        stroke-linecap="round"
      />
    </svg>
  </div>
</template>
