import { computed, ref } from 'vue'
import { ApiError, ohpApi } from '@/lib/api'
import { ALL_REGISTERED_PLUGINS, getRegisteredPlugin } from '@/plugins/registry'
import type { FrontendPluginDefinition } from '@/plugins/types'
import type { PluginId } from '@/types/domain'
import { useOpsStore } from './ops'

export type PluginWithState = FrontendPluginDefinition & { enabled: boolean }

const DEFAULT_ACTOR = 'admin'

const VALID_PLUGIN_IDS = new Set<string>(ALL_REGISTERED_PLUGINS.map((p) => p.id))
const TOGGLEABLE_PLUGINS = ALL_REGISTERED_PLUGINS.filter((p) => p.toggleable !== false)
// Appearance skins are switched from the theme toggle, not the plugin center, so they are not counted.
const COUNTED_PLUGINS = TOGGLEABLE_PLUGINS.filter((p) => p.category !== 'appearance')

function createDefaultMap(): Record<PluginId, boolean> {
  const map = {} as Record<PluginId, boolean>
  for (const meta of ALL_REGISTERED_PLUGINS) {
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
  ALL_REGISTERED_PLUGINS.map((meta) => ({
    ...meta,
    enabled: enabledMap.value[meta.id] === true,
  })),
)

const toggleablePlugins = computed<PluginWithState[]>(() =>
  TOGGLEABLE_PLUGINS.map((meta) => ({
    ...meta,
    enabled: enabledMap.value[meta.id] === true,
  })),
)

const functionalPlugins = computed<PluginWithState[]>(() =>
  toggleablePlugins.value.filter((meta) => meta.category !== 'appearance'),
)

const enabledCount = computed<number>(
  () => COUNTED_PLUGINS.filter((meta) => enabledMap.value[meta.id] === true).length,
)

const totalCount = computed<number>(() => COUNTED_PLUGINS.length)

function getPlugin(id: PluginId): PluginWithState | undefined {
  const meta = getRegisteredPlugin(id)
  if (!meta) return undefined
  return {
    ...meta,
    enabled: enabledMap.value[id] === true,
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
    syncError.value = err instanceof Error ? err.message : '无法从后端服务加载插件状态'
    return false
  } finally {
    isHydrating.value = false
  }
}

async function persistPluginToggle(
  id: PluginId,
  next: boolean,
  previous: boolean,
  meta: FrontendPluginDefinition,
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
    const reason = err instanceof ApiError ? err.message : '后端服务暂不可达'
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
  const meta = getRegisteredPlugin(id)
  if (!meta) return false
  const previous = enabledMap.value[id] === true
  if (meta.toggleable === false) return previous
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
  return setPluginEnabled(id, !isEnabled(id))
}

async function resetPlugins(): Promise<void> {
  const ops = useOpsStore()
  const targets = TOGGLEABLE_PLUGINS.filter(
    (meta) => (enabledMap.value[meta.id] === true) !== meta.defaultEnabled,
  )
  if (targets.length === 0) return

  const prevSnapshot = { ...enabledMap.value }
  const nextSnapshot = { ...enabledMap.value }
  for (const meta of TOGGLEABLE_PLUGINS) {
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
    ops.setFeedback('error', '恢复默认插件配置失败，请确认后端服务连接正常后重试。')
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
  const meta = getRegisteredPlugin(id)
  const pluginName = meta?.name ?? id
  return {
    pluginId: id,
    pluginName,
    title: `${pluginName} 已停用`,
    description: '插件已停用，历史数据已保留，主机上的服务不受影响。',
  }
}

export function usePluginStore() {
  return {
    plugins,
    toggleablePlugins,
    functionalPlugins,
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
