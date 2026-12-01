/**
 * OH Pilot (One-Host Pilot) 核心领域模型定义
 * 纯 TypeScript 声明，零第三方运行时依赖，严格兼容 isolatedModules / verbatimModuleSyntax。
 */

/* ============================================================================
 * 1. 微内核、插件与主题
 * ========================================================================== */

export type ThemeMode = 'light' | 'dark' | 'system'

export type ThemeSkin = 'shadcn' | 'looseleaf'

export type PluginId =
  | 'monitoring'
  | 'systemd'
  | 'docker'
  | 'network'
  | 'nginx'
  | 'domains'
  | 'ssh'
  | 'claude'
  | 'looseleaf-theme'

export type PluginCategory =
  | 'observability'
  | 'runtime'
  | 'edge'
  | 'security'
  | 'assistant'
  | 'appearance'

export interface PluginContributions {
  cardSummaries?: string[]
  navItems?: string[]
  hostTabs?: string[]
  themeLayers?: string[]
}

export interface PluginMeta {
  id: PluginId
  name: string
  shortDesc: string
  category: PluginCategory
  categoryLabel: string
  contributes: PluginContributions
  defaultEnabled: boolean
  disableImpactNote: string
}

export type AuditTargetType =
  | 'host'
  | 'systemd'
  | 'docker'
  | 'firewall'
  | 'nginx'
  | 'ssh_key'
  | 'service'
  | 'domain'
  | 'endpoint'
  | 'plugin'
  | 'claude'

export type AuditResult = 'success' | 'blocked' | 'failed'

export interface AuditLogEntry {
  id: string
  timestamp: string
  actor: string
  hostId?: string
  targetType: AuditTargetType
  targetLabel: string
  action: string
  result: AuditResult
  detail: string
  viaConfirmation: boolean
}

export type ConfirmRiskLevel = 'medium' | 'high'

export interface PendingKernelAction {
  id: string
  title: string
  description: string
  riskLevel: ConfirmRiskLevel
  hostId?: string
  targetType: AuditTargetType
  targetLabel: string
  actionCode: string
  confirmButtonText?: string
  commandPreview?: string
  impactSummary: string
  execute: () => void
}

export interface ActionFeedback {
  id: string
  tone: 'success' | 'warn' | 'error'
  message: string
  timestamp: string
}

/* ============================================================================
 * 2. 服务器与只读探针指标（支持缺测 null、重复旧样本、断联保留异常）
 * ========================================================================== */

export type ProbeStatus = 'online' | 'stale' | 'disconnected'

export type AnomalySeverity = 'critical' | 'warning' | 'info'

export type HostTabId =
  | 'monitoring'
  | 'systemd'
  | 'docker'
  | 'network'
  | 'nginx'
  | 'ssh'
  | 'audit'

export interface HostAnomaly {
  id: string
  severity: AnomalySeverity
  title: string
  brief: string
  pluginId: PluginId
  targetTab: HostTabId
  targetObjectId: string
  targetLabel: string
  detectedAt: string
  acknowledged?: boolean
  /** 探针断联前即存在、尚未确认的异常；断联绝不视为已恢复 */
  persistedBeforeDisconnect?: boolean
}

export interface ServerMetrics {
  cpuPct: number | null
  memUsedGb: number | null
  memTotalGb: number | null
  load1: number | null
  diskMaxPct: number | null
  netRxMbps: number | null
  netTxMbps: number | null
  uptimeDays: number | null
}

export interface ServerNode {
  id: string
  name: string
  hostname: string
  region: string
  provider: string
  os: string
  kernel: string
  ip: string
  role: string
  probeStatus: ProbeStatus
  /** ohpd 最近一次收到探针心跳或读数的时间 */
  lastSampleAt: string
  /** 采样内容（采集时间戳/计数器）实际发生变化的最后时间 */
  lastSampleChangedAt: string
  /** 是否连续读到与上次相同的旧样本（stale 的典型成因） */
  isRepeatedSample: boolean
  /** 距离最近有效样本变更经过的秒数 */
  sampleAgeSec: number
  probeVersion: string
  /** 每台主机独立的只读探针凭据标识 */
  credentialId: string
  hostedProjectIds: string[]
  metrics: ServerMetrics
  anomalies: HostAnomaly[]
  probeNote?: string
}

/* ============================================================================
 * 3. 单机详情子资源 (HostDetailBundle)
 * ========================================================================== */

export interface ProbeSamplePoint {
  at: string
  cpuPct: number | null
  memPct: number | null
  netRxMbps: number | null
  netTxMbps: number | null
  isRepeated?: boolean
}

export interface SystemdUnit {
  id: string
  name: string
  description: string
  activeState: 'active' | 'inactive' | 'failed' | 'activating' | 'deactivating'
  subState: 'running' | 'exited' | 'dead' | 'failed' | 'auto-restart' | 'waiting' | 'listening'
  enabled: boolean
  pid: number | null
  memoryMb: number | null
  since: string
  recentLogs: string[]
  linkedServiceId?: string
}

export interface DiskMount {
  id: string
  mountPoint: string
  device: string
  fsType: string
  usedGb: number | null
  totalGb: number | null
  usedPct: number | null
  inodePct: number | null
  /** 探针已按设备与挂载源去重，排除 bind mount / overlay / tmpfs 重复计数 */
  isDeduplicatedRealMount: true
  note?: string
}

export interface DockerContainer {
  id: string
  name: string
  image: string
  composeProject: string
  state: 'running' | 'exited' | 'restarting' | 'paused' | 'dead'
  health: 'healthy' | 'unhealthy' | 'starting' | 'none'
  ports: string[]
  cpuPct: number | null
  memMb: number | null
  restarts: number
  startedAt: string
  recentLogs: string[]
  linkedServiceId?: string
}

