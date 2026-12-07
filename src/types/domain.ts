/**
 * OH Pilot (One-Host Pilot) 核心领域模型定义
 * 纯 TypeScript 声明，零第三方运行时依赖，严格兼容 isolatedModules / verbatimModuleSyntax。
 */

/* ============================================================================
 * 1. 微内核、插件与主题
 * ========================================================================== */

export type ThemeMode = 'light' | 'dark' | 'system'

export type ThemeSkin = 'geist' | 'looseleaf'

export type BuiltinPluginId =
  | 'monitoring'
  | 'systemd'
  | 'docker'
  | 'network'
  | 'nginx'
  | 'domains'
  | 'certificates'
  | 'ssh'
  | 'web-ssh'
  | 'claude'
  | 'bt-panel'
  | 'one-panel'
  | 'looseleaf-theme'

export type PluginId = BuiltinPluginId | (string & {})

export type PluginScope = 'global' | 'host' | 'none'

export type PluginCategory =
  | 'observability'
  | 'runtime'
  | 'edge'
  | 'security'
  | 'assistant'
  | 'integration'
  | 'appearance'

export interface PluginContributions {
  cardSummaries?: string[]
  navItems?: string[]
  hostTabs?: string[]
  hostActions?: string[]
  runtimeProviders?: string[]
  serviceActions?: string[]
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
  | 'process'
  | 'systemd'
  | 'docker'
  | 'firewall'
  | 'nginx'
  | 'ssh_key'
  | 'service'
  | 'domain'
  | 'endpoint'
  | 'certificate'
  | 'plugin'
  | 'claude'
  | 'bt_panel'
  | 'system'

export type AuditResult = 'success' | 'blocked' | 'failed' | 'confirmed' | 'accepted' | 'unconfirmed'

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
  targetObjectId?: string
  targetLabel: string
  actionCode: string
  confirmButtonText?: string
  commandPreview?: string
  impactSummary: string
  execute: () => void | Promise<void>
}

export interface ActionFeedback {
  id: string
  tone: 'success' | 'warn' | 'error'
  message: string
  detail?: string
  timestamp: string
}

export type CollectorStatus = 'ok' | 'restricted' | 'unavailable' | 'error'

export interface CollectorState {
  status: CollectorStatus
  reason?: string
}

/* ============================================================================
 * 2. 服务器与只读探针指标（支持缺测 null、旧样本、断联保留异常）
 * ========================================================================== */

export type ProbeStatus = 'online' | 'stale' | 'disconnected'

export type AnomalySeverity = 'critical' | 'warning' | 'info'

export type BuiltinHostTabId =
  | 'monitoring'
  | 'processes'
  | 'systemd'
  | 'docker'
  | 'network'
  | 'nginx'
  | 'ssh'
  | 'terminal'
  | 'bt-panel'
  | 'audit'

export type HostTabId = BuiltinHostTabId | (string & {})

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
  composeService?: string
  composeWorkdir?: string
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

export interface DockerLogsResponse {
  hostId: string
  container: string
  tail: number
  lines: string[]
  fetchedAt: string
}

export interface DockerMount {
  type: string
  source: string
  destination: string
  rw: boolean
}

export interface DockerInspectSummary {
  hostId: string
  container: string
  id: string
  image: string
  state: string
  status: string
  startedAt: string
  restartCount: number
  restartPolicy: string
  networks: string[]
  ports: string[]
  mounts: DockerMount[]
  envKeys: string[]
  composeProject: string
  composeService: string
  composeWorkdir: string
  composeConfigFiles: string[]
}

export interface ComposeFileResponse {
  hostId: string
  project: string
  path: string
  content: string
  editable: boolean
  backupDir: string
}

