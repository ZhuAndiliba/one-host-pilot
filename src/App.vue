<script setup lang="ts">
import { RouterView } from 'vue-router'
import AppShell from '@/components/layout/AppShell.vue'
import { useThemeStore } from '@/stores/theme'

// 启动时同步本地存储与系统偏好主题至 html.dark
useThemeStore()
</script>

<template>
  <AppShell>
    <RouterView />
  </AppShell>
</template>
