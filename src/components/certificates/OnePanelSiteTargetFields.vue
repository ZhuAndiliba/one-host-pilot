<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { AlertTriangle, Boxes, Globe, KeyRound, RefreshCw, ShieldCheck } from 'lucide-vue-next'
import { Badge, Button, Input, Select } from '@/components/ui'
import { ApiError, ohpApi } from '@/lib/api'
import { usePluginStore } from '@/stores/plugins'
import type {
  CertificateOnePanelHostOptionsResponse,
  CertOnePanelDeployMode,
  OnePanelSiteTargetConfig,
  OnePanelSSLCertMetadata,
  OnePanelWebsiteOption,
} from '@/types/domain'

const props = defineProps<{
  hostId: string
  modelValue: OnePanelSiteTargetConfig
}>()

const emit = defineEmits<{
  'update:modelValue': [value: OnePanelSiteTargetConfig]
  suggestName: [name: string]
}>()

const pluginStore = usePluginStore()

const optionsData = shallowRef<CertificateOnePanelHostOptionsResponse | null>(null)
const loading = ref(false)
const loadError = ref<string | null>(null)
const pluginDisabledNotice = ref(false)

const onePanelPluginEnabled = computed(() => pluginStore.isEnabled('one-panel'))

const certificates = computed<OnePanelSSLCertMetadata[]>(
  () => optionsData.value?.certificates ?? [],
)

const httpWebsites = computed<OnePanelWebsiteOption[]>(() =>
  (optionsData.value?.websites ?? []).filter(
    (site) => site.type.trim().toLowerCase() !== 'stream',
  ),
)

const skippedStreamCount = computed(
  () => (optionsData.value?.websites?.length ?? 0) - httpWebsites.value.length,
)

function formatExpireDateShort(raw: string | undefined): string {
  if (!raw) return ''
  const trimmed = raw.trim()
  if (!trimmed) return ''
  const datePart = trimmed.slice(0, 10)
  return /^\d{4}-\d{2}-\d{2}$/.test(datePart) ? datePart : trimmed
}

const sslOptions = computed(() => {
  const opts: Array<{ value: string; label: string }> = [
    { value: '', label: '从 1Panel 网站证书库选择（或下方手工填写证书 ID）' },
  ]
  for (const cert of certificates.value) {
    const domain = cert.primaryDomain || cert.domains[0] || `证书 #${cert.id}`
    const expire = formatExpireDateShort(cert.expireDate)
    const expireHint = expire ? ` · 到期 ${expire}` : ''
    const descHint = cert.description ? ` · ${cert.description}` : ''
    opts.push({
      value: String(cert.id),
      label: `#${cert.id} · ${domain}${expireHint}${descHint}`,
    })
  }
  return opts
})

const websiteOptions = computed(() => {
  const opts: Array<{ value: string; label: string }> = [
    { value: '', label: '从 1Panel OpenResty 网站列表选择（或下方手工填写站点 ID）' },
  ]
  for (const site of httpWebsites.value) {
    const title = site.primaryDomain || site.alias || `站点 #${site.id}`
    const aliasHint = site.alias && site.alias !== site.primaryDomain ? ` (${site.alias})` : ''
    const protoHint = site.protocol ? ` · ${site.protocol}` : ''
    const statusHint = site.status ? ` · ${site.status}` : ''
    opts.push({
      value: String(site.id),
      label: `#${site.id} · ${title}${aliasHint}${protoHint}${statusHint}`,
    })
  }
  return opts
})

const selectedSslSelectValue = computed(() => {
  const id = props.modelValue.sslId
  if (!id) return ''
  return certificates.value.some((c) => c.id === id) ? String(id) : ''
})

const selectedWebsiteSelectValue = computed(() => {
  const id = props.modelValue.websiteId
  if (!id) return ''
  return httpWebsites.value.some((w) => w.id === id) ? String(id) : ''
})

function patchConfig(patch: Partial<OnePanelSiteTargetConfig>) {
  emit('update:modelValue', {
    ...props.modelValue,
    ...patch,
  })
}

