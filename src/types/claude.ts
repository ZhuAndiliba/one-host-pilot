import type { ChatScope, ChatScopeType } from './domain'

/* ============================================================================
 * Native Claude AI Control Plane Types (1:1 with ohpd HTTP & SSE contract)
 * ========================================================================== */

export type ClaudeAuthHeaderMode = 'x-api-key' | 'bearer'

export type ClaudeAPIFormat = 'anthropic' | 'openai'

export type ClaudeRuntimeMode = 'claude-code' | 'direct-api'

export type ClaudeThinkingEffort = 'off' | 'low' | 'medium' | 'high' | 'max'

export type ClaudePermissionTier =
  | 'disabled'
  | 'read_only'
  | 'confirm_write'
  | 'full_access'

export type ClaudeScopeType = ChatScopeType

export type ClaudeDockMode = 'drawer' | 'docked' | 'floating'

export type ClaudePipMode = 'auto' | 'quiet'

export type ClaudeToolCallCategory = 'read' | 'write' | 'debug'

export type ClaudeToolExecutionMode = 'api' | 'ssh'

export type ClaudeToolCallStatus =
  | 'running'
  | 'pending_approval'
  | 'success'
  | 'rejected'
  | 'blocked'
  | 'error'

export type ClaudeApprovalStatus = 'pending' | 'approved' | 'rejected' | 'expired'

export type ClaudeMessageStatus = 'streaming' | 'done' | 'cancelled' | 'error'

export type ClaudeCleanupMode = 'ids' | 'older_than_days' | 'host' | 'all'

export const CLAUDE_DEFAULTS = {
  runtimeMode: 'claude-code' as ClaudeRuntimeMode,
  apiFormat: 'anthropic' as ClaudeAPIFormat,
  baseUrl: 'https://api.anthropic.com',
  openaiBaseUrl: 'https://api.openai.com/v1',
  model: '',
  thinkingEffort: 'medium' as ClaudeThinkingEffort,
  maxTokens: 8192,
  maxToolSteps: 15,
  timeoutSec: 120,
} as const

export const CLAUDE_THINKING_OPTIONS: ReadonlyArray<{
  value: ClaudeThinkingEffort
  label: string
  shortLabel: string
  hint: string
  budgetLabel: string
}> = [
  { value: 'off', label: '关闭', shortLabel: '关闭', hint: '极速直答，不启用扩展思考', budgetLabel: '0 tokens' },
  { value: 'low', label: '轻量', shortLabel: '轻量', hint: '适合常规状态查询与简单排查', budgetLabel: '2k tokens' },
  { value: 'medium', label: '标准', shortLabel: '标准', hint: '推荐默认，兼顾分析深度与速度', budgetLabel: '6k tokens' },
  { value: 'high', label: '深度', shortLabel: '深度', hint: '适合复杂根因分析与多步骤修复', budgetLabel: '16k tokens' },
  { value: 'max', label: '极高', shortLabel: '极高', hint: '最强推理深度，适合棘手全链路排障', budgetLabel: '32k tokens' },
]

export const CLAUDE_PERMISSION_TIERS: ReadonlyArray<{
  value: ClaudePermissionTier
  label: string
  shortLabel: string
  desc: string
  badgeStatus: 'muted' | 'accent' | 'warn' | 'danger'
}> = [
  {
    value: 'disabled',
    label: '禁止接入',
    shortLabel: '禁止',
    desc: '阻断 AI 对此主机的所有读取与变更工具',
    badgeStatus: 'muted',
  },
  {
    value: 'read_only',
    label: '只读排查',
    shortLabel: '只读',
    desc: '仅允许查询状态、日志、磁盘与白名单只读命令，禁止任何变更',
    badgeStatus: 'accent',
  },
  {
    value: 'confirm_write',
    label: '审批写入',
    shortLabel: '审批写',
    desc: '写操作前弹出 Diff 由你确认后执行；需要时可临时开启自由调试',
    badgeStatus: 'warn',
  },
  {
    value: 'full_access',
    label: '全授权',
    shortLabel: '全授权',
    desc: '免确认执行运维工具并开启 SSH 调试（仍受全局急停、自动备份与危险命令拦截保护）',
    badgeStatus: 'danger',
  },
]

/* ============================================================================
 * 1. Global Config DTOs
 * ========================================================================== */

