<script setup lang="ts">
import { computed } from 'vue'
import { AlertTriangle, Lock } from 'lucide-vue-next'
import type { CollectorState } from '@/types/domain'
import { InkBadge } from '@/components/looseleaf'

const props = defineProps<{
  state?: CollectorState
  label: string
}>()

const visible = computed(() => Boolean(props.state && props.state.status !== 'ok'))

const statusText = computed(() => {
  switch (props.state?.status) {
    case 'restricted':
      return '权限受限'
    case 'unavailable':
      return '采集不可用'
    case 'error':
      return '采集异常'
    default:
      return '未采集'
  }
})
</script>

<template>
  <div
    v-if="visible"
    role="status"
    class="flex items-start gap-2.5 rounded-[var(--ll-radius)] border border-dashed border-[var(--ll-warn-border)] bg-status-warn-bg/65 px-3 py-2.5 text-xs text-ink"
  >
    <Lock
      v-if="state?.status === 'restricted'"
      class="mt-0.5 h-3.5 w-3.5 shrink-0 text-status-warn"
      aria-hidden="true"
    />
    <AlertTriangle
      v-else
      class="mt-0.5 h-3.5 w-3.5 shrink-0 text-status-warn"
      aria-hidden="true"
    />
    <div class="min-w-0 flex-1 space-y-1">
      <div class="flex flex-wrap items-center gap-1.5">
        <InkBadge status="missing" label="缺测" dashed size="xs" />
        <span class="font-medium text-ink">
          缺测 · {{ label }}采集{{ statusText }}
          <template v-if="state?.reason">（{{ state.reason }}）</template>
        </span>
      </div>
      <p class="text-[11px] leading-relaxed text-ink-muted">
        只读探针当前未能读取该维度数据，面板按「缺测」原样展示，绝不将未采集到的资源误判为 0 个或不存在。
      </p>
    </div>
  </div>
</template>
