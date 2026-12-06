import { computed, ref } from 'vue'
import { ohpApi } from '@/lib/api'
import { useOpsStore } from './ops'
import type {
  OutdatedProbeHostDTO,
  RemoteUpgradeProbeResponse,
  SystemUpdateCheckResponse,
} from '@/types/domain'

export type MasterUpgradePhase =
  | 'idle'
  | 'pulling'
  | 'restarting'
  | 'done'
  | 'failed'

export type UpdateDialogMode = 'one-click' | 'manual'

const updateInfo = ref<SystemUpdateCheckResponse | null>(null)
const isChecking = ref(false)
const hasCheckedOnce = ref(false)
const checkRequestError = ref<string | null>(null)

// Master update dialog state
const masterDialogOpen = ref(false)
const masterDialogMode = ref<UpdateDialogMode>('one-click')
const masterUpgradePhase = ref<MasterUpgradePhase>('idle')
const masterUpgradeMessage = ref('')
const masterUpgradeOutput = ref('')
const masterUpgradeLogPath = ref('/tmp/ohp-self-upgrade.log')
const masterUpgradeManualCmd = ref('')
const masterUpgradeTargetVersion = ref('')
const masterPollSeconds = ref(0)

// Probe upgrade state
const probeDialogHost = ref<OutdatedProbeHostDTO | null>(null)
const probeDialogOpen = ref(false)
const probeDialogMode = ref<UpdateDialogMode>('one-click')
const upgradingProbeIds = ref<Record<string, boolean>>({})
const probeUpgradeResult = ref<RemoteUpgradeProbeResponse | null>(null)
const batchUpgradingProbes = ref(false)

let pollAbortToken = 0

const hasMasterUpdate = computed(() => Boolean(updateInfo.value?.hasUpdate))
const outdatedProbes = computed<OutdatedProbeHostDTO[]>(
  () => updateInfo.value?.outdatedProbeHosts ?? [],
)
const outdatedProbeCount = computed(() => outdatedProbes.value.length)
const hasAnyUpdate = computed(
  () => hasMasterUpdate.value || outdatedProbeCount.value > 0,
)
const currentVersion = computed(() => updateInfo.value?.currentVersion ?? '')
const latestVersion = computed(() => updateInfo.value?.latestVersion ?? '')
const isMasterUpgrading = computed(
  () => masterUpgradePhase.value === 'pulling' || masterUpgradePhase.value === 'restarting',
)

async function checkUpdates(forceRefresh = false): Promise<SystemUpdateCheckResponse | null> {
  if (isChecking.value) return updateInfo.value
  isChecking.value = true
  checkRequestError.value = null
  try {
    const res = await ohpApi.checkSystemUpdates(forceRefresh)
    updateInfo.value = res
    hasCheckedOnce.value = true
    return res
  } catch (err) {
    checkRequestError.value = err instanceof Error ? err.message : '检查更新失败'
    return updateInfo.value
  } finally {
    isChecking.value = false
  }
}

function openMasterUpdateDialog(preferredMode?: UpdateDialogMode) {
  if (!isMasterUpgrading.value) {
    masterUpgradePhase.value = 'idle'
    masterUpgradeMessage.value = ''
    masterUpgradeOutput.value = ''
    masterPollSeconds.value = 0
  }
  const canAuto = Boolean(updateInfo.value?.canSelfUpgrade)
  masterDialogMode.value = preferredMode ?? (canAuto ? 'one-click' : 'manual')
  masterUpgradeManualCmd.value = updateInfo.value?.manualCommand ?? ''
  masterDialogOpen.value = true
}

function closeMasterUpdateDialog() {
  if (isMasterUpgrading.value) return
  masterDialogOpen.value = false
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => window.setTimeout(resolve, ms))
}

function cleanVer(v?: string | null): string {
  return (v ?? '').trim().replace(/^v/i, '')
}

