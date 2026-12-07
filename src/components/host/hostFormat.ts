import type { AuditLogEntry, AuditResult, AuditTargetType, HostTabId, PluginId } from '@/types/domain'
import { getRegisteredHostTabByIdOrAlias, getRegisteredHostTabs } from '@/plugins/registry'
import type { PluginHostTabGroup } from '@/plugins/types'
import { useThemeStore } from '@/stores/theme'

export type BuiltinHostDetailTabId =
  | 'projects'
  | 'disks'
  | 'processes'
  | 'systemd'
  | 'docker'
  | 'network'
  | 'sites'
  | 'ssh'
  | 'terminal'
  | 'bt-panel'
  | 'audit'
  | 'settings'

export type HostDetailTabId = BuiltinHostDetailTabId | (string & {})

export type HostTabGroupId = 'overview' | 'runtime' | 'security' | 'extensions'

export interface HostTabGroupDefinition {
  id: HostTabGroupId
  label: string
}

export const HOST_TAB_GROUPS: readonly HostTabGroupDefinition[] = [
  { id: 'overview', label: '总览与终端' },
  { id: 'runtime', label: '运行与服务' },
  { id: 'security', label: '网络与安全' },
  { id: 'extensions', label: '扩展与管理' },
] as const

export interface HostTabDefinition {
  id: HostDetailTabId
  label: string
  shortLabel: string
  group: HostTabGroupId
  /** 有任一来源插件启用即显示；空数组表示核心常驻栏目。 */
  pluginIds: readonly PluginId[]
  description: string
}

interface OrderedHostTabDefinition extends HostTabDefinition {
  order: number
}

const GROUP_ORDER: Record<HostTabGroupId, number> = {
  overview: 0,
  runtime: 1,
  security: 2,
  extensions: 3,
}

export function mapPluginTabGroupToNavGroup(group: PluginHostTabGroup): HostTabGroupId {
  switch (group) {
    case 'overview':
    case 'observe':
      return 'overview'
    case 'runtime':
    case 'workloads':
    case 'edge':
      return 'runtime'
    case 'security':
      return 'security'
    case 'extensions':
    case 'integrations':
      return 'extensions'
  }
}

const CORE_HOST_TAB_DEFINITIONS: readonly OrderedHostTabDefinition[] = [
  {
    id: 'projects',
    label: '部署项目',
    shortLabel: '项目',
    group: 'overview',
    order: 10,
    pluginIds: [],
    description: '本机承载的业务项目与部署实例',
  },
  {
    id: 'processes',
    label: '进程',
    shortLabel: '进程',
    group: 'overview',
    order: 30,
    pluginIds: [],
    description: '实时进程资源占用、监听端口映射、详情查看与信号操作',
  },
  {
    id: 'sites',
    label: '站点',
    shortLabel: '站点',
    group: 'runtime',
    order: 30,
    pluginIds: ['nginx', 'one-panel'],
    description: '查看本机 Nginx 与 1Panel 管理的 OpenResty 站点',
  },
  {
    id: 'audit',
    label: '操作记录',
    shortLabel: '审计',
    group: 'extensions',
    order: 90,
    pluginIds: [],
    description: '本机操作确认与执行审计记录',
  },
  {
    id: 'settings',
    label: '主机设置',
    shortLabel: '设置',
    group: 'extensions',
    order: 100,
    pluginIds: [],
    description: '基础信息、探针凭据轮换、主控 SSH 接入与单机生态插件配置',
  },
]

const CORE_TAB_IDS = new Set<string>(CORE_HOST_TAB_DEFINITIONS.map((t) => t.id))
const ONE_PANEL_SITES_ALIAS = 'one-panel-websites'

function buildHostTabDefinitions(): readonly HostTabDefinition[] {
  const pluginTabs: OrderedHostTabDefinition[] = getRegisteredHostTabs().map((tab, idx) => ({
    id: tab.id,
    label: tab.label,
    shortLabel: tab.shortLabel ?? tab.label,
    group: mapPluginTabGroupToNavGroup(tab.group),
    order: tab.order ?? 50 + idx,
    pluginIds: [tab.pluginId],
    description: tab.description ?? '',
  }))

  const merged = [...CORE_HOST_TAB_DEFINITIONS, ...pluginTabs].sort((a, b) => {
    const groupDiff = GROUP_ORDER[a.group] - GROUP_ORDER[b.group]
    if (groupDiff !== 0) return groupDiff
    return a.order - b.order
  })

  return merged.map(({ order: _order, ...def }) => def)
}

export const HOST_TAB_DEFINITIONS: readonly HostTabDefinition[] = buildHostTabDefinitions()

