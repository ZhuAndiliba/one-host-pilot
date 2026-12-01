<script setup lang="ts">
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import {
  ArrowRight,
  ArrowUpRight,
  Box,
  Cog,
  ExternalLink,
  FolderKanban,
  Info,
  Layers,
  Terminal,
} from 'lucide-vue-next'
import type {
  BusinessService,
  DeploymentInstance,
  Project,
  ServerNode,
  UnmappedHostProcess,
} from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { InkBadge, InkCard, InkDivider, MetricReading } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import { focusFrameClass, formatTimeShort, type HostDetailTabId } from './hostFormat'

const props = defineProps<{
  host: ServerNode
  focusId: string | null
}>()

const emit = defineEmits<{
  focusObject: [payload: { tab: HostDetailTabId; objectId: string }]
}>()

const router = useRouter()
const opsStore = useOpsStore()

interface HostServiceGroup {
  project: Project | undefined
  projectId: string
  services: Array<{
    service: BusinessService
    localInstances: DeploymentInstance[]
    remoteHostIds: string[]
  }>
}

const hostServices = computed(() => opsStore.getHostServices(props.host.id))

const groupedByProject = computed<HostServiceGroup[]>(() => {
  const map = new Map<string, HostServiceGroup>()

  // 确保 hostedProjectIds 中即使暂时无实例的项目也保留分组轮廓
  for (const pid of props.host.hostedProjectIds) {
    map.set(pid, {
      project: opsStore.projectById(pid),
      projectId: pid,
      services: [],
    })
  }

  for (const svc of hostServices.value) {
    const localInstances = svc.instances.filter((i) => i.hostId === props.host.id)
    const remoteHostIds = Array.from(
      new Set(svc.instances.filter((i) => i.hostId !== props.host.id).map((i) => i.hostId)),
    )
    let group = map.get(svc.projectId)
    if (!group) {
      group = {
        project: opsStore.projectById(svc.projectId),
        projectId: svc.projectId,
        services: [],
      }
      map.set(svc.projectId, group)
    }
    group.services.push({
      service: svc,
      localInstances,
      remoteHostIds,
    })
  }

  return Array.from(map.values()).filter((g) => g.services.length > 0 || g.project)
})

const unmappedProcesses = computed<UnmappedHostProcess[]>(() =>
  opsStore.getHostUnmappedProcesses(props.host.id),
)

function instanceBadgeStatus(status: DeploymentInstance['status']) {
  if (status === 'running') return 'ok'
  if (status === 'restarting') return 'warn'
  if (status === 'failed' || status === 'exited') return 'danger'
  return 'unknown'
}

function instanceStatusLabel(status: DeploymentInstance['status']): string {
  switch (status) {
    case 'running':
      return '运行中'
    case 'exited':
      return '已退出'
    case 'restarting':
      return '重启中'
    case 'failed':
      return '失败'
    default:
      return '状态未知'
  }
}

function entryBadgeStatus(status: BusinessService['entryCheck']['status']) {
  if (status === 'ok') return 'ok'
  if (status === 'warn') return 'warn'
  if (status === 'fail') return 'danger'
  return 'unknown'
}

function entryStatusLabel(status: BusinessService['entryCheck']['status']): string {
  switch (status) {
    case 'ok':
      return '入口正常'
    case 'warn':
      return '入口告警'
    case 'fail':
      return '入口失败'
    default:
      return '入口未知'
  }
}

function rollupLabel(status: BusinessService['runtimeRollupStatus']): string {
  switch (status) {
    case 'healthy':
      return '全部实例健康'
    case 'degraded':
      return '部分实例降级'
    case 'down':
      return '全部实例不可用'
    default:
      return '实例状态未知'
  }
}

function envLabel(env: Project['environment'] | undefined): string {
  if (env === 'production') return '生产环境'
  if (env === 'staging') return '预发环境'
  if (env === 'shared-infra') return '共享基础设施'
  return '未分类'
}

