<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  AlertTriangle,
  CheckCircle2,
  CloudDownload,
  Lock,
  Pencil,
  PlugZap,
  Plus,
  RefreshCw,
  Save,
  Trash2,
  X,
  XCircle,
} from 'lucide-vue-next'
import type {
  DNSProviderAccountDTO,
  DNSProviderKind,
  DNSProviderTestItem,
  PluginId,
  TestDNSProvidersRequest,
} from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { InkCard } from '@/components/looseleaf'
import { Badge, Button, Input, Sheet, Switch } from '@/components/ui'
import { formatTimeShort } from '@/components/host/hostFormat'
import { getDnsProviderBadgeClass, getDnsProviderLabel } from '@/components/domains/domainFormat'

const props = defineProps<{
  open: boolean
  pluginId: PluginId | null
  pluginName?: string
}>()

const emit = defineEmits<{
  'update:open': [open: boolean]
}>()

const opsStore = useOpsStore()
const hasPendingConfirm = computed(() => opsStore.pendingAction.value !== null)

// Domains Multi-Account state
const dnsAccounts = computed(() => opsStore.dnsAccounts.value)
const loadingAccounts = ref(false)
const accountsLoadError = ref<string | null>(null)

const formMode = ref<'create' | 'edit' | null>(null)
const editingAccount = ref<DNSProviderAccountDTO | null>(null)
const formProvider = ref<DNSProviderKind>('cloudflare')
const formName = ref('')
const formNote = ref('')
const formEnabled = ref(true)
const formCfToken = ref('')
const formAliyunAkId = ref('')
const formAliyunAkSecret = ref('')
const formTencentSecretId = ref('')
const formTencentSecretKey = ref('')
const formDnspodTokenId = ref('')
const formDnspodToken = ref('')
const formError = ref<string | null>(null)
const formSaving = ref(false)
const formTesting = ref(false)
const formTestResult = ref<DNSProviderTestItem | null>(null)
const formTestError = ref<string | null>(null)

// Per-account quick action spinners
const testingAccountIds = ref<Record<string, boolean>>({})
const syncingAccountIds = ref<Record<string, boolean>>({})

const title = computed(() =>
  props.pluginId === 'domains'
    ? '域名商账号管理'
    : props.pluginName
      ? `配置 · ${props.pluginName}`
      : '插件配置',
)

const description = computed(() => {
  if (props.pluginId === 'domains') {
    return '支持同时接入多个 Cloudflare、阿里云、腾讯云 DNS 与 DNSPod 账号，保存后自动同步域名与解析。'
  }
  return '保存插件参数与加密凭据。'
})

const accountNamePlaceholder = computed(() => {
  switch (formProvider.value) {
    case 'cloudflare':
      return '例如：账号邮箱或 CF-主号（无需填 Account ID）'
    case 'aliyun':
      return '例如：阿里云-主账号'
    case 'tencentcloud':
      return '例如：腾讯云-主账号'
    case 'dnspod':
      return '例如：DNSPod-老账号'
  }
})

function handleSheetOpenChange(next: boolean) {
  if (!next && hasPendingConfirm.value) return
  emit('update:open', next)
}

function closeAccountForm() {
  formMode.value = null
  editingAccount.value = null
  formError.value = null
  formTestResult.value = null
  formTestError.value = null
}

function resetSecretFields() {
  formCfToken.value = ''
  formAliyunAkId.value = ''
  formAliyunAkSecret.value = ''
  formTencentSecretId.value = ''
  formTencentSecretKey.value = ''
  formDnspodTokenId.value = ''
  formDnspodToken.value = ''
}

function openCreateAccountForm(defaultProvider: DNSProviderKind = 'cloudflare') {
  formMode.value = 'create'
  editingAccount.value = null
  formProvider.value = defaultProvider
  formName.value = ''
  formNote.value = ''
  formEnabled.value = true
  resetSecretFields()
  formError.value = null
  formTestResult.value = null
  formTestError.value = null
}

function openEditAccountForm(acct: DNSProviderAccountDTO) {
  formMode.value = 'edit'
  editingAccount.value = acct
  formProvider.value = acct.provider
  formName.value = acct.name
  formNote.value = acct.note ?? ''
  formEnabled.value = acct.enabled
  resetSecretFields()
  formError.value = null
  formTestResult.value = null
  formTestError.value = null
}

