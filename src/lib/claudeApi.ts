import {
  ApiError,
  extractErrorMessage,
  handleUnauthorizedStatus,
  requestJson,
  type RequestJsonOptions,
} from '@/lib/http'
import {
  CLAUDE_DEFAULTS,
  type ClaudeAPIFormat,
  type ClaudeApprovalDTO,
  type ClaudeApprovalDecisionResponse,
  type ClaudeAuthHeaderMode,
  type ClaudeBuiltinCommandItem,
  type ClaudeCommandRuleAction,
  type ClaudeCommandRuleDTO,
  type ClaudeCommandRuleTestResult,
  type ClaudeCommandRuleType,
  type ClaudeCommandTestDecision,
  type ClaudeConfigDTO,
  type ClaudeHostPoliciesResponse,
  type ClaudeHostPolicyDTO,
  type ClaudeListModelsRequest,
  type ClaudeListModelsResponse,
  type ClaudeMessageDTO,
  type ClaudeMessageStatus,
  type ClaudeModelInfo,
  type ClaudeOpenWebSshTarget,
  type ClaudePermissionTier,
  type ClaudePermissionsOverviewDTO,
  type ClaudeReadonlyRootItem,
  type ClaudeRuntimeMode,
  type ClaudeScopeType,
  type ClaudeSessionDetailDTO,
  type ClaudeSessionSummaryDTO,
  type ClaudeSessionsListResponse,
  type ClaudeSseContextCompacted,
  type ClaudeSseEvent,
  type ClaudeThinkingEffort,
  type ClaudeToolCallCategory,
  type ClaudeToolCallRecord,
  type ClaudeToolCallStatus,
  type ClaudeToolDomainGroup,
  type ClaudeToolPermissionItem,
  type ClaudeToolPolicyMode,
  type ClaudeToolPolicyUpdateItem,
  type ClaudeToolUIAction,
  type CleanupClaudeSessionsRequest,
  type CleanupClaudeSessionsResponse,
  type CompactClaudeSessionResponse,
  type CreateClaudeCommandRuleRequest,
  type CreateClaudeSessionRequest,
  type SendClaudeMessageRequest,
  type TestClaudeConfigRequest,
  type TestClaudeConfigResponse,
  type ToggleClaudeDebugShellRequest,
  type UpdateClaudeCommandRuleRequest,
  type UpdateClaudeConfigRequest,
  type UpdateClaudeHostPolicyRequest,
  type UpdateClaudeSessionRequest,
} from '@/types/claude'

const CLAUDE_API_BASE = '/api/v1/claude'
const DEFAULT_TIMEOUT_MS = 15_000

/* ============================================================================
 * Safe Normalizers (defensive against null Go slices / optional fields)
 * ========================================================================== */

function normalizeThinkingEffort(raw: unknown): ClaudeThinkingEffort {
  if (raw === 'off' || raw === 'low' || raw === 'medium' || raw === 'high' || raw === 'max') {
    return raw
  }
  return 'medium'
}

function normalizeAuthHeaderMode(raw: unknown): ClaudeAuthHeaderMode {
  return raw === 'bearer' ? 'bearer' : 'x-api-key'
}

function normalizeRuntimeMode(raw: unknown): ClaudeRuntimeMode {
  return raw === 'direct-api' ? 'direct-api' : 'claude-code'
}

function normalizeApiFormat(raw: unknown): ClaudeAPIFormat {
  return raw === 'openai' ? 'openai' : 'anthropic'
}

function normalizePermissionTier(raw: unknown): ClaudePermissionTier {
  if (
    raw === 'disabled' ||
    raw === 'read_only' ||
    raw === 'confirm_write' ||
    raw === 'full_access'
  ) {
    return raw
  }
  return 'read_only'
}

function normalizeScopeType(raw: unknown): ClaudeScopeType {
  if (raw === 'host' || raw === 'service' || raw === 'domain') return raw
  return 'global'
}

function normalizeToolCategory(raw: unknown): ClaudeToolCallCategory {
  if (raw === 'write' || raw === 'debug') return raw
  return 'read'
}

function normalizeToolStatus(raw: unknown): ClaudeToolCallStatus {
  if (
    raw === 'running' ||
    raw === 'pending_approval' ||
    raw === 'success' ||
    raw === 'rejected' ||
    raw === 'blocked' ||
    raw === 'error'
  ) {
    return raw
  }
  return 'running'
}

function normalizeMessageStatus(raw: unknown): ClaudeMessageStatus {
  if (raw === 'streaming' || raw === 'done' || raw === 'cancelled' || raw === 'error') {
    return raw
  }
  return 'done'
}