export interface ClaudeConfigDTO {
  configured: boolean
  runtimeMode: ClaudeRuntimeMode
  apiFormat: ClaudeAPIFormat
  runnerOnline: boolean
  runnerCliVersion?: string
  baseUrl: string
  apiKeyMasked: string
  hasApiKey: boolean
  authHeaderMode: ClaudeAuthHeaderMode
  defaultModel: string
  customModels: string[]
  thinkingEffort: ClaudeThinkingEffort
  showThinking: boolean
  maxTokens: number
  maxToolSteps: number
  timeoutSec: number
  customSystemPrompt: string
  kernelSystemPrompt: string
  globalWriteKillSwitch: boolean
  updatedAt?: string
}

export interface UpdateClaudeConfigRequest {
  runtimeMode?: ClaudeRuntimeMode
  apiFormat?: ClaudeAPIFormat
  baseUrl?: string
  apiKey?: string
  clearApiKey?: boolean
  authHeaderMode?: ClaudeAuthHeaderMode
  defaultModel?: string
  customModels?: string[]
  thinkingEffort?: ClaudeThinkingEffort
  showThinking?: boolean
  maxTokens?: number
  maxToolSteps?: number
  timeoutSec?: number
  customSystemPrompt?: string
  globalWriteKillSwitch?: boolean
}

export interface TestClaudeConfigRequest {
  apiFormat?: ClaudeAPIFormat
  baseUrl?: string
  apiKey?: string
  authHeaderMode?: ClaudeAuthHeaderMode
  model?: string
}

export interface TestClaudeConfigResponse {
  ok: boolean
  latencyMs: number
  model: string
  message: string
}

export interface ClaudeModelInfo {
  id: string
  displayName?: string
  ownedBy?: string
}

export interface ClaudeListModelsRequest {
  apiFormat?: ClaudeAPIFormat
  baseUrl?: string
  apiKey?: string
  authHeaderMode?: ClaudeAuthHeaderMode
}

export interface ClaudeListModelsResponse {
  ok: boolean
  models: ClaudeModelInfo[]
  message?: string
}

/* ============================================================================
 * 2. Per-Host AI Policy & Plan 2 Temporary Debug Shell DTOs
 * ========================================================================== */

export interface ClaudeHostPolicyDTO {
  hostId: string
  hostName: string
  hostStatus: string
  permissionTier: ClaudePermissionTier
  debugShellEnabled: boolean
  debugShellActive: boolean
  debugShellExpiresAt?: string
  debugShellRemainingSec: number
  hostNote: string
  updatedAt?: string
}

export interface ClaudeHostPoliciesResponse {
  items: ClaudeHostPolicyDTO[]
}

export interface UpdateClaudeHostPolicyRequest {
  permissionTier: ClaudePermissionTier
  hostNote: string
}

export interface ToggleClaudeDebugShellRequest {
  enabled: boolean
  ttlMinutes?: number
}

/* ============================================================================
 * 3. Persistent Sessions, Messages, Tool Calls & Approvals DTOs
 * ========================================================================== */

export interface ClaudeToolCallRecord {
  id: string
  toolName: string
  category: ClaudeToolCallCategory
  executionMode?: ClaudeToolExecutionMode
  hostId?: string
  hostName?: string
  summary: string
  command?: string
  argsJson?: string
  status: ClaudeToolCallStatus
  output?: string
  truncated?: boolean
  durationMs?: number
  approvalId?: string
  diffBefore?: string
  diffAfter?: string
  backupPath?: string
  auditId?: string
  textOffset?: number
  thinkingOffset?: number
  uiAction?: ClaudeToolUIAction
  startedAt: string
  finishedAt?: string
}

export interface ClaudeOpenWebSshTarget {
  hostId: string
  hostName: string
  hostStatus: string
  ready: boolean
  sshTarget?: string
  routePath?: string
  reason?: string
  reasonLabel?: string
}

export interface ClaudeToolUIAction {
  type: 'open_web_ssh'
  webSshPluginEnabled: boolean
  initialCommand?: string
  targets: ClaudeOpenWebSshTarget[]
}

export interface ClaudeApprovalDTO {
  id: string
  sessionId: string
  messageId: string
  toolCallId: string
  hostId: string
  hostName: string
  toolName: string
  summary: string
  argsJson: string
  diffBefore?: string
  diffAfter?: string
  status: ClaudeApprovalStatus
  createdAt: string
  decidedAt?: string
}

export type ClaudeStreamPhase = 'connecting' | 'thinking' | 'tool' | 'analyzing' | 'answering'