/**
 * 将路由或异常中的 tab 参数统一映射到单机详情页标准栏目。
 * 自动支持所有核心栏目及已注册插件页签的规范 ID 与 aliases（如 monitoring -> disks、web-ssh -> terminal）。
 */
export function normalizeHostTab(raw: unknown): HostDetailTabId | null {
  if (typeof raw !== 'string') return null
  const value = raw.trim().toLowerCase()
  if (!value) return null
  // 原 Nginx 页签与 1Panel 站点页签都并入「站点」，旧链接继续可用。
  if (value === 'nginx' || value === ONE_PANEL_SITES_ALIAS) return 'sites'
  if (CORE_TAB_IDS.has(value)) return value
  const pluginTab = getRegisteredHostTabByIdOrAlias(value)
  if (pluginTab) return pluginTab.id
  return null
}

export function hostSitesSource(rawTab: unknown, source: unknown): 'one-panel' | undefined {
  const tab = typeof rawTab === 'string' ? rawTab.trim().toLowerCase() : ''
  if (tab === ONE_PANEL_SITES_ALIAS || (tab === 'sites' && source === 'one-panel')) return 'one-panel'
}

/**
 * 将 HostAnomaly.targetTab 映射到标准 HostDetailTabId。
 */
export function anomalyTabToDetailTab(tab: HostTabId): HostDetailTabId {
  return normalizeHostTab(tab) ?? tab
}

export function getTabDefinition(id: HostDetailTabId): HostTabDefinition {
  return HOST_TAB_DEFINITIONS.find((t) => t.id === id) ?? HOST_TAB_DEFINITIONS[0]!
}

function pad2(n: number): string {
  return String(n).padStart(2, '0')
}

function parseDateSafe(raw: string | null | undefined): Date | null {
  if (!raw) return null
  const trimmed = raw.trim()
  if (!trimmed) return null
  const direct = new Date(trimmed)
  if (!Number.isNaN(direct.getTime())) return direct
  // Fallback for systemd timestamps with uncommon TZ abbrev: "Fri 2026-08-21 07:38:16 EDT"
  const m = trimmed.match(/(\d{4}-\d{2}-\d{2})\s+(\d{2}:\d{2}:\d{2})/)
  if (m) {
    const fallback = new Date(`${m[1]}T${m[2]}`)
    if (!Number.isNaN(fallback.getTime())) return fallback
  }
  return null
}

/** 格式化为浏览器本地完整时间 YYYY-MM-DD HH:mm:ss（用于 title 悬停提示） */
export function formatFullLocalTime(raw: string | null | undefined): string {
  if (!raw) return '—'
  const d = parseDateSafe(raw)
  if (!d) return raw
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`
}

/** 格式化为浏览器本地 MM-DD HH:mm:ss */
export function formatTimeShort(iso: string | null | undefined): string {
  if (!iso) return '—'
  const d = parseDateSafe(iso)
  if (!d) return iso
  return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`
}

/** 格式化为浏览器本地 MM-DD HH:mm（紧凑列表用） */
export function formatLocalDateTimeCompact(iso: string | null | undefined): string {
  if (!iso) return '—'
  const d = parseDateSafe(iso)
  if (!d) return iso
  return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

/** 格式化为浏览器本地 HH:mm:ss */
export function formatClockOnly(iso: string | null | undefined): string {
  if (!iso) return '—'
  const d = parseDateSafe(iso)
  if (!d) return iso
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`
}

/** 格式化为浏览器本地 YYYY-MM-DD */
export function formatDateShort(iso: string | null | undefined): string {
  if (!iso) return '—'
  const d = parseDateSafe(iso)
  if (!d) return iso.length >= 10 ? iso.slice(0, 10) : iso
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
}

/** 将时间戳格式化为简洁中文持续运行时长（14天 / 5小时 / 12分钟 / 刚刚） */
export function formatUptimeSince(raw: string | null | undefined): string {
  if (!raw) return '—'
  const d = parseDateSafe(raw)
  if (!d) return '—'
  const diffSec = Math.floor((Date.now() - d.getTime()) / 1000)
  if (!Number.isFinite(diffSec) || diffSec < 0) return '刚刚'
  if (diffSec < 60) return '刚刚'
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}分钟`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}小时`
  return `${Math.floor(diffSec / 86400)}天`
}

/** 将 systemd since（如 "Fri 2026-08-21 07:38:16 EDT"）格式化为本地时间或相对运行时长 */
export function formatSystemdSince(raw: string | null | undefined): string {
  if (!raw) return '—'
  const d = parseDateSafe(raw)
  if (!d) return raw
  const diffSec = Math.max(0, Math.floor((Date.now() - d.getTime()) / 1000))
  const datePart = `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
  if (diffSec < 3600) {
    const mins = Math.max(1, Math.floor(diffSec / 60))
    return `${pad2(d.getHours())}:${pad2(d.getMinutes())} (${mins}m)`
  }
  if (diffSec < 86400) {
    const hrs = Math.floor(diffSec / 3600)
    return `${pad2(d.getHours())}:${pad2(d.getMinutes())} (${hrs}h)`
  }
  const days = Math.floor(diffSec / 86400)
  return `${datePart} (${days}天)`
}

