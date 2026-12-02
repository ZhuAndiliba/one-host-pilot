<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  Activity,
  ArrowUpRight,
  Boxes,
  Check,
  ChevronRight,
  Container,
  Globe,
  Info,
  MessageSquareText,
  NotebookPen,
  Play,
  RotateCcw,
  Server,
  ShieldAlert,
  Square,
  Terminal,
} from 'lucide-vue-next'
import { InkBadge, InkCard, InkDivider, MetricReading } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import { formatTlsDaysLeft } from '@/components/domains/domainFormat'
import {
  formatFullLocalTime,
  type HostDetailTabId,
} from '@/components/host/hostFormat'
import { useClaudeStore } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import type { BusinessService, DeploymentInstance } from '@/types/domain'
import {
  formatIsoTime,
  getEntryCheckMeta,
  getEntrySummaryText,
  getHostShortRegion,
  getInstanceStatusMeta,
  getManagingPluginId,
  getReplicaPoolStats,
  getRollupMeta,
  getRunningRatioText,
  getRuntimeProviderMeta,
} from './serviceFormat'

const props = defineProps<{
  service: BusinessService
  outsideFilter?: boolean
  focusHostId?: string
  showOverviewLink?: boolean
  inHostDetail?: boolean
}>()

const emit = defineEmits<{
  focusLocalObject: [payload: { tab: HostDetailTabId; objectId: string }]
  closeDrawer: []
}>()

const route = useRoute()
const router = useRouter()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()
const claudeStore = useClaudeStore()

const project = computed(() => opsStore.projectById(props.service.projectId))
const linkedEndpoints = computed(() => opsStore.getEndpointsByService(props.service.id))
const claudeEnabled = computed(() => pluginStore.isEnabled('claude'))
const domainsEnabled = computed(() => pluginStore.isEnabled('domains'))

const rollupMeta = computed(() => getRollupMeta(props.service.runtimeRollupStatus))
const entryMeta = computed(() =>
  getEntryCheckMeta(props.service.entryCheck.status, props.service.entryCheck),
)

const hasSplitStatusHighlight = computed(
  () => props.service.runtimeRollupStatus === 'degraded' && props.service.entryCheck.status === 'ok',
)

const showProjectInBreadcrumb = computed(() => {
  const pName = project.value?.name?.trim()
  if (!pName) return false
  if (pName === props.service.name.trim()) return false
  if (pName === '独立容器服务') return false
  return true
})

const showOwner = computed(() => {
  const owner = project.value?.owner?.trim()
  if (!owner) return false
  return owner !== 'auto-discovered' && owner !== 'bt-panel'
})

const hasEntryUrl = computed(() => Boolean(props.service.entryCheck.url?.trim()))
const hasPublicEntry = computed(() => hasEntryUrl.value || linkedEndpoints.value.length > 0)

const isEntryUnprobed = computed(() => {
  const c = props.service.entryCheck
  if (!hasEntryUrl.value) return false
  if (c.httpCode !== null) return false
  if (c.status !== 'unknown') return false
  return !(c.note && /超时|timeout/i.test(c.note))
})

const uniqueHostCount = computed(() => {
  const ids = new Set(props.service.instances.map((i) => i.hostId))
  return ids.size
})

const orderedInstances = computed<DeploymentInstance[]>(() => {
  const list = [...props.service.instances]
  if (!props.focusHostId) return list
  const target = props.focusHostId
  return list.sort((a, b) => {
    const aMatch = a.hostId === target ? 0 : 1
    const bMatch = b.hostId === target ? 0 : 1
    return aMatch - bMatch
  })
})

// 运维备注本地草稿与折叠态（空备注默认折叠为紧凑按钮）
const draftNote = ref(props.service.opsNote ?? '')
const noteExpanded = ref(Boolean(props.service.opsNote?.trim()))
const justSaved = ref(false)
let savedTimer: ReturnType<typeof setTimeout> | null = null

watch(
  () => [props.service.id, props.service.opsNote] as const,
  ([, nextNote]) => {
    draftNote.value = nextNote ?? ''
    noteExpanded.value = Boolean(nextNote?.trim())
    justSaved.value = false
  },
  { immediate: true },
)

const isNoteDirty = computed(() => draftNote.value.trim() !== (props.service.opsNote ?? '').trim())

