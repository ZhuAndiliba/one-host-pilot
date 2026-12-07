<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { RefreshCw, Save, ShieldAlert, X } from 'lucide-vue-next'
import { Badge, Button, Input, Select, Switch } from '@/components/ui'
import BtPanelSiteTargetFields from './BtPanelSiteTargetFields.vue'
import ManagedHostFileTargetFields from './ManagedHostFileTargetFields.vue'
import OnePanelSiteTargetFields from './OnePanelSiteTargetFields.vue'
import type { CertificateDeployTargetPrefill } from './certificateObservation'
import {
  CERT_DEPLOY_TARGET_TYPE_META,
  useCertificatesStore,
} from '@/stores/certificates'
import { useOpsStore } from '@/stores/ops'
import type {
  BtPanelSiteTargetConfig,
  CertDeployTargetType,
  CertificateDeployTargetConfig,
  CertificateDeployTargetDTO,
  ManagedCertificateDTO,
  ManagedHostFileTargetConfig,
  OnePanelSiteTargetConfig,
} from '@/types/domain'

const props = defineProps<{
  cert: ManagedCertificateDTO
  editingTarget: CertificateDeployTargetDTO | null
  prefill?: CertificateDeployTargetPrefill | null
}>()

const emit = defineEmits<{
  cancel: []
  saved: []
}>()

const certStore = useCertificatesStore()
const opsStore = useOpsStore()

const TARGET_TYPES: CertDeployTargetType[] = [
  'managed_host_file',
  'one_panel_site',
  'bt_panel_site',
]

const isEditMode = computed(() => props.editingTarget !== null)
const hosts = computed(() => opsStore.servers.value)

const hostOptions = computed(() =>
  hosts.value.map((h) => {
    const statusLabel =
      h.probeStatus === 'online'
        ? '在线'
        : h.probeStatus === 'stale'
          ? '旧样本'
          : '断联'
    return {
      value: h.id,
      label: `${h.name} (${h.ip || h.id}) · ${statusLabel}`,
    }
  }),
)

const targetType = ref<CertDeployTargetType>('managed_host_file')
const name = ref('')
const hostId = ref('')
const enabled = ref(true)
const hostFileConfig = ref<ManagedHostFileTargetConfig>({
  certPath: '',
  keyPath: '',
  reloadAction: 'nginx_reload',
  systemdUnit: '',
  dockerContainer: '',
  customShellCommand: '',
  rollbackOnFailure: true,
})
const onePanelConfig = ref<OnePanelSiteTargetConfig>({
  deployMode: 'ssl_id',
  sslId: undefined,
  sslPrimaryDomain: undefined,
  websiteId: undefined,
  websiteName: undefined,
  description: '',
})
const btPanelConfig = ref<BtPanelSiteTargetConfig>({
  siteName: '',
  siteType: 'classic',
  siteId: undefined,
  projectType: '',
})
const saving = ref(false)
const formError = ref<string | null>(null)