const AUDIT_ACTION_LABELS: Record<string, string> = {
  register_host: '注册主机',
  revoke_credential: '吊销探针凭据',
  plugin_toggle: '切换插件开关',
  plugin_enable: '启用内置插件',
  plugin_disable: '停用内置插件',
  'plugin.enable': '启用内置插件',
  'plugin.disable': '停用内置插件',
  docker_restart: '重启 Docker 容器',
  'docker.restart': '重启 Docker 容器',
  'docker.container.restart': '重启 Docker 容器',
  docker_start: '启动 Docker 容器',
  'docker.start': '启动 Docker 容器',
  docker_stop: '停止 Docker 容器',
  'docker.stop': '停止 Docker 容器',
  docker_update: '拉取更新容器',
  'docker.update': '拉取更新容器',
  docker_compose_restart: 'Compose 整组重启',
  docker_compose_update: 'Compose 整组更新',
  docker_compose_file_update: '修改 Compose 配置',
  systemd_restart: '重启 systemd 服务',
  'systemd.restart': '重启 systemd 服务',
  systemd_reload: '重载 systemd 服务',
  'systemd.reload': '重载 systemd 服务',
  systemd_start: '启动 systemd 服务',
  'systemd.start': '启动 systemd 服务',
  systemd_stop: '停止 systemd 服务',
  'systemd.stop': '停止 systemd 服务',
  systemd_unit_file_update: '修改 systemd 启动文件',
  update_systemd_unit_file: '修改 systemd 启动文件',
  nginx_reload: '校验并重载 Nginx',
  'nginx.reload': '校验并重载 Nginx',
  bt_binding_save: '保存宝塔面板绑定',
  bt_binding_delete: '解除宝塔面板绑定',
  bt_site_start: '启用宝塔站点',
  bt_site_stop: '停用宝塔站点',
  bt_project_start: '启动宝塔项目',
  bt_project_stop: '停止宝塔项目',
  bt_project_restart: '重启宝塔项目',
  bt_firewall_add: '放行宝塔防火墙端口',
  bt_firewall_del: '删除宝塔防火墙规则',
  bt_crontab_run: '立即执行宝塔计划任务',
  bt_crontab_toggle: '切换宝塔计划任务状态',
  bt_database_backup: '备份宝塔托管数据库',
  bt_create_reverse_proxy_site: '宝塔新建反代网站',
  bt_set_site_ssl: '宝塔配置 SSL 证书',
  one_panel_app_start: '启动 1Panel 应用',
  one_panel_app_stop: '停止 1Panel 应用',
  one_panel_app_restart: '重启 1Panel 应用',
  one_panel_site_enable: '启用 1Panel 站点',
  one_panel_site_disable: '停用 1Panel 站点',
  one_panel_task_enable: '启用 1Panel 任务调度',
  one_panel_task_disable: '停用 1Panel 任务调度',
  one_panel_task_run: '立即执行 1Panel 任务',
  one_panel_firewall_allow: '放行 1Panel 防火墙端口',
  one_panel_firewall_delete: '删除 1Panel 防火墙规则',
  one_panel_database_backup: '备份 1Panel 数据库',
  instance_start: '启动部署实例',
  instance_stop: '停止部署实例',
  instance_restart: '重启部署实例',
  host_discover: '发现并同步资产',
  host_update: '修改主机基础信息',
  credential_rotate: '重新签发探针凭据',
  credential_revoke: '吊销探针凭据',
  host_ssh_config_save: '保存主控 SSH 接入配置',
  probe_remote_upgrade: '远程升级被管机探针',
  system_self_upgrade: '一键更新主控 Docker',
  metric_retention_update: '修改历史采样保留天数',
  metric_snapshots_prune: '清理过期历史采样',
  plugin_settings_save: '保存全局插件配置',
  auth_login: '管理密钥登录',
  auth_logout: '退出管理登录',
  ufw_allow: '放行 UFW 端口',
  ufw_deny: '拒绝 UFW 端口',
  ufw_limit: '限速 UFW 端口',
  ufw_delete: '删除 UFW 规则',
  ufw_reload: '重载 UFW 防火墙',
  ufw_enable: '安全启用 UFW 防火墙',
  ufw_disable: '停用 UFW 防火墙',
  process_hup: '重载进程 (SIGHUP)',
  process_term: '优雅终止进程 (SIGTERM)',
  process_kill: '强制结束进程 (SIGKILL)',
  ssh_test: '测试 SSH 连通',
  web_ssh_open: '打开 SSH 网页终端',
  web_ssh_close: '关闭 SSH 网页终端',
  probe_remote_install: 'SSH 远程安装探针',
  dns_account_create: '新增共享 DNS 账号',
  dns_account_update: '更新共享 DNS 账号',
  dns_account_delete: '删除共享 DNS 账号',
  acme_account_create: '新增 ACME 账户',
  acme_account_update: '更新 ACME 账户',
  acme_account_delete: '删除 ACME 账户',
  certificate_create: '创建托管证书',
  certificate_update: '更新托管证书',
  certificate_delete: '删除托管证书',
  certificate_issue: '签发托管证书',
  certificate_renew: '自动续期托管证书',
  certificate_force_reissue: '强制重签托管证书',
  certificate_export_fullchain: '导出证书公钥链',
  certificate_export_privkey: '导出证书私钥',
  certificate_export_bundle: '导出证书打包文件',
  certificate_target_create: '新增证书部署目标',
  certificate_target_update: '更新证书部署目标',
  certificate_target_delete: '删除证书部署目标',
  certificate_deploy: '下发托管证书',
  certificate_catchup_deploy: '断联恢复补发证书',
  dns_record_create: '新增 DNS 记录',
  dns_record_update: '修改 DNS 记录',
  dns_record_delete: '删除 DNS 记录',
  domains_sync: '同步域名商',
  claude_config_save: '保存 Claude AI 配置',
  claude_policy_save: '更新主机 AI 权限策略',
  claude_debug_shell_toggle: '切换 AI 临时调试命令',
  claude_tool_exec: 'Claude 执行运维工具',
  claude_debug_exec: 'Claude 执行调试命令',
  claude_approval_decision: '审批 Claude 写入操作',
  claude_sessions_cleanup: '清理 Claude 会话历史',
  claude_tool_policy_update: '更新 AI 能力权限矩阵',
  claude_tool_policy_reset: '重置 AI 能力权限矩阵',
  claude_command_rule_save: '更新 AI 命令/目录规则',
  claude_command_rule_delete: '删除 AI 命令/目录规则',
  claude_command_rule_reset: '重置 AI 命令/目录规则',
  claude_dns_record_create: 'AI 新增 DNS 记录',
  claude_dns_record_update: 'AI 修改 DNS 记录',
  claude_dns_record_delete: 'AI 删除 DNS 记录',
  claude_onepanel_app_operate: 'AI 启停/重启 1Panel 应用',
  claude_onepanel_website_toggle: 'AI 启停 1Panel 网站',
  claude_onepanel_cronjob_operate: 'AI 管理/执行 1Panel 计划任务',
  claude_onepanel_firewall_manage: 'AI 管理 1Panel 防火墙规则',
  claude_onepanel_database_backup: 'AI 备份 1Panel 数据库',
}

