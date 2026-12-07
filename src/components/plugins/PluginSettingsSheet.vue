<script setup lang="ts">
import { computed } from 'vue'
import type { PluginId } from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { Sheet } from '@/components/ui'
import DnsAccountManager from '@/components/dns/DnsAccountManager.vue'

const props = defineProps<{
  open: boolean
  pluginId: PluginId | null
  pluginName?: string
}>()

const emit = defineEmits<{
  'update:open': [open: boolean]
}>()

const opsStore = useOpsStore()
const pluginStore = usePluginStore()
const hasPendingConfirm = computed(() => opsStore.pendingAction.value !== null)
const isDomainsEnabled = computed(() => pluginStore.isEnabled('domains'))
const isSharedDnsSheet = computed(
  () => props.pluginId === 'domains' || props.pluginId === 'certificates',
)

const title = computed(() => {
  if (props.pluginId === 'domains' || props.pluginId === 'certificates') {
    return '共享 DNS 账号池管理'
  }
  return props.pluginName ? `配置 · ${props.pluginName}` : '插件配置'
})

const description = computed(() => {
  if (props.pluginId === 'domains' || props.pluginId === 'certificates') {
    return '由「域名资产」与「自动证书」共享，支持 Cloudflare、阿里云 DNS、腾讯云 API 3.0 与 DNSPod Token。'
  }
  return '保存插件参数与加密凭据。'
})

function handleSheetOpenChange(next: boolean) {
  if (!next && hasPendingConfirm.value) return
  emit('update:open', next)
}
</script>

<template>
  <Sheet
    :open="open"
    side="right"
    :size="isSharedDnsSheet ? 'lg' : 'md'"
    :prevent-close="hasPendingConfirm"
    :title="title"
    :description="description"
    @update:open="handleSheetOpenChange"
  >
    <DnsAccountManager
      v-if="isSharedDnsSheet"
      :active="open"
      :show-sync-action="isDomainsEnabled"
      layout="stack"
    />
  </Sheet>
</template>