function handleSaveNote() {
  opsStore.updateServiceNote(props.service.id, draftNote.value)
  justSaved.value = true
  if (savedTimer) clearTimeout(savedTimer)
  savedTimer = setTimeout(() => {
    justSaved.value = false
  }, 2200)
}

function handleResetNote() {
  draftNote.value = props.service.opsNote ?? ''
  if (!draftNote.value.trim()) {
    noteExpanded.value = false
  }
}

function openClaudeForService() {
  claudeStore.openWithScope({
    type: 'service',
    targetId: props.service.id,
    label: props.service.name,
    sublabel: project.value ? `${project.value.name} · ${project.value.code}` : props.service.projectId,
    routePath: route.fullPath,
  })
}

function isInstancePluginDisabled(inst: DeploymentInstance): boolean {
  return !pluginStore.isEnabled(getManagingPluginId(inst))
}

function goToInstanceHost(inst: DeploymentInstance) {
  const provider = getRuntimeProviderMeta(inst)
  if (props.inHostDetail && props.focusHostId && inst.hostId === props.focusHostId) {
    emit('focusLocalObject', {
      tab: provider.hostTab,
      objectId: inst.targetObjectId,
    })
    return
  }
  emit('closeDrawer')
  router.push({
    path: `/hosts/${inst.hostId}`,
    query: {
      tab: provider.hostTab,
      focus: inst.targetObjectId,
    },
  })
}

function goToServicesOverview() {
  emit('closeDrawer')
  router.push({
    path: '/services',
    query: { service: props.service.id },
  })
}

function triggerInstanceAction(
  inst: DeploymentInstance,
  verb: 'start' | 'stop' | 'restart',
) {
  if (isInstancePluginDisabled(inst)) return
  opsStore.requestInstanceAction(inst.hostId, inst, verb)
}

function goToEndpoint(endpointId: string) {
  router.push({
    path: '/domains',
    query: { endpoint: endpointId },
  })
}

