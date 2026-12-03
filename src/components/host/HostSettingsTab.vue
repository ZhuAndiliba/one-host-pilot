<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowUpRight,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Copy,
  KeyRound,
  Link2,
  Plug,
  RefreshCw,
  Rocket,
  RotateCcw,
  Save,
  Server,
  ShieldCheck,
  Terminal,
  Trash2,
} from 'lucide-vue-next'
import type {
  BtPanelBinding,
  HostCredentialSummary,
  HostSSHConfig,
  KernelInfoResponse,
  RemoteInstallProbeResponse,
  RotateCredentialResponse,
  ServerNode,
  TestHostSSHResponse,
} from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Input } from '@/components/ui'
import ClaudeHostPolicyCard from '@/components/claude/ClaudeHostPolicyCard.vue'
import { formatFullLocalTime, formatTimeShort } from './hostFormat'

const props = defineProps<{
  host: ServerNode
}>()

const router = useRouter()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()

const btEnabled = computed(() => pluginStore.isEnabled('bt-panel'))

function fallbackServerUrl(): string {
  if (typeof window === 'undefined') return 'http://127.0.0.1:19114'
  return `http://${window.location.hostname || '127.0.0.1'}:19114`
}

// 0. Kernel info (default probe server URL)
const kernelInfo = ref<KernelInfoResponse | null>(null)

// 1. Basic host metadata
const formName = ref('')
const formRegion = ref('')
const formProvider = ref('')
const formRole = ref('')
const formIp = ref('')
const savingMeta = ref(false)
const metaError = ref<string | null>(null)

// 2. Probe credentials
const credentials = ref<HostCredentialSummary[]>([])
const loadingCreds = ref(false)
const credsError = ref<string | null>(null)
const revokeOldOnRotate = ref(true)
const rotateLabel = ref('')
const rotatedResult = ref<RotateCredentialResponse | null>(null)
const onboardingServerUrl = ref(fallbackServerUrl())

// 3. Master SSH config & connectivity test
const sshConfig = ref<HostSSHConfig | null>(null)
const loadingSsh = ref(false)
const sshError = ref<string | null>(null)
const formSshHost = ref('')
const formSshPort = ref('22')
const formSshUser = ref('root')
const formPubkeyInstalled = ref(false)
const savingSsh = ref(false)
const testingSsh = ref(false)
const sshTestResult = ref<TestHostSSHResponse | null>(null)
const showPubkeyBox = ref(true)

// 4. One-click remote probe install (remote hosts only)
const remoteInstallServerUrl = ref(fallbackServerUrl())
const installDockerRo = ref(true)
const remoteInstallError = ref<string | null>(null)
const remoteInstallResult = ref<RemoteInstallProbeResponse | null>(null)

// 5. Optional Baota binding summary (host-scoped plugin)
const btBinding = ref<BtPanelBinding | null>(null)
const loadingBt = ref(false)

// Clipboard feedback
const copiedKey = ref<'rotate' | 'pubkey' | null>(null)
let copiedTimer: ReturnType<typeof setTimeout> | null = null

const isLocalHost = computed(() => Boolean(sshConfig.value?.isLocalHost))

const isSshConnected = computed(
  () =>
    Boolean(sshTestResult.value?.ok) ||
    sshConfig.value?.lastTestStatus === 'ok',
)

function syncMetaForm(h: ServerNode) {
  formName.value = h.name
  formRegion.value = h.region
  formProvider.value = h.provider
  formRole.value = h.role
  formIp.value = h.ip
}

const rotatedInstallCommand = computed(() => {
  if (!rotatedResult.value) return ''
  const srv = onboardingServerUrl.value.trim().replace(/\/+$/, '') || fallbackServerUrl()
  return `curl -fsSL "${srv}/install/probe.sh" | sudo bash -s -- --server "${srv}" --host-id "${rotatedResult.value.hostId}" --cred-id "${rotatedResult.value.credentialId}" --token "${rotatedResult.value.token}"`
})

