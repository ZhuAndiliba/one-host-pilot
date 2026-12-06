<script setup lang="ts">
import { computed } from 'vue'
import { InkCard } from '@/components/looseleaf'
import { Button } from '@/components/ui'
import { ONE_PANEL_PAGE_SIZE } from './api'
import type { OnePanelInventoryState } from './useOnePanelInventory'

const props = defineProps<{
  seed: string
  label: string
  state: OnePanelInventoryState<unknown>
  emptyText: string
  note?: string
}>()
const emit = defineEmits<{ 'load-page': [page: number] }>()
const pageCount = computed(() => Math.max(1, Math.ceil(props.state.total / ONE_PANEL_PAGE_SIZE)))
</script>

<template>
  <InkCard :seed="seed" as="section" :aria-label="label" density="crisp" padding="none">
    <p v-if="state.loading" class="px-3 py-4 text-xs text-ink-muted" role="status">正在读取{{ label }}…</p>
    <p v-else-if="state.error" class="px-3 py-4 text-xs text-status-danger" role="alert">{{ state.error }}</p>
    <p v-else-if="!state.data" class="px-3 py-4 text-xs text-ink-muted">点击「刷新」读取{{ label }}。</p>
    <p v-else-if="state.data.items.length === 0" class="px-3 py-4 text-xs text-ink-muted" role="status">
      {{ state.total > 0 ? '本页暂无记录，可刷新或换页。' : emptyText }}
    </p>
    <div v-else class="overflow-x-auto rounded-t-[inherit]">
      <slot />
    </div>

    <div v-if="state.data || pageCount > 1" class="flex flex-wrap items-center justify-between gap-2 border-t border-border px-3 py-2 text-xs text-ink-muted">
      <p v-if="note && state.data?.items.length" class="leading-relaxed">{{ note }}</p>
      <div class="ml-auto flex flex-wrap items-center gap-2">
        <p class="tabular-nums" role="status">
          共 {{ state.total }} 条<span v-if="pageCount > 1">，第 {{ state.page }} / {{ pageCount }} 页</span>
        </p>
        <nav v-if="pageCount > 1" class="flex items-center gap-1.5" :aria-label="`${label}分页`">
          <Button size="xs" :disabled="state.loading || state.page <= 1" @click="emit('load-page', state.page - 1)">上一页</Button>
          <Button size="xs" :disabled="state.loading || state.page >= pageCount" @click="emit('load-page', state.page + 1)">下一页</Button>
        </nav>
      </div>
    </div>
  </InkCard>
</template>
