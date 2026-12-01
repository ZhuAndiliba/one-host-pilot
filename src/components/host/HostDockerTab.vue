<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  Box,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  RotateCcw,
  Terminal,
} from 'lucide-vue-next'
import type { DockerContainer, ServerNode } from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { InkBadge, InkCard, MetricReading } from '@/components/looseleaf'
import { Badge, Button, Input } from '@/components/ui'
import { focusCardWrapperClass, formatTimeShort } from './hostFormat'

const props = defineProps<{
  host: ServerNode
  containers: DockerContainer[]
  focusId: string | null
}>()

const router = useRouter()
const opsStore = useOpsStore()

type ContainerFilter = 'all' | 'abnormal' | 'running'
const filter = ref<ContainerFilter>('all')
const keyword = ref('')
const expandedIds = ref<Set<string>>(new Set())

watch(
  () => props.focusId,
  (id) => {
    if (!id) return
    if (props.containers.some((c) => c.id === id || c.name === id)) {
      const next = new Set(expandedIds.value)
      next.add(id)
      expandedIds.value = next
      filter.value = 'all'
      keyword.value = ''
    }
  },
  { immediate: true },
)

const isAbnormal = (c: DockerContainer) =>
  c.state !== 'running' || c.health === 'unhealthy' || c.restarts >= 5

const abnormalCount = computed(() => props.containers.filter(isAbnormal).length)
const runningCount = computed(
  () => props.containers.filter((c) => c.state === 'running').length,
)

const filteredContainers = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return props.containers.filter((c) => {
    if (filter.value === 'abnormal' && !isAbnormal(c)) return false
    if (filter.value === 'running' && c.state !== 'running') return false
    if (kw) {
      return (
        c.name.toLowerCase().includes(kw) ||
        c.composeProject.toLowerCase().includes(kw) ||
        c.image.toLowerCase().includes(kw)
      )
    }
    return true
  })
})