export function normalizeClaudeConfig(raw: Partial<ClaudeConfigDTO> | null | undefined): ClaudeConfigDTO {
  return {
    configured: Boolean(raw?.configured),
    runtimeMode: normalizeRuntimeMode(raw?.runtimeMode),
    apiFormat: normalizeApiFormat(raw?.apiFormat),
    runnerOnline: Boolean(raw?.runnerOnline),
    runnerCliVersion:
      typeof raw?.runnerCliVersion === 'string' && raw.runnerCliVersion.trim()
        ? raw.runnerCliVersion.trim()
        : undefined,
    baseUrl: typeof raw?.baseUrl === 'string' && raw.baseUrl ? raw.baseUrl : CLAUDE_DEFAULTS.baseUrl,
    apiKeyMasked: typeof raw?.apiKeyMasked === 'string' ? raw.apiKeyMasked : '',
    hasApiKey: Boolean(raw?.hasApiKey),
    authHeaderMode: normalizeAuthHeaderMode(raw?.authHeaderMode),
    defaultModel:
      typeof raw?.defaultModel === 'string'
        ? raw.defaultModel.trim()
        : '',
    customModels: Array.isArray(raw?.customModels)
      ? raw.customModels.filter((m): m is string => typeof m === 'string' && m.trim().length > 0)
      : [],
    thinkingEffort: normalizeThinkingEffort(raw?.thinkingEffort),
    showThinking: raw?.showThinking !== false,
    maxTokens:
      typeof raw?.maxTokens === 'number' && Number.isFinite(raw.maxTokens)
        ? raw.maxTokens
        : CLAUDE_DEFAULTS.maxTokens,
    maxToolSteps:
      typeof raw?.maxToolSteps === 'number' && Number.isFinite(raw.maxToolSteps)
        ? raw.maxToolSteps
        : CLAUDE_DEFAULTS.maxToolSteps,
    timeoutSec:
      typeof raw?.timeoutSec === 'number' && Number.isFinite(raw.timeoutSec)
        ? raw.timeoutSec
        : CLAUDE_DEFAULTS.timeoutSec,
    customSystemPrompt: typeof raw?.customSystemPrompt === 'string' ? raw.customSystemPrompt : '',
    kernelSystemPrompt: typeof raw?.kernelSystemPrompt === 'string' ? raw.kernelSystemPrompt : '',
    globalWriteKillSwitch: Boolean(raw?.globalWriteKillSwitch),
    updatedAt: typeof raw?.updatedAt === 'string' ? raw.updatedAt : undefined,
  }
}

export function normalizeHostPolicy(
  raw: Partial<ClaudeHostPolicyDTO> | null | undefined,
): ClaudeHostPolicyDTO {
  return {
    hostId: typeof raw?.hostId === 'string' ? raw.hostId : '',
    hostName: typeof raw?.hostName === 'string' ? raw.hostName : '',
    hostStatus: typeof raw?.hostStatus === 'string' ? raw.hostStatus : 'unknown',
    permissionTier: normalizePermissionTier(raw?.permissionTier),
    debugShellEnabled: Boolean(raw?.debugShellEnabled),
    debugShellActive: Boolean(raw?.debugShellActive),
    debugShellExpiresAt:
      typeof raw?.debugShellExpiresAt === 'string' && raw.debugShellExpiresAt
        ? raw.debugShellExpiresAt
        : undefined,
    debugShellRemainingSec:
      typeof raw?.debugShellRemainingSec === 'number' && Number.isFinite(raw.debugShellRemainingSec)
        ? Math.max(0, Math.floor(raw.debugShellRemainingSec))
        : 0,
    hostNote: typeof raw?.hostNote === 'string' ? raw.hostNote : '',
    updatedAt: typeof raw?.updatedAt === 'string' ? raw.updatedAt : undefined,
  }
}

function normalizeToolUIAction(
  raw: Partial<ClaudeToolUIAction> | null | undefined,
): ClaudeToolUIAction | undefined {
  if (!raw || raw.type !== 'open_web_ssh') return undefined
  const targets: ClaudeOpenWebSshTarget[] = Array.isArray(raw.targets)
    ? raw.targets
        .filter((t): t is ClaudeOpenWebSshTarget => Boolean(t && typeof t.hostId === 'string' && t.hostId))
        .map((t) => ({
          hostId: t.hostId,
          hostName: typeof t.hostName === 'string' && t.hostName ? t.hostName : t.hostId,
          hostStatus: typeof t.hostStatus === 'string' ? t.hostStatus : 'unknown',
          ready: Boolean(t.ready),
          sshTarget: typeof t.sshTarget === 'string' && t.sshTarget ? t.sshTarget : undefined,
          routePath: typeof t.routePath === 'string' && t.routePath ? t.routePath : undefined,
          reason: typeof t.reason === 'string' && t.reason ? t.reason : undefined,
          reasonLabel: typeof t.reasonLabel === 'string' && t.reasonLabel ? t.reasonLabel : undefined,
        }))
    : []
  return {
    type: 'open_web_ssh',
    webSshPluginEnabled: raw.webSshPluginEnabled !== false,
    initialCommand:
      typeof raw.initialCommand === 'string' && raw.initialCommand.trim()
        ? raw.initialCommand.trim()
        : undefined,
    targets,
  }
}

