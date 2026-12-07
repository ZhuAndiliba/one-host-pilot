import { ALL_REGISTERED_PLUGINS } from '@/plugins/registry'
import {
  ONE_PANEL_BINDING_CHANGED,
  ONE_PANEL_BINDING_CHANGED_MESSAGE,
  ONE_PANEL_ID,
  ONE_PANEL_LOG_MAX_PAGES,
  ONE_PANEL_PAGE_SIZE,
  normalizePanelUrl,
  savedOnePanelAPIVersion,
  type OnePanelApp,
  type OnePanelBackupRecord,
  type OnePanelCronjob,
  type OnePanelCronjobRun,
  type OnePanelDomain,
  type OnePanelWebsite,
} from '@/plugins/one-panel/api'
import {
  DEMO_ONE_PANEL_DATABASES, DEMO_ONE_PANEL_FIREWALL, DEMO_ONE_PANEL_INSTANCES,
  canDeleteDemoFirewallRule, demoFirewallProtectedPorts, isDemoDatabaseEngine, simulateOnePanelOperation,
  type OnePanelDemoCatalog, type OnePanelDemoResult,
} from '@/plugins/one-panel/demoOperations'
import { ApiError, type RequestJsonOptions } from './http'
import type { ApiHostDetailBundle, ApiPluginConfig, HostActionRequest } from './api'
import type {
  ACMEAccountDTO,
  ACMECAProvider,
  AuditLogEntry,
  BtPanelOverview,
  BusinessService,
  CertificateDeployItemResult,
  CertificateDeployTargetDTO,
  CertificateDomainValidationRule,
  CertificateRunDTO,
  CertificateTargetSummaryDTO,
  CertHostReloadAction,
  CertKeyAlgorithm,
  CertValidationMode,
  ComposeFileResponse,
  DNSAccountCertificateRef,
  DNSProviderAccountDTO,
  DNSProviderKind,
  DNSRecord,
  DockerInspectSummary,
  DockerLogsResponse,
  HostCredentialSummary,
  HostProcessDetail,
  HostSSHConfig,
  HostnameEndpoint,
  KernelInfoResponse,
  ManagedCertificateDTO,
  ManagedCertificatesSummaryDTO,
  NetworkLiveResponse,
  OnePanelSSLCertMetadata,
  OutdatedProbeHostDTO,
  PluginId,
  PluginSettingsDTO,
  Project,
  RegisteredDomain,
  RemoteUpgradeProbeResponse,
  ServerNode,
  SystemSelfUpgradeResponse,
  SystemUpdateCheckResponse,
  SystemdUnit,
  TerminalPreflightResponse,
} from '@/types/domain'
import {
  CLAUDE_DEFAULTS,
  type ClaudeAPIFormat,
  type ClaudeApprovalDTO,
  type ClaudeBuiltinCommandItem,
  type ClaudeCommandRuleAction,
  type ClaudeCommandRuleDTO,
  type ClaudeCommandRuleTestResult,
  type ClaudeCommandRuleType,
  type ClaudeConfigDTO,
  type ClaudeHostPolicyDTO,
  type ClaudeMessageDTO,
  type ClaudePermissionTier,
  type ClaudePermissionsOverviewDTO,
  type ClaudeReadonlyRootItem,
  type ClaudeRuntimeMode,
  type ClaudeSessionDetailDTO,
  type ClaudeSessionSummaryDTO,
  type ClaudeSseEvent,
  type ClaudeThinkingEffort,
  type ClaudeToolCallRecord,
  type ClaudeToolDomainGroup,
  type ClaudeToolPermissionItem,
  type ClaudeToolPolicyMode,
  type CleanupClaudeSessionsRequest,
  type CompactClaudeSessionResponse,
  type CreateClaudeCommandRuleRequest,
  type CreateClaudeSessionRequest,
  type SendClaudeMessageRequest,
  type UpdateClaudeCommandRuleRequest,
  type UpdateClaudeConfigRequest,
  type UpdateClaudeHostPolicyRequest,
  type UpdateClaudeSessionRequest,
  type UpdateClaudeToolPoliciesRequest,
} from '@/types/claude'

/* ============================================================================
 * Pure-Static Interactive Demo Engine (VITE_DEMO_MODE=true ONLY)
 * Strictly 100% synthetic RFC 5737 data — ZERO real IPs, domains, or secrets.
 * ========================================================================== */

const DEMO_ACTOR = 'demo-admin'
const DEMO_MASTER_PUBKEY =
  'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDemoMasterKeyExampleOnlyNotARealKey0001 ohp-demo-master'
const DEMO_INITIAL_MASTER_VERSION = '0.4.0'
const DEMO_LATEST_MASTER_VERSION = '0.5.0'
const DEMO_EMBEDDED_PROBE_VERSION = '0.3.3'

let demoMasterVersion = DEMO_INITIAL_MASTER_VERSION
let demoUpgradeTimer: ReturnType<typeof setTimeout> | null = null
let demoMetricRetentionDays = 30
let demoMetricRetentionSource: 'env' | 'db' = 'env'
let demoMetricSnapshotRows = 42860

interface DemoState {
  hosts: ServerNode[]
  hostDetails: Record<string, ApiHostDetailBundle>
  btOverviews: Record<string, BtPanelOverview>
  sshConfigs: Record<string, HostSSHConfig>
  credentials: Record<string, HostCredentialSummary[]>
  projects: Project[]
  services: BusinessService[]
  domains: RegisteredDomain[]
  endpoints: HostnameEndpoint[]
  dnsAccounts: DNSProviderAccountDTO[]
  dnsCertRefs: Record<string, DNSAccountCertificateRef[]>
  acmeAccounts: ACMEAccountDTO[]
  managedCertificates: ManagedCertificateDTO[]
  certificateDeployTargets: Record<string, CertificateDeployTargetDTO[]>
  certificateRuns: Record<string, CertificateRunDTO[]>
  dnsRecordsByDomain: Record<string, DNSRecord[]>
  plugins: ApiPluginConfig[]
  pluginSettings: Record<string, PluginSettingsDTO>
  onePanelBindingRevisions: Record<string, string>
  onePanelCatalogs: Record<string, OnePanelDemoCatalog>
  auditLogs: AuditLogEntry[]
  claudeConfig: ClaudeConfigDTO
  claudePolicies: Record<string, ClaudeHostPolicyDTO>
  claudeToolPolicyOverrides: Record<string, ClaudeToolPolicyMode>
  claudeCommandRules: ClaudeCommandRuleDTO[]
  claudeSessions: Record<string, ClaudeSessionDetailDTO>
  composeFiles: Record<string, string>
  systemdUnitFiles: Record<string, string>
}

interface ApprovalWaiter {
  resolve: (decision: 'approve' | 'reject' | 'cancelled') => void
  approval: ClaudeApprovalDTO
}

const activeApprovalWaiters = new Map<string, ApprovalWaiter>()
const activeRunCancelers = new Map<string, () => void>()

let seqCounter = 1

function nextId(prefix: string): string {
  seqCounter += 1
  return `${prefix}-demo-${seqCounter.toString(36)}`
}

function nowIso(offsetSec = 0): string {
  return new Date(Date.now() + offsetSec * 1000).toISOString()
}

function buildSampleHistory(
  baseCpu: number,
  baseMem: number,
  baseRx: number,
  baseTx: number,
  disconnected = false,
) {
  const pts = []
  const count = 24
  const endOffset = disconnected ? -1640 : 0
  for (let i = count - 1; i >= 0; i -= 1) {
    const wave = Math.sin(i * 0.65)
    const drift = Math.cos(i * 0.4)
    pts.push({
      at: nowIso(endOffset - i * 30),
      cpuPct: Number(Math.max(4, Math.min(96, baseCpu + wave * 6.5)).toFixed(1)),
      memPct: Number(Math.max(15, Math.min(95, baseMem + drift * 2.2)).toFixed(1)),
      netRxMbps: Number(Math.max(0.4, baseRx + wave * 4.1).toFixed(1)),
      netTxMbps: Number(Math.max(0.4, baseTx + drift * 5.3).toFixed(1)),
      isRepeated: disconnected && i < 3,
    })
  }
  return pts
}

const DEMO_CLAUDE_TOOL_DOMAINS: ReadonlyArray<{
  id: string
  label: string
  description: string
  tools: ReadonlyArray<Omit<ClaudeToolPermissionItem, 'effectiveMode' | 'overridden'>>
}> = [
  {
    id: 'host_read',
    label: '主机与服务巡检',
    description: '只读获取主机资源、容器日志、进程端口、Nginx 校验与配置文件内容',
    tools: [
      {
        name: 'list_hosts',
        label: '查询主机列表',
        description: '列举已接入节点、在线状态与基础资源指标',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'get_host_detail',
        label: '查看主机详情',
        description: '读取单台主机的历史曲线、磁盘分区与容器摘要',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'list_services',
        label: '查询业务服务',
        description: '列举业务服务、关联主机及健康状态',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'list_domains',
        label: '查询域名列表',
        description: '列举托管域名、站点端点与证书状态',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'list_certificates',
        label: '列出托管证书',
        description: '只读列举托管证书有效期、部署目标健康与脱敏失败摘要（不含私钥）',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'read_docker_logs',
        label: '查看容器日志',
        description: '拉取指定 Docker 容器的最近标准输出日志',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'inspect_docker',
        label: '检查容器配置',
        description: '检查容器镜像、挂载卷、端口映射与运行状态',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'read_compose_file',
        label: '读取 Compose 配置',
        description: '只读查看主机上的 docker-compose.yml 配置',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'read_systemd_unit',
        label: '读取 systemd 单元',
        description: '只读查看 systemd 服务单元配置内容',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'read_journalctl',
        label: '查看 systemd 日志',
        description: '查询指定 systemd 服务的近期日志条目',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'list_host_processes',
        label: '查看主机进程',
        description: '查看主机 Top CPU/内存占用进程快照',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'get_live_network',
        label: '查看实时网络',
        description: '查询网卡实时带宽、TCP 连接状态与监听端口',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'nginx_test',
        label: '校验 Nginx 配置',
        description: '只读执行 nginx -t 校验语法与上游健康',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'inspect_host_disk_usage',
        label: '检查磁盘占用',
        description: '检查分区容量、inode 水位与大目录占用',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'open_web_ssh',
        label: '打开交互式 SSH',
        description: '在对话中生成一键跳转 Web SSH 终端卡片',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
    ],
  },
  {
    id: 'host_ops',
    label: '服务与配置运维',
    description: '容器/服务启停与 Compose、systemd 配置文件写入（自动备份）',
    tools: [
      {
        name: 'run_host_action',
        label: '执行主机运维动作',
        description: '执行容器或 systemd 服务的重启、重载与停止操作',
        category: 'write',
        executionMode: 'api',
        defaultMode: 'confirm',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'write_compose_file',
        label: '修改 Compose 配置',
        description: '修改 docker-compose.yml 并在写前生成对比 Diff 与备份',
        category: 'write',
        executionMode: 'api',
        defaultMode: 'confirm',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'write_systemd_unit',
        label: '修改 systemd 单元',
        description: '修改 systemd unit 文件并触发 daemon-reload',
        category: 'write',
        executionMode: 'api',
        defaultMode: 'confirm',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
    ],
  },
  {
    id: 'dns',
    label: '域名与 DNS',
    description: 'Cloudflare / 阿里云 / 腾讯云权威 DNS 查询、公网探测与解析记录管理',
    tools: [
      {
        name: 'list_dns_records',
        label: '查询 DNS 解析记录',
        description: '查询指定托管域名的权威解析记录（A/AAAA/CNAME/TXT/MX 等）',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'probe_endpoint',
        label: '公网站点探测',
        description: '实时探测域名公网 DNS 解析、TLS 证书与 HTTP 连通状态',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'create_dns_record',
        label: '新增 DNS 记录',
        description: '通过已绑定的 DNS 服务商新增解析记录并同步缓存',
        category: 'write',
        executionMode: 'api',
        defaultMode: 'confirm',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'update_dns_record',
        label: '修改 DNS 记录',
        description: '更新已有 DNS 记录值、TTL 或云代理状态',
        category: 'write',
        executionMode: 'api',
        defaultMode: 'confirm',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'delete_dns_record',
        label: '删除 DNS 记录',
        description: '删除指定权威 DNS 解析记录并写入系统审计',
        category: 'write',
        executionMode: 'api',
        defaultMode: 'confirm',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
    ],
  },
  {
    id: 'bt_panel',
    label: '宝塔面板联动',
    description: '查询宝塔面板网站、一键创建反向代理站点与服务端安全部署 SSL 证书',
    tools: [
      {
        name: 'bt_list_sites',
        label: '查询宝塔网站列表',
        description: '查询目标主机绑定的宝塔网站、域名与 HTTPS 证书状态',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'bt_create_reverse_proxy_site',
        label: '宝塔新建反代网站',
        description: '在宝塔面板创建新站点并配置反向代理与 WebSocket 转发',
        category: 'write',
        executionMode: 'api',
        defaultMode: 'confirm',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'bt_set_site_ssl',
        label: '宝塔部署 SSL 证书',
        description: '为宝塔网站部署或服务端复用已有站点通配符 SSL 证书（零私钥回传）',
        category: 'write',
        executionMode: 'api',
        defaultMode: 'confirm',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
    ],
  },
  {
    id: 'one_panel',
    label: '1Panel 面板联动',
    description: '通过 1Panel 官方 API 管理应用、网站、计划任务、防火墙与数据库备份',
    tools: [
      {
        name: 'onepanel_list_overview',
        label: '查询 1Panel 资产概览',
        description: '查询目标主机 1Panel 的应用、网站、防火墙、计划任务与数据库概览',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'onepanel_read_logs',
        label: '读取 1Panel 站点/任务日志',
        description: '只读拉取 1Panel 网站访问/错误日志或计划任务运行记录',
        category: 'read',
        executionMode: 'api',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'onepanel_operate_app',
        label: '1Panel 启停/重启应用',
        description: '通过 1Panel 官方接口启动、停止或重启已部署应用',
        category: 'write',
        executionMode: 'api',
        defaultMode: 'confirm',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'onepanel_toggle_website',
        label: '1Panel 启停网站',
        description: '通过 1Panel 官方接口启用或停用指定网站',
        category: 'write',
        executionMode: 'api',
        defaultMode: 'confirm',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'onepanel_operate_cronjob',
        label: '1Panel 管理/执行计划任务',
        description: '启用、停用或立即触发 1Panel 计划任务执行',
        category: 'write',
        executionMode: 'api',
        defaultMode: 'confirm',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'onepanel_manage_firewall',
        label: '1Panel 管理防火墙规则',
        description: '通过 1Panel 防火墙接口放行端口或删除指定规则',
        category: 'write',
        executionMode: 'api',
        defaultMode: 'confirm',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'onepanel_backup_database',
        label: '1Panel 备份数据库',
        description: '为 MySQL / MariaDB / PostgreSQL 数据库触发 1Panel 即时备份',
        category: 'write',
        executionMode: 'api',
        defaultMode: 'confirm',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
    ],
  },
  {
    id: 'ssh',
    label: 'SSH 命令通道',
    description: '受白名单保护的只读 SSH 巡检与限时开启的受控自由调试通道',
    tools: [
      {
        name: 'ssh_readonly_inspect',
        label: 'SSH 白名单巡检',
        description: '在目标主机执行白名单内的只读巡检命令与自定义放行前缀',
        category: 'read',
        executionMode: 'ssh',
        defaultMode: 'auto',
        allowedModes: ['auto', 'confirm', 'deny'],
      },
      {
        name: 'ssh_debug_exec',
        label: 'SSH 自由调试执行',
        description: '仅在主机开启临时调试或完全托管时可用的受控调试命令通道',
        category: 'debug',
        executionMode: 'ssh',
        defaultMode: 'confirm',
        allowedModes: ['confirm', 'deny'],
      },
    ],
  },
]

const DEMO_BUILTIN_COMMANDS: ReadonlyArray<{ name: string; group: string; description: string }> = [
  { name: 'uname', group: '系统与资源', description: '查看内核与主机架构信息' },
  { name: 'uptime', group: '系统与资源', description: '查看运行时长与平均负载' },
  { name: 'df', group: '系统与资源', description: '查看挂载分区磁盘占用' },
  { name: 'free', group: '系统与资源', description: '查看内存与 Swap 占用' },
  { name: 'lsblk', group: '系统与资源', description: '查看块设备挂载关系' },
  { name: 'ps', group: '系统与资源', description: '查看进程快照' },
  { name: 'top', group: '系统与资源', description: '查看非交互式资源排行 (top -bn1)' },
  { name: 'ss', group: '网络与端口', description: '查看监听端口与 Socket 连接' },
  { name: 'ip', group: '网络与端口', description: '只读查看网卡地址与路由表' },
  { name: 'dig', group: '网络与端口', description: 'DNS 解析查询' },
  { name: 'nslookup', group: '网络与端口', description: '域名解析排查' },
  { name: 'curl', group: '网络与端口', description: 'HTTP 头部与健康探活（仅限只读参数）' },
  { name: 'cat', group: '文件与日志', description: '读取可读白名单目录内的文本文件' },
  { name: 'head', group: '文件与日志', description: '查看文件前若干行' },
  { name: 'tail', group: '文件与日志', description: '查看日志末尾行' },
  { name: 'grep', group: '文件与日志', description: '在可读白名单目录内检索关键字' },
  { name: 'find', group: '文件与日志', description: '在可读白名单目录内查找文件' },
  { name: 'ls', group: '文件与日志', description: '列出目录内容' },
  { name: 'du', group: '文件与日志', description: '统计目录空间占用' },
  { name: 'docker', group: '容器与服务', description: 'docker ps/logs/inspect/stats 等只读子命令' },
  { name: 'systemctl', group: '容器与服务', description: 'systemctl status/is-active/list-units 只读检查' },
  { name: 'journalctl', group: '容器与服务', description: '只读查询 systemd 日志' },
  { name: 'nginx', group: '容器与服务', description: 'nginx -t / -V / -T 配置校验' },
]

const DEMO_BUILTIN_READONLY_ROOTS: ReadonlyArray<string> = [
  '/var/log',
  '/opt',
  '/www',
  '/srv',
  '/etc/nginx',
  '/etc/systemd/system',
]

const DEMO_REDLINE_SECRET_PATHS: ReadonlyArray<string> = [
  '/etc/shadow',
  '/etc/gshadow',
  '/root/.ssh',
  '/etc/ohp',
  '/proc/*/environ',
  '*.pem',
  '*.key',
  '.env',
]

const DEMO_REDLINE_DANGEROUS_COMMANDS: ReadonlyArray<string> = [
  'rm',
  'mkfs',
  'dd',
  'shutdown',
  'reboot',
  'poweroff',
  'halt',
  'chmod',
  'chown',
  'passwd',
  'useradd',
  'usermod',
  'sh',
  'bash',
  'dash',
  'zsh',
  'python',
  'python3',
  'perl',
  'ruby',
  'node',
  'nc',
  'ncat',
  'socat',
  'iptables',
  'ufw',
]

const DEMO_SHELL_META_RE = /[;&`><\r\n]|\$\(/
const DEMO_FILE_READ_BINS = new Set(['cat', 'head', 'tail', 'grep', 'find', 'ls', 'du'])

function createInitialDemoCommandRules(ts: string): ClaudeCommandRuleDTO[] {
  return [
    {
      id: 'rule-demo-pm2',
      ruleType: 'custom_allow_cmd',
      pattern: 'pm2 list',
      action: 'allow_auto',
      enabled: true,
      note: '查看 Node 业务进程状态',
      createdAt: ts,
      updatedAt: ts,
    },
    {
      id: 'rule-demo-nginx-reload',
      ruleType: 'custom_allow_cmd',
      pattern: 'nginx -s reload',
      action: 'require_confirm',
      enabled: true,
      note: '重载 Nginx 配置前弹出确认框',
      createdAt: ts,
      updatedAt: ts,
    },
    {
      id: 'rule-demo-root-programs',
      ruleType: 'readonly_root',
      pattern: '/programs',
      action: 'allow_auto',
      enabled: true,
      note: '允许只读巡检业务部署目录',
      createdAt: ts,
      updatedAt: ts,
    },
  ]
}

function isDemoSecretPath(raw: string): boolean {
  const lower = raw.toLowerCase()
  return (
    lower.includes('/etc/shadow') ||
    lower.includes('/etc/gshadow') ||
    lower.includes('/root/.ssh') ||
    lower.includes('/.ssh/id_') ||
    lower.includes('/etc/ohp') ||
    lower.includes('/environ') ||
    lower.endsWith('.pem') ||
    lower.endsWith('.key') ||
    /(?:^|\/)\.env(?:\.|$|\s)/.test(lower)
  )
}

function buildDemoPermissionsOverview(st: DemoState): ClaudePermissionsOverviewDTO {
  const domains: ClaudeToolDomainGroup[] = []
  let totalTools = 0
  let autoTools = 0
  let confirmTools = 0
  let deniedTools = 0

  for (const domain of DEMO_CLAUDE_TOOL_DOMAINS) {
    const tools: ClaudeToolPermissionItem[] = domain.tools.map((spec) => {
      const override = st.claudeToolPolicyOverrides[spec.name]
      const effectiveMode: ClaudeToolPolicyMode =
        override && spec.allowedModes.includes(override) ? override : spec.defaultMode
      totalTools += 1
      if (effectiveMode === 'auto') autoTools += 1
      else if (effectiveMode === 'confirm') confirmTools += 1
      else deniedTools += 1
      return {
        ...spec,
        allowedModes: [...spec.allowedModes],
        effectiveMode,
        overridden: effectiveMode !== spec.defaultMode,
      }
    })
    domains.push({
      id: domain.id,
      label: domain.label,
      description: domain.description,
      tools,
    })
  }

  const builtinOverrideMap = new Map<string, ClaudeCommandRuleDTO>()
  const rootOverrideMap = new Map<string, ClaudeCommandRuleDTO>()
  const customCommandRules: ClaudeCommandRuleDTO[] = []
  const customDenyRules: ClaudeCommandRuleDTO[] = []

  for (const rule of st.claudeCommandRules) {
    if (rule.ruleType === 'builtin_cmd_override') {
      builtinOverrideMap.set(rule.pattern, rule)
    } else if (rule.ruleType === 'readonly_root') {
      rootOverrideMap.set(rule.pattern, rule)
    } else if (rule.ruleType === 'custom_allow_cmd') {
      customCommandRules.push({ ...rule })
    } else if (rule.ruleType === 'custom_deny') {
      customDenyRules.push({ ...rule })
    }
  }

  const builtinCommands: ClaudeBuiltinCommandItem[] = DEMO_BUILTIN_COMMANDS.map((cmd) => {
    const ov = builtinOverrideMap.get(cmd.name)
    const enabled = ov ? ov.enabled && ov.action !== 'deny' : true
    return {
      ...cmd,
      enabled,
      overridden: !enabled,
    }
  })

  const readonlyRoots: ClaudeReadonlyRootItem[] = []
  const seenRoots = new Set<string>()
  for (const path of DEMO_BUILTIN_READONLY_ROOTS) {
    seenRoots.add(path)
    const ov = rootOverrideMap.get(path)
    readonlyRoots.push({
      path,
      builtin: true,
      enabled: ov ? ov.enabled && ov.action !== 'deny' : true,
      id: ov?.id,
    })
  }
  for (const [path, rule] of rootOverrideMap.entries()) {
    if (seenRoots.has(path)) continue
    readonlyRoots.push({
      path,
      builtin: false,
      enabled: rule.enabled,
      id: rule.id,
    })
  }

  return {
    domains,
    builtinCommands,
    customCommandRules,
    readonlyRoots,
    customDenyRules,
    redlines: {
      secretPaths: [...DEMO_REDLINE_SECRET_PATHS],
      dangerousCommands: [...DEMO_REDLINE_DANGEROUS_COMMANDS],
    },
    summary: {
      totalTools,
      autoTools,
      confirmTools,
      deniedTools,
      customAllowCount: customCommandRules.filter((r) => r.enabled).length,
      customRootCount: readonlyRoots.filter((r) => !r.builtin && r.enabled).length,
      customDenyCount: customDenyRules.filter((r) => r.enabled).length,
    },
  }
}

function matchCommandPrefix(command: string, pattern: string): boolean {
  const normCmd = command.trim().replace(/\s+/g, ' ')
  const normPat = pattern.trim().replace(/\s+/g, ' ')
  if (!normPat) return false
  return normCmd === normPat || normCmd.startsWith(`${normPat} `)
}

function evaluateDemoCommandRule(st: DemoState, rawCommand: string): ClaudeCommandRuleTestResult {
  const command = rawCommand.trim()
  if (!command) {
    return {
      command: '',
      decision: 'blocked',
      matchedSource: 'unmatched',
      matchedRule: '',
      reason: '命令不能为空。',
    }
  }

  // 1. L0 Redlines: shell injection metacharacters
  if (DEMO_SHELL_META_RE.test(command)) {
    return {
      command,
      decision: 'blocked',
      matchedSource: 'redline',
      matchedRule: 'shell_metachar',
      reason: '命中 L0 安全红线：禁止包含重定向、命令拼接符（; && || > <）或子命令替换。',
    }
  }

  // 2. L0 Redlines: secret paths
  const tokens = command.split(/\s+/).filter(Boolean)
  const firstBin = tokens[0] ?? ''
  for (const tok of tokens) {
    if (isDemoSecretPath(tok)) {
      return {
        command,
        decision: 'blocked',
        matchedSource: 'redline',
        matchedRule: tok,
        reason: `命中 L0 敏感路径红线：禁止 AI 读取敏感凭据或私钥路径「${tok}」。`,
      }
    }
  }

  // 3. L0 Redlines: dangerous commands
  if (DEMO_REDLINE_DANGEROUS_COMMANDS.includes(firstBin)) {
    return {
      command,
      decision: 'blocked',
      matchedSource: 'redline',
      matchedRule: firstBin,
      reason: `命中 L0 高危命令红线：「${firstBin}」永久禁止通过只读/自动白名单放行。`,
    }
  }

  const overview = buildDemoPermissionsOverview(st)

  // 4. Custom deny rules
  for (const rule of overview.customDenyRules) {
    if (rule.enabled && matchCommandPrefix(command, rule.pattern)) {
      return {
        command,
        decision: 'blocked',
        matchedSource: 'custom_deny',
        matchedRule: rule.pattern,
        reason: rule.note
          ? `命中自定义黑名单「${rule.pattern}」：${rule.note}`
          : `命中自定义黑名单「${rule.pattern}」，已强制拦截。`,
      }
    }
  }

  // 5. Custom allow rules (checked alongside built-ins; custom explicit prefixes match first when specific)
  for (const rule of overview.customCommandRules) {
    if (rule.enabled && matchCommandPrefix(command, rule.pattern)) {
      if (rule.action === 'allow_auto') {
        return {
          command,
          decision: 'allow_auto',
          matchedSource: 'custom_allow',
          matchedRule: rule.pattern,
          reason: rule.note
            ? `命中自定义白名单「${rule.pattern}」（${rule.note}），允许免审批自动执行。`
            : `命中自定义白名单「${rule.pattern}」，允许免审批自动执行。`,
        }
      }
      return {
        command,
        decision: 'require_confirm',
        matchedSource: 'custom_allow',
        matchedRule: rule.pattern,
        reason: rule.note
          ? `命中自定义白名单「${rule.pattern}」（${rule.note}），执行前需由人工弹窗审批。`
          : `命中自定义白名单「${rule.pattern}」，执行前需由人工弹窗审批。`,
      }
    }
  }

  // 6. Built-in read-only commands + readable roots
  const builtinCmd = overview.builtinCommands.find((c) => c.name === firstBin)
  if (builtinCmd) {
    if (!builtinCmd.enabled) {
      return {
        command,
        decision: 'blocked',
        matchedSource: 'unmatched',
        matchedRule: builtinCmd.name,
        reason: `内置只读命令「${builtinCmd.name}」已被管理员手动停用。`,
      }
    }
    if (DEMO_FILE_READ_BINS.has(firstBin)) {
      const enabledRoots = overview.readonlyRoots.filter((r) => r.enabled).map((r) => r.path)
      const pathArgs = tokens.slice(1).filter((t) => t.startsWith('/'))
      for (const p of pathArgs) {
        const ok = enabledRoots.some((root) => p === root || p.startsWith(`${root}/`))
        if (!ok) {
          return {
            command,
            decision: 'blocked',
            matchedSource: 'unmatched',
            matchedRule: p,
            reason: `路径「${p}」不在已启用的可读目录白名单中，请先在「可读目录白名单」中添加该目录。`,
          }
        }
      }
    }
    return {
      command,
      decision: 'allow_auto',
      matchedSource: 'builtin_allow',
      matchedRule: builtinCmd.name,
      reason: `命中内置只读白名单「${builtinCmd.name}」（${builtinCmd.description}），允许自动巡检。`,
    }
  }

  return {
    command,
    decision: 'blocked',
    matchedSource: 'unmatched',
    matchedRule: '',
    reason: `命令「${firstBin}」未命中任何内置或自定义放行规则，需添加自定义命令白名单或开启主机临时调试。`,
  }
}

function createInitialDemoState(): DemoState {
  const tsNow = nowIso()
  const tsRecent = nowIso(-180)
  const tsOld = nowIso(-1640)

  const hosts: ServerNode[] = [
    {
      id: 'host-hk-edge-01',
      name: 'hk-edge-01',
      hostname: 'hk-edge-01.ops-demo.dev',
      region: '中国香港 · HKG',
      provider: 'Demo Cloud Edge',
      os: 'Ubuntu 24.04 LTS (aarch64)',
      kernel: '6.8.0-49-generic',
      ip: '203.0.113.10',
      role: '边缘网关 / 反代 / 宝塔演示',
      probeStatus: 'online',
      lastSampleAt: nowIso(-4),
      lastSampleChangedAt: nowIso(-4),
      isRepeatedSample: false,
      sampleAgeSec: 4,
      probeVersion: 'ohp-probe 0.3.3',
      credentialId: 'cred-hk-edge-01-ed25519',
      hostedProjectIds: ['proj-ops-demo', 'proj-media-pipe'],
      metrics: {
        cpuPct: 24.6,
        memUsedGb: 3.4,
        memTotalGb: 8,
        load1: 0.42,
        diskMaxPct: 48.2,
        netRxMbps: 34.8,
        netTxMbps: 52.1,
        uptimeDays: 63,
      },
      anomalies: [],
    },
    {
      id: 'host-sg-app-01',
      name: 'sg-app-01',
      hostname: 'sg-app-01.ops-demo.dev',
      region: '新加坡 · SIN',
      provider: 'Demo Cloud Compute',
      os: 'Debian 12 (x86_64)',
      kernel: '6.1.0-28-amd64',
      ip: '198.51.100.24',
      role: '核心应用 / 异步计费工作节点',
      probeStatus: 'online',
      lastSampleAt: nowIso(-6),
      lastSampleChangedAt: nowIso(-6),
      isRepeatedSample: false,
      sampleAgeSec: 6,
      probeVersion: 'ohp-probe 0.3.2',
      credentialId: 'cred-sg-app-01-ed25519',
      hostedProjectIds: ['proj-ops-demo', 'proj-media-pipe'],
      metrics: {
        cpuPct: 54.2,
        memUsedGb: 10.4,
        memTotalGb: 16,
        load1: 1.86,
        diskMaxPct: 88.4,
        netRxMbps: 22.4,
        netTxMbps: 19.7,
        uptimeDays: 41,
      },
      anomalies: [
        {
          id: 'anom-sg-disk-data',
          severity: 'warning',
          title: '/data 磁盘使用率 88.4%',
          brief: '数据盘 /dev/vdb1 仅剩 23.2 GB 可用空间，归档日志与临时导出持续增长。',
          pluginId: 'monitoring',
          targetTab: 'monitoring',
          targetObjectId: 'disk-sg-data',
          targetLabel: '/data',
          detectedAt: nowIso(-2100),
          acknowledged: false,
        },
        {
          id: 'anom-sg-billing-exited',
          severity: 'critical',
          title: '容器 billing-worker 已退出 (Exit 137)',
          brief: '容器因内存不足（OOMKilled，Exit 137）退出。',
          pluginId: 'docker',
          targetTab: 'docker',
          targetObjectId: 'ctr-sg-billing-worker',
          targetLabel: 'billing-worker',
          detectedAt: nowIso(-840),
          acknowledged: false,
        },
      ],
    },
    {
      id: 'host-tokyo-db-01',
      name: 'tokyo-db-01',
      hostname: 'tokyo-db-01.ops-demo.dev',
      region: '日本东京 · NRT',
      provider: 'Demo BareMetal',
      os: 'Ubuntu 22.04 LTS (x86_64)',
      kernel: '5.15.0-130-generic',
      ip: '192.0.2.88',
      role: '主数据库 / WAL 归档节点',
      probeStatus: 'disconnected',
      lastSampleAt: tsOld,
      lastSampleChangedAt: tsOld,
      isRepeatedSample: true,
      sampleAgeSec: 1640,
      probeVersion: 'ohp-probe 0.3.3',
      credentialId: 'cred-tokyo-db-01-ed25519',
      hostedProjectIds: ['proj-ops-demo'],
      metrics: {
        cpuPct: 38.9,
        memUsedGb: 12.1,
        memTotalGb: 16,
        load1: 1.44,
        diskMaxPct: 71.5,
        netRxMbps: 11.2,
        netTxMbps: 8.6,
        uptimeDays: 118,
      },
      anomalies: [
        {
          id: 'anom-tyo-pg-wal',
          severity: 'warning',
          title: 'postgresql@16 复制槽延迟告警（断联前）',
          brief: '探针断联前检测到 WAL 复制延迟超过 120s；当前主机已断联，暂不支持写操作。',
          pluginId: 'systemd',
          targetTab: 'systemd',
          targetObjectId: 'unit-tyo-pg',
          targetLabel: 'postgresql@16.service',
          detectedAt: nowIso(-2400),
          acknowledged: false,
          persistedBeforeDisconnect: true,
        },
      ],
      probeNote: '探针已断联 27 分钟，当前展示断联前最后一次快照，写操作已暂停。',
    },
  ]

  const hostDetails: Record<string, ApiHostDetailBundle> = {
    'host-hk-edge-01': {
      hostId: 'host-hk-edge-01',
      sampleHistory: buildSampleHistory(24.6, 42.5, 34.8, 52.1),
      disks: [
        {
          id: 'disk-hk-root',
          mountPoint: '/',
          device: '/dev/vda1',
          fsType: 'ext4',
          usedGb: 38.6,
          totalGb: 80,
          usedPct: 48.2,
          inodePct: 19.4,
          isDeduplicatedRealMount: true,
        },
        {
          id: 'disk-hk-docker',
          mountPoint: '/var/lib/docker',
          device: '/dev/vdb1',
          fsType: 'ext4',
          usedGb: 49.2,
          totalGb: 120,
          usedPct: 41.0,
          inodePct: 14.2,
          isDeduplicatedRealMount: true,
        },
      ],
      dockerContainers: [
        {
          id: 'ctr-hk-edge-nginx',
          name: 'edge-nginx',
          image: 'nginx:1.27-alpine',
          composeProject: 'ops-edge',
          composeService: 'edge-nginx',
          composeWorkdir: '/opt/ops-edge',
          state: 'running',
          health: 'healthy',
          ports: ['0.0.0.0:80->80/tcp', '0.0.0.0:443->443/tcp'],
          cpuPct: 3.2,
          memMb: 64,
          restarts: 0,
          startedAt: nowIso(-86400 * 18),
          recentLogs: [
            '2026/12/03 10:12:04 [notice] 1#1: start worker processes',
            '203.0.113.42 - "GET /api/v1/health HTTP/2.0" 200 68 "ops-demo.dev" 2ms',
            '198.51.100.9 - "GET / HTTP/2.0" 200 4120 "ops-demo.dev" 4ms',
          ],
          linkedServiceId: 'svc-edge-gateway',
        },
        {
          id: 'ctr-hk-demo-api',
          name: 'ohp-demo-api',
          image: 'ghcr.io/ops-demo/core-api:v2.4.1',
          composeProject: 'ops-edge',
          composeService: 'core-api',
          composeWorkdir: '/opt/ops-edge',
          state: 'running',
          health: 'healthy',
          ports: ['127.0.0.1:8080->8080/tcp'],
          cpuPct: 11.4,
          memMb: 428,
          restarts: 0,
          startedAt: nowIso(-86400 * 12),
          recentLogs: [
            'level=info msg="core-api listening" addr=127.0.0.1:8080 version=v2.4.1',
            'level=info msg="health check ok" db=ok redis=ok latency_ms=3',
          ],
          linkedServiceId: 'svc-core-api',
        },
        {
          id: 'ctr-hk-redis-cache',
          name: 'redis-cache',
          image: 'redis:7.4-alpine',
          composeProject: 'ops-edge',
          composeService: 'redis-cache',
          composeWorkdir: '/opt/ops-edge',
          state: 'running',
          health: 'healthy',
          ports: ['127.0.0.1:6379->6379/tcp'],
          cpuPct: 1.8,
          memMb: 196,
          restarts: 0,
          startedAt: nowIso(-86400 * 30),
          recentLogs: [
            '1:M 03 Dec 2026 09:00:00.120 * Background saving terminated with success',
            '1:M 03 Dec 2026 10:00:00.112 * 100 changes in 300 seconds. Saving...',
          ],
          linkedServiceId: 'svc-core-api',
        },
      ],
      systemdUnits: [
        {
          id: 'unit-hk-nginx',
          name: 'nginx.service',
          description: 'A high performance web server and a reverse proxy server',
          activeState: 'active',
          subState: 'running',
          enabled: true,
          pid: 1124,
          memoryMb: 58.4,
          since: nowIso(-86400 * 42),
          recentLogs: [
            'Dec 03 08:15:10 hk-edge-01 systemd[1]: Reloaded nginx.service.',
            'Dec 03 08:15:10 hk-edge-01 nginx[1124]: configuration file /etc/nginx/nginx.conf test is successful',
          ],
          linkedServiceId: 'svc-edge-gateway',
        },
        {
          id: 'unit-hk-docker',
          name: 'docker.service',
          description: 'Docker Application Container Engine',
          activeState: 'active',
          subState: 'running',
          enabled: true,
          pid: 942,
          memoryMb: 142.0,
          since: nowIso(-86400 * 63),
          recentLogs: ['Dec 03 06:00:01 hk-edge-01 dockerd[942]: container health checks all passing'],
        },
        {
          id: 'unit-hk-probe',
          name: 'ohp-probe.service',
          description: 'One-Host Pilot Read-Only Telemetry Probe',
          activeState: 'active',
          subState: 'running',
          enabled: true,
          pid: 1480,
          memoryMb: 18.2,
          since: nowIso(-86400 * 19),
          recentLogs: ['Dec 03 10:15:00 hk-edge-01 ohp-probe[1480]: snapshot pushed ok (200, 14ms)'],
        },
      ],
      nginxSites: [
        {
          id: 'nginx-hk-web',
          name: 'ops-demo.dev',
          serverNames: ['ops-demo.dev', 'www.ops-demo.dev'],
          listenPorts: [80, 443],
          rootOrUpstream: 'http://127.0.0.1:3000',
          status: 'ok',
          configPath: '/etc/nginx/sites-enabled/ops-demo.dev.conf',
          tlsCertDomain: 'ops-demo.dev',
          tlsDaysLeft: 88,
          sslCertificatePath: '/etc/letsencrypt/live/ops-demo.dev/fullchain.pem',
          sslCertificateKeyPath: '/etc/letsencrypt/live/ops-demo.dev/privkey.pem',
          httpCheckCode: 200,
          linkedServiceId: 'svc-edge-gateway',
          linkedEndpointIds: ['ep-ops-web'],
          configExcerpt: `server {
  listen 443 ssl http2;
  server_name ops-demo.dev www.ops-demo.dev;
  ssl_certificate /etc/letsencrypt/live/ops-demo.dev/fullchain.pem;
  ssl_certificate_key /etc/letsencrypt/live/ops-demo.dev/privkey.pem;
  location / {
    proxy_pass http://127.0.0.1:3000;
    proxy_set_header Host $host;
  }
}`,
        },
        {
          id: 'nginx-hk-api',
          name: 'api.ops-demo.dev',
          serverNames: ['api.ops-demo.dev'],
          listenPorts: [443],
          rootOrUpstream: 'http://127.0.0.1:8080',
          status: 'ok',
          configPath: '/etc/nginx/sites-enabled/api.ops-demo.dev.conf',
          tlsCertDomain: 'api.ops-demo.dev',
          tlsDaysLeft: 88,
          sslCertificatePath: '/etc/letsencrypt/live/api.ops-demo.dev/fullchain.pem',
          sslCertificateKeyPath: '/etc/letsencrypt/live/api.ops-demo.dev/privkey.pem',
          httpCheckCode: 200,
          linkedServiceId: 'svc-core-api',
          linkedEndpointIds: ['ep-ops-api'],
          configExcerpt: `server {
  listen 443 ssl http2;
  server_name api.ops-demo.dev;
  ssl_certificate /etc/letsencrypt/live/api.ops-demo.dev/fullchain.pem;
  ssl_certificate_key /etc/letsencrypt/live/api.ops-demo.dev/privkey.pem;
  location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_read_timeout 60s;
  }
}`,
        },
      ],
      listeningPorts: [
        {
          id: 'port-hk-22',
          proto: 'tcp',
          bindAddr: '0.0.0.0',
          port: 22,
          processName: 'sshd',
          pid: 712,
          user: 'root',
          systemdUnit: 'ssh.service',
          exposure: 'public',
          firewallAction: 'limit',
        },
        {
          id: 'port-hk-80',
          proto: 'tcp',
          bindAddr: '0.0.0.0',
          port: 80,
          processName: 'nginx',
          pid: 1124,
          user: 'www-data',
          containerName: 'edge-nginx',
          systemdUnit: 'nginx.service',
          exposure: 'public',
          firewallAction: 'allow',
        },
        {
          id: 'port-hk-443',
          proto: 'tcp',
          bindAddr: '0.0.0.0',
          port: 443,
          processName: 'nginx',
          pid: 1124,
          user: 'www-data',
          containerName: 'edge-nginx',
          systemdUnit: 'nginx.service',
          exposure: 'public',
          firewallAction: 'allow',
        },
        {
          id: 'port-hk-8080',
          proto: 'tcp',
          bindAddr: '127.0.0.1',
          port: 8080,
          processName: 'ohp-demo-api',
          pid: 2310,
          user: 'app',
          containerName: 'ohp-demo-api',
          exposure: 'loopback',
          firewallAction: 'deny',
        },
        {
          id: 'port-hk-6379',
          proto: 'tcp',
          bindAddr: '127.0.0.1',
          port: 6379,
          processName: 'redis-server',
          pid: 2490,
          user: 'redis',
          containerName: 'redis-cache',
          exposure: 'loopback',
          firewallAction: 'deny',
        },
      ],
      firewallRules: [
        {
          id: 'fw-hk-1',
          engine: 'ufw',
          direction: 'in',
          portProto: '22/tcp',
          source: 'Anywhere',
          action: 'limit',
          comment: 'SSH 速率限制',
          enabled: true,
        },
        {
          id: 'fw-hk-2',
          engine: 'ufw',
          direction: 'in',
          portProto: '80/tcp',
          source: 'Anywhere',
          action: 'allow',
          comment: 'HTTP ACME / 重定向',
          enabled: true,
        },
        {
          id: 'fw-hk-3',
          engine: 'ufw',
          direction: 'in',
          portProto: '443/tcp',
          source: 'Anywhere',
          action: 'allow',
          comment: 'HTTPS 边缘网关入口',
          enabled: true,
        },
        {
          id: 'fw-hk-4',
          engine: 'ufw',
          direction: 'in',
          portProto: '8080/tcp',
          source: 'Anywhere',
          action: 'deny',
          comment: '禁止外部直连后端 API',
          enabled: true,
        },
      ],
      sshKeys: [
        {
          id: 'sshk-hk-1',
          label: 'ohp-demo-master',
          fingerprint: 'SHA256:DemoMasterKey01ExampleFingerprintAAAA1111',
          keyType: 'ssh-ed25519',
          owner: 'root',
          addedAt: nowIso(-86400 * 60),
          lastUsedAt: nowIso(-120),
          status: 'active',
        },
        {
          id: 'sshk-hk-2',
          label: 'ops-workstation-demo',
          fingerprint: 'SHA256:DemoWorkstation02ExampleFingerprintBBBB2222',
          keyType: 'ssh-ed25519',
          owner: 'root',
          addedAt: nowIso(-86400 * 24),
          lastUsedAt: nowIso(-7200),
          status: 'active',
        },
      ],
      sshPolicy: {
        port: 22,
        permitRootLogin: 'prohibit-password',
        passwordAuth: false,
        pubkeyAuth: true,
        maxAuthTries: 4,
        fail2banEnabled: true,
        bannedCount: 14,
      },
      processes: [
        {
          pid: 712,
          ppid: 1,
          user: 'root',
          name: 'sshd',
          state: 'S',
          cpuPct: 0.1,
          memPct: 0.2,
          rssMb: 14.2,
          vszMb: 120.4,
          threads: 1,
          elapsedSec: 86400 * 63,
          commandLine: 'sshd: /usr/sbin/sshd -D',
          listeningPorts: ['0.0.0.0:22'],
          systemdUnit: 'ssh.service',
          protected: true,
          protectedReason: 'SSH 核心守护进程，禁止终止以防失联',
        },
        {
          pid: 1124,
          ppid: 1,
          user: 'www-data',
          name: 'nginx',
          state: 'S',
          cpuPct: 3.2,
          memPct: 0.8,
          rssMb: 64.0,
          vszMb: 210.5,
          threads: 4,
          elapsedSec: 86400 * 42,
          commandLine: 'nginx: master process /usr/sbin/nginx -g daemon on;',
          listeningPorts: ['0.0.0.0:80', '0.0.0.0:443'],
          systemdUnit: 'nginx.service',
          containerName: 'edge-nginx',
        },
        {
          pid: 1480,
          ppid: 1,
          user: 'ohp-probe',
          name: 'ohp-probe',
          state: 'S',
          cpuPct: 0.4,
          memPct: 0.2,
          rssMb: 18.2,
          vszMb: 112.0,
          threads: 5,
          elapsedSec: 86400 * 19,
          commandLine: '/usr/local/bin/ohp-probe run --interval 10s',
          listeningPorts: [],
          systemdUnit: 'ohp-probe.service',
          protected: true,
          protectedReason: 'OH Pilot 探针进程，请在 systemd 页签操作',
        },
        {
          pid: 2310,
          ppid: 942,
          user: 'app',
          name: 'ohp-demo-api',
          state: 'S',
          cpuPct: 11.4,
          memPct: 5.3,
          rssMb: 428.0,
          vszMb: 980.0,
          threads: 12,
          elapsedSec: 86400 * 12,
          commandLine: '/app/core-api --listen 127.0.0.1:8080',
          listeningPorts: ['127.0.0.1:8080'],
          containerName: 'ohp-demo-api',
        },
        {
          pid: 4210,
          ppid: 1,
          user: 'ops',
          name: 'node',
          state: 'S',
          cpuPct: 1.9,
          memPct: 1.5,
          rssMb: 124.6,
          vszMb: 640.0,
          threads: 7,
          elapsedSec: 86400 * 5,
          commandLine: 'node /srv/scripts/edge-cron.mjs --interval 60s',
          listeningPorts: [],
        },
      ],
      collectorStatus: {
        monitoring: { status: 'ok' },
        docker: { status: 'ok' },
        systemd: { status: 'ok' },
        nginx: { status: 'ok' },
        network: { status: 'ok' },
      },
    },
    'host-sg-app-01': {
      hostId: 'host-sg-app-01',
      sampleHistory: buildSampleHistory(54.2, 65.0, 22.4, 19.7),
      disks: [
        {
          id: 'disk-sg-root',
          mountPoint: '/',
          device: '/dev/vda1',
          fsType: 'ext4',
          usedGb: 25.3,
          totalGb: 60,
          usedPct: 42.1,
          inodePct: 16.8,
          isDeduplicatedRealMount: true,
        },
        {
          id: 'disk-sg-data',
          mountPoint: '/data',
          device: '/dev/vdb1',
          fsType: 'ext4',
          usedGb: 176.8,
          totalGb: 200,
          usedPct: 88.4,
          inodePct: 54.2,
          isDeduplicatedRealMount: true,
          note: '业务归档日志与临时导出目录占比偏高，建议清理 30 天前历史归档',
        },
      ],
      dockerContainers: [
        {
          id: 'ctr-sg-core-api',
          name: 'core-api-sg',
          image: 'ghcr.io/ops-demo/core-api:v2.4.1',
          composeProject: 'ops-app',
          composeService: 'core-api',
          composeWorkdir: '/opt/ops-app',
          state: 'running',
          health: 'healthy',
          ports: ['127.0.0.1:8080->8080/tcp'],
          cpuPct: 28.4,
          memMb: 712,
          restarts: 0,
          startedAt: nowIso(-86400 * 9),
          recentLogs: [
            'level=info msg="core-api-sg ready" region=sin workers=8',
            'level=info msg="upstream latency nominal" p95_ms=21',
          ],
          linkedServiceId: 'svc-core-api',
        },
        {
          id: 'ctr-sg-billing-worker',
          name: 'billing-worker',
          image: 'ghcr.io/ops-demo/billing-worker:v1.9.3',
          composeProject: 'ops-app',
          composeService: 'billing-worker',
          composeWorkdir: '/opt/ops-app',
          state: 'exited',
          health: 'unhealthy',
          ports: [],
          cpuPct: 0,
          memMb: 0,
          restarts: 4,
          startedAt: nowIso(-3600 * 6),
          recentLogs: [
            '2026-12-03T09:58:12Z WARN batch=invoice-2026-12 mem_rss_mb=498 limit_mb=512',
            '2026-12-03T09:58:19Z ERROR fatal runtime: out of memory (OOMKilled, exit code 137)',
          ],
          linkedServiceId: 'svc-billing-worker',
        },
      ],
      systemdUnits: [
        {
          id: 'unit-sg-watchdog',
          name: 'core-api-watchdog.service',
          description: 'Core API Local Health Watchdog',
          activeState: 'active',
          subState: 'running',
          enabled: true,
          pid: 1840,
          memoryMb: 42.1,
          since: nowIso(-86400 * 14),
          recentLogs: [
            'Dec 03 10:14:00 sg-app-01 watchdog[1840]: core-api-sg 200 OK (11ms)',
            'Dec 03 10:14:30 sg-app-01 watchdog[1840]: billing-worker heartbeat missed (>10m)',
          ],
          linkedServiceId: 'svc-core-api',
        },
        {
          id: 'unit-sg-docker',
          name: 'docker.service',
          description: 'Docker Application Container Engine',
          activeState: 'active',
          subState: 'running',
          enabled: true,
          pid: 880,
          memoryMb: 168.4,
          since: nowIso(-86400 * 41),
          recentLogs: ['Dec 03 09:58:20 sg-app-01 dockerd[880]: container billing-worker died (exit 137)'],
        },
        {
          id: 'unit-sg-probe',
          name: 'ohp-probe.service',
          description: 'One-Host Pilot Read-Only Telemetry Probe',
          activeState: 'active',
          subState: 'running',
          enabled: true,
          pid: 1320,
          memoryMb: 17.5,
          since: nowIso(-86400 * 19),
          recentLogs: ['Dec 03 10:15:02 sg-app-01 ohp-probe[1320]: snapshot pushed ok (200, 19ms)'],
        },
      ],
      nginxSites: [
        {
          id: 'nginx-sg-media',
          name: 'media.ops-demo.dev',
          serverNames: ['media.ops-demo.dev'],
          listenPorts: [443],
          rootOrUpstream: 'http://127.0.0.1:8080',
          status: 'ok',
          configPath: '/etc/nginx/sites-enabled/media.ops-demo.dev.conf',
          tlsCertDomain: 'media.ops-demo.dev',
          tlsDaysLeft: 9,
          sslCertificatePath: '/etc/nginx/ssl/media.ops-demo.dev/fullchain.pem',
          sslCertificateKeyPath: '/etc/nginx/ssl/media.ops-demo.dev/privkey.pem',
          httpCheckCode: 200,
          linkedServiceId: 'svc-core-api',
          linkedEndpointIds: ['ep-ops-media'],
          configExcerpt: `server {
  listen 443 ssl http2;
  server_name media.ops-demo.dev;
  ssl_certificate /etc/nginx/ssl/media.ops-demo.dev/fullchain.pem;
  ssl_certificate_key /etc/nginx/ssl/media.ops-demo.dev/privkey.pem;
  client_max_body_size 50m;
  location / {
    proxy_pass http://127.0.0.1:8080;
  }
}`,
        },
      ],
      listeningPorts: [
        {
          id: 'port-sg-22',
          proto: 'tcp',
          bindAddr: '0.0.0.0',
          port: 22,
          processName: 'sshd',
          pid: 650,
          user: 'root',
          systemdUnit: 'ssh.service',
          exposure: 'public',
          firewallAction: 'limit',
        },
        {
          id: 'port-sg-443',
          proto: 'tcp',
          bindAddr: '0.0.0.0',
          port: 443,
          processName: 'nginx',
          pid: 1210,
          user: 'www-data',
          systemdUnit: 'nginx.service',
          exposure: 'public',
          firewallAction: 'allow',
        },
        {
          id: 'port-sg-8080',
          proto: 'tcp',
          bindAddr: '127.0.0.1',
          port: 8080,
          processName: 'core-api-sg',
          pid: 3102,
          user: 'app',
          containerName: 'core-api-sg',
          exposure: 'loopback',
          firewallAction: 'deny',
        },
      ],
      firewallRules: [
        {
          id: 'fw-sg-1',
          engine: 'ufw',
          direction: 'in',
          portProto: '22/tcp',
          source: 'Anywhere',
          action: 'limit',
          comment: 'SSH 速率限制',
          enabled: true,
        },
        {
          id: 'fw-sg-2',
          engine: 'ufw',
          direction: 'in',
          portProto: '443/tcp',
          source: 'Anywhere',
          action: 'allow',
          comment: 'HTTPS 应用入口',
          enabled: true,
        },
      ],
      sshKeys: [
        {
          id: 'sshk-sg-1',
          label: 'ohp-demo-master',
          fingerprint: 'SHA256:DemoMasterKey01ExampleFingerprintAAAA1111',
          keyType: 'ssh-ed25519',
          owner: 'root',
          addedAt: nowIso(-86400 * 41),
          lastUsedAt: nowIso(-300),
          status: 'active',
        },
      ],
      sshPolicy: {
        port: 22,
        permitRootLogin: 'prohibit-password',
        passwordAuth: false,
        pubkeyAuth: true,
        maxAuthTries: 3,
        fail2banEnabled: true,
        bannedCount: 6,
      },
      processes: [
        {
          pid: 650,
          ppid: 1,
          user: 'root',
          name: 'sshd',
          state: 'S',
          cpuPct: 0.1,
          memPct: 0.1,
          rssMb: 12.8,
          vszMb: 118.0,
          threads: 1,
          elapsedSec: 86400 * 41,
          commandLine: 'sshd: /usr/sbin/sshd -D',
          listeningPorts: ['0.0.0.0:22'],
          systemdUnit: 'ssh.service',
          protected: true,
          protectedReason: 'SSH 核心守护进程，禁止终止以防失联',
        },
        {
          pid: 1320,
          ppid: 1,
          user: 'ohp-probe',
          name: 'ohp-probe',
          state: 'S',
          cpuPct: 0.3,
          memPct: 0.1,
          rssMb: 17.5,
          vszMb: 108.0,
          threads: 5,
          elapsedSec: 86400 * 19,
          commandLine: '/usr/local/bin/ohp-probe run --interval 10s',
          listeningPorts: [],
          systemdUnit: 'ohp-probe.service',
          protected: true,
          protectedReason: 'OH Pilot 探针进程，请在 systemd 页签操作',
        },
        {
          pid: 3102,
          ppid: 880,
          user: 'app',
          name: 'core-api-sg',
          state: 'R',
          cpuPct: 28.4,
          memPct: 4.4,
          rssMb: 712.0,
          vszMb: 1420.0,
          threads: 16,
          elapsedSec: 86400 * 9,
          commandLine: '/app/core-api --listen 127.0.0.1:8080 --region sin',
          listeningPorts: ['127.0.0.1:8080'],
          containerName: 'core-api-sg',
        },
        {
          pid: 6188,
          ppid: 1,
          user: 'analytics',
          name: 'node',
          state: 'S',
          cpuPct: 6.4,
          memPct: 2.1,
          rssMb: 342.0,
          vszMb: 910.0,
          threads: 9,
          elapsedSec: 86400 * 2,
          commandLine: 'node /opt/analytics/batch-export.js --out /data/exports',
          listeningPorts: [],
        },
      ],
      collectorStatus: {
        monitoring: { status: 'ok' },
        docker: { status: 'ok' },
        systemd: { status: 'ok' },
        nginx: { status: 'ok' },
        network: { status: 'ok' },
      },
    },
    'host-tokyo-db-01': {
      hostId: 'host-tokyo-db-01',
      sampleHistory: buildSampleHistory(38.9, 75.6, 11.2, 8.6, true),
      disks: [
        {
          id: 'disk-tyo-root',
          mountPoint: '/',
          device: '/dev/nvme0n1p2',
          fsType: 'ext4',
          usedGb: 28.4,
          totalGb: 80,
          usedPct: 35.5,
          inodePct: 12.0,
          isDeduplicatedRealMount: true,
        },
        {
          id: 'disk-tyo-pgdata',
          mountPoint: '/var/lib/postgresql',
          device: '/dev/nvme1n1p1',
          fsType: 'xfs',
          usedGb: 357.5,
          totalGb: 500,
          usedPct: 71.5,
          inodePct: 24.3,
          isDeduplicatedRealMount: true,
        },
      ],
      dockerContainers: [],
      systemdUnits: [
        {
          id: 'unit-tyo-pg',
          name: 'postgresql@16.service',
          description: 'PostgreSQL Cluster 16-main',
          activeState: 'active',
          subState: 'running',
          enabled: true,
          pid: 1094,
          memoryMb: 6840.0,
          since: nowIso(-86400 * 118),
          recentLogs: [
            'Dec 03 09:41:08 tokyo-db-01 postgres[1094]: WARNING: replication slot "replica_sg" lag > 120s',
            'Dec 03 09:42:15 tokyo-db-01 postgres[1094]: LOG: checkpoint complete: wrote 842 buffers',
          ],
        },
        {
          id: 'unit-tyo-probe',
          name: 'ohp-probe.service',
          description: 'One-Host Pilot Read-Only Telemetry Probe',
          activeState: 'active',
          subState: 'running',
          enabled: true,
          pid: 1412,
          memoryMb: 19.1,
          since: nowIso(-86400 * 30),
          recentLogs: ['Dec 03 09:48:00 tokyo-db-01 ohp-probe[1412]: last heartbeat delivered before disconnect'],
        },
      ],
      nginxSites: [],
      listeningPorts: [
        {
          id: 'port-tyo-22',
          proto: 'tcp',
          bindAddr: '0.0.0.0',
          port: 22,
          processName: 'sshd',
          pid: 604,
          user: 'root',
          systemdUnit: 'ssh.service',
          exposure: 'public',
          firewallAction: 'limit',
        },
        {
          id: 'port-tyo-5432',
          proto: 'tcp',
          bindAddr: '192.0.2.88',
          port: 5432,
          processName: 'postgres',
          pid: 1094,
          user: 'postgres',
          systemdUnit: 'postgresql@16.service',
          exposure: 'private',
          firewallAction: 'allow',
        },
      ],
      firewallRules: [
        {
          id: 'fw-tyo-1',
          engine: 'ufw',
          direction: 'in',
          portProto: '22/tcp',
          source: 'Anywhere',
          action: 'limit',
          comment: 'SSH 速率限制',
          enabled: true,
        },
        {
          id: 'fw-tyo-2',
          engine: 'ufw',
          direction: 'in',
          portProto: '5432/tcp',
          source: '198.51.100.24',
          action: 'allow',
          comment: '仅允许 sg-app-01 访问 PostgreSQL',
          enabled: true,
        },
      ],
      sshKeys: [
        {
          id: 'sshk-tyo-1',
          label: 'ohp-demo-master',
          fingerprint: 'SHA256:DemoMasterKey01ExampleFingerprintAAAA1111',
          keyType: 'ssh-ed25519',
          owner: 'root',
          addedAt: nowIso(-86400 * 110),
          lastUsedAt: tsOld,
          status: 'active',
        },
      ],
      sshPolicy: {
        port: 22,
        permitRootLogin: 'no',
        passwordAuth: false,
        pubkeyAuth: true,
        maxAuthTries: 3,
        fail2banEnabled: true,
        bannedCount: 2,
      },
      processes: [
        {
          pid: 1094,
          ppid: 1,
          user: 'postgres',
          name: 'postgres',
          state: 'S',
          cpuPct: 24.5,
          memPct: 42.8,
          rssMb: 6840.0,
          vszMb: 8420.0,
          threads: 14,
          elapsedSec: 86400 * 118,
          commandLine: '/usr/lib/postgresql/16/bin/postgres -D /var/lib/postgresql/16/main',
          listeningPorts: ['192.0.2.88:5432'],
          systemdUnit: 'postgresql@16.service',
        },
      ],
      collectorStatus: {
        monitoring: { status: 'unavailable', reason: '主机探针已断联，展示断联前最后一次快照' },
        docker: { status: 'unavailable', reason: '未安装 Docker' },
        systemd: { status: 'ok' },
        network: { status: 'ok' },
      },
    },
  }

  const btOverviews: Record<string, BtPanelOverview> = {
    'host-hk-edge-01': {
      binding: {
        hostId: 'host-hk-edge-01',
        bound: true,
        panelUrl: 'https://203.0.113.10:8888',
        apiKeyMasked: 'bt-demo-...77e1',
        skipTlsVerify: true,
        btVersion: '9.2.0',
        lastStatus: 'ok',
        lastError: '',
        lastCheckedAt: nowIso(-90),
      },
      system: {
        system: 'Ubuntu 24.04.1 LTS (aarch64)',
        version: '9.2.0',
        memTotalMb: 8192,
        memRealUsedMb: 3480,
      },
      sites: [
        {
          id: 101,
          name: 'ops-demo.dev',
          path: '/www/wwwroot/ops-demo.dev',
          status: '1',
          ps: '边缘演示主站',
          addtime: '2026-08-14 12:00:00',
          edate: '0000-00-00',
          projectType: 'Proxy',
        },
        {
          id: 102,
          name: 'api.ops-demo.dev',
          path: '/www/wwwroot/api.ops-demo.dev',
          status: '1',
          ps: 'Core API 边缘反代',
          addtime: '2026-08-14 12:15:00',
          edate: '0000-00-00',
          projectType: 'Proxy',
        },
        {
          id: 103,
          name: 'docker-api.ops-demo.dev',
          path: 'http://127.0.0.1:8080',
          status: '1',
          ps: '宝塔 13.x Docker 容器反代站点',
          addtime: '2026-10-08 18:20:00',
          edate: '0000-00-00',
          projectType: 'Docker反代',
        },
      ],
      projects: [
        {
          id: 201,
          name: 'edge-ssr-web',
          projectType: 'Node',
          path: '/www/wwwroot/edge-ssr-web',
          runStatus: 'running',
          port: '3000',
          runCmd: 'node server/index.mjs',
          domains: ['ops-demo.dev'],
          ps: '前端 SSR 演示入口',
          addtime: '2026-09-02 09:30:00',
        },
        {
          id: 202,
          name: 'media-webhook',
          projectType: 'Node',
          path: '/www/wwwroot/media-webhook',
          runStatus: 'running',
          port: '3100',
          runCmd: 'node dist/webhook.js',
          domains: ['media.ops-demo.dev'],
          ps: '媒体转码回调接收器',
          addtime: '2026-10-11 16:40:00',
        },
      ],
      firewallRules: [
        { id: 1, port: '80', ps: 'HTTP', addtime: '2026-08-14', status: '1', protocol: 'tcp' },
        { id: 2, port: '443', ps: 'HTTPS', addtime: '2026-08-14', status: '1', protocol: 'tcp' },
      ],
      crontabs: [
        {
          id: 11,
          name: '每日凌晨备份配置与数据库',
          type: 'toShell',
          cycle: '每天 03:30',
          status: '1',
          addtime: '2026-08-20',
          echo: 'demo-cron-backup',
        },
      ],
      databases: [
        {
          id: 301,
          name: 'ops_demo_edge',
          username: 'ops_demo_user',
          type: 'MySQL',
          ps: '演示站点配置库',
          addtime: '2026-08-14',
          backupCount: 7,
        },
      ],
      fetchedAt: tsNow,
      warnings: [],
    },
    'host-sg-app-01': {
      binding: {
        hostId: 'host-sg-app-01',
        bound: true,
        panelUrl: 'https://198.51.100.24:8888',
        apiKeyMasked: 'bt-sg-...49a2',
        skipTlsVerify: true,
        btVersion: '13.0.2',
        lastStatus: 'ok',
        lastError: '',
        lastCheckedAt: nowIso(-110),
      },
      system: {
        system: 'Debian GNU/Linux 12 (x86_64)',
        version: '13.0.2',
        memTotalMb: 16384,
        memRealUsedMb: 6120,
      },
      sites: [
        {
          id: 201,
          name: 'media.ops-demo.dev',
          path: '/www/wwwroot/media.ops-demo.dev',
          status: '1',
          ps: '新加坡媒体经典站点',
          addtime: '2026-09-12 09:00:00',
          edate: '0000-00-00',
          projectType: 'PHP',
        },
        {
          id: 202,
          name: 'edge-app.ops-demo.dev',
          path: 'http://127.0.0.1:9000',
          status: '1',
          ps: '宝塔 13.x Docker 应用站点',
          addtime: '2026-10-20 11:30:00',
          edate: '0000-00-00',
          projectType: 'Docker反代',
        },
      ],
      projects: [],
      firewallRules: [
        { id: 1, port: '443', ps: 'HTTPS', addtime: '2026-09-12', status: '1', protocol: 'tcp' },
      ],
      crontabs: [],
      databases: [],
      fetchedAt: tsNow,
      warnings: [],
    },
  }

  const sshConfigs: Record<string, HostSSHConfig> = {
    'host-hk-edge-01': {
      hostId: 'host-hk-edge-01',
      sshHost: '203.0.113.10',
      sshPort: 22,
      sshUser: 'root',
      pubkeyInstalled: true,
      lastTestStatus: 'ok',
      lastTestError: '',
      lastTestedAt: nowIso(-600),
      masterPublicKey: DEMO_MASTER_PUBKEY,
      addPubkeyCommand: `mkdir -p ~/.ssh && chmod 700 ~/.ssh && echo '${DEMO_MASTER_PUBKEY}' >> ~/.ssh/authorized_keys`,
    },
    'host-sg-app-01': {
      hostId: 'host-sg-app-01',
      sshHost: '198.51.100.24',
      sshPort: 22,
      sshUser: 'root',
      pubkeyInstalled: true,
      lastTestStatus: 'ok',
      lastTestError: '',
      lastTestedAt: nowIso(-900),
      masterPublicKey: DEMO_MASTER_PUBKEY,
      addPubkeyCommand: `mkdir -p ~/.ssh && chmod 700 ~/.ssh && echo '${DEMO_MASTER_PUBKEY}' >> ~/.ssh/authorized_keys`,
    },
    'host-tokyo-db-01': {
      hostId: 'host-tokyo-db-01',
      sshHost: '192.0.2.88',
      sshPort: 22,
      sshUser: 'ops',
      pubkeyInstalled: true,
      lastTestStatus: 'error',
      lastTestError: '主机探针已断联',
      lastTestedAt: tsOld,
      masterPublicKey: DEMO_MASTER_PUBKEY,
      addPubkeyCommand: `mkdir -p ~/.ssh && chmod 700 ~/.ssh && echo '${DEMO_MASTER_PUBKEY}' >> ~/.ssh/authorized_keys`,
    },
  }

  const credentials: Record<string, HostCredentialSummary[]> = {
    'host-hk-edge-01': [
      {
        credentialId: 'cred-hk-edge-01-ed25519',
        hostId: 'host-hk-edge-01',
        label: 'primary-probe',
        createdAt: nowIso(-86400 * 60),
        lastUsedAt: nowIso(-4),
        revokedAt: '',
        active: true,
      },
    ],
    'host-sg-app-01': [
      {
        credentialId: 'cred-sg-app-01-ed25519',
        hostId: 'host-sg-app-01',
        label: 'primary-probe',
        createdAt: nowIso(-86400 * 41),
        lastUsedAt: nowIso(-6),
        revokedAt: '',
        active: true,
      },
    ],
    'host-tokyo-db-01': [
      {
        credentialId: 'cred-tokyo-db-01-ed25519',
        hostId: 'host-tokyo-db-01',
        label: 'primary-probe',
        createdAt: nowIso(-86400 * 110),
        lastUsedAt: tsOld,
        revokedAt: '',
        active: true,
      },
    ],
  }

  const projects: Project[] = [
    {
      id: 'proj-ops-demo',
      name: 'Ops Demo Platform',
      code: 'OPS-DEMO',
      owner: 'Platform SRE',
      environment: 'production',
      description: '边缘网关与核心 API 演示平台（香港 + 新加坡跨主机部署）',
    },
    {
      id: 'proj-media-pipe',
      name: 'Media Pipeline',
      code: 'MEDIA',
      owner: 'Billing & Media',
      environment: 'production',
      description: '异步计费与媒体回调工作流',
    },
  ]

  const services: BusinessService[] = [
    {
      id: 'svc-edge-gateway',
      projectId: 'proj-ops-demo',
      name: 'Edge Gateway',
      summary: '香港边缘 HTTPS 入口与静态/SSR 反向代理层',
      tier: 'edge',
      runtimeRollupStatus: 'healthy',
      entryCheck: {
        status: 'ok',
        url: 'https://ops-demo.dev/',
        httpCode: 200,
        latencyMs: 38,
        checkedAt: nowIso(-45),
      },
      instances: [
        {
          id: 'inst-edge-docker',
          serviceId: 'svc-edge-gateway',
          hostId: 'host-hk-edge-01',
          runtimeType: 'docker',
          targetObjectId: 'ctr-hk-edge-nginx',
          processName: 'edge-nginx',
          status: 'running',
          version: 'nginx:1.27-alpine',
          port: 443,
          updatedAt: nowIso(-4),
          managedBy: 'docker-compose',
        },
        {
          id: 'inst-edge-systemd',
          serviceId: 'svc-edge-gateway',
          hostId: 'host-hk-edge-01',
          runtimeType: 'systemd',
          targetObjectId: 'unit-hk-nginx',
          processName: 'nginx.service',
          status: 'running',
          version: '1.27.2',
          port: 80,
          updatedAt: nowIso(-4),
          managedBy: 'systemd',
        },
      ],
      linkedEndpointIds: ['ep-ops-web'],
      opsNote: '香港边缘主入口，已开启 HTTP/2 与自动证书续签。',
    },
    {
      id: 'svc-core-api',
      projectId: 'proj-ops-demo',
      name: 'Core API',
      summary: '跨香港与新加坡双活部署的核心业务 API 服务',
      tier: 'critical',
      runtimeRollupStatus: 'healthy',
      entryCheck: {
        status: 'ok',
        url: 'https://api.ops-demo.dev/health',
        httpCode: 200,
        latencyMs: 46,
        checkedAt: nowIso(-30),
      },
      instances: [
        {
          id: 'inst-api-hk',
          serviceId: 'svc-core-api',
          hostId: 'host-hk-edge-01',
          runtimeType: 'docker',
          targetObjectId: 'ctr-hk-demo-api',
          processName: 'ohp-demo-api',
          status: 'running',
          version: 'v2.4.1',
          port: 8080,
          updatedAt: nowIso(-4),
          managedBy: 'docker-compose',
        },
        {
          id: 'inst-api-sg',
          serviceId: 'svc-core-api',
          hostId: 'host-sg-app-01',
          runtimeType: 'docker',
          targetObjectId: 'ctr-sg-core-api',
          processName: 'core-api-sg',
          status: 'running',
          version: 'v2.4.1',
          port: 8080,
          updatedAt: nowIso(-6),
          managedBy: 'docker-compose',
        },
        {
          id: 'inst-api-sg-wd',
          serviceId: 'svc-core-api',
          hostId: 'host-sg-app-01',
          runtimeType: 'systemd',
          targetObjectId: 'unit-sg-watchdog',
          processName: 'core-api-watchdog.service',
          status: 'running',
          version: 'v1.2.0',
          port: 0,
          updatedAt: nowIso(-6),
          managedBy: 'systemd',
        },
      ],
      linkedEndpointIds: ['ep-ops-api', 'ep-ops-media'],
      opsNote: '香港 + 新加坡双实例承载流量，任一单节点维护不影响对外 200。',
    },
    {
      id: 'svc-billing-worker',
      projectId: 'proj-media-pipe',
      name: 'Billing Worker',
      summary: '账单结算与用量汇总异步消费容器',
      tier: 'batch',
      runtimeRollupStatus: 'degraded',
      entryCheck: {
        status: 'warn',
        url: 'https://media.ops-demo.dev/worker/health',
        httpCode: 503,
        latencyMs: 112,
        checkedAt: nowIso(-60),
        note: '消费者容器 billing-worker 当前处于 Exited (137) 状态',
      },
      instances: [
        {
          id: 'inst-billing-sg',
          serviceId: 'svc-billing-worker',
          hostId: 'host-sg-app-01',
          runtimeType: 'docker',
          targetObjectId: 'ctr-sg-billing-worker',
          processName: 'billing-worker',
          status: 'exited',
          version: 'v1.9.3',
          port: 0,
          updatedAt: nowIso(-6),
          managedBy: 'docker-compose',
          note: 'OOMKilled (Exit 137)，建议批准重启并检查内存上限',
        },
      ],
      linkedEndpointIds: ['ep-ops-media'],
    },
  ]

  const dnsCertRefs: Record<string, DNSAccountCertificateRef[]> = {
    'acct-cf-demo': [
      {
        certificateId: 'cert-demo-wildcard',
        certificateName: '*.ops-demo.dev',
        usage: 'default',
      },
      {
        certificateId: 'cert-demo-delegated',
        certificateName: '外部商城委派证书',
        usage: 'cname_delegation',
      },
    ],
    'acct-ali-demo': [
      {
        certificateId: 'cert-demo-expiring',
        certificateName: 'status.demo-cloud.io',
        usage: 'default',
      },
      {
        certificateId: 'cert-demo-retry-backoff',
        certificateName: 'edge-lab.demo-cloud.io',
        usage: 'default',
      },
    ],
  }

  const dnsAccounts: DNSProviderAccountDTO[] = [
    {
      id: 'acct-cf-demo',
      provider: 'cloudflare',
      name: 'Cloudflare · demo-edge',
      note: '边缘生产域权威 DNS（与自动证书共享）',
      enabled: true,
      secretsMasked: { cloudflareApiToken: 'cf-demo-...91c0' },
      lastTestedAt: nowIso(-1800),
      lastTestOk: true,
      lastTestMessage: '连通成功，已发现 1 个 Zone',
      domainCount: 1,
      certificateCount: 2,
      createdAt: nowIso(-86400 * 45),
      updatedAt: nowIso(-1800),
    },
    {
      id: 'acct-ali-demo',
      provider: 'aliyun',
      name: 'Aliyun · demo-cn',
      note: '状态页与备用域 DNS',
      enabled: true,
      secretsMasked: { aliyunAccessKeyId: 'LTAI-demo-...4b2e', aliyunAccessKeySecret: '****' },
      lastTestedAt: nowIso(-1800),
      lastTestOk: true,
      lastTestMessage: '连通成功，已发现 1 个域名',
      domainCount: 1,
      certificateCount: 2,
      createdAt: nowIso(-86400 * 30),
      updatedAt: nowIso(-1800),
    },
    {
      id: 'acct-tc-demo',
      provider: 'tencentcloud',
      name: '腾讯云 · demo-tc',
      note: 'API 3.0 CAM 子账号（仅 DNS 权限）',
      enabled: true,
      secretsMasked: { tencentCloudSecretId: 'AKID...tc01', tencentCloudSecretKey: '****' },
      lastTestedAt: nowIso(-1800),
      lastTestOk: true,
      lastTestMessage: '腾讯云 DNS 已连通（1 个域名，64ms）',
      domainCount: 1,
      certificateCount: 0,
      createdAt: nowIso(-86400 * 14),
      updatedAt: nowIso(-1800),
    },
    {
      id: 'acct-dp-demo',
      provider: 'dnspod',
      name: 'DNSPod · demo-legacy',
      note: '旧版 Token 存量老账号',
      enabled: true,
      secretsMasked: { dnspodTokenId: '34...78', dnspodToken: '****' },
      lastTestedAt: nowIso(-1800),
      lastTestOk: true,
      lastTestMessage: 'DNSPod Token 已连通（1 个域名，78ms）',
      domainCount: 1,
      certificateCount: 0,
      createdAt: nowIso(-86400 * 90),
      updatedAt: nowIso(-1800),
    },
  ]

  const acmeAccounts: ACMEAccountDTO[] = [
    {
      id: 'acme-le-prod-demo',
      name: "Let's Encrypt 默认账户",
      caProvider: 'letsencrypt',
      directoryUrl: 'https://acme-v02.api.letsencrypt.org/directory',
      email: 'ops@ops-demo.dev',
      hasEabHmacKey: false,
      hasAccountKey: true,
      accountKeyMasked: 'ECDSA-P256 · sha256:7a3c1f...92e4b0',
      accountUri: 'https://acme-v02.api.letsencrypt.org/acme/acct/demo-0001',
      isDefault: true,
      status: 'registered',
      certificateCount: 3,
      createdAt: nowIso(-86400 * 40),
      updatedAt: nowIso(-7200),
    },
    {
      id: 'acme-zerossl-demo',
      name: 'ZeroSSL 备用 (EAB)',
      caProvider: 'zerossl',
      directoryUrl: 'https://acme.zerossl.com/v2/DV90',
      email: 'certs@ops-demo.dev',
      eabKid: 'zssl-demo-kid-8a21',
      hasEabHmacKey: true,
      eabHmacKeyMasked: 'zssl...9f3a',
      hasAccountKey: true,
      accountKeyMasked: 'ECDSA-P256 · sha256:4d91a2...c07e18',
      accountUri: 'https://acme.zerossl.com/v2/DV90/account/demo-zssl-01',
      isDefault: false,
      status: 'registered',
      certificateCount: 1,
      createdAt: nowIso(-86400 * 15),
      updatedAt: nowIso(-86400 * 15),
    },
    {
      id: 'acme-le-staging-demo',
      name: "Let's Encrypt Staging",
      caProvider: 'letsencrypt_staging',
      directoryUrl: 'https://acme-staging-v02.api.letsencrypt.org/directory',
      email: 'staging@ops-demo.dev',
      hasEabHmacKey: false,
      hasAccountKey: true,
      accountKeyMasked: 'ECDSA-P256 · sha256:e510b8...3a19d4',
      isDefault: false,
      status: 'ready',
      certificateCount: 0,
      createdAt: nowIso(-86400 * 7),
      updatedAt: nowIso(-86400 * 7),
    },
  ]

  const managedCertificates: ManagedCertificateDTO[] = [
    {
      id: 'cert-demo-wildcard',
      name: '*.ops-demo.dev',
      acmeAccountId: 'acme-le-prod-demo',
      acmeAccountName: "Let's Encrypt 默认账户",
      acmeCaProvider: 'letsencrypt',
      domains: ['ops-demo.dev', '*.ops-demo.dev'],
      registeredDomainId: 'dom-ops-demo',
      keyAlgorithm: 'ec256',
      validationMode: 'direct',
      defaultDnsAccountId: 'acct-cf-demo',
      defaultDnsAccountName: 'Cloudflare · demo-edge',
      defaultDnsProvider: 'cloudflare',
      validationRules: [],
      autoRenew: true,
      renewBeforeDays: 30,
      status: 'issued',
      hasCertificate: true,
      certSerial: '049B2A7F88E1C001A43D',
      certFingerprint: '9a8f12c40e7b53d188a1220cf9e7b13490a6d4f8c2e1b7a9d3f4c8e01234abcd',
      certIssuer: "Let's Encrypt E6",
      certNotBefore: nowIso(-86400 * 2),
      certNotAfter: nowIso(86400 * 88),
      daysLeft: 88,
      certSans: ['ops-demo.dev', '*.ops-demo.dev'],
      lastIssuedAt: nowIso(-86400 * 2),
      consecutiveFailures: 0,
      targetSummary: { total: 5, enabled: 5, synced: 4, pendingCatchup: 1, failed: 0 },
      createdAt: nowIso(-86400 * 40),
      updatedAt: nowIso(-86400 * 2),
    },
    {
      id: 'cert-demo-delegated',
      name: '外部商城委派证书',
      acmeAccountId: 'acme-zerossl-demo',
      acmeAccountName: 'ZeroSSL 备用 (EAB)',
      acmeCaProvider: 'zerossl',
      domains: ['shop.external-demo.org', '*.external-demo.org'],
      keyAlgorithm: 'ec256',
      validationMode: 'cname_delegation',
      defaultDnsAccountId: 'acct-cf-demo',
      defaultDnsAccountName: 'Cloudflare · demo-edge',
      defaultDnsProvider: 'cloudflare',
      delegationTargetFqdn: '_acme-challenge.verify.ops-demo.dev',
      validationRules: [],
      autoRenew: true,
      renewBeforeDays: 30,
      status: 'issued',
      hasCertificate: true,
      certSerial: '77E3C109B2AA1045',
      certFingerprint: '4c21e8f9a10b6d349871f2e3a4b5c6d7e8f90123456789abcdef0123456789ab',
      certIssuer: 'ZeroSSL ECC Domain Secure Site CA',
      certNotBefore: nowIso(-86400 * 32),
      certNotAfter: nowIso(86400 * 58),
      daysLeft: 58,
      certSans: ['shop.external-demo.org', '*.external-demo.org'],
      lastIssuedAt: nowIso(-86400 * 32),
      consecutiveFailures: 0,
      targetSummary: { total: 0, enabled: 0, synced: 0, pendingCatchup: 0, failed: 0 },
      createdAt: nowIso(-86400 * 32),
      updatedAt: nowIso(-86400 * 32),
    },
    {
      id: 'cert-demo-expiring',
      name: 'status.demo-cloud.io',
      acmeAccountId: 'acme-le-prod-demo',
      acmeAccountName: "Let's Encrypt 默认账户",
      acmeCaProvider: 'letsencrypt',
      domains: ['status.demo-cloud.io'],
      registeredDomainId: 'dom-demo-cloud',
      hostnameEndpointId: 'ep-cloud-status',
      keyAlgorithm: 'rsa2048',
      validationMode: 'direct',
      defaultDnsAccountId: 'acct-ali-demo',
      defaultDnsAccountName: 'Aliyun · demo-cn',
      defaultDnsProvider: 'aliyun',
      validationRules: [],
      autoRenew: true,
      renewBeforeDays: 30,
      status: 'renew_due',
      hasCertificate: true,
      certSerial: '03AA90F12211BC78',
      certFingerprint: 'e1209f8a7b6c5d4e3f2a1b0c9d8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a3b2c1d0e',
      certIssuer: "Let's Encrypt R11",
      certNotBefore: nowIso(-86400 * 76),
      certNotAfter: nowIso(86400 * 14),
      daysLeft: 14,
      certSans: ['status.demo-cloud.io'],
      lastIssuedAt: nowIso(-86400 * 76),
      consecutiveFailures: 0,
      targetSummary: { total: 0, enabled: 0, synced: 0, pendingCatchup: 0, failed: 0 },
      createdAt: nowIso(-86400 * 76),
      updatedAt: nowIso(-86400 * 1),
    },
    {
      id: 'cert-demo-retry-backoff',
      name: 'edge-lab.demo-cloud.io',
      acmeAccountId: 'acme-le-prod-demo',
      acmeAccountName: "Let's Encrypt 默认账户",
      acmeCaProvider: 'letsencrypt',
      domains: ['edge-lab.demo-cloud.io'],
      registeredDomainId: 'dom-demo-cloud',
      keyAlgorithm: 'ec256',
      validationMode: 'direct',
      defaultDnsAccountId: 'acct-ali-demo',
      defaultDnsAccountName: 'Aliyun · demo-cn',
      defaultDnsProvider: 'aliyun',
      validationRules: [],
      autoRenew: true,
      renewBeforeDays: 30,
      status: 'failed',
      hasCertificate: true,
      certSerial: '05CD88E219FA0011',
      certFingerprint: 'b7e41a2c3d4e5f60718293a4b5c6d7e8f901a2b3c4d5e6f708192a3b4c5d6e7f',
      certIssuer: "Let's Encrypt E6",
      certNotBefore: nowIso(-86400 * 71),
      certNotAfter: nowIso(86400 * 19),
      daysLeft: 19,
      certSans: ['edge-lab.demo-cloud.io'],
      lastIssuedAt: nowIso(-86400 * 71),
      lastError:
        'DNS-01 TXT 传播校验超时（_acme-challenge.edge-lab.demo-cloud.io），已自动清理临时 TXT 并进入指数退避重试',
      consecutiveFailures: 2,
      nextRetryAt: nowIso(1800),
      targetSummary: { total: 0, enabled: 0, synced: 0, pendingCatchup: 0, failed: 0 },
      createdAt: nowIso(-86400 * 71),
      updatedAt: nowIso(-900),
    },
  ]

  const certificateDeployTargets: Record<string, CertificateDeployTargetDTO[]> = {
    'cert-demo-wildcard': [
      {
        id: 'ctgt-demo-hk-nginx',
        managedCertificateId: 'cert-demo-wildcard',
        name: 'hk-edge-01 · ops-demo.dev',
        enabled: true,
        targetType: 'managed_host_file',
        hostId: 'host-hk-edge-01',
        hostName: 'hk-edge-01',
        hostProbeStatus: 'online',
        config: {
          certPath: '/etc/letsencrypt/live/ops-demo.dev/fullchain.pem',
          keyPath: '/etc/letsencrypt/live/ops-demo.dev/privkey.pem',
          reloadAction: 'nginx_reload',
          rollbackOnFailure: true,
          sourceNginxSiteName: 'ops-demo.dev',
        },
        lastDeployedFingerprint: '9a8f12c40e7b53d188a1220cf9e7b13490a6d4f8c2e1b7a9d3f4c8e01234abcd',
        needsSync: false,
        status: 'synced',
        lastDeployedAt: nowIso(-86400 * 18 + 20),
        createdAt: nowIso(-86400 * 35),
        updatedAt: nowIso(-86400 * 18 + 20),
      },
      {
        id: 'ctgt-demo-sg-docker',
        managedCertificateId: 'cert-demo-wildcard',
        name: 'sg-app-01 · media.ops-demo.dev',
        enabled: true,
        targetType: 'managed_host_file',
        hostId: 'host-sg-app-01',
        hostName: 'sg-app-01',
        hostProbeStatus: 'online',
        config: {
          certPath: '/etc/nginx/ssl/media.ops-demo.dev/fullchain.pem',
          keyPath: '/etc/nginx/ssl/media.ops-demo.dev/privkey.pem',
          reloadAction: 'docker_nginx_reload',
          dockerContainer: 'edge-nginx',
          rollbackOnFailure: true,
          sourceNginxSiteName: 'media.ops-demo.dev',
        },
        lastDeployedFingerprint: '9a8f12c40e7b53d188a1220cf9e7b13490a6d4f8c2e1b7a9d3f4c8e01234abcd',
        needsSync: false,
        status: 'synced',
        lastDeployedAt: nowIso(-86400 * 18 + 32),
        createdAt: nowIso(-86400 * 35),
        updatedAt: nowIso(-86400 * 18 + 32),
      },
      {
        id: 'ctgt-demo-sg-1panel',
        managedCertificateId: 'cert-demo-wildcard',
        name: 'sg-app-01 · 1Panel 网站证书 #12',
        enabled: true,
        targetType: 'one_panel_site',
        hostId: 'host-sg-app-01',
        hostName: 'sg-app-01',
        hostProbeStatus: 'online',
        config: {
          deployMode: 'ssl_id',
          sslId: 12,
          sslPrimaryDomain: 'docs.example.test',
          description: 'OH Pilot 自动托管（同步关联站点）',
        },
        lastDeployedFingerprint: '9a8f12c40e7b53d188a1220cf9e7b13490a6d4f8c2e1b7a9d3f4c8e01234abcd',
        needsSync: false,
        status: 'synced',
        lastDeployedAt: nowIso(-86400 * 18 + 34),
        createdAt: nowIso(-86400 * 30),
        updatedAt: nowIso(-86400 * 18 + 34),
      },
      {
        id: 'ctgt-demo-hk-bt-docker',
        managedCertificateId: 'cert-demo-wildcard',
        name: 'hk-edge-01 · 宝塔 docker-api.ops-demo.dev',
        enabled: true,
        targetType: 'bt_panel_site',
        hostId: 'host-hk-edge-01',
        hostName: 'hk-edge-01',
        hostProbeStatus: 'online',
        config: {
          siteName: 'docker-api.ops-demo.dev',
          siteType: 'docker',
          siteId: 103,
          projectType: 'Docker反代',
        },
        lastDeployedFingerprint: '9a8f12c40e7b53d188a1220cf9e7b13490a6d4f8c2e1b7a9d3f4c8e01234abcd',
        needsSync: false,
        status: 'synced',
        lastDeployedAt: nowIso(-86400 * 18 + 33),
        createdAt: nowIso(-86400 * 30),
        updatedAt: nowIso(-86400 * 18 + 33),
      },
      {
        id: 'ctgt-demo-tokyo-disc',
        managedCertificateId: 'cert-demo-wildcard',
        name: 'tokyo-db-01 · 备用网关 Caddy',
        enabled: true,
        targetType: 'managed_host_file',
        hostId: 'host-tokyo-db-01',
        hostName: 'tokyo-db-01',
        hostProbeStatus: 'disconnected',
        config: {
          certPath: '/etc/caddy/ssl/ops-demo.dev/fullchain.pem',
          keyPath: '/etc/caddy/ssl/ops-demo.dev/privkey.pem',
          reloadAction: 'custom_shell',
          customShellCommand: 'caddy reload --config /etc/caddy/Caddyfile',
          rollbackOnFailure: true,
        },
        lastDeployedFingerprint: '',
        needsSync: true,
        status: 'blocked_disconnected',
        lastError: '受管主机「tokyo-db-01」当前处于断联状态，已依据断联写保护拦截下发并标记目标为待补发。',
        createdAt: nowIso(-86400 * 25),
        updatedAt: nowIso(-86400 * 18 + 35),
      },
    ],
  }

  const certificateRuns: Record<string, CertificateRunDTO[]> = {
    'cert-demo-wildcard': [
      {
        id: 'crun-demo-01-1panel',
        certificateId: 'cert-demo-wildcard',
        targetId: 'ctgt-demo-sg-1panel',
        targetName: 'sg-app-01 · 1Panel 网站证书 #12',
        action: 'deploy',
        triggerSource: 'manual',
        actor: DEMO_ACTOR,
        status: 'success',
        summary: '已通过 1Panel v2 覆盖更新网站证书 #12 并自动同步关联站点',
        output: '[one-panel:v2] POST /websites/ssl/upload (mode=paste, sslID=12) succeeded; synced bound websites',
        certFingerprint: '9a8f12c40e7b53d188a1220cf9e7b13490a6d4f8c2e1b7a9d3f4c8e01234abcd',
        startedAt: nowIso(-86400 * 18 + 32),
        finishedAt: nowIso(-86400 * 18 + 34),
      },
      {
        id: 'crun-demo-01d',
        certificateId: 'cert-demo-wildcard',
        targetId: 'ctgt-demo-sg-docker',
        targetName: 'sg-app-01 · media.ops-demo.dev',
        action: 'catchup_deploy',
        triggerSource: 'system:cert-renewer',
        actor: 'system:cert-renewer',
        status: 'success',
        summary: '主机 sg-app-01 断联恢复上报后已自动补发最新证书并完成 Docker Nginx 重载',
        output: [
          '[catchup] detected host sg-app-01 online with pending target ctgt-demo-sg-docker',
          '[backup] backed up existing files to /var/lib/ohp/backups/certificates/',
          '[files] atomically deployed fullchain & privkey (0644/0600)',
          '[docker exec edge-nginx nginx -t && nginx -s reload] ok',
        ].join('\n'),
        certFingerprint: '9a8f12c40e7b53d188a1220cf9e7b13490a6d4f8c2e1b7a9d3f4c8e01234abcd',
        startedAt: nowIso(-86400 * 17 + 12),
        finishedAt: nowIso(-86400 * 17 + 15),
      },
      {
        id: 'crun-demo-01c',
        certificateId: 'cert-demo-wildcard',
        targetId: 'ctgt-demo-tokyo-disc',
        targetName: 'tokyo-db-01 · 备用网关 Caddy',
        action: 'deploy',
        triggerSource: 'system:cert-renewer',
        actor: 'system:cert-renewer',
        status: 'blocked',
        summary: '受管主机「tokyo-db-01」当前处于断联状态，已依据断联写保护拦截下发并标记目标为待补发。',
        errorMessage: '受管主机「tokyo-db-01」当前处于断联状态，已拦截写入。',
        certFingerprint: '9a8f12c40e7b53d188a1220cf9e7b13490a6d4f8c2e1b7a9d3f4c8e01234abcd',
        startedAt: nowIso(-86400 * 18 + 34),
        finishedAt: nowIso(-86400 * 18 + 35),
      },
      {
        id: 'crun-demo-01-bt',
        certificateId: 'cert-demo-wildcard',
        targetId: 'ctgt-demo-hk-bt-docker',
        targetName: 'hk-edge-01 · 宝塔 docker-api.ops-demo.dev',
        action: 'deploy',
        triggerSource: 'manual',
        actor: DEMO_ACTOR,
        status: 'success',
        summary: '已通过宝塔 API (/mod/docker/com/set_site_ssl) 向 13.x Docker 站点「docker-api.ops-demo.dev」部署网站 SSL 证书',
        output: '[bt-panel] POST /mod/docker/com/set_site_ssl site=docker-api.ops-demo.dev type=docker -> 站点 SSL 证书配置成功',
        certFingerprint: '9a8f12c40e7b53d188a1220cf9e7b13490a6d4f8c2e1b7a9d3f4c8e01234abcd',
        startedAt: nowIso(-86400 * 18 + 32),
        finishedAt: nowIso(-86400 * 18 + 33),
      },
      {
        id: 'crun-demo-01b',
        certificateId: 'cert-demo-wildcard',
        targetId: 'ctgt-demo-hk-nginx',
        targetName: 'hk-edge-01 · ops-demo.dev',
        action: 'deploy',
        triggerSource: 'system:cert-renewer',
        actor: 'system:cert-renewer',
        status: 'success',
        summary: '证书已原子写入 /etc/letsencrypt/live/ops-demo.dev/fullchain.pem 与 privkey.pem，并完成 nginx -t && nginx -s reload',
        output: [
          '[backup] backed up existing files to /var/lib/ohp/backups/certificates/',
          '[files] atomically deployed fullchain=/etc/letsencrypt/live/ops-demo.dev/fullchain.pem (0644) & privkey=/etc/letsencrypt/live/ops-demo.dev/privkey.pem (0600)',
          '[nginx -t] syntax is ok / test is successful',
          '[nginx -s reload] signal process started',
        ].join('\n'),
        certFingerprint: '9a8f12c40e7b53d188a1220cf9e7b13490a6d4f8c2e1b7a9d3f4c8e01234abcd',
        startedAt: nowIso(-86400 * 18 + 18),
        finishedAt: nowIso(-86400 * 18 + 20),
      },
      {
        id: 'crun-demo-01',
        certificateId: 'cert-demo-wildcard',
        action: 'renew',
        triggerSource: 'system:cert-renewer',
        actor: 'system:cert-renewer',
        status: 'success',
        summary: "自动巡检续期成功（Let's Encrypt E6，有效期 90 天）",
        output: [
          '[acme] directory discovered (https://acme-v02.api.letsencrypt.org/directory)',
          '[dns-01] created TXT _acme-challenge.ops-demo.dev (zone=ops-demo.dev, provider=cloudflare)',
          '[dns-01] TXT propagation verified for _acme-challenge.ops-demo.dev',
          '[acme] authorization valid for ops-demo.dev & *.ops-demo.dev',
          '[dns-01] cleaned up TXT _acme-challenge.ops-demo.dev',
          "[x509] verified leaf ECDSA-P256 keypair, SANs=[ops-demo.dev *.ops-demo.dev]",
        ].join('\n'),
        certFingerprint: '9a8f12c40e7b53d188a1220cf9e7b13490a6d4f8c2e1b7a9d3f4c8e01234abcd',
        startedAt: nowIso(-86400 * 18 - 18),
        finishedAt: nowIso(-86400 * 18),
      },
    ],
    'cert-demo-delegated': [
      {
        id: 'crun-demo-02',
        certificateId: 'cert-demo-delegated',
        action: 'issue',
        triggerSource: 'manual',
        actor: DEMO_ACTOR,
        status: 'success',
        summary: '签发成功（ZeroSSL ECC Domain Secure Site CA，CNAME 委派生效）',
        output: [
          '[cname] verified _acme-challenge.shop.external-demo.org -> _acme-challenge.verify.ops-demo.dev',
          '[cname] verified _acme-challenge.external-demo.org -> _acme-challenge.verify.ops-demo.dev',
          '[acme] directory discovered (https://acme.zerossl.com/v2/DV90)',
          '[acme] account registered via RFC 8555 EAB (kid=zssl-demo-kid-8a21)',
          '[dns-01] created TXT _acme-challenge.verify.ops-demo.dev (zone=ops-demo.dev, provider=cloudflare)',
          '[dns-01] TXT propagation verified & cleaned up via defer',
          '[x509] verified leaf ECDSA-P256 keypair & SAN coverage',
        ].join('\n'),
        certFingerprint: '4c21e8f9a10b6d349871f2e3a4b5c6d7e8f90123456789abcdef0123456789ab',
        startedAt: nowIso(-86400 * 32 - 22),
        finishedAt: nowIso(-86400 * 32),
      },
    ],
    'cert-demo-expiring': [
      {
        id: 'crun-demo-03',
        certificateId: 'cert-demo-expiring',
        action: 'issue',
        triggerSource: 'manual',
        actor: DEMO_ACTOR,
        status: 'success',
        summary: "签发成功（Let's Encrypt R11，RSA 2048）",
        output: [
          '[dns-01] created TXT _acme-challenge.status.demo-cloud.io (zone=demo-cloud.io, provider=aliyun)',
          '[dns-01] TXT propagation verified & cleaned up via defer',
          '[x509] verified leaf RSA-2048 keypair, SANs=[status.demo-cloud.io]',
        ].join('\n'),
        certFingerprint: 'e1209f8a7b6c5d4e3f2a1b0c9d8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a3b2c1d0e',
        startedAt: nowIso(-86400 * 76 - 20),
        finishedAt: nowIso(-86400 * 76),
      },
    ],
    'cert-demo-retry-backoff': [
      {
        id: 'crun-demo-04b',
        certificateId: 'cert-demo-retry-backoff',
        action: 'renew',
        triggerSource: 'system:cert-renewer',
        actor: 'system:cert-renewer',
        status: 'failed',
        summary: '自动续期失败（连续第 2 次），已按 30 分钟指数退避推迟下次自动重试',
        errorMessage: 'DNS-01 TXT 传播校验超时（_acme-challenge.edge-lab.demo-cloud.io），已自动清理临时 TXT',
        output: [
          '[acme] directory discovered (https://acme-v02.api.letsencrypt.org/directory)',
          '[dns-01] created TXT _acme-challenge.edge-lab.demo-cloud.io (zone=demo-cloud.io, provider=aliyun)',
          '[error] DNS-01 TXT 传播校验超时（_acme-challenge.edge-lab.demo-cloud.io）',
          '[dns-01] cleaned up TXT _acme-challenge.edge-lab.demo-cloud.io',
        ].join('\n'),
        startedAt: nowIso(-920),
        finishedAt: nowIso(-900),
      },
    ],
  }

  const domains: RegisteredDomain[] = [
    {
      id: 'dom-ops-demo',
      domain: 'ops-demo.dev',
      registrar: 'Cloudflare Registrar',
      autoRenew: true,
      registeredAt: '2024-09-15T00:00:00Z',
      expiresAt: '2027-09-15T00:00:00Z',
      daysUntilExpiry: 286,
      nameservers: ['ns1.demo-dns.example', 'ns2.demo-dns.example'],
      dnssec: true,
      status: 'active',
      ownerNote: '核心演示业务主域',
      provider: 'cloudflare',
      providerZoneId: 'zone-demo-cf-01',
      providerAccountId: 'acct-cf-demo',
      providerAccountName: 'Cloudflare · demo-edge',
      lastSyncedAt: nowIso(-1200),
      recordCount: 4,
    },
    {
      id: 'dom-demo-cloud',
      domain: 'demo-cloud.io',
      registrar: 'Alibaba Cloud',
      autoRenew: false,
      registeredAt: '2023-12-22T00:00:00Z',
      expiresAt: '2026-12-22T00:00:00Z',
      daysUntilExpiry: 19,
      nameservers: ['dns1.demo-cn.example', 'dns2.demo-cn.example'],
      dnssec: false,
      status: 'expiring_soon',
      ownerNote: '状态页独立域，到期前 19 天需手动续费',
      provider: 'aliyun',
      providerZoneId: 'zone-demo-ali-01',
      providerAccountId: 'acct-ali-demo',
      providerAccountName: 'Aliyun · demo-cn',
      lastSyncedAt: nowIso(-1200),
      recordCount: 2,
    },
    {
      id: 'dom-tc-demo',
      domain: 'tc-demo.cn',
      registrar: '腾讯云 DNS',
      autoRenew: false,
      registeredAt: '',
      expiresAt: '',
      daysUntilExpiry: 0,
      nameservers: ['f1g1ns1.dnspod.net', 'f1g1ns2.dnspod.net'],
      dnssec: false,
      status: 'active',
      ownerNote: '腾讯云 API 3.0 托管演示域（注册与到期日缺测不伪造）',
      provider: 'tencentcloud',
      providerZoneId: '5001001',
      providerAccountId: 'acct-tc-demo',
      providerAccountName: '腾讯云 · demo-tc',
      lastSyncedAt: nowIso(-1200),
      recordCount: 2,
    },
    {
      id: 'dom-dp-legacy',
      domain: 'dp-legacy.cn',
      registrar: 'DNSPod',
      autoRenew: false,
      registeredAt: '',
      expiresAt: '',
      daysUntilExpiry: 0,
      nameservers: ['ns3.dnsv3.com', 'ns4.dnsv3.com'],
      dnssec: false,
      status: 'active',
      ownerNote: '旧版 DNSPod Token 存量域演示',
      provider: 'dnspod',
      providerZoneId: '7001002',
      providerAccountId: 'acct-dp-demo',
      providerAccountName: 'DNSPod · demo-legacy',
      lastSyncedAt: nowIso(-1200),
      recordCount: 2,
    },
  ]

  const dnsRecordsByDomain: Record<string, DNSRecord[]> = {
    'dom-ops-demo': [
      {
        id: 'rec-ops-1',
        registeredDomainId: 'dom-ops-demo',
        provider: 'cloudflare',
        providerRecordId: 'cf-rec-1',
        fqdn: 'ops-demo.dev',
        rr: '@',
        type: 'A',
        content: '203.0.113.10',
        ttl: 300,
        proxied: false,
        status: 'active',
        remark: '香港边缘主入口',
        syncedAt: nowIso(-1200),
      },
      {
        id: 'rec-ops-2',
        registeredDomainId: 'dom-ops-demo',
        provider: 'cloudflare',
        providerRecordId: 'cf-rec-2',
        fqdn: 'api.ops-demo.dev',
        rr: 'api',
        type: 'A',
        content: '203.0.113.10',
        ttl: 300,
        proxied: false,
        status: 'active',
        remark: 'Core API 网关',
        syncedAt: nowIso(-1200),
      },
      {
        id: 'rec-ops-3',
        registeredDomainId: 'dom-ops-demo',
        provider: 'cloudflare',
        providerRecordId: 'cf-rec-3',
        fqdn: 'media.ops-demo.dev',
        rr: 'media',
        type: 'A',
        content: '198.51.100.24',
        ttl: 300,
        proxied: false,
        status: 'active',
        remark: '新加坡媒体入口',
        syncedAt: nowIso(-1200),
      },
      {
        id: 'rec-ops-4',
        registeredDomainId: 'dom-ops-demo',
        provider: 'cloudflare',
        providerRecordId: 'cf-rec-4',
        fqdn: 'www.ops-demo.dev',
        rr: 'www',
        type: 'CNAME',
        content: 'ops-demo.dev',
        ttl: 600,
        proxied: false,
        status: 'active',
        syncedAt: nowIso(-1200),
      },
    ],
    'dom-demo-cloud': [
      {
        id: 'rec-cloud-1',
        registeredDomainId: 'dom-demo-cloud',
        provider: 'aliyun',
        providerRecordId: 'ali-rec-1',
        fqdn: 'status.demo-cloud.io',
        rr: 'status',
        type: 'A',
        content: '203.0.113.10',
        ttl: 600,
        line: 'default',
        status: 'ENABLE',
        remark: '状态页入口',
        syncedAt: nowIso(-1200),
      },
      {
        id: 'rec-cloud-2',
        registeredDomainId: 'dom-demo-cloud',
        provider: 'aliyun',
        providerRecordId: 'ali-rec-2',
        fqdn: 'demo-cloud.io',
        rr: '@',
        type: 'TXT',
        content: 'v=spf1 ~all',
        ttl: 600,
        line: 'default',
        status: 'ENABLE',
        syncedAt: nowIso(-1200),
      },
    ],
    'dom-tc-demo': [
      {
        id: 'rec-tc-1',
        registeredDomainId: 'dom-tc-demo',
        provider: 'tencentcloud',
        providerRecordId: 'tc-rec-101',
        fqdn: 'app.tc-demo.cn',
        rr: 'app',
        type: 'A',
        content: '198.51.100.42',
        ttl: 600,
        line: '默认',
        status: 'active',
        remark: '腾讯云 API 3.0 业务入口',
        syncedAt: nowIso(-1200),
      },
      {
        id: 'rec-tc-2',
        registeredDomainId: 'dom-tc-demo',
        provider: 'tencentcloud',
        providerRecordId: 'tc-rec-102',
        fqdn: '_acme-challenge.tc-demo.cn',
        rr: '_acme-challenge',
        type: 'TXT',
        content: 'demo-acme-validation-tc01',
        ttl: 600,
        line: '默认',
        status: 'active',
        remark: '证书 TXT 验证示例',
        syncedAt: nowIso(-1200),
      },
    ],
    'dom-dp-legacy': [
      {
        id: 'rec-dp-1',
        registeredDomainId: 'dom-dp-legacy',
        provider: 'dnspod',
        providerRecordId: 'dp-rec-201',
        fqdn: 'portal.dp-legacy.cn',
        rr: 'portal',
        type: 'A',
        content: '203.0.113.88',
        ttl: 600,
        line: '默认',
        status: 'active',
        remark: '旧版 DNSPod 业务入口',
        syncedAt: nowIso(-1200),
      },
      {
        id: 'rec-dp-2',
        registeredDomainId: 'dom-dp-legacy',
        provider: 'dnspod',
        providerRecordId: 'dp-rec-202',
        fqdn: 'dp-legacy.cn',
        rr: '@',
        type: 'TXT',
        content: 'v=spf1 ~all',
        ttl: 600,
        line: '默认',
        status: 'active',
        syncedAt: nowIso(-1200),
      },
    ],
  }

  const endpoints: HostnameEndpoint[] = [
    {
      id: 'ep-ops-web',
      fqdn: 'ops-demo.dev',
      registeredDomainId: 'dom-ops-demo',
      recordType: 'A',
      expectedValue: '203.0.113.10',
      observedValue: '203.0.113.10',
      dnsMatch: true,
      observedFrom: '主控节点',
      observedAt: nowIso(-120),
      singlePointDisclaimer: '主控单点观测',
      tlsStatus: 'valid',
      tlsIssuer: "Let's Encrypt E6",
      tlsExpiresAt: nowIso(86400 * 88),
      tlsDaysLeft: 88,
      httpStatus: 200,
      httpLatencyMs: 38,
      endpointHealth: 'ok',
      linkedServiceId: 'svc-edge-gateway',
      linkedHostId: 'host-hk-edge-01',
      linkedNginxSiteId: 'nginx-hk-web',
    },
    {
      id: 'ep-ops-api',
      fqdn: 'api.ops-demo.dev',
      registeredDomainId: 'dom-ops-demo',
      recordType: 'A',
      expectedValue: '203.0.113.10',
      observedValue: '203.0.113.10',
      dnsMatch: true,
      observedFrom: '主控节点',
      observedAt: nowIso(-120),
      singlePointDisclaimer: '主控单点观测',
      tlsStatus: 'valid',
      tlsIssuer: "Let's Encrypt E6",
      tlsExpiresAt: nowIso(86400 * 88),
      tlsDaysLeft: 88,
      httpStatus: 200,
      httpLatencyMs: 46,
      endpointHealth: 'ok',
      linkedServiceId: 'svc-core-api',
      linkedHostId: 'host-hk-edge-01',
      linkedNginxSiteId: 'nginx-hk-api',
    },
    {
      id: 'ep-ops-media',
      fqdn: 'media.ops-demo.dev',
      registeredDomainId: 'dom-ops-demo',
      recordType: 'A',
      expectedValue: '198.51.100.24',
      observedValue: '198.51.100.24',
      dnsMatch: true,
      observedFrom: '主控节点',
      observedAt: nowIso(-120),
      singlePointDisclaimer: '主控单点观测',
      tlsStatus: 'expiring',
      tlsIssuer: "Let's Encrypt R11",
      tlsExpiresAt: nowIso(86400 * 9),
      tlsDaysLeft: 9,
      httpStatus: 200,
      httpLatencyMs: 64,
      endpointHealth: 'degraded',
      diagnosticNote: '控制面已续签通配符新证书（剩 88 天），但线上与探针仍返回 9 天后到期的旧证书（疑似容器内 Nginx 未重载），且关联异步服务 billing-worker 当前已退出。',
      linkedServiceId: 'svc-billing-worker',
      linkedHostId: 'host-sg-app-01',
      linkedNginxSiteId: 'nginx-sg-media',
    },
    {
      id: 'ep-cloud-status',
      fqdn: 'status.demo-cloud.io',
      registeredDomainId: 'dom-demo-cloud',
      recordType: 'A',
      expectedValue: '203.0.113.10',
      observedValue: '203.0.113.10',
      dnsMatch: true,
      observedFrom: '主控节点',
      observedAt: nowIso(-120),
      singlePointDisclaimer: '主控单点观测',
      tlsStatus: 'valid',
      tlsIssuer: "Let's Encrypt R11",
      tlsExpiresAt: nowIso(86400 * 52),
      tlsDaysLeft: 52,
      httpStatus: 200,
      httpLatencyMs: 41,
      endpointHealth: 'ok',
      linkedHostId: 'host-hk-edge-01',
    },
  ]

  const plugins: ApiPluginConfig[] = ALL_REGISTERED_PLUGINS.map((plugin) => ({
    id: plugin.id,
    name: plugin.name,
    shortDesc: plugin.shortDesc,
    category: plugin.category,
    categoryLabel: plugin.categoryLabel,
    contributes: plugin.contributes,
    defaultEnabled: plugin.defaultEnabled,
    enabled: plugin.id === 'bt-panel' || plugin.id === ONE_PANEL_ID ? true : plugin.defaultEnabled,
    disableImpactNote: plugin.disableImpactNote,
    updatedAt: tsNow,
  }))

  const auditLogs: AuditLogEntry[] = [
    {
      id: 'aud-demo-1',
      timestamp: nowIso(-240),
      actor: 'claude-ai',
      hostId: 'host-hk-edge-01',
      targetType: 'claude',
      targetLabel: 'list_hosts',
      action: 'claude_tool_exec',
      result: 'success',
      detail: '只读巡检 3 台纳管主机状态与异常摘要（Claude Code 容器模式）。',
      viaConfirmation: false,
    },
    {
      id: 'aud-demo-2',
      timestamp: nowIso(-780),
      actor: DEMO_ACTOR,
      hostId: 'host-tokyo-db-01',
      targetType: 'systemd',
      targetLabel: 'postgresql@16.service',
      action: 'systemd_reload',
      result: 'blocked',
      detail: '主机 tokyo-db-01 已断联，已拒绝执行写操作。',
      viaConfirmation: true,
    },
    {
      id: 'aud-demo-3',
      timestamp: nowIso(-1500),
      actor: DEMO_ACTOR,
      hostId: 'host-hk-edge-01',
      targetType: 'nginx',
      targetLabel: 'ops-demo.dev',
      action: 'nginx_reload',
      result: 'success',
      detail: '经统一确认弹窗校验 nginx -t 通过后平滑重载配置。',
      viaConfirmation: true,
    },
    {
      id: 'aud-demo-4',
      timestamp: nowIso(-3200),
      actor: DEMO_ACTOR,
      targetType: 'domain',
      targetLabel: 'ops-demo.dev',
      action: 'dns_sync',
      result: 'success',
      detail: '从 Cloudflare · demo-edge、Aliyun · demo-cn、腾讯云 · demo-tc 与 DNSPod · demo-legacy 同步 4 个注册域与 10 条权威解析记录。',
      viaConfirmation: false,
    },
  ]

  const claudeConfig: ClaudeConfigDTO = {
    configured: true,
    runtimeMode: 'claude-code',
    apiFormat: 'anthropic',
    runnerOnline: true,
    runnerCliVersion: '2.1.335 (Claude Code)',
    baseUrl: 'https://api.relay.example.com',
    apiKeyMasked: 'sk-demo-...8f2a',
    hasApiKey: true,
    authHeaderMode: 'x-api-key',
    defaultModel: '',
    customModels: ['claude-sonnet-4-6', 'claude-opus-4-6'],
    thinkingEffort: 'medium',
    showThinking: true,
    maxTokens: CLAUDE_DEFAULTS.maxTokens,
    maxToolSteps: CLAUDE_DEFAULTS.maxToolSteps,
    timeoutSec: CLAUDE_DEFAULTS.timeoutSec,
    customSystemPrompt:
      '排查时优先汇总根因结论与影响范围；涉及 sg-app-01 变更前务必给出清晰的 Diff 与回滚说明。',
    kernelSystemPrompt:
      '【内置安全规则】1) 禁止修改或停止 sshd / ohp-* 核心服务及访问 /etc/ohp/ 密钥目录；2) 断联主机禁止写操作；3) 开启全局急停后仅允许只读排查；4) 所有写操作自动备份并记录操作日志。',
    globalWriteKillSwitch: false,
    updatedAt: tsRecent,
  }

  const claudePolicies: Record<string, ClaudeHostPolicyDTO> = {
    'host-hk-edge-01': {
      hostId: 'host-hk-edge-01',
      hostName: 'hk-edge-01',
      hostStatus: 'online',
      permissionTier: 'full_access',
      debugShellEnabled: true,
      debugShellActive: true,
      debugShellRemainingSec: 0,
      hostNote: '香港边缘网关：允许自动修复与 SSH 调试命令。',
      updatedAt: tsRecent,
    },
    'host-sg-app-01': {
      hostId: 'host-sg-app-01',
      hostName: 'sg-app-01',
      hostStatus: 'online',
      permissionTier: 'confirm_write',
      debugShellEnabled: false,
      debugShellActive: false,
      debugShellRemainingSec: 0,
      hostNote: '新加坡应用节点：写操作（如重启 billing-worker）须经 Diff 写前审批。',
      updatedAt: tsRecent,
    },
    'host-tokyo-db-01': {
      hostId: 'host-tokyo-db-01',
      hostName: 'tokyo-db-01',
      hostStatus: 'disconnected',
      permissionTier: 'read_only',
      debugShellEnabled: false,
      debugShellActive: false,
      debugShellRemainingSec: 0,
      hostNote: '东京主库节点：仅只读权限，当前探针断联已自动冻结写操作。',
      updatedAt: tsOld,
    },
  }

  const welcomeSessionId = 'sess-demo-welcome'
  const welcomeSession: ClaudeSessionDetailDTO = {
    id: welcomeSessionId,
    title: '全站巡检与异常定位（演示会话）',
    scopeType: 'global',
    scopeLabel: '全局运维视角',
    scopeSublabel: '全部服务器 · 服务 · 域名资产',
    scopeRoutePath: '/',
    model: 'claude-sonnet-4-6',
    thinkingEffort: 'medium',
    cliSessionId: 'demo-cli-8f2a19c0-4b3e',
    lastContextTokens: 12740,
    messageCount: 2,
    toolCallCount: 1,
    totalInputTokens: 12740,
    totalOutputTokens: 486,
    createdAt: nowIso(-600),
    updatedAt: nowIso(-580),
    pendingApprovals: [],
    messages: [
      {
        id: 'msg-demo-u1',
        sessionId: welcomeSessionId,
        role: 'user',
        content: '汇总当前所有纳管主机的实时状态与待处理异常',
        toolCalls: [],
        status: 'done',
        createdAt: nowIso(-600),
      },
      {
        id: 'msg-demo-a1',
        sessionId: welcomeSessionId,
        role: 'assistant',
        thinkingText:
          '先通过只读工具 list_hosts 拉取全部纳管主机的探针心跳、资源水位与异常列表，再按优先级汇总为表格并给出下一步建议。',
        content: `已完成全站 3 台主机的只读巡检，当前有 **2 项活跃异常** 与 **1 台断联主机**：

| 主机 | 状态 | AI 授权 | 关键指标 | 待处理项 |
| --- | --- | --- | --- | --- |
| \`hk-edge-01\` | 在线 | 全授权 | CPU 24.6% · 磁盘 48.2% | 无异常，边缘反代与宝塔站点正常 |
| \`sg-app-01\` | 在线 | 审批写 | CPU 54.2% · \`/data\` **88.4%** | **\`billing-worker\` 容器 Exit 137**、\`/data\` 高水位 |
| \`tokyo-db-01\` | 断联 (27m) | 只读 | 已断联 | \`postgresql@16\` 复制延迟（断联前，写操作已暂停） |

### 推荐下一步（可直接在本窗口体验）
1. 输入 **「帮我重启 sg-app-01 的 billing-worker 容器」** — 体验 **红/绿 Diff 写前审批 + 悬浮实时终端直播**。
2. 输入 **「帮我打开 Web SSH 终端排查磁盘」** — 体验 **一键跳转交互式模拟终端**。
3. 点击上方 **` + '`压缩`' + `** 按钮 — 体验 **Claude Code 原生 \`/compact\` 上下文压缩**。`,
        toolCalls: [
          {
            id: 'tc-demo-1',
            toolName: 'list_hosts',
            category: 'read',
            executionMode: 'api',
            summary: '拉取全部 3 台纳管主机实时状态与异常摘要',
            status: 'success',
            output:
              '{"hosts":[{"id":"host-hk-edge-01","status":"online","anomalies":0},{"id":"host-sg-app-01","status":"online","anomalies":2},{"id":"host-tokyo-db-01","status":"disconnected","anomalies":1}]}',
            durationMs: 42,
            textOffset: 0,
            startedAt: nowIso(-598),
            finishedAt: nowIso(-598),
          },
        ],
        status: 'done',
        model: 'claude-sonnet-4-6',
        thinkingEffort: 'medium',
        inputTokens: 12740,
        outputTokens: 486,
        createdAt: nowIso(-598),
      },
    ],
  }

  return {
    hosts,
    hostDetails,
    btOverviews,
    sshConfigs,
    credentials,
    projects,
    services,
    domains,
    endpoints,
    dnsAccounts,
    dnsCertRefs,
    acmeAccounts,
    managedCertificates,
    certificateDeployTargets,
    certificateRuns,
    dnsRecordsByDomain,
    plugins,
    pluginSettings: {
      [`${ONE_PANEL_ID}:host-sg-app-01`]: {
        pluginId: ONE_PANEL_ID,
        scopeHostId: 'host-sg-app-01',
        configured: true,
        settings: {},
        config: { panelUrl: 'https://panel.example.test', apiVersion: 'v2' },
        secretsMasked: { apiKey: '••••（仅演示）' },
        updatedBy: DEMO_ACTOR,
        updatedAt: tsRecent,
      },
      'domains:global': {
        pluginId: 'domains',
        scopeHostId: 'global',
        configured: true,
        settings: { autoSyncIntervalMin: '30' },
        config: { autoSyncIntervalMin: '30' },
        secretsMasked: {},
        updatedBy: DEMO_ACTOR,
        updatedAt: tsRecent,
      },
    },
    onePanelBindingRevisions: {},
    onePanelCatalogs: {},
    auditLogs,
    claudeConfig,
    claudePolicies,
    claudeToolPolicyOverrides: {},
    claudeCommandRules: createInitialDemoCommandRules(tsRecent),
    claudeSessions: {
      [welcomeSessionId]: welcomeSession,
    },
    composeFiles: {
      'host-hk-edge-01:ops-edge': `services:
  edge-nginx:
    image: nginx:1.27-alpine
    restart: unless-stopped
    ports:
      - "80:80"
      - "443:443"
  core-api:
    image: ghcr.io/ops-demo/core-api:v2.4.1
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:8080"
  redis-cache:
    image: redis:7.4-alpine
    restart: unless-stopped
`,
      'host-sg-app-01:ops-app': `services:
  core-api:
    image: ghcr.io/ops-demo/core-api:v2.4.1
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:8080"
  billing-worker:
    image: ghcr.io/ops-demo/billing-worker:v1.9.3
    restart: unless-stopped
    deploy:
      resources:
        limits:
          memory: 512M
`,
    },
    systemdUnitFiles: {
      'host-hk-edge-01:nginx.service': `[Unit]
Description=A high performance web server and a reverse proxy server
After=network-online.target

[Service]
Type=forking
ExecStartPre=/usr/sbin/nginx -t -q
ExecStart=/usr/sbin/nginx -g 'daemon on; master_process on;'
ExecReload=/usr/sbin/nginx -g 'daemon on; master_process on;' -s reload

[Install]
WantedBy=multi-user.target
`,
    },
  }
}

const ONE_PANEL_DEMO_APPS: OnePanelApp[] = [
  { id: 1, name: 'edge-openresty', appKey: 'openresty', openRestyResponsive: true },
  { id: 2, name: 'cache-redis', appKey: 'redis' },
]
const ONE_PANEL_DEMO_SITES: OnePanelWebsite[] = [
  { id: 1, primaryDomain: 'docs.example.test', alias: '文档站', type: 'static', status: 'Running', protocol: 'HTTPS' },
  { id: 2, primaryDomain: 'preview.example.test', alias: '预览站', type: 'proxy', status: 'Stopped', protocol: 'HTTP' },
  { id: 3, primaryDomain: 'tcp.example.test', alias: '四层代理示例', type: 'stream', status: 'Running', protocol: 'TCP' },
]
const ONE_PANEL_DEMO_JOBS: OnePanelCronjob[] = [
  { id: 1, name: '站点每日备份', type: 'website', spec: '0 2 * * *', status: 'Enable', lastRecordTime: '2026-12-06 02:00:00', lastRecordStatus: 'Success' },
  { id: 2, name: '每周检查', type: 'shell', spec: '0 9 * * 1', status: 'Disable', lastRecordTime: '2026-12-01 09:00:00', lastRecordStatus: 'Failed' },
]
const ONE_PANEL_DEMO_RUNS: Record<number, OnePanelCronjobRun[]> = {
  1: [{ id: 1, startTime: '2026-12-06 02:00:00', status: 'Success' }, { id: 2, startTime: '2026-12-05 02:00:00', status: 'Failed' }],
  2: [{ id: 3, startTime: '2026-12-01 09:00:00', status: 'Failed' }],
}
const ONE_PANEL_DEMO_BACKUPS: OnePanelBackupRecord[] = [
  { id: 1, createdAt: '2026-12-06T02:00:00Z', fileName: 'docs-2026-12-06.tar.gz', source: 'LOCAL', status: 'Success' },
]
const ONE_PANEL_DEMO_SSLS: OnePanelSSLCertMetadata[] = [
  {
    id: 12,
    primaryDomain: 'docs.example.test',
    domains: ['docs.example.test', '*.ops-demo.dev'],
    provider: 'manual',
    issuer: "Let's Encrypt E6",
    organization: "Let's Encrypt",
    status: 'ready',
    startDate: '2026-11-18T00:00:00Z',
    expireDate: '2027-02-16T00:00:00Z',
    description: 'OH Pilot 自动托管（同步关联站点）',
    autoRenew: false,
  },
  {
    id: 15,
    primaryDomain: 'preview.example.test',
    domains: ['preview.example.test'],
    provider: 'manual',
    issuer: 'ZeroSSL ECC Domain Secure Site CA',
    organization: 'ZeroSSL',
    status: 'ready',
    startDate: '2026-10-01T00:00:00Z',
    expireDate: '2026-12-30T00:00:00Z',
    description: '预览站点证书',
    autoRenew: false,
  },
]
const ONE_PANEL_DEMO_DOMAINS: Record<number, OnePanelDomain[]> = {
  1: [
    { id: 1, domain: 'docs.example.test', port: 443, ssl: true },
    { id: 2, domain: 'docs.example.test', port: 8443, ssl: true },
    { id: 3, domain: 'www.docs.example.test', port: 80, ssl: false },
  ],
  2: [],
  3: [],
}

// Demo edits survive a refresh within the same tab; a new tab/visit starts from the seed data.
const DEMO_STATE_KEY = 'ohp-demo-state-v2'

function loadDemoState(): DemoState {
  const initial = createInitialDemoState()
  try {
    const saved = JSON.parse(sessionStorage.getItem(DEMO_STATE_KEY) || 'null') as {
      seq?: number
      state?: DemoState
    } | null
    // 兼容已有演示会话，不覆盖曾经保存或删除过的主机绑定。
    if (saved?.state) {
      saved.state.onePanelCatalogs ??= {}
      saved.state.onePanelBindingRevisions ??= {}
    }
    // shortcut: only top-level keys are checked, bump DEMO_STATE_KEY when the seed shape changes deeper.
    if (saved?.state && Object.keys(initial).every((k) => k in saved.state!)) {
      seqCounter = Math.max(seqCounter, saved.seq ?? 0)
      const savedPluginIds = new Set(saved.state.plugins.map((plugin) => plugin.id))
      saved.state.plugins.push(...initial.plugins.filter((plugin) => !savedPluginIds.has(plugin.id)))
      for (const [key, dto] of Object.entries(saved.state.pluginSettings)) {
        if (!key.startsWith(`${ONE_PANEL_ID}:`)) continue
        const url = dto.config.panelUrl
        if (url !== undefined && !validDemoPanelUrl(url)) {
          delete dto.config.panelUrl
          delete saved.state.onePanelBindingRevisions[key]
        }
      }
      return saved.state
    }
  } catch {
    // unreadable storage: fall back to seed data
  }
  return initial
}

let state: DemoState = loadDemoState()

if (typeof window !== 'undefined') {
  window.addEventListener('pagehide', () => {
    try {
      sessionStorage.setItem(DEMO_STATE_KEY, JSON.stringify({ seq: seqCounter, state }))
    } catch {
      // storage full/blocked: demo just resets on refresh as before
    }
  })
}

export function resetDemoState(): void {
  for (const [, cancel] of activeRunCancelers) {
    try {
      cancel()
    } catch {
      // ignore
    }
  }
  activeRunCancelers.clear()
  for (const [, waiter] of activeApprovalWaiters) {
    waiter.resolve('cancelled')
  }
  activeApprovalWaiters.clear()
  if (demoUpgradeTimer) {
    clearTimeout(demoUpgradeTimer)
    demoUpgradeTimer = null
  }
  demoMasterVersion = DEMO_INITIAL_MASTER_VERSION
  demoMetricRetentionDays = 30
  demoMetricRetentionSource = 'env'
  demoMetricSnapshotRows = 42860
  state = createInitialDemoState()
  if (typeof sessionStorage !== 'undefined') {
    try {
      sessionStorage.removeItem(DEMO_STATE_KEY)
    } catch {
      // ignore
    }
  }
}

function clone<T>(val: T): T {
  return JSON.parse(JSON.stringify(val)) as T
}

function validDemoPanelUrl(value: unknown): value is string {
  return typeof value === 'string' && (!value.trim() || normalizePanelUrl(value) !== null)
}

function getDemoOnePanelCatalog(hostId: string): OnePanelDemoCatalog {
  return state.onePanelCatalogs[hostId] ??= {
    apps: clone(ONE_PANEL_DEMO_APPS), websites: clone(ONE_PANEL_DEMO_SITES),
    tasks: clone(ONE_PANEL_DEMO_JOBS), runs: clone(ONE_PANEL_DEMO_RUNS),
    firewall: clone(DEMO_ONE_PANEL_FIREWALL), databaseBackups: {},
  }
}

function isPluginEnabled(pluginId: PluginId): boolean {
  const found = state.plugins.find((p) => p.id === pluginId)
  return found ? found.enabled : true
}

function recordAudit(entry: Omit<AuditLogEntry, 'id' | 'timestamp'>): AuditLogEntry {
  const created: AuditLogEntry = {
    ...entry,
    id: nextId('aud'),
    timestamp: nowIso(),
  }
  state.auditLogs = [created, ...state.auditLogs].slice(0, 200)
  return created
}

function parseJsonBody(body?: BodyInit | null): Record<string, unknown> {
  if (typeof body !== 'string' || !body.trim()) return {}
  try {
    const parsed = JSON.parse(body)
    return parsed && typeof parsed === 'object' ? (parsed as Record<string, unknown>) : {}
  } catch {
    return {}
  }
}

function makeResponse<T>(
  status: number,
  data: unknown,
  url: string,
  acceptStatuses?: number[],
): { status: number; data: T } {
  const accepted =
    (status >= 200 && status < 300) ||
    (Array.isArray(acceptStatuses) && acceptStatuses.includes(status))
  if (!accepted) {
    const msg =
      data && typeof data === 'object' && typeof (data as { message?: unknown }).message === 'string'
        ? (data as { message: string }).message
        : data && typeof data === 'object' && typeof (data as { error?: unknown }).error === 'string'
          ? (data as { error: string }).error
          : `HTTP ${status} (${url})`
    throw new ApiError(msg, status, data)
  }
  return { status, data: clone(data) as T }
}

function toSessionSummary(detail: ClaudeSessionDetailDTO): ClaudeSessionSummaryDTO {
  const { messages: _m, pendingApprovals: _p, ...summary } = detail
  return clone(summary)
}

function recoverBillingWorkerOnSg(): void {
  const detail = state.hostDetails['host-sg-app-01']
  if (detail) {
    const ctr = detail.dockerContainers.find((c) => c.id === 'ctr-sg-billing-worker')
    if (ctr) {
      ctr.state = 'running'
      ctr.health = 'healthy'
      ctr.cpuPct = 4.6
      ctr.memMb = 214
      ctr.startedAt = nowIso()
      ctr.recentLogs = [
        ...ctr.recentLogs,
        `${nowIso()} INFO billing-worker started cleanly (memory limit OK, queue connected)`,
      ]
    }
  }
  const host = state.hosts.find((h) => h.id === 'host-sg-app-01')
  if (host) {
    host.anomalies = host.anomalies.filter((a) => a.id !== 'anom-sg-billing-exited')
  }
  const svc = state.services.find((s) => s.id === 'svc-billing-worker')
  if (svc) {
    svc.runtimeRollupStatus = 'healthy'
    svc.entryCheck = {
      status: 'ok',
      url: 'https://media.ops-demo.dev/worker/health',
      httpCode: 200,
      latencyMs: 28,
      checkedAt: nowIso(),
    }
    for (const inst of svc.instances) {
      if (inst.targetObjectId === 'ctr-sg-billing-worker') {
        inst.status = 'running'
        inst.updatedAt = nowIso()
        inst.note = '已恢复运行'
      }
    }
  }
}

function findHost(hostId: string): ServerNode | undefined {
  return state.hosts.find((h) => h.id === hostId)
}

function handleHostAction<T>(
  hostId: string,
  body: HostActionRequest,
  url: string,
  accept?: number[],
): { status: number; data: T } {
  const host = findHost(hostId)
  if (!host) {
    return makeResponse<T>(404, { error: `主机 ${hostId} 不存在` }, url, accept)
  }
  if (host.probeStatus === 'disconnected') {
    const auditLog = recordAudit({
      actor: body.actor || DEMO_ACTOR,
      hostId,
      targetType: body.targetType,
      targetLabel: body.targetLabel,
      action: body.actionCode || body.action || 'host_action',
      result: 'blocked',
      detail: `主机 ${host.name} 已断联，已阻止本次写操作。`,
      viaConfirmation: Boolean(body.viaConfirmation),
    })
    return makeResponse<T>(
      409,
      {
        ok: false,
        result: 'blocked',
        message: `主机 ${host.name} 探针已断联，暂不支持执行写操作。`,
        auditLog,
      },
      url,
      accept,
    )
  }

  // Apply realistic in-memory side effects for interactive Demo actions
  if (
    hostId === 'host-sg-app-01' &&
    body.targetType === 'docker' &&
    (body.targetObjectId === 'ctr-sg-billing-worker' || body.targetLabel === 'billing-worker') &&
    (body.actionCode === 'docker_restart' || body.actionCode === 'docker_start')
  ) {
    recoverBillingWorkerOnSg()
  } else if (body.targetType === 'docker' && body.targetObjectId) {
    const detail = state.hostDetails[hostId]
    const ctr = detail?.dockerContainers.find(
      (c) => c.id === body.targetObjectId || c.name === body.targetLabel,
    )
    if (ctr) {
      if (body.actionCode === 'docker_stop') {
        ctr.state = 'exited'
        ctr.health = 'none'
        ctr.cpuPct = 0
        ctr.memMb = 0
      } else if (body.actionCode === 'docker_restart' || body.actionCode === 'docker_start') {
        ctr.state = 'running'
        ctr.health = 'healthy'
        ctr.startedAt = nowIso()
      }
    }
  } else if (body.targetType === 'firewall' && body.targetObjectId) {
    const detail = state.hostDetails[hostId]
    const rule = detail?.firewallRules.find((r) => r.id === body.targetObjectId)
    if (rule) {
      rule.enabled = !rule.enabled
    }
  }

  const auditLog = recordAudit({
    actor: body.actor || DEMO_ACTOR,
    hostId,
    targetType: body.targetType,
    targetLabel: body.targetLabel,
    action: body.actionCode || body.action || 'host_action',
    result: 'success',
    detail: `演示模式已在 ${host.name} 执行 ${body.actionCode || '操作'}（目标：${body.targetLabel}）。`,
    viaConfirmation: Boolean(body.viaConfirmation),
  })

  return makeResponse<T>(
    200,
    {
      ok: true,
      result: 'success',
      message: `已在 ${host.name} 执行 ${body.targetLabel} 操作（演示环境）。`,
      output: `[demo-ssh] ${host.name}: ${body.actionCode || 'action'} ${body.targetLabel} -> OK`,
      auditLog,
    },
    url,
    accept,
  )
}

/* ============================================================================
 * Main REST Interceptor (routed from src/lib/http.ts when VITE_DEMO_MODE=true)
 * ========================================================================== */

export async function handleDemoApiRequest<T>(
  rawUrl: string,
  options: RequestJsonOptions = {},
): Promise<{ status: number; data: T }> {
  // Subtle realistic tick so loading spinners feel natural without slowing UX
  await new Promise((resolve) => setTimeout(resolve, 45))

  const method = (options.method ?? 'GET').toUpperCase()
  const parsedUrl = new URL(rawUrl, 'http://demo.local')
  const pathname = parsedUrl.pathname
  const qs = parsedUrl.searchParams
  const body = parseJsonBody(options.body)
  const accept = options.acceptStatuses

  // 1. Auth & Health & Kernel Info
  if (pathname === '/api/v1/auth/status' && method === 'GET') {
    return makeResponse(200, { authEnabled: false, authenticated: true }, rawUrl, accept)
  }
  if (pathname === '/api/v1/auth/login' && method === 'POST') {
    return makeResponse(200, { ok: true, authenticated: true }, rawUrl, accept)
  }
  if (pathname === '/api/v1/auth/logout' && method === 'POST') {
    return makeResponse(200, { ok: true }, rawUrl, accept)
  }
  if (pathname === '/api/v1/health' && method === 'GET') {
    return makeResponse(
      200,
      { status: 'ok', version: demoMasterVersion, serverTime: nowIso(), dbStatus: 'demo-memory' },
      rawUrl,
      accept,
    )
  }
  if (pathname === '/api/v1/kernel/info' && method === 'GET') {
    const tableBytes = demoMetricSnapshotRows * 456
    const info: KernelInfoResponse = {
      version: demoMasterVersion,
      masterPublicKey: DEMO_MASTER_PUBKEY,
      addPubkeyCommand: `mkdir -p ~/.ssh && chmod 700 ~/.ssh && echo '${DEMO_MASTER_PUBKEY}' >> ~/.ssh/authorized_keys`,
      staleThresholdSec: 60,
      disconnectThresholdSec: 180,
      reportIntervalSec: 10,
      availableArtifacts: ['linux-amd64', 'linux-arm64'],
      listenAddr: '127.0.0.1:18090',
      defaultProbeServerUrl: 'https://demo.ops-demo.dev:19114',
      metricRetentionDays: demoMetricRetentionDays,
      metricRetentionSource: demoMetricRetentionSource,
      envMetricRetentionDays: 30,
      databaseSizeBytes: tableBytes + 11 * 1024 * 1024,
      metricTableSizeBytes: tableBytes,
      metricSnapshotRows: demoMetricSnapshotRows,
    }
    return makeResponse(200, info, rawUrl, accept)
  }
  if (pathname === '/api/v1/system/metrics/retention' && method === 'PUT') {
    const days = Number(body.retentionDays)
    if (!Number.isInteger(days) || days < 0 || days > 3650) {
      return makeResponse(400, { error: '历史采样保留天数需在 0 到 3650 之间（0 表示不自动清理）' }, rawUrl, accept)
    }
    demoMetricRetentionDays = days
    demoMetricRetentionSource = 'db'
    const auditLog = recordAudit({
      actor: String(body.actor || DEMO_ACTOR),
      targetType: 'system',
      targetLabel: '历史采样保留策略',
      action: 'metric_retention_update',
      result: 'success',
      detail: days === 0
        ? '已关闭历史采样自动清理（保留天数设为 0）。'
        : `已将历史采样保留天数更新为 ${days} 天（演示模式）。`,
      viaConfirmation: true,
    })
    return makeResponse(200, {
      ok: true,
      metricRetentionDays: demoMetricRetentionDays,
      metricRetentionSource: demoMetricRetentionSource,
      envMetricRetentionDays: 30,
      auditLog,
    }, rawUrl, accept)
  }
  if (pathname === '/api/v1/system/metrics/prune' && method === 'POST') {
    if (!body.viaConfirmation) {
      return makeResponse(400, { error: '执行清理过期历史采样前需要完成二次确认' }, rawUrl, accept)
    }
    if (demoMetricRetentionDays <= 0) {
      return makeResponse(400, { error: '当前已关闭自动清理（保留天数为 0），请先设置保留天数后再执行清理' }, rawUrl, accept)
    }
    const targetKeep = Math.min(demoMetricSnapshotRows, Math.max(3, demoMetricRetentionDays * 3 * 240))
    const deletedRows = Math.max(0, demoMetricSnapshotRows - targetKeep)
    demoMetricSnapshotRows -= deletedRows
    const tableBytes = demoMetricSnapshotRows * 456
    const auditLog = recordAudit({
      actor: String(body.actor || DEMO_ACTOR),
      targetType: 'system',
      targetLabel: '历史采样数据',
      action: 'metric_snapshots_prune',
      result: 'success',
      detail: `已清理 ${deletedRows} 条超过 ${demoMetricRetentionDays} 天的过期历史采样（演示模式），当前剩余 ${demoMetricSnapshotRows} 条。`,
      viaConfirmation: true,
    })
    return makeResponse(200, {
      ok: true,
      deletedRows,
      retentionDays: demoMetricRetentionDays,
      databaseSizeBytes: tableBytes + 11 * 1024 * 1024,
      metricTableSizeBytes: tableBytes,
      metricSnapshotRows: demoMetricSnapshotRows,
      auditLog,
    }, rawUrl, accept)
  }
  if (pathname === '/api/v1/system/update-check' && method === 'GET') {
    const outdatedProbeHosts: OutdatedProbeHostDTO[] = state.hosts
      .filter((h) => !h.probeVersion.includes(DEMO_EMBEDDED_PROBE_VERSION))
      .map((h) => {
        const ssh = state.sshConfigs[h.id]
        return {
          hostId: h.id,
          hostName: h.name,
          currentVersion: h.probeVersion || 'unknown',
          targetVersion: DEMO_EMBEDDED_PROBE_VERSION,
          probeStatus: h.probeStatus,
          sshConfigured: Boolean(ssh?.sshHost && h.probeStatus !== 'disconnected'),
          manualCommand:
            "curl -fsSL https://demo.ops-demo.dev:19114/api/v1/install-probe.sh | sudo bash -s -- --upgrade-only",
        }
      })

    const hasUpdate = demoMasterVersion !== DEMO_LATEST_MASTER_VERSION
    const resp: SystemUpdateCheckResponse = {
      currentVersion: demoMasterVersion,
      latestVersion: DEMO_LATEST_MASTER_VERSION,
      latestTag: `v${DEMO_LATEST_MASTER_VERSION}`,
      hasUpdate,
      releaseTitle: `One-Host Pilot v${DEMO_LATEST_MASTER_VERSION}`,
      releaseUrl: `https://github.com/zhuandiliba/one-host-pilot/releases/tag/v${DEMO_LATEST_MASTER_VERSION}`,
      releaseNotes:
        '- 新增「自动证书（certificates）」插件：支持共享 DNS 凭据池、多 CA ACME DNS-01 自动签发续期、CNAME 验证委派与受管主机文件 / 1Panel / 宝塔多目标安全下发\n- 新增只读脱敏 AI 工具 `list_certificates`（共 35 项工具）与控制面/只读 TLS 观测漂移对照\n- 探针升级至 v0.3.3（只读采集 Nginx 证书/私钥路径字符串，绝不读私钥），安装脚本支持 `--ssh-pubkey` 一键写入主控公钥并增强 SSH 连通诊断',
      publishedAt: nowIso(-7200),
      checkedAt: nowIso(),
      canSelfUpgrade: true,
      selfUpgradeHostId: 'host-hk-edge-01',
      selfUpgradeHostName: 'hk-edge-01',
      composeWorkdir: '/opt/one-host-pilot',
      runningServices: ['ohp-api', 'ohp-web'],
      manualCommand:
        'cd /opt/one-host-pilot && docker compose pull ohp-api ohp-web && docker compose up -d --no-deps ohp-api ohp-web',
      embeddedProbeVersion: DEMO_EMBEDDED_PROBE_VERSION,
      outdatedProbeHosts,
    }
    return makeResponse(200, resp, rawUrl, accept)
  }
  if (pathname === '/api/v1/system/self-upgrade' && method === 'POST') {
    if (!body.viaConfirmation) {
      return makeResponse(
        400,
        { error: '系统自更新属于高风险变更，必须经过显式二次确认。' },
        rawUrl,
        accept,
      )
    }
    const targetVer = String(body.targetTag || DEMO_LATEST_MASTER_VERSION).replace(/^v/i, '')
    const auditLog = recordAudit({
      actor: String(body.actor || DEMO_ACTOR),
      hostId: 'host-hk-edge-01',
      targetType: 'system',
      targetLabel: 'ohp-control-plane',
      action: 'system_self_upgrade',
      result: 'success',
      detail: `演示模式触发控制面一键更新（v${demoMasterVersion} → v${targetVer}），已快照旧镜像并在后台切换容器。`,
      viaConfirmation: true,
    })
    if (demoUpgradeTimer) clearTimeout(demoUpgradeTimer)
    demoUpgradeTimer = setTimeout(() => {
      demoMasterVersion = targetVer || DEMO_LATEST_MASTER_VERSION
      demoUpgradeTimer = null
    }, 1500)
    const resp: SystemSelfUpgradeResponse = {
      ok: true,
      stage: 'restarting',
      targetVersion: targetVer,
      hostId: 'host-hk-edge-01',
      composeDir: '/opt/one-host-pilot',
      services: ['ohp-api', 'ohp-web'],
      logPath: '/tmp/ohp-self-upgrade.log',
      message: '演示模式：新版镜像已拉取完成，宿主机正在后台重建容器，请等待健康检查通过…',
      output: [
        '[demo] snapshotting rollback images: ohp-rollback/ohp-api:prev, ohp-rollback/ohp-web:prev',
        '[demo] docker compose pull ohp-api ohp-web',
        `[+] Pulling ghcr.io/zhuandiliba/one-host-pilot-api:${targetVer} ... done`,
        `[+] Pulling ghcr.io/zhuandiliba/one-host-pilot-web:${targetVer} ... done`,
        '[demo] detached apply job scheduled via systemd-run (auto-rollback armed)',
      ].join('\n'),
      manualCommand:
        'cd /opt/one-host-pilot && docker compose pull ohp-api ohp-web && docker compose up -d --no-deps ohp-api ohp-web',
      auditLog,
    }
    return makeResponse(200, resp, rawUrl, accept)
  }

  // 2. Plugins & Plugin Settings
  if (pathname === '/api/v1/plugins' && method === 'GET') {
    return makeResponse(200, state.plugins, rawUrl, accept)
  }
  const pluginMatch = pathname.match(/^\/api\/v1\/plugins\/([^/]+)$/)
  if (pluginMatch && method === 'PATCH') {
    const pid = decodeURIComponent(pluginMatch[1]!) as PluginId
    const plugin = state.plugins.find((p) => p.id === pid)
    if (!plugin) return makeResponse(404, { error: '插件不存在' }, rawUrl, accept)
    plugin.enabled = Boolean(body.enabled)
    plugin.updatedAt = nowIso()
    recordAudit({
      actor: String(body.actor || DEMO_ACTOR),
      targetType: 'plugin',
      targetLabel: plugin.name,
      action: plugin.enabled ? 'plugin_enable' : 'plugin_disable',
      result: 'success',
      detail: `演示模式已${plugin.enabled ? '启用' : '停用'}插件「${plugin.name}」。`,
      viaConfirmation: false,
    })
    return makeResponse(200, plugin, rawUrl, accept)
  }
  const pluginSettingsMatch = pathname.match(/^\/api\/v1\/plugins\/([^/]+)\/settings$/)
  if (pluginSettingsMatch) {
    const pid = decodeURIComponent(pluginSettingsMatch[1]!)
    const plugin = state.plugins.find((p) => p.id === pid)
    if (!plugin) {
      return makeResponse(404, { error: '插件不存在' }, rawUrl, accept)
    }
    const explicitHostId = qs.get('hostId')?.trim()
    if (pid === ONE_PANEL_ID && (qs.getAll('hostId').length !== 1 || !explicitHostId ||
        new TextEncoder().encode(explicitHostId).byteLength > 128 || explicitHostId.includes('..') || /[/\\ \t\r\n]/.test(explicitHostId))) {
      return makeResponse(400, { error: '1Panel 配置需要显式指定有效的 hostId。' }, rawUrl, accept)
    }
    const scopeHostId = explicitHostId || 'global'
    const storeKey = `${pid}:${scopeHostId}`

    if (method === 'GET') {
      const existing = state.pluginSettings[storeKey] ?? {
        pluginId: pid,
        scopeHostId,
        configured: false,
        settings: {},
        config: {},
        secretsMasked: {},
        updatedBy: '',
        updatedAt: '',
      }
      return makeResponse(200, existing, rawUrl, accept)
    }
    if (method === 'PUT') {
      const prev = state.pluginSettings[storeKey] ?? {
        pluginId: pid,
        scopeHostId,
        configured: false,
        settings: {},
        config: {},
        secretsMasked: {},
        updatedBy: DEMO_ACTOR,
        updatedAt: nowIso(),
      }
      const incomingSettings =
        body.settings && typeof body.settings === 'object' && !Array.isArray(body.settings)
          ? (body.settings as Record<string, unknown>)
          : undefined
      const incomingConfig =
        body.config && typeof body.config === 'object' && !Array.isArray(body.config)
          ? (body.config as Record<string, string>)
          : undefined
      const nextSecretsMasked = { ...prev.secretsMasked }
      if (Array.isArray(body.clearSecrets)) {
        for (const key of body.clearSecrets) {
          if (typeof key === 'string') delete nextSecretsMasked[key]
        }
      }
      if (body.secrets && typeof body.secrets === 'object' && !Array.isArray(body.secrets)) {
        for (const [k, v] of Object.entries(body.secrets as Record<string, unknown>)) {
          if (typeof v === 'string' && v.trim()) {
            nextSecretsMasked[k] = v.length > 6 ? `${v.slice(0, 2)}***${v.slice(-2)}` : '******'
          }
        }
      }
      const next: PluginSettingsDTO = {
        pluginId: pid,
        scopeHostId,
        configured: true,
        settings: incomingSettings ? { ...incomingSettings } : { ...prev.settings },
        config: { ...(incomingConfig ?? prev.config) },
        secretsMasked: nextSecretsMasked,
        updatedBy: String(body.actor || DEMO_ACTOR),
        updatedAt: nowIso(),
      }
      if (pid === ONE_PANEL_ID) {
        // 与后端一致：明文配置只收连接字段，密钥只收 apiKey，不收额外加密设置。
        const configKeys = ['panelUrl', 'apiVersion', 'keyId', 'panelVersion']
        if (Object.keys(next.config).some((key) => !configKeys.includes(key))) {
          return makeResponse(400, { error: '1Panel 连接配置只接受面板地址、API 代际和 Key ID；API 密钥请填写在密钥字段。' }, rawUrl, accept)
        }
        if (Object.keys(nextSecretsMasked).some((key) => key !== 'apiKey')) {
          return makeResponse(400, { error: '1Panel 只保存一项 API 密钥。' }, rawUrl, accept)
        }
        if (incomingSettings && Object.keys(incomingSettings).length > 0) {
          return makeResponse(400, { error: '1Panel 不接受额外的加密设置，请使用连接配置保存。' }, rawUrl, accept)
        }
        const url = next.config.panelUrl
        if (url !== undefined) {
          if (!validDemoPanelUrl(url)) {
            return makeResponse(400, { error: '请输入不含路径或账户信息的 1Panel HTTP 或 HTTPS 地址。' }, rawUrl, accept)
          }
          next.config.panelUrl = url.trim()
        }
        state.onePanelBindingRevisions[storeKey] = nextId('one-panel-binding')
      }
      state.pluginSettings[storeKey] = next
      const keys = Object.keys(incomingSettings ?? incomingConfig ?? {})
      recordAudit({
        actor: next.updatedBy,
        hostId: scopeHostId,
        targetType: 'plugin',
        targetLabel: pid,
        action: 'plugin_settings_save',
        result: 'success',
        detail: `演示模式已保存插件 ${pid} (${scopeHostId}) 配置${keys.length ? `（键：${keys.join(', ')}）` : ''}。`,
        viaConfirmation: false,
      })
      return makeResponse(200, next, rawUrl, accept)
    }
    if (method === 'DELETE') {
      delete state.pluginSettings[storeKey]
      if (pid === ONE_PANEL_ID) delete state.onePanelBindingRevisions[storeKey]
      recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        hostId: scopeHostId,
        targetType: 'plugin',
        targetLabel: pid,
        action: 'plugin_settings_delete',
        result: 'success',
        detail: `演示模式已删除插件 ${pid} (${scopeHostId}) 配置。`,
        viaConfirmation: false,
      })
      return makeResponse(200, { deleted: true, pluginId: pid, scopeHostId }, rawUrl, accept)
    }
  }

  // 3. Hosts & Host Sub-Resources
  if (pathname === '/api/v1/hosts' && method === 'GET') {
    return makeResponse(200, state.hosts, rawUrl, accept)
  }
  if (pathname === '/api/v1/hosts/register' && method === 'POST') {
    const id = String(body.id || nextId('host')).trim()
    const name = String(body.name || id).trim()
    const node: ServerNode = {
      id,
      name,
      hostname: String(body.hostname || `${name}.ops-demo.dev`),
      region: String(body.region || '演示区域'),
      provider: String(body.provider || 'Demo VPS'),
      os: String(body.os || 'Ubuntu 24.04 LTS'),
      kernel: String(body.kernel || '6.8.0-generic'),
      ip: String(body.ip || '203.0.113.99'),
      role: String(body.role || '演示纳管节点'),
      probeStatus: 'online',
      lastSampleAt: nowIso(),
      lastSampleChangedAt: nowIso(),
      isRepeatedSample: false,
      sampleAgeSec: 2,
      probeVersion: `ohp-probe ${DEMO_EMBEDDED_PROBE_VERSION}`,
      credentialId: `cred-${id}-ed25519`,
      hostedProjectIds: [],
      metrics: {
        cpuPct: 8.4,
        memUsedGb: 1.2,
        memTotalGb: 4,
        load1: 0.15,
        diskMaxPct: 22.0,
        netRxMbps: 1.2,
        netTxMbps: 0.9,
        uptimeDays: 1,
      },
      anomalies: [],
    }
    state.hosts = [...state.hosts, node]
    state.hostDetails[id] = {
      hostId: id,
      sampleHistory: buildSampleHistory(8.4, 30, 1.2, 0.9),
      disks: [
        {
          id: `disk-${id}-root`,
          mountPoint: '/',
          device: '/dev/vda1',
          fsType: 'ext4',
          usedGb: 11.0,
          totalGb: 50,
          usedPct: 22.0,
          inodePct: 8.1,
          isDeduplicatedRealMount: true,
        },
      ],
      dockerContainers: [],
      systemdUnits: [],
      nginxSites: [],
      listeningPorts: [],
      firewallRules: [],
      sshKeys: [],
      sshPolicy: {
        port: 22,
        permitRootLogin: 'prohibit-password',
        passwordAuth: false,
        pubkeyAuth: true,
        maxAuthTries: 4,
        fail2banEnabled: false,
        bannedCount: 0,
      },
      processes: [],
    }
    state.claudePolicies[id] = {
      hostId: id,
      hostName: name,
      hostStatus: 'online',
      permissionTier: 'read_only',
      debugShellEnabled: false,
      debugShellActive: false,
      debugShellRemainingSec: 0,
      hostNote: '',
      updatedAt: nowIso(),
    }
    return makeResponse(
      201,
      { hostId: id, name, credentialId: node.credentialId, token: 'ohp_probe_demo_token_only' },
      rawUrl,
      accept,
    )
  }

  const hostPatchMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)$/)
  if (hostPatchMatch && method === 'PATCH') {
    const hostId = decodeURIComponent(hostPatchMatch[1]!)
    const host = findHost(hostId)
    if (!host) return makeResponse(404, { error: '主机不存在' }, rawUrl, accept)
    if (typeof body.name === 'string' && body.name.trim()) host.name = body.name.trim()
    if (typeof body.region === 'string') host.region = body.region.trim()
    if (typeof body.provider === 'string') host.provider = body.provider.trim()
    if (typeof body.role === 'string') host.role = body.role.trim()
    if (typeof body.ip === 'string') host.ip = body.ip.trim()
    return makeResponse(200, host, rawUrl, accept)
  }

  const hostDetailMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/detail$/)
  if (hostDetailMatch && method === 'GET') {
    const hostId = decodeURIComponent(hostDetailMatch[1]!)
    const host = findHost(hostId)
    const detail = state.hostDetails[hostId]
    if (!host || !detail) return makeResponse(404, { error: '主机不存在' }, rawUrl, accept)
    const hostLogs = state.auditLogs.filter((l) => l.hostId === hostId).slice(0, 50)
    return makeResponse(200, { ...detail, host, auditLogs: hostLogs }, rawUrl, accept)
  }

  const hostActionsMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/actions$/)
  if (hostActionsMatch && method === 'POST') {
    const hostId = decodeURIComponent(hostActionsMatch[1]!)
    return handleHostAction<T>(hostId, body as unknown as HostActionRequest, rawUrl, accept)
  }

  const hostProcessesMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/processes$/)
  if (hostProcessesMatch && method === 'GET') {
    const hostId = decodeURIComponent(hostProcessesMatch[1]!)
    const detail = state.hostDetails[hostId]
    const host = findHost(hostId)
    if (!detail || !host) return makeResponse(404, { error: '主机不存在' }, rawUrl, accept)
    const procs = detail.processes ?? []
    return makeResponse(
      200,
      {
        hostId,
        source: host.probeStatus === 'disconnected' ? 'probe' : 'live',
        totalCount: procs.length,
        runningCount: procs.filter((p) => p.state === 'R').length,
        sleepingCount: procs.filter((p) => p.state === 'S').length,
        zombieCount: 0,
        stoppedCount: 0,
        processes: procs,
        fetchedAt: nowIso(),
        notice:
          host.probeStatus === 'disconnected'
            ? '主机已断联，展示断联前进程快照。'
            : undefined,
      },
      rawUrl,
      accept,
    )
  }

  const hostProcDetailMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/processes\/(\d+)$/)
  if (hostProcDetailMatch && method === 'GET') {
    const hostId = decodeURIComponent(hostProcDetailMatch[1]!)
    const pid = Number(hostProcDetailMatch[2])
    const proc = state.hostDetails[hostId]?.processes?.find((p) => p.pid === pid)
    if (!proc) return makeResponse(404, { error: '进程不存在' }, rawUrl, accept)
    const resp: HostProcessDetail = {
      hostId,
      process: proc,
      parentName: proc.ppid === 1 ? 'systemd' : 'dockerd',
      cwd: proc.name === 'node' ? '/srv/scripts' : '/',
      exe: `/usr/bin/${proc.name}`,
      cgroup: proc.systemdUnit ? `/system.slice/${proc.systemdUnit}` : '/docker',
      openFds: 42,
      envKeys: ['PATH', 'NODE_ENV', 'TZ'],
      children: [],
      fetchedAt: nowIso(),
    }
    return makeResponse(200, resp, rawUrl, accept)
  }

  const hostNetworkLiveMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/network\/live$/)
  if (hostNetworkLiveMatch && method === 'GET') {
    const hostId = decodeURIComponent(hostNetworkLiveMatch[1]!)
    const detail = state.hostDetails[hostId]
    const host = findHost(hostId)
    if (!detail || !host) return makeResponse(404, { error: '主机不存在' }, rawUrl, accept)
    const resp: NetworkLiveResponse = {
      hostId,
      listeningPorts: detail.listeningPorts,
      firewallRules: detail.firewallRules,
      firewallActive: true,
      defaultIncoming: 'deny',
      defaultOutgoing: 'allow',
      source: host.probeStatus === 'disconnected' ? 'probe' : 'live',
      fetchedAt: nowIso(),
    }
    return makeResponse(200, resp, rawUrl, accept)
  }

  const dockerLogsMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/docker\/([^/]+)\/logs$/)
  if (dockerLogsMatch && method === 'GET') {
    const hostId = decodeURIComponent(dockerLogsMatch[1]!)
    const ctrName = decodeURIComponent(dockerLogsMatch[2]!)
    const ctr = state.hostDetails[hostId]?.dockerContainers.find(
      (c) => c.name === ctrName || c.id === ctrName,
    )
    const resp: DockerLogsResponse = {
      hostId,
      container: ctrName,
      tail: Number(qs.get('tail') ?? 100),
      lines: ctr?.recentLogs ?? [`[demo] no logs for ${ctrName}`],
      fetchedAt: nowIso(),
    }
    return makeResponse(200, resp, rawUrl, accept)
  }

  const dockerInspectMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/docker\/([^/]+)\/inspect$/)
  if (dockerInspectMatch && method === 'GET') {
    const hostId = decodeURIComponent(dockerInspectMatch[1]!)
    const ctrName = decodeURIComponent(dockerInspectMatch[2]!)
    const ctr = state.hostDetails[hostId]?.dockerContainers.find(
      (c) => c.name === ctrName || c.id === ctrName,
    )
    if (!ctr) return makeResponse(404, { error: '容器不存在' }, rawUrl, accept)
    const resp: DockerInspectSummary = {
      hostId,
      container: ctr.name,
      id: ctr.id,
      image: ctr.image,
      state: ctr.state,
      status: ctr.state === 'running' ? 'Up 12 days (healthy)' : 'Exited (137) 14 minutes ago',
      startedAt: ctr.startedAt,
      restartCount: ctr.restarts,
      restartPolicy: 'unless-stopped',
      networks: ['ops-demo-net'],
      ports: ctr.ports,
      mounts: [
        { type: 'bind', source: `/opt/${ctr.composeProject || 'app'}/config`, destination: '/etc/app', rw: false },
      ],
      envKeys: ['APP_ENV', 'LOG_LEVEL', 'TZ'],
      composeProject: ctr.composeProject,
      composeService: ctr.composeService || ctr.name,
      composeWorkdir: ctr.composeWorkdir || '/opt/ops-app',
      composeConfigFiles: [`${ctr.composeWorkdir || '/opt/ops-app'}/docker-compose.yml`],
    }
    return makeResponse(200, resp, rawUrl, accept)
  }

  const composeFileMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/docker\/compose\/file$/)
  if (composeFileMatch) {
    const hostId = decodeURIComponent(composeFileMatch[1]!)
    const project = qs.get('project') || 'ops-edge'
    const key = `${hostId}:${project}`
    if (method === 'GET') {
      const content =
        state.composeFiles[key] ??
        `services:\n  ${project}:\n    image: nginx:1.27-alpine\n    restart: unless-stopped\n`
      const resp: ComposeFileResponse = {
        hostId,
        project,
        path: `/opt/${project}/docker-compose.yml`,
        content,
        editable: true,
        backupDir: '/var/backups/ohp/compose',
      }
      return makeResponse(200, resp, rawUrl, accept)
    }
    if (method === 'PUT') {
      const host = findHost(hostId)
      if (host?.probeStatus === 'disconnected') {
        const auditLog = recordAudit({
          actor: String(body.actor || DEMO_ACTOR),
          hostId,
          targetType: 'docker',
          targetLabel: project,
          action: 'compose_update',
          result: 'blocked',
          detail: '断联主机禁止保存 Compose 文件。',
          viaConfirmation: Boolean(body.viaConfirmation),
        })
        return makeResponse(409, { ok: false, message: '主机已断联，禁止写入。', auditLog }, rawUrl, accept)
      }
      state.composeFiles[key] = String(body.content ?? '')
      const auditLog = recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        hostId,
        targetType: 'docker',
        targetLabel: project,
        action: 'compose_update',
        result: 'success',
        detail: `演示模式已保存 ${project} 的 docker-compose.yml 并生成备份。`,
        viaConfirmation: Boolean(body.viaConfirmation),
      })
      return makeResponse(
        200,
        {
          ok: true,
          project,
          path: `/opt/${project}/docker-compose.yml`,
          backupPath: `/var/backups/ohp/compose/${project}.yml.bak`,
          applied: Boolean(body.applyUp),
          message: '演示模式已保存 Compose 配置。',
          auditLog,
        },
        rawUrl,
        accept,
      )
    }
  }

  const systemdFileMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/systemd\/([^/]+)\/file$/)
  if (systemdFileMatch) {
    const hostId = decodeURIComponent(systemdFileMatch[1]!)
    const unit = decodeURIComponent(systemdFileMatch[2]!)
    const key = `${hostId}:${unit}`
    if (method === 'GET') {
      return makeResponse(
        200,
        {
          hostId,
          unit,
          path: `/etc/systemd/system/${unit}`,
          content:
            state.systemdUnitFiles[key] ??
            `[Unit]\nDescription=${unit}\nAfter=network.target\n\n[Service]\nType=simple\nRestart=on-failure\n`,
          editable: !unit.startsWith('ohp-') && unit !== 'ssh.service' && unit !== 'sshd.service',
          backupDir: '/var/backups/ohp/systemd',
        },
        rawUrl,
        accept,
      )
    }
    if (method === 'PUT') {
      const host = findHost(hostId)
      if (host?.probeStatus === 'disconnected') {
        const auditLog = recordAudit({
          actor: String(body.actor || DEMO_ACTOR),
          hostId,
          targetType: 'systemd',
          targetLabel: unit,
          action: 'systemd_unit_edit',
          result: 'blocked',
          detail: '断联主机禁止编辑 systemd 单元文件。',
          viaConfirmation: Boolean(body.viaConfirmation),
        })
        return makeResponse(409, { ok: false, message: '主机已断联，禁止写入。', auditLog }, rawUrl, accept)
      }
      state.systemdUnitFiles[key] = String(body.content ?? '')
      const auditLog = recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        hostId,
        targetType: 'systemd',
        targetLabel: unit,
        action: 'systemd_unit_edit',
        result: 'success',
        detail: `演示模式已保存 ${unit} 单元文件。`,
        viaConfirmation: Boolean(body.viaConfirmation),
      })
      return makeResponse(
        200,
        {
          ok: true,
          unit,
          path: `/etc/systemd/system/${unit}`,
          backupPath: `/var/backups/ohp/systemd/${unit}.bak`,
          reloaded: Boolean(body.daemonReload),
          restarted: Boolean(body.restartUnit),
          message: '演示模式已保存 systemd 单元配置。',
          auditLog,
        },
        rawUrl,
        accept,
      )
    }
  }

  // Host Terminal Preflight
  const termPreflightMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/terminal\/preflight$/)
  if (termPreflightMatch && method === 'GET') {
    if (!isPluginEnabled('web-ssh')) {
      return makeResponse(
        403,
        { error: '插件「SSH 网页终端」已停用，请在插件与设置中启用。' },
        rawUrl,
        accept,
      )
    }
    const hostId = decodeURIComponent(termPreflightMatch[1]!)
    const host = findHost(hostId)
    const ssh = state.sshConfigs[hostId]
    if (!host) return makeResponse(404, { error: '主机不存在' }, rawUrl, accept)
    const disconnected = host.probeStatus === 'disconnected'
    const resp: TerminalPreflightResponse = {
      ok: !disconnected && Boolean(ssh?.sshHost),
      hostId,
      hostName: host.name,
      hostStatus: host.probeStatus,
      pluginEnabled: true,
      sshConfigured: Boolean(ssh?.sshHost),
      sshHost: ssh?.sshHost ?? host.ip,
      sshPort: ssh?.sshPort ?? 22,
      sshUser: ssh?.sshUser ?? 'root',
      keyReady: true,
      reason: disconnected ? 'host_disconnected' : '',
      message: disconnected
        ? `主机 ${host.name} 探针已断联，禁止建立新的交互式 SSH 终端会话。`
        : '演示模式模拟 PTY 已就绪，支持在浏览器中直接体验常见 Linux 运维命令。',
    }
    return makeResponse(200, resp, rawUrl, accept)
  }

  // Remote Probe Upgrade (--upgrade-only)
  const hostProbeUpgradeMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/probe\/upgrade$/)
  if (hostProbeUpgradeMatch && method === 'POST') {
    if (!body.viaConfirmation) {
      return makeResponse(
        400,
        { error: '远程升级探针必须经过二次确认。' },
        rawUrl,
        accept,
      )
    }
    const hostId = decodeURIComponent(hostProbeUpgradeMatch[1]!)
    const host = findHost(hostId)
    if (!host) return makeResponse(404, { error: '主机不存在' }, rawUrl, accept)
    const ssh = state.sshConfigs[hostId]
    if (!ssh?.sshHost || host.probeStatus === 'disconnected') {
      const resp: RemoteUpgradeProbeResponse = {
        ok: false,
        hostId,
        hostName: host.name,
        fromVersion: host.probeVersion,
        targetVersion: DEMO_EMBEDDED_PROBE_VERSION,
        message: `主机 ${host.name} 当前不可通过 SSH 执行一键升级，请使用手动升级命令。`,
      }
      return makeResponse(200, resp, rawUrl, accept)
    }
    const prevVer = host.probeVersion
    host.probeVersion = `ohp-probe ${DEMO_EMBEDDED_PROBE_VERSION}`
    const auditLog = recordAudit({
      actor: String(body.actor || DEMO_ACTOR),
      hostId,
      targetType: 'host',
      targetLabel: host.name,
      action: 'probe_remote_upgrade',
      result: 'success',
      detail: `演示模式通过 SSH 执行 --upgrade-only，探针从 ${prevVer} 升级至 ohp-probe ${DEMO_EMBEDDED_PROBE_VERSION}（原有凭据与配置不变）。`,
      viaConfirmation: true,
    })
    const resp: RemoteUpgradeProbeResponse = {
      ok: true,
      hostId,
      hostName: host.name,
      fromVersion: prevVer,
      targetVersion: DEMO_EMBEDDED_PROBE_VERSION,
      message: `主机 ${host.name} 探针已升级至 v${DEMO_EMBEDDED_PROBE_VERSION}（原凭据保留）。`,
      output: [
        `[demo] ssh ${ssh.sshUser || 'root'}@${ssh.sshHost} "install-probe.sh --upgrade-only"`,
        '[ohp-probe] preserving existing /etc/ohp/probe.env (no credential rotation)',
        `[ohp-probe] downloading ohp-probe v${DEMO_EMBEDDED_PROBE_VERSION} (sha256 verified)`,
        '[ohp-probe] systemctl restart ohp-probe.service ... active (running)',
      ].join('\n'),
      auditLog,
    }
    return makeResponse(200, resp, rawUrl, accept)
  }

  // Host Credentials & SSH Config
  const hostCredsMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/credentials$/)
  if (hostCredsMatch && method === 'GET') {
    const hostId = decodeURIComponent(hostCredsMatch[1]!)
    return makeResponse(200, state.credentials[hostId] ?? [], rawUrl, accept)
  }
  const hostCredRotateMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/credentials\/rotate$/)
  if (hostCredRotateMatch && method === 'POST') {
    const hostId = decodeURIComponent(hostCredRotateMatch[1]!)
    const newCred: HostCredentialSummary = {
      credentialId: nextId(`cred-${hostId}`),
      hostId,
      label: String(body.label || 'rotated-demo'),
      createdAt: nowIso(),
      lastUsedAt: '',
      revokedAt: '',
      active: true,
    }
    const existing = state.credentials[hostId] ?? []
    if (body.revokeExisting) {
      for (const c of existing) {
        c.active = false
        c.revokedAt = nowIso()
      }
    }
    state.credentials[hostId] = [newCred, ...existing]
    const auditLog = recordAudit({
      actor: String(body.actor || DEMO_ACTOR),
      hostId,
      targetType: 'host',
      targetLabel: hostId,
      action: 'credential_rotate',
      result: 'success',
      detail: '演示模式已签发新的探针凭据。',
      viaConfirmation: Boolean(body.viaConfirmation),
    })
    return makeResponse(
      200,
      {
        ok: true,
        hostId,
        credentialId: newCred.credentialId,
        token: 'ohp_probe_demo_rotated_token',
        createdAt: newCred.createdAt,
        auditLog,
      },
      rawUrl,
      accept,
    )
  }
  const hostCredRevokeMatch = pathname.match(
    /^\/api\/v1\/hosts\/([^/]+)\/credentials\/([^/]+)\/revoke$/,
  )
  if (hostCredRevokeMatch && method === 'POST') {
    const hostId = decodeURIComponent(hostCredRevokeMatch[1]!)
    const credId = decodeURIComponent(hostCredRevokeMatch[2]!)
    const found = state.credentials[hostId]?.find((c) => c.credentialId === credId)
    if (found) {
      found.active = false
      found.revokedAt = nowIso()
    }
    return makeResponse(200, { ok: true }, rawUrl, accept)
  }

  const hostSshMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/ssh-config$/)
  if (hostSshMatch) {
    const hostId = decodeURIComponent(hostSshMatch[1]!)
    const host = findHost(hostId)
    if (method === 'GET') {
      const cfg = state.sshConfigs[hostId] ?? {
        hostId,
        sshHost: host?.ip ?? '',
        sshPort: 22,
        sshUser: 'root',
        pubkeyInstalled: false,
        lastTestStatus: '',
        lastTestError: '',
        lastTestedAt: '',
        masterPublicKey: DEMO_MASTER_PUBKEY,
        addPubkeyCommand: `mkdir -p ~/.ssh && echo '${DEMO_MASTER_PUBKEY}' >> ~/.ssh/authorized_keys`,
      }
      return makeResponse(200, cfg, rawUrl, accept)
    }
    if (method === 'PUT') {
      const next: HostSSHConfig = {
        ...(state.sshConfigs[hostId] ?? {
          hostId,
          sshHost: '',
          sshPort: 22,
          sshUser: 'root',
          pubkeyInstalled: false,
          lastTestStatus: '',
          lastTestError: '',
          lastTestedAt: '',
          masterPublicKey: DEMO_MASTER_PUBKEY,
          addPubkeyCommand: `mkdir -p ~/.ssh && echo '${DEMO_MASTER_PUBKEY}' >> ~/.ssh/authorized_keys`,
        }),
        sshHost: String(body.sshHost ?? ''),
        sshPort: Number(body.sshPort ?? 22),
        sshUser: String(body.sshUser ?? 'root'),
        pubkeyInstalled: Boolean(body.pubkeyInstalled),
      }
      state.sshConfigs[hostId] = next
      return makeResponse(200, next, rawUrl, accept)
    }
  }

  const hostSshTestMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/ssh-config\/test$/)
  if (hostSshTestMatch && method === 'POST') {
    const hostId = decodeURIComponent(hostSshTestMatch[1]!)
    const host = findHost(hostId)
    const ssh = state.sshConfigs[hostId]
    const ok = host?.probeStatus !== 'disconnected'
    return makeResponse(
      200,
      {
        ok,
        hostId,
        sshTarget: `${String(body.sshUser || ssh?.sshUser || 'root')}@${String(body.sshHost || ssh?.sshHost || host?.ip || '203.0.113.10')}:${Number(body.sshPort || ssh?.sshPort || 22)}`,
        remoteHostname: host?.hostname ?? hostId,
        remoteOs: host?.os ?? 'Ubuntu 24.04 LTS',
        remoteArch: host?.os.includes('aarch64') ? 'aarch64' : 'x86_64',
        latencyMs: ok ? 24 : 0,
        message: ok ? '演示模式 SSH 密钥握手模拟成功。' : '目标主机当前处于断联状态。',
        testedAt: nowIso(),
      },
      rawUrl,
      accept,
    )
  }

  const hostRemoteInstallMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/probe\/remote-install$/)
  if (hostRemoteInstallMatch && method === 'POST') {
    const hostId = decodeURIComponent(hostRemoteInstallMatch[1]!)
    const auditLog = recordAudit({
      actor: String(body.actor || DEMO_ACTOR),
      hostId,
      targetType: 'host',
      targetLabel: hostId,
      action: 'probe_remote_install',
      result: 'success',
      detail: '演示模式已模拟完成只读探针远端安装。',
      viaConfirmation: Boolean(body.viaConfirmation),
    })
    return makeResponse(
      200,
      {
        ok: true,
        hostId,
        credentialId: `cred-${hostId}-ed25519`,
        serverUrl: String(body.serverUrl || 'https://demo.ops-demo.dev:19114'),
        message: '演示模式探针安装模拟完成。',
        output: '[demo] installed ohp-probe.service -> active (running)',
        auditLog,
      },
      rawUrl,
      accept,
    )
  }

  // 1Panel 演示读写均只使用当前标签页的模拟数据，不访问配置的面板地址。
  const onePanelMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/one-panel\/(test|actions|apps|firewall|website-backups|websites(?:\/([^/]+)\/(?:domains|logs))?|cronjobs(?:\/([^/]+)\/(?:runs|backups))?|database-instances|databases(?:\/([^/]+)\/backups)?)$/)
  if (onePanelMatch) {
    const hostId = decodeURIComponent(onePanelMatch[1]!)
    const resource = onePanelMatch[2]!
    if (!state.plugins.some((plugin) => plugin.id === ONE_PANEL_ID && plugin.enabled)) {
      return makeResponse(403, { error: 'plugin_disabled', pluginId: ONE_PANEL_ID }, rawUrl, accept)
    }
    const host = findHost(hostId)
    if (!host) return makeResponse(404, { error: '主机不存在' }, rawUrl, accept)

    const settingsKey = `${ONE_PANEL_ID}:${hostId}`
    const binding = state.pluginSettings[settingsKey]
    const version = savedOnePanelAPIVersion(binding?.config)
    const panelUrl = binding?.configured && binding.secretsMasked.apiKey
      ? normalizePanelUrl(binding.config.panelUrl ?? '') : null
    const bindingRevision = version && panelUrl
      ? (state.onePanelBindingRevisions[settingsKey] ??= nextId('one-panel-binding')) : null
    const staleBinding = { error: ONE_PANEL_BINDING_CHANGED, message: ONE_PANEL_BINDING_CHANGED_MESSAGE }
    if (method === 'GET' && resource !== 'test' && resource !== 'actions') {
      const revisions = qs.getAll('bindingRevision')
      if (revisions.length && (revisions.length !== 1 || revisions[0] !== bindingRevision)) {
        return makeResponse(409, staleBinding, rawUrl, accept)
      }
    }
    if (resource === 'actions' && method === 'POST') {
      const actionName = typeof body.action === 'string' && /^(?:app_(start|stop|restart)|site_(enable|disable)|task_(enable|disable|run)|firewall_(allow|delete)|database_backup)$/.test(body.action) ? body.action : null
      if (!actionName) return makeResponse(400, { error: '不支持此 1Panel 操作。' }, rawUrl, accept)
      const result: OnePanelDemoResult = host.probeStatus === 'disconnected'
        ? { status: 409, result: 'blocked', message: '主机已断联，未提交操作。', target: '1Panel' }
        : body.viaConfirmation !== true
          ? { status: 400, result: 'blocked', message: '执行 1Panel 操作前需二次确认。', target: '1Panel' }
          : !panelUrl || !version || !bindingRevision || body.bindingRevision !== bindingRevision
            ? { status: 409, result: 'blocked', ...staleBinding, target: '1Panel' }
            : simulateOnePanelOperation(getDemoOnePanelCatalog(hostId), version, body, nowIso(), () => ++seqCounter,
                demoFirewallProtectedPorts(panelUrl, state.sshConfigs[hostId]?.sshPort))
      const ok = result.status === 200
      const auditTarget = {
        actor: DEMO_ACTOR, hostId, targetType: result.targetType ?? 'host', targetLabel: result.target,
        viaConfirmation: body.viaConfirmation === true,
      } as const
      const action = `one_panel_${actionName}`
      if (ok) {
        recordAudit({ ...auditTarget, action: `${action}_confirmed`, result: 'confirmed', detail: '已确认提交演示操作。' })
      }
      const auditLog = recordAudit({ ...auditTarget, action, result: result.result, detail: result.message })
      return makeResponse(result.status, { ok, result: result.result, error: result.error, message: result.message, auditLog }, rawUrl, accept)
    }
    if (!panelUrl || !version || !bindingRevision) {
      return makeResponse(400, { error: '请先保存 1Panel 连接配置' }, rawUrl, accept)
    }
    if (resource === 'test' && method === 'POST' && options.body == null) {
      return makeResponse(200, { ok: true, os: 'linux', platform: 'ubuntu' }, rawUrl, accept)
    }
    if (method === 'GET' && resource !== 'test' && resource !== 'actions') {
      const panel = getDemoOnePanelCatalog(hostId)
      const rawPage = qs.get('page') || '1'
      const page = Number(rawPage)
      if (!/^\d+$/.test(rawPage) || !Number.isSafeInteger(page) || page < 1 || page > 10000) {
        return makeResponse(400, { error: '页码无效' }, rawUrl, accept)
      }
      const listPage = (items: readonly unknown[]) => {
        const offset = (page - 1) * ONE_PANEL_PAGE_SIZE
        return makeResponse<T>(200, { total: items.length, items: items.slice(offset, offset + ONE_PANEL_PAGE_SIZE), bindingRevision }, rawUrl, accept)
      }
      if (resource === 'apps') return listPage(panel.apps)
      if (resource === 'websites') return listPage(panel.websites)
      if (resource === 'firewall') {
        const protectedPorts = demoFirewallProtectedPorts(panelUrl, state.sshConfigs[hostId]?.sshPort)
        return listPage(panel.firewall.map((row) => ({ ...row, canDelete: canDeleteDemoFirewallRule(row, version, protectedPorts) })))
      }
      if (resource === 'cronjobs') {
        return listPage(version === 'v2' ? panel.tasks : panel.tasks.map((job) => ({ ...job, lastRecordStatus: undefined })))
      }
      if (resource === 'database-instances' || resource.startsWith('databases')) {
        const engine = qs.get('engine')
        if (!isDemoDatabaseEngine(engine)) return makeResponse(400, { error: '不支持的数据库引擎。' }, rawUrl, accept)
        const instances = DEMO_ONE_PANEL_INSTANCES.filter((row) => row.engine === engine)
        if (resource === 'database-instances') return listPage(instances)
        const instance = qs.get('instance')
        if (!instances.some((row) => row.name === instance)) return makeResponse(409, { error: '数据库实例不存在。' }, rawUrl, accept)
        const databases = DEMO_ONE_PANEL_DATABASES.filter((row) => row.engine === engine && row.instance === instance)
        if (resource === 'databases') return listPage(databases)
        const id = Number(onePanelMatch[5])
        if (!Number.isSafeInteger(id) || id < 1 || !databases.some((row) => row.id === id)) return makeResponse(409, { error: '数据库不存在。' }, rawUrl, accept)
        const records = panel.databaseBackups[id] ?? []
        return listPage(version === 'v2' ? records : records.map((record) => ({ ...record, status: undefined })))
      }
      const backupRows = version === 'v2'
        ? ONE_PANEL_DEMO_BACKUPS
        : ONE_PANEL_DEMO_BACKUPS.map((record) => ({ ...record, status: undefined }))
      if (resource === 'website-backups') {
        const name = qs.get(version === 'v1' ? 'primaryDomain' : 'alias') ?? ''
        if (!name.trim() || new TextEncoder().encode(name).byteLength > 255 || /[\x00-\x1f\x7f-\x9f/\\]/.test(name)) {
          return makeResponse(400, { error: 'one_panel_query', message: '1Panel 查询参数无效。' }, rawUrl, accept)
        }
        const site = panel.websites.find((item) => (version === 'v1' ? item.primaryDomain : item.alias) === name)
        return listPage(site?.id === 1 ? backupRows : [])
      }
      const task = onePanelMatch[4] !== undefined
      let rawId: string
      try {
        rawId = decodeURIComponent((task ? onePanelMatch[4] : onePanelMatch[3]) ?? '')
      } catch {
        rawId = ''
      }
      const id = /^\d+$/.test(rawId) ? BigInt(rawId) : 0n
      if (id === 0n || id > (task ? 9223372036854775807n : 18446744073709551615n)) {
        return makeResponse(400, { error: task ? '任务 ID 无效。' : '站点 ID 无效。' }, rawUrl, accept)
      }
      if (task) return listPage(resource.endsWith('/runs') ? (panel.runs[Number(id)] ?? []) : id === 1n ? backupRows : [])
      const domains = ONE_PANEL_DEMO_DOMAINS[Number(id)]
      if (!domains) return makeResponse(404, { error: '网站不存在' }, rawUrl, accept)
      if (resource.endsWith('/logs')) {
        const kind = qs.get('kind')
        if ((kind !== 'access' && kind !== 'error') || page > ONE_PANEL_LOG_MAX_PAGES) {
          return makeResponse(400, { error: 'one_panel_query', message: '1Panel 查询参数无效。' }, rawUrl, accept)
        }
        const enabled = id === 1n || (id === 2n && kind === 'access')
        const example = kind === 'access'
          ? '192.0.2.10 - - [06/Dec/2026:02:01:03 +0000] "GET /docs HTTP/1.1" 200 512'
          : '2026/12/06 02:01:04 [error] *7 resource not found, request: "GET /missing HTTP/1.1"'
        return makeResponse(200, { enabled, content: enabled && page === 1 ? example : '', end: true, truncated: false }, rawUrl, accept)
      }
      const items = version === 'v2' ? domains : domains.map(({ id, domain, port }) => ({ id, domain, port }))
      return makeResponse(200, { items }, rawUrl, accept)
    }
    return makeResponse(404, { error: '1Panel 演示接口不存在' }, rawUrl, accept)
  }

  // 4. Baota Panel Bridge
  const btBindingMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/bt\/binding$/)
  if (btBindingMatch) {
    const hostId = decodeURIComponent(btBindingMatch[1]!)
    if (method === 'GET') {
      const ov = state.btOverviews[hostId]
      return makeResponse(
        200,
        ov?.binding ?? {
          hostId,
          bound: false,
          panelUrl: '',
          apiKeyMasked: '',
          skipTlsVerify: true,
          btVersion: '',
          lastStatus: '',
          lastError: '',
          lastCheckedAt: '',
        },
        rawUrl,
        accept,
      )
    }
    if (method === 'PUT') {
      const existing = state.btOverviews[hostId]
      const binding = {
        hostId,
        bound: true,
        panelUrl: String(body.panelUrl || 'https://203.0.113.10:8888'),
        apiKeyMasked: 'bt-demo-...saved',
        skipTlsVerify: Boolean(body.skipTlsVerify),
        btVersion: existing?.binding.btVersion || '9.2.0',
        lastStatus: 'ok',
        lastError: '',
        lastCheckedAt: nowIso(),
      }
      if (existing) {
        existing.binding = binding
      } else {
        state.btOverviews[hostId] = {
          binding,
          system: { system: 'Linux Demo', version: '9.2.0', memTotalMb: 8192, memRealUsedMb: 2800 },
          sites: [],
          projects: [],
          firewallRules: [],
          crontabs: [],
          databases: [],
          fetchedAt: nowIso(),
          warnings: [],
        }
      }
      return makeResponse(200, binding, rawUrl, accept)
    }
    if (method === 'DELETE') {
      delete state.btOverviews[hostId]
      return makeResponse(200, { ok: true }, rawUrl, accept)
    }
  }

  const btTestMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/bt\/test$/)
  if (btTestMatch && method === 'POST') {
    return makeResponse(
      200,
      {
        ok: true,
        btVersion: '9.2.0',
        system: 'Ubuntu 24.04.1 LTS',
        message: '演示模式宝塔面板 API 连通测试通过。',
        checkedAt: nowIso(),
      },
      rawUrl,
      accept,
    )
  }

  const btOverviewMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/bt\/overview$/)
  if (btOverviewMatch && method === 'GET') {
    if (!isPluginEnabled('bt-panel')) {
      return makeResponse(403, { error: '插件「宝塔面板」当前已停用。' }, rawUrl, accept)
    }
    const hostId = decodeURIComponent(btOverviewMatch[1]!)
    const ov = state.btOverviews[hostId]
    if (!ov) {
      return makeResponse(
        200,
        {
          binding: {
            hostId,
            bound: false,
            panelUrl: '',
            apiKeyMasked: '',
            skipTlsVerify: true,
            btVersion: '',
            lastStatus: '',
            lastError: '',
            lastCheckedAt: '',
          },
          system: null,
          sites: [],
          projects: [],
          firewallRules: [],
          crontabs: [],
          databases: [],
          fetchedAt: nowIso(),
          warnings: [],
        },
        rawUrl,
        accept,
      )
    }
    return makeResponse(200, { ...ov, fetchedAt: nowIso() }, rawUrl, accept)
  }

  const btLogsMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/bt\/projects\/([^/]+)\/logs$/)
  if (btLogsMatch && method === 'GET') {
    const hostId = decodeURIComponent(btLogsMatch[1]!)
    const project = decodeURIComponent(btLogsMatch[2]!)
    return makeResponse(
      200,
      {
        hostId,
        project,
        projectType: qs.get('type') || 'Node',
        tail: Number(qs.get('tail') || 100),
        lines: [
          `[${nowIso(-120)}] INFO ${project} listening cleanly`,
          `[${nowIso(-30)}] INFO GET /health 200 3ms`,
        ],
        fetchedAt: nowIso(),
      },
      rawUrl,
      accept,
    )
  }

  const btActionsMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/bt\/actions$/)
  if (btActionsMatch && method === 'POST') {
    const hostId = decodeURIComponent(btActionsMatch[1]!)
    const host = findHost(hostId)
    if (host?.probeStatus === 'disconnected') {
      const auditLog = recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        hostId,
        targetType: 'bt_panel',
        targetLabel: String(body.targetLabel || hostId),
        action: String(body.action || 'bt_action'),
        result: 'blocked',
        detail: '断联主机已拦截宝塔面板写操作。',
        viaConfirmation: Boolean(body.viaConfirmation),
      })
      return makeResponse(409, { ok: false, result: 'blocked', message: '主机已断联，操作已拦截。', auditLog }, rawUrl, accept)
    }
    const ov = state.btOverviews[hostId]
    const params = (body.params ?? {}) as Record<string, string>
    const targetId = Number(params.id)
    if (ov) {
      switch (body.action) {
        case 'bt_firewall_add':
          ov.firewallRules.push({
            id: Math.max(0, ...ov.firewallRules.map((r) => r.id)) + 1,
            port: String(params.port),
            ps: String(params.ps || ''),
            addtime: nowIso().slice(0, 10),
            status: '1',
            protocol: String(params.protocol || 'tcp'),
            types: 'accept',
            source: '',
          })
          break
        case 'bt_firewall_del':
          ov.firewallRules = ov.firewallRules.filter((r) => r.id !== targetId)
          break
        case 'bt_site_start':
        case 'bt_site_stop': {
          const site = ov.sites.find((s) => s.id === targetId)
          if (site) site.status = body.action === 'bt_site_start' ? '1' : '0'
          break
        }
        case 'bt_project_start':
        case 'bt_project_restart':
        case 'bt_project_stop': {
          const proj = ov.projects.find((p) => p.name === params.name)
          if (proj) proj.runStatus = body.action === 'bt_project_stop' ? 'stopped' : 'running'
          break
        }
        case 'bt_crontab_toggle': {
          const cron = ov.crontabs.find((c) => c.id === targetId)
          if (cron) cron.status = String(cron.status) === '1' ? '0' : '1'
          break
        }
        case 'bt_database_backup': {
          const db = ov.databases.find((d) => d.id === targetId || d.name === params.name)
          if (db) db.backupCount += 1
          break
        }
      }
    }
    const auditLog = recordAudit({
      actor: String(body.actor || DEMO_ACTOR),
      hostId,
      targetType: 'bt_panel',
      targetLabel: String(body.targetLabel || hostId),
      action: String(body.action || 'bt_action'),
      result: 'success',
      detail: `演示模式已执行宝塔操作 ${String(body.action || '')} (${String(body.targetLabel || '')})。`,
      viaConfirmation: Boolean(body.viaConfirmation),
    })
    return makeResponse(
      200,
      { ok: true, result: 'success', message: '演示模式宝塔操作执行成功。', auditLog },
      rawUrl,
      accept,
    )
  }

  const hostDiscoverMatch = pathname.match(/^\/api\/v1\/hosts\/([^/]+)\/discover$/)
  if (hostDiscoverMatch && method === 'POST') {
    const hostId = decodeURIComponent(hostDiscoverMatch[1]!)
    const auditLog = recordAudit({
      actor: String(body.actor || DEMO_ACTOR),
      hostId,
      targetType: 'host',
      targetLabel: hostId,
      action: 'discover_assets',
      result: 'success',
      detail: '演示模式已同步主机 Docker / systemd / 宝塔 / Nginx 资产。',
      viaConfirmation: false,
    })
    return makeResponse(
      200,
      {
        ok: true,
        hostId,
        projectsUpserted: 2,
        servicesUpserted: 3,
        instancesUpserted: 5,
        domainsUpserted: 2,
        endpointsUpserted: 4,
        linkedEndpoints: 3,
        warnings: [],
        syncedAt: nowIso(),
        auditLog,
      },
      rawUrl,
      accept,
    )
  }

  // 5. Services, Domains, DNS Accounts & Audit
  if (pathname === '/api/v1/services' && method === 'GET') {
    return makeResponse(
      200,
      { projects: state.projects, services: state.services },
      rawUrl,
      accept,
    )
  }
  if (pathname === '/api/v1/audit' && method === 'GET') {
    const hostIdFilter = qs.get('hostId')
    const limit = Number(qs.get('limit') || 150)
    const filtered = hostIdFilter
      ? state.auditLogs.filter((l) => l.hostId === hostIdFilter)
      : state.auditLogs
    return makeResponse(200, filtered.slice(0, limit), rawUrl, accept)
  }

  if (pathname === '/api/v1/domains' && method === 'GET') {
    if (!isPluginEnabled('domains')) {
      return makeResponse(403, { error: '插件「域名资产」当前已停用。' }, rawUrl, accept)
    }
    return makeResponse(
      200,
      { domains: state.domains, endpoints: state.endpoints },
      rawUrl,
      accept,
    )
  }

  const isDnsPoolEnabled = () => isPluginEnabled('domains') || isPluginEnabled('certificates')

  if (pathname === '/api/v1/dns/accounts' || pathname === '/api/v1/domains/accounts') {
    if (!isDnsPoolEnabled()) {
      return makeResponse(
        403,
        {
          ok: false,
          error: 'plugin_disabled',
          pluginId: 'domains',
          pluginIds: ['domains', 'certificates'],
          message: '域名资产与自动证书插件均已停用，无法访问共享 DNS 账号池。',
        },
        rawUrl,
        accept,
      )
    }
    if (method === 'GET') {
      const accounts = state.dnsAccounts.map((a) => ({
        ...a,
        certificateCount: (state.dnsCertRefs[a.id] ?? []).length,
      }))
      return makeResponse(200, { accounts }, rawUrl, accept)
    }
    if (method === 'POST') {
      const rawProv = String(body.provider || 'cloudflare')
      const provider: DNSProviderKind =
        rawProv === 'aliyun' || rawProv === 'tencentcloud' || rawProv === 'dnspod'
          ? rawProv
          : 'cloudflare'
      const secretsMasked: Record<string, string> =
        provider === 'aliyun'
          ? { aliyunAccessKeyId: 'LTAI-demo-...new', aliyunAccessKeySecret: '****' }
          : provider === 'tencentcloud'
            ? { tencentCloudSecretId: 'AKID-demo-...new', tencentCloudSecretKey: '****' }
            : provider === 'dnspod'
              ? { dnspodTokenId: '34...new', dnspodToken: '****' }
              : { cloudflareApiToken: 'cf-demo-...new' }
      const acct: DNSProviderAccountDTO = {
        id: nextId('acct'),
        provider,
        name: String(body.name || `${provider} · demo`),
        note: typeof body.note === 'string' ? body.note : '',
        enabled: body.enabled !== false,
        secretsMasked,
        lastTestedAt: nowIso(),
        lastTestOk: true,
        lastTestMessage: '演示账号已保存',
        domainCount: 0,
        certificateCount: 0,
        createdAt: nowIso(),
        updatedAt: nowIso(),
      }
      state.dnsAccounts = [...state.dnsAccounts, acct]
      const auditLog = recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        targetType: 'domain',
        targetLabel: acct.name,
        action: 'dns_account_create',
        result: 'success',
        detail: `演示模式已添加共享 DNS 账号「${acct.name}」。`,
        viaConfirmation: false,
      })
      return makeResponse(201, { ok: true, account: acct, auditLog, message: '已添加演示共享 DNS 账号。' }, rawUrl, accept)
    }
  }

  const dnsAcctMatch = pathname.match(/^\/api\/v1\/(?:dns|domains)\/accounts\/([^/]+)$/)
  if (dnsAcctMatch) {
    if (!isDnsPoolEnabled()) {
      return makeResponse(
        403,
        {
          ok: false,
          error: 'plugin_disabled',
          pluginId: 'domains',
          pluginIds: ['domains', 'certificates'],
          message: '域名资产与自动证书插件均已停用，无法访问共享 DNS 账号池。',
        },
        rawUrl,
        accept,
      )
    }
    const id = decodeURIComponent(dnsAcctMatch[1]!)
    const idx = state.dnsAccounts.findIndex((a) => a.id === id)
    if (idx === -1) return makeResponse(404, { error: 'DNS 账号不存在' }, rawUrl, accept)
    if (method === 'PUT') {
      const prev = state.dnsAccounts[idx]!
      const updated: DNSProviderAccountDTO = {
        ...prev,
        name: typeof body.name === 'string' && body.name.trim() ? body.name.trim() : prev.name,
        note: typeof body.note === 'string' ? body.note : prev.note,
        enabled: typeof body.enabled === 'boolean' ? body.enabled : prev.enabled,
        certificateCount: (state.dnsCertRefs[id] ?? []).length,
        updatedAt: nowIso(),
      }
      state.dnsAccounts[idx] = updated
      for (const dom of state.domains) {
        if (dom.providerAccountId === updated.id) {
          dom.providerAccountName = updated.name
        }
      }
      return makeResponse(200, { ok: true, account: updated, message: '已更新共享 DNS 账号。' }, rawUrl, accept)
    }
    if (method === 'DELETE') {
      const removed = state.dnsAccounts[idx]!
      const refs = state.dnsCertRefs[id] ?? []
      if (refs.length > 0) {
        const refNames = refs.map((r) => `${r.certificateName} (${r.certificateId})`).join('、')
        const msg = `该 DNS 账号仍被 ${refs.length} 条托管证书或 DNS 验证委派规则引用（${refNames}），请先解绑后再删除。`
        const auditLog = recordAudit({
          actor: String(body.actor || DEMO_ACTOR),
          targetType: 'domain',
          targetLabel: removed.name,
          action: 'dns_account_delete',
          result: 'blocked',
          detail: msg,
          viaConfirmation: Boolean(body.viaConfirmation),
        })
        return makeResponse(
          409,
          { ok: false, referencedByCertificates: refs, auditLog, message: msg },
          rawUrl,
          accept,
        )
      }
      if (!body.viaConfirmation) {
        const msg = '执行「删除共享 DNS 账号」前需要完成二次确认，本次操作已取消。'
        const auditLog = recordAudit({
          actor: String(body.actor || DEMO_ACTOR),
          targetType: 'domain',
          targetLabel: removed.name,
          action: 'dns_account_delete',
          result: 'blocked',
          detail: msg,
          viaConfirmation: false,
        })
        return makeResponse(400, { ok: false, auditLog, message: msg }, rawUrl, accept)
      }
      state.dnsAccounts = state.dnsAccounts.filter((a) => a.id !== id)
      for (const dom of state.domains) {
        if (dom.providerAccountId === id) {
          dom.provider = ''
          dom.providerZoneId = ''
          dom.providerAccountId = ''
          dom.providerAccountName = ''
          dom.recordCount = 0
          state.dnsRecordsByDomain[dom.id] = []
        }
      }
      const auditLog = recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        targetType: 'domain',
        targetLabel: removed.name,
        action: 'dns_account_delete',
        result: 'success',
        detail: `演示模式已移除共享 DNS 账号「${removed.name}」。`,
        viaConfirmation: true,
      })
      return makeResponse(200, { ok: true, auditLog, message: '已移除共享 DNS 账号。' }, rawUrl, accept)
    }
  }

  const dnsAcctTestMatch = pathname.match(/^\/api\/v1\/(?:dns|domains)\/accounts\/([^/]+)\/test$/)
  if (dnsAcctTestMatch && method === 'POST') {
    if (!isDnsPoolEnabled()) {
      return makeResponse(
        403,
        {
          ok: false,
          error: 'plugin_disabled',
          pluginId: 'domains',
          pluginIds: ['domains', 'certificates'],
          message: '域名资产与自动证书插件均已停用，无法访问共享 DNS 账号池。',
        },
        rawUrl,
        accept,
      )
    }
    const id = decodeURIComponent(dnsAcctTestMatch[1]!)
    const acct = state.dnsAccounts.find((a) => a.id === id)
    const prov = acct?.provider ?? 'cloudflare'
    return makeResponse(
      200,
      {
        ok: true,
        results: [
          {
            provider: prov,
            accountId: id,
            accountName: acct?.name ?? id,
            configured: true,
            ok: true,
            zoneCount: acct?.domainCount ?? 1,
            ...(prov === 'aliyun' ? { domainApiOk: true } : {}),
            latencyMs: 92,
            message: '演示模式 DNS 服务商连通校验成功。',
          },
        ],
      },
      rawUrl,
      accept,
    )
  }

  if (
    (pathname === '/api/v1/dns/providers/test' || pathname === '/api/v1/domains/providers/test') &&
    method === 'POST'
  ) {
    if (!isDnsPoolEnabled()) {
      return makeResponse(
        403,
        {
          ok: false,
          error: 'plugin_disabled',
          pluginId: 'domains',
          pluginIds: ['domains', 'certificates'],
          message: '域名资产与自动证书插件均已停用，无法访问共享 DNS 账号池。',
        },
        rawUrl,
        accept,
      )
    }
    const rawProv = typeof body.provider === 'string' ? body.provider.trim() : ''
    const isDraftProvider =
      rawProv === 'cloudflare' ||
      rawProv === 'aliyun' ||
      rawProv === 'tencentcloud' ||
      rawProv === 'dnspod'
    const hasInlineDraft = Boolean(
      body.cloudflareApiToken ||
        body.aliyunAccessKeyId ||
        body.aliyunAccessKeySecret ||
        body.tencentCloudSecretId ||
        body.tencentCloudSecretKey ||
        body.dnspodTokenId ||
        body.dnspodToken,
    )
    if (isDraftProvider && hasInlineDraft) {
      return makeResponse(
        200,
        {
          ok: true,
          results: [
            {
              provider: rawProv,
              configured: true,
              ok: true,
              zoneCount: 1,
              ...(rawProv === 'aliyun' ? { domainApiOk: true } : {}),
              latencyMs: 76,
              message: '演示模式草稿凭据连通校验成功。',
            },
          ],
        },
        rawUrl,
        accept,
      )
    }
    return makeResponse(
      200,
      {
        ok: true,
        results: state.dnsAccounts.map((a) => ({
          provider: a.provider,
          accountId: a.id,
          accountName: a.name,
          configured: true,
          ok: true,
          zoneCount: a.domainCount,
          ...(a.provider === 'aliyun' ? { domainApiOk: true } : {}),
          latencyMs: 88,
          message: '演示模式连通正常',
        })),
      },
      rawUrl,
      accept,
    )
  }

  // ==================== Certificates Plugin: Multi-ACME Accounts ====================
  const ACME_DIR_DEFAULTS: Record<ACMECAProvider, string> = {
    letsencrypt: 'https://acme-v02.api.letsencrypt.org/directory',
    letsencrypt_staging: 'https://acme-staging-v02.api.letsencrypt.org/directory',
    zerossl: 'https://acme.zerossl.com/v2/DV90',
    google: 'https://dv.acme-v02.api.pki.goog/directory',
    custom: '',
  }
  const ACME_NAME_DEFAULTS: Record<ACMECAProvider, string> = {
    letsencrypt: "Let's Encrypt 默认账户",
    letsencrypt_staging: "Let's Encrypt Staging",
    zerossl: 'ZeroSSL 账户',
    google: 'Google Trust Services',
    custom: '自定义 ACME 账户',
  }
  const maskDemoSecret = (raw: string): string => {
    const s = raw.trim()
    if (!s) return ''
    if (s.length <= 4) return '****'
    if (s.length <= 10) return `${s.slice(0, 2)}...${s.slice(-2)}`
    return `${s.slice(0, 4)}...${s.slice(-4)}`
  }
  const isHttpsAcmeUrl = (raw: string): boolean => {
    try {
      const u = new URL(raw.trim())
      return u.protocol === 'https:' && Boolean(u.hostname) && !u.username && !u.password
    } catch {
      return false
    }
  }

  if (pathname === '/api/v1/certificates/acme-accounts') {
    if (!isPluginEnabled('certificates')) {
      return makeResponse(
        403,
        {
          ok: false,
          error: 'plugin_disabled',
          pluginId: 'certificates',
          message: '插件「自动证书」当前已停用。',
        },
        rawUrl,
        accept,
      )
    }
    if (method === 'GET') {
      return makeResponse(200, { accounts: state.acmeAccounts }, rawUrl, accept)
    }
    if (method === 'POST') {
      const rawCa = String(body.caProvider || 'letsencrypt').trim().toLowerCase()
      const caProvider: ACMECAProvider =
        rawCa === 'letsencrypt_staging' ||
        rawCa === 'zerossl' ||
        rawCa === 'google' ||
        rawCa === 'custom'
          ? rawCa
          : 'letsencrypt'
      const email = String(body.email || '').trim()
      if (!email || !email.includes('@')) {
        return makeResponse(400, { ok: false, error: '联系邮箱格式无效' }, rawUrl, accept)
      }
      const dirUrl = String(body.directoryUrl || '').trim() || ACME_DIR_DEFAULTS[caProvider]
      if (!isHttpsAcmeUrl(dirUrl)) {
        return makeResponse(
          400,
          { ok: false, error: 'ACME Directory URL 必须使用合法的 https:// 地址' },
          rawUrl,
          accept,
        )
      }
      const eabKid = String(body.eabKid || '').trim()
      const eabHmac = String(body.eabHmacKey || '').trim()
      if ((caProvider === 'zerossl' || caProvider === 'google') && (!eabKid || !eabHmac)) {
        return makeResponse(
          400,
          { ok: false, error: 'ZeroSSL 与 Google Trust Services 必须完整填写 EAB KID 与 EAB HMAC 密钥' },
          rawUrl,
          accept,
        )
      }
      const isDefault =
        typeof body.isDefault === 'boolean' ? body.isDefault : state.acmeAccounts.length === 0
      if (isDefault) {
        state.acmeAccounts = state.acmeAccounts.map((a) => ({ ...a, isDefault: false }))
      }
      const id = nextId('acme')
      const acct: ACMEAccountDTO = {
        id,
        name: String(body.name || '').trim() || ACME_NAME_DEFAULTS[caProvider],
        caProvider,
        directoryUrl: dirUrl,
        email,
        ...(eabKid ? { eabKid } : {}),
        hasEabHmacKey: Boolean(eabHmac),
        ...(eabHmac ? { eabHmacKeyMasked: maskDemoSecret(eabHmac) } : {}),
        hasAccountKey: true,
        accountKeyMasked: `ECDSA-P256 · sha256:${id.slice(-6)}...demo99`,
        isDefault,
        status: 'ready',
        certificateCount: 0,
        createdAt: nowIso(),
        updatedAt: nowIso(),
      }
      state.acmeAccounts = isDefault ? [acct, ...state.acmeAccounts] : [...state.acmeAccounts, acct]
      const auditLog = recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        targetType: 'certificate',
        targetLabel: `${acct.name} (${acct.caProvider})`,
        action: 'acme_account_create',
        result: 'success',
        detail: `演示模式已创建 ${acct.caProvider} ACME 账户「${acct.name}」（私钥=${acct.accountKeyMasked}）。`,
        viaConfirmation: false,
      })
      return makeResponse(
        201,
        { ok: true, account: acct, auditLog, message: `已创建 ACME 账户「${acct.name}」` },
        rawUrl,
        accept,
      )
    }
  }

  const acmeAcctMatch = pathname.match(/^\/api\/v1\/certificates\/acme-accounts\/([^/]+)$/)
  if (acmeAcctMatch) {
    if (!isPluginEnabled('certificates')) {
      return makeResponse(
        403,
        {
          ok: false,
          error: 'plugin_disabled',
          pluginId: 'certificates',
          message: '插件「自动证书」当前已停用。',
        },
        rawUrl,
        accept,
      )
    }
    const id = decodeURIComponent(acmeAcctMatch[1]!)
    const idx = state.acmeAccounts.findIndex((a) => a.id === id)
    if (idx === -1) return makeResponse(404, { error: 'ACME 账户不存在' }, rawUrl, accept)

    if (method === 'PUT') {
      const prev = state.acmeAccounts[idx]!
      const nextDir = String(body.directoryUrl || '').trim() || prev.directoryUrl
      if (!isHttpsAcmeUrl(nextDir)) {
        return makeResponse(
          400,
          { ok: false, error: 'ACME Directory URL 必须使用合法的 https:// 地址' },
          rawUrl,
          accept,
        )
      }
      const shouldClearEab = Boolean(body.clearEab)
      if (shouldClearEab && (prev.caProvider === 'zerossl' || prev.caProvider === 'google')) {
        return makeResponse(
          400,
          { ok: false, error: 'ZeroSSL 与 Google Trust Services 必须保留 EAB 凭据' },
          rawUrl,
          accept,
        )
      }
      const nextDefault = typeof body.isDefault === 'boolean' ? body.isDefault : prev.isDefault
      if (nextDefault) {
        state.acmeAccounts = state.acmeAccounts.map((a) => ({ ...a, isDefault: a.id === id }))
      }
      const newHmac = String(body.eabHmacKey || '').trim()
      const certCount = state.managedCertificates.filter((c) => c.acmeAccountId === id).length
      const updated: ACMEAccountDTO = {
        ...prev,
        name: typeof body.name === 'string' && body.name.trim() ? body.name.trim() : prev.name,
        email: typeof body.email === 'string' && body.email.trim() ? body.email.trim() : prev.email,
        directoryUrl: nextDir,
        eabKid: shouldClearEab
          ? undefined
          : typeof body.eabKid === 'string' && body.eabKid.trim()
            ? body.eabKid.trim()
            : prev.eabKid,
        hasEabHmacKey: shouldClearEab ? false : newHmac ? true : prev.hasEabHmacKey,
        eabHmacKeyMasked: shouldClearEab
          ? undefined
          : newHmac
            ? maskDemoSecret(newHmac)
            : prev.eabHmacKeyMasked,
        certificateCount: certCount,
        accountUri: nextDir !== prev.directoryUrl ? undefined : prev.accountUri,
        status: nextDir !== prev.directoryUrl ? 'ready' : prev.status,
        isDefault: nextDefault,
        updatedAt: nowIso(),
      }
      state.acmeAccounts[idx] = updated
      const auditLog = recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        targetType: 'certificate',
        targetLabel: `${updated.name} (${updated.caProvider})`,
        action: 'acme_account_update',
        result: 'success',
        detail: `演示模式已更新 ACME 账户「${updated.name}」。`,
        viaConfirmation: false,
      })
      return makeResponse(
        200,
        { ok: true, account: updated, auditLog, message: `已更新 ACME 账户「${updated.name}」` },
        rawUrl,
        accept,
      )
    }

    if (method === 'DELETE') {
      const removed = state.acmeAccounts[idx]!
      if (!body.viaConfirmation) {
        const msg = '执行「删除 ACME 账户」前需要完成二次确认，本次操作已取消。'
        const auditLog = recordAudit({
          actor: String(body.actor || DEMO_ACTOR),
          targetType: 'certificate',
          targetLabel: `${removed.name} (${removed.caProvider})`,
          action: 'acme_account_delete',
          result: 'blocked',
          detail: msg,
          viaConfirmation: false,
        })
        return makeResponse(400, { ok: false, auditLog, message: msg }, rawUrl, accept)
      }
      const refCerts: DNSAccountCertificateRef[] = state.managedCertificates
        .filter((c) => c.acmeAccountId === id)
        .map((c) => ({ certificateId: c.id, certificateName: c.name, usage: 'acme_account' }))
      if (refCerts.length > 0) {
        const msg = `ACME 账户「${removed.name}」仍被 ${refCerts.length} 张托管证书引用，请先切换账户或删除关联证书后再试。`
        const auditLog = recordAudit({
          actor: String(body.actor || DEMO_ACTOR),
          targetType: 'certificate',
          targetLabel: `${removed.name} (${removed.caProvider})`,
          action: 'acme_account_delete',
          result: 'blocked',
          detail: msg,
          viaConfirmation: true,
        })
        return makeResponse(
          409,
          { ok: false, referencedByCertificates: refCerts, auditLog, message: msg },
          rawUrl,
          accept,
        )
      }
      state.acmeAccounts = state.acmeAccounts.filter((a) => a.id !== id)
      const auditLog = recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        targetType: 'certificate',
        targetLabel: `${removed.name} (${removed.caProvider})`,
        action: 'acme_account_delete',
        result: 'success',
        detail: `演示模式已删除 ACME 账户「${removed.name}」。`,
        viaConfirmation: true,
      })
      return makeResponse(
        200,
        { ok: true, account: removed, auditLog, message: `已删除 ACME 账户「${removed.name}」` },
        rawUrl,
        accept,
      )
    }
  }

  // ==================== Certificates Plugin: Managed Certificates, CNAME Verify & PEM Export ====================
  const syncDemoCertRefs = () => {
    const nextRefs: Record<string, DNSAccountCertificateRef[]> = {}
    const addRef = (accId: string | undefined, certId: string, certName: string, usage: string) => {
      if (!accId) return
      const list = nextRefs[accId] ?? []
      if (!list.some((r) => r.certificateId === certId && r.usage === usage)) {
        list.push({ certificateId: certId, certificateName: certName, usage })
      }
      nextRefs[accId] = list
    }
    const acmeCounts: Record<string, number> = {}
    for (const c of state.managedCertificates) {
      acmeCounts[c.acmeAccountId] = (acmeCounts[c.acmeAccountId] ?? 0) + 1
      if (c.defaultDnsAccountId) {
        addRef(
          c.defaultDnsAccountId,
          c.id,
          c.name,
          c.validationMode === 'cname_delegation' ? 'cname_delegation' : 'default',
        )
      }
      for (const r of c.validationRules) {
        if (r.dnsAccountId) {
          addRef(r.dnsAccountId, c.id, c.name, r.mode === 'cname_delegation' ? 'cname_delegation' : 'direct')
        }
      }
    }
    state.dnsCertRefs = nextRefs
    state.dnsAccounts = state.dnsAccounts.map((a) => {
      const uniqueCerts = new Set((nextRefs[a.id] ?? []).map((r) => r.certificateId))
      return { ...a, certificateCount: uniqueCerts.size }
    })
    state.acmeAccounts = state.acmeAccounts.map((a) => ({
      ...a,
      certificateCount: acmeCounts[a.id] ?? 0,
    }))
  }

  const syncDemoCertTargetSummaries = () => {
    const hostById = new Map(state.hosts.map((h) => [h.id, h]))
    state.managedCertificates = state.managedCertificates.map((cert) => {
      const fp = cert.certFingerprint ?? ''
      const list = (state.certificateDeployTargets[cert.id] ?? []).map((t) => {
        const h = hostById.get(t.hostId)
        return {
          ...t,
          hostName: h?.name ?? t.hostName ?? t.hostId,
          hostProbeStatus: h?.probeStatus ?? t.hostProbeStatus ?? 'online',
          needsSync: t.enabled && Boolean(fp) && (t.lastDeployedFingerprint ?? '') !== fp,
        }
      })
      state.certificateDeployTargets[cert.id] = list
      const sum: CertificateTargetSummaryDTO = {
        total: list.length,
        enabled: 0,
        synced: 0,
        pendingCatchup: 0,
        failed: 0,
      }
      for (const t of list) {
        if (!t.enabled) continue
        sum.enabled++
        if (t.status === 'synced') {
          if (!fp || t.lastDeployedFingerprint === fp) sum.synced++
          else sum.pendingCatchup++
        } else if (t.status === 'blocked_disconnected' || t.status === 'pending_retry') {
          sum.pendingCatchup++
        } else if (t.status === 'failed') {
          sum.failed++
        }
      }
      return { ...cert, targetSummary: sum }
    })
  }

  const summarizeDemoCerts = (): ManagedCertificatesSummaryDTO => {
    syncDemoCertTargetSummaries()
    const sum: ManagedCertificatesSummaryDTO = {
      total: state.managedCertificates.length,
      issued: 0,
      pending: 0,
      expiringSoon: 0,
      failed: 0,
      issueFailed: 0,
      pendingCatchup: 0,
      deployFailed: 0,
      attentionCount: 0,
    }
    for (const c of state.managedCertificates) {
      const expiring =
        c.status === 'renew_due' ||
        (c.hasCertificate && c.daysLeft !== null && c.daysLeft <= c.renewBeforeDays)
      if (c.status === 'issued' || c.status === 'renew_due') sum.issued++
      else if (c.status === 'pending' || c.status === 'issuing') sum.pending++
      else if (c.status === 'failed') {
        sum.failed++
        sum.issueFailed++
      }
      if (expiring) sum.expiringSoon++
      sum.pendingCatchup += c.targetSummary.pendingCatchup
      sum.deployFailed += c.targetSummary.failed
      if (
        expiring ||
        c.status === 'failed' ||
        c.targetSummary.pendingCatchup > 0 ||
        c.targetSummary.failed > 0
      ) {
        sum.attentionCount++
      }
    }
    return sum
  }

  const challengeFqdnFor = (dom: string) => {
    const clean = dom.trim().toLowerCase().replace(/\.+$/, '')
    return `_acme-challenge.${clean.startsWith('*.') ? clean.slice(2) : clean}`
  }

  const certDisabledResponse = () =>
    makeResponse<T>(
      403,
      {
        ok: false,
        error: 'plugin_disabled',
        pluginId: 'certificates',
        message: '插件「自动证书」当前已停用。',
      },
      rawUrl,
      accept,
    )

  if (pathname === '/api/v1/certificates/verify-cname' && method === 'POST') {
    if (!isPluginEnabled('certificates')) return certDisabledResponse()
    const rawItems = Array.isArray(body.items)
      ? (body.items as Array<{ domain?: string; delegationTargetFqdn?: string }>)
      : (Array.isArray(body.domains)
          ? (body.domains as string[])
          : typeof body.domain === 'string' && body.domain.trim()
            ? [body.domain]
            : []
        ).map((d) => ({ domain: d, delegationTargetFqdn: String(body.delegationTargetFqdn || '') }))
    if (rawItems.length === 0) {
      return makeResponse(400, { ok: false, error: '请提供待检测的域名与 CNAME 委派目标' }, rawUrl, accept)
    }
    const results = rawItems.map((it) => {
      const dom = String(it.domain || '').trim().toLowerCase().replace(/\.+$/, '')
      const target = String(it.delegationTargetFqdn || '').trim().toLowerCase().replace(/\.+$/, '')
      const challengeFqdn = challengeFqdnFor(dom)
      const guidance = `${challengeFqdn} CNAME ${target}`
      const matched = target.length > 0 && !target.includes('mismatch') && !target.includes('wrong')
      return {
        domain: dom,
        challengeFqdn,
        expectedTarget: target,
        observedCname: matched ? target : 'unconfigured.example.invalid',
        matched,
        guidance,
        message: matched
          ? `演示模式检测通过：${challengeFqdn} → ${target} 已生效。`
          : `演示模式检测到 CNAME 未匹配，请在外部 DNS 添加：${guidance}`,
      }
    })
    const allOk = results.every((r) => r.matched)
    return makeResponse(
      200,
      {
        ok: allOk,
        results,
        message: allOk
          ? `全部 ${results.length} 条 CNAME 验证委派已生效。`
          : '部分 CNAME 验证委派未匹配，请按指引完成 DNS 配置。',
      },
      rawUrl,
      accept,
    )
  }

  if (pathname === '/api/v1/certificates') {
    if (!isPluginEnabled('certificates')) return certDisabledResponse()
    if (method === 'GET') {
      return makeResponse(
        200,
        { certificates: state.managedCertificates, summary: summarizeDemoCerts() },
        rawUrl,
        accept,
      )
    }
    if (method === 'POST') {
      const rawDomains = Array.isArray(body.domains)
        ? (body.domains as unknown[]).map((d) => String(d || '').trim().toLowerCase().replace(/\.+$/, '')).filter(Boolean)
        : []
      const domains = Array.from(new Set(rawDomains))
      if (domains.length === 0) {
        return makeResponse(400, { ok: false, error: '请至少填写一个有效域名' }, rawUrl, accept)
      }
      const acmeAcct = state.acmeAccounts.find((a) => a.id === String(body.acmeAccountId || ''))
      if (!acmeAcct) {
        return makeResponse(400, { ok: false, error: '所选 ACME 账户不存在' }, rawUrl, accept)
      }
      const valMode: CertValidationMode =
        body.validationMode === 'cname_delegation' ? 'cname_delegation' : 'direct'
      const defDnsId = String(body.defaultDnsAccountId || '').trim()
      const defDns = state.dnsAccounts.find((d) => d.id === defDnsId)
      const rules = Array.isArray(body.validationRules)
        ? (body.validationRules as CertificateDomainValidationRule[]).map((r) => {
            const dAcc = state.dnsAccounts.find((d) => d.id === r.dnsAccountId)
            return {
              ...r,
              dnsAccountName: dAcc?.name,
              dnsProvider: dAcc?.provider,
              challengeRecordName: challengeFqdnFor(r.domain),
            }
          })
        : []
      const algo: CertKeyAlgorithm =
        body.keyAlgorithm === 'rsa2048' || body.keyAlgorithm === 'rsa4096' ? body.keyAlgorithm : 'ec256'
      const id = nextId('cert')
      const cert: ManagedCertificateDTO = {
        id,
        name: String(body.name || '').trim() || domains[0]!,
        acmeAccountId: acmeAcct.id,
        acmeAccountName: acmeAcct.name,
        acmeCaProvider: acmeAcct.caProvider,
        domains,
        registeredDomainId: typeof body.registeredDomainId === 'string' ? body.registeredDomainId || undefined : undefined,
        hostnameEndpointId: typeof body.hostnameEndpointId === 'string' ? body.hostnameEndpointId || undefined : undefined,
        keyAlgorithm: algo,
        validationMode: valMode,
        defaultDnsAccountId: defDns?.id,
        defaultDnsAccountName: defDns?.name,
        defaultDnsProvider: defDns?.provider,
        delegationTargetFqdn:
          valMode === 'cname_delegation' && typeof body.delegationTargetFqdn === 'string'
            ? body.delegationTargetFqdn.trim() || undefined
            : undefined,
        validationRules: rules,
        autoRenew: typeof body.autoRenew === 'boolean' ? body.autoRenew : true,
        renewBeforeDays: typeof body.renewBeforeDays === 'number' ? body.renewBeforeDays : 30,
        status: 'pending',
        hasCertificate: false,
        daysLeft: null,
        certSans: [],
        consecutiveFailures: 0,
        targetSummary: { total: 0, enabled: 0, synced: 0, pendingCatchup: 0, failed: 0 },
        createdAt: nowIso(),
        updatedAt: nowIso(),
      }
      state.managedCertificates = [cert, ...state.managedCertificates]
      state.certificateDeployTargets[id] = []
      state.certificateRuns[id] = []
      syncDemoCertRefs()
      const auditLog = recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        targetType: 'certificate',
        targetLabel: cert.name,
        action: 'certificate_create',
        result: 'success',
        detail: `演示模式已创建托管证书「${cert.name}」（域名=${cert.domains.join(', ')}）。`,
        viaConfirmation: false,
      })
      return makeResponse(
        201,
        { ok: true, certificate: cert, auditLog, message: `已创建托管证书「${cert.name}」` },
        rawUrl,
        accept,
      )
    }
  }

  const validateDemoHostFilePath = (raw: string): string | null => {
    const p = raw.trim()
    if (!p || !p.startsWith('/')) return '必须使用以 / 开头的规范绝对路径'
    if (p.includes('..') || p.includes('\0') || p.includes('//')) return `路径格式非法：${p}`
    const forbidden = [
      '/proc',
      '/sys',
      '/dev',
      '/boot',
      '/etc/systemd',
      '/lib/systemd',
      '/usr/lib/systemd',
      '/etc/pam.d',
      '/etc/sudoers',
      '/etc/sudoers.d',
      '/etc/shadow',
      '/etc/passwd',
      '/etc/ssh',
    ]
    if (p === '/' || forbidden.some((pre) => p === pre || p.startsWith(`${pre}/`))) {
      return `禁止写入系统敏感目录：${p}`
    }
    return null
  }

  const runDemoDeployTargets = (
    cert: ManagedCertificateDTO,
    targetIds: string[] | null,
    actor: string,
    viaConfirmation: boolean,
  ): { status: number; payload: Record<string, unknown> } => {
    syncDemoCertTargetSummaries()
    if (!cert.hasCertificate || !cert.certFingerprint) {
      return {
        status: 409,
        payload: { ok: false, results: [], message: '该托管证书尚未签发，请先完成签发后再下发。' },
      }
    }
    const allTargets = state.certificateDeployTargets[cert.id] ?? []
    const selected = targetIds
      ? allTargets.filter((t) => targetIds.includes(t.id))
      : allTargets.filter((t) => t.enabled)
    if (selected.length === 0) {
      return {
        status: 400,
        payload: { ok: false, results: [], message: '当前托管证书没有已启用的部署目标。' },
      }
    }
    if (targetIds && selected.some((t) => !t.enabled)) {
      return {
        status: 400,
        payload: { ok: false, results: [], message: '该部署目标已停用，请先启用后再下发。' },
      }
    }

    const fp = cert.certFingerprint
    const results: CertificateDeployItemResult[] = []
    let succeededCount = 0
    let blockedCount = 0
    let failedCount = 0

    for (const t of selected) {
      const host = state.hosts.find((h) => h.id === t.hostId)
      if (!host || host.probeStatus === 'disconnected') {
        blockedCount++
        const msg = `受管主机「${host?.name ?? t.hostId}」当前处于断联状态，已依据断联写保护拦截下发并标记目标「${t.name}」为待补发。`
        const updatedTarget: CertificateDeployTargetDTO = {
          ...t,
          status: 'blocked_disconnected',
          lastError: msg,
          needsSync: true,
          updatedAt: nowIso(),
        }
        state.certificateDeployTargets[cert.id] = (state.certificateDeployTargets[cert.id] ?? []).map((x) =>
          x.id === t.id ? updatedTarget : x,
        )
        const run: CertificateRunDTO = {
          id: nextId('crun'),
          certificateId: cert.id,
          targetId: t.id,
          targetName: t.name,
          action: 'deploy',
          triggerSource: 'manual',
          actor,
          status: 'blocked',
          summary: msg,
          errorMessage: msg,
          certFingerprint: fp,
          startedAt: nowIso(-1),
          finishedAt: nowIso(),
        }
        state.certificateRuns[cert.id] = [run, ...(state.certificateRuns[cert.id] ?? [])]
        const auditLog = recordAudit({
          actor,
          hostId: t.hostId,
          targetType: 'certificate',
          targetLabel: `${cert.name} → ${t.name}`,
          action: 'certificate_deploy',
          result: 'blocked',
          detail: msg,
          viaConfirmation,
        })
        results.push({
          targetId: t.id,
          targetName: t.name,
          hostId: t.hostId,
          hostName: host?.name ?? t.hostId,
          ok: false,
          blocked: true,
          httpStatus: 409,
          status: 'blocked_disconnected',
          message: msg,
          target: updatedTarget,
          run,
          auditLog,
        })
        continue
      }

      if (t.targetType === 'one_panel_site') {
        if (!isPluginEnabled(ONE_PANEL_ID)) {
          blockedCount++
          const msg = `插件「1Panel」当前已停用，已拦截向主机「${host.name}」的 1Panel 网站下发证书。`
          const updatedTarget: CertificateDeployTargetDTO = {
            ...t,
            status: 'failed',
            lastError: msg,
            needsSync: true,
            updatedAt: nowIso(),
          }
          state.certificateDeployTargets[cert.id] = (state.certificateDeployTargets[cert.id] ?? []).map((x) =>
            x.id === t.id ? updatedTarget : x,
          )
          const run: CertificateRunDTO = {
            id: nextId('crun'),
            certificateId: cert.id,
            targetId: t.id,
            targetName: t.name,
            action: 'deploy',
            triggerSource: 'manual',
            actor,
            status: 'blocked',
            summary: msg,
            errorMessage: msg,
            certFingerprint: fp,
            startedAt: nowIso(-1),
            finishedAt: nowIso(),
          }
          state.certificateRuns[cert.id] = [run, ...(state.certificateRuns[cert.id] ?? [])]
          const auditLog = recordAudit({
            actor,
            hostId: host.id,
            targetType: 'certificate',
            targetLabel: `${cert.name} → ${t.name} (${host.name})`,
            action: 'certificate_deploy',
            result: 'blocked',
            detail: msg,
            viaConfirmation,
          })
          results.push({
            targetId: t.id,
            targetName: t.name,
            hostId: host.id,
            hostName: host.name,
            ok: false,
            error: 'plugin_disabled',
            pluginId: ONE_PANEL_ID,
            blocked: true,
            httpStatus: 403,
            status: 'failed',
            message: msg,
            target: updatedTarget,
            run,
            auditLog,
          })
          continue
        }

        const binding = state.pluginSettings[`${ONE_PANEL_ID}:${host.id}`]
        const apiVersion = savedOnePanelAPIVersion(binding?.config)
        const panelUrl =
          binding?.configured && binding.secretsMasked.apiKey
            ? normalizePanelUrl(binding.config.panelUrl ?? '')
            : null
        if (!panelUrl || !apiVersion) {
          failedCount++
          const msg = `主机「${host.name}」尚未配置 1Panel 面板地址、API 代际与密钥，请先在主机详情「1Panel」页签保存凭据。`
          const updatedTarget: CertificateDeployTargetDTO = {
            ...t,
            status: 'failed',
            lastError: msg,
            needsSync: true,
            updatedAt: nowIso(),
          }
          state.certificateDeployTargets[cert.id] = (state.certificateDeployTargets[cert.id] ?? []).map((x) =>
            x.id === t.id ? updatedTarget : x,
          )
          const run: CertificateRunDTO = {
            id: nextId('crun'),
            certificateId: cert.id,
            targetId: t.id,
            targetName: t.name,
            action: 'deploy',
            triggerSource: 'manual',
            actor,
            status: 'failed',
            summary: msg,
            errorMessage: msg,
            certFingerprint: fp,
            startedAt: nowIso(-1),
            finishedAt: nowIso(),
          }
          state.certificateRuns[cert.id] = [run, ...(state.certificateRuns[cert.id] ?? [])]
          const auditLog = recordAudit({
            actor,
            hostId: host.id,
            targetType: 'certificate',
            targetLabel: `${cert.name} → ${t.name} (${host.name})`,
            action: 'certificate_deploy',
            result: 'failed',
            detail: msg,
            viaConfirmation,
          })
          results.push({
            targetId: t.id,
            targetName: t.name,
            hostId: host.id,
            hostName: host.name,
            ok: false,
            httpStatus: 400,
            status: 'failed',
            message: msg,
            target: updatedTarget,
            run,
            auditLog,
          })
          continue
        }

        succeededCount++
        const isWebsiteMode = t.config.deployMode === 'website_id'
        const summary = isWebsiteMode
          ? `演示模式已通过 1Panel ${apiVersion} 为网站 #${t.config.websiteId ?? '—'}${t.config.websiteName ? ` (${t.config.websiteName})` : ''} 绑定上传新证书并重载 HTTPS`
          : `演示模式已通过 1Panel ${apiVersion} 覆盖更新网站证书 #${t.config.sslId ?? '—'} 并自动同步关联站点`
        if (isWebsiteMode && typeof t.config.websiteId === 'number') {
          const catalog = getDemoOnePanelCatalog(host.id)
          const site = catalog.websites.find((s) => s.id === t.config.websiteId)
          if (site) site.protocol = 'HTTPS'
        }
        const updatedTarget: CertificateDeployTargetDTO = {
          ...t,
          status: 'synced',
          lastDeployedFingerprint: fp,
          lastDeployedAt: nowIso(),
          lastError: undefined,
          needsSync: false,
          updatedAt: nowIso(),
        }
        state.certificateDeployTargets[cert.id] = (state.certificateDeployTargets[cert.id] ?? []).map((x) =>
          x.id === t.id ? updatedTarget : x,
        )
        const run: CertificateRunDTO = {
          id: nextId('crun'),
          certificateId: cert.id,
          targetId: t.id,
          targetName: t.name,
          action: 'deploy',
          triggerSource: 'manual',
          actor,
          status: 'success',
          summary,
          output: isWebsiteMode
            ? `[one-panel:${apiVersion}] POST /websites/${t.config.websiteId}/https (enable=true, type=manual, importType=paste) succeeded`
            : `[one-panel:${apiVersion}] POST /websites/ssl/upload (mode=paste, sslID=${t.config.sslId}) succeeded; synced bound websites`,
          certFingerprint: fp,
          startedAt: nowIso(-1),
          finishedAt: nowIso(),
        }
        state.certificateRuns[cert.id] = [run, ...(state.certificateRuns[cert.id] ?? [])]
        const auditLog = recordAudit({
          actor,
          hostId: host.id,
          targetType: 'certificate',
          targetLabel: `${cert.name} → ${t.name} (${host.name})`,
          action: 'certificate_deploy',
          result: 'success',
          detail: `${summary}（仅网站 SSL，未触碰面板控制台 HTTPS，未修改探针只读 TLS 观测）。`,
          viaConfirmation,
        })
        results.push({
          targetId: t.id,
          targetName: t.name,
          hostId: host.id,
          hostName: host.name,
          ok: true,
          httpStatus: 200,
          status: 'synced',
          message: summary,
          target: updatedTarget,
          run,
          auditLog,
        })
        continue
      }

      if (t.targetType === 'bt_panel_site') {
        if (!isPluginEnabled('bt-panel')) {
          blockedCount++
          const msg = '插件「宝塔面板桥接」(bt-panel) 当前已停用，已拦截向宝塔站点下发 SSL 证书。'
          const updatedTarget: CertificateDeployTargetDTO = {
            ...t,
            status: 'failed',
            lastError: msg,
            needsSync: true,
            updatedAt: nowIso(),
          }
          state.certificateDeployTargets[cert.id] = (state.certificateDeployTargets[cert.id] ?? []).map((x) =>
            x.id === t.id ? updatedTarget : x,
          )
          const run: CertificateRunDTO = {
            id: nextId('crun'),
            certificateId: cert.id,
            targetId: t.id,
            targetName: t.name,
            action: 'deploy',
            triggerSource: 'manual',
            actor,
            status: 'blocked',
            summary: msg,
            errorMessage: msg,
            certFingerprint: fp,
            startedAt: nowIso(-1),
            finishedAt: nowIso(),
          }
          state.certificateRuns[cert.id] = [run, ...(state.certificateRuns[cert.id] ?? [])]
          const auditLog = recordAudit({
            actor,
            hostId: host.id,
            targetType: 'certificate',
            targetLabel: `${cert.name} → ${t.name} (${host.name})`,
            action: 'certificate_deploy',
            result: 'blocked',
            detail: msg,
            viaConfirmation,
          })
          results.push({
            targetId: t.id,
            targetName: t.name,
            hostId: host.id,
            hostName: host.name,
            ok: false,
            error: 'plugin_disabled',
            pluginId: 'bt-panel',
            blocked: true,
            httpStatus: 403,
            status: 'failed',
            message: msg,
            target: updatedTarget,
            run,
            auditLog,
          })
          continue
        }

        const btOv = state.btOverviews[host.id]
        if (!btOv?.binding.bound) {
          failedCount++
          const msg = `目标主机「${host.name}」尚未配置宝塔面板绑定凭据，请先在单机「宝塔面板」页签完成接入。`
          const updatedTarget: CertificateDeployTargetDTO = {
            ...t,
            status: 'failed',
            lastError: msg,
            needsSync: true,
            updatedAt: nowIso(),
          }
          state.certificateDeployTargets[cert.id] = (state.certificateDeployTargets[cert.id] ?? []).map((x) =>
            x.id === t.id ? updatedTarget : x,
          )
          const run: CertificateRunDTO = {
            id: nextId('crun'),
            certificateId: cert.id,
            targetId: t.id,
            targetName: t.name,
            action: 'deploy',
            triggerSource: 'manual',
            actor,
            status: 'failed',
            summary: msg,
            errorMessage: msg,
            certFingerprint: fp,
            startedAt: nowIso(-1),
            finishedAt: nowIso(),
          }
          state.certificateRuns[cert.id] = [run, ...(state.certificateRuns[cert.id] ?? [])]
          const auditLog = recordAudit({
            actor,
            hostId: host.id,
            targetType: 'certificate',
            targetLabel: `${cert.name} → ${t.name} (${host.name})`,
            action: 'certificate_deploy',
            result: 'failed',
            detail: msg,
            viaConfirmation,
          })
          results.push({
            targetId: t.id,
            targetName: t.name,
            hostId: host.id,
            hostName: host.name,
            ok: false,
            httpStatus: 400,
            status: 'failed',
            message: msg,
            target: updatedTarget,
            run,
            auditLog,
          })
          continue
        }

        succeededCount++
        const siteName = String(t.config.siteName || t.name)
        const isDocker = t.config.siteType === 'docker'
        const endpoint = isDocker ? '/mod/docker/com/set_site_ssl' : '/site?action=SetSSL'
        const siteTypeLabel = isDocker ? '13.x Docker 站点' : '经典站点'
        const summary = `演示模式已通过宝塔 API (${endpoint}) 向${siteTypeLabel}「${siteName}」部署网站 SSL 证书`
        const updatedTarget: CertificateDeployTargetDTO = {
          ...t,
          status: 'synced',
          lastDeployedFingerprint: fp,
          lastDeployedAt: nowIso(),
          lastError: undefined,
          needsSync: false,
          updatedAt: nowIso(),
        }
        state.certificateDeployTargets[cert.id] = (state.certificateDeployTargets[cert.id] ?? []).map((x) =>
          x.id === t.id ? updatedTarget : x,
        )
        const run: CertificateRunDTO = {
          id: nextId('crun'),
          certificateId: cert.id,
          targetId: t.id,
          targetName: t.name,
          action: 'deploy',
          triggerSource: 'manual',
          actor,
          status: 'success',
          summary,
          output: `[bt-panel] POST ${endpoint} site=${siteName} type=${isDocker ? 'docker' : 'classic'} -> 站点 SSL 证书配置成功`,
          certFingerprint: fp,
          startedAt: nowIso(-1),
          finishedAt: nowIso(),
        }
        state.certificateRuns[cert.id] = [run, ...(state.certificateRuns[cert.id] ?? [])]
        const auditLog = recordAudit({
          actor,
          hostId: host.id,
          targetType: 'certificate',
          targetLabel: `${cert.name} → ${t.name} (${host.name})`,
          action: 'certificate_deploy',
          result: 'success',
          detail: `${summary}（仅网站 SSL，未修改宝塔面板控制台 HTTPS 及探针只读 TLS 观测）。`,
          viaConfirmation,
        })
        results.push({
          targetId: t.id,
          targetName: t.name,
          hostId: host.id,
          hostName: host.name,
          ok: true,
          httpStatus: 200,
          status: 'synced',
          message: summary,
          target: updatedTarget,
          run,
          auditLog,
        })
        continue
      }

      succeededCount++
      const reloadAction = String(t.config.reloadAction || 'none')
      const summary =
        reloadAction === 'custom_shell'
          ? `演示模式已原子写入 ${t.config.certPath} (0644) & ${t.config.keyPath} (0600)，并以 sshUser 执行 sh -c（无 sudo -n）成功`
          : `演示模式已原子写入 ${t.config.certPath} (0644) & ${t.config.keyPath} (0600)，并完成 ${reloadAction}`
      const updatedTarget: CertificateDeployTargetDTO = {
        ...t,
        status: 'synced',
        lastDeployedFingerprint: fp,
        lastDeployedAt: nowIso(),
        lastError: undefined,
        needsSync: false,
        updatedAt: nowIso(),
      }
      state.certificateDeployTargets[cert.id] = (state.certificateDeployTargets[cert.id] ?? []).map((x) =>
        x.id === t.id ? updatedTarget : x,
      )
      const run: CertificateRunDTO = {
        id: nextId('crun'),
        certificateId: cert.id,
        targetId: t.id,
        targetName: t.name,
        action: 'deploy',
        triggerSource: 'manual',
        actor,
        status: 'success',
        summary,
        output: [
          `[backup] saved backup files in /var/lib/ohp/backups/certificates/`,
          `[files] atomically deployed fullchain=${t.config.certPath} (0644) & privkey=${t.config.keyPath} (0600)`,
          reloadAction === 'custom_shell'
            ? `[custom_shell] sh -c ${JSON.stringify(t.config.customShellCommand || '')} (no sudo -n) -> exit 0`
            : `[reload] ${reloadAction} succeeded`,
        ].join('\n'),
        certFingerprint: fp,
        startedAt: nowIso(-1),
        finishedAt: nowIso(),
      }
      state.certificateRuns[cert.id] = [run, ...(state.certificateRuns[cert.id] ?? [])]
      const auditLog = recordAudit({
        actor,
        hostId: t.hostId,
        targetType: 'certificate',
        targetLabel: `${cert.name} → ${t.name} (${host.name})`,
        action: 'certificate_deploy',
        result: 'success',
        detail: `${summary}（未修改探针只读 TLS 观测）。`,
        viaConfirmation,
      })
      results.push({
        targetId: t.id,
        targetName: t.name,
        hostId: t.hostId,
        hostName: host.name,
        ok: true,
        httpStatus: 200,
        status: 'synced',
        message: summary,
        target: updatedTarget,
        run,
        auditLog,
      })
    }

    syncDemoCertTargetSummaries()
    const refreshedCert = state.managedCertificates.find((c) => c.id === cert.id)!
    const single = Boolean(targetIds && targetIds.length === 1 && results.length === 1)
    const allOk = succeededCount === selected.length && blockedCount === 0 && failedCount === 0
    const status = single
      ? results[0]!.httpStatus
      : allOk || succeededCount > 0
        ? 200
        : blockedCount > 0 && failedCount === 0
          ? results[0]!.httpStatus
          : results[0]?.httpStatus === 400
            ? 400
            : 502
    const topError = single
      ? results[0]!.error
      : blockedCount > 0 && failedCount === 0 && succeededCount === 0
        ? results[0]?.error
        : undefined
    const topPluginId = single
      ? results[0]!.pluginId
      : blockedCount > 0 && failedCount === 0 && succeededCount === 0
        ? results[0]?.pluginId
        : undefined
    const formatAllBlockedMessage = (): string => {
      let discCnt = 0
      let pluginDisCnt = 0
      let retryCnt = 0
      for (const item of results) {
        if (!item.blocked) continue
        if (item.error === 'plugin_disabled' || item.pluginId) pluginDisCnt++
        else if (item.status === 'blocked_disconnected') discCnt++
        else if (item.status === 'pending_retry') retryCnt++
      }
      if (pluginDisCnt === blockedCount) {
        return `托管证书「${cert.name}」全部 ${blockedCount} 个目标因关联插件停用已拦截，请启用对应插件后重新下发。`
      }
      if (discCnt === blockedCount) {
        return `托管证书「${cert.name}」全部 ${blockedCount} 个目标因受管主机断联已拦截，已标记待补发。`
      }
      if (retryCnt === blockedCount) {
        return `托管证书「${cert.name}」全部 ${blockedCount} 个目标因安全护栏暂缓，已标记待重试。`
      }
      const parts: string[] = []
      if (discCnt > 0) parts.push(`主机断联 ${discCnt} 个（已标记待补发）`)
      if (pluginDisCnt > 0) parts.push(`插件停用已拦截 ${pluginDisCnt} 个`)
      if (retryCnt > 0) parts.push(`护栏暂缓 ${retryCnt} 个（待重试）`)
      return parts.length > 0
        ? `托管证书「${cert.name}」全部 ${blockedCount} 个目标已被安全护栏拦截：${parts.join('，')}。`
        : `托管证书「${cert.name}」全部 ${blockedCount} 个目标已被安全护栏拦截。`
    }
    const message = single
      ? results[0]!.message
      : allOk
        ? `托管证书「${cert.name}」已成功下发至全部 ${succeededCount} 个启用目标。`
        : succeededCount > 0
          ? `托管证书「${cert.name}」部分完成下发：成功 ${succeededCount} 个，护栏拦截 ${blockedCount} 个，失败 ${failedCount} 个。`
          : blockedCount > 0 && failedCount === 0
            ? formatAllBlockedMessage()
            : `托管证书「${cert.name}」下发失败：成功 ${succeededCount} 个，拦截 ${blockedCount} 个，失败 ${failedCount} 个。`
    return {
      status,
      payload: {
        ok: allOk,
        ...(topError ? { error: topError } : {}),
        ...(topPluginId ? { pluginId: topPluginId } : {}),
        certificate: refreshedCert,
        target: single ? results[0]!.target : undefined,
        run: single ? results[0]!.run : undefined,
        auditLog: single ? results[0]!.auditLog : undefined,
        totalTargets: selected.length,
        succeededCount,
        blockedCount,
        failedCount,
        results,
        message,
      },
    }
  }

  const certOnePanelOptsMatch = pathname.match(/^\/api\/v1\/certificates\/hosts\/([^/]+)\/one-panel\/options$/)
  if (certOnePanelOptsMatch && method === 'GET') {
    if (!isPluginEnabled('certificates')) return certDisabledResponse()
    if (!isPluginEnabled(ONE_PANEL_ID)) {
      return makeResponse(
        403,
        { ok: false, error: 'plugin_disabled', pluginId: ONE_PANEL_ID, message: '1Panel 插件当前已停用' },
        rawUrl,
        accept,
      )
    }
    const hostId = decodeURIComponent(certOnePanelOptsMatch[1]!)
    const host = state.hosts.find((h) => h.id === hostId)
    if (!host) return makeResponse(404, { error: '未找到目标受管主机。' }, rawUrl, accept)
    const binding = state.pluginSettings[`${ONE_PANEL_ID}:${host.id}`]
    const apiVersion = savedOnePanelAPIVersion(binding?.config)
    const panelUrl =
      binding?.configured && binding.secretsMasked.apiKey
        ? normalizePanelUrl(binding.config.panelUrl ?? '')
        : null
    if (!panelUrl || !apiVersion) {
      return makeResponse(
        200,
        {
          hostId: host.id,
          hostName: host.name,
          pluginEnabled: true,
          configured: false,
          websites: [],
          certificates: [],
          message: `主机「${host.name}」尚未配置 1Panel 接入凭据，请先在主机详情「1Panel」页签保存面板地址、API 代际与密钥。`,
        },
        rawUrl,
        accept,
      )
    }
    const panel = getDemoOnePanelCatalog(host.id)
    return makeResponse(
      200,
      {
        hostId: host.id,
        hostName: host.name,
        pluginEnabled: true,
        configured: true,
        apiVersion,
        websites: clone(panel.websites),
        certificates: clone(ONE_PANEL_DEMO_SSLS),
      },
      rawUrl,
      accept,
    )
  }

  const certHostBtSitesMatch = pathname.match(/^\/api\/v1\/certificates\/hosts\/([^/]+)\/bt-panel\/sites$/)
  if (certHostBtSitesMatch && method === 'GET') {
    if (!isPluginEnabled('certificates')) return certDisabledResponse()
    if (!isPluginEnabled('bt-panel')) {
      return makeResponse(
        403,
        {
          ok: false,
          error: 'plugin_disabled',
          pluginId: 'bt-panel',
          message: '插件「宝塔面板桥接」(bt-panel) 当前已停用。',
        },
        rawUrl,
        accept,
      )
    }
    const hostId = decodeURIComponent(certHostBtSitesMatch[1]!)
    const host = state.hosts.find((h) => h.id === hostId)
    if (!host) return makeResponse(404, { error: 'host not found' }, rawUrl, accept)
    const btOv = state.btOverviews[hostId]
    if (!btOv?.binding.bound) {
      return makeResponse(
        200,
        {
          hostId,
          pluginEnabled: true,
          bound: false,
          sites: [],
        },
        rawUrl,
        accept,
      )
    }
    return makeResponse(
      200,
      {
        hostId,
        pluginEnabled: true,
        bound: true,
        panelUrl: btOv.binding.panelUrl,
        btVersion: btOv.binding.btVersion,
        sites: btOv.sites.map((s) => ({
          id: s.id,
          name: s.name,
          siteType: s.projectType.toLowerCase().includes('docker') ? 'docker' : 'classic',
          projectType: s.projectType,
          status: s.status,
          path: s.path,
          ps: s.ps,
        })),
      },
      rawUrl,
      accept,
    )
  }

  const certTargetDeployMatch = pathname.match(/^\/api\/v1\/certificates\/([^/]+)\/targets\/([^/]+)\/deploy$/)
  if (certTargetDeployMatch && method === 'POST') {
    if (!isPluginEnabled('certificates')) return certDisabledResponse()
    const certId = decodeURIComponent(certTargetDeployMatch[1]!)
    const targetId = decodeURIComponent(certTargetDeployMatch[2]!)
    const cert = state.managedCertificates.find((c) => c.id === certId)
    if (!cert) return makeResponse(404, { error: '托管证书不存在' }, rawUrl, accept)
    const target = (state.certificateDeployTargets[certId] ?? []).find((t) => t.id === targetId)
    if (!target) return makeResponse(404, { error: '证书部署目标不存在' }, rawUrl, accept)
    const actor = String(body.actor || DEMO_ACTOR)
    if (!body.viaConfirmation) {
      const msg = '执行「单目标立即下发证书」前需要完成二次确认，本次操作已取消。'
      const auditLog = recordAudit({
        actor,
        hostId: target.hostId,
        targetType: 'certificate',
        targetLabel: `${cert.name} → ${target.name}`,
        action: 'certificate_deploy',
        result: 'blocked',
        detail: msg,
        viaConfirmation: false,
      })
      return makeResponse(400, { ok: false, auditLog, results: [], message: msg }, rawUrl, accept)
    }
    const { status, payload } = runDemoDeployTargets(cert, [targetId], actor, true)
    return makeResponse(status, payload, rawUrl, accept)
  }

  const certDeployMatch = pathname.match(/^\/api\/v1\/certificates\/([^/]+)\/deploy$/)
  if (certDeployMatch && method === 'POST') {
    if (!isPluginEnabled('certificates')) return certDisabledResponse()
    const certId = decodeURIComponent(certDeployMatch[1]!)
    const cert = state.managedCertificates.find((c) => c.id === certId)
    if (!cert) return makeResponse(404, { error: '托管证书不存在' }, rawUrl, accept)
    const actor = String(body.actor || DEMO_ACTOR)
    if (!body.viaConfirmation) {
      const msg = '执行「立即下发托管证书」前需要完成二次确认，本次操作已取消。'
      const auditLog = recordAudit({
        actor,
        targetType: 'certificate',
        targetLabel: cert.name,
        action: 'certificate_deploy',
        result: 'blocked',
        detail: msg,
        viaConfirmation: false,
      })
      return makeResponse(400, { ok: false, auditLog, results: [], message: msg }, rawUrl, accept)
    }
    const { status, payload } = runDemoDeployTargets(cert, null, actor, true)
    return makeResponse(status, payload, rawUrl, accept)
  }

  const certTargetItemMatch = pathname.match(/^\/api\/v1\/certificates\/([^/]+)\/targets\/([^/]+)$/)
  if (certTargetItemMatch) {
    if (!isPluginEnabled('certificates')) return certDisabledResponse()
    const certId = decodeURIComponent(certTargetItemMatch[1]!)
    const targetId = decodeURIComponent(certTargetItemMatch[2]!)
    const cert = state.managedCertificates.find((c) => c.id === certId)
    if (!cert) return makeResponse(404, { error: '托管证书不存在' }, rawUrl, accept)
    const list = state.certificateDeployTargets[certId] ?? []
    const existing = list.find((t) => t.id === targetId)
    if (!existing) return makeResponse(404, { error: '证书部署目标不存在' }, rawUrl, accept)

    if (method === 'PUT') {
      const actor = String(body.actor || DEMO_ACTOR)
      const hostId = String(body.hostId || existing.hostId).trim()
      const host = state.hosts.find((h) => h.id === hostId)
      if (!host) return makeResponse(400, { error: `目标主机 (${hostId}) 不存在` }, rawUrl, accept)
      const targetType = String(body.targetType || existing.targetType || 'managed_host_file').trim()
      const cfg = (body.config && typeof body.config === 'object'
        ? body.config
        : existing.config) as Record<string, unknown>

      if (targetType === 'one_panel_site') {
        const deployMode = String(cfg.deployMode || '').trim().toLowerCase()
        if (deployMode !== 'ssl_id' && deployMode !== 'website_id') {
          return makeResponse(400, { error: '请选择有效的 1Panel 部署模式（ssl_id 或 website_id）' }, rawUrl, accept)
        }
        const sslId = deployMode === 'ssl_id' ? Number(cfg.sslId) : undefined
        const websiteId = deployMode === 'website_id' ? Number(cfg.websiteId) : undefined
        if (deployMode === 'ssl_id' && (!sslId || !Number.isSafeInteger(sslId) || sslId < 1)) {
          return makeResponse(400, { error: '请填写有效的 1Panel 网站证书 ID（sslId）' }, rawUrl, accept)
        }
        if (deployMode === 'website_id' && (!websiteId || !Number.isSafeInteger(websiteId) || websiteId < 1)) {
          return makeResponse(400, { error: '请填写有效的 1Panel 网站 ID（websiteId）' }, rawUrl, accept)
        }
        const nextConfig =
          deployMode === 'ssl_id'
            ? {
                deployMode: 'ssl_id' as const,
                sslId,
                sslPrimaryDomain:
                  typeof cfg.sslPrimaryDomain === 'string' ? cfg.sslPrimaryDomain.trim() || undefined : undefined,
                description:
                  typeof cfg.description === 'string' ? cfg.description.trim() || undefined : undefined,
              }
            : {
                deployMode: 'website_id' as const,
                websiteId,
                websiteName:
                  typeof cfg.websiteName === 'string' ? cfg.websiteName.trim() || undefined : undefined,
              }
        const destChanged =
          host.id !== existing.hostId ||
          targetType !== existing.targetType ||
          deployMode !== String(existing.config.deployMode || '') ||
          (deployMode === 'ssl_id' && sslId !== existing.config.sslId) ||
          (deployMode === 'website_id' && websiteId !== existing.config.websiteId)
        const updated: CertificateDeployTargetDTO = {
          ...existing,
          name: String(body.name || '').trim() || existing.name,
          enabled: typeof body.enabled === 'boolean' ? body.enabled : existing.enabled,
          targetType: 'one_panel_site',
          hostId: host.id,
          hostName: host.name,
          hostProbeStatus: host.probeStatus,
          config: nextConfig,
          ...(destChanged
            ? { status: 'idle', lastDeployedFingerprint: '', lastDeployedAt: undefined, lastError: undefined }
            : {}),
          updatedAt: nowIso(),
        }
        state.certificateDeployTargets[certId] = list.map((x) => (x.id === targetId ? updated : x))
        syncDemoCertTargetSummaries()
        const refreshedCert = state.managedCertificates.find((c) => c.id === certId)!
        const refreshedTarget = (state.certificateDeployTargets[certId] ?? []).find((x) => x.id === targetId)!
        const auditLog = recordAudit({
          actor,
          hostId: host.id,
          targetType: 'certificate',
          targetLabel: `${cert.name} → ${refreshedTarget.name}`,
          action: 'certificate_target_update',
          result: 'success',
          detail: `演示模式已更新 1Panel 网站证书目标「${refreshedTarget.name}」（deployMode=${deployMode}）。`,
          viaConfirmation: Boolean(body.viaConfirmation),
        })
        return makeResponse(
          200,
          { ok: true, target: refreshedTarget, certificate: refreshedCert, auditLog, message: `已更新部署目标「${refreshedTarget.name}」` },
          rawUrl,
          accept,
        )
      }

      if (targetType === 'bt_panel_site') {
        const siteName = String(cfg.siteName || '').trim()
        if (!siteName || !/^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,254}$/.test(siteName)) {
          return makeResponse(400, { error: '宝塔站点名称无效' }, rawUrl, accept)
        }
        const siteType = cfg.siteType === 'docker' ? 'docker' : 'classic'
        const siteId = typeof cfg.siteId === 'number' && cfg.siteId > 0 ? cfg.siteId : undefined
        const projectType = typeof cfg.projectType === 'string' ? cfg.projectType.trim() || undefined : undefined
        const destChanged =
          host.id !== existing.hostId ||
          existing.targetType !== 'bt_panel_site' ||
          siteName !== String(existing.config.siteName || '') ||
          siteType !== String(existing.config.siteType || 'classic')
        const updated: CertificateDeployTargetDTO = {
          ...existing,
          name: String(body.name || '').trim() || existing.name,
          enabled: typeof body.enabled === 'boolean' ? body.enabled : existing.enabled,
          targetType: 'bt_panel_site',
          hostId: host.id,
          hostName: host.name,
          hostProbeStatus: host.probeStatus,
          config: {
            siteName,
            siteType,
            siteId,
            projectType: projectType || (siteType === 'docker' ? 'Docker' : undefined),
          },
          ...(destChanged
            ? { status: 'idle', lastDeployedFingerprint: '', lastDeployedAt: undefined, lastError: undefined }
            : {}),
          updatedAt: nowIso(),
        }
        state.certificateDeployTargets[certId] = list.map((x) => (x.id === targetId ? updated : x))
        syncDemoCertTargetSummaries()
        const refreshedCert = state.managedCertificates.find((c) => c.id === certId)!
        const refreshedTarget = (state.certificateDeployTargets[certId] ?? []).find((x) => x.id === targetId)!
        const auditLog = recordAudit({
          actor,
          hostId: host.id,
          targetType: 'certificate',
          targetLabel: `${cert.name} → ${refreshedTarget.name}`,
          action: 'certificate_target_update',
          result: 'success',
          detail: `演示模式已更新宝塔站点部署目标「${refreshedTarget.name}」（siteName=${siteName}, siteType=${siteType}）。`,
          viaConfirmation: Boolean(body.viaConfirmation),
        })
        return makeResponse(
          200,
          { ok: true, target: refreshedTarget, certificate: refreshedCert, auditLog, message: `已更新部署目标「${refreshedTarget.name}」` },
          rawUrl,
          accept,
        )
      }

      const certPath = String(cfg.certPath || '').trim()
      const keyPath = String(cfg.keyPath || '').trim()
      const err1 = validateDemoHostFilePath(certPath)
      if (err1) return makeResponse(400, { error: `证书公钥链路径无效：${err1}` }, rawUrl, accept)
      const err2 = validateDemoHostFilePath(keyPath)
      if (err2) return makeResponse(400, { error: `证书私钥路径无效：${err2}` }, rawUrl, accept)
      if (certPath === keyPath) {
        return makeResponse(400, { error: '证书公钥链路径与私钥路径不能相同' }, rawUrl, accept)
      }
      const reloadAction = String(cfg.reloadAction || 'none') as CertHostReloadAction
      const customShellCommand = String(cfg.customShellCommand || '').trim()
      if ((reloadAction === 'systemd_reload' || reloadAction === 'systemd_restart') && String(cfg.systemdUnit || '').trim() === 'ohpd.service') {
        return makeResponse(400, { error: '禁止操作核心服务 ohpd.service' }, rawUrl, accept)
      }
      if (reloadAction === 'custom_shell') {
        if (!customShellCommand) {
          return makeResponse(400, { error: '请填写自定义后置 Shell 命令文本' }, rawUrl, accept)
        }
        if (!body.viaConfirmation) {
          const msg = '修改包含自定义后置 Shell 命令的证书部署目标前需要完成二次确认，本次操作已取消。'
          const auditLog = recordAudit({
            actor,
            hostId: host.id,
            targetType: 'certificate',
            targetLabel: `${cert.name} → ${String(body.name || existing.name)}`,
            action: 'certificate_target_update',
            result: 'blocked',
            detail: `${msg}（customShellCommand=${customShellCommand}）`,
            viaConfirmation: false,
          })
          return makeResponse(400, { ok: false, auditLog, message: msg }, rawUrl, accept)
        }
      }
      const destChanged =
        host.id !== existing.hostId ||
        certPath !== String(existing.config.certPath || '') ||
        keyPath !== String(existing.config.keyPath || '')
      const updated: CertificateDeployTargetDTO = {
        ...existing,
        name: String(body.name || '').trim() || existing.name,
        enabled: typeof body.enabled === 'boolean' ? body.enabled : existing.enabled,
        hostId: host.id,
        hostName: host.name,
        hostProbeStatus: host.probeStatus,
        config: {
          certPath,
          keyPath,
          reloadAction,
          systemdUnit: typeof cfg.systemdUnit === 'string' ? cfg.systemdUnit.trim() || undefined : undefined,
          dockerContainer: typeof cfg.dockerContainer === 'string' ? cfg.dockerContainer.trim() || undefined : undefined,
          customShellCommand: reloadAction === 'custom_shell' ? customShellCommand : undefined,
          rollbackOnFailure: cfg.rollbackOnFailure !== false,
          sourceNginxSiteName:
            typeof cfg.sourceNginxSiteName === 'string' ? cfg.sourceNginxSiteName.trim() || undefined : undefined,
        },
        ...(destChanged
          ? { status: 'idle', lastDeployedFingerprint: '', lastDeployedAt: undefined, lastError: undefined }
          : {}),
        updatedAt: nowIso(),
      }
      state.certificateDeployTargets[certId] = list.map((x) => (x.id === targetId ? updated : x))
      syncDemoCertTargetSummaries()
      const refreshedCert = state.managedCertificates.find((c) => c.id === certId)!
      const refreshedTarget = (state.certificateDeployTargets[certId] ?? []).find((x) => x.id === targetId)!
      const auditLog = recordAudit({
        actor,
        hostId: host.id,
        targetType: 'certificate',
        targetLabel: `${cert.name} → ${refreshedTarget.name}`,
        action: 'certificate_target_update',
        result: 'success',
        detail:
          reloadAction === 'custom_shell'
            ? `演示模式已更新部署目标「${refreshedTarget.name}」，customShellCommand=${customShellCommand}`
            : `演示模式已更新部署目标「${refreshedTarget.name}」（${certPath}, ${reloadAction}）。`,
        viaConfirmation: Boolean(body.viaConfirmation),
      })
      return makeResponse(
        200,
        { ok: true, target: refreshedTarget, certificate: refreshedCert, auditLog, message: `已更新部署目标「${refreshedTarget.name}」` },
        rawUrl,
        accept,
      )
    }

    if (method === 'DELETE') {
      const actor = String(body.actor || DEMO_ACTOR)
      if (!body.viaConfirmation) {
        const msg = '执行「删除证书部署目标」前需要完成二次确认，本次操作已取消。'
        const auditLog = recordAudit({
          actor,
          hostId: existing.hostId,
          targetType: 'certificate',
          targetLabel: `${cert.name} → ${existing.name}`,
          action: 'certificate_target_delete',
          result: 'blocked',
          detail: msg,
          viaConfirmation: false,
        })
        return makeResponse(400, { ok: false, auditLog, message: msg }, rawUrl, accept)
      }
      state.certificateDeployTargets[certId] = list.filter((x) => x.id !== targetId)
      syncDemoCertTargetSummaries()
      const refreshedCert = state.managedCertificates.find((c) => c.id === certId)!
      const auditLog = recordAudit({
        actor,
        hostId: existing.hostId,
        targetType: 'certificate',
        targetLabel: `${cert.name} → ${existing.name}`,
        action: 'certificate_target_delete',
        result: 'success',
        detail: `演示模式已删除部署目标「${existing.name}」（仅移除控制面记录，绝不删除目标机磁盘上的证书文件）。`,
        viaConfirmation: true,
      })
      return makeResponse(
        200,
        { ok: true, target: existing, certificate: refreshedCert, auditLog, message: `已删除部署目标「${existing.name}」（仅删除控制面记录）` },
        rawUrl,
        accept,
      )
    }
  }

  const certTargetsMatch = pathname.match(/^\/api\/v1\/certificates\/([^/]+)\/targets$/)
  if (certTargetsMatch) {
    if (!isPluginEnabled('certificates')) return certDisabledResponse()
    const certId = decodeURIComponent(certTargetsMatch[1]!)
    const cert = state.managedCertificates.find((c) => c.id === certId)
    if (!cert) return makeResponse(404, { error: '托管证书不存在' }, rawUrl, accept)

    if (method === 'GET') {
      syncDemoCertTargetSummaries()
      return makeResponse(
        200,
        { certificateId: certId, targets: state.certificateDeployTargets[certId] ?? [] },
        rawUrl,
        accept,
      )
    }

    if (method === 'POST') {
      const actor = String(body.actor || DEMO_ACTOR)
      const hostId = String(body.hostId || '').trim()
      const host = state.hosts.find((h) => h.id === hostId)
      if (!host) return makeResponse(400, { error: '请选择有效的目标受管主机' }, rawUrl, accept)
      const targetType = String(body.targetType || 'managed_host_file').trim()
      const cfg = (body.config && typeof body.config === 'object' ? body.config : {}) as Record<string, unknown>

      if (targetType === 'one_panel_site') {
        const deployMode = String(cfg.deployMode || '').trim().toLowerCase()
        if (deployMode !== 'ssl_id' && deployMode !== 'website_id') {
          return makeResponse(400, { error: '请选择有效的 1Panel 部署模式（ssl_id 或 website_id）' }, rawUrl, accept)
        }
        const sslId = deployMode === 'ssl_id' ? Number(cfg.sslId) : undefined
        const websiteId = deployMode === 'website_id' ? Number(cfg.websiteId) : undefined
        if (deployMode === 'ssl_id' && (!sslId || !Number.isSafeInteger(sslId) || sslId < 1)) {
          return makeResponse(400, { error: '请填写有效的 1Panel 网站证书 ID（sslId）' }, rawUrl, accept)
        }
        if (deployMode === 'website_id' && (!websiteId || !Number.isSafeInteger(websiteId) || websiteId < 1)) {
          return makeResponse(400, { error: '请填写有效的 1Panel 网站 ID（websiteId）' }, rawUrl, accept)
        }
        const nextConfig =
          deployMode === 'ssl_id'
            ? {
                deployMode: 'ssl_id' as const,
                sslId,
                sslPrimaryDomain:
                  typeof cfg.sslPrimaryDomain === 'string' ? cfg.sslPrimaryDomain.trim() || undefined : undefined,
                description:
                  typeof cfg.description === 'string' ? cfg.description.trim() || undefined : undefined,
              }
            : {
                deployMode: 'website_id' as const,
                websiteId,
                websiteName:
                  typeof cfg.websiteName === 'string' ? cfg.websiteName.trim() || undefined : undefined,
              }
        const name = String(body.name || '').trim() || `${host.name} · 1Panel`
        const created: CertificateDeployTargetDTO = {
          id: nextId('ctgt'),
          managedCertificateId: certId,
          name,
          enabled: typeof body.enabled === 'boolean' ? body.enabled : true,
          targetType: 'one_panel_site',
          hostId: host.id,
          hostName: host.name,
          hostProbeStatus: host.probeStatus,
          config: nextConfig,
          lastDeployedFingerprint: '',
          needsSync: Boolean(cert.certFingerprint),
          status: 'idle',
          createdAt: nowIso(),
          updatedAt: nowIso(),
        }
        state.certificateDeployTargets[certId] = [...(state.certificateDeployTargets[certId] ?? []), created]
        syncDemoCertTargetSummaries()
        const refreshedCert = state.managedCertificates.find((c) => c.id === certId)!
        const refreshedTarget = (state.certificateDeployTargets[certId] ?? []).find((x) => x.id === created.id)!
        const auditLog = recordAudit({
          actor,
          hostId: host.id,
          targetType: 'certificate',
          targetLabel: `${cert.name} → ${refreshedTarget.name}`,
          action: 'certificate_target_create',
          result: 'success',
          detail: `演示模式已新增 1Panel 网站证书目标「${refreshedTarget.name}」（deployMode=${deployMode}）。`,
          viaConfirmation: Boolean(body.viaConfirmation),
        })
        return makeResponse(
          201,
          { ok: true, target: refreshedTarget, certificate: refreshedCert, auditLog, message: `已添加部署目标「${refreshedTarget.name}」` },
          rawUrl,
          accept,
        )
      }

      if (targetType === 'bt_panel_site') {
        const siteName = String(cfg.siteName || '').trim()
        if (!siteName || !/^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,254}$/.test(siteName)) {
          return makeResponse(400, { error: '宝塔站点名称无效' }, rawUrl, accept)
        }
        const siteType = cfg.siteType === 'docker' ? 'docker' : 'classic'
        const siteId = typeof cfg.siteId === 'number' && cfg.siteId > 0 ? cfg.siteId : undefined
        const projectType = typeof cfg.projectType === 'string' ? cfg.projectType.trim() || undefined : undefined
        const name = String(body.name || '').trim() || `${host.name} · 宝塔 ${siteName}`
        const created: CertificateDeployTargetDTO = {
          id: nextId('ctgt'),
          managedCertificateId: certId,
          name,
          enabled: typeof body.enabled === 'boolean' ? body.enabled : true,
          targetType: 'bt_panel_site',
          hostId: host.id,
          hostName: host.name,
          hostProbeStatus: host.probeStatus,
          config: {
            siteName,
            siteType,
            siteId,
            projectType: projectType || (siteType === 'docker' ? 'Docker' : undefined),
          },
          lastDeployedFingerprint: '',
          needsSync: Boolean(cert.certFingerprint),
          status: 'idle',
          createdAt: nowIso(),
          updatedAt: nowIso(),
        }
        state.certificateDeployTargets[certId] = [...(state.certificateDeployTargets[certId] ?? []), created]
        syncDemoCertTargetSummaries()
        const refreshedCert = state.managedCertificates.find((c) => c.id === certId)!
        const refreshedTarget = (state.certificateDeployTargets[certId] ?? []).find((x) => x.id === created.id)!
        const auditLog = recordAudit({
          actor,
          hostId: host.id,
          targetType: 'certificate',
          targetLabel: `${cert.name} → ${refreshedTarget.name}`,
          action: 'certificate_target_create',
          result: 'success',
          detail: `演示模式已新增宝塔站点部署目标「${refreshedTarget.name}」（siteName=${siteName}, siteType=${siteType}）。`,
          viaConfirmation: Boolean(body.viaConfirmation),
        })
        return makeResponse(
          201,
          { ok: true, target: refreshedTarget, certificate: refreshedCert, auditLog, message: `已添加部署目标「${refreshedTarget.name}」` },
          rawUrl,
          accept,
        )
      }

      const certPath = String(cfg.certPath || '').trim()
      const keyPath = String(cfg.keyPath || '').trim()
      const err1 = validateDemoHostFilePath(certPath)
      if (err1) return makeResponse(400, { error: `证书公钥链路径无效：${err1}` }, rawUrl, accept)
      const err2 = validateDemoHostFilePath(keyPath)
      if (err2) return makeResponse(400, { error: `证书私钥路径无效：${err2}` }, rawUrl, accept)
      if (certPath === keyPath) {
        return makeResponse(400, { error: '证书公钥链路径与私钥路径不能相同' }, rawUrl, accept)
      }
      const reloadAction = String(cfg.reloadAction || 'none') as CertHostReloadAction
      const customShellCommand = String(cfg.customShellCommand || '').trim()
      if ((reloadAction === 'systemd_reload' || reloadAction === 'systemd_restart') && String(cfg.systemdUnit || '').trim() === 'ohpd.service') {
        return makeResponse(400, { error: '禁止操作核心服务 ohpd.service' }, rawUrl, accept)
      }
      const name = String(body.name || '').trim() || `${host.name} · managed_host_file`
      if (reloadAction === 'custom_shell') {
        if (!customShellCommand) {
          return makeResponse(400, { error: '请填写自定义后置 Shell 命令文本' }, rawUrl, accept)
        }
        if (!body.viaConfirmation) {
          const msg = '保存包含自定义后置 Shell 命令的证书部署目标前需要完成二次确认，本次操作已取消。'
          const auditLog = recordAudit({
            actor,
            hostId: host.id,
            targetType: 'certificate',
            targetLabel: `${cert.name} → ${name}`,
            action: 'certificate_target_create',
            result: 'blocked',
            detail: `${msg}（customShellCommand=${customShellCommand}）`,
            viaConfirmation: false,
          })
          return makeResponse(400, { ok: false, auditLog, message: msg }, rawUrl, accept)
        }
      }

      const created: CertificateDeployTargetDTO = {
        id: nextId('ctgt'),
        managedCertificateId: certId,
        name,
        enabled: typeof body.enabled === 'boolean' ? body.enabled : true,
        targetType: 'managed_host_file',
        hostId: host.id,
        hostName: host.name,
        hostProbeStatus: host.probeStatus,
        config: {
          certPath,
          keyPath,
          reloadAction,
          systemdUnit: typeof cfg.systemdUnit === 'string' ? cfg.systemdUnit.trim() || undefined : undefined,
          dockerContainer: typeof cfg.dockerContainer === 'string' ? cfg.dockerContainer.trim() || undefined : undefined,
          customShellCommand: reloadAction === 'custom_shell' ? customShellCommand : undefined,
          rollbackOnFailure: cfg.rollbackOnFailure !== false,
          sourceNginxSiteName:
            typeof cfg.sourceNginxSiteName === 'string' ? cfg.sourceNginxSiteName.trim() || undefined : undefined,
        },
        lastDeployedFingerprint: '',
        needsSync: Boolean(cert.certFingerprint),
        status: 'idle',
        createdAt: nowIso(),
        updatedAt: nowIso(),
      }
      state.certificateDeployTargets[certId] = [...(state.certificateDeployTargets[certId] ?? []), created]
      syncDemoCertTargetSummaries()
      const refreshedCert = state.managedCertificates.find((c) => c.id === certId)!
      const refreshedTarget = (state.certificateDeployTargets[certId] ?? []).find((x) => x.id === created.id)!
      const auditLog = recordAudit({
        actor,
        hostId: host.id,
        targetType: 'certificate',
        targetLabel: `${cert.name} → ${refreshedTarget.name}`,
        action: 'certificate_target_create',
        result: 'success',
        detail:
          reloadAction === 'custom_shell'
            ? `演示模式已新增部署目标「${refreshedTarget.name}」，customShellCommand=${customShellCommand}`
            : `演示模式已新增部署目标「${refreshedTarget.name}」（${certPath}, ${reloadAction}）。`,
        viaConfirmation: Boolean(body.viaConfirmation),
      })
      return makeResponse(
        201,
        { ok: true, target: refreshedTarget, certificate: refreshedCert, auditLog, message: `已添加部署目标「${refreshedTarget.name}」` },
        rawUrl,
        accept,
      )
    }
  }

  const certRunsMatch = pathname.match(/^\/api\/v1\/certificates\/([^/]+)\/runs$/)
  if (certRunsMatch && method === 'GET') {
    if (!isPluginEnabled('certificates')) return certDisabledResponse()
    const id = decodeURIComponent(certRunsMatch[1]!)
    if (!state.managedCertificates.some((c) => c.id === id)) {
      return makeResponse(404, { error: '托管证书不存在' }, rawUrl, accept)
    }
    return makeResponse(200, { certificateId: id, runs: state.certificateRuns[id] ?? [] }, rawUrl, accept)
  }

  const certIssueMatch = pathname.match(/^\/api\/v1\/certificates\/([^/]+)\/issue$/)
  if (certIssueMatch && method === 'POST') {
    if (!isPluginEnabled('certificates')) return certDisabledResponse()
    const id = decodeURIComponent(certIssueMatch[1]!)
    const idx = state.managedCertificates.findIndex((c) => c.id === id)
    if (idx === -1) return makeResponse(404, { error: '托管证书不存在' }, rawUrl, accept)
    const prev = state.managedCertificates[idx]!
    const forceReissue = Boolean(body.forceReissue)
    if (forceReissue && !body.viaConfirmation) {
      const msg = '执行「强制重签托管证书」前需要完成二次确认，本次操作已取消。'
      const auditLog = recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        targetType: 'certificate',
        targetLabel: prev.name,
        action: 'certificate_force_reissue',
        result: 'blocked',
        detail: msg,
        viaConfirmation: false,
      })
      return makeResponse(400, { ok: false, auditLog, message: msg }, rawUrl, accept)
    }
    const action = prev.hasCertificate ? 'renew' : 'issue'
    const fp = `${id.slice(-8)}${Date.now().toString(16)}00112233445566778899aabbccddeeff`.slice(0, 64)
    const issuer =
      prev.acmeCaProvider === 'zerossl'
        ? 'ZeroSSL ECC Domain Secure Site CA'
        : prev.acmeCaProvider === 'google'
          ? 'GTS CA 1P5'
          : "Let's Encrypt E6"
    const updated: ManagedCertificateDTO = {
      ...prev,
      status: 'issued',
      hasCertificate: true,
      certSerial: Date.now().toString(16).toUpperCase(),
      certFingerprint: fp,
      certIssuer: issuer,
      certNotBefore: nowIso(),
      certNotAfter: nowIso(86400 * 90),
      daysLeft: 90,
      certSans: [...prev.domains],
      lastIssuedAt: nowIso(),
      lastError: undefined,
      consecutiveFailures: 0,
      nextRetryAt: undefined,
      updatedAt: nowIso(),
    }
    state.managedCertificates[idx] = updated
    syncDemoCertTargetSummaries()
    const latestCert = state.managedCertificates[idx]!
    const run: CertificateRunDTO = {
      id: nextId('crun'),
      certificateId: id,
      action,
      triggerSource: 'manual',
      actor: String(body.actor || DEMO_ACTOR),
      status: 'success',
      summary: `演示模式${forceReissue ? '强制重签' : '签发'}成功（${issuer}，90 天有效）`,
      output: [
        `[acme] directory ready (${prev.acmeCaProvider || 'letsencrypt'})`,
        ...prev.domains.map((d) => `[dns-01] created & verified TXT ${challengeFqdnFor(d)} -> cleaned up via defer`),
        `[x509] verified local ${prev.keyAlgorithm} keypair & SANs=${JSON.stringify(prev.domains)}`,
      ].join('\n'),
      certFingerprint: fp,
      startedAt: nowIso(-2),
      finishedAt: nowIso(),
    }
    state.certificateRuns[id] = [run, ...(state.certificateRuns[id] ?? [])]
    const auditLog = recordAudit({
      actor: String(body.actor || DEMO_ACTOR),
      targetType: 'certificate',
      targetLabel: updated.name,
      action: forceReissue ? 'certificate_force_reissue' : 'certificate_issue',
      result: 'success',
      detail: `演示模式已完成托管证书「${updated.name}」${forceReissue ? '强制重签' : '签发'}（指纹=${fp.slice(0, 16)}），未修改任何探针或入口只读观测。`,
      viaConfirmation: Boolean(body.viaConfirmation),
    })
      return makeResponse(
      200,
      { ok: true, certificate: latestCert, run, auditLog, message: `托管证书「${latestCert.name}」签发成功` },
      rawUrl,
      accept,
    )
  }

  const certDownloadMatch = pathname.match(/^\/api\/v1\/certificates\/([^/]+)\/download$/)
  if (certDownloadMatch && (method === 'GET' || method === 'POST')) {
    if (!isPluginEnabled('certificates')) return certDisabledResponse()
    const id = decodeURIComponent(certDownloadMatch[1]!)
    const cert = state.managedCertificates.find((c) => c.id === id)
    if (!cert) return makeResponse(404, { error: '托管证书不存在' }, rawUrl, accept)
    if (!cert.hasCertificate) {
      return makeResponse(409, { error: '该托管证书尚未签发，暂无可导出的 PEM 文件' }, rawUrl, accept)
    }
    const part = String(body.part || qs.get('part') || 'fullchain').toLowerCase()
    const actor = String(body.actor || qs.get('actor') || DEMO_ACTOR)
    const isSecretPart = part === 'privkey' || part === 'bundle'
    if (isSecretPart && method !== 'POST') {
      return makeResponse(405, { error: '导出私钥或打包 ZIP 必须使用 POST 请求并完成二次确认' }, rawUrl, accept)
    }
    const action =
      part === 'privkey'
        ? 'certificate_export_privkey'
        : part === 'bundle'
          ? 'certificate_export_bundle'
          : 'certificate_export_fullchain'
    if (isSecretPart && !Boolean(body.viaConfirmation)) {
      recordAudit({
        actor,
        targetType: 'certificate',
        targetLabel: cert.name,
        action,
        result: 'blocked',
        detail: `导出托管证书「${cert.name}」的敏感私钥文件（${part}）前需要完成二次确认，本次操作已取消。`,
        viaConfirmation: false,
      })
      return makeResponse(
        400,
        { error: '导出证书私钥或打包文件前需要完成二次确认，本次操作已取消。' },
        rawUrl,
        accept,
      )
    }
    const slug = (cert.domains[0] || cert.name).replace(/^\*\./, 'wildcard-').replace(/[^a-z0-9.-]/gi, '-')
    const demoCertPem = [
      '-----BEGIN CERTIFICATE-----',
      `T0hQLURFTU8tU1lOVEhFVElDLUNFUlQgRk9SIDogJHtDRVJUfQ==`,
      `# Demo synthetic certificate placeholder for ${cert.domains.join(', ')} (NOT a real TLS cert)`,
      '-----END CERTIFICATE-----',
    ].join('\n')
    const demoKeyPem = [
      '-----BEGIN PRIVATE KEY-----',
      'T0hQLURFTU8tU1lOVEhFVElDLVBMQUNFSE9MREVSIEtFWSBPTkxZ',
      `# Demo synthetic placeholder for ${cert.name} (NOT a real private key)`,
      '-----END PRIVATE KEY-----',
    ].join('\n')
    recordAudit({
      actor,
      targetType: 'certificate',
      targetLabel: cert.name,
      action,
      result: 'success',
      detail: `演示模式导出了托管证书「${cert.name}」(${part})，已附带 Cache-Control: no-store 语义并写入审计。`,
      viaConfirmation: isSecretPart,
    })
    if (part === 'privkey') {
      return makeResponse(
        200,
        {
          filename: `${slug}-privkey.pem`,
          contentType: 'application/x-pem-file; charset=utf-8',
          content: demoKeyPem,
        },
        rawUrl,
        accept,
      )
    }
    if (part === 'bundle') {
      return makeResponse(
        200,
        {
          filename: `${slug}-bundle-demo.pem`,
          contentType: 'application/x-pem-file; charset=utf-8',
          content: `${demoCertPem}\n\n${demoKeyPem}\n`,
        },
        rawUrl,
        accept,
      )
    }
    return makeResponse(
      200,
      {
        filename: `${slug}-fullchain.pem`,
        contentType: 'application/x-pem-file; charset=utf-8',
        content: demoCertPem,
      },
      rawUrl,
      accept,
    )
  }

  const certItemMatch = pathname.match(/^\/api\/v1\/certificates\/([^/]+)$/)
  if (certItemMatch) {
    if (!isPluginEnabled('certificates')) return certDisabledResponse()
    const id = decodeURIComponent(certItemMatch[1]!)
    const idx = state.managedCertificates.findIndex((c) => c.id === id)
    if (idx === -1) return makeResponse(404, { error: '托管证书不存在' }, rawUrl, accept)

    if (method === 'GET') {
      syncDemoCertTargetSummaries()
      return makeResponse(
        200,
        {
          certificate: state.managedCertificates[idx]!,
          targets: state.certificateDeployTargets[id] ?? [],
          runs: state.certificateRuns[id] ?? [],
        },
        rawUrl,
        accept,
      )
    }

    if (method === 'PUT') {
      const prev = state.managedCertificates[idx]!
      const rawDomains = Array.isArray(body.domains)
        ? (body.domains as unknown[]).map((d) => String(d || '').trim().toLowerCase().replace(/\.+$/, '')).filter(Boolean)
        : prev.domains
      const domains = Array.from(new Set(rawDomains))
      const acmeAcct = state.acmeAccounts.find((a) => a.id === String(body.acmeAccountId || prev.acmeAccountId))
      const valMode: CertValidationMode =
        body.validationMode === 'cname_delegation'
          ? 'cname_delegation'
          : body.validationMode === 'direct'
            ? 'direct'
            : prev.validationMode
      const defDnsId =
        typeof body.defaultDnsAccountId === 'string'
          ? body.defaultDnsAccountId.trim()
          : (prev.defaultDnsAccountId ?? '')
      const defDns = state.dnsAccounts.find((d) => d.id === defDnsId)
      const rules = Array.isArray(body.validationRules)
        ? (body.validationRules as CertificateDomainValidationRule[]).map((r) => {
            const dAcc = state.dnsAccounts.find((d) => d.id === r.dnsAccountId)
            return {
              ...r,
              dnsAccountName: dAcc?.name,
              dnsProvider: dAcc?.provider,
              challengeRecordName: challengeFqdnFor(r.domain),
            }
          })
        : prev.validationRules
      const updated: ManagedCertificateDTO = {
        ...prev,
        name: typeof body.name === 'string' && body.name.trim() ? body.name.trim() : prev.name,
        acmeAccountId: acmeAcct?.id ?? prev.acmeAccountId,
        acmeAccountName: acmeAcct?.name ?? prev.acmeAccountName,
        acmeCaProvider: acmeAcct?.caProvider ?? prev.acmeCaProvider,
        domains,
        keyAlgorithm:
          body.keyAlgorithm === 'ec256' || body.keyAlgorithm === 'rsa2048' || body.keyAlgorithm === 'rsa4096'
            ? body.keyAlgorithm
            : prev.keyAlgorithm,
        validationMode: valMode,
        defaultDnsAccountId: defDns?.id,
        defaultDnsAccountName: defDns?.name,
        defaultDnsProvider: defDns?.provider,
        delegationTargetFqdn:
          valMode === 'cname_delegation' && typeof body.delegationTargetFqdn === 'string'
            ? body.delegationTargetFqdn.trim() || undefined
            : undefined,
        validationRules: rules,
        autoRenew: typeof body.autoRenew === 'boolean' ? body.autoRenew : prev.autoRenew,
        renewBeforeDays:
          typeof body.renewBeforeDays === 'number' ? body.renewBeforeDays : prev.renewBeforeDays,
        updatedAt: nowIso(),
      }
      state.managedCertificates[idx] = updated
      syncDemoCertRefs()
      const auditLog = recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        targetType: 'certificate',
        targetLabel: updated.name,
        action: 'certificate_update',
        result: 'success',
        detail: `演示模式已更新托管证书「${updated.name}」。`,
        viaConfirmation: false,
      })
      return makeResponse(
        200,
        { ok: true, certificate: updated, auditLog, message: `已更新托管证书「${updated.name}」` },
        rawUrl,
        accept,
      )
    }

    if (method === 'DELETE') {
      const removed = state.managedCertificates[idx]!
      if (!body.viaConfirmation) {
        const msg = '执行「删除托管证书」前需要完成二次确认，本次操作已取消。'
        const auditLog = recordAudit({
          actor: String(body.actor || DEMO_ACTOR),
          targetType: 'certificate',
          targetLabel: removed.name,
          action: 'certificate_delete',
          result: 'blocked',
          detail: msg,
          viaConfirmation: false,
        })
        return makeResponse(400, { ok: false, auditLog, message: msg }, rawUrl, accept)
      }
      state.managedCertificates = state.managedCertificates.filter((c) => c.id !== id)
      delete state.certificateDeployTargets[id]
      delete state.certificateRuns[id]
      syncDemoCertRefs()
      const auditLog = recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        targetType: 'certificate',
        targetLabel: removed.name,
        action: 'certificate_delete',
        result: 'success',
        detail: `演示模式已删除托管证书「${removed.name}」（仅删除控制面记录，未删除任何目标主机文件）。`,
        viaConfirmation: true,
      })
      return makeResponse(
        200,
        { ok: true, certificate: removed, auditLog, message: `已删除托管证书「${removed.name}」` },
        rawUrl,
        accept,
      )
    }
  }

  if (pathname === '/api/v1/domains/sync' && method === 'POST') {
    if (!isPluginEnabled('domains')) {
      return makeResponse(
        403,
        { ok: false, error: 'plugin_disabled', pluginId: 'domains', message: '插件「域名资产」当前已停用。' },
        rawUrl,
        accept,
      )
    }
    const now = nowIso()
    for (const d of state.domains) d.lastSyncedAt = now
    const totalRecs = Object.values(state.dnsRecordsByDomain).reduce((s, r) => s + r.length, 0)
    const providersSynced = Array.from(
      new Set(state.dnsAccounts.filter((a) => a.enabled).map((a) => a.provider)),
    )
    const auditLog = recordAudit({
      actor: String(body.actor || DEMO_ACTOR),
      targetType: 'domain',
      targetLabel: '全部注册域',
      action: 'dns_sync',
      result: 'success',
      detail: `演示模式已同步 ${state.domains.length} 个注册域、${totalRecs} 条 DNS 记录。`,
      viaConfirmation: false,
    })
    return makeResponse(
      200,
      {
        ok: true,
        providersSynced,
        accountsSynced: state.dnsAccounts.filter((a) => a.enabled).length,
        domainsSynced: state.domains.length,
        recordsSynced: totalRecs,
        endpointsUpdated: state.endpoints.length,
        warnings: [],
        auditLog,
      },
      rawUrl,
      accept,
    )
  }

  const normalizeDemoDnsLine = (
    provider: DNSProviderKind | '' | undefined,
    rawLine: unknown,
    fallback?: string,
  ): string | undefined => {
    const trimmed = typeof rawLine === 'string' ? rawLine.trim() : ''
    const isDnspodFamily = provider === 'tencentcloud' || provider === 'dnspod'
    if (trimmed) {
      return isDnspodFamily && trimmed.toLowerCase() === 'default' ? '默认' : trimmed
    }
    if (fallback !== undefined) return fallback
    if (isDnspodFamily) return '默认'
    if (provider === 'aliyun') return 'default'
    return undefined
  }

  const domainRecordsMatch = pathname.match(/^\/api\/v1\/domains\/([^/]+)\/records$/)
  if (domainRecordsMatch) {
    const domId = decodeURIComponent(domainRecordsMatch[1]!)
    const dom = state.domains.find((d) => d.id === domId)
    if (!dom) return makeResponse(404, { error: '注册域不存在' }, rawUrl, accept)
    if (method === 'GET') {
      return makeResponse(
        200,
        {
          domainId: dom.id,
          domain: dom.domain,
          provider: dom.provider || 'cloudflare',
          providerZoneId: dom.providerZoneId || '',
          lastSyncedAt: dom.lastSyncedAt,
          records: state.dnsRecordsByDomain[domId] ?? [],
          warnings: [],
        },
        rawUrl,
        accept,
      )
    }
    if (method === 'POST') {
      const rr = String(body.rr || '@').trim()
      const fqdn = rr === '@' ? dom.domain : `${rr}.${dom.domain}`
      const rec: DNSRecord = {
        id: nextId('rec'),
        registeredDomainId: dom.id,
        provider: dom.provider || 'cloudflare',
        providerRecordId: nextId('prov-rec'),
        fqdn,
        rr,
        type: String(body.type || 'A'),
        content: String(body.content || '203.0.113.10'),
        ttl: Number(body.ttl || (dom.provider === 'cloudflare' ? 1 : 600)),
        proxied: dom.provider === 'cloudflare' ? Boolean(body.proxied) : undefined,
        priority: typeof body.priority === 'number' ? body.priority : null,
        line: normalizeDemoDnsLine(dom.provider, body.line),
        status: 'active',
        remark: typeof body.remark === 'string' ? body.remark : undefined,
        syncedAt: nowIso(),
      }
      state.dnsRecordsByDomain[domId] = [...(state.dnsRecordsByDomain[domId] ?? []), rec]
      dom.recordCount = state.dnsRecordsByDomain[domId]!.length
      const auditLog = recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        targetType: 'domain',
        targetLabel: `${rec.fqdn} (${rec.type})`,
        action: 'dns_record_create',
        result: 'success',
        detail: `演示模式已新增 DNS 记录 ${rec.fqdn} ${rec.type} -> ${rec.content}。`,
        viaConfirmation: Boolean(body.viaConfirmation),
      })
      return makeResponse(201, { ok: true, record: rec, auditLog, message: '已新增 DNS 解析记录（演示内存态）。' }, rawUrl, accept)
    }
  }

  const domainRecordItemMatch = pathname.match(/^\/api\/v1\/domains\/([^/]+)\/records\/([^/]+)$/)
  if (domainRecordItemMatch) {
    const domId = decodeURIComponent(domainRecordItemMatch[1]!)
    const recId = decodeURIComponent(domainRecordItemMatch[2]!)
    const dom = state.domains.find((d) => d.id === domId)
    const list = state.dnsRecordsByDomain[domId] ?? []
    const idx = list.findIndex((r) => r.id === recId || r.providerRecordId === recId)
    if (!dom || idx === -1) return makeResponse(404, { error: 'DNS 记录不存在' }, rawUrl, accept)
    if (method === 'PUT') {
      const prev = list[idx]!
      const rr = typeof body.rr === 'string' && body.rr.trim() ? body.rr.trim() : prev.rr
      const updated: DNSRecord = {
        ...prev,
        rr,
        fqdn: rr === '@' ? dom.domain : `${rr}.${dom.domain}`,
        type: typeof body.type === 'string' ? body.type : prev.type,
        content: typeof body.content === 'string' ? body.content : prev.content,
        ttl: typeof body.ttl === 'number' ? body.ttl : prev.ttl,
        proxied: typeof body.proxied === 'boolean' ? body.proxied : prev.proxied,
        line: normalizeDemoDnsLine(dom.provider, body.line, prev.line),
        remark: typeof body.remark === 'string' ? body.remark : prev.remark,
        syncedAt: nowIso(),
      }
      list[idx] = updated
      const auditLog = recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        targetType: 'domain',
        targetLabel: `${updated.fqdn} (${updated.type})`,
        action: 'dns_record_update',
        result: 'success',
        detail: `演示模式已更新 DNS 记录 ${updated.fqdn} -> ${updated.content}。`,
        viaConfirmation: Boolean(body.viaConfirmation),
      })
      return makeResponse(200, { ok: true, record: updated, auditLog, message: '已更新 DNS 解析记录。' }, rawUrl, accept)
    }
    if (method === 'DELETE') {
      const removed = list[idx]!
      state.dnsRecordsByDomain[domId] = list.filter((_, i) => i !== idx)
      dom.recordCount = state.dnsRecordsByDomain[domId]!.length
      const auditLog = recordAudit({
        actor: String(body.actor || DEMO_ACTOR),
        targetType: 'domain',
        targetLabel: `${removed.fqdn} (${removed.type})`,
        action: 'dns_record_delete',
        result: 'success',
        detail: `演示模式已删除 DNS 记录 ${removed.fqdn} (${removed.type})。`,
        viaConfirmation: Boolean(body.viaConfirmation),
      })
      return makeResponse(200, { ok: true, auditLog, message: '已删除 DNS 解析记录。' }, rawUrl, accept)
    }
  }

  const endpointProbeMatch = pathname.match(/^\/api\/v1\/domains\/endpoints\/([^/]+)\/probe$/)
  if (endpointProbeMatch && method === 'POST') {
    const epId = decodeURIComponent(endpointProbeMatch[1]!)
    const ep = state.endpoints.find((e) => e.id === epId)
    if (!ep) return makeResponse(404, { error: '入口不存在' }, rawUrl, accept)
    ep.observedAt = nowIso()
    ep.httpLatencyMs = Math.max(22, Math.round(35 + Math.random() * 25))
    return makeResponse(
      200,
      { ok: true, endpoint: ep, message: `演示探活完成：HTTP ${ep.httpStatus ?? 200} (${ep.httpLatencyMs}ms)` },
      rawUrl,
      accept,
    )
  }

  // 6. Claude Control Plane REST Endpoints
  if (pathname === '/api/v1/claude/config') {
    if (method === 'GET') {
      return makeResponse(200, state.claudeConfig, rawUrl, accept)
    }
    if (method === 'PUT') {
      const req = body as UpdateClaudeConfigRequest
      const prev = state.claudeConfig
      const nextMode: ClaudeRuntimeMode =
        req.runtimeMode === 'direct-api' || req.runtimeMode === 'claude-code'
          ? req.runtimeMode
          : prev.runtimeMode
      const nextApiFormat: ClaudeAPIFormat =
        req.apiFormat === 'openai' || req.apiFormat === 'anthropic'
          ? req.apiFormat
          : prev.apiFormat
      state.claudeConfig = {
        ...prev,
        runtimeMode: nextMode,
        apiFormat: nextApiFormat,
        baseUrl: typeof req.baseUrl === 'string' && req.baseUrl.trim() ? req.baseUrl.trim() : prev.baseUrl,
        authHeaderMode:
          req.authHeaderMode === 'bearer' || req.authHeaderMode === 'x-api-key'
            ? req.authHeaderMode
            : prev.authHeaderMode,
        defaultModel:
          typeof req.defaultModel === 'string'
            ? req.defaultModel.trim()
            : prev.defaultModel,
        customModels: Array.isArray(req.customModels) ? req.customModels : prev.customModels,
        thinkingEffort: req.thinkingEffort ?? prev.thinkingEffort,
        showThinking: typeof req.showThinking === 'boolean' ? req.showThinking : prev.showThinking,
        maxTokens: typeof req.maxTokens === 'number' ? req.maxTokens : prev.maxTokens,
        maxToolSteps: typeof req.maxToolSteps === 'number' ? req.maxToolSteps : prev.maxToolSteps,
        timeoutSec: typeof req.timeoutSec === 'number' ? req.timeoutSec : prev.timeoutSec,
        customSystemPrompt:
          typeof req.customSystemPrompt === 'string'
            ? req.customSystemPrompt
            : prev.customSystemPrompt,
        globalWriteKillSwitch:
          typeof req.globalWriteKillSwitch === 'boolean'
            ? req.globalWriteKillSwitch
            : prev.globalWriteKillSwitch,
        hasApiKey: req.clearApiKey ? false : req.apiKey ? true : prev.hasApiKey,
        configured: req.clearApiKey ? false : req.apiKey ? true : prev.configured,
        apiKeyMasked: req.clearApiKey
          ? ''
          : req.apiKey
            ? `${req.apiKey.slice(0, 6)}...demo`
            : prev.apiKeyMasked,
        updatedAt: nowIso(),
      }
      recordAudit({
        actor: DEMO_ACTOR,
        targetType: 'claude',
        targetLabel: 'Claude AI 配置',
        action: 'claude_config_update',
        result: 'success',
        detail: `演示模式已更新 Claude 配置（引擎=${state.claudeConfig.runtimeMode}，协议=${state.claudeConfig.apiFormat}，急停=${state.claudeConfig.globalWriteKillSwitch ? '开' : '关'}）。`,
        viaConfirmation: false,
      })
      return makeResponse(200, state.claudeConfig, rawUrl, accept)
    }
  }

  if (pathname === '/api/v1/claude/config/test' && method === 'POST') {
    const fmt: ClaudeAPIFormat =
      body.apiFormat === 'openai' || (body.apiFormat !== 'anthropic' && state.claudeConfig.apiFormat === 'openai')
        ? 'openai'
        : 'anthropic'
    const fallbackModel =
      fmt === 'openai' ? 'gpt-5' : state.claudeConfig.customModels[0] || 'claude-sonnet-4-6'
    return makeResponse(
      200,
      {
        ok: true,
        latencyMs: fmt === 'openai' ? 162 : 184,
        model: String(body.model || state.claudeConfig.defaultModel || fallbackModel),
        message:
          fmt === 'openai'
            ? '演示模式连通测试通过（OpenAI 兼容 /v1/chat/completions 协议）。'
            : '演示模式连通测试通过（Anthropic /v1/messages 协议）。',
      },
      rawUrl,
      accept,
    )
  }

  if (pathname === '/api/v1/claude/config/models' && method === 'POST') {
    const fmt: ClaudeAPIFormat =
      body.apiFormat === 'openai' || (body.apiFormat !== 'anthropic' && state.claudeConfig.apiFormat === 'openai')
        ? 'openai'
        : 'anthropic'
    const models =
      fmt === 'openai'
        ? [
            { id: 'gpt-5', displayName: 'GPT-5 (Demo)', ownedBy: 'openai-compat' },
            { id: 'deepseek-reasoner', displayName: 'DeepSeek Reasoner (Demo)', ownedBy: 'deepseek' },
            { id: 'qwen3-coder-plus', displayName: 'Qwen3 Coder Plus (Demo)', ownedBy: 'qwen' },
            { id: 'gemini-2.5-pro', displayName: 'Gemini 2.5 Pro (Demo)', ownedBy: 'google' },
          ]
        : [
            { id: 'claude-sonnet-4-6', displayName: 'Claude Sonnet 4.6', ownedBy: 'anthropic-relay' },
            { id: 'claude-opus-4-6', displayName: 'Claude Opus 4.6', ownedBy: 'anthropic-relay' },
            { id: 'claude-haiku-4-5', displayName: 'Claude Haiku 4.5', ownedBy: 'anthropic-relay' },
          ]
    return makeResponse(
      200,
      {
        ok: true,
        models,
        message: `演示模式已拉取 ${models.length} 个 ${fmt === 'openai' ? 'OpenAI 兼容' : 'Anthropic'} 模型。`,
      },
      rawUrl,
      accept,
    )
  }

  if (pathname === '/api/v1/claude/policies' && method === 'GET') {
    return makeResponse(200, { items: Object.values(state.claudePolicies) }, rawUrl, accept)
  }

  // Visual AI Permissions Matrix & Dynamic SSH Command/Directory Allowlist
  if (pathname === '/api/v1/claude/permissions' && method === 'GET') {
    return makeResponse(200, buildDemoPermissionsOverview(state), rawUrl, accept)
  }

  if (pathname === '/api/v1/claude/permissions/tools' && method === 'PUT') {
    const req = body as unknown as UpdateClaudeToolPoliciesRequest
    const updates = Array.isArray(req?.updates) ? req.updates : []
    const validTools = new Map<string, ReadonlyArray<ClaudeToolPolicyMode>>()
    for (const d of DEMO_CLAUDE_TOOL_DOMAINS) {
      for (const t of d.tools) validTools.set(t.name, t.allowedModes)
    }
    for (const u of updates) {
      const allowed = validTools.get(u.toolName)
      if (!allowed) {
        return makeResponse(400, { error: `未知能力项：${u.toolName}` }, rawUrl, accept)
      }
      if (!allowed.includes(u.mode)) {
        return makeResponse(400, { error: `能力 ${u.toolName} 不支持模式 ${u.mode}` }, rawUrl, accept)
      }
      state.claudeToolPolicyOverrides[u.toolName] = u.mode
    }
    recordAudit({
      actor: DEMO_ACTOR,
      targetType: 'claude',
      targetLabel: 'AI 权限矩阵',
      action: 'claude_tool_policy_update',
      result: 'success',
      detail: `演示模式已更新 ${updates.length} 项 AI 能力权限。`,
      viaConfirmation: false,
    })
    return makeResponse(200, buildDemoPermissionsOverview(state), rawUrl, accept)
  }

  if (pathname === '/api/v1/claude/permissions/tools/reset' && method === 'POST') {
    state.claudeToolPolicyOverrides = {}
    recordAudit({
      actor: DEMO_ACTOR,
      targetType: 'claude',
      targetLabel: 'AI 权限矩阵',
      action: 'claude_tool_policy_reset',
      result: 'success',
      detail: '演示模式已恢复全部 AI 能力权限为默认值。',
      viaConfirmation: false,
    })
    return makeResponse(200, buildDemoPermissionsOverview(state), rawUrl, accept)
  }

  if (pathname === '/api/v1/claude/permissions/rules/reset' && method === 'POST') {
    state.claudeCommandRules = []
    recordAudit({
      actor: DEMO_ACTOR,
      targetType: 'claude',
      targetLabel: 'AI 命令白名单',
      action: 'claude_command_rule_reset',
      result: 'success',
      detail: '演示模式已清空自定义命令与目录规则，恢复默认白名单。',
      viaConfirmation: false,
    })
    return makeResponse(200, buildDemoPermissionsOverview(state), rawUrl, accept)
  }

  if (pathname === '/api/v1/claude/permissions/rules/test' && method === 'POST') {
    const cmd = typeof body.command === 'string' ? body.command : ''
    return makeResponse(200, evaluateDemoCommandRule(state, cmd), rawUrl, accept)
  }

  if (pathname === '/api/v1/claude/permissions/rules' && method === 'POST') {
    const req = body as unknown as CreateClaudeCommandRuleRequest
    const ruleType = req?.ruleType as ClaudeCommandRuleType
    const pattern = typeof req?.pattern === 'string' ? req.pattern.trim() : ''
    if (!pattern) {
      return makeResponse(400, { error: '规则内容不能为空' }, rawUrl, accept)
    }

    if (ruleType === 'custom_allow_cmd') {
      if (DEMO_SHELL_META_RE.test(pattern)) {
        return makeResponse(
          400,
          { error: '安全限制：命令白名单禁止包含 ; && || > < ` $( 或换行符' },
          rawUrl,
          accept,
        )
      }
      const action: ClaudeCommandRuleAction =
        req.action === 'require_confirm' ? 'require_confirm' : 'allow_auto'
      const firstBin = pattern.split(/\s+/)[0] ?? ''
      if (action === 'allow_auto' && DEMO_REDLINE_DANGEROUS_COMMANDS.includes(firstBin)) {
        return makeResponse(
          400,
          { error: `L0 安全红线：高危命令「${firstBin}」禁止设为免审批自动放行` },
          rawUrl,
          accept,
        )
      }
    } else if (ruleType === 'readonly_root') {
      if (!pattern.startsWith('/') || pattern === '/') {
        return makeResponse(
          400,
          { error: '可读目录必须是具体的绝对路径（禁止填写根目录 /）' },
          rawUrl,
          accept,
        )
      }
      if (isDemoSecretPath(pattern)) {
        return makeResponse(
          400,
          { error: `L0 安全红线：禁止将敏感路径「${pattern}」加入可读目录白名单` },
          rawUrl,
          accept,
        )
      }
    }

    const ts = nowIso()
    const existing = state.claudeCommandRules.find(
      (r) => r.ruleType === ruleType && r.pattern === pattern,
    )
    const defaultAction: ClaudeCommandRuleAction =
      ruleType === 'custom_deny' ? 'deny' : req.action ?? 'allow_auto'
    if (existing) {
      existing.action = req.action ?? existing.action
      existing.enabled = typeof req.enabled === 'boolean' ? req.enabled : true
      if (typeof req.note === 'string') existing.note = req.note.trim()
      existing.updatedAt = ts
    } else {
      state.claudeCommandRules.push({
        id: nextId('rule'),
        ruleType,
        pattern,
        action: defaultAction,
        enabled: typeof req.enabled === 'boolean' ? req.enabled : true,
        note: typeof req.note === 'string' ? req.note.trim() : '',
        createdAt: ts,
        updatedAt: ts,
      })
    }
    return makeResponse(200, buildDemoPermissionsOverview(state), rawUrl, accept)
  }

  const ruleIdMatch = pathname.match(/^\/api\/v1\/claude\/permissions\/rules\/([^/]+)$/)
  if (ruleIdMatch) {
    const ruleId = decodeURIComponent(ruleIdMatch[1]!)
    const idx = state.claudeCommandRules.findIndex((r) => r.id === ruleId)
    if (idx < 0) {
      return makeResponse(404, { error: '规则不存在' }, rawUrl, accept)
    }
    if (method === 'PATCH') {
      const req = body as unknown as UpdateClaudeCommandRuleRequest
      const target = state.claudeCommandRules[idx]!
      if (
        target.ruleType === 'custom_allow_cmd' &&
        req.action === 'allow_auto' &&
        DEMO_REDLINE_DANGEROUS_COMMANDS.includes(target.pattern.split(/\s+/)[0] ?? '')
      ) {
        return makeResponse(
          400,
          { error: `L0 安全红线：高危命令「${target.pattern}」禁止设为免审批自动放行` },
          rawUrl,
          accept,
        )
      }
      if (typeof req.enabled === 'boolean') {
        target.enabled = req.enabled
        if (
          !req.action &&
          (target.ruleType === 'builtin_cmd_override' || target.ruleType === 'readonly_root')
        ) {
          target.action = req.enabled ? 'allow_auto' : 'deny'
        }
      }
      if (req.action) target.action = req.action
      if (typeof req.note === 'string') target.note = req.note.trim()
      target.updatedAt = nowIso()
      return makeResponse(200, buildDemoPermissionsOverview(state), rawUrl, accept)
    }
    if (method === 'DELETE') {
      state.claudeCommandRules.splice(idx, 1)
      return makeResponse(200, buildDemoPermissionsOverview(state), rawUrl, accept)
    }
  }

  const hostPolicyMatch = pathname.match(/^\/api\/v1\/claude\/hosts\/([^/]+)\/policy$/)
  if (hostPolicyMatch) {
    const hostId = decodeURIComponent(hostPolicyMatch[1]!)
    const policy = state.claudePolicies[hostId]
    if (!policy) return makeResponse(404, { error: '主机策略不存在' }, rawUrl, accept)
    if (method === 'GET') {
      return makeResponse(200, policy, rawUrl, accept)
    }
    if (method === 'PUT') {
      const req = body as unknown as UpdateClaudeHostPolicyRequest
      const validTiers: ClaudePermissionTier[] = ['disabled', 'read_only', 'confirm_write', 'full_access']
      if (!validTiers.includes(req.permissionTier)) {
        return makeResponse(400, { error: '无效的 permissionTier' }, rawUrl, accept)
      }
      policy.permissionTier = req.permissionTier
      policy.hostNote = typeof req.hostNote === 'string' ? req.hostNote : policy.hostNote
      if (req.permissionTier === 'full_access') {
        policy.debugShellEnabled = true
        policy.debugShellActive = true
        policy.debugShellExpiresAt = undefined
        policy.debugShellRemainingSec = 0
      } else if (req.permissionTier === 'disabled') {
        policy.debugShellEnabled = false
        policy.debugShellActive = false
        policy.debugShellExpiresAt = undefined
        policy.debugShellRemainingSec = 0
      }
      policy.updatedAt = nowIso()
      recordAudit({
        actor: DEMO_ACTOR,
        hostId,
        targetType: 'claude',
        targetLabel: policy.hostName,
        action: 'claude_policy_update',
        result: 'success',
        detail: `演示模式已将主机 ${policy.hostName} AI 授权级别调整为 ${policy.permissionTier}。`,
        viaConfirmation: false,
      })
      return makeResponse(200, policy, rawUrl, accept)
    }
  }

  const hostDebugShellMatch = pathname.match(/^\/api\/v1\/claude\/hosts\/([^/]+)\/debug-shell$/)
  if (hostDebugShellMatch && method === 'POST') {
    const hostId = decodeURIComponent(hostDebugShellMatch[1]!)
    const policy = state.claudePolicies[hostId]
    if (!policy) return makeResponse(404, { error: '主机策略不存在' }, rawUrl, accept)
    const enabled = Boolean(body.enabled)
    const ttlMinutes = Number(body.ttlMinutes || 30)
    policy.debugShellEnabled = enabled
    policy.debugShellActive = enabled
    if (enabled) {
      policy.debugShellExpiresAt = nowIso(ttlMinutes * 60)
      policy.debugShellRemainingSec = ttlMinutes * 60
    } else {
      policy.debugShellExpiresAt = undefined
      policy.debugShellRemainingSec = 0
    }
    policy.updatedAt = nowIso()
    return makeResponse(200, policy, rawUrl, accept)
  }

  if (pathname === '/api/v1/claude/sessions') {
    if (method === 'GET') {
      const items = Object.values(state.claudeSessions)
        .map(toSessionSummary)
        .sort((a, b) => b.updatedAt.localeCompare(a.updatedAt))
      return makeResponse(200, { items }, rawUrl, accept)
    }
    if (method === 'POST') {
      const req = body as unknown as CreateClaudeSessionRequest
      const id = nextId('sess')
      const ts = nowIso()
      const created: ClaudeSessionDetailDTO = {
        id,
        title: req.title?.trim() || `${req.scopeLabel || '运维排查'} · 新会话`,
        scopeType: req.scopeType || 'global',
        scopeTargetId: req.scopeTargetId,
        scopeLabel: req.scopeLabel || '全局运维视角',
        scopeSublabel: req.scopeSublabel || '',
        scopeRoutePath: req.scopeRoutePath || '/',
        model: req.model || state.claudeConfig.defaultModel,
        thinkingEffort: req.thinkingEffort || state.claudeConfig.thinkingEffort,
        cliSessionId: undefined,
        lastContextTokens: 0,
        messageCount: 0,
        toolCallCount: 0,
        totalInputTokens: 0,
        totalOutputTokens: 0,
        createdAt: ts,
        updatedAt: ts,
        messages: [],
        pendingApprovals: [],
      }
      state.claudeSessions[id] = created
      return makeResponse(201, created, rawUrl, accept)
    }
  }

  if (pathname === '/api/v1/claude/sessions/cleanup' && method === 'POST') {
    const req = body as unknown as CleanupClaudeSessionsRequest
    const allIds = Object.keys(state.claudeSessions)
    let toDelete: string[] = []
    if (req.mode === 'all') {
      toDelete = allIds
    } else if (req.mode === 'ids' && Array.isArray(req.sessionIds)) {
      toDelete = req.sessionIds.filter((id) => id in state.claudeSessions)
    } else if (req.mode === 'host' && req.hostId) {
      toDelete = allIds.filter((id) => state.claudeSessions[id]?.scopeTargetId === req.hostId)
    } else if (req.mode === 'older_than_days') {
      const cutoff = Date.now() - (req.olderThanDays ?? 7) * 86400 * 1000
      toDelete = allIds.filter((id) => Date.parse(state.claudeSessions[id]!.updatedAt) < cutoff)
    }
    for (const id of toDelete) delete state.claudeSessions[id]
    return makeResponse(200, { ok: true, deletedCount: toDelete.length }, rawUrl, accept)
  }

  const sessItemMatch = pathname.match(/^\/api\/v1\/claude\/sessions\/([^/]+)$/)
  if (sessItemMatch) {
    const sid = decodeURIComponent(sessItemMatch[1]!)
    const sess = state.claudeSessions[sid]
    if (!sess) return makeResponse(404, { error: '会话不存在' }, rawUrl, accept)
    if (method === 'GET') {
      return makeResponse(200, sess, rawUrl, accept)
    }
    if (method === 'PATCH') {
      const req = body as UpdateClaudeSessionRequest
      if (typeof req.title === 'string' && req.title.trim()) sess.title = req.title.trim()
      if (typeof req.model === 'string' && req.model.trim()) sess.model = req.model.trim()
      if (req.thinkingEffort) sess.thinkingEffort = req.thinkingEffort
      sess.updatedAt = nowIso()
      return makeResponse(200, toSessionSummary(sess), rawUrl, accept)
    }
    if (method === 'DELETE') {
      delete state.claudeSessions[sid]
      return makeResponse(200, { ok: true }, rawUrl, accept)
    }
  }

  const sessCancelMatch = pathname.match(/^\/api\/v1\/claude\/sessions\/([^/]+)\/cancel$/)
  if (sessCancelMatch && method === 'POST') {
    const sid = decodeURIComponent(sessCancelMatch[1]!)
    activeRunCancelers.get(sid)?.()
    return makeResponse(200, { ok: true }, rawUrl, accept)
  }

  const sessCompactMatch = pathname.match(/^\/api\/v1\/claude\/sessions\/([^/]+)\/compact$/)
  if (sessCompactMatch && method === 'POST') {
    const sid = decodeURIComponent(sessCompactMatch[1]!)
    const sess = state.claudeSessions[sid]
    if (!sess) return makeResponse(404, { error: '会话不存在' }, rawUrl, accept)
    await new Promise((r) => setTimeout(r, 420))
    const preTokens = Math.max(3200, sess.lastContextTokens || 12740)
    const postTokens = Math.max(1400, Math.round(preTokens * 0.23))
    const droppedTokens = Math.max(0, preTokens - postTokens)
    sess.lastContextTokens = postTokens
    sess.updatedAt = nowIso()
    const resp: CompactClaudeSessionResponse = {
      ok: true,
      preTokens,
      postTokens,
      droppedTokens,
      durationMs: 420,
      message: `演示模式已完成上下文压缩（${preTokens} → ${postTokens} tokens）。`,
    }
    return makeResponse(200, resp, rawUrl, accept)
  }

  const approvalMatch = pathname.match(/^\/api\/v1\/claude\/approvals\/([^/]+)\/decision$/)
  if (approvalMatch && method === 'POST') {
    const apprId = decodeURIComponent(approvalMatch[1]!)
    const decision = body.decision === 'approve' ? 'approve' : 'reject'
    const waiter = activeApprovalWaiters.get(apprId)
    if (!waiter) {
      return makeResponse(409, { error: '该审批请求已失效或不再等待响应。' }, rawUrl, accept)
    }
    const updated: ClaudeApprovalDTO = {
      ...waiter.approval,
      status: decision === 'approve' ? 'approved' : 'rejected',
      decidedAt: nowIso(),
    }
    activeApprovalWaiters.delete(apprId)
    waiter.resolve(decision)
    return makeResponse(200, { ok: true, approval: updated }, rawUrl, accept)
  }

  return makeResponse(404, { error: `演示模式未匹配的接口：${method} ${pathname}` }, rawUrl, accept)
}

/* ============================================================================
 * Interactive Claude SSE Simulator (Live PiP, Diff Approvals, Web SSH uiAction)
 * ========================================================================== */

function sleepAbortable(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) {
      reject(new DOMException('Aborted', 'AbortError'))
      return
    }
    const timer = setTimeout(() => {
      signal?.removeEventListener('abort', onAbort)
      resolve()
    }, ms)
    const onAbort = () => {
      clearTimeout(timer)
      reject(new DOMException('Aborted', 'AbortError'))
    }
    signal?.addEventListener('abort', onAbort, { once: true })
  })
}

async function emitTextStreamed(
  text: string,
  onEvent: (ev: ClaudeSseEvent) => void,
  signal?: AbortSignal,
): Promise<void> {
  const chunkSize = 18
  for (let i = 0; i < text.length; i += chunkSize) {
    await sleepAbortable(22, signal)
    onEvent({ type: 'text_delta', data: { delta: text.slice(i, i + chunkSize) } })
  }
}

export async function streamDemoClaudeMessage(
  sessionId: string,
  payload: SendClaudeMessageRequest,
  onEvent: (ev: ClaudeSseEvent) => void,
  signal?: AbortSignal,
): Promise<void> {
  const sess = state.claudeSessions[sessionId]
  if (!sess) {
    throw new ApiError('会话不存在', 404)
  }

  const localController = new AbortController()
  const onOuterAbort = () => localController.abort()
  signal?.addEventListener('abort', onOuterAbort, { once: true })
  activeRunCancelers.set(sessionId, () => localController.abort())

  const runSignal = localController.signal
  const userMsgId = nextId('msg-u')
  const assistantMsgId = nextId('msg-a')
  const model = payload.model || sess.model || state.claudeConfig.defaultModel
  const thinkingEffort: ClaudeThinkingEffort =
    payload.thinkingEffort || sess.thinkingEffort || state.claudeConfig.thinkingEffort

  const userMsg: ClaudeMessageDTO = {
    id: userMsgId,
    sessionId,
    role: 'user',
    content: payload.content,
    toolCalls: [],
    status: 'done',
    createdAt: nowIso(),
  }

  let accThinking = ''
  let accContent = ''
  const accToolCalls: ClaudeToolCallRecord[] = []

  const emit = (ev: ClaudeSseEvent) => {
    if (ev.type === 'thinking_delta') accThinking += ev.data.delta
    if (ev.type === 'text_delta') accContent += ev.data.delta
    onEvent(ev)
  }

  try {
    emit({
      type: 'session_meta',
      data: {
        sessionId,
        userMessageId: userMsgId,
        assistantMessageId: assistantMsgId,
        model,
        thinkingEffort,
      },
    })

    const lower = payload.content.toLowerCase()
    const isWebSshIntent =
      /web\s*ssh|打开终端|打开\s*ssh|终端|terminal|交互式/.test(lower) &&
      !/重启|restart|修复|fix/.test(lower)
    const isCertIntent =
      /证书|cert|tls|ssl|续期|漂移|acme/.test(lower) &&
      !/重启|restart|修复|fix|启动|start|清理/.test(lower)
    const isWriteIntent = /重启|restart|修复|fix|启动|start|清理|写|billing-worker/.test(lower)
    const isTokyoIntent = /tokyo|东京|postgres|主库/.test(lower)

    if (isCertIntent) {
      if (thinkingEffort !== 'off') {
        emit({
          type: 'thinking_delta',
          data: {
            delta:
              '调用只读工具 list_certificates 检查控制面托管证书、到期天数、失败退避与待补发目标（严格不含私钥、ACME 密钥、EAB 或自定义命令）。',
          },
        })
        await sleepAbortable(180, runSignal)
      }

      const tcId = nextId('tc')
      const startedAt = nowIso()
      emit({
        type: 'tool_start',
        data: {
          toolCallId: tcId,
          toolName: 'list_certificates',
          category: 'read',
          executionMode: 'api',
          summary: '只读查询托管证书与部署目标状态摘要',
          textOffset: 0,
        },
      })
      await sleepAbortable(200, runSignal)

      const certPluginEnabled = isPluginEnabled('certificates')
      if (!certPluginEnabled) {
        const disabledPayload = {
          pluginEnabled: false,
          pluginId: 'certificates',
          message: '自动证书（certificates）插件当前已停用，无法查询托管证书列表。',
        }
        const tcDone: ClaudeToolCallRecord = {
          id: tcId,
          toolName: 'list_certificates',
          category: 'read',
          executionMode: 'api',
          summary: '自动证书（certificates）插件当前已停用',
          status: 'success',
          output: JSON.stringify(disabledPayload),
          durationMs: 28,
          textOffset: 0,
          startedAt,
          finishedAt: nowIso(),
        }
        accToolCalls.push(tcDone)
        emit({ type: 'tool_done', data: { toolCall: tcDone } })
        await emitTextStreamed(
          '当前 **自动证书（`certificates`）插件已停用**，只读工具 `list_certificates` 无法查询托管证书。请先前往「插件与设置」启用后再重试。',
          emit,
          runSignal,
        )
      } else {
        const safeCerts = state.managedCertificates.map((c) => {
          const tgts = (state.certificateDeployTargets[c.id] ?? []).map((t) => ({
            id: t.id,
            name: t.name,
            targetType: t.targetType,
            hostId: t.hostId,
            hostName: t.hostName,
            enabled: t.enabled,
            status: t.status,
            needsCatchup:
              t.enabled &&
              (t.status === 'blocked_disconnected' || t.status === 'pending_retry' || t.needsSync),
            pendingCatchup:
              t.enabled &&
              (t.status === 'blocked_disconnected' || t.status === 'pending_retry' || t.needsSync),
            lastDeployedAt: t.lastDeployedAt,
            lastError: t.lastError,
          }))
          return {
            id: c.id,
            name: c.name,
            domains: c.domains,
            status: c.status,
            issuer: c.certIssuer,
            notBefore: c.certNotBefore,
            notAfter: c.certNotAfter,
            daysLeft: c.daysLeft,
            autoRenew: c.autoRenew,
            renewBeforeDays: c.renewBeforeDays,
            lastIssuedAt: c.lastIssuedAt,
            lastError: c.lastError,
            consecutiveFailures: c.consecutiveFailures,
            nextRetryAt: c.nextRetryAt,
            targetSummary: c.targetSummary,
            targets: tgts,
          }
        })
        const summary = {
          total: state.managedCertificates.length,
          issued: state.managedCertificates.filter((c) => c.status === 'issued' || c.status === 'renew_due').length,
          expiringSoon: state.managedCertificates.filter(
            (c) => c.status === 'renew_due' || (c.hasCertificate && c.daysLeft !== null && c.daysLeft <= c.renewBeforeDays),
          ).length,
          issueFailed: state.managedCertificates.filter((c) => c.status === 'failed').length,
          pendingCatchup: state.managedCertificates.reduce((acc, c) => acc + c.targetSummary.pendingCatchup, 0),
          deployFailed: state.managedCertificates.reduce((acc, c) => acc + c.targetSummary.failed, 0),
        }
        const tcDone: ClaudeToolCallRecord = {
          id: tcId,
          toolName: 'list_certificates',
          category: 'read',
          executionMode: 'api',
          summary: `列出 ${summary.total} 张托管证书（即将到期 ${summary.expiringSoon}，签发失败 ${summary.issueFailed}，待补发 ${summary.pendingCatchup}）`,
          status: 'success',
          output: JSON.stringify({ pluginEnabled: true, summary, certificates: safeCerts }),
          durationMs: 36,
          textOffset: 0,
          startedAt,
          finishedAt: nowIso(),
        }
        accToolCalls.push(tcDone)
        emit({ type: 'tool_done', data: { toolCall: tcDone } })

        await emitTextStreamed(
          `已通过只读工具 \`list_certificates\` 完成托管证书巡检（不含任何私钥、ACME 密钥或自定义 Shell 命令）：\n\n` +
            `- **\`*.ops-demo.dev\`**：控制面已续签有效（剩 **88 天**），但存在 **1 个断联待补发目标**（\`tokyo-db-01\`），且 \`media.ops-demo.dev\` 的只读观测仍返回 9 天后到期旧证书，建议排查 \`sg-app-01\` 容器内 Nginx 是否已重载。\n` +
            `- **\`status.demo-cloud.io\`**：控制面证书剩 **14 天**（待续期）。\n` +
            `- **\`edge-lab.demo-cloud.io\`**：自动续期连续失败 **2 次**（DNS-01 TXT 传播超时），当前处于指数退避窗口。\n\n` +
            `> 安全边界：原生 AI 仅支持只读排查证书状态，如需签发、重签或下发请前往「自动证书」页面由管理员手动操作。`,
          emit,
          runSignal,
        )
      }
    } else if (isWebSshIntent) {
      if (thinkingEffort !== 'off') {
        emit({
          type: 'thinking_delta',
          data: { delta: '用户希望进入交互式 Web SSH 终端，检查各主机的 SSH 就绪状态并返回一键直达入口。' },
        })
        await sleepAbortable(180, runSignal)
      }

      const tcId = nextId('tc')
      const startedAt = nowIso()
      emit({
        type: 'tool_start',
        data: {
          toolCallId: tcId,
          toolName: 'open_web_ssh',
          category: 'read',
          executionMode: 'api',
          summary: '准备交互式 Web SSH 终端快捷入口',
          textOffset: 0,
        },
      })
      await sleepAbortable(220, runSignal)

      const webSshEnabled = isPluginEnabled('web-ssh')
      const tcDone: ClaudeToolCallRecord = {
        id: tcId,
        toolName: 'open_web_ssh',
        category: 'read',
        executionMode: 'api',
        summary: '已生成交互式 Web SSH 终端入口（含推荐只读排查命令）',
        status: 'success',
        durationMs: 48,
        textOffset: 0,
        uiAction: {
          type: 'open_web_ssh',
          webSshPluginEnabled: webSshEnabled,
          initialCommand: 'df -h && docker ps',
          targets: state.hosts.map((h) => ({
            hostId: h.id,
            hostName: h.name,
            hostStatus: h.probeStatus,
            ready: webSshEnabled && h.probeStatus !== 'disconnected',
            sshTarget: `${state.sshConfigs[h.id]?.sshUser || 'root'}@${h.ip}:22`,
            routePath: `/hosts/${h.id}?tab=terminal`,
            reason: !webSshEnabled
              ? 'plugin_disabled'
              : h.probeStatus === 'disconnected'
                ? 'host_disconnected'
                : undefined,
            reasonLabel: !webSshEnabled
              ? '终端插件已停用'
              : h.probeStatus === 'disconnected'
                ? '主机断联'
                : undefined,
          })),
        },
        startedAt,
        finishedAt: nowIso(),
      }
      accToolCalls.push(tcDone)
      emit({ type: 'tool_done', data: { toolCall: tcDone } })

      await emitTextStreamed(
        `已为你准备好在线模拟 **Web SSH 终端**入口（见上方快捷按钮）：\n\n1. 点击 **\`打开 hk-edge-01 SSH 终端\`** 或 **\`打开 sg-app-01 SSH 终端\`** 即可进入交互式终端。\n2. 跳转后顶部会出现安全的 **「运行 \`df -h && docker ps\`」** 确认条（绝不未经点击自动执行）。\n3. \`tokyo-db-01\` 当前处于断联状态，暂不支持连接。`,
        emit,
        runSignal,
      )
    } else if (isWriteIntent) {
      const targetHostId = isTokyoIntent
        ? 'host-tokyo-db-01'
        : sess.scopeType === 'host' && sess.scopeTargetId && state.claudePolicies[sess.scopeTargetId]
          ? sess.scopeTargetId
          : 'host-sg-app-01'
      const targetHost = findHost(targetHostId) ?? state.hosts[1]!
      const policy = state.claudePolicies[targetHost.id]

      if (thinkingEffort !== 'off') {
        emit({
          type: 'thinking_delta',
          data: {
            delta: `目标主机为 ${targetHost.name}（授权级别 ${policy?.permissionTier ?? 'confirm_write'}，全局急停=${state.claudeConfig.globalWriteKillSwitch}）。先校验写权限与主机连通性，再发起容器重启。`,
          },
        })
        await sleepAbortable(200, runSignal)
      }

      const tcId = nextId('tc')
      const startedAt = nowIso()
      const cmdStr =
        targetHost.id === 'host-sg-app-01'
          ? 'docker restart billing-worker'
          : `docker restart edge-nginx`

      emit({
        type: 'tool_start',
        data: {
          toolCallId: tcId,
          toolName: 'restart_docker_container',
          category: 'write',
          executionMode: 'ssh',
          hostId: targetHost.id,
          hostName: targetHost.name,
          summary: `重启 ${targetHost.name} 容器 ${targetHost.id === 'host-sg-app-01' ? 'billing-worker' : 'edge-nginx'}`,
          command: cmdStr,
          textOffset: 0,
        },
      })

      emit({
        type: 'tool_chunk',
        data: {
          toolCallId: tcId,
          hostId: targetHost.id,
          hostName: targetHost.name,
          stream: 'banner',
          chunk: `\r\n\x1b[1;36m$ [${targetHost.name}] ${cmdStr}\x1b[0m\r\n`,
        },
      })

      if (state.claudeConfig.globalWriteKillSwitch) {
        await sleepAbortable(180, runSignal)
        const errText = '全局 AI 写权限急停开关已开启，已拦截本次写操作。'
        emit({
          type: 'tool_chunk',
          data: {
            toolCallId: tcId,
            hostId: targetHost.id,
            hostName: targetHost.name,
            stream: 'stderr',
            chunk: `${errText}\r\n`,
          },
        })
        emit({
          type: 'tool_chunk',
          data: {
            toolCallId: tcId,
            hostId: targetHost.id,
            hostName: targetHost.name,
            stream: 'banner',
            chunk: `\x1b[31m✗ blocked (12ms)\x1b[0m\r\n`,
          },
        })
        const tcBlocked: ClaudeToolCallRecord = {
          id: tcId,
          toolName: 'restart_docker_container',
          category: 'write',
          executionMode: 'ssh',
          hostId: targetHost.id,
          hostName: targetHost.name,
          summary: '全局 AI 写权限急停生效，操作已拦截',
          command: cmdStr,
          status: 'blocked',
          output: errText,
          durationMs: 12,
          textOffset: 0,
          startedAt,
          finishedAt: nowIso(),
        }
        accToolCalls.push(tcBlocked)
        emit({ type: 'tool_done', data: { toolCall: tcBlocked } })
        await emitTextStreamed(
          `当前 **全局 AI 写权限急停开关** 已开启，系统已立即拦截对 \`${targetHost.name}\` 的写操作。你可以先点击顶栏「已急停 · 点击恢复」后再重试。`,
          emit,
          runSignal,
        )
      } else if (targetHost.probeStatus === 'disconnected') {
        await sleepAbortable(180, runSignal)
        const errText = `主机 ${targetHost.name} 当前探针已断联，已拦截所有写操作。`
        emit({
          type: 'tool_chunk',
          data: {
            toolCallId: tcId,
            hostId: targetHost.id,
            hostName: targetHost.name,
            stream: 'stderr',
            chunk: `${errText}\r\n`,
          },
        })
        emit({
          type: 'tool_chunk',
          data: {
            toolCallId: tcId,
            hostId: targetHost.id,
            hostName: targetHost.name,
            stream: 'banner',
            chunk: `\x1b[31m✗ blocked (15ms)\x1b[0m\r\n`,
          },
        })
        const tcBlocked: ClaudeToolCallRecord = {
          id: tcId,
          toolName: 'restart_docker_container',
          category: 'write',
          executionMode: 'ssh',
          hostId: targetHost.id,
          hostName: targetHost.name,
          summary: '断联主机写操作已被拦截',
          command: cmdStr,
          status: 'blocked',
          output: errText,
          durationMs: 15,
          textOffset: 0,
          startedAt,
          finishedAt: nowIso(),
        }
        accToolCalls.push(tcBlocked)
        emit({ type: 'tool_done', data: { toolCall: tcBlocked } })
        await emitTextStreamed(
          `主机 **\`${targetHost.name}\`** 当前已断联，已阻止本次写操作。请先恢复探针心跳与网络连通性后再执行变更。`,
          emit,
          runSignal,
        )
      } else if (policy?.permissionTier === 'disabled' || policy?.permissionTier === 'read_only') {
        await sleepAbortable(180, runSignal)
        const errText = `主机 ${targetHost.name} 当前 AI 授权等级为「${policy.permissionTier}」，不允许执行写工具。`
        const tcBlocked: ClaudeToolCallRecord = {
          id: tcId,
          toolName: 'restart_docker_container',
          category: 'write',
          executionMode: 'ssh',
          hostId: targetHost.id,
          hostName: targetHost.name,
          summary: '主机授权等级不足，已拦截写操作',
          command: cmdStr,
          status: 'blocked',
          output: errText,
          durationMs: 14,
          textOffset: 0,
          startedAt,
          finishedAt: nowIso(),
        }
        accToolCalls.push(tcBlocked)
        emit({ type: 'tool_done', data: { toolCall: tcBlocked } })
        await emitTextStreamed(
          `主机 **\`${targetHost.name}\`** 当前授权为 \`${policy.permissionTier}\`，写操作已被拒绝。你可以在主机设置或右上角 Claude 配置中调整该主机授权级别。`,
          emit,
          runSignal,
        )
      } else {
        const needsApproval = policy?.permissionTier !== 'full_access'
        let approved = true
        let apprId: string | undefined
        const diffBefore = `container: billing-worker
host: ${targetHost.name} (${targetHost.ip})
state: exited (Exit 137 / OOMKilled)
health: unhealthy
memory_limit: 512M`
        const diffAfter = `container: billing-worker
host: ${targetHost.name} (${targetHost.ip})
state: running (restarted via ohpd)
health: healthy
memory_limit: 512M`

        if (needsApproval) {
          apprId = nextId('appr')
          const approval: ClaudeApprovalDTO = {
            id: apprId,
            sessionId,
            messageId: assistantMsgId,
            toolCallId: tcId,
            hostId: targetHost.id,
            hostName: targetHost.name,
            toolName: 'restart_docker_container',
            summary: `重启 ${targetHost.name} 上的 billing-worker 容器`,
            argsJson: JSON.stringify({ hostId: targetHost.id, container: 'billing-worker' }),
            diffBefore,
            diffAfter,
            status: 'pending',
            createdAt: nowIso(),
          }
          emit({
            type: 'tool_chunk',
            data: {
              toolCallId: tcId,
              hostId: targetHost.id,
              hostName: targetHost.name,
              stream: 'meta',
              chunk: `\x1b[33m⏳ 等待管理员审批写操作：${approval.summary}\x1b[0m\r\n`,
            },
          })
          emit({ type: 'approval_required', data: { approval } })

          const decision = await new Promise<'approve' | 'reject' | 'cancelled'>((resolve) => {
            activeApprovalWaiters.set(apprId!, { resolve, approval })
            runSignal.addEventListener(
              'abort',
              () => {
                activeApprovalWaiters.delete(apprId!)
                resolve('cancelled')
              },
              { once: true },
            )
          })

          if (decision === 'cancelled') {
            throw new DOMException('Aborted', 'AbortError')
          }

          approved = decision === 'approve'
          emit({
            type: 'approval_resolved',
            data: {
              approvalId: apprId,
              toolCallId: tcId,
              status: approved ? 'approved' : 'rejected',
            },
          })
        }

        if (!approved) {
          emit({
            type: 'tool_chunk',
            data: {
              toolCallId: tcId,
              hostId: targetHost.id,
              hostName: targetHost.name,
              stream: 'banner',
              chunk: `\x1b[33m⊘ 已由管理员拒绝 (180ms)\x1b[0m\r\n`,
            },
          })
          const tcRejected: ClaudeToolCallRecord = {
            id: tcId,
            toolName: 'restart_docker_container',
            category: 'write',
            executionMode: 'ssh',
            hostId: targetHost.id,
            hostName: targetHost.name,
            summary: '管理员已拒绝本次重启变更',
            command: cmdStr,
            status: 'rejected',
            approvalId: apprId,
            diffBefore,
            diffAfter,
            output: '管理员拒绝执行该变更，主机状态未修改。',
            durationMs: 180,
            textOffset: 0,
            startedAt,
            finishedAt: nowIso(),
          }
          accToolCalls.push(tcRejected)
          emit({ type: 'tool_done', data: { toolCall: tcRejected } })
          await emitTextStreamed(
            `已收到你的拒绝决定，本次对 **\`${targetHost.name}\`** 的重启操作未执行，主机与容器保持原状。`,
            emit,
            runSignal,
          )
        } else {
          const liveLines = [
            'Stopping billing-worker (already exited)...\r\n',
            'Starting billing-worker...\r\n',
            'billing-worker\r\n',
            'Waiting for container healthcheck -> healthy (214 MiB / 512 MiB)\r\n',
          ]
          for (const line of liveLines) {
            await sleepAbortable(260, runSignal)
            emit({
              type: 'tool_chunk',
              data: {
                toolCallId: tcId,
                hostId: targetHost.id,
                hostName: targetHost.name,
                stream: 'stdout',
                chunk: line,
              },
            })
          }
          emit({
            type: 'tool_chunk',
            data: {
              toolCallId: tcId,
              hostId: targetHost.id,
              hostName: targetHost.name,
              stream: 'banner',
              chunk: `\x1b[32m✓ 完成 (1040ms)\x1b[0m\r\n`,
            },
          })

          if (targetHost.id === 'host-sg-app-01') {
            recoverBillingWorkerOnSg()
          }
          const audit = recordAudit({
            actor: 'claude-ai',
            hostId: targetHost.id,
            targetType: 'docker',
            targetLabel: targetHost.id === 'host-sg-app-01' ? 'billing-worker' : 'edge-nginx',
            action: 'claude_restart_docker_container',
            result: 'success',
            detail: `Claude AI 在 ${targetHost.name} 成功执行容器重启${needsApproval ? '（经管理员 Diff 审批）' : '（全授权自动执行）'}。`,
            viaConfirmation: needsApproval,
          })

          const tcSuccess: ClaudeToolCallRecord = {
            id: tcId,
            toolName: 'restart_docker_container',
            category: 'write',
            executionMode: 'ssh',
            hostId: targetHost.id,
            hostName: targetHost.name,
            summary: `已成功重启 ${targetHost.name} 容器并校验健康检查通过`,
            command: cmdStr,
            status: 'success',
            approvalId: apprId,
            diffBefore,
            diffAfter,
            auditId: audit.id,
            output: liveLines.join('').replace(/\r\n/g, '\n'),
            durationMs: 1040,
            textOffset: 0,
            startedAt,
            finishedAt: nowIso(),
          }
          accToolCalls.push(tcSuccess)
          emit({ type: 'tool_done', data: { toolCall: tcSuccess } })

          await emitTextStreamed(
            `已重启 **\`${targetHost.name}\`** 上的 **\`billing-worker\`** 容器并同步刷新了服务与异常状态：\n\n- **容器状态**：\`running (healthy)\`，当前内存占用 \`214 MiB / 512 MiB\`。\n- **审计追踪**：已自动写入控制面审计日志（\`${audit.id}\`）。\n- **后续建议**：\`/data\` 磁盘使用率仍为 \`88.4%\`，建议进一步排查归档日志目录。`,
            emit,
            runSignal,
          )
        }
      }
    } else {
      // Default rich read-only inspection with live PiP terminal stream!
      const inspectHost =
        sess.scopeType === 'host' && sess.scopeTargetId
          ? (findHost(sess.scopeTargetId) ?? state.hosts[1]!)
          : state.hosts[1]!

      if (thinkingEffort !== 'off') {
        emit({
          type: 'thinking_delta',
          data: {
            delta: `针对当前上下文（${sess.scopeLabel}），通过白名单只读命令在 ${inspectHost.name} 上实时采集负载、磁盘挂载点与容器运行态。`,
          },
        })
        await sleepAbortable(220, runSignal)
      }

      const tcId = nextId('tc')
      const startedAt = nowIso()
      const cmdStr = 'uptime && df -h / /data && docker ps -a --format "table {{.Names}}\\t{{.Status}}"'
      emit({
        type: 'tool_start',
        data: {
          toolCallId: tcId,
          toolName: 'ssh_readonly_inspect',
          category: 'read',
          executionMode: 'ssh',
          hostId: inspectHost.id,
          hostName: inspectHost.name,
          summary: `在 ${inspectHost.name} 执行白名单只读巡检`,
          command: cmdStr,
          textOffset: 0,
        },
      })

      emit({
        type: 'tool_chunk',
        data: {
          toolCallId: tcId,
          hostId: inspectHost.id,
          hostName: inspectHost.name,
          stream: 'banner',
          chunk: `\r\n\x1b[1;36m$ [${inspectHost.name}] ${cmdStr}\x1b[0m\r\n`,
        },
      })

      const isBillingFixed =
        state.hostDetails['host-sg-app-01']?.dockerContainers.find(
          (c) => c.id === 'ctr-sg-billing-worker',
        )?.state === 'running'

      const stdoutLines = [
        ` 10:22:18 up ${inspectHost.metrics.uptimeDays ?? 41} days, 4:12,  1 user,  load average: ${inspectHost.metrics.load1 ?? 1.86}, 1.62, 1.48\r\n`,
        `Filesystem      Size  Used Avail Use% Mounted on\r\n`,
        `/dev/vda1        60G   26G   34G  42% /\r\n`,
        `/dev/vdb1       200G  177G   23G  88% /data\r\n`,
        `NAMES            STATUS\r\n`,
        `core-api-sg      Up 9 days (healthy)\r\n`,
        `billing-worker   ${isBillingFixed ? 'Up 1 minute (healthy)' : 'Exited (137) 14 minutes ago'}\r\n`,
      ]

      for (const line of stdoutLines) {
        await sleepAbortable(190, runSignal)
        emit({
          type: 'tool_chunk',
          data: {
            toolCallId: tcId,
            hostId: inspectHost.id,
            hostName: inspectHost.name,
            stream: 'stdout',
            chunk: line,
          },
        })
      }

      emit({
        type: 'tool_chunk',
        data: {
          toolCallId: tcId,
          hostId: inspectHost.id,
          hostName: inspectHost.name,
          stream: 'banner',
          chunk: `\x1b[32m✓ 完成 (920ms)\x1b[0m\r\n`,
        },
      })

      const tcDone: ClaudeToolCallRecord = {
        id: tcId,
        toolName: 'ssh_readonly_inspect',
        category: 'read',
        executionMode: 'ssh',
        hostId: inspectHost.id,
        hostName: inspectHost.name,
        summary: `已完成 ${inspectHost.name} 只读负载、磁盘与容器巡检`,
        command: cmdStr,
        status: 'success',
        output: stdoutLines.join('').replace(/\r\n/g, '\n'),
        durationMs: 920,
        textOffset: 0,
        startedAt,
        finishedAt: nowIso(),
      }
      accToolCalls.push(tcDone)
      emit({ type: 'tool_done', data: { toolCall: tcDone } })

      await emitTextStreamed(
        `已完成 **\`${inspectHost.name}\`** 的实时只读巡检（你可以在右下角「悬浮直播终端」回看完整执行流）：\n\n| 检查项 | 当前状态 | 说明 |\n| --- | --- | --- |\n| 系统负载 | 正常 | \`load1 = ${inspectHost.metrics.load1 ?? 1.86}\`（8 核余量充足） |\n| \`/data\` 挂载点 | **告警 (88.4%)** | 剩余 23 GB，主要来自 \`/data/exports\` 批处理归档 |\n| \`billing-worker\` | ${isBillingFixed ? '**已恢复 (healthy)**' : '**异常 (Exit 137)**'} | ${isBillingFixed ? '运行正常，内存 214 MiB' : '触发 OOMKilled，输入「重启 billing-worker」可体验 Diff 写前审批'} |`,
        emit,
        runSignal,
      )
    }

    const inTok = 2840
    const outTok = Math.max(120, Math.round(accContent.length * 1.1))
    const finalMsg: ClaudeMessageDTO = {
      id: assistantMsgId,
      sessionId,
      role: 'assistant',
      content: accContent,
      thinkingText: accThinking || undefined,
      toolCalls: accToolCalls,
      status: 'done',
      model,
      thinkingEffort,
      inputTokens: inTok,
      outputTokens: outTok,
      createdAt: nowIso(),
    }

    sess.cliSessionId = sess.cliSessionId || `demo-cli-${sessionId.slice(-8)}`
    sess.lastContextTokens = (sess.lastContextTokens || 3200) + inTok + outTok
    sess.totalInputTokens += inTok
    sess.totalOutputTokens += outTok
    sess.toolCallCount += accToolCalls.length
    sess.messages = [...sess.messages, userMsg, finalMsg]
    sess.messageCount = sess.messages.length
    sess.updatedAt = nowIso()

    emit({
      type: 'done',
      data: {
        message: clone(finalMsg),
        session: toSessionSummary(sess),
      },
    })
  } finally {
    signal?.removeEventListener('abort', onOuterAbort)
    activeRunCancelers.delete(sessionId)
  }
}

/* ============================================================================
 * Simulated Local Interactive Shell Commands (used by HostTerminalTab in Demo)
 * ========================================================================== */

export function executeDemoShellCommand(host: ServerNode, rawCmd: string): {
  output: string
  clear?: boolean
} {
  const cmd = rawCmd.trim()
  if (!cmd) return { output: '' }

  // Support chained `a && b` (e.g. from Claude Web SSH quick-run chip `df -h && docker ps`)
  if (cmd.includes('&&')) {
    const parts = cmd
      .split('&&')
      .map((p) => p.trim())
      .filter(Boolean)
    const outputs: string[] = []
    for (const part of parts) {
      const res = executeDemoShellCommand(host, part)
      if (res.output) outputs.push(res.output)
    }
    return { output: outputs.join('\r\n') }
  }

  const detail = state.hostDetails[host.id]
  const base = cmd.split(/\s+/)[0]

  if (cmd === 'clear') return { output: '', clear: true }

  if (cmd === 'help' || cmd === '?') {
    return {
      output: [
        '\x1b[1;36mOne-Host Pilot 演示模拟终端 — 可用命令：\x1b[0m',
        '  help                      显示此帮助菜单',
        '  hostname                  查看当前主机名',
        '  uname -a                  查看内核与架构信息',
        '  uptime                    查看运行时长与平均负载',
        '  df -h                     查看磁盘挂载点使用率',
        '  free -h                   查看内存使用概览',
        '  docker ps                 查看当前主机 Docker 容器状态',
        '  systemctl status nginx    查看 nginx.service 运行状态',
        '  ls                        列出 /root 演示工作目录文件',
        '  clear                     清空终端屏幕',
      ].join('\r\n'),
    }
  }

  if (cmd === 'hostname') {
    return { output: host.hostname || host.name }
  }

  if (cmd === 'uname -a' || base === 'uname') {
    const arch = host.os.includes('aarch64') ? 'aarch64' : 'x86_64'
    return {
      output: `Linux ${host.name} ${host.kernel} #1 SMP PREEMPT_DYNAMIC ${arch} GNU/Linux`,
    }
  }

  if (cmd === 'uptime') {
    const load1 = (host.metrics.load1 ?? 0.42).toFixed(2)
    return {
      output: ` ${new Date().toTimeString().slice(0, 8)} up ${host.metrics.uptimeDays ?? 41} days,  4:18,  1 user,  load average: ${load1}, 0.58, 0.49`,
    }
  }

  if (cmd.startsWith('df')) {
    const disks = detail?.disks ?? []
    const rows = [
      'Filesystem      Size  Used Avail Use% Mounted on',
      ...disks.map((d) => {
        const total = d.totalGb ?? 80
        const used = d.usedGb ?? 20
        const avail = Math.max(0, total - used)
        const pct = Math.round(d.usedPct ?? 25)
        return `${d.device.padEnd(15)} ${String(`${total}G`).padStart(4)}  ${String(`${used.toFixed(0)}G`).padStart(4)}  ${String(`${avail.toFixed(0)}G`).padStart(4)} ${String(`${pct}%`).padStart(4)} ${d.mountPoint}`
      }),
    ]
    return { output: rows.join('\r\n') }
  }

  if (cmd.startsWith('free')) {
    const total = host.metrics.memTotalGb ?? 8
    const used = host.metrics.memUsedGb ?? 3.4
    const avail = Math.max(0.4, total - used)
    return {
      output: [
        '               total        used        free      shared  buff/cache   available',
        `Mem:           ${total.toFixed(1)}Gi       ${used.toFixed(1)}Gi       ${(avail * 0.45).toFixed(1)}Gi       0.2Gi       ${(avail * 0.55).toFixed(1)}Gi       ${avail.toFixed(1)}Gi`,
        'Swap:          2.0Gi       0.0Gi       2.0Gi',
      ].join('\r\n'),
    }
  }

  if (cmd.startsWith('docker ps')) {
    const ctrs = detail?.dockerContainers ?? []
    if (ctrs.length === 0) {
      return { output: 'CONTAINER ID   IMAGE   STATUS   NAMES\r\n(no containers on this host)' }
    }
    const rows = [
      'CONTAINER ID   IMAGE                                STATUS                     NAMES',
      ...ctrs.map((c) => {
        const st =
          c.state === 'running'
            ? `Up (${c.health})`
            : `Exited (137) [${c.state}]`
        return `${c.id.slice(-12).padEnd(14)} ${c.image.padEnd(36)} ${st.padEnd(26)} ${c.name}`
      }),
    ]
    return { output: rows.join('\r\n') }
  }

  if (cmd.startsWith('systemctl status')) {
    const target = cmd.replace(/^systemctl status\s*/, '').trim() || 'nginx'
    const unitName = target.endsWith('.service') ? target : `${target}.service`
    const unit: SystemdUnit | undefined = detail?.systemdUnits.find((u) => u.name === unitName)
    if (!unit) {
      return {
        output: `\x1b[33mUnit ${unitName} could not be found on ${host.name}.\x1b[0m`,
      }
    }
    return {
      output: [
        `\x1b[32m●\x1b[0m ${unit.name} - ${unit.description}`,
        `     Loaded: loaded (/lib/systemd/system/${unit.name}; ${unit.enabled ? 'enabled' : 'disabled'})`,
        `     Active: \x1b[32m${unit.activeState} (${unit.subState})\x1b[0m since ${unit.since}`,
        `   Main PID: ${unit.pid ?? 1024}  Memory: ${(unit.memoryMb ?? 32).toFixed(1)}M`,
        ...unit.recentLogs.slice(0, 2).map((l) => `     ${l}`),
      ].join('\r\n'),
    }
  }

  if (base === 'ls') {
    return {
      output: 'README.demo  compose/  scripts/  backups/  nginx-check.sh',
    }
  }

  return {
    output: `\x1b[90mbash: ${base}: 演示模拟终端暂未内置该命令（输入 \x1b[36mhelp\x1b[90m 查看支持列表）\x1b[0m`,
  }
}
