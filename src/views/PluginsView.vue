<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  Activity,
  ArrowUpRight,
  Boxes,
  Check,
  ChevronDown,
  ChevronUp,
  Container,
  Copy,
  Cpu,
  Globe,
  KeyRound,
  Network,
  RotateCcw,
  Settings2,
  Sparkles,
  Terminal,
  Waypoints,
} from 'lucide-vue-next'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Switch } from '@/components/ui'
import PluginSettingsSheet from '@/components/plugins/PluginSettingsSheet.vue'
import { useClaudeStore } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { useThemeStore } from '@/stores/theme'
import { formatAuditAction, formatFullLocalTime, formatTimeShort } from '@/components/host/hostFormat'
import type {
  AuditResult,
  AuditTargetType,
  KernelInfoResponse,
  PluginId,
  ThemePreset,
} from '@/types/domain'

const route = useRoute()
const router = useRouter()
const pluginStore = usePluginStore()
const opsStore = useOpsStore()
const themeStore = useThemeStore()
const claudeStore = useClaudeStore()

const activeThemeChoice = themeStore.activeThemeChoice
const DEFAULT_AUDIT_ROWS = 20
const auditFilter = ref<'all' | AuditResult>('all')
const auditExpanded = ref(false)

const kernelInfo = ref<KernelInfoResponse | null>(null)
const copiedPubkey = ref(false)
let copiedPubkeyTimer: ReturnType<typeof setTimeout> | null = null

const settingsSheetOpen = ref(false)
const editingPluginId = ref<PluginId | null>(null)
const editingPluginName = ref<string>('')

const GLOBAL_CONFIGURABLE_PLUGINS = new Set<PluginId>(['domains'])
const HOST_SCOPED_PLUGINS = new Set<PluginId>(['bt-panel'])

const THEME_SWATCHES: Array<{
  id: ThemePreset | 'looseleaf'
  name: string
  subtitle: string
  railBg: string
  canvasBg: string
  accent: string
  cardBg: string
  railBorder: string
}> = [
  {
    id: 'console',
    name: '深岩侧栏',
    subtitle: '深色导航栏 · 钴蓝高亮',
    railBg: '#0f172a',
    canvasBg: '#eef2f7',
    accent: '#2563eb',
    cardBg: '#ffffff',
    railBorder: '#1e293b',
  },
  {
    id: 'teal',
    name: '青绿科技',
    subtitle: '明亮导航栏 · 青绿强调',
    railBg: '#ffffff',
    canvasBg: '#f0f5f4',
    accent: '#0d9488',
    cardBg: '#ffffff',
    railBorder: '#d5e3e0',
  },
  {
    id: 'looseleaf',
    name: '纸墨手绘',
    subtitle: '活页纸面 · 暖色墨线',
    railBg: '#f5f0e6',
    canvasBg: '#faf7f0',
    accent: '#c4622d',
    cardBg: '#fffdf8',
    railBorder: '#d6ccb8',
  },
]

const PLUGIN_VISUALS: Record<
  string,
  { icon: typeof Activity; tileClass: string }
> = {
  monitoring: {
    icon: Activity,
    tileClass: 'bg-blue-50 text-blue-600 border-blue-200/80 dark:bg-blue-950/60 dark:text-blue-400 dark:border-blue-800/60',
  },
  systemd: {
    icon: Cpu,
    tileClass: 'bg-amber-50 text-amber-600 border-amber-200/80 dark:bg-amber-950/60 dark:text-amber-400 dark:border-amber-800/60',
  },
  docker: {
    icon: Container,
    tileClass: 'bg-sky-50 text-sky-600 border-sky-200/80 dark:bg-sky-950/60 dark:text-sky-400 dark:border-sky-800/60',
  },
  network: {
    icon: Network,
    tileClass: 'bg-emerald-50 text-emerald-600 border-emerald-200/80 dark:bg-emerald-950/60 dark:text-emerald-400 dark:border-emerald-800/60',
  },
  nginx: {
    icon: Waypoints,
    tileClass: 'bg-teal-50 text-teal-600 border-teal-200/80 dark:bg-teal-950/60 dark:text-teal-400 dark:border-teal-800/60',
  },
  domains: {
    icon: Globe,
    tileClass: 'bg-orange-50 text-orange-600 border-orange-200/80 dark:bg-orange-950/60 dark:text-orange-400 dark:border-orange-800/60',
  },
  ssh: {
    icon: KeyRound,
    tileClass: 'bg-slate-100 text-slate-600 border-slate-200/80 dark:bg-slate-800/70 dark:text-slate-300 dark:border-slate-700/60',
  },
  'web-ssh': {
    icon: Terminal,
    tileClass: 'bg-indigo-50 text-indigo-600 border-indigo-200/80 dark:bg-indigo-950/60 dark:text-indigo-400 dark:border-indigo-800/60',
  },
  'bt-panel': {
    icon: Boxes,
    tileClass: 'bg-purple-50 text-purple-600 border-purple-200/80 dark:bg-purple-950/60 dark:text-purple-400 dark:border-purple-800/60',
  },
}

