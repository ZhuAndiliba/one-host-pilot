<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  AlertTriangle,
  Clock,
  PowerOff,
  RefreshCw,
  Save,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Terminal,
} from 'lucide-vue-next'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import {
  computeRemainingSeconds,
  formatRemainingCountdown,
  useClaudeStore,
  useSecondTicker,
} from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import {
  CLAUDE_PERMISSION_TIERS,
  type ClaudeHostPolicyDTO,
  type ClaudePermissionTier,
} from '@/types/claude'

const props = defineProps<{
  hostId: string
  hostName?: string
}>()

const claudeStore = useClaudeStore()
const opsStore = useOpsStore()

const TTL_OPTIONS = [15, 30, 60] as const

const loading = ref(false)
const savingPolicy = ref(false)
const togglingDebug = ref(false)
const errorText = ref<string | null>(null)

const policy = ref<ClaudeHostPolicyDTO | null>(null)
const formTier = ref<ClaudePermissionTier>('read_only')
const formHostNote = ref('')
const selectedTtl = ref<number>(30)

// Live 1-second countdown ticker for Plan 2 temporary debug shell (shared singleton timer)
const nowMs = useSecondTicker()
let expiredReloadFired = false

const globalKillSwitchOn = computed(() => Boolean(claudeStore.config.value?.globalWriteKillSwitch))

const isHostDisconnected = computed(() => {
  const status = policy.value?.hostStatus
  if (status === 'disconnected') return true
  const srv = opsStore.serverById(props.hostId)
  return srv?.probeStatus === 'disconnected'
})

const isFullAccess = computed<boolean>(() => policy.value?.permissionTier === 'full_access')

const remainingSec = computed<number>(() => {
  const p = policy.value
  if (!p || !p.debugShellActive || p.permissionTier === 'full_access') return 0
  return computeRemainingSeconds(p.debugShellExpiresAt, p.debugShellRemainingSec, nowMs.value)
})

const isDebugShellLive = computed<boolean>(
  () => !isFullAccess.value && Boolean(policy.value?.debugShellActive) && remainingSec.value > 0,
)

const formattedCountdown = computed<string>(() => formatRemainingCountdown(remainingSec.value))

const currentTierMeta = computed(
  () =>
    CLAUDE_PERMISSION_TIERS.find((t) => t.value === (policy.value?.permissionTier ?? 'read_only')) ??
    CLAUDE_PERMISSION_TIERS[1]!,
)

const hasUnsavedChanges = computed(() => {
  if (!policy.value) return false
  return formTier.value !== policy.value.permissionTier || formHostNote.value !== policy.value.hostNote
})

const canEnableDebugShell = computed(() => {
  if (togglingDebug.value || loading.value) return false
  if (globalKillSwitchOn.value) return false
  if (isHostDisconnected.value) return false
  if ((policy.value?.permissionTier ?? formTier.value) === 'disabled') return false
  return true
})

function syncFromDto(dto: ClaudeHostPolicyDTO) {
  policy.value = dto
  formTier.value = dto.permissionTier
  formHostNote.value = dto.hostNote
  expiredReloadFired = false
}

async function fetchPolicy(silent = false) {
  if (!props.hostId) return
  if (!silent) loading.value = true
  errorText.value = null
  try {
    if (!claudeStore.config.value) {
      void claudeStore.loadConfig(true)
    }
    const dto = await claudeStore.loadHostPolicy(props.hostId)
    syncFromDto(dto)
  } catch (err) {
    errorText.value = err instanceof Error ? err.message : '加载主机 AI 权限策略失败'
  } finally {
    if (!silent) loading.value = false
  }
}

async function handleSavePolicy() {
  if (!props.hostId || savingPolicy.value) return
  savingPolicy.value = true
  errorText.value = null
  try {
    const dto = await claudeStore.saveHostPolicy(props.hostId, {
      permissionTier: formTier.value,
      hostNote: formHostNote.value.trim(),
    })
    syncFromDto(dto)
    const tierLabel =
      CLAUDE_PERMISSION_TIERS.find((t) => t.value === dto.permissionTier)?.label ?? dto.permissionTier
    opsStore.setFeedback(
      'success',
      `已更新主机 ${props.hostName || props.hostId} 的 Claude AI 权限为「${tierLabel}」。`,
    )
    void opsStore.refreshAuditLogs()
  } catch (err) {
    const msg = err instanceof Error ? err.message : '保存主机 AI 策略失败'
    errorText.value = msg
    opsStore.setFeedback('error', msg)
  } finally {
    savingPolicy.value = false
  }
}

