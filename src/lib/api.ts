import {
  ApiError,
  registerUnauthorizedHandler,
  requestJsonWithStatus,
  type RequestJsonOptions,
} from './http'
import type {
  AuditLogEntry,
  AuditResult,
  AuditTargetType,
  AuthLoginResponse,
  AuthStatusResponse,
  BtPanelActionCode,
  BtPanelBinding,
  BtPanelOverview,
  BtProject,
  BtProjectLogsResponse,
  BusinessService,
  CollectorState,
  ComposeFileResponse,
  DeleteDNSProviderAccountRequest,
  DeleteDNSRecordRequest,
  DeletePluginSettingsResponse,
  DeploymentInstance,
  DiscoverySyncResponse,
  DiskMount,
  DNSProviderAccountDTO,
  DNSProviderAccountMutationResponse,
  DNSProviderAccountsPayload,
  DNSRecord,
  DNSRecordMutationResponse,
  DockerContainer,
  DockerInspectSummary,
  DockerLogsResponse,
  DomainDNSRecordsResponse,
  EndpointDnsStatus,
  FirewallRule,
  HostAnomaly,
  HostCredentialSummary,
  HostDetailBundle,
  HostProcess,
  HostProcessChild,
  HostProcessDetail,
  HostProcessListResponse,
  HostnameEndpoint,
  HostSSHConfig,
  KernelInfoResponse,
  UpdateMetricRetentionResponse,
  PruneMetricSnapshotsResponse,
  ListeningPort,
  NetworkLiveResponse,
  NginxSite,
  OutdatedProbeHostDTO,
  PluginCategory,
  PluginContributions,
  PluginId,
  PluginSettingDTO,
  PluginSettingsDTO,
  ProbeEndpointResponse,
  ProbeSamplePoint,
  Project,
  RegisteredDomain,
  RegisterHostRequest,
  RegisterHostResponse,
  RemoteInstallProbeRequest,
  RemoteInstallProbeResponse,
  RemoteUpgradeProbeRequest,
  RemoteUpgradeProbeResponse,
  RotateCredentialRequest,
  RotateCredentialResponse,
  ServerMetrics,
  ServerNode,
  SshKey,
  SshPolicy,
  SyncDomainsRequest,
  SyncDomainsResponse,
  SystemdUnit,
  SystemSelfUpgradeRequest,
  SystemSelfUpgradeResponse,
  SystemUpdateCheckResponse,
  TerminalPreflightResponse,
  TestDNSProvidersRequest,
  TestDNSProvidersResponse,
  TestHostSSHRequest,
  TestHostSSHResponse,
  UpdateHostRequest,
  UpdatePluginSettingsRequest,
  UpsertDNSProviderAccountRequest,
  UpsertDNSRecordRequest,
  UpsertHostSSHConfigRequest,
  UpsertPluginSettingRequest,
} from '@/types/domain'
import type {
  CompleteOnboardingRequest,
  OnboardingAdminKeySource,
  OnboardingStatusResponse,
  UpdateOnboardingConfigRequest,
} from '@/types/onboarding'

export interface HealthResponse {
  status: string
  version: string
  serverTime: string
  dbStatus: string
}

export interface ApiPluginConfig {
  id: PluginId
  name: string
  shortDesc: string
  category: PluginCategory
  categoryLabel: string
  contributes: PluginContributions
  defaultEnabled: boolean
  enabled: boolean
  disableImpactNote: string
  updatedAt?: string
}

export interface PatchPluginRequest {
  enabled: boolean
  actor?: string
}

export interface HostActionRequest {
  actor?: string
  targetType: AuditTargetType
  targetObjectId?: string
  targetLabel: string
  actionCode: string
  action?: string
  reason?: string
  params?: Record<string, string>
  confirmToken?: string
  viaConfirmation: boolean
}

export interface HostActionResponse {
  ok: boolean
  result: AuditResult
  message: string
  output?: string
  backupPath?: string
  auditLog: AuditLogEntry
  httpStatus?: number
}

export interface SystemdUnitFileResponse {
  hostId: string
  unit: string
  path: string
  content: string
  editable: boolean
  backupDir: string
}

export interface UpdateSystemdUnitFileRequest {
  content: string
  daemonReload: boolean
  restartUnit: boolean
  reason?: string
  actor?: string
  viaConfirmation: boolean
}

export interface UpdateSystemdUnitFileResponse {
  ok: boolean
  unit: string
  path: string
  backupPath?: string
  reloaded: boolean
  restarted: boolean
  message: string
  output?: string
  auditLog: AuditLogEntry
  httpStatus?: number
}

export interface UpsertBtBindingRequest {
  panelUrl: string
  apiKey: string
  skipTlsVerify: boolean
  actor?: string
}

export interface BtTestConnectionRequest {
  panelUrl?: string
  apiKey?: string
  skipTlsVerify?: boolean
}

export interface BtTestConnectionResponse {
  ok: boolean
  btVersion: string
  system: string
  message: string
  checkedAt: string
}

export interface BtPanelActionRequest {
  action: BtPanelActionCode
  targetId?: string
  targetLabel: string
  params?: Record<string, string>
  reason?: string
  actor?: string
  viaConfirmation: boolean
}

export interface BtPanelActionResponse {
  ok: boolean
  result: AuditResult
  message: string
  output?: string
  auditLog: AuditLogEntry
  httpStatus?: number
}

export interface UpdateComposeFileRequest {
  content: string
  applyUp: boolean
  reason?: string
  actor?: string
  viaConfirmation: boolean
}

export interface UpdateComposeFileResponse {
  ok: boolean
  project: string
  path: string
  backupPath?: string
  applied: boolean
  message: string
  output?: string
  auditLog: AuditLogEntry
  httpStatus?: number
}

export interface ServicesResponse {
  projects: Project[]
  services: BusinessService[]
}

export interface DomainsResponse {
  domains: RegisteredDomain[]
  endpoints: HostnameEndpoint[]
}

export interface ApiHostDetailBundle extends HostDetailBundle {
  host?: ServerNode
  auditLogs?: AuditLogEntry[]
}

export { ApiError }

const API_BASE = '/api/v1'

export function setUnauthorizedHandler(fn: (() => void) | null): void {
  registerUnauthorizedHandler(fn)
}

function nullableNumber(value: unknown): number | null {
  if (typeof value === 'number' && Number.isFinite(value)) return value
  return null
}

function normalizeMetrics(raw: Partial<ServerMetrics> | null | undefined): ServerMetrics {
  return {
    cpuPct: nullableNumber(raw?.cpuPct),
    memUsedGb: nullableNumber(raw?.memUsedGb),
    memTotalGb: nullableNumber(raw?.memTotalGb),
    load1: nullableNumber(raw?.load1),
    diskMaxPct: nullableNumber(raw?.diskMaxPct),
    netRxMbps: nullableNumber(raw?.netRxMbps),
    netTxMbps: nullableNumber(raw?.netTxMbps),
    uptimeDays: nullableNumber(raw?.uptimeDays),
  }
}

