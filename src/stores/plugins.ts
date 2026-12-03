import { computed, ref } from 'vue'
import { ApiError, ohpApi } from '@/lib/api'
import type { PluginId, PluginMeta } from '@/types/domain'
import { useOpsStore } from './ops'

export type PluginWithState = PluginMeta & { enabled: boolean }

const DEFAULT_ACTOR = 'lin-admin'

/** 全部 11 个内置插件的完整前端元数据 */
const BUILTIN_PLUGINS: PluginMeta[] = [
  {
    id: 'monitoring',
    name: '监控与磁盘',
    shortDesc: 'CPU、内存、负载与磁盘容量监控',
    category: 'observability',
    categoryLabel: '监控',
    contributes: {
      cardSummaries: ['CPU / 内存 / 负载', '磁盘使用率'],
      hostTabs: ['监控与磁盘'],
    },
    defaultEnabled: true,
    disableImpactNote: '停用后仅隐藏监控页签，历史数据已保留。',
  },
  {
    id: 'systemd',
    name: 'systemd 服务',
    shortDesc: '系统服务状态、日志与启停重启',
    category: 'runtime',
    categoryLabel: '运行时',
    contributes: {
      cardSummaries: ['systemd 异常直达'],
      hostTabs: ['systemd'],
    },
    defaultEnabled: true,
    disableImpactNote: '停用后仅隐藏 systemd 页签，不影响主机服务。',
  },
  {
    id: 'docker',
    name: 'Docker 容器',
    shortDesc: '容器状态、日志、Compose 与重启管理',
    category: 'runtime',
    categoryLabel: '运行时',
    contributes: {
      cardSummaries: ['容器异常直达'],
      hostTabs: ['Docker'],
    },
    defaultEnabled: true,
    disableImpactNote: '停用后仅隐藏 Docker 页签，不影响宿主机容器。',
  },
  {
    id: 'network',
    name: '网络与防火墙',
    shortDesc: '监听端口与 UFW 防火墙规则管理',
    category: 'edge',
    categoryLabel: '网络',
    contributes: {
      hostTabs: ['网络与防火墙'],
    },
    defaultEnabled: true,
    disableImpactNote: '停用后仅隐藏网络页签，主机防火墙规则不变。',
  },
  {
    id: 'nginx',
    name: 'Nginx 站点',
    shortDesc: '反代站点、TLS 证书与配置重载',
    category: 'edge',
    categoryLabel: '网络',
    contributes: {
      cardSummaries: ['Nginx 站点异常直达'],
      hostTabs: ['Nginx'],
    },
    defaultEnabled: true,
    disableImpactNote: '停用后仅隐藏 Nginx 页签，不影响站点运行。',
  },
  {
    id: 'domains',
    name: '域名资产',
    shortDesc: '域名到期、权威 DNS 解析与站点探活',
    category: 'edge',
    categoryLabel: '网络',
    contributes: {
      navItems: ['域名资产'],
    },
    defaultEnabled: true,
    disableImpactNote: '停用后仅隐藏域名资产入口，数据已保留。',
  },
  {
    id: 'ssh',
    name: 'SSH 与公钥',
    shortDesc: '主机授权公钥与 sshd 安全策略查看',
    category: 'security',
    categoryLabel: '安全',
    contributes: {
      hostTabs: ['SSH 与公钥'],
    },
    defaultEnabled: true,
    disableImpactNote: '停用后仅隐藏 SSH 页签，不改动主机配置。',
  },
  {
    id: 'web-ssh',
    name: 'SSH 网页终端',
    shortDesc: '浏览器内交互式 SSH 终端，复用主控密钥与主机连接配置',
    category: 'security',
    categoryLabel: '安全',
    contributes: {
      hostTabs: ['SSH 终端'],
    },
    defaultEnabled: true,
    disableImpactNote: '停用后隐藏网页终端入口并拒绝新建终端会话，不改动主机 SSH 配置。',
  },
  {
    id: 'claude',
    name: 'Claude 排查助手',
    shortDesc: '只读故障排查对话抽屉',
    category: 'assistant',
    categoryLabel: '助手',
    contributes: {
      navItems: ['排查抽屉'],
    },
    defaultEnabled: true,
    disableImpactNote: '停用后隐藏排查入口，历史会话仍保留。',
  },
  {
    id: 'bt-panel',
    name: '宝塔面板',
    shortDesc: '按主机桥接宝塔项目、站点、任务与备份',
    category: 'integration',
    categoryLabel: '桥接',
    contributes: {
      hostTabs: ['宝塔面板'],
      runtimeProviders: ['bt-project', 'bt-site'],
      serviceActions: ['宝塔项目启停与日志'],
      hostActions: ['项目启停', '站点启停', '防火墙', '计划任务', '数据库备份'],
    },
    defaultEnabled: false,
    disableImpactNote: '停用后隐藏宝塔页签，已保存绑定与历史数据保留。',
  },
  {
    id: 'looseleaf-theme',
    name: '纸墨手绘主题',
    shortDesc: '手绘墨线与点阵纸外观',
    category: 'appearance',
    categoryLabel: '外观',
    contributes: {
      themeLayers: ['纸墨手绘外观'],
    },
    defaultEnabled: false,
    disableImpactNote: '关闭后切回默认界面风格。',
  },
]

const VALID_PLUGIN_IDS = new Set<string>(BUILTIN_PLUGINS.map((p) => p.id))
/** Native core capabilities retained in backend plugin_configs for legacy compatibility, never toggleable */
const NON_TOGGLEABLE_PLUGIN_IDS = new Set<PluginId>(['claude'])
const TOGGLEABLE_BUILTIN_PLUGINS = BUILTIN_PLUGINS.filter(
  (p) => !NON_TOGGLEABLE_PLUGIN_IDS.has(p.id),
)

