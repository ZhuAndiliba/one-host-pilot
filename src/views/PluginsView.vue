<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowUpRight,
  Blocks,
  Check,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Copy,
  RefreshCw,
  Rocket,
  RotateCcw,
  ScrollText,
  Search,
  SearchX,
  Settings2,
  SlidersHorizontal,
  X,
} from 'lucide-vue-next'
import { InkBadge, InkCard } from '@/components/looseleaf'
import {
  Badge,
  Button,
  Input,
  Switch,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from '@/components/ui'
import PluginDetailSheet from '@/components/plugins/PluginDetailSheet.vue'
import PluginSettingsSheet from '@/components/plugins/PluginSettingsSheet.vue'
import SystemSettingsPane, {
  type SettingsSection,
} from '@/components/plugins/SystemSettingsPane.vue'
import { useClaudeStore } from '@/stores/claude'
import { useOnboardingStore } from '@/stores/onboarding'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore, type PluginWithState } from '@/stores/plugins'
import { useUpdateStore } from '@/stores/update'
import {
  AUDIT_RESULT_FILTERS,
  AUDIT_RESULT_META,
  formatAuditAction,
  formatFullLocalTime,
  formatTimeShort,
  summarizeAuditResults,
} from '@/components/host/hostFormat'
import type {
  AuditResult,
  AuditTargetType,
  KernelInfoResponse,
  PluginId,
  PluginScope,
} from '@/types/domain'

type PluginsPageTab = 'plugins' | 'settings' | 'audit'
type PluginStatusFilter = 'all' | 'enabled' | 'disabled'

const route = useRoute()
const router = useRouter()
const pluginStore = usePluginStore()
const opsStore = useOpsStore()
const claudeStore = useClaudeStore()
const onboardingStore = useOnboardingStore()
const updateStore = useUpdateStore()

function openOnboardingRevisit() {
  void router.push({ path: '/onboarding', query: { revisit: '1' } })
}

function normalizePageTab(raw: unknown): PluginsPageTab {
  const value = typeof raw === 'string' ? raw.trim().toLowerCase() : ''
  if (value === 'settings' || value === 'audit') return value
  return 'plugins'
}

function normalizeSettingsSection(raw: unknown): SettingsSection {
  const value = typeof raw === 'string' ? raw.trim().toLowerCase() : ''
  if (value === 'security' || value === 'ai' || value === 'updates') return value
  return 'general'
}

const activeTab = ref<PluginsPageTab>(normalizePageTab(route.query.tab))
const activeSettingsSection = ref<SettingsSection>(normalizeSettingsSection(route.query.section))

watch(
  () => route.query.tab,
  (raw) => {
    const normalized = normalizePageTab(raw)
    if (activeTab.value !== normalized) {
      activeTab.value = normalized
    }
  },
)

watch(
  () => route.query.section,
  (raw) => {
    const normalized = normalizeSettingsSection(raw)
    if (activeSettingsSection.value !== normalized) {
      activeSettingsSection.value = normalized
    }
  },
)

function handleTabChange(raw: string | number) {
  const next = normalizePageTab(String(raw))
  activeTab.value = next
  const current = typeof route.query.tab === 'string' ? route.query.tab : ''
  const hasSection = route.query.section !== undefined
  if (current !== next || (next !== 'settings' && hasSection)) {
    const { highlight: _ignoredHighlight, section: _ignoredSection, ...restQuery } = route.query
    const nextQuery =
      next === 'settings'
        ? { ...restQuery, tab: 'settings', section: activeSettingsSection.value }
        : next === 'plugins'
          ? { ...restQuery, ...(route.query.highlight ? { highlight: route.query.highlight } : {}), tab: 'plugins' }
          : { ...restQuery, tab: next }
    void router.replace({ query: nextQuery })
  }
}

function handleSettingsSectionChange(next: SettingsSection) {
  activeSettingsSection.value = next
  const currentTab = typeof route.query.tab === 'string' ? route.query.tab : ''
  const currentSec = typeof route.query.section === 'string' ? route.query.section : ''
  if (currentTab !== 'settings' || currentSec !== next) {
    const { highlight: _ignored, ...restQuery } = route.query
    void router.replace({
      query: { ...restQuery, tab: 'settings', section: next },
    })
  }
}

// 插件目录筛选与高亮
const statusFilter = ref<PluginStatusFilter>('all')
const categoryFilter = ref<string>('all')
const searchQuery = ref('')
const highlightedPluginId = ref<string | null>(null)

