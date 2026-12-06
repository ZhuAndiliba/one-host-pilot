<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { Globe, RefreshCw } from 'lucide-vue-next'
import { InkCard } from '@/components/looseleaf'
import { Button, Select } from '@/components/ui'
import { ohpApi } from '@/lib/api'
import {
  ONE_PANEL_BINDING_CHANGED_MESSAGE,
  ONE_PANEL_ID,
  ONE_PANEL_PAGE_SIZE,
  isOnePanelConfigured,
  onePanelApi,
  readOnePanelBinding,
} from '@/plugins/one-panel/api'
import OnePanelWebsiteRow from '@/plugins/one-panel/OnePanelWebsiteRow.vue'
import { useOnePanelInventory } from '@/plugins/one-panel/useOnePanelInventory'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import type { CollectorState, NginxSite, ServerNode } from '@/types/domain'
import CollectorStatusNotice from './CollectorStatusNotice.vue'
import HostNginxSiteRow from './HostNginxSiteRow.vue'

const props = defineProps<{
  host: ServerNode
  nginxSites: NginxSite[]
  collectorState?: CollectorState
  focusId: string | null
  defaultSource?: typeof ONE_PANEL_ID
}>()
const emit = defineEmits<{ 'source-change': [source: string] }>()

const plugins = usePluginStore()
const ops = useOpsStore()
const nginxEnabled = computed(() => plugins.isEnabled('nginx'))
const panelEnabled = computed(() => plugins.isEnabled(ONE_PANEL_ID))
const selectedSource = shallowRef('all')
const sources = [
  { value: 'all', label: '全部来源' },
  { value: 'nginx', label: '本机 Nginx' },
  { value: ONE_PANEL_ID, label: '1Panel · OpenResty' },
]
const showNginx = computed(() => nginxEnabled.value && (!panelEnabled.value || selectedSource.value !== ONE_PANEL_ID))
const showPanel = computed(() => panelEnabled.value && (!nginxEnabled.value || selectedSource.value !== 'nginx'))
const nginxDegraded = computed(() => props.collectorState && props.collectorState.status !== 'ok')

const bindingStatus = shallowRef<'loading' | 'unbound' | 'ready' | 'error'>('loading')
const { state: panel, load, reset } = useOnePanelInventory(
  onePanelApi.websites,
  '读取 1Panel 站点失败，请检查连接配置后重试。',
)
let settingsRequest = 0
const panelSites = computed(() => panel.value.data?.items ?? [])
const panelHasMore = computed(() =>
  panel.value.data != null && panel.value.page * ONE_PANEL_PAGE_SIZE < panel.value.total,
)
const hasRows = computed(() => (showNginx.value && props.nginxSites.length > 0) || (showPanel.value && panelSites.value.length > 0))
const panelBusy = computed(() => bindingStatus.value === 'loading' || panel.value.loading)

async function refreshPanelSites() {
  const hostId = props.host.id
  const request = ++settingsRequest
  reset()
  if (!panelEnabled.value) return
  bindingStatus.value = 'loading'
  try {
    const dto = await ohpApi.getPluginSettings(ONE_PANEL_ID, hostId)
    if (request !== settingsRequest || !panelEnabled.value) return
    if (!isOnePanelConfigured(readOnePanelBinding(dto))) {
      bindingStatus.value = 'unbound'
      return
    }
    bindingStatus.value = 'ready'
    void load(hostId, 1)
  } catch {
    if (request === settingsRequest) bindingStatus.value = 'error'
  }
}

function loadMore() {
  if (panelEnabled.value && panelHasMore.value && !panelBusy.value) {
    void load(props.host.id, panel.value.page + 1, true)
  }
}

function reloadNginx() {
  if (nginxEnabled.value) ops.requestReloadNginx(props.host.id)
}

watch([() => props.host.id, panelEnabled], refreshPanelSites, { immediate: true })
watch(() => props.defaultSource, (next) => {
  if (next) selectedSource.value = next
}, { immediate: true })
watch([() => props.host.id, () => props.focusId, nginxEnabled, panelEnabled], () => {
  selectedSource.value = props.defaultSource ?? 'all'
})
onBeforeUnmount(() => { settingsRequest++ })
</script>

