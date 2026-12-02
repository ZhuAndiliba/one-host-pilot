import { computed, ref } from 'vue'
import type {
  ChatCitation,
  ChatMessage,
  ChatScope,
  ChatSession,
} from '../types/domain'
import { useOpsStore } from './ops'

const CLAUDE_STORAGE_KEY = 'sc_claude_sessions_v1'

const DEFAULT_GLOBAL_SCOPE: ChatScope = {
  type: 'global',
  label: '全局运维视角',
  sublabel: '全部服务器 · 服务 · 域名资产',
  routePath: '/',
}

const LEGACY_MOCK_PATTERN =
  /\b(hk-prod-01|sg-app-01|jp-tyo-02|de-fra-01|us-sjc-01|cn-sh-db-01|bkp-osaka-01|ep-console-edgecraft|ep-api-nebula|svc-prod-api|svc-edge-console|svc-edge-worker|proj-nebula|proj-edgecraft|edgecraft-console|nebulaops\.cn|chat-sess-sg-console|chat-sess-global-triage|chat-sess-hk-oom)\b/i

function uid(prefix: string): string {
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`
}

function nowIso(): string {
  return new Date().toISOString()
}

function createEmptyGlobalSession(): ChatSession {
  const ts = nowIso()
  return {
    id: uid('chat-sess'),
    title: '全局运维排查会话',
    scope: { ...DEFAULT_GLOBAL_SCOPE },
    createdAt: ts,
    updatedAt: ts,
    messages: [],
  }
}

function isLegacyMockSession(session: ChatSession): boolean {
  if (LEGACY_MOCK_PATTERN.test(session.id) || LEGACY_MOCK_PATTERN.test(session.title)) {
    return true
  }
  const scopeText = `${session.scope?.targetId ?? ''} ${session.scope?.label ?? ''} ${session.scope?.sublabel ?? ''} ${session.scope?.routePath ?? ''}`
  if (LEGACY_MOCK_PATTERN.test(scopeText)) return true
  if (
    Array.isArray(session.messages) &&
    session.messages.some((m) => LEGACY_MOCK_PATTERN.test(m.content ?? ''))
  ) {
    return true
  }
  return false
}

function loadSessions(): ChatSession[] {
  if (typeof window === 'undefined') return [createEmptyGlobalSession()]
  try {
    const raw = window.localStorage.getItem(CLAUDE_STORAGE_KEY)
    if (!raw) return [createEmptyGlobalSession()]
    const parsed = JSON.parse(raw) as unknown
    if (!Array.isArray(parsed) || parsed.length === 0) {
      return [createEmptyGlobalSession()]
    }
    const cleaned = (parsed as ChatSession[]).filter((s) => s && !isLegacyMockSession(s))
    if (cleaned.length !== parsed.length) {
      if (cleaned.length > 0) {
        window.localStorage.setItem(CLAUDE_STORAGE_KEY, JSON.stringify(cleaned))
      } else {
        window.localStorage.removeItem(CLAUDE_STORAGE_KEY)
      }
    }
    return cleaned.length > 0 ? cleaned : [createEmptyGlobalSession()]
  } catch {
    return [createEmptyGlobalSession()]
  }
}

const isOpen = ref<boolean>(false)
const sessions = ref<ChatSession[]>(loadSessions())
const activeSessionId = ref<string>(sessions.value[0]?.id ?? '')
const isResponding = ref<boolean>(false)

function persistSessions(): void {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(CLAUDE_STORAGE_KEY, JSON.stringify(sessions.value.slice(0, 40)))
  } catch {
    // ignore
  }
}

const activeSession = computed<ChatSession | undefined>(() =>
  sessions.value.find((s) => s.id === activeSessionId.value),
)

/**
 * 严格派生自当前激活会话原本绑定的 scope，绝不随外部页面路由被动串台。
 */
const activeScope = computed<ChatScope>(() => activeSession.value?.scope ?? DEFAULT_GLOBAL_SCOPE)

const sortedSessions = computed<ChatSession[]>(() =>
  [...sessions.value].sort((a, b) => b.updatedAt.localeCompare(a.updatedAt)),
)

function openDrawer(): void {
  isOpen.value = true
}

function closeDrawer(): void {
  isOpen.value = false
}

function toggleDrawer(): void {
  isOpen.value = !isOpen.value
}

function createSession(scope: ChatScope, initialTitle?: string): ChatSession {
  const ts = nowIso()
  const frozenScope: ChatScope = {
    type: scope.type,
    targetId: scope.targetId,
    label: scope.label,
    sublabel: scope.sublabel,
    routePath: scope.routePath,
  }
  const title = initialTitle?.trim() || `${frozenScope.label} · 排查会话`
  const created: ChatSession = {
    id: uid('chat-sess'),
    title,
    scope: frozenScope,
    createdAt: ts,
    updatedAt: ts,
    messages: [],
  }
  sessions.value = [created, ...sessions.value]
  activeSessionId.value = created.id
  persistSessions()
  return created
}

function selectSession(sessionId: string): ChatSession | undefined {
  const found = sessions.value.find((s) => s.id === sessionId)
  if (!found) return undefined
  // 严格仅切换 activeSessionId，保留该会话原本绑定的 found.scope，不做任何覆盖
  activeSessionId.value = found.id
  return found
}

function openWithScope(scope: ChatScope, options?: { forceNew?: boolean }): ChatSession {
  isOpen.value = true
  if (!options?.forceNew) {
    const existing = sortedSessions.value.find(
      (s) => s.scope.type === scope.type && (s.scope.targetId ?? '') === (scope.targetId ?? ''),
    )
    if (existing) {
      activeSessionId.value = existing.id
      return existing
    }
  }
  return createSession(scope)
}

function deleteSession(sessionId: string): void {
  sessions.value = sessions.value.filter((s) => s.id !== sessionId)
  if (activeSessionId.value === sessionId) {
    activeSessionId.value = sortedSessions.value[0]?.id ?? ''
  }
  persistSessions()
}

function resetSessions(): void {
  const fresh = createEmptyGlobalSession()
  sessions.value = [fresh]
  activeSessionId.value = fresh.id
  if (typeof window !== 'undefined') {
    try {
      window.localStorage.removeItem(CLAUDE_STORAGE_KEY)
    } catch {
      // ignore
    }
  }
}

/* ============================================================================
 * 只读保护检测（拦截任何执行命令/重启/删除/SSH 写操作指令）
 * ========================================================================== */

const SHELL_OR_MUTATION_PATTERNS: readonly RegExp[] = [
  /\b(sudo|rm\s+-rf|rm\s+-f|kill\s+-9|pkill|reboot|shutdown|poweroff)\b/i,
  /\b(systemctl\s+(restart|stop|start|reload|disable|enable)|docker\s+(restart|stop|rm|exec|kill|prune))\b/i,
  /\b(ufw\s+(allow|deny|delete|disable|enable)|nft\s+(add|delete|flush)|iptables)\b/i,
  /\b(ssh\s+\S+@|scp\s+|chmod\s+|chown\s+|apt\s+(install|remove|purge)|curl\s+.*\|\s*(sh|bash))\b/i,
  /(帮我|请|直接|立即|马上|替我|执行|运行|跑一下|动手).{0,8}(重启|停止|关闭|删除|清理|干掉|杀掉|修改|改动|放行|封禁|吊销|写入|重载|登录|ssh|命令|脚本)/i,
  /^(重启|停止|删除|清理|执行命令|运行命令|重载\s*nginx|吊销公钥|写入公钥|关闭防火墙)/i,
]

function detectReadOnlyViolation(input: string): boolean {
  const normalized = input.trim()
  if (!normalized) return false
  return SHELL_OR_MUTATION_PATTERNS.some((pattern) => pattern.test(normalized))
}

function buildReadOnlyRefusal(scope: ChatScope, prompt: string): {
  content: string
  citations: ChatCitation[]
} {
  const citations: ChatCitation[] = []

  if (scope.type === 'host' && scope.targetId) {
    citations.push(
      { label: `前往 ${scope.targetId} · systemd 控制`, route: `/hosts/${scope.targetId}?tab=systemd` },
      { label: `前往 ${scope.targetId} · Docker 控制`, route: `/hosts/${scope.targetId}?tab=docker` },
      { label: `前往 ${scope.targetId} · 审计日志`, route: `/hosts/${scope.targetId}?tab=audit` },
    )
  } else if (scope.type === 'service' && scope.targetId) {
    citations.push({ label: '打开服务总览定位目标实例', route: `/services?service=${scope.targetId}` })
  } else if (scope.type === 'domain' && scope.targetId) {
    citations.push({ label: '打开域名资产定位关联主机', route: `/domains?endpoint=${scope.targetId}` })
  } else {
    citations.push(
      { label: '返回服务器总览', route: '/' },
      { label: '查看服务总览', route: '/services' },
    )
  }

  const content = `**已触发只读保护（拒绝执行变更或命令）**

我检测到你的指令包含执行/变更意图（「${prompt.slice(0, 48)}${prompt.length > 48 ? '…' : ''}」）。
在 OH Pilot 架构中，Claude 助手运行于主控 \`ohpd\` 侧的**严格只读排查模式**：
- 绝不代执行 Shell / SSH 命令、不直接重启容器或 systemd 单元、不修改防火墙或公钥；
- 所有运维写操作必须由你在对应主机页签手动发起，并通过**内核二次确认弹框**与审计日志留痕。

你可以点击下方入口前往对应控制面自行发起经确认的操作；若需要我继续分析日志、配置差异或影响范围，欢迎直接提问。`

  return { content, citations }
}