function getHostProbeLabel(hostId: string): { text: string; variant: 'ok' | 'stale' | 'muted' } | null {
  const host = opsStore.serverById(hostId)
  if (!host) return null
  if (host.probeStatus === 'stale') return { text: '探针旧样本', variant: 'stale' }
  if (host.probeStatus === 'disconnected') return { text: '探针断联', variant: 'muted' }
  return null
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <!-- 若通过 URL 选中但不在筛选结果内，给出一行克制提示 -->
    <div
      v-if="outsideFilter"
      class="flex items-center gap-1.5 rounded-[5px] border border-dashed border-[var(--ll-border-strong)] bg-paper-2/70 px-2.5 py-1.5 text-[11px] text-ink-muted"
    >
      <ShieldAlert class="h-3.5 w-3.5 shrink-0 text-status-warn" />
      <span>当前详情对象不在筛选结果中（已保留筛选条件未重置）。</span>
    </div>

    <!-- 关系路径面包屑 + 标题 + Claude 入口 -->
    <div class="flex flex-col gap-2">
      <div class="flex flex-wrap items-center gap-1 text-[11px] text-ink-muted">
        <template v-if="showProjectInBreadcrumb">
          <span class="font-medium text-ink-2">{{ project?.name }}</span>
          <ChevronRight class="h-3 w-3 shrink-0 text-ink-faint" />
        </template>
        <span class="truncate font-medium text-ink">{{ service.name }}</span>
        <ChevronRight class="h-3 w-3 shrink-0 text-ink-faint" />
        <span class="font-mono-num text-ink-2">
          {{ service.instances.length }} 实例
          <template v-if="uniqueHostCount > 1"> · 跨 {{ uniqueHostCount }} 机</template>
        </span>
      </div>

      <div class="flex items-start justify-between gap-2">
        <div class="min-w-0">
          <div class="flex flex-wrap items-center gap-1.5">
            <h2 class="font-hand text-[16.5px] font-semibold leading-snug text-ink">
              {{ service.name }}
            </h2>
            <InkBadge :status="rollupMeta.badgeStatus" :label="rollupMeta.label" size="xs" />
          </div>
          <p v-if="service.summary" class="mt-1 text-xs leading-relaxed text-ink-2">
            {{ service.summary }}
          </p>
          <p v-if="showOwner" class="mt-0.5 text-[11px] text-ink-muted">
            负责人：{{ project?.owner }}
          </p>
        </div>

        <div class="flex shrink-0 items-center gap-1.5">
          <Button
            v-if="showOverviewLink"
            variant="outline"
            size="xs"
            class="shrink-0"
            @click="goToServicesOverview"
          >
            <span>查看服务总览</span>
            <ArrowUpRight class="h-3 w-3" />
          </Button>
          <Button
            v-if="claudeEnabled"
            variant="outline"
            size="xs"
            class="shrink-0"
            @click="openClaudeForService"
          >
            <MessageSquareText class="h-3.5 w-3.5 text-marker" />
            <span>Claude 排查</span>
          </Button>
        </div>
      </div>
    </div>

    <!-- 实例状态摘要（仅当有外部入口时显示双栏，内部服务单行清爽呈现） -->
    <div v-if="hasPublicEntry" class="grid grid-cols-2 gap-2">
      <div class="rounded-[5px] border border-ink-border bg-paper-2/60 px-2.5 py-2">
        <div class="flex items-center justify-between gap-1">
          <span class="text-[11px] text-ink-muted">实例运行状态</span>
          <InkBadge :status="rollupMeta.badgeStatus" :label="rollupMeta.label" size="xs" />
        </div>
        <div class="mt-1.5 flex items-baseline justify-between gap-1">
          <span class="font-mono-num text-[13px] font-semibold text-ink">
            {{ getRunningRatioText(service) }}
          </span>
          <span class="text-[11px] text-ink-muted">
            共 {{ service.instances.length }} 实例
          </span>
        </div>
      </div>

      <div class="rounded-[5px] border border-ink-border bg-paper-2/60 px-2.5 py-2">
        <div class="flex items-center justify-between gap-1">
          <span class="text-[11px] text-ink-muted">对外入口</span>
          <InkBadge :status="entryMeta.badgeStatus" :label="entryMeta.label" size="xs" />
        </div>
        <div class="mt-1.5 flex items-baseline justify-between gap-1">
          <span class="font-mono-num truncate text-[12.5px] font-medium text-ink">
            {{ getEntrySummaryText(service.entryCheck) }}
          </span>
        </div>
      </div>
    </div>

    <!-- 关键原则说明：单实例异常但入口仍可用 -->
    <div
      v-if="hasSplitStatusHighlight"
      class="rounded-[5px] border border-[var(--ll-ok-border)] bg-status-ok-bg/70 px-2.5 py-1.5 text-[11px] leading-relaxed text-ink-2"
    >
      <span class="font-medium text-status-ok">冗余兜底生效：</span>
      虽然存在实例退出或失联，但健康实例仍在承接流量，外部入口检查保持可用——单个实例异常不等同于整项服务中断。
    </div>

    <!-- 模块 A：入口检查（无公网入口时仅一行克制提示，不制造假超时大卡片） -->
    <div
      v-if="!hasPublicEntry"
      class="flex items-center gap-1.5 rounded-md border border-border bg-muted/30 px-2.5 py-1.5 text-[11.5px] text-ink-muted"
    >
      <Info class="h-3.5 w-3.5 shrink-0 text-ink-faint" />
      <span>内部服务 · 未绑定公网域名入口</span>
    </div>

    <template v-else>
      <InkDivider :seed="`svc-div-entry-${service.id}`" label="对外入口与域名关联" />

      <InkCard
        :seed="`svc-entry-card-${service.id}`"
        :status="
          service.entryCheck.status === 'fail'
            ? 'danger'
            : service.entryCheck.status === 'warn'
              ? 'warn'
              : service.entryCheck.status === 'ok'
                ? 'ok'
                : 'none'
        "
        padding="sm"
      >
        <div class="flex flex-col gap-2">
          <template v-if="hasEntryUrl">
            <div class="flex items-center justify-between gap-2">
              <div class="flex min-w-0 items-center gap-1.5">
                <Activity class="h-3.5 w-3.5 shrink-0 text-ink-muted" />
                <span class="font-mono-num truncate text-xs font-medium text-ink" :title="service.entryCheck.url">
                  {{ service.entryCheck.url }}
                </span>
              </div>
              <InkBadge :status="entryMeta.badgeStatus" :label="entryMeta.label" size="xs" />
            </div>

            <div
              v-if="isEntryUnprobed"
              class="rounded-[4px] bg-paper-2/55 px-2.5 py-1.5 text-[11px] text-ink-muted"
            >
              尚未主动 HTTP 探测（入口地址由真实主机反代配置自动发现）。
            </div>

            <div
              v-else
              class="grid grid-cols-[minmax(0,1fr)_minmax(0,0.85fr)_minmax(0,1.3fr)] gap-2 rounded-[4px] bg-paper-2/60 px-2.5 py-2"
            >
              <div class="flex min-w-0 flex-col gap-1">
                <span class="text-[11px] leading-none text-ink-muted">状态码</span>
                <MetricReading
                  layout="inline"
                  :value="service.entryCheck.httpCode !== null ? `HTTP ${service.entryCheck.httpCode}` : null"
                  :missing-text="service.entryCheck.url.startsWith('tcp://') ? 'TCP' : '超时/缺测'"
                  :tone="
                    service.entryCheck.status === 'fail'
                      ? 'danger'
                      : service.entryCheck.status === 'warn'
                        ? 'warn'
                        : service.entryCheck.status === 'ok'
                          ? 'ok'
                          : 'muted'
                  "
                />
              </div>
              <div class="flex min-w-0 flex-col gap-1">
                <span class="text-[11px] leading-none text-ink-muted">探测延迟</span>
                <MetricReading
                  layout="inline"
                  :value="service.entryCheck.latencyMs"
                  unit="ms"
                  missing-text="缺测"
                  :tone="service.entryCheck.latencyMs !== null && service.entryCheck.latencyMs > 150 ? 'warn' : 'normal'"
                />
              </div>
              <div class="flex min-w-0 flex-col gap-1">
                <span class="text-[11px] leading-none text-ink-muted">检查时间</span>
                <span
                  class="font-mono-num truncate text-xs text-ink-muted"
                  :title="formatFullLocalTime(service.entryCheck.checkedAt)"
                >
                  {{ formatIsoTime(service.entryCheck.checkedAt) }}
                </span>
              </div>
            </div>

            <p v-if="service.entryCheck.note" class="text-xs leading-relaxed text-ink-2">
              {{ service.entryCheck.note }}
            </p>
          </template>

          <!-- 关联域名入口直达 -->
          <div
            v-if="linkedEndpoints.length > 0"
            :class="hasEntryUrl ? 'border-t border-ink-border-subtle pt-2' : ''"
          >
            <div class="mb-1.5 flex items-center justify-between">
              <span class="text-[11px] font-medium text-ink-muted">关联域名入口</span>
              <span v-if="!domainsEnabled" class="text-[10px] text-ink-faint">
                域名插件已停用
              </span>
            </div>

            <div class="flex flex-col gap-1.5">
              <div
                v-for="ep in linkedEndpoints"
                :key="ep.id"
                class="flex items-center justify-between gap-2 rounded-[4px] border border-ink-border-subtle bg-paper/70 px-2 py-1.5"
              >
                <div class="flex min-w-0 items-center gap-1.5">
                  <Globe class="h-3.5 w-3.5 shrink-0 text-marker" />
                  <div class="min-w-0">
                    <div class="font-mono-num truncate text-xs font-medium text-ink">{{ ep.fqdn }}</div>
                    <div class="font-mono-num text-[10px] text-ink-muted">
                      {{ ep.recordType }} · DNS {{ ep.dnsMatch ? '匹配' : '偏差' }} · TLS
                      {{ formatTlsDaysLeft(ep.tlsDaysLeft) }}
                    </div>
                  </div>
                </div>
                <Button variant="outline" size="xs" class="shrink-0" @click="goToEndpoint(ep.id)">
                  <span>域名入口</span>
                  <ArrowUpRight class="h-3 w-3" />
                </Button>
              </div>
            </div>
          </div>
        </div>
      </InkCard>
    </template>

    <InkDivider :seed="`svc-div-inst-${service.id}`" :label="`部署实例（${orderedInstances.length}）`" />

    <!-- 模块 B：部署实例列表（当前点击主机置顶） -->
    <div class="flex flex-col gap-2">
      <InkCard
        v-for="inst in orderedInstances"
        :key="inst.id"
        :seed="`svc-inst-${inst.id}`"
        :status="
          inst.status === 'running'
            ? 'ok'
            : inst.status === 'restarting'
              ? 'warn'
              : inst.status === 'unknown'
                ? 'stale'
                : 'danger'
        "
        :selected="Boolean(focusHostId && uniqueHostCount > 1 && inst.hostId === focusHostId)"
        :stale="inst.status === 'unknown'"
        padding="sm"
      >
        <div class="flex flex-col gap-2">
          <div class="flex items-start justify-between gap-2">
            <div class="min-w-0">
              <div class="flex flex-wrap items-center gap-1.5">
                <span class="font-hand inline-flex items-center gap-1 text-[13px] font-semibold text-ink">
                  <Server class="h-3.5 w-3.5 text-ink-muted" />
                  {{ opsStore.serverById(inst.hostId)?.name ?? inst.hostId }}
                </span>
                <Badge
                  v-if="focusHostId && uniqueHostCount > 1 && inst.hostId === focusHostId"
                  variant="default"
                  size="xs"
                >
                  当前主机
                </Badge>
                <Badge variant="outline" size="xs" mono>{{ inst.hostId }}</Badge>
                <Badge variant="secondary" size="xs">
                  {{ getHostShortRegion(opsStore.serverById(inst.hostId)) }}
                </Badge>
                <Badge
                  v-if="getHostProbeLabel(inst.hostId)"
                  :variant="getHostProbeLabel(inst.hostId)!.variant"
                  size="xs"
                >
                  {{ getHostProbeLabel(inst.hostId)!.text }}
                </Badge>
              </div>

              <div class="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-ink-2">
                <Badge
                  :variant="getRuntimeProviderMeta(inst).badgeVariant"
                  size="xs"
                >
                  <Container v-if="inst.runtimeType === 'docker'" class="h-3 w-3" />
                  <Boxes v-else-if="inst.runtimeType === 'bt-project'" class="h-3 w-3" />
                  <Globe v-else-if="inst.runtimeType === 'bt-site'" class="h-3 w-3" />
                  <Terminal v-else class="h-3 w-3" />
                  <span>{{ getRuntimeProviderMeta(inst).label }}</span>
                </Badge>
                <span class="font-mono-num truncate font-medium text-ink" :title="inst.targetObjectId">
                  {{ inst.targetObjectId }}
                </span>
                <Badge
                  v-if="getReplicaPoolStats(inst)"
                  variant="secondary"
                  size="xs"
                  mono
                >
                  {{ getReplicaPoolStats(inst)!.poolRunning }}/{{ getReplicaPoolStats(inst)!.poolSize }} 副本
                </Badge>
              </div>
            </div>

            <InkBadge
              :status="getInstanceStatusMeta(inst.status).badgeStatus"
              :label="getInstanceStatusMeta(inst.status).label"
              size="xs"
            />
          </div>

          <div class="grid grid-cols-3 gap-2 rounded-[4px] bg-paper-2/50 px-2 py-1 text-[11px]">
            <div class="truncate" :title="inst.version">
              <span class="text-ink-muted">版本：</span>
              <span class="font-mono-num text-ink">{{ inst.version || '—' }}</span>
            </div>
            <div>
              <span class="text-ink-muted">端口：</span>
              <span class="font-mono-num text-ink">{{ inst.port > 0 ? `:${inst.port}` : '—' }}</span>
            </div>
            <div class="truncate" :title="inst.processName">
              <span class="text-ink-muted">进程：</span>
              <span class="font-mono-num text-ink">{{ inst.processName || '—' }}</span>
            </div>
          </div>

          <p v-if="inst.note" class="text-[11px] leading-relaxed text-ink-2">
            {{ inst.note }}
          </p>

          <!-- 优雅降级提示：所属运行时插件停用时保留资产展示但禁用控制操作 -->
          <div
            v-if="isInstancePluginDisabled(inst)"
            class="flex items-center justify-between gap-2 rounded-[4px] border border-dashed border-border bg-muted/40 px-2 py-1 text-[10.5px] text-ink-muted"
          >
            <span>插件已停用 · 真实进程未受影响</span>
            <Badge variant="outline" size="xs" mono>{{ getManagingPluginId(inst) }}</Badge>
          </div>

          <div class="flex flex-wrap items-center justify-between gap-1.5 border-t border-ink-border-subtle pt-1.5">
            <div class="flex flex-wrap items-center gap-1">
              <Button
                variant="outline"
                size="xs"
                class="h-6 px-2 text-[11px]"
                :disabled="isInstancePluginDisabled(inst)"
                :title="
                  isInstancePluginDisabled(inst)
                    ? '插件已停用 · 真实进程未受影响'
                    : `重启 ${inst.processName || inst.targetObjectId}`
                "
                @click="triggerInstanceAction(inst, 'restart')"
              >
                <RotateCcw class="h-3 w-3" />
                重启
              </Button>
              <Button
                v-if="inst.status === 'running'"
                variant="ghost"
                size="xs"
                class="h-6 px-2 text-[11px] text-status-danger hover:bg-status-danger-bg hover:text-status-danger"
                :disabled="isInstancePluginDisabled(inst)"
                :title="
                  isInstancePluginDisabled(inst)
                    ? '插件已停用 · 真实进程未受影响'
                    : `停止 ${inst.processName || inst.targetObjectId}`
                "
                @click="triggerInstanceAction(inst, 'stop')"
              >
                <Square class="h-3 w-3" />
                停止
              </Button>
              <Button
                v-else
                variant="outline"
                size="xs"
                class="h-6 px-2 text-[11px]"
                :disabled="isInstancePluginDisabled(inst)"
                :title="
                  isInstancePluginDisabled(inst)
                    ? '插件已停用 · 真实进程未受影响'
                    : `启动 ${inst.processName || inst.targetObjectId}`
                "
                @click="triggerInstanceAction(inst, 'start')"
              >
                <Play class="h-3 w-3" />
                启动
              </Button>
            </div>

            <div class="flex items-center gap-2">
              <span
                class="font-mono-num hidden text-[10px] text-ink-faint sm:inline"
                :title="formatFullLocalTime(inst.updatedAt)"
              >
                {{ formatIsoTime(inst.updatedAt) }}
              </span>
              <Button variant="outline" size="xs" class="h-6 px-2 text-[11px]" @click="goToInstanceHost(inst)">
                <span>前往{{ getRuntimeProviderMeta(inst).label }}</span>
                <ArrowUpRight class="h-3 w-3" />
              </Button>
            </div>
          </div>
        </div>
      </InkCard>
    </div>

    <!-- 模块 C：运维备注（空备注时折叠为克制按钮，有内容或展开时编辑） -->
    <div v-if="!noteExpanded" class="pt-1">
      <Button
        variant="ghost"
        size="xs"
        class="h-7 px-2 text-xs text-ink-muted hover:text-ink"
        @click="noteExpanded = true"
      >
        <NotebookPen class="h-3.5 w-3.5" />
        <span>添加服务交接与排障备注</span>
      </Button>
    </div>

    <template v-else>
      <InkDivider :seed="`svc-div-note-${service.id}`" label="运维备注" />

      <InkCard :seed="`svc-note-${service.id}`" padding="sm">
        <div class="flex flex-col gap-2">
          <div class="flex items-center justify-between gap-2">
            <div class="flex items-center gap-1.5 text-xs font-medium text-ink-2">
              <NotebookPen class="h-3.5 w-3.5 text-marker" />
              <span class="font-hand text-[13px] font-semibold text-ink">服务交接与排障备注</span>
            </div>
            <span v-if="justSaved" class="inline-flex items-center gap-1 text-[11px] text-status-ok">
              <Check class="h-3 w-3" />
              已保存
            </span>
          </div>

          <textarea
            v-model="draftNote"
            rows="2"
            placeholder="记录扩容计划、临时兜底策略或已知告警背景…"
            class="ll-ink-shadow-sm w-full resize-y rounded-[5px] border-[1.5px] border-[var(--ll-border)] bg-paper/75 px-2.5 py-1.5 text-xs leading-relaxed text-ink placeholder:text-ink-faint focus:border-[var(--ll-marker)] focus:outline-none"
          />

          <div class="flex items-center justify-between gap-2">
            <span class="text-[11px] text-ink-faint">
              {{ isNoteDirty ? '存在未保存修改' : '与当前记录一致' }}
            </span>
            <div class="flex items-center gap-1.5">
              <Button
                variant="ghost"
                size="xs"
                @click="handleResetNote"
              >
                {{ isNoteDirty ? '还原' : '收起' }}
              </Button>
              <Button
                variant="default"
                size="xs"
                :disabled="!isNoteDirty"
                @click="handleSaveNote"
              >
                保存备注
              </Button>
            </div>
          </div>
        </div>
      </InkCard>
    </template>
  </div>
</template>