async function handleEnableDebugShell() {
  if (!props.hostId || !canEnableDebugShell.value) return
  togglingDebug.value = true
  errorText.value = null
  try {
    const dto = await claudeStore.toggleHostDebugShell(props.hostId, true, selectedTtl.value)
    syncFromDto(dto)
    nowMs.value = Date.now()
    opsStore.setFeedback(
      'warn',
      `已为主机 ${props.hostName || props.hostId} 开启 ${selectedTtl.value} 分钟临时调试通道（方案 2），所有命令均受内核安全护栏约束并记录审计。`,
    )
    void opsStore.refreshAuditLogs()
  } catch (err) {
    const msg = err instanceof Error ? err.message : '开启临时调试通道失败'
    errorText.value = msg
    opsStore.setFeedback('error', msg)
  } finally {
    togglingDebug.value = false
  }
}

async function handleDisableDebugShell() {
  if (!props.hostId || togglingDebug.value) return
  togglingDebug.value = true
  errorText.value = null
  try {
    const dto = await claudeStore.toggleHostDebugShell(props.hostId, false)
    syncFromDto(dto)
    opsStore.setFeedback(
      'success',
      `已立即关闭主机 ${props.hostName || props.hostId} 的临时自由调试通道。`,
    )
    void opsStore.refreshAuditLogs()
  } catch (err) {
    const msg = err instanceof Error ? err.message : '关闭临时调试通道失败'
    errorText.value = msg
    opsStore.setFeedback('error', msg)
  } finally {
    togglingDebug.value = false
  }
}

watch(
  () => props.hostId,
  () => {
    void fetchPolicy(false)
  },
  { immediate: true },
)

watch(remainingSec, (sec, prev) => {
  if (prev > 0 && sec === 0 && policy.value?.debugShellActive && !expiredReloadFired) {
    expiredReloadFired = true
    void fetchPolicy(true)
  }
})
</script>