export function normalizeToolCall(
  raw: Partial<ClaudeToolCallRecord> | null | undefined,
): ClaudeToolCallRecord {
  const execMode = raw?.executionMode
  return {
    id: typeof raw?.id === 'string' ? raw.id : '',
    toolName: typeof raw?.toolName === 'string' ? raw.toolName : '',
    category: normalizeToolCategory(raw?.category),
    executionMode: execMode === 'ssh' || execMode === 'api' ? execMode : undefined,
    hostId: typeof raw?.hostId === 'string' && raw.hostId ? raw.hostId : undefined,
    hostName: typeof raw?.hostName === 'string' && raw.hostName ? raw.hostName : undefined,
    summary: typeof raw?.summary === 'string' ? raw.summary : '',
    command: typeof raw?.command === 'string' && raw.command ? raw.command : undefined,
    argsJson: typeof raw?.argsJson === 'string' && raw.argsJson ? raw.argsJson : undefined,
    status: normalizeToolStatus(raw?.status),
    output: typeof raw?.output === 'string' ? raw.output : undefined,
    truncated: Boolean(raw?.truncated),
    durationMs:
      typeof raw?.durationMs === 'number' && Number.isFinite(raw.durationMs)
        ? raw.durationMs
        : undefined,
    approvalId: typeof raw?.approvalId === 'string' && raw.approvalId ? raw.approvalId : undefined,
    diffBefore: typeof raw?.diffBefore === 'string' ? raw.diffBefore : undefined,
    diffAfter: typeof raw?.diffAfter === 'string' ? raw.diffAfter : undefined,
    backupPath: typeof raw?.backupPath === 'string' && raw.backupPath ? raw.backupPath : undefined,
    auditId: typeof raw?.auditId === 'string' && raw.auditId ? raw.auditId : undefined,
    textOffset:
      typeof raw?.textOffset === 'number' && Number.isFinite(raw.textOffset) && raw.textOffset >= 0
        ? Math.floor(raw.textOffset)
        : undefined,
    thinkingOffset:
      typeof raw?.thinkingOffset === 'number' &&
      Number.isFinite(raw.thinkingOffset) &&
      raw.thinkingOffset >= 0
        ? Math.floor(raw.thinkingOffset)
        : undefined,
    uiAction: normalizeToolUIAction(raw?.uiAction),
    startedAt: typeof raw?.startedAt === 'string' ? raw.startedAt : new Date().toISOString(),
    finishedAt: typeof raw?.finishedAt === 'string' && raw.finishedAt ? raw.finishedAt : undefined,
  }
}

export function normalizeApproval(
  raw: Partial<ClaudeApprovalDTO> | null | undefined,
): ClaudeApprovalDTO {
  const status = raw?.status
  return {
    id: typeof raw?.id === 'string' ? raw.id : '',
    sessionId: typeof raw?.sessionId === 'string' ? raw.sessionId : '',
    messageId: typeof raw?.messageId === 'string' ? raw.messageId : '',
    toolCallId: typeof raw?.toolCallId === 'string' ? raw.toolCallId : '',
    hostId: typeof raw?.hostId === 'string' ? raw.hostId : '',
    hostName: typeof raw?.hostName === 'string' ? raw.hostName : '',
    toolName: typeof raw?.toolName === 'string' ? raw.toolName : '',
    summary: typeof raw?.summary === 'string' ? raw.summary : '',
    argsJson: typeof raw?.argsJson === 'string' ? raw.argsJson : '{}',
    diffBefore: typeof raw?.diffBefore === 'string' ? raw.diffBefore : undefined,
    diffAfter: typeof raw?.diffAfter === 'string' ? raw.diffAfter : undefined,
    status:
      status === 'pending' || status === 'approved' || status === 'rejected' || status === 'expired'
        ? status
        : 'pending',
    createdAt: typeof raw?.createdAt === 'string' ? raw.createdAt : new Date().toISOString(),
    decidedAt: typeof raw?.decidedAt === 'string' && raw.decidedAt ? raw.decidedAt : undefined,
  }
}

export function normalizeMessage(
  raw: Partial<ClaudeMessageDTO> | null | undefined,
): ClaudeMessageDTO {
  return {
    id: typeof raw?.id === 'string' ? raw.id : '',
    sessionId: typeof raw?.sessionId === 'string' ? raw.sessionId : '',
    role: raw?.role === 'user' ? 'user' : 'assistant',
    content: typeof raw?.content === 'string' ? raw.content : '',
    thinkingText: typeof raw?.thinkingText === 'string' ? raw.thinkingText : undefined,
    toolCalls: Array.isArray(raw?.toolCalls) ? raw.toolCalls.map(normalizeToolCall) : [],
    status: normalizeMessageStatus(raw?.status),
    errorMessage:
      typeof raw?.errorMessage === 'string' && raw.errorMessage ? raw.errorMessage : undefined,
    model: typeof raw?.model === 'string' && raw.model ? raw.model : undefined,
    thinkingEffort:
      raw?.thinkingEffort === 'off' ||
      raw?.thinkingEffort === 'low' ||
      raw?.thinkingEffort === 'medium' ||
      raw?.thinkingEffort === 'high' ||
      raw?.thinkingEffort === 'max'
        ? raw.thinkingEffort
        : '',
    inputTokens:
      typeof raw?.inputTokens === 'number' && Number.isFinite(raw.inputTokens)
        ? raw.inputTokens
        : undefined,
    outputTokens:
      typeof raw?.outputTokens === 'number' && Number.isFinite(raw.outputTokens)
        ? raw.outputTokens
        : undefined,
    createdAt: typeof raw?.createdAt === 'string' ? raw.createdAt : new Date().toISOString(),
  }
}

