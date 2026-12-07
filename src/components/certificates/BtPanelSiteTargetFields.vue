<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { AlertTriangle, Globe, RefreshCw, ShieldAlert, ShieldCheck } from 'lucide-vue-next'
import { Badge, Button, Input, Select } from '@/components/ui'
import { ApiError, ohpApi } from '@/lib/api'
import { usePluginStore } from '@/stores/plugins'
import type {
  BtPanelSiteTargetConfig,
  BtSiteType,
  CertificateBtPanelSiteOption,
  CertificateHostBtPanelSitesPayload,
} from '@/types/domain'

const props = defineProps<{
  hostId: string
  hostName?: string
  modelValue: BtPanelSiteTargetConfig
}>()

const emit = defineEmits<{
  'update:modelValue': [value: BtPanelSiteTargetConfig]
  suggestName: [name: string]
}>()

const pluginStore = usePluginStore()

const btSitesPayload = shallowRef<CertificateHostBtPanelSitesPayload | null>(null)
const loadingSites = ref(false)
const sitesError = ref<string | null>(null)
const pluginDisabledBlocked = ref(false)
const selectedSiteKey = ref('')

const SITE_TYPE_OPTIONS: Array<{ value: BtSiteType; label: string }> = [
  { value: 'classic', label: '经典站点（/site?action=SetSSL）' },
  { value: 'docker', label: '宝塔 13.x Docker 站点（/mod/docker/com/set_site_ssl）' },
]

const btPluginEnabled = computed(() => pluginStore.isEnabled('bt-panel'))
const sites = computed<CertificateBtPanelSiteOption[]>(() => btSitesPayload.value?.sites ?? [])
const classicSiteCount = computed(() => sites.value.filter((s) => s.siteType !== 'docker').length)
const dockerSiteCount = computed(() => sites.value.filter((s) => s.siteType === 'docker').length)

function siteOptionKey(site: CertificateBtPanelSiteOption): string {
  return `${site.siteType}:${site.id}:${site.name}`
}

const siteOptions = computed(() => {
  const opts: Array<{ value: string; label: string }> = [
    { value: '', label: '选择该主机已接入的宝塔站点（区分经典站点与 Docker 站点）' },
  ]
  for (const site of sites.value) {
    const typeTag =
      site.siteType === 'docker'
        ? `[13.x Docker · ${site.projectType || 'Docker'}]`
        : `[经典站点${site.projectType ? ` · ${site.projectType}` : ''}]`
    const statusHint = site.status === '0' ? ' · 已停用' : ''
    const psHint = site.ps ? ` · ${site.ps}` : ''
    opts.push({
      value: siteOptionKey(site),
      label: `${typeTag} ${site.name}${statusHint}${psHint}`,
    })
  }
  return opts
})

function patchConfig(patch: Partial<BtPanelSiteTargetConfig>) {
  emit('update:modelValue', {
    ...props.modelValue,
    ...patch,
  })
}

function syncSelectionFromModel() {
  const curName = props.modelValue.siteName.trim().toLowerCase()
  if (!curName) {
    selectedSiteKey.value = ''
    return
  }
  const matched = sites.value.find(
    (s) =>
      s.name.toLowerCase() === curName &&
      (s.siteType === props.modelValue.siteType || !props.modelValue.siteType),
  )
  selectedSiteKey.value = matched ? siteOptionKey(matched) : ''
}

let fetchSeq = 0

async function loadHostBtSites(hostId: string) {
  const id = hostId.trim()
  const seq = ++fetchSeq
  sitesError.value = null
  pluginDisabledBlocked.value = false

  if (!id) {
    btSitesPayload.value = null
    selectedSiteKey.value = ''
    return
  }

  if (!btPluginEnabled.value) {
    btSitesPayload.value = null
    pluginDisabledBlocked.value = true
    return
  }

  loadingSites.value = true
  try {
    const payload = await ohpApi.listCertificateHostBtPanelSites(id)
    if (seq !== fetchSeq || props.hostId.trim() !== id) return
    btSitesPayload.value = payload
    syncSelectionFromModel()
  } catch (err) {
    if (seq !== fetchSeq || props.hostId.trim() !== id) return
    btSitesPayload.value = null
    if (err instanceof ApiError && err.status === 403) {
      pluginDisabledBlocked.value = true
      sitesError.value = null
    } else {
      sitesError.value = err instanceof Error ? err.message : '拉取该主机的宝塔站点列表失败'
    }
  } finally {
    if (seq === fetchSeq) {
      loadingSites.value = false
    }
  }
}