function toggleExpand(id: string) {
  const next = new Set(expandedIds.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  expandedIds.value = next
}

function containerCardStatus(c: DockerContainer) {
  if (c.state === 'exited' || c.state === 'dead') return 'danger'
  if (c.state === 'restarting' || c.health === 'unhealthy') return 'warn'
  return 'none'
}

function stateBadgeStatus(c: DockerContainer) {
  if (c.state === 'running') return 'ok'
  if (c.state === 'restarting' || c.state === 'paused') return 'warn'
  return 'danger'
}

function healthBadgeVariant(health: DockerContainer['health']) {
  if (health === 'healthy') return 'ok'
  if (health === 'unhealthy') return 'danger'
  if (health === 'starting') return 'warn'
  return 'muted'
}

function healthLabel(health: DockerContainer['health']): string {
  switch (health) {
    case 'healthy':
      return '健康'
    case 'unhealthy':
      return '不健康'
    case 'starting':
      return '启动中'
    default:
      return '无探活'
  }
}

function requestRestart(c: DockerContainer) {
  opsStore.requestRestartContainer(props.host.id, c.id)
}

function goService(serviceId: string) {
  router.push({ path: '/services', query: { service: serviceId } })
}

function linkedServiceName(serviceId: string | undefined): string {
  if (!serviceId) return ''
  return opsStore.serviceById(serviceId)?.name ?? serviceId
}
</script>

<template>
  <div class="space-y-3">
    <InkCard v-if="containers.length === 0" :seed="`docker-none-${host.id}`" padding="md">
      <div class="flex items-center gap-2 text-xs text-ink-muted">
        <Box class="h-4 w-4 text-ink-faint" />
        <span class="font-hand text-[13.5px] font-semibold text-ink-2">当前主机未检测到运行或历史 Docker 容器</span>
        <span>（本机业务主要通过 systemd 托管）</span>
      </div>
    </InkCard>

    <template v-else>
      <!-- 筛选条 -->
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-1.5">
          <Button
            size="xs"
            :variant="filter === 'all' ? 'default' : 'outline'"
            @click="filter = 'all'"
          >
            全部 ({{ containers.length }})
          </Button>
          <Button
            size="xs"
            :variant="filter === 'abnormal' ? 'default' : 'outline'"
            @click="filter = 'abnormal'"
          >
            异常 / 频繁重启 ({{ abnormalCount }})
          </Button>
          <Button
            size="xs"
            :variant="filter === 'running' ? 'default' : 'outline'"
            @click="filter = 'running'"
          >
            运行中 ({{ runningCount }})
          </Button>
        </div>

        <div class="w-full sm:w-56">
          <Input
            v-model="keyword"
            size="sm"
            placeholder="筛选容器名、Compose 或镜像…"
          />
        </div>
      </div>

      <InkCard v-if="filteredContainers.length === 0" :seed="`docker-filter-empty-${host.id}`" padding="md">
        <p class="font-hand text-sm font-semibold text-ink-2">当前筛选条件下无匹配容器</p>
      </InkCard>

      <div v-else class="space-y-2.5">
        <div
          v-for="ctr in filteredContainers"
          :key="ctr.id"
          :data-focus-id="ctr.id"
          class="rounded-[var(--ll-radius)]"
          :class="focusCardWrapperClass(focusId === ctr.id || focusId === ctr.name)"
        >
          <InkCard
            :seed="`docker-${host.id}-${ctr.id}`"
            :status="containerCardStatus(ctr)"
            :selected="focusId === ctr.id || focusId === ctr.name"
            status-position="left"
            padding="sm"
          >
            <div class="space-y-2">
              <!-- 容器头 -->
              <div class="flex flex-wrap items-start justify-between gap-2">
                <div class="flex min-w-0 flex-1 items-start gap-2">
                  <button
                    type="button"
                    class="mt-0.5 inline-flex h-5 w-5 shrink-0 cursor-pointer items-center justify-center rounded-[4px] border border-[var(--ll-border-subtle)] bg-paper text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink"
                    :aria-expanded="expandedIds.has(ctr.id)"
                    @click="toggleExpand(ctr.id)"
                  >
                    <ChevronDown v-if="expandedIds.has(ctr.id)" class="h-3.5 w-3.5" />
                    <ChevronRight v-else class="h-3.5 w-3.5" />
                  </button>

                  <div class="min-w-0 flex-1">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <Box class="h-3.5 w-3.5 shrink-0 text-marker" />
                      <span class="font-mono-num text-[13px] font-semibold text-ink">
                        {{ ctr.name }}
                      </span>
                      <Badge variant="secondary" size="xs" mono>
                        compose: {{ ctr.composeProject }}
                      </Badge>
                      <InkBadge
                        :status="stateBadgeStatus(ctr)"
                        :label="ctr.state"
                        size="xs"
                      />
                      <Badge :variant="healthBadgeVariant(ctr.health)" size="xs">
                        {{ healthLabel(ctr.health) }}
                      </Badge>
                      <Badge
                        :variant="ctr.restarts >= 5 ? 'danger' : ctr.restarts > 0 ? 'warn' : 'outline'"
                        size="xs"
                        mono
                      >
                        重启 {{ ctr.restarts }} 次
                      </Badge>
                    </div>

                    <div class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 font-mono-num text-[11px] text-ink-muted">
                      <span class="break-all">镜像：{{ ctr.image }}</span>
                      <span>启动于：{{ formatTimeShort(ctr.startedAt) }}</span>
                    </div>
                  </div>
                </div>

                <!-- 动作按钮 -->
                <div class="flex shrink-0 flex-wrap items-center gap-1.5">
                  <Button
                    v-if="ctr.linkedServiceId"
                    size="xs"
                    variant="ghost"
                    class="text-marker"
                    @click="goService(ctr.linkedServiceId)"
                  >
                    {{ linkedServiceName(ctr.linkedServiceId) }}
                    <ExternalLink class="h-3 w-3" />
                  </Button>
                  <Button
                    size="xs"
                    :variant="ctr.state !== 'running' ? 'default' : 'destructive-outline'"
                    @click="requestRestart(ctr)"
                  >
                    <RotateCcw class="h-3 w-3" />
                    重启容器
                  </Button>
                </div>
              </div>

              <!-- 资源读数与端口映射 -->
              <div class="flex flex-wrap items-center gap-x-4 gap-y-1.5 pl-7 text-[11px]">
                <MetricReading
                  label="CPU"
                  :value="ctr.cpuPct"
                  unit="%"
                  layout="inline"
                  missing-text="缺测"
                />
                <MetricReading
                  label="内存"
                  :value="ctr.memMb"
                  unit=" MB"
                  layout="inline"
                  missing-text="缺测"
                />
                <div v-if="ctr.ports.length > 0" class="flex flex-wrap items-center gap-1">
                  <span class="text-ink-muted">端口：</span>
                  <Badge
                    v-for="p in ctr.ports"
                    :key="p"
                    variant="outline"
                    size="xs"
                    mono
                  >
                    {{ p }}
                  </Badge>
                </div>
                <button
                  type="button"
                  class="inline-flex cursor-pointer items-center gap-1 text-marker underline-offset-2 hover:underline"
                  @click="toggleExpand(ctr.id)"
                >
                  <Terminal class="h-3 w-3" />
                  {{ expandedIds.has(ctr.id) ? '收起容器日志' : `查看容器日志 (${ctr.recentLogs.length})` }}
                </button>
              </div>

              <!-- 容器日志预览 -->
              <div
                v-if="expandedIds.has(ctr.id)"
                class="ml-0 rounded-[var(--ll-radius)] border border-[var(--ll-border)] bg-paper-2 p-2.5 sm:ml-7"
              >
                <div class="mb-1 flex items-center justify-between text-[11px] text-ink-muted">
                  <span>docker logs 最近输出 ({{ ctr.name }})</span>
                  <span class="font-mono-num">{{ ctr.recentLogs.length }} 行</span>
                </div>
                <pre
                  v-if="ctr.recentLogs.length > 0"
                  class="overflow-x-auto whitespace-pre-wrap break-all font-mono-num text-[11px] leading-relaxed text-ink"
                >{{ ctr.recentLogs.join('\n') }}</pre>
                <p v-else class="text-xs text-ink-muted">暂无日志记录。</p>
              </div>
            </div>
          </InkCard>
        </div>
      </div>
    </template>
  </div>
</template>
