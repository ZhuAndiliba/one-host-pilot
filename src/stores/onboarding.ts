import { computed, ref } from 'vue'
import { ohpApi } from '@/lib/api'
import type {
  CompleteOnboardingRequest,
  OnboardingStatusResponse,
  UpdateOnboardingConfigRequest,
} from '@/types/onboarding'

const IS_DEMO_MODE = import.meta.env.VITE_DEMO_MODE === 'true'

function makeDemoStatus(): OnboardingStatusResponse {
  const now = new Date().toISOString()
  return {
    completed: true,
    completedAt: now,
    currentStep: 4,
    probeServerUrl: 'http://203.0.113.10:19114',
    envProbeServerUrl: 'http://203.0.113.10:19114',
    probeServerUrlIsPlaceholder: false,
    adminKeySource: 'none',
    adminKeyUpdatedAt: null,
    skippedSteps: [],
    hostCount: 3,
    onlineHostCount: 3,
    masterSshPubkey: '',
    checks: {
      database: true,
      masterSshKey: true,
      claudeRunner: true,
    },
    updatedAt: now,
  }
}

function makeFailOpenStatus(): OnboardingStatusResponse {
  return {
    completed: true,
    completedAt: null,
    currentStep: 4,
    probeServerUrl: '',
    envProbeServerUrl: '',
    probeServerUrlIsPlaceholder: true,
    adminKeySource: 'env',
    adminKeyUpdatedAt: null,
    skippedSteps: [],
    hostCount: 0,
    onlineHostCount: 0,
    masterSshPubkey: '',
    checks: {
      database: false,
      masterSshKey: false,
      claudeRunner: false,
    },
    updatedAt: '',
  }
}

const loaded = ref<boolean>(IS_DEMO_MODE)
const loading = ref<boolean>(false)
const saving = ref<boolean>(false)
const error = ref<string | null>(null)
const status = ref<OnboardingStatusResponse | null>(IS_DEMO_MODE ? makeDemoStatus() : null)

let inFlightFetch: Promise<OnboardingStatusResponse> | null = null

const completed = computed<boolean>(() => {
  if (IS_DEMO_MODE) return true
  return status.value ? status.value.completed : true
})

const currentStep = computed<number>(() => status.value?.currentStep ?? 1)

async function fetchStatus(force = false): Promise<OnboardingStatusResponse> {
  if (IS_DEMO_MODE) {
    if (!status.value) {
      status.value = makeDemoStatus()
    }
    loaded.value = true
    loading.value = false
    error.value = null
    return status.value
  }

  if (loaded.value && !force && status.value) {
    return status.value
  }
  if (inFlightFetch && !force) {
    return inFlightFetch
  }

  loading.value = true
  const task = (async () => {
    try {
      const res = await ohpApi.getOnboardingStatus()
      status.value = res
      error.value = null
      return res
    } catch (err) {
      error.value = err instanceof Error ? err.message : '无法加载初始化引导状态'
      // 控制端离线或旧版本后端未支持时 fail-open，避免阻断离线故障页展示
      if (!status.value) {
        status.value = makeFailOpenStatus()
      }
      return status.value
    } finally {
      loaded.value = true
      loading.value = false
      inFlightFetch = null
    }
  })()

  inFlightFetch = task
  return task
}

async function updateConfig(
  payload: UpdateOnboardingConfigRequest,
): Promise<OnboardingStatusResponse> {
  if (IS_DEMO_MODE) {
    const next: OnboardingStatusResponse = {
      ...(status.value ?? makeDemoStatus()),
      ...(payload.probeServerUrl !== undefined
        ? {
            probeServerUrl: payload.probeServerUrl,
            probeServerUrlIsPlaceholder: false,
          }
        : {}),
      ...(payload.currentStep !== undefined ? { currentStep: payload.currentStep } : {}),
      ...(payload.skippedSteps !== undefined ? { skippedSteps: [...payload.skippedSteps] } : {}),
      updatedAt: new Date().toISOString(),
    }
    status.value = next
    return next
  }

  saving.value = true
  error.value = null
  try {
    const res = await ohpApi.updateOnboardingConfig(payload)
    status.value = res
    loaded.value = true
    return res
  } catch (err) {
    error.value = err instanceof Error ? err.message : '保存初始化配置失败'
    throw err
  } finally {
    saving.value = false
  }
}

async function complete(
  payload?: CompleteOnboardingRequest,
): Promise<OnboardingStatusResponse> {
  if (IS_DEMO_MODE) {
    const next = makeDemoStatus()
    status.value = next
    loaded.value = true
    return next
  }

  saving.value = true
  error.value = null
  try {
    const res = await ohpApi.completeOnboarding(payload)
    status.value = res
    loaded.value = true
    return res
  } catch (err) {
    error.value = err instanceof Error ? err.message : '完成初始化失败'
    throw err
  } finally {
    saving.value = false
  }
}

async function reopen(): Promise<OnboardingStatusResponse> {
  if (IS_DEMO_MODE) {
    const next = makeDemoStatus()
    status.value = next
    return next
  }

  saving.value = true
  error.value = null
  try {
    const res = await ohpApi.reopenOnboarding()
    status.value = res
    loaded.value = true
    return res
  } catch (err) {
    error.value = err instanceof Error ? err.message : '重新开启初始化引导失败'
    throw err
  } finally {
    saving.value = false
  }
}

function resetOnLogout(): void {
  if (IS_DEMO_MODE) return
  inFlightFetch = null
  loaded.value = false
  loading.value = false
  saving.value = false
  error.value = null
  status.value = null
}

export function useOnboardingStore() {
  return {
    loaded,
    loading,
    saving,
    error,
    status,
    completed,
    currentStep,
    fetchStatus,
    updateConfig,
    complete,
    reopen,
    resetOnLogout,
  }
}
