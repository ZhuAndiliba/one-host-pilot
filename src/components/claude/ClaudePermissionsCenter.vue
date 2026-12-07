<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  AlertTriangle,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Clock,
  FolderOpen,
  Globe,
  Info,
  Layers,
  LayoutGrid,
  Loader2,
  Lock,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Search,
  Server,
  Settings2,
  ShieldAlert,
  ShieldBan,
  ShieldCheck,
  SlidersHorizontal,
  Terminal,
  Trash2,
  Wrench,
  X,
  XCircle,
} from 'lucide-vue-next'
import { InkCard } from '@/components/looseleaf'
import { Badge, Button, Input, Switch } from '@/components/ui'
import { claudeApi } from '@/lib/claudeApi'
import {
  computeRemainingSeconds,
  formatRemainingCountdown,
  useClaudeStore,
  useSecondTicker,
} from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { useThemeStore } from '@/stores/theme'
import type {
  ClaudeBuiltinCommandItem,
  ClaudeCommandRuleAction,
  ClaudeCommandRuleDTO,
  ClaudeCommandRuleTestResult,
  ClaudeHostPolicyDTO,
  ClaudePermissionTier,
  ClaudePermissionsOverviewDTO,
  ClaudeReadonlyRootItem,
  ClaudeToolDomainGroup,
  ClaudeToolPermissionItem,
  ClaudeToolPolicyMode,
  ClaudeToolPolicyUpdateItem,
} from '@/types/claude'

type PermissionsTab = 'overview' | 'matrix' | 'rules'

const claudeStore = useClaudeStore()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()
const { isLooseleaf } = useThemeStore()
const nowMs = useSecondTicker()

const onePanelPluginEnabled = computed(() => pluginStore.isEnabled('one-panel'))

const activeTab = ref<PermissionsTab>('overview')

// Permissions overview state
const overview = ref<ClaudePermissionsOverviewDTO | null>(null)
const loadingOverview = ref(false)
const overviewError = ref<string | null>(null)

// Tab 1: Host tier quick switcher state
const hostSearch = ref('')
const savingHostId = ref<string | null>(null)
const disablingDebugHostId = ref<string | null>(null)

// Tab 2: Tool permission matrix state
type MatrixFilter = 'all' | 'sensitive' | 'overridden'
const toolSearch = ref('')
const matrixFilter = ref<MatrixFilter>('all')
const expandedDomains = ref<Record<string, boolean>>({
  host_ops: true,
  dns: true,
  bt_panel: true,
  ssh: true,
  host_read: false,
})
const savingToolKeys = ref<Record<string, boolean>>({})
const savingDomainId = ref<string | null>(null)
const resettingTools = ref(false)
const confirmResetTools = ref(false)

// Tab 3: Command & directory allowlist state
const testCmdInput = ref('')
const testingRule = ref(false)
const testResult = ref<ClaudeCommandRuleTestResult | null>(null)
const testError = ref<string | null>(null)

const newAllowPattern = ref('')
const newAllowAction = ref<'allow_auto' | 'require_confirm'>('allow_auto')
const newAllowNote = ref('')
const addingAllowRule = ref(false)

const newRootPath = ref('')
const addingRoot = ref(false)

const newDenyPattern = ref('')
const newDenyNote = ref('')
const addingDenyRule = ref(false)

const busyRuleKey = ref<string | null>(null)
const resettingRules = ref(false)
const confirmResetRules = ref(false)
const showBuiltinCommands = ref(true)
const ruleActionError = ref<string | null>(null)

const HOST_TIER_OPTIONS: ReadonlyArray<{
  value: ClaudePermissionTier
  label: string
  hint: string
}> = [
  { value: 'disabled', label: '禁用', hint: '禁止 AI 查看或操作此主机' },
  { value: 'read_only', label: '只读', hint: '仅允许只读排查，SSH 严格受命令/目录白名单约束' },
  {
    value: 'confirm_write',
    label: '审批写入',
    hint: 'SSH 排查走命令/目录白名单；容器、配置与面板写入均需弹窗审批',
  },
  {
    value: 'full_access',
    label: '完全托管',
    hint: '免审批写入并常开 SSH 调试，不走命令白名单，仅受安全红线与自定义黑名单约束',
  },
]

const TOOL_MODE_OPTIONS: ReadonlyArray<{
  value: ClaudeToolPolicyMode
  label: string
}> = [
  { value: 'auto', label: '自动' },
  { value: 'confirm', label: '审批' },
  { value: 'deny', label: '禁用' },
]

const SAMPLE_TEST_COMMANDS = ['pm2 list', 'nginx -s reload', 'df -h', 'cat /etc/shadow'] as const

const config = computed(() => claudeStore.config.value)
const policies = computed(() => claudeStore.policies.value)
const globalKillSwitch = computed(() => Boolean(claudeStore.config.value?.globalWriteKillSwitch))
const togglingKillSwitch = computed(() => claudeStore.togglingKillSwitch.value)

const summary = computed(
  () =>
    overview.value?.summary ?? {
      totalTools: 0,
      autoTools: 0,
      confirmTools: 0,
      deniedTools: 0,
      customAllowCount: 0,
      customRootCount: 0,
      customDenyCount: 0,
    },
)

const totalCustomRulesCount = computed(
  () => summary.value.customAllowCount + summary.value.customRootCount + summary.value.customDenyCount,
)

const filteredPolicies = computed(() => {
  const q = hostSearch.value.trim().toLowerCase()
  if (!q) return policies.value
  return policies.value.filter(
    (p) =>
      p.hostName.toLowerCase().includes(q) ||
      p.hostId.toLowerCase().includes(q) ||
      (p.hostNote && p.hostNote.toLowerCase().includes(q)),
  )
})

const DOMAIN_PRIORITY_ORDER: Readonly<Record<string, number>> = {
  host_ops: 0,
  dns: 1,
  bt_panel: 2,
  one_panel: 3,
  ssh: 4,
  host_read: 5,
}

const MATRIX_FILTER_OPTIONS: ReadonlyArray<{
  value: MatrixFilter
  label: string
}> = [
  { value: 'all', label: '全部' },
  { value: 'sensitive', label: '仅写操作与调试' },
  { value: 'overridden', label: '已自定义' },
]

const filteredDomains = computed<ClaudeToolDomainGroup[]>(() => {
  const domains = overview.value?.domains ?? []
  const q = toolSearch.value.trim().toLowerCase()
  const filter = matrixFilter.value

  return [...domains]
    .sort((a, b) => (DOMAIN_PRIORITY_ORDER[a.id] ?? 99) - (DOMAIN_PRIORITY_ORDER[b.id] ?? 99))
    .map((group) => ({
      ...group,
      tools: group.tools.filter((t) => {
        if (filter === 'sensitive' && t.category === 'read') return false
        if (filter === 'overridden' && !t.overridden) return false
        if (!q) return true
        return (
          t.label.toLowerCase().includes(q) ||
          t.name.toLowerCase().includes(q) ||
          t.description.toLowerCase().includes(q)
        )
      }),
    }))
    .filter((group) => group.tools.length > 0)
})

function isDomainExpanded(domainId: string): boolean {
  if (toolSearch.value.trim() !== '' || matrixFilter.value !== 'all') return true
  if (domainId in expandedDomains.value) return Boolean(expandedDomains.value[domainId])
  if (domainId === 'one_panel') return onePanelPluginEnabled.value
  return domainId !== 'host_read'
}

function toggleDomainExpanded(domainId: string) {
  const currentlyOpen = isDomainExpanded(domainId)
  expandedDomains.value = {
    ...expandedDomains.value,
    [domainId]: !currentlyOpen,
  }
}

function domainSummaryText(group: ClaudeToolDomainGroup): string {
  const total = group.tools.length
  if (total === 0) return '0 项'
  let auto = 0
  let confirm = 0
  let deny = 0
  for (const t of group.tools) {
    if (t.effectiveMode === 'auto') auto += 1
    else if (t.effectiveMode === 'confirm') confirm += 1
    else deny += 1
  }
  if (auto === total) return `${total} 项 · 全部自动`
  if (confirm === total) return `${total} 项 · 全部审批`
  if (deny === total) return `${total} 项 · 全部禁用`
  const parts: string[] = []
  if (auto > 0) parts.push(`${auto} 自动`)
  if (confirm > 0) parts.push(`${confirm} 审批`)
  if (deny > 0) parts.push(`${deny} 禁用`)
  return `${total} 项 · ${parts.join(' · ')}`
}

const groupedBuiltinCommands = computed(() => {
  const map = new Map<string, ClaudeBuiltinCommandItem[]>()
  for (const item of overview.value?.builtinCommands ?? []) {
    const grp = item.group || '通用'
    const bucket = map.get(grp)
    if (bucket) {
      bucket.push(item)
    } else {
      map.set(grp, [item])
    }
  }
  return Array.from(map.entries()).map(([group, items]) => ({ group, items }))
})

