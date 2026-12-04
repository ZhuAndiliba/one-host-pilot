<script setup lang="ts">
import { computed, type Component } from 'vue'
import { DialogDescription, DialogTitle } from 'reka-ui'
import {
  Activity,
  ArrowUpRight,
  Boxes,
  CheckCircle2,
  Compass,
  Info,
  LayoutGrid,
  Palette,
  Play,
  Server,
  Settings2,
  ShieldCheck,
  SlidersHorizontal,
  Tag,
  Wrench,
} from 'lucide-vue-next'
import { InkCard } from '@/components/looseleaf'
import { Badge, Button, Sheet, Switch } from '@/components/ui'
import type { PluginWithState } from '@/stores/plugins'
import type { PluginId, PluginScope } from '@/types/domain'

const props = withDefaults(
  defineProps<{
    open: boolean
    plugin: PluginWithState | null
    saving?: boolean
  }>(),
  {
    saving: false,
  },
)

const emit = defineEmits<{
  'update:open': [open: boolean]
  'toggle-enabled': [pluginId: PluginId, enabled: boolean]
  'open-settings': [plugin: PluginWithState]
  'go-hosts': []
}>()

interface ContributionGroup {
  key: string
  label: string
  icon: Component
  items: string[]
  mono?: boolean
}

function getScopeMeta(scope: PluginScope): {
  label: string
  variant: 'outline' | 'muted'
} {
  if (scope === 'global') return { label: '全局配置', variant: 'outline' }
  if (scope === 'host') return { label: '按主机配置', variant: 'outline' }
  return { label: '免配置', variant: 'muted' }
}

function getOriginMeta(plugin: PluginWithState): {
  label: string
  variant: 'default' | 'outline' | 'secondary'
} {
  if (plugin.builtin === false) {
    return { label: '社区扩展', variant: 'default' }
  }
  if (plugin.category === 'integration' || !plugin.defaultEnabled) {
    return { label: '可选集成', variant: 'outline' }
  }
  return { label: '内置模块', variant: 'secondary' }
}

const scopeMeta = computed(() =>
  props.plugin ? getScopeMeta(props.plugin.scope) : getScopeMeta('none'),
)

const originMeta = computed(() => (props.plugin ? getOriginMeta(props.plugin) : null))

const contributionGroups = computed<ContributionGroup[]>(() => {
  const plugin = props.plugin
  if (!plugin) return []

  const c = plugin.contributes ?? {}
  const groups: ContributionGroup[] = []

  if (c.hostTabs?.length) {
    groups.push({
      key: 'hostTabs',
      label: '主机详情页签',
      icon: LayoutGrid,
      items: c.hostTabs,
    })
  }
  if (c.navItems?.length) {
    groups.push({
      key: 'navItems',
      label: '一级导航入口',
      icon: Compass,
      items: c.navItems,
    })
  }
  if (c.cardSummaries?.length) {
    groups.push({
      key: 'cardSummaries',
      label: '总览卡片摘要',
      icon: Activity,
      items: c.cardSummaries,
    })
  }
  if (c.runtimeProviders?.length) {
    groups.push({
      key: 'runtimeProviders',
      label: '运行时提供者',
      icon: Boxes,
      items: c.runtimeProviders,
      mono: true,
    })
  }
  if (c.serviceActions?.length) {
    groups.push({
      key: 'serviceActions',
      label: '服务操作能力',
      icon: Play,
      items: c.serviceActions,
    })
  }
  if (c.hostActions?.length) {
    groups.push({
      key: 'hostActions',
      label: '主机治理动作',
      icon: Wrench,
      items: c.hostActions,
    })
  }
  if (plugin.hostSettingsSection?.title) {
    groups.push({
      key: 'hostSettingsSection',
      label: '主机设置扩展',
      icon: SlidersHorizontal,
      items: [plugin.hostSettingsSection.title],
    })
  }
  if (c.themeLayers?.length) {
    groups.push({
      key: 'themeLayers',
      label: '主题外观层',
      icon: Palette,
      items: c.themeLayers,
    })
  }

  return groups
})

const canOpenGlobalSettings = computed(() => Boolean(props.plugin?.hasGlobalSettings))

function handleToggle(next: boolean) {
  if (!props.plugin || props.plugin.toggleable === false) return
  emit('toggle-enabled', props.plugin.id, next)
}

function handleOpenSettings() {
  if (!props.plugin) return
  emit('open-settings', props.plugin)
}

function handleGoHosts() {
  emit('update:open', false)
  emit('go-hosts')
}
</script>

