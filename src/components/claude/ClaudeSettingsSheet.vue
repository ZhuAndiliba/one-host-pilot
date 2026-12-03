<script setup lang="ts">
import { Sheet } from '@/components/ui'
import ClaudeSettingsPanel from '@/components/claude/ClaudeSettingsPanel.vue'
import { useClaudeStore } from '@/stores/claude'

const claudeStore = useClaudeStore()

function handleOpenChange(next: boolean) {
  if (next) {
    claudeStore.openSettingsSheet()
  } else {
    claudeStore.closeSettingsSheet()
  }
}
</script>

<template>
  <Sheet
    :open="claudeStore.settingsSheetOpen.value"
    elevated
    side="right"
    size="xl"
    title="Claude AI 运维中枢配置"
    description="管理 API 接入、在线拉取模型、思考强度、全局提示词与各主机授权策略"
    @update:open="handleOpenChange"
  >
    <div data-overlay-layer="true">
      <ClaudeSettingsPanel v-if="claudeStore.settingsSheetOpen.value" />
    </div>
  </Sheet>
</template>
