import { ref } from 'vue'
import { ApiError, ohpApi } from '@/lib/api'
import { registerUnauthorizedHandler } from '@/lib/http'
import { useOpsStore } from './ops'

const checked = ref<boolean>(false)
const authEnabled = ref<boolean>(false)
const authenticated = ref<boolean>(false)
const expiresAt = ref<string | null>(null)
const loading = ref<boolean>(false)
const error = ref<string | null>(null)

async function checkStatus(): Promise<boolean> {
  if (import.meta.env.VITE_DEMO_MODE === 'true') {
    authEnabled.value = false
    authenticated.value = true
    expiresAt.value = null
    error.value = null
    checked.value = true
    loading.value = false
    return true
  }
  loading.value = true
  try {
    const res = await ohpApi.getAuthStatus()
    authEnabled.value = res.authEnabled
    authenticated.value = res.authenticated
    expiresAt.value = res.expiresAt ?? null
    error.value = null
    return !res.authEnabled || res.authenticated
  } catch (err) {
    // 若控制面暂不可达，仍允许进入壳体展示标准离线/错误提示，不误锁死
    authEnabled.value = false
    authenticated.value = false
    error.value = err instanceof Error ? err.message : '无法检查控制面鉴权状态'
    return true
  } finally {
    checked.value = true
    loading.value = false
  }
}

async function login(key: string): Promise<boolean> {
  const cleanKey = key.trim()
  if (!cleanKey) {
    error.value = '请输入管理密钥'
    return false
  }
  loading.value = true
  error.value = null
  try {
    const res = await ohpApi.loginWithKey(cleanKey)
    if (res.ok && res.authenticated) {
      authenticated.value = true
      expiresAt.value = res.expiresAt ?? null
      error.value = null
      return true
    }
    error.value = res.message || '密钥错误，请核对主控 OHP_ADMIN_KEY'
    return false
  } catch (err) {
    if (err instanceof ApiError) {
      if (err.status === 429) {
        error.value = err.message || '尝试过于频繁，请稍后再试'
      } else if (err.status === 401) {
        error.value = '密钥错误，请核对主控 OHP_ADMIN_KEY'
      } else {
        error.value = err.message || '登录验证失败'
      }
    } else {
      error.value = err instanceof Error ? err.message : '登录请求失败'
    }
    return false
  } finally {
    loading.value = false
  }
}

async function logout(): Promise<void> {
  const opsStore = useOpsStore()
  opsStore.stopPolling()
  try {
    await ohpApi.logout()
  } catch {
    // 即使网络抖动也立即退回登录门禁
  } finally {
    authenticated.value = false
    expiresAt.value = null
    error.value = null
  }
}

function markUnauthorized(): void {
  const opsStore = useOpsStore()
  opsStore.stopPolling()
  authEnabled.value = true
  if (authenticated.value) {
    error.value = '登录会话已失效，请重新输入管理密钥'
  }
  authenticated.value = false
  expiresAt.value = null
}

function clearError(): void {
  error.value = null
}

registerUnauthorizedHandler(markUnauthorized)

export function useAuthStore() {
  return {
    checked,
    authEnabled,
    authenticated,
    expiresAt,
    loading,
    error,
    checkStatus,
    login,
    logout,
    markUnauthorized,
    clearError,
  }
}