export function normalizeSessionSummary(
  raw: Partial<ClaudeSessionSummaryDTO> | null | undefined,
): ClaudeSessionSummaryDTO {
  return {
    id: typeof raw?.id === 'string' ? raw.id : '',
    title: typeof raw?.title === 'string' && raw.title ? raw.title : '未命名排查会话',
    scopeType: normalizeScopeType(raw?.scopeType),
    scopeTargetId:
      typeof raw?.scopeTargetId === 'string' && raw.scopeTargetId ? raw.scopeTargetId : undefined,
    scopeLabel: typeof raw?.scopeLabel === 'string' && raw.scopeLabel ? raw.scopeLabel : '全局运维视角',
    scopeSublabel: typeof raw?.scopeSublabel === 'string' ? raw.scopeSublabel : '',
    scopeRoutePath: typeof raw?.scopeRoutePath === 'string' ? raw.scopeRoutePath : '/',
    model: typeof raw?.model === 'string' ? raw.model : '',
    thinkingEffort: normalizeThinkingEffort(raw?.thinkingEffort),
    cliSessionId:
      typeof raw?.cliSessionId === 'string' && raw.cliSessionId.trim()
        ? raw.cliSessionId.trim()
        : undefined,
    lastContextTokens:
      typeof raw?.lastContextTokens === 'number' &&
      Number.isFinite(raw.lastContextTokens) &&
      raw.lastContextTokens > 0
        ? Math.floor(raw.lastContextTokens)
        : 0,
    messageCount:
      typeof raw?.messageCount === 'number' && Number.isFinite(raw.messageCount)
        ? raw.messageCount
        : 0,
    toolCallCount:
      typeof raw?.toolCallCount === 'number' && Number.isFinite(raw.toolCallCount)
        ? raw.toolCallCount
        : 0,
    totalInputTokens:
      typeof raw?.totalInputTokens === 'number' && Number.isFinite(raw.totalInputTokens)
        ? raw.totalInputTokens
        : 0,
    totalOutputTokens:
      typeof raw?.totalOutputTokens === 'number' && Number.isFinite(raw.totalOutputTokens)
        ? raw.totalOutputTokens
        : 0,
    createdAt: typeof raw?.createdAt === 'string' ? raw.createdAt : new Date().toISOString(),
    updatedAt: typeof raw?.updatedAt === 'string' ? raw.updatedAt : new Date().toISOString(),
  }
}

export function normalizeSessionDetail(
  raw: Partial<ClaudeSessionDetailDTO> | null | undefined,
): ClaudeSessionDetailDTO {
  const summary = normalizeSessionSummary(raw)
  return {
    ...summary,
    messages: Array.isArray(raw?.messages) ? raw.messages.map(normalizeMessage) : [],
    pendingApprovals: Array.isArray(raw?.pendingApprovals)
      ? raw.pendingApprovals.map(normalizeApproval)
      : [],
  }
}

/* ============================================================================
 * HTTP Request Helper (delegates to shared src/lib/http.ts)
 * ========================================================================== */

async function requestClaudeJson<T>(
  path: string,
  options: RequestJsonOptions = {},
): Promise<T> {
  return requestJson<T>(`${CLAUDE_API_BASE}${path}`, {
    timeoutMs: DEFAULT_TIMEOUT_MS,
    ...options,
  })
}

/* ============================================================================
 * SSE Parser & Streaming Reader
 * ========================================================================== */

function parseSseEventFrame(eventType: string, rawData: string): ClaudeSseEvent | null {
  const type = eventType.trim()
  const payload = rawData.trim()
  if (!type || !payload) return null

  let parsed: unknown
  try {
    parsed = JSON.parse(payload)
  } catch {
    if (type === 'error') {
      return { type: 'error', data: { message: payload } }
    }
    return null
  }

  switch (type) {
    case 'session_meta':
      return { type: 'session_meta', data: parsed as ClaudeSseEvent extends { type: 'session_meta'; data: infer D } ? D : never }
    case 'thinking_delta':
      return { type: 'thinking_delta', data: parsed as { delta: string } }
    case 'text_delta':
      return { type: 'text_delta', data: parsed as { delta: string } }
    case 'tool_start':
      return {
        type: 'tool_start',
        data: parsed as Extract<ClaudeSseEvent, { type: 'tool_start' }>['data'],
      }
    case 'tool_chunk':
      return {
        type: 'tool_chunk',
        data: parsed as Extract<ClaudeSseEvent, { type: 'tool_chunk' }>['data'],
      }
    case 'approval_required': {
      const obj = parsed as { approval?: Partial<ClaudeApprovalDTO> }
      return {
        type: 'approval_required',
        data: { approval: normalizeApproval(obj?.approval) },
      }
    }
    case 'approval_resolved':
      return {
        type: 'approval_resolved',
        data: parsed as Extract<ClaudeSseEvent, { type: 'approval_resolved' }>['data'],
      }
    case 'tool_done': {
      const obj = parsed as { toolCall?: Partial<ClaudeToolCallRecord> }
      return {
        type: 'tool_done',
        data: { toolCall: normalizeToolCall(obj?.toolCall) },
      }
    }
    case 'context_compacted': {
      const obj = parsed as Partial<ClaudeSseContextCompacted> | null
      return {
        type: 'context_compacted',
        data: {
          trigger: obj?.trigger === 'manual' ? 'manual' : 'auto',
          preTokens:
            typeof obj?.preTokens === 'number' && Number.isFinite(obj.preTokens)
              ? obj.preTokens
              : 0,
          postTokens:
            typeof obj?.postTokens === 'number' && Number.isFinite(obj.postTokens)
              ? obj.postTokens
              : 0,
          droppedTokens:
            typeof obj?.droppedTokens === 'number' && Number.isFinite(obj.droppedTokens)
              ? obj.droppedTokens
              : 0,
          durationMs:
            typeof obj?.durationMs === 'number' && Number.isFinite(obj.durationMs)
              ? obj.durationMs
              : 0,
        },
      }
    }
    case 'done': {
      const obj = parsed as {
        message?: Partial<ClaudeMessageDTO>
        session?: Partial<ClaudeSessionSummaryDTO>
      }
      return {
        type: 'done',
        data: {
          message: normalizeMessage(obj?.message),
          session: normalizeSessionSummary(obj?.session),
        },
      }
    }
    case 'error': {
      const obj = parsed as { message?: string; error?: string }
      return {
        type: 'error',
        data: { message: obj?.message || obj?.error || 'AI 执行出现错误' },
      }
    }
    default:
      return null
  }
}

