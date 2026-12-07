<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowRight,
  Check,
  CheckCircle2,
  Copy,
  KeyRound,
  Plus,
  RefreshCw,
  Terminal,
} from 'lucide-vue-next'
import type { KernelInfoResponse, RegisterHostResponse } from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { Badge, Button, Dialog, Input } from '@/components/ui'

const props = defineProps<{
  open: boolean
}>()

const emit = defineEmits<{
  'update:open': [open: boolean]
  registered: [hostId: string]
}>()

const router = useRouter()
const opsStore = useOpsStore()

const step = ref<'form' | 'commands'>('form')
const submitting = ref(false)
const formError = ref<string | null>(null)

// Form fields
const hostName = ref('')
const hostId = ref('')
const idManuallyEdited = ref(false)
const hostIp = ref('')
const region = ref('')
const role = ref('')
const serverUrl = ref('')

// Onboarding result
const registered = ref<RegisterHostResponse | null>(null)
const kernelInfo = ref<KernelInfoResponse | null>(null)
const includeSshPubkey = ref(true)
const copiedKey = ref<'install' | 'pubkey' | null>(null)
let copiedTimer: ReturnType<typeof setTimeout> | null = null

function shellSingleQuote(value: string): string {
  return `'${value.replace(/'/g, "'\\''")}'`
}

function fallbackServerUrl(): string {
  if (typeof window === 'undefined') return 'http://127.0.0.1:18090'
  const host = window.location.hostname || '127.0.0.1'
  return `http://${host}:18090`
}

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
  if (!idManuallyEdited.value) {
    hostId.value = slugifyHostId(val)
  }
})

watch(
  () => props.open,
  async (isOpen) => {
    if (!isOpen) return
    step.value = 'form'
    formError.value = null
    hostName.value = ''
    hostId.value = ''
    idManuallyEdited.value = false
    hostIp.value = ''
    region.value = ''
    role.value = ''
    serverUrl.value = fallbackServerUrl()
    registered.value = null
    includeSshPubkey.value = true
    copiedKey.value = null

    try {
      const info = await opsStore.getKernelInfo()
      kernelInfo.value = info
      if (info.defaultProbeServerUrl?.trim()) {
        serverUrl.value = info.defaultProbeServerUrl.trim()
      }
    } catch {
      kernelInfo.value = null
    }
  },
)

const cleanServerUrl = computed(() => serverUrl.value.trim().replace(/\/+$/, ''))

const masterSshPubkey = computed(() => kernelInfo.value?.masterPublicKey?.trim() ?? '')

const installCommand = computed(() => {
  if (!registered.value) return ''
  const srv = cleanServerUrl.value || kernelInfo.value?.defaultProbeServerUrl || fallbackServerUrl()
  const base = `curl -fsSL "${srv}/install/probe.sh" | sudo bash -s -- --server "${srv}" --host-id "${registered.value.hostId}" --cred-id "${registered.value.credentialId}" --token "${registered.value.token}"`
  if (includeSshPubkey.value && masterSshPubkey.value) {
    const singleLineKey = masterSshPubkey.value.replace(/[\r\n]+/g, ' ')
    return `${base} --ssh-pubkey ${shellSingleQuote(singleLineKey)}`
  }
  return base
})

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

async function handleSubmit() {
  formError.value = null
  const name = hostName.value.trim()
  const id = hostId.value.trim().toLowerCase()
  const srv = cleanServerUrl.value

  if (!name) {
    formError.value = '请填写主机名称（如 香港生产机 或 krA）。'
    return
  }
  if (!/^[a-z0-9][a-z0-9-]{1,62}$/.test(id)) {
    formError.value = '主机 ID 需为 2–63 位小写字母、数字或连字符（如 host-kra）。'
    return
  }
  if (!/^https?:\/\/\S+$/i.test(srv)) {
    formError.value = '主控上报地址需以 http:// 或 https:// 开头。'
    return
  }

  submitting.value = true
  try {
    const res = await opsStore.registerHost({
      id,
      name,
      ip: hostIp.value.trim() || undefined,
      region: region.value.trim() || undefined,
      role: role.value.trim() || undefined,
    })
    registered.value = res
    if (!kernelInfo.value) {
      try {
        kernelInfo.value = await opsStore.getKernelInfo()
      } catch {
        // optional
      }
    }
    step.value = 'commands'
  } catch (err) {
    formError.value = err instanceof Error ? err.message : '注册主机失败'
  } finally {
    submitting.value = false
  }
}

