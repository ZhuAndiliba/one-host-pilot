<script setup lang="ts">
import { computed, ref } from 'vue'
import { Sparkles } from 'lucide-vue-next'
import { CLAUDE_THINKING_OPTIONS, type ClaudeThinkingEffort } from '@/types/claude'

const props = withDefaults(
  defineProps<{
    modelValue: ClaudeThinkingEffort
    modelLabel?: string
    compact?: boolean
    disabled?: boolean
  }>(),
  {
    modelLabel: '',
    compact: false,
    disabled: false,
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: ClaudeThinkingEffort]
}>()

const trackRef = ref<HTMLElement | null>(null)
const isDragging = ref(false)

const STEPS = CLAUDE_THINKING_OPTIONS
const MAX_INDEX = STEPS.length - 1

const activeIndex = computed<number>(() => {
  const idx = STEPS.findIndex((s) => s.value === props.modelValue)
  return idx >= 0 ? idx : 2
})

const activeOption = computed(() => STEPS[activeIndex.value] ?? STEPS[2]!)

const THINKING_HEADER_LABELS: Record<ClaudeThinkingEffort, string> = {
  off: '思考：关闭',
  low: '思考：轻量',
  medium: '思考：标准',
  high: '思考：深度',
  max: '思考：极高',
}

const activeHeaderLabel = computed<string>(() => THINKING_HEADER_LABELS[activeOption.value.value])

// Track fill percentage & thumb position (keep thumb nicely inset inside the plump pill)
const ratio = computed<number>(() => (MAX_INDEX > 0 ? activeIndex.value / MAX_INDEX : 0))

const fillWidthStyle = computed<string>(() => {
  if (activeIndex.value === 0) return '34px'
  // Maps step 1..4 smoothly to cover right up past the circular thumb
  const pct = ratio.value * 100
  return `calc(${pct}% + ${(1 - ratio.value) * 16}px)`
})

const thumbLeftStyle = computed<string>(() => {
  // Keeps 24px circular thumb padded 4px from left edge at 0% and 4px from right edge at 100%
  return `calc(${ratio.value * 100}% - ${ratio.value * 32 - 4}px)`
})

const headerTextClass = computed<string>(() => {
  switch (props.modelValue) {
    case 'off':
      return 'text-ink-muted'
    case 'low':
    case 'medium':
      return 'text-foreground'
    case 'high':
    case 'max':
      return 'text-[var(--ds-blue-900)]'
  }
})

const trackFillClass = computed<string>(() => {
  switch (props.modelValue) {
    case 'off':
      return 'bg-[var(--ds-gray-300)] text-foreground'
    case 'low':
      return 'bg-[var(--ds-gray-800)] text-[var(--ds-background-100)]'
    case 'medium':
      return 'bg-primary text-primary-foreground'
    case 'high':
      return 'bg-[var(--ds-blue-700)] text-white'
    case 'max':
      return 'bg-[var(--ds-blue-800)] text-white'
  }
})

// Twinkling white star specs inside the gradient pill track
const STAR_DOTS: ReadonlyArray<{
  x: number
  y: number
  size: number
  minStep: number
  sparkle?: boolean
  delay: string
}> = [
  { x: 10, y: 34, size: 6, minStep: 1, sparkle: true, delay: '0s' },
  { x: 18, y: 68, size: 2.5, minStep: 1, delay: '0.4s' },
  { x: 28, y: 28, size: 3, minStep: 2, delay: '0.8s' },
  { x: 36, y: 66, size: 7, minStep: 2, sparkle: true, delay: '0.2s' },
  { x: 48, y: 34, size: 2.5, minStep: 2, delay: '1.1s' },
  { x: 56, y: 70, size: 3.5, minStep: 3, delay: '0.6s' },
  { x: 64, y: 28, size: 8, minStep: 3, sparkle: true, delay: '0.15s' },
  { x: 74, y: 64, size: 2.5, minStep: 4, delay: '0.9s' },
  { x: 82, y: 34, size: 7.5, minStep: 4, sparkle: true, delay: '0.35s' },
  { x: 88, y: 68, size: 3, minStep: 4, delay: '1.2s' },
]

function selectStep(index: number) {
  if (props.disabled) return
  const clamped = Math.max(0, Math.min(MAX_INDEX, Math.round(index)))
  const next = STEPS[clamped]?.value
  if (next && next !== props.modelValue) {
    emit('update:modelValue', next)
  }
}