function normalizeServerNode(raw: ServerNode): ServerNode {
  return {
    ...raw,
    hostedProjectIds: Array.isArray(raw.hostedProjectIds) ? raw.hostedProjectIds : [],
    metrics: normalizeMetrics(raw.metrics),
    anomalies: Array.isArray(raw.anomalies) ? (raw.anomalies as HostAnomaly[]) : [],
  }
}

function normalizeSshPolicy(raw: Partial<SshPolicy> | null | undefined): SshPolicy {
  const root = raw?.permitRootLogin
  const normalizedRoot: SshPolicy['permitRootLogin'] =
    root === 'no' || root === 'prohibit-password' || root === 'yes' ? root : 'unknown'
  return {
    port: typeof raw?.port === 'number' && Number.isFinite(raw.port) ? raw.port : 0,
    permitRootLogin: normalizedRoot,
    passwordAuth: Boolean(raw?.passwordAuth),
    pubkeyAuth: Boolean(raw?.pubkeyAuth),
    maxAuthTries:
      typeof raw?.maxAuthTries === 'number' && Number.isFinite(raw.maxAuthTries)
        ? raw.maxAuthTries
        : 0,
    fail2banEnabled: Boolean(raw?.fail2banEnabled),
    bannedCount:
      typeof raw?.bannedCount === 'number' && Number.isFinite(raw.bannedCount)
        ? raw.bannedCount
        : 0,
  }
}

function normalizeDiskMount(raw: DiskMount): DiskMount {
  return {
    ...raw,
    usedGb: nullableNumber(raw.usedGb),
    totalGb: nullableNumber(raw.totalGb),
    usedPct: nullableNumber(raw.usedPct),
    inodePct: nullableNumber(raw.inodePct),
    isDeduplicatedRealMount: true,
  }
}

function normalizeSamplePoint(raw: ProbeSamplePoint): ProbeSamplePoint {
  return {
    ...raw,
    cpuPct: nullableNumber(raw.cpuPct),
    memPct: nullableNumber(raw.memPct),
    netRxMbps: nullableNumber(raw.netRxMbps),
    netTxMbps: nullableNumber(raw.netTxMbps),
    isRepeated: Boolean(raw.isRepeated),
  }
}

function normalizeSystemdUnit(raw: SystemdUnit): SystemdUnit {
  return {
    ...raw,
    pid: nullableNumber(raw.pid),
    memoryMb: nullableNumber(raw.memoryMb),
    recentLogs: Array.isArray(raw.recentLogs) ? raw.recentLogs : [],
  }
}

function normalizeDockerContainer(raw: DockerContainer): DockerContainer {
  return {
    ...raw,
    composeProject: raw.composeProject ?? '',
    composeService: raw.composeService || undefined,
    composeWorkdir: raw.composeWorkdir || undefined,
    ports: Array.isArray(raw.ports) ? raw.ports : [],
    cpuPct: nullableNumber(raw.cpuPct),
    memMb: nullableNumber(raw.memMb),
    recentLogs: Array.isArray(raw.recentLogs) ? raw.recentLogs : [],
  }
}

function normalizeCollectorStatus(
  raw: Record<string, CollectorState> | null | undefined,
): Record<string, CollectorState> | undefined {
  if (!raw || typeof raw !== 'object') return undefined
  const out: Record<string, CollectorState> = {}
  for (const [key, val] of Object.entries(raw)) {
    if (val && typeof val === 'object' && typeof val.status === 'string') {
      out[key] = {
        status: val.status,
        reason: typeof val.reason === 'string' && val.reason.length > 0 ? val.reason : undefined,
      }
    }
  }
  return out
}

function normalizeNginxSite(raw: NginxSite): NginxSite {
  return {
    ...raw,
    configPath: raw.configPath || undefined,
    serverNames: Array.isArray(raw.serverNames) ? raw.serverNames : [],
    listenPorts: Array.isArray(raw.listenPorts) ? raw.listenPorts : [],
    linkedEndpointIds: Array.isArray(raw.linkedEndpointIds) ? raw.linkedEndpointIds : [],
    tlsDaysLeft: nullableNumber(raw.tlsDaysLeft),
    httpCheckCode: nullableNumber(raw.httpCheckCode),
  }
}

function normalizeListeningPort(raw: ListeningPort): ListeningPort {
  return {
    ...raw,
    pid: nullableNumber(raw.pid),
    processName: raw.processName ?? '',
    user: raw.user || undefined,
    commandLine: raw.commandLine || undefined,
    containerName: raw.containerName || undefined,
    systemdUnit: raw.systemdUnit || undefined,
  }
}

function normalizeHostProcess(raw: HostProcess): HostProcess {
  return {
    ...raw,
    cpuPct: nullableNumber(raw.cpuPct),
    memPct: nullableNumber(raw.memPct),
    rssMb: nullableNumber(raw.rssMb),
    vszMb: nullableNumber(raw.vszMb),
    threads: typeof raw.threads === 'number' && Number.isFinite(raw.threads) ? raw.threads : 1,
    elapsedSec:
      typeof raw.elapsedSec === 'number' && Number.isFinite(raw.elapsedSec) ? raw.elapsedSec : 0,
    commandLine: raw.commandLine ?? '',
    listeningPorts: Array.isArray(raw.listeningPorts) ? raw.listeningPorts : [],
    systemdUnit: raw.systemdUnit || undefined,
    containerName: raw.containerName || undefined,
    isKernelThread: Boolean(raw.isKernelThread),
    protected: Boolean(raw.protected),
    protectedReason: raw.protectedReason || undefined,
  }
}

function normalizeHostProcessChild(raw: HostProcessChild): HostProcessChild {
  return {
    ...raw,
    cpuPct: nullableNumber(raw.cpuPct),
    rssMb: nullableNumber(raw.rssMb),
  }
}

function normalizeHostDetail(raw: ApiHostDetailBundle): ApiHostDetailBundle {
  return {
    hostId: raw.hostId,
    host: raw.host ? normalizeServerNode(raw.host) : undefined,
    sampleHistory: Array.isArray(raw.sampleHistory)
      ? raw.sampleHistory.map(normalizeSamplePoint)
      : [],
    systemdUnits: Array.isArray(raw.systemdUnits)
      ? raw.systemdUnits.map(normalizeSystemdUnit)
      : [],
    disks: Array.isArray(raw.disks) ? raw.disks.map(normalizeDiskMount) : [],
    dockerContainers: Array.isArray(raw.dockerContainers)
      ? raw.dockerContainers.map(normalizeDockerContainer)
      : [],
    listeningPorts: Array.isArray(raw.listeningPorts)
      ? raw.listeningPorts.map(normalizeListeningPort)
      : [],
    firewallRules: Array.isArray(raw.firewallRules)
      ? (raw.firewallRules as FirewallRule[])
      : [],
    nginxSites: Array.isArray(raw.nginxSites) ? raw.nginxSites.map(normalizeNginxSite) : [],
    sshKeys: Array.isArray(raw.sshKeys) ? (raw.sshKeys as SshKey[]) : [],
    sshPolicy: normalizeSshPolicy(raw.sshPolicy),
    processes: Array.isArray(raw.processes) ? raw.processes.map(normalizeHostProcess) : undefined,
    collectorStatus: normalizeCollectorStatus(raw.collectorStatus),
    auditLogs: Array.isArray(raw.auditLogs) ? raw.auditLogs : undefined,
  }
}