/** 仅当存在中文映射时返回动作名称，未映射的原始英文 code 返回 null */
export function lookupAuditActionLabel(action: string | null | undefined): string | null {
  if (!action) return null
  const code = action.trim().toLowerCase()
  return AUDIT_ACTION_LABELS[isOnePanelConfirmationAction(code) ? code.slice(0, -'_confirmed'.length) : code] ?? null
}

/** 将后端英文审计 action code 翻译为易读中文 */
export function formatAuditAction(action: string | null | undefined): string {
  if (!action) return '—'
  const trimmed = action.trim()
  return lookupAuditActionLabel(trimmed) ?? trimmed
}

export const AUDIT_RESULT_META = {
  success: { label: '成功', status: 'ok' },
  blocked: { label: '已拦截', status: 'warn' },
  failed: { label: '失败', status: 'danger' },
  confirmed: { label: '已确认', status: 'muted' },
  accepted: { label: '已受理', status: 'accent' },
  unconfirmed: { label: '未确认', status: 'warn' },
} as const satisfies Record<AuditResult, { label: string; status: string }>

export const AUDIT_RESULT_FILTERS = Object.keys(AUDIT_RESULT_META) as AuditResult[]

function isOnePanelConfirmationAction(action: string): boolean {
  return action.startsWith('one_panel_') && action.endsWith('_confirmed')
}