async function startMasterSelfUpgrade(): Promise<void> {
  if (isMasterUpgrading.value) return
  const ops = useOpsStore()
  const info = updateInfo.value
  const fromVersion = cleanVer(info?.currentVersion)
  const targetVer = cleanVer(info?.latestVersion)

  masterUpgradePhase.value = 'pulling'
  masterUpgradeMessage.value = '正在宿主机拉取新版 Docker 镜像（拉取期间当前面板正常运行，失败自动保留旧版）…'
  masterUpgradeOutput.value = ''
  masterUpgradeTargetVersion.value = targetVer
  masterUpgradeManualCmd.value = info?.manualCommand ?? ''
  masterPollSeconds.value = 0

  try {
    const res = await ohpApi.triggerSystemSelfUpgrade({
      targetTag: targetVer || undefined,
      actor: 'admin',
      viaConfirmation: true,
    })
    if (res.auditLog) {
      ops.upsertAuditLogLocal(res.auditLog)
    }
    if (res.logPath) masterUpgradeLogPath.value = res.logPath
    if (res.manualCommand) masterUpgradeManualCmd.value = res.manualCommand
    if (res.output) masterUpgradeOutput.value = res.output

    if (!res.ok) {
      masterUpgradePhase.value = 'failed'
      masterUpgradeMessage.value = res.message || '一键更新失败（旧版容器未中断）。'
      ops.setFeedback('error', masterUpgradeMessage.value)
      return
    }

    masterUpgradePhase.value = 'restarting'
    masterUpgradeMessage.value =
      res.message || '镜像已拉取完成，宿主机正在后台重建容器，等待新版本上线…'

    const token = ++pollAbortToken
    const maxWaitSec = 90
    const startedAt = Date.now()
    const isDemo = import.meta.env.VITE_DEMO_MODE === 'true'

    while (token === pollAbortToken) {
      await sleep(isDemo ? 900 : 2000)
      if (token !== pollAbortToken) return
      const elapsedSec = Math.round((Date.now() - startedAt) / 1000)
      masterPollSeconds.value = elapsedSec

      try {
        const health = await ohpApi.getHealth()
        const liveVer = cleanVer(health.version)
        const healthy =
          health.status === 'ok' &&
          (health.dbStatus === 'ok' || health.dbStatus === 'demo-memory')
        const versionAdvanced =
          healthy &&
          ((targetVer !== '' && liveVer === targetVer) ||
            (targetVer === '' && liveVer !== '' && liveVer !== fromVersion) ||
            (elapsedSec >= 8 && liveVer !== '' && fromVersion === targetVer))

        if (versionAdvanced) {
          masterUpgradePhase.value = 'done'
          masterUpgradeMessage.value = `主控已成功更新并运行于 v${liveVer}！`
          ops.setFeedback('success', `主控已成功升级至 v${liveVer}`)
          await checkUpdates(true)
          if (!isDemo && typeof window !== 'undefined') {
            window.setTimeout(() => {
              window.location.reload()
            }, 1500)
          }
          return
        }

        // If the detached script rolled back to the old version after failing health checks,
        // keep polling until timeout or detect steady old version after 45s.
        if (elapsedSec >= 45 && healthy && fromVersion && liveVer === fromVersion && targetVer && targetVer !== fromVersion) {
          masterUpgradePhase.value = 'failed'
          masterUpgradeMessage.value = `控制面仍运行在旧版本 v${liveVer}（可能因新版启动异常已自动回滚），请查看宿主机日志 ${masterUpgradeLogPath.value}。`
          ops.setFeedback('error', '主控更新未生效，已恢复或保留旧版')
          return
        }
      } catch {
        // Expected 502 / network hiccup while ohp-api / ohp-web containers recreate.
      }

      if (elapsedSec >= maxWaitSec) {
        masterUpgradePhase.value = 'failed'
        masterUpgradeMessage.value = `等待新版本上线超时（${maxWaitSec}s）。如新版启动失败，宿主机脚本会自动回滚至旧版；可登录宿主机查看 ${masterUpgradeLogPath.value} 或改用手动更新命令。`
        return
      }
    }
  } catch (err) {
    masterUpgradePhase.value = 'failed'
    masterUpgradeMessage.value =
      err instanceof Error ? err.message : '触发主控一键更新失败，旧版容器未受影响。'
    ops.setFeedback('error', masterUpgradeMessage.value)
  }
}