watch(
  () => route.query.highlight,
  (raw) => {
    const id = typeof raw === 'string' ? raw.trim() : ''
    if (!id) {
      highlightedPluginId.value = null
      return
    }
    const targetPlugin = pluginStore.getPlugin(id)
    if (targetPlugin?.category === 'appearance') {
      highlightedPluginId.value = null
      if (!route.query.tab) {
        activeTab.value = 'settings'
      }
      if (!route.query.section) {
        activeSettingsSection.value = 'general'
      }
      return
    }
    highlightedPluginId.value = id
    if (!route.query.tab) {
      activeTab.value = 'plugins'
    }
    statusFilter.value = 'all'
    categoryFilter.value = 'all'
    searchQuery.value = ''
  },
  { immediate: true },
)

// 审计日志折叠状态（精确保留最近 20 条折叠交互）
const DEFAULT_AUDIT_ROWS = 20
const auditFilter = ref<'all' | AuditResult>('all')
const auditExpanded = ref(false)

// 主控内核信息与公钥复制
const kernelInfo = ref<KernelInfoResponse | null>(null)
const copiedPubkey = ref(false)
let copiedPubkeyTimer: ReturnType<typeof setTimeout> | null = null

// 抽屉状态：插件详情 + 全局配置
const detailSheetOpen = ref(false)
const detailPluginId = ref<PluginId | null>(null)

const settingsSheetOpen = ref(false)
const editingPluginId = ref<PluginId | null>(null)
const editingPluginName = ref<string>('')

const kernelArchSummary = computed(() => {
  const artifacts = kernelInfo.value?.availableArtifacts ?? []
  const archs: string[] = []
  if (artifacts.some((a) => a.includes('amd64'))) archs.push('amd64')
  if (artifacts.some((a) => a.includes('arm64'))) archs.push('arm64')
  return archs.length > 0 ? archs.join(' / ') : '待构建'
})

const claudeConfig = computed(() => claudeStore.config.value)

async function refreshKernelInfo() {
  try {
    kernelInfo.value = await opsStore.getKernelInfo()
  } catch {
    kernelInfo.value = null
  }
}

watch(
  () => route.hash,
  (hash) => {
    if (hash === '#claude') {
      activeTab.value = 'settings'
      activeSettingsSection.value = 'ai'
      claudeStore.openSettingsSheet()
      void router.replace({
        query: { ...route.query, tab: 'settings', section: 'ai' },
        hash: '',
      })
    }
  },
  { immediate: true },
)

onMounted(async () => {
  void claudeStore.loadConfig()
  if (!updateStore.hasCheckedOnce.value) {
    void updateStore.checkUpdates(false)
  }
  await Promise.all([
    onboardingStore.fetchStatus(true).catch(() => null),
    refreshKernelInfo(),
  ])
})

onBeforeUnmount(() => {
  if (copiedPubkeyTimer) {
    clearTimeout(copiedPubkeyTimer)
    copiedPubkeyTimer = null
  }
})

async function copyMasterPubkeyCommand() {
  const cmd = kernelInfo.value?.addPubkeyCommand
  if (!cmd) return
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(cmd)
    } else {
      const ta = document.createElement('textarea')
      ta.value = cmd
      ta.style.position = 'fixed'
      ta.style.opacity = '0'
      document.body.appendChild(ta)
      ta.select()
      document.execCommand('copy')
      document.body.removeChild(ta)
    }
    copiedPubkey.value = true
    if (copiedPubkeyTimer) clearTimeout(copiedPubkeyTimer)
    copiedPubkeyTimer = setTimeout(() => {
      copiedPubkey.value = false
    }, 2200)
  } catch {
    opsStore.setFeedback('warn', '剪贴板不可用，请在主机设置中复制公钥命令。')
  }
}

// ==================== 插件中心（从注册表动态派生） ====================

const functionalPlugins = computed<PluginWithState[]>(() => pluginStore.functionalPlugins.value)

const enabledFunctionalCount = computed(
  () => functionalPlugins.value.filter((p) => p.enabled).length,
)

const disabledFunctionalCount = computed(
  () => functionalPlugins.value.length - enabledFunctionalCount.value,
)

const isDefaultPluginState = computed(() =>
  pluginStore.toggleablePlugins.value.every((p) => p.enabled === p.defaultEnabled),
)

interface CategoryOption {
  id: string
  label: string
  count: number
}

const categoryOptions = computed<CategoryOption[]>(() => {
  const map = new Map<string, CategoryOption>()
  for (const plugin of functionalPlugins.value) {
    const existing = map.get(plugin.category)
    if (existing) {
      existing.count += 1
    } else {
      map.set(plugin.category, {
        id: plugin.category,
        label: plugin.categoryLabel || plugin.category,
        count: 1,
      })
    }
  }
  return Array.from(map.values())
})

const hasActivePluginFilters = computed(
  () =>
    statusFilter.value !== 'all' ||
    categoryFilter.value !== 'all' ||
    searchQuery.value.trim() !== '',
)

function resetPluginFilters() {
  statusFilter.value = 'all'
  categoryFilter.value = 'all'
  searchQuery.value = ''
}

