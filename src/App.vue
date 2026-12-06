<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, watch } from 'vue'
import { RouterView, useRoute, useRouter } from 'vue-router'
import { Loader2 } from 'lucide-vue-next'
import LoginGate from '@/components/auth/LoginGate.vue'
import AppShell from '@/components/layout/AppShell.vue'
import { setUnauthorizedHandler } from '@/lib/api'
import { useAuthStore } from '@/stores/auth'
import { useOnboardingStore } from '@/stores/onboarding'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { useThemeStore } from '@/stores/theme'

// 启动时同步本地存储与系统偏好主题至 html.dark，并监听 looseleaf-theme 插件皮肤开关
useThemeStore()

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const onboardingStore = useOnboardingStore()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()

const canEnter = computed(
  () =>
    authStore.checked.value &&
    (!authStore.authEnabled.value || authStore.authenticated.value),
)

const needsLogin = computed(
  () => authStore.authEnabled.value && !authStore.authenticated.value,
)

const isFullscreenRoute = computed(
  () => route.meta.fullscreen === true || route.path === '/onboarding',
)

const pendingOnboardingRedirect = computed(
  () =>
    onboardingStore.loaded.value &&
    !onboardingStore.completed.value &&
    route.path !== '/onboarding',
)

function hydrateAll() {
  void pluginStore.hydratePlugins()
  void opsStore.refreshAll()
  opsStore.startPolling(10_000)
}

async function ensureOnboardingChecked() {
  const status = await onboardingStore.fetchStatus()
  if (!canEnter.value) return
  const revisitRaw = route.query.revisit
  const isRevisit = (Array.isArray(revisitRaw) ? revisitRaw[0] : revisitRaw) === '1'
  if (!status.completed && route.path !== '/onboarding') {
    await router.replace('/onboarding')
  } else if (status.completed && route.path === '/onboarding' && !isRevisit) {
    await router.replace('/')
  }
}

watch(
  canEnter,
  (ready) => {
    if (ready) {
      hydrateAll()
      void ensureOnboardingChecked()
    } else {
      opsStore.stopPolling()
      onboardingStore.resetOnLogout()
    }
  },
  { immediate: true },
)

onMounted(() => {
  setUnauthorizedHandler(() => {
    authStore.markUnauthorized()
  })
  void authStore.checkStatus()
})

onBeforeUnmount(() => {
  setUnauthorizedHandler(null)
  opsStore.stopPolling()
})
</script>

<template>
  <!-- 启动鉴权检查中的克制居中态，避免未登录闪烁或误发 API 请求 -->
  <main
    v-if="!authStore.checked.value"
    class="flex min-h-dvh items-center justify-center bg-background text-muted-foreground"
  >
    <div class="flex items-center gap-2 text-xs">
      <Loader2 class="h-3.5 w-3.5 animate-spin" />
      <span>正在检查会话状态…</span>
    </div>
  </main>

  <LoginGate v-else-if="needsLogin" />

  <main
    v-else-if="!onboardingStore.loaded.value || pendingOnboardingRedirect"
    class="flex min-h-dvh items-center justify-center bg-background text-muted-foreground"
  >
    <div class="flex items-center gap-2 text-xs">
      <Loader2 class="h-3.5 w-3.5 animate-spin" />
      <span>{{ pendingOnboardingRedirect ? '正在进入初始化引导…' : '正在加载初始化状态…' }}</span>
    </div>
  </main>

  <RouterView v-else-if="isFullscreenRoute" />

  <AppShell v-else>
    <RouterView />
  </AppShell>
</template>
