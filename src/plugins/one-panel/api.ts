import { ApiError, requestJson } from '@/lib/http'
import type { PluginSettingsDTO } from '@/types/domain'

export const ONE_PANEL_ID = 'one-panel'
export const ONE_PANEL_PAGE_SIZE = 50
export const ONE_PANEL_LOG_PAGE_SIZE = 100
export const ONE_PANEL_LOG_MAX_PAGES = 20
export const ONE_PANEL_BINDING_CHANGED = 'one_panel_binding_changed'
export const ONE_PANEL_BINDING_CHANGED_MESSAGE = '1Panel 连接配置已变化，请刷新列表后重新查看。'
export const ONE_PANEL_API_VERSIONS = ['v1', 'v2'] as const
type OnePanelAPIVersion = (typeof ONE_PANEL_API_VERSIONS)[number]

export function isOnePanelAPIVersion(value: unknown): value is OnePanelAPIVersion {
  return ONE_PANEL_API_VERSIONS.some((version) => version === value)
}

export function savedOnePanelAPIVersion(config?: Record<string, string>): OnePanelAPIVersion | '' {
  if (config?.apiVersion !== undefined) {
    return isOnePanelAPIVersion(config.apiVersion) ? config.apiVersion : ''
  }
  // 旧配置继续可读；下次保存时只写 API 代际。
  if (config?.panelVersion === 'v1.10.33-lts') return 'v1'
  if (config?.panelVersion === 'v2.4.2') return 'v2'
  return ''
}

