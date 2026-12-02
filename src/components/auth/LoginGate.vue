<script setup lang="ts">
import { nextTick, onMounted, ref } from 'vue'
import { AlertTriangle, Eye, EyeOff, KeyRound, Loader2, Lock } from 'lucide-vue-next'
import { useAuthStore } from '@/stores/auth'
import { Button } from '@/components/ui'

const authStore = useAuthStore()

const adminKey = ref('')
const showKey = ref(false)
const inputEl = ref<HTMLInputElement | null>(null)

onMounted(async () => {
  await nextTick()
  inputEl.value?.focus()
})

async function handleSubmit() {
  if (authStore.loading.value) return
  const ok = await authStore.login(adminKey.value)
  if (ok) {
    adminKey.value = ''
  } else {
    await nextTick()
    inputEl.value?.select()
  }
}
</script>

<template>
  <main class="flex min-h-dvh items-center justify-center bg-background px-4 py-8 text-foreground">
    <div class="w-full max-w-sm rounded-lg border border-border bg-card p-6 shadow-xs">
      <!-- Brand header -->
      <div class="mb-5 flex items-center gap-2.5">
        <span
          class="font-mono-num flex h-8 w-8 shrink-0 items-center justify-center rounded-md bg-primary text-xs font-semibold tracking-tight text-primary-foreground shadow-xs"
        >
          OH
        </span>
        <div class="min-w-0 leading-tight">
          <h1 class="text-base font-semibold tracking-tight text-foreground">OH Pilot</h1>
          <p class="mt-0.5 text-xs text-muted-foreground">请输入主控管理密钥以继续</p>
        </div>
      </div>

      <form class="space-y-4" @submit.prevent="handleSubmit">
        <div class="space-y-1.5">
          <label for="ohp-admin-key" class="block text-xs font-medium text-foreground">
            管理密钥
          </label>
          <div class="relative">
            <KeyRound
              class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground"
              aria-hidden="true"
            />
            <input
              id="ohp-admin-key"
              ref="inputEl"
              v-model="adminKey"
              :type="showKey ? 'text' : 'password'"
              autocomplete="current-password"
              spellcheck="false"
              placeholder="输入 OHP_ADMIN_KEY…"
              class="font-mono-num flex h-9 w-full rounded-md border border-border bg-background pl-8 pr-9 text-xs text-foreground placeholder:text-muted-foreground focus:border-ring focus:outline-none focus:ring-2 focus:ring-ring/20"
              @input="authStore.clearError()"
            />
            <button
              type="button"
              class="absolute right-2 top-1/2 inline-flex h-6 w-6 -translate-y-1/2 cursor-pointer items-center justify-center rounded text-muted-foreground transition-colors hover:text-foreground"
              :title="showKey ? '隐藏密钥' : '显示密钥'"
              :aria-label="showKey ? '隐藏密钥' : '显示密钥'"
              @click="showKey = !showKey"
            >
              <EyeOff v-if="showKey" class="h-3.5 w-3.5" />
              <Eye v-else class="h-3.5 w-3.5" />
            </button>
          </div>
        </div>

        <div
          v-if="authStore.error.value"
          role="alert"
          class="flex items-start gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-2.5 py-2 text-xs text-status-danger"
        >
          <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <span>{{ authStore.error.value }}</span>
        </div>

        <Button
          type="submit"
          variant="default"
          size="default"
          class="w-full"
          :disabled="authStore.loading.value"
        >
          <Loader2 v-if="authStore.loading.value" class="h-3.5 w-3.5 animate-spin" />
          <Lock v-else class="h-3.5 w-3.5" />
          <span>{{ authStore.loading.value ? '正在验证…' : '验证并进入面板' }}</span>
        </Button>
      </form>

      <p class="mt-5 border-t border-border/70 pt-3 font-mono-num text-[11px] leading-relaxed text-muted-foreground">
        单一管理密钥保存在主控 /etc/ohp/ohpd.env（OHP_ADMIN_KEY）
      </p>
    </div>
  </main>
</template>
