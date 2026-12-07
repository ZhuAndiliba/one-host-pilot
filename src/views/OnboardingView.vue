<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowLeft,
  ArrowRight,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Copy,
  Database,
  Eye,
  EyeOff,
  Globe,
  KeyRound,
  Layers,
  Loader2,
  Monitor,
  Moon,
  Plus,
  RefreshCw,
  Rocket,
  Server,
  ShieldCheck,
  Sparkles,
  Sun,
  Terminal,
  XCircle,
} from 'lucide-vue-next'
import OhpLogo from '@/components/brand/OhpLogo.vue'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Input, Switch } from '@/components/ui'
import { formatFullLocalTime } from '@/components/host/hostFormat'
import { ohpApi } from '@/lib/api'
import { useClaudeStore } from '@/stores/claude'
import { useOnboardingStore } from '@/stores/onboarding'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { useThemeStore } from '@/stores/theme'
import type { ClaudeAPIFormat } from '@/types/claude'
import type {
  DNSProviderKind,
  RegisterHostResponse,
  ServerNode,
  ThemeMode,
} from '@/types/domain'

const route = useRoute()
const router = useRouter()
const onboardingStore = useOnboardingStore()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()
const claudeStore = useClaudeStore()
const themeStore = useThemeStore()

const isLooseleaf = themeStore.isLooseleaf
const status = onboardingStore.status

const isRevisitMode = computed(() => {
  const raw = route.query.revisit
  const flag = (Array.isArray(raw) ? raw[0] : raw) === '1'
  return flag && onboardingStore.completed.value
})

const STEPS = [
  { id: 1, title: '基础与安全', subtitle: '探针地址与密钥' },
  { id: 2, title: '接入主机', subtitle: '部署首台探针' },
  { id: 3, title: '扩展能力', subtitle: '按需开启插件' },
  { id: 4, title: '就绪总览', subtitle: '确认进入面板' },
] as const

const activeStep = ref<number>(1)
const skippedSteps = ref<string[]>([])

const themeOptions: { mode: ThemeMode; label: string; icon: typeof Sun }[] = [
  { mode: 'light', label: '日间', icon: Sun },
  { mode: 'dark', label: '夜间', icon: Moon },
  { mode: 'system', label: '跟随', icon: Monitor },
]

// ==================== Step 1: 基础与安全 ====================
const probeServerUrl = ref('')
const probeUrlAutoSuggested = ref(false)
const changeAdminKey = ref(false)
const currentAdminKey = ref('')
const newAdminKey = ref('')
const confirmAdminKey = ref('')
const showCurrentKey = ref(false)
const showNewKey = ref(false)
const step1Saving = ref(false)
const step1Error = ref<string | null>(null)
const step1Success = ref<string | null>(null)

function suggestProbeServerUrl(): string {
  if (typeof window === 'undefined') return 'http://127.0.0.1:19114'
  const host = window.location.hostname || '127.0.0.1'
  return `http://${host}:19114`
}

function isPlaceholderProbeUrl(raw: string): boolean {
  const clean = raw.trim().toLowerCase()
  return !clean || clean.includes('your-master-ip')
}

function validateProbeUrl(raw: string): string | null {
  const clean = raw.trim().replace(/\/+$/, '')
  if (!clean) return '请填写主控探针上报地址（如 http://203.0.113.10:19114）。'
  if (isPlaceholderProbeUrl(clean)) {
    return '请将占位地址 your-master-ip 替换为实际可访问的主控 IP 或域名。'
  }
  try {
    const parsed = new URL(clean)
    if ((parsed.protocol !== 'http:' && parsed.protocol !== 'https:') || !parsed.hostname) {
      return '主控探针上报地址必须以 http:// 或 https:// 开头且包含有效主机名。'
    }
  } catch {
    return '主控探针上报地址格式不正确，请检查协议、主机名与端口。'
  }
  return null
}

const cleanProbeServerUrl = computed(() => probeServerUrl.value.trim().replace(/\/+$/, ''))

const requiresCurrentAdminKey = computed(
  () => Boolean(status.value?.completed) && status.value?.adminKeySource !== 'none',
)

const adminKeySourceLabel = computed(() => {
  const src = status.value?.adminKeySource
  if (src === 'db') return '数据库自定义密钥'
  if (src === 'none') return '未启用鉴权'
  return '初始 .env 密钥'
})

function applyProbeSuggestion() {
  probeServerUrl.value = suggestProbeServerUrl()
  probeUrlAutoSuggested.value = true
  step1Error.value = null
}

async function handleStep1Next() {
  step1Error.value = null
  step1Success.value = null

  const urlErr = validateProbeUrl(probeServerUrl.value)
  if (urlErr) {
    step1Error.value = urlErr
    return
  }

  const payload: {
    probeServerUrl: string
    currentStep?: number
    newAdminKey?: string
    currentAdminKey?: string
  } = {
    probeServerUrl: cleanProbeServerUrl.value,
  }
  if (!isRevisitMode.value) {
    payload.currentStep = 2
  }

  if (changeAdminKey.value) {
    const nextKey = newAdminKey.value.trim()
    const confirmKey = confirmAdminKey.value.trim()
    if (requiresCurrentAdminKey.value && !currentAdminKey.value.trim()) {
      step1Error.value = '修改已完成的管理密钥需填写当前管理密钥。'
      return
    }
    if (nextKey.length < 8) {
      step1Error.value = '新管理密钥长度不能少于 8 位。'
      return
    }
    if (nextKey.length > 256) {
      step1Error.value = '新管理密钥长度不能超过 256 位。'
      return
    }
    if (nextKey !== confirmKey) {
      step1Error.value = '两次输入的新管理密钥不一致，请核对。'
      return
    }
    payload.newAdminKey = nextKey
    if (currentAdminKey.value.trim()) {
      payload.currentAdminKey = currentAdminKey.value.trim()
    }
  }

  step1Saving.value = true
  try {
    await onboardingStore.updateConfig(payload)
    if (changeAdminKey.value) {
      currentAdminKey.value = ''
      newAdminKey.value = ''
      confirmAdminKey.value = ''
      changeAdminKey.value = false
      step1Success.value = '主控地址与自定义管理密钥已保存，当前浏览器会话已自动刷新。'
    }
    activeStep.value = 2
  } catch (err) {
    step1Error.value = err instanceof Error ? err.message : '保存基础配置失败，请重试。'
  } finally {
    step1Saving.value = false
  }
}

// ==================== Step 2: 接入第一台主机 ====================
const servers = computed<ServerNode[]>(() => opsStore.servers.value)
const onlineServers = computed<ServerNode[]>(() =>
  servers.value.filter((s) => s.probeStatus === 'online'),
)

const showAddHostForm = ref(true)
const hostMode = ref<'local' | 'remote'>('local')
const hostName = ref('主控宿主机')
const hostId = ref('host-master')
const hostIdManuallyEdited = ref(false)
const hostIp = ref('')
const hostRegion = ref('')
const registeringHost = ref(false)
const hostFormError = ref<string | null>(null)
const registeredHost = ref<RegisterHostResponse | null>(null)
const registeredServerUrl = ref('')

// Live 3s heartbeat polling for newly registered host
const checkingHeartbeat = ref(false)
let heartbeatTimer: ReturnType<typeof setInterval> | null = null

const registeredServerNode = computed<ServerNode | undefined>(() => {
  const id = registeredHost.value?.hostId
  if (!id) return undefined
  return servers.value.find((s) => s.id === id)
})

const registeredHostOnline = computed(
  () => registeredServerNode.value?.probeStatus === 'online',
)

// Optional SSH quick setup
const includeSshPubkey = ref(true)
const sshPanelOpen = ref(false)
const sshTargetHostId = ref('')
const sshHost = ref('host.docker.internal')
const sshPort = ref('22')
const sshUser = ref('root')
const sshSaving = ref(false)
const sshResult = ref<{ ok: boolean; message: string } | null>(null)

// Copy state
const copiedKey = ref<'install' | 'pubkey' | null>(null)
let copiedTimer: ReturnType<typeof setTimeout> | null = null

function slugifyHostId(input: string): string {
  const ascii = input
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 48)
  if (ascii.length >= 2) {
    return ascii.startsWith('host-') ? ascii : `host-${ascii}`
  }
  return ''
}

watch(hostName, (val) => {
  if (hostMode.value === 'local' && !hostIdManuallyEdited.value && val.trim() === '主控宿主机') {
    hostId.value = 'host-master'
    return
  }
  if (!hostIdManuallyEdited.value) {
    const slug = slugifyHostId(val)
    if (slug) hostId.value = slug
  }
})

watch(hostIp, (val) => {
  if (hostMode.value === 'remote' && val.trim() && !sshHost.value.trim()) {
    sshHost.value = val.trim()
  }
})

function switchHostMode(mode: 'local' | 'remote') {
  hostMode.value = mode
  hostFormError.value = null
  hostIdManuallyEdited.value = false
  if (mode === 'local') {
    hostName.value = '主控宿主机'
    hostId.value = 'host-master'
    hostIp.value = ''
    hostRegion.value = '本机'
    sshHost.value = 'host.docker.internal'
  } else {
    hostName.value = ''
    hostId.value = ''
    hostIp.value = ''
    hostRegion.value = ''
    sshHost.value = ''
  }
}

const effectiveHostProbeUrl = computed(() =>
  hostMode.value === 'local'
    ? 'http://127.0.0.1:19114'
    : cleanProbeServerUrl.value || status.value?.probeServerUrl || suggestProbeServerUrl(),
)

function shellSingleQuote(value: string): string {
  return `'${value.replace(/'/g, "'\\''")}'`
}