function createDefaultMap(): Record<PluginId, boolean> {
  const map = {} as Record<PluginId, boolean>
  for (const meta of BUILTIN_PLUGINS) {
    map[meta.id] = meta.defaultEnabled
  }
  return map
}

const enabledMap = ref<Record<PluginId, boolean>>(createDefaultMap())
const isHydrating = ref<boolean>(false)
const hasHydrated = ref<boolean>(false)
const syncError = ref<string | null>(null)
const savingPluginIds = ref<Record<string, boolean>>({})

const plugins = computed<PluginWithState[]>(() =>
  BUILTIN_PLUGINS.map((meta) => ({
    ...meta,
    enabled: enabledMap.value[meta.id],
  })),
)

const toggleablePlugins = computed<PluginWithState[]>(() =>
  TOGGLEABLE_BUILTIN_PLUGINS.map((meta) => ({
    ...meta,
    enabled: enabledMap.value[meta.id],
  })),
)

const enabledCount = computed<number>(
  () => TOGGLEABLE_BUILTIN_PLUGINS.filter((meta) => enabledMap.value[meta.id]).length,
)

const totalCount = computed<number>(() => TOGGLEABLE_BUILTIN_PLUGINS.length)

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

function isSaving(id: PluginId): boolean {
  return Boolean(savingPluginIds.value[id])
}

async function hydratePlugins(): Promise<boolean> {
  if (isHydrating.value) return hasHydrated.value
  isHydrating.value = true
  try {
    const remote = await ohpApi.listPlugins()
    const nextMap = createDefaultMap()
    for (const item of remote) {
      if (VALID_PLUGIN_IDS.has(item.id) && typeof item.enabled === 'boolean') {
        nextMap[item.id as PluginId] = item.enabled
      }
    }
    enabledMap.value = nextMap
    hasHydrated.value = true
    syncError.value = null
    return true
  } catch (err) {
    syncError.value = err instanceof Error ? err.message : '无法从 ohpd 加载插件状态'
    return false
  } finally {
    isHydrating.value = false
  }
}

async function persistPluginToggle(
  id: PluginId,
  next: boolean,
  previous: boolean,
  meta: PluginMeta,
): Promise<boolean> {
  savingPluginIds.value = { ...savingPluginIds.value, [id]: true }
  const ops = useOpsStore()
  try {
    const updated = await ohpApi.patchPlugin(id, {
      enabled: next,
      actor: DEFAULT_ACTOR,
    })
    enabledMap.value = {
      ...enabledMap.value,
      [id]: typeof updated?.enabled === 'boolean' ? updated.enabled : next,
    }
    syncError.value = null
    const verb = next ? '已启用' : '已停用'
    ops.setFeedback('success', `${verb}「${meta.name}」`)
    void ops.refreshAuditLogs()
    return true
  } catch (err) {
    // Rollback optimistic change on failure — never delete data or fake persistence
    enabledMap.value = {
      ...enabledMap.value,
      [id]: previous,
    }
    const reason = err instanceof ApiError ? err.message : '控制面暂不可达'
    syncError.value = reason
    ops.setFeedback('error', `切换插件「${meta.name}」失败（已回滚）：${reason}`)
    return false
  } finally {
    const copy = { ...savingPluginIds.value }
    delete copy[id]
    savingPluginIds.value = copy
  }
}

function setPluginEnabled(id: PluginId, next: boolean): boolean {
  const meta = BUILTIN_PLUGINS.find((p) => p.id === id)
  if (!meta) return false
  const previous = enabledMap.value[id]
  if (previous === next) return next

  // Optimistic update so theme skin & UI respond immediately
  enabledMap.value = {
    ...enabledMap.value,
    [id]: next,
  }

  void persistPluginToggle(id, next, previous, meta)
  return next
}

function togglePlugin(id: PluginId): boolean {
  return setPluginEnabled(id, !enabledMap.value[id])
}

async function resetPlugins(): Promise<void> {
  const ops = useOpsStore()
  const targets = TOGGLEABLE_BUILTIN_PLUGINS.filter(
    (meta) => enabledMap.value[meta.id] !== meta.defaultEnabled,
  )
  if (targets.length === 0) return

  const prevSnapshot = { ...enabledMap.value }
  const nextSnapshot = { ...enabledMap.value }
  for (const meta of TOGGLEABLE_BUILTIN_PLUGINS) {
    nextSnapshot[meta.id] = meta.defaultEnabled
  }
  enabledMap.value = nextSnapshot

  const results = await Promise.allSettled(
    targets.map((meta) =>
      ohpApi.patchPlugin(meta.id, {
        enabled: meta.defaultEnabled,
        actor: DEFAULT_ACTOR,
      }),
    ),
  )

  const failed = results.filter((r) => r.status === 'rejected')
  if (failed.length > 0) {
    enabledMap.value = prevSnapshot
    await hydratePlugins()
    ops.setFeedback('error', '恢复默认插件配置失败，请确认 ohpd 服务连接正常后重试。')
    return
  }

  syncError.value = null
  ops.setFeedback('success', '已恢复默认插件配置')
  void ops.refreshAuditLogs()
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
    title: `${pluginName} 已停用`,
    description: '插件已停用，历史数据已保留，真实服务不受影响。',
  }
}

export function usePluginStore() {
  return {
    plugins,
    toggleablePlugins,
    enabledMap,
    enabledCount,
    totalCount,
    isHydrating,
    hasHydrated,
    syncError,
    savingPluginIds,
    hydratePlugins,
    getPlugin,
    isEnabled,
    isSaving,
    setPluginEnabled,
    togglePlugin,
    resetPlugins,
    getDisabledNotice,
  }
}
