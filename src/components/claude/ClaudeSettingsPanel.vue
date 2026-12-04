<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowUpRight,
  Brain,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Clock,
  CloudDownload,
  Cpu,
  KeyRound,
  PlugZap,
  Plus,
  PowerOff,
  RefreshCw,
  Save,
  Search,
  ShieldAlert,
  ShieldCheck,
  SlidersHorizontal,
  Sparkles,
  Terminal,
  X,
  XCircle,
  Zap,
} from 'lucide-vue-next'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Input, Switch } from '@/components/ui'
import ThinkingEffortSlider from '@/components/claude/ThinkingEffortSlider.vue'
import {
  computeRemainingSeconds,
  formatRemainingCountdown,
  useClaudeStore,
  useSecondTicker,
} from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import {
  CLAUDE_DEFAULTS,
  CLAUDE_PERMISSION_TIERS,
  type ClaudeAPIFormat,
  type ClaudeAuthHeaderMode,
  type ClaudeConfigDTO,
  type ClaudeHostPolicyDTO,
  type ClaudePermissionTier,
  type ClaudeRuntimeMode,
  type ClaudeThinkingEffort,
  type TestClaudeConfigResponse,
} from '@/types/claude'

const router = useRouter()
const claudeStore = useClaudeStore()
const opsStore = useOpsStore()

const PROMPT_TEMPLATES: ReadonlyArray<{ label: string; text: string }> = [
  {
    label: '保守巡检优先',
    text: '排查时优先只读收集日志、进程、端口与配置证据；任何写操作前必须先说明风险、影响范围与回滚路径，用简洁中文分点汇报。',
  },
  {
    label: 'Docker & Nginx 专家',
    text: '重点关注容器重启循环、OOM、磁盘 inode/空间水位以及 Nginx 上游 502/证书有效期；修改 Compose 或 systemd 前先检查语法和端口占用。',
  },
  {
    label: '简洁结论导向',
    text: '先给出一句话根因结论与严重级别，再按优先级列出已验证的证据和下一步操作建议，避免冗长客套。',
  },
]

const loading = ref(false)
const saving = ref(false)
const savingRuntimeMode = ref(false)
const testing = ref(false)
const togglingKillSwitch = computed(() => claudeStore.togglingKillSwitch.value)
const savingHostId = ref<string | null>(null)
const disablingDebugHostId = ref<string | null>(null)

const loadError = ref<string | null>(null)
const saveError = ref<string | null>(null)
const testResult = ref<TestClaudeConfigResponse | null>(null)
const testError = ref<string | null>(null)

// Form draft
const formRuntimeMode = ref<ClaudeRuntimeMode>(CLAUDE_DEFAULTS.runtimeMode)
const formApiFormat = ref<ClaudeAPIFormat>(CLAUDE_DEFAULTS.apiFormat)
const formBaseUrl = ref<string>(CLAUDE_DEFAULTS.baseUrl)
const formApiKey = ref('')
const formClearApiKey = ref(false)
const formAuthHeaderMode = ref<ClaudeAuthHeaderMode>('x-api-key')
const formCustomModels = ref<string[]>([])
const newCustomModelInput = ref('')
const formThinkingEffort = ref<ClaudeThinkingEffort>(CLAUDE_DEFAULTS.thinkingEffort)
const formShowThinking = ref(true)
const formMaxTokens = ref(String(CLAUDE_DEFAULTS.maxTokens))
const formMaxToolSteps = ref(String(CLAUDE_DEFAULTS.maxToolSteps))
const formTimeoutSec = ref(String(CLAUDE_DEFAULTS.timeoutSec))
const formCustomSystemPrompt = ref('')

// Collapsible sections & live model fetch filter
const showAdvanced = ref(false)
const showKernelPrompt = ref(false)
const modelSearchQuery = ref('')

// Shared live clock for active Plan 2 countdowns in table
const nowMs = useSecondTicker()

const config = computed(() => claudeStore.config.value)
const globalKillSwitch = computed(() => Boolean(claudeStore.config.value?.globalWriteKillSwitch))
const policies = computed(() => claudeStore.policies.value)
const fetchedModels = computed(() => claudeStore.fetchedModels.value)
const fetchingModels = computed(() => claudeStore.fetchingModels.value)
const fetchModelsError = computed(() => claudeStore.fetchModelsError.value)

const filteredFetchedModels = computed(() => {
  const q = modelSearchQuery.value.trim().toLowerCase()
  if (!q) return fetchedModels.value
  return fetchedModels.value.filter(
    (m) =>
      m.id.toLowerCase().includes(q) ||
      (m.displayName && m.displayName.toLowerCase().includes(q)) ||
      (m.ownedBy && m.ownedBy.toLowerCase().includes(q)),
  )
})

function hydrateForm(dto: ClaudeConfigDTO) {
  formRuntimeMode.value = dto.runtimeMode
  formApiFormat.value = dto.apiFormat
  formBaseUrl.value =
    dto.baseUrl ||
    (dto.apiFormat === 'openai' ? CLAUDE_DEFAULTS.openaiBaseUrl : CLAUDE_DEFAULTS.baseUrl)
  formApiKey.value = ''
  formClearApiKey.value = false
  formAuthHeaderMode.value = dto.authHeaderMode
  formCustomModels.value = [...dto.customModels]
  formThinkingEffort.value = dto.thinkingEffort
  formShowThinking.value = dto.showThinking
  formMaxTokens.value = String(dto.maxTokens || CLAUDE_DEFAULTS.maxTokens)
  formMaxToolSteps.value = String(dto.maxToolSteps || CLAUDE_DEFAULTS.maxToolSteps)
  formTimeoutSec.value = String(dto.timeoutSec || CLAUDE_DEFAULTS.timeoutSec)
  formCustomSystemPrompt.value = dto.customSystemPrompt || ''
}