const filteredFunctionalPlugins = computed<PluginWithState[]>(() => {
  const kw = searchQuery.value.trim().toLowerCase()
  return functionalPlugins.value.filter((plugin) => {
    if (statusFilter.value === 'enabled' && !plugin.enabled) return false
    if (statusFilter.value === 'disabled' && plugin.enabled) return false
    if (categoryFilter.value !== 'all' && plugin.category !== categoryFilter.value) return false
    if (kw) {
      const haystack = [
        plugin.name,
        plugin.id,
        plugin.shortDesc,
        plugin.longDesc ?? '',
        plugin.categoryLabel,
        plugin.author ?? '',
        ...(plugin.tags ?? []),
      ]
        .join(' ')
        .toLowerCase()
      if (!haystack.includes(kw)) return false
    }
    return true
  })
})

function isOptionalExtension(plugin: PluginWithState): boolean {
  return plugin.builtin === false || plugin.category === 'integration' || !plugin.defaultEnabled
}

interface PluginCatalogGroup {
  id: 'core' | 'extensions'
  title: string
  subtitle: string
  plugins: PluginWithState[]
}

const pluginCatalogGroups = computed<PluginCatalogGroup[]>(() => {
  const core: PluginWithState[] = []
  const extensions: PluginWithState[] = []

  for (const plugin of filteredFunctionalPlugins.value) {
    if (isOptionalExtension(plugin)) {
      extensions.push(plugin)
    } else {
      core.push(plugin)
    }
  }

  const groups: PluginCatalogGroup[] = []
  if (core.length > 0) {
    groups.push({
      id: 'core',
      title: '内置功能模块',
      subtitle: '内置运维插件，支持随时启停',
      plugins: core,
    })
  }
  if (extensions.length > 0) {
    groups.push({
      id: 'extensions',
      title: '可选集成与扩展',
      subtitle: '按需开启的第三方平台桥接与社区贡献扩展',
      plugins: extensions,
    })
  }
  return groups
})

function getScopeBadgeLabel(scope: PluginScope): string {
  if (scope === 'global') return '全局配置'
  if (scope === 'host') return '按主机配置'
  return ''
}

function getOriginBadge(plugin: PluginWithState): {
  label: string
  variant: 'default' | 'outline' | 'secondary'
} {
  if (plugin.builtin === false) {
    return { label: '社区扩展', variant: 'default' }
  }
  if (isOptionalExtension(plugin)) {
    return { label: '可选集成', variant: 'outline' }
  }
  return { label: '内置', variant: 'secondary' }
}

function getCapabilityChips(plugin: PluginWithState): string[] {
  const chips: string[] = []
  const c = plugin.contributes ?? {}
  if (c.hostTabs?.length) {
    chips.push(`页签 · ${c.hostTabs[0]}`)
  }
  if (c.navItems?.length) {
    chips.push(`导航 · ${c.navItems[0]}`)
  }
  if (c.runtimeProviders?.length) {
    chips.push(`运行时 · ${c.runtimeProviders.length} 项`)
  }
  if (c.cardSummaries?.length && chips.length < 3) {
    chips.push(`卡片摘要 · ${c.cardSummaries.length}`)
  }
  if (c.hostActions?.length && chips.length < 3) {
    chips.push(`主机动作 · ${c.hostActions.length}`)
  }
  return chips.slice(0, 3)
}

const detailPlugin = computed<PluginWithState | null>(() => {
  if (!detailPluginId.value) return null
  return pluginStore.getPlugin(detailPluginId.value) ?? null
})

function openPluginDetail(id: PluginId) {
  detailPluginId.value = id
  detailSheetOpen.value = true
  if (highlightedPluginId.value === id) {
    highlightedPluginId.value = null
    if (route.query.highlight) {
      const { highlight: _ignored, ...restQuery } = route.query
      void router.replace({ query: restQuery })
    }
  }
}

function openPluginSettings(id: PluginId, name: string) {
  editingPluginId.value = id
  editingPluginName.value = name
  settingsSheetOpen.value = true
}

function handleOpenSettingsFromDetail(plugin: PluginWithState) {
  detailSheetOpen.value = false
  openPluginSettings(plugin.id, plugin.name)
}

function handleTogglePlugin(id: PluginId, enabled: boolean) {
  pluginStore.setPluginEnabled(id, enabled)
}

function goServersOverview() {
  void router.push('/')
}

// ==================== 操作记录（精确保留 20 条折叠表） ====================

const TARGET_TYPE_LABELS: Record<AuditTargetType, string> = {
  host: '主机',
  process: '进程',
  systemd: 'systemd',
  docker: 'Docker',
  firewall: '防火墙',
  nginx: 'Nginx',
  ssh_key: 'SSH 公钥',
  service: '服务',
  domain: '域名',
  endpoint: '站点入口',
  certificate: '自动证书',
  plugin: '插件',
  claude: 'Claude AI',
  bt_panel: '宝塔',
  system: '系统',
}

