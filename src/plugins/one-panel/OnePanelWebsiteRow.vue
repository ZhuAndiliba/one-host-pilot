<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, useId } from 'vue'
import { useRouter } from 'vue-router'
import { ChevronRight, ShieldCheck } from 'lucide-vue-next'
import { Badge, Button } from '@/components/ui'
import { usePluginStore } from '@/stores/plugins'
import { isOnePanelBindingChanged, onePanelApi, onePanelErrorMessage, type OnePanelDomain, type OnePanelWebsite } from './api'
import OnePanelEvidenceSheet from './OnePanelEvidenceSheet.vue'
import { useOnePanelActions } from './useOnePanelActions'

const props = defineProps<{ hostId: string; site: OnePanelWebsite; bindingRevision?: string }>()
const emit = defineEmits<{ 'site-changed': []; 'binding-changed': [] }>()
const router = useRouter()
const pluginStore = usePluginStore()
const isCertificatesEnabled = computed(() => pluginStore.isEnabled('certificates'))
const bindingChanged = () => emit('binding-changed')
const { available, request } = useOnePanelActions(() => props.hostId, () => props.bindingRevision, bindingChanged)
const enabled = computed(() => props.site.status.trim().toLowerCase() === 'running')
const canToggle = computed(() => props.site.type.trim().toLowerCase() !== 'stream' && ['running', 'stopped'].includes(props.site.status.trim().toLowerCase()))
const canBindCert = computed(() => isCertificatesEnabled.value && props.site.type.trim().toLowerCase() !== 'stream')

function bindManagedCertificate() {
  if (!canBindCert.value) return
  const siteName = props.site.primaryDomain || props.site.alias || ''
  const query: Record<string, string> = {
    action: 'bind_target',
    targetType: 'one_panel_site',
    hostId: props.hostId,
    websiteId: String(props.site.id),
  }
  if (siteName) {
    query.websiteName = siteName
    query.domain = siteName
  }
  void router.push({ path: '/certificates', query })
}

function requestToggle() {
  const name = props.site.primaryDomain || props.site.alias
  if (!name || !canToggle.value) return
  request({ action: enabled.value ? 'site_disable' : 'site_enable', id: props.site.id, name }, {
    label: enabled.value ? '停用站点' : '启用站点', target: name, targetType: 'nginx',
    risk: enabled.value ? 'high' : 'medium',
    impact: enabled.value
      ? '此站点的外部访问将受影响。只变更这条 1Panel 站点记录，不调用本机 Nginx 重载。'
      : '恢复此 1Panel 站点的服务。面板启用不等同于 HTTP/TLS 探活通过。',
    onAccepted: () => emit('site-changed'),
  })
}

const domainsId = useId()
const expanded = shallowRef(false)
const domains = shallowRef<OnePanelDomain[] | null>(null)
const loading = shallowRef(false)
const error = shallowRef('')
let controller: AbortController | null = null

const status = computed(() => {
  switch (props.site.status.trim().toLowerCase()) {
    case 'running': return { variant: 'ok', label: '已启用' } as const
    case 'stopped': return { variant: 'muted', label: '已停用' } as const
    default: return { variant: 'muted', label: '未知' } as const
  }
})
const siteType = computed(() => {
  switch (props.site.type.trim().toLowerCase()) {
    case 'static': return '静态网站'
    case 'proxy': return '反向代理'
    case 'deployment': return '应用部署'
    case 'runtime': return '运行环境'
    case 'subsite': return '子站点'
    case 'stream': return '四层代理'
    default: return '—'
  }
})
const protocol = computed(() => {
  const value = props.site.protocol.trim().toUpperCase()
  return ['HTTP', 'HTTPS', 'TCP', 'UDP'].includes(value) ? value : '—'
})
const ports = computed(() => domains.value
  ? [...new Set(domains.value.map((domain) => domain.port))].sort((a, b) => a - b).join(' / ') || '—'
  : '展开查看',
)

async function loadDomains() {
  if (loading.value || !props.bindingRevision) return
  const pending = new AbortController()
  controller = pending
  loading.value = true
  error.value = ''
  try {
    const result = await onePanelApi.domains(props.hostId, props.site.id, pending.signal, props.bindingRevision)
    if (pending.signal.aborted) return
    if (!Array.isArray(result?.items)) throw new Error('Invalid domain result')
    domains.value = result.items
  } catch (err) {
    if (pending.signal.aborted) return
    error.value = onePanelErrorMessage(err, '读取此网站的域名绑定失败。')
    if (isOnePanelBindingChanged(err)) bindingChanged()
  } finally {
    if (controller === pending) {
      controller = null
      loading.value = false
    }
  }
}

function toggleDomains() {
  expanded.value = !expanded.value
  if (expanded.value && !domains.value && !error.value) void loadDomains()
}

onBeforeUnmount(() => controller?.abort())
</script>