export function normalizePanelUrl(value: string): string | null {
  const url = value.trim()
  // 只接受面板源地址，不接受内嵌凭据或登录路径。
  if (new TextEncoder().encode(url).byteLength > 512 || !/^https?:\/\/[^/?#@\s\\]+\/?$/i.test(url)) return null
  try {
    return new URL(url).hostname ? url.replace(/\/$/, '') : null
  } catch {
    return null
  }
}

export interface OnePanelBinding {
  panelUrl: string
  apiVersion: OnePanelAPIVersion | ''
  keyId: string
  hasKey: boolean
}

export function readOnePanelBinding(dto: PluginSettingsDTO): OnePanelBinding {
  const apiVersion = savedOnePanelAPIVersion(dto.config)
  return {
    panelUrl: normalizePanelUrl(dto.config.panelUrl ?? '') ?? '',
    apiVersion,
    keyId: apiVersion === 'v2' ? (dto.config.keyId ?? '').trim() : '',
    hasKey: dto.configured && Boolean(dto.secretsMasked.apiKey),
  }
}

export function isOnePanelConfigured(binding: OnePanelBinding): boolean {
  return Boolean(binding.panelUrl && binding.apiVersion && binding.hasKey)
}

export interface OnePanelConnectionResult {
  ok: true
  os: string
  platform: string
}

export interface OnePanelApp {
  id: number
  name: string
  appKey: string
  openRestyResponsive?: boolean
}

export interface OnePanelWebsite {
  id: number
  primaryDomain: string
  alias: string
  type: string
  status: string
  protocol: string
}

export interface OnePanelDomain {
  id: number
  domain: string
  port: number
  ssl?: boolean
}

export interface OnePanelPage<T> {
  total: number
  items: T[]
  bindingRevision?: string
}

export interface OnePanelWebsitePage extends OnePanelPage<OnePanelWebsite> {
  openRestyNotDetected?: boolean
}

export type OnePanelLogKind = 'access' | 'error'

export interface OnePanelWebsiteLog {
  enabled: boolean
  content: string
  end: boolean
  truncated: boolean
}

export interface OnePanelCronjob {
  id: number
  name: string
  type: string
  spec: string
  status: string
  lastRecordTime: string
  lastRecordStatus?: string
}

export interface OnePanelCronjobRun {
  id: number
  startTime: string
  status: string
}

export interface OnePanelBackupRecord {
  id: number
  createdAt: string
  fileName: string
  source: string
  status?: string
}

export const ONE_PANEL_DB_ENGINES = [
  { value: 'mysql', label: 'MySQL' },
  { value: 'mariadb', label: 'MariaDB' },
  { value: 'postgresql', label: 'PostgreSQL' },
] as const

export type OnePanelDatabaseEngine = (typeof ONE_PANEL_DB_ENGINES)[number]['value']

export interface OnePanelFirewallRule {
  id: string
  port: string
  protocol: string
  address: string
  action: string
  comment: string
  canDelete: boolean
}

export interface OnePanelDatabaseInstance {
  id: number
  name: string
  engine: OnePanelDatabaseEngine
  scope: string
}

export interface OnePanelDatabase {
  id: number
  name: string
  instance: string
  engine: OnePanelDatabaseEngine
  canBackup: boolean
}

export type OnePanelOperation =
  | { action: 'app_start' | 'app_stop' | 'app_restart' | 'site_enable' | 'site_disable' | 'task_enable' | 'task_disable' | 'task_run'; id: number; name: string }
  | { action: 'firewall_allow'; port: number; protocol: 'tcp' | 'udp'; source: string }
  | { action: 'firewall_delete'; ruleId: string }
  | { action: 'database_backup'; engine: OnePanelDatabaseEngine; instance: string; id: number; name: string }

export function onePanelResultStatus(value: string | undefined) {
  switch (value?.toLowerCase()) {
    case 'success': return { label: '成功', variant: 'ok' } as const
    case 'failed':
    case 'error': return { label: '失败', variant: 'danger' } as const
    case 'running': return { label: '执行中', variant: 'outline' } as const
    case 'waiting': return { label: '等待中', variant: 'muted' } as const
    case 'timeout': return { label: '超时', variant: 'warn' } as const
    default: return { label: value ? '未知' : '未读取', variant: 'muted' } as const
  }
}

function hostPath(hostId: string): string {
  return `/api/v1/hosts/${encodeURIComponent(hostId)}/${ONE_PANEL_ID}`
}

function readDetail<T>(hostId: string, path: string, signal: AbortSignal, bindingRevision?: string, params?: Record<string, string>) {
  const query = new URLSearchParams(params)
  if (bindingRevision !== undefined) query.set('bindingRevision', bindingRevision)
  const suffix = query.toString()
  return requestJson<T>(`${hostPath(hostId)}/${path}${suffix ? `?${suffix}` : ''}`, { signal })
}

export const onePanelApi = {
  test(hostId: string, signal: AbortSignal) {
    return requestJson<OnePanelConnectionResult>(`${hostPath(hostId)}/test`, { method: 'POST', signal })
  },
  apps(hostId: string, page: number, signal: AbortSignal) {
    return requestJson<OnePanelPage<OnePanelApp>>(`${hostPath(hostId)}/apps?page=${page}`, { signal })
  },
  websites(hostId: string, page: number, signal: AbortSignal) {
    return requestJson<OnePanelWebsitePage>(`${hostPath(hostId)}/websites?page=${page}`, { signal })
  },
  domains(hostId: string, websiteId: number, signal: AbortSignal, bindingRevision?: string) {
    if (!Number.isSafeInteger(websiteId) || websiteId < 1) throw new Error('Invalid website ID')
    return readDetail<{ items: OnePanelDomain[] }>(hostId, `websites/${websiteId}/domains`, signal, bindingRevision)
  },
  websiteLog(hostId: string, siteId: number, kind: OnePanelLogKind, page: number, signal: AbortSignal, bindingRevision?: string) {
    if (!Number.isSafeInteger(siteId) || siteId < 1) throw new Error('Invalid website ID')
    return readDetail<OnePanelWebsiteLog>(hostId, `websites/${siteId}/logs`, signal, bindingRevision, { kind, page: String(page) })
  },
  websiteBackups(hostId: string, site: Pick<OnePanelWebsite, 'primaryDomain' | 'alias'>, page: number, signal: AbortSignal, bindingRevision?: string) {
    return readDetail<OnePanelPage<OnePanelBackupRecord>>(hostId, 'website-backups', signal, bindingRevision, {
      primaryDomain: site.primaryDomain, alias: site.alias, page: String(page),
    })
  },
  cronjobs(hostId: string, page: number, signal: AbortSignal) {
    return requestJson<OnePanelPage<OnePanelCronjob>>(`${hostPath(hostId)}/cronjobs?page=${page}`, { signal })
  },
  cronjobRuns(hostId: string, jobId: number, page: number, signal: AbortSignal, bindingRevision?: string) {
    if (!Number.isSafeInteger(jobId) || jobId < 1) throw new Error('Invalid cronjob ID')
    return readDetail<OnePanelPage<OnePanelCronjobRun>>(hostId, `cronjobs/${jobId}/runs`, signal, bindingRevision, { page: String(page) })
  },
  cronjobBackups(hostId: string, jobId: number, page: number, signal: AbortSignal, bindingRevision?: string) {
    if (!Number.isSafeInteger(jobId) || jobId < 1) throw new Error('Invalid cronjob ID')
    return readDetail<OnePanelPage<OnePanelBackupRecord>>(hostId, `cronjobs/${jobId}/backups`, signal, bindingRevision, { page: String(page) })
  },
  firewall(hostId: string, page: number, signal: AbortSignal) {
    return requestJson<OnePanelPage<OnePanelFirewallRule>>(`${hostPath(hostId)}/firewall?page=${page}`, { signal })
  },
  databaseInstances(hostId: string, engine: OnePanelDatabaseEngine, page: number, signal: AbortSignal) {
    const query = new URLSearchParams({ engine, page: String(page) })
    return requestJson<OnePanelPage<OnePanelDatabaseInstance>>(`${hostPath(hostId)}/database-instances?${query}`, { signal })
  },
  databases(hostId: string, instance: Pick<OnePanelDatabaseInstance, 'name' | 'engine'>, page: number, signal: AbortSignal, bindingRevision?: string) {
    return readDetail<OnePanelPage<OnePanelDatabase>>(hostId, 'databases', signal, bindingRevision, {
      engine: instance.engine, instance: instance.name, page: String(page),
    })
  },
  databaseBackups(hostId: string, db: OnePanelDatabase, page: number, signal: AbortSignal, bindingRevision?: string) {
    if (!Number.isSafeInteger(db.id) || db.id < 1) throw new Error('Invalid database ID')
    return readDetail<OnePanelPage<OnePanelBackupRecord>>(hostId, `databases/${db.id}/backups`, signal, bindingRevision, {
      engine: db.engine, instance: db.instance, page: String(page),
    })
  },
  operate(hostId: string, bindingRevision: string, operation: OnePanelOperation) {
    return requestJson<{ ok: boolean; message: string }>(`${hostPath(hostId)}/actions`, {
      method: 'POST',
      timeoutMs: 70_000,
      body: JSON.stringify({ ...operation, bindingRevision, viaConfirmation: true }),
    })
  },
}

export function isOnePanelBindingChanged(error: unknown): boolean {
  return error instanceof ApiError && error.status === 409 &&
    (error.body as { error?: unknown } | null)?.error === ONE_PANEL_BINDING_CHANGED
}

export function onePanelErrorMessage(error: unknown, fallback: string): string {
  if (isOnePanelBindingChanged(error)) return ONE_PANEL_BINDING_CHANGED_MESSAGE
  if (error instanceof ApiError) {
    const body = error.body as { error?: string; message?: string } | null
    if (error.status === 403 && body?.error === 'plugin_disabled') {
      return '1Panel 插件已停用，请在插件中心启用后重试。'
    }
    // 只显示控制面生成的白名单消息，不显示上游响应或通用配置错误详情。
    if (['one_panel_auth', 'one_panel_timeout', 'one_panel_network', 'one_panel_route', 'one_panel_response'].includes(body?.error ?? '') &&
      typeof body?.message === 'string' && body.message) {
      return body.message
    }
  }
  return fallback
}
