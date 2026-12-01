<script setup lang="ts">
import { computed, useId, type HTMLAttributes } from 'vue'
import { SwitchRoot, SwitchThumb } from 'reka-ui'
import { buildInkPillPath } from '@/lib/ink'
import { cn } from '@/lib/utils'
import { useThemeStore } from '@/stores/theme'

export interface SwitchProps {
  modelValue?: boolean
  defaultValue?: boolean
  disabled?: boolean
  id?: string
  name?: string
  ariaLabel?: string
  size?: 'sm' | 'default'
  class?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<SwitchProps>(), {
  disabled: false,
  size: 'default',
})

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
}>()

const { isLooseleaf } = useThemeStore()
const uid = useId()
const dims = computed(() => (props.size === 'sm' ? { w: 30, h: 18 } : { w: 38, h: 22 }))

const trackPath = computed(() =>
  isLooseleaf.value
    ? buildInkPillPath({
        width: dims.value.w,
        height: dims.value.h,
        seed: `switch:${props.name ?? props.id ?? uid}`,
        inset: 1.5,
        jitter: 0.75,
      })
    : ''
)

const trackSecondaryPath = computed(() =>
  isLooseleaf.value
    ? buildInkPillPath({
        width: dims.value.w,
        height: dims.value.h,
        seed: `switch:${props.name ?? props.id ?? uid}:s2`,
        inset: 1.25,
        jitter: 0.9,
      })
    : ''
)
</script>

<template>
  <SwitchRoot
    :id="id"
    :name="name"
    :model-value="modelValue"
    :default-value="defaultValue"
    :disabled="disabled"
    :aria-label="ariaLabel"
    :class="
      cn(
        isLooseleaf
          ? [
              'group/switch peer relative inline-flex shrink-0 cursor-pointer items-center rounded-full border-0 shadow-[var(--ll-shadow-sm)] transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ll-marker)] disabled:cursor-not-allowed disabled:opacity-45',
              'data-[state=checked]:bg-[var(--ll-marker)] data-[state=unchecked]:bg-paper-2',
              size === 'sm' ? 'h-[18px] w-[30px]' : 'h-[22px] w-[38px]',
            ]
          : [
              'group/switch peer relative inline-flex shrink-0 cursor-pointer items-center rounded-full border-2 border-transparent shadow-xs transition-colors duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/40 focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:cursor-not-allowed disabled:opacity-50',
              'data-[state=checked]:bg-primary data-[state=unchecked]:bg-input dark:data-[state=unchecked]:bg-zinc-700',
              size === 'sm' ? 'h-[18px] w-[30px]' : 'h-[20px] w-[36px]',
            ],
        props.class
      )
    "
    @update:model-value="emit('update:modelValue', $event)"
  >
    <!-- Looseleaf Mode: Hand-drawn pill track ink stroke -->
    <svg
      v-if="isLooseleaf"
      aria-hidden="true"
      class="ll-ink-svg"
      :viewBox="`0 0 ${dims.w} ${dims.h}`"
      preserveAspectRatio="none"
    >
      <path
        :d="trackSecondaryPath"
        fill="none"
        stroke="var(--ll-border-strong)"
        stroke-width="1"
        opacity="0.3"
        stroke-linecap="round"
      />
      <path
        :d="trackPath"
        fill="none"
        stroke="var(--ll-border-strong)"
        stroke-width="1.5"
        stroke-linecap="round"
        stroke-linejoin="round"
      />
    </svg>

    <SwitchThumb
      :class="
        cn(
          isLooseleaf
            ? [
                'pointer-events-none relative z-[1] block rounded-[46%_54%_50%_50%/52%_48%_52%_48%] border-[1.5px] border-[var(--ll-border-strong)] bg-surface shadow-[1px_1px_0_rgba(28,25,21,0.55)] ring-0 transition-transform duration-150',
                'data-[state=checked]:bg-[var(--ll-marker-fg)]',
                size === 'sm'
                  ? 'h-3 w-3 data-[state=checked]:translate-x-[15px] data-[state=unchecked]:translate-x-[3px]'
                  : 'h-3.5 w-3.5 data-[state=checked]:translate-x-[20px] data-[state=unchecked]:translate-x-[3.5px]',
              ]
            : [
                'pointer-events-none block rounded-full bg-background shadow-sm ring-0 transition-transform duration-150',
                size === 'sm'
                  ? 'h-3.5 w-3.5 data-[state=checked]:translate-x-3 data-[state=unchecked]:translate-x-0'
                  : 'h-4 w-4 data-[state=checked]:translate-x-4 data-[state=unchecked]:translate-x-0',
              ]
        )
      "
    />
  </SwitchRoot>
</template>
