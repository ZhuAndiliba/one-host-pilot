<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  ArrowUpCircle,
  Check,
  CheckCircle2,
  Copy,
  Database,
  ExternalLink,
  Eye,
  EyeOff,
  KeyRound,
  Loader2,
  RefreshCw,
  Rocket,
  ShieldCheck,
  SlidersHorizontal,
  Sparkles,
  Trash2,
} from 'lucide-vue-next'
import ClaudePermissionsCenter from '@/components/claude/ClaudePermissionsCenter.vue'
import { InkCard } from '@/components/looseleaf'
import { Badge, Button, Dialog, Input, Select } from '@/components/ui'
import { ohpApi } from '@/lib/api'
import { formatFullLocalTime } from '@/components/host/hostFormat'
import { useClaudeStore } from '@/stores/claude'
import { useOnboardingStore } from '@/stores/onboarding'
import { useOpsStore } from '@/stores/ops'
import { useThemeStore } from '@/stores/theme'
import { useUpdateStore } from '@/stores/update'
import type { KernelInfoResponse, ThemeSkin } from '@/types/domain'

export type SettingsSection = 'general' | 'security' | 'ai' | 'updates'

const props = defineProps<{
  section: SettingsSection
  kernelInfo: KernelInfoResponse | null
  copiedPubkey: boolean
}>()

const emit = defineEmits<{
  'update:section': [section: SettingsSection]
  'copy-pubkey': []
  'refresh-kernel': []
  'open-onboarding': []
}>()

const themeStore = useThemeStore()
const onboardingStore = useOnboardingStore()
const opsStore = useOpsStore()
const claudeStore = useClaudeStore()
const updateStore = useUpdateStore()

const isLooseleaf = themeStore.isLooseleaf
const activeThemeChoice = themeStore.activeThemeChoice
const onboardingStatus = onboardingStore.status
const claudeConfig = computed(() => claudeStore.config.value)

const NAV_ITEMS: Array<{
  id: SettingsSection
  label: string
  icon: typeof SlidersHorizontal
}> = [
  { id: 'general', label: '常规与外观', icon: SlidersHorizontal },
  { id: 'security', label: '安全与凭据', icon: ShieldCheck },
  { id: 'ai', label: 'Claude AI 与权限', icon: Sparkles },
  { id: 'updates', label: '版本与系统', icon: ArrowUpCircle },
]

const THEME_OPTIONS: Array<{
  id: ThemeSkin
  name: string
  hint: string
  dotPrimary: string
  dotCanvas: string
  dotBorder: string
}> = [
  {
    id: 'geist',
    name: 'Geist 极简',
    hint: '单色高对比',
    dotPrimary: '#171717',
    dotCanvas: '#fafafa',
    dotBorder: '#d4d4d4',
  },
  {
    id: 'looseleaf',
    name: '纸墨手绘',
    hint: '暖色活页纸',
    dotPrimary: '#c4622d',
    dotCanvas: '#faf7f0',
    dotBorder: '#c8bc9e',
  },
]

// ==================== Group 1: 常规与外观 ====================
const probeUrlDraft = ref('')
const probeUrlTouched = ref(false)
const probeUrlSaving = ref(false)
const probeUrlError = ref<string | null>(null)
const probeUrlSavedMsg = ref<string | null>(null)

watch(
  () => onboardingStatus.value,
  (st) => {
    if (!st || probeUrlTouched.value) return
    probeUrlDraft.value = st.probeServerUrl || st.envProbeServerUrl || ''
  },
  { immediate: true },
)

async function handleSaveProbeServerUrl() {
  probeUrlError.value = null
  probeUrlSavedMsg.value = null
  const clean = probeUrlDraft.value.trim().replace(/\/+$/, '')
  if (!clean) {
    probeUrlError.value = '请填写默认探针上报地址（如 http://203.0.113.10:19114）。'
    return
  }
  if (clean.toLowerCase().includes('your-master-ip')) {
    probeUrlError.value = '请将占位地址 your-master-ip 替换为实际可访问的主控 IP 或域名。'
    return
  }
  try {
    const parsed = new URL(clean)
    if ((parsed.protocol !== 'http:' && parsed.protocol !== 'https:') || !parsed.hostname) {
      probeUrlError.value = '探针上报地址需以 http:// 或 https:// 开头且包含有效主机名。'
      return
    }
  } catch {
    probeUrlError.value = '探针上报地址格式无效，请检查协议与端口。'
    return
  }

  probeUrlSaving.value = true
  try {
    const updated = await onboardingStore.updateConfig({ probeServerUrl: clean })
    probeUrlDraft.value = updated.probeServerUrl || clean
    probeUrlTouched.value = false
    probeUrlSavedMsg.value = '已保存默认探针上报地址。'
    opsStore.setFeedback('success', '默认探针上报地址已更新')
    emit('refresh-kernel')
  } catch (err) {
    probeUrlError.value = err instanceof Error ? err.message : '保存探针上报地址失败'
  } finally {
    probeUrlSaving.value = false
  }
}

// ==================== Group 2: 安全与凭据 ====================
const adminKeyFormOpen = ref(false)
const currentAdminKeyDraft = ref('')
const newAdminKeyDraft = ref('')
const confirmAdminKeyDraft = ref('')
const showCurrentAdminKey = ref(false)
const showNewAdminKey = ref(false)
const adminKeySaving = ref(false)
const adminKeyError = ref<string | null>(null)
const adminKeySavedMsg = ref<string | null>(null)

const adminKeySourceLabel = computed(() => {
  const src = onboardingStatus.value?.adminKeySource
  if (src === 'db') return '数据库自定义'
  if (src === 'none') return '已关闭'
  return '初始 .env 密钥'
})