async function fetchOptions(hostId: string) {
  const id = hostId.trim()
  optionsData.value = null
  loadError.value = null
  pluginDisabledNotice.value = false
  if (!id) return

  if (!onePanelPluginEnabled.value) {
    pluginDisabledNotice.value = true
    return
  }

  loading.value = true
  try {
    const resp = await ohpApi.getCertificateOnePanelHostOptions(id)
    if (props.hostId.trim() !== id) return
    optionsData.value = resp
  } catch (err) {
    if (props.hostId.trim() !== id) return
    if (err instanceof ApiError && err.status === 403) {
      const body = err.body as { error?: string; pluginId?: string } | null
      if (body?.error === 'plugin_disabled' && body?.pluginId === 'one-panel') {
        pluginDisabledNotice.value = true
        return
      }
    }
    loadError.value =
      err instanceof Error ? err.message : '无法读取该主机的 1Panel 站点与网站证书列表'
  } finally {
    if (props.hostId.trim() === id) {
      loading.value = false
    }
  }
}

watch(
  [() => props.hostId, onePanelPluginEnabled],
  ([nextHostId]) => {
    void fetchOptions(nextHostId)
  },
  { immediate: true },
)

function handleModeChange(mode: CertOnePanelDeployMode) {
  if (props.modelValue.deployMode === mode) return
  patchConfig({ deployMode: mode })
}

function handleSelectSsl(rawValue: string) {
  if (!rawValue) return
  const parsed = Number(rawValue)
  if (!Number.isSafeInteger(parsed) || parsed < 1) return
  const cert = certificates.value.find((c) => c.id === parsed)
  const hostLabel = optionsData.value?.hostName || props.hostId
  patchConfig({
    deployMode: 'ssl_id',
    sslId: parsed,
    sslPrimaryDomain: cert?.primaryDomain || cert?.domains[0] || undefined,
    description: props.modelValue.description || cert?.description || undefined,
  })
  const label = cert?.primaryDomain || `SSL #${parsed}`
  emit('suggestName', `${hostLabel} · 1Panel ${label}`)
}

function handleManualSslIdInput(raw: string | number) {
  const trimmed = String(raw).trim()
  if (!trimmed) {
    patchConfig({ sslId: undefined, sslPrimaryDomain: undefined })
    return
  }
  const parsed = Number(trimmed)
  if (Number.isSafeInteger(parsed) && parsed > 0) {
    const matched = certificates.value.find((c) => c.id === parsed)
    patchConfig({
      sslId: parsed,
      sslPrimaryDomain: matched?.primaryDomain || props.modelValue.sslPrimaryDomain,
    })
  } else {
    patchConfig({ sslId: undefined })
  }
}