const builtinCommandStats = computed(() => {
  const list = overview.value?.builtinCommands ?? []
  const enabled = list.filter((c) => c.enabled).length
  return { total: list.length, enabled, disabled: list.length - enabled }
})

const readonlyRootStats = computed(() => {
  const list = overview.value?.readonlyRoots ?? []
  const enabled = list.filter((r) => r.enabled).length
  return { total: list.length, enabled }
})

function domainIcon(domainId: string) {
  switch (domainId) {
    case 'host_read':
      return Server
    case 'host_ops':
      return Wrench
    case 'dns':
      return Globe
    case 'bt_panel':
      return Layers
    case 'one_panel':
      return LayoutGrid
    case 'ssh':
      return Terminal
    default:
      return SlidersHorizontal
  }
}

function debugRemainingFor(policy: ClaudeHostPolicyDTO): number {
  return computeRemainingSeconds(
    policy.debugShellExpiresAt,
    policy.debugShellRemainingSec,
    nowMs.value,
  )
}

function hostTierDescription(policy: ClaudeHostPolicyDTO): string {
  switch (policy.permissionTier) {
    case 'disabled':
      return '禁止 AI 查看或操作此主机。'
    case 'read_only':
      return '仅允许只读排查，SSH 严格受命令/目录白名单约束。'
    case 'confirm_write':
      return 'SSH 排查走命令/目录白名单；容器、配置与面板写入均需弹窗审批。'
    case 'full_access':
      return globalKillSwitch.value
        ? '全局写急停已开启，当前已降级为白名单只读保护。'
        : '免审批写入并常开 SSH 调试，不走命令白名单，仅受安全红线与自定义黑名单约束（能力矩阵设为「审批/禁用」的工具仍生效）。'
  }
}

const allowlistScopeBanner = computed<{
  tone: 'warn' | 'info' | 'ok' | 'muted'
  text: string
  actionLabel: string | null
} | null>(() => {
  if (policies.value.length === 0) return null
  const killOn = globalKillSwitch.value
  const whitelistHosts = policies.value.filter((p) => {
    if (p.permissionTier === 'disabled') return false
    if (killOn) return true
    return p.permissionTier === 'read_only' || p.permissionTier === 'confirm_write'
  })
  const fullAccessHosts = killOn
    ? []
    : policies.value.filter((p) => p.permissionTier === 'full_access')
  const activeTotal = whitelistHosts.length + fullAccessHosts.length

  const formatNames = (list: ClaudeHostPolicyDTO[]): string => {
    const names = list.map((h) => h.hostName)
    if (names.length <= 3) return names.join('、')
    return `${names.slice(0, 3).join('、')} 等 ${names.length} 台`
  }

  if (whitelistHosts.length === 0 && fullAccessHosts.length > 0) {
    return {
      tone: 'warn',
      text: `白名单当前未对主机生效（${formatNames(fullAccessHosts)} 均为「完全托管」，仅受安全红线与自定义黑名单约束）`,
      actionLabel: '去切换主机档位',
    }
  }
  if (whitelistHosts.length > 0 && fullAccessHosts.length > 0) {
    return {
      tone: 'info',
      text: `白名单当前对 ${whitelistHosts.length}/${activeTotal} 台主机生效（${formatNames(whitelistHosts)}）；${formatNames(fullAccessHosts)} 为「完全托管」不走白名单`,
      actionLabel: '去调整档位',
    }
  }
  if (whitelistHosts.length > 0 && fullAccessHosts.length === 0) {
    return {
      tone: 'ok',
      text: `白名单当前对全部 ${whitelistHosts.length} 台活跃主机生效${killOn ? '（全局写急停降级保护中）' : ''}`,
      actionLabel: null,
    }
  }
  return {
    tone: 'muted',
    text: `当前全部 ${policies.value.length} 台主机均已设为「禁用」，启用主机接入后将自动应用白名单规则`,
    actionLabel: '去切换主机档位',
  }
})

function hostTierButtonClass(active: boolean, tier: ClaudePermissionTier): string {
  if (!active) {
    return 'text-muted-foreground hover:bg-muted/70 hover:text-foreground'
  }
  switch (tier) {
    case 'disabled':
      return 'bg-muted text-foreground font-semibold shadow-xs'
    case 'read_only':
      return 'bg-[var(--ds-blue-100)] text-[var(--ds-blue-900)] font-semibold shadow-xs'
    case 'confirm_write':
      return 'bg-[var(--ds-amber-100)] text-[var(--ds-amber-900)] font-semibold shadow-xs'
    case 'full_access':
      return 'bg-[var(--ds-purple-100)] text-[var(--ds-purple-900)] font-semibold shadow-xs'
  }
}

function toolModeButtonClass(active: boolean, mode: ClaudeToolPolicyMode): string {
  if (!active) {
    return 'text-muted-foreground hover:bg-muted/70 hover:text-foreground'
  }
  switch (mode) {
    case 'auto':
      return 'bg-status-ok-bg text-status-ok font-semibold shadow-xs'
    case 'confirm':
      return 'bg-status-warn-bg text-status-warn font-semibold shadow-xs'
    case 'deny':
      return 'bg-status-danger-bg text-status-danger font-semibold shadow-xs'
  }
}

function domainSupportsMode(group: ClaudeToolDomainGroup, mode: ClaudeToolPolicyMode): boolean {
  return group.tools.some((t) => t.allowedModes.includes(mode))
}

function isDomainAllInMode(group: ClaudeToolDomainGroup, mode: ClaudeToolPolicyMode): boolean {
  const eligible = group.tools.filter((t) => t.allowedModes.includes(mode))
  return eligible.length > 0 && eligible.every((t) => t.effectiveMode === mode)
}

function testSourceLabel(source: string): string {
  switch (source) {
    case 'redline':
      return 'L0 安全红线'
    case 'custom_deny':
      return '自定义黑名单'
    case 'builtin_allow':
      return '内置只读白名单'
    case 'custom_allow':
      return '自定义命令白名单'
    case 'unmatched':
      return '未命中放行规则'
    default:
      return source || '规则引擎'
  }
}

async function loadOverview(silent = false) {
  if (!silent) loadingOverview.value = true
  overviewError.value = null
  try {
    overview.value = await claudeApi.getPermissions()
  } catch (err) {
    overviewError.value = err instanceof Error ? err.message : '加载 AI 权限矩阵失败'
  } finally {
    loadingOverview.value = false
  }
}

async function refreshAll() {
  await Promise.all([
    loadOverview(),
    claudeStore.loadConfig(true),
    claudeStore.loadPolicies(),
    pluginStore.hasHydrated.value ? Promise.resolve(true) : pluginStore.hydratePlugins(),
  ])
}

async function handleSelectHostTier(policy: ClaudeHostPolicyDTO, tier: ClaudePermissionTier) {
  if (policy.permissionTier === tier || savingHostId.value === policy.hostId) return
  savingHostId.value = policy.hostId
  try {
    await claudeStore.saveHostPolicy(policy.hostId, {
      permissionTier: tier,
      hostNote: policy.hostNote,
    })
  } finally {
    savingHostId.value = null
  }
}

async function handleDisableDebugShell(policy: ClaudeHostPolicyDTO) {
  if (disablingDebugHostId.value === policy.hostId) return
  disablingDebugHostId.value = policy.hostId
  try {
    await claudeStore.toggleHostDebugShell(policy.hostId, false)
  } finally {
    disablingDebugHostId.value = null
  }
}

async function handleSetToolMode(tool: ClaudeToolPermissionItem, mode: ClaudeToolPolicyMode) {
  if (!tool.allowedModes.includes(mode) || tool.effectiveMode === mode) return
  if (savingToolKeys.value[tool.name]) return
  savingToolKeys.value = { ...savingToolKeys.value, [tool.name]: true }
  try {
    overview.value = await claudeApi.updateToolPolicies([{ toolName: tool.name, mode }])
    const modeLabel = mode === 'auto' ? '自动放行' : mode === 'confirm' ? '需审批' : '禁用'
    opsStore.setFeedback('success', `已将「${tool.label}」设为${modeLabel}。`)
  } catch (err) {
    opsStore.setFeedback('error', err instanceof Error ? err.message : '更新能力权限失败')
  } finally {
    const next = { ...savingToolKeys.value }
    delete next[tool.name]
    savingToolKeys.value = next
  }
}