watch(
  [() => props.hostId, btPluginEnabled],
  ([nextHostId], prev) => {
    const prevHostId = prev?.[0]
    selectedSiteKey.value = ''
    if (prevHostId && prevHostId !== nextHostId && props.modelValue.siteId) {
      patchConfig({ siteId: undefined })
    }
    void loadHostBtSites(nextHostId)
  },
  { immediate: true },
)

function handleSelectSite(key: string) {
  selectedSiteKey.value = key
  if (!key) return
  const site = sites.value.find((s) => siteOptionKey(s) === key)
  if (!site) return

  patchConfig({
    siteName: site.name,
    siteType: site.siteType,
    siteId: site.id > 0 ? site.id : undefined,
    projectType: site.projectType || (site.siteType === 'docker' ? 'Docker' : ''),
  })
  const hostLabel = props.hostName || props.hostId
  emit('suggestName', `${hostLabel} · 宝塔 ${site.name}`)
}

function handleManualSiteNameChange(val: string | number) {
  const nextName = String(val)
  const matched = sites.value.find(
    (s) => s.name.toLowerCase() === nextName.trim().toLowerCase() && s.siteType === props.modelValue.siteType,
  )
  selectedSiteKey.value = matched ? siteOptionKey(matched) : ''
  patchConfig({
    siteName: nextName,
    siteId: matched && matched.id > 0 ? matched.id : undefined,
  })
}

function handleSiteTypeChange(next: string) {
  const siteType: BtSiteType = next === 'docker' ? 'docker' : 'classic'
  const matched = sites.value.find(
    (s) => s.name.toLowerCase() === props.modelValue.siteName.trim().toLowerCase() && s.siteType === siteType,
  )
  selectedSiteKey.value = matched ? siteOptionKey(matched) : ''
  patchConfig({
    siteType,
    siteId: matched && matched.id > 0 ? matched.id : undefined,
    projectType:
      matched?.projectType ||
      (siteType === 'docker'
        ? props.modelValue.projectType && props.modelValue.projectType.toLowerCase().includes('docker')
          ? props.modelValue.projectType
          : 'Docker'
        : props.modelValue.projectType && !props.modelValue.projectType.toLowerCase().includes('docker')
          ? props.modelValue.projectType
          : ''),
  })
}
</script>

