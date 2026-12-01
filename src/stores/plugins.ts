import { computed, ref } from 'vue'
import { PLUGIN_REGISTRY } from '../data/mockDataset'
import type { PluginId, PluginMeta } from '../types/domain'
import { useOpsStore } from './ops'

const PLUGINS_STORAGE_KEY = 'sc_plugins_v1'

export type PluginWithState = PluginMeta & { enabled: boolean }

const LOOSELEAF_THEME_PLUGIN: PluginMeta = {
  id: 'looseleaf-theme',
  name: 'Looseleaf 纸墨手绘主题',
  shortDesc:
    '为面板启用手绘双笔 SVG 墨线、活页点阵纸面、硬偏移纸片阴影与荧光笔高亮；停用后自动回退至内核默认 shadcn/ui 主题。',
  category: 'appearance',
  categoryLabel: '外观主题',
  contributes: {
    themeLayers: [
      '卡片/控件手绘双笔 SVG 墨线',
      '活页点阵纸面底纹与硬偏移阴影',
      '侧栏装订边与手写体标题',
      '荧光笔高亮与斜纹排线进度条',
    ],
  },
  defaultEnabled: false,
  disableImpactNote:
    '停用后立即回退至内核默认 shadcn/ui（Neutral/Zinc）主题，仅切换界面外观层，不删除任何业务数据或审计记录，也不影响宿主机服务。',
}

/** 全部内置插件列表（8 个功能插件 + 1 个外观主题插件） */
const BUILTIN_PLUGINS: PluginMeta[] = [...PLUGIN_REGISTRY, LOOSELEAF_THEME_PLUGIN]

function createDefaultMap(): Record<PluginId, boolean> {
  const map = {} as Record<PluginId, boolean>
  for (const meta of BUILTIN_PLUGINS) {
    map[meta.id] = meta.defaultEnabled
  }
  return map
}

function loadEnabledMap(): Record<PluginId, boolean> {
  const defaults = createDefaultMap()
  if (typeof window === 'undefined') return defaults
  try {
    const raw = window.localStorage.getItem(PLUGINS_STORAGE_KEY)
    if (!raw) return defaults
    const parsed = JSON.parse(raw) as Partial<Record<PluginId, unknown>>
    let hasMissingKey = false
    for (const meta of BUILTIN_PLUGINS) {
      if (typeof parsed[meta.id] === 'boolean') {
        defaults[meta.id] = parsed[meta.id] as boolean
      } else {
        hasMissingKey = true
      }
    }
    if (hasMissingKey) {
      window.localStorage.setItem(PLUGINS_STORAGE_KEY, JSON.stringify(defaults))
    }
  } catch {
    // 忽略本地损坏数据，回退默认开关
  }
  return defaults
}

const enabledMap = ref<Record<PluginId, boolean>>(loadEnabledMap())

function persistEnabledMap(): void {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(PLUGINS_STORAGE_KEY, JSON.stringify(enabledMap.value))
  } catch {
    // ignore
  }
}

const plugins = computed<PluginWithState[]>(() =>
  BUILTIN_PLUGINS.map((meta) => ({
    ...meta,
    enabled: enabledMap.value[meta.id],
  })),
)

const enabledCount = computed<number>(
  () => BUILTIN_PLUGINS.filter((meta) => enabledMap.value[meta.id]).length,
)

const totalCount = computed<number>(() => BUILTIN_PLUGINS.length)

function getPlugin(id: PluginId): PluginWithState | undefined {
  const meta = BUILTIN_PLUGINS.find((p) => p.id === id)
  if (!meta) return undefined
  return {
    ...meta,
    enabled: enabledMap.value[id],
  }
}

function isEnabled(id: PluginId): boolean {
  return enabledMap.value[id] === true
}

function setPluginEnabled(id: PluginId, next: boolean): boolean {
  const meta = BUILTIN_PLUGINS.find((p) => p.id === id)
  if (!meta) return false
  if (enabledMap.value[id] === next) return next

  enabledMap.value = {
    ...enabledMap.value,
    [id]: next,
  }
  persistEnabledMap()

  const isAppearancePlugin = meta.category === 'appearance'
  const ops = useOpsStore()
  ops.appendAuditLog({
    actor: 'lin-admin',
    targetType: 'plugin',
    targetLabel: `${meta.name} (${meta.id})`,
    action: isAppearancePlugin
      ? next
        ? '启用外观主题插件'
        : '停用外观主题插件'
      : next
        ? '启用内置插件'
        : '停用内置插件',
    result: 'success',
    detail: isAppearancePlugin
      ? next
        ? `已启用外观主题插件「${meta.name}」，面板已切换至手绘纸墨外观层，不改动任何业务数据。`
        : `已停用外观主题插件「${meta.name}」，面板已回退至内核默认 shadcn/ui 主题（${meta.disableImpactNote}）。`
      : next
        ? `已重新启用「${meta.name}」界面入口与扩展点，原有数据即时可见。`
        : `已停用「${meta.name}」界面入口（${meta.disableImpactNote}）。`,
    viaConfirmation: false,
  })

  return next
}

function togglePlugin(id: PluginId): boolean {
  return setPluginEnabled(id, !enabledMap.value[id])
}

function resetPlugins(): void {
  enabledMap.value = createDefaultMap()
  persistEnabledMap()

  const ops = useOpsStore()
  ops.appendAuditLog({
    actor: 'lin-admin',
    targetType: 'plugin',
    targetLabel: `全部内置插件 (${BUILTIN_PLUGINS.length})`,
    action: '恢复插件默认开关',
    result: 'success',
    detail:
      '已恢复全部 9 个内置插件的默认开关：8 个功能插件保持启用，外观主题插件默认关闭并回退至内核默认 shadcn/ui 主题。',
    viaConfirmation: false,
  })
}

function getDisabledNotice(id: PluginId): {
  pluginId: PluginId
  pluginName: string
  title: string
  description: string
} {
  const meta = BUILTIN_PLUGINS.find((p) => p.id === id)
  const pluginName = meta?.name ?? id
  return {
    pluginId: id,
    pluginName,
    title: `「${pluginName}」插件当前已停用`,
    description:
      meta?.disableImpactNote ??
      '停用插件仅隐藏界面入口与提示，不会删除任何历史数据，也不会停止宿主机上的服务或探针。',
  }
}

export function usePluginStore() {
  return {
    plugins,
    enabledMap,
    enabledCount,
    totalCount,
    getPlugin,
    isEnabled,
    setPluginEnabled,
    togglePlugin,
    resetPlugins,
    getDisabledNotice,
  }
}