<template>
  <div class="flex min-w-0 flex-col gap-3">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="flex items-center gap-1.5 font-hand text-sm font-semibold text-ink">
        <Globe class="size-4 text-marker" aria-hidden="true" />
        站点
      </h2>
      <div class="flex flex-wrap items-center gap-1.5">
        <Select
          v-if="nginxEnabled && panelEnabled"
          v-model="selectedSource"
          :options="sources"
          aria-label="站点来源"
          size="xs"
          @update:model-value="(val) => emit('source-change', String(val ?? 'all'))"
        />
        <Button
          v-if="showPanel && (bindingStatus === 'ready' || bindingStatus === 'error')"
          size="xs"
          :loading="panelBusy"
          @click="refreshPanelSites"
        >
          <RefreshCw v-if="!panelBusy" class="size-3" aria-hidden="true" />
          刷新 1Panel 站点
        </Button>
        <Button v-if="showNginx && nginxSites.length > 0" size="xs" @click="reloadNginx">
          <RefreshCw class="size-3" aria-hidden="true" />
          校验并重载本机 Nginx
        </Button>
      </div>
    </div>

    <CollectorStatusNotice v-if="showNginx && nginxDegraded" :state="collectorState" label="本机 Nginx 站点" />

    <InkCard
      v-if="hasRows || showPanel || (showNginx && !nginxDegraded)"
      :seed="`host-sites-${host.id}`"
      as="section"
      aria-label="站点清单"
      density="crisp"
      padding="none"
    >
      <div v-if="hasRows" class="overflow-x-auto rounded-t-[inherit]">
        <table class="w-full min-w-[760px] border-collapse text-left text-xs">
          <caption class="sr-only">当前主机的站点清单</caption>
          <thead>
            <tr class="border-b border-border bg-muted/40 text-[11px] text-ink-muted">
              <th scope="col" class="py-2 pl-3 pr-2 font-medium">站点 / 域名</th>
              <th scope="col" class="px-2 py-2 font-medium">来源</th>
              <th scope="col" class="px-2 py-2 font-medium">状态</th>
              <th scope="col" class="px-2 py-2 font-medium">监听端口</th>
              <th scope="col" class="px-2 py-2 font-medium">配置摘要</th>
              <th scope="col" class="px-2 py-2 font-medium">TLS 证书</th>
              <th scope="col" class="py-2 pl-2 pr-3 text-right font-medium">HTTP 检查</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border/60">
            <template v-if="showNginx">
              <HostNginxSiteRow v-for="site in nginxSites" :key="`nginx:${site.id}`" :host="host" :site="site" :focus-id="focusId" />
            </template>
            <template v-if="showPanel">
              <OnePanelWebsiteRow
                v-for="site in panelSites"
                :key="`one-panel:${panel.data?.bindingRevision ?? ''}:${site.id}`"
                :host-id="host.id"
                :site="site"
                :binding-revision="panel.data?.bindingRevision"
                @site-changed="refreshPanelSites"
                @binding-changed="reset(ONE_PANEL_BINDING_CHANGED_MESSAGE)"
              />
            </template>
          </tbody>
        </table>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs text-ink-muted" :class="{ 'border-t border-border': hasRows }">
        <div class="flex min-w-0 flex-col gap-1.5" aria-live="polite">
          <p v-if="showNginx && !nginxDegraded && !nginxSites.length">当前主机未检测到 Nginx 站点。</p>
          <template v-if="showPanel">
            <p v-if="bindingStatus === 'unbound'">
              此主机尚未绑定 1Panel。
              <RouterLink
                :to="{ name: 'host-detail', params: { hostId: host.id }, query: { tab: ONE_PANEL_ID } }"
                class="font-medium text-ink underline underline-offset-2"
              >前往 1Panel 配置连接</RouterLink>
            </p>
            <p v-else-if="bindingStatus === 'error'" class="text-status-danger" role="alert">读取 1Panel 连接配置失败。</p>
            <p v-else-if="panel.error" class="text-status-danger" role="alert">{{ panel.error }}</p>
            <p v-else-if="panelBusy && !panel.data" role="status">正在读取 1Panel 站点…</p>
            <p v-else-if="panel.data?.openRestyNotDetected" class="text-status-warn">1Panel v1 未检测到 OpenResty 安装记录，无法确认是否有站点。</p>
            <p v-else-if="panel.data && !panelSites.length">1Panel 未配置任何网站。</p>
            <p v-if="panelSites.length">展开 1Panel 站点查看全部域名绑定；面板启用状态不代表站点可达。</p>
          </template>
        </div>
        <div v-if="hasRows" class="ml-auto flex flex-wrap items-center gap-2 tabular-nums">
          <span v-if="showNginx && nginxSites.length">Nginx {{ nginxSites.length }} 条</span>
          <span v-if="showPanel && panelSites.length">1Panel {{ panelSites.length }} / {{ panel.total }} 条</span>
          <Button v-if="showPanel && panelHasMore" size="xs" :loading="panelBusy" @click="loadMore">加载更多 1Panel 站点</Button>
        </div>
      </div>
    </InkCard>
  </div>
</template>