async function loadDomainAccounts() {
  loadingAccounts.value = true
  accountsLoadError.value = null
  closeAccountForm()
  try {
    const ok = await opsStore.refreshDnsAccounts()
    if (!ok) {
      accountsLoadError.value = '无法读取域名商账号列表，请确认「域名资产」插件已启用。'
      return
    }
    if (opsStore.dnsAccounts.value.length === 0) {
      openCreateAccountForm('cloudflare')
    }
  } finally {
    loadingAccounts.value = false
  }
}

watch(
  [() => props.open, () => props.pluginId],
  ([isOpen, pid]) => {
    if (!isOpen || !pid) return
    if (pid === 'domains') {
      void loadDomainAccounts()
    }
  },
  { immediate: true },
)

async function handleTestFormDraft() {
  if (formTesting.value) return
  formTesting.value = true
  formTestResult.value = null
  formTestError.value = null

  try {
    const payload: TestDNSProvidersRequest = {
      provider: formProvider.value,
    }
    if (formProvider.value === 'cloudflare') {
      if (formCfToken.value.trim()) {
        payload.cloudflareApiToken = formCfToken.value.trim()
      }
    } else if (formProvider.value === 'aliyun') {
      if (formAliyunAkId.value.trim()) {
        payload.aliyunAccessKeyId = formAliyunAkId.value.trim()
      }
      if (formAliyunAkSecret.value.trim()) {
        payload.aliyunAccessKeySecret = formAliyunAkSecret.value.trim()
      }
    } else if (formProvider.value === 'tencentcloud') {
      if (formTencentSecretId.value.trim()) {
        payload.tencentCloudSecretId = formTencentSecretId.value.trim()
      }
      if (formTencentSecretKey.value.trim()) {
        payload.tencentCloudSecretKey = formTencentSecretKey.value.trim()
      }
    } else if (formProvider.value === 'dnspod') {
      if (formDnspodTokenId.value.trim()) {
        payload.dnspodTokenId = formDnspodTokenId.value.trim()
      }
      if (formDnspodToken.value.trim()) {
        payload.dnspodToken = formDnspodToken.value.trim()
      }
    }

    let resp
    if (formMode.value === 'edit' && editingAccount.value) {
      resp = await opsStore.testDnsAccount(editingAccount.value.id, payload)
    } else {
      if (formProvider.value === 'cloudflare' && !payload.cloudflareApiToken) {
        formTestError.value = '请先填写 Cloudflare API Token。'
        return
      }
      if (
        formProvider.value === 'aliyun' &&
        (!payload.aliyunAccessKeyId || !payload.aliyunAccessKeySecret)
      ) {
        formTestError.value = '请先填写阿里云 AccessKey ID 与 Secret。'
        return
      }
      if (
        formProvider.value === 'tencentcloud' &&
        (!payload.tencentCloudSecretId || !payload.tencentCloudSecretKey)
      ) {
        formTestError.value = '请先填写腾讯云 SecretId 与 SecretKey。'
        return
      }
      if (formProvider.value === 'dnspod' && (!payload.dnspodTokenId || !payload.dnspodToken)) {
        formTestError.value = '请先填写 DNSPod Token ID 与 Token。'
        return
      }
      resp = await opsStore.testDnsProviders(payload)
    }

    const match =
      resp.results.find((r) => r.provider === formProvider.value) ?? resp.results[0] ?? null
    if (match) {
      formTestResult.value = match
    } else {
      formTestError.value = '未返回测试结果，请检查填写的凭据。'
    }
  } catch (err) {
    formTestError.value = err instanceof Error ? err.message : '连通性测试失败'
  } finally {
    formTesting.value = false
  }
}