function handleComplete() {
  const id = registered.value?.hostId
  void opsStore.refreshHosts()
  emit('update:open', false)
  if (id) emit('registered', id)
}

function goHostSettingsForSshInstall() {
  const id = registered.value?.hostId
  void opsStore.refreshHosts()
  emit('update:open', false)
  if (id) {
    emit('registered', id)
    void router.push({ path: `/hosts/${id}`, query: { tab: 'settings' } })
  }
}

function handleOpenChange(next: boolean) {
  emit('update:open', next)
}
</script>

<template>
  <Dialog
    :open="open"
    size="lg"
    :title="step === 'form' ? '添加受管主机' : `接入探针 · ${registered?.name ?? ''}`"
    :description="
      step === 'form'
        ? '注册新主机并生成探针凭据，支持直接执行安装命令或通过 SSH 远程安装。'
        : '任选其一完成接入：直接执行安装命令，或先添加 SSH 公钥后远程安装。'
    "
    @update:open="handleOpenChange"
  >
    <!-- Step 1: Compact Registration Form -->
    <form
      v-if="step === 'form'"
      class="space-y-3 text-xs"
      @submit.prevent="handleSubmit"
    >
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <label class="space-y-1">
          <span class="font-medium text-ink">主机名称 <span class="text-status-danger">*</span></span>
          <Input
            v-model="hostName"
            size="sm"
            placeholder="例如：krA 或 香港生产机"
          />
        </label>

        <label class="space-y-1">
          <span class="font-medium text-ink">主机 ID <span class="text-status-danger">*</span></span>
          <Input
            v-model="hostId"
            size="sm"
            mono
            placeholder="例如：host-kra"
            @input="idManuallyEdited = true"
          />
        </label>

        <label class="space-y-1">
          <span class="font-medium text-ink-2">主机 / SSH IP（可选）</span>
          <Input
            v-model="hostIp"
            size="sm"
            mono
            placeholder="例如：1.2.3.4（便于后续 SSH 远程安装）"
          />
        </label>

        <label class="space-y-1">
          <span class="font-medium text-ink-2">地域标签</span>
          <Input
            v-model="region"
            size="sm"
            placeholder="例如：韩国首尔 · KR"
          />
        </label>
      </div>

      <label class="block space-y-1">
        <span class="font-medium text-ink-2">角色备注</span>
        <Input
          v-model="role"
          size="sm"
          placeholder="例如：边缘反代 / 业务应用节点"
        />
      </label>

      <label class="block space-y-1">
        <span class="font-medium text-ink">主控上报地址 <span class="text-status-danger">*</span></span>
        <Input
          v-model="serverUrl"
          size="sm"
          mono
          placeholder="http://主控公网IP:19114 或 https://ohp.你的域名"
        />
        <p class="text-[11px] text-ink-muted">
          已自动预填控制端上报地址，目标主机将从此地址下载探针并上报指标。
        </p>
      </label>

      <div
        v-if="formError"
        class="flex items-start gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-2.5 py-2 text-xs text-status-danger"
      >
        <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <span>{{ formError }}</span>
      </div>

      <div class="flex items-center justify-end gap-2 border-t border-border pt-3">
        <Button type="button" size="sm" variant="ghost" @click="handleOpenChange(false)">
          取消
        </Button>
        <Button type="submit" size="sm" :disabled="submitting">
          <RefreshCw v-if="submitting" class="h-3.5 w-3.5 animate-spin" />
          <Plus v-else class="h-3.5 w-3.5" />
          <span>{{ submitting ? '正在签发凭据…' : '创建主机并生成接入命令' }}</span>
        </Button>
      </div>
    </form>

    <!-- Step 2: Two Clear Onboarding Paths -->
    <div v-else-if="registered" class="space-y-3.5 text-xs">
      <!-- Summary strip -->
      <div class="flex flex-wrap items-center gap-2 rounded-md border border-border bg-muted/35 px-3 py-2">
        <CheckCircle2 class="h-4 w-4 shrink-0 text-status-ok" />
        <span class="font-medium text-ink">主机已注册：{{ registered.name }}</span>
        <Badge variant="secondary" size="xs" mono>{{ registered.hostId }}</Badge>
        <Badge variant="outline" size="xs" mono>{{ registered.credentialId }}</Badge>
      </div>

      <!-- 方式 1（直接装探针） -->
      <div class="space-y-2 rounded-md border border-border bg-card p-3">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5 font-medium text-ink">
            <Terminal class="h-3.5 w-3.5 text-marker" />
            <span>方式 1（直接装探针）· 复制到目标主机执行，约 10 秒上线</span>
          </div>
          <Button
            size="xs"
            :variant="copiedKey === 'install' ? 'default' : 'outline'"
            @click="copyText(installCommand, 'install')"
          >
            <Check v-if="copiedKey === 'install'" class="h-3 w-3" />
            <Copy v-else class="h-3 w-3" />
            <span>{{ copiedKey === 'install' ? '已复制' : '复制安装命令' }}</span>
          </Button>
        </div>

        <label
          v-if="masterSshPubkey"
          class="flex cursor-pointer items-start gap-2 rounded-md border border-border/80 bg-muted/30 px-2.5 py-2 text-xs transition-colors hover:bg-muted/45"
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
          class="overflow-x-auto rounded-md border border-border bg-muted/45 p-2.5 font-mono-num text-[11px] leading-relaxed text-ink select-all whitespace-pre-wrap break-all"
        >{{ installCommand }}</pre>

        <div
          class="flex items-start gap-1.5 rounded-md border border-[var(--ll-warn-border)] bg-status-warn-bg/70 px-2.5 py-1.5 text-[11px] text-status-warn"
        >
          <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <span>
            一次性 Token 仅本次可见；如遗失可在「主机设置」中重新签发或通过 SSH 重装。
          </span>
        </div>
      </div>

      <!-- 方式 2（先加公钥 -> 面板 SSH 远程安装） -->
      <div class="space-y-2 rounded-md border border-border bg-card p-3">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5 font-medium text-ink">
            <KeyRound class="h-3.5 w-3.5 text-ink-muted" />
            <span>方式 2（添加公钥 → 通过 SSH 远程安装）</span>
          </div>
          <Button
            v-if="kernelInfo?.addPubkeyCommand"
            size="xs"
            :variant="copiedKey === 'pubkey' ? 'default' : 'outline'"
            @click="copyText(kernelInfo.addPubkeyCommand, 'pubkey')"
          >
            <Check v-if="copiedKey === 'pubkey'" class="h-3 w-3" />
            <Copy v-else class="h-3 w-3" />
            <span>{{ copiedKey === 'pubkey' ? '已复制' : '复制公钥命令' }}</span>
          </Button>
        </div>

        <pre
          v-if="kernelInfo?.addPubkeyCommand"
          class="overflow-x-auto rounded-md border border-border bg-muted/45 p-2.5 font-mono-num text-[11px] leading-relaxed text-ink select-all whitespace-pre-wrap break-all"
        >{{ kernelInfo.addPubkeyCommand }}</pre>
        <p v-else class="text-[11px] text-ink-muted">
          暂未读取到主控 SSH 公钥，稍后可在「主机设置」中复制。
        </p>

        <div class="flex items-center justify-end pt-0.5">
          <Button
            size="xs"
            variant="outline"
            @click="goHostSettingsForSshInstall"
          >
            <span>前往「主机设置」测通 SSH 并一键远程安装</span>
            <ArrowRight class="h-3 w-3" />
          </Button>
        </div>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-3">
        <span class="text-[11px] text-ink-muted">
          在目标主机执行后，约 10–15 秒即可在线。
        </span>
        <Button size="sm" @click="handleComplete">
          完成并刷新主机列表
        </Button>
      </div>
    </div>
  </Dialog>
</template>
