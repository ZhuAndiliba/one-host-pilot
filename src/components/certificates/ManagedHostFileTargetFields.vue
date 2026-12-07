<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { AlertTriangle, FileKey2, RefreshCw, Sparkles, Terminal } from 'lucide-vue-next'
import { Badge, Input, Select, Switch } from '@/components/ui'
import { ohpApi } from '@/lib/api'
import { CERT_HOST_RELOAD_META } from '@/stores/certificates'
import { useOpsStore } from '@/stores/ops'
import type {
  CertHostReloadAction,
  HostDetailBundle,
  ManagedHostFileTargetConfig,
  NginxSite,
} from '@/types/domain'

const props = defineProps<{
  hostId: string
  modelValue: ManagedHostFileTargetConfig
}>()

const emit = defineEmits<{
  'update:modelValue': [value: ManagedHostFileTargetConfig]
  suggestName: [name: string]
}>()

const opsStore = useOpsStore()
const hostDetailCache = new Map<string, HostDetailBundle>()
const hostDetail = shallowRef<HostDetailBundle | null>(null)
const loadingHostDetail = ref(false)
const hostDetailError = ref<string | null>(null)
const selectedNginxSiteId = ref('')

const RELOAD_ACTION_OPTIONS: Array<{ value: CertHostReloadAction; label: string }> = [
  { value: 'none', label: CERT_HOST_RELOAD_META.none.label },
  { value: 'nginx_reload', label: CERT_HOST_RELOAD_META.nginx_reload.label },
  { value: 'systemd_reload', label: CERT_HOST_RELOAD_META.systemd_reload.label },
  { value: 'systemd_restart', label: CERT_HOST_RELOAD_META.systemd_restart.label },
  { value: 'docker_restart', label: CERT_HOST_RELOAD_META.docker_restart.label },
  { value: 'docker_nginx_reload', label: CERT_HOST_RELOAD_META.docker_nginx_reload.label },
  { value: 'custom_shell', label: CERT_HOST_RELOAD_META.custom_shell.label },
]

const nginxSites = computed<NginxSite[]>(() => hostDetail.value?.nginxSites ?? [])

const nginxSiteOptions = computed(() => {
  const opts: Array<{ value: string; label: string }> = [
    { value: '', label: '手动录入路径（或从探针 Nginx 站点一键回填）' },
  ]
  for (const site of nginxSites.value) {
    const domains = site.serverNames.length > 0 ? site.serverNames.slice(0, 2).join(', ') : site.name
    const hasPaths = Boolean(site.sslCertificatePath || site.sslCertificateKeyPath)
    const tlsHint =
      typeof site.tlsDaysLeft === 'number'
        ? site.tlsDaysLeft < 0
          ? ` · 观测已过期 ${Math.abs(site.tlsDaysLeft)} 天`
          : ` · 观测剩余 ${site.tlsDaysLeft} 天`
        : ''
    const pathHint = hasPaths ? '' : '（未配置 SSL 路径）'
    opts.push({
      value: site.id,
      label: `${domains}${tlsHint}${pathHint}`,
    })
  }
  return opts
})

const systemdUnitSuggestions = computed(() =>
  (hostDetail.value?.systemdUnits ?? [])
    .map((u) => u.name)
    .filter((name) => name && name !== 'ohpd.service')
    .slice(0, 8),
)

const dockerContainerSuggestions = computed(() =>
  (hostDetail.value?.dockerContainers ?? [])
    .map((c) => c.name)
    .filter(Boolean)
    .slice(0, 8),
)

const currentReloadMeta = computed(
  () => CERT_HOST_RELOAD_META[props.modelValue.reloadAction] ?? CERT_HOST_RELOAD_META.none,
)

function patchConfig(patch: Partial<ManagedHostFileTargetConfig>) {
  emit('update:modelValue', {
    ...props.modelValue,
    ...patch,
  })
}

async function fetchHostDetail(hostId: string) {
  const id = hostId.trim()
  if (!id) {
    hostDetail.value = null
    hostDetailError.value = null
    return
  }
  const cached = hostDetailCache.get(id)
  if (cached) {
    hostDetail.value = cached
    hostDetailError.value = null
    return
  }
  loadingHostDetail.value = true
  hostDetailError.value = null
  try {
    const detail = await ohpApi.getHostDetail(id)
    hostDetailCache.set(id, detail)
    if (props.hostId.trim() === id) {
      hostDetail.value = detail
    }
  } catch (err) {
    if (props.hostId.trim() === id) {
      hostDetail.value = null
      hostDetailError.value = err instanceof Error ? err.message : '无法加载主机探针观测信息'
    }
  } finally {
    if (props.hostId.trim() === id) {
      loadingHostDetail.value = false
    }
  }
}

watch(
  () => props.hostId,
  (nextHostId) => {
    selectedNginxSiteId.value = ''
    void fetchHostDetail(nextHostId)
  },
  { immediate: true },
)