function handleSelectApiFormat(nextFormat: ClaudeAPIFormat) {
  if (formApiFormat.value === nextFormat) return
  formApiFormat.value = nextFormat
  const trimmedUrl = formBaseUrl.value.trim()
  if (nextFormat === 'openai') {
    if (formAuthHeaderMode.value === 'x-api-key') {
      formAuthHeaderMode.value = 'bearer'
    }
    if (!trimmedUrl || trimmedUrl === CLAUDE_DEFAULTS.baseUrl) {
      formBaseUrl.value = CLAUDE_DEFAULTS.openaiBaseUrl
    }
  } else {
    if (
      formAuthHeaderMode.value === 'bearer' &&
      (!trimmedUrl || trimmedUrl === CLAUDE_DEFAULTS.openaiBaseUrl)
    ) {
      formAuthHeaderMode.value = 'x-api-key'
    }
    if (!trimmedUrl || trimmedUrl === CLAUDE_DEFAULTS.openaiBaseUrl) {
      formBaseUrl.value = CLAUDE_DEFAULTS.baseUrl
    }
  }
}

async function loadAll() {
  loading.value = true
  loadError.value = null
  try {
    const [cfg] = await Promise.all([
      claudeStore.loadConfig(false),
      claudeStore.loadPolicies().catch(() => []),
    ])
    if (cfg) {
      hydrateForm(cfg)
    } else if (claudeStore.configError.value) {
      loadError.value = claudeStore.configError.value
    }
  } finally {
    loading.value = false
  }
}

function addCustomModel(explicitModel?: string) {
  const name = (explicitModel ?? newCustomModelInput.value).trim()
  if (!name) return
  if (!formCustomModels.value.includes(name)) {
    formCustomModels.value = [...formCustomModels.value, name]
  }
  if (!explicitModel) {
    newCustomModelInput.value = ''
  }
}

async function handleFetchModels() {
  if (fetchingModels.value) return
  const res = await claudeStore.fetchAvailableModels({
    apiFormat: formApiFormat.value,
    baseUrl: formBaseUrl.value.trim() || undefined,
    apiKey: formApiKey.value.trim() || undefined,
    authHeaderMode: formAuthHeaderMode.value,
  })
  if (res.ok && res.models.length > 0) {
    opsStore.setFeedback('success', `已在线拉取 ${res.models.length} 个可用模型。`)
  }
}

function removeCustomModel(model: string) {
  formCustomModels.value = formCustomModels.value.filter((m) => m !== model)
}

function toggleCustomModel(model: string) {
  if (formCustomModels.value.includes(model)) {
    removeCustomModel(model)
  } else {
    addCustomModel(model)
  }
}

function applyPromptTemplate(text: string) {
  const current = formCustomSystemPrompt.value.trim()
  if (!current) {
    formCustomSystemPrompt.value = text
  } else if (!current.includes(text)) {
    formCustomSystemPrompt.value = `${current}\n${text}`
  }
}

function parseIntSafe(raw: string, fallback: number, min: number, max: number): number {
  const parsed = Number.parseInt(raw, 10)
  if (!Number.isFinite(parsed)) return fallback
  return Math.min(max, Math.max(min, parsed))
}

async function handleSaveConfig() {
  if (saving.value) return
  saving.value = true
  saveError.value = null
  try {
    const defaultBaseUrl =
      formApiFormat.value === 'openai' ? CLAUDE_DEFAULTS.openaiBaseUrl : CLAUDE_DEFAULTS.baseUrl
    const dto = await claudeStore.saveConfig({
      runtimeMode: formRuntimeMode.value,
      apiFormat: formApiFormat.value,
      baseUrl: formBaseUrl.value.trim() || defaultBaseUrl,
      apiKey: formApiKey.value.trim() || undefined,
      clearApiKey: formClearApiKey.value || undefined,
      authHeaderMode: formAuthHeaderMode.value,
      defaultModel: '',
      customModels: formCustomModels.value,
      thinkingEffort: formThinkingEffort.value,
      showThinking: formShowThinking.value,
      maxTokens: parseIntSafe(formMaxTokens.value, CLAUDE_DEFAULTS.maxTokens, 256, 65536),
      maxToolSteps: parseIntSafe(formMaxToolSteps.value, CLAUDE_DEFAULTS.maxToolSteps, 1, 50),
      timeoutSec: parseIntSafe(formTimeoutSec.value, CLAUDE_DEFAULTS.timeoutSec, 15, 600),
      customSystemPrompt: formCustomSystemPrompt.value,
      globalWriteKillSwitch: globalKillSwitch.value,
    })
    hydrateForm(dto)
    opsStore.setFeedback('success', '已保存 Claude AI 运维中枢配置（密钥已加密存储）。')
    void opsStore.refreshAuditLogs()
  } catch (err) {
    const msg = err instanceof Error ? err.message : '保存 Claude 配置失败'
    saveError.value = msg
    opsStore.setFeedback('error', msg)
  } finally {
    saving.value = false
  }
}

async function handleTestConnection() {
  if (testing.value) return
  testing.value = true
  testResult.value = null
  testError.value = null
  try {
    const override: {
      apiFormat?: ClaudeAPIFormat
      baseUrl?: string
      apiKey?: string
      authHeaderMode?: ClaudeAuthHeaderMode
      model?: string
    } = {
      apiFormat: formApiFormat.value,
      baseUrl: formBaseUrl.value.trim() || undefined,
      authHeaderMode: formAuthHeaderMode.value,
      model: formCustomModels.value[0] || fetchedModels.value[0]?.id || undefined,
    }
    if (formApiKey.value.trim()) {
      override.apiKey = formApiKey.value.trim()
    }
    testResult.value = await claudeStore.testConfig(override)
  } catch (err) {
    testError.value = err instanceof Error ? err.message : '连通性测试请求失败'
  } finally {
    testing.value = false
  }
}