function updateFromClientX(clientX: number) {
  const el = trackRef.value
  if (!el || props.disabled) return
  const rect = el.getBoundingClientRect()
  if (rect.width <= 0) return
  const pad = 16
  const usable = Math.max(1, rect.width - pad * 2)
  const rel = Math.max(0, Math.min(1, (clientX - rect.left - pad) / usable))
  selectStep(Math.round(rel * MAX_INDEX))
}

function handlePointerDown(event: PointerEvent) {
  if (props.disabled) return
  event.preventDefault()
  const el = trackRef.value
  if (el && typeof el.setPointerCapture === 'function') {
    try {
      el.setPointerCapture(event.pointerId)
    } catch {
      // ignore if synthetic pointer
    }
  }
  isDragging.value = true
  updateFromClientX(event.clientX)
}

function handlePointerMove(event: PointerEvent) {
  if (!isDragging.value || props.disabled) return
  updateFromClientX(event.clientX)
}

function handlePointerUp(event: PointerEvent) {
  if (!isDragging.value) return
  isDragging.value = false
  const el = trackRef.value
  if (el && typeof el.releasePointerCapture === 'function') {
    try {
      el.releasePointerCapture(event.pointerId)
    } catch {
      // ignore
    }
  }
}

function handleKeydown(event: KeyboardEvent) {
  if (props.disabled) return
  if (event.key === 'ArrowRight' || event.key === 'ArrowUp') {
    event.preventDefault()
    selectStep(activeIndex.value + 1)
  } else if (event.key === 'ArrowLeft' || event.key === 'ArrowDown') {
    event.preventDefault()
    selectStep(activeIndex.value - 1)
  } else if (event.key === 'Home') {
    event.preventDefault()
    selectStep(0)
  } else if (event.key === 'End') {
    event.preventDefault()
    selectStep(MAX_INDEX)
  }
}
</script>