/* ============================================================================
 * 基于实时 useOpsStore() 的只读排查回复引擎
 * ========================================================================== */

function formatMetric(value: number | null, suffix = ''): string {
  return value === null ? '缺测 (null)' : `${value}${suffix}`
}

function buildHostReply(hostId: string, prompt: string): { content: string; citations: ChatCitation[] } {
  const ops = useOpsStore()
  const host = ops.serverById(hostId)
  const detail = ops.hostDetailById(hostId)
  if (!host || !detail) {
    return {
      content: `未找到主机 \`${hostId}\` 的实时数据，请确认主机 ID 是否仍存在。`,
      citations: [{ label: '返回服务器总览', route: '/' }],
    }
  }

  const citations: ChatCitation[] = [
    { label: `${host.id} · 监控与磁盘`, route: `/hosts/${host.id}?tab=monitoring` },
  ]
  const lines: string[] = [
    `当前会话严格绑定于 **${host.name} (\`${host.id}\`)** · ${host.os} · ${host.ip}：`,
    '',
  ]

  // 探针新鲜度与缺测语义
  if (host.probeStatus === 'disconnected') {
    lines.push(
      `- **探针状态**：\`断联\`（最后采样于 \`${host.lastSampleAt}\`，已失联约 ${Math.round(host.sampleAgeSec / 60)} 分钟）。**断联绝不等于故障恢复**，系统仍保留断联前未确认告警。`,
    )
  } else if (host.probeStatus === 'stale' || host.isRepeatedSample) {
    lines.push(
      `- **探针状态**：\`旧样本 (stale)\`（重复读到旧样本：内容最后变化于 \`${host.lastSampleChangedAt}\`，已停滞 ${Math.round(host.sampleAgeSec / 60)} 分钟）。当前读数不代表此时此刻状态。`,
    )
  } else {
    lines.push(
      `- **实时读数**：CPU \`${formatMetric(host.metrics.cpuPct, '%')}\` · 内存 \`${formatMetric(host.metrics.memUsedGb, ' GB')} / ${formatMetric(host.metrics.memTotalGb, ' GB')}\` · Load1 \`${formatMetric(host.metrics.load1)}\` · 磁盘峰值 \`${formatMetric(host.metrics.diskMaxPct, '%')}\` · 网络 \`↓${formatMetric(host.metrics.netRxMbps, 'M')} / ↑${formatMetric(host.metrics.netTxMbps, 'M')}\`。`,
    )
  }

  if (host.probeNote) {
    lines.push(`- **探针说明**：${host.probeNote}`)
  }

  // 针对磁盘/缺测提问
  const wantsDisk = /磁盘|空间|挂载|disk|df|缺测|null/i.test(prompt)
  if (wantsDisk || detail.disks.some((d) => (d.usedPct ?? 0) >= 85 || d.usedPct === null)) {
    lines.push('', '**真实挂载点（已去重）**：')
    for (const d of detail.disks) {
      lines.push(
        `- \`${d.mountPoint}\` (${d.device}, ${d.fsType})：已用 \`${formatMetric(d.usedPct, '%')}\`，inode \`${formatMetric(d.inodePct, '%')}\`${d.note ? ` —— ${d.note}` : ''}`,
      )
    }
  }

  // 活跃异常与直达链接
  if (host.anomalies.length > 0) {
    lines.push('', `**当前活跃异常 (${host.anomalies.length})**：`)
    for (const a of host.anomalies) {
      lines.push(`- [${a.severity.toUpperCase()}] **${a.title}**：${a.brief}`)
      citations.push({
        label: `直达 ${a.targetLabel}`,
        route: `/hosts/${host.id}?tab=${a.targetTab}&focus=${encodeURIComponent(a.targetObjectId)}`,
      })
    }
  } else {
    lines.push('', '**当前活跃异常**：无未恢复异常。')
  }

  // 同名未纳管进程提示
  const unmapped = ops.getHostUnmappedProcesses(host.id)
  if (unmapped.length > 0 && (/进程|同名|node|worker|服务/i.test(prompt) || host.anomalies.length === 0)) {
    lines.push('', `**未归并同名进程 (${unmapped.length})**：`)
    for (const proc of unmapped) {
      lines.push(`- \`${proc.processName}\` (PID ${proc.pid}, \`${proc.commandLine}\`)：${proc.reason}`)
    }
    citations.push({ label: '查看服务总览映射', route: '/services' })
  }

  // 关联 Nginx / 容器 / systemd 摘要
  const failedUnits = detail.systemdUnits.filter((u) => u.activeState === 'failed')
  const abnormalContainers = detail.dockerContainers.filter((c) => c.state !== 'running')
  if (failedUnits.length > 0) {
    const u = failedUnits[0]!
    lines.push('', `**最近单元日志 (\`${u.name}\`)**：`)
    for (const log of u.recentLogs.slice(-2)) {
      lines.push(`> ${log}`)
    }
  } else if (abnormalContainers.length > 0) {
    const c = abnormalContainers[0]!
    lines.push('', `**最近容器日志 (\`${c.name}\`)**：`)
    for (const log of c.recentLogs.slice(-2)) {
      lines.push(`> ${log}`)
    }
  }

  return { content: lines.join('\n'), citations: dedupeCitations(citations) }
}