async function handleInstantKillSwitch(nextVal: boolean) {
  if (togglingKillSwitch.value) return
  await claudeStore.toggleGlobalWriteKillSwitch(nextVal)
}

async function handleSelectRuntimeMode(nextMode: ClaudeRuntimeMode) {
  if (savingRuntimeMode.value || loading.value || formRuntimeMode.value === nextMode) return
  const prev = formRuntimeMode.value
  formRuntimeMode.value = nextMode
  savingRuntimeMode.value = true
  try {
    const dto = await claudeStore.saveConfig({ runtimeMode: nextMode })
    formRuntimeMode.value = dto.runtimeMode
    opsStore.setFeedback(
      'success',
      nextMode === 'claude-code'
        ? '已切换运行引擎为「Claude Code 容器」。'
        : '已切换运行引擎为「轻量直连 API」。',
    )
    void opsStore.refreshAuditLogs()
  } catch (err) {
    formRuntimeMode.value = prev
    const msg = err instanceof Error ? err.message : '切换运行引擎失败'
    opsStore.setFeedback('error', msg)
  } finally {
    savingRuntimeMode.value = false
  }
}

async function handleQuickTierChange(policy: ClaudeHostPolicyDTO, nextTier: ClaudePermissionTier) {
  if (savingHostId.value || policy.permissionTier === nextTier) return
  savingHostId.value = policy.hostId
  try {
    await claudeStore.saveHostPolicy(policy.hostId, {
      permissionTier: nextTier,
      hostNote: policy.hostNote,
    })
    const label = CLAUDE_PERMISSION_TIERS.find((t) => t.value === nextTier)?.label ?? nextTier
    opsStore.setFeedback('success', `已将主机 ${policy.hostName || policy.hostId} 的 AI 权限调整为「${label}」。`)
    void opsStore.refreshAuditLogs()
  } catch (err) {
    const msg = err instanceof Error ? err.message : '更新主机 AI 权限失败'
    opsStore.setFeedback('error', msg)
  } finally {
    savingHostId.value = null
  }
}

async function handleQuickDisableDebugShell(policy: ClaudeHostPolicyDTO) {
  if (disablingDebugHostId.value) return
  disablingDebugHostId.value = policy.hostId
  try {
    await claudeStore.toggleHostDebugShell(policy.hostId, false)
    opsStore.setFeedback('success', `已立即关闭 ${policy.hostName || policy.hostId} 的临时调试通道。`)
    void opsStore.refreshAuditLogs()
  } catch (err) {
    const msg = err instanceof Error ? err.message : '关闸失败'
    opsStore.setFeedback('error', msg)
  } finally {
    disablingDebugHostId.value = null
  }
}

function getDebugRemainingSec(policy: ClaudeHostPolicyDTO): number {
  if (!policy.debugShellActive) return 0
  return computeRemainingSeconds(policy.debugShellExpiresAt, policy.debugShellRemainingSec, nowMs.value)
}

function goHostSettings(hostId: string) {
  claudeStore.closeSettingsSheet()
  void router.push({ path: `/hosts/${encodeURIComponent(hostId)}`, query: { tab: 'settings' } })
}

onMounted(() => {
  void loadAll()
})
</script>