<template>
  <div
    class="select-none rounded-xl border border-border bg-card transition-colors"
    :class="[
      compact ? 'space-y-2.5 p-3' : 'space-y-3 p-3.5',
      disabled ? 'opacity-60' : '',
    ]"
  >
    <!-- Prominent Active Level Header -->
    <div class="flex items-start justify-between gap-2">
      <div class="min-w-0 space-y-0.5">
        <div class="flex items-center gap-1.5">
          <Sparkles
            class="h-3.5 w-3.5 shrink-0 transition-colors"
            :class="
              modelValue === 'max' || modelValue === 'high'
                ? 'text-[var(--ds-blue-700)]'
                : modelValue === 'medium' || modelValue === 'low'
                  ? 'text-foreground'
                  : 'text-ink-faint'
            "
          />
          <span
            class="font-bold tracking-tight transition-all"
            :class="[compact ? 'text-[15px]' : 'text-[17px]', headerTextClass]"
          >
            {{ activeHeaderLabel }}
          </span>
          <span
            class="rounded-full border border-border/80 bg-muted/60 px-1.5 py-0.5 font-mono-num text-[10px] text-ink-muted"
          >
            {{ activeOption.budgetLabel }}
          </span>
        </div>
        <p class="text-[11px] leading-snug text-ink-muted">
          {{ activeOption.hint }}
        </p>
      </div>

      <span
        v-if="modelLabel"
        class="max-w-[160px] shrink-0 truncate rounded-md border border-border/70 bg-muted/45 px-1.5 py-0.5 font-mono-num text-[10px] text-ink-muted"
        :title="modelLabel"
      >
        {{ modelLabel }}
      </span>
    </div>

    <!-- Geist Crisp Pill Slider Track -->
    <div
      ref="trackRef"
      role="slider"
      :tabindex="disabled ? -1 : 0"
      aria-label="思考强度"
      :aria-valuemin="0"
      :aria-valuemax="MAX_INDEX"
      :aria-valuenow="activeIndex"
      :aria-valuetext="`${activeHeaderLabel} (${activeOption.budgetLabel})`"
      :aria-disabled="disabled"
      class="relative h-8 w-full touch-none overflow-hidden rounded-full border border-border bg-[var(--ds-gray-100)] outline-none focus-visible:shadow-[var(--ds-focus-ring)]"
      :class="disabled ? 'cursor-not-allowed' : isDragging ? 'cursor-grabbing' : 'cursor-pointer'"
      @pointerdown="handlePointerDown"
      @pointermove="handlePointerMove"
      @pointerup="handlePointerUp"
      @pointercancel="handlePointerUp"
      @keydown="handleKeydown"
    >
      <!-- Active Track Fill + Subtle Starry Shimmer -->
      <div
        class="pointer-events-none absolute inset-y-0 left-0 overflow-hidden rounded-full transition-[width,background-color] duration-150 ease-out"
        :class="trackFillClass"
        :style="{ width: fillWidthStyle }"
      >
        <!-- Subtle sparkles & dots scaling with intensity -->
        <svg
          v-if="activeIndex > 0"
          class="h-full w-full"
          viewBox="0 0 100 32"
          preserveAspectRatio="none"
          aria-hidden="true"
        >
          <template v-for="(dot, dIdx) in STAR_DOTS" :key="dIdx">
            <g
              v-if="activeIndex >= dot.minStep"
              :style="{ animationDelay: dot.delay }"
              class="effort-star"
            >
              <path
                v-if="dot.sparkle"
                :d="`M ${dot.x} ${(dot.y / 100) * 32 - dot.size * 0.45} L ${dot.x + dot.size * 0.14} ${(dot.y / 100) * 32 - dot.size * 0.14} L ${dot.x + dot.size * 0.45} ${(dot.y / 100) * 32} L ${dot.x + dot.size * 0.14} ${(dot.y / 100) * 32 + dot.size * 0.14} L ${dot.x} ${(dot.y / 100) * 32 + dot.size * 0.45} L ${dot.x - dot.size * 0.14} ${(dot.y / 100) * 32 + dot.size * 0.14} L ${dot.x - dot.size * 0.45} ${(dot.y / 100) * 32} L ${dot.x - dot.size * 0.14} ${(dot.y / 100) * 32 - dot.size * 0.14} Z`"
                fill="currentColor"
                fill-opacity="0.85"
              />
              <circle
                v-else
                :cx="dot.x"
                :cy="(dot.y / 100) * 32"
                :r="dot.size * 0.35"
                fill="currentColor"
                fill-opacity="0.65"
              />
            </g>
          </template>
        </svg>
      </div>

      <!-- Subtle step notch dots on unfilled side -->
      <div class="pointer-events-none absolute inset-0 flex items-center justify-between px-4">
        <span
          v-for="(step, idx) in STEPS"
          :key="step.value"
          class="h-1.5 w-1.5 rounded-full transition-opacity"
          :class="
            idx <= activeIndex
              ? 'opacity-0'
              : 'bg-[var(--ds-gray-alpha-400)] opacity-90'
          "
        />
      </div>

      <!-- Tactile Circular Thumb -->
      <div
        class="pointer-events-none absolute top-1 h-6 w-6 rounded-full bg-[var(--ds-background-100)] shadow-[var(--ds-shadow-small)] ring-1 ring-border transition-[left,transform] duration-150 ease-out"
        :class="isDragging ? 'scale-105' : 'scale-100'"
        :style="{ left: thumbLeftStyle }"
      >
        <span
          class="absolute inset-[6px] rounded-full transition-colors"
          :class="
            modelValue === 'max' || modelValue === 'high'
              ? 'bg-[var(--ds-blue-700)]'
              : modelValue === 'medium' || modelValue === 'low'
                ? 'bg-primary'
                : 'bg-[var(--ds-gray-400)]'
          "
        />
      </div>
    </div>

    <!-- Clickable Step Labels -->
    <div class="grid grid-cols-5 gap-1 pt-0.5">
      <button
        v-for="(step, idx) in STEPS"
        :key="step.value"
        type="button"
        :disabled="disabled"
        class="cursor-pointer rounded-[6px] py-0.5 text-center text-[11px] font-medium transition-colors disabled:cursor-not-allowed"
        :class="
          idx === activeIndex
            ? step.value === 'max' || step.value === 'high'
              ? 'bg-[var(--ds-blue-100)] font-semibold text-[var(--ds-blue-900)]'
              : 'bg-[var(--ds-gray-100)] font-semibold text-foreground'
            : 'text-ink-muted hover:text-ink'
        "
        @click="selectStep(idx)"
      >
        {{ step.label }}
      </button>
    </div>
  </div>
</template>

<style scoped>
@keyframes effortTwinkle {
  0%,
  100% {
    opacity: 0.45;
  }
  50% {
    opacity: 1;
  }
}

.effort-star {
  animation: effortTwinkle 2.4s ease-in-out infinite;
}
</style>
