import { markRaw } from 'vue'
import type { DeploymentInstance, PluginId } from '@/types/domain'
import type {
  FrontendPluginDefinition,
  RegisteredHostSettingsSection,
  RegisteredHostTab,
  RegisteredRuntimeProvider,
} from './types'

interface PluginModuleExports {
  default?: FrontendPluginDefinition
  plugin?: FrontendPluginDefinition
}

const discoveredModules = import.meta.glob<PluginModuleExports>('./*/index.ts', {
  eager: true,
})

function normalizePluginDefinition(raw: FrontendPluginDefinition): FrontendPluginDefinition {
  return {
    ...raw,
    builtin: raw.builtin ?? true,
    toggleable: raw.toggleable ?? true,
    order: raw.order ?? 1000,
    icon: markRaw(raw.icon),
    hostTab: raw.hostTab
      ? {
          ...raw.hostTab,
          icon: markRaw(raw.hostTab.icon),
          component: markRaw(raw.hostTab.component),
        }
      : undefined,
    hostSettingsSection: raw.hostSettingsSection
      ? {
          ...raw.hostSettingsSection,
          component: markRaw(raw.hostSettingsSection.component),
        }
      : undefined,
    runtimeProviders: raw.runtimeProviders?.map((provider) => ({
      ...provider,
      icon: provider.icon ? markRaw(provider.icon) : undefined,
    })),
  }
}

function loadRegisteredPlugins(): FrontendPluginDefinition[] {
  const byId = new Map<string, FrontendPluginDefinition>()

  for (const [modulePath, mod] of Object.entries(discoveredModules)) {
    const def = mod.default ?? mod.plugin
    if (!def || typeof def.id !== 'string' || !def.id.trim()) {
      console.warn(`[ohp-plugins] Skipping invalid plugin module: ${modulePath}`)
      continue
    }
    if (byId.has(def.id)) {
      console.warn(`[ohp-plugins] Duplicate plugin id "${def.id}" in ${modulePath}, ignoring.`)
      continue
    }
    byId.set(def.id, normalizePluginDefinition(def))
  }

  return Array.from(byId.values()).sort((a, b) => {
    const orderDiff = (a.order ?? 1000) - (b.order ?? 1000)
    if (orderDiff !== 0) return orderDiff
    return a.id.localeCompare(b.id)
  })
}

/** 自动发现并按 order 排序的全部前端插件定义 */
export const ALL_REGISTERED_PLUGINS: readonly FrontendPluginDefinition[] = loadRegisteredPlugins()

const PLUGIN_BY_ID = new Map<string, FrontendPluginDefinition>(
  ALL_REGISTERED_PLUGINS.map((plugin) => [plugin.id, plugin]),
)

const REGISTERED_HOST_TABS: readonly RegisteredHostTab[] = ALL_REGISTERED_PLUGINS.flatMap(
  (plugin) =>
    plugin.hostTab
      ? [
          {
            ...plugin.hostTab,
            pluginId: plugin.id,
          },
        ]
      : [],
)

const HOST_TAB_BY_ID_OR_ALIAS = new Map<string, RegisteredHostTab>()
for (const tab of REGISTERED_HOST_TABS) {
  HOST_TAB_BY_ID_OR_ALIAS.set(tab.id.trim().toLowerCase(), tab)
  for (const alias of tab.aliases ?? []) {
    const clean = alias.trim().toLowerCase()
    if (clean && !HOST_TAB_BY_ID_OR_ALIAS.has(clean)) {
      HOST_TAB_BY_ID_OR_ALIAS.set(clean, tab)
    }
  }
}

const REGISTERED_HOST_SETTINGS_SECTIONS: readonly RegisteredHostSettingsSection[] =
  ALL_REGISTERED_PLUGINS.flatMap((plugin) =>
    plugin.hostSettingsSection
      ? [
          {
            ...plugin.hostSettingsSection,
            pluginId: plugin.id,
          },
        ]
      : [],
  ).sort((a, b) => (a.order ?? 100) - (b.order ?? 100))

const REGISTERED_RUNTIME_PROVIDERS: readonly RegisteredRuntimeProvider[] =
  ALL_REGISTERED_PLUGINS.flatMap((plugin) =>
    (plugin.runtimeProviders ?? []).map((provider) => ({
      ...provider,
      pluginId: plugin.id,
    })),
  )

const RUNTIME_PROVIDER_BY_TYPE = new Map<string, RegisteredRuntimeProvider>(
  REGISTERED_RUNTIME_PROVIDERS.map((provider) => [
    provider.runtimeType.trim().toLowerCase(),
    provider,
  ]),
)

export function getRegisteredPlugin(id: PluginId | string): FrontendPluginDefinition | undefined {
  return PLUGIN_BY_ID.get(id)
}

export function getRegisteredHostTabs(): readonly RegisteredHostTab[] {
  return REGISTERED_HOST_TABS
}

export function getRegisteredHostTabByIdOrAlias(raw: string): RegisteredHostTab | undefined {
  return HOST_TAB_BY_ID_OR_ALIAS.get(raw.trim().toLowerCase())
}

export function getRegisteredHostSettingsSections(): readonly RegisteredHostSettingsSection[] {
  return REGISTERED_HOST_SETTINGS_SECTIONS
}

export function getRegisteredRuntimeProviders(): readonly RegisteredRuntimeProvider[] {
  return REGISTERED_RUNTIME_PROVIDERS
}

export function getRuntimeProviderMeta(runtimeType: string): RegisteredRuntimeProvider | undefined {
  return RUNTIME_PROVIDER_BY_TYPE.get(runtimeType.trim().toLowerCase())
}

export function getManagingPluginIdFromRegistry(
  inst: Pick<DeploymentInstance, 'managedBy' | 'runtimeType'>,
): PluginId {
  const managed = inst.managedBy?.trim()
  if (managed && PLUGIN_BY_ID.has(managed)) {
    return managed
  }
  const provider = getRuntimeProviderMeta(inst.runtimeType)
  if (provider) {
    return provider.pluginId
  }
  if (managed) {
    return managed
  }
  if (inst.runtimeType === 'docker') return 'docker'
  return 'systemd'
}