async function handleSetDomainMode(group: ClaudeToolDomainGroup, mode: ClaudeToolPolicyMode) {
  if (savingDomainId.value === group.id) return
  const updates: ClaudeToolPolicyUpdateItem[] = group.tools
    .filter((t) => t.allowedModes.includes(mode) && t.effectiveMode !== mode)
    .map((t) => ({ toolName: t.name, mode }))
  if (updates.length === 0) return

  savingDomainId.value = group.id
  try {
    overview.value = await claudeApi.updateToolPolicies(updates)
    const modeLabel = mode === 'auto' ? '全自动' : mode === 'confirm' ? '全审批' : '全禁用'
    opsStore.setFeedback('success', `已将「${group.label}」中 ${updates.length} 项能力设为${modeLabel}。`)
  } catch (err) {
    opsStore.setFeedback('error', err instanceof Error ? err.message : '批量更新分组权限失败')
  } finally {
    savingDomainId.value = null
  }
}

async function handleResetTools() {
  if (resettingTools.value) return
  resettingTools.value = true
  try {
    overview.value = await claudeApi.resetToolPolicies()
    confirmResetTools.value = false
    opsStore.setFeedback('success', '已恢复全部能力权限为系统默认值。')
  } catch (err) {
    opsStore.setFeedback('error', err instanceof Error ? err.message : '恢复默认权限失败')
  } finally {
    resettingTools.value = false
  }
}

async function handleRunRuleTest(overrideCmd?: string) {
  const cmd = (overrideCmd ?? testCmdInput.value).trim()
  if (!cmd || testingRule.value) return
  if (overrideCmd !== undefined) {
    testCmdInput.value = overrideCmd
  }
  testingRule.value = true
  testError.value = null
  try {
    testResult.value = await claudeApi.testCommandRule(cmd)
  } catch (err) {
    testError.value = err instanceof Error ? err.message : '规则测试请求失败'
  } finally {
    testingRule.value = false
  }
}

async function handleAddCustomAllowRule() {
  const pattern = newAllowPattern.value.trim()
  if (!pattern || addingAllowRule.value) return
  addingAllowRule.value = true
  ruleActionError.value = null
  try {
    overview.value = await claudeApi.createCommandRule({
      ruleType: 'custom_allow_cmd',
      pattern,
      action: newAllowAction.value,
      enabled: true,
      note: newAllowNote.value.trim(),
    })
    newAllowPattern.value = ''
    newAllowNote.value = ''
    opsStore.setFeedback('success', `已添加自定义放行命令「${pattern}」。`)
  } catch (err) {
    ruleActionError.value = err instanceof Error ? err.message : '添加命令白名单失败'
  } finally {
    addingAllowRule.value = false
  }
}

async function handleToggleCustomRuleEnabled(rule: ClaudeCommandRuleDTO, enabled: boolean) {
  if (!rule.id || busyRuleKey.value) return
  busyRuleKey.value = rule.id
  ruleActionError.value = null
  try {
    overview.value = await claudeApi.updateCommandRule(rule.id, { enabled })
  } catch (err) {
    ruleActionError.value = err instanceof Error ? err.message : '更新规则状态失败'
  } finally {
    busyRuleKey.value = null
  }
}

async function handleFlipCustomRuleAction(rule: ClaudeCommandRuleDTO) {
  if (!rule.id || busyRuleKey.value) return
  const nextAction: ClaudeCommandRuleAction =
    rule.action === 'allow_auto' ? 'require_confirm' : 'allow_auto'
  busyRuleKey.value = rule.id
  ruleActionError.value = null
  try {
    overview.value = await claudeApi.updateCommandRule(rule.id, { action: nextAction })
  } catch (err) {
    ruleActionError.value = err instanceof Error ? err.message : '切换放行策略失败'
  } finally {
    busyRuleKey.value = null
  }
}

async function handleDeleteRule(ruleId: string, label?: string) {
  if (!ruleId || busyRuleKey.value) return
  busyRuleKey.value = ruleId
  ruleActionError.value = null
  try {
    overview.value = await claudeApi.deleteCommandRule(ruleId)
    if (label) {
      opsStore.setFeedback('success', `已删除规则「${label}」。`)
    }
  } catch (err) {
    ruleActionError.value = err instanceof Error ? err.message : '删除规则失败'
  } finally {
    busyRuleKey.value = null
  }
}

async function handleToggleBuiltinCommand(cmd: ClaudeBuiltinCommandItem) {
  const key = `builtin:${cmd.name}`
  if (busyRuleKey.value) return
  busyRuleKey.value = key
  ruleActionError.value = null
  const nextEnabled = !cmd.enabled
  try {
    overview.value = await claudeApi.createCommandRule({
      ruleType: 'builtin_cmd_override',
      pattern: cmd.name,
      action: nextEnabled ? 'allow_auto' : 'deny',
      enabled: nextEnabled,
    })
  } catch (err) {
    ruleActionError.value = err instanceof Error ? err.message : `切换内置命令 ${cmd.name} 失败`
  } finally {
    busyRuleKey.value = null
  }
}

async function handleAddReadonlyRoot() {
  const path = newRootPath.value.trim()
  if (!path || addingRoot.value) return
  addingRoot.value = true
  ruleActionError.value = null
  try {
    overview.value = await claudeApi.createCommandRule({
      ruleType: 'readonly_root',
      pattern: path,
      action: 'allow_auto',
      enabled: true,
    })
    newRootPath.value = ''
    opsStore.setFeedback('success', `已添加可读目录「${path}」。`)
  } catch (err) {
    ruleActionError.value = err instanceof Error ? err.message : '添加可读目录失败'
  } finally {
    addingRoot.value = false
  }
}

async function handleToggleReadonlyRoot(root: ClaudeReadonlyRootItem) {
  const key = `root:${root.path}`
  if (busyRuleKey.value) return
  busyRuleKey.value = key
  ruleActionError.value = null
  const nextEnabled = !root.enabled
  try {
    if (root.id) {
      overview.value = await claudeApi.updateCommandRule(root.id, {
        enabled: nextEnabled,
        action: root.builtin ? (nextEnabled ? 'allow_auto' : 'deny') : 'allow_auto',
      })
    } else {
      overview.value = await claudeApi.createCommandRule({
        ruleType: 'readonly_root',
        pattern: root.path,
        action: nextEnabled ? 'allow_auto' : 'deny',
        enabled: nextEnabled,
      })
    }
  } catch (err) {
    ruleActionError.value = err instanceof Error ? err.message : `切换目录 ${root.path} 失败`
  } finally {
    busyRuleKey.value = null
  }
}

async function handleAddCustomDenyRule() {
  const pattern = newDenyPattern.value.trim()
  if (!pattern || addingDenyRule.value) return
  addingDenyRule.value = true
  ruleActionError.value = null
  try {
    overview.value = await claudeApi.createCommandRule({
      ruleType: 'custom_deny',
      pattern,
      action: 'deny',
      enabled: true,
      note: newDenyNote.value.trim(),
    })
    newDenyPattern.value = ''
    newDenyNote.value = ''
    opsStore.setFeedback('success', `已添加自定义拦截规则「${pattern}」。`)
  } catch (err) {
    ruleActionError.value = err instanceof Error ? err.message : '添加自定义黑名单失败'
  } finally {
    addingDenyRule.value = false
  }
}

async function handleResetRules() {
  if (resettingRules.value) return
  resettingRules.value = true
  ruleActionError.value = null
  try {
    overview.value = await claudeApi.resetCommandRules()
    confirmResetRules.value = false
    testResult.value = null
    opsStore.setFeedback('success', '已恢复全部命令与目录白名单为默认配置。')
  } catch (err) {
    ruleActionError.value = err instanceof Error ? err.message : '恢复默认规则失败'
  } finally {
    resettingRules.value = false
  }
}

onMounted(() => {
  void refreshAll()
})
</script>