<template>
  <tr class="cursor-pointer hover:bg-surface-hover" @click="toggleDomains">
    <th scope="row" class="py-1 pl-3 pr-2 font-normal">
      <Button
        size="xs"
        variant="ghost"
        class="-ml-2 h-auto min-h-7 max-w-full justify-start py-0.5 text-left whitespace-normal"
        :aria-expanded="expanded"
        :aria-controls="expanded ? domainsId : undefined"
        @click.stop="toggleDomains"
      >
        <ChevronRight
          data-icon="inline-start"
          class="size-3.5 shrink-0"
          :class="{ 'rotate-90': expanded }"
          aria-hidden="true"
        />
        <span class="min-w-0 wrap-anywhere">
          <span class="block font-mono-num text-xs font-semibold text-ink">{{ site.primaryDomain || site.alias || '未命名网站' }}</span>
          <span v-if="site.primaryDomain && site.alias && site.alias !== site.primaryDomain" class="block text-ink-muted">{{ site.alias }}</span>
        </span>
        <span class="sr-only">域名绑定</span>
      </Button>
    </th>
    <td class="px-2 py-1.5 whitespace-nowrap"><Badge size="xs" variant="outline">1Panel · OpenResty</Badge></td>
    <td class="px-2 py-1.5 whitespace-nowrap"><Badge :variant="status.variant" size="xs" title="1Panel 面板启用状态">{{ status.label }}</Badge></td>
    <td class="px-2 py-1.5 font-mono-num text-[11px] text-ink-2">{{ ports }}</td>
    <td class="px-2 py-1.5 text-ink-2 whitespace-nowrap">{{ siteType }}<span v-if="protocol !== '—'" class="font-mono-num text-ink-muted"> · {{ protocol }}</span></td>
    <td class="px-2 py-1.5 text-[11px] text-ink-faint whitespace-nowrap">
      <div class="inline-flex items-center gap-1.5">
        <span>未读取</span>
        <Button
          v-if="canBindCert"
          size="xs"
          variant="ghost"
          class="h-6 px-1.5 text-[11px] text-ink-muted hover:text-ink"
          :title="`为 1Panel 站点 ${site.primaryDomain || site.alias || site.id} 绑定托管证书`"
          @click.stop="bindManagedCertificate"
        >
          <ShieldCheck class="size-3 text-marker" aria-hidden="true" />
          <span class="hidden xl:inline">绑定证书</span>
        </Button>
      </div>
    </td>
    <td class="py-1.5 pl-2 pr-3 text-right text-[11px] text-ink-faint whitespace-nowrap">未探测</td>
  </tr>
  <tr v-if="expanded" :id="domainsId" class="bg-muted/30">
    <td colspan="7" class="px-3 py-3 pl-7">
      <div class="flex flex-col gap-1.5 border-l border-border pl-3 text-xs">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <p class="font-medium text-ink">域名绑定</p>
          <div class="flex flex-wrap items-center gap-1.5">
            <Button
              v-if="canBindCert"
              size="xs"
              variant="outline"
              @click.stop="bindManagedCertificate"
            >
              <ShieldCheck class="size-3 text-marker" aria-hidden="true" />
              绑定托管证书
            </Button>
            <OnePanelEvidenceSheet :host-id="hostId" :target="{ kind: 'website', site }" :binding-revision="bindingRevision" @binding-changed="bindingChanged" />
            <Button v-if="canToggle" size="xs" :disabled="!available" @click="requestToggle">
              {{ enabled ? '停用站点' : '启用站点' }}
            </Button>
          </div>
        </div>
        <p v-if="!bindingRevision" class="text-status-warn" role="status">无法确认站点所属的 1Panel 连接，请刷新列表。</p>
        <p v-else-if="loading || (!domains && !error)" class="text-ink-muted" role="status">正在读取域名绑定…</p>
        <div v-else-if="error" class="flex flex-wrap items-center gap-2">
          <p class="text-status-danger" role="alert">{{ error }}</p>
          <Button size="xs" @click="loadDomains">重试读取</Button>
        </div>
        <p v-else-if="!domains?.length" class="text-ink-muted" role="status">此网站没有绑定域名。</p>
        <ul v-else class="flex flex-col gap-1.5">
          <li v-for="domain in domains" :key="domain.id" class="flex flex-wrap items-baseline gap-x-3 gap-y-0.5">
            <span class="min-w-0 font-mono-num text-ink wrap-anywhere">{{ domain.domain || '—' }}</span>
            <span class="text-ink-muted">端口 <span class="font-mono-num">{{ domain.port }}</span></span>
            <span class="text-ink-muted">SSL 配置：{{ domain.ssl === undefined ? '—' : domain.ssl ? '已启用' : '未启用' }}</span>
          </li>
        </ul>
      </div>
    </td>
  </tr>
</template>