function normalizeDeploymentInstance(raw: DeploymentInstance): DeploymentInstance {
  return {
    ...raw,
    managedBy: raw.managedBy || undefined,
    providerMeta:
      raw.providerMeta && typeof raw.providerMeta === 'object' ? raw.providerMeta : undefined,
  }
}

function normalizeBusinessService(raw: BusinessService): BusinessService {
  return {
    ...raw,
    instances: Array.isArray(raw.instances)
      ? raw.instances.map(normalizeDeploymentInstance)
      : [],
    linkedEndpointIds: Array.isArray(raw.linkedEndpointIds) ? raw.linkedEndpointIds : [],
    entryCheck: {
      ...raw.entryCheck,
      httpCode: nullableNumber(raw.entryCheck?.httpCode),
      latencyMs: nullableNumber(raw.entryCheck?.latencyMs),
    },
  }
}

function normalizeRegisteredDomain(raw: RegisteredDomain): RegisteredDomain {
  return {
    ...raw,
    nameservers: Array.isArray(raw.nameservers) ? raw.nameservers : [],
    recordCount: typeof raw.recordCount === 'number' && Number.isFinite(raw.recordCount) ? raw.recordCount : undefined,
  }
}

function normalizeDnsRecord(raw: DNSRecord): DNSRecord {
  return {
    ...raw,
    ttl: typeof raw.ttl === 'number' && Number.isFinite(raw.ttl) ? raw.ttl : 600,
    proxied: typeof raw.proxied === 'boolean' ? raw.proxied : null,
    priority: nullableNumber(raw.priority),
  }
}

function normalizeDnsProviderAccount(raw: DNSProviderAccountDTO): DNSProviderAccountDTO {
  return {
    ...raw,
    enabled: raw.enabled !== false,
    secretsMasked:
      raw.secretsMasked && typeof raw.secretsMasked === 'object' ? raw.secretsMasked : {},
    lastTestOk: typeof raw.lastTestOk === 'boolean' ? raw.lastTestOk : null,
    domainCount: typeof raw.domainCount === 'number' && Number.isFinite(raw.domainCount) ? raw.domainCount : 0,
  }
}

const VALID_ENDPOINT_DNS_STATUSES = new Set<EndpointDnsStatus>([
  'matched',
  'proxied',
  'origin_exposed',
  'unverified',
  'mismatch',
  'unresolved',
  'unknown',
])

function normalizeEndpointDnsStatus(raw: unknown): EndpointDnsStatus | undefined {
  if (typeof raw !== 'string') return undefined
  const v = raw.trim().toLowerCase() as EndpointDnsStatus
  return VALID_ENDPOINT_DNS_STATUSES.has(v) ? v : undefined
}

function normalizeHostnameEndpoint(raw: HostnameEndpoint): HostnameEndpoint {
  return {
    ...raw,
    observedValue: raw.observedValue ?? null,
    dnsStatus: normalizeEndpointDnsStatus(raw.dnsStatus),
    proxied: Boolean(raw.proxied),
    tlsExpiresAt: raw.tlsExpiresAt ?? null,
    tlsDaysLeft: nullableNumber(raw.tlsDaysLeft),
    httpStatus: nullableNumber(raw.httpStatus),
    httpLatencyMs: nullableNumber(raw.httpLatencyMs),
  }
}

function normalizeBtProject(raw: BtProject): BtProject {
  return {
    ...raw,
    domains: Array.isArray(raw.domains) ? raw.domains : [],
  }
}

function normalizeBtOverview(raw: BtPanelOverview): BtPanelOverview {
  return {
    binding: raw.binding,
    system: raw.system
      ? {
          ...raw.system,
          memTotalMb: nullableNumber(raw.system.memTotalMb),
          memRealUsedMb: nullableNumber(raw.system.memRealUsedMb),
        }
      : null,
    sites: Array.isArray(raw.sites) ? raw.sites : [],
    projects: Array.isArray(raw.projects) ? raw.projects.map(normalizeBtProject) : [],
    firewallRules: Array.isArray(raw.firewallRules) ? raw.firewallRules : [],
    crontabs: Array.isArray(raw.crontabs) ? raw.crontabs : [],
    databases: Array.isArray(raw.databases) ? raw.databases : [],
    fetchedAt: raw.fetchedAt ?? '',
    warnings: Array.isArray(raw.warnings) ? raw.warnings : [],
  }
}

async function requestJson<T>(
  path: string,
  options: RequestJsonOptions = {},
): Promise<{ status: number; data: T }> {
  return requestJsonWithStatus<T>(`${API_BASE}${path}`, options)
}

function normalizeOnboardingStatus(
  raw: Partial<OnboardingStatusResponse> | null | undefined,
): OnboardingStatusResponse {
  const src = raw?.adminKeySource
  const adminKeySource: OnboardingAdminKeySource =
    src === 'db' || src === 'env' || src === 'none' ? src : 'env'
  const stepNum =
    typeof raw?.currentStep === 'number' && Number.isFinite(raw.currentStep)
      ? Math.min(4, Math.max(1, Math.round(raw.currentStep)))
      : 1
  return {
    completed: Boolean(raw?.completed),
    completedAt: typeof raw?.completedAt === 'string' && raw.completedAt ? raw.completedAt : null,
    currentStep: stepNum,
    probeServerUrl: typeof raw?.probeServerUrl === 'string' ? raw.probeServerUrl : '',
    envProbeServerUrl: typeof raw?.envProbeServerUrl === 'string' ? raw.envProbeServerUrl : '',
    probeServerUrlIsPlaceholder: Boolean(raw?.probeServerUrlIsPlaceholder),
    adminKeySource,
    adminKeyUpdatedAt:
      typeof raw?.adminKeyUpdatedAt === 'string' && raw.adminKeyUpdatedAt
        ? raw.adminKeyUpdatedAt
        : null,
    skippedSteps: Array.isArray(raw?.skippedSteps)
      ? raw.skippedSteps.filter((s): s is string => typeof s === 'string' && s.trim().length > 0)
      : [],
    hostCount:
      typeof raw?.hostCount === 'number' && Number.isFinite(raw.hostCount) ? raw.hostCount : 0,
    onlineHostCount:
      typeof raw?.onlineHostCount === 'number' && Number.isFinite(raw.onlineHostCount)
        ? raw.onlineHostCount
        : 0,
    masterSshPubkey: typeof raw?.masterSshPubkey === 'string' ? raw.masterSshPubkey : '',
    checks: {
      database: Boolean(raw?.checks?.database),
      masterSshKey: Boolean(raw?.checks?.masterSshKey),
      claudeRunner: Boolean(raw?.checks?.claudeRunner),
    },
    updatedAt: typeof raw?.updatedAt === 'string' ? raw.updatedAt : '',
  }
}

