<script setup lang="ts">
import { type HTMLAttributes } from 'vue'
import { TabsRoot } from 'reka-ui'
import { cn } from '@/lib/utils'

export interface TabsProps {
  modelValue?: string | number
  defaultValue?: string | number
  orientation?: 'horizontal' | 'vertical'
  activationMode?: 'automatic' | 'manual'
  class?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<TabsProps>(), {
  orientation: 'horizontal',
  activationMode: 'automatic',
})

const emit = defineEmits<{
  'update:modelValue': [value: string | number]
}>()
</script>

<template>
  <TabsRoot
    :model-value="modelValue"
    :default-value="defaultValue"
    :orientation="orientation"
    :activation-mode="activationMode"
    :class="cn('flex flex-col gap-3', props.class)"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <slot />
  </TabsRoot>
</template>
