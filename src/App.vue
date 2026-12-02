<script setup lang="ts">
import { onBeforeUnmount, onMounted } from 'vue'
import { RouterView } from 'vue-router'
import AppShell from '@/components/layout/AppShell.vue'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { useThemeStore } from '@/stores/theme'

// 启动时同步本地存储与系统偏好主题至 html.dark，并监听 looseleaf-theme 插件皮肤开关
useThemeStore()

const opsStore = useOpsStore()
const pluginStore = usePluginStore()

onMounted(() => {
  void pluginStore.hydratePlugins()
  void opsStore.refreshAll()
  opsStore.startPolling(10_000)
})

onBeforeUnmount(() => {
  opsStore.stopPolling()
})
</script>

<template>
  <AppShell>
    <RouterView />
  </AppShell>
</template>