<template>
  <div class="space-y-3">
    <!-- bt-panel 插件停用拦截提醒 -->
    <div
      v-if="pluginDisabledBlocked || !btPluginEnabled"
      class="flex items-start gap-2 rounded-md border border-[var(--ll-warn-border)] bg-status-warn-bg px-3 py-2 text-[11px] text-status-warn"
    >
      <ShieldAlert class="mt-0.5 h-3.5 w-3.5 shrink-0" />
      <div class="space-y-0.5">
        <div class="font-semibold">「宝塔面板桥接」(bt-panel) 插件当前已停用</div>
        <p class="leading-relaxed text-ink-2">
          无法拉取宝塔站点列表，且下发时将被控制面严格拦截（返回 <code class="font-mono-num">403 plugin_disabled</code> 并写入
          <code class="font-mono-num">blocked</code> 审计）。请先在插件中心启用「宝塔面板桥接」，或手工填写站点名暂存绑定。
        </p>
      </div>
    </div>

    <!-- 主机宝塔站点下拉选择器 -->
    <div v-else class="space-y-2 rounded-md border border-border/80 bg-muted/20 p-2.5">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <span class="inline-flex items-center gap-1.5 text-[11px] font-medium text-ink">
          <Globe class="h-3.5 w-3.5 text-ink-muted" />
          <span>从目标主机已接入的宝塔面板选取站点</span>
        </span>

        <div class="flex items-center gap-1.5">
          <span v-if="loadingSites" class="inline-flex items-center gap-1 text-[10.5px] text-ink-muted">
            <RefreshCw class="h-3 w-3 animate-spin" />
            <span>拉取站点…</span>
          </span>
          <template v-else-if="btSitesPayload?.bound">
            <Badge v-if="classicSiteCount > 0" variant="secondary" size="xs" mono>
              经典 {{ classicSiteCount }}
            </Badge>
            <Badge v-if="dockerSiteCount > 0" variant="default" size="xs" mono>
              Docker {{ dockerSiteCount }}
            </Badge>
          </template>
          <Button
            type="button"
            size="xs"
            variant="ghost"
            class="h-6 px-1.5 text-[10.5px]"
            :disabled="loadingSites || !hostId"
            @click="loadHostBtSites(hostId)"
          >
            <RefreshCw class="h-3 w-3" :class="loadingSites ? 'animate-spin' : ''" />
            <span>刷新</span>
          </Button>
        </div>
      </div>

      <!-- 主机未绑定宝塔面板提示 -->
      <div
        v-if="!loadingSites && btSitesPayload && !btSitesPayload.bound"
        class="flex items-start gap-1.5 rounded border border-[var(--ll-warn-border)] bg-status-warn-bg/60 px-2.5 py-1.5 text-[11px] text-status-warn"
      >
        <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <span>
          该主机尚未绑定宝塔面板凭据：请先前往单机详情「宝塔面板」页签完成接入，控制面将自动复用已加密保存的地址、TLS 选项与 API 密钥（无需重复录入）。
        </span>
      </div>

      <!-- 已绑定且拉取到站点列表 -->
      <Select
        v-else-if="sites.length > 0"
        :model-value="selectedSiteKey"
        :options="siteOptions"
        size="sm"
        aria-label="选择宝塔面板站点"
        class="w-full"
        @update:model-value="handleSelectSite"
      />

      <p
        v-else-if="!loadingSites && btSitesPayload?.bound && sites.length === 0"
        class="text-[11px] text-ink-muted"
      >
        该主机的宝塔面板暂未发现站点（{{ btSitesPayload.panelUrl }}），可先手工填写站点名称。
      </p>

      <p v-if="sitesError" class="flex items-start gap-1.5 text-[11px] text-status-danger">
        <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <span class="break-words">{{ sitesError }}</span>
      </p>

      <p v-if="btSitesPayload?.bound && btSitesPayload.panelUrl" class="font-mono-num text-[10.5px] text-ink-muted">
        复用主机凭据：{{ btSitesPayload.panelUrl }}
        <span v-if="btSitesPayload.btVersion"> · 宝塔 v{{ btSitesPayload.btVersion }}</span>
      </p>
    </div>

    <!-- 站点名称与站点类型（下拉自动回填，亦支持微调/手工录入） -->
    <div class="grid gap-2.5 sm:grid-cols-2">
      <label class="block space-y-1">
        <span class="text-[11px] font-medium text-ink-muted">宝塔站点名称（必填）</span>
        <Input
          :model-value="modelValue.siteName"
          size="sm"
          mono
          placeholder="例如：ops-demo.dev"
          @update:model-value="handleManualSiteNameChange"
        />
      </label>

      <div class="space-y-1">
        <span class="block text-[11px] font-medium text-ink-muted">站点类型（路由对应 SetSSL 接口）</span>
        <Select
          :model-value="modelValue.siteType"
          :options="SITE_TYPE_OPTIONS"
          size="sm"
          aria-label="选择宝塔站点类型"
          class="w-full"
          @update:model-value="handleSiteTypeChange"
        />
      </div>
    </div>

    <!-- 网站 SSL 专属安全边界说明 -->
    <div class="flex items-start gap-1.5 rounded border border-border/70 bg-muted/15 px-2.5 py-2 text-[10.5px] text-ink-muted">
      <ShieldCheck class="mt-0.5 h-3.5 w-3.5 shrink-0 text-ink-2" />
      <p class="leading-relaxed">
        严格仅面向<strong class="text-ink">网站 SSL</strong>下发（经典站点调用
        <code class="font-mono-num">/site?action=SetSSL</code>，宝塔 13.x Docker 站点调用
        <code class="font-mono-num">/mod/docker/com/set_site_ssl</code>），<strong class="text-ink">绝不</strong>修改宝塔面板自身控制台
        HTTPS 证书；删除部署目标仅移除控制面记录，绝不向宝塔发起关闭或卸载站点 SSL 请求。
      </p>
    </div>
  </div>
</template>