const masterSshPubkey = computed(() => status.value?.masterSshPubkey?.trim() ?? '')

const installCommand = computed(() => {
  if (!registeredHost.value) return ''
  const srv = registeredServerUrl.value || effectiveHostProbeUrl.value
  const base = `curl -fsSL "${srv}/install/probe.sh" | sudo bash -s -- --server "${srv}" --host-id "${registeredHost.value.hostId}" --cred-id "${registeredHost.value.credentialId}" --token "${registeredHost.value.token}"`
  if (includeSshPubkey.value && masterSshPubkey.value) {
    const singleLineKey = masterSshPubkey.value.replace(/[\r\n]+/g, ' ')
    return `${base} --ssh-pubkey ${shellSingleQuote(singleLineKey)}`
  }
  return base
})

const masterPubkeyCommand = computed(() => {
  const pubkey = masterSshPubkey.value
  if (!pubkey) return ''
  return `mkdir -p ~/.ssh && chmod 700 ~/.ssh && echo ${shellSingleQuote(pubkey.replace(/[\r\n]+/g, ' '))} >> ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys`
})

const effectiveSshHostId = computed(
  () => registeredHost.value?.hostId || sshTargetHostId.value || servers.value[0]?.id || '',
)

function stopHeartbeatPolling() {
  if (heartbeatTimer) {
    clearInterval(heartbeatTimer)
    heartbeatTimer = null
  }
}

async function pollHeartbeatOnce() {
  if (checkingHeartbeat.value) return
  checkingHeartbeat.value = true
  try {
    await Promise.allSettled([opsStore.refreshHosts(), onboardingStore.fetchStatus(true)])
    if (registeredHostOnline.value) {
      stopHeartbeatPolling()
    }
  } finally {
    checkingHeartbeat.value = false
  }
}

function startHeartbeatPolling() {
  stopHeartbeatPolling()
  heartbeatTimer = setInterval(() => {
    if (activeStep.value !== 2 || registeredHostOnline.value) {
      stopHeartbeatPolling()
      return
    }
    void pollHeartbeatOnce()
  }, 3_000)
}

watch(activeStep, (step) => {
  if (step !== 2) {
    stopHeartbeatPolling()
  } else if (registeredHost.value && !registeredHostOnline.value) {
    startHeartbeatPolling()
  }
  if (step === 3) {
    void hydrateStep3()
  }
})

async function handleRegisterHost() {
  hostFormError.value = null
  const name = hostName.value.trim()
  const id = hostId.value.trim().toLowerCase()
  if (!name) {
    hostFormError.value = '请填写主机名称（如 主控宿主机 或 香港生产机）。'
    return
  }
  if (!/^[a-z0-9][a-z0-9-]{1,62}$/.test(id)) {
    hostFormError.value = '主机 ID 需为 2–63 位小写字母、数字或连字符（如 host-master）。'
    return
  }
  registeringHost.value = true
  try {
    const res = await opsStore.registerHost({
      id,
      name,
      ip: hostIp.value.trim() || undefined,
      region: hostRegion.value.trim() || undefined,
    })
    registeredHost.value = res
    registeredServerUrl.value = effectiveHostProbeUrl.value
    sshTargetHostId.value = res.hostId
    if (hostMode.value === 'local') {
      sshHost.value = 'host.docker.internal'
    } else if (hostIp.value.trim()) {
      sshHost.value = hostIp.value.trim()
    }
    sshResult.value = null
    startHeartbeatPolling()
  } catch (err) {
    hostFormError.value = err instanceof Error ? err.message : '创建主机失败，请检查主机 ID 是否已存在。'
  } finally {
    registeringHost.value = false
  }
}

async function handleSaveAndTestSsh() {
  const targetId = effectiveSshHostId.value
  if (!targetId) {
    sshResult.value = { ok: false, message: '请先创建或选择一台目标主机。' }
    return
  }
  const cleanHost = sshHost.value.trim()
  const portNum = Number.parseInt(sshPort.value.trim() || '22', 10)
  const cleanUser = sshUser.value.trim() || 'root'
  if (!cleanHost) {
    sshResult.value = { ok: false, message: '请填写 SSH 主机地址（如 host.docker.internal 或服务器 IP）。' }
    return
  }
  if (!Number.isFinite(portNum) || portNum < 1 || portNum > 65535) {
    sshResult.value = { ok: false, message: 'SSH 端口需为 1–65535 的有效整数。' }
    return
  }

  sshSaving.value = true
  sshResult.value = null
  try {
    await ohpApi.saveHostSshConfig(targetId, {
      sshHost: cleanHost,
      sshPort: portNum,
      sshUser: cleanUser,
      pubkeyInstalled: true,
    })
    const test = await ohpApi.testHostSsh(targetId)
    if (test.ok) {
      const detail = [test.remoteHostname, test.remoteOs, `${test.latencyMs}ms`]
        .filter(Boolean)
        .join(' · ')
      sshResult.value = {
        ok: true,
        message: `SSH 免密连通成功（${detail || test.sshTarget}）`,
      }
    } else {
      sshResult.value = {
        ok: false,
        message: test.message || 'SSH 测试未通过，请确认目标主机已写入主控公钥。',
      }
    }
  } catch (err) {
    sshResult.value = {
      ok: false,
      message: err instanceof Error ? err.message : '保存或测试 SSH 配置失败。',
    }
  } finally {
    sshSaving.value = false
  }
}

async function copyText(text: string, key: 'install' | 'pubkey') {
  if (!text) return
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
    } else {
      const ta = document.createElement('textarea')
      ta.value = text
      ta.style.position = 'fixed'
      ta.style.opacity = '0'
      document.body.appendChild(ta)
      ta.select()
      document.execCommand('copy')
      document.body.removeChild(ta)
    }
    copiedKey.value = key
    if (copiedTimer) clearTimeout(copiedTimer)
    copiedTimer = setTimeout(() => {
      copiedKey.value = null
    }, 2200)
  } catch {
    opsStore.setFeedback('warn', '浏览器剪贴板受限，请手动选中命令复制。')
  }
}

function addSkippedStep(key: string): string[] {
  return Array.from(new Set([...skippedSteps.value, key]))
}

function removeSkippedStep(key: string): string[] {
  return skippedSteps.value.filter((k) => k !== key)
}

async function handleStep2Skip() {
  stopHeartbeatPolling()
  const nextSkipped = addSkippedStep('hosts')
  skippedSteps.value = nextSkipped
  if (!isRevisitMode.value) {
    try {
      await onboardingStore.updateConfig({ currentStep: 3, skippedSteps: nextSkipped })
    } catch {
      // 不阻断本地前进，最终完成时会统一提交
    }
  }
  activeStep.value = 3
}

async function handleStep2Next() {
  stopHeartbeatPolling()
  const hasAnyHost = servers.value.length > 0 || (status.value?.hostCount ?? 0) > 0
  const nextSkipped = hasAnyHost ? removeSkippedStep('hosts') : addSkippedStep('hosts')
  skippedSteps.value = nextSkipped
  if (!isRevisitMode.value) {
    try {
      await onboardingStore.updateConfig({ currentStep: 3, skippedSteps: nextSkipped })
    } catch {
      // ignore transient error
    }
  }
  activeStep.value = 3
}

// ==================== Step 3: 按需启用扩展能力 ====================
const domainsEnabled = computed(() => pluginStore.isEnabled('domains'))
const btPanelEnabled = computed(() => pluginStore.isEnabled('bt-panel'))
const claudeConfig = computed(() => claudeStore.config.value)
const dnsAccounts = computed(() => opsStore.dnsAccounts.value)

// Expandable DNS quick-add form
const dnsFormOpen = ref(false)
const dnsProvider = ref<DNSProviderKind>('cloudflare')
const dnsAccountName = ref('')
const dnsCfToken = ref('')
const dnsAliyunId = ref('')
const dnsAliyunSecret = ref('')
const dnsTencentSecretId = ref('')
const dnsTencentSecretKey = ref('')
const dnsDnspodTokenId = ref('')
const dnsDnspodToken = ref('')
const dnsSaving = ref(false)
const dnsTesting = ref(false)
const dnsFeedback = ref<{ ok: boolean; message: string } | null>(null)

const defaultDnsAccountName = computed(() => {
  switch (dnsProvider.value) {
    case 'cloudflare':
      return 'Cloudflare 主账号'
    case 'aliyun':
      return '阿里云 DNS 主账号'
    case 'tencentcloud':
      return '腾讯云 DNS 主账号'
    case 'dnspod':
      return 'DNSPod 主账号'
  }
})

function selectDnsProvider(next: DNSProviderKind) {
  dnsProvider.value = next
  dnsFeedback.value = null
}

// Expandable Claude quick-config form
const claudeFormOpen = ref(false)
const claudeApiFormat = ref<ClaudeAPIFormat>('anthropic')
const claudeBaseUrl = ref('https://api.anthropic.com')
const claudeApiKey = ref('')
const claudeModel = ref('')
const showClaudeKey = ref(false)
const claudeSaving = ref(false)
const claudeFeedback = ref<{ ok: boolean; message: string } | null>(null)

async function hydrateStep3() {
  await Promise.allSettled([
    pluginStore.hydratePlugins(),
    claudeStore.loadConfig(true),
  ])
  if (pluginStore.isEnabled('domains')) {
    void opsStore.refreshDnsAccounts()
  }
  const cfg = claudeStore.config.value
  if (cfg) {
    claudeApiFormat.value = cfg.apiFormat
    claudeBaseUrl.value = cfg.baseUrl || (cfg.apiFormat === 'openai' ? 'https://api.openai.com/v1' : 'https://api.anthropic.com')
    claudeModel.value = cfg.defaultModel || ''
  }
}