function resetFromProps() {
  formError.value = null
  const existing = props.editingTarget
  if (existing) {
    targetType.value = (existing.targetType as CertDeployTargetType) || 'managed_host_file'
    name.value = existing.name
    hostId.value = existing.hostId
    enabled.value = existing.enabled
    hostFileConfig.value = {
      certPath: existing.config.certPath ?? '',
      keyPath: existing.config.keyPath ?? '',
      reloadAction: existing.config.reloadAction ?? 'none',
      systemdUnit: existing.config.systemdUnit ?? '',
      dockerContainer: existing.config.dockerContainer ?? '',
      customShellCommand: existing.config.customShellCommand ?? '',
      rollbackOnFailure: existing.config.rollbackOnFailure !== false,
      sourceNginxSiteName: existing.config.sourceNginxSiteName,
    }
    onePanelConfig.value = {
      deployMode: existing.config.deployMode === 'website_id' ? 'website_id' : 'ssl_id',
      sslId: typeof existing.config.sslId === 'number' && existing.config.sslId > 0 ? existing.config.sslId : undefined,
      sslPrimaryDomain: typeof existing.config.sslPrimaryDomain === 'string' ? existing.config.sslPrimaryDomain : undefined,
      websiteId: typeof existing.config.websiteId === 'number' && existing.config.websiteId > 0 ? existing.config.websiteId : undefined,
      websiteName: typeof existing.config.websiteName === 'string' ? existing.config.websiteName : undefined,
      description: typeof existing.config.description === 'string' ? existing.config.description : '',
    }
    btPanelConfig.value = {
      siteName: existing.config.siteName ?? '',
      siteType: existing.config.siteType === 'docker' ? 'docker' : 'classic',
      siteId: typeof existing.config.siteId === 'number' && existing.config.siteId > 0 ? existing.config.siteId : undefined,
      projectType: existing.config.projectType ?? '',
    }
    return
  }

  const pf = props.prefill
  if (pf) {
    targetType.value = pf.targetType || 'managed_host_file'
    name.value = pf.suggestedName ?? ''
    hostId.value =
      pf.hostId ||
      hosts.value.find((h) => h.probeStatus === 'online')?.id ||
      hosts.value[0]?.id ||
      ''
    enabled.value = true
    hostFileConfig.value = {
      certPath: pf.certPath ?? '',
      keyPath: pf.keyPath ?? '',
      reloadAction: pf.reloadAction ?? 'nginx_reload',
      systemdUnit: '',
      dockerContainer: '',
      customShellCommand: '',
      rollbackOnFailure: true,
      sourceNginxSiteName: pf.sourceNginxSiteName,
    }
    const onePanelMode =
      pf.sslId && pf.sslId > 0
        ? 'ssl_id'
        : pf.onePanelDeployMode ?? (pf.websiteId && pf.websiteId > 0 ? 'website_id' : 'ssl_id')
    onePanelConfig.value = {
      deployMode: onePanelMode,
      sslId: pf.sslId && pf.sslId > 0 ? pf.sslId : undefined,
      sslPrimaryDomain: pf.sslId && pf.sslId > 0 ? pf.sourceDomain : undefined,
      websiteId: pf.websiteId && pf.websiteId > 0 ? pf.websiteId : undefined,
      websiteName: pf.websiteName || pf.sourceDomain || undefined,
      description: '',
    }
    btPanelConfig.value = {
      siteName: pf.btSiteName ?? pf.sourceDomain ?? '',
      siteType: pf.btSiteType === 'docker' ? 'docker' : 'classic',
      siteId: pf.btSiteId && pf.btSiteId > 0 ? pf.btSiteId : undefined,
      projectType: pf.btProjectType ?? '',
    }
    return
  }

  targetType.value = 'managed_host_file'
  name.value = ''
  hostId.value = hosts.value.find((h) => h.probeStatus === 'online')?.id ?? hosts.value[0]?.id ?? ''
  enabled.value = true
  hostFileConfig.value = {
    certPath: '',
    keyPath: '',
    reloadAction: 'nginx_reload',
    systemdUnit: '',
    dockerContainer: '',
    customShellCommand: '',
    rollbackOnFailure: true,
  }
  onePanelConfig.value = {
    deployMode: 'ssl_id',
    sslId: undefined,
    sslPrimaryDomain: undefined,
    websiteId: undefined,
    websiteName: undefined,
    description: '',
  }
  btPanelConfig.value = {
    siteName: '',
    siteType: 'classic',
    siteId: undefined,
    projectType: '',
  }
}

watch(
  [() => props.cert.id, () => props.editingTarget?.id ?? null, () => props.prefill],
  () => {
    resetFromProps()
  },
  { immediate: true },
)

const selectedHost = computed(() => hosts.value.find((h) => h.id === hostId.value) ?? null)

const isCustomShell = computed(
  () =>
    targetType.value === 'managed_host_file' &&
    hostFileConfig.value.reloadAction === 'custom_shell',
)

function handleSuggestedName(suggested: string) {
  if (!name.value.trim()) {
    name.value = suggested
  }
}