/* ============================================================================
 * Permissions Matrix & Dynamic SSH Rules Normalizers
 * ========================================================================== */

function normalizeToolPolicyMode(raw: unknown): ClaudeToolPolicyMode {
  if (raw === 'auto' || raw === 'confirm' || raw === 'deny') return raw
  return 'confirm'
}

function normalizeCommandRuleType(raw: unknown): ClaudeCommandRuleType {
  if (
    raw === 'builtin_cmd_override' ||
    raw === 'custom_allow_cmd' ||
    raw === 'readonly_root' ||
    raw === 'custom_deny'
  ) {
    return raw
  }
  return 'custom_allow_cmd'
}

function normalizeCommandRuleAction(raw: unknown): ClaudeCommandRuleAction {
  if (raw === 'allow_auto' || raw === 'require_confirm' || raw === 'deny') return raw
  return 'allow_auto'
}

function normalizeCommandTestDecision(raw: unknown): ClaudeCommandTestDecision {
  if (raw === 'allow_auto' || raw === 'require_confirm' || raw === 'blocked') return raw
  return 'blocked'
}

function normalizeToolPermissionItem(
  raw: Partial<ClaudeToolPermissionItem> | null | undefined,
): ClaudeToolPermissionItem {
  const allowedModes = Array.isArray(raw?.allowedModes)
    ? raw.allowedModes.filter(
        (m): m is ClaudeToolPolicyMode => m === 'auto' || m === 'confirm' || m === 'deny',
      )
    : (['auto', 'confirm', 'deny'] as ClaudeToolPolicyMode[])
  return {
    name: typeof raw?.name === 'string' ? raw.name : '',
    label: typeof raw?.label === 'string' && raw.label ? raw.label : raw?.name || '',
    description: typeof raw?.description === 'string' ? raw.description : '',
    category: normalizeToolCategory(raw?.category),
    executionMode: raw?.executionMode === 'ssh' ? 'ssh' : 'api',
    defaultMode: normalizeToolPolicyMode(raw?.defaultMode),
    effectiveMode: normalizeToolPolicyMode(raw?.effectiveMode ?? raw?.defaultMode),
    overridden: Boolean(raw?.overridden),
    allowedModes: allowedModes.length > 0 ? allowedModes : ['auto', 'confirm', 'deny'],
  }
}

function normalizeCommandRule(
  raw: Partial<ClaudeCommandRuleDTO> | null | undefined,
): ClaudeCommandRuleDTO {
  return {
    id: typeof raw?.id === 'string' ? raw.id : '',
    ruleType: normalizeCommandRuleType(raw?.ruleType),
    pattern: typeof raw?.pattern === 'string' ? raw.pattern : '',
    action: normalizeCommandRuleAction(raw?.action),
    enabled: raw?.enabled !== false,
    note: typeof raw?.note === 'string' ? raw.note : '',
    createdAt: typeof raw?.createdAt === 'string' ? raw.createdAt : undefined,
    updatedAt: typeof raw?.updatedAt === 'string' ? raw.updatedAt : undefined,
  }
}