const masterPubkeyPreview = computed(() => {
  const raw = props.kernelInfo?.masterPublicKey?.trim() ?? ''
  if (!raw) return ''
  if (raw.length <= 68) return raw
  return `${raw.slice(0, 36)}…${raw.slice(-24)}`
})

function closeAdminKeyForm() {
  adminKeyFormOpen.value = false
  adminKeyError.value = null
  currentAdminKeyDraft.value = ''
  newAdminKeyDraft.value = ''
  confirmAdminKeyDraft.value = ''
}

async function handleRotateAdminKey() {
  adminKeyError.value = null
  adminKeySavedMsg.value = null
  const cur = currentAdminKeyDraft.value.trim()
  const next = newAdminKeyDraft.value.trim()
  const confirm = confirmAdminKeyDraft.value.trim()

  if (onboardingStatus.value?.adminKeySource !== 'none' && !cur) {
    adminKeyError.value = '请输入当前生效的管理密钥以验证身份。'
    return
  }
  if (next.length < 8) {
    adminKeyError.value = '新管理密钥长度不能少于 8 位。'
    return
  }
  if (next.length > 256) {
    adminKeyError.value = '新管理密钥长度不能超过 256 位。'
    return
  }
  if (next !== confirm) {
    adminKeyError.value = '两次输入的新管理密钥不一致，请重新核对。'
    return
  }

  adminKeySaving.value = true
  try {
    await onboardingStore.updateConfig({
      ...(cur ? { currentAdminKey: cur } : {}),
      newAdminKey: next,
    })
    closeAdminKeyForm()
    adminKeySavedMsg.value = '管理密钥已更新，当前浏览器会话已自动刷新。'
    opsStore.setFeedback('success', '管理密钥已更新，当前浏览器会话已自动刷新。')
  } catch (err) {
    adminKeyError.value = err instanceof Error ? err.message : '修改管理密钥失败'
  } finally {
    adminKeySaving.value = false
  }
}

// ==================== Group 4: 版本与系统 ====================
const eligibleBatchProbeCount = computed(
  () => updateStore.outdatedProbes.value.filter((h) => h.sshConfigured).length,
)

const kernelArchSummary = computed(() => {
  const artifacts = props.kernelInfo?.availableArtifacts ?? []
  const archs: string[] = []
  if (artifacts.some((a) => a.includes('amd64'))) archs.push('amd64')
  if (artifacts.some((a) => a.includes('arm64'))) archs.push('arm64')
  return archs.length > 0 ? archs.join(' / ') : '待构建'
})

function handleBatchUpgradeProbes() {
  const targets = updateStore.outdatedProbes.value.filter((h) => h.sshConfigured)
  if (targets.length === 0) return
  const targetVer = updateStore.updateInfo.value?.embeddedProbeVersion || ''
  opsStore.requestConfirm({
    title: `一键升级 ${targets.length} 台主机探针`,
    description: `将通过主控 SSH 依次在 ${targets.map((h) => h.hostName).join('、')} 上执行 --upgrade-only，把探针升级至 v${targetVer}。`,
    riskLevel: 'medium',
    targetType: 'system',
    targetLabel: `${targets.length} 台主机探针`,
    actionCode: 'probe_remote_upgrade',
    confirmButtonText: '确认批量升级',
    commandPreview: 'install-probe.sh --upgrade-only',
    impactSummary:
      '仅替换探针二进制并平滑重启 ohp-probe.service，保留既有 /etc/ohp/probe.env 与认证密钥，不触发凭据轮换。',
    execute: async () => {
      await updateStore.upgradeAllEligibleProbes()
    },
  })
}

// ==================== Group 4b: 数据保留与存储 ====================
const BASE_RETENTION_OPTIONS = [
  { value: '7', label: '7 天（小盘推荐）' },
  { value: '14', label: '14 天' },
  { value: '30', label: '30 天（默认）' },
  { value: '90', label: '90 天' },
  { value: '180', label: '180 天' },
  { value: '365', label: '365 天' },
  { value: '0', label: '不自动清理（永久保留）' },
]

const retentionDraft = ref('30')
const retentionTouched = ref(false)
const retentionSaving = ref(false)
const retentionFeedback = ref<string | null>(null)
const retentionError = ref<string | null>(null)
const pruneDialogOpen = ref(false)
const pruningSnapshots = ref(false)

watch(
  () => props.kernelInfo?.metricRetentionDays,
  (days) => {
    if (typeof days !== 'number' || retentionTouched.value) return
    retentionDraft.value = String(days)
  },
  { immediate: true },
)

const retentionSelectOptions = computed(() => {
  const cur = props.kernelInfo?.metricRetentionDays
  if (
    typeof cur === 'number' &&
    !BASE_RETENTION_OPTIONS.some((opt) => opt.value === String(cur))
  ) {
    return [
      ...BASE_RETENTION_OPTIONS,
      { value: String(cur), label: `${cur} 天（当前自定义）` },
    ]
  }
  return BASE_RETENTION_OPTIONS
})

const effectiveRetentionDays = computed(() => props.kernelInfo?.metricRetentionDays ?? 30)

const retentionDirty = computed(
  () => String(effectiveRetentionDays.value) !== retentionDraft.value,
)