<template>
  <div id="claude" class="space-y-3.5 scroll-mt-16">
    <!-- Top Emergency Global Write Kill Switch Banner -->
    <InkCard
      seed="claude-kill-switch"
      :status="globalKillSwitch ? 'danger' : 'ok'"
      status-position="left"
      density="crisp"
      padding="sm"
    >
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div class="flex min-w-0 items-start gap-2.5">
          <span
            class="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-md border"
            :class="
              globalKillSwitch
                ? 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
                : 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok'
            "
          >
            <ShieldAlert v-if="globalKillSwitch" class="h-4 w-4" />
            <ShieldCheck v-else class="h-4 w-4" />
          </span>

          <div class="min-w-0 space-y-0.5">
            <div class="flex flex-wrap items-center gap-2">
              <span class="text-[13.5px] font-semibold text-ink">全局 AI 写权限急停开关</span>
              <InkBadge
                :status="globalKillSwitch ? 'danger' : 'ok'"
                :label="globalKillSwitch ? '急停已生效 · 全站只读' : '正常受控运行'"
                size="xs"
              />
            </div>
            <p class="text-xs leading-snug text-ink-muted">
              一键立即阻断所有主机的 AI 写工具与方案 2 临时调试命令（只读巡检不受影响），无需点击保存即可实时生效。
            </p>
          </div>
        </div>

        <div class="flex shrink-0 items-center gap-2.5 self-end sm:self-center">
          <span
            class="text-xs font-medium"
            :class="globalKillSwitch ? 'text-status-danger' : 'text-ink-muted'"
          >
            {{ globalKillSwitch ? '已急停' : '允许按主机授权' }}
          </span>
          <Switch
            :model-value="globalKillSwitch"
            :disabled="togglingKillSwitch || loading"
            aria-label="切换全局 AI 写权限急停开关"
            @update:model-value="handleInstantKillSwitch"
          />
        </div>
      </div>
    </InkCard>

    <!-- Runtime Engine Segmented Selector Card -->
    <InkCard seed="claude-runtime-engine" density="crisp" padding="sm">
      <div class="space-y-2.5">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <Cpu class="h-4 w-4 text-[var(--ll-marker)]" />
            <span class="font-hand text-[14.5px] font-semibold text-ink">运行引擎</span>
            <span v-if="savingRuntimeMode" class="inline-flex items-center gap-1 text-[11px] text-ink-muted">
              <RefreshCw class="h-3 w-3 animate-spin" />
              <span>切换中…</span>
            </span>
          </div>
          <Button
            type="button"
            variant="ghost"
            size="xs"
            class="h-6 px-1.5 text-[11px]"
            :disabled="loading"
            title="刷新容器就绪状态"
            @click="claudeStore.loadConfig(true)"
          >
            <RefreshCw class="h-3 w-3" />
            <span>检测状态</span>
          </Button>
        </div>

        <div
          role="radiogroup"
          aria-label="选择 Claude 运行引擎"
          class="grid grid-cols-1 gap-2 sm:grid-cols-2"
        >
          <!-- Option 1: Official Claude Code Container -->
          <button
            type="button"
            role="radio"
            :aria-checked="formRuntimeMode === 'claude-code'"
            :disabled="savingRuntimeMode || loading"
            class="flex cursor-pointer flex-col gap-1.5 rounded-md border p-2.5 text-left transition-all disabled:cursor-not-allowed disabled:opacity-60"
            :class="
              formRuntimeMode === 'claude-code'
                ? 'border-[var(--ll-marker)] bg-[var(--ll-marker-soft)]/55 ring-1 ring-[var(--ll-marker)]/30'
                : 'border-border bg-card hover:border-[var(--ll-border-strong)] hover:bg-muted/40'
            "
            @click="handleSelectRuntimeMode('claude-code')"
          >
            <div class="flex flex-wrap items-center justify-between gap-1.5">
              <span class="inline-flex items-center gap-1.5 text-xs font-semibold text-ink">
                <Terminal class="h-3.5 w-3.5 text-[var(--ll-marker)]" />
                <span>Claude Code 容器（推荐）</span>
              </span>
              <span
                class="inline-flex items-center gap-1 rounded-full border px-1.5 py-0.5 font-mono-num text-[10px] font-medium"
                :class="
                  config?.runnerOnline
                    ? 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok'
                    : 'border-[var(--ll-warn-border)] bg-status-warn-bg text-status-warn'
                "
              >
                <span
                  class="inline-block h-1.5 w-1.5 rounded-full"
                  :class="config?.runnerOnline ? 'bg-[var(--ll-ok-bar)]' : 'bg-[var(--ll-warn-bar)]'"
                />
                <span>
                  {{
                    config?.runnerOnline
                      ? config.runnerCliVersion
                        ? `已就绪 · ${config.runnerCliVersion}`
                        : '已就绪'
                      : '容器离线'
                  }}
                </span>
              </span>
            </div>
            <p class="text-[11px] leading-snug text-ink-muted">
              独立容器运行官方 Claude Code，原生会话续聊、Prompt 缓存与自动压缩，零私钥隔离（内置本地 OpenAI 协议桥）
            </p>
          </button>

          <!-- Option 2: Lightweight Direct API -->
          <button
            type="button"
            role="radio"
            :aria-checked="formRuntimeMode === 'direct-api'"
            :disabled="savingRuntimeMode || loading"
            class="flex cursor-pointer flex-col gap-1.5 rounded-md border p-2.5 text-left transition-all disabled:cursor-not-allowed disabled:opacity-60"
            :class="
              formRuntimeMode === 'direct-api'
                ? 'border-[var(--ll-marker)] bg-[var(--ll-marker-soft)]/55 ring-1 ring-[var(--ll-marker)]/30'
                : 'border-border bg-card hover:border-[var(--ll-border-strong)] hover:bg-muted/40'
            "
            @click="handleSelectRuntimeMode('direct-api')"
          >
            <div class="flex items-center justify-between gap-1.5">
              <span class="inline-flex items-center gap-1.5 text-xs font-semibold text-ink">
                <Zap class="h-3.5 w-3.5 text-ink-muted" />
                <span>轻量直连 API</span>
              </span>
              <span
                class="inline-block h-2 w-2 shrink-0 rounded-full"
                :class="formRuntimeMode === 'direct-api' ? 'bg-[var(--ll-marker)]' : 'bg-border'"
              />
            </div>
            <p class="text-[11px] leading-snug text-ink-muted">
              由后端直连 Anthropic / OpenAI 兼容接口，适合极低内存或无容器环境
            </p>
          </button>
        </div>
      </div>
    </InkCard>

    <!-- Main Settings Card: API + Model + Thinking + Prompts -->
    <InkCard seed="claude-native-settings" density="crisp" padding="sm">
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-2">
            <Sparkles class="h-4 w-4 text-[var(--ll-marker)]" />
            <h3 class="font-hand text-[15px] font-semibold text-ink">
              模型接入与思考参数
            </h3>
            <InkBadge
              v-if="config"
              :status="config.configured ? 'ok' : 'warn'"
              :label="config.configured ? '已配置就绪' : '待配置 API Key'"
              size="xs"
            />
          </div>

          <div class="flex flex-wrap items-center gap-1.5">
            <Button
              type="button"
              variant="outline"
              size="xs"
              :disabled="fetchingModels || loading"
              @click="handleFetchModels"
            >
              <RefreshCw v-if="fetchingModels" class="h-3 w-3 animate-spin" />
              <CloudDownload v-else class="h-3 w-3" />
              <span>{{ fetchingModels ? '拉取中…' : '拉取模型' }}</span>
            </Button>
            <Button
              type="button"
              variant="outline"
              size="xs"
              :disabled="testing || loading"
              @click="handleTestConnection"
            >
              <RefreshCw v-if="testing" class="h-3 w-3 animate-spin" />
              <PlugZap v-else class="h-3 w-3" />
              <span>{{ testing ? '测试中…' : '测试连通' }}</span>
            </Button>
          </div>
        </div>
      </template>

      <div v-if="loadError" class="mb-3 flex items-center gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-xs text-status-danger">
        <AlertTriangle class="h-3.5 w-3.5 shrink-0" />
        <span>{{ loadError }}</span>
      </div>

      <form class="space-y-4 text-xs" @submit.prevent="handleSaveConfig">
        <!-- Row 0: Protocol Format Switcher (Anthropic / OpenAI-Compatible) -->
        <div class="space-y-1.5">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="text-[11.5px] font-medium text-ink">接口协议</span>
            <div
              role="radiogroup"
              aria-label="选择模型接口协议"
              class="inline-grid grid-cols-2 gap-1 rounded-md border border-border bg-muted/40 p-0.5"
            >
              <button
                type="button"
                role="radio"
                :aria-checked="formApiFormat === 'anthropic'"
                class="flex cursor-pointer items-center gap-1.5 rounded px-2.5 py-1 text-[11px] font-medium transition-colors"
                :class="
                  formApiFormat === 'anthropic'
                    ? 'bg-card text-ink shadow-xs'
                    : 'text-ink-muted hover:text-ink'
                "
                @click="handleSelectApiFormat('anthropic')"
              >
                <span>Anthropic</span>
                <span class="font-mono-num text-[10px] opacity-70">/v1/messages</span>
              </button>
              <button
                type="button"
                role="radio"
                :aria-checked="formApiFormat === 'openai'"
                class="flex cursor-pointer items-center gap-1.5 rounded px-2.5 py-1 text-[11px] font-medium transition-colors"
                :class="
                  formApiFormat === 'openai'
                    ? 'bg-card text-ink shadow-xs'
                    : 'text-ink-muted hover:text-ink'
                "
                @click="handleSelectApiFormat('openai')"
              >
                <span>OpenAI 兼容</span>
                <span class="font-mono-num text-[10px] opacity-70">/v1/chat/completions</span>
              </button>
            </div>
          </div>

          <p
            v-if="formApiFormat === 'openai'"
            class="rounded-md border border-[var(--ll-marker-border)]/70 bg-[var(--ll-marker-soft)]/35 px-2.5 py-1.5 text-[11px] leading-snug text-ink-2"
          >
            支持 GPT / DeepSeek / Gemini / Qwen / Ollama 等 OpenAI 兼容接口；选择「Claude Code 容器」时自动经容器内零端口本地协议桥驱动全部 MCP 工具、原生续聊与压缩。
          </p>
        </div>

        <!-- Row 1: Base URL + API Key + Auth Header Mode -->
        <div class="grid grid-cols-1 gap-3 md:grid-cols-12">
          <label class="space-y-1 md:col-span-5">
            <span class="text-[11.5px] font-medium text-ink">
              {{ formApiFormat === 'openai' ? 'OpenAI API Base URL' : 'Anthropic API Base URL' }}
            </span>
            <Input
              v-model="formBaseUrl"
              size="sm"
              mono
              :placeholder="
                formApiFormat === 'openai'
                  ? CLAUDE_DEFAULTS.openaiBaseUrl
                  : CLAUDE_DEFAULTS.baseUrl
              "
            />
          </label>

          <div class="space-y-1 md:col-span-4">
            <label class="flex items-center justify-between gap-1.5">
              <span class="inline-flex items-center gap-1 text-[11.5px] font-medium text-ink">
                <KeyRound class="h-3 w-3 text-ink-muted" />
                <span>API Key</span>
              </span>
              <span v-if="config?.hasApiKey" class="font-mono-num text-[10.5px] text-status-ok">
                已存 {{ config.apiKeyMasked }}
              </span>
            </label>
            <Input
              v-model="formApiKey"
              type="password"
              size="sm"
              mono
              autocomplete="off"
              :disabled="formClearApiKey"
              :placeholder="
                config?.hasApiKey
                  ? '留空保持当前加密密钥不变'
                  : formApiFormat === 'openai'
                    ? 'sk-...'
                    : 'sk-ant-...'
              "
            />
            <label
              v-if="config?.hasApiKey"
              class="inline-flex cursor-pointer items-center gap-1.5 pt-0.5 text-[11px] text-ink-muted select-none"
            >
              <input
                v-model="formClearApiKey"
                type="checkbox"
                class="h-3 w-3 rounded border-border accent-[var(--ll-marker)]"
              />
              <span>清除已保存密钥</span>
            </label>
          </div>

          <div class="space-y-1 md:col-span-3">
            <span class="block text-[11.5px] font-medium text-ink">鉴权请求头</span>
            <div
              role="group"
              aria-label="选择鉴权请求头模式"
              class="grid h-8 grid-cols-2 gap-1 rounded-md border border-border bg-muted/40 p-0.5"
            >
              <button
                type="button"
                class="cursor-pointer rounded font-mono-num text-[11px] font-medium transition-colors"
                :class="
                  formAuthHeaderMode === 'x-api-key'
                    ? 'bg-card text-ink shadow-xs'
                    : 'text-ink-muted hover:text-ink'
                "
                @click="formAuthHeaderMode = 'x-api-key'"
              >
                x-api-key
              </button>
              <button
                type="button"
                class="cursor-pointer rounded font-mono-num text-[11px] font-medium transition-colors"
                :class="
                  formAuthHeaderMode === 'bearer'
                    ? 'bg-card text-ink shadow-xs'
                    : 'text-ink-muted hover:text-ink'
                "
                @click="formAuthHeaderMode = 'bearer'"
              >
                Bearer
              </button>
            </div>
          </div>
        </div>

        <!-- Connection Test Feedback -->
        <div
          v-if="testResult"
          class="flex items-start gap-2 rounded-md border px-2.5 py-2 text-xs"
          :class="
            testResult.ok
              ? 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok'
              : 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
          "
        >
          <CheckCircle2 v-if="testResult.ok" class="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <XCircle v-else class="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <div class="min-w-0 font-mono-num">
            <span>{{ testResult.ok ? '连通成功' : '连通失败' }}</span>
            <template v-if="testResult.model"> · {{ testResult.model }}</template>
            <template v-if="testResult.latencyMs > 0"> · {{ testResult.latencyMs }}ms</template>
            <p v-if="testResult.message" class="mt-0.5 font-sans text-[11.5px] opacity-90">
              {{ testResult.message }}
            </p>
          </div>
        </div>

        <div
          v-if="testError"
          class="flex items-start gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-2.5 py-2 text-xs text-status-danger"
        >
          <XCircle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <span>{{ testError }}</span>
        </div>

        <!-- Row 2: Live Fetched Models + Custom Models Tag List (No Hardcoded Default Model) -->
        <div class="space-y-3 border-t border-border/70 pt-3.5">
          <div class="space-y-1.5">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <span class="text-[11.5px] font-medium text-ink">自定义 / 快捷模型列表（固定在对话输入栏）</span>
              <button
                type="button"
                :disabled="fetchingModels"
                class="inline-flex cursor-pointer items-center gap-1 text-[11px] font-medium text-[var(--ll-marker)] hover:underline disabled:opacity-50"
                @click="handleFetchModels"
              >
                <RefreshCw class="h-3 w-3" :class="fetchingModels ? 'animate-spin' : ''" />
                <span>{{ fetchingModels ? '正在获取模型…' : '在线获取模型' }}</span>
              </button>
            </div>
            <div class="flex items-center gap-1.5">
              <Input
                v-model="newCustomModelInput"
                size="sm"
                mono
                placeholder="输入自定义模型 ID 或中转别名并回车添加"
                class="flex-1"
                @keydown.enter.prevent="addCustomModel()"
              />
              <Button type="button" variant="outline" size="xs" class="h-8 px-2.5" @click="addCustomModel()">
                <Plus class="h-3 w-3" />
                <span>添加</span>
              </Button>
            </div>
            <div v-if="formCustomModels.length > 0" class="flex flex-wrap gap-1.5 pt-0.5">
              <span
                v-for="m in formCustomModels"
                :key="m"
                class="inline-flex items-center gap-1 rounded-md border border-border bg-secondary/70 px-2 py-0.5 font-mono-num text-[11px] text-ink"
              >
                <span>{{ m }}</span>
                <button
                  type="button"
                  class="inline-flex h-3.5 w-3.5 cursor-pointer items-center justify-center rounded text-ink-muted hover:bg-status-danger-bg hover:text-status-danger"
                  aria-label="移除模型"
                  @click="removeCustomModel(m)"
                >
                  <X class="h-2.5 w-2.5" />
                </button>
              </span>
            </div>
            <p v-else class="text-[11px] text-ink-faint">
              不预设默认模型：请点击「在线获取模型」从当前接口拉取，或手动输入自定义模型 ID 添加。
            </p>
          </div>

          <!-- Online Fetched Models Picker -->
          <div
            v-if="fetchModelsError"
            class="flex items-start gap-2 rounded-md border border-[var(--ll-warn-border)] bg-status-warn-bg px-2.5 py-1.5 text-[11.5px] text-status-warn"
          >
            <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
            <span>{{ fetchModelsError }}（你仍可在上方手动添加自定义模型）</span>
          </div>

          <div
            v-if="fetchedModels.length > 0"
            class="space-y-2 rounded-md border border-border bg-muted/25 p-2.5"
          >
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex items-center gap-1.5">
                <span class="text-[11px] font-semibold text-ink">接口可用模型</span>
                <Badge variant="secondary" size="xs" mono>{{ fetchedModels.length }}</Badge>
                <span class="text-[10.5px] text-ink-muted">点击固定或移出自定义快捷列表</span>
              </div>
              <div v-if="fetchedModels.length > 6" class="relative w-44">
                <Search class="pointer-events-none absolute top-1/2 left-2 h-3 w-3 -translate-y-1/2 text-ink-faint" />
                <input
                  v-model="modelSearchQuery"
                  type="text"
                  placeholder="筛选模型…"
                  class="h-6 w-full rounded border border-input bg-card pr-2 pl-6 font-mono-num text-[11px] text-foreground placeholder:text-muted-foreground focus:border-ring focus:outline-none"
                />
              </div>
            </div>

            <div class="flex max-h-36 flex-wrap gap-1.5 overflow-y-auto pr-0.5">
              <button
                v-for="m in filteredFetchedModels"
                :key="m.id"
                type="button"
                class="inline-flex cursor-pointer items-center gap-1.5 rounded-md border px-2 py-0.5 font-mono-num text-[11px] transition-colors"
                :class="
                  formCustomModels.includes(m.id)
                    ? 'border-[var(--ll-marker)] bg-[var(--ll-marker-soft)] text-[var(--ll-marker)]'
                    : 'border-border bg-card text-ink-2 hover:border-[var(--ll-border-strong)] hover:text-ink'
                "
                :title="
                  formCustomModels.includes(m.id)
                    ? `${m.displayName || m.id} — 点击从快捷列表移除`
                    : `${m.displayName || m.id} — 点击固定到快捷列表`
                "
                @click="toggleCustomModel(m.id)"
              >
                <span>{{ m.id }}</span>
                <Check v-if="formCustomModels.includes(m.id)" class="h-2.5 w-2.5 text-status-ok" />
                <Plus v-else class="h-2.5 w-2.5 text-ink-muted" />
              </button>
              <span
                v-if="filteredFetchedModels.length === 0"
                class="py-1 text-[11px] text-ink-muted"
              >
                没有匹配「{{ modelSearchQuery }}」的模型。
              </span>
            </div>
          </div>
        </div>

        <!-- Row 3: Starry 5-Level Thinking Effort Slider + Show Thinking Toggle -->
        <div class="space-y-2.5 border-t border-border/70 pt-3.5">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="inline-flex items-center gap-1 text-[11.5px] font-medium text-ink">
              <Brain class="h-3.5 w-3.5 text-[var(--ds-blue-900)]" />
              <span>默认扩展思考强度（Extended Thinking）</span>
            </span>
            <label class="inline-flex cursor-pointer items-center gap-2 text-[11.5px] text-ink-2 select-none">
              <span>在对话中展示思考过程</span>
              <Switch
                size="sm"
                :model-value="formShowThinking"
                aria-label="在对话中展示思考过程"
                @update:model-value="formShowThinking = $event"
              />
            </label>
          </div>

          <ThinkingEffortSlider
            v-model="formThinkingEffort"
            :model-label="formCustomModels[0] || fetchedModels[0]?.id || ''"
          />
        </div>

        <!-- Collapsible Advanced Parameters -->
        <div class="rounded-md border border-border bg-muted/20">
          <button
            type="button"
            class="flex w-full cursor-pointer items-center justify-between gap-2 px-3 py-2 text-left text-[11.5px] font-medium text-ink-2 hover:text-ink"
            @click="showAdvanced = !showAdvanced"
          >
            <span class="inline-flex items-center gap-1.5">
              <SlidersHorizontal class="h-3.5 w-3.5 text-ink-muted" />
              <span>高级运行参数（Max Tokens / 最大工具轮数 / 超时）</span>
            </span>
            <ChevronDown v-if="showAdvanced" class="h-3.5 w-3.5 text-ink-muted" />
            <ChevronRight v-else class="h-3.5 w-3.5 text-ink-muted" />
          </button>

          <div v-if="showAdvanced" class="grid grid-cols-1 gap-3 border-t border-border/70 p-3 sm:grid-cols-3">
            <label class="space-y-1">
              <span class="text-[11px] text-ink-muted">Max Output Tokens</span>
              <Input v-model="formMaxTokens" size="sm" mono type="number" :placeholder="String(CLAUDE_DEFAULTS.maxTokens)" />
            </label>
            <label class="space-y-1">
              <span class="text-[11px] text-ink-muted">单轮最大工具步数 (maxToolSteps)</span>
              <Input v-model="formMaxToolSteps" size="sm" mono type="number" :placeholder="String(CLAUDE_DEFAULTS.maxToolSteps)" />
            </label>
            <label class="space-y-1">
              <span class="text-[11px] text-ink-muted">单次模型请求超时（秒）</span>
              <Input v-model="formTimeoutSec" size="sm" mono type="number" :placeholder="String(CLAUDE_DEFAULTS.timeoutSec)" />
            </label>
          </div>
        </div>

        <!-- Two-Tier System Prompts -->
        <div class="space-y-2.5 border-t border-border/70 pt-3.5">
          <!-- Tier 1: Read-only Kernel Safety Prompt -->
          <div class="rounded-md border border-border bg-muted/25">
            <button
              type="button"
              class="flex w-full cursor-pointer items-center justify-between gap-2 px-3 py-2 text-left text-[11.5px] font-medium text-ink-2 hover:text-ink"
              @click="showKernelPrompt = !showKernelPrompt"
            >
              <span class="inline-flex items-center gap-1.5">
                <ShieldCheck class="h-3.5 w-3.5 text-status-ok" />
                <span>内核安全提示词（只读 · 始终生效）</span>
              </span>
              <span class="inline-flex items-center gap-1 text-[11px] text-ink-muted">
                <span>{{ showKernelPrompt ? '收起' : '展开查看' }}</span>
                <ChevronDown v-if="showKernelPrompt" class="h-3.5 w-3.5" />
                <ChevronRight v-else class="h-3.5 w-3.5" />
              </span>
            </button>
            <div v-if="showKernelPrompt" class="border-t border-border/70 p-3">
              <pre
                class="max-h-48 overflow-auto whitespace-pre-wrap break-words rounded border border-border/80 bg-card/80 p-2.5 font-mono-num text-[11px] leading-relaxed text-ink-2"
              >{{ config?.kernelSystemPrompt || '（控制面内核安全边界与工具调用协议由 ohpd 自动注入）' }}</pre>
            </div>
          </div>

          <!-- Tier 2: Editable Global Custom System Prompt -->
          <div class="space-y-1.5">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <span class="text-[11.5px] font-medium text-ink">全局自定义提示词（追加在内核提示词之后）</span>
              <div class="flex flex-wrap items-center gap-1">
                <span class="text-[10.5px] text-ink-faint">快捷模板：</span>
                <button
                  v-for="tpl in PROMPT_TEMPLATES"
                  :key="tpl.label"
                  type="button"
                  class="cursor-pointer rounded border border-border bg-card px-1.5 py-0.5 text-[10.5px] text-ink-2 transition-colors hover:border-[var(--ll-marker)] hover:text-[var(--ll-marker)]"
                  @click="applyPromptTemplate(tpl.text)"
                >
                  + {{ tpl.label }}
                </button>
              </div>
            </div>
            <textarea
              v-model="formCustomSystemPrompt"
              rows="3"
              placeholder="定义你的团队运维风格、告警汇报格式、变更禁忌或常用检查习惯…"
              class="w-full resize-y rounded-md border border-input bg-card px-2.5 py-2 text-xs leading-relaxed text-foreground placeholder:text-muted-foreground shadow-xs focus:border-ring focus:outline-none focus:ring-2 focus:ring-ring/20"
            />
          </div>
        </div>

        <p v-if="saveError" class="text-xs text-status-danger">{{ saveError }}</p>

        <div class="flex items-center justify-end gap-2 pt-1">
          <Button type="submit" size="sm" :disabled="saving || loading">
            <RefreshCw v-if="saving" class="h-3.5 w-3.5 animate-spin" />
            <Save v-else class="h-3.5 w-3.5" />
            <span>{{ saving ? '保存中…' : '保存 AI 配置' }}</span>
          </Button>
        </div>
      </form>
    </InkCard>

    <!-- Per-Host AI Authorization Overview Table -->
    <InkCard seed="claude-host-policies-overview" density="crisp" padding="sm">
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <Terminal class="h-4 w-4 text-[var(--ll-marker)]" />
            <h3 class="font-hand text-[14.5px] font-semibold text-ink">
              各主机 AI 授权总览
            </h3>
            <Badge variant="secondary" size="xs" mono>{{ policies.length }} 台</Badge>
          </div>
          <Button
            type="button"
            variant="ghost"
            size="xs"
            :disabled="claudeStore.loadingPolicies.value"
            @click="claudeStore.loadPolicies()"
          >
            <RefreshCw
              class="h-3 w-3"
              :class="claudeStore.loadingPolicies.value ? 'animate-spin' : ''"
            />
            <span>刷新列表</span>
          </Button>
        </div>
      </template>

      <div v-if="policies.length === 0" class="py-3 text-center text-xs text-ink-muted">
        暂无纳管主机策略记录。
      </div>

      <div v-else class="overflow-x-auto">
        <table class="w-full border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-border text-[11px] text-ink-muted">
              <th class="py-1.5 pr-3 font-medium">主机</th>
              <th class="px-2 py-1.5 font-medium">AI 权限级别（方案 1）</th>
              <th class="px-2 py-1.5 font-medium">临时调试通道（方案 2）</th>
              <th class="px-2 py-1.5 font-medium">主机备注</th>
              <th class="py-1.5 pl-2 text-right font-medium">操作</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border/60">
            <tr
              v-for="p in policies"
              :key="p.hostId"
              class="transition-colors hover:bg-muted/30"
            >
              <td class="py-2 pr-3">
                <div class="flex items-center gap-1.5">
                  <span
                    class="inline-block h-2 w-2 shrink-0 rounded-full"
                    :class="
                      p.hostStatus === 'online'
                        ? 'bg-[var(--ll-ok-bar)]'
                        : p.hostStatus === 'stale'
                          ? 'bg-[var(--ll-warn-bar)]'
                          : 'bg-[var(--ll-danger-bar)]'
                    "
                  />
                  <span class="font-medium text-ink">{{ p.hostName || p.hostId }}</span>
                  <span class="font-mono-num text-[10.5px] text-ink-faint">{{ p.hostId }}</span>
                </div>
              </td>

              <td class="px-2 py-2">
                <select
                  :value="p.permissionTier"
                  :disabled="savingHostId === p.hostId"
                  aria-label="调整主机 AI 权限级别"
                  class="h-7 cursor-pointer rounded-md border border-input bg-card px-2 text-xs text-foreground focus:border-ring focus:outline-none"
                  @change="
                    handleQuickTierChange(
                      p,
                      ($event.target as HTMLSelectElement).value as ClaudePermissionTier,
                    )
                  "
                >
                  <option
                    v-for="tier in CLAUDE_PERMISSION_TIERS"
                    :key="tier.value"
                    :value="tier.value"
                  >
                    {{ tier.label }}
                  </option>
                </select>
              </td>

              <td class="px-2 py-2">
                <span
                  v-if="p.permissionTier === 'full_access'"
                  class="inline-flex items-center gap-1 rounded-md border border-[var(--ds-purple-400)] bg-[var(--ds-purple-100)] px-2 py-0.5 text-[11px] font-medium text-[var(--ds-purple-900)]"
                  title="全授权模式已常开方案 2 自由调试命令（仍受全局急停与内核硬护栏约束）"
                >
                  <Sparkles class="h-3 w-3 shrink-0" />
                  <span>全授权常开</span>
                </span>
                <div v-else-if="getDebugRemainingSec(p) > 0" class="flex items-center gap-1.5">
                  <Badge variant="warn" size="xs" mono>
                    <Clock class="h-3 w-3" />
                    <span>{{ formatRemainingCountdown(getDebugRemainingSec(p)) }}</span>
                  </Badge>
                  <Button
                    type="button"
                    variant="destructive-outline"
                    size="xs"
                    class="h-6 px-1.5 text-[10.5px]"
                    :disabled="disablingDebugHostId === p.hostId"
                    @click="handleQuickDisableDebugShell(p)"
                  >
                    <PowerOff class="h-3 w-3" />
                    <span>关闸</span>
                  </Button>
                </div>
                <span v-else class="text-[11px] text-ink-faint">未开启</span>
              </td>

              <td class="max-w-[220px] truncate px-2 py-2 text-[11px] text-ink-muted">
                {{ p.hostNote || '—' }}
              </td>

              <td class="py-2 pl-2 text-right">
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  @click="goHostSettings(p.hostId)"
                >
                  <span>主机设置</span>
                  <ArrowUpRight class="h-3 w-3" />
                </Button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </InkCard>
  </div>
</template>