function handleSelectWebsite(rawValue: string) {
  if (!rawValue) return
  const parsed = Number(rawValue)
  if (!Number.isSafeInteger(parsed) || parsed < 1) return
  const site = httpWebsites.value.find((w) => w.id === parsed)
  const hostLabel = optionsData.value?.hostName || props.hostId
  const siteName = site?.primaryDomain || site?.alias || undefined
  patchConfig({
    deployMode: 'website_id',
    websiteId: parsed,
    websiteName: siteName,
  })
  emit('suggestName', `${hostLabel} · 1Panel ${siteName || `站点 #${parsed}`}`)
}

function handleManualWebsiteIdInput(raw: string | number) {
  const trimmed = String(raw).trim()
  if (!trimmed) {
    patchConfig({ websiteId: undefined, websiteName: undefined })
    return
  }
  const parsed = Number(trimmed)
  if (Number.isSafeInteger(parsed) && parsed > 0) {
    const matched = httpWebsites.value.find((w) => w.id === parsed)
    patchConfig({
      websiteId: parsed,
      websiteName: matched ? (matched.primaryDomain || matched.alias) : props.modelValue.websiteName,
    })
  } else {
    patchConfig({ websiteId: undefined })
  }
}
</script>

<template>
  <div class="space-y-3">
    <!-- 1Panel 接入状态与列表刷新栏 -->
    <div class="space-y-2 rounded-md border border-border/80 bg-muted/20 p-2.5">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <span class="inline-flex items-center gap-1.5 text-[11px] font-medium text-ink">
          <Boxes class="h-3.5 w-3.5 text-ink-muted" />
          <span>复用目标主机已保存的 1Panel 凭据</span>
          <Badge v-if="optionsData?.apiVersion" variant="outline" size="xs" mono>
            API {{ optionsData.apiVersion }}
          </Badge>
        </span>

        <div class="flex items-center gap-1.5">
          <span v-if="loading" class="inline-flex items-center gap-1 text-[10.5px] text-ink-muted">
            <RefreshCw class="h-3 w-3 animate-spin" />
            <span>拉取 1Panel 列表…</span>
          </span>
          <template v-else-if="optionsData?.configured">
            <Badge variant="secondary" size="xs" mono>
              {{ certificates.length }} 张证书 · {{ httpWebsites.length }} 个网站
            </Badge>
            <Button
              type="button"
              size="xs"
              variant="ghost"
              class="h-5 px-1.5 text-[10.5px]"
              @click="fetchOptions(hostId)"
            >
              <RefreshCw class="h-2.5 w-2.5" />
              <span>刷新</span>
            </Button>
          </template>
        </div>
      </div>

      <!-- 1Panel 插件停用提示 -->
      <div
        v-if="pluginDisabledNotice"
        class="flex items-start gap-1.5 rounded border border-[var(--ll-warn-border)] bg-status-warn-bg px-2.5 py-1.5 text-[11px] text-status-warn"
      >
        <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <span>
          「1Panel」插件当前已停用，无法拉取站点与证书列表，且下发将被安全护栏拦截（返回 403 plugin_disabled）。请在「插件中心」启用 1Panel 插件后重试，或先手工录入 ID 暂存配置。
        </span>
      </div>

      <!-- 主机未配置 1Panel 凭据提示 -->
      <div
        v-else-if="optionsData && !optionsData.configured"
        class="flex items-start gap-1.5 rounded border border-[var(--ll-warn-border)] bg-status-warn-bg px-2.5 py-1.5 text-[11px] text-status-warn"
      >
        <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <span>
          {{ optionsData.message || '该主机尚未配置 1Panel 接入凭据，请先在主机详情「1Panel」页签保存面板地址、API 代际与密钥。' }}
        </span>
      </div>

      <!-- 拉取异常提示 -->
      <div
        v-else-if="loadError"
        class="flex flex-wrap items-center justify-between gap-2 rounded border border-[var(--ll-danger-border)] bg-status-danger-bg/80 px-2.5 py-1.5 text-[11px] text-status-danger"
      >
        <span>{{ loadError }}</span>
        <Button type="button" size="xs" variant="ghost" class="h-5 px-1.5 text-[10.5px]" @click="fetchOptions(hostId)">
          重试
        </Button>
      </div>

      <p v-if="optionsData?.openRestyNotDetected" class="text-[10.5px] text-status-warn">
        提示：1Panel v1 未检测到 OpenResty 安装记录，网站列表可能为空，可直接手工填写网站 ID 或改用证书 ID 覆盖模式。
      </p>
      <p class="text-[10.5px] text-ink-muted">
        控制面拉取证书列表时严格仅提取安全元数据（ID、主域/SAN、到期时间、备注），绝不反序列化或回传 1Panel 上游私钥或 PEM 正文。
      </p>
    </div>

    <!-- 下发模式选择：按已有 sslId 覆盖 vs 按 websiteId 绑定上传 -->
    <div class="space-y-1.5">
      <span class="block text-[11px] font-medium text-ink-muted">1Panel 网站证书下发模式</span>
      <div
        role="group"
        aria-label="选择 1Panel 网站证书下发模式"
        class="grid grid-cols-1 gap-1.5 rounded-[6px] border border-border bg-[var(--ds-gray-100)] p-1 sm:grid-cols-2"
      >
        <button
          type="button"
          class="flex h-7 cursor-pointer items-center justify-center gap-1.5 rounded-[4px] px-2 text-xs font-medium transition-all"
          :class="
            modelValue.deployMode === 'ssl_id'
              ? 'bg-card text-ink shadow-[var(--ds-shadow-small)]'
              : 'text-ink-muted hover:text-ink'
          "
          @click="handleModeChange('ssl_id')"
        >
          <KeyRound class="h-3 w-3" />
          <span>按已有证书 ID 覆盖更新</span>
        </button>
        <button
          type="button"
          class="flex h-7 cursor-pointer items-center justify-center gap-1.5 rounded-[4px] px-2 text-xs font-medium transition-all"
          :class="
            modelValue.deployMode === 'website_id'
              ? 'bg-card text-ink shadow-[var(--ds-shadow-small)]'
              : 'text-ink-muted hover:text-ink'
          "
          @click="handleModeChange('website_id')"
        >
          <Globe class="h-3 w-3" />
          <span>按指定网站 ID 绑定上传</span>
        </button>
      </div>
      <p class="text-[10.5px] text-ink-muted">
        <template v-if="modelValue.deployMode === 'ssl_id'">
          覆盖更新 1Panel 网站证书库中的既有记录（<code class="font-mono-num">POST /websites/ssl/upload</code>），由 1Panel 自动同步全部绑定该证书的 OpenResty 站点。
        </template>
        <template v-else>
          读取站点现有 HTTPS 策略并上传绑定新证书（<code class="font-mono-num">POST /websites/:id/https</code>），保留原有 HTTP 跳转、TLS 协议与 HSTS 配置。
        </template>
      </p>
    </div>

    <!-- 模式 A: 按 sslId 覆盖更新 -->
    <div v-if="modelValue.deployMode === 'ssl_id'" class="space-y-2.5 rounded-md border border-border/80 bg-muted/15 p-2.5">
      <div v-if="certificates.length > 0" class="space-y-1">
        <span class="block text-[11px] font-medium text-ink-muted">选择 1Panel 既有网站证书</span>
        <Select
          :model-value="selectedSslSelectValue"
          :options="sslOptions"
          size="sm"
          aria-label="选择 1Panel 网站证书"
          class="w-full"
          @update:model-value="handleSelectSsl"
        />
      </div>

      <div class="grid gap-2.5 sm:grid-cols-2">
        <label class="block space-y-1">
          <span class="text-[11px] font-medium text-ink-muted">1Panel 证书 ID（sslId，必填）</span>
          <Input
            :model-value="modelValue.sslId ? String(modelValue.sslId) : ''"
            size="sm"
            mono
            inputmode="numeric"
            placeholder="例如：12"
            @update:model-value="handleManualSslIdInput"
          />
        </label>

        <label class="block space-y-1">
          <span class="text-[11px] font-medium text-ink-muted">更新备注（可选，留空保留原备注）</span>
          <Input
            :model-value="modelValue.description ?? ''"
            size="sm"
            placeholder="例如：OH Pilot 自动托管"
            @update:model-value="patchConfig({ description: String($event) })"
          />
        </label>
      </div>
    </div>

    <!-- 模式 B: 按 websiteId 绑定上传 -->
    <div v-else class="space-y-2.5 rounded-md border border-border/80 bg-muted/15 p-2.5">
      <div v-if="httpWebsites.length > 0" class="space-y-1">
        <span class="block text-[11px] font-medium text-ink-muted">选择 1Panel OpenResty 网站</span>
        <Select
          :model-value="selectedWebsiteSelectValue"
          :options="websiteOptions"
          size="sm"
          aria-label="选择 1Panel 网站"
          class="w-full"
          @update:model-value="handleSelectWebsite"
        />
        <p v-if="skippedStreamCount > 0" class="text-[10.5px] text-ink-faint">
          已自动过滤 {{ skippedStreamCount }} 个四层代理（stream）条目，仅列出支持 HTTPS 证书绑定的网站。
        </p>
      </div>

      <div class="grid gap-2.5 sm:grid-cols-2">
        <label class="block space-y-1">
          <span class="text-[11px] font-medium text-ink-muted">1Panel 网站 ID（websiteId，必填）</span>
          <Input
            :model-value="modelValue.websiteId ? String(modelValue.websiteId) : ''"
            size="sm"
            mono
            inputmode="numeric"
            placeholder="例如：1"
            @update:model-value="handleManualWebsiteIdInput"
          />
        </label>

        <label class="block space-y-1">
          <span class="text-[11px] font-medium text-ink-muted">站点标识快照（可选）</span>
          <Input
            :model-value="modelValue.websiteName ?? ''"
            size="sm"
            placeholder="例如：docs.example.test"
            @update:model-value="patchConfig({ websiteName: String($event) })"
          />
        </label>
      </div>
    </div>

    <!-- 安全边界说明 -->
    <div class="flex items-start gap-1.5 rounded border border-border/70 bg-muted/20 px-2.5 py-1.5 text-[10.5px] text-ink-muted">
      <ShieldCheck class="mt-0.5 h-3.5 w-3.5 shrink-0 text-status-ok" />
      <span>
        安全边界：严格仅面向 1Panel 网站证书接口，绝不修改 1Panel 面板自身控制台 HTTPS；删除此部署目标仅删除控制面记录，绝不删除 1Panel 证书或关闭站点 HTTPS。
      </span>
    </div>
  </div>
</template>
