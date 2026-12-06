<script setup lang="ts">
import { computed, type HTMLAttributes } from 'vue'
import {
  SelectContent,
  SelectItem,
  SelectItemIndicator,
  SelectItemText,
  SelectPortal,
  SelectRoot,
  SelectTrigger,
  SelectValue,
  SelectViewport,
} from 'reka-ui'
import { Check, ChevronDown } from 'lucide-vue-next'
import { cn } from '@/lib/utils'
import { useThemeStore } from '@/stores/theme'
import type { SelectOption, SelectSize } from './types'

export interface SelectProps {
  modelValue?: string
  options: readonly SelectOption[]
  placeholder?: string
  ariaLabel?: string
  size?: SelectSize
  disabled?: boolean
  class?: HTMLAttributes['class']
  contentClass?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<SelectProps>(), {
  size: 'sm',
  disabled: false,
})

const emit = defineEmits<{
  'update:modelValue': [value: string]
}>()

const { isLooseleaf } = useThemeStore()

const EMPTY_SENTINEL = '__ohp_select_empty__'

const normalizedModelValue = computed(() =>
  props.modelValue === '' ? EMPTY_SENTINEL : props.modelValue
)

const normalizedOptions = computed(() =>
  props.options.map((opt) => ({
    ...opt,
    _key: opt.value === '' ? EMPTY_SENTINEL : opt.value,
  }))
)

const selectedLabel = computed(() => {
  const found = props.options.find((opt) => opt.value === props.modelValue)
  return found?.label ?? props.placeholder ?? ''
})

const sizeClass = computed(() => {
  switch (props.size) {
    case 'xs':
      return 'h-6 px-2 text-xs'
    case 'default':
      return 'h-8 px-3 text-[13px]'
    default:
      return 'h-7 px-2.5 text-xs'
  }
})

function handleUpdate(next: unknown) {
  const raw = next === null || next === undefined ? '' : String(next)
  emit('update:modelValue', raw === EMPTY_SENTINEL ? '' : raw)
}
</script>

<template>
  <SelectRoot
    :model-value="normalizedModelValue"
    :disabled="disabled"
    @update:model-value="handleUpdate"
  >
    <SelectTrigger
      :aria-label="ariaLabel"
      :class="
        cn(
          'inline-flex min-w-[136px] shrink-0 cursor-pointer items-center justify-between gap-2 whitespace-nowrap text-left transition-[border-color,background-color,box-shadow] duration-150 select-none disabled:cursor-not-allowed disabled:opacity-50',
          sizeClass,
          isLooseleaf
            ? 'll-ink-shadow-sm rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-surface text-ink hover:bg-surface-hover focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-[var(--ll-marker)]'
            : 'rounded-[6px] border border-border bg-card text-foreground shadow-[var(--ds-shadow-small)] hover:border-[var(--ds-gray-alpha-600)] focus-visible:border-[var(--ds-gray-alpha-600)] focus-visible:shadow-[var(--ds-focus-ring)] focus-visible:outline-none data-[state=open]:border-[var(--ds-gray-alpha-600)]',
          props.class
        )
      "
    >
      <SelectValue :placeholder="placeholder" class="min-w-0 truncate">
        {{ selectedLabel }}
      </SelectValue>
      <ChevronDown
        class="h-3.5 w-3.5 shrink-0 text-muted-foreground transition-transform duration-150 [[data-state=open]>&]:rotate-180"
        aria-hidden="true"
      />
    </SelectTrigger>

    <SelectPortal>
      <SelectContent
        position="popper"
        align="start"
        :side-offset="4"
        data-overlay-layer="true"
        :class="
          cn(
            'll-animate-fade-in z-[var(--z-modal)] max-h-[280px] min-w-[var(--reka-select-trigger-width)] overflow-hidden p-1',
            isLooseleaf
              ? 'll-surface-paper rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border-strong)] text-ink shadow-[var(--ll-shadow-sheet)]'
              : 'rounded-lg border border-border bg-popover text-popover-foreground shadow-[var(--ds-shadow-menu)]',
            props.contentClass
          )
        "
      >
        <SelectViewport class="max-h-[270px] overflow-y-auto">
          <SelectItem
            v-for="opt in normalizedOptions"
            :key="opt._key"
            :value="opt._key"
            :disabled="opt.disabled"
            :class="
              cn(
                'relative flex w-full cursor-pointer items-center justify-between gap-2.5 rounded-[5px] px-2 py-1.5 text-xs leading-snug outline-none select-none focus:outline-none focus-visible:outline-none focus-visible:shadow-none data-[disabled]:pointer-events-none data-[disabled]:opacity-45',
                isLooseleaf
                  ? 'text-ink-2 data-[highlighted]:bg-surface-hover data-[highlighted]:text-ink data-[state=checked]:font-semibold data-[state=checked]:text-ink'
                  : 'text-foreground data-[highlighted]:bg-[var(--ds-gray-alpha-200)] data-[highlighted]:text-foreground data-[state=checked]:font-medium'
              )
            "
          >
            <SelectItemText class="min-w-0 truncate">
              {{ opt.label }}
            </SelectItemText>
            <SelectItemIndicator class="inline-flex shrink-0 items-center text-foreground">
              <Check class="h-3.5 w-3.5" aria-hidden="true" />
            </SelectItemIndicator>
          </SelectItem>
        </SelectViewport>
      </SelectContent>
    </SelectPortal>
  </SelectRoot>
</template>
