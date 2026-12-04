<script setup lang="ts">
import { computed } from 'vue'
import { useThemeStore } from '@/stores/theme'

type LogoSize = 'xs' | 'sm' | 'md' | 'lg'
type LogoVariant = 'badge' | 'mark'

const props = withDefaults(
  defineProps<{
    size?: LogoSize
    variant?: LogoVariant
    interactive?: boolean
  }>(),
  {
    size: 'sm',
    variant: 'badge',
    interactive: false,
  },
)

const themeStore = useThemeStore()
const isLooseleaf = themeStore.isLooseleaf

const badgeClass = computed(() => {
  if (isLooseleaf.value) {
    const sizeMap: Record<LogoSize, string> = {
      xs: 'h-5 w-5 rounded-[4px]',
      sm: 'h-6 w-6 rounded-[5px]',
      md: 'h-8 w-8 rounded-[6px]',
      lg: 'h-10 w-10 rounded-[7px]',
    }
    return [
      'll-ink-shadow-sm inline-flex shrink-0 items-center justify-center border-[1.5px] border-[var(--ll-border-strong)] bg-[var(--ll-marker)] text-[var(--ll-marker-fg)]',
      sizeMap[props.size],
      props.interactive ? 'transition-transform group-hover:-translate-y-0.5' : '',
    ]
  }

  const sizeMap: Record<LogoSize, string> = {
    xs: 'h-5 w-5 rounded-[5px]',
    sm: 'h-7 w-7 rounded-[6px]',
    md: 'h-8 w-8 rounded-[6px]',
    lg: 'h-10 w-10 rounded-[8px]',
  }
  return [
    'inline-flex shrink-0 items-center justify-center bg-primary text-primary-foreground',
    sizeMap[props.size],
    props.interactive ? 'transition-opacity group-hover:opacity-90' : '',
  ]
})

const markClass = computed(() => {
  if (props.variant === 'mark') {
    const sizeMap: Record<LogoSize, string> = {
      xs: 'h-4 w-4',
      sm: 'h-5 w-5',
      md: 'h-6 w-6',
      lg: 'h-8 w-8',
    }
    return ['block shrink-0', sizeMap[props.size]]
  }

  if (isLooseleaf.value) {
    const sizeMap: Record<LogoSize, string> = {
      xs: 'h-3.5 w-3.5',
      sm: 'h-4 w-4',
      md: 'h-[21px] w-[21px]',
      lg: 'h-[26px] w-[26px]',
    }
    return ['block shrink-0', sizeMap[props.size]]
  }

  const sizeMap: Record<LogoSize, string> = {
    xs: 'h-3.5 w-3.5',
    sm: 'h-[19px] w-[19px]',
    md: 'h-[22px] w-[22px]',
    lg: 'h-[27px] w-[27px]',
  }
  return ['block shrink-0', sizeMap[props.size]]
})
</script>

<template>
  <span v-if="variant === 'badge'" :class="badgeClass" aria-hidden="true">
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="14 13 100 100"
      fill="none"
      :class="markClass"
    >
      <!-- Microkernel Prism: 3 isolated container plates + central pilot core -->
      <path d="M64 18L99.8 38.7L81.6 49.2L64 39L46.4 49.2L28.2 38.7Z" fill="currentColor" />
      <path
        d="M24.2 45.6L42.3 56.1V76.5L60 86.7V107.7L24.2 87Z"
        fill="currentColor"
        fill-opacity="0.68"
      />
      <path
        d="M103.8 45.6V87L68 107.7V86.7L85.7 76.5V56.1Z"
        fill="currentColor"
        fill-opacity="0.4"
      />
      <path
        d="M64 46.5C64 56.5 71.5 64 81.5 64C71.5 64 64 71.5 64 81.5C64 71.5 56.5 64 46.5 64C56.5 64 64 56.5 64 46.5Z"
        fill="currentColor"
      />
    </svg>
  </span>

  <svg
    v-else
    xmlns="http://www.w3.org/2000/svg"
    viewBox="14 13 100 100"
    fill="none"
    :class="markClass"
    aria-hidden="true"
  >
    <path d="M64 18L99.8 38.7L81.6 49.2L64 39L46.4 49.2L28.2 38.7Z" fill="currentColor" />
    <path
      d="M24.2 45.6L42.3 56.1V76.5L60 86.7V107.7L24.2 87Z"
      fill="currentColor"
      fill-opacity="0.68"
    />
    <path
      d="M103.8 45.6V87L68 107.7V86.7L85.7 76.5V56.1Z"
      fill="currentColor"
      fill-opacity="0.4"
    />
    <path
      d="M64 46.5C64 56.5 71.5 64 81.5 64C71.5 64 64 71.5 64 81.5C64 71.5 56.5 64 46.5 64C56.5 64 64 56.5 64 46.5Z"
      fill="currentColor"
    />
  </svg>
</template>