function normalizeAuditResult(entry: AuditLogEntry): AuditResult {
  if (entry.result !== 'success') return entry.result
  if (isOnePanelConfirmationAction(entry.action)) return 'confirmed'
  // 旧版立即执行与 v2 规则删除只报告受理，其他动作无法仅凭动作名判断。
  if (entry.action === 'one_panel_task_run' || entry.action === 'one_panel_firewall_delete') return 'accepted'
  return entry.result
}

export function summarizeAuditResults(logs: readonly AuditLogEntry[]) {
  const counts: Record<AuditResult, number> = { success: 0, blocked: 0, failed: 0, confirmed: 0, accepted: 0, unconfirmed: 0 }
  const entries = logs.map((entry) => {
    const result = normalizeAuditResult(entry)
    if (typeof counts[result] === 'number') counts[result]++
    return result === entry.result ? entry : { ...entry, result }
  })
  return { entries, counts }
}

export const AUDIT_TARGET_TYPE_LABELS: Record<AuditTargetType, string> = {
  host: '主机',
  process: '进程',
  systemd: 'systemd',
  docker: 'Docker',
  firewall: '防火墙',
  nginx: 'Nginx',
  ssh_key: 'SSH 公钥',
  service: '服务',
  domain: '域名',
  endpoint: '站点入口',
  certificate: '自动证书',
  plugin: '插件',
  claude: 'Claude AI',
  bt_panel: '宝塔面板',
  system: '系统',
}

export function formatAuditTargetType(type: AuditTargetType | string): string {
  return AUDIT_TARGET_TYPE_LABELS[type as AuditTargetType] ?? type
}

export function formatSampleAge(ageSec: number): string {
  if (!Number.isFinite(ageSec) || ageSec < 0) return '—'
  if (ageSec < 60) return `${Math.round(ageSec)} 秒前`
  if (ageSec < 3600) {
    const mins = Math.floor(ageSec / 60)
    const secs = Math.round(ageSec % 60)
    return secs > 0 ? `${mins} 分 ${secs} 秒前` : `${mins} 分钟前`
  }
  const hours = Math.floor(ageSec / 3600)
  const mins = Math.floor((ageSec % 3600) / 60)
  return mins > 0 ? `${hours} 小时 ${mins} 分前` : `${hours} 小时前`
}

export function formatMemoryMb(memMb: number | null | undefined): string {
  if (memMb === null || memMb === undefined || !Number.isFinite(memMb)) return '缺测'
  if (memMb >= 1024) return `${(memMb / 1024).toFixed(2)} GB`
  return `${Math.round(memMb)} MB`
}

export function formatElapsedSeconds(sec: number | null | undefined): string {
  if (sec === null || sec === undefined || !Number.isFinite(sec) || sec < 0) return '—'
  if (sec < 60) return `${Math.floor(sec)}s`
  if (sec < 3600) {
    const m = Math.floor(sec / 60)
    const s = Math.floor(sec % 60)
    return `${m}m${s > 0 ? ` ${s}s` : ''}`
  }
  if (sec < 86400) {
    const h = Math.floor(sec / 3600)
    const m = Math.floor((sec % 3600) / 60)
    return `${h}h${m > 0 ? ` ${m}m` : ''}`
  }
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  return `${d}天${h > 0 ? ` ${h}h` : ''}`
}

export function focusFrameClass(isFocused: boolean): string {
  if (!isFocused) return ''
  const { isLooseleaf } = useThemeStore()
  return isLooseleaf.value
    ? 'll-marker-highlight outline-2 outline-offset-1 outline-[var(--ll-border-strong)] ring-2 ring-[var(--ll-marker)] shadow-[var(--ll-shadow-hover)] transition-all duration-200'
    : 'rounded-md bg-accent/60 ring-2 ring-ring/35 transition-all duration-200'
}

/** 用于包裹 InkCard 的异常直达高亮外壳：双主题自适应高亮，不破坏栅格对齐 */
export function focusCardWrapperClass(isFocused: boolean): string {
  if (!isFocused) return ''
  const { isLooseleaf } = useThemeStore()
  return isLooseleaf.value
    ? 'll-marker-highlight -m-1 rounded-[9px] p-1 outline-2 outline-offset-1 outline-[var(--ll-border-strong)] shadow-[var(--ll-shadow-hover)] transition-all duration-200'
    : '-m-1 rounded-[calc(var(--radius)+3px)] bg-accent/40 p-1 ring-2 ring-ring/35 transition-all duration-200'
}