export function normalizePermissionsOverview(
  raw: Partial<ClaudePermissionsOverviewDTO> | null | undefined,
): ClaudePermissionsOverviewDTO {
  const domains: ClaudeToolDomainGroup[] = Array.isArray(raw?.domains)
    ? raw.domains.map((g) => ({
        id: typeof g?.id === 'string' ? g.id : 'other',
        label: typeof g?.label === 'string' ? g.label : g?.id || '其他能力',
        description: typeof g?.description === 'string' ? g.description : '',
        tools: Array.isArray(g?.tools) ? g.tools.map(normalizeToolPermissionItem) : [],
      }))
    : []

  const builtinCommands: ClaudeBuiltinCommandItem[] = Array.isArray(raw?.builtinCommands)
    ? raw.builtinCommands
        .filter((c): c is ClaudeBuiltinCommandItem => Boolean(c && typeof c.name === 'string'))
        .map((c) => ({
          name: c.name,
          group: typeof c.group === 'string' ? c.group : '通用',
          description: typeof c.description === 'string' ? c.description : '',
          enabled: c.enabled !== false,
          overridden: Boolean(c.overridden),
        }))
    : []

  const customCommandRules: ClaudeCommandRuleDTO[] = Array.isArray(raw?.customCommandRules)
    ? raw.customCommandRules.map(normalizeCommandRule)
    : []

  const readonlyRoots: ClaudeReadonlyRootItem[] = Array.isArray(raw?.readonlyRoots)
    ? raw.readonlyRoots
        .filter((r): r is ClaudeReadonlyRootItem => Boolean(r && typeof r.path === 'string'))
        .map((r) => ({
          path: r.path,
          builtin: Boolean(r.builtin),
          enabled: r.enabled !== false,
          id: typeof r.id === 'string' && r.id ? r.id : undefined,
        }))
    : []

  const customDenyRules: ClaudeCommandRuleDTO[] = Array.isArray(raw?.customDenyRules)
    ? raw.customDenyRules.map(normalizeCommandRule)
    : []

  const redlines = {
    secretPaths: Array.isArray(raw?.redlines?.secretPaths)
      ? raw.redlines.secretPaths.filter((s): s is string => typeof s === 'string')
      : [],
    dangerousCommands: Array.isArray(raw?.redlines?.dangerousCommands)
      ? raw.redlines.dangerousCommands.filter((s): s is string => typeof s === 'string')
      : [],
  }

  let fallbackTotal = 0
  let fallbackAuto = 0
  let fallbackConfirm = 0
  let fallbackDenied = 0
  for (const domain of domains) {
    for (const tool of domain.tools) {
      fallbackTotal += 1
      if (tool.effectiveMode === 'auto') fallbackAuto += 1
      else if (tool.effectiveMode === 'confirm') fallbackConfirm += 1
      else fallbackDenied += 1
    }
  }

  const rawSummary = raw?.summary
  return {
    domains,
    builtinCommands,
    customCommandRules,
    readonlyRoots,
    customDenyRules,
    redlines,
    summary: {
      totalTools:
        typeof rawSummary?.totalTools === 'number' ? rawSummary.totalTools : fallbackTotal,
      autoTools: typeof rawSummary?.autoTools === 'number' ? rawSummary.autoTools : fallbackAuto,
      confirmTools:
        typeof rawSummary?.confirmTools === 'number' ? rawSummary.confirmTools : fallbackConfirm,
      deniedTools:
        typeof rawSummary?.deniedTools === 'number' ? rawSummary.deniedTools : fallbackDenied,
      customAllowCount:
        typeof rawSummary?.customAllowCount === 'number'
          ? rawSummary.customAllowCount
          : customCommandRules.filter((r) => r.enabled).length,
      customRootCount:
        typeof rawSummary?.customRootCount === 'number'
          ? rawSummary.customRootCount
          : readonlyRoots.filter((r) => !r.builtin && r.enabled).length,
      customDenyCount:
        typeof rawSummary?.customDenyCount === 'number'
          ? rawSummary.customDenyCount
          : customDenyRules.filter((r) => r.enabled).length,
    },
  }
}

export function normalizeCommandRuleTestResult(
  raw: Partial<ClaudeCommandRuleTestResult> | null | undefined,
  fallbackCommand = '',
): ClaudeCommandRuleTestResult {
  return {
    command: typeof raw?.command === 'string' ? raw.command : fallbackCommand,
    decision: normalizeCommandTestDecision(raw?.decision),
    matchedSource: typeof raw?.matchedSource === 'string' ? raw.matchedSource : 'unmatched',
    matchedRule: typeof raw?.matchedRule === 'string' ? raw.matchedRule : '',
    reason: typeof raw?.reason === 'string' ? raw.reason : '',
  }
}

/* ============================================================================
 * Public Claude Backend API Client
 * ========================================================================== */

