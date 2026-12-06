import type {
  OnePanelApp, OnePanelBackupRecord, OnePanelCronjob, OnePanelCronjobRun,
  OnePanelDatabase, OnePanelDatabaseEngine, OnePanelDatabaseInstance, OnePanelFirewallRule, OnePanelWebsite,
} from './api'

const DEMO_PANEL_PORT = 8443

export interface OnePanelDemoCatalog {
  apps: OnePanelApp[]
  websites: OnePanelWebsite[]
  tasks: OnePanelCronjob[]
  runs: Record<number, OnePanelCronjobRun[]>
  firewall: OnePanelFirewallRule[]
  databaseBackups: Record<number, OnePanelBackupRecord[]>
}

export const DEMO_ONE_PANEL_FIREWALL: OnePanelFirewallRule[] = [
  { id: 'rule-web-preview', port: String(DEMO_PANEL_PORT), protocol: 'tcp', address: '192.0.2.10/32', action: 'accept', comment: '面板管理端口', canDelete: false },
  { id: 'rule-ssh-protected', port: '22', protocol: 'tcp', address: '192.0.2.10/32', action: 'accept', comment: 'SSH 管理端口', canDelete: false },
  { id: 'rule-app-preview', port: '8080', protocol: 'tcp', address: '192.0.2.10/32', action: 'accept', comment: '演示站点预览', canDelete: true },
]

export const DEMO_ONE_PANEL_INSTANCES: OnePanelDatabaseInstance[] = [
  { id: 1, name: 'demo-mysql', engine: 'mysql', scope: 'local' },
  { id: 2, name: 'demo-mariadb', engine: 'mariadb', scope: 'local' },
  { id: 3, name: 'demo-postgres', engine: 'postgresql', scope: 'local' },
  { id: 4, name: 'demo-remote', engine: 'postgresql', scope: 'remote' },
]

export const DEMO_ONE_PANEL_DATABASES: OnePanelDatabase[] = [
  { id: 1, name: 'docs', instance: 'demo-mysql', engine: 'mysql', canBackup: true },
  { id: 2, name: 'shop', instance: 'demo-mariadb', engine: 'mariadb', canBackup: true },
  { id: 3, name: 'metrics', instance: 'demo-postgres', engine: 'postgresql', canBackup: true },
  { id: 4, name: 'remote_metrics', instance: 'demo-remote', engine: 'postgresql', canBackup: false },
]

export function isDemoDatabaseEngine(value: unknown): value is OnePanelDatabaseEngine {
  return value === 'mysql' || value === 'mariadb' || value === 'postgresql'
}

function normalizeFirewallSource(source: string): string | null {
  const [address = '', prefix, ...rest] = source.trim().split('/')
  if (!address || rest.length || (prefix !== undefined && !/^[1-9]\d{0,2}$/.test(prefix))) return null
  const ipv6 = address.includes(':')
  const wordBits = ipv6 ? 16 : 8
  const size = ipv6 ? 128 : 32
  const bits = prefix === undefined ? size : Number(prefix)
  if (bits > size) return null

  let normalized = address
  let words: number[]
  if (ipv6) {
    if (!/^[\da-f:.]+$/i.test(address)) return null
    try {
      normalized = new URL(`http://[${address}]`).hostname.slice(1, -1)
    } catch {
      return null
    }
    const [head, tail] = normalized.split('::')
    const left = head ? head.split(':').map((part) => Number.parseInt(part, 16)) : []
    const right = tail ? tail.split(':').map((part) => Number.parseInt(part, 16)) : []
    words = [...left, ...Array<number>(8 - left.length - right.length).fill(0), ...right]
    if (words.slice(0, 5).every((word) => word === 0) && words[5] === 0xffff) return null
  } else {
    if (!/^(?:0|[1-9]\d{0,2})(?:\.(?:0|[1-9]\d{0,2})){3}$/.test(address)) return null
    words = address.split('.').map(Number)
    if (words.some((word) => word > 255)) return null
  }

  // 拒绝未指定地址与带主机位的 CIDR，避免扩大用户确认的放行范围。
  if (bits === size && words.every((word) => word === 0)) return null
  if (words.some((word, index) => {
    const hostBits = Math.min(wordBits, Math.max(0, (index + 1) * wordBits - bits))
    return word % (2 ** hostBits) !== 0
  })) return null
  return prefix === undefined ? normalized : `${normalized}/${bits}`
}

export function demoFirewallProtectedPorts(panelUrl: string, sshPort = 22): ReadonlySet<number> {
  const url = new URL(panelUrl)
  return new Set([DEMO_PANEL_PORT, 22, sshPort, url.port ? Number(url.port) : url.protocol === 'https:' ? 443 : 80])
}

