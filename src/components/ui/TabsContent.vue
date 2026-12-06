<script setup lang="ts">
import { type HTMLAttributes } from 'vue'
import { TabsContent } from 'reka-ui'
import { cn } from '@/lib/utils'

export interface TabsContentProps {
  value: string | number
  forceMount?: boolean
  class?: HTMLAttributes['class']
}

const props = defineProps<TabsContentProps>()
</script>

<template>
  <TabsContent
    :value="value"
    :force-mount="forceMount"
    :class="cn('focus-visible:outline-none focus-visible:shadow-none', props.class)"
  >
    <slot />
  </TabsContent>
</template>