<template>
  <div class="space-y-4">
    <!-- Top Section Header & Quick Global Actions -->
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div class="min-w-0">
        <div class="flex flex-wrap items-center gap-2">
          <h2 class="text-[16px] font-semibold tracking-tight text-foreground">
            AI 权限与白名单中心
          </h2>
          <Badge v-if="globalKillSwitch" variant="danger" size="xs">
            全局写急停生效中
          </Badge>
          <Badge v-else variant="ok" size="xs">
            策略已托管
          </Badge>
        </div>
        <p class="mt-1 text-[12.5px] text-muted-foreground">
          统一管理主机授权档位、能力权限矩阵与 SSH 命令/目录白名单，所有策略由后端强制执行。
        </p>
      </div>

      <div class="flex flex-wrap items-center gap-2">
        <Button
          type="button"
          :variant="globalKillSwitch ? 'destructive' : 'outline'"
          size="sm"
          :disabled="togglingKillSwitch"
          :title="
            globalKillSwitch
              ? '当前全局 AI 写权限已急停，点击恢复按策略运行'
              : '一键关闭全局 AI 写权限与临时调试，仅保留只读排查'
          "
          @click="claudeStore.toggleGlobalWriteKillSwitch()"
        >
          <Loader2 v-if="togglingKillSwitch" class="h-3.5 w-3.5 animate-spin" />
          <ShieldBan v-else-if="globalKillSwitch" class="h-3.5 w-3.5" />
          <ShieldAlert v-else class="h-3.5 w-3.5" />
          <span>{{ globalKillSwitch ? '已急停 · 点击恢复' : '急停写权限' }}</span>
        </Button>

        <Button
          type="button"
          variant="outline"
          size="sm"
          @click="claudeStore.openSettingsSheet()"
        >
          <Settings2 class="h-3.5 w-3.5" />
          <span>配置模型与接口</span>
        </Button>
      </div>
    </div>

    <!-- Lightweight 3-Tab Sub-Navigation Bar + Summary Strip -->
    <div class="flex flex-wrap items-center justify-between gap-2.5 border-b border-border pb-2.5">
      <div
        role="tablist"
        aria-label="AI 权限中心分区"
        :class="
          isLooseleaf
            ? 'inline-flex flex-wrap items-center gap-1 rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-paper-2/60 p-0.5'
            : 'inline-flex flex-wrap items-center gap-0.5 rounded-[7px] border border-border bg-muted/50 p-0.5'
        "
      >
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'overview'"
          class="inline-flex cursor-pointer items-center gap-1.5 rounded-[5px] px-2.5 py-1 text-[12.5px] transition-colors"
          :class="
            activeTab === 'overview'
              ? 'bg-card font-medium text-foreground shadow-xs'
              : 'text-muted-foreground hover:text-foreground'
          "
          @click="activeTab = 'overview'"
        >
          <ShieldCheck class="h-3.5 w-3.5 shrink-0" />
          <span>概览与主机档位</span>
          <span
            v-if="policies.length > 0"
            class="rounded-full bg-muted px-1.5 py-[1px] font-mono-num text-[10.5px] text-muted-foreground"
          >
            {{ policies.length }}
          </span>
        </button>

        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'matrix'"
          class="inline-flex cursor-pointer items-center gap-1.5 rounded-[5px] px-2.5 py-1 text-[12.5px] transition-colors"
          :class="
            activeTab === 'matrix'
              ? 'bg-card font-medium text-foreground shadow-xs'
              : 'text-muted-foreground hover:text-foreground'
          "
          @click="activeTab = 'matrix'"
        >
          <SlidersHorizontal class="h-3.5 w-3.5 shrink-0" />
          <span>能力权限矩阵</span>
          <span
            v-if="summary.totalTools > 0"
            class="rounded-full bg-muted px-1.5 py-[1px] font-mono-num text-[10.5px] text-muted-foreground"
          >
            {{ summary.totalTools }}
          </span>
        </button>

        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'rules'"
          class="inline-flex cursor-pointer items-center gap-1.5 rounded-[5px] px-2.5 py-1 text-[12.5px] transition-colors"
          :class="
            activeTab === 'rules'
              ? 'bg-card font-medium text-foreground shadow-xs'
              : 'text-muted-foreground hover:text-foreground'
          "
          @click="activeTab = 'rules'"
        >
          <Terminal class="h-3.5 w-3.5 shrink-0" />
          <span>命令与目录白名单</span>
          <span
            v-if="totalCustomRulesCount > 0"
            class="rounded-full bg-muted px-1.5 py-[1px] font-mono-num text-[10.5px] text-muted-foreground"
          >
            {{ totalCustomRulesCount }}
          </span>
        </button>
      </div>

      <div
        v-if="overview"
        class="flex flex-wrap items-center gap-2 font-mono-num text-[11.5px] text-muted-foreground"
      >
        <span class="inline-flex items-center gap-1">
          <span class="h-1.5 w-1.5 rounded-full bg-status-ok" />
          自动 {{ summary.autoTools }}
        </span>
        <span class="text-border">·</span>
        <span class="inline-flex items-center gap-1">
          <span class="h-1.5 w-1.5 rounded-full bg-status-warn" />
          审批 {{ summary.confirmTools }}
        </span>
        <span class="text-border">·</span>
        <span class="inline-flex items-center gap-1">
          <span class="h-1.5 w-1.5 rounded-full bg-status-danger" />
          禁用 {{ summary.deniedTools }}
        </span>
      </div>
    </div>

    <!-- Error Notice -->
    <div
      v-if="overviewError"
      class="flex items-center justify-between gap-2 rounded-[6px] border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-[12px] text-status-danger"
    >
      <span class="inline-flex items-center gap-1.5">
        <AlertTriangle class="h-3.5 w-3.5 shrink-0" />
        <span>{{ overviewError }}</span>
      </span>
      <Button type="button" variant="outline" size="xs" @click="loadOverview()">
        重试
      </Button>
    </div>

    <!-- ====================================================================
         TAB 1: 概览与主机档位
         ==================================================================== -->
    <div v-if="activeTab === 'overview'" class="space-y-4">
      <!-- Compact Runtime & Model Status Card -->
      <InkCard padding="none">
        <div class="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
          <div class="min-w-0 space-y-1">
            <div class="flex flex-wrap items-center gap-2">
              <span class="text-[13px] font-semibold text-foreground">运行引擎与接口</span>
              <Badge
                :variant="config?.configured ? 'ok' : 'warn'"
                size="xs"
              >
                {{ config?.configured ? '已就绪' : '未配置 API Key' }}
              </Badge>
              <Badge variant="outline" size="xs" mono>
                {{ config?.runtimeMode === 'direct-api' ? '直连 API' : 'Claude Code Runner' }}
              </Badge>
              <Badge
                v-if="config?.runtimeMode !== 'direct-api'"
                :variant="config?.runnerOnline ? 'ok' : 'warn'"
                size="xs"
              >
                Runner {{ config?.runnerOnline ? '在线' : '离线' }}
              </Badge>
            </div>
            <p class="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[12px] text-muted-foreground">
              <span>
                默认模型：
                <code class="font-mono-num text-foreground">{{ config?.defaultModel || '未指定' }}</code>
              </span>
              <span class="text-border">·</span>
              <span>
                协议：{{ config?.apiFormat === 'openai' ? 'OpenAI 兼容' : 'Anthropic' }}
              </span>
              <span class="text-border">·</span>
              <span>
                全局写急停：
                <span :class="globalKillSwitch ? 'font-medium text-status-danger' : 'text-status-ok'">
                  {{ globalKillSwitch ? '已开启（仅允许只读）' : '关闭（按主机档位与能力矩阵执行）' }}
                </span>
              </span>
            </p>
          </div>

          <Button
            type="button"
            variant="outline"
            size="xs"
            @click="claudeStore.openSettingsSheet()"
          >
            <Settings2 class="h-3 w-3" />
            <span>编辑接口与提示词</span>
          </Button>
        </div>
      </InkCard>

      <!-- Compact Per-Host 4-Tier Quick Switcher -->
      <InkCard padding="none">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-border px-4 py-2.5">
          <div class="min-w-0">
            <div class="flex items-center gap-2">
              <span class="text-[13px] font-semibold text-foreground">主机授权档位</span>
              <span class="font-mono-num text-[11px] text-muted-foreground">
                {{ policies.length }} 台主机
              </span>
            </div>
            <p class="text-[11.5px] text-muted-foreground">
              单机档位决定 AI 对该主机的读写边界；能力矩阵的「禁用 / 审批」规则仍全局生效。
            </p>
          </div>

          <div class="flex items-center gap-1.5">
            <div v-if="policies.length > 5" class="relative w-44">
              <Search class="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
              <Input
                v-model="hostSearch"
                size="sm"
                placeholder="筛选主机..."
                class="h-7 pl-7 text-[12px]"
              />
            </div>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              class="h-7 w-7"
              title="刷新主机授权状态"
              :disabled="claudeStore.loadingPolicies.value"
              @click="claudeStore.loadPolicies()"
            >
              <RefreshCw
                class="h-3.5 w-3.5"
                :class="claudeStore.loadingPolicies.value ? 'animate-spin' : ''"
              />
            </Button>
          </div>
        </div>

        <div
          v-if="claudeStore.loadingPolicies.value && policies.length === 0"
          class="flex items-center justify-center gap-2 py-8 text-[12px] text-muted-foreground"
        >
          <Loader2 class="h-3.5 w-3.5 animate-spin" />
          <span>加载主机策略中…</span>
        </div>

        <div
          v-else-if="filteredPolicies.length === 0"
          class="px-4 py-8 text-center text-[12px] text-muted-foreground"
        >
          {{ policies.length === 0 ? '暂无已接入主机。' : '未找到匹配的主机。' }}
        </div>

        <div v-else class="divide-y divide-border">
          <div
            v-for="policy in filteredPolicies"
            :key="policy.hostId"
            class="flex flex-wrap items-start justify-between gap-3 px-4 py-3 transition-colors hover:bg-muted/25"
          >
            <!-- Host Identity + Tier-Aligned Status Badge + Plain-Chinese Explanation -->
            <div class="min-w-0 flex-1 space-y-1">
              <div class="flex flex-wrap items-center gap-2">
                <span
                  class="h-2 w-2 shrink-0 rounded-full"
                  :class="policy.hostStatus === 'online' ? 'bg-status-ok' : 'bg-muted-foreground/40'"
                  :title="policy.hostStatus === 'online' ? '在线' : policy.hostStatus || '离线'"
                />
                <span class="truncate text-[13px] font-medium text-foreground">
                  {{ policy.hostName }}
                </span>
                <span
                  v-if="policy.hostNote"
                  class="hidden max-w-[200px] truncate text-[11.5px] text-muted-foreground md:inline"
                  :title="policy.hostNote"
                >
                  · {{ policy.hostNote }}
                </span>

                <Badge
                  v-if="policy.permissionTier === 'disabled'"
                  variant="muted"
                  size="xs"
                >
                  AI 已禁用
                </Badge>

                <template v-else-if="policy.permissionTier === 'full_access'">
                  <Badge
                    v-if="globalKillSwitch"
                    variant="ok"
                    size="xs"
                  >
                    急停 · 白名单生效中
                  </Badge>
                  <Badge
                    v-else
                    variant="warn"
                    size="xs"
                  >
                    不走白名单 · 调试常开
                  </Badge>
                </template>

                <span
                  v-else-if="policy.debugShellActive && debugRemainingFor(policy) > 0"
                  class="inline-flex shrink-0 items-center gap-1 rounded-full border border-[var(--ll-warn-border)] bg-status-warn-bg px-2 py-[1px] font-mono-num text-[10.5px] font-medium text-status-warn"
                >
                  <Clock class="h-3 w-3 shrink-0" />
                  <span>临时调试 {{ formatRemainingCountdown(debugRemainingFor(policy)) }}</span>
                  <button
                    type="button"
                    class="ml-0.5 inline-flex cursor-pointer items-center rounded px-1 text-[10px] underline-offset-2 hover:underline disabled:opacity-50"
                    :disabled="disablingDebugHostId === policy.hostId"
                    title="立即关闭该主机的临时调试 Shell"
                    @click="handleDisableDebugShell(policy)"
                  >
                    关闭
                  </button>
                </span>

                <Badge
                  v-else
                  variant="ok"
                  size="xs"
                >
                  白名单生效中
                </Badge>
              </div>

              <p class="pl-4 text-[11.5px] leading-relaxed text-muted-foreground">
                {{ hostTierDescription(policy) }}
              </p>
            </div>

            <!-- 4-Tier Compact Segmented Switcher -->
            <div class="flex shrink-0 items-center gap-1.5">
              <Loader2
                v-if="savingHostId === policy.hostId"
                class="h-3.5 w-3.5 animate-spin text-muted-foreground"
              />
              <div
                class="inline-flex items-center rounded-[6px] border border-border bg-muted/40 p-0.5"
                role="radiogroup"
                :aria-label="`${policy.hostName} AI 授权档位`"
              >
                <button
                  v-for="opt in HOST_TIER_OPTIONS"
                  :key="opt.value"
                  type="button"
                  role="radio"
                  :aria-checked="policy.permissionTier === opt.value"
                  :title="opt.hint"
                  :disabled="savingHostId === policy.hostId"
                  class="cursor-pointer rounded-[4px] px-2 py-0.5 text-[11.5px] transition-colors disabled:cursor-not-allowed disabled:opacity-50"
                  :class="hostTierButtonClass(policy.permissionTier === opt.value, opt.value)"
                  @click="handleSelectHostTier(policy, opt.value)"
                >
                  {{ opt.label }}
                </button>
              </div>
            </div>
          </div>
        </div>
      </InkCard>
    </div>

    <!-- ====================================================================
         TAB 2: 能力权限矩阵
         ==================================================================== -->
    <div v-else-if="activeTab === 'matrix'" class="space-y-4">
      <!-- Matrix Top Toolbar -->
      <div class="flex flex-wrap items-center justify-between gap-2.5">
        <div class="flex flex-wrap items-center gap-2">
          <div class="relative w-56 max-w-full">
            <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
            <Input
              v-model="toolSearch"
              size="sm"
              placeholder="搜索能力名称或工具 ID..."
              class="h-8 pl-8 text-[12.5px]"
            />
          </div>

          <!-- 3-State Quick Filter -->
          <div
            role="radiogroup"
            aria-label="能力筛选"
            class="inline-flex items-center rounded-[6px] border border-border bg-muted/40 p-0.5"
          >
            <button
              v-for="opt in MATRIX_FILTER_OPTIONS"
              :key="opt.value"
              type="button"
              role="radio"
              :aria-checked="matrixFilter === opt.value"
              class="cursor-pointer whitespace-nowrap rounded-[4px] px-2.5 py-1 text-[11.5px] transition-colors"
              :class="
                matrixFilter === opt.value
                  ? 'bg-card font-medium text-foreground shadow-xs'
                  : 'text-muted-foreground hover:text-foreground'
              "
              @click="matrixFilter = opt.value"
            >
              {{ opt.label }}
            </button>
          </div>
        </div>

        <div class="flex items-center gap-2">
          <template v-if="confirmResetTools">
            <span class="text-[12px] text-status-warn">确认恢复全部默认权限？</span>
            <Button
              type="button"
              variant="destructive"
              size="xs"
              :disabled="resettingTools"
              @click="handleResetTools"
            >
              <Loader2 v-if="resettingTools" class="h-3 w-3 animate-spin" />
              <span>确认恢复</span>
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="xs"
              :disabled="resettingTools"
              @click="confirmResetTools = false"
            >
              取消
            </Button>
          </template>
          <Button
            v-else
            type="button"
            variant="outline"
            size="sm"
            :disabled="loadingOverview || !overview"
            @click="confirmResetTools = true"
          >
            <RotateCcw class="h-3.5 w-3.5" />
            <span>恢复默认权限</span>
          </Button>
        </div>
      </div>

      <div
        v-if="loadingOverview && !overview"
        class="flex items-center justify-center gap-2 py-10 text-[12.5px] text-muted-foreground"
      >
        <Loader2 class="h-4 w-4 animate-spin" />
        <span>加载能力权限矩阵…</span>
      </div>

      <div
        v-else-if="filteredDomains.length === 0"
        class="rounded-[6px] border border-dashed border-border py-10 text-center text-[12.5px] text-muted-foreground"
      >
        未找到匹配的能力项。
      </div>

      <!-- 5 Domain Groups (Priority-Ordered & Collapsible) -->
      <div v-else class="space-y-3">
        <InkCard
          v-for="group in filteredDomains"
          :key="group.id"
          padding="none"
        >
          <!-- Domain Header: Collapsible Left + Batch Toggle Buttons Right -->
          <div
            class="flex flex-wrap items-center justify-between gap-2 bg-muted/25 px-4 py-2.5"
            :class="isDomainExpanded(group.id) ? 'border-b border-border' : ''"
          >
            <button
              type="button"
              class="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-left"
              :title="group.description || group.label"
              :aria-expanded="isDomainExpanded(group.id)"
              @click="toggleDomainExpanded(group.id)"
            >
              <ChevronDown
                v-if="isDomainExpanded(group.id)"
                class="h-4 w-4 shrink-0 text-muted-foreground"
              />
              <ChevronRight
                v-else
                class="h-4 w-4 shrink-0 text-muted-foreground"
              />
              <component
                :is="domainIcon(group.id)"
                class="h-4 w-4 shrink-0 text-muted-foreground"
              />
              <span class="truncate text-[13px] font-semibold text-foreground">
                {{ group.label }}
              </span>
              <span
                v-if="group.id === 'one_panel' && !onePanelPluginEnabled"
                class="shrink-0 whitespace-nowrap rounded-full border border-border bg-muted px-2 py-[1px] text-[10.5px] font-medium text-muted-foreground"
                title="1Panel 插件当前未启用，AI 不会加载此组工具；可先预设权限，或在插件中心启用后立即生效"
              >
                插件未启用
              </span>
              <span class="shrink-0 whitespace-nowrap rounded-full border border-border/80 bg-card/80 px-2 py-[1px] font-mono-num text-[10.5px] text-muted-foreground">
                {{ domainSummaryText(group) }}
              </span>
            </button>

            <!-- Batch Domain Toggle Buttons -->
            <div class="flex shrink-0 items-center gap-1">
              <Loader2
                v-if="savingDomainId === group.id"
                class="mr-1 h-3.5 w-3.5 animate-spin text-muted-foreground"
              />
              <button
                v-if="domainSupportsMode(group, 'auto')"
                type="button"
                :disabled="savingDomainId === group.id"
                class="shrink-0 cursor-pointer whitespace-nowrap rounded-[5px] border px-2 py-0.5 text-[11px] font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50"
                :class="
                  isDomainAllInMode(group, 'auto')
                    ? 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok'
                    : 'border-border bg-card text-muted-foreground hover:bg-muted/60 hover:text-foreground'
                "
                @click.stop="handleSetDomainMode(group, 'auto')"
              >
                全自动
              </button>
              <button
                v-if="domainSupportsMode(group, 'confirm')"
                type="button"
                :disabled="savingDomainId === group.id"
                class="shrink-0 cursor-pointer whitespace-nowrap rounded-[5px] border px-2 py-0.5 text-[11px] font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50"
                :class="
                  isDomainAllInMode(group, 'confirm')
                    ? 'border-[var(--ll-warn-border)] bg-status-warn-bg text-status-warn'
                    : 'border-border bg-card text-muted-foreground hover:bg-muted/60 hover:text-foreground'
                "
                @click.stop="handleSetDomainMode(group, 'confirm')"
              >
                全审批
              </button>
              <button
                v-if="domainSupportsMode(group, 'deny')"
                type="button"
                :disabled="savingDomainId === group.id"
                class="shrink-0 cursor-pointer whitespace-nowrap rounded-[5px] border px-2 py-0.5 text-[11px] font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50"
                :class="
                  isDomainAllInMode(group, 'deny')
                    ? 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
                    : 'border-border bg-card text-muted-foreground hover:bg-muted/60 hover:text-foreground'
                "
                @click.stop="handleSetDomainMode(group, 'deny')"
              >
                全禁用
              </button>
            </div>
          </div>

          <!-- Strict Single-Line Tool Rows -->
          <div v-if="isDomainExpanded(group.id)" class="divide-y divide-border">
            <div
              v-for="tool in group.tools"
              :key="tool.name"
              class="flex items-center justify-between gap-3 px-4 py-2 transition-colors hover:bg-muted/20"
            >
              <div class="flex min-w-0 flex-1 items-center gap-1.5">
                <span
                  class="truncate text-[13px] font-medium text-foreground"
                  :title="tool.description ? `${tool.name}：${tool.description}` : tool.name"
                >
                  {{ tool.label }}
                </span>

                <span
                  v-if="tool.category === 'write'"
                  class="shrink-0 whitespace-nowrap rounded border border-[var(--ll-warn-border)]/70 bg-status-warn-bg/60 px-1.5 py-[0.5px] text-[10px] font-medium text-status-warn"
                >
                  写入
                </span>
                <span
                  v-else-if="tool.category === 'debug'"
                  class="shrink-0 whitespace-nowrap rounded border border-[var(--ll-warn-border)] bg-status-warn-bg px-1.5 py-[0.5px] text-[10px] font-medium text-status-warn"
                >
                  调试
                </span>

                <span
                  v-if="tool.overridden"
                  class="shrink-0 whitespace-nowrap rounded-full bg-[var(--ds-blue-100)] px-1.5 py-[0.5px] text-[10px] font-medium text-[var(--ds-blue-900)]"
                  :title="`默认策略为 ${tool.defaultMode}`"
                >
                  已自定义
                </span>

                <span
                  class="inline-flex shrink-0 cursor-help items-center text-muted-foreground/60 transition-colors hover:text-foreground"
                  :title="tool.description ? `${tool.name}：${tool.description}` : tool.name"
                  :aria-label="`${tool.name}：${tool.description || tool.label}`"
                >
                  <Info class="h-3.5 w-3.5" />
                </span>
              </div>

              <!-- 3-State Segmented Control -->
              <div class="flex shrink-0 items-center gap-1.5 whitespace-nowrap">
                <Loader2
                  v-if="savingToolKeys[tool.name]"
                  class="h-3.5 w-3.5 animate-spin text-muted-foreground"
                />
                <div
                  class="inline-flex shrink-0 items-center whitespace-nowrap rounded-[6px] border border-border bg-muted/40 p-0.5"
                  role="radiogroup"
                  :aria-label="`${tool.label} 权限模式`"
                >
                  <button
                    v-for="opt in TOOL_MODE_OPTIONS"
                    :key="opt.value"
                    type="button"
                    role="radio"
                    :aria-checked="tool.effectiveMode === opt.value"
                    :disabled="
                      !tool.allowedModes.includes(opt.value) || Boolean(savingToolKeys[tool.name])
                    "
                    :title="
                      tool.allowedModes.includes(opt.value)
                        ? `将「${tool.label}」设为${opt.label}`
                        : '该能力不支持此模式'
                    "
                    class="cursor-pointer whitespace-nowrap rounded-[4px] px-2.5 py-0.5 text-[11.5px] transition-colors disabled:cursor-not-allowed disabled:opacity-35"
                    :class="toolModeButtonClass(tool.effectiveMode === opt.value, opt.value)"
                    @click="handleSetToolMode(tool, opt.value)"
                  >
                    {{ opt.label }}
                  </button>
                </div>
              </div>
            </div>
          </div>
        </InkCard>
      </div>
    </div>

    <!-- ====================================================================
         TAB 3: 命令与目录白名单
         ==================================================================== -->
    <div v-else class="space-y-4">
      <!-- Rule Action Error -->
      <div
        v-if="ruleActionError"
        class="flex items-center justify-between gap-2 rounded-[6px] border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-[12px] text-status-danger"
      >
        <span class="inline-flex items-center gap-1.5">
          <AlertTriangle class="h-3.5 w-3.5 shrink-0" />
          <span>{{ ruleActionError }}</span>
        </span>
        <button
          type="button"
          class="cursor-pointer text-status-danger/80 hover:text-status-danger"
          aria-label="关闭错误提示"
          @click="ruleActionError = null"
        >
          <X class="h-3.5 w-3.5" />
        </button>
      </div>

      <!-- Live Allowlist Effective Scope Banner -->
      <div
        v-if="allowlistScopeBanner"
        class="flex flex-wrap items-center justify-between gap-2.5 px-3.5 py-2 text-[12px]"
        :class="[
          isLooseleaf ? 'rounded-[var(--ll-radius)] border-[1.5px]' : 'rounded-[6px] border',
          allowlistScopeBanner.tone === 'warn'
            ? 'border-[var(--ll-warn-border)] bg-status-warn-bg/65 text-status-warn'
            : allowlistScopeBanner.tone === 'ok'
              ? 'border-[var(--ll-ok-border)] bg-status-ok-bg/60 text-status-ok'
              : allowlistScopeBanner.tone === 'info'
                ? 'border-[var(--ds-blue-300)] bg-[var(--ds-blue-100)]/65 text-[var(--ds-blue-900)]'
                : 'border-border bg-muted/40 text-muted-foreground',
        ]"
      >
        <div class="flex min-w-0 flex-1 items-center gap-2">
          <AlertTriangle
            v-if="allowlistScopeBanner.tone === 'warn'"
            class="h-3.5 w-3.5 shrink-0"
          />
          <CheckCircle2
            v-else-if="allowlistScopeBanner.tone === 'ok'"
            class="h-3.5 w-3.5 shrink-0"
          />
          <ShieldCheck v-else class="h-3.5 w-3.5 shrink-0" />
          <span class="min-w-0 leading-snug">{{ allowlistScopeBanner.text }}</span>
        </div>

        <Button
          v-if="allowlistScopeBanner.actionLabel"
          type="button"
          variant="outline"
          size="xs"
          class="shrink-0 whitespace-nowrap"
          @click="activeTab = 'overview'"
        >
          {{ allowlistScopeBanner.actionLabel }}
        </Button>
      </div>

      <!-- 1. Interactive Command Rule Tester -->
      <InkCard padding="none">
        <div class="border-b border-border bg-muted/25 px-4 py-2.5">
          <div class="flex items-center gap-2">
            <Play class="h-3.5 w-3.5 text-muted-foreground" />
            <span class="text-[13px] font-semibold text-foreground">命令规则测试器</span>
          </div>
          <p class="mt-0.5 text-[11.5px] text-muted-foreground">
            实时模拟后端校验链（L0 安全红线 → 自定义黑名单 → 内置与自定义白名单），不实际连接任何主机。
          </p>
        </div>

        <div class="space-y-2.5 p-4">
          <form class="flex flex-wrap items-center gap-2" @submit.prevent="handleRunRuleTest()">
            <Input
              v-model="testCmdInput"
              size="sm"
              placeholder="输入任意命令测试，如 pm2 list、nginx -s reload、cat /etc/shadow"
              class="h-8 min-w-[220px] flex-1 font-mono-num text-[12px]"
            />
            <Button
              type="submit"
              variant="default"
              size="sm"
              :disabled="!testCmdInput.trim() || testingRule"
            >
              <Loader2 v-if="testingRule" class="h-3.5 w-3.5 animate-spin" />
              <Play v-else class="h-3.5 w-3.5" />
              <span>测试规则</span>
            </Button>
          </form>

          <div class="flex flex-wrap items-center gap-1.5 text-[11px] text-muted-foreground">
            <span>示例：</span>
            <button
              v-for="sample in SAMPLE_TEST_COMMANDS"
              :key="sample"
              type="button"
              class="cursor-pointer rounded border border-border bg-muted/40 px-1.5 py-0.5 font-mono-num text-[11px] text-foreground transition-colors hover:bg-muted"
              @click="handleRunRuleTest(sample)"
            >
              {{ sample }}
            </button>
          </div>

          <div
            v-if="testError"
            class="rounded-[6px] border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-[12px] text-status-danger"
          >
            {{ testError }}
          </div>

          <div
            v-else-if="testResult"
            class="flex flex-wrap items-start justify-between gap-2 rounded-[6px] border px-3 py-2.5 text-[12px]"
            :class="
              testResult.decision === 'allow_auto'
                ? 'border-[var(--ll-ok-border)] bg-status-ok-bg/60'
                : testResult.decision === 'require_confirm'
                  ? 'border-[var(--ll-warn-border)] bg-status-warn-bg/60'
                  : 'border-[var(--ll-danger-border)] bg-status-danger-bg/60'
            "
          >
            <div class="min-w-0 flex-1 space-y-1">
              <div class="flex flex-wrap items-center gap-2">
                <Badge
                  :variant="
                    testResult.decision === 'allow_auto'
                      ? 'ok'
                      : testResult.decision === 'require_confirm'
                        ? 'warn'
                        : 'danger'
                  "
                  size="xs"
                >
                  <CheckCircle2 v-if="testResult.decision === 'allow_auto'" class="h-3 w-3" />
                  <ShieldAlert v-else-if="testResult.decision === 'require_confirm'" class="h-3 w-3" />
                  <XCircle v-else class="h-3 w-3" />
                  <span>
                    {{
                      testResult.decision === 'allow_auto'
                        ? '自动放行'
                        : testResult.decision === 'require_confirm'
                          ? '需弹窗审批'
                          : '已拦截'
                    }}
                  </span>
                </Badge>
                <span class="text-[11.5px] font-medium text-foreground">
                  {{ testSourceLabel(testResult.matchedSource) }}
                </span>
                <code
                  v-if="testResult.matchedRule"
                  class="rounded border border-border/80 bg-card px-1.5 py-[1px] font-mono-num text-[11px] text-foreground"
                >
                  {{ testResult.matchedRule }}
                </code>
              </div>
              <p class="text-[12px] text-foreground/90">
                {{ testResult.reason }}
              </p>
            </div>
          </div>
        </div>
      </InkCard>

      <!-- 2. Custom Command Allowlist -->
      <InkCard padding="none">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-border px-4 py-2.5">
          <div>
            <div class="flex items-center gap-2">
              <span class="text-[13px] font-semibold text-foreground">自定义命令白名单</span>
              <span class="font-mono-num text-[11px] text-muted-foreground">
                {{ overview?.customCommandRules.length ?? 0 }} 条
              </span>
            </div>
            <p class="text-[11.5px] text-muted-foreground">
              按命令前缀放行（禁止含管道重定向/拼接符，L0 高危二进制不可设为自动放行）。
            </p>
          </div>
        </div>

        <!-- Inline Add Command Row -->
        <form
          class="flex flex-wrap items-center gap-2 border-b border-border bg-muted/20 px-4 py-2.5"
          @submit.prevent="handleAddCustomAllowRule"
        >
          <Input
            v-model="newAllowPattern"
            size="sm"
            placeholder="命令前缀，如 pm2 list、nginx -s reload"
            class="h-8 min-w-[180px] flex-1 font-mono-num text-[12px]"
          />
          <select
            v-model="newAllowAction"
            aria-label="放行策略"
            class="h-8 rounded-[6px] border border-border bg-card px-2.5 text-[12px] text-foreground outline-none focus:border-foreground"
          >
            <option value="allow_auto">免审批自动放行</option>
            <option value="require_confirm">需弹窗审批</option>
          </select>
          <Input
            v-model="newAllowNote"
            size="sm"
            placeholder="备注（可选）"
            class="h-8 w-36 text-[12px]"
          />
          <Button
            type="submit"
            variant="outline"
            size="sm"
            :disabled="!newAllowPattern.trim() || addingAllowRule"
          >
            <Loader2 v-if="addingAllowRule" class="h-3.5 w-3.5 animate-spin" />
            <Plus v-else class="h-3.5 w-3.5" />
            <span>添加命令</span>
          </Button>
        </form>

        <div
          v-if="(overview?.customCommandRules.length ?? 0) === 0"
          class="px-4 py-6 text-center text-[12px] text-muted-foreground"
        >
          暂无自定义放行命令。可在上方添加常用巡检或可控运维前缀。
        </div>

        <div v-else class="divide-y divide-border">
          <div
            v-for="rule in overview?.customCommandRules ?? []"
            :key="rule.id"
            class="flex flex-wrap items-center justify-between gap-2.5 px-4 py-2.5"
          >
            <div class="flex min-w-0 flex-1 items-center gap-2.5">
              <Switch
                size="sm"
                :model-value="rule.enabled"
                :disabled="busyRuleKey === rule.id"
                :aria-label="`启停规则 ${rule.pattern}`"
                @update:model-value="(val) => handleToggleCustomRuleEnabled(rule, val)"
              />
              <code
                class="truncate rounded bg-muted px-2 py-0.5 font-mono-num text-[12px]"
                :class="rule.enabled ? 'text-foreground' : 'text-muted-foreground line-through'"
              >
                {{ rule.pattern }}
              </code>
              <span v-if="rule.note" class="truncate text-[11.5px] text-muted-foreground">
                {{ rule.note }}
              </span>
            </div>

            <div class="flex shrink-0 items-center gap-2">
              <button
                type="button"
                :disabled="busyRuleKey === rule.id"
                title="点击在「免审批自动放行」与「需弹窗审批」之间切换"
                class="cursor-pointer rounded-full border px-2 py-0.5 text-[11px] font-medium transition-colors disabled:opacity-50"
                :class="
                  rule.action === 'allow_auto'
                    ? 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok'
                    : 'border-[var(--ll-warn-border)] bg-status-warn-bg text-status-warn'
                "
                @click="handleFlipCustomRuleAction(rule)"
              >
                {{ rule.action === 'allow_auto' ? '自动放行' : '需弹窗审批' }}
              </button>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                class="h-7 w-7 text-muted-foreground hover:text-status-danger"
                :disabled="busyRuleKey === rule.id"
                title="删除此规则"
                @click="handleDeleteRule(rule.id, rule.pattern)"
              >
                <Trash2 class="h-3.5 w-3.5" />
              </Button>
            </div>
          </div>
        </div>
      </InkCard>

      <!-- 3. Built-in Read-Only Commands (Collapsible Grouped Chip Grid) -->
      <InkCard padding="none">
        <button
          type="button"
          class="flex w-full cursor-pointer items-center justify-between gap-2 px-4 py-2.5 text-left transition-colors hover:bg-muted/25"
          @click="showBuiltinCommands = !showBuiltinCommands"
        >
          <div class="flex items-center gap-2">
            <ChevronDown v-if="showBuiltinCommands" class="h-4 w-4 text-muted-foreground" />
            <ChevronRight v-else class="h-4 w-4 text-muted-foreground" />
            <span class="text-[13px] font-semibold text-foreground">内置只读命令</span>
            <span class="font-mono-num text-[11px] text-muted-foreground">
              已启用 {{ builtinCommandStats.enabled }} / {{ builtinCommandStats.total }}
            </span>
            <Badge v-if="builtinCommandStats.disabled > 0" variant="warn" size="xs">
              已停用 {{ builtinCommandStats.disabled }}
            </Badge>
          </div>
          <span class="text-[11.5px] text-muted-foreground">点击芯片即可单独启停</span>
        </button>

        <div
          v-if="showBuiltinCommands"
          class="space-y-3 border-t border-border px-4 py-3"
        >
          <div
            v-for="bucket in groupedBuiltinCommands"
            :key="bucket.group"
            class="space-y-1.5"
          >
            <div class="text-[11px] font-medium text-muted-foreground">
              {{ bucket.group }}
            </div>
            <div class="flex flex-wrap gap-1.5">
              <button
                v-for="cmd in bucket.items"
                :key="cmd.name"
                type="button"
                :disabled="busyRuleKey === `builtin:${cmd.name}`"
                :title="
                  `${cmd.description || cmd.name} — 点击${cmd.enabled ? '停用' : '重新启用'}`
                "
                class="inline-flex cursor-pointer items-center gap-1.5 rounded-[5px] border px-2 py-1 font-mono-num text-[11.5px] transition-colors disabled:opacity-50"
                :class="
                  cmd.enabled
                    ? 'border-border bg-card text-foreground hover:border-foreground/40'
                    : 'border-dashed border-[var(--ll-warn-border)] bg-status-warn-bg/50 text-muted-foreground line-through hover:text-foreground'
                "
                @click="handleToggleBuiltinCommand(cmd)"
              >
                <span
                  class="h-1.5 w-1.5 rounded-full"
                  :class="cmd.enabled ? 'bg-status-ok' : 'bg-status-warn'"
                />
                <span>{{ cmd.name }}</span>
                <span v-if="!cmd.enabled" class="font-sans text-[10px] no-underline text-status-warn">
                  已停用
                </span>
              </button>
            </div>
          </div>
        </div>
      </InkCard>

      <!-- 4. Readable Directory Allowlist -->
      <InkCard padding="none">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-border px-4 py-2.5">
          <div class="flex items-center gap-2">
            <FolderOpen class="h-4 w-4 text-muted-foreground" />
            <span class="text-[13px] font-semibold text-foreground">可读目录白名单</span>
            <span class="font-mono-num text-[11px] text-muted-foreground">
              已启用 {{ readonlyRootStats.enabled }} / {{ readonlyRootStats.total }}
            </span>
          </div>
          <span class="text-[11.5px] text-muted-foreground">
            限制 cat/grep/ls/find 等文件查看命令可访问的根路径
          </span>
        </div>

        <form
          class="flex flex-wrap items-center gap-2 border-b border-border bg-muted/20 px-4 py-2.5"
          @submit.prevent="handleAddReadonlyRoot"
        >
          <Input
            v-model="newRootPath"
            size="sm"
            placeholder="绝对目录路径，如 /programs 或 /data/apps"
            class="h-8 min-w-[200px] flex-1 font-mono-num text-[12px]"
          />
          <Button
            type="submit"
            variant="outline"
            size="sm"
            :disabled="!newRootPath.trim() || addingRoot"
          >
            <Loader2 v-if="addingRoot" class="h-3.5 w-3.5 animate-spin" />
            <Plus v-else class="h-3.5 w-3.5" />
            <span>添加目录</span>
          </Button>
        </form>

        <div class="flex flex-wrap gap-2 p-4">
          <div
            v-for="root in overview?.readonlyRoots ?? []"
            :key="root.path"
            class="inline-flex items-center gap-1 rounded-[5px] border px-2 py-1 text-[12px] transition-colors"
            :class="
              root.enabled
                ? 'border-border bg-card text-foreground'
                : 'border-dashed border-border bg-muted/40 text-muted-foreground'
            "
          >
            <button
              type="button"
              :disabled="busyRuleKey === `root:${root.path}`"
              :title="`点击${root.enabled ? '停用' : '启用'}可读目录 ${root.path}`"
              class="inline-flex cursor-pointer items-center gap-1.5 font-mono-num disabled:opacity-50"
              :class="root.enabled ? '' : 'line-through'"
              @click="handleToggleReadonlyRoot(root)"
            >
              <Check v-if="root.enabled" class="h-3 w-3 text-status-ok" />
              <X v-else class="h-3 w-3 text-muted-foreground" />
              <span>{{ root.path }}</span>
            </button>
            <span
              class="rounded px-1 py-[0.5px] text-[10px]"
              :class="
                root.builtin
                  ? 'bg-muted text-muted-foreground'
                  : 'bg-[var(--ds-blue-100)] text-[var(--ds-blue-900)]'
              "
            >
              {{ root.builtin ? '内置' : '自定义' }}
            </span>
            <button
              v-if="!root.builtin && root.id"
              type="button"
              class="ml-0.5 inline-flex cursor-pointer items-center rounded p-0.5 text-muted-foreground hover:bg-status-danger-bg hover:text-status-danger"
              title="移除此自定义目录"
              :disabled="busyRuleKey === root.id"
              @click="handleDeleteRule(root.id, root.path)"
            >
              <X class="h-3 w-3" />
            </button>
          </div>
        </div>
      </InkCard>

      <!-- 5. Immutable L0 Security Redlines + Custom Deny Rules -->
      <InkCard padding="none">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-border px-4 py-2.5">
          <div class="flex items-center gap-2">
            <Lock class="h-4 w-4 text-status-danger" />
            <span class="text-[13px] font-semibold text-foreground">安全红线（不可绕过）与自定义黑名单</span>
          </div>

          <div class="flex items-center gap-2">
            <template v-if="confirmResetRules">
              <span class="text-[12px] text-status-warn">恢复全部默认规则？</span>
              <Button
                type="button"
                variant="destructive"
                size="xs"
                :disabled="resettingRules"
                @click="handleResetRules"
              >
                <Loader2 v-if="resettingRules" class="h-3 w-3 animate-spin" />
                <span>确认恢复</span>
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="xs"
                :disabled="resettingRules"
                @click="confirmResetRules = false"
              >
                取消
              </Button>
            </template>
            <Button
              v-else
              type="button"
              variant="outline"
              size="xs"
              @click="confirmResetRules = true"
            >
              <RotateCcw class="h-3 w-3" />
              <span>恢复全部默认规则</span>
            </Button>
          </div>
        </div>

        <!-- Locked L0 Redlines Summary -->
        <div class="space-y-2.5 border-b border-border bg-muted/25 px-4 py-3 text-[12px]">
          <div class="space-y-1">
            <div class="text-[11px] font-medium text-muted-foreground">
              L0 敏感路径保护（永久禁止读取）
            </div>
            <div class="flex flex-wrap gap-1.5">
              <code
                v-for="secretPath in overview?.redlines.secretPaths ?? []"
                :key="secretPath"
                class="rounded border border-border/80 bg-card/80 px-1.5 py-0.5 font-mono-num text-[11px] text-muted-foreground"
              >
                {{ secretPath }}
              </code>
            </div>
          </div>

          <div class="space-y-1">
            <div class="text-[11px] font-medium text-muted-foreground">
              L0 高危破坏命令（永久禁止免审批自动放行）
            </div>
            <div class="flex flex-wrap gap-1.5">
              <code
                v-for="dangerCmd in overview?.redlines.dangerousCommands ?? []"
                :key="dangerCmd"
                class="rounded border border-border/80 bg-card/80 px-1.5 py-0.5 font-mono-num text-[11px] text-muted-foreground"
              >
                {{ dangerCmd }}
              </code>
            </div>
          </div>
        </div>

        <!-- Inline Add Custom Deny Rule -->
        <form
          class="flex flex-wrap items-center gap-2 border-b border-border bg-muted/10 px-4 py-2.5"
          @submit.prevent="handleAddCustomDenyRule"
        >
          <Input
            v-model="newDenyPattern"
            size="sm"
            placeholder="自定义禁止命令前缀，如 docker system prune、kill"
            class="h-8 min-w-[200px] flex-1 font-mono-num text-[12px]"
          />
          <Input
            v-model="newDenyNote"
            size="sm"
            placeholder="原因备注（可选）"
            class="h-8 w-40 text-[12px]"
          />
          <Button
            type="submit"
            variant="destructive-outline"
            size="sm"
            :disabled="!newDenyPattern.trim() || addingDenyRule"
          >
            <Loader2 v-if="addingDenyRule" class="h-3.5 w-3.5 animate-spin" />
            <Plus v-else class="h-3.5 w-3.5" />
            <span>添加自定义黑名单</span>
          </Button>
        </form>

        <div
          v-if="(overview?.customDenyRules.length ?? 0) === 0"
          class="px-4 py-5 text-center text-[12px] text-muted-foreground"
        >
          暂无自定义黑名单规则（已受上方 L0 安全红线保护）。
        </div>

        <div v-else class="divide-y divide-border">
          <div
            v-for="rule in overview?.customDenyRules ?? []"
            :key="rule.id"
            class="flex flex-wrap items-center justify-between gap-2.5 px-4 py-2.5"
          >
            <div class="flex min-w-0 flex-1 items-center gap-2.5">
              <Switch
                size="sm"
                :model-value="rule.enabled"
                :disabled="busyRuleKey === rule.id"
                :aria-label="`启停黑名单 ${rule.pattern}`"
                @update:model-value="(val) => handleToggleCustomRuleEnabled(rule, val)"
              />
              <code
                class="truncate rounded bg-status-danger-bg/60 px-2 py-0.5 font-mono-num text-[12px]"
                :class="rule.enabled ? 'text-status-danger' : 'text-muted-foreground line-through'"
              >
                {{ rule.pattern }}
              </code>
              <span v-if="rule.note" class="truncate text-[11.5px] text-muted-foreground">
                {{ rule.note }}
              </span>
            </div>

            <div class="flex shrink-0 items-center gap-2">
              <Badge variant="danger" size="xs">强制拦截</Badge>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                class="h-7 w-7 text-muted-foreground hover:text-status-danger"
                :disabled="busyRuleKey === rule.id"
                title="删除此黑名单规则"
                @click="handleDeleteRule(rule.id, rule.pattern)"
              >
                <Trash2 class="h-3.5 w-3.5" />
              </Button>
            </div>
          </div>
        </div>
      </InkCard>
    </div>
  </div>
</template>
