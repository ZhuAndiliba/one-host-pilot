<script setup lang="ts">
import { ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ArrowUpRight, Link2 } from 'lucide-vue-next'
import type { BtPanelBinding, ServerNode } from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'

const props = defineProps<{
  host: ServerNode
}>()

const router = useRouter()
const opsStore = useOpsStore()

const btBinding = ref<BtPanelBinding | null>(null)
const loadingBt = ref(false)

async function loadBtSummary() {
  loadingBt.value = true
  try {
    btBinding.value = await opsStore.getBtBinding(props.host.id)
  } catch {
    btBinding.value = null
  } finally {
    loadingBt.value = false
  }
}

watch(
  () => props.host.id,
  () => {
    void loadBtSummary()
  },
  { immediate: true },
)

function goBtPanelTab() {
  router.push({
    path: `/hosts/${props.host.id}`,
    query: { tab: 'bt-panel' },
  })
}
</script>

<template>
  <InkCard :seed="`host-settings-bt-${host.id}`" density="crisp" padding="sm">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="min-w-0 space-y-0.5">
        <div class="flex flex-wrap items-center gap-1.5">
          <Link2 class="h-4 w-4 text-marker" />
          <h2 class="font-hand text-[14.5px] font-semibold text-ink">宝塔面板接入</h2>
          <Badge variant="outline" size="xs">按主机单独配置</Badge>
          <InkBadge
            v-if="!loadingBt"
            :status="btBinding?.bound ? 'ok' : 'muted'"
            :label="btBinding?.bound ? '已绑定' : '未绑定'"
            size="xs"
          />
        </div>
        <p class="font-mono-num text-[11px] text-ink-muted">
          <template v-if="loadingBt">正在读取该主机宝塔绑定状态…</template>
          <template v-else-if="btBinding?.bound">
            已绑定 {{ btBinding.panelUrl }}
            <template v-if="btBinding.apiKeyMasked"> · {{ btBinding.apiKeyMasked }}</template>
          </template>
          <template v-else>
            当前主机尚未绑定宝塔面板 API，可前往「宝塔面板」页签配置连接地址与加密密钥。
          </template>
        </p>
      </div>

      <Button size="xs" variant="outline" class="shrink-0" @click="goBtPanelTab">
        <span>{{ btBinding?.bound ? '管理宝塔配置' : '前往绑定宝塔' }}</span>
        <ArrowUpRight class="h-3 w-3" />
      </Button>
    </div>
  </InkCard>
</template>