watch(
  [nginxSites, () => props.modelValue.sourceNginxSiteName],
  ([sites, sourceName]) => {
    if (!sourceName) return
    const matched = sites.find((s) => s.name.toLowerCase() === sourceName.trim().toLowerCase())
    if (matched && selectedNginxSiteId.value !== matched.id) {
      selectedNginxSiteId.value = matched.id
    }
  },
  { immediate: true },
)

function handleSelectNginxSite(siteId: string) {
  selectedNginxSiteId.value = siteId
  if (!siteId) return
  const site = nginxSites.value.find((s) => s.id === siteId)
  if (!site) return

  const nextPatch: Partial<ManagedHostFileTargetConfig> = {
    sourceNginxSiteName: site.name,
  }
  if (site.sslCertificatePath) {
    nextPatch.certPath = site.sslCertificatePath
  }
  if (site.sslCertificateKeyPath) {
    nextPatch.keyPath = site.sslCertificateKeyPath
  }
  if (props.modelValue.reloadAction === 'none') {
    nextPatch.reloadAction = 'nginx_reload'
  }
  patchConfig(nextPatch)
  const hostLabel = opsStore.serverById(props.hostId)?.name || props.hostId
  emit('suggestName', `${hostLabel} · ${site.name}`)
}

function handleReloadActionChange(next: string) {
  const action = next as CertHostReloadAction
  patchConfig({
    reloadAction: action,
    rollbackOnFailure: props.modelValue.rollbackOnFailure ?? true,
  })
}
</script>