export interface ListeningPort {
  id: string
  proto: 'tcp' | 'udp' | 'tcp6'
  bindAddr: string
  port: number
  processName: string
  pid: number | null
  exposure: 'public' | 'private' | 'loopback'
  firewallAction: 'allow' | 'deny' | 'limit'
}

export interface FirewallRule {
  id: string
  engine: 'ufw' | 'nftables'
  direction: 'in' | 'out'
  portProto: string
  source: string
  action: 'allow' | 'deny' | 'limit'
  comment: string
  enabled: boolean
}

export interface NginxSite {
  id: string
  name: string
  serverNames: string[]
  listenPorts: number[]
  rootOrUpstream: string
  status: 'ok' | 'warn' | 'error'
  tlsCertDomain?: string
  tlsDaysLeft?: number | null
  httpCheckCode?: number | null
  linkedServiceId?: string
  linkedEndpointIds: string[]
  configExcerpt: string
}

export interface SshKey {
  id: string
  label: string
  fingerprint: string
  keyType: 'ssh-ed25519' | 'ssh-rsa' | 'ecdsa-sha2-nistp256'
  owner: string
  addedAt: string
  lastUsedAt: string | null
  status: 'active' | 'revoked'
}

export interface SshPolicy {
  port: number
  permitRootLogin: 'no' | 'prohibit-password' | 'yes'
  passwordAuth: boolean
  pubkeyAuth: boolean
  maxAuthTries: number
  fail2banEnabled: boolean
  bannedCount: number
}

export interface HostDetailBundle {
  hostId: string
  sampleHistory: ProbeSamplePoint[]
  systemdUnits: SystemdUnit[]
  disks: DiskMount[]
  dockerContainers: DockerContainer[]
  listeningPorts: ListeningPort[]
  firewallRules: FirewallRule[]
  nginxSites: NginxSite[]
  sshKeys: SshKey[]
  sshPolicy: SshPolicy
}

/* ============================================================================
 * 4. 项目与业务服务（项目 -> 服务 -> 部署实例 -> 服务器）
 * ========================================================================== */

export interface Project {
  id: string
  name: string
  code: string
  owner: string
  environment: 'production' | 'staging' | 'shared-infra'
  description: string
}

export interface ServiceEntryCheck {
  status: 'ok' | 'warn' | 'fail' | 'unknown'
  url: string
  httpCode: number | null
  latencyMs: number | null
  checkedAt: string
  note?: string
}

export interface DeploymentInstance {
  id: string
  serviceId: string
  hostId: string
  runtimeType: 'docker' | 'systemd'
  targetObjectId: string
  processName: string
  status: 'running' | 'exited' | 'restarting' | 'failed' | 'unknown'
  version: string
  port: number
  updatedAt: string
  note?: string
}

export interface BusinessService {
  id: string
  projectId: string
  name: string
  summary: string
  tier: 'critical' | 'standard' | 'edge' | 'batch'
  runtimeRollupStatus: 'healthy' | 'degraded' | 'down' | 'unknown'
  entryCheck: ServiceEntryCheck
  instances: DeploymentInstance[]
  linkedEndpointIds: string[]
  opsNote?: string
}

/**
 * 宿主机上存在、但未人工显式绑定到业务服务的进程。
 * 用于明确呈现“不同主机的同名进程（如 node / worker）绝不自动归并为同一个服务”的原则。
 */
export interface UnmappedHostProcess {
  id: string
  hostId: string
  processName: string
  pid: number
  runtimeType: 'docker' | 'systemd' | 'process'
  commandLine: string
  cwd: string
  memMb: number | null
  reason: string
}

/* ============================================================================
 * 5. 域名资产（注册域 vs 主机名入口分离）
 * ========================================================================== */

export interface RegisteredDomain {
  id: string
  domain: string
  registrar: string
  autoRenew: boolean
  registeredAt: string
  expiresAt: string
  daysUntilExpiry: number
  nameservers: string[]
  dnssec: boolean
  status: 'active' | 'expiring_soon' | 'manual_renew'
  ownerNote?: string
}

export interface HostnameEndpoint {
  id: string
  fqdn: string
  registeredDomainId: string
  recordType: 'A' | 'AAAA' | 'CNAME'
  expectedValue: string
  observedValue: string | null
  dnsMatch: boolean
  observedFrom: string
  observedAt: string
  singlePointDisclaimer: string
  tlsStatus: 'valid' | 'expiring' | 'error' | 'none'
  tlsIssuer: string
  tlsExpiresAt: string | null
  tlsDaysLeft: number | null
  httpStatus: number | null
  httpLatencyMs: number | null
  endpointHealth: 'ok' | 'degraded' | 'error' | 'unknown'
  diagnosticNote?: string
  linkedServiceId?: string
  linkedHostId?: string
  linkedNginxSiteId?: string
}

/* ============================================================================
 * 6. Claude 只读排查聊天与作用域隔离
 * ========================================================================== */

export type ChatScopeType = 'global' | 'host' | 'service' | 'domain'

export interface ChatScope {
  type: ChatScopeType
  targetId?: string
  label: string
  sublabel?: string
  routePath?: string
}

export interface ChatCitation {
  label: string
  route: string
}

export interface ChatMessage {
  id: string
  role: 'user' | 'assistant'
  content: string
  createdAt: string
  citations?: ChatCitation[]
  readOnlyGuardTriggered?: boolean
}

export interface ChatSession {
  id: string
  title: string
  scope: ChatScope
  createdAt: string
  updatedAt: string
  messages: ChatMessage[]
}