function validateBeforeSubmit(): string | null {
  if (!hostId.value.trim()) {
    return '请选择目标受管主机'
  }
  if (targetType.value === 'managed_host_file') {
    const cfg = hostFileConfig.value
    const certPath = cfg.certPath.trim()
    const keyPath = cfg.keyPath.trim()
    if (!certPath || !certPath.startsWith('/')) {
      return '证书公钥链路径必须是以 / 开头的绝对路径'
    }
    if (!keyPath || !keyPath.startsWith('/')) {
      return '证书私钥路径必须是以 / 开头的绝对路径'
    }
    if (certPath.includes('..') || keyPath.includes('..')) {
      return '证书与私钥路径不允许包含相对穿越段 ..'
    }
    if (certPath === keyPath) {
      return '证书公钥链路径与私钥路径不能相同'
    }
    if (
      (cfg.reloadAction === 'systemd_reload' || cfg.reloadAction === 'systemd_restart') &&
      !cfg.systemdUnit?.trim()
    ) {
      return '请填写要重载/重启的 systemd unit 名称（如 nginx.service）'
    }
    if (
      (cfg.reloadAction === 'systemd_reload' || cfg.reloadAction === 'systemd_restart') &&
      cfg.systemdUnit?.trim() === 'ohpd.service'
    ) {
      return '禁止在证书下发目标中操作核心服务 ohpd.service'
    }
    if (
      (cfg.reloadAction === 'docker_restart' || cfg.reloadAction === 'docker_nginx_reload') &&
      !cfg.dockerContainer?.trim()
    ) {
      return '请填写目标 Docker 容器名称'
    }
    if (cfg.reloadAction === 'custom_shell' && !cfg.customShellCommand?.trim()) {
      return '请填写自定义后置 Shell 命令文本'
    }
  } else if (targetType.value === 'one_panel_site') {
    const cfg = onePanelConfig.value
    if (cfg.deployMode === 'ssl_id') {
      if (!cfg.sslId || !Number.isSafeInteger(cfg.sslId) || cfg.sslId < 1) {
        return '请选择或填写有效的 1Panel 网站证书 ID（sslId）'
      }
    } else if (cfg.deployMode === 'website_id') {
      if (!cfg.websiteId || !Number.isSafeInteger(cfg.websiteId) || cfg.websiteId < 1) {
        return '请选择或填写有效的 1Panel 网站 ID（websiteId）'
      }
    } else {
      return '请选择有效的 1Panel 网站证书下发模式'
    }
  } else if (targetType.value === 'bt_panel_site') {
    const siteName = btPanelConfig.value.siteName.trim()
    if (!siteName) {
      return '请选择或填写目标宝塔站点名称'
    }
    if (!/^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,254}$/.test(siteName)) {
      return '宝塔站点名称格式无效，仅允许字母、数字及 . _ : -'
    }
    if (btPanelConfig.value.siteType !== 'classic' && btPanelConfig.value.siteType !== 'docker') {
      return '请选择有效的宝塔站点类型（经典站点或 13.x Docker 站点）'
    }
  }
  return null
}