export function canDeleteDemoFirewallRule(rule: OnePanelFirewallRule, version: 'v1' | 'v2', protectedPorts: ReadonlySet<number>): boolean {
  const port = Number(rule.port)
  return version === 'v2' && rule.canDelete && /^\d{1,5}$/.test(rule.port) && port > 0 && port <= 65535 &&
    !protectedPorts.has(port) && (rule.protocol === 'tcp' || rule.protocol === 'udp') &&
    ['accept', 'drop', 'reject'].includes(rule.action) && normalizeFirewallSource(rule.address) !== null
}

export interface OnePanelDemoResult {
  status: number
  result: 'accepted' | 'success' | 'blocked'
  error?: string
  message: string
  target: string
  targetType?: 'nginx' | 'firewall'
}

export function simulateOnePanelOperation(
  state: OnePanelDemoCatalog,
  version: 'v1' | 'v2',
  body: Record<string, unknown>,
  now: string,
  nextID: () => number,
  protectedPorts: ReadonlySet<number>,
): OnePanelDemoResult {
  const invalid: OnePanelDemoResult = { status: 400, result: 'blocked', message: '1Panel 模拟操作参数无效。', target: '1Panel' }
  const missing: OnePanelDemoResult = { status: 409, result: 'blocked', message: '目标已变化、不存在或无法安全识别。请刷新列表。', target: '1Panel' }
  const accepted = (target: string, targetType?: OnePanelDemoResult['targetType']): OnePanelDemoResult => ({
    status: 200, result: 'accepted', message: '演示模式：模拟操作已受理，未访问真实面板。', target, targetType,
  })
  switch (body.action) {
    case 'app_start':
    case 'app_stop':
    case 'app_restart': {
      const app = state.apps.find((item) => item.id === body.id && item.name === body.name)
      if (!app) return missing
      if (app.appKey === 'openresty') app.openRestyResponsive = body.action !== 'app_stop'
      return accepted(app.name)
    }
    case 'site_enable':
    case 'site_disable': {
      const site = state.websites.find((item) => item.id === body.id && (item.primaryDomain || item.alias) === body.name)
      if (!site || site.type.trim().toLowerCase() === 'stream') return missing
      site.status = body.action === 'site_enable' ? 'Running' : 'Stopped'
      return accepted(site.primaryDomain || site.alias, 'nginx')
    }
    case 'task_enable':
    case 'task_disable':
    case 'task_run': {
      const job = state.tasks.find((item) => item.id === body.id && item.name === body.name)
      if (!job) return missing
      if (body.action === 'task_run') {
        job.lastRecordTime = now
        job.lastRecordStatus = 'Success'
        const runs = state.runs[job.id] ??= []
        runs.unshift({ id: nextID(), startTime: now, status: 'Success' })
      } else {
        job.status = body.action === 'task_enable' ? 'Enable' : 'Disable'
      }
      return accepted(job.name)
    }
    case 'firewall_allow': {
      const port = body.port
      const protocol = typeof body.protocol === 'string' ? body.protocol.trim().toLowerCase() : ''
      const address = typeof body.source === 'string' ? normalizeFirewallSource(body.source) : null
      if (typeof port !== 'number' || !Number.isInteger(port) || port < 1 || port > 65535 ||
          (protocol !== 'tcp' && protocol !== 'udp') || address === null) return invalid
      if (state.firewall.some((rule) => Number(rule.port) === port && rule.protocol === protocol && normalizeFirewallSource(rule.address) === address)) return missing
      state.firewall.unshift({
        id: `rule-${nextID()}`, port: String(port), protocol, address, action: 'accept', comment: '演示规则',
        canDelete: version === 'v2' && !protectedPorts.has(port),
      })
      return accepted(`${port}/${protocol}`, 'firewall')
    }
    case 'firewall_delete': {
      const index = state.firewall.findIndex((rule) => rule.id === body.ruleId && canDeleteDemoFirewallRule(rule, version, protectedPorts))
      if (index < 0) return missing
      const [rule] = state.firewall.splice(index, 1)
      return accepted(`${rule!.port}/${rule!.protocol}`, 'firewall')
    }
    case 'database_backup': {
      const name = body.name
      if (typeof name !== 'string' || !/^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$/.test(name) || name.includes('..')) return invalid
      const db = DEMO_ONE_PANEL_DATABASES.find((item) => item.id === body.id && item.name === name &&
        item.instance === body.instance && item.engine === body.engine && item.canBackup)
      if (!db) return missing
      const backups = state.databaseBackups[db.id] ??= []
      const id = nextID()
      backups.unshift({ id, createdAt: now, fileName: `${db.name}-demo-${id}.sql.gz`, source: 'LOCAL', status: 'Success' })
      return { status: 200, result: 'success', message: '演示模式：已生成本地备份记录，未访问真实面板。', target: db.name }
    }
    default: return invalid
  }
}