async function handleSaveAccount() {
  formError.value = null
  const cleanName = formName.value.trim()
  if (!cleanName) {
    formError.value = '请填写账号名称（例如 CF-主号 / 阿里云-主账号 / 腾讯云-主账号）。'
    return
  }

  const isCreate = formMode.value !== 'edit' || !editingAccount.value
  const cfToken = formCfToken.value.trim()
  const akId = formAliyunAkId.value.trim()
  const akSecret = formAliyunAkSecret.value.trim()
  const tcSecretId = formTencentSecretId.value.trim()
  const tcSecretKey = formTencentSecretKey.value.trim()
  const dpTokenId = formDnspodTokenId.value.trim()
  const dpToken = formDnspodToken.value.trim()

  if (isCreate) {
    if (formProvider.value === 'cloudflare' && !cfToken) {
      formError.value = '请填写 Cloudflare API Token。'
      return
    }
    if (formProvider.value === 'aliyun' && (!akId || !akSecret)) {
      formError.value = '请完整填写阿里云 AccessKey ID 与 AccessKey Secret。'
      return
    }
    if (formProvider.value === 'tencentcloud' && (!tcSecretId || !tcSecretKey)) {
      formError.value = '请完整填写腾讯云 SecretId 与 SecretKey。'
      return
    }
    if (formProvider.value === 'dnspod' && (!dpTokenId || !dpToken)) {
      formError.value = '请完整填写 DNSPod Token ID 与 Token。'
      return
    }
  } else if (formProvider.value === 'aliyun' && Boolean(akId) !== Boolean(akSecret)) {
    formError.value = '更新阿里云密钥时，请同时填写新的 AccessKey ID 与 Secret（或均留空保持不变）。'
    return
  } else if (formProvider.value === 'tencentcloud' && Boolean(tcSecretId) !== Boolean(tcSecretKey)) {
    formError.value = '更新腾讯云密钥时，请同时填写新的 SecretId 与 SecretKey（或均留空保持不变）。'
    return
  } else if (formProvider.value === 'dnspod' && Boolean(dpTokenId) !== Boolean(dpToken)) {
    formError.value = '更新 DNSPod Token 时，请同时填写新的 Token ID 与 Token（或均留空保持不变）。'
    return
  }

  formSaving.value = true
  try {
    const req = {
      provider: formProvider.value,
      name: cleanName,
      note: formNote.value.trim(),
      enabled: isCreate ? true : formEnabled.value,
      ...(formProvider.value === 'cloudflare' && cfToken ? { cloudflareApiToken: cfToken } : {}),
      ...(formProvider.value === 'aliyun' && akId ? { aliyunAccessKeyId: akId } : {}),
      ...(formProvider.value === 'aliyun' && akSecret ? { aliyunAccessKeySecret: akSecret } : {}),
      ...(formProvider.value === 'tencentcloud' && tcSecretId ? { tencentCloudSecretId: tcSecretId } : {}),
      ...(formProvider.value === 'tencentcloud' && tcSecretKey ? { tencentCloudSecretKey: tcSecretKey } : {}),
      ...(formProvider.value === 'dnspod' && dpTokenId ? { dnspodTokenId: dpTokenId } : {}),
      ...(formProvider.value === 'dnspod' && dpToken ? { dnspodToken: dpToken } : {}),
    }

    const resp = isCreate
      ? await opsStore.createDnsAccount(req)
      : await opsStore.updateDnsAccount(editingAccount.value!.id, req)

    const savedAccount = resp.account
    closeAccountForm()

    if (savedAccount && savedAccount.enabled) {
      void opsStore.syncDomainsFromProviders({ accountId: savedAccount.id })
    }
  } catch (err) {
    formError.value = err instanceof Error ? err.message : '保存域名商账号失败'
  } finally {
    formSaving.value = false
  }
}

async function handleQuickTestAccount(acct: DNSProviderAccountDTO) {
  if (testingAccountIds.value[acct.id]) return
  testingAccountIds.value = { ...testingAccountIds.value, [acct.id]: true }
  try {
    const resp = await opsStore.testDnsAccount(acct.id)
    const item = resp.results[0]
    if (item) {
      opsStore.setFeedback(
        item.ok ? 'success' : 'error',
        `${acct.name}：${item.ok ? `已连通（${item.zoneCount} 域名，${item.latencyMs}ms）` : item.message || '连通失败'}`,
      )
    }
  } catch (err) {
    const msg = err instanceof Error ? err.message : '测试失败'
    opsStore.setFeedback('error', `${acct.name} 测试失败：${msg}`)
  } finally {
    const next = { ...testingAccountIds.value }
    delete next[acct.id]
    testingAccountIds.value = next
  }
}