const kernelArchSummary = computed(() => {
  const artifacts = kernelInfo.value?.availableArtifacts ?? []
  const archs: string[] = []
  if (artifacts.some((a) => a.includes('amd64'))) archs.push('amd64')
  if (artifacts.some((a) => a.includes('arm64'))) archs.push('arm64')
  return archs.length > 0 ? archs.join(' / ') : '待构建'
})

const claudeConfig = computed(() => claudeStore.config.value)

watch(
  () => route.hash,
  (hash) => {
    if (hash === '#claude') {
      claudeStore.openSettingsSheet()
      void router.replace({ hash: '' })
    }
  },
  { immediate: true },
)

onMounted(async () => {
  void claudeStore.loadConfig()
  try {
    kernelInfo.value = await opsStore.getKernelInfo()
  } catch {
    kernelInfo.value = null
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

function openPluginSettings(id: PluginId, name: string) {
  editingPluginId.value = id
  editingPluginName.value = name
  settingsSheetOpen.value = true
}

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
  endpoint: '站点',
  plugin: '插件',
  claude: 'Claude',
  bt_panel: '宝塔',
}

const functionalPlugins = computed(() =>
  pluginStore.toggleablePlugins.value.filter((p) => p.category !== 'appearance'),
)

const isDefaultPluginState = computed(() =>
  pluginStore.toggleablePlugins.value.every((p) => p.enabled === p.defaultEnabled),
)

const filteredAuditLogs = computed(() => {
  if (auditFilter.value === 'all') return opsStore.auditLogs.value
  return opsStore.auditLogs.value.filter((entry) => entry.result === auditFilter.value)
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

const blockedCount = computed(
  () => opsStore.auditLogs.value.filter((entry) => entry.result === 'blocked').length,
)

function goHostAudit(hostId: string) {
  if (!hostId || hostId === 'global') return
  router.push({ path: `/hosts/${hostId}`, query: { tab: 'audit' } })
}
</script>

<template>
  <div class="mx-auto max-w-[1360px] space-y-5">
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
          <span>ohpd v{{ kernelInfo.version }}</span>
          <span class="text-ink-faint">·</span>
          <span>旧样本 {{ kernelInfo.staleThresholdSec }}s / 断联 {{ kernelInfo.disconnectThresholdSec }}s</span>
          <span class="text-ink-faint">·</span>
          <span>架构 {{ kernelArchSummary }}</span>
        </div>
      </div>

      <div class="flex flex-wrap items-center gap-2">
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

    <!-- 外观主题（3 张可视化主题色卡） -->
    <section aria-labelledby="theme-heading" class="space-y-2.5">
      <h2 id="theme-heading" class="font-hand text-[15px] font-semibold text-ink">
        外观主题
      </h2>

      <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
        <button
          v-for="swatch in THEME_SWATCHES"
          :key="swatch.id"
          type="button"
          :aria-pressed="activeThemeChoice === swatch.id"
          class="group flex cursor-pointer items-center gap-3 rounded-lg border bg-card p-3 text-left transition-all"
          :class="
            activeThemeChoice === swatch.id
              ? 'border-[var(--ll-marker)] ring-2 ring-[var(--ll-marker)]/20 shadow-[var(--ll-shadow)]'
              : 'border-border shadow-[var(--ll-shadow-sm)] hover:-translate-y-[1px] hover:border-[var(--ll-border-strong)] hover:shadow-[var(--ll-shadow-hover)]'
          "
          @click="themeStore.selectTheme(swatch.id)"
        >
          <!-- Mini Layout Swatch Preview -->
          <div
            class="flex h-11 w-16 shrink-0 overflow-hidden rounded-md border"
            :style="{
              backgroundColor: swatch.canvasBg,
              borderColor: swatch.railBorder,
            }"
            aria-hidden="true"
          >
            <div
              class="flex w-4 flex-col gap-1 border-r p-1"
              :style="{
                backgroundColor: swatch.railBg,
                borderColor: swatch.railBorder,
              }"
            >
              <span class="h-1.5 w-1.5 rounded-sm" :style="{ backgroundColor: swatch.accent }" />
              <span class="h-1 w-full rounded-full opacity-55" :style="{ backgroundColor: swatch.accent }" />
              <span class="h-1 w-2/3 rounded-full bg-slate-400/40" />
            </div>
            <div class="flex flex-1 flex-col gap-1 p-1.5">
              <div
                class="h-2.5 w-full rounded-[2px] border"
                :style="{ backgroundColor: swatch.cardBg, borderColor: swatch.railBorder }"
              />
              <div class="grid flex-1 grid-cols-2 gap-1">
                <div
                  class="rounded-[2px] border"
                  :style="{ backgroundColor: swatch.cardBg, borderColor: swatch.railBorder }"
                />
                <div
                  class="rounded-[2px] border"
                  :style="{ backgroundColor: swatch.cardBg, borderColor: swatch.railBorder }"
                />
              </div>
            </div>
          </div>

          <div class="min-w-0 flex-1">
            <div class="flex items-center justify-between gap-1.5">
              <span class="text-[13.5px] font-semibold text-ink">
                {{ swatch.name }}
              </span>
              <span
                v-if="activeThemeChoice === swatch.id"
                class="inline-flex h-4 w-4 shrink-0 items-center justify-center rounded-full text-white"
                :style="{ backgroundColor: swatch.accent }"
              >
                <Check class="h-2.5 w-2.5" />
              </span>
            </div>
            <p class="mt-0.5 text-[11.5px] text-ink-muted">
              {{ swatch.subtitle }}
            </p>
          </div>
        </button>
      </div>
    </section>

    <!-- 系统核心组件（原生核心，不可卸载） -->
    <section id="claude" aria-labelledby="core-components-heading" class="scroll-mt-16 space-y-2.5">
      <h2 id="core-components-heading" class="font-hand text-[15px] font-semibold text-ink">
        系统核心组件
      </h2>

      <div class="grid grid-cols-1 gap-2.5 md:grid-cols-2 xl:grid-cols-3">
        <InkCard
          seed="core-card:claude"
          density="crisp"
          padding="sm"
          :status="claudeConfig?.globalWriteKillSwitch ? 'danger' : 'none'"
        >
          <div class="flex items-start justify-between gap-3">
            <div class="flex min-w-0 flex-1 items-start gap-2.5">
              <span
                class="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-md border bg-violet-50 text-violet-600 border-violet-200/80 dark:bg-violet-950/60 dark:text-violet-400 dark:border-violet-800/60"
                aria-hidden="true"
              >
                <Sparkles class="h-4 w-4" />
              </span>

              <div class="min-w-0 flex-1 space-y-1">
                <div class="flex flex-wrap items-center gap-1.5">
                  <span class="text-[13.5px] font-semibold text-ink">
                    Claude AI 运维中枢
                  </span>
                  <Badge variant="secondary" size="xs">系统核心</Badge>
                </div>

                <p class="text-xs leading-snug text-ink-muted">
                  全局运维对话、MCP 工具层、实时终端直播与按主机权限授权
                </p>

                <div class="flex flex-wrap items-center gap-1.5 pt-0.5">
                  <Badge
                    v-if="claudeConfig?.configured"
                    variant="ok"
                    size="xs"
                    mono
                    class="max-w-[200px] truncate"
                    :title="
                      claudeConfig.customModels[0] || claudeConfig.defaultModel
                        ? `已配置 · ${claudeConfig.customModels[0] || claudeConfig.defaultModel}`
                        : '已配置 · 按接口拉取模型'
                    "
                  >
                    {{
                      claudeConfig.customModels[0] || claudeConfig.defaultModel
                        ? `已配置 · ${claudeConfig.customModels[0] || claudeConfig.defaultModel}`
                        : '已配置 · 已就绪'
                    }}
                  </Badge>
                  <Badge v-else-if="claudeConfig" variant="warn" size="xs">
                    未配置 API
                  </Badge>
                  <Badge
                    v-if="claudeConfig?.globalWriteKillSwitch"
                    variant="danger"
                    size="xs"
                  >
                    写权限已急停
                  </Badge>
                </div>
              </div>
            </div>

            <div class="flex shrink-0 items-center pt-0.5">
              <Button
                size="xs"
                variant="outline"
                class="h-6 px-2 text-[11px]"
                @click="claudeStore.openSettingsSheet()"
              >
                <Settings2 class="h-3 w-3" />
                <span>配置</span>
              </Button>
            </div>
          </div>
        </InkCard>
      </div>
    </section>

    <!-- 功能插件（3 列简洁网格 + 彩色图标瓦片 + 停用沉降态） -->
    <section aria-labelledby="plugins-heading" class="space-y-2.5">
      <h2 id="plugins-heading" class="font-hand text-[15px] font-semibold text-ink">
        功能插件
      </h2>

      <div class="grid grid-cols-1 gap-2.5 md:grid-cols-2 xl:grid-cols-3">
        <InkCard
          v-for="plugin in functionalPlugins"
          :key="plugin.id"
          :seed="`plugin-card:${plugin.id}`"
          density="crisp"
          padding="sm"
          :class="!plugin.enabled ? 'opacity-65 bg-muted/45 shadow-none' : ''"
        >
          <div class="flex items-start justify-between gap-3">
            <div class="flex min-w-0 flex-1 items-start gap-2.5">
              <span
                class="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-md border"
                :class="
                  plugin.enabled
                    ? (PLUGIN_VISUALS[plugin.id]?.tileClass ?? 'bg-muted text-ink-2 border-border')
                    : 'border-border bg-muted/70 text-ink-faint'
                "
                aria-hidden="true"
              >
                <component
                  :is="PLUGIN_VISUALS[plugin.id]?.icon ?? Activity"
                  class="h-4 w-4"
                />
              </span>

              <div class="min-w-0 flex-1 space-y-0.5">
                <div class="flex flex-wrap items-center gap-1.5">
                  <span class="text-[13.5px] font-semibold text-ink">
                    {{ plugin.name }}
                  </span>
                  <Badge v-if="HOST_SCOPED_PLUGINS.has(plugin.id)" variant="secondary" size="xs">
                    按主机配置
                  </Badge>
                </div>
                <p class="text-xs leading-snug text-ink-muted">
                  {{ plugin.shortDesc }}
                </p>
              </div>
            </div>

            <div class="flex shrink-0 items-center gap-2 pt-0.5">
              <Button
                v-if="GLOBAL_CONFIGURABLE_PLUGINS.has(plugin.id)"
                size="xs"
                variant="outline"
                class="h-6 px-2 text-[11px]"
                @click="openPluginSettings(plugin.id, plugin.name)"
              >
                <Settings2 class="h-3 w-3" />
                <span>配置</span>
              </Button>
              <Switch
                :model-value="plugin.enabled"
                :aria-label="`切换 ${plugin.name}`"
                @update:model-value="pluginStore.setPluginEnabled(plugin.id, $event)"
              />
            </div>
          </div>
        </InkCard>
      </div>
    </section>

    <!-- 操作记录 -->
    <section aria-labelledby="audit-heading" class="space-y-2.5">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2">
          <h2 id="audit-heading" class="font-hand text-[15px] font-semibold text-ink">
            操作记录
          </h2>
          <Badge variant="secondary" size="xs" mono>
            {{ opsStore.auditLogs.value.length }}
          </Badge>
        </div>

        <div class="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            class="h-6 cursor-pointer rounded-md border px-2 text-[11px] font-medium transition-colors"
            :class="
              auditFilter === 'all'
                ? 'border-primary bg-primary text-primary-foreground'
                : 'border-border bg-card text-muted-foreground hover:bg-accent hover:text-foreground'
            "
            @click="auditFilter = 'all'"
          >
            全部 ({{ opsStore.auditLogs.value.length }})
          </button>
          <button
            type="button"
            class="h-6 cursor-pointer rounded-md border px-2 text-[11px] font-medium transition-colors"
            :class="
              auditFilter === 'success'
                ? 'border-[var(--ll-ok-border)] bg-status-ok-bg font-semibold text-status-ok'
                : 'border-border bg-card text-muted-foreground hover:bg-accent hover:text-foreground'
            "
            @click="auditFilter = 'success'"
          >
            成功
          </button>
          <button
            type="button"
            class="h-6 cursor-pointer rounded-md border px-2 text-[11px] font-medium transition-colors"
            :class="
              auditFilter === 'blocked'
                ? 'border-[var(--ll-danger-border)] bg-status-danger-bg font-semibold text-status-danger'
                : 'border-border bg-card text-muted-foreground hover:bg-accent hover:text-foreground'
            "
            @click="auditFilter = 'blocked'"
          >
            已拦截 ({{ blockedCount }})
          </button>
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
                      :status="
                        entry.result === 'success'
                          ? 'ok'
                          : entry.result === 'blocked'
                            ? 'danger'
                            : 'warn'
                      "
                      :label="
                        entry.result === 'success'
                          ? '成功'
                          : entry.result === 'blocked'
                            ? '已拦截'
                            : '失败'
                      "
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

    <PluginSettingsSheet
      v-model:open="settingsSheetOpen"
      :plugin-id="editingPluginId"
      :plugin-name="editingPluginName"
    />
  </div>
</template>