<template>
  <InkCard
    :seed="`host-settings-claude-${hostId}`"
    :status="isDebugShellLive ? 'warn' : 'none'"
    status-position="left"
    density="crisp"
    padding="sm"
  >
    <template #header>
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-1.5">
          <Sparkles class="h-4 w-4 text-[var(--ll-marker)]" />
          <h2 class="font-hand text-[14.5px] font-semibold text-ink">Claude AI 运维权限</h2>
          <InkBadge
            :status="currentTierMeta.badgeStatus"
            :label="currentTierMeta.label"
            size="xs"
          />
          <span
            v-if="isFullAccess"
            class="inline-flex items-center gap-1 rounded-md border border-[var(--ds-purple-400)] bg-[var(--ds-purple-100)] px-1.5 py-0.5 text-[10.5px] font-medium text-[var(--ds-purple-900)]"
          >
            <Terminal class="h-3 w-3" />
            <span>方案 2 常开</span>
          </span>
          <Badge
            v-else-if="isDebugShellLive"
            variant="warn"
            size="xs"
            mono
          >
            <Clock class="h-3 w-3" />
            <span>临时调试 {{ formattedCountdown }}</span>
          </Badge>
        </div>

        <Button
          variant="ghost"
          size="xs"
          :disabled="loading"
          title="刷新主机 AI 策略"
          @click="fetchPolicy(false)"
        >
          <RefreshCw class="h-3 w-3" :class="loading ? 'animate-spin' : ''" />
          <span>刷新</span>
        </Button>
      </div>
    </template>

    <div class="space-y-3.5 text-xs">
      <!-- Global kill switch or disconnected alerts -->
      <div
        v-if="globalKillSwitchOn"
        class="flex items-start gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-2.5 py-2 text-[11.5px] text-status-danger"
      >
        <ShieldAlert class="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <span>
          当前已开启<strong>全局 AI 写权限急停开关</strong>：所有主机的写入工具与方案 2 调试通道均被强制拦截。可在「插件与设置 → Claude AI 运维中枢」解除。
        </span>
      </div>

      <div
        v-else-if="isHostDisconnected"
        class="flex items-start gap-2 rounded-md border border-dashed border-[var(--ll-warn-border)] bg-status-warn-bg px-2.5 py-2 text-[11.5px] text-status-warn"
      >
        <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <span>
          当前主机探针处于断联状态（硬红线规则）：AI 写操作与临时调试命令将被自动拦截。
        </span>
      </div>

      <div v-if="loading && !policy" class="py-2 text-ink-muted">正在加载主机 AI 权限策略…</div>

      <template v-else>
        <!-- 4-Tier Permission Radio Grid -->
        <div class="space-y-1.5">
          <div class="flex items-center justify-between gap-2">
            <span class="text-[11.5px] font-medium text-ink">AI 工具与调试权限分级</span>
            <span class="text-[11px] text-ink-muted">所有操作均受硬安全护栏 + 审计日志保护</span>
          </div>

          <div class="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-4">
            <button
              v-for="tier in CLAUDE_PERMISSION_TIERS"
              :key="tier.value"
              type="button"
              :aria-pressed="formTier === tier.value"
              class="flex cursor-pointer flex-col gap-1 rounded-md border p-2.5 text-left transition-all"
              :class="
                formTier === tier.value
                  ? tier.value === 'full_access'
                    ? 'border-[var(--ds-purple-700)] bg-[var(--ds-purple-100)] ring-1 ring-[var(--ds-purple-400)]'
                    : 'border-foreground bg-[var(--ds-gray-100)] ring-1 ring-foreground/15'
                  : 'border-border bg-card hover:border-[var(--ds-gray-alpha-600)] hover:bg-muted/40'
              "
              @click="formTier = tier.value"
            >
              <div class="flex items-center justify-between gap-1.5">
                <span class="text-xs font-semibold text-ink">{{ tier.label }}</span>
                <span
                  class="inline-block h-2 w-2 shrink-0 rounded-full"
                  :class="
                    formTier === tier.value
                      ? tier.value === 'full_access'
                        ? 'bg-[var(--ds-purple-700)]'
                        : 'bg-foreground'
                      : 'bg-border'
                  "
                />
              </div>
              <p class="text-[11px] leading-snug text-ink-muted">{{ tier.desc }}</p>
            </button>
          </div>
        </div>

        <!-- Per-host AI Context Note -->
        <div class="space-y-1">
          <label class="flex items-center justify-between gap-2">
            <span class="text-[11.5px] font-medium text-ink">主机专属 AI 运维备注（自动注入该主机排查上下文）</span>
            <span class="text-[10.5px] text-ink-faint">可选</span>
          </label>
          <textarea
            v-model="formHostNote"
            rows="2"
            placeholder="例如：承载生产主库与网关，严禁随意重启数据库容器；Nginx 变更后需确认 /health 返回 200。"
            class="w-full resize-y rounded-[6px] border border-border bg-card px-2.5 py-1.5 text-xs leading-relaxed text-foreground placeholder:text-muted-foreground focus:border-[var(--ds-gray-alpha-600)] focus:shadow-[0_0_0_3px_var(--ds-gray-alpha-200)] focus:outline-none"
          />
        </div>

        <div class="flex flex-wrap items-center justify-between gap-2">
          <p v-if="errorText" class="text-xs text-status-danger">{{ errorText }}</p>
          <span v-else class="inline-flex items-center gap-1 text-[11px] text-ink-muted">
            <ShieldCheck class="h-3.5 w-3.5 text-status-ok" />
            <span>严禁触碰 sshd、ohp-* 核心服务及 /etc/ohp/ 密钥目录</span>
          </span>

          <Button
            type="button"
            size="xs"
            :disabled="savingPolicy || !hasUnsavedChanges"
            @click="handleSavePolicy"
          >
            <RefreshCw v-if="savingPolicy" class="h-3 w-3 animate-spin" />
            <Save v-else class="h-3 w-3" />
            <span>{{ savingPolicy ? '保存中…' : '保存权限与备注' }}</span>
          </Button>
        </div>

        <!-- Plan 2: Temporary Debug Shell Channel (or Permanent under full_access) -->
        <div
          class="rounded-lg border p-3"
          :class="
            isFullAccess
              ? 'border-[var(--ds-purple-400)] bg-[var(--ds-purple-100)]'
              : isDebugShellLive
                ? 'border-[var(--ll-warn-border)] bg-status-warn-bg/55'
                : 'border-dashed border-border bg-muted/30'
          "
        >
          <div class="flex flex-col gap-2.5 sm:flex-row sm:items-center sm:justify-between">
            <div class="min-w-0 space-y-1">
              <div class="flex flex-wrap items-center gap-1.5">
                <Terminal
                  class="h-3.5 w-3.5 shrink-0"
                  :class="isFullAccess ? 'text-[var(--ds-purple-900)]' : 'text-status-warn'"
                />
                <span class="text-xs font-semibold text-ink">
                  方案 2 · 自由调试命令通道（SSH Debug Shell）
                </span>
                <span
                  v-if="isFullAccess"
                  class="inline-flex items-center gap-1 rounded-md border border-[var(--ds-purple-400)] bg-[var(--ds-background-100)]/60 px-1.5 py-0.5 text-[10.5px] font-medium text-[var(--ds-purple-900)]"
                >
                  方案 2 已随全授权常开（受急停约束）
                </span>
                <Badge v-else-if="isDebugShellLive" variant="warn" size="xs" mono>
                  已开启 · 剩余 {{ formattedCountdown }}
                </Badge>
                <Badge v-else variant="muted" size="xs">已关闭</Badge>
              </div>
              <p class="text-[11px] leading-relaxed text-ink-muted">
                <template v-if="isFullAccess">
                  当前主机处于「全授权」等级：无需手动倒计时即可直接执行受控 SSH 调试命令，但仍强制受全局 AI 写权限急停、断联拦截、破坏性命令黑名单与完整审计约束。
                </template>
                <template v-else>
                  遇到复杂疑难问题时，可按需临时放行受控单条 SSH 调试命令（自动限时过期、强制拦截破坏性命令、实时直播到悬浮终端并写入完整审计）。
                </template>
              </p>
            </div>

            <!-- Permanent under full_access: no TTL timer needed -->
            <div v-if="isFullAccess" class="flex shrink-0 items-center">
              <span class="text-[11px] font-medium text-[var(--ds-purple-900)]">
                无需倒计时开关
              </span>
            </div>

            <!-- Active state: countdown + one-click kill switch -->
            <div v-else-if="isDebugShellLive" class="flex shrink-0 items-center gap-2">
              <Button
                type="button"
                variant="destructive"
                size="xs"
                :disabled="togglingDebug"
                @click="handleDisableDebugShell"
              >
                <RefreshCw v-if="togglingDebug" class="h-3 w-3 animate-spin" />
                <PowerOff v-else class="h-3 w-3" />
                <span>一键立即关闸</span>
              </Button>
            </div>

            <!-- Inactive state: TTL selector + enable button -->
            <div v-else class="flex shrink-0 flex-wrap items-center gap-1.5">
              <div
                role="group"
                aria-label="选择临时调试有效时长"
                class="inline-flex items-center rounded-md border border-border bg-card p-0.5"
              >
                <button
                  v-for="mins in TTL_OPTIONS"
                  :key="mins"
                  type="button"
                  class="cursor-pointer rounded px-2 py-0.5 font-mono-num text-[11px] font-medium transition-colors"
                  :class="
                    selectedTtl === mins
                      ? 'bg-primary text-primary-foreground'
                      : 'text-ink-muted hover:text-ink'
                  "
                  @click="selectedTtl = mins"
                >
                  {{ mins }}分钟
                </button>
              </div>

              <Button
                type="button"
                variant="outline"
                size="xs"
                :disabled="!canEnableDebugShell"
                :title="
                  formTier === 'disabled'
                    ? '请先将主机权限从「禁止接入」调整为只读或更高等级'
                    : globalKillSwitchOn
                      ? '全局 AI 写权限急停开关已启用'
                      : undefined
                "
                @click="handleEnableDebugShell"
              >
                <RefreshCw v-if="togglingDebug" class="h-3 w-3 animate-spin" />
                <Terminal v-else class="h-3 w-3" />
                <span>开启临时调试</span>
              </Button>
            </div>
          </div>
        </div>
      </template>
    </div>
  </InkCard>
</template>