export const claudeApi = {
  // 1. Global Config
  async getConfig(): Promise<ClaudeConfigDTO> {
    const data = await requestClaudeJson<ClaudeConfigDTO>('/config')
    return normalizeClaudeConfig(data)
  },

  async updateConfig(payload: UpdateClaudeConfigRequest): Promise<ClaudeConfigDTO> {
    const data = await requestClaudeJson<ClaudeConfigDTO>('/config', {
      method: 'PUT',
      body: JSON.stringify(payload),
    })
    return normalizeClaudeConfig(data)
  },

  async testConfig(payload?: TestClaudeConfigRequest): Promise<TestClaudeConfigResponse> {
    const data = await requestClaudeJson<TestClaudeConfigResponse>('/config/test', {
      method: 'POST',
      body: JSON.stringify(payload ?? {}),
      timeoutMs: 35_000,
    })
    return {
      ok: Boolean(data?.ok),
      latencyMs: typeof data?.latencyMs === 'number' ? data.latencyMs : 0,
      model: typeof data?.model === 'string' ? data.model : '',
      message: typeof data?.message === 'string' ? data.message : '',
    }
  },

  async listModels(payload?: ClaudeListModelsRequest): Promise<ClaudeListModelsResponse> {
    const data = await requestClaudeJson<ClaudeListModelsResponse>('/config/models', {
      method: 'POST',
      body: JSON.stringify(payload ?? {}),
      timeoutMs: 20_000,
    })
    const models: ClaudeModelInfo[] = Array.isArray(data?.models)
      ? data.models
          .filter((m): m is ClaudeModelInfo => Boolean(m && typeof m.id === 'string' && m.id.trim()))
          .map((m) => ({
            id: m.id.trim(),
            displayName: typeof m.displayName === 'string' && m.displayName.trim() ? m.displayName.trim() : undefined,
            ownedBy: typeof m.ownedBy === 'string' && m.ownedBy.trim() ? m.ownedBy.trim() : undefined,
          }))
      : []
    return {
      ok: Boolean(data?.ok),
      models,
      message: typeof data?.message === 'string' ? data.message : undefined,
    }
  },

  // 2. Per-Host AI Policy & Plan 2 Debug Shell
  async listPolicies(): Promise<ClaudeHostPolicyDTO[]> {
    const data = await requestClaudeJson<ClaudeHostPoliciesResponse>('/policies')
    return Array.isArray(data?.items) ? data.items.map(normalizeHostPolicy) : []
  },

  async getHostPolicy(hostId: string): Promise<ClaudeHostPolicyDTO> {
    const encoded = encodeURIComponent(hostId)
    const data = await requestClaudeJson<ClaudeHostPolicyDTO>(`/hosts/${encoded}/policy`)
    return normalizeHostPolicy(data)
  },

  async updateHostPolicy(
    hostId: string,
    payload: UpdateClaudeHostPolicyRequest,
  ): Promise<ClaudeHostPolicyDTO> {
    const encoded = encodeURIComponent(hostId)
    const data = await requestClaudeJson<ClaudeHostPolicyDTO>(`/hosts/${encoded}/policy`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    })
    return normalizeHostPolicy(data)
  },

  async toggleDebugShell(
    hostId: string,
    payload: ToggleClaudeDebugShellRequest,
  ): Promise<ClaudeHostPolicyDTO> {
    const encoded = encodeURIComponent(hostId)
    const data = await requestClaudeJson<ClaudeHostPolicyDTO>(`/hosts/${encoded}/debug-shell`, {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    return normalizeHostPolicy(data)
  },

  // 3. Persistent Sessions & History Cleanup
  async listSessions(params?: {
    scopeType?: string
    hostId?: string
    q?: string
    limit?: number
  }): Promise<ClaudeSessionSummaryDTO[]> {
    const qs = new URLSearchParams()
    if (params?.scopeType) qs.set('scopeType', params.scopeType)
    if (params?.hostId) qs.set('hostId', params.hostId)
    if (params?.q) qs.set('q', params.q)
    qs.set('limit', String(params?.limit ?? 60))
    const data = await requestClaudeJson<ClaudeSessionsListResponse>(`/sessions?${qs.toString()}`)
    return Array.isArray(data?.items) ? data.items.map(normalizeSessionSummary) : []
  },

  async createSession(payload: CreateClaudeSessionRequest): Promise<ClaudeSessionDetailDTO> {
    const data = await requestClaudeJson<ClaudeSessionDetailDTO>('/sessions', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    return normalizeSessionDetail(data)
  },

  async getSession(sessionId: string): Promise<ClaudeSessionDetailDTO> {
    const encoded = encodeURIComponent(sessionId)
    const data = await requestClaudeJson<ClaudeSessionDetailDTO>(`/sessions/${encoded}`)
    return normalizeSessionDetail(data)
  },

  async updateSession(
    sessionId: string,
    payload: UpdateClaudeSessionRequest,
  ): Promise<ClaudeSessionSummaryDTO> {
    const encoded = encodeURIComponent(sessionId)
    const data = await requestClaudeJson<ClaudeSessionSummaryDTO>(`/sessions/${encoded}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    })
    return normalizeSessionSummary(data)
  },

  async deleteSession(sessionId: string): Promise<void> {
    const encoded = encodeURIComponent(sessionId)
    await requestClaudeJson<{ ok: boolean }>(`/sessions/${encoded}`, {
      method: 'DELETE',
    })
  },

  async cleanupSessions(
    payload: CleanupClaudeSessionsRequest,
  ): Promise<CleanupClaudeSessionsResponse> {
    const data = await requestClaudeJson<CleanupClaudeSessionsResponse>('/sessions/cleanup', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    return {
      ok: Boolean(data?.ok),
      deletedCount: typeof data?.deletedCount === 'number' ? data.deletedCount : 0,
    }
  },

  async compactSession(sessionId: string): Promise<CompactClaudeSessionResponse> {
    const encoded = encodeURIComponent(sessionId)
    const data = await requestClaudeJson<CompactClaudeSessionResponse>(
      `/sessions/${encoded}/compact`,
      {
        method: 'POST',
        timeoutMs: 90_000,
      },
    )
    return {
      ok: Boolean(data?.ok),
      preTokens:
        typeof data?.preTokens === 'number' && Number.isFinite(data.preTokens)
          ? data.preTokens
          : 0,
      postTokens:
        typeof data?.postTokens === 'number' && Number.isFinite(data.postTokens)
          ? data.postTokens
          : 0,
      droppedTokens:
        typeof data?.droppedTokens === 'number' && Number.isFinite(data.droppedTokens)
          ? data.droppedTokens
          : 0,
      durationMs:
        typeof data?.durationMs === 'number' && Number.isFinite(data.durationMs)
          ? data.durationMs
          : 0,
      message: typeof data?.message === 'string' ? data.message : '',
    }
  },

  // 4. Live SSE Message Execution, Cancel & Diff Approval
  async streamMessage(
    sessionId: string,
    payload: SendClaudeMessageRequest,
    onEvent: (event: ClaudeSseEvent) => void,
    signal?: AbortSignal,
  ): Promise<void> {
    if (import.meta.env.VITE_DEMO_MODE === 'true') {
      const demo = await import('./demoMock')
      return demo.streamDemoClaudeMessage(sessionId, payload, onEvent, signal)
    }

    const encoded = encodeURIComponent(sessionId)
    const path = `/sessions/${encoded}/messages`
    const res = await fetch(`${CLAUDE_API_BASE}${path}`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: {
        Accept: 'text/event-stream',
        'Content-Type': 'application/json',
      },
      body: JSON.stringify(payload),
      signal,
    })

    if (!res.ok) {
      handleUnauthorizedStatus(res.status)
      const contentType = res.headers.get('content-type') ?? ''
      let parsed: unknown = null
      if (contentType.includes('application/json')) {
        parsed = await res.json().catch(() => null)
      } else {
        parsed = (await res.text().catch(() => '')) || null
      }
      throw new ApiError(extractErrorMessage(parsed, res.status, path), res.status, parsed)
    }

    if (!res.body) {
      throw new ApiError('服务端未返回流式响应', res.status)
    }

    const reader = res.body.getReader()
    const decoder = new TextDecoder('utf-8')
    let buffer = ''
    let currentEvent = ''
    let dataLines: string[] = []

    const flushEvent = () => {
      if (dataLines.length === 0) {
        currentEvent = ''
        return
      }
      const evType = currentEvent || 'message'
      const rawData = dataLines.join('\n')
      currentEvent = ''
      dataLines = []
      const parsed = parseSseEventFrame(evType, rawData)
      if (parsed) {
        onEvent(parsed)
      }
    }

    const processLine = (line: string) => {
      if (line === '') {
        flushEvent()
        return
      }
      if (line.startsWith(':')) {
        // SSE comment / keepalive
        return
      }
      if (line.startsWith('event:')) {
        currentEvent = line.slice(6).trim()
        return
      }
      if (line.startsWith('data:')) {
        const val = line.slice(5)
        dataLines.push(val.startsWith(' ') ? val.slice(1) : val)
      }
    }

    try {
      while (true) {
        const { done, value } = await reader.read()
        if (done) break
        buffer += decoder.decode(value, { stream: true })
        const lines = buffer.split(/\r?\n/)
        buffer = lines.pop() ?? ''
        for (const line of lines) {
          processLine(line)
        }
      }
      // Flush remaining UTF-8 bytes & trailing event frame
      buffer += decoder.decode()
      if (buffer.length > 0) {
        for (const line of buffer.split(/\r?\n/)) {
          processLine(line)
        }
      }
      flushEvent()
    } finally {
      try {
        reader.releaseLock()
      } catch {
        // ignore
      }
    }
  },

  async cancelSession(sessionId: string): Promise<void> {
    const encoded = encodeURIComponent(sessionId)
    await requestClaudeJson<{ ok: boolean }>(`/sessions/${encoded}/cancel`, {
      method: 'POST',
      timeoutMs: 8_000,
    })
  },

  async decideApproval(
    approvalId: string,
    decision: 'approve' | 'reject',
  ): Promise<ClaudeApprovalDecisionResponse> {
    const encoded = encodeURIComponent(approvalId)
    const data = await requestClaudeJson<ClaudeApprovalDecisionResponse>(
      `/approvals/${encoded}/decision`,
      {
        method: 'POST',
        body: JSON.stringify({ decision }),
      },
    )
    return {
      ok: Boolean(data?.ok),
      approval: normalizeApproval(data?.approval),
    }
  },

  // 5. Visual AI Permissions Matrix & Dynamic SSH Command/Root Rules
  async getPermissions(): Promise<ClaudePermissionsOverviewDTO> {
    const data = await requestClaudeJson<ClaudePermissionsOverviewDTO>('/permissions')
    return normalizePermissionsOverview(data)
  },

  async updateToolPolicies(
    updates: ClaudeToolPolicyUpdateItem[],
  ): Promise<ClaudePermissionsOverviewDTO> {
    const data = await requestClaudeJson<ClaudePermissionsOverviewDTO>('/permissions/tools', {
      method: 'PUT',
      body: JSON.stringify({ updates }),
    })
    return normalizePermissionsOverview(data)
  },

  async resetToolPolicies(): Promise<ClaudePermissionsOverviewDTO> {
    const data = await requestClaudeJson<ClaudePermissionsOverviewDTO>('/permissions/tools/reset', {
      method: 'POST',
    })
    return normalizePermissionsOverview(data)
  },

  async createCommandRule(
    payload: CreateClaudeCommandRuleRequest,
  ): Promise<ClaudePermissionsOverviewDTO> {
    const data = await requestClaudeJson<ClaudePermissionsOverviewDTO>('/permissions/rules', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    return normalizePermissionsOverview(data)
  },

  async updateCommandRule(
    id: string,
    payload: UpdateClaudeCommandRuleRequest,
  ): Promise<ClaudePermissionsOverviewDTO> {
    const encoded = encodeURIComponent(id)
    const data = await requestClaudeJson<ClaudePermissionsOverviewDTO>(
      `/permissions/rules/${encoded}`,
      {
        method: 'PATCH',
        body: JSON.stringify(payload),
      },
    )
    return normalizePermissionsOverview(data)
  },

  async deleteCommandRule(id: string): Promise<ClaudePermissionsOverviewDTO> {
    const encoded = encodeURIComponent(id)
    const data = await requestClaudeJson<ClaudePermissionsOverviewDTO>(
      `/permissions/rules/${encoded}`,
      {
        method: 'DELETE',
      },
    )
    return normalizePermissionsOverview(data)
  },

  async resetCommandRules(): Promise<ClaudePermissionsOverviewDTO> {
    const data = await requestClaudeJson<ClaudePermissionsOverviewDTO>('/permissions/rules/reset', {
      method: 'POST',
    })
    return normalizePermissionsOverview(data)
  },

  async testCommandRule(command: string, hostId?: string): Promise<ClaudeCommandRuleTestResult> {
    const data = await requestClaudeJson<ClaudeCommandRuleTestResult>('/permissions/rules/test', {
      method: 'POST',
      body: JSON.stringify(hostId ? { command, hostId } : { command }),
    })
    return normalizeCommandRuleTestResult(data, command)
  },
}