async function copyText(text: string, key: 'rotate' | 'pubkey') {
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

async function loadKernelDefaults() {
  try {
    const info = await opsStore.getKernelInfo()
    kernelInfo.value = info
    if (info.defaultProbeServerUrl?.trim()) {
      onboardingServerUrl.value = info.defaultProbeServerUrl.trim()
      remoteInstallServerUrl.value = info.defaultProbeServerUrl.trim()
    }
  } catch {
    // fallback already set
  }
}

async function loadCredentials() {
  loadingCreds.value = true
  credsError.value = null
  try {
    credentials.value = await opsStore.listHostCredentials(props.host.id)
  } catch (err) {
    credsError.value = err instanceof Error ? err.message : '加载探针凭据失败'
  } finally {
    loadingCreds.value = false
  }
}

async function loadSshConfig() {
  loadingSsh.value = true
  sshError.value = null
  try {
    const cfg = await opsStore.getHostSshConfig(props.host.id)
    sshConfig.value = cfg
    formSshHost.value = cfg.sshHost || props.host.ip || ''
    formSshPort.value = String(cfg.sshPort || 22)
    formSshUser.value = cfg.sshUser || 'root'
    formPubkeyInstalled.value = Boolean(cfg.pubkeyInstalled)
    showPubkeyBox.value = cfg.lastTestStatus !== 'ok' && !cfg.pubkeyInstalled
  } catch (err) {
    sshError.value = err instanceof Error ? err.message : '加载主控 SSH 配置失败'
  } finally {
    loadingSsh.value = false
  }
}

async function loadBtSummary() {
  if (!btEnabled.value) {
    btBinding.value = null
    return
  }
  loadingBt.value = true
  try {
    btBinding.value = await opsStore.getBtBinding(props.host.id)
  } catch {
    btBinding.value = null
  } finally {
    loadingBt.value = false
  }
}

watch(
  () => props.host.id,
  () => {
    syncMetaForm(props.host)
    rotatedResult.value = null
    metaError.value = null
    sshTestResult.value = null
    remoteInstallError.value = null
    remoteInstallResult.value = null
    void loadKernelDefaults()
    void loadCredentials()
    void loadSshConfig()
    void loadBtSummary()
  },
  { immediate: true },
)

watch(btEnabled, () => {
  void loadBtSummary()
})

async function handleSaveMeta() {
  metaError.value = null
  const name = formName.value.trim()
  if (!name) {
    metaError.value = '主机名称不能为空。'
    return
  }
  savingMeta.value = true
  try {
    await opsStore.updateHostMeta(props.host.id, {
      name,
      region: formRegion.value.trim(),
      provider: formProvider.value.trim(),
      role: formRole.value.trim(),
      ip: formIp.value.trim(),
    })
  } catch (err) {
    metaError.value = err instanceof Error ? err.message : '保存基础信息失败'
  } finally {
    savingMeta.value = false
  }
}

function handleRotateCredential() {
  opsStore.requestRotateCredential(props.host.id, {
    label: rotateLabel.value.trim() || undefined,
    revokeExisting: revokeOldOnRotate.value,
    onRotated: (resp) => {
      rotatedResult.value = resp
      rotateLabel.value = ''
      void loadCredentials()
    },
  })
}

function handleRevokeCredential(cred: HostCredentialSummary) {
  opsStore.requestRevokeCredential(props.host.id, cred.credentialId, cred.label, () => {
    void loadCredentials()
  })
}

function parseSshPort(): number | null {
  const portNum = Number.parseInt(formSshPort.value, 10)
  if (!Number.isFinite(portNum) || portNum < 1 || portNum > 65535) {
    return null
  }
  return portNum
}

async function handleSaveSshConfig(): Promise<boolean> {
  sshError.value = null
  const portNum = parseSshPort()
  if (portNum === null) {
    sshError.value = 'SSH 端口需在 1–65535 之间。'
    return false
  }
  savingSsh.value = true
  try {
    const saved = await opsStore.saveHostSshConfig(props.host.id, {
      sshHost: formSshHost.value.trim(),
      sshPort: portNum,
      sshUser: formSshUser.value.trim() || 'root',
      pubkeyInstalled: formPubkeyInstalled.value,
    })
    sshConfig.value = saved
    return true
  } catch (err) {
    sshError.value = err instanceof Error ? err.message : '保存 SSH 配置失败'
    return false
  } finally {
    savingSsh.value = false
  }
}

async function handleTestSsh() {
  sshError.value = null
  sshTestResult.value = null
  const sshHost = formSshHost.value.trim()
  const portNum = parseSshPort()
  if (!sshHost) {
    sshError.value = '请先填写 SSH 主机 / IP。'
    return
  }
  if (portNum === null) {
    sshError.value = 'SSH 端口需在 1–65535 之间。'
    return
  }

  testingSsh.value = true
  try {
    const res = await opsStore.testHostSsh(props.host.id, {
      sshHost,
      sshPort: portNum,
      sshUser: formSshUser.value.trim() || 'root',
    })
    sshTestResult.value = res
    if (res.ok) {
      formPubkeyInstalled.value = true
      showPubkeyBox.value = false
      // Refresh persisted ssh-config state silently
      void loadSshConfig()
    }
  } catch (err) {
    sshTestResult.value = {
      ok: false,
      hostId: props.host.id,
      sshTarget: `${formSshUser.value.trim() || 'root'}@${sshHost}:${portNum}`,
      remoteHostname: '',
      remoteOs: '',
      remoteArch: '',
      latencyMs: 0,
      message: err instanceof Error ? err.message : 'SSH 连通性测试失败',
      testedAt: new Date().toISOString(),
    }
  } finally {
    testingSsh.value = false
  }
}

async function handleRemoteInstallProbe() {
  remoteInstallError.value = null
  const sshHost = formSshHost.value.trim()
  const srv = remoteInstallServerUrl.value.trim().replace(/\/+$/, '')

  if (!sshHost) {
    remoteInstallError.value = '请先在上方填写 SSH 主机 / IP。'
    return
  }
  if (!/^https?:\/\/\S+$/i.test(srv)) {
    remoteInstallError.value = '主控上报地址需以 http:// 或 https:// 开头。'
    return
  }

  // 若表单有未保存改动，先自动持久化 SSH 目标，避免后端读到旧地址
  const portNum = parseSshPort()
  if (portNum === null) {
    remoteInstallError.value = 'SSH 端口需在 1–65535 之间。'
    return
  }
  const sshDirty =
    !sshConfig.value ||
    sshConfig.value.sshHost !== sshHost ||
    sshConfig.value.sshPort !== portNum ||
    sshConfig.value.sshUser !== (formSshUser.value.trim() || 'root')
  if (sshDirty) {
    const savedOk = await handleSaveSshConfig()
    if (!savedOk) return
  }

  opsStore.requestRemoteInstallProbe(props.host.id, props.host.name, {
    serverUrl: srv,
    noDockerRo: !installDockerRo.value,
    onCompleted: (resp) => {
      remoteInstallResult.value = resp
      void loadCredentials()
    },
  })
}

function goBtPanelTab() {
  router.push({
    path: `/hosts/${props.host.id}`,
    query: { tab: 'bt-panel' },
  })
}
</script>

<template>
  <div class="space-y-3.5">
    <!-- 1. 基础信息 -->
    <InkCard :seed="`host-settings-meta-${host.id}`" density="crisp" padding="sm">
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <Server class="h-4 w-4 text-marker" />
            <h2 class="font-hand text-[14.5px] font-semibold text-ink">基础信息</h2>
            <Badge variant="secondary" size="xs" mono>{{ host.id }}</Badge>
          </div>
        </div>
      </template>

      <form class="space-y-3 text-xs" @submit.prevent="handleSaveMeta">
        <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
          <label class="space-y-1">
            <span class="text-[11px] text-ink-muted">主机名称</span>
            <Input v-model="formName" size="sm" placeholder="主机展示名" />
          </label>
          <label class="space-y-1">
            <span class="text-[11px] text-ink-muted">地域标签</span>
            <Input v-model="formRegion" size="sm" placeholder="如：中国香港 · HK" />
          </label>
          <label class="space-y-1">
            <span class="text-[11px] text-ink-muted">服务商 / 环境</span>
            <Input v-model="formProvider" size="sm" placeholder="如：阿里云 / 自建机房" />
          </label>
          <label class="space-y-1 sm:col-span-2">
            <span class="text-[11px] text-ink-muted">角色备注</span>
            <Input v-model="formRole" size="sm" placeholder="主机承载角色或用途说明" />
          </label>
          <label class="space-y-1">
            <span class="text-[11px] text-ink-muted">展示 IP</span>
            <Input v-model="formIp" size="sm" mono placeholder="例如 10.0.0.10" />
          </label>
        </div>

        <p v-if="metaError" class="text-xs text-status-danger">{{ metaError }}</p>

        <div class="flex items-center justify-end">
          <Button type="submit" size="xs" :disabled="savingMeta">
            <RefreshCw v-if="savingMeta" class="h-3 w-3 animate-spin" />
            <Save v-else class="h-3 w-3" />
            <span>{{ savingMeta ? '保存中…' : '保存修改' }}</span>
          </Button>
        </div>
      </form>
    </InkCard>

    <!-- 2. 主控执行通道：主控本机直连 vs 远程 SSH 运维接入 -->
    <InkCard
      v-if="isLocalHost"
      :seed="`host-settings-local-${host.id}`"
      density="crisp"
      padding="sm"
    >
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-2">
          <KeyRound class="h-4 w-4 shrink-0 text-status-ok" />
          <span class="font-hand text-[14.5px] font-semibold text-ink">主控执行通道</span>
          <InkBadge status="ok" label="本机直连（无需 SSH）" size="xs" />
        </div>
        <span class="text-xs text-ink-muted">
          主控本机直连执行，无需配置 SSH。
        </span>
      </div>
    </InkCard>

    <template v-else>
      <!-- 2A. 远程主机 SSH 运维接入 -->
      <InkCard :seed="`host-settings-ssh-${host.id}`" density="crisp" padding="sm">
        <template #header>
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-1.5">
              <KeyRound class="h-4 w-4 text-marker" />
              <h2 class="font-hand text-[14.5px] font-semibold text-ink">主控 SSH 运维接入</h2>
              <InkBadge
                v-if="sshConfig"
                :status="isSshConnected ? 'ok' : sshConfig.pubkeyInstalled ? 'accent' : 'muted'"
                :label="isSshConnected ? 'SSH 已连通' : sshConfig.pubkeyInstalled ? '已标记添加公钥' : '待配置连通'"
                size="xs"
              />
            </div>
            <span class="text-[11px] text-ink-muted">
              仅下发主控公钥
            </span>
          </div>
        </template>

        <div class="space-y-3 text-xs">
          <div v-if="loadingSsh && !sshConfig" class="text-ink-muted">正在加载主控 SSH 配置…</div>

          <form v-else class="space-y-3" @submit.prevent="handleSaveSshConfig">
            <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
              <label class="space-y-1">
                <span class="text-[11px] text-ink-muted">SSH 主机 / IP</span>
                <Input v-model="formSshHost" size="sm" mono placeholder="例如 1.2.3.4" />
              </label>
              <label class="space-y-1">
                <span class="text-[11px] text-ink-muted">SSH 端口</span>
                <Input v-model="formSshPort" size="sm" mono placeholder="22" />
              </label>
              <label class="space-y-1">
                <span class="text-[11px] text-ink-muted">登录用户</span>
                <Input v-model="formSshUser" size="sm" mono placeholder="root" />
              </label>
            </div>

            <div class="flex flex-wrap items-center justify-between gap-2">
              <label class="inline-flex cursor-pointer items-center gap-1.5 text-xs text-ink-2 select-none">
                <input
                  v-model="formPubkeyInstalled"
                  type="checkbox"
                  class="h-3.5 w-3.5 rounded border-border accent-[var(--ll-marker)]"
                />
                <span>已在目标主机添加主控 SSH 公钥</span>
              </label>

              <div class="flex flex-wrap items-center gap-1.5">
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  :disabled="testingSsh || !formSshHost.trim()"
                  @click="handleTestSsh"
                >
                  <RefreshCw v-if="testingSsh" class="h-3 w-3 animate-spin" />
                  <Plug v-else class="h-3 w-3" />
                  <span>{{ testingSsh ? '正在测试…' : '测试 SSH 连通' }}</span>
                </Button>
                <Button type="submit" size="xs" :disabled="savingSsh">
                  <RefreshCw v-if="savingSsh" class="h-3 w-3 animate-spin" />
                  <Save v-else class="h-3 w-3" />
                  <span>{{ savingSsh ? '保存中…' : '保存配置' }}</span>
                </Button>
              </div>
            </div>

            <!-- 实时 SSH 测试结果 -->
            <div
              v-if="sshTestResult"
              class="flex items-start gap-2 rounded-md border px-2.5 py-2 text-xs"
              :class="
                sshTestResult.ok
                  ? 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok'
                  : 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
              "
            >
              <CheckCircle2 v-if="sshTestResult.ok" class="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <AlertTriangle v-else class="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <div class="min-w-0 font-mono-num">
                <template v-if="sshTestResult.ok">
                  已连通 · {{ sshTestResult.remoteHostname || sshTestResult.sshTarget }}
                  <template v-if="sshTestResult.remoteArch"> · {{ sshTestResult.remoteArch }}</template>
                  <template v-if="sshTestResult.latencyMs > 0"> · {{ sshTestResult.latencyMs }}ms</template>
                  <span v-if="sshTestResult.remoteOs" class="ml-1.5 opacity-80">({{ sshTestResult.remoteOs }})</span>
                </template>
                <template v-else>
                  {{ sshTestResult.message || 'SSH 连通性测试失败' }}
                </template>
              </div>
            </div>

            <div
              v-if="sshError"
              class="flex items-start gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-2.5 py-1.5 text-xs text-status-danger"
            >
              <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span>{{ sshError }}</span>
            </div>
          </form>

          <!-- 可折叠「添加主控 SSH 公钥命令」盒（SSH 测通后默认折叠保持清爽） -->
          <div
            v-if="sshConfig?.addPubkeyCommand"
            class="rounded-md border border-border bg-muted/30"
          >
            <div class="flex flex-wrap items-center justify-between gap-2 px-2.5 py-1.5">
              <button
                type="button"
                class="inline-flex cursor-pointer items-center gap-1 text-[11px] font-medium text-ink-2 hover:text-ink"
                @click="showPubkeyBox = !showPubkeyBox"
              >
                <ChevronDown v-if="showPubkeyBox" class="h-3.5 w-3.5 text-ink-muted" />
                <ChevronRight v-else class="h-3.5 w-3.5 text-ink-muted" />
                <span>添加主控 SSH 公钥命令</span>
                <span v-if="!showPubkeyBox && isSshConnected" class="font-normal text-ink-faint">
                  （已测通，点击展开）
                </span>
              </button>

              <Button
                size="xs"
                :variant="copiedKey === 'pubkey' ? 'default' : 'outline'"
                @click="copyText(sshConfig.addPubkeyCommand, 'pubkey')"
              >
                <Check v-if="copiedKey === 'pubkey'" class="h-3 w-3" />
                <Copy v-else class="h-3 w-3" />
                <span>{{ copiedKey === 'pubkey' ? '已复制' : '复制公钥命令' }}</span>
              </Button>
            </div>

            <div v-if="showPubkeyBox" class="border-t border-border/70 p-2.5 pt-2">
              <pre
                class="overflow-x-auto rounded border border-border bg-card p-2 font-mono-num text-[10.5px] leading-relaxed text-ink select-all whitespace-pre-wrap break-all"
              >{{ sshConfig.addPubkeyCommand }}</pre>
            </div>
          </div>
        </div>
      </InkCard>

      <!-- 2B. 一键通过 SSH 远程安装 / 重装探针 -->
      <InkCard :seed="`host-settings-remote-install-${host.id}`" density="crisp" padding="sm">
        <template #header>
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-1.5">
              <Rocket class="h-4 w-4 text-marker" />
              <h2 class="font-hand text-[14.5px] font-semibold text-ink">
                一键通过 SSH 远程安装探针
              </h2>
            </div>
            <span class="text-[11px] text-ink-muted">
              通过 SSH 安装探针，约 15 秒上线
            </span>
          </div>
        </template>

        <div class="space-y-3 text-xs">
          <div class="flex flex-wrap items-end gap-2.5">
            <label class="min-w-[240px] flex-1 space-y-1">
              <span class="text-[11px] text-ink-muted">主控上报地址（客户机可访问的探针端口）</span>
              <Input
                v-model="remoteInstallServerUrl"
                size="sm"
                mono
                placeholder="http://主控公网IP:19114"
              />
            </label>

            <label class="inline-flex h-7 cursor-pointer items-center gap-1.5 text-xs text-ink-2 select-none">
              <input
                v-model="installDockerRo"
                type="checkbox"
                class="h-3.5 w-3.5 rounded border-border accent-[var(--ll-marker)]"
              />
              <span>同时安装 Docker 只读代理</span>
            </label>

            <Button
              size="xs"
              :disabled="!formSshHost.trim() || opsStore.isExecutingAction.value"
              :title="
                !formSshHost.trim()
                  ? '请先在上方填写 SSH 主机 / IP'
                  : '通过主控 SSH 公钥远程安装或重装只读探针'
              "
              @click="handleRemoteInstallProbe"
            >
              <Rocket class="h-3 w-3" />
              <span>通过 SSH 一键安装 / 重装探针</span>
            </Button>
          </div>

          <p v-if="remoteInstallError" class="text-xs text-status-danger">
            {{ remoteInstallError }}
          </p>

          <!-- 远程安装执行输出框 -->
          <div
            v-if="remoteInstallResult"
            class="space-y-1.5 rounded-md border p-2.5"
            :class="
              remoteInstallResult.ok
                ? 'border-[var(--ll-ok-border)] bg-status-ok-bg/45'
                : 'border-[var(--ll-danger-border)] bg-status-danger-bg/60'
            "
          >
            <div class="flex flex-wrap items-center justify-between gap-2 text-[11.5px] font-medium">
              <span :class="remoteInstallResult.ok ? 'text-status-ok' : 'text-status-danger'">
                {{ remoteInstallResult.ok ? '远程安装完成' : '远程安装失败' }}
                <template v-if="remoteInstallResult.credentialId">
                  · 凭据 {{ remoteInstallResult.credentialId }}
                </template>
              </span>
              <span class="font-mono-num text-[10.5px] text-ink-muted">
                {{ remoteInstallResult.serverUrl }}
              </span>
            </div>
            <p v-if="remoteInstallResult.message" class="text-[11px] text-ink-2">
              {{ remoteInstallResult.message }}
            </p>
            <pre
              v-if="remoteInstallResult.output"
              class="max-h-56 overflow-auto rounded border border-border bg-card p-2 font-mono-num text-[10.5px] leading-relaxed text-ink whitespace-pre-wrap break-all"
            >{{ remoteInstallResult.output }}</pre>
          </div>
        </div>
      </InkCard>
    </template>

    <!-- 3. 探针凭据与接入 (ohp-probe) -->
    <InkCard :seed="`host-settings-creds-${host.id}`" density="crisp" padding="sm">
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <ShieldCheck class="h-4 w-4 text-marker" />
            <h2 class="font-hand text-[14.5px] font-semibold text-ink">
              探针凭据与接入 (ohp-probe)
            </h2>
            <Badge variant="secondary" size="xs" mono>{{ credentials.length }}</Badge>
          </div>

          <div class="flex flex-wrap items-center gap-2">
            <label class="inline-flex cursor-pointer items-center gap-1.5 text-[11px] text-ink-2 select-none">
              <input
                v-model="revokeOldOnRotate"
                type="checkbox"
                class="h-3.5 w-3.5 rounded border-border accent-[var(--ll-marker)]"
              />
              <span>签发时吊销旧凭据</span>
            </label>
            <Input
              v-model="rotateLabel"
              size="sm"
              placeholder="新凭据备注（可选）"
              class="w-36"
            />
            <Button size="xs" variant="outline" @click="handleRotateCredential">
              <RotateCcw class="h-3 w-3" />
              <span>重新签发凭据</span>
            </Button>
          </div>
        </div>
      </template>

      <div class="space-y-3 text-xs">
        <!-- Newly rotated one-time install command -->
        <div
          v-if="rotatedResult"
          class="space-y-2 rounded-md border border-[var(--ll-warn-border)] bg-status-warn-bg/65 p-3"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-1.5 font-medium text-ink">
              <Terminal class="h-3.5 w-3.5 text-status-warn" />
              <span>新凭据 {{ rotatedResult.credentialId }} 已签发（一次性明文 Token 仅本次可见）</span>
            </div>
            <Button
              size="xs"
              :variant="copiedKey === 'rotate' ? 'default' : 'outline'"
              @click="copyText(rotatedInstallCommand, 'rotate')"
            >
              <Check v-if="copiedKey === 'rotate'" class="h-3 w-3" />
              <Copy v-else class="h-3 w-3" />
              <span>{{ copiedKey === 'rotate' ? '已复制' : '复制安装命令' }}</span>
            </Button>
          </div>

          <div class="flex flex-wrap items-center gap-2 text-[11px]">
            <span class="text-ink-muted">主控上报地址：</span>
            <Input v-model="onboardingServerUrl" size="sm" mono class="max-w-xs" />
          </div>

          <pre
            class="overflow-x-auto rounded-md border border-border bg-card p-2.5 font-mono-num text-[11px] leading-relaxed text-ink select-all whitespace-pre-wrap break-all"
          >{{ rotatedInstallCommand }}</pre>
        </div>

        <p v-if="credsError" class="text-xs text-status-danger">{{ credsError }}</p>

        <div v-if="loadingCreds && credentials.length === 0" class="py-2 text-ink-muted">
          正在加载探针凭据列表…
        </div>

        <div v-else-if="credentials.length === 0" class="py-2 text-ink-muted">
          当前主机尚无探针凭据记录，点击右上角「重新签发凭据」生成接入命令。
        </div>

        <div v-else class="overflow-x-auto rounded-md border border-border">
          <table class="w-full min-w-[580px] border-collapse text-left text-xs">
            <thead>
              <tr class="border-b border-border bg-muted/40 text-[11px] text-ink-muted">
                <th class="py-2 pl-3 pr-2 font-medium">凭据 ID / 备注</th>
                <th class="py-2 px-2 font-medium">创建时间</th>
                <th class="py-2 px-2 font-medium">最近使用</th>
                <th class="py-2 px-2 font-medium">状态</th>
                <th class="py-2 pl-2 pr-3 text-right font-medium">操作</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border/60">
              <tr
                v-for="cred in credentials"
                :key="cred.credentialId"
                :class="!cred.active ? 'opacity-65' : ''"
              >
                <td class="py-1.5 pl-3 pr-2">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <span class="font-mono-num font-medium text-ink">{{ cred.credentialId }}</span>
                    <span v-if="cred.label" class="text-[11px] text-ink-muted">{{ cred.label }}</span>
                  </div>
                </td>
                <td
                  class="whitespace-nowrap py-1.5 px-2 font-mono-num text-[11px] text-ink-muted"
                  :title="formatFullLocalTime(cred.createdAt)"
                >
                  {{ formatTimeShort(cred.createdAt) }}
                </td>
                <td
                  class="whitespace-nowrap py-1.5 px-2 font-mono-num text-[11px] text-ink-muted"
                  :title="cred.lastUsedAt ? formatFullLocalTime(cred.lastUsedAt) : undefined"
                >
                  {{ cred.lastUsedAt ? formatTimeShort(cred.lastUsedAt) : '尚未上报' }}
                </td>
                <td class="whitespace-nowrap py-1.5 px-2">
                  <InkBadge
                    :status="cred.active ? 'ok' : 'muted'"
                    :label="cred.active ? '有效' : '已吊销'"
                    size="xs"
                  />
                </td>
                <td class="whitespace-nowrap py-1.5 pl-2 pr-3 text-right">
                  <Button
                    v-if="cred.active"
                    size="xs"
                    variant="ghost"
                    class="h-6 px-2 text-[11px] text-status-danger hover:bg-status-danger-bg hover:text-status-danger"
                    @click="handleRevokeCredential(cred)"
                  >
                    <Trash2 class="h-3 w-3" />
                    吊销
                  </Button>
                  <span v-else class="text-[11px] text-ink-faint">—</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </InkCard>

    <!-- 4. Claude AI 主机授权与临时调试策略 -->
    <ClaudeHostPolicyCard :host-id="host.id" :host-name="host.name" />

    <!-- 5. 宝塔面板接入（仅当 bt-panel 插件启用时展示，按主机独立配置） -->
    <InkCard
      v-if="btEnabled"
      :seed="`host-settings-bt-${host.id}`"
      density="crisp"
      padding="sm"
    >
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="min-w-0 space-y-0.5">
          <div class="flex flex-wrap items-center gap-1.5">
            <Link2 class="h-4 w-4 text-marker" />
            <h2 class="font-hand text-[14.5px] font-semibold text-ink">宝塔面板接入</h2>
            <Badge variant="outline" size="xs">按主机单独配置</Badge>
            <InkBadge
              v-if="!loadingBt"
              :status="btBinding?.bound ? 'ok' : 'muted'"
              :label="btBinding?.bound ? '已绑定' : '未绑定'"
              size="xs"
            />
          </div>
          <p class="font-mono-num text-[11px] text-ink-muted">
            <template v-if="loadingBt">正在读取该主机宝塔绑定状态…</template>
            <template v-else-if="btBinding?.bound">
              已绑定 {{ btBinding.panelUrl }}
              <template v-if="btBinding.apiKeyMasked"> · {{ btBinding.apiKeyMasked }}</template>
            </template>
            <template v-else>
              当前主机尚未绑定宝塔面板 API，可前往「宝塔面板」页签配置连接地址与加密密钥。
            </template>
          </p>
        </div>

        <Button size="xs" variant="outline" class="shrink-0" @click="goBtPanelTab">
          <span>{{ btBinding?.bound ? '管理宝塔配置' : '前往绑定宝塔' }}</span>
          <ArrowUpRight class="h-3 w-3" />
        </Button>
      </div>
    </InkCard>
  </div>
</template>
