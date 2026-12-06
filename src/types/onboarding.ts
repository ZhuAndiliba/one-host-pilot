/**
 * OH Pilot 首次初始化引导（First-Run Onboarding）DTO 定义
 * 与后端 /api/v1/onboarding/* 契约严格对齐。
 */

export type OnboardingAdminKeySource = 'db' | 'env' | 'none'

export interface OnboardingChecks {
  database: boolean
  masterSshKey: boolean
  claudeRunner: boolean
}

export interface OnboardingStatusResponse {
  completed: boolean
  completedAt: string | null
  currentStep: number
  probeServerUrl: string
  envProbeServerUrl: string
  probeServerUrlIsPlaceholder: boolean
  adminKeySource: OnboardingAdminKeySource
  adminKeyUpdatedAt: string | null
  skippedSteps: string[]
  hostCount: number
  onlineHostCount: number
  masterSshPubkey: string
  checks: OnboardingChecks
  updatedAt: string
}

export interface UpdateOnboardingConfigRequest {
  probeServerUrl?: string
  currentStep?: number
  skippedSteps?: string[]
  newAdminKey?: string
  currentAdminKey?: string
}

export interface CompleteOnboardingRequest {
  probeServerUrl?: string
  skippedSteps?: string[]
}