export interface ClaudeMessageDTO {
  id: string
  sessionId: string
  role: 'user' | 'assistant'
  content: string
  thinkingText?: string
  toolCalls: ClaudeToolCallRecord[]
  status: ClaudeMessageStatus
  errorMessage?: string
  model?: string
  thinkingEffort?: ClaudeThinkingEffort | ''
  inputTokens?: number
  outputTokens?: number
  createdAt: string
  // Ephemeral client-side streaming state (not persisted)
  streamPhase?: ClaudeStreamPhase
  streamPhaseStartedAt?: number
}

export interface ClaudeSessionSummaryDTO {
  id: string
  title: string
  scopeType: ClaudeScopeType
  scopeTargetId?: string
  scopeLabel: string
  scopeSublabel: string
  scopeRoutePath: string
  model: string
  thinkingEffort: ClaudeThinkingEffort
  cliSessionId?: string
  lastContextTokens?: number
  messageCount: number
  toolCallCount: number
  totalInputTokens: number
  totalOutputTokens: number
  createdAt: string
  updatedAt: string
}

export interface ClaudeSessionDetailDTO extends ClaudeSessionSummaryDTO {
  messages: ClaudeMessageDTO[]
  pendingApprovals: ClaudeApprovalDTO[]
}

/**
 * Store view-model enriching ClaudeSessionDetailDTO with a derived `scope: ChatScope`
 * for seamless compatibility with components referencing `session.scope`.
 */
export interface ClaudeSessionView extends ClaudeSessionDetailDTO {
  scope: ChatScope
}

export interface ClaudeSessionsListResponse {
  items: ClaudeSessionSummaryDTO[]
}

export interface CreateClaudeSessionRequest {
  title?: string
  scopeType: ClaudeScopeType
  scopeTargetId?: string
  scopeLabel: string
  scopeSublabel?: string
  scopeRoutePath?: string
  model?: string
  thinkingEffort?: ClaudeThinkingEffort
}

export interface UpdateClaudeSessionRequest {
  title?: string
  model?: string
  thinkingEffort?: ClaudeThinkingEffort
}

export interface CleanupClaudeSessionsRequest {
  mode: ClaudeCleanupMode
  sessionIds?: string[]
  olderThanDays?: number
  hostId?: string
  viaConfirmation: true
}

export interface CleanupClaudeSessionsResponse {
  ok: boolean
  deletedCount: number
}

export interface CompactClaudeSessionResponse {
  ok: boolean
  preTokens: number
  postTokens: number
  droppedTokens: number
  durationMs: number
  message: string
}

export interface SendClaudeMessageRequest {
  content: string
  model?: string
  thinkingEffort?: ClaudeThinkingEffort
  contextHint?: string
}

export interface ClaudeApprovalDecisionRequest {
  decision: 'approve' | 'reject'
}

export interface ClaudeApprovalDecisionResponse {
  ok: boolean
  approval: ClaudeApprovalDTO
}

/* ============================================================================
 * 4. SSE Event Payloads
 * ========================================================================== */

export interface ClaudeSseSessionMeta {
  sessionId: string
  userMessageId: string
  assistantMessageId: string
  model: string
  thinkingEffort: ClaudeThinkingEffort | ''
}

export interface ClaudeSseThinkingDelta {
  delta: string
}

export interface ClaudeSseTextDelta {
  delta: string
}

export interface ClaudeSseToolStart {
  toolCallId: string
  toolName: string
  category: ClaudeToolCallCategory
  executionMode?: ClaudeToolExecutionMode
  hostId?: string
  hostName?: string
  summary: string
  command?: string
  textOffset?: number
  thinkingOffset?: number
}

export interface ClaudeSseToolChunk {
  toolCallId: string
  hostId?: string
  hostName?: string
  stream: 'banner' | 'stdout' | 'stderr' | 'meta'
  chunk: string
}

export interface ClaudeSseApprovalRequired {
  approval: ClaudeApprovalDTO
}

export interface ClaudeSseApprovalResolved {
  approvalId: string
  toolCallId: string
  status: 'approved' | 'rejected' | 'expired'
}

export interface ClaudeSseToolDone {
  toolCall: ClaudeToolCallRecord
}

export interface ClaudeSseContextCompacted {
  trigger: 'auto' | 'manual'
  preTokens: number
  postTokens: number
  droppedTokens: number
  durationMs: number
}

export interface ClaudeSseDone {
  message: ClaudeMessageDTO
  session: ClaudeSessionSummaryDTO
}

export interface ClaudeSseError {
  message: string
}