function buildServiceReply(serviceId: string): { content: string; citations: ChatCitation[] } {
  const ops = useOpsStore()
  const svc = ops.serviceById(serviceId)
  if (!svc) {
    return {
      content: `未找到业务服务 \`${serviceId}\`，请返回服务总览确认。`,
      citations: [{ label: '查看服务总览', route: '/services' }],
    }
  }

  const project = ops.projectById(svc.projectId)
  const citations: ChatCitation[] = [
    { label: `服务总览 · ${svc.name}`, route: `/services?service=${svc.id}` },
  ]

  const lines: string[] = [
    `当前会话绑定于业务服务 **${svc.name}**（所属项目：${project?.name ?? svc.projectId}）：`,
    '',
    `- **实例运行聚合状态**：\`${svc.runtimeRollupStatus}\`（共 ${svc.instances.length} 个部署实例）`,
    `- **入口检查（独立于实例状态）**：\`${svc.entryCheck.status}\` · \`${svc.entryCheck.url}\` · HTTP \`${svc.entryCheck.httpCode ?? '缺测/超时'}\` · 延迟 \`${formatMetric(svc.entryCheck.latencyMs, 'ms')}\``,
  ]

  if (svc.entryCheck.note) {
    lines.push(`- **入口说明**：${svc.entryCheck.note}`)
  }

  lines.push('', '**部署实例分布（项目 → 服务 → 部署实例 → 服务器）**：')
  for (const inst of svc.instances) {
    const host = ops.serverById(inst.hostId)
    const tab = inst.runtimeType === 'docker' ? 'docker' : 'systemd'
    lines.push(
      `- \`${host?.name ?? inst.hostId}\` (\`${inst.hostId}\`) · ${inst.runtimeType} \`${inst.targetObjectId}\` · 状态 \`${inst.status}\` · ${inst.version}${inst.note ? ` —— ${inst.note}` : ''}`,
    )
    citations.push({
      label: `${inst.hostId} · ${inst.targetObjectId}`,
      route: `/hosts/${inst.hostId}?tab=${tab}&focus=${encodeURIComponent(inst.targetObjectId)}`,
    })
  }

  const endpoints = ops.getEndpointsByService(svc.id)
  if (endpoints.length > 0) {
    lines.push('', '**关联域名入口**：')
    for (const ep of endpoints) {
      lines.push(
        `- \`${ep.fqdn}\`：DNS ${ep.dnsMatch ? '匹配' : '不一致'} · TLS \`${ep.tlsStatus}\`（剩余 ${formatMetric(ep.tlsDaysLeft, ' 天')}）· HTTP \`${ep.httpStatus ?? '超时'}\``,
      )
      citations.push({ label: `域名入口 · ${ep.fqdn}`, route: `/domains?endpoint=${ep.id}` })
    }
  }

  if (svc.opsNote) {
    lines.push('', `**运维备注**：${svc.opsNote}`)
  }

  return { content: lines.join('\n'), citations: dedupeCitations(citations) }
}

