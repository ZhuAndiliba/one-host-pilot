<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  Activity,
  ArrowUpRight,
  Check,
  Copy,
  Cpu,
  FileClock,
  Info,
  KeyRound,
  Lock,
  Palette,
  PenTool,
  RotateCcw,
  Settings2,
  ShieldCheck,
  SlidersHorizontal,
} from 'lucide-vue-next'
import { InkBadge, InkCard, InkDivider } from '@/components/looseleaf'
import { Badge, Button, Switch } from '@/components/ui'
import PluginSettingsSheet from '@/components/plugins/PluginSettingsSheet.vue'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { useThemeStore } from '@/stores/theme'
import { formatAuditAction, formatFullLocalTime, formatTimeShort } from '@/components/host/hostFormat'
import type { AuditResult, AuditTargetType, KernelInfoResponse, PluginId } from '@/types/domain'

const router = useRouter()
const pluginStore = usePluginStore()
const opsStore = useOpsStore()
const themeStore = useThemeStore()

const isLooseleaf = themeStore.isLooseleaf
const auditFilter = ref<'all' | AuditResult>('all')

const kernelInfo = ref<KernelInfoResponse | null>(null)
const copiedPubkey = ref(false)
let copiedPubkeyTimer: ReturnType<typeof setTimeout> | null = null

const settingsSheetOpen = ref(false)
const editingPluginId = ref<PluginId | null>(null)
const editingPluginName = ref<string>('')

const GLOBAL_CONFIGURABLE_PLUGINS = new Set<PluginId>(['claude', 'domains'])
const HOST_SCOPED_PLUGINS = new Set<PluginId>(['bt-panel'])

const kernelArchSummary = computed(() => {
  const artifacts = kernelInfo.value?.availableArtifacts ?? []
  const archs: string[] = []
  if (artifacts.some((a) => a.includes('amd64'))) archs.push('amd64')
  if (artifacts.some((a) => a.includes('arm64'))) archs.push('arm64')
  return archs.length > 0 ? archs.join(' / ') : '待构建'
})

onMounted(async () => {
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
    opsStore.setFeedback('warn', '浏览器剪贴板受限，请在「主机设置」中手动复制公钥命令。')
  }
}

function openPluginSettings(id: PluginId, name: string) {
  editingPluginId.value = id
  editingPluginName.value = name
  settingsSheetOpen.value = true
}

const KERNEL_CAPABILITIES = [
  {
    id: 'identity',
    title: '主机身份',
    desc: '维护节点唯一 ID、系统信息与独立 ohp-probe 只读凭据标识',
    icon: Cpu,
  },
  {
    id: 'connection',
    title: '探针连接',
    desc: '心跳保活、采样内容变化判定（旧样本 / 断联 ≠ 恢复）',
    icon: Activity,
  },
  {
    id: 'permission',
    title: '权限边界',
    desc: '严格隔离只读采集、受控写操作与只读助手权限面',
    icon: KeyRound,
  },
  {
    id: 'confirm',
    title: '二次确认',
    desc: '所有高/中风险变更须经内核确认框并拦截断联节点写操作',
    icon: ShieldCheck,
  },
  {
    id: 'audit',
    title: '操作审计',
    desc: '插件开关、运维确认、拦截与备注修改全量写入审计流水',
    icon: FileClock,
  },
  {
    id: 'theme-engine',
    title: '默认主题引擎（shadcn/ui）',
    desc: '内核内置 Neutral/Zinc 现代默认外观，任何外观主题插件停用后自动回退至此基线',
    icon: Palette,
  },
] as const

const TARGET_TYPE_LABELS: Record<AuditTargetType, string> = {
  host: '主机',
  systemd: 'systemd',
  docker: 'Docker',
  firewall: '防火墙',
  nginx: 'Nginx',
  ssh_key: 'SSH 公钥',
  service: '服务',
  domain: '注册域',
  endpoint: '入口',
  plugin: '插件',
  claude: 'Claude',
  bt_panel: '宝塔面板',
}

const appearancePlugins = computed(() =>
  pluginStore.plugins.value.filter((p) => p.category === 'appearance'),
)

const functionalPlugins = computed(() =>
  pluginStore.plugins.value.filter((p) => p.category !== 'appearance'),
)

const isDefaultPluginState = computed(() =>
  pluginStore.plugins.value.every((p) => p.enabled === p.defaultEnabled),
)

