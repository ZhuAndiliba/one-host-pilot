<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, watch } from 'vue'
import { FileClock, RefreshCw } from 'lucide-vue-next'
import { formatFullLocalTime } from '@/components/host/hostFormat'
import { Badge, Button, Sheet, Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui'
import {
  ONE_PANEL_LOG_MAX_PAGES,
  ONE_PANEL_LOG_PAGE_SIZE,
  isOnePanelBindingChanged,
  onePanelApi,
  onePanelErrorMessage,
  onePanelResultStatus,
  type OnePanelDatabase,
  type OnePanelLogKind,
  type OnePanelWebsite,
  type OnePanelWebsiteLog,
} from './api'
import OnePanelPagedList from './OnePanelPagedList.vue'
import { useOnePanelInventory } from './useOnePanelInventory'

type EvidenceTarget =
  | { kind: 'website'; site: OnePanelWebsite }
  | { kind: 'cronjob'; id: number; name: string }
  | { kind: 'database'; db: OnePanelDatabase }

const props = defineProps<{ hostId: string; target: EvidenceTarget; bindingRevision: string | undefined }>()
const emit = defineEmits<{ 'binding-changed': [] }>()
const bindingChanged = () => emit('binding-changed')
const sections = computed(() => {
  const backups = { id: 'backups', label: '备份记录' }
  switch (props.target.kind) {
    case 'website': return [{ id: 'access', label: '访问日志' }, { id: 'error', label: '错误日志' }, backups]
    case 'cronjob': return [{ id: 'runs', label: '执行结果' }, backups]
    case 'database': return [backups]
  }
})
const title = computed(() => {
  const target = props.target
  switch (target.kind) {
    case 'website': return `${target.site.primaryDomain || target.site.alias || '站点'} · 日志与备份`
    case 'cronjob': return `${target.name || '计划任务'} · 执行与备份记录`
    case 'database': return `${target.db.instance} / ${target.db.name} · 备份记录`
  }
})
const seed = computed(() => {
  const target = props.target
  return `${props.hostId}-${target.kind}-${target.kind === 'website' ? target.site.id : target.kind === 'database' ? `${target.db.engine}-${target.db.instance}-${target.db.id}` : target.id}`
})
const open = shallowRef(false)
const section = shallowRef<string | number>(sections.value[0]!.id)
const log = shallowRef<OnePanelWebsiteLog | null>(null)
const logPage = shallowRef(1)
const logError = shallowRef('')
const loadingLog = shallowRef(false)
let controller: AbortController | null = null

const { state: runs, load: loadRuns, reset: resetRuns } = useOnePanelInventory(
  (hostId, page, signal) => {
    if (props.target.kind !== 'cronjob') throw new Error('Invalid cronjob target')
    return onePanelApi.cronjobRuns(hostId, props.target.id, page, signal, props.bindingRevision)
  },
  '无法读取计划任务的执行结果。',
  bindingChanged,
)
const { state: backups, load: loadBackups, reset: resetBackups } = useOnePanelInventory(
  (hostId, page, signal) => {
    const { target, bindingRevision } = props
    switch (target.kind) {
      case 'website': return onePanelApi.websiteBackups(hostId, target.site, page, signal, bindingRevision)
      case 'cronjob': return onePanelApi.cronjobBackups(hostId, target.id, page, signal, bindingRevision)
      case 'database': return onePanelApi.databaseBackups(hostId, target.db, page, signal, bindingRevision)
    }
  },
  '无法读取备份记录。',
  bindingChanged,
)
const isLog = computed(() => section.value === 'access' || section.value === 'error')
const loading = computed(() => isLog.value ? loadingLog.value : section.value === 'runs' ? runs.value.loading : backups.value.loading)

function resetLog() {
  controller?.abort()
  controller = null
  log.value = null
  logPage.value = 1
  logError.value = ''
  loadingLog.value = false
}

async function readLog(kind: OnePanelLogKind, page: number) {
  if (props.target.kind !== 'website' || page < 1 || page > ONE_PANEL_LOG_MAX_PAGES) return
  controller?.abort()
  const pending = new AbortController()
  controller = pending
  logPage.value = page
  log.value = null
  logError.value = ''
  loadingLog.value = true
  try {
    const result = await onePanelApi.websiteLog(props.hostId, props.target.site.id, kind, page, pending.signal, props.bindingRevision)
    if (pending.signal.aborted) return
    if (typeof result?.enabled !== 'boolean' || typeof result.content !== 'string') throw new Error('Invalid website log')
    log.value = result
  } catch (error) {
    if (pending.signal.aborted) return
    logError.value = onePanelErrorMessage(error, '无法读取此站点的日志。')
    if (isOnePanelBindingChanged(error)) bindingChanged()
  } finally {
    if (controller === pending) {
      controller = null
      loadingLog.value = false
    }
  }
}

function read(page?: number) {
  if (!props.bindingRevision || !open.value || loading.value) return
  if (section.value === 'runs') {
    void loadRuns(props.hostId, page ?? runs.value.page)
  } else if (section.value === 'backups') {
    void loadBackups(props.hostId, page ?? backups.value.page)
  } else if (section.value === 'access' || section.value === 'error') {
    void readLog(section.value, page ?? logPage.value)
  }
}

watch([seed, () => props.bindingRevision], () => { open.value = false })
watch([open, section], ([visible]) => {
  resetLog()
  resetRuns()
  resetBackups()
  if (visible) read(1)
  else section.value = sections.value[0]!.id
})
onBeforeUnmount(resetLog)
</script>

<template>
  <Sheet
    v-model:open="open"
    size="xl"
    :title="title"
    description="只读查询 1Panel 已有记录，不会执行任务、修改日志或恢复备份。"
  >
    <template #trigger>
      <Button size="xs" :disabled="!bindingRevision">
        <FileClock class="size-3.5" aria-hidden="true" />
        {{ target.kind === 'website' ? '日志与备份' : target.kind === 'database' ? '查看备份' : '查看记录' }}
      </Button>
    </template>

    <Tabs v-model="section" activation-mode="manual">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <TabsList variant="pill" aria-label="1Panel 记录类别">
          <TabsTrigger v-for="item in sections" :key="item.id" :value="item.id">{{ item.label }}</TabsTrigger>
        </TabsList>
        <Button size="xs" :loading="loading" @click="read()"><RefreshCw v-if="!loading" class="size-3" aria-hidden="true" />刷新</Button>
      </div>

      <TabsContent v-for="item in sections" :key="item.id" :value="item.id">
        <div v-if="section === item.id && isLog" class="flex flex-col gap-2 text-xs">
          <p class="text-ink-muted">从当前日志文件开头分页，每页最多 {{ ONE_PANEL_LOG_PAGE_SIZE }} 行、最多 {{ ONE_PANEL_LOG_MAX_PAGES }} 页。日志可能含访问参数，请勿直接分享。</p>
          <p v-if="loadingLog" class="text-ink-muted" role="status">正在读取日志…</p>
          <p v-else-if="logError" class="text-status-danger" role="alert">{{ logError }}</p>
          <p v-else-if="log && !log.enabled" class="text-ink-muted" role="status">该站点未启用此类日志。</p>
          <template v-else-if="log">
            <pre v-if="log.content" class="max-h-[52vh] overflow-auto rounded-md border border-border bg-surface p-3 font-mono-num leading-relaxed whitespace-pre-wrap wrap-anywhere">{{ log.content }}</pre>
            <p v-else class="text-ink-muted" role="status">这一页没有日志。</p>
            <p v-if="log.truncated" class="text-status-warn" role="status">本页内容超过显示上限，已截断。</p>
            <p v-if="logPage === ONE_PANEL_LOG_MAX_PAGES && !log.end" class="text-ink-muted">已达到预览上限，更多内容可在 1Panel 查看。</p>
          </template>
          <nav v-if="log?.enabled || logPage > 1" aria-label="站点日志分页" class="flex flex-wrap items-center gap-2 text-ink-muted">
            <Button size="xs" :disabled="loadingLog || logPage <= 1" @click="read(logPage - 1)">上一页</Button>
            <span class="tabular-nums" role="status">第 {{ logPage }} 页</span>
            <Button size="xs" :disabled="loadingLog || !log || log.end || logPage >= ONE_PANEL_LOG_MAX_PAGES" @click="read(logPage + 1)">下一页</Button>
          </nav>
        </div>

        <OnePanelPagedList
          v-else-if="section === 'runs' && item.id === 'runs'"
          :seed="`one-panel-runs-${seed}`"
          :state="runs"
          label="执行结果"
          empty-text="最近 30 天没有执行记录。"
          note="最近 30 天；时间按 1Panel 原样显示，不包含脚本或任务输出。"
          @load-page="read"
        >
          <table class="w-full border-collapse text-left text-xs">
            <caption class="sr-only">最近 30 天的任务执行结果</caption>
            <thead class="border-b border-border bg-muted/40 text-ink-muted">
              <tr><th scope="col" class="px-3 py-2 font-medium">开始时间</th><th scope="col" class="px-3 py-2 font-medium">结果</th></tr>
            </thead>
            <tbody class="divide-y divide-border">
              <tr v-for="run in runs.data?.items" :key="run.id">
                <td class="px-3 py-2 font-mono-num text-ink">{{ run.startTime || '—' }}</td>
                <td class="px-3 py-2"><Badge size="xs" :variant="onePanelResultStatus(run.status).variant">{{ onePanelResultStatus(run.status).label }}</Badge></td>
              </tr>
            </tbody>
          </table>
        </OnePanelPagedList>

        <OnePanelPagedList
          v-else-if="section === 'backups' && item.id === 'backups'"
          :seed="`one-panel-backups-${seed}`"
          :state="backups"
          label="备份记录"
          empty-text="1Panel 未返回此对象的备份记录。"
          note="有备份记录不代表文件仍存在或能恢复。"
          @load-page="read"
        >
          <table class="w-full min-w-[390px] border-collapse text-left text-xs">
            <caption class="sr-only">1Panel 备份记录</caption>
            <thead class="border-b border-border bg-muted/40 text-ink-muted">
              <tr>
                <th scope="col" class="px-3 py-2 font-medium">备份文件</th>
                <th scope="col" class="px-3 py-2 font-medium">时间</th>
                <th scope="col" class="px-3 py-2 font-medium">来源</th>
                <th scope="col" class="px-3 py-2 font-medium">结果</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border">
              <tr v-for="record in backups.data?.items" :key="record.id">
                <th scope="row" class="px-3 py-2 font-mono-num font-medium text-ink wrap-anywhere">{{ record.fileName || '—' }}</th>
                <td class="px-3 py-2 font-mono-num text-ink-muted whitespace-nowrap">{{ formatFullLocalTime(record.createdAt) }}</td>
                <td class="px-3 py-2 text-ink-muted">{{ record.source.toUpperCase() === 'LOCAL' ? '本地' : record.source || '—' }}</td>
                <td class="px-3 py-2 whitespace-nowrap"><Badge size="xs" :variant="onePanelResultStatus(record.status).variant">{{ onePanelResultStatus(record.status).label }}</Badge></td>
              </tr>
            </tbody>
          </table>
        </OnePanelPagedList>
      </TabsContent>
    </Tabs>
  </Sheet>
</template>