export interface ListeningPort {
  id: string
  proto: 'tcp' | 'udp' | 'tcp6' | 'udp6'
  bindAddr: string
  port: number
  processName: string
  pid: number | null
  user?: string
  commandLine?: string
  containerName?: string
  systemdUnit?: string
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
  status: 'ok' | 'warn' | 'error' | 'stopped'
  configPath?: string
  tlsCertDomain?: string
  tlsDaysLeft?: number | null
  sslCertificatePath?: string
  sslCertificateKeyPath?: string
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
  permitRootLogin: 'no' | 'prohibit-password' | 'yes' | 'unknown'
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
  processes?: HostProcess[]
  collectorStatus?: Record<string, CollectorState>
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

export type BuiltinDeploymentRuntimeType = 'docker' | 'systemd' | 'bt-project' | 'bt-site'

export type DeploymentRuntimeType = BuiltinDeploymentRuntimeType | (string & {})

export interface DeploymentInstance {
  id: string
  serviceId: string
  hostId: string
  runtimeType: DeploymentRuntimeType
  targetObjectId: string
  processName: string
  status: 'running' | 'exited' | 'restarting' | 'failed' | 'unknown'
  version: string
  port: number
  updatedAt: string
  note?: string
  managedBy?: string
  providerMeta?: Record<string, string>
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

/* ============================================================================
 * 5. 域名资产（注册域 vs 主机名入口分离）
 * ========================================================================== */

export type DNSProviderKind = 'cloudflare' | 'aliyun' | 'tencentcloud' | 'dnspod'

export type DNSRecordType = 'A' | 'AAAA' | 'CNAME' | 'TXT' | 'MX' | 'SRV' | 'CAA' | 'NS'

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
  provider?: DNSProviderKind | ''
  providerZoneId?: string
  providerAccountId?: string
  providerAccountName?: string
  lastSyncedAt?: string
  syncError?: string
  recordCount?: number
}

export type EndpointDnsStatus =
  | 'matched'
  | 'proxied'
  | 'origin_exposed'
  | 'unverified'
  | 'mismatch'
  | 'unresolved'
  | 'unknown'

export interface HostnameEndpoint {
  id: string
  fqdn: string
  registeredDomainId: string
  recordType: 'A' | 'AAAA' | 'CNAME'
  expectedValue: string
  observedValue: string | null
  dnsMatch: boolean
  dnsStatus?: EndpointDnsStatus
  proxied?: boolean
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
 * 6. Claude AI 排查聊天与作用域隔离
 * ========================================================================== */

export type ChatScopeType = 'global' | 'host' | 'service' | 'domain'

export interface ChatScope {
  type: ChatScopeType
  targetId?: string
  label: string
  sublabel?: string
  routePath?: string
}

/* ============================================================================
 * 7. 宝塔面板桥接插件 (bt-panel)
 * ========================================================================== */

export interface BtPanelBinding {
  hostId: string
  bound: boolean
  panelUrl: string
  apiKeyMasked: string
  skipTlsVerify: boolean
  btVersion: string
  lastStatus: string
  lastError: string
  lastCheckedAt: string
}

export interface BtSystemInfo {
  system: string
  version: string
  memTotalMb: number | null
  memRealUsedMb: number | null
}

export interface BtSite {
  id: number
  name: string
  path: string
  status: string
  ps: string
  addtime: string
  edate: string
  projectType: string
}

export interface BtFirewallRule {
  id: number
  port: string
  ps: string
  addtime: string
  status: string
  protocol?: string
  types?: string
  source?: string
}

export interface BtCrontab {
  id: number
  name: string
  type: string
  cycle: string
  status: string
  addtime: string
  echo: string
}

export interface BtDatabase {
  id: number
  name: string
  username: string
  type: string
  ps: string
  addtime: string
  backupCount: number
}

export interface BtProject {
  id: number
  name: string
  projectType: string
  path: string
  runStatus: string
  port: string
  runCmd: string
  domains: string[]
  ps: string
  addtime: string
}

export interface BtProjectLogsResponse {
  hostId: string
  project: string
  projectType: string
  tail: number
  lines: string[]
  fetchedAt: string
}

export interface BtPanelOverview {
  binding: BtPanelBinding
  system: BtSystemInfo | null
  sites: BtSite[]
  projects: BtProject[]
  firewallRules: BtFirewallRule[]
  crontabs: BtCrontab[]
  databases: BtDatabase[]
  fetchedAt: string
  warnings: string[]
}

export type BtPanelActionCode =
  | 'bt_site_start'
  | 'bt_site_stop'
  | 'bt_project_start'
  | 'bt_project_stop'
  | 'bt_project_restart'
  | 'bt_firewall_add'
  | 'bt_firewall_del'
  | 'bt_crontab_run'
  | 'bt_crontab_toggle'
  | 'bt_database_backup'

export interface DiscoverySyncResponse {
  ok: boolean
  hostId: string
  projectsUpserted: number
  servicesUpserted: number
  instancesUpserted: number
  domainsUpserted: number
  endpointsUpserted: number
  linkedEndpoints: number
  warnings: string[]
  syncedAt: string
  auditLog: AuditLogEntry
}

/* ============================================================================
 * 8. 内核信息、主机设置/凭据/SSH 配置与全局插件配置
 * ========================================================================== */

export interface HostCredentialSummary {
  credentialId: string
  hostId: string
  label: string
  createdAt: string
  lastUsedAt: string
  revokedAt: string
  active: boolean
}

export interface RegisterHostRequest {
  id: string
  name: string
  hostname?: string
  region?: string
  provider?: string
  os?: string
  kernel?: string
  ip?: string
  role?: string
  actor?: string
}

export interface RegisterHostResponse {
  hostId: string
  name: string
  credentialId: string
  token: string
}

export interface UpdateHostRequest {
  name?: string
  region?: string
  provider?: string
  role?: string
  ip?: string
  actor?: string
}

export interface RotateCredentialRequest {
  label?: string
  revokeExisting: boolean
  actor?: string
  viaConfirmation: boolean
}

export interface RotateCredentialResponse {
  ok: boolean
  hostId: string
  credentialId: string
  token: string
  createdAt: string
  auditLog: AuditLogEntry
}

export interface HostSSHConfig {
  hostId: string
  sshHost: string
  sshPort: number
  sshUser: string
  pubkeyInstalled: boolean
  lastTestStatus: string
  lastTestError: string
  lastTestedAt: string
  masterPublicKey: string
  addPubkeyCommand: string
  isLocalHost?: boolean
}

export interface UpsertHostSSHConfigRequest {
  sshHost: string
  sshPort: number
  sshUser: string
  pubkeyInstalled: boolean
  actor?: string
}

export interface TestHostSSHRequest {
  sshHost?: string
  sshPort?: number
  sshUser?: string
}

export interface TestHostSSHResponse {
  ok: boolean
  hostId: string
  sshTarget: string
  remoteHostname: string
  remoteOs: string
  remoteArch: string
  latencyMs: number
  message: string
  testedAt: string
}

export interface RemoteInstallProbeRequest {
  serverUrl: string
  interval?: string
  noDockerRo: boolean
  actor?: string
  viaConfirmation: boolean
}

export interface RemoteInstallProbeResponse {
  ok: boolean
  hostId: string
  credentialId: string
  serverUrl: string
  message: string
  output: string
  auditLog: AuditLogEntry
}

export interface KernelInfoResponse {
  version: string
  masterPublicKey: string
  addPubkeyCommand: string
  staleThresholdSec: number
  disconnectThresholdSec: number
  reportIntervalSec: number
  availableArtifacts: string[]
  listenAddr: string
  defaultProbeServerUrl?: string
  metricRetentionDays: number
  metricRetentionSource: 'db' | 'env' | string
  envMetricRetentionDays: number
  databaseSizeBytes: number
  metricTableSizeBytes: number
  metricSnapshotRows: number
}

export interface UpdateMetricRetentionResponse {
  ok: boolean
  metricRetentionDays: number
  metricRetentionSource: 'db' | 'env' | string
  envMetricRetentionDays: number
  auditLog: AuditLogEntry
}

export interface PruneMetricSnapshotsResponse {
  ok: boolean
  deletedRows: number
  retentionDays: number
  databaseSizeBytes: number
  metricTableSizeBytes: number
  metricSnapshotRows: number
  auditLog: AuditLogEntry
}

export interface PluginSettingsDTO {
  pluginId: string
  scopeHostId: string
  configured: boolean
  settings: Record<string, unknown>
  config: Record<string, string>
  secretsMasked: Record<string, string>
  updatedBy: string
  updatedAt: string
}

export interface UpdatePluginSettingsRequest {
  settings?: Record<string, unknown>
  config?: Record<string, string>
  secrets?: Record<string, string>
  clearSecrets?: string[]
  actor?: string
}

export interface DeletePluginSettingsResponse {
  deleted: boolean
  pluginId: string
  scopeHostId: string
}

/** 通用插件加密配置 DTO（与 /api/v1/plugins/{id}/settings 契约一致） */
export type PluginSettingDTO = PluginSettingsDTO

export interface UpsertPluginSettingRequest extends UpdatePluginSettingsRequest {
  settings: Record<string, unknown>
}

export interface AuthStatusResponse {
  authEnabled: boolean
  authenticated: boolean
  expiresAt?: string
}

export interface AuthLoginResponse {
  ok: boolean
  authenticated: boolean
  expiresAt?: string
  message?: string
}

/* ============================================================================
 * 10. DNS 服务商同步与解析记录管理（Cloudflare / 阿里云 / 腾讯云 DNS / DNSPod）
 * ========================================================================== */

export interface DNSRecord {
  id: string
  registeredDomainId: string
  provider: DNSProviderKind | ''
  providerRecordId: string
  fqdn: string
  rr: string
  type: DNSRecordType | string
  content: string
  ttl: number
  proxied?: boolean | null
  priority?: number | null
  line?: string
  status: string
  remark?: string
  syncedAt: string
}

export interface DomainDNSRecordsResponse {
  domainId: string
  domain: string
  provider: DNSProviderKind | ''
  providerZoneId: string
  lastSyncedAt?: string
  records: DNSRecord[]
  warnings?: string[]
}

export interface TestDNSProvidersRequest {
  provider?: DNSProviderKind | 'all' | ''
  accountId?: string
  cloudflareApiToken?: string
  aliyunAccessKeyId?: string
  aliyunAccessKeySecret?: string
  tencentCloudSecretId?: string
  tencentCloudSecretKey?: string
  dnspodTokenId?: string
  dnspodToken?: string
}

export interface DNSProviderTestItem {
  provider: DNSProviderKind
  accountId?: string
  accountName?: string
  configured: boolean
  ok: boolean
  zoneCount: number
  domainApiOk?: boolean
  latencyMs: number
  message: string
}

export interface TestDNSProvidersResponse {
  ok: boolean
  results: DNSProviderTestItem[]
}

export interface SyncDomainsRequest {
  provider?: DNSProviderKind | 'all'
  accountId?: string
  domainId?: string
  actor?: string
}

export interface SyncDomainsResponse {
  ok: boolean
  providersSynced: string[]
  accountsSynced?: number
  domainsSynced: number
  recordsSynced: number
  endpointsUpdated: number
  warnings: string[]
  auditLog?: AuditLogEntry
}

export interface DNSAccountCertificateRef {
  certificateId: string
  certificateName: string
  usage?: 'default' | 'direct' | 'cname_delegation' | string
}

export interface DNSProviderAccountDTO {
  id: string
  provider: DNSProviderKind
  name: string
  note?: string
  enabled: boolean
  secretsMasked: Record<string, string>
  lastTestedAt?: string
  lastTestOk?: boolean | null
  lastTestMessage?: string
  domainCount: number
  certificateCount: number
  createdAt: string
  updatedAt: string
}

export interface DNSProviderAccountsPayload {
  accounts: DNSProviderAccountDTO[]
}

export interface UpsertDNSProviderAccountRequest {
  provider: DNSProviderKind
  name: string
  note?: string
  enabled?: boolean
  cloudflareApiToken?: string
  aliyunAccessKeyId?: string
  aliyunAccessKeySecret?: string
  tencentCloudSecretId?: string
  tencentCloudSecretKey?: string
  dnspodTokenId?: string
  dnspodToken?: string
  actor?: string
}

export interface DeleteDNSProviderAccountRequest {
  actor?: string
  viaConfirmation: boolean
}

export interface DNSProviderAccountMutationResponse {
  ok: boolean
  account?: DNSProviderAccountDTO
  referencedByCertificates?: DNSAccountCertificateRef[]
  auditLog?: AuditLogEntry
  message: string
}

export interface UpsertDNSRecordRequest {
  rr: string
  type: DNSRecordType | string
  content: string
  ttl: number
  proxied?: boolean | null
  priority?: number | null
  line?: string
  remark?: string
  actor?: string
  viaConfirmation: boolean
}

export interface DeleteDNSRecordRequest {
  actor?: string
  viaConfirmation: boolean
}

export interface DNSRecordMutationResponse {
  ok: boolean
  record?: DNSRecord
  auditLog?: AuditLogEntry
  message: string
}

export interface ProbeEndpointResponse {
  ok: boolean
  endpoint: HostnameEndpoint
  message: string
}

/* ============================================================================
 * 10. 进程管理与实时网络/防火墙快照
 * ========================================================================== */

export interface HostProcess {
  pid: number
  ppid: number
  user: string
  name: string
  state: string
  cpuPct: number | null
  memPct: number | null
  rssMb: number | null
  vszMb: number | null
  threads: number
  elapsedSec: number
  commandLine: string
  listeningPorts: string[]
  systemdUnit?: string
  containerName?: string
  isKernelThread?: boolean
  protected?: boolean
  protectedReason?: string
}

export interface HostProcessListResponse {
  hostId: string
  source: 'live' | 'probe' | string
  totalCount: number
  runningCount: number
  sleepingCount: number
  zombieCount: number
  stoppedCount: number
  processes: HostProcess[]
  fetchedAt: string
  notice?: string
}

export interface HostProcessChild {
  pid: number
  name: string
  state: string
  cpuPct: number | null
  rssMb: number | null
}

export interface HostProcessDetail {
  hostId: string
  process: HostProcess
  parentName?: string
  cwd?: string
  exe?: string
  cgroup?: string
  openFds: number | null
  envKeys: string[]
  children: HostProcessChild[]
  fetchedAt: string
}

export interface NetworkLiveResponse {
  hostId: string
  listeningPorts: ListeningPort[]
  firewallRules: FirewallRule[]
  firewallActive: boolean
  defaultIncoming?: string
  defaultOutgoing?: string
  source: 'live' | 'probe' | string
  fetchedAt: string
  notice?: string
}

/* ============================================================================
 * 11. Web SSH 网页终端（web-ssh 插件）
 * ========================================================================== */

export type TerminalPreflightReason =
  | ''
  | 'host_disconnected'
  | 'ssh_not_configured'
  | 'master_key_missing'

export interface TerminalPreflightResponse {
  ok: boolean
  hostId: string
  hostName: string
  hostStatus: ProbeStatus | string
  pluginEnabled: boolean
  sshConfigured: boolean
  sshHost: string
  sshPort: number
  sshUser: string
  keyReady: boolean
  reason: TerminalPreflightReason | string
  message: string
}

/* ============================================================================
 * 12. 系统版本检测、主控自更新与被管机探针一键升级
 * ========================================================================== */

export interface SystemHealthResponse {
  status: string
  version: string
  serverTime: string
  dbStatus: string
}

export interface OutdatedProbeHostDTO {
  hostId: string
  hostName: string
  currentVersion: string
  targetVersion: string
  probeStatus: ProbeStatus | string
  sshConfigured: boolean
  manualCommand: string
}

export interface SystemUpdateCheckResponse {
  currentVersion: string
  latestVersion?: string
  latestTag?: string
  hasUpdate: boolean
  releaseTitle?: string
  releaseUrl?: string
  releaseNotes?: string
  publishedAt?: string
  checkedAt: string
  checkDisabled?: boolean
  checkError?: string
  canSelfUpgrade: boolean
  selfUpgradeReason?: string
  selfUpgradeHostId?: string
  selfUpgradeHostName?: string
  composeWorkdir?: string
  runningServices?: string[]
  manualCommand: string
  embeddedProbeVersion: string
  outdatedProbeHosts: OutdatedProbeHostDTO[]
}

export interface SystemSelfUpgradeRequest {
  targetTag?: string
  actor?: string
  viaConfirmation: boolean
}

export interface SystemSelfUpgradeResponse {
  ok: boolean
  stage: 'pull' | 'restarting' | 'blocked' | 'failed' | string
  targetVersion?: string
  hostId?: string
  composeDir?: string
  services?: string[]
  logPath?: string
  message: string
  output?: string
  manualCommand?: string
  auditLog?: AuditLogEntry
}

export interface RemoteUpgradeProbeRequest {
  actor?: string
  viaConfirmation: boolean
}

export interface RemoteUpgradeProbeResponse {
  ok: boolean
  hostId: string
  hostName: string
  fromVersion?: string
  targetVersion: string
  message: string
  output?: string
  auditLog?: AuditLogEntry
}

/* ============================================================================
 * 13. 自动证书插件（certificates）— 多 ACME 账户管理
 * ========================================================================== */

export type ACMECAProvider =
  | 'letsencrypt'
  | 'letsencrypt_staging'
  | 'zerossl'
  | 'google'
  | 'custom'

export type ACMEAccountStatus = 'ready' | 'registered' | 'error'

export interface ACMEAccountDTO {
  id: string
  name: string
  caProvider: ACMECAProvider
  directoryUrl: string
  email: string
  eabKid?: string
  hasEabHmacKey: boolean
  eabHmacKeyMasked?: string
  hasAccountKey: boolean
  accountKeyMasked: string
  accountUri?: string
  isDefault: boolean
  status: ACMEAccountStatus | string
  lastError?: string
  certificateCount: number
  createdAt: string
  updatedAt: string
}

export interface ACMEAccountsPayload {
  accounts: ACMEAccountDTO[]
}

export interface UpsertACMEAccountRequest {
  name?: string
  caProvider?: ACMECAProvider
  directoryUrl?: string
  email: string
  eabKid?: string
  eabHmacKey?: string
  clearEab?: boolean
  isDefault?: boolean
  actor?: string
}

export interface DeleteACMEAccountRequest {
  actor?: string
  viaConfirmation: boolean
}

export interface ACMEAccountMutationResponse {
  ok: boolean
  account?: ACMEAccountDTO
  referencedByCertificates?: DNSAccountCertificateRef[]
  auditLog?: AuditLogEntry
  message: string
}

export type CertKeyAlgorithm = 'ec256' | 'rsa2048' | 'rsa4096'

export type CertValidationMode = 'direct' | 'cname_delegation'

export type ManagedCertStatus = 'pending' | 'issuing' | 'issued' | 'renew_due' | 'failed'

export type CertRunAction = 'issue' | 'renew' | 'deploy' | 'catchup_deploy'

export type CertRunStatus = 'running' | 'success' | 'failed' | 'blocked'

export type CertDownloadPart = 'fullchain' | 'privkey' | 'bundle'

export interface CertificateDomainValidationRule {
  domain: string
  mode: CertValidationMode
  dnsAccountId?: string
  dnsAccountName?: string
  dnsProvider?: string
  delegationTargetFqdn?: string
  challengeRecordName?: string
}

export interface CertificateTargetSummaryDTO {
  total: number
  enabled: number
  synced: number
  pendingCatchup: number
  failed: number
}

export interface ManagedCertificateDTO {
  id: string
  name: string
  acmeAccountId: string
  acmeAccountName?: string
  acmeCaProvider?: ACMECAProvider | string
  domains: string[]
  registeredDomainId?: string
  hostnameEndpointId?: string
  keyAlgorithm: CertKeyAlgorithm
  validationMode: CertValidationMode
  defaultDnsAccountId?: string
  defaultDnsAccountName?: string
  defaultDnsProvider?: string
  delegationTargetFqdn?: string
  validationRules: CertificateDomainValidationRule[]
  autoRenew: boolean
  renewBeforeDays: number
  status: ManagedCertStatus
  hasCertificate: boolean
  certSerial?: string
  certFingerprint?: string
  certIssuer?: string
  certNotBefore?: string
  certNotAfter?: string
  daysLeft: number | null
  certSans: string[]
  lastIssuedAt?: string
  lastError?: string
  consecutiveFailures: number
  nextRetryAt?: string
  targetSummary: CertificateTargetSummaryDTO
  createdAt: string
  updatedAt: string
}

export interface ManagedCertificatesSummaryDTO {
  total: number
  issued: number
  pending: number
  expiringSoon: number
  failed: number
  issueFailed: number
  pendingCatchup: number
  deployFailed: number
  attentionCount: number
}

export interface ManagedCertificatesPayload {
  certificates: ManagedCertificateDTO[]
  summary: ManagedCertificatesSummaryDTO
}

export interface CertificateRunDTO {
  id: string
  certificateId: string
  targetId?: string
  targetName?: string
  action: CertRunAction | string
  triggerSource: string
  actor: string
  status: CertRunStatus | string
  summary: string
  output?: string
  errorMessage?: string
  certFingerprint?: string
  startedAt: string
  finishedAt?: string
}

export interface ManagedCertificateDetailPayload {
  certificate: ManagedCertificateDTO
  targets: CertificateDeployTargetDTO[]
  runs: CertificateRunDTO[]
}

export interface CertificateRunsPayload {
  certificateId: string
  runs: CertificateRunDTO[]
}

export interface UpsertManagedCertificateRequest {
  name?: string
  acmeAccountId: string
  domains: string[]
  registeredDomainId?: string
  hostnameEndpointId?: string
  keyAlgorithm?: CertKeyAlgorithm
  validationMode?: CertValidationMode
  defaultDnsAccountId?: string
  delegationTargetFqdn?: string
  validationRules?: CertificateDomainValidationRule[]
  autoRenew?: boolean
  renewBeforeDays?: number
  actor?: string
}

export interface DeleteManagedCertificateRequest {
  actor?: string
  viaConfirmation: boolean
}

export interface IssueManagedCertificateRequest {
  forceReissue?: boolean
  viaConfirmation?: boolean
  actor?: string
}

export interface ManagedCertificateMutationResponse {
  ok: boolean
  certificate?: ManagedCertificateDTO
  run?: CertificateRunDTO
  auditLog?: AuditLogEntry
  message: string
}

export interface VerifyCNAMEDelegationItemInput {
  domain: string
  delegationTargetFqdn: string
}

export interface VerifyCNAMEDelegationRequest {
  domain?: string
  domains?: string[]
  delegationTargetFqdn?: string
  items?: VerifyCNAMEDelegationItemInput[]
}

export interface VerifyCNAMEDelegationResultItem {
  domain: string
  challengeFqdn: string
  expectedTarget: string
  observedCname?: string
  matched: boolean
  guidance: string
  message: string
}

export interface VerifyCNAMEDelegationResponse {
  ok: boolean
  results: VerifyCNAMEDelegationResultItem[]
  message: string
}

export type CertDeployTargetType = 'managed_host_file' | 'one_panel_site' | 'bt_panel_site'

export type CertDeployTargetStatus =
  | 'idle'
  | 'synced'
  | 'pending_retry'
  | 'blocked_disconnected'
  | 'failed'

export type CertHostReloadAction =
  | 'none'
  | 'nginx_reload'
  | 'systemd_reload'
  | 'systemd_restart'
  | 'docker_restart'
  | 'docker_nginx_reload'
  | 'custom_shell'

export type BtSiteType = 'classic' | 'docker'

export interface ManagedHostFileTargetConfig {
  certPath: string
  keyPath: string
  reloadAction: CertHostReloadAction
  systemdUnit?: string
  dockerContainer?: string
  customShellCommand?: string
  rollbackOnFailure?: boolean
  sourceNginxSiteName?: string
}

export type CertOnePanelDeployMode = 'ssl_id' | 'website_id'

export interface OnePanelSiteTargetConfig {
  deployMode: CertOnePanelDeployMode
  sslId?: number
  sslPrimaryDomain?: string
  websiteId?: number
  websiteName?: string
  description?: string
}

export interface OnePanelSSLCertMetadata {
  id: number
  primaryDomain: string
  domains: string[]
  provider?: string
  issuer?: string
  organization?: string
  status?: string
  startDate?: string
  expireDate?: string
  description?: string
  autoRenew: boolean
}

export interface OnePanelWebsiteOption {
  id: number
  primaryDomain: string
  alias: string
  type: string
  status: string
  protocol: string
}

export interface CertificateOnePanelHostOptionsResponse {
  hostId: string
  hostName: string
  pluginEnabled: boolean
  configured: boolean
  apiVersion?: string
  openRestyNotDetected?: boolean
  websites: OnePanelWebsiteOption[]
  certificates: OnePanelSSLCertMetadata[]
  message?: string
}

export interface BtPanelSiteTargetConfig {
  siteName: string
  siteType: BtSiteType
  siteId?: number
  projectType?: string
}

export interface CertificateBtPanelSiteOption {
  id: number
  name: string
  siteType: BtSiteType
  projectType: string
  status: string
  path?: string
  ps?: string
}

export interface CertificateHostBtPanelSitesPayload {
  hostId: string
  pluginEnabled: boolean
  bound: boolean
  panelUrl?: string
  btVersion?: string
  sites: CertificateBtPanelSiteOption[]
}

export type CertificateDeployTargetConfig = Record<string, unknown> &
  Partial<ManagedHostFileTargetConfig> &
  Partial<OnePanelSiteTargetConfig> &
  Partial<BtPanelSiteTargetConfig>

export interface CertificateDeployTargetDTO {
  id: string
  managedCertificateId: string
  name: string
  enabled: boolean
  targetType: CertDeployTargetType | string
  hostId: string
  hostName?: string
  hostProbeStatus?: ProbeStatus | string
  config: CertificateDeployTargetConfig
  lastDeployedFingerprint?: string
  needsSync: boolean
  status: CertDeployTargetStatus | string
  lastDeployedAt?: string
  lastError?: string
  createdAt: string
  updatedAt: string
}

export interface CertificateDeployTargetsPayload {
  certificateId: string
  targets: CertificateDeployTargetDTO[]
}

export interface UpsertCertificateDeployTargetRequest {
  name?: string
  enabled?: boolean
  targetType: CertDeployTargetType | string
  hostId: string
  config: CertificateDeployTargetConfig
  viaConfirmation?: boolean
  actor?: string
}

export interface DeleteCertificateDeployTargetRequest {
  actor?: string
  viaConfirmation: boolean
}

export interface CertificateDeployTargetMutationResponse {
  ok: boolean
  target?: CertificateDeployTargetDTO
  certificate?: ManagedCertificateDTO
  auditLog?: AuditLogEntry
  message: string
}

export interface DeployCertificateRequest {
  actor?: string
  viaConfirmation: boolean
}

export interface CertificateDeployItemResult {
  targetId: string
  targetName: string
  hostId: string
  hostName?: string
  ok: boolean
  error?: string
  pluginId?: string
  blocked?: boolean
  rolledBack?: boolean
  httpStatus: number
  status: CertDeployTargetStatus | string
  message: string
  target?: CertificateDeployTargetDTO
  run?: CertificateRunDTO
  auditLog?: AuditLogEntry
}

export interface DeployCertificateResponse {
  ok: boolean
  error?: string
  pluginId?: string
  certificate?: ManagedCertificateDTO
  target?: CertificateDeployTargetDTO
  run?: CertificateRunDTO
  auditLog?: AuditLogEntry
  totalTargets: number
  succeededCount: number
  blockedCount: number
  failedCount: number
  results: CertificateDeployItemResult[]
  message: string
}