function goService(serviceId: string) {
  router.push({ path: '/services', query: { service: serviceId } })
}

function jumpLocalObject(inst: DeploymentInstance) {
  const targetTab: HostDetailTabId = inst.runtimeType === 'docker' ? 'docker' : 'systemd'
  emit('focusObject', { tab: targetTab, objectId: inst.targetObjectId })
}
</script>

<template>
  <div class="space-y-4">
    <!-- 顶部结构说明条 -->
    <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-ink-muted">
      <div class="flex items-center gap-1.5">
        <Layers class="h-3.5 w-3.5 text-marker" />
        <span>
          关系层级：<strong class="font-medium text-ink">项目 → 业务服务 → 本机部署实例</strong>（实例状态与服务外部入口检查严格分离展示）
        </span>
      </div>
      <div class="flex items-center gap-2">
        <Badge variant="outline" size="xs" mono>
          {{ groupedByProject.length }} 项目
        </Badge>
        <Badge variant="outline" size="xs" mono>
          {{ hostServices.length }} 服务
        </Badge>
        <Badge v-if="unmappedProcesses.length > 0" variant="warn" size="xs" mono>
          {{ unmappedProcesses.length }} 未归并进程
        </Badge>
      </div>
    </div>

    <!-- 按项目分组展示服务与本机部署实例 -->
    <div v-if="groupedByProject.length > 0" class="space-y-3">
      <InkCard
        v-for="group in groupedByProject"
        :key="group.projectId"
        :seed="`host-proj-${host.id}-${group.projectId}`"
        padding="sm"
      >
        <template #header>
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex min-w-0 flex-wrap items-center gap-2">
              <FolderKanban class="h-4 w-4 shrink-0 text-marker" />
              <span class="font-hand text-[15px] font-semibold text-ink">
                {{ group.project?.name ?? group.projectId }}
              </span>
              <Badge v-if="group.project?.code" variant="secondary" size="xs" mono>
                {{ group.project.code }}
              </Badge>
              <Badge variant="outline" size="xs">
                {{ envLabel(group.project?.environment) }}
              </Badge>
            </div>
            <span v-if="group.project?.owner" class="text-[11px] text-ink-muted">
              负责人：{{ group.project.owner }}
            </span>
          </div>
          <p v-if="group.project?.description" class="mt-1 text-xs text-ink-muted">
            {{ group.project.description }}
          </p>
        </template>

        <div v-if="group.services.length === 0" class="py-2 text-xs text-ink-muted">
          该主机已标记归属此项目，当前未绑定具体业务服务实例。
        </div>

        <div v-else class="space-y-2.5">
          <div
            v-for="entry in group.services"
            :key="entry.service.id"
            :data-focus-id="entry.service.id"
            class="rounded-[var(--ll-radius)] border border-[var(--ll-border)] bg-paper px-3 py-2.5"
            :class="focusFrameClass(focusId === entry.service.id)"
          >
            <!-- 服务头：路径 + 跳转服务总览 -->
            <div class="flex flex-wrap items-start justify-between gap-2">
              <div class="min-w-0 flex-1 space-y-0.5">
                <div class="flex flex-wrap items-center gap-1.5 text-xs">
                  <span class="text-ink-muted">{{ group.project?.name ?? group.projectId }}</span>
                  <ArrowRight class="h-3 w-3 text-ink-faint" />
                  <span class="font-hand text-[14px] font-semibold text-ink">{{ entry.service.name }}</span>
                  <Badge variant="secondary" size="xs" mono>
                    {{ entry.service.tier }}
                  </Badge>
                  <Badge
                    v-if="entry.remoteHostIds.length > 0"
                    variant="outline"
                    size="xs"
                  >
                    跨机部署 · 另在 {{ entry.remoteHostIds.join(', ') }}
                  </Badge>
                </div>
                <p class="text-xs text-ink-muted">
                  {{ entry.service.summary }}
                </p>
              </div>

              <Button
                size="xs"
                variant="outline"
                class="shrink-0"
                @click="goService(entry.service.id)"
              >
                服务总览
                <ExternalLink class="h-3 w-3" />
              </Button>
            </div>

            <!-- 状态分离对比栏：本机实例状态 vs 外部入口检查 -->
            <div class="mt-2.5 grid grid-cols-1 gap-2 lg:grid-cols-12">
              <!-- 左：本机部署实例（占 7 列） -->
              <div
                class="space-y-1.5 rounded-[var(--ll-radius)] border border-ink-border-subtle bg-surface p-2 lg:col-span-7"
              >
                <div class="flex items-center justify-between gap-2 text-[11px]">
                  <span class="font-medium text-ink-2">
                    本机部署实例 ({{ entry.localInstances.length }} / {{ entry.service.instances.length }})
                  </span>
                  <span class="text-ink-muted">
                    服务实例聚合：{{ rollupLabel(entry.service.runtimeRollupStatus) }}
                  </span>
                </div>

                <div
                  v-for="inst in entry.localInstances"
                  :key="inst.id"
                  :data-focus-id="inst.id"
                  class="flex flex-col gap-1.5 rounded-[4px] border border-ink-border-subtle bg-paper/70 px-2 py-1.5"
                  :class="focusFrameClass(focusId === inst.id)"
                >
                  <div class="flex flex-wrap items-center justify-between gap-2">
                    <div class="flex min-w-0 flex-wrap items-center gap-1.5">
                      <Badge variant="default" size="xs">
                        <Box v-if="inst.runtimeType === 'docker'" class="h-3 w-3" />
                        <Cog v-else class="h-3 w-3" />
                        {{ inst.runtimeType === 'docker' ? 'Docker' : 'systemd' }}
                      </Badge>
                      <span class="font-mono-num text-xs font-medium text-ink">
                        {{ inst.targetObjectId }}
                      </span>
                      <InkBadge
                        :status="instanceBadgeStatus(inst.status)"
                        :label="instanceStatusLabel(inst.status)"
                        size="xs"
                      />
                    </div>

                    <Button
                      size="xs"
                      variant="ghost"
                      class="h-6 px-1.5 text-[11px] text-marker"
                      @click="jumpLocalObject(inst)"
                    >
                      查看本机{{ inst.runtimeType === 'docker' ? '容器' : '单元' }}
                      <ArrowUpRight class="h-3 w-3" />
                    </Button>
                  </div>

                  <div class="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[11px] text-ink-muted">
                    <span>进程 <span class="font-mono-num text-ink-2">{{ inst.processName }}</span></span>
                    <span>版本 <span class="font-mono-num text-ink-2">{{ inst.version }}</span></span>
                    <span>端口 <span class="font-mono-num text-ink-2">:{{ inst.port }}</span></span>
                    <span>更新 <span class="font-mono-num">{{ formatTimeShort(inst.updatedAt) }}</span></span>
                  </div>

                  <p v-if="inst.note" class="text-[11px] leading-snug text-ink-2">
                    {{ inst.note }}
                  </p>
                </div>
              </div>

              <!-- 右：服务入口检查（独立展示，占 5 列） -->
              <div
                class="flex flex-col justify-between gap-1.5 rounded-[var(--ll-radius)] border border-ink-border-subtle bg-surface p-2 lg:col-span-5"
              >
                <div class="space-y-1">
                  <div class="flex items-center justify-between gap-2">
                    <span class="text-[11px] font-medium text-ink-2">服务入口检查（独立于单实例）</span>
                    <InkBadge
                      :status="entryBadgeStatus(entry.service.entryCheck.status)"
                      :label="entryStatusLabel(entry.service.entryCheck.status)"
                      size="xs"
                    />
                  </div>

                  <div class="truncate font-mono-num text-xs text-ink" :title="entry.service.entryCheck.url">
                    {{ entry.service.entryCheck.url }}
                  </div>

                  <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-ink-muted">
                    <span>
                      状态码：
                      <span
                        class="font-mono-num font-medium"
                        :class="
                          entry.service.entryCheck.httpCode === null
                            ? 'text-ink-faint'
                            : entry.service.entryCheck.httpCode >= 500
                              ? 'text-status-danger'
                              : entry.service.entryCheck.httpCode >= 400
                                ? 'text-status-warn'
                                : 'text-status-ok'
                        "
                      >
                        {{ entry.service.entryCheck.httpCode ?? '无 HTTP 码' }}
                      </span>
                    </span>
                    <MetricReading
                      label="延迟"
                      :value="entry.service.entryCheck.latencyMs"
                      unit=" ms"
                      layout="inline"
                      missing-text="缺测"
                    />
                  </div>
                </div>

                <p
                  v-if="entry.service.entryCheck.note"
                  class="rounded-[4px] bg-paper px-2 py-1 text-[11px] leading-snug text-ink-2"
                >
                  {{ entry.service.entryCheck.note }}
                </p>
              </div>
            </div>
          </div>
        </div>
      </InkCard>
    </div>

    <InkCard v-else :seed="`host-proj-empty-${host.id}`" padding="md">
      <p class="text-xs text-ink-muted">
        该主机目前未绑定已注册的业务项目或服务实例。
      </p>
    </InkCard>

    <InkDivider :seed="`host-proj-divider-${host.id}`" label="未归并主机进程审计" />

    <!-- 未归并的同名/独立进程 -->
    <InkCard
      :seed="`host-unmapped-${host.id}`"
      :status="unmappedProcesses.length > 0 ? 'warn' : 'none'"
      status-position="left"
      padding="sm"
    >
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <Terminal class="h-4 w-4 text-ink-2" />
            <h3 class="font-hand text-[14px] font-semibold text-ink">
              未自动归并为业务服务的同名 / 独立进程
            </h3>
            <Badge variant="secondary" size="xs" mono>
              {{ unmappedProcesses.length }}
            </Badge>
          </div>
          <span class="inline-flex items-center gap-1 text-[11px] text-ink-muted">
            <Info class="h-3 w-3" />
            同名进程（如 node / worker）绝不自动归并为同一业务服务
          </span>
        </div>
      </template>

      <div v-if="unmappedProcesses.length === 0" class="py-1.5 text-xs text-ink-muted">
        当前主机没有游离或未显式归并的同名进程。
      </div>

      <div v-else class="space-y-2">
        <div
          v-for="proc in unmappedProcesses"
          :key="proc.id"
          :data-focus-id="proc.id"
          class="rounded-[var(--ll-radius)] border border-dashed border-[var(--ll-border)] bg-paper px-3 py-2 text-xs"
          :class="focusFrameClass(focusId === proc.id)"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-2">
              <span class="font-mono-num font-semibold text-ink">{{ proc.processName }}</span>
              <Badge variant="outline" size="xs" mono>PID {{ proc.pid }}</Badge>
              <Badge variant="secondary" size="xs">{{ proc.runtimeType }}</Badge>
              <Badge variant="warn" size="xs">未归并为业务服务</Badge>
            </div>
            <MetricReading
              label="内存"
              :value="proc.memMb"
              unit=" MB"
              layout="inline"
              missing-text="缺测"
            />
          </div>

          <div class="mt-1.5 space-y-0.5 font-mono-num text-[11px] text-ink-2">
            <div class="break-all">CMD: {{ proc.commandLine }}</div>
            <div class="text-ink-muted">CWD: {{ proc.cwd }}</div>
          </div>

          <p class="mt-1.5 text-[11px] leading-relaxed text-ink-muted">
            归并隔离说明：{{ proc.reason }}
          </p>
        </div>
      </div>
    </InkCard>
  </div>
</template>