<template>
  <div class="space-y-3">
    <!-- 探针采集 Nginx 站点一键回填 -->
    <div class="space-y-1.5 rounded-md border border-border/80 bg-muted/20 p-2.5">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <span class="inline-flex items-center gap-1.5 text-[11px] font-medium text-ink">
          <Sparkles class="h-3.5 w-3.5 text-ink-muted" />
          <span>从探针 Nginx 站点一键带入路径</span>
        </span>
        <span v-if="loadingHostDetail" class="inline-flex items-center gap-1 text-[10.5px] text-ink-muted">
          <RefreshCw class="h-3 w-3 animate-spin" />
          <span>读取探针站点…</span>
        </span>
        <Badge v-else-if="nginxSites.length > 0" variant="secondary" size="xs" mono>
          发现 {{ nginxSites.length }} 个站点
        </Badge>
        <span v-else class="text-[10.5px] text-ink-faint">该主机暂无探针 Nginx 站点，可手工录入路径</span>
      </div>

      <Select
        v-if="nginxSites.length > 0"
        :model-value="selectedNginxSiteId"
        :options="nginxSiteOptions"
        size="sm"
        aria-label="选择探针 Nginx 站点自动回填路径"
        class="w-full"
        @update:model-value="handleSelectNginxSite"
      />
      <p v-if="hostDetailError" class="text-[10.5px] text-status-warn">{{ hostDetailError }}</p>
      <p class="text-[10.5px] text-ink-muted">
        探针仅只读采集配置中的 <code class="font-mono-num">ssl_certificate</code> 与
        <code class="font-mono-num">ssl_certificate_key</code> 路径字符串；回填后仍可手工修改。
      </p>
    </div>

    <!-- 证书与私钥绝对路径 -->
    <div class="grid gap-2.5 sm:grid-cols-2">
      <label class="block space-y-1">
        <span class="inline-flex items-center gap-1 text-[11px] font-medium text-ink-muted">
          <span>证书公钥链路径（fullchain.pem · 0644）</span>
        </span>
        <Input
          :model-value="modelValue.certPath"
          size="sm"
          mono
          placeholder="/etc/nginx/ssl/example.com/fullchain.pem"
          @update:model-value="patchConfig({ certPath: String($event) })"
        />
      </label>

      <label class="block space-y-1">
        <span class="inline-flex items-center gap-1 text-[11px] font-medium text-ink-muted">
          <FileKey2 class="h-3 w-3" />
          <span>证书私钥路径（privkey.pem · 0600）</span>
        </span>
        <Input
          :model-value="modelValue.keyPath"
          size="sm"
          mono
          placeholder="/etc/nginx/ssl/example.com/privkey.pem"
          @update:model-value="patchConfig({ keyPath: String($event) })"
        />
      </label>
    </div>

    <p class="text-[10.5px] text-ink-muted">
      强制规范绝对路径（拒绝 <code class="font-mono-num">..</code>、同路径冲突、符号链接逃逸及
      <code class="font-mono-num">/proc /sys /dev /boot /etc/systemd /etc/pam.d /etc/sudoers</code> 等危险目录）；覆盖前自动备份并原子替换。
    </p>

    <!-- 重载动作选择 -->
    <div class="space-y-1.5">
      <span class="block text-[11px] font-medium text-ink-muted">文件替换后的服务重载动作</span>
      <Select
        :model-value="modelValue.reloadAction"
        :options="RELOAD_ACTION_OPTIONS"
        size="sm"
        aria-label="选择重载动作"
        class="w-full"
        @update:model-value="handleReloadActionChange"
      />
      <p class="text-[10.5px] text-ink-muted">{{ currentReloadMeta.description }}</p>
    </div>

    <!-- systemd unit 输入与快捷带入 -->
    <div
      v-if="modelValue.reloadAction === 'systemd_reload' || modelValue.reloadAction === 'systemd_restart'"
      class="space-y-1.5 rounded-md border border-border/80 bg-muted/15 p-2.5"
    >
      <label class="block space-y-1">
        <span class="text-[11px] font-medium text-ink-muted">systemd Unit 名称（禁止操作 ohpd.service）</span>
        <Input
          :model-value="modelValue.systemdUnit ?? ''"
          size="sm"
          mono
          placeholder="例如：nginx.service 或 caddy.service"
          @update:model-value="patchConfig({ systemdUnit: String($event) })"
        />
      </label>
      <div v-if="systemdUnitSuggestions.length > 0" class="flex flex-wrap items-center gap-1 pt-0.5">
        <span class="text-[10.5px] text-ink-muted">快捷选择：</span>
        <button
          v-for="u in systemdUnitSuggestions"
          :key="u"
          type="button"
          class="font-mono-num cursor-pointer rounded border border-border bg-card px-1.5 py-0.5 text-[10.5px] text-ink-2 hover:border-ink-muted hover:text-ink"
          @click="patchConfig({ systemdUnit: u })"
        >
          {{ u }}
        </button>
      </div>
    </div>

    <!-- Docker 容器名输入与快捷带入 -->
    <div
      v-if="modelValue.reloadAction === 'docker_restart' || modelValue.reloadAction === 'docker_nginx_reload'"
      class="space-y-1.5 rounded-md border border-border/80 bg-muted/15 p-2.5"
    >
      <label class="block space-y-1">
        <span class="text-[11px] font-medium text-ink-muted">Docker 容器名称</span>
        <Input
          :model-value="modelValue.dockerContainer ?? ''"
          size="sm"
          mono
          placeholder="例如：edge-nginx 或 openresty"
          @update:model-value="patchConfig({ dockerContainer: String($event) })"
        />
      </label>
      <div v-if="dockerContainerSuggestions.length > 0" class="flex flex-wrap items-center gap-1 pt-0.5">
        <span class="text-[10.5px] text-ink-muted">快捷选择：</span>
        <button
          v-for="c in dockerContainerSuggestions"
          :key="c"
          type="button"
          class="font-mono-num cursor-pointer rounded border border-border bg-card px-1.5 py-0.5 text-[10.5px] text-ink-2 hover:border-ink-muted hover:text-ink"
          @click="patchConfig({ dockerContainer: c })"
        >
          {{ c }}
        </button>
      </div>
    </div>

    <!-- 自定义后置 Shell 护栏面板 -->
    <div
      v-if="modelValue.reloadAction === 'custom_shell'"
      class="space-y-2.5 rounded-md border border-[var(--ll-warn-border)] bg-status-warn-bg/50 p-3"
    >
      <div class="flex items-start gap-2 text-[11px] text-status-warn">
        <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <div class="space-y-0.5">
          <div class="font-semibold">自定义后置 Shell 安全护栏（保存将触发二次确认）</div>
          <p class="leading-relaxed text-ink-2">
            命令以目标主机配置的 <code class="font-mono-num">sshUser</code> 直接执行
            <code class="font-mono-num">sh -c &lt;command&gt;</code>，控制面<strong>绝不隐式附加 sudo -n</strong>；
            强制 60 秒超时与 8KB 输出截断，保存时完整命令文本落盘操作审计，且对原生 AI 完全隔离。
          </p>
        </div>
      </div>

      <label class="block space-y-1">
        <span class="inline-flex items-center gap-1 text-[11px] font-medium text-ink">
          <Terminal class="h-3 w-3 text-ink-muted" />
          <span>自定义后置命令（sh -c）</span>
        </span>
        <textarea
          :value="modelValue.customShellCommand ?? ''"
          rows="2"
          class="font-mono-num w-full rounded-[6px] border border-border bg-card px-2.5 py-1.5 text-xs text-ink placeholder:text-ink-faint focus:border-[var(--ds-gray-alpha-600)] focus:outline-none"
          placeholder="例如：caddy reload --config /etc/caddy/Caddyfile"
          @input="patchConfig({ customShellCommand: ($event.target as HTMLTextAreaElement).value })"
        />
      </label>

      <div class="flex items-center justify-between gap-2 rounded border border-border/70 bg-card px-2.5 py-2">
        <div class="space-y-0.5">
          <div class="text-[11.5px] font-medium text-ink">命令非零退出时自动回滚备份证书与私钥</div>
          <div class="text-[10.5px] text-ink-muted">
            默认开启；关闭后命令失败将保留新写入的证书文件并标记该目标失败。
          </div>
        </div>
        <Switch
          :model-value="modelValue.rollbackOnFailure !== false"
          aria-label="命令失败自动回滚备份证书"
          @update:model-value="patchConfig({ rollbackOnFailure: $event })"
        />
      </div>
    </div>
  </div>
</template>