async function handleQuickSyncAccount(acct: DNSProviderAccountDTO) {
  if (syncingAccountIds.value[acct.id]) return
  syncingAccountIds.value = { ...syncingAccountIds.value, [acct.id]: true }
  try {
    await opsStore.syncDomainsFromProviders({ accountId: acct.id })
  } finally {
    const next = { ...syncingAccountIds.value }
    delete next[acct.id]
    syncingAccountIds.value = next
  }
}

function handleDeleteAccount(acct: DNSProviderAccountDTO) {
  opsStore.requestDeleteDnsAccount(acct, () => {
    if (editingAccount.value?.id === acct.id) {
      closeAccountForm()
    }
    if (opsStore.dnsAccounts.value.length === 0) {
      openCreateAccountForm('cloudflare')
    }
  })
}

function formatMaskedSummary(acct: DNSProviderAccountDTO): string {
  if (acct.provider === 'cloudflare') {
    return acct.secretsMasked.cloudflareApiToken || '已配置 Token'
  }
  if (acct.provider === 'aliyun') {
    return acct.secretsMasked.aliyunAccessKeyId || '已配置 AccessKey'
  }
  if (acct.provider === 'tencentcloud') {
    return acct.secretsMasked.tencentCloudSecretId || '已配置 SecretId'
  }
  return acct.secretsMasked.dnspodTokenId || '已配置 Token'
}

function selectFormProvider(provider: DNSProviderKind) {
  formProvider.value = provider
  formTestResult.value = null
  formTestError.value = null
  formError.value = null
}
</script>

