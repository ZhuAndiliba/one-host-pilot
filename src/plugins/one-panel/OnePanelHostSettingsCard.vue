<script setup lang="ts">
import { ArrowUpRight, Link2 } from 'lucide-vue-next'
import { useRouter } from 'vue-router'
import { InkCard } from '@/components/looseleaf'
import { Button } from '@/components/ui'
import type { ServerNode } from '@/types/domain'
import { ONE_PANEL_ID } from './api'

const props = defineProps<{ host: ServerNode }>()
const router = useRouter()

function openOnePanel() {
  void router.push({ name: 'host-detail', params: { hostId: props.host.id }, query: { tab: ONE_PANEL_ID } })
}
</script>

<template>
  <InkCard :seed="`host-settings-one-panel-${host.id}`" density="crisp" padding="sm">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="flex min-w-0 flex-col gap-1">
        <h2 class="flex items-center gap-1.5 font-hand text-sm font-semibold text-ink">
          <Link2 class="size-4 text-marker" aria-hidden="true" />
          1Panel 接入
        </h2>
        <p class="text-xs text-ink-muted">在 1Panel 页签的「连接配置」中管理此主机的连接。</p>
      </div>
      <Button size="sm" variant="outline" @click="openOnePanel">
        前往 1Panel
        <ArrowUpRight class="size-3.5" aria-hidden="true" />
      </Button>
    </div>
  </InkCard>
</template>
