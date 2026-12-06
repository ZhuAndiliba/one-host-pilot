<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ArrowUpRight, RefreshCw } from 'lucide-vue-next'
import { formatClockOnly, formatFullLocalTime } from '@/components/host/hostFormat'
import { InkCard } from '@/components/looseleaf'
import { Badge, Button, Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui'
import { ohpApi } from '@/lib/api'
import { ApiError } from '@/lib/http'
import type { ServerNode } from '@/types/domain'
import {
  ONE_PANEL_BINDING_CHANGED_MESSAGE, ONE_PANEL_ID, isOnePanelConfigured, onePanelApi,
  readOnePanelBinding, type OnePanelBinding, type OnePanelDatabaseEngine,
} from './api'
import OnePanelApps from './OnePanelApps.vue'
import OnePanelConnectionSheet from './OnePanelConnectionSheet.vue'
import OnePanelDatabases from './OnePanelDatabases.vue'
import OnePanelFirewall from './OnePanelFirewall.vue'
import OnePanelTasks from './OnePanelTasks.vue'
import { useOnePanelInventory } from './useOnePanelInventory'

const props = defineProps<{ host: ServerNode }>()
const router = useRouter()
const binding = shallowRef<OnePanelBinding | null>(null)
const settingsError = shallowRef('')
const section = shallowRef<'apps' | 'firewall' | 'tasks' | 'databases'>('apps')
const engine = shallowRef<OnePanelDatabaseEngine>('mysql')
const { state: apps, load: loadApps, reset: resetApps } = useOnePanelInventory(
  onePanelApi.apps,
  '读取应用失败，请检查连接配置后重试。',
)
const { state: tasks, load: loadTasks, reset: resetTasks } = useOnePanelInventory(
  onePanelApi.cronjobs,
  '读取计划任务失败，请检查连接配置后重试。',
)
const { state: firewall, load: loadFirewall, reset: resetFirewall } = useOnePanelInventory(
  onePanelApi.firewall,
  '读取 1Panel 防火墙规则失败，请检查面板防火墙是否可用。',
)
const { state: dbInstances, load: loadDatabases, reset: resetDatabases } = useOnePanelInventory(
  (hostId, page, signal) => onePanelApi.databaseInstances(hostId, engine.value, page, signal),
  '读取 1Panel 数据库实例失败。',
)
const inventory = computed(() => ({ apps: apps.value, firewall: firewall.value, tasks: tasks.value, databases: dbInstances.value })[section.value])
let settingsRequest = 0
let lastRevision: string | undefined

const configured = computed(() => binding.value !== null && isOnePanelConfigured(binding.value))
const bindingChanged = shallowRef(false)
const status = computed(() => {
  if (settingsError.value) return { text: '配置读取失败', dot: 'bg-status-danger' }
  if (!binding.value) return { text: '正在读取连接配置…', dot: 'bg-ink-faint' }
  if (bindingChanged.value) return { text: '连接配置已变化', dot: 'bg-status-warn' }
  if (!configured.value) return { text: '未绑定', dot: 'bg-ink-faint' }
  if (inventory.value.loading) return { text: '同步中…', dot: 'bg-ink-faint' }
  if (inventory.value.error) return { text: '同步失败', dot: 'bg-status-danger' }
  if (inventory.value.syncedAt) return { text: '同步', dot: 'bg-status-ok' }
  return { text: '待刷新', dot: 'bg-ink-faint' }
})

function refresh(page = inventory.value.page) {
  if (bindingChanged.value) {
    void loadSettings()
    return
  }
  if (!configured.value) return
  switch (section.value) {
    case 'apps': void loadApps(props.host.id, page); break
    case 'tasks': void loadTasks(props.host.id, page); break
    case 'firewall': void loadFirewall(props.host.id, page); break
    case 'databases': void loadDatabases(props.host.id, page); break
  }
}

function selectSection(value: string | number) {
  if (value === 'sites') {
    void router.push({ name: 'host-detail', params: { hostId: props.host.id }, query: { tab: 'sites', source: ONE_PANEL_ID } })
  } else if (value === 'apps' || value === 'tasks' || value === 'firewall' || value === 'databases') {
    section.value = value
  }
}

function reset(error = '') {
  lastRevision = undefined
  resetApps(error)
  resetTasks(error)
  resetFirewall(error)
  resetDatabases(error)
}

function invalidateBinding() {
  bindingChanged.value = true
  reset(ONE_PANEL_BINDING_CHANGED_MESSAGE)
}

async function loadSettings() {
  const hostId = props.host.id
  const request = ++settingsRequest
  binding.value = null
  bindingChanged.value = false
  settingsError.value = ''
  reset()
  try {
    const dto = await ohpApi.getPluginSettings(ONE_PANEL_ID, hostId)
    if (request !== settingsRequest) return
    binding.value = readOnePanelBinding(dto)
    refresh(1)
  } catch (error) {
    if (request !== settingsRequest) return
    settingsError.value = error instanceof ApiError && error.status === 400
      ? '该主机 ID 不符合插件设置要求：最长 128 字节，不能含空白、斜杠或连续的点。'
      : '读取连接配置失败。'
  }
}

function applyBinding(next: OnePanelBinding) {
  binding.value = next
  bindingChanged.value = false
  // 保存配置不访问面板；避免继续显示来自旧绑定的数据。
  reset()
}

watch(() => props.host.id, loadSettings, { immediate: true })
watch(
  () => [apps.value, firewall.value, tasks.value, dbInstances.value].map((state) => state.data?.bindingRevision),
  (revisions) => {
    const revision = lastRevision ?? revisions.find(Boolean)
    if (!revision) return
    // 只用于让旧清单失效；明细仍使用每行所属清单的版本。
    if (revisions.some((value) => value && value !== revision)) invalidateBinding()
    else lastRevision = revision
  },
)
watch(section, () => {
  if (!inventory.value.data && !inventory.value.loading && !inventory.value.error) refresh(1)
})
watch(engine, () => {
  resetDatabases()
  if (section.value === 'databases') refresh(1)
})
onBeforeUnmount(() => { settingsRequest++ })
</script>

<template>
  <div class="flex min-w-0 flex-col gap-3">
    <InkCard :seed="`one-panel-header-${host.id}`" density="subtle" padding="xs">
      <div class="flex flex-wrap items-center justify-between gap-2 px-1 py-0.5">
        <div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs">
          <h2 class="inline-flex items-center gap-1.5 font-medium text-ink">
            <span class="size-2 rounded-full" :class="status.dot" aria-hidden="true" />
            1Panel 面板桥接
          </h2>
          <span v-if="binding?.panelUrl && !bindingChanged" class="min-w-0 font-mono-num text-[11px] text-ink-2 wrap-anywhere">{{ binding.panelUrl }}</span>
          <Badge v-if="binding?.apiVersion && !bindingChanged" variant="secondary" size="xs" mono>API {{ binding.apiVersion }}</Badge>
          <span class="text-[11px] text-ink-muted" role="status">
            {{ status.text }}
            <time
              v-if="inventory.syncedAt"
              :datetime="inventory.syncedAt"
              :title="formatFullLocalTime(inventory.syncedAt)"
              class="font-mono-num"
            >{{ formatClockOnly(inventory.syncedAt) }}</time>
          </span>
        </div>

        <div v-if="binding || settingsError" class="flex flex-wrap items-center gap-1.5">
          <Button v-if="settingsError" size="xs" @click="loadSettings">重试读取配置</Button>
          <Button v-else-if="configured" size="xs" :loading="inventory.loading" @click="refresh()">
            <RefreshCw v-if="!inventory.loading" data-icon="inline-start" class="size-3" aria-hidden="true" />
            刷新
          </Button>
          <OnePanelConnectionSheet v-if="binding && !bindingChanged" :key="host.id" :host-id="host.id" :binding="binding" @saved="applyBinding" />
        </div>
      </div>
    </InkCard>

    <InkCard v-if="settingsError || (binding && !configured)" :seed="`one-panel-connection-${host.id}`" padding="sm">
      <p v-if="settingsError" class="text-xs text-status-danger" role="alert">{{ settingsError }}</p>
      <p v-else class="text-xs text-ink-muted">此主机尚未绑定 1Panel。打开「连接配置」保存面板地址、API 代际和密钥。</p>
    </InkCard>
    <Tabs v-else-if="configured" :model-value="section" activation-mode="manual" @update:model-value="selectSection">
      <div class="flex flex-wrap items-center gap-2">
        <TabsList variant="pill" aria-label="1Panel 清单">
          <TabsTrigger value="apps">已安装应用</TabsTrigger>
          <TabsTrigger value="sites">站点 <ArrowUpRight class="size-3" aria-hidden="true" /></TabsTrigger>
          <TabsTrigger value="firewall">防火墙</TabsTrigger>
          <TabsTrigger value="tasks">计划任务</TabsTrigger>
          <TabsTrigger value="databases">数据库</TabsTrigger>
        </TabsList>
        <p v-if="host.probeStatus === 'disconnected'" class="text-xs text-status-warn" role="status">主机已断联，暂不可写。</p>
      </div>
      <TabsContent value="apps">
        <OnePanelApps v-if="section === 'apps'" :host-id="host.id" :state="apps" @load-page="refresh" @binding-changed="invalidateBinding" />
      </TabsContent>
      <TabsContent value="firewall">
        <OnePanelFirewall v-if="section === 'firewall'" :host-id="host.id" :api-version="binding?.apiVersion ?? ''" :state="firewall" @load-page="refresh" @binding-changed="invalidateBinding" />
      </TabsContent>
      <TabsContent value="tasks">
        <OnePanelTasks v-if="section === 'tasks'" :host-id="host.id" :state="tasks" @load-page="refresh" @binding-changed="invalidateBinding" />
      </TabsContent>
      <TabsContent value="databases">
        <OnePanelDatabases v-if="section === 'databases'" v-model:engine="engine" :host-id="host.id" :state="dbInstances" @load-page="refresh" @binding-changed="invalidateBinding" />
      </TabsContent>
    </Tabs>
  </div>
</template>