<template>
  <Sheet
    :open="open"
    side="right"
    :size="pluginId === 'domains' ? 'lg' : 'md'"
    :prevent-close="hasPendingConfirm"
    :title="title"
    :description="description"
    @update:open="handleSheetOpenChange"
  >
    <div class="min-w-0 space-y-4 text-xs">
      <div class="flex items-center gap-2 rounded-md border border-border bg-muted/35 px-3 py-2 text-[11px] text-ink-2">
        <Lock class="h-3.5 w-3.5 shrink-0 text-ink-muted" />
        <span>密钥加密存储，留空保持不变，停用插件不删配置。</span>
      </div>

      <!-- ==================== Domains Multi-Account Manager ==================== -->
      <template v-if="pluginId === 'domains'">
        <!-- Header Bar -->
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="font-mono-num text-xs font-medium text-ink-2">
            已接入 <strong class="text-ink">{{ dnsAccounts.length }}</strong> 个账号
          </span>

          <Button
            size="xs"
            variant="default"
            @click="formMode === 'create' ? closeAccountForm() : openCreateAccountForm('cloudflare')"
          >
            <X v-if="formMode === 'create'" class="h-3 w-3" />
            <Plus v-else class="h-3 w-3" />
            <span>{{ formMode === 'create' ? '收起表单' : '添加账号' }}</span>
          </Button>
        </div>

        <div
          v-if="loadingAccounts && dnsAccounts.length === 0"
          class="flex items-center gap-2 py-4 text-ink-muted"
        >
          <RefreshCw class="h-3.5 w-3.5 animate-spin" />
          <span>加载账号列表中…</span>
        </div>

        <div
          v-else-if="accountsLoadError"
          class="flex items-start gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-status-danger"
        >
          <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <span>{{ accountsLoadError }}</span>
        </div>

        <!-- Inline Add / Edit Account Form -->
        <form
          v-if="formMode !== null"
          class="space-y-3 rounded-lg border border-[var(--ll-marker-border)] bg-card p-3.5 shadow-[var(--ll-shadow-sm)]"
          @submit.prevent="handleSaveAccount"
        >
          <div class="flex min-w-0 items-center justify-between gap-2">
            <span
              class="min-w-0 flex-1 truncate text-[13px] font-semibold text-ink"
              :title="formMode === 'edit' ? `编辑账号 · ${editingAccount?.name ?? ''}` : '添加域名商账号'"
            >
              {{ formMode === 'edit' ? `编辑账号 · ${editingAccount?.name}` : '添加域名商账号' }}
            </span>
            <button
              v-if="dnsAccounts.length > 0"
              type="button"
              class="inline-flex h-5 w-5 shrink-0 cursor-pointer items-center justify-center rounded text-ink-muted hover:bg-muted hover:text-ink"
              aria-label="关闭表单"
              @click="closeAccountForm"
            >
              <X class="h-3.5 w-3.5" />
            </button>
          </div>

          <!-- Provider segmented toggle -->
          <div class="space-y-1">
            <span class="text-[11px] font-medium text-ink-muted">服务商</span>
            <div
              role="group"
              aria-label="选择域名商"
              class="grid grid-cols-2 gap-1.5 rounded-[6px] border border-border bg-[var(--ds-gray-100)] p-1"
            >
              <button
                type="button"
                :disabled="formMode === 'edit'"
                class="flex h-7 cursor-pointer items-center justify-center gap-1.5 rounded-[4px] text-xs font-medium transition-all disabled:cursor-not-allowed disabled:opacity-65"
                :class="
                  formProvider === 'cloudflare'
                    ? 'bg-card text-[var(--ds-amber-900)] shadow-[var(--ds-shadow-small)]'
                    : 'text-ink-muted hover:text-ink'
                "
                @click="selectFormProvider('cloudflare')"
              >
                <span class="h-2 w-2 rounded-full bg-[var(--ds-amber-700)]" />
                <span>Cloudflare</span>
              </button>
              <button
                type="button"
                :disabled="formMode === 'edit'"
                class="flex h-7 cursor-pointer items-center justify-center gap-1.5 rounded-[4px] text-xs font-medium transition-all disabled:cursor-not-allowed disabled:opacity-65"
                :class="
                  formProvider === 'aliyun'
                    ? 'bg-card text-[var(--ds-green-900)] shadow-[var(--ds-shadow-small)]'
                    : 'text-ink-muted hover:text-ink'
                "
                @click="selectFormProvider('aliyun')"
              >
                <span class="h-2 w-2 rounded-full bg-[var(--ds-green-700)]" />
                <span>阿里云</span>
              </button>
              <button
                type="button"
                :disabled="formMode === 'edit'"
                class="flex h-7 cursor-pointer items-center justify-center gap-1.5 rounded-[4px] text-xs font-medium transition-all disabled:cursor-not-allowed disabled:opacity-65"
                :class="
                  formProvider === 'tencentcloud'
                    ? 'bg-card text-[var(--ds-blue-900)] shadow-[var(--ds-shadow-small)]'
                    : 'text-ink-muted hover:text-ink'
                "
                @click="selectFormProvider('tencentcloud')"
              >
                <span class="h-2 w-2 rounded-full bg-[var(--ds-blue-700)]" />
                <span>腾讯云 API 3.0</span>
              </button>
              <button
                type="button"
                :disabled="formMode === 'edit'"
                class="flex h-7 cursor-pointer items-center justify-center gap-1.5 rounded-[4px] text-xs font-medium transition-all disabled:cursor-not-allowed disabled:opacity-65"
                :class="
                  formProvider === 'dnspod'
                    ? 'bg-card text-[var(--ds-teal-900)] shadow-[var(--ds-shadow-small)]'
                    : 'text-ink-muted hover:text-ink'
                "
                @click="selectFormProvider('dnspod')"
              >
                <span class="h-2 w-2 rounded-full bg-[var(--ds-teal-700)]" />
                <span>DNSPod (Token)</span>
              </button>
            </div>
          </div>

          <!-- Account Name -->
          <label class="block space-y-1">
            <span class="text-[11px] font-medium text-ink-muted">账号名称（展示别名）</span>
            <Input
              v-model="formName"
              size="sm"
              :placeholder="accountNamePlaceholder"
            />
          </label>

          <!-- Optional Note -->
          <label class="block space-y-1">
            <span class="text-[11px] font-medium text-ink-muted">备注（可选）</span>
            <Input
              v-model="formNote"
              size="sm"
              maxlength="200"
              placeholder="例如：Account ID、用途或主/备用说明（最多 200 字）"
            />
          </label>

          <!-- Enabled switch when editing -->
          <div
            v-if="formMode === 'edit'"
            class="flex items-center justify-between rounded-md border border-border/80 bg-muted/25 px-3 py-2"
          >
            <span class="text-xs font-medium text-ink">启用此账号参与同步</span>
            <Switch
              :model-value="formEnabled"
              aria-label="启用此账号"
              @update:model-value="formEnabled = $event"
            />
          </div>

          <!-- Cloudflare Credentials -->
          <div v-if="formProvider === 'cloudflare'" class="space-y-1.5 rounded-md border border-border/80 bg-muted/20 p-2.5">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <span class="text-[11px] font-medium text-ink">Cloudflare API Token</span>
              <Badge
                v-if="formMode === 'edit' && editingAccount?.secretsMasked?.cloudflareApiToken"
                variant="secondary"
                size="xs"
                mono
              >
                已保存 {{ editingAccount.secretsMasked.cloudflareApiToken }}
              </Badge>
            </div>
            <Input
              v-model="formCfToken"
              type="password"
              size="sm"
              mono
              :placeholder="
                formMode === 'edit'
                  ? '留空保持原密钥不变'
                  : '输入 Cloudflare Zone / DNS API Token'
              "
            />
          </div>

          <!-- Aliyun Credentials -->
          <div v-else-if="formProvider === 'aliyun'" class="space-y-2 rounded-md border border-border/80 bg-muted/20 p-2.5">
            <div class="space-y-1">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span class="text-[11px] font-medium text-ink">AccessKey ID</span>
                <Badge
                  v-if="formMode === 'edit' && editingAccount?.secretsMasked?.aliyunAccessKeyId"
                  variant="secondary"
                  size="xs"
                  mono
                >
                  已保存 {{ editingAccount.secretsMasked.aliyunAccessKeyId }}
                </Badge>
              </div>
              <Input
                v-model="formAliyunAkId"
                type="password"
                size="sm"
                mono
                :placeholder="formMode === 'edit' ? '留空保持原密钥不变' : '输入阿里云 AccessKey ID'"
              />
            </div>

            <div class="space-y-1">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span class="text-[11px] font-medium text-ink">AccessKey Secret</span>
                <Badge
                  v-if="formMode === 'edit' && editingAccount?.secretsMasked?.aliyunAccessKeySecret"
                  variant="secondary"
                  size="xs"
                  mono
                >
                  已保存 {{ editingAccount.secretsMasked.aliyunAccessKeySecret }}
                </Badge>
              </div>
              <Input
                v-model="formAliyunAkSecret"
                type="password"
                size="sm"
                mono
                :placeholder="formMode === 'edit' ? '留空保持原密钥不变' : '输入阿里云 AccessKey Secret'"
              />
            </div>
          </div>

          <!-- Tencent Cloud API 3.0 Credentials -->
          <div v-else-if="formProvider === 'tencentcloud'" class="space-y-2 rounded-md border border-border/80 bg-muted/20 p-2.5">
            <div class="space-y-1">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span class="text-[11px] font-medium text-ink">SecretId</span>
                <Badge
                  v-if="formMode === 'edit' && editingAccount?.secretsMasked?.tencentCloudSecretId"
                  variant="secondary"
                  size="xs"
                  mono
                >
                  已保存 {{ editingAccount.secretsMasked.tencentCloudSecretId }}
                </Badge>
              </div>
              <Input
                v-model="formTencentSecretId"
                type="password"
                size="sm"
                mono
                :placeholder="formMode === 'edit' ? '留空保持原密钥不变' : '输入腾讯云 API 3.0 SecretId'"
              />
            </div>

            <div class="space-y-1">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span class="text-[11px] font-medium text-ink">SecretKey</span>
                <Badge
                  v-if="formMode === 'edit' && editingAccount?.secretsMasked?.tencentCloudSecretKey"
                  variant="secondary"
                  size="xs"
                  mono
                >
                  已保存 {{ editingAccount.secretsMasked.tencentCloudSecretKey }}
                </Badge>
              </div>
              <Input
                v-model="formTencentSecretKey"
                type="password"
                size="sm"
                mono
                :placeholder="formMode === 'edit' ? '留空保持原密钥不变' : '输入腾讯云 API 3.0 SecretKey'"
              />
            </div>
          </div>

          <!-- Legacy DNSPod Token Credentials -->
          <div v-else class="space-y-2 rounded-md border border-border/80 bg-muted/20 p-2.5">
            <div class="space-y-1">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span class="text-[11px] font-medium text-ink">Token ID</span>
                <Badge
                  v-if="formMode === 'edit' && editingAccount?.secretsMasked?.dnspodTokenId"
                  variant="secondary"
                  size="xs"
                  mono
                >
                  已保存 {{ editingAccount.secretsMasked.dnspodTokenId }}
                </Badge>
              </div>
              <Input
                v-model="formDnspodTokenId"
                type="password"
                size="sm"
                mono
                :placeholder="formMode === 'edit' ? '留空保持原密钥不变' : '输入旧版 DNSPod Token ID'"
              />
            </div>

            <div class="space-y-1">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span class="text-[11px] font-medium text-ink">Token</span>
                <Badge
                  v-if="formMode === 'edit' && editingAccount?.secretsMasked?.dnspodToken"
                  variant="secondary"
                  size="xs"
                  mono
                >
                  已保存 {{ editingAccount.secretsMasked.dnspodToken }}
                </Badge>
              </div>
              <Input
                v-model="formDnspodToken"
                type="password"
                size="sm"
                mono
                :placeholder="formMode === 'edit' ? '留空保持原密钥不变' : '输入旧版 DNSPod Token'"
              />
            </div>
          </div>

          <!-- Draft Test Result Feedback -->
          <div
            v-if="formTestError"
            class="flex items-start gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-2.5 py-1.5 text-[11px] text-status-danger"
          >
            <XCircle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
            <span>{{ formTestError }}</span>
          </div>

          <div
            v-else-if="formTestResult"
            class="flex items-start justify-between gap-2 rounded-md border px-2.5 py-1.5 text-[11px]"
            :class="
              formTestResult.ok
                ? 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok'
                : 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
            "
          >
            <div class="flex items-start gap-1.5">
              <CheckCircle2 v-if="formTestResult.ok" class="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <XCircle v-else class="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <div>
                <div class="font-medium">
                  {{
                    formTestResult.ok
                      ? `已连通 · ${formTestResult.zoneCount} 个${formProvider === 'cloudflare' ? ' Zone' : '域名'}`
                      : '连通失败'
                  }}
                </div>
                <div v-if="formTestResult.message" class="mt-0.5 opacity-90">
                  {{ formTestResult.message }}
                </div>
              </div>
            </div>
            <span v-if="formTestResult.latencyMs > 0" class="font-mono-num shrink-0 opacity-80">
              {{ formTestResult.latencyMs }}ms
            </span>
          </div>

          <p v-if="formError" class="text-[11px] text-status-danger">{{ formError }}</p>

          <div class="flex flex-wrap items-center justify-end gap-1.5 border-t border-border pt-2.5">
            <Button
              v-if="dnsAccounts.length > 0"
              type="button"
              size="xs"
              variant="ghost"
              @click="closeAccountForm"
            >
              取消
            </Button>

            <Button
              type="button"
              size="xs"
              variant="outline"
              :disabled="formTesting || formSaving"
              @click="handleTestFormDraft"
            >
              <RefreshCw v-if="formTesting" class="h-3 w-3 animate-spin" />
              <PlugZap v-else class="h-3 w-3" />
              <span>{{ formTesting ? '测试中…' : '测试连通' }}</span>
            </Button>

            <Button type="submit" size="xs" variant="default" :disabled="formSaving || formTesting">
              <RefreshCw v-if="formSaving" class="h-3 w-3 animate-spin" />
              <Save v-else class="h-3 w-3" />
              <span>{{ formSaving ? '保存中…' : '保存并同步' }}</span>
            </Button>
          </div>
        </form>

        <!-- Saved Accounts List -->
        <div v-if="dnsAccounts.length > 0" class="min-w-0 space-y-2.5">
          <InkCard
            v-for="acct in dnsAccounts"
            :key="acct.id"
            :seed="`dns-acct:${acct.id}`"
            density="crisp"
            padding="sm"
            :selected="editingAccount?.id === acct.id"
            :class="!acct.enabled ? 'opacity-75' : ''"
          >
            <div class="min-w-0">
              <div class="flex min-w-0 items-start justify-between gap-2">
                <div class="min-w-0 flex-1 space-y-1">
                  <div class="flex min-w-0 items-center gap-1.5">
                    <span
                      class="inline-flex shrink-0 items-center rounded border px-1.5 py-0.5 text-[10.5px] font-medium leading-none"
                      :class="getDnsProviderBadgeClass(acct)"
                    >
                      {{ getDnsProviderLabel(acct.provider) }}
                    </span>
                    <span
                      class="min-w-0 flex-1 truncate text-[13px] font-semibold text-ink"
                      :title="acct.name"
                    >
                      {{ acct.name }}
                    </span>
                    <Badge v-if="!acct.enabled" variant="secondary" size="xs" class="shrink-0">
                      已停用
                    </Badge>
                  </div>

                  <p
                    v-if="acct.note"
                    class="break-words text-[11px] leading-snug text-ink-2"
                  >
                    {{ acct.note }}
                  </p>

                  <div class="font-mono-num flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-ink-muted">
                    <span class="min-w-0 break-all">{{ formatMaskedSummary(acct) }}</span>
                    <span class="text-ink-faint">·</span>
                    <span class="shrink-0">{{ acct.domainCount }} 个生效域名</span>
                  </div>
                </div>

                <!-- Last test result pill -->
                <div class="shrink-0">
                  <Badge
                    v-if="acct.lastTestOk === true"
                    variant="ok"
                    size="xs"
                    :title="acct.lastTestMessage || '连通正常'"
                  >
                    已连通
                  </Badge>
                  <Badge
                    v-else-if="acct.lastTestOk === false"
                    variant="danger"
                    size="xs"
                    :title="acct.lastTestMessage || '连通异常'"
                  >
                    异常
                  </Badge>
                  <Badge v-else variant="secondary" size="xs">未测试</Badge>
                </div>
              </div>

              <p
                v-if="acct.lastTestOk === false && acct.lastTestMessage"
                class="mt-1.5 break-words text-[11px] text-status-danger"
                :title="acct.lastTestMessage"
              >
                {{ acct.lastTestMessage }}
              </p>

              <!-- Compact action row -->
              <div class="mt-2.5 flex flex-wrap items-center justify-between gap-x-2 gap-y-1.5 border-t border-border/70 pt-2">
                <span v-if="acct.lastTestedAt" class="font-mono-num shrink-0 text-[10.5px] text-ink-faint">
                  测试于 {{ formatTimeShort(acct.lastTestedAt) }}
                </span>
                <span v-else class="font-mono-num shrink-0 text-[10.5px] text-ink-faint">
                  创建于 {{ formatTimeShort(acct.createdAt) }}
                </span>

                <div class="flex flex-wrap items-center gap-1">
                  <Button
                    size="xs"
                    variant="ghost"
                    class="h-6 shrink-0 gap-1 px-1.5 text-[11px]"
                    :disabled="Boolean(testingAccountIds[acct.id])"
                    @click="handleQuickTestAccount(acct)"
                  >
                    <RefreshCw v-if="testingAccountIds[acct.id]" class="h-3 w-3 animate-spin" />
                    <PlugZap v-else class="h-3 w-3" />
                    <span>测试</span>
                  </Button>

                  <Button
                    size="xs"
                    variant="ghost"
                    class="h-6 shrink-0 gap-1 px-1.5 text-[11px]"
                    :disabled="!acct.enabled || Boolean(syncingAccountIds[acct.id]) || opsStore.isSyncingDomains.value"
                    @click="handleQuickSyncAccount(acct)"
                  >
                    <RefreshCw v-if="syncingAccountIds[acct.id]" class="h-3 w-3 animate-spin" />
                    <CloudDownload v-else class="h-3 w-3" />
                    <span>同步</span>
                  </Button>

                  <Button
                    size="xs"
                    variant="ghost"
                    class="h-6 shrink-0 gap-1 px-1.5 text-[11px]"
                    @click="openEditAccountForm(acct)"
                  >
                    <Pencil class="h-3 w-3" />
                    <span>编辑</span>
                  </Button>

                  <Button
                    size="xs"
                    variant="ghost"
                    class="h-6 shrink-0 gap-1 px-1.5 text-[11px] text-ink-muted hover:bg-status-danger-bg hover:text-status-danger"
                    @click="handleDeleteAccount(acct)"
                  >
                    <Trash2 class="h-3 w-3" />
                    <span>删除</span>
                  </Button>
                </div>
              </div>
            </div>
          </InkCard>
        </div>
      </template>
    </div>
  </Sheet>
</template>
