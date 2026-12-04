import type { Component } from 'vue'
import type {
  DeploymentInstance,
  HostDetailBundle,
  PluginCategory,
  PluginContributions,
  PluginId,
  PluginMeta,
  PluginScope,
  ServerNode,
} from '@/types/domain'

/**
 * 单机详情页签所属分组。
 * 支持导航栏原生分组 (`overview` | `runtime` | `security` | `extensions`)
 * 以及语义别名 (`observe` | `workloads` | `edge` | `integrations`)。
 */
export type PluginHostTabGroup =
  | 'overview'
  | 'runtime'
  | 'security'
  | 'extensions'
  | 'observe'
  | 'workloads'
  | 'edge'
  | 'integrations'

export interface HostTabCounterResult {
  count?: number
  alert?: boolean
  missing?: boolean
}

export interface HostTabRenderContext {
  host: ServerNode
  detail: HostDetailBundle
  focusId: string | null
}

/** 插件向单机详情页注册的独立页签扩展点 */
export interface PluginHostTabContribution {
  /** URL ?tab= 使用的规范标识 */
  id: string
  /** 导航栏完整名称 */
  label: string
  /** 紧凑短标签（默认回退为 label） */
  shortLabel?: string
  /** 页签说明文案 */
  description?: string
  /** 所属导航分组 */
  group: PluginHostTabGroup
  /** 同分组内的排序权重（越小越靠前） */
  order?: number
  /** Lucide 图标组件 */
  icon: Component
  /** 兼容的历史或别名 query 参数（如 ?tab=web-ssh -> terminal） */
  aliases?: string[]
  /** 页签面板组件（推荐使用 defineAsyncComponent 按需加载） */
  component: Component
  /** 自定义传给页签组件的 props；默认传入 { host, detail, focusId } */
  getProps?: (ctx: HostTabRenderContext) => Record<string, unknown>
  /** 可选角标计数与告警计算器 */
  countFromDetail?: (detail: HostDetailBundle, host: ServerNode) => HostTabCounterResult
}

/** 插件向「主机设置」页签注入的按主机配置区块 */
export interface PluginHostSettingsSection {
  id: string
  title: string
  order?: number
  /** 接收 { host: ServerNode } props 的配置卡片组件 */
  component: Component
}

/** 插件向服务总览注册的运行时提供者声明 */
export interface PluginRuntimeProviderDefinition {
  runtimeType: string
  label: string
  shortLabel?: string
  hostTabId: string
  targetObjectLabel?: string
  badgeVariant?: 'default' | 'secondary' | 'outline'
  icon?: Component
  category?: 'compose' | 'standalone_pool' | 'bt' | 'systemd'
  /** 可根据实例 providerMeta 动态生成更精准的展示标签（如“宝塔 Node”） */
  resolveLabel?: (inst: DeploymentInstance) => string
  supportsActions?: boolean
  supportsLogs?: boolean
}

/**
 * OH Pilot 前端插件自注册定义契约。
 * 每个插件位于 `src/plugins/<id>/index.ts` 并默认导出此定义，由 Vite `import.meta.glob` 自动发现。
 */
export interface FrontendPluginDefinition extends PluginMeta {
  id: PluginId
  name: string
  shortDesc: string
  longDesc?: string
  category: PluginCategory
  categoryLabel: string
  /** 配置作用域：global=全局插件配置，host=按主机独立配置，none=无需额外配置 */
  scope: PluginScope
  author?: string
  version?: string
  builtin?: boolean
  /** 默认 true；为 false 表示系统原生核心组件（如 claude），不在插件开关列表中停用 */
  toggleable?: boolean
  defaultEnabled: boolean
  disableImpactNote: string
  contributes: PluginContributions
  /** 插件目录排序权重（越小越靠前） */
  order?: number
  /** 插件中心卡片与详情抽屉使用的 Lucide 图标组件 */
  icon: Component
  /** 图标色块 Tailwind 样式类 */
  iconTileClass: string
  /** 用于目录搜索与能力标识的关键词标签 */
  tags?: string[]
  /** 启用或配置前的前提说明 */
  prerequisites?: string[]
  /** 是否在插件中心提供全局「配置」弹窗入口（如 domains） */
  hasGlobalSettings?: boolean
  /** 可选：向单机详情页注册页签 */
  hostTab?: PluginHostTabContribution
  /** 可选：向主机设置页注册单机配置卡片 */
  hostSettingsSection?: PluginHostSettingsSection
  /** 可选：向服务总览注册运行时类型元数据 */
  runtimeProviders?: PluginRuntimeProviderDefinition[]
}

export interface RegisteredHostTab extends PluginHostTabContribution {
  pluginId: PluginId
}

export interface RegisteredHostSettingsSection extends PluginHostSettingsSection {
  pluginId: PluginId
}

export interface RegisteredRuntimeProvider extends PluginRuntimeProviderDefinition {
  pluginId: PluginId
}

/** 类型安全的插件定义辅助函数 */
export function definePlugin(definition: FrontendPluginDefinition): FrontendPluginDefinition {
  return definition
}