const audit = computed(() => summarizeAuditResults(opsStore.auditLogs.value))
const filteredAuditLogs = computed(() => {
  if (auditFilter.value === 'all') return audit.value.entries
  return audit.value.entries.filter((entry) => entry.result === auditFilter.value)
})

const hasMoreAuditLogs = computed(() => filteredAuditLogs.value.length > DEFAULT_AUDIT_ROWS)

const visibleAuditLogs = computed(() =>
  auditExpanded.value
    ? filteredAuditLogs.value
    : filteredAuditLogs.value.slice(0, DEFAULT_AUDIT_ROWS),
)

const hiddenAuditCount = computed(() =>
  Math.max(0, filteredAuditLogs.value.length - DEFAULT_AUDIT_ROWS),
)

watch(auditFilter, () => {
  auditExpanded.value = false
})

function goHostAudit(hostId: string) {
  if (!hostId || hostId === 'global') return
  router.push({ path: `/hosts/${hostId}`, query: { tab: 'audit' } })
}
</script>

<template>
  <div class="mx-auto max-w-[1360px] space-y-4">
    <!-- 顶部紧凑运行条 -->
    <header class="flex flex-wrap items-center justify-between gap-3 border-b border-border pb-3">
      <div class="flex flex-wrap items-center gap-2.5">
        <h1 class="font-hand text-[18px] font-semibold tracking-tight text-ink">
          插件与设置
        </h1>
        <Badge variant="secondary" size="xs" mono>
          {{ pluginStore.enabledCount.value }}/{{ pluginStore.totalCount.value }}
        </Badge>
        <div
          v-if="kernelInfo"
          class="font-mono-num flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11.5px] text-ink-muted"
        >
          <span>v{{ kernelInfo.version }}</span>
          <span class="text-ink-faint">·</span>
          <span>旧样本 {{ kernelInfo.staleThresholdSec }}s / 断联 {{ kernelInfo.disconnectThresholdSec }}s</span>
          <span class="text-ink-faint">·</span>
          <span>架构 {{ kernelArchSummary }}</span>
        </div>
      </div>

      <div v-if="activeTab !== 'settings'" class="flex flex-wrap items-center gap-2">
        <Button
          size="xs"
          variant="outline"
          title="重新打开 4 步初始化引导（浏览模式，不影响现有数据）"
          @click="openOnboardingRevisit"
        >
          <Rocket class="h-3 w-3" />
          <span>初始化引导</span>
        </Button>

        <Button
          v-if="kernelInfo?.addPubkeyCommand"
          size="xs"
          :variant="copiedPubkey ? 'default' : 'outline'"
          @click="copyMasterPubkeyCommand"
        >
          <Check v-if="copiedPubkey" class="h-3 w-3" />
          <Copy v-else class="h-3 w-3" />
          <span>{{ copiedPubkey ? '已复制公钥' : '复制主控 SSH 公钥' }}</span>
        </Button>

        <Button
          v-if="activeTab === 'plugins'"
          variant="outline"
          size="xs"
          :disabled="isDefaultPluginState"
          @click="pluginStore.resetPlugins()"
        >
          <RotateCcw class="h-3 w-3" />
          <span>恢复默认</span>
        </Button>
      </div>
    </header>

    <!-- 3 页签信息架构：插件中心 / 系统设置 / 操作记录 -->
    <Tabs :model-value="activeTab" class="gap-4" @update:model-value="handleTabChange">
      <TabsList variant="underline">
        <TabsTrigger value="plugins">
          <Blocks class="h-3.5 w-3.5" />
          <span>插件中心</span>
          <Badge variant="secondary" size="xs" mono class="ml-0.5">
            {{ enabledFunctionalCount }}/{{ functionalPlugins.length }}
          </Badge>
        </TabsTrigger>

        <TabsTrigger value="settings">
          <SlidersHorizontal class="h-3.5 w-3.5" />
          <span>系统设置</span>
          <span
            v-if="claudeConfig?.globalWriteKillSwitch"
            class="ml-0.5 inline-block h-1.5 w-1.5 rounded-full bg-status-danger"
            title="Claude 写权限已急停"
          />
          <span
            v-else-if="updateStore.hasAnyUpdate.value"
            class="ml-0.5 inline-block h-1.5 w-1.5 rounded-full bg-status-warn"
            title="发现系统或探针更新"
          />
        </TabsTrigger>

        <TabsTrigger value="audit">
          <ScrollText class="h-3.5 w-3.5" />
          <span>操作记录</span>
          <Badge variant="secondary" size="xs" mono class="ml-0.5">
            {{ audit.entries.length }}
          </Badge>
          <Badge v-if="audit.counts.blocked > 0" variant="danger" size="xs" mono>
            {{ audit.counts.blocked }} 拦截
          </Badge>
        </TabsTrigger>
      </TabsList>

      <!-- ==================== Tab 1: 插件中心（轻插件市场 / 扩展目录） ==================== -->
      <TabsContent value="plugins" class="space-y-4">
        <!-- 同步异常提示条 -->
        <div
          v-if="pluginStore.syncError.value"
          class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[var(--ll-warn-border)] bg-status-warn-bg px-3 py-2 text-xs text-status-warn"
        >
          <div class="flex items-center gap-2">
            <AlertTriangle class="h-3.5 w-3.5 shrink-0" />
            <span>{{ pluginStore.syncError.value }}</span>
          </div>
          <Button
            size="xs"
            variant="outline"
            :disabled="pluginStore.isHydrating.value"
            @click="pluginStore.hydratePlugins()"
          >
            <RefreshCw
              class="h-3 w-3"
              :class="pluginStore.isHydrating.value ? 'animate-spin' : ''"
            />
            <span>重试同步</span>
          </Button>
        </div>

        <!-- 顶部筛选工具条：状态切换 + 关键词搜索 + 动态分类胶囊 -->
        <div class="space-y-2.5">
          <div class="flex flex-wrap items-center justify-between gap-2.5">
            <!-- 状态视图筛选 -->
            <div class="flex flex-wrap items-center gap-1.5" role="group" aria-label="按启用状态筛选">
              <button
                type="button"
                class="h-7 cursor-pointer rounded-[6px] border px-2.5 text-xs font-medium transition-colors"
                :class="
                  statusFilter === 'all'
                    ? 'border-primary bg-primary text-primary-foreground'
                    : 'border-border bg-card text-muted-foreground hover:border-[var(--ds-gray-alpha-600)] hover:text-foreground'
                "
                @click="statusFilter = 'all'"
              >
                全部
                <span class="font-mono-num ml-1 opacity-80">{{ functionalPlugins.length }}</span>
              </button>
              <button
                type="button"
                class="h-7 cursor-pointer rounded-[6px] border px-2.5 text-xs font-medium transition-colors"
                :class="
                  statusFilter === 'enabled'
                    ? 'border-[var(--ll-ok-border)] bg-status-ok-bg font-medium text-status-ok'
                    : 'border-border bg-card text-muted-foreground hover:border-[var(--ds-gray-alpha-600)] hover:text-foreground'
                "
                @click="statusFilter = 'enabled'"
              >
                已启用
                <span class="font-mono-num ml-1 opacity-80">{{ enabledFunctionalCount }}</span>
              </button>
              <button
                type="button"
                class="h-7 cursor-pointer rounded-[6px] border px-2.5 text-xs font-medium transition-colors"
                :class="
                  statusFilter === 'disabled'
                    ? 'border-foreground bg-[var(--ds-gray-100)] font-medium text-foreground'
                    : 'border-border bg-card text-muted-foreground hover:border-[var(--ds-gray-alpha-600)] hover:text-foreground'
                "
                @click="statusFilter = 'disabled'"
              >
                未启用
                <span class="font-mono-num ml-1 opacity-80">{{ disabledFunctionalCount }}</span>
              </button>
            </div>

            <!-- 紧凑关键词搜索框 -->
            <div class="relative w-full sm:w-64 md:w-72">
              <Search
                class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint"
              />
              <Input
                v-model="searchQuery"
                size="sm"
                placeholder="搜索名称、ID、简介或标签…"
                class="pl-8 pr-7"
              />
              <button
                v-if="searchQuery"
                type="button"
                aria-label="清空搜索"
                class="absolute right-2 top-1/2 inline-flex h-4 w-4 -translate-y-1/2 cursor-pointer items-center justify-center rounded text-ink-faint hover:bg-muted hover:text-ink"
                @click="searchQuery = ''"
              >
                <X class="h-3 w-3" />
              </button>
            </div>
          </div>

          <!-- 分类胶囊筛选条（动态由注册表派生） -->
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-1.5" role="group" aria-label="按插件分类筛选">
              <button
                type="button"
                class="h-6 cursor-pointer rounded-full border px-2.5 text-[11px] font-medium transition-colors"
                :class="
                  categoryFilter === 'all'
                    ? 'border-primary bg-primary text-primary-foreground'
                    : 'border-border bg-card text-ink-muted hover:border-[var(--ds-gray-alpha-600)] hover:text-ink'
                "
                @click="categoryFilter = 'all'"
              >
                全部分类
              </button>
              <button
                v-for="cat in categoryOptions"
                :key="cat.id"
                type="button"
                class="h-6 cursor-pointer rounded-full border px-2.5 text-[11px] font-medium transition-colors"
                :class="
                  categoryFilter === cat.id
                    ? 'border-primary bg-primary text-primary-foreground'
                    : 'border-border bg-card text-ink-muted hover:border-[var(--ds-gray-alpha-600)] hover:text-ink'
                "
                @click="categoryFilter = cat.id"
              >
                <span>{{ cat.label }}</span>
                <span class="font-mono-num ml-1 opacity-75">{{ cat.count }}</span>
              </button>
            </div>

            <div
              v-if="hasActivePluginFilters"
              class="flex items-center gap-2 text-[11px] text-ink-muted"
            >
              <span class="font-mono-num">
                匹配 {{ filteredFunctionalPlugins.length }}/{{ functionalPlugins.length }}
              </span>
              <Button size="xs" variant="ghost" class="h-6 px-2 text-[11px]" @click="resetPluginFilters">
                重置筛选
              </Button>
            </div>
          </div>
        </div>

        <!-- 筛选无结果空状态 -->
        <InkCard
          v-if="filteredFunctionalPlugins.length === 0"
          seed="plugin-catalog-empty"
          density="subtle"
          padding="md"
        >
          <div class="flex flex-col items-center justify-center gap-2 py-6 text-center">
            <span class="flex h-10 w-10 items-center justify-center rounded-full border border-border bg-muted/50 text-ink-muted">
              <SearchX class="h-4 w-4" />
            </span>
            <p class="text-xs font-medium text-ink">没有符合当前条件的插件</p>
            <p class="text-[11px] text-ink-muted">
              试试调整状态/分类筛选条件，或清空搜索关键词。
            </p>
            <Button size="xs" variant="outline" class="mt-1" @click="resetPluginFilters">
              清空筛选条件
            </Button>
          </div>
        </InkCard>

        <!-- 分组插件目录网格 -->
        <div v-else class="space-y-5">
          <section
            v-for="group in pluginCatalogGroups"
            :key="group.id"
            :aria-labelledby="`plugin-group-${group.id}`"
            class="space-y-2.5"
          >
            <div class="flex flex-wrap items-baseline justify-between gap-2">
              <div class="flex flex-wrap items-baseline gap-2">
                <h2
                  :id="`plugin-group-${group.id}`"
                  class="font-hand text-[14.5px] font-semibold tracking-tight text-ink"
                >
                  {{ group.title }}
                </h2>
                <Badge variant="secondary" size="xs" mono>
                  {{ group.plugins.length }}
                </Badge>
                <span class="text-[11.5px] text-ink-muted">
                  {{ group.subtitle }}
                </span>
              </div>
            </div>

            <div class="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
              <InkCard
                v-for="plugin in group.plugins"
                :key="plugin.id"
                :seed="`plugin-card:${plugin.id}`"
                density="crisp"
                padding="sm"
                interactive
                :selected="highlightedPluginId === plugin.id || (detailSheetOpen && detailPluginId === plugin.id)"
                :class="[
                  'group flex flex-col justify-between transition-opacity',
                  !plugin.enabled ? 'opacity-70 bg-muted/40 shadow-none' : '',
                ]"
                @click="openPluginDetail(plugin.id)"
              >
                <div class="flex h-full flex-col justify-between gap-3">
                  <!-- 上半部分：图标 + 标题/徽章 + 开关 -->
                  <div class="space-y-2">
                    <div class="flex items-start justify-between gap-2.5">
                      <div class="flex min-w-0 flex-1 items-start gap-2.5">
                        <span
                          class="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-md border transition-colors"
                          :class="
                            plugin.enabled
                              ? plugin.iconTileClass
                              : 'border-border bg-muted/70 text-ink-faint'
                          "
                          aria-hidden="true"
                        >
                          <component :is="plugin.icon" class="h-4 w-4" />
                        </span>

                        <div class="min-w-0 flex-1 space-y-1">
                          <div class="flex flex-wrap items-center gap-1.5">
                            <button
                              type="button"
                              class="cursor-pointer truncate text-left text-[13.5px] font-semibold text-ink transition-colors group-hover:text-[var(--ll-marker)] focus-visible:outline-none focus-visible:underline"
                              @click.stop="openPluginDetail(plugin.id)"
                            >
                              {{ plugin.name }}
                            </button>
                            <Badge :variant="getOriginBadge(plugin).variant" size="xs">
                              {{ getOriginBadge(plugin).label }}
                            </Badge>
                            <Badge
                              v-if="getScopeBadgeLabel(plugin.scope)"
                              variant="outline"
                              size="xs"
                            >
                              {{ getScopeBadgeLabel(plugin.scope) }}
                            </Badge>
                          </div>

                          <p class="line-clamp-2 text-xs leading-relaxed text-ink-muted">
                            {{ plugin.shortDesc }}
                          </p>
                        </div>
                      </div>

                      <div class="flex shrink-0 items-center pt-0.5" @click.stop>
                        <Switch
                          :model-value="plugin.enabled"
                          :disabled="pluginStore.isSaving(plugin.id)"
                          :aria-label="`切换 ${plugin.name}`"
                          @update:model-value="handleTogglePlugin(plugin.id, $event)"
                        />
                      </div>
                    </div>

                    <!-- 扩展能力提示标签 -->
                    <div
                      v-if="getCapabilityChips(plugin).length > 0"
                      class="flex flex-wrap items-center gap-1 pl-[46px]"
                    >
                      <span
                        v-for="chip in getCapabilityChips(plugin)"
                        :key="chip"
                        class="inline-flex items-center rounded border border-border/70 bg-muted/35 px-1.5 py-0.5 text-[10.5px] leading-none text-ink-muted"
                      >
                        {{ chip }}
                      </span>
                    </div>
                  </div>

                  <!-- 底部元信息与快捷操作 -->
                  <div class="flex items-center justify-between gap-2 border-t border-border/60 pt-2">
                    <div class="font-mono-num flex min-w-0 items-center gap-1.5 truncate text-[10.5px] text-ink-faint">
                      <span>v{{ plugin.version || '1.0.0' }}</span>
                      <span>·</span>
                      <span class="truncate">{{ plugin.author || 'OH Pilot Core' }}</span>
                      <span>·</span>
                      <span class="shrink-0">{{ plugin.categoryLabel }}</span>
                    </div>

                    <div class="flex shrink-0 items-center gap-1" @click.stop>
                      <Button
                        v-if="plugin.hasGlobalSettings"
                        size="xs"
                        variant="outline"
                        class="h-6 px-2 text-[11px]"
                        @click="openPluginSettings(plugin.id, plugin.name)"
                      >
                        <Settings2 class="h-3 w-3" />
                        <span>配置</span>
                      </Button>

                      <Button
                        size="xs"
                        variant="ghost"
                        class="h-6 gap-0.5 px-1.5 text-[11px] text-ink-muted hover:text-ink"
                        @click="openPluginDetail(plugin.id)"
                      >
                        <span>详情</span>
                        <ChevronRight class="h-3 w-3" />
                      </Button>
                    </div>
                  </div>
                </div>
              </InkCard>
            </div>
          </section>
        </div>
      </TabsContent>

      <!-- ==================== Tab 2: 系统设置（4 分组清晰布局） ==================== -->
      <TabsContent value="settings">
        <SystemSettingsPane
          :section="activeSettingsSection"
          :kernel-info="kernelInfo"
          :copied-pubkey="copiedPubkey"
          @update:section="handleSettingsSectionChange"
          @copy-pubkey="copyMasterPubkeyCommand"
          @refresh-kernel="refreshKernelInfo"
          @open-onboarding="openOnboardingRevisit"
        />
      </TabsContent>

      <!-- ==================== Tab 3: 操作记录（原样保留 20 条折叠表） ==================== -->
      <TabsContent value="audit">
        <section aria-labelledby="audit-heading" class="space-y-2.5">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-2">
              <h2 id="audit-heading" class="font-hand text-[15px] font-semibold tracking-tight text-ink">
                操作记录
              </h2>
              <Badge variant="secondary" size="xs" mono>
                {{ audit.entries.length }}
              </Badge>
            </div>

            <div class="flex flex-wrap items-center gap-1.5">
              <Button
                type="button"
                size="xs"
                :variant="auditFilter === 'all' ? 'default' : 'outline'"
                :aria-pressed="auditFilter === 'all'"
                @click="auditFilter = 'all'"
              >
                全部 ({{ audit.entries.length }})
              </Button>
              <Button
                v-for="result in AUDIT_RESULT_FILTERS"
                :key="result"
                type="button"
                size="xs"
                :variant="auditFilter === result ? 'default' : 'outline'"
                :aria-pressed="auditFilter === result"
                @click="auditFilter = result"
              >
                {{ AUDIT_RESULT_META[result].label }} ({{ audit.counts[result] }})
              </Button>
              <Button
                v-if="hasMoreAuditLogs"
                type="button"
                variant="outline"
                size="xs"
                class="h-6 px-2 text-[11px]"
                :aria-expanded="auditExpanded"
                aria-controls="global-audit-table"
                @click="auditExpanded = !auditExpanded"
              >
                <ChevronUp v-if="auditExpanded" class="h-3 w-3" />
                <ChevronDown v-else class="h-3 w-3" />
                <span>
                  {{
                    auditExpanded
                      ? `收起至最近 ${DEFAULT_AUDIT_ROWS} 条`
                      : `展开全部 (${filteredAuditLogs.length})`
                  }}
                </span>
              </Button>
            </div>
          </div>

          <InkCard seed="global-audit-table" density="crisp" padding="none">
            <div v-if="filteredAuditLogs.length === 0" class="p-4 text-xs text-ink-muted">
              暂无操作记录。
            </div>

            <template v-else>
              <div id="global-audit-table" class="overflow-x-auto">
                <table class="w-full min-w-[720px] border-collapse text-left text-xs">
                  <thead>
                    <tr class="border-b border-border bg-muted/50 text-[11px] text-muted-foreground">
                      <th class="px-3 py-2 font-medium">时间</th>
                      <th class="px-3 py-2 font-medium">操作者</th>
                      <th class="px-3 py-2 font-medium">对象</th>
                      <th class="px-3 py-2 font-medium">动作</th>
                      <th class="px-3 py-2 font-medium">结果</th>
                      <th class="px-3 py-2 font-medium">说明</th>
                    </tr>
                  </thead>
                  <tbody class="divide-y divide-border">
                    <tr
                      v-for="entry in visibleAuditLogs"
                      :key="entry.id"
                      class="align-top transition-colors hover:bg-surface-hover/70"
                    >
                      <td
                        class="font-mono-num whitespace-nowrap px-3 py-2 text-[11px] text-ink-muted"
                        :title="formatFullLocalTime(entry.timestamp)"
                      >
                        {{ formatTimeShort(entry.timestamp) }}
                      </td>
                      <td class="font-mono-num whitespace-nowrap px-3 py-2 text-[11px] text-ink-2">
                        {{ entry.actor }}
                      </td>
                      <td class="px-3 py-2">
                        <div class="flex flex-wrap items-center gap-1.5">
                          <Badge variant="outline" size="xs">
                            {{ TARGET_TYPE_LABELS[entry.targetType] ?? entry.targetType }}
                          </Badge>
                          <span class="font-mono-num text-[11px] font-medium text-ink">
                            {{ entry.targetLabel }}
                          </span>
                          <button
                            v-if="entry.hostId && entry.hostId !== 'global'"
                            type="button"
                            class="font-mono-num inline-flex cursor-pointer items-center gap-0.5 text-[10px] text-[var(--ll-marker)] hover:underline"
                            @click="goHostAudit(entry.hostId)"
                          >
                            <span>{{ entry.hostId }}</span>
                            <ArrowUpRight class="h-2.5 w-2.5" />
                          </button>
                        </div>
                      </td>
                      <td class="whitespace-nowrap px-3 py-2">
                        <div class="flex items-center gap-1.5">
                          <span class="font-medium text-ink" :title="entry.action">
                            {{ formatAuditAction(entry.action) }}
                          </span>
                          <Badge v-if="entry.viaConfirmation" variant="secondary" size="xs">
                            已确认
                          </Badge>
                        </div>
                      </td>
                      <td class="whitespace-nowrap px-3 py-2">
                        <InkBadge
                          :status="AUDIT_RESULT_META[entry.result]?.status ?? 'muted'"
                          :label="AUDIT_RESULT_META[entry.result]?.label ?? '未知'"
                          size="xs"
                        />
                      </td>
                      <td class="max-w-[360px] px-3 py-2 text-[11px] leading-relaxed text-ink-2">
                        {{ entry.detail }}
                      </td>
                    </tr>
                  </tbody>
                </table>
              </div>

              <div
                v-if="hasMoreAuditLogs"
                class="flex flex-wrap items-center justify-between gap-2 rounded-b-[var(--ll-radius)] border-t border-border bg-muted/30 px-3 py-2 text-[11px] text-ink-muted"
              >
                <span class="font-mono-num">
                  {{
                    auditExpanded
                      ? `已展开全部 ${filteredAuditLogs.length} 条记录`
                      : `仅显示最近 ${DEFAULT_AUDIT_ROWS} 条，另有 ${hiddenAuditCount} 条已折叠（共 ${filteredAuditLogs.length} 条）`
                  }}
                </span>
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  class="h-6 px-2.5 text-[11px]"
                  :aria-expanded="auditExpanded"
                  aria-controls="global-audit-table"
                  @click="auditExpanded = !auditExpanded"
                >
                  <ChevronUp v-if="auditExpanded" class="h-3 w-3" />
                  <ChevronDown v-else class="h-3 w-3" />
                  <span>
                    {{
                      auditExpanded
                        ? `收起至最近 ${DEFAULT_AUDIT_ROWS} 条`
                        : `展开剩余 ${hiddenAuditCount} 条`
                    }}
                  </span>
                </Button>
              </div>
            </template>
          </InkCard>
        </section>
      </TabsContent>
    </Tabs>

    <!-- 插件详情抽屉 -->
    <PluginDetailSheet
      v-model:open="detailSheetOpen"
      :plugin="detailPlugin"
      :saving="detailPlugin ? pluginStore.isSaving(detailPlugin.id) : false"
      @toggle-enabled="handleTogglePlugin"
      @open-settings="handleOpenSettingsFromDetail"
      @go-hosts="goServersOverview"
    />

    <!-- 全局插件配置抽屉（如域名商多账号） -->
    <PluginSettingsSheet
      v-model:open="settingsSheetOpen"
      :plugin-id="editingPluginId"
      :plugin-name="editingPluginName"
    />
  </div>
</template>