function handleToggleDomains(next: boolean) {
  pluginStore.setPluginEnabled('domains', next)
  if (next) {
    void opsStore.refreshDnsAccounts()
  } else {
    dnsFormOpen.value = false
  }
}

function handleToggleBtPanel(next: boolean) {
  pluginStore.setPluginEnabled('bt-panel', next)
}

function handleClaudeFormatChange(fmt: ClaudeAPIFormat) {
  claudeApiFormat.value = fmt
  if (fmt === 'openai' && claudeBaseUrl.value === 'https://api.anthropic.com') {
    claudeBaseUrl.value = 'https://api.openai.com/v1'
  } else if (fmt === 'anthropic' && claudeBaseUrl.value === 'https://api.openai.com/v1') {
    claudeBaseUrl.value = 'https://api.anthropic.com'
  }
}

function buildDnsCredsPayload(): {
  error?: string
  creds?: {
    cloudflareApiToken?: string
    aliyunAccessKeyId?: string
    aliyunAccessKeySecret?: string
    tencentCloudSecretId?: string
    tencentCloudSecretKey?: string
    dnspodTokenId?: string
    dnspodToken?: string
  }
} {
  switch (dnsProvider.value) {
    case 'cloudflare': {
      const token = dnsCfToken.value.trim()
      if (!token) return { error: '请填写 Cloudflare API Token。' }
      return { creds: { cloudflareApiToken: token } }
    }
    case 'aliyun': {
      const akId = dnsAliyunId.value.trim()
      const akSecret = dnsAliyunSecret.value.trim()
      if (!akId || !akSecret) return { error: '请填写阿里云 AccessKey ID 与 AccessKey Secret。' }
      return { creds: { aliyunAccessKeyId: akId, aliyunAccessKeySecret: akSecret } }
    }
    case 'tencentcloud': {
      const sid = dnsTencentSecretId.value.trim()
      const skey = dnsTencentSecretKey.value.trim()
      if (!sid || !skey) return { error: '请填写腾讯云 SecretId 与 SecretKey。' }
      return { creds: { tencentCloudSecretId: sid, tencentCloudSecretKey: skey } }
    }
    case 'dnspod': {
      const tid = dnsDnspodTokenId.value.trim()
      const tok = dnsDnspodToken.value.trim()
      if (!tid || !tok) return { error: '请填写 DNSPod Token ID 与 Token。' }
      return { creds: { dnspodTokenId: tid, dnspodToken: tok } }
    }
  }
}

async function handleTestDnsDraft() {
  dnsFeedback.value = null
  const { error, creds } = buildDnsCredsPayload()
  if (error || !creds) {
    dnsFeedback.value = { ok: false, message: error || '请先完整填写凭证。' }
    return
  }
  dnsTesting.value = true
  try {
    const res = await ohpApi.testDnsProviders({
      provider: dnsProvider.value,
      ...creds,
    })
    const item = res.results[0]
    dnsFeedback.value = {
      ok: res.ok && Boolean(item?.ok),
      message: item?.message || (res.ok ? '连通测试成功。' : '连通测试失败，请核对凭证。'),
    }
  } catch (err) {
    dnsFeedback.value = {
      ok: false,
      message: err instanceof Error ? err.message : 'DNS 连通测试失败。',
    }
  } finally {
    dnsTesting.value = false
  }
}

async function handleSaveDnsAccount() {
  dnsFeedback.value = null
  const name = dnsAccountName.value.trim() || defaultDnsAccountName.value
  const { error, creds } = buildDnsCredsPayload()
  if (error || !creds) {
    dnsFeedback.value = { ok: false, message: error || '请完整填写凭证。' }
    return
  }
  dnsSaving.value = true
  try {
    const res = await ohpApi.createDnsAccount({
      provider: dnsProvider.value,
      name,
      enabled: true,
      ...creds,
    })
    if (res.ok) {
      dnsFeedback.value = { ok: true, message: res.message || `已保存账号「${name}」。` }
      dnsAccountName.value = ''
      dnsCfToken.value = ''
      dnsAliyunId.value = ''
      dnsAliyunSecret.value = ''
      dnsTencentSecretId.value = ''
      dnsTencentSecretKey.value = ''
      dnsDnspodTokenId.value = ''
      dnsDnspodToken.value = ''
      await opsStore.refreshDnsAccounts()
    } else {
      dnsFeedback.value = { ok: false, message: res.message || '保存 DNS 账号失败。' }
    }
  } catch (err) {
    dnsFeedback.value = {
      ok: false,
      message: err instanceof Error ? err.message : '保存 DNS 账号失败。',
    }
  } finally {
    dnsSaving.value = false
  }
}

async function handleSaveAndTestClaude() {
  claudeFeedback.value = null
  const baseUrl = claudeBaseUrl.value.trim().replace(/\/+$/, '')
  const apiKey = claudeApiKey.value.trim()
  const model = claudeModel.value.trim()
  if (!baseUrl || !/^https?:\/\/\S+$/i.test(baseUrl)) {
    claudeFeedback.value = { ok: false, message: '请填写有效的 Base URL（以 http:// 或 https:// 开头）。' }
    return
  }
  if (!apiKey && !claudeConfig.value?.hasApiKey) {
    claudeFeedback.value = { ok: false, message: '请填写 API Key。' }
    return
  }
  claudeSaving.value = true
  try {
    await claudeStore.saveConfig({
      apiFormat: claudeApiFormat.value,
      baseUrl,
      ...(apiKey ? { apiKey } : {}),
      ...(model ? { defaultModel: model } : {}),
    })
    claudeApiKey.value = ''
    const test = await claudeStore.testConfig({
      apiFormat: claudeApiFormat.value,
      baseUrl,
      ...(model ? { model } : {}),
    })
    claudeFeedback.value = {
      ok: test.ok,
      message: test.ok
        ? `已保存并连通成功（${test.model || model || '默认模型'} · ${test.latencyMs}ms）`
        : test.message || '配置已保存，但连通测试未通过，请核对 Base URL / API Key / 模型名。',
    }
  } catch (err) {
    claudeFeedback.value = {
      ok: false,
      message: err instanceof Error ? err.message : '保存或测试 Claude AI 配置失败。',
    }
  } finally {
    claudeSaving.value = false
  }
}

async function handleStep3Skip() {
  const nextSkipped = addSkippedStep('extensions')
  skippedSteps.value = nextSkipped
  if (!isRevisitMode.value) {
    try {
      await onboardingStore.updateConfig({ currentStep: 4, skippedSteps: nextSkipped })
    } catch {
      // ignore
    }
  }
  activeStep.value = 4
}

async function handleStep3Next() {
  const nextSkipped = removeSkippedStep('extensions')
  skippedSteps.value = nextSkipped
  if (!isRevisitMode.value) {
    try {
      await onboardingStore.updateConfig({ currentStep: 4, skippedSteps: nextSkipped })
    } catch {
      // ignore
    }
  }
  activeStep.value = 4
}

// ==================== Step 4: 完成与进入控制台 ====================
const completing = ref(false)
const completeError = ref<string | null>(null)

const summaryProbeUrl = computed(
  () => cleanProbeServerUrl.value || status.value?.probeServerUrl || '未设置',
)

const summaryHostCount = computed(() =>
  Math.max(servers.value.length, status.value?.hostCount ?? 0),
)

const summaryOnlineHostCount = computed(() =>
  Math.max(onlineServers.value.length, status.value?.onlineHostCount ?? 0),
)

const enabledExtensionNames = computed<string[]>(() => {
  const list: string[] = []
  if (domainsEnabled.value) list.push('域名与 DNS 巡检')
  if (btPanelEnabled.value) list.push('宝塔面板联动')
  if (claudeConfig.value?.configured) list.push('Claude AI（已配置）')
  else list.push('Claude AI（待配 API）')
  return list
})

async function handleFinishOnboarding() {
  completeError.value = null
  if (isRevisitMode.value) {
    await router.push('/')
    return
  }

  const urlErr = validateProbeUrl(summaryProbeUrl.value)
  if (urlErr) {
    completeError.value = urlErr
    return
  }

  completing.value = true
  try {
    await onboardingStore.complete({
      probeServerUrl: cleanProbeServerUrl.value || status.value?.probeServerUrl,
      skippedSteps: skippedSteps.value,
    })
    void opsStore.refreshAll()
    await router.replace('/')
  } catch (err) {
    completeError.value = err instanceof Error ? err.message : '完成初始化失败，请检查配置后重试。'
  } finally {
    completing.value = false
  }
}

function canJumpToStep(stepId: number): boolean {
  if (isRevisitMode.value) return true
  return stepId <= activeStep.value
}

function goStep(stepId: number) {
  if (!canJumpToStep(stepId)) return
  activeStep.value = stepId
}

function returnToDashboard() {
  void router.push('/')
}

onMounted(async () => {
  const [res] = await Promise.all([
    onboardingStore.fetchStatus(true),
    opsStore.refreshHosts(),
    pluginStore.hydratePlugins(),
    claudeStore.loadConfig(true),
  ])

  skippedSteps.value = [...(res.skippedSteps ?? [])]

  if (res.probeServerUrl && !res.probeServerUrlIsPlaceholder) {
    probeServerUrl.value = res.probeServerUrl
    probeUrlAutoSuggested.value = false
  } else {
    probeServerUrl.value = suggestProbeServerUrl()
    probeUrlAutoSuggested.value = true
  }

  showAddHostForm.value = opsStore.servers.value.length === 0 && res.hostCount === 0
  if (opsStore.servers.value[0]) {
    sshTargetHostId.value = opsStore.servers.value[0].id
  }

  if (isRevisitMode.value) {
    activeStep.value = 1
  } else {
    activeStep.value = Math.min(4, Math.max(1, res.currentStep || 1))
  }
})