function openProbeUpgradeDialog(host: OutdatedProbeHostDTO, preferredMode?: UpdateDialogMode) {
  probeDialogHost.value = host
  probeUpgradeResult.value = null
  probeDialogMode.value = preferredMode ?? (host.sshConfigured ? 'one-click' : 'manual')
  probeDialogOpen.value = true
}

function closeProbeUpgradeDialog() {
  if (probeDialogHost.value && upgradingProbeIds.value[probeDialogHost.value.hostId]) return
  probeDialogOpen.value = false
}

function isProbeUpgrading(hostId: string): boolean {
  return Boolean(upgradingProbeIds.value[hostId])
}

async function runProbeUpgrade(hostId: string): Promise<RemoteUpgradeProbeResponse | null> {
  if (upgradingProbeIds.value[hostId]) return null
  const ops = useOpsStore()
  upgradingProbeIds.value = { ...upgradingProbeIds.value, [hostId]: true }
  probeUpgradeResult.value = null
  try {
    const res = await ohpApi.upgradeHostProbe(hostId, {
      actor: 'admin',
      viaConfirmation: true,
    })
    probeUpgradeResult.value = res
    if (res.auditLog) {
      ops.upsertAuditLogLocal(res.auditLog)
    }
    if (res.ok) {
      ops.setFeedback('success', res.message || `已触发 ${res.hostName} 探针升级`)
      await Promise.allSettled([ops.refreshAll(), checkUpdates(false)])
    } else {
      ops.setFeedback('error', res.message || '远程升级探针失败')
    }
    return res
  } catch (err) {
    const msg = err instanceof Error ? err.message : '远程升级探针失败'
    const fallback: RemoteUpgradeProbeResponse = {
      ok: false,
      hostId,
      hostName: probeDialogHost.value?.hostName ?? hostId,
      targetVersion: updateInfo.value?.embeddedProbeVersion ?? '',
      message: msg,
    }
    probeUpgradeResult.value = fallback
    ops.setFeedback('error', msg)
    return fallback
  } finally {
    const copy = { ...upgradingProbeIds.value }
    delete copy[hostId]
    upgradingProbeIds.value = copy
  }
}

async function upgradeAllEligibleProbes(): Promise<{ succeeded: number; failed: number }> {
  if (batchUpgradingProbes.value) return { succeeded: 0, failed: 0 }
  const ops = useOpsStore()
  const targets = outdatedProbes.value.filter((h) => h.sshConfigured)
  if (targets.length === 0) return { succeeded: 0, failed: 0 }

  batchUpgradingProbes.value = true
  let succeeded = 0
  let failed = 0
  try {
    for (const host of targets) {
      const res = await runProbeUpgrade(host.hostId)
      if (res?.ok) {
        succeeded += 1
      } else {
        failed += 1
      }
    }
    if (failed === 0) {
      ops.setFeedback('success', `已完成全部 ${succeeded} 台主机探针升级`)
    } else {
      ops.setFeedback('error', `探针批量升级完成：成功 ${succeeded} 台，失败 ${failed} 台`)
    }
    return { succeeded, failed }
  } finally {
    batchUpgradingProbes.value = false
  }
}

export function useUpdateStore() {
  return {
    updateInfo,
    isChecking,
    hasCheckedOnce,
    checkRequestError,
    hasMasterUpdate,
    outdatedProbes,
    outdatedProbeCount,
    hasAnyUpdate,
    currentVersion,
    latestVersion,
    masterDialogOpen,
    masterDialogMode,
    masterUpgradePhase,
    masterUpgradeMessage,
    masterUpgradeOutput,
    masterUpgradeLogPath,
    masterUpgradeManualCmd,
    masterUpgradeTargetVersion,
    masterPollSeconds,
    isMasterUpgrading,
    probeDialogHost,
    probeDialogOpen,
    probeDialogMode,
    probeUpgradeResult,
    batchUpgradingProbes,
    checkUpdates,
    openMasterUpdateDialog,
    closeMasterUpdateDialog,
    startMasterSelfUpgrade,
    openProbeUpgradeDialog,
    closeProbeUpgradeDialog,
    isProbeUpgrading,
    runProbeUpgrade,
    upgradeAllEligibleProbes,
  }
}
