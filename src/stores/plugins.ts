import { computed, ref } from 'vue'
import { ApiError, ohpApi } from '@/lib/api'
import type { PluginId, PluginMeta } from '@/types/domain'
import { useOpsStore } from './ops'

export type PluginWithState = PluginMeta & { enabled: boolean }

const DEFAULT_ACTOR = 'lin-admin'

/** 全部 9 个内置插件的完整前端元数据（8 个功能插件默认启用 + 1 个外观主题插件默认关闭） */
const BUILTIN_PLUGINS: PluginMeta[] = [
  {
    id: 'monitoring',
    name: '监控与磁盘',
    shortDesc: '只读探针指标、采样新鲜度判定与去重后的真实挂载点容量监控',
    category: 'observability',
    categoryLabel: '可观测性',
    contributes: {
      cardSummaries: ['CPU / 内存 / 负载等宽读数', '最高磁盘使用率', '旧样本与缺测状态角标'],
      hostTabs: ['监控与磁盘'],
    },
    defaultEnabled: true,
    disableImpactNote:
      '停用后隐藏卡片读数摘要与单机「监控与磁盘」页签，不删除历史指标，也不停止宿主机探针上报。',
  },
  {
    id: 'systemd',
    name: 'systemd 服务',
    shortDesc: '托管单元状态、最近 journald 日志查看与经确认的重载/重启操作',
    category: 'runtime',
    categoryLabel: '运行时',
    contributes: {
      cardSummaries: ['异常 systemd 单元直达'],
      hostTabs: ['systemd'],
    },
    defaultEnabled: true,
    disableImpactNote: '停用后隐藏单机「systemd」页签，不触碰宿主机任何 systemd 单元运行状态。',
  },
  {
    id: 'docker',
    name: 'Docker 容器',
    shortDesc: '容器状态、健康检查、重启计数、日志预览与经确认的容器重启',
    category: 'runtime',
    categoryLabel: '运行时',
    contributes: {
      cardSummaries: ['退出/重启容器直达'],
      hostTabs: ['Docker'],
    },
    defaultEnabled: true,
    disableImpactNote: '停用后隐藏单机「Docker」页签，不影响宿主机容器编排与现有服务映射数据。',
  },
  {
    id: 'network',
    name: '网络与防火墙',
    shortDesc: '监听端口暴露面审计与 UFW / nftables 规则开关管理',
    category: 'edge',
    categoryLabel: '网络与边缘',
    contributes: {
      hostTabs: ['网络与防火墙'],
    },
    defaultEnabled: true,
    disableImpactNote: '停用后隐藏单机「网络与防火墙」页签，宿主机现有防火墙规则保持不变。',
  },
  {
    id: 'nginx',
    name: 'Nginx 站点',
    shortDesc: '反代站点健康状态、上游连通性、TLS 证书剩余天数与配置重载',
    category: 'edge',
    categoryLabel: '网络与边缘',
    contributes: {
      cardSummaries: ['502 异常与证书临期直达'],
      hostTabs: ['Nginx'],
    },
    defaultEnabled: true,
    disableImpactNote:
      '停用后隐藏单机「Nginx」页签，保留域名入口与服务关联元数据，不影响 Nginx 进程。',
  },
  {
    id: 'domains',
    name: '域名资产',
    shortDesc: '分离管理注册域到期续费与主机名入口 DNS 单点观测、TLS 与 HTTP 检查',
    category: 'edge',
    categoryLabel: '网络与边缘',
    contributes: {
      navItems: ['域名资产'],
    },
    defaultEnabled: true,
    disableImpactNote: '停用后隐藏侧边栏「域名资产」入口，旧链接将显示已停用提示，不删除域名记录。',
  },
  {
    id: 'ssh',
    name: 'SSH 与公钥',
    shortDesc: '主机授权公钥生命周期管理与 sshd / fail2ban 安全基线审计',
    category: 'security',
    categoryLabel: '安全基线',
    contributes: {
      hostTabs: ['SSH 与公钥'],
    },
    defaultEnabled: true,
    disableImpactNote:
      '停用后隐藏单机「SSH 与公钥」页签，不修改目标主机的 authorized_keys 与 sshd_config。',
  },
  {
    id: 'claude',
    name: 'Claude 只读排查',
    shortDesc: '主服务器侧只读排查抽屉，严格按会话绑定作用域隔离上下文，禁止执行写命令',
    category: 'assistant',
    categoryLabel: '辅助排查',
    contributes: {
      navItems: ['快捷排查抽屉'],
    },
    defaultEnabled: true,
    disableImpactNote: '停用后隐藏全局快捷排查抽屉与「问 Claude」入口，历史会话记录仍保留在本地。',
  },
  {
    id: 'bt-panel',
    name: '宝塔面板桥接',
    shortDesc:
      '可选的每主机宝塔面板运行时与站点提供者：支持 Node / Go / Python 项目启停与日志、站点启停、带中文备注防火墙、计划任务与数据库备份',
    category: 'integration',
    categoryLabel: '生态桥接',
    contributes: {
      hostTabs: ['宝塔面板'],
      runtimeProviders: ['bt-project', 'bt-site'],
      serviceActions: ['宝塔项目启停/日志'],
      hostActions: ['Node/Go/Python 项目启停与日志', '站点启停', '防火墙放行/删除', '计划任务执行', '数据库备份'],
    },
    defaultEnabled: false,
    disableImpactNote:
      '停用后隐藏单机「宝塔面板」页签并关闭桥接控制操作；已发现的服务/实例记录与加密绑定配置保留在数据库中，宿主机真实进程不受影响，随时可重新启用。',
  },
  {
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
  },
]

const VALID_PLUGIN_IDS = new Set<string>(BUILTIN_PLUGINS.map((p) => p.id))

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
    ops.setFeedback('success', `${verb}「${meta.name}」并同步至控制面数据库。`)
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
  const targets = BUILTIN_PLUGINS.filter((meta) => enabledMap.value[meta.id] !== meta.defaultEnabled)
  if (targets.length === 0) return

  const prevSnapshot = { ...enabledMap.value }
  const nextSnapshot = createDefaultMap()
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
  ops.setFeedback('success', `已恢复全部 ${BUILTIN_PLUGINS.length} 个内置插件的默认开关并写入审计日志。`)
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