onBeforeUnmount(() => {
  stopHeartbeatPolling()
  if (copiedTimer) {
    clearTimeout(copiedTimer)
    copiedTimer = null
  }
})
</script>

<template>
  <div class="min-h-dvh bg-background text-foreground">
    <!-- Top Header -->
    <header class="sticky top-0 z-20 border-b border-border bg-surface/92 backdrop-blur-md">
      <div class="mx-auto flex max-w-4xl flex-wrap items-center justify-between gap-3 px-4 py-3 sm:px-6">
        <div class="flex min-w-0 items-center gap-2.5">
          <OhpLogo size="sm" />
          <div class="min-w-0 leading-tight">
            <div class="flex items-center gap-2">
              <h1 class="font-hand truncate text-[15px] font-semibold tracking-tight text-ink">
                OH Pilot 初始化引导
              </h1>
              <Badge :variant="isRevisitMode ? 'secondary' : 'warn'" size="xs">
                {{ isRevisitMode ? '浏览模式' : '首次配置' }}
              </Badge>
            </div>
            <p class="hidden text-[11px] text-ink-muted sm:block">
              完成基础地址确认、主机接入与扩展按需启用，数分钟内就绪
            </p>
          </div>
        </div>

        <div class="flex items-center gap-2">
          <!-- Light / Dark / System quick toggle -->
          <div
            role="group"
            aria-label="明暗模式切换"
            class="inline-flex items-center rounded-md border border-border bg-muted/40 p-0.5"
          >
            <button
              v-for="opt in themeOptions"
              :key="opt.mode"
              type="button"
              class="inline-flex h-6 cursor-pointer items-center gap-1 rounded-[4px] px-2 text-[11px] font-medium transition-colors"
              :class="
                themeStore.mode.value === opt.mode
                  ? 'bg-card text-foreground shadow-xs'
                  : 'text-muted-foreground hover:text-foreground'
              "
              :title="opt.label"
              @click="themeStore.setMode(opt.mode)"
            >
              <component :is="opt.icon" class="h-3 w-3" aria-hidden="true" />
              <span class="hidden sm:inline">{{ opt.label }}</span>
            </button>
          </div>

          <Button
            v-if="isRevisitMode"
            size="xs"
            variant="outline"
            @click="returnToDashboard"
          >
            <ArrowLeft class="h-3 w-3" />
            <span>返回面板</span>
          </Button>
        </div>
      </div>
    </header>

    <!-- Main Centered Wizard Container -->
    <main class="mx-auto flex w-full max-w-4xl flex-col gap-5 px-4 py-6 sm:px-6 sm:py-8">
      <!-- 4-Step Progress Stepper -->
      <nav aria-label="初始化步骤" class="grid grid-cols-2 gap-2 sm:grid-cols-4">
        <button
          v-for="item in STEPS"
          :key="item.id"
          type="button"
          :disabled="!canJumpToStep(item.id)"
          class="flex items-center gap-2.5 rounded-lg border px-3 py-2.5 text-left transition-all"
          :class="[
            activeStep === item.id
              ? isLooseleaf
                ? 'll-marker-highlight border-[1.5px] border-[var(--ll-border-strong)] bg-card text-ink'
                : 'border-foreground bg-card text-foreground shadow-[var(--ds-shadow-small)]'
              : item.id < activeStep
                ? 'cursor-pointer border-border bg-card/70 text-foreground hover:border-[var(--ds-gray-alpha-600)]'
                : canJumpToStep(item.id)
                  ? 'cursor-pointer border-border bg-card/50 text-muted-foreground hover:border-[var(--ds-gray-alpha-600)] hover:text-foreground'
                  : 'cursor-default border-border/70 bg-muted/20 text-muted-foreground/75',
          ]"
          @click="goStep(item.id)"
        >
          <span
            class="font-mono-num flex h-6 w-6 shrink-0 items-center justify-center rounded-full border text-xs font-semibold"
            :class="
              item.id < activeStep
                ? 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok'
                : activeStep === item.id
                  ? 'border-primary bg-primary text-primary-foreground'
                  : 'border-border bg-muted/60 text-muted-foreground'
            "
          >
            <Check v-if="item.id < activeStep" class="h-3.5 w-3.5" />
            <span v-else>{{ item.id }}</span>
          </span>
          <span class="min-w-0 flex-1">
            <span class="block truncate text-xs font-semibold">{{ item.title }}</span>
            <span class="block truncate text-[10.5px] text-ink-muted">{{ item.subtitle }}</span>
          </span>
        </button>
      </nav>

      <!-- ==================== Step 1: 基础与安全配置 ==================== -->
      <InkCard
        v-if="activeStep === 1"
        seed="onboarding-step-1"
        density="crisp"
        padding="md"
      >
        <div class="space-y-5">
          <div class="space-y-1">
            <div class="flex flex-wrap items-center gap-2">
              <h2 class="font-hand text-base font-semibold tracking-tight text-ink">
                第 1 步 · 基础与安全配置
              </h2>
              <Badge variant="secondary" size="xs">必填</Badge>
            </div>
            <p class="text-xs leading-relaxed text-ink-muted">
              确认被管服务器向主控上报数据的默认地址，并可按需将初始
              <code class="font-mono-num text-[11px] text-ink">.env</code>
              管理密钥替换为自定义密钥。
            </p>
          </div>

          <!-- 3-Chip Self-Check Strip -->
          <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
            <div class="flex items-center justify-between gap-2 rounded-lg border border-border bg-muted/25 px-3 py-2">
              <div class="flex items-center gap-2 text-xs text-ink">
                <Database class="h-3.5 w-3.5 text-ink-muted" />
                <span>PostgreSQL 数据库</span>
              </div>
              <Badge :variant="status?.checks.database ? 'ok' : 'warn'" size="xs">
                {{ status?.checks.database ? '正常' : '检查中' }}
              </Badge>
            </div>

            <div class="flex items-center justify-between gap-2 rounded-lg border border-border bg-muted/25 px-3 py-2">
              <div class="flex items-center gap-2 text-xs text-ink">
                <KeyRound class="h-3.5 w-3.5 text-ink-muted" />
                <span>主控 SSH 公钥</span>
              </div>
              <Badge :variant="status?.checks.masterSshKey ? 'ok' : 'warn'" size="xs">
                {{ status?.checks.masterSshKey ? '已就绪' : '未生成' }}
              </Badge>
            </div>

            <div class="flex items-center justify-between gap-2 rounded-lg border border-border bg-muted/25 px-3 py-2">
              <div class="flex items-center gap-2 text-xs text-ink">
                <Sparkles class="h-3.5 w-3.5 text-ink-muted" />
                <span>Claude 运行容器</span>
              </div>
              <Badge :variant="status?.checks.claudeRunner ? 'ok' : 'secondary'" size="xs">
                {{ status?.checks.claudeRunner ? '在线' : '未就绪' }}
              </Badge>
            </div>
          </div>

          <!-- Probe Server URL -->
          <div class="space-y-2 rounded-lg border border-border bg-card p-4">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <label for="onboarding-probe-url" class="text-xs font-semibold text-ink">
                主控探针上报地址
              </label>
              <div class="flex flex-wrap items-center gap-1.5">
                <Badge v-if="probeUrlAutoSuggested" variant="ok" size="xs">
                  已按当前访问地址智能预填
                </Badge>
                <Button
                  size="xs"
                  variant="ghost"
                  class="h-6 px-2 text-[11px]"
                  @click="applyProbeSuggestion"
                >
                  使用当前域名/IP
                </Button>
              </div>
            </div>

            <Input
              id="onboarding-probe-url"
              v-model="probeServerUrl"
              class="font-mono-num"
              placeholder="http://203.0.113.10:19114"
              @input="probeUrlAutoSuggested = false"
            />

            <p class="text-[11px] leading-relaxed text-ink-muted">
              供远端 Linux 服务器上的只读探针上报监控心跳与拉取安装脚本（默认端口
              <code class="font-mono-num text-ink">19114</code>）。若已绑定反代域名，可直接修改为对应
              <code class="font-mono-num text-ink">https://...</code> 地址。
            </p>
          </div>

          <!-- Optional Admin Key Override -->
          <div class="space-y-3 rounded-lg border border-border bg-card p-4">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="space-y-0.5">
                <div class="flex flex-wrap items-center gap-2">
                  <ShieldCheck class="h-4 w-4 text-ink-muted" />
                  <span class="text-xs font-semibold text-ink">管理密钥安全设置</span>
                  <Badge :variant="status?.adminKeySource === 'db' ? 'ok' : 'secondary'" size="xs">
                    {{ adminKeySourceLabel }}
                  </Badge>
                </div>
                <p class="text-[11px] text-ink-muted">
                  <template v-if="status?.adminKeyUpdatedAt">
                    上次数据库密钥更新：{{ formatFullLocalTime(status.adminKeyUpdatedAt) }}
                  </template>
                  <template v-else>
                    可选操作：设置自定义密钥并加密存入数据库，覆盖初始 .env 密钥。
                  </template>
                </p>
              </div>

              <label class="inline-flex cursor-pointer items-center gap-2 text-xs font-medium text-ink">
                <Switch
                  :model-value="changeAdminKey"
                  @update:model-value="(v) => (changeAdminKey = Boolean(v))"
                />
                <span>自定义新密钥</span>
              </label>
            </div>

            <div v-if="changeAdminKey" class="space-y-3 border-t border-border/70 pt-3">
              <div v-if="requiresCurrentAdminKey" class="space-y-1">
                <label for="onboarding-current-key" class="block text-xs font-medium text-ink">
                  当前管理密钥
                </label>
                <div class="relative">
                  <Input
                    id="onboarding-current-key"
                    v-model="currentAdminKey"
                    :type="showCurrentKey ? 'text' : 'password'"
                    class="font-mono-num pr-9"
                    autocomplete="current-password"
                    placeholder="输入当前生效的管理密钥"
                  />
                  <button
                    type="button"
                    class="absolute right-2 top-1/2 -translate-y-1/2 cursor-pointer text-muted-foreground hover:text-foreground"
                    @click="showCurrentKey = !showCurrentKey"
                  >
                    <EyeOff v-if="showCurrentKey" class="h-3.5 w-3.5" />
                    <Eye v-else class="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>

              <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div class="space-y-1">
                  <label for="onboarding-new-key" class="block text-xs font-medium text-ink">
                    新管理密钥（≥ 8 位）
                  </label>
                  <div class="relative">
                    <Input
                      id="onboarding-new-key"
                      v-model="newAdminKey"
                      :type="showNewKey ? 'text' : 'password'"
                      class="font-mono-num pr-9"
                      autocomplete="new-password"
                      placeholder="输入新的自定义密钥"
                    />
                    <button
                      type="button"
                      class="absolute right-2 top-1/2 -translate-y-1/2 cursor-pointer text-muted-foreground hover:text-foreground"
                      @click="showNewKey = !showNewKey"
                    >
                      <EyeOff v-if="showNewKey" class="h-3.5 w-3.5" />
                      <Eye v-else class="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>

                <div class="space-y-1">
                  <label for="onboarding-confirm-key" class="block text-xs font-medium text-ink">
                    确认新管理密钥
                  </label>
                  <Input
                    id="onboarding-confirm-key"
                    v-model="confirmAdminKey"
                    :type="showNewKey ? 'text' : 'password'"
                    class="font-mono-num"
                    autocomplete="new-password"
                    placeholder="再次输入新密钥"
                  />
                </div>
              </div>

              <p class="text-[11px] leading-relaxed text-ink-muted">
                密钥将以 PBKDF2-SHA256 哈希保存并立即刷新当前浏览器会话（无需重新登录）。如不慎遗忘，可在主控
                <code class="font-mono-num text-ink">.env</code>
                中设置
                <code class="font-mono-num text-ink">OHP_FORCE_ENV_ADMIN_KEY=true</code>
                并重启
                <code class="font-mono-num text-ink">ohp-api</code>
                临时回退。
              </p>
            </div>
          </div>

          <div
            v-if="step1Error"
            role="alert"
            class="flex items-start gap-2 rounded-lg border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-xs text-status-danger"
          >
            <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
            <span>{{ step1Error }}</span>
          </div>

          <div
            v-if="step1Success"
            class="flex items-start gap-2 rounded-lg border border-[var(--ll-ok-border)] bg-status-ok-bg px-3 py-2 text-xs text-status-ok"
          >
            <CheckCircle2 class="mt-0.5 h-3.5 w-3.5 shrink-0" />
            <span>{{ step1Success }}</span>
          </div>

          <div class="flex items-center justify-end gap-2 border-t border-border pt-4">
            <Button :disabled="step1Saving" @click="handleStep1Next">
              <Loader2 v-if="step1Saving" class="h-3.5 w-3.5 animate-spin" />
              <span>{{ step1Saving ? '保存中…' : '保存并下一步' }}</span>
              <ArrowRight v-if="!step1Saving" class="h-3.5 w-3.5" />
            </Button>
          </div>
        </div>
      </InkCard>

      <!-- ==================== Step 2: 接入第一台主机 ==================== -->
      <InkCard
        v-else-if="activeStep === 2"
        seed="onboarding-step-2"
        density="crisp"
        padding="md"
      >
        <div class="space-y-5">
          <div class="space-y-1">
            <div class="flex flex-wrap items-center gap-2">
              <h2 class="font-hand text-base font-semibold tracking-tight text-ink">
                第 2 步 · 接入第一台主机
              </h2>
              <Badge variant="secondary" size="xs">可稍后再接</Badge>
            </div>
            <p class="text-xs leading-relaxed text-ink-muted">
              部署只读探针后即可在面板查看实时 CPU、内存、磁盘、Docker 与端口拓扑；若暂时无需接入，可直接跳过。
            </p>
          </div>

          <!-- Detected Existing / Online Hosts Summary -->
          <div
            v-if="servers.length > 0"
            class="space-y-3 rounded-lg border border-[var(--ll-ok-border)] bg-status-ok-bg/60 p-4"
          >
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex items-center gap-2">
                <CheckCircle2 class="h-4 w-4 text-status-ok" />
                <span class="text-xs font-semibold text-ink">
                  {{
                    onlineServers.length > 0
                      ? `已检测到 ${onlineServers.length} 台上线主机（共 ${servers.length} 台受管）`
                      : `已检测到 ${servers.length} 台已注册主机`
                  }}
                </span>
              </div>
              <div class="flex items-center gap-1.5">
                <Button
                  size="xs"
                  variant="outline"
                  :disabled="checkingHeartbeat"
                  @click="pollHeartbeatOnce"
                >
                  <RefreshCw class="h-3 w-3" :class="checkingHeartbeat ? 'animate-spin' : ''" />
                  <span>刷新状态</span>
                </Button>
                <Button
                  size="xs"
                  variant="outline"
                  @click="showAddHostForm = !showAddHostForm"
                >
                  <Plus class="h-3 w-3" />
                  <span>{{ showAddHostForm ? '收起添加表单' : '继续接入一台新主机' }}</span>
                </Button>
              </div>
            </div>

            <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <div
                v-for="srv in servers"
                :key="srv.id"
                class="flex items-center justify-between gap-2 rounded-md border border-border bg-card px-3 py-2 text-xs"
              >
                <div class="min-w-0 flex-1">
                  <div class="flex items-center gap-1.5">
                    <span class="truncate font-semibold text-ink">{{ srv.name }}</span>
                    <span class="font-mono-num text-[10.5px] text-ink-muted">{{ srv.id }}</span>
                  </div>
                  <p class="truncate text-[11px] text-ink-muted">
                    {{ srv.os || 'Linux' }}
                    <span v-if="srv.ip"> · {{ srv.ip }}</span>
                    <span v-if="srv.metrics.cpuPct !== null"> · CPU {{ srv.metrics.cpuPct.toFixed(0) }}%</span>
                  </p>
                </div>
                <InkBadge
                  :status="
                    srv.probeStatus === 'online'
                      ? 'online'
                      : srv.probeStatus === 'stale'
                        ? 'stale'
                        : 'offline'
                  "
                  :label="
                    srv.probeStatus === 'online'
                      ? '在线'
                      : srv.probeStatus === 'stale'
                        ? '旧样本'
                        : '断联'
                  "
                  size="xs"
                />
              </div>
            </div>
          </div>

          <!-- Add First Host Panel -->
          <div
            v-if="showAddHostForm"
            class="space-y-4 rounded-lg border border-border bg-card p-4"
          >
            <!-- Mode Toggle -->
            <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <button
                type="button"
                class="flex cursor-pointer items-start gap-2.5 rounded-lg border p-3 text-left transition-colors"
                :class="
                  hostMode === 'local'
                    ? 'border-foreground bg-muted/40 text-foreground'
                    : 'border-border bg-card text-muted-foreground hover:border-[var(--ds-gray-alpha-600)] hover:text-foreground'
                "
                @click="switchHostMode('local')"
              >
                <Server class="mt-0.5 h-4 w-4 shrink-0" />
                <div class="min-w-0">
                  <div class="flex items-center gap-1.5 text-xs font-semibold text-ink">
                    <span>当前宿主机</span>
                    <Badge variant="ok" size="xs">推荐</Badge>
                  </div>
                  <p class="mt-0.5 text-[11px] text-ink-muted">
                    监控部署 OH Pilot 的当前 Linux 宿主机，通过本机回环上报
                  </p>
                </div>
              </button>

              <button
                type="button"
                class="flex cursor-pointer items-start gap-2.5 rounded-lg border p-3 text-left transition-colors"
                :class="
                  hostMode === 'remote'
                    ? 'border-foreground bg-muted/40 text-foreground'
                    : 'border-border bg-card text-muted-foreground hover:border-[var(--ds-gray-alpha-600)] hover:text-foreground'
                "
                @click="switchHostMode('remote')"
              >
                <Globe class="mt-0.5 h-4 w-4 shrink-0" />
                <div class="min-w-0">
                  <div class="text-xs font-semibold text-ink">远端 Linux 服务器</div>
                  <p class="mt-0.5 text-[11px] text-ink-muted">
                    通过第 1 步确认的主控地址接入公网或内网中的其他主机
                  </p>
                </div>
              </button>
            </div>

            <!-- Registration Form -->
            <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div class="space-y-1">
                <label for="ob-host-name" class="block text-xs font-medium text-ink">
                  主机显示名称
                </label>
                <Input
                  id="ob-host-name"
                  v-model="hostName"
                  :placeholder="hostMode === 'local' ? '主控宿主机' : '如：香港生产机 / krA'"
                />
              </div>

              <div class="space-y-1">
                <label for="ob-host-id" class="block text-xs font-medium text-ink">
                  主机唯一 ID
                </label>
                <Input
                  id="ob-host-id"
                  v-model="hostId"
                  class="font-mono-num"
                  placeholder="host-master"
                  @input="hostIdManuallyEdited = true"
                />
              </div>

              <div v-if="hostMode === 'remote'" class="space-y-1">
                <label for="ob-host-ip" class="block text-xs font-medium text-ink">
                  主机 IP（可选）
                </label>
                <Input
                  id="ob-host-ip"
                  v-model="hostIp"
                  class="font-mono-num"
                  placeholder="203.0.113.20"
                />
              </div>

              <div v-if="hostMode === 'remote'" class="space-y-1">
                <label for="ob-host-region" class="block text-xs font-medium text-ink">
                  地域 / 机房标签（可选）
                </label>
                <Input
                  id="ob-host-region"
                  v-model="hostRegion"
                  placeholder="如：东京 / 阿里云华东"
                />
              </div>
            </div>

            <div class="flex flex-wrap items-center justify-between gap-2 text-[11px] text-ink-muted">
              <span>
                本次安装上报地址：
                <code class="font-mono-num text-ink">{{ effectiveHostProbeUrl }}</code>
              </span>
              <Button
                size="sm"
                :disabled="registeringHost"
                @click="handleRegisterHost"
              >
                <Loader2 v-if="registeringHost" class="h-3.5 w-3.5 animate-spin" />
                <Terminal v-else class="h-3.5 w-3.5" />
                <span>{{ registeringHost ? '正在生成命令…' : '创建主机并生成安装命令' }}</span>
              </Button>
            </div>

            <div
              v-if="hostFormError"
              role="alert"
              class="flex items-start gap-2 rounded-lg border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-xs text-status-danger"
            >
              <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span>{{ hostFormError }}</span>
            </div>

            <!-- Generated One-Line Install Command + Live Heartbeat -->
            <div
              v-if="registeredHost"
              class="space-y-3 rounded-lg border border-border bg-muted/25 p-3.5"
            >
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex items-center gap-2 text-xs font-semibold text-ink">
                  <Terminal class="h-3.5 w-3.5 text-ink-muted" />
                  <span>在目标主机终端执行以下一键安装命令</span>
                </div>
                <Button
                  size="xs"
                  :variant="copiedKey === 'install' ? 'default' : 'outline'"
                  @click="copyText(installCommand, 'install')"
                >
                  <Check v-if="copiedKey === 'install'" class="h-3 w-3" />
                  <Copy v-else class="h-3 w-3" />
                  <span>{{ copiedKey === 'install' ? '已复制命令' : '复制安装命令' }}</span>
                </Button>
              </div>

              <label
                v-if="masterSshPubkey"
                class="flex cursor-pointer items-start gap-2 rounded-md border border-border/80 bg-card/85 px-3 py-2 text-xs transition-colors hover:bg-card"
              >
                <input
                  v-model="includeSshPubkey"
                  type="checkbox"
                  class="mt-0.5 h-3.5 w-3.5 shrink-0 cursor-pointer accent-primary"
                />
                <span class="min-w-0 leading-snug">
                  <span class="font-medium text-ink">同时写入主控 SSH 公钥（一键打通免密连接）</span>
                  <span class="block text-[11px] text-ink-muted">
                    写入 root 的 authorized_keys 并检测 sshd 公钥配置
                  </span>
                </span>
              </label>

              <pre
                class="font-mono-num overflow-x-auto rounded-md border border-border bg-card p-2.5 text-[11.5px] leading-relaxed text-ink select-all whitespace-pre-wrap break-all"
              >{{ installCommand }}</pre>

              <!-- Live 3s Heartbeat Status -->
              <div
                class="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-xs"
                :class="
                  registeredHostOnline
                    ? 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok'
                    : 'border-border bg-card text-ink-2'
                "
              >
                <div class="flex items-center gap-2">
                  <CheckCircle2 v-if="registeredHostOnline" class="h-4 w-4 shrink-0" />
                  <Loader2 v-else class="h-3.5 w-3.5 shrink-0 animate-spin" />
                  <span class="font-medium">
                    {{
                      registeredHostOnline
                        ? `探针已上线（${registeredHost.name} · ${registeredHost.hostId}）`
                        : '等待探针首次上报…（每 3 秒自动检测）'
                    }}
                  </span>
                </div>

                <Button
                  v-if="!registeredHostOnline"
                  size="xs"
                  variant="outline"
                  :disabled="checkingHeartbeat"
                  @click="pollHeartbeatOnce"
                >
                  <RefreshCw class="h-3 w-3" :class="checkingHeartbeat ? 'animate-spin' : ''" />
                  <span>立即检测</span>
                </Button>
              </div>
            </div>
          </div>

          <!-- Optional SSH Keyless Config Accordion -->
          <div class="rounded-lg border border-border bg-card">
            <button
              type="button"
              class="flex w-full cursor-pointer items-center justify-between gap-2 px-4 py-3 text-left text-xs font-semibold text-ink hover:bg-muted/30"
              @click="sshPanelOpen = !sshPanelOpen"
            >
              <span class="flex items-center gap-2">
                <KeyRound class="h-3.5 w-3.5 text-ink-muted" />
                <span>可选：顺手配置 SSH 免密（用于远程变更与网页终端）</span>
              </span>
              <ChevronUp v-if="sshPanelOpen" class="h-4 w-4 text-ink-muted" />
              <ChevronDown v-else class="h-4 w-4 text-ink-muted" />
            </button>

            <div v-if="sshPanelOpen" class="space-y-3 border-t border-border p-4">
              <div
                v-if="includeSshPubkey && masterSshPubkey"
                class="flex items-start gap-2 rounded-md border border-[var(--ll-ok-border)] bg-status-ok-bg/60 px-3 py-2 text-[11.5px] text-status-ok"
              >
                <CheckCircle2 class="mt-0.5 h-3.5 w-3.5 shrink-0" />
                <span>
                  若执行上方安装命令时已勾选写入公钥，可直接填写 SSH 地址点击测试连通，无需重复复制公钥。
                </span>
              </div>

              <div v-if="masterPubkeyCommand" class="space-y-1.5">
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <span class="text-xs font-medium text-ink">1. 在目标主机追加主控专用公钥</span>
                  <Button
                    size="xs"
                    :variant="copiedKey === 'pubkey' ? 'default' : 'outline'"
                    @click="copyText(masterPubkeyCommand, 'pubkey')"
                  >
                    <Check v-if="copiedKey === 'pubkey'" class="h-3 w-3" />
                    <Copy v-else class="h-3 w-3" />
                    <span>{{ copiedKey === 'pubkey' ? '已复制公钥命令' : '复制写入命令' }}</span>
                  </Button>
                </div>
                <pre
                  class="font-mono-num overflow-x-auto rounded-md border border-border bg-muted/25 p-2.5 text-[11px] leading-relaxed text-ink select-all"
                >{{ masterPubkeyCommand }}</pre>
              </div>
              <p v-else class="text-xs text-ink-muted">
                主控 SSH 公钥尚未生成，可稍后在单机详情页的「设置」中查看。
              </p>

              <div class="space-y-2">
                <span class="block text-xs font-medium text-ink">2. 填写目标主机 SSH 连接信息并测试</span>
                <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-4">
                  <div v-if="!registeredHost && servers.length > 1" class="space-y-1">
                    <label class="block text-[11px] text-ink-muted">目标主机</label>
                    <select
                      v-model="sshTargetHostId"
                      class="h-8 w-full rounded-md border border-border bg-card px-2 text-xs text-ink"
                    >
                      <option v-for="srv in servers" :key="srv.id" :value="srv.id">
                        {{ srv.name }} ({{ srv.id }})
                      </option>
                    </select>
                  </div>

                  <div class="space-y-1 sm:col-span-2">
                    <label for="ob-ssh-host" class="block text-[11px] text-ink-muted">SSH 主机地址</label>
                    <Input
                      id="ob-ssh-host"
                      v-model="sshHost"
                      size="sm"
                      class="font-mono-num"
                      placeholder="host.docker.internal 或服务器 IP"
                    />
                  </div>

                  <div class="space-y-1">
                    <label for="ob-ssh-port" class="block text-[11px] text-ink-muted">端口</label>
                    <Input id="ob-ssh-port" v-model="sshPort" size="sm" class="font-mono-num" placeholder="22" />
                  </div>

                  <div class="space-y-1">
                    <label for="ob-ssh-user" class="block text-[11px] text-ink-muted">用户名</label>
                    <Input id="ob-ssh-user" v-model="sshUser" size="sm" class="font-mono-num" placeholder="root" />
                  </div>
                </div>

                <div class="flex flex-wrap items-center justify-between gap-2 pt-1">
                  <span class="text-[11px] text-ink-muted">
                    {{
                      effectiveSshHostId
                        ? `目标主机 ID：${effectiveSshHostId}`
                        : '请先在上方创建主机，再保存并测试 SSH'
                    }}
                  </span>
                  <Button
                    size="xs"
                    variant="outline"
                    :disabled="sshSaving || !effectiveSshHostId"
                    @click="handleSaveAndTestSsh"
                  >
                    <Loader2 v-if="sshSaving" class="h-3 w-3 animate-spin" />
                    <span>{{ sshSaving ? '测试连接中…' : '保存并测试 SSH' }}</span>
                  </Button>
                </div>

                <div
                  v-if="sshResult"
                  class="flex items-start gap-2 rounded-md border px-3 py-2 text-xs"
                  :class="
                    sshResult.ok
                      ? 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok'
                      : 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
                  "
                >
                  <CheckCircle2 v-if="sshResult.ok" class="mt-0.5 h-3.5 w-3.5 shrink-0" />
                  <XCircle v-else class="mt-0.5 h-3.5 w-3.5 shrink-0" />
                  <span>{{ sshResult.message }}</span>
                </div>
              </div>
            </div>
          </div>

          <div class="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-4">
            <Button variant="outline" @click="activeStep = 1">
              <ArrowLeft class="h-3.5 w-3.5" />
              <span>上一步</span>
            </Button>
            <div class="flex flex-wrap items-center gap-2">
              <Button variant="ghost" @click="handleStep2Skip">
                <span>稍后再接，先跳过</span>
              </Button>
              <Button @click="handleStep2Next">
                <span>下一步</span>
                <ArrowRight class="h-3.5 w-3.5" />
              </Button>
            </div>
          </div>
        </div>
      </InkCard>

      <!-- ==================== Step 3: 按需启用扩展能力 ==================== -->
      <InkCard
        v-else-if="activeStep === 3"
        seed="onboarding-step-3"
        density="crisp"
        padding="md"
      >
        <div class="space-y-5">
          <div class="space-y-1">
            <div class="flex flex-wrap items-center gap-2">
              <h2 class="font-hand text-base font-semibold tracking-tight text-ink">
                第 3 步 · 按需启用扩展能力
              </h2>
              <Badge variant="secondary" size="xs">全部可选</Badge>
            </div>
            <p class="text-xs leading-relaxed text-ink-muted">
              所有扩展均可在进入控制台后随时在「插件与设置」中开启、停用或补充凭据。
            </p>
          </div>

          <div class="space-y-3">
            <!-- Card 1: Domains & DNS -->
            <div class="rounded-lg border border-border bg-card p-4">
              <div class="flex flex-wrap items-start justify-between gap-3">
                <div class="flex min-w-0 flex-1 items-start gap-3">
                  <span class="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-md border border-border bg-muted/50 text-ink">
                    <Globe class="h-4 w-4" />
                  </span>
                  <div class="min-w-0 flex-1 space-y-1">
                    <div class="flex flex-wrap items-center gap-2">
                      <span class="text-xs font-semibold text-ink">域名与 DNS 巡检</span>
                      <Badge v-if="dnsAccounts.length > 0" variant="ok" size="xs" mono>
                        已配置 {{ dnsAccounts.length }} 个账号
                      </Badge>
                    </div>
                    <p class="text-xs text-ink-muted">
                      接入 Cloudflare、阿里云、腾讯云 DNS 或 DNSPod，自动巡检站点 TLS 证书、HTTP 存活与解析一致性。
                    </p>
                  </div>
                </div>

                <div class="flex items-center gap-2">
                  <Button
                    v-if="domainsEnabled"
                    size="xs"
                    variant="outline"
                    @click="dnsFormOpen = !dnsFormOpen"
                  >
                    <span>{{ dnsFormOpen ? '收起快配' : '快速添加 DNS 账号' }}</span>
                  </Button>
                  <Switch
                    :model-value="domainsEnabled"
                    aria-label="启用域名与 DNS 巡检"
                    @update:model-value="(v) => handleToggleDomains(Boolean(v))"
                  />
                </div>
              </div>

              <!-- Expandable Inline DNS Account Form -->
              <div
                v-if="domainsEnabled && dnsFormOpen"
                class="mt-3 space-y-3 border-t border-border/70 pt-3"
              >
                <div class="flex flex-wrap items-center gap-2">
                  <button
                    type="button"
                    class="h-7 cursor-pointer rounded-md border px-2.5 text-xs font-medium transition-colors"
                    :class="
                      dnsProvider === 'cloudflare'
                        ? 'border-primary bg-primary text-primary-foreground'
                        : 'border-border bg-card text-muted-foreground hover:text-foreground'
                    "
                    @click="selectDnsProvider('cloudflare')"
                  >
                    Cloudflare
                  </button>
                  <button
                    type="button"
                    class="h-7 cursor-pointer rounded-md border px-2.5 text-xs font-medium transition-colors"
                    :class="
                      dnsProvider === 'aliyun'
                        ? 'border-primary bg-primary text-primary-foreground'
                        : 'border-border bg-card text-muted-foreground hover:text-foreground'
                    "
                    @click="selectDnsProvider('aliyun')"
                  >
                    阿里云 DNS
                  </button>
                  <button
                    type="button"
                    class="h-7 cursor-pointer rounded-md border px-2.5 text-xs font-medium transition-colors"
                    :class="
                      dnsProvider === 'tencentcloud'
                        ? 'border-primary bg-primary text-primary-foreground'
                        : 'border-border bg-card text-muted-foreground hover:text-foreground'
                    "
                    @click="selectDnsProvider('tencentcloud')"
                  >
                    腾讯云 API 3.0
                  </button>
                  <button
                    type="button"
                    class="h-7 cursor-pointer rounded-md border px-2.5 text-xs font-medium transition-colors"
                    :class="
                      dnsProvider === 'dnspod'
                        ? 'border-primary bg-primary text-primary-foreground'
                        : 'border-border bg-card text-muted-foreground hover:text-foreground'
                    "
                    @click="selectDnsProvider('dnspod')"
                  >
                    DNSPod (Token)
                  </button>
                </div>

                <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                  <div class="space-y-1">
                    <label class="block text-[11px] font-medium text-ink">账号备注名</label>
                    <Input
                      v-model="dnsAccountName"
                      size="sm"
                      :placeholder="defaultDnsAccountName"
                    />
                  </div>

                  <div v-if="dnsProvider === 'cloudflare'" class="space-y-1">
                    <label class="block text-[11px] font-medium text-ink">Cloudflare API Token</label>
                    <Input
                      v-model="dnsCfToken"
                      size="sm"
                      type="password"
                      class="font-mono-num"
                      placeholder="具备 Zone:Read 与 DNS:Edit 权限"
                    />
                  </div>

                  <template v-else-if="dnsProvider === 'aliyun'">
                    <div class="space-y-1">
                      <label class="block text-[11px] font-medium text-ink">AccessKey ID</label>
                      <Input
                        v-model="dnsAliyunId"
                        size="sm"
                        class="font-mono-num"
                        placeholder="LTAI..."
                      />
                    </div>
                    <div class="space-y-1 sm:col-span-2">
                      <label class="block text-[11px] font-medium text-ink">AccessKey Secret</label>
                      <Input
                        v-model="dnsAliyunSecret"
                        size="sm"
                        type="password"
                        class="font-mono-num"
                        placeholder="输入阿里云 AccessKey Secret"
                      />
                    </div>
                  </template>

                  <template v-else-if="dnsProvider === 'tencentcloud'">
                    <div class="space-y-1">
                      <label class="block text-[11px] font-medium text-ink">SecretId</label>
                      <Input
                        v-model="dnsTencentSecretId"
                        size="sm"
                        type="password"
                        class="font-mono-num"
                        placeholder="输入腾讯云 API 3.0 SecretId"
                      />
                    </div>
                    <div class="space-y-1 sm:col-span-2">
                      <label class="block text-[11px] font-medium text-ink">SecretKey</label>
                      <Input
                        v-model="dnsTencentSecretKey"
                        size="sm"
                        type="password"
                        class="font-mono-num"
                        placeholder="输入腾讯云 API 3.0 SecretKey"
                      />
                    </div>
                  </template>

                  <template v-else>
                    <div class="space-y-1">
                      <label class="block text-[11px] font-medium text-ink">Token ID</label>
                      <Input
                        v-model="dnsDnspodTokenId"
                        size="sm"
                        type="password"
                        class="font-mono-num"
                        placeholder="输入旧版 DNSPod Token ID"
                      />
                    </div>
                    <div class="space-y-1 sm:col-span-2">
                      <label class="block text-[11px] font-medium text-ink">Token</label>
                      <Input
                        v-model="dnsDnspodToken"
                        size="sm"
                        type="password"
                        class="font-mono-num"
                        placeholder="输入旧版 DNSPod Token"
                      />
                    </div>
                  </template>
                </div>

                <div class="flex flex-wrap items-center justify-end gap-2">
                  <Button
                    size="xs"
                    variant="outline"
                    :disabled="dnsTesting || dnsSaving"
                    @click="handleTestDnsDraft"
                  >
                    <Loader2 v-if="dnsTesting" class="h-3 w-3 animate-spin" />
                    <span>{{ dnsTesting ? '测试中…' : '测试连通' }}</span>
                  </Button>
                  <Button
                    size="xs"
                    :disabled="dnsSaving || dnsTesting"
                    @click="handleSaveDnsAccount"
                  >
                    <Loader2 v-if="dnsSaving" class="h-3 w-3 animate-spin" />
                    <span>{{ dnsSaving ? '保存中…' : '保存账号' }}</span>
                  </Button>
                </div>

                <div
                  v-if="dnsFeedback"
                  class="flex items-start gap-2 rounded-md border px-3 py-2 text-xs"
                  :class="
                    dnsFeedback.ok
                      ? 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok'
                      : 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
                  "
                >
                  <CheckCircle2 v-if="dnsFeedback.ok" class="mt-0.5 h-3.5 w-3.5 shrink-0" />
                  <XCircle v-else class="mt-0.5 h-3.5 w-3.5 shrink-0" />
                  <span>{{ dnsFeedback.message }}</span>
                </div>
              </div>
            </div>

            <!-- Card 2: BT Panel -->
            <div class="rounded-lg border border-border bg-card p-4">
              <div class="flex flex-wrap items-start justify-between gap-3">
                <div class="flex min-w-0 flex-1 items-start gap-3">
                  <span class="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-md border border-border bg-muted/50 text-ink">
                    <Layers class="h-4 w-4" />
                  </span>
                  <div class="min-w-0 flex-1 space-y-1">
                    <div class="flex flex-wrap items-center gap-2">
                      <span class="text-xs font-semibold text-ink">宝塔面板联动</span>
                      <Badge variant="outline" size="xs">按主机绑定</Badge>
                    </div>
                    <p class="text-xs text-ink-muted">
                      开启后可在单机详情页的「宝塔面板」标签按主机绑定面板地址与 API 密钥，纳管网站、项目与防火墙。
                    </p>
                  </div>
                </div>

                <Switch
                  :model-value="btPanelEnabled"
                  aria-label="启用宝塔面板联动"
                  @update:model-value="(v) => handleToggleBtPanel(Boolean(v))"
                />
              </div>
            </div>

            <!-- Card 3: Claude AI Core Assistant -->
            <div class="rounded-lg border border-border bg-card p-4">
              <div class="flex flex-wrap items-start justify-between gap-3">
                <div class="flex min-w-0 flex-1 items-start gap-3">
                  <span class="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-md border border-[var(--ds-purple-400)] bg-[var(--ds-purple-100)] text-[var(--ds-purple-900)]">
                    <Sparkles class="h-4 w-4" />
                  </span>
                  <div class="min-w-0 flex-1 space-y-1">
                    <div class="flex flex-wrap items-center gap-2">
                      <span class="text-xs font-semibold text-ink">Claude AI 运维助手</span>
                      <Badge variant="secondary" size="xs">系统核心</Badge>
                      <Badge v-if="claudeConfig?.configured" variant="ok" size="xs">
                        已配置 API
                      </Badge>
                      <Badge v-else variant="warn" size="xs">
                        未配置 API
                      </Badge>
                    </div>
                    <p class="text-xs text-ink-muted">
                      支持 Anthropic 原生与 OpenAI 兼容接口，结合实时监控与日志辅助排障与带审批变更。
                    </p>
                  </div>
                </div>

                <Button
                  size="xs"
                  variant="outline"
                  @click="claudeFormOpen = !claudeFormOpen"
                >
                  <span>{{ claudeFormOpen ? '收起配置' : claudeConfig?.configured ? '调整接口配置' : '快速配置 AI' }}</span>
                </Button>
              </div>

              <!-- Expandable Inline Claude Quick Config -->
              <div
                v-if="claudeFormOpen"
                class="mt-3 space-y-3 border-t border-border/70 pt-3"
              >
                <div class="flex flex-wrap items-center gap-2">
                  <button
                    type="button"
                    class="h-7 cursor-pointer rounded-md border px-2.5 text-xs font-medium transition-colors"
                    :class="
                      claudeApiFormat === 'anthropic'
                        ? 'border-primary bg-primary text-primary-foreground'
                        : 'border-border bg-card text-muted-foreground hover:text-foreground'
                    "
                    @click="handleClaudeFormatChange('anthropic')"
                  >
                    Anthropic 原生
                  </button>
                  <button
                    type="button"
                    class="h-7 cursor-pointer rounded-md border px-2.5 text-xs font-medium transition-colors"
                    :class="
                      claudeApiFormat === 'openai'
                        ? 'border-primary bg-primary text-primary-foreground'
                        : 'border-border bg-card text-muted-foreground hover:text-foreground'
                    "
                    @click="handleClaudeFormatChange('openai')"
                  >
                    OpenAI 兼容
                  </button>
                </div>

                <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                  <div class="space-y-1 sm:col-span-2">
                    <label class="block text-[11px] font-medium text-ink">Base URL</label>
                    <Input
                      v-model="claudeBaseUrl"
                      size="sm"
                      class="font-mono-num"
                      :placeholder="
                        claudeApiFormat === 'openai'
                          ? 'https://api.openai.com/v1'
                          : 'https://api.anthropic.com'
                      "
                    />
                  </div>

                  <div class="space-y-1">
                    <label class="block text-[11px] font-medium text-ink">API Key</label>
                    <div class="relative">
                      <Input
                        v-model="claudeApiKey"
                        size="sm"
                        :type="showClaudeKey ? 'text' : 'password'"
                        class="font-mono-num pr-8"
                        :placeholder="
                          claudeConfig?.hasApiKey
                            ? `已配置（${claudeConfig.apiKeyMasked || '留空则保持不变'}）`
                            : 'sk-...'
                        "
                      />
                      <button
                        type="button"
                        class="absolute right-2 top-1/2 -translate-y-1/2 cursor-pointer text-muted-foreground hover:text-foreground"
                        @click="showClaudeKey = !showClaudeKey"
                      >
                        <EyeOff v-if="showClaudeKey" class="h-3.5 w-3.5" />
                        <Eye v-else class="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>

                  <div class="space-y-1">
                    <label class="block text-[11px] font-medium text-ink">默认模型（可选）</label>
                    <Input
                      v-model="claudeModel"
                      size="sm"
                      class="font-mono-num"
                      placeholder="如 claude-sonnet-4-5"
                    />
                  </div>
                </div>

                <div class="flex justify-end">
                  <Button
                    size="xs"
                    :disabled="claudeSaving"
                    @click="handleSaveAndTestClaude"
                  >
                    <Loader2 v-if="claudeSaving" class="h-3 w-3 animate-spin" />
                    <span>{{ claudeSaving ? '保存并测试中…' : '保存并测试连通性' }}</span>
                  </Button>
                </div>

                <div
                  v-if="claudeFeedback"
                  class="flex items-start gap-2 rounded-md border px-3 py-2 text-xs"
                  :class="
                    claudeFeedback.ok
                      ? 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok'
                      : 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
                  "
                >
                  <CheckCircle2 v-if="claudeFeedback.ok" class="mt-0.5 h-3.5 w-3.5 shrink-0" />
                  <XCircle v-else class="mt-0.5 h-3.5 w-3.5 shrink-0" />
                  <span>{{ claudeFeedback.message }}</span>
                </div>
              </div>
            </div>
          </div>

          <div class="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-4">
            <Button variant="outline" @click="activeStep = 2">
              <ArrowLeft class="h-3.5 w-3.5" />
              <span>上一步</span>
            </Button>
            <div class="flex flex-wrap items-center gap-2">
              <Button variant="ghost" @click="handleStep3Skip">
                <span>全部跳过</span>
              </Button>
              <Button @click="handleStep3Next">
                <span>下一步</span>
                <ArrowRight class="h-3.5 w-3.5" />
              </Button>
            </div>
          </div>
        </div>
      </InkCard>

      <!-- ==================== Step 4: 就绪总览 & 进入控制台 ==================== -->
      <InkCard
        v-else
        seed="onboarding-step-4"
        density="crisp"
        padding="md"
      >
        <div class="space-y-5">
          <div class="space-y-1">
            <div class="flex flex-wrap items-center gap-2">
              <h2 class="font-hand text-base font-semibold tracking-tight text-ink">
                第 4 步 · 就绪总览
              </h2>
              <Badge variant="ok" size="xs">配置已就绪</Badge>
            </div>
            <p class="text-xs leading-relaxed text-ink-muted">
              核对以下初始化摘要后即可进入主控制台。所有参数均可随时在「插件与设置 → 系统设置」中调整。
            </p>
          </div>

          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div class="rounded-lg border border-border bg-muted/20 p-3.5">
              <div class="text-[11px] font-medium text-ink-muted">主控探针上报地址</div>
              <div class="font-mono-num mt-1 truncate text-xs font-semibold text-ink" :title="summaryProbeUrl">
                {{ summaryProbeUrl }}
              </div>
            </div>

            <div class="rounded-lg border border-border bg-muted/20 p-3.5">
              <div class="text-[11px] font-medium text-ink-muted">管理密钥来源</div>
              <div class="mt-1 flex items-center gap-2">
                <span class="text-xs font-semibold text-ink">{{ adminKeySourceLabel }}</span>
                <Badge :variant="status?.adminKeySource === 'db' ? 'ok' : 'secondary'" size="xs">
                  {{ status?.adminKeySource === 'db' ? '已自定义' : status?.adminKeySource === 'none' ? '免密' : '默认 .env' }}
                </Badge>
              </div>
            </div>

            <div class="rounded-lg border border-border bg-muted/20 p-3.5">
              <div class="text-[11px] font-medium text-ink-muted">受管主机状态</div>
              <div class="mt-1 text-xs font-semibold text-ink">
                <template v-if="summaryHostCount > 0">
                  已接入
                  <span class="font-mono-num">{{ summaryHostCount }}</span>
                  台（在线
                  <span class="font-mono-num text-status-ok">{{ summaryOnlineHostCount }}</span>
                  台）
                </template>
                <template v-else>
                  暂未接入主机（进入面板后随时可添加）
                </template>
              </div>
            </div>

            <div class="rounded-lg border border-border bg-muted/20 p-3.5">
              <div class="text-[11px] font-medium text-ink-muted">扩展能力状态</div>
              <div class="mt-1.5 flex flex-wrap gap-1.5">
                <Badge v-for="ext in enabledExtensionNames" :key="ext" variant="secondary" size="xs">
                  {{ ext }}
                </Badge>
              </div>
            </div>
          </div>

          <div
            v-if="completeError"
            role="alert"
            class="flex items-start gap-2 rounded-lg border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-xs text-status-danger"
          >
            <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
            <span>{{ completeError }}</span>
          </div>

          <div class="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-4">
            <Button variant="outline" @click="activeStep = 3">
              <ArrowLeft class="h-3.5 w-3.5" />
              <span>上一步</span>
            </Button>
            <Button :disabled="completing" @click="handleFinishOnboarding">
              <Loader2 v-if="completing" class="h-3.5 w-3.5 animate-spin" />
              <Rocket v-else class="h-3.5 w-3.5" />
              <span>
                {{
                  completing
                    ? '正在完成初始化…'
                    : isRevisitMode
                      ? '完成浏览并返回控制台'
                      : '完成初始化并进入控制台'
                }}
              </span>
            </Button>
          </div>
        </div>
      </InkCard>
    </main>
  </div>
</template>