export const ohpApi = {
  async getOnboardingStatus(): Promise<OnboardingStatusResponse> {
    const { data } = await requestJson<OnboardingStatusResponse>('/onboarding/status', {
      timeoutMs: 12_000,
    })
    return normalizeOnboardingStatus(data)
  },

  async updateOnboardingConfig(
    payload: UpdateOnboardingConfigRequest,
  ): Promise<OnboardingStatusResponse> {
    const { data } = await requestJson<OnboardingStatusResponse>('/onboarding/config', {
      method: 'PUT',
      body: JSON.stringify(payload),
      timeoutMs: 15_000,
    })
    return normalizeOnboardingStatus(data)
  },

  async completeOnboarding(
    payload?: CompleteOnboardingRequest,
  ): Promise<OnboardingStatusResponse> {
    const { data } = await requestJson<OnboardingStatusResponse>('/onboarding/complete', {
      method: 'POST',
      body: JSON.stringify(payload ?? {}),
      timeoutMs: 15_000,
    })
    return normalizeOnboardingStatus(data)
  },

  async reopenOnboarding(): Promise<OnboardingStatusResponse> {
    const { data } = await requestJson<OnboardingStatusResponse>('/onboarding/reopen', {
      method: 'POST',
      body: JSON.stringify({}),
      timeoutMs: 15_000,
    })
    return normalizeOnboardingStatus(data)
  },
  async getAuthStatus(): Promise<AuthStatusResponse> {
    const { data } = await requestJson<AuthStatusResponse>('/auth/status')
    return {
      authEnabled: Boolean(data?.authEnabled),
      authenticated: Boolean(data?.authenticated),
      expiresAt: data?.expiresAt,
    }
  },

  async loginWithKey(key: string): Promise<AuthLoginResponse> {
    const { data } = await requestJson<AuthLoginResponse>('/auth/login', {
      method: 'POST',
      body: JSON.stringify({ key }),
    })
    return data
  },

  async logout(): Promise<void> {
    await requestJson<{ ok: boolean }>('/auth/logout', {
      method: 'POST',
    })
  },

  async getHealth(): Promise<HealthResponse> {
    const { data } = await requestJson<HealthResponse>('/health', {
      acceptStatuses: [503],
    })
    return data
  },

  async listHosts(): Promise<ServerNode[]> {
    const { data } = await requestJson<ServerNode[]>('/hosts')
    return Array.isArray(data) ? data.map(normalizeServerNode) : []
  },

  async getHostDetail(hostId: string, historyLimit = 60): Promise<ApiHostDetailBundle> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<ApiHostDetailBundle>(
      `/hosts/${encoded}/detail?historyLimit=${historyLimit}`,
    )
    return normalizeHostDetail(data)
  },

  async postHostAction(
    hostId: string,
    payload: HostActionRequest,
  ): Promise<HostActionResponse> {
    const encoded = encodeURIComponent(hostId)
    const timeoutMs =
      payload.actionCode === 'docker_update' || payload.actionCode === 'docker_compose_update'
        ? 120_000
        : payload.actionCode === 'docker_compose_restart'
          ? 60_000
          : 30_000
    const { status, data } = await requestJson<HostActionResponse>(
      `/hosts/${encoded}/actions`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
        timeoutMs,
        // 409 Conflict = disconnected host blocked with persisted audit log
        // 400 Bad Request = confirmation gate blocked with persisted audit log
        // 500 = command failed with persisted failed audit log + output
        acceptStatuses: [409, 400, 500],
      },
    )
    if (!data || typeof data !== 'object' || !('auditLog' in data)) {
      throw new ApiError(
        (data as { error?: string } | null)?.error ?? `主机操作请求失败（状态码 ${status}）`,
        status,
        data,
      )
    }
    return {
      ...data,
      httpStatus: status,
    }
  },

  async getSystemdUnitFile(hostId: string, unit: string): Promise<SystemdUnitFileResponse> {
    const encodedHost = encodeURIComponent(hostId)
    const encodedUnit = encodeURIComponent(unit)
    const { data } = await requestJson<SystemdUnitFileResponse>(
      `/hosts/${encodedHost}/systemd/${encodedUnit}/file`,
    )
    return data
  },

  async updateSystemdUnitFile(
    hostId: string,
    unit: string,
    payload: UpdateSystemdUnitFileRequest,
  ): Promise<UpdateSystemdUnitFileResponse> {
    const encodedHost = encodeURIComponent(hostId)
    const encodedUnit = encodeURIComponent(unit)
    const { status, data } = await requestJson<UpdateSystemdUnitFileResponse>(
      `/hosts/${encodedHost}/systemd/${encodedUnit}/file`,
      {
        method: 'PUT',
        body: JSON.stringify(payload),
        timeoutMs: 60_000,
        acceptStatuses: [409, 400, 500],
      },
    )
    if (!data || typeof data !== 'object' || !('auditLog' in data)) {
      throw new ApiError(
        (data as { error?: string } | null)?.error ?? `保存 systemd 单元文件失败（状态码 ${status}）`,
        status,
        data,
      )
    }
    return {
      ...data,
      httpStatus: status,
    }
  },

  async listPlugins(): Promise<ApiPluginConfig[]> {
    const { data } = await requestJson<ApiPluginConfig[]>('/plugins')
    return Array.isArray(data) ? data : []
  },

  async patchPlugin(
    pluginId: PluginId,
    payload: PatchPluginRequest,
  ): Promise<ApiPluginConfig> {
    const encoded = encodeURIComponent(pluginId)
    const { data } = await requestJson<ApiPluginConfig>(`/plugins/${encoded}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    })
    return data
  },

  async listAudit(params?: { hostId?: string; limit?: number }): Promise<AuditLogEntry[]> {
    const query = new URLSearchParams()
    if (params?.hostId) query.set('hostId', params.hostId)
    if (params?.limit) query.set('limit', String(params.limit))
    const qs = query.toString()
    const { data } = await requestJson<AuditLogEntry[]>(`/audit${qs ? `?${qs}` : ''}`)
    return Array.isArray(data) ? data : []
  },

  async listServices(): Promise<ServicesResponse> {
    const { data } = await requestJson<ServicesResponse>('/services')
    return {
      projects: Array.isArray(data?.projects) ? data.projects : [],
      services: Array.isArray(data?.services)
        ? data.services.map(normalizeBusinessService)
        : [],
    }
  },

  async listDomains(): Promise<DomainsResponse> {
    const { data } = await requestJson<DomainsResponse>('/domains')
    return {
      domains: Array.isArray(data?.domains)
        ? data.domains.map(normalizeRegisteredDomain)
        : [],
      endpoints: Array.isArray(data?.endpoints)
        ? data.endpoints.map(normalizeHostnameEndpoint)
        : [],
    }
  },

  async getBtBinding(hostId: string): Promise<BtPanelBinding> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<BtPanelBinding>(`/hosts/${encoded}/bt/binding`)
    return data
  },

  async saveBtBinding(
    hostId: string,
    payload: UpsertBtBindingRequest,
  ): Promise<BtPanelBinding> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<BtPanelBinding>(`/hosts/${encoded}/bt/binding`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    })
    return data
  },

  async deleteBtBinding(hostId: string, actor?: string): Promise<void> {
    const encoded = encodeURIComponent(hostId)
    await requestJson<unknown>(`/hosts/${encoded}/bt/binding`, {
      method: 'DELETE',
      ...(actor ? { body: JSON.stringify({ actor }) } : {}),
    })
  },

  async testBtConnection(
    hostId: string,
    payload?: BtTestConnectionRequest,
  ): Promise<BtTestConnectionResponse> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<BtTestConnectionResponse>(`/hosts/${encoded}/bt/test`, {
      method: 'POST',
      body: JSON.stringify(payload ?? {}),
      timeoutMs: 12_000,
    })
    return data
  },

  async getBtOverview(hostId: string): Promise<BtPanelOverview> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<BtPanelOverview>(`/hosts/${encoded}/bt/overview`, {
      timeoutMs: 20_000,
    })
    return normalizeBtOverview(data)
  },

  async getBtProjectLogs(
    hostId: string,
    projectName: string,
    projectType = 'Node',
    tail = 100,
  ): Promise<BtProjectLogsResponse> {
    const encodedHost = encodeURIComponent(hostId)
    const encodedName = encodeURIComponent(projectName)
    const qs = new URLSearchParams({
      type: projectType || 'Node',
      tail: String(tail),
    }).toString()
    const { data } = await requestJson<BtProjectLogsResponse>(
      `/hosts/${encodedHost}/bt/projects/${encodedName}/logs?${qs}`,
      { timeoutMs: 15_000 },
    )
    return {
      ...data,
      lines: Array.isArray(data?.lines) ? data.lines : [],
    }
  },

  async discoverHostAssets(hostId: string, actor?: string): Promise<DiscoverySyncResponse> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<DiscoverySyncResponse>(`/hosts/${encoded}/discover`, {
      method: 'POST',
      body: JSON.stringify(actor ? { actor } : {}),
      timeoutMs: 30_000,
    })
    return {
      ...data,
      warnings: Array.isArray(data?.warnings) ? data.warnings : [],
    }
  },

  async runBtAction(
    hostId: string,
    payload: BtPanelActionRequest,
  ): Promise<BtPanelActionResponse> {
    const encoded = encodeURIComponent(hostId)
    const { status, data } = await requestJson<BtPanelActionResponse>(
      `/hosts/${encoded}/bt/actions`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
        timeoutMs: 30_000,
        acceptStatuses: [409, 400, 500, 502],
      },
    )
    if (!data || typeof data !== 'object' || !('auditLog' in data)) {
      throw new ApiError(
        (data as { error?: string } | null)?.error ?? `宝塔面板操作失败（状态码 ${status}）`,
        status,
        data,
      )
    }
    return {
      ...data,
      httpStatus: status,
    }
  },

  async getDockerLogs(
    hostId: string,
    container: string,
    tail = 100,
  ): Promise<DockerLogsResponse> {
    const encodedHost = encodeURIComponent(hostId)
    const encodedName = encodeURIComponent(container)
    const { data } = await requestJson<DockerLogsResponse>(
      `/hosts/${encodedHost}/docker/${encodedName}/logs?tail=${tail}`,
      { timeoutMs: 12_000 },
    )
    return {
      ...data,
      lines: Array.isArray(data?.lines) ? data.lines : [],
    }
  },

  async getDockerInspect(
    hostId: string,
    container: string,
  ): Promise<DockerInspectSummary> {
    const encodedHost = encodeURIComponent(hostId)
    const encodedName = encodeURIComponent(container)
    const { data } = await requestJson<DockerInspectSummary>(
      `/hosts/${encodedHost}/docker/${encodedName}/inspect`,
      { timeoutMs: 12_000 },
    )
    return {
      ...data,
      networks: Array.isArray(data?.networks) ? data.networks : [],
      ports: Array.isArray(data?.ports) ? data.ports : [],
      mounts: Array.isArray(data?.mounts) ? data.mounts : [],
      envKeys: Array.isArray(data?.envKeys) ? data.envKeys : [],
      composeConfigFiles: Array.isArray(data?.composeConfigFiles) ? data.composeConfigFiles : [],
    }
  },

  async getComposeFile(hostId: string, project: string): Promise<ComposeFileResponse> {
    const encodedHost = encodeURIComponent(hostId)
    const qs = new URLSearchParams({ project }).toString()
    const { data } = await requestJson<ComposeFileResponse>(
      `/hosts/${encodedHost}/docker/compose/file?${qs}`,
    )
    return data
  },

  async updateComposeFile(
    hostId: string,
    project: string,
    payload: UpdateComposeFileRequest,
  ): Promise<UpdateComposeFileResponse> {
    const encodedHost = encodeURIComponent(hostId)
    const qs = new URLSearchParams({ project }).toString()
    const { status, data } = await requestJson<UpdateComposeFileResponse>(
      `/hosts/${encodedHost}/docker/compose/file?${qs}`,
      {
        method: 'PUT',
        body: JSON.stringify(payload),
        timeoutMs: payload.applyUp ? 120_000 : 30_000,
        acceptStatuses: [409, 400, 500, 502],
      },
    )
    if (!data || typeof data !== 'object' || !('auditLog' in data)) {
      throw new ApiError(
        (data as { error?: string } | null)?.error ?? `保存 Compose 配置失败（状态码 ${status}）`,
        status,
        data,
      )
    }
    return {
      ...data,
      httpStatus: status,
    }
  },

  async getKernelInfo(): Promise<KernelInfoResponse> {
    const { data } = await requestJson<KernelInfoResponse>('/kernel/info')
    return {
      ...data,
      availableArtifacts: Array.isArray(data?.availableArtifacts)
        ? data.availableArtifacts
        : [],
      metricRetentionDays: typeof data?.metricRetentionDays === 'number' ? data.metricRetentionDays : 30,
      metricRetentionSource: data?.metricRetentionSource || 'env',
      envMetricRetentionDays: typeof data?.envMetricRetentionDays === 'number' ? data.envMetricRetentionDays : 30,
      databaseSizeBytes: typeof data?.databaseSizeBytes === 'number' ? data.databaseSizeBytes : 0,
      metricTableSizeBytes: typeof data?.metricTableSizeBytes === 'number' ? data.metricTableSizeBytes : 0,
      metricSnapshotRows: typeof data?.metricSnapshotRows === 'number' ? data.metricSnapshotRows : 0,
    }
  },

  async updateMetricRetention(
    retentionDays: number,
    actor = 'admin',
  ): Promise<UpdateMetricRetentionResponse> {
    const { data } = await requestJson<UpdateMetricRetentionResponse>('/system/metrics/retention', {
      method: 'PUT',
      body: JSON.stringify({ retentionDays, actor }),
    })
    return data
  },

  async pruneMetricSnapshots(
    viaConfirmation: boolean,
    actor = 'admin',
  ): Promise<PruneMetricSnapshotsResponse> {
    const { data } = await requestJson<PruneMetricSnapshotsResponse>('/system/metrics/prune', {
      method: 'POST',
      body: JSON.stringify({ viaConfirmation, actor }),
      timeoutMs: 65_000,
    })
    return data
  },

  async registerHost(payload: RegisterHostRequest): Promise<RegisterHostResponse> {
    const { data } = await requestJson<RegisterHostResponse>('/hosts/register', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    return data
  },

  async updateHost(hostId: string, payload: UpdateHostRequest): Promise<ServerNode> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<ServerNode>(`/hosts/${encoded}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    })
    return normalizeServerNode(data)
  },

  async listHostCredentials(hostId: string): Promise<HostCredentialSummary[]> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<HostCredentialSummary[]>(`/hosts/${encoded}/credentials`)
    return Array.isArray(data) ? data : []
  },

  async rotateHostCredential(
    hostId: string,
    payload: RotateCredentialRequest,
  ): Promise<RotateCredentialResponse> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<RotateCredentialResponse>(
      `/hosts/${encoded}/credentials/rotate`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
      },
    )
    return data
  },

  async revokeHostCredential(
    hostId: string,
    credentialId: string,
    actor?: string,
  ): Promise<void> {
    const encodedHost = encodeURIComponent(hostId)
    const encodedCred = encodeURIComponent(credentialId)
    await requestJson<unknown>(`/hosts/${encodedHost}/credentials/${encodedCred}/revoke`, {
      method: 'POST',
      body: JSON.stringify(actor ? { actor } : {}),
    })
  },

  async getHostSshConfig(hostId: string): Promise<HostSSHConfig> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<HostSSHConfig>(`/hosts/${encoded}/ssh-config`)
    return data
  },

  async saveHostSshConfig(
    hostId: string,
    payload: UpsertHostSSHConfigRequest,
  ): Promise<HostSSHConfig> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<HostSSHConfig>(`/hosts/${encoded}/ssh-config`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    })
    return data
  },

  async testHostSsh(
    hostId: string,
    overrides?: TestHostSSHRequest,
  ): Promise<TestHostSSHResponse> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<TestHostSSHResponse>(
      `/hosts/${encoded}/ssh-config/test`,
      {
        method: 'POST',
        body: JSON.stringify(overrides ?? {}),
        timeoutMs: 20_000,
      },
    )
    return data
  },

  async remoteInstallProbe(
    hostId: string,
    payload: RemoteInstallProbeRequest,
  ): Promise<RemoteInstallProbeResponse> {
    const encoded = encodeURIComponent(hostId)
    const { status, data } = await requestJson<RemoteInstallProbeResponse>(
      `/hosts/${encoded}/probe/remote-install`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
        timeoutMs: 120_000,
        acceptStatuses: [400, 500, 502],
      },
    )
    if (!data || typeof data !== 'object' || !('ok' in data)) {
      throw new ApiError(
        (data as { error?: string; message?: string } | null)?.message ??
          (data as { error?: string } | null)?.error ??
          `远程安装探针失败（状态码 ${status}）`,
        status,
        data,
      )
    }
    return data
  },

  async getPluginSettings(
    pluginId: string,
    hostId?: string,
  ): Promise<PluginSettingDTO> {
    const encoded = encodeURIComponent(pluginId)
    const scope = hostId?.trim() || ''
    const qs = scope ? `?${new URLSearchParams({ hostId: scope }).toString()}` : ''
    const { data } = await requestJson<PluginSettingsDTO>(`/plugins/${encoded}/settings${qs}`)
    return {
      pluginId: data?.pluginId ?? pluginId,
      scopeHostId: data?.scopeHostId || scope || 'global',
      configured: Boolean(data?.configured),
      settings:
        data?.settings && typeof data.settings === 'object' && !Array.isArray(data.settings)
          ? data.settings
          : {},
      config: data?.config && typeof data.config === 'object' ? data.config : {},
      secretsMasked:
        data?.secretsMasked && typeof data.secretsMasked === 'object'
          ? data.secretsMasked
          : {},
      updatedBy: data?.updatedBy ?? '',
      updatedAt: data?.updatedAt ?? '',
    }
  },

  async savePluginSettings(
    pluginId: string,
    payload: UpdatePluginSettingsRequest | UpsertPluginSettingRequest,
    hostId?: string,
  ): Promise<PluginSettingDTO> {
    const encoded = encodeURIComponent(pluginId)
    const scope = hostId?.trim() || ''
    const qs = scope ? `?${new URLSearchParams({ hostId: scope }).toString()}` : ''
    const { data } = await requestJson<PluginSettingsDTO>(`/plugins/${encoded}/settings${qs}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    })
    return {
      pluginId: data?.pluginId ?? pluginId,
      scopeHostId: data?.scopeHostId || scope || 'global',
      configured: Boolean(data?.configured),
      settings:
        data?.settings && typeof data.settings === 'object' && !Array.isArray(data.settings)
          ? data.settings
          : {},
      config: data?.config && typeof data.config === 'object' ? data.config : {},
      secretsMasked:
        data?.secretsMasked && typeof data.secretsMasked === 'object'
          ? data.secretsMasked
          : {},
      updatedBy: data?.updatedBy ?? '',
      updatedAt: data?.updatedAt ?? '',
    }
  },

  async deletePluginSettings(
    pluginId: string,
    options?: { hostId?: string; actor?: string },
  ): Promise<DeletePluginSettingsResponse> {
    const encoded = encodeURIComponent(pluginId)
    const scope = options?.hostId?.trim() || ''
    const qs = scope ? `?${new URLSearchParams({ hostId: scope }).toString()}` : ''
    const { data } = await requestJson<DeletePluginSettingsResponse>(
      `/plugins/${encoded}/settings${qs}`,
      {
        method: 'DELETE',
        ...(options?.actor ? { body: JSON.stringify({ actor: options.actor }) } : {}),
      },
    )
    return {
      deleted: Boolean(data?.deleted),
      pluginId: data?.pluginId ?? pluginId,
      scopeHostId: data?.scopeHostId || scope || 'global',
    }
  },

  async listDnsAccounts(): Promise<DNSProviderAccountDTO[]> {
    const { data } = await requestJson<DNSProviderAccountsPayload>('/domains/accounts')
    return Array.isArray(data?.accounts) ? data.accounts.map(normalizeDnsProviderAccount) : []
  },

  async createDnsAccount(
    payload: UpsertDNSProviderAccountRequest,
  ): Promise<DNSProviderAccountMutationResponse> {
    const { data } = await requestJson<DNSProviderAccountMutationResponse>('/domains/accounts', {
      method: 'POST',
      body: JSON.stringify(payload),
      timeoutMs: 20_000,
    })
    return {
      ...data,
      account: data?.account ? normalizeDnsProviderAccount(data.account) : undefined,
    }
  },

  async updateDnsAccount(
    accountId: string,
    payload: UpsertDNSProviderAccountRequest,
  ): Promise<DNSProviderAccountMutationResponse> {
    const encoded = encodeURIComponent(accountId)
    const { data } = await requestJson<DNSProviderAccountMutationResponse>(
      `/domains/accounts/${encoded}`,
      {
        method: 'PUT',
        body: JSON.stringify(payload),
        timeoutMs: 20_000,
      },
    )
    return {
      ...data,
      account: data?.account ? normalizeDnsProviderAccount(data.account) : undefined,
    }
  },

  async deleteDnsAccount(
    accountId: string,
    payload: DeleteDNSProviderAccountRequest,
  ): Promise<DNSProviderAccountMutationResponse> {
    const encoded = encodeURIComponent(accountId)
    const { data } = await requestJson<DNSProviderAccountMutationResponse>(
      `/domains/accounts/${encoded}`,
      {
        method: 'DELETE',
        body: JSON.stringify(payload),
        timeoutMs: 20_000,
      },
    )
    return data
  },

  async testDnsAccount(
    accountId: string,
    payload?: TestDNSProvidersRequest,
  ): Promise<TestDNSProvidersResponse> {
    const encoded = encodeURIComponent(accountId)
    const { data } = await requestJson<TestDNSProvidersResponse>(
      `/domains/accounts/${encoded}/test`,
      {
        method: 'POST',
        body: JSON.stringify(payload ?? {}),
        timeoutMs: 25_000,
      },
    )
    return {
      ok: Boolean(data?.ok),
      results: Array.isArray(data?.results) ? data.results : [],
    }
  },

  async testDnsProviders(
    payload?: TestDNSProvidersRequest,
  ): Promise<TestDNSProvidersResponse> {
    const { data } = await requestJson<TestDNSProvidersResponse>('/domains/providers/test', {
      method: 'POST',
      body: JSON.stringify(payload ?? {}),
      timeoutMs: 25_000,
    })
    return {
      ok: Boolean(data?.ok),
      results: Array.isArray(data?.results) ? data.results : [],
    }
  },

  async syncDomains(payload?: SyncDomainsRequest): Promise<SyncDomainsResponse> {
    const { data } = await requestJson<SyncDomainsResponse>('/domains/sync', {
      method: 'POST',
      body: JSON.stringify(payload ?? {}),
      timeoutMs: 45_000,
    })
    return {
      ok: Boolean(data?.ok),
      providersSynced: Array.isArray(data?.providersSynced) ? data.providersSynced : [],
      accountsSynced: typeof data?.accountsSynced === 'number' ? data.accountsSynced : undefined,
      domainsSynced: typeof data?.domainsSynced === 'number' ? data.domainsSynced : 0,
      recordsSynced: typeof data?.recordsSynced === 'number' ? data.recordsSynced : 0,
      endpointsUpdated: typeof data?.endpointsUpdated === 'number' ? data.endpointsUpdated : 0,
      warnings: Array.isArray(data?.warnings) ? data.warnings : [],
      auditLog: data?.auditLog,
    }
  },

  async listDomainRecords(
    domainId: string,
    opts?: { live?: boolean },
  ): Promise<DomainDNSRecordsResponse> {
    const encoded = encodeURIComponent(domainId)
    const qs = opts?.live ? '?live=1' : ''
    const { data } = await requestJson<DomainDNSRecordsResponse>(
      `/domains/${encoded}/records${qs}`,
      { timeoutMs: 25_000 },
    )
    return {
      domainId: data?.domainId ?? domainId,
      domain: data?.domain ?? '',
      provider: data?.provider ?? '',
      providerZoneId: data?.providerZoneId ?? '',
      lastSyncedAt: data?.lastSyncedAt,
      records: Array.isArray(data?.records) ? data.records.map(normalizeDnsRecord) : [],
      warnings: Array.isArray(data?.warnings) ? data.warnings : [],
    }
  },

  async createDnsRecord(
    domainId: string,
    payload: UpsertDNSRecordRequest,
  ): Promise<DNSRecordMutationResponse> {
    const encoded = encodeURIComponent(domainId)
    const { data } = await requestJson<DNSRecordMutationResponse>(`/domains/${encoded}/records`, {
      method: 'POST',
      body: JSON.stringify(payload),
      timeoutMs: 20_000,
    })
    return {
      ...data,
      record: data?.record ? normalizeDnsRecord(data.record) : undefined,
    }
  },

  async updateDnsRecord(
    domainId: string,
    recordId: string,
    payload: UpsertDNSRecordRequest,
  ): Promise<DNSRecordMutationResponse> {
    const encodedDom = encodeURIComponent(domainId)
    const encodedRec = encodeURIComponent(recordId)
    const { data } = await requestJson<DNSRecordMutationResponse>(
      `/domains/${encodedDom}/records/${encodedRec}`,
      {
        method: 'PUT',
        body: JSON.stringify(payload),
        timeoutMs: 20_000,
      },
    )
    return {
      ...data,
      record: data?.record ? normalizeDnsRecord(data.record) : undefined,
    }
  },

  async deleteDnsRecord(
    domainId: string,
    recordId: string,
    payload: DeleteDNSRecordRequest,
  ): Promise<DNSRecordMutationResponse> {
    const encodedDom = encodeURIComponent(domainId)
    const encodedRec = encodeURIComponent(recordId)
    const { data } = await requestJson<DNSRecordMutationResponse>(
      `/domains/${encodedDom}/records/${encodedRec}`,
      {
        method: 'DELETE',
        body: JSON.stringify(payload),
        timeoutMs: 20_000,
      },
    )
    return data
  },

  async probeEndpoint(endpointId: string): Promise<ProbeEndpointResponse> {
    const encoded = encodeURIComponent(endpointId)
    const { data } = await requestJson<ProbeEndpointResponse>(
      `/domains/endpoints/${encoded}/probe`,
      {
        method: 'POST',
        body: JSON.stringify({}),
        timeoutMs: 25_000,
      },
    )
    return {
      ok: Boolean(data?.ok),
      endpoint: normalizeHostnameEndpoint(data.endpoint),
      message: data?.message ?? '',
    }
  },

  async getHostProcesses(hostId: string): Promise<HostProcessListResponse> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<HostProcessListResponse>(`/hosts/${encoded}/processes`, {
      timeoutMs: 18_000,
    })
    return {
      hostId: data?.hostId ?? hostId,
      source: data?.source ?? 'live',
      totalCount: data?.totalCount ?? 0,
      runningCount: data?.runningCount ?? 0,
      sleepingCount: data?.sleepingCount ?? 0,
      zombieCount: data?.zombieCount ?? 0,
      stoppedCount: data?.stoppedCount ?? 0,
      processes: Array.isArray(data?.processes) ? data.processes.map(normalizeHostProcess) : [],
      fetchedAt: data?.fetchedAt ?? '',
      notice: data?.notice || undefined,
    }
  },

  async inspectHostProcess(hostId: string, pid: number): Promise<HostProcessDetail> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<HostProcessDetail>(
      `/hosts/${encoded}/processes/${encodeURIComponent(String(pid))}`,
      { timeoutMs: 18_000 },
    )
    return {
      hostId: data?.hostId ?? hostId,
      process: normalizeHostProcess(data.process),
      parentName: data?.parentName || undefined,
      cwd: data?.cwd || undefined,
      exe: data?.exe || undefined,
      cgroup: data?.cgroup || undefined,
      openFds: nullableNumber(data?.openFds),
      envKeys: Array.isArray(data?.envKeys) ? data.envKeys : [],
      children: Array.isArray(data?.children)
        ? data.children.map(normalizeHostProcessChild)
        : [],
      fetchedAt: data?.fetchedAt ?? '',
    }
  },

  async getHostLiveNetwork(hostId: string): Promise<NetworkLiveResponse> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<NetworkLiveResponse>(`/hosts/${encoded}/network/live`, {
      timeoutMs: 15_000,
    })
    return {
      hostId: data?.hostId ?? hostId,
      listeningPorts: Array.isArray(data?.listeningPorts)
        ? data.listeningPorts.map(normalizeListeningPort)
        : [],
      firewallRules: Array.isArray(data?.firewallRules) ? data.firewallRules : [],
      firewallActive: Boolean(data?.firewallActive),
      defaultIncoming: data?.defaultIncoming || undefined,
      defaultOutgoing: data?.defaultOutgoing || undefined,
      source: data?.source ?? 'live',
      fetchedAt: data?.fetchedAt ?? '',
      notice: data?.notice || undefined,
    }
  },

  async getHostTerminalPreflight(hostId: string): Promise<TerminalPreflightResponse> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<TerminalPreflightResponse>(
      `/hosts/${encoded}/terminal/preflight`,
      { timeoutMs: 12_000 },
    )
    return {
      ok: Boolean(data?.ok),
      hostId: data?.hostId ?? hostId,
      hostName: data?.hostName ?? '',
      hostStatus: data?.hostStatus ?? 'online',
      pluginEnabled: Boolean(data?.pluginEnabled),
      sshConfigured: Boolean(data?.sshConfigured),
      sshHost: data?.sshHost ?? '',
      sshPort: typeof data?.sshPort === 'number' && Number.isFinite(data.sshPort) ? data.sshPort : 22,
      sshUser: data?.sshUser ?? 'root',
      keyReady: Boolean(data?.keyReady),
      reason: data?.reason ?? '',
      message: data?.message ?? '',
    }
  },

  buildHostTerminalWsUrl(hostId: string, cols = 100, rows = 32): string {
    return buildHostTerminalWsUrl(hostId, cols, rows)
  },

  async checkSystemUpdates(refresh = false): Promise<SystemUpdateCheckResponse> {
    const qs = refresh ? '?refresh=1' : ''
    const { data } = await requestJson<SystemUpdateCheckResponse>(`/system/update-check${qs}`, {
      timeoutMs: 12_000,
    })
    return {
      currentVersion: data?.currentVersion ?? '',
      latestVersion: data?.latestVersion || undefined,
      latestTag: data?.latestTag || undefined,
      hasUpdate: Boolean(data?.hasUpdate),
      releaseTitle: data?.releaseTitle || undefined,
      releaseUrl: data?.releaseUrl || undefined,
      releaseNotes: data?.releaseNotes || undefined,
      publishedAt: data?.publishedAt || undefined,
      checkedAt: data?.checkedAt ?? '',
      checkDisabled: Boolean(data?.checkDisabled),
      checkError: data?.checkError || undefined,
      canSelfUpgrade: Boolean(data?.canSelfUpgrade),
      selfUpgradeReason: data?.selfUpgradeReason || undefined,
      selfUpgradeHostId: data?.selfUpgradeHostId || undefined,
      selfUpgradeHostName: data?.selfUpgradeHostName || undefined,
      composeWorkdir: data?.composeWorkdir || undefined,
      runningServices: Array.isArray(data?.runningServices) ? data.runningServices : [],
      manualCommand: data?.manualCommand ?? '',
      embeddedProbeVersion: data?.embeddedProbeVersion ?? '',
      outdatedProbeHosts: Array.isArray(data?.outdatedProbeHosts)
        ? (data.outdatedProbeHosts as OutdatedProbeHostDTO[])
        : [],
    }
  },

  async triggerSystemSelfUpgrade(
    payload: SystemSelfUpgradeRequest,
  ): Promise<SystemSelfUpgradeResponse> {
    const { data } = await requestJson<SystemSelfUpgradeResponse>('/system/self-upgrade', {
      method: 'POST',
      body: JSON.stringify(payload),
      timeoutMs: 210_000,
      acceptStatuses: [200, 202, 400],
    })
    return data
  },

  async upgradeHostProbe(
    hostId: string,
    payload: RemoteUpgradeProbeRequest,
  ): Promise<RemoteUpgradeProbeResponse> {
    const encoded = encodeURIComponent(hostId)
    const { data } = await requestJson<RemoteUpgradeProbeResponse>(
      `/hosts/${encoded}/probe/upgrade`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
        timeoutMs: 100_000,
        acceptStatuses: [200, 400],
      },
    )
    return data
  },
}

export function buildHostTerminalWsUrl(hostId: string, cols = 100, rows = 32): string {
  const safeCols = Math.min(500, Math.max(20, Math.round(Number.isFinite(cols) ? cols : 100)))
  const safeRows = Math.min(200, Math.max(5, Math.round(Number.isFinite(rows) ? rows : 32)))
  const encoded = encodeURIComponent(hostId)
  const qs = `cols=${safeCols}&rows=${safeRows}`
  if (typeof window === 'undefined') {
    return `ws://127.0.0.1:5173/api/v1/hosts/${encoded}/terminal/ws?${qs}`
  }
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  return `${proto}//${window.location.host}/api/v1/hosts/${encoded}/terminal/ws?${qs}`
}

export function getHostTerminalPreflight(hostId: string): Promise<TerminalPreflightResponse> {
  return ohpApi.getHostTerminalPreflight(hostId)
}