<template>
  <Sheet
    :open="open"
    side="right"
    size="md"
    :title="plugin?.name ?? '插件详情'"
    :description="plugin?.shortDesc"
    @update:open="emit('update:open', $event)"
  >
    <template v-if="plugin" #header>
      <div class="flex min-w-0 items-start gap-3">
        <span
          class="mt-0.5 flex h-10 w-10 shrink-0 items-center justify-center rounded-lg border transition-colors"
          :class="
            plugin.enabled
              ? plugin.iconTileClass
              : 'border-border bg-muted/70 text-ink-faint'
          "
          aria-hidden="true"
        >
          <component :is="plugin.icon" class="h-5 w-5" />
        </span>

        <div class="min-w-0 flex-1 space-y-1">
          <div class="flex flex-wrap items-center gap-1.5">
            <DialogTitle class="font-hand truncate text-[15px] font-semibold leading-snug text-ink">
              {{ plugin.name }}
            </DialogTitle>
            <Badge variant="secondary" size="xs" mono>
              {{ plugin.id }}
            </Badge>
          </div>
          <DialogDescription class="font-mono-num flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-ink-muted">
            <span>v{{ plugin.version || '1.0.0' }}</span>
            <span class="text-ink-faint">·</span>
            <span>{{ plugin.author || 'OH Pilot Core' }}</span>
            <span class="text-ink-faint">·</span>
            <span>{{ plugin.categoryLabel }}</span>
          </DialogDescription>
        </div>
      </div>
    </template>

    <div v-if="plugin" class="min-w-0 space-y-4 text-xs">
      <!-- 运行状态与快捷开关 -->
      <InkCard
        :seed="`plugin-detail-status:${plugin.id}`"
        density="crisp"
        padding="sm"
        :status="plugin.enabled ? 'ok' : 'muted'"
      >
        <div class="space-y-2.5">
          <div class="flex items-center justify-between gap-3">
            <div class="min-w-0 space-y-0.5">
              <div class="flex items-center gap-2">
                <span
                  class="inline-block h-2 w-2 shrink-0 rounded-full"
                  :class="plugin.enabled ? 'bg-status-ok' : 'bg-ink-faint'"
                  aria-hidden="true"
                />
                <span class="text-[13px] font-semibold text-ink">
                  {{ plugin.enabled ? '已启用' : '未启用' }}
                </span>
                <span v-if="saving" class="text-[11px] text-ink-muted">
                  正在保存…
                </span>
              </div>
              <p class="text-[11px] text-ink-muted">
                {{
                  plugin.toggleable === false
                    ? '系统原生核心组件，随控制面常驻运行。'
                    : plugin.enabled
                      ? '相关界面入口与后端能力已激活，可随时热停用。'
                      : '当前已停用，入口已隐藏且新操作将被控制面拦截。'
                }}
              </p>
            </div>

            <Switch
              v-if="plugin.toggleable !== false"
              :model-value="plugin.enabled"
              :disabled="saving"
              :aria-label="`切换 ${plugin.name}`"
              @update:model-value="handleToggle"
            />
          </div>

          <div class="flex flex-wrap items-center gap-1.5 border-t border-border/70 pt-2">
            <Badge v-if="originMeta" :variant="originMeta.variant" size="xs">
              {{ originMeta.label }}
            </Badge>
            <Badge :variant="scopeMeta.variant" size="xs">
              {{ scopeMeta.label }}
            </Badge>
            <Badge variant="secondary" size="xs">
              分类 · {{ plugin.categoryLabel }}
            </Badge>
            <Badge variant="muted" size="xs">
              {{ plugin.defaultEnabled ? '默认开启' : '默认关闭' }}
            </Badge>
          </div>
        </div>
      </InkCard>

      <!-- 插件完整说明 -->
      <section class="space-y-2">
        <h3 class="text-[11.5px] font-semibold tracking-wide text-ink">
          功能简介
        </h3>
        <p class="leading-relaxed text-ink-2">
          {{ plugin.longDesc || plugin.shortDesc }}
        </p>

        <div v-if="plugin.tags?.length" class="flex flex-wrap items-center gap-1.5 pt-0.5">
          <span
            v-for="tag in plugin.tags"
            :key="tag"
            class="inline-flex items-center gap-1 rounded-md border border-border/80 bg-muted/40 px-2 py-0.5 text-[11px] text-ink-muted"
          >
            <Tag class="h-2.5 w-2.5 opacity-70" />
            <span>{{ tag }}</span>
          </span>
        </div>
      </section>

      <!-- 配置入口 / 作用域指引 -->
      <section class="space-y-2">
        <h3 class="text-[11.5px] font-semibold tracking-wide text-ink">
          配置方式
        </h3>

        <!-- 全局配置插件（如 domains） -->
        <div
          v-if="canOpenGlobalSettings"
          class="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border bg-muted/25 p-3"
        >
          <div class="min-w-0 flex-1 space-y-1">
            <div class="flex items-center gap-1.5 text-xs font-medium text-ink">
              <Settings2 class="h-3.5 w-3.5 text-[var(--ll-marker)]" />
              <span>全局加密配置</span>
            </div>
            <p class="text-[11px] leading-relaxed text-ink-muted">
              在控制面集中维护凭据与多账号参数，保存后自动同步至受管资产。
              <span v-if="!plugin.enabled">当前插件未启用，配置仍可安全保留。</span>
            </p>
          </div>
          <Button size="xs" variant="default" @click="handleOpenSettings">
            <Settings2 class="h-3 w-3" />
            <span>打开配置</span>
          </Button>
        </div>

        <!-- 按主机配置插件（如 bt-panel） -->
        <div
          v-else-if="plugin.scope === 'host'"
          class="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border bg-muted/25 p-3"
        >
          <div class="min-w-0 flex-1 space-y-1">
            <div class="flex items-center gap-1.5 text-xs font-medium text-ink">
              <Server class="h-3.5 w-3.5 text-[var(--ll-marker)]" />
              <span>按主机独立配置</span>
            </div>
            <p class="text-[11px] leading-relaxed text-ink-muted">
              每台受管主机拥有独立的接入参数与绑定状态。请前往「服务器总览 → 目标主机 → 主机设置」或对应主机页签完成配置。
            </p>
          </div>
          <Button size="xs" variant="outline" @click="handleGoHosts">
            <span>前往主机列表</span>
            <ArrowUpRight class="h-3 w-3" />
          </Button>
        </div>

        <!-- 免配置插件 -->
        <div
          v-else
          class="flex items-start gap-2 rounded-lg border border-border/80 bg-muted/20 px-3 py-2.5 text-[11px] leading-relaxed text-ink-muted"
        >
          <CheckCircle2 class="mt-0.5 h-3.5 w-3.5 shrink-0 text-status-ok" />
          <span>开箱即用，无需额外配置参数；启用后自动复用主控探针采集与 SSH 鉴权通道。</span>
        </div>
      </section>

      <!-- 扩展点贡献 (contributes) -->
      <section v-if="contributionGroups.length > 0" class="space-y-2">
        <div class="flex items-center justify-between gap-2">
          <h3 class="text-[11.5px] font-semibold tracking-wide text-ink">
            能力扩展点
          </h3>
          <span class="font-mono-num text-[10.5px] text-ink-faint">
            {{ contributionGroups.length }} 类扩展
          </span>
        </div>

        <div class="space-y-2.5 rounded-lg border border-border bg-muted/20 p-3">
          <div
            v-for="group in contributionGroups"
            :key="group.key"
            class="space-y-1.5"
          >
            <div class="flex items-center gap-1.5 text-[11px] font-medium text-ink-muted">
              <component :is="group.icon" class="h-3 w-3 shrink-0" />
              <span>{{ group.label }}</span>
            </div>
            <div class="flex flex-wrap gap-1.5 pl-4">
              <Badge
                v-for="item in group.items"
                :key="item"
                variant="outline"
                size="xs"
                :mono="group.mono"
              >
                {{ item }}
              </Badge>
            </div>
          </div>
        </div>
      </section>

      <!-- 前置条件 -->
      <section v-if="plugin.prerequisites?.length" class="space-y-2">
        <h3 class="text-[11.5px] font-semibold tracking-wide text-ink">
          使用前提
        </h3>
        <ul class="space-y-1.5 rounded-lg border border-border/80 bg-card p-3">
          <li
            v-for="(item, idx) in plugin.prerequisites"
            :key="idx"
            class="flex items-start gap-2 text-[11.5px] leading-relaxed text-ink-2"
          >
            <Info class="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--ll-marker)]" />
            <span>{{ item }}</span>
          </li>
        </ul>
      </section>

      <!-- 停用影响与安全承诺 -->
      <section class="space-y-2">
        <h3 class="text-[11.5px] font-semibold tracking-wide text-ink">
          停用影响说明
        </h3>
        <div class="flex items-start gap-2.5 rounded-lg border border-border bg-muted/30 p-3">
          <ShieldCheck class="mt-0.5 h-4 w-4 shrink-0 text-[var(--ll-marker)]" />
          <div class="min-w-0 space-y-1">
            <p class="text-[11.5px] font-medium leading-relaxed text-ink">
              {{ plugin.disableImpactNote }}
            </p>
            <p class="text-[11px] leading-relaxed text-ink-muted">
              安全降级原则：停用仅隐藏界面入口并对相关写接口返回
              <code class="font-mono-num rounded bg-muted px-1 py-0.5 text-[10.5px] text-ink-2">403 plugin_disabled</code>，绝不删除历史数据或停止宿主机服务。
            </p>
          </div>
        </div>
      </section>
    </div>

    <template v-if="plugin" #footer>
      <div class="flex flex-wrap items-center justify-between gap-2">
        <span class="font-mono-num text-[11px] text-ink-faint">
          src/plugins/{{ plugin.id }}
        </span>
        <div class="flex items-center gap-1.5">
          <Button size="xs" variant="ghost" @click="emit('update:open', false)">
            关闭
          </Button>
          <Button
            v-if="canOpenGlobalSettings"
            size="xs"
            variant="default"
            @click="handleOpenSettings"
          >
            <Settings2 class="h-3 w-3" />
            <span>打开配置</span>
          </Button>
          <Button
            v-else-if="plugin.scope === 'host'"
            size="xs"
            variant="outline"
            @click="handleGoHosts"
          >
            <Server class="h-3 w-3" />
            <span>按主机配置</span>
          </Button>
        </div>
      </div>
    </template>
  </Sheet>
</template>