function formatStorageBytes(bytes: number | undefined): string {
  const n = typeof bytes === 'number' && Number.isFinite(bytes) && bytes >= 0 ? bytes : 0
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  if (n < 1024 * 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(1)} MB`
  return `${(n / (1024 * 1024 * 1024)).toFixed(2)} GB`
}

async function handleSaveMetricRetention() {
  retentionError.value = null
  retentionFeedback.value = null
  const days = Number.parseInt(retentionDraft.value, 10)
  if (!Number.isInteger(days) || days < 0 || days > 3650) {
    retentionError.value = '保留天数需为 0 到 3650 之间的整数。'
    return
  }
  retentionSaving.value = true
  try {
    const resp = await ohpApi.updateMetricRetention(days)
    if (resp.auditLog) {
      opsStore.upsertAuditLogLocal(resp.auditLog)
    }
    retentionTouched.value = false
    retentionDraft.value = String(resp.metricRetentionDays)
    retentionFeedback.value =
      resp.metricRetentionDays === 0
        ? '已关闭历史采样自动清理。'
        : `已保存：历史采样保留 ${resp.metricRetentionDays} 天（每小时自动分批清理）。`
    opsStore.setFeedback('success', retentionFeedback.value)
    emit('refresh-kernel')
  } catch (err) {
    retentionError.value = err instanceof Error ? err.message : '保存采样保留策略失败'
  } finally {
    retentionSaving.value = false
  }
}

async function handleConfirmPruneSnapshots() {
  retentionError.value = null
  retentionFeedback.value = null
  pruningSnapshots.value = true
  try {
    const resp = await ohpApi.pruneMetricSnapshots(true)
    if (resp.auditLog) {
      opsStore.upsertAuditLogLocal(resp.auditLog)
    }
    pruneDialogOpen.value = false
    retentionFeedback.value =
      resp.deletedRows > 0
        ? `已清理 ${resp.deletedRows.toLocaleString()} 条过期采样，当前剩余 ${resp.metricSnapshotRows.toLocaleString()} 条（数据库 ${formatStorageBytes(resp.databaseSizeBytes)}）。`
        : `当前暂无超过 ${resp.retentionDays} 天的过期采样（共 ${resp.metricSnapshotRows.toLocaleString()} 条）。`
    opsStore.setFeedback('success', retentionFeedback.value)
    emit('refresh-kernel')
  } catch (err) {
    pruneDialogOpen.value = false
    retentionError.value = err instanceof Error ? err.message : '清理过期采样失败'
  } finally {
    pruningSnapshots.value = false
  }
}
</script>

<template>
  <div class="space-y-4 md:grid md:grid-cols-[192px_minmax(0,1fr)] md:items-start md:gap-6 md:space-y-0">
    <!-- Mobile (< md): horizontal scrollable pill strip -->
    <nav
      aria-label="系统设置分类"
      class="-mx-0.5 flex gap-1.5 overflow-x-auto px-0.5 pb-1 md:hidden"
    >
      <button
        v-for="item in NAV_ITEMS"
        :key="item.id"
        type="button"
        class="inline-flex h-8 shrink-0 cursor-pointer items-center gap-1.5 whitespace-nowrap border px-3 text-xs font-medium transition-colors"
        :class="
          section === item.id
            ? isLooseleaf
              ? 'll-marker-highlight rounded-md border-[1.5px] border-[var(--ll-border-strong)] font-semibold text-ink'
              : 'rounded-full border-primary bg-primary text-primary-foreground'
            : isLooseleaf
              ? 'rounded-md border-border bg-card text-ink-2 hover:bg-surface-hover hover:text-ink'
              : 'rounded-full border-border bg-card text-muted-foreground hover:border-[var(--ds-gray-alpha-600)] hover:text-foreground'
        "
        @click="emit('update:section', item.id)"
      >
        <component :is="item.icon" class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
        <span>{{ item.label }}</span>
        <span
          v-if="item.id === 'ai' && claudeConfig?.globalWriteKillSwitch"
          class="h-1.5 w-1.5 shrink-0 rounded-full bg-status-danger"
          aria-hidden="true"
        />
        <span
          v-else-if="item.id === 'ai' && claudeConfig?.configured"
          class="h-1.5 w-1.5 shrink-0 rounded-full bg-status-ok"
          aria-hidden="true"
        />
        <span
          v-else-if="item.id === 'updates' && updateStore.hasAnyUpdate.value"
          class="h-1.5 w-1.5 shrink-0 rounded-full bg-status-warn"
          aria-hidden="true"
        />
      </button>
    </nav>

    <!-- Desktop (md+): sticky lightweight left category rail -->
    <aside class="hidden md:sticky md:top-16 md:block">
      <nav aria-label="系统设置分类" class="space-y-1">
        <button
          v-for="item in NAV_ITEMS"
          :key="item.id"
          type="button"
          class="flex w-full cursor-pointer items-center justify-between gap-2 px-2.5 py-2 text-left text-[13px] transition-colors"
          :class="
            section === item.id
              ? isLooseleaf
                ? 'll-marker-highlight ll-ink-shadow-sm rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border-strong)] font-semibold text-ink'
                : 'rounded-[6px] bg-muted/90 font-medium text-foreground'
              : isLooseleaf
                ? 'rounded-[var(--ll-radius)] border border-transparent text-ink-2 hover:border-[var(--ll-border-subtle)] hover:bg-surface-hover/80 hover:text-ink'
                : 'rounded-[6px] text-muted-foreground hover:bg-muted/50 hover:text-foreground'
          "
          @click="emit('update:section', item.id)"
        >
          <span class="flex min-w-0 items-center gap-2">
            <component :is="item.icon" class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
            <span class="truncate">{{ item.label }}</span>
          </span>

          <span
            v-if="item.id === 'ai' && claudeConfig?.globalWriteKillSwitch"
            class="h-2 w-2 shrink-0 rounded-full bg-status-danger"
            title="写权限已急停"
          />
          <span
            v-else-if="item.id === 'ai' && claudeConfig?.configured"
            class="h-2 w-2 shrink-0 rounded-full bg-status-ok"
            title="已配置接口"
          />
          <Badge
            v-else-if="item.id === 'updates' && updateStore.hasMasterUpdate.value"
            variant="warn"
            size="xs"
            class="shrink-0 whitespace-nowrap"
          >
            新版本
          </Badge>
          <Badge
            v-else-if="item.id === 'updates' && updateStore.outdatedProbeCount.value > 0"
            variant="warn"
            size="xs"
            mono
            class="shrink-0 whitespace-nowrap"
          >
            {{ updateStore.outdatedProbeCount.value }}
          </Badge>
        </button>
      </nav>
    </aside>

    <!-- Right Single-Column Content Area -->
    <div :class="['min-w-0 space-y-4', section === 'ai' ? 'max-w-4xl' : 'max-w-3xl']">
      <!-- ==================== Group 1: 常规与外观 ==================== -->
      <section v-if="section === 'general'" aria-labelledby="settings-general-heading" class="space-y-3">
        <div>
          <h2 id="settings-general-heading" class="font-hand text-[15px] font-semibold tracking-tight text-ink">
            常规与外观
          </h2>
          <p class="mt-0.5 text-xs text-ink-muted">
            界面风格、默认探针上报地址与首次初始化引导
          </p>
        </div>

        <InkCard seed="settings-group-general" density="crisp" padding="md">
          <div class="divide-y divide-border/60">
            <!-- Row 1: 外观主题 -->
            <div class="flex flex-wrap items-center justify-between gap-3 py-3.5 first:pt-0.5 last:pb-0.5">
              <div class="min-w-0 flex-1">
                <div class="text-[13px] font-medium text-ink">外观主题</div>
                <p class="mt-0.5 text-xs text-ink-muted">切换控制台视觉风格</p>
              </div>

              <div
                role="radiogroup"
                aria-label="外观主题选择"
                class="flex shrink-0 flex-wrap items-center gap-2"
              >
                <button
                  v-for="opt in THEME_OPTIONS"
                  :key="opt.id"
                  type="button"
                  role="radio"
                  :aria-checked="activeThemeChoice === opt.id"
                  class="inline-flex h-8 shrink-0 cursor-pointer items-center gap-2 whitespace-nowrap rounded-md border px-2.5 text-xs font-medium transition-colors"
                  :class="
                    activeThemeChoice === opt.id
                      ? 'border-foreground bg-muted/60 text-ink ring-1 ring-foreground/15'
                      : 'border-border bg-card text-ink-2 hover:border-[var(--ds-gray-alpha-600)] hover:text-ink'
                  "
                  @click="themeStore.selectTheme(opt.id)"
                >
                  <span
                    class="inline-flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded-full border"
                    :style="{ backgroundColor: opt.dotCanvas, borderColor: opt.dotBorder }"
                    aria-hidden="true"
                  >
                    <span
                      class="h-1.5 w-1.5 rounded-full"
                      :style="{ backgroundColor: opt.dotPrimary }"
                    />
                  </span>
                  <span>{{ opt.name }}</span>
                  <Check
                    v-if="activeThemeChoice === opt.id"
                    class="h-3 w-3 shrink-0 text-ink"
                    aria-hidden="true"
                  />
                </button>
              </div>
            </div>

            <!-- Row 2: 默认探针上报地址 -->
            <div class="space-y-2.5 py-3.5 first:pt-0.5 last:pb-0.5">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="min-w-0 flex-1">
                  <div class="flex flex-wrap items-center gap-2">
                    <span class="text-[13px] font-medium text-ink">默认探针上报地址</span>
                    <Badge
                      v-if="onboardingStatus?.probeServerUrlIsPlaceholder"
                      variant="warn"
                      size="xs"
                      class="shrink-0 whitespace-nowrap"
                    >
                      待配置
                    </Badge>
                  </div>
                  <p class="mt-0.5 text-xs text-ink-muted">新增远端主机时自动填入</p>
                </div>
              </div>

              <div class="flex flex-wrap items-center gap-2">
                <Input
                  v-model="probeUrlDraft"
                  size="sm"
                  class="font-mono-num min-w-[200px] flex-1"
                  placeholder="http://203.0.113.10:19114"
                  @input="probeUrlTouched = true"
                />
                <Button
                  size="xs"
                  class="shrink-0 whitespace-nowrap"
                  :disabled="probeUrlSaving"
                  @click="handleSaveProbeServerUrl"
                >
                  <Loader2 v-if="probeUrlSaving" class="h-3 w-3 animate-spin" />
                  <span>{{ probeUrlSaving ? '保存中…' : '保存地址' }}</span>
                </Button>
              </div>

              <p v-if="probeUrlError" class="text-[11.5px] text-status-danger">
                {{ probeUrlError }}
              </p>
              <p v-else-if="probeUrlSavedMsg" class="text-[11.5px] text-status-ok">
                {{ probeUrlSavedMsg }}
              </p>
            </div>

            <!-- Row 3: 初始化引导 -->
            <div class="flex flex-wrap items-center justify-between gap-3 py-3.5 first:pt-0.5 last:pb-0.5">
              <div class="min-w-0 flex-1">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="text-[13px] font-medium text-ink">初始化引导</span>
                  <Badge
                    :variant="onboardingStatus?.completed ? 'ok' : 'warn'"
                    size="xs"
                    class="shrink-0 whitespace-nowrap"
                  >
                    {{ onboardingStatus?.completed ? '已完成' : '未完成' }}
                  </Badge>
                </div>
                <p class="mt-0.5 text-xs text-ink-muted">以浏览模式重温首次接入步骤，不影响现有数据</p>
              </div>

              <Button
                size="xs"
                variant="outline"
                class="shrink-0 whitespace-nowrap"
                @click="emit('open-onboarding')"
              >
                <Rocket class="h-3 w-3" />
                <span>重新打开引导</span>
              </Button>
            </div>
          </div>
        </InkCard>
      </section>

      <!-- ==================== Group 2: 安全与凭据 ==================== -->
      <section v-else-if="section === 'security'" aria-labelledby="settings-security-heading" class="space-y-3">
        <div>
          <h2 id="settings-security-heading" class="font-hand text-[15px] font-semibold tracking-tight text-ink">
            安全与凭据
          </h2>
          <p class="mt-0.5 text-xs text-ink-muted">
            控制面访问密钥与主控 SSH 授权公钥
          </p>
        </div>

        <InkCard seed="settings-group-security" density="crisp" padding="md">
          <div class="divide-y divide-border/60">
            <!-- Row 1: 管理密钥 -->
            <div class="space-y-3 py-3.5 first:pt-0.5 last:pb-0.5">
              <div class="flex flex-wrap items-center justify-between gap-3">
                <div class="min-w-0 flex-1">
                  <div class="flex flex-wrap items-center gap-2">
                    <span class="text-[13px] font-medium text-ink">管理密钥</span>
                    <Badge
                      :variant="onboardingStatus?.adminKeySource === 'db' ? 'ok' : 'secondary'"
                      size="xs"
                      class="shrink-0 whitespace-nowrap"
                    >
                      {{ adminKeySourceLabel }}
                    </Badge>
                  </div>
                  <p class="mt-0.5 text-xs text-ink-muted">
                    <template v-if="onboardingStatus?.adminKeyUpdatedAt">
                      最近更新于 {{ formatFullLocalTime(onboardingStatus.adminKeyUpdatedAt) }}
                    </template>
                    <template v-else>
                      用于登录主控面板与调用管理接口
                    </template>
                  </p>
                </div>

                <Button
                  size="xs"
                  variant="outline"
                  class="shrink-0 whitespace-nowrap"
                  @click="adminKeyFormOpen ? closeAdminKeyForm() : (adminKeyFormOpen = true)"
                >
                  <KeyRound class="h-3 w-3" />
                  <span>{{ adminKeyFormOpen ? '收起' : '修改管理密钥' }}</span>
                </Button>
              </div>

              <!-- Expanded compact rotation form -->
              <div
                v-if="adminKeyFormOpen"
                class="space-y-3 rounded-lg border border-border/80 bg-muted/20 p-3"
              >
                <div v-if="onboardingStatus?.adminKeySource !== 'none'" class="space-y-1">
                  <label for="settings-cur-key" class="block text-[11.5px] font-medium text-ink">
                    当前管理密钥
                  </label>
                  <div class="relative">
                    <Input
                      id="settings-cur-key"
                      v-model="currentAdminKeyDraft"
                      size="sm"
                      :type="showCurrentAdminKey ? 'text' : 'password'"
                      class="font-mono-num pr-8"
                      autocomplete="current-password"
                      placeholder="输入当前生效的管理密钥"
                    />
                    <button
                      type="button"
                      class="absolute right-2 top-1/2 -translate-y-1/2 cursor-pointer text-muted-foreground hover:text-foreground"
                      @click="showCurrentAdminKey = !showCurrentAdminKey"
                    >
                      <EyeOff v-if="showCurrentAdminKey" class="h-3.5 w-3.5" />
                      <Eye v-else class="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>

                <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                  <div class="space-y-1">
                    <label for="settings-new-key" class="block text-[11.5px] font-medium text-ink">
                      新管理密钥（≥ 8 位）
                    </label>
                    <div class="relative">
                      <Input
                        id="settings-new-key"
                        v-model="newAdminKeyDraft"
                        size="sm"
                        :type="showNewAdminKey ? 'text' : 'password'"
                        class="font-mono-num pr-8"
                        autocomplete="new-password"
                        placeholder="输入新管理密钥"
                      />
                      <button
                        type="button"
                        class="absolute right-2 top-1/2 -translate-y-1/2 cursor-pointer text-muted-foreground hover:text-foreground"
                        @click="showNewAdminKey = !showNewAdminKey"
                      >
                        <EyeOff v-if="showNewAdminKey" class="h-3.5 w-3.5" />
                        <Eye v-else class="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>

                  <div class="space-y-1">
                    <label for="settings-confirm-key" class="block text-[11.5px] font-medium text-ink">
                      确认新管理密钥
                    </label>
                    <Input
                      id="settings-confirm-key"
                      v-model="confirmAdminKeyDraft"
                      size="sm"
                      :type="showNewAdminKey ? 'text' : 'password'"
                      class="font-mono-num"
                      autocomplete="new-password"
                      placeholder="再次输入新密钥"
                    />
                  </div>
                </div>

                <p class="text-[11px] leading-relaxed text-ink-muted">
                  新密钥以 PBKDF2-SHA256 哈希存于数据库并覆盖
                  <code class="font-mono-num text-ink">.env</code>，保存后自动刷新当前会话。遗忘时可在
                  <code class="font-mono-num text-ink">.env</code>
                  设置
                  <code class="font-mono-num text-ink">OHP_FORCE_ENV_ADMIN_KEY=true</code>
                  紧急回退。
                </p>

                <div class="flex flex-wrap items-center justify-end gap-2">
                  <Button size="xs" variant="ghost" @click="closeAdminKeyForm">
                    取消
                  </Button>
                  <Button
                    size="xs"
                    class="shrink-0 whitespace-nowrap"
                    :disabled="adminKeySaving"
                    @click="handleRotateAdminKey"
                  >
                    <Loader2 v-if="adminKeySaving" class="h-3 w-3 animate-spin" />
                    <span>{{ adminKeySaving ? '保存中…' : '保存新密钥' }}</span>
                  </Button>
                </div>
              </div>

              <p v-if="adminKeyError" class="text-[11.5px] text-status-danger">
                {{ adminKeyError }}
              </p>
              <p v-else-if="adminKeySavedMsg" class="text-[11.5px] text-status-ok">
                {{ adminKeySavedMsg }}
              </p>
            </div>

            <!-- Row 2: 主控专用 SSH 公钥 -->
            <div class="flex flex-wrap items-center justify-between gap-3 py-3.5 first:pt-0.5 last:pb-0.5">
              <div class="min-w-0 flex-1">
                <div class="text-[13px] font-medium text-ink">主控专用 SSH 公钥</div>
                <p
                  v-if="masterPubkeyPreview"
                  class="font-mono-num mt-0.5 truncate text-[11.5px] text-ink-muted"
                  :title="kernelInfo?.masterPublicKey"
                >
                  {{ masterPubkeyPreview }}
                </p>
                <p v-else class="mt-0.5 text-xs text-ink-muted">
                  用于在被管主机追加主控免密授权公钥
                </p>
              </div>

              <Button
                v-if="kernelInfo?.addPubkeyCommand"
                size="xs"
                :variant="copiedPubkey ? 'default' : 'outline'"
                class="shrink-0 whitespace-nowrap"
                @click="emit('copy-pubkey')"
              >
                <Check v-if="copiedPubkey" class="h-3 w-3" />
                <Copy v-else class="h-3 w-3" />
                <span>{{ copiedPubkey ? '已复制' : '复制公钥' }}</span>
              </Button>
              <Badge v-else variant="muted" size="xs" class="shrink-0 whitespace-nowrap">
                未生成
              </Badge>
            </div>
          </div>
        </InkCard>
      </section>

      <!-- ==================== Group 3: Claude AI 与权限 ==================== -->
      <section
        v-else-if="section === 'ai'"
        id="claude"
        aria-labelledby="settings-ai-heading"
        class="scroll-mt-16 space-y-3"
      >
        <div>
          <h2 id="settings-ai-heading" class="font-hand text-[15px] font-semibold tracking-tight text-ink">
            Claude AI 与权限
          </h2>
          <p class="mt-0.5 text-xs text-ink-muted">
            模型接口、能力权限矩阵与命令 / 目录白名单管理
          </p>
        </div>

        <ClaudePermissionsCenter />
      </section>

      <!-- ==================== Group 4: 版本与系统 ==================== -->
      <section v-else aria-labelledby="settings-updates-heading" class="space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-2">
            <h2 id="settings-updates-heading" class="font-hand text-[15px] font-semibold tracking-tight text-ink">
              版本与系统
            </h2>
            <Badge
              v-if="updateStore.hasMasterUpdate.value"
              variant="warn"
              size="xs"
              class="shrink-0 whitespace-nowrap"
            >
              发现新版本 v{{ updateStore.latestVersion.value }}
            </Badge>
            <Badge
              v-else-if="updateStore.outdatedProbeCount.value > 0"
              variant="warn"
              size="xs"
              class="shrink-0 whitespace-nowrap"
            >
              {{ updateStore.outdatedProbeCount.value }} 台探针可更新
            </Badge>
            <Badge
              v-else-if="updateStore.hasCheckedOnce.value && !updateStore.updateInfo.value?.checkError"
              variant="ok"
              size="xs"
              class="shrink-0 whitespace-nowrap"
            >
              已是最新
            </Badge>
          </div>

          <Button
            size="xs"
            variant="outline"
            class="shrink-0 whitespace-nowrap"
            :disabled="updateStore.isChecking.value"
            @click="updateStore.checkUpdates(true)"
          >
            <RefreshCw
              class="h-3 w-3"
              :class="updateStore.isChecking.value ? 'animate-spin' : ''"
            />
            <span>{{ updateStore.isChecking.value ? '检查中…' : '检查更新' }}</span>
          </Button>
        </div>

        <!-- Unified Version & Updates Card -->
        <InkCard seed="settings-group-updates" density="crisp" padding="md">
          <div class="divide-y divide-border/60">
            <!-- Row 1: 控制面版本 -->
            <div class="flex flex-wrap items-center justify-between gap-3 py-3.5 first:pt-0.5 last:pb-0.5">
              <div class="min-w-0 flex-1 space-y-1">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="text-[13px] font-medium text-ink">控制面版本</span>
                  <Badge
                    :variant="updateStore.updateInfo.value?.canSelfUpgrade ? 'ok' : 'secondary'"
                    size="xs"
                    class="shrink-0 whitespace-nowrap"
                  >
                    {{ updateStore.updateInfo.value?.canSelfUpgrade ? '一键更新就绪' : '手动更新模式' }}
                  </Badge>
                </div>

                <div class="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-xs text-ink-muted">
                  <span>
                    当前
                    <strong class="font-mono-num text-ink">
                      v{{ updateStore.currentVersion.value || kernelInfo?.version || '—' }}
                    </strong>
                  </span>
                  <template v-if="updateStore.hasMasterUpdate.value && updateStore.latestVersion.value">
                    <span class="text-ink-faint">·</span>
                    <span>
                      最新
                      <strong class="font-mono-num text-status-warn">
                        v{{ updateStore.latestVersion.value }}
                      </strong>
                    </span>
                  </template>
                  <template v-if="updateStore.updateInfo.value?.checkedAt && !updateStore.updateInfo.value?.checkError">
                    <span class="text-ink-faint">·</span>
                    <span class="text-[11px] text-ink-faint">
                      检查于 {{ formatFullLocalTime(updateStore.updateInfo.value.checkedAt) }}
                    </span>
                  </template>
                </div>

                <p
                  v-if="updateStore.updateInfo.value?.checkDisabled"
                  class="text-[11px] text-ink-muted"
                >
                  已关闭联网检查（OHP_UPDATE_CHECK_DISABLED），仍可打开手动更新说明。
                </p>
                <p
                  v-else-if="updateStore.updateInfo.value?.checkError || updateStore.checkRequestError.value"
                  class="text-[11px] text-status-warn"
                >
                  版本检查暂不可用：{{ updateStore.updateInfo.value?.checkError || updateStore.checkRequestError.value }}
                </p>
              </div>

              <div class="flex shrink-0 flex-wrap items-center gap-2">
                <Button
                  size="xs"
                  :variant="updateStore.hasMasterUpdate.value ? 'default' : 'outline'"
                  class="shrink-0 whitespace-nowrap"
                  @click="updateStore.openMasterUpdateDialog()"
                >
                  <Sparkles class="h-3 w-3" />
                  <span>
                    {{
                      updateStore.hasMasterUpdate.value
                        ? `立即更新至 v${updateStore.latestVersion.value}`
                        : '一键更新 / 部署'
                    }}
                  </span>
                </Button>
                <a
                  v-if="updateStore.updateInfo.value?.releaseUrl"
                  :href="updateStore.updateInfo.value.releaseUrl"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="inline-flex shrink-0 items-center gap-1 whitespace-nowrap text-xs font-medium text-ink-muted transition-colors hover:text-ink"
                >
                  <span>Release 说明</span>
                  <ExternalLink class="h-3 w-3" />
                </a>
              </div>
            </div>

            <!-- Row 2: 受管主机探针 -->
            <div class="space-y-2.5 py-3.5 first:pt-0.5 last:pb-0.5">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex min-w-0 flex-wrap items-center gap-2">
                  <span class="text-[13px] font-medium text-ink">受管主机探针</span>
                  <Badge variant="secondary" size="xs" mono class="shrink-0 whitespace-nowrap">
                    主控内置 v{{ updateStore.updateInfo.value?.embeddedProbeVersion || '—' }}
                  </Badge>
                </div>

                <Button
                  v-if="eligibleBatchProbeCount > 0"
                  size="xs"
                  class="shrink-0 whitespace-nowrap"
                  :disabled="updateStore.batchUpgradingProbes.value"
                  @click="handleBatchUpgradeProbes"
                >
                  <Loader2
                    v-if="updateStore.batchUpgradingProbes.value"
                    class="h-3 w-3 animate-spin"
                  />
                  <Sparkles v-else class="h-3 w-3" />
                  <span>
                    {{
                      updateStore.batchUpgradingProbes.value
                        ? '批量升级中…'
                        : `一键升级全部 (${eligibleBatchProbeCount})`
                    }}
                  </span>
                </Button>
              </div>

              <div
                v-if="updateStore.outdatedProbes.value.length === 0"
                class="flex items-center gap-2 rounded-md border border-border/70 bg-muted/20 px-3 py-2 text-xs text-status-ok"
              >
                <CheckCircle2 class="h-3.5 w-3.5 shrink-0" />
                <span>所有主机探针已同步</span>
              </div>

              <div v-else class="max-h-48 space-y-1.5 overflow-y-auto pr-0.5">
                <div
                  v-for="host in updateStore.outdatedProbes.value"
                  :key="host.hostId"
                  class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border/80 bg-background/75 px-3 py-2 text-xs"
                >
                  <div class="min-w-0 flex-1">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <span class="truncate font-medium text-ink">{{ host.hostName }}</span>
                      <Badge
                        :variant="host.sshConfigured ? 'ok' : 'secondary'"
                        size="xs"
                        class="shrink-0 whitespace-nowrap"
                      >
                        {{ host.sshConfigured ? 'SSH 就绪' : '手动' }}
                      </Badge>
                    </div>
                    <p class="font-mono-num mt-0.5 text-[11px] text-ink-muted">
                      {{ host.currentVersion || 'unknown' }} → v{{ host.targetVersion }}
                    </p>
                  </div>

                  <Button
                    size="xs"
                    variant="outline"
                    class="shrink-0 whitespace-nowrap"
                    :disabled="updateStore.isProbeUpgrading(host.hostId)"
                    @click="updateStore.openProbeUpgradeDialog(host)"
                  >
                    <Loader2
                      v-if="updateStore.isProbeUpgrading(host.hostId)"
                      class="h-3 w-3 animate-spin"
                    />
                    <span>{{ updateStore.isProbeUpgrading(host.hostId) ? '升级中…' : '升级' }}</span>
                  </Button>
                </div>
              </div>
            </div>
          </div>
        </InkCard>

        <!-- Data Retention & Storage Card -->
        <InkCard seed="settings-group-retention" density="crisp" padding="md">
          <div class="space-y-3.5">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex items-center gap-2">
                <Database class="h-4 w-4 text-ink-muted" aria-hidden="true" />
                <span class="text-[13px] font-medium text-ink">数据保留与存储</span>
                <Badge
                  v-if="kernelInfo"
                  :variant="kernelInfo.metricRetentionSource === 'db' ? 'secondary' : 'outline'"
                  size="xs"
                  class="shrink-0 whitespace-nowrap"
                >
                  {{ kernelInfo.metricRetentionSource === 'db' ? '界面自定义' : '环境变量默认' }}
                </Badge>
              </div>
              <Button
                size="xs"
                variant="outline"
                class="shrink-0 whitespace-nowrap"
                :disabled="!kernelInfo || effectiveRetentionDays <= 0 || pruningSnapshots"
                @click="pruneDialogOpen = true"
              >
                <Loader2 v-if="pruningSnapshots" class="h-3 w-3 animate-spin" />
                <Trash2 v-else class="h-3 w-3" />
                <span>{{ pruningSnapshots ? '清理中…' : '立即清理过期采样' }}</span>
              </Button>
            </div>

            <dl
              v-if="kernelInfo"
              class="grid grid-cols-1 gap-2 rounded-md border border-border/70 bg-muted/20 px-3 py-2.5 text-xs sm:grid-cols-3"
            >
              <div class="min-w-0">
                <dt class="text-[11px] text-ink-faint">数据库总大小</dt>
                <dd class="font-mono-num mt-0.5 font-medium text-ink">
                  {{ formatStorageBytes(kernelInfo.databaseSizeBytes) }}
                </dd>
              </div>
              <div class="min-w-0">
                <dt class="text-[11px] text-ink-faint">历史采样表</dt>
                <dd class="font-mono-num mt-0.5 font-medium text-ink">
                  {{ formatStorageBytes(kernelInfo.metricTableSizeBytes) }}
                  <span class="text-[11px] font-normal text-ink-muted">
                    ({{ kernelInfo.metricSnapshotRows.toLocaleString() }} 条)
                  </span>
                </dd>
              </div>
              <div class="min-w-0">
                <dt class="text-[11px] text-ink-faint">自动清理策略</dt>
                <dd class="font-mono-num mt-0.5 font-medium text-ink">
                  {{
                    effectiveRetentionDays > 0
                      ? `保留 ${effectiveRetentionDays} 天（每小时分批清理）`
                      : '已关闭（永久保留）'
                  }}
                </dd>
              </div>
            </dl>

            <div class="flex flex-wrap items-center justify-between gap-2.5 pt-0.5">
              <div class="min-w-0 flex-1 space-y-0.5">
                <div class="text-xs font-medium text-ink">历史采样保留天数</div>
                <p class="text-[11px] text-ink-muted">
                  定期清理超期监控采样以控制磁盘占用，始终保留每台主机的最新快照（含断联主机）。
                </p>
              </div>
              <div class="flex shrink-0 items-center gap-2">
                <Select
                  :model-value="retentionDraft"
                  :options="retentionSelectOptions"
                  size="sm"
                  aria-label="选择历史采样保留天数"
                  class="min-w-[172px]"
                  @update:model-value="
                    (val) => {
                      retentionDraft = val
                      retentionTouched = true
                      retentionError = null
                      retentionFeedback = null
                    }
                  "
                />
                <Button
                  size="xs"
                  :disabled="!retentionDirty || retentionSaving"
                  class="shrink-0 whitespace-nowrap"
                  @click="handleSaveMetricRetention"
                >
                  <Loader2 v-if="retentionSaving" class="h-3 w-3 animate-spin" />
                  <span>{{ retentionSaving ? '保存中…' : '保存' }}</span>
                </Button>
              </div>
            </div>

            <p v-if="retentionError" class="text-[11px] text-status-danger">
              {{ retentionError }}
            </p>
            <p v-else-if="retentionFeedback" class="text-[11px] text-status-ok">
              {{ retentionFeedback }}
            </p>
          </div>
        </InkCard>

        <Dialog
          :open="pruneDialogOpen"
          title="确认清理过期历史采样"
          :description="`将立即删除超过 ${effectiveRetentionDays} 天的历史监控采样记录。每台主机的最新快照会始终保留，断联主机状态不受影响。`"
          tone="warn"
          size="sm"
          confirm-text="确认清理"
          :confirm-loading="pruningSnapshots"
          audit-note="该操作将写入系统操作记录。"
          @update:open="pruneDialogOpen = $event"
          @confirm="handleConfirmPruneSnapshots"
        >
          <p class="text-xs leading-relaxed text-ink-2">
            当前历史采样表共有
            <strong class="font-mono-num text-ink">{{ (kernelInfo?.metricSnapshotRows ?? 0).toLocaleString() }}</strong>
            条记录（占 <strong class="font-mono-num text-ink">{{ formatStorageBytes(kernelInfo?.metricTableSizeBytes) }}</strong>）。清理按小批次执行，不会中断探针上报或面板访问。
          </p>
        </Dialog>

        <!-- Compact Runtime Info Readout (low-frequency diagnostic) -->
        <InkCard seed="settings-group-runtime" density="subtle" padding="sm">
          <div class="space-y-2">
            <div class="text-xs font-medium text-ink-muted">运行信息</div>
            <dl
              v-if="kernelInfo"
              class="grid grid-cols-1 gap-x-6 gap-y-2 text-xs sm:grid-cols-2 lg:grid-cols-4"
            >
              <div class="min-w-0">
                <dt class="text-[11px] text-ink-faint">服务监听地址</dt>
                <dd class="font-mono-num mt-0.5 truncate font-medium text-ink">
                  {{ kernelInfo.listenAddr || '—' }}
                </dd>
              </div>
              <div class="min-w-0">
                <dt class="text-[11px] text-ink-faint">心跳 · 旧样本 · 断联</dt>
                <dd class="font-mono-num mt-0.5 whitespace-nowrap font-medium text-ink">
                  {{ kernelInfo.reportIntervalSec }}s · {{ kernelInfo.staleThresholdSec }}s · {{ kernelInfo.disconnectThresholdSec }}s
                </dd>
              </div>
              <div class="min-w-0">
                <dt class="text-[11px] text-ink-faint">历史采样保留</dt>
                <dd class="font-mono-num mt-0.5 whitespace-nowrap font-medium text-ink">
                  {{ effectiveRetentionDays > 0 ? `${effectiveRetentionDays} 天` : '不自动清理' }}
                </dd>
              </div>
              <div class="min-w-0">
                <dt class="text-[11px] text-ink-faint">探针包架构</dt>
                <dd class="font-mono-num mt-0.5 whitespace-nowrap font-medium text-ink">
                  {{ kernelArchSummary }}
                </dd>
              </div>
            </dl>
            <p v-else class="text-xs text-ink-muted">
              暂未获取到服务运行信息。
            </p>
          </div>
        </InkCard>
      </section>
    </div>
  </div>
</template>