function buildDomainReply(targetId: string): { content: string; citations: ChatCitation[] } {
  const ops = useOpsStore()
  const ep = ops.endpointById(targetId)
  const dom = ep ? ops.registeredDomainById(ep.registeredDomainId) : ops.registeredDomainById(targetId)

  const citations: ChatCitation[] = []

  if (ep) {
    citations.push({ label: `域名入口 · ${ep.fqdn}`, route: `/domains?endpoint=${ep.id}` })
    const lines: string[] = [
      `当前会话绑定于主机名入口 **\`${ep.fqdn}\`**（所属注册域：\`${dom?.domain ?? ep.registeredDomainId}\`）：`,
      '',
      `- **DNS 单点观测**：${ep.recordType} 期望 \`${ep.expectedValue}\` / 观测 \`${ep.observedValue ?? '缺测'}\`（${ep.dnsMatch ? '一致' : '不匹配'}）`,
      `- **单点声明**：${ep.singlePointDisclaimer}`,
      `- **TLS 与 HTTP**：证书 \`${ep.tlsStatus}\`（${ep.tlsIssuer}，剩余 ${formatMetric(ep.tlsDaysLeft, ' 天')}）· HTTP \`${ep.httpStatus ?? '超时/缺测'}\` · 延迟 \`${formatMetric(ep.httpLatencyMs, 'ms')}\``,
    ]
    if (ep.diagnosticNote) {
      lines.push(`- **诊断摘要**：${ep.diagnosticNote}`)
    }
    if (dom) {
      lines.push(
        `- **注册域到期状态**：${dom.domain} 由 ${dom.registrar} 托管，剩余 **${dom.daysUntilExpiry} 天**（${dom.autoRenew ? '自动续费' : '手动续费'}）。`,
      )
    }
    if (ep.linkedHostId && ep.linkedNginxSiteId) {
      citations.push({
        label: `${ep.linkedHostId} · Nginx 站点`,
        route: `/hosts/${ep.linkedHostId}?tab=nginx&focus=${encodeURIComponent(ep.linkedNginxSiteId)}`,
      })
    }
    if (ep.linkedServiceId) {
      const svc = ops.serviceById(ep.linkedServiceId)
      citations.push({
        label: `关联服务 · ${svc?.name ?? ep.linkedServiceId}`,
        route: `/services?service=${ep.linkedServiceId}`,
      })
    }
    return { content: lines.join('\n'), citations: dedupeCitations(citations) }
  }

  if (dom) {
    const childEndpoints = ops.getEndpointsByDomain(dom.id)
    citations.push({ label: `注册域 · ${dom.domain}`, route: `/domains?domain=${dom.id}` })
    const lines: string[] = [
      `当前会话绑定于注册域 **\`${dom.domain}\`**（与主机名入口解析状态分离管理）：`,
      '',
      `- **注册商与续费**：${dom.registrar} · ${dom.autoRenew ? '已开启自动续费' : '**未开启自动续费（需手动续费）**'}`,
      `- **到期时间**：\`${dom.expiresAt}\`（剩余 **${dom.daysUntilExpiry} 天**）· DNSSEC：${dom.dnssec ? '已开启' : '未开启'}`,
      `- **权威 NS**：${dom.nameservers.join(', ')}`,
      '',
      `**下属主机名入口 (${childEndpoints.length})**：`,
    ]
    for (const item of childEndpoints) {
      lines.push(
        `- \`${item.fqdn}\`：DNS ${item.dnsMatch ? '匹配' : '异常'} · HTTP \`${item.httpStatus ?? '超时'}\` · TLS 剩余 \`${formatMetric(item.tlsDaysLeft, ' 天')}\``,
      )
      citations.push({ label: `查看 ${item.fqdn}`, route: `/domains?endpoint=${item.id}` })
    }
    return { content: lines.join('\n'), citations: dedupeCitations(citations) }
  }

  return {
    content: `未找到目标域名资产 \`${targetId}\`。`,
    citations: [{ label: '打开域名资产总览', route: '/domains' }],
  }
}