async function handleSubmit() {
  formError.value = null
  const errMsg = validateBeforeSubmit()
  if (errMsg) {
    formError.value = errMsg
    return
  }

  let cleanConfig: CertificateDeployTargetConfig
  if (targetType.value === 'one_panel_site') {
    const cfg = onePanelConfig.value
    cleanConfig =
      cfg.deployMode === 'ssl_id'
        ? {
            deployMode: 'ssl_id',
            sslId: cfg.sslId,
            sslPrimaryDomain: cfg.sslPrimaryDomain?.trim() || undefined,
            description: cfg.description?.trim() || undefined,
          }
        : {
            deployMode: 'website_id',
            websiteId: cfg.websiteId,
            websiteName: cfg.websiteName?.trim() || undefined,
          }
  } else if (targetType.value === 'bt_panel_site') {
    const cfg: BtPanelSiteTargetConfig = {
      siteName: btPanelConfig.value.siteName.trim(),
      siteType: btPanelConfig.value.siteType === 'docker' ? 'docker' : 'classic',
      siteId:
        typeof btPanelConfig.value.siteId === 'number' && btPanelConfig.value.siteId > 0
          ? btPanelConfig.value.siteId
          : undefined,
      projectType: btPanelConfig.value.projectType?.trim() || undefined,
    }
    cleanConfig = cfg as unknown as CertificateDeployTargetConfig
  } else {
    const cfg: ManagedHostFileTargetConfig = {
      certPath: hostFileConfig.value.certPath.trim(),
      keyPath: hostFileConfig.value.keyPath.trim(),
      reloadAction: hostFileConfig.value.reloadAction,
      systemdUnit: hostFileConfig.value.systemdUnit?.trim() || undefined,
      dockerContainer: hostFileConfig.value.dockerContainer?.trim() || undefined,
      customShellCommand: hostFileConfig.value.customShellCommand?.trim() || undefined,
      rollbackOnFailure: hostFileConfig.value.rollbackOnFailure !== false,
      sourceNginxSiteName: hostFileConfig.value.sourceNginxSiteName?.trim() || undefined,
    }
    cleanConfig = cfg as unknown as CertificateDeployTargetConfig
  }

  const basePayload = {
    name: name.value.trim() || undefined,
    enabled: enabled.value,
    targetType: targetType.value,
    hostId: hostId.value.trim(),
    config: cleanConfig,
  }

  // Security invariant: creating or updating custom_shell ALWAYS triggers explicit KernelConfirmDialog.
  if (isCustomShell.value) {
    certStore.requestSaveDeployTargetWithConfirm(
      props.cert,
      isEditMode.value ? 'edit' : 'create',
      props.editingTarget?.id ?? null,
      basePayload,
      hostFileConfig.value.customShellCommand?.trim() ?? '',
      hostFileConfig.value.rollbackOnFailure !== false,
      () => {
        emit('saved')
      },
    )
    return
  }

  saving.value = true
  try {
    if (isEditMode.value && props.editingTarget) {
      await certStore.updateDeployTarget(props.cert, props.editingTarget.id, basePayload)
    } else {
      await certStore.createDeployTarget(props.cert, basePayload)
    }
    emit('saved')
  } catch (err) {
    formError.value = err instanceof Error ? err.message : '保存证书部署目标失败'
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <form
    class="space-y-3 rounded-lg border border-[var(--ll-marker-border)] bg-card p-3.5 text-xs shadow-[var(--ll-shadow-sm)]"
    @submit.prevent="handleSubmit"
  >
    <div class="flex items-center justify-between gap-2">
      <div class="flex flex-wrap items-center gap-1.5">
        <span class="text-[12.5px] font-semibold text-ink">
          {{ isEditMode ? `编辑部署目标 · ${editingTarget?.name}` : '添加证书部署目标' }}
        </span>
        <Badge v-if="!isEditMode && prefill" variant="default" size="xs">已自动带入主机站点上下文</Badge>
        <Badge v-if="isCustomShell" variant="warn" size="xs">保存需二次确认</Badge>
      </div>
      <button
        type="button"
        class="inline-flex h-5 w-5 cursor-pointer items-center justify-center rounded text-ink-muted hover:bg-muted hover:text-ink"
        aria-label="关闭部署目标表单"
        @click="emit('cancel')"
      >
        <X class="h-3.5 w-3.5" />
      </button>
    </div>

    <!-- 目标类型选择 -->
    <div class="space-y-1">
      <span class="text-[11px] font-medium text-ink-muted">部署目标类型</span>
      <div
        role="group"
        aria-label="选择证书部署目标类型"
        class="grid grid-cols-1 gap-1.5 rounded-[6px] border border-border bg-[var(--ds-gray-100)] p-1 sm:grid-cols-3"
      >
        <button
          v-for="tt in TARGET_TYPES"
          :key="tt"
          type="button"
          :disabled="isEditMode"
          class="flex h-7 cursor-pointer items-center justify-center gap-1 rounded-[4px] px-2 text-xs font-medium transition-all disabled:cursor-not-allowed disabled:opacity-50"
          :class="
            targetType === tt
              ? 'bg-card text-ink shadow-[var(--ds-shadow-small)]'
              : 'text-ink-muted hover:text-ink'
          "
          @click="targetType = tt"
        >
          <span class="truncate">{{ CERT_DEPLOY_TARGET_TYPE_META[tt].label }}</span>
        </button>
      </div>
      <p class="text-[10.5px] text-ink-muted">
        {{ CERT_DEPLOY_TARGET_TYPE_META[targetType].description }}
      </p>
    </div>

    <!-- 主机与名称 -->
    <div class="grid gap-2.5 sm:grid-cols-2">
      <div class="space-y-1">
        <span class="block text-[11px] font-medium text-ink-muted">目标受管主机（必填）</span>
        <Select
          v-if="hostOptions.length > 0"
          :model-value="hostId"
          :options="hostOptions"
          size="sm"
          aria-label="选择目标受管主机"
          placeholder="选择一台受管主机"
          class="w-full"
          @update:model-value="hostId = $event"
        />
        <p v-else class="text-[11px] text-status-warn">暂无已纳管的受管主机，请先登记主机。</p>
      </div>

      <label class="block space-y-1">
        <span class="text-[11px] font-medium text-ink-muted">目标名称（留空自动命名）</span>
        <Input
          v-model="name"
          size="sm"
          placeholder="例如：hk-edge-01 · ops-demo.dev"
        />
      </label>
    </div>

    <div
      v-if="selectedHost && selectedHost.probeStatus === 'disconnected'"
      class="flex items-center gap-1.5 rounded border border-[var(--ll-warn-border)] bg-status-warn-bg px-2.5 py-1.5 text-[11px] text-status-warn"
    >
      <ShieldAlert class="h-3.5 w-3.5 shrink-0" />
      <span>
        主机「{{ selectedHost.name }}」当前处于断联状态：可先保存目标配置，下发时将受断联写保护拦截并标为待补发。
      </span>
    </div>

    <!-- 目标类型专属配置段（按 targetType 拆分，便于 1Panel / 宝塔独立扩展） -->
    <ManagedHostFileTargetFields
      v-if="targetType === 'managed_host_file'"
      v-model="hostFileConfig"
      :host-id="hostId"
      @suggest-name="handleSuggestedName"
    />
    <OnePanelSiteTargetFields
      v-else-if="targetType === 'one_panel_site'"
      v-model="onePanelConfig"
      :host-id="hostId"
      @suggest-name="handleSuggestedName"
    />
    <BtPanelSiteTargetFields
      v-else-if="targetType === 'bt_panel_site'"
      v-model="btPanelConfig"
      :host-id="hostId"
      :host-name="selectedHost?.name"
      @suggest-name="handleSuggestedName"
    />

    <!-- 启用开关 -->
    <div class="flex items-center justify-between rounded-md border border-border/80 bg-muted/20 px-3 py-2">
      <div class="space-y-0.5">
        <div class="text-xs font-medium text-ink">启用此部署目标</div>
        <div class="text-[10.5px] text-ink-muted">
          启用后将参与批量下发及后续自动续期分发；停用仅暂停下发，不删除目标机文件。
        </div>
      </div>
      <Switch
        :model-value="enabled"
        aria-label="启用部署目标"
        @update:model-value="enabled = $event"
      />
    </div>

    <p v-if="formError" class="text-[11px] text-status-danger">{{ formError }}</p>

    <div class="flex items-center justify-end gap-1.5 border-t border-border pt-2.5">
      <Button type="button" size="xs" variant="ghost" @click="emit('cancel')">取消</Button>
      <Button type="submit" size="xs" variant="default" :disabled="saving || hostOptions.length === 0">
        <RefreshCw v-if="saving" class="h-3 w-3 animate-spin" />
        <Save v-else class="h-3 w-3" />
        <span>
          {{
            saving
              ? '保存中…'
              : isCustomShell
                ? '二次确认并保存目标'
                : isEditMode
                  ? '保存修改'
                  : '添加目标'
          }}
        </span>
      </Button>
    </div>
  </form>
</template>
