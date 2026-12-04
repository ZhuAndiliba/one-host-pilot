<script setup lang="ts">
import { type HTMLAttributes } from 'vue'
import {
  TooltipArrow,
  TooltipContent,
  TooltipPortal,
  TooltipProvider,
  TooltipRoot,
  TooltipTrigger,
} from 'reka-ui'
import { cn } from '@/lib/utils'
import { useThemeStore } from '@/stores/theme'

export interface TooltipProps {
  /** Plain tooltip text; overridden by #content slot if provided */
  content?: string
  side?: 'top' | 'right' | 'bottom' | 'left'
  align?: 'start' | 'center' | 'end'
  sideOffset?: number
  delayDuration?: number
  disabled?: boolean
  class?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<TooltipProps>(), {
  side: 'top',
  align: 'center',
  sideOffset: 6,
  delayDuration: 220,
  disabled: false,
})

const { isLooseleaf } = useThemeStore()
</script>

<template>
  <slot v-if="disabled || (!content && !$slots.content)" />
  <TooltipProvider v-else :delay-duration="delayDuration">
    <TooltipRoot>
      <TooltipTrigger as-child>
        <slot />
      </TooltipTrigger>
      <TooltipPortal>
        <TooltipContent
          :side="side"
          :align="align"
          :side-offset="sideOffset"
          :class="
            cn(
              'll-animate-fade-in z-50 max-w-[280px] px-2.5 py-1.5 text-xs leading-snug select-none',
              isLooseleaf
                ? 'rounded-[5px] border-[1.5px] border-[var(--ll-border-strong)] bg-surface text-ink shadow-[var(--ll-shadow)]'
                : 'rounded-[6px] bg-primary text-primary-foreground shadow-[var(--ds-shadow-tooltip)]',
              props.class
            )
          "
        >
          <slot name="content">{{ content }}</slot>
          <TooltipArrow
            :class="isLooseleaf ? 'fill-[var(--ll-border-strong)]' : 'fill-primary'"
            :width="9"
            :height="5"
          />
        </TooltipContent>
      </TooltipPortal>
    </TooltipRoot>
  </TooltipProvider>
</template>