const filteredAuditLogs = computed(() => {
  if (auditFilter.value === 'all') return opsStore.auditLogs.value
  return opsStore.auditLogs.value.filter((entry) => entry.result === auditFilter.value)
})

const blockedCount = computed(
  () => opsStore.auditLogs.value.filter((entry) => entry.result === 'blocked').length,
)

function formatTimestamp(iso: string): string {
  return formatTimeShort(iso)
}

function goHostAudit(hostId: string) {
  router.push({ path: `/hosts/${hostId}`, query: { tab: 'audit' } })
}
</script>

<template>
  <div class="space-y-4">
    <!-- Section 1: Immutable Microkernel -->
    <section aria-labelledby="kernel-heading" class="space-y-2.5">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2">
          <h2 id="kernel-heading" class="font-hand text-[16px] font-semibold text-ink">
            不可关闭的微内核
          </h2>
          <InkBadge status="accent" label="核心常驻" size="xs" />
        </div>
        <span class="text-xs text-ink-muted">
          提供 OH Pilot 所有上层插件共用的身份、连接、确认、审计与默认主题底座
        </span>
      </div>

      <!-- 实时微内核运行信息条（版本 / 探针阈值 / 托管架构 / 主控 SSH 公钥一键复制） -->
      <div
        v-if="kernelInfo"
        class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-muted/35 px-3 py-2 text-xs"
      >
        <div class="font-mono-num flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-ink-2">
          <span class="font-medium text-ink">ohpd v{{ kernelInfo.version }}</span>
          <span class="text-ink-faint">·</span>
          <span>
            旧样本 <strong class="text-ink">{{ kernelInfo.staleThresholdSec }}s</strong> / 断联
            <strong class="text-ink">{{ kernelInfo.disconnectThresholdSec }}s</strong>
          </span>
          <span class="text-ink-faint">·</span>
          <span>
            已托管探针架构：<strong class="text-ink">{{ kernelArchSummary }}</strong>
          </span>
        </div>

        <Button
          v-if="kernelInfo.addPubkeyCommand"
          size="xs"
          :variant="copiedPubkey ? 'default' : 'outline'"
          @click="copyMasterPubkeyCommand"
        >
          <Check v-if="copiedPubkey" class="h-3 w-3" />
          <Copy v-else class="h-3 w-3" />
          <span>{{ copiedPubkey ? '已复制公钥命令' : '复制主控 SSH 公钥命令' }}</span>
        </Button>
      </div>

      <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
        <InkCard
          v-for="cap in KERNEL_CAPABILITIES"
          :key="cap.id"
          :seed="`kernel-cap:${cap.id}`"
          :status="cap.id === 'theme-engine' ? (isLooseleaf ? 'muted' : 'online') : 'online'"
          status-position="top"
          padding="sm"
        >
          <div class="flex items-center justify-between gap-1.5">
            <span class="font-hand inline-flex items-center gap-1.5 text-[13.5px] font-semibold text-ink">
              <component :is="cap.icon" class="h-3.5 w-3.5 text-[var(--ll-marker)]" aria-hidden="true" />
              {{ cap.title }}
            </span>
            <div class="flex shrink-0 items-center gap-1">
              <Badge
                v-if="cap.id === 'theme-engine'"
                :variant="isLooseleaf ? 'outline' : 'ok'"
                size="xs"
              >
                {{ isLooseleaf ? '待命基线' : '当前生效' }}
              </Badge>
              <Lock class="h-3 w-3 shrink-0 text-ink-faint" title="微内核不可关闭" aria-hidden="true" />
            </div>
          </div>
          <p class="mt-1.5 text-[11px] leading-relaxed text-ink-muted">
            {{ cap.desc }}
          </p>
        </InkCard>
      </div>
    </section>

    <InkDivider seed="plugins-section-div" label="内置可开关插件" />

    <!-- Section 2: Built-in Toggleable Plugins -->
    <section aria-labelledby="plugins-heading" class="space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-2">
          <h2 id="plugins-heading" class="font-hand text-[16px] font-semibold text-ink">
            内置可开关插件
          </h2>
          <Badge variant="outline" size="sm" mono>
            已启用 {{ pluginStore.enabledCount.value }} / {{ pluginStore.totalCount.value }}
          </Badge>
          <InkBadge
            :status="isLooseleaf ? 'accent' : 'ok'"
            :label="isLooseleaf ? '当前外观：Looseleaf 手绘纸墨' : '当前外观：shadcn/ui 默认'"
            size="xs"
          />
        </div>

        <Button
          variant="outline"
          size="xs"
          :disabled="isDefaultPluginState"
          @click="pluginStore.resetPlugins()"
        >
          <RotateCcw class="h-3 w-3" />
          恢复默认插件配置
        </Button>
      </div>

      <!-- Policy statement (No plugin store / non-destructive disable) -->
      <div
        :class="
          isLooseleaf
            ? 'll-ink-shadow-sm flex items-start gap-2 rounded-[var(--ll-radius)] border-[1.5px] border-dashed border-[var(--ll-border)] bg-surface/85 px-3 py-2 text-xs leading-relaxed text-ink-2'
            : 'flex items-start gap-2 rounded-lg border border-dashed border-border bg-muted/40 px-3 py-2 text-xs leading-relaxed text-ink-2'
        "
      >
        <Info class="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--ll-marker)]" aria-hidden="true" />
        <p>
          所有能力与皮肤均为随 ohpd 主控统一发行的内置插件（不设插件商店、不支持第三方上传）。
          <strong class="font-semibold text-ink">
            停用功能插件仅隐藏对应界面入口，停用外观主题插件自动回退至内核默认 shadcn/ui 主题，绝不删除任何历史数据，也不会停止宿主机上的真实服务与探针。
          </strong>
          开关状态持久化保存在 ohpd 控制面数据库，每次切换实时记入下方审计日志。
        </p>
      </div>

      <!-- Subsection 2A: Appearance Theme Plugins -->
      <div class="space-y-2.5">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <Palette class="h-3.5 w-3.5 text-[var(--ll-marker)]" aria-hidden="true" />
            <h3 class="font-hand text-[14px] font-semibold text-ink">外观主题插件</h3>
            <Badge variant="secondary" size="xs" mono>
              {{ appearancePlugins.length }}
            </Badge>
          </div>
          <span class="text-[11px] text-ink-muted">
            默认使用内核 shadcn/ui（Neutral/Zinc）基线，可按需一键启用手绘纸墨外观层
          </span>
        </div>

        <div class="grid grid-cols-1 gap-3">
          <InkCard
            v-for="plugin in appearancePlugins"
            :key="plugin.id"
            :seed="`plugin-card:${plugin.id}`"
            :status="plugin.enabled ? 'ok' : 'none'"
            :selected="plugin.enabled"
            density="crisp"
            padding="sm"
          >
            <template #header>
              <div class="flex items-start justify-between gap-3">
                <div class="min-w-0 space-y-1">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <PenTool class="h-3.5 w-3.5 shrink-0 text-[var(--ll-marker)]" aria-hidden="true" />
                    <h4 class="font-hand text-[14.5px] font-semibold text-ink">
                      {{ plugin.name }}
                    </h4>
                    <Badge variant="secondary" size="xs" mono>
                      {{ plugin.id }}
                    </Badge>
                    <Badge variant="outline" size="xs">
                      {{ plugin.categoryLabel }}
                    </Badge>
                    <Badge variant="muted" size="xs">
                      默认关闭
                    </Badge>
                  </div>
                  <p class="text-xs leading-relaxed text-ink-2">
                    {{ plugin.shortDesc }}
                  </p>
                </div>

                <div class="flex shrink-0 items-center gap-2.5 pt-0.5">
                  <InkBadge
                    :status="plugin.enabled ? 'ok' : 'muted'"
                    :label="plugin.enabled ? '已生效' : '未启用（shadcn 默认）'"
                    size="xs"
                  />
                  <Switch
                    :model-value="plugin.enabled"
                    :aria-label="`切换 ${plugin.name} 插件开关`"
                    @update:model-value="pluginStore.setPluginEnabled(plugin.id, $event)"
                  />
                </div>
              </div>
            </template>

            <div class="space-y-2 text-[11px]">
              <!-- Interactive Theme Comparison Strip (Click either card to switch immediately) -->
              <div
                class="grid grid-cols-1 gap-2 sm:grid-cols-2"
              >
                <button
                  type="button"
                  :aria-pressed="!plugin.enabled"
                  class="cursor-pointer text-left transition-all"
                  :class="
                    !plugin.enabled
                      ? isLooseleaf
                        ? 'rounded-[5px] border-[1.5px] border-[var(--ll-ok-border)] bg-status-ok-bg/60 px-2.5 py-2'
                        : 'rounded-md border border-[var(--ll-ok-border)] bg-status-ok-bg px-2.5 py-2'
                      : isLooseleaf
                        ? 'll-ink-press rounded-[5px] border border-[var(--ll-border)] bg-paper/70 px-2.5 py-2 hover:bg-surface-hover'
                        : 'rounded-md border border-border bg-muted/35 px-2.5 py-2 hover:border-[var(--ll-border-strong)] hover:bg-accent/60'
                  "
                  @click="pluginStore.setPluginEnabled(plugin.id, false)"
                >
                  <div class="flex items-center justify-between gap-2">
                    <span class="font-medium text-ink">shadcn/ui 默认主题（内核内置）</span>
                    <Badge :variant="!plugin.enabled ? 'ok' : 'secondary'" size="xs">
                      {{ !plugin.enabled ? '当前生效' : '点击切回' }}
                    </Badge>
                  </div>
                  <p class="mt-0.5 text-[10.5px] text-ink-muted">
                    Neutral / Zinc 极简工程风 · 纯净画布、1px 细边框、光滑进度条、零手绘装饰
                  </p>
                </button>

                <button
                  type="button"
                  :aria-pressed="plugin.enabled"
                  class="cursor-pointer text-left transition-all"
                  :class="
                    plugin.enabled
                      ? isLooseleaf
                        ? 'll-marker-highlight rounded-[5px] border-[1.5px] border-[var(--ll-border-strong)] px-2.5 py-2'
                        : 'rounded-md border border-[var(--ll-ok-border)] bg-status-ok-bg px-2.5 py-2'
                      : isLooseleaf
                        ? 'll-ink-press rounded-[5px] border border-[var(--ll-border)] bg-paper/70 px-2.5 py-2 hover:bg-surface-hover'
                        : 'rounded-md border border-border bg-muted/35 px-2.5 py-2 hover:border-[var(--ll-border-strong)] hover:bg-accent/60'
                  "
                  @click="pluginStore.setPluginEnabled(plugin.id, true)"
                >
                  <div class="flex items-center justify-between gap-2">
                    <span class="font-medium text-ink">Looseleaf 纸墨手绘（外观插件）</span>
                    <Badge :variant="plugin.enabled ? 'ok' : 'default'" size="xs">
                      {{ plugin.enabled ? '当前生效' : '一键开启' }}
                    </Badge>
                  </div>
                  <p class="mt-0.5 text-[10.5px] text-ink-muted">
                    双笔 SVG 墨线、20px 活页点阵纸、装订孔红双线、硬偏移墨影与斜纹排线进度条
                  </p>
                </button>
              </div>

              <!-- Contributed Theme Layers -->
              <div v-if="plugin.contributes.themeLayers?.length" class="flex flex-wrap items-center gap-1.5">
                <span class="text-ink-muted">外观扩展层：</span>
                <Badge
                  v-for="layer in plugin.contributes.themeLayers"
                  :key="`layer:${layer}`"
                  :variant="plugin.enabled ? 'default' : 'outline'"
                  size="xs"
                >
                  外观层 · {{ layer }}
                </Badge>
              </div>

              <p class="rounded-md border border-border bg-muted/40 px-2.5 py-1.5 leading-relaxed text-ink-muted">
                {{ plugin.disableImpactNote }}
              </p>
            </div>
          </InkCard>
        </div>
      </div>

      <!-- Subsection 2B: Operational Functional Plugins -->
      <div class="space-y-2.5">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <SlidersHorizontal class="h-3.5 w-3.5 text-[var(--ll-marker)]" aria-hidden="true" />
            <h3 class="font-hand text-[14px] font-semibold text-ink">运维功能插件</h3>
            <Badge variant="secondary" size="xs" mono>
              {{ functionalPlugins.filter((p) => p.enabled).length }}/{{ functionalPlugins.length }}
            </Badge>
          </div>
          <span class="text-[11px] text-ink-muted">
            控制总览卡片摘要、左侧导航菜单与单机详情页签
          </span>
        </div>

        <div class="grid grid-cols-1 gap-3 lg:grid-cols-2">
          <InkCard
            v-for="plugin in functionalPlugins"
            :key="plugin.id"
            :seed="`plugin-card:${plugin.id}`"
            :status="plugin.enabled ? 'ok' : 'muted'"
            :density="plugin.enabled ? 'crisp' : 'subtle'"
            padding="sm"
          >
            <template #header>
              <div class="flex items-start justify-between gap-3">
                <div class="min-w-0 space-y-1">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <h4 class="font-hand text-[14.5px] font-semibold text-ink">
                      {{ plugin.name }}
                    </h4>
                    <Badge variant="secondary" size="xs" mono>
                      {{ plugin.id }}
                    </Badge>
                    <Badge variant="outline" size="xs">
                      {{ plugin.categoryLabel }}
                    </Badge>
                    <Badge v-if="!plugin.defaultEnabled" variant="muted" size="xs">
                      默认关闭
                    </Badge>
                    <Badge
                      v-if="HOST_SCOPED_PLUGINS.has(plugin.id)"
                      variant="outline"
                      size="xs"
                    >
                      按主机单独配置
                    </Badge>
                  </div>
                  <p class="text-xs leading-relaxed text-ink-2">
                    {{ plugin.shortDesc }}
                  </p>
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
                    配置
                  </Button>
                  <InkBadge
                    :status="plugin.enabled ? 'ok' : 'muted'"
                    :label="plugin.enabled ? '已启用' : '已停用'"
                    size="xs"
                  />
                  <Switch
                    :model-value="plugin.enabled"
                    :aria-label="`切换 ${plugin.name} 插件开关`"
                    @update:model-value="pluginStore.setPluginEnabled(plugin.id, $event)"
                  />
                </div>
              </div>
            </template>

            <!-- Contributed UI extension points -->
            <div class="space-y-2 text-[11px]">
              <div class="flex flex-wrap items-center gap-1.5">
                <span class="text-ink-muted">扩展界面：</span>

                <template v-if="plugin.contributes.navItems?.length">
                  <Badge
                    v-for="nav in plugin.contributes.navItems"
                    :key="`nav:${nav}`"
                    :variant="plugin.enabled ? 'default' : 'muted'"
                    size="xs"
                  >
                    入口 · {{ nav }}
                  </Badge>
                </template>

                <template v-if="plugin.contributes.cardSummaries?.length">
                  <Badge
                    v-for="sum in plugin.contributes.cardSummaries"
                    :key="`sum:${sum}`"
                    variant="outline"
                    size="xs"
                  >
                    卡片 · {{ sum }}
                  </Badge>
                </template>

                <template v-if="plugin.contributes.hostTabs?.length">
                  <Badge
                    v-for="tab in plugin.contributes.hostTabs"
                    :key="`tab:${tab}`"
                    variant="secondary"
                    size="xs"
                  >
                    单机页签 · {{ tab }}
                  </Badge>
                </template>

                <template v-if="plugin.contributes.runtimeProviders?.length">
                  <Badge
                    v-for="rp in plugin.contributes.runtimeProviders"
                    :key="`rp:${rp}`"
                    variant="outline"
                    size="xs"
                    mono
                  >
                    运行时 · {{ rp }}
                  </Badge>
                </template>

                <template v-if="plugin.contributes.hostActions?.length">
                  <Badge
                    v-for="act in plugin.contributes.hostActions"
                    :key="`act:${act}`"
                    variant="outline"
                    size="xs"
                  >
                    操作 · {{ act }}
                  </Badge>
                </template>
              </div>

              <p class="rounded-md border border-border bg-muted/40 px-2 py-1.5 leading-relaxed text-ink-muted">
                {{ plugin.disableImpactNote }}
              </p>
            </div>
          </InkCard>
        </div>
      </div>
    </section>

    <InkDivider seed="plugins-audit-div" label="全局内核操作审计记录" />

    <!-- Section 3: Live Global Kernel Audit Log -->
    <section aria-labelledby="audit-heading" class="space-y-2.5">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2">
          <h2 id="audit-heading" class="font-hand text-[16px] font-semibold text-ink">
            内核操作审计流水
          </h2>
          <Badge variant="secondary" size="xs" mono>
            共 {{ opsStore.auditLogs.value.length }} 条
          </Badge>
        </div>

        <div class="flex items-center gap-1.5">
          <button
            type="button"
            class="h-6 cursor-pointer border px-2 text-[11px] font-medium transition-all"
            :class="
              isLooseleaf
                ? [
                    'rounded-[4px]',
                    auditFilter === 'all'
                      ? 'll-marker-highlight ll-ink-shadow-sm border-[1.5px] border-[var(--ll-border-strong)] font-semibold text-ink'
                      : 'border-[var(--ll-border-subtle)] bg-surface text-ink-2 hover:border-[var(--ll-border)] hover:bg-surface-hover',
                  ]
                : [
                    'rounded-md',
                    auditFilter === 'all'
                      ? 'border-primary bg-primary text-primary-foreground'
                      : 'border-border bg-card text-muted-foreground hover:bg-accent hover:text-foreground',
                  ]
            "
            @click="auditFilter = 'all'"
          >
            全部 (<span class="font-mono-num">{{ opsStore.auditLogs.value.length }}</span>)
          </button>
          <button
            type="button"
            class="h-6 cursor-pointer border px-2 text-[11px] font-medium transition-all"
            :class="
              isLooseleaf
                ? [
                    'rounded-[4px]',
                    auditFilter === 'success'
                      ? 'll-ink-shadow-sm border-[1.5px] border-[var(--ll-ok-border)] bg-status-ok-bg font-semibold text-status-ok'
                      : 'border-[var(--ll-border-subtle)] bg-surface text-ink-2 hover:border-[var(--ll-border)] hover:bg-surface-hover',
                  ]
                : [
                    'rounded-md',
                    auditFilter === 'success'
                      ? 'border-[var(--ll-ok-border)] bg-status-ok-bg font-semibold text-status-ok'
                      : 'border-border bg-card text-muted-foreground hover:bg-accent hover:text-foreground',
                  ]
            "
            @click="auditFilter = 'success'"
          >
            成功
          </button>
          <button
            type="button"
            class="h-6 cursor-pointer border px-2 text-[11px] font-medium transition-all"
            :class="
              isLooseleaf
                ? [
                    'rounded-[4px]',
                    auditFilter === 'blocked'
                      ? 'll-ink-shadow-sm border-[1.5px] border-[var(--ll-danger-border)] bg-status-danger-bg font-semibold text-status-danger'
                      : 'border-[var(--ll-border-subtle)] bg-surface text-ink-2 hover:border-[var(--ll-border)] hover:bg-surface-hover',
                  ]
                : [
                    'rounded-md',
                    auditFilter === 'blocked'
                      ? 'border-[var(--ll-danger-border)] bg-status-danger-bg font-semibold text-status-danger'
                      : 'border-border bg-card text-muted-foreground hover:bg-accent hover:text-foreground',
                  ]
            "
            @click="auditFilter = 'blocked'"
          >
            已拦截 (<span class="font-mono-num">{{ blockedCount }}</span>)
          </button>
        </div>
      </div>

      <InkCard seed="global-audit-table" density="crisp" padding="none">
        <div v-if="filteredAuditLogs.length === 0" class="p-4 text-xs text-ink-muted">
          当前筛选条件下暂无内核审计记录。
        </div>

        <div v-else class="overflow-x-auto">
          <table class="w-full min-w-[760px] border-collapse text-left text-xs">
            <thead>
              <tr
                :class="
                  isLooseleaf
                    ? 'border-b border-[var(--ll-border)] bg-paper-2/70 text-[11px] text-ink-muted'
                    : 'border-b border-border bg-muted/50 text-[11px] text-muted-foreground'
                "
              >
                <th class="px-3 py-2 font-medium">时间</th>
                <th class="px-3 py-2 font-medium">操作者</th>
                <th class="px-3 py-2 font-medium">目标对象</th>
                <th class="px-3 py-2 font-medium">动作</th>
                <th class="px-3 py-2 font-medium">结果</th>
                <th class="px-3 py-2 font-medium">说明</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border">
              <tr
                v-for="entry in filteredAuditLogs"
                :key="entry.id"
                class="align-top transition-colors hover:bg-surface-hover/70"
              >
                <td
                  class="font-mono-num whitespace-nowrap px-3 py-2 text-[11px] text-ink-muted"
                  :title="formatFullLocalTime(entry.timestamp)"
                >
                  {{ formatTimestamp(entry.timestamp) }}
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
                      v-if="entry.hostId"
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
                    <Badge
                      v-if="entry.viaConfirmation"
                      variant="secondary"
                      size="xs"
                    >
                      二次确认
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
      </InkCard>
    </section>

    <PluginSettingsSheet
      v-model:open="settingsSheetOpen"
      :plugin-id="editingPluginId"
      :plugin-name="editingPluginName"
    />
  </div>
</template>