function buildGlobalReply(prompt: string): { content: string; citations: ChatCitation[] } {
  const ops = useOpsStore()
  const stats = ops.summaryStats.value
  const citations: ChatCitation[] = []

  // 若用户在全局提问具体某个关键词，精准聚焦
  if (/域名|证书|tls|dns|502|到期/i.test(prompt)) {
    const badEps = ops.hostnameEndpoints.value.filter((e) => e.endpointHealth !== 'ok')
    const expDoms = ops.registeredDomains.value.filter((d) => d.daysUntilExpiry <= 30)
    const lines: string[] = ['**全局域名资产与入口健康排查**：', '']
    for (const d of expDoms) {
      lines.push(
        `- [注册域临期] \`${d.domain}\`（${d.registrar}）仅剩 **${d.daysUntilExpiry} 天**到期，当前为${d.autoRenew ? '自动续费' : '**手动续费**'}。`,
      )
      citations.push({ label: `注册域 · ${d.domain}`, route: `/domains?domain=${d.id}` })
    }
    for (const e of badEps) {
      lines.push(
        `- [入口 ${e.endpointHealth}] \`${e.fqdn}\`：DNS ${e.dnsMatch ? '匹配' : '异常'} · HTTP \`${e.httpStatus ?? '超时'}\` · TLS 剩余 \`${formatMetric(e.tlsDaysLeft, ' 天')}\` —— ${e.diagnosticNote ?? ''}`,
      )
      citations.push({ label: `入口 · ${e.fqdn}`, route: `/domains?endpoint=${e.id}` })
    }
    if (expDoms.length === 0 && badEps.length === 0) {
      lines.push('- 当前全部注册域续费正常，所有主机名入口 HTTP 与 TLS 均健康。')
    }
    return { content: lines.join('\n'), citations: dedupeCitations(citations) }
  }

  const lines: string[] = [
    `**全局只读巡检摘要**（${stats.totalServers} 台服务器：在线 ${stats.onlineServers} · 旧样本 ${stats.staleServers} · 断联 ${stats.disconnectedServers}）：`,
    '',
  ]

  const abnormalServers = ops.servers.value.filter(
    (s) => s.anomalies.length > 0 || s.probeStatus !== 'online',
  )
  if (abnormalServers.length === 0) {
    lines.push('- 当前所有服务器探针在线且无未处理异常。')
  } else {
    for (const srv of abnormalServers) {
      const topAnom = srv.anomalies[0]
      lines.push(
        `- **${srv.name} (\`${srv.id}\`)** [${srv.probeStatus}]：${topAnom ? `${topAnom.title}（共 ${srv.anomalies.length} 项异常）` : srv.probeNote ?? '探针状态非实时'}`,
      )
      citations.push({
        label: `${srv.id} · ${topAnom ? topAnom.targetLabel : '监控详情'}`,
        route: topAnom
          ? `/hosts/${srv.id}?tab=${topAnom.targetTab}&focus=${encodeURIComponent(topAnom.targetObjectId)}`
          : `/hosts/${srv.id}?tab=monitoring`,
      })
    }
  }

  const partialMissingHosts = ops.servers.value.filter(
    (s) => s.probeStatus === 'online' && (s.metrics.diskMaxPct === null || s.metrics.netTxMbps === null),
  )
  if (partialMissingHosts.length > 0) {
    lines.push(
      '',
      `- **指标缺测提示**：${partialMissingHosts.map((h) => `\`${h.id}\``).join('、')} 存在部分字段缺测（null），界面保留缺测语义不按 0 展示。`,
    )
  }

  citations.push({ label: '查看服务总览', route: '/services' })
  return { content: lines.join('\n'), citations: dedupeCitations(citations) }
}

function dedupeCitations(list: ChatCitation[]): ChatCitation[] {
  const seen = new Set<string>()
  const out: ChatCitation[] = []
  for (const item of list) {
    if (!seen.has(item.route)) {
      seen.add(item.route)
      out.push(item)
    }
  }
  return out.slice(0, 4)
}

function generateAssistantReply(
  scope: ChatScope,
  prompt: string,
): {
  content: string
  citations: ChatCitation[]
  readOnlyGuardTriggered: boolean
} {
  if (detectReadOnlyViolation(prompt)) {
    const refusal = buildReadOnlyRefusal(scope, prompt)
    return {
      ...refusal,
      readOnlyGuardTriggered: true,
    }
  }

  if (scope.type === 'host' && scope.targetId) {
    return { ...buildHostReply(scope.targetId, prompt), readOnlyGuardTriggered: false }
  }
  if (scope.type === 'service' && scope.targetId) {
    return { ...buildServiceReply(scope.targetId), readOnlyGuardTriggered: false }
  }
  if (scope.type === 'domain' && scope.targetId) {
    return { ...buildDomainReply(scope.targetId), readOnlyGuardTriggered: false }
  }
  return { ...buildGlobalReply(prompt), readOnlyGuardTriggered: false }
}

async function sendMessage(rawContent: string): Promise<ChatMessage | undefined> {
  const content = rawContent.trim()
  if (!content) return undefined

  let session = activeSession.value
  if (!session) {
    session = createSession(DEFAULT_GLOBAL_SCOPE)
  }

  const userMsg: ChatMessage = {
    id: uid('msg'),
    role: 'user',
    content,
    createdAt: nowIso(),
  }
  session.messages.push(userMsg)
  session.updatedAt = userMsg.createdAt
  if (session.messages.length === 1 && session.title.endsWith('排查会话')) {
    session.title = `${session.scope.label} · ${content.slice(0, 14)}`
  }
  persistSessions()

  isResponding.value = true
  // 轻微异步延迟模拟主服务器侧只读分析响应
  await new Promise((resolve) => setTimeout(resolve, 180))

  const result = generateAssistantReply(session.scope, content)
  const assistantMsg: ChatMessage = {
    id: uid('msg'),
    role: 'assistant',
    content: result.content,
    createdAt: nowIso(),
    citations: result.citations,
    readOnlyGuardTriggered: result.readOnlyGuardTriggered,
  }

  session.messages.push(assistantMsg)
  session.updatedAt = assistantMsg.createdAt
  isResponding.value = false
  persistSessions()

  if (result.readOnlyGuardTriggered) {
    const ops = useOpsStore()
    ops.appendAuditLog({
      actor: 'claude-readonly',
      hostId: session.scope.type === 'host' ? session.scope.targetId : undefined,
      targetType: 'claude',
      targetLabel: session.scope.label,
      action: '只读保护拦截写操作指令',
      result: 'blocked',
      detail: `已拒绝在对话中执行变更请求：「${content.slice(0, 80)}」。`,
      viaConfirmation: false,
    })
  }

  return assistantMsg
}

function getSuggestedPrompts(scope?: ChatScope): string[] {
  const target = scope ?? activeScope.value
  if (target.type === 'host') {
    return [
      '总结这台主机当前的异常根因与排查顺序',
      '查看去重磁盘挂载点与探针新鲜度情况',
      '帮我直接重启异常服务（测试只读保护）',
    ]
  }
  if (target.type === 'service') {
    return [
      '对比该服务的实例运行状态与外部入口检查',
      '哪个节点承载着当前流量？风险点在哪里？',
      '直接帮我重启失败实例（测试只读保护）',
    ]
  }
  if (target.type === 'domain') {
    return [
      '分析 DNS 解析、TLS 证书与后端站点链路',
      '当前单点观测有哪些需要注意的局限？',
      '帮我重载对应主机的 Nginx（测试只读保护）',
    ]
  }
  const ops = useOpsStore()
  const primaryHost = ops.servers.value[0]
  const guardPrompt = primaryHost
    ? `帮我登录 ${primaryHost.id} 重启异常服务（测试只读保护）`
    : '帮我直接重启一台主机上的服务（测试只读保护）'

  return [
    '汇总当前纳管主机的实时负载、异常与探针新鲜度',
    '有哪些磁盘高水位、容器异常或需要关注的 Nginx 站点？',
    guardPrompt,
  ]
}

export function useClaudeStore() {
  return {
    isOpen,
    sessions,
    sortedSessions,
    activeSessionId,
    activeSession,
    activeScope,
    isResponding,
    openDrawer,
    closeDrawer,
    toggleDrawer,
    openWithScope,
    createSession,
    selectSession,
    deleteSession,
    sendMessage,
    getSuggestedPrompts,
    resetSessions,
  }
}