export type ClaudeSseEvent =
  | { type: 'session_meta'; data: ClaudeSseSessionMeta }
  | { type: 'thinking_delta'; data: ClaudeSseThinkingDelta }
  | { type: 'text_delta'; data: ClaudeSseTextDelta }
  | { type: 'tool_start'; data: ClaudeSseToolStart }
  | { type: 'tool_chunk'; data: ClaudeSseToolChunk }
  | { type: 'approval_required'; data: ClaudeSseApprovalRequired }
  | { type: 'approval_resolved'; data: ClaudeSseApprovalResolved }
  | { type: 'tool_done'; data: ClaudeSseToolDone }
  | { type: 'context_compacted'; data: ClaudeSseContextCompacted }
  | { type: 'done'; data: ClaudeSseDone }
  | { type: 'error'; data: ClaudeSseError }

/* ============================================================================
 * 5. Live Terminal PiP Feed Types
 * ========================================================================== */

export interface ClaudePipChunk {
  seq: number
  timestamp: string
  sessionId: string
  toolCallId: string
  hostId: string
  hostName: string
  stream: 'stdout' | 'stderr' | 'meta' | 'banner'
  chunk: string
  command?: string
  toolName?: string
}

/* ============================================================================
 * 6. Visual AI Permissions Matrix & Dynamic SSH Command/Root Rules
 * ========================================================================== */

export type ClaudeToolPolicyMode = 'auto' | 'confirm' | 'deny'

export type ClaudeCommandRuleType =
  | 'builtin_cmd_override'
  | 'custom_allow_cmd'
  | 'readonly_root'
  | 'custom_deny'

export type ClaudeCommandRuleAction = 'allow_auto' | 'require_confirm' | 'deny'

export type ClaudeCommandTestDecision = 'allow_auto' | 'require_confirm' | 'blocked'

export interface ClaudeToolPermissionItem {
  name: string
  label: string
  description: string
  category: ClaudeToolCallCategory
  executionMode: ClaudeToolExecutionMode
  defaultMode: ClaudeToolPolicyMode
  effectiveMode: ClaudeToolPolicyMode
  overridden: boolean
  allowedModes: ClaudeToolPolicyMode[]
}

export interface ClaudeToolDomainGroup {
  id: 'host_read' | 'host_ops' | 'dns' | 'bt_panel' | 'one_panel' | 'ssh' | string
  label: string
  description: string
  tools: ClaudeToolPermissionItem[]
}

export interface ClaudeBuiltinCommandItem {
  name: string
  group: string
  description: string
  enabled: boolean
  overridden: boolean
}

export interface ClaudeCommandRuleDTO {
  id: string
  ruleType: ClaudeCommandRuleType
  pattern: string
  action: ClaudeCommandRuleAction
  enabled: boolean
  note: string
  createdAt?: string
  updatedAt?: string
}

export interface ClaudeReadonlyRootItem {
  path: string
  builtin: boolean
  enabled: boolean
  id?: string
}

export interface ClaudeRedlinesDTO {
  secretPaths: string[]
  dangerousCommands: string[]
}

export interface ClaudePermissionsSummaryDTO {
  totalTools: number
  autoTools: number
  confirmTools: number
  deniedTools: number
  customAllowCount: number
  customRootCount: number
  customDenyCount: number
}

export interface ClaudePermissionsOverviewDTO {
  domains: ClaudeToolDomainGroup[]
  builtinCommands: ClaudeBuiltinCommandItem[]
  customCommandRules: ClaudeCommandRuleDTO[]
  readonlyRoots: ClaudeReadonlyRootItem[]
  customDenyRules: ClaudeCommandRuleDTO[]
  redlines: ClaudeRedlinesDTO
  summary: ClaudePermissionsSummaryDTO
}

export interface ClaudeCommandRuleTestResult {
  command: string
  decision: ClaudeCommandTestDecision
  matchedSource:
    | 'redline'
    | 'custom_deny'
    | 'builtin_allow'
    | 'custom_allow'
    | 'unmatched'
    | string
  matchedRule: string
  reason: string
}

export interface ClaudeToolPolicyUpdateItem {
  toolName: string
  mode: ClaudeToolPolicyMode
}

export interface UpdateClaudeToolPoliciesRequest {
  updates: ClaudeToolPolicyUpdateItem[]
}

export interface CreateClaudeCommandRuleRequest {
  ruleType: ClaudeCommandRuleType
  pattern: string
  action?: ClaudeCommandRuleAction
  enabled?: boolean
  note?: string
}

export interface UpdateClaudeCommandRuleRequest {
  enabled?: boolean
  action?: ClaudeCommandRuleAction
  note?: string
}

export interface TestClaudeCommandRuleRequest {
  command: string
  hostId?: string
}
