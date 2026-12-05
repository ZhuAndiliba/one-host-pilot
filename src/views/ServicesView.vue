<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ArrowUpRight,
  Layers,
  RefreshCw,
  RotateCcw,
  Search,
  Server,
} from 'lucide-vue-next'
import { InkCard } from '@/components/looseleaf'
import { Badge, Button, Input, Select, Sheet } from '@/components/ui'
import ServiceAppCard from '@/components/services/ServiceAppCard.vue'
import ServiceDetailPanel from '@/components/services/ServiceDetailPanel.vue'
import {
  buildHostServiceCard,
  getRuntimeProviderMeta,
  matchesServiceCardFilter,
  sortHostServiceCards,
  type HostServiceCardModel,
  type ServiceRuntimeCategory,
} from '@/components/services/serviceFormat'
import { useOpsStore } from '@/stores/ops'
import type { BusinessService, DeploymentInstance, ServerNode } from '@/types/domain'

const route = useRoute()
const router = useRouter()
const opsStore = useOpsStore()

const hasPendingConfirm = computed(() => opsStore.pendingAction.value !== null)

// 筛选条件
const searchQuery = ref('')
const hostFilter = ref<string>('all')
const runtimeFilter = ref<'all' | ServiceRuntimeCategory>('all')
const statusFilter = ref<'all' | 'attention' | 'healthy'>('all')

watch(
  () => route.query.status,
  (raw) => {
    const value = Array.isArray(raw) ? raw[0] : raw
    statusFilter.value = value === 'attention' || value === 'healthy' ? value : 'all'
  },
  { immediate: true },
)

function setStatusFilter(next: 'all' | 'attention' | 'healthy') {
  statusFilter.value = next
  const currentRaw = route.query.status
  const currentVal = Array.isArray(currentRaw) ? currentRaw[0] : currentRaw
  const desired = next === 'all' ? undefined : next
  if (currentVal === desired) return
  const nextQuery = { ...route.query }
  if (desired) {
    nextQuery.status = desired
  } else {
    delete nextQuery.status
  }
  router.replace({ query: nextQuery })
}

const hostFilterOptions = computed(() => [
  { value: 'all', label: `全部主机 (${allServers.value.length})` },
  ...allServers.value.map((srv) => ({ value: srv.id, label: srv.name })),
])

const runtimeFilterOptions = [
  { value: 'all', label: '全部类型' },
  { value: 'compose', label: 'Compose' },
  { value: 'standalone_pool', label: '独立与工作池' },
  { value: 'bt', label: '宝塔' },
  { value: 'systemd', label: 'systemd' },
] as const

const statusFilterOptions = [
  { value: 'all', label: '全部状态' },
  { value: 'attention', label: '仅需关注' },
  { value: 'healthy', label: '健康' },
] as const

const hasActiveFilters = computed(
  () =>
    searchQuery.value.trim() !== '' ||
    hostFilter.value !== 'all' ||
    runtimeFilter.value !== 'all' ||
    statusFilter.value !== 'all',
)

function resetFilters() {
  searchQuery.value = ''
  hostFilter.value = 'all'
  runtimeFilter.value = 'all'
  setStatusFilter('all')
}

const allServices = computed(() => opsStore.services.value)
const allServers = computed(() => opsStore.servers.value)

// 顶部紧凑汇总
const stats = computed(() => {
  const list = allServices.value
  const attention = list.filter(
    (s) =>
      s.runtimeRollupStatus !== 'healthy' ||
      s.entryCheck.status === 'fail' ||
      s.entryCheck.status === 'warn',
  ).length
  const entryFailed = list.filter((s) => s.entryCheck.status === 'fail').length
  const totalInstances = list.reduce((sum, s) => sum + s.instances.length, 0)
  return {
    totalServices: list.length,
    totalInstances,
    totalHosts: allServers.value.length,
    attention,
    entryFailed,
  }
})

interface HostSectionModel {
  hostId: string
  host?: ServerNode
  name: string
  ip: string
  region: string
  probeStatus: ServerNode['probeStatus'] | 'unknown'
  totalServiceCount: number
  totalInstanceCount: number
  cards: HostServiceCardModel[]
}

const hostSections = computed<HostSectionModel[]>(() => {
  const knownHostIds = new Set(allServers.value.map((s) => s.id))
  const byHost = new Map<string, HostServiceCardModel[]>()
  const resolveHostName = (id: string) => opsStore.serverById(id)?.name ?? id

  for (const svc of allServices.value) {
    const instsByHost = new Map<string, DeploymentInstance[]>()
    for (const inst of svc.instances) {
      const arr = instsByHost.get(inst.hostId)
      if (arr) arr.push(inst)
      else instsByHost.set(inst.hostId, [inst])
    }
    const project = opsStore.projectById(svc.projectId)
    const linkedEndpoints = opsStore.getEndpointsByService(svc.id)
    for (const [hid, insts] of instsByHost.entries()) {
      const card = buildHostServiceCard({
        hostId: hid,
        service: svc,
        hostInstances: insts,
        project,
        linkedEndpoints,
        resolveHostName,
      })
      const list = byHost.get(hid)
      if (list) list.push(card)
      else byHost.set(hid, [card])
    }
  }

  const sections: HostSectionModel[] = []

  for (const srv of allServers.value) {
    if (hostFilter.value !== 'all' && hostFilter.value !== srv.id) continue
    const allHostCards = sortHostServiceCards(byHost.get(srv.id) ?? [])
    const filteredCards = allHostCards.filter((c) =>
      matchesServiceCardFilter(c, {
        keyword: searchQuery.value,
        runtime: runtimeFilter.value,
        status: statusFilter.value,
        host: srv,
      }),
    )
    const totalInstanceCount = allHostCards.reduce((sum, c) => sum + c.hostInstances.length, 0)

    if (hasActiveFilters.value && filteredCards.length === 0) continue

    const regionClean = srv.region.trim()
    const showRegion =
      regionClean !== '' &&
      regionClean.toLowerCase() !== srv.name.trim().toLowerCase() &&
      regionClean.toLowerCase() !== srv.id.toLowerCase()

    sections.push({
      hostId: srv.id,
      host: srv,
      name: srv.name,
      ip: srv.ip,
      region: showRegion ? regionClean : '',
      probeStatus: srv.probeStatus,
      totalServiceCount: allHostCards.length,
      totalInstanceCount,
      cards: filteredCards,
    })
  }

  // 兜底：若存在未在当前 hosts 列表中的孤立 hostId
  for (const [hid, rawCards] of byHost.entries()) {
    if (knownHostIds.has(hid)) continue
    if (hostFilter.value !== 'all' && hostFilter.value !== hid) continue
    const allHostCards = sortHostServiceCards(rawCards)
    const filteredCards = allHostCards.filter((c) =>
      matchesServiceCardFilter(c, {
        keyword: searchQuery.value,
        runtime: runtimeFilter.value,
        status: statusFilter.value,
      }),
    )
    if (filteredCards.length === 0) continue
    sections.push({
      hostId: hid,
      name: hid,
      ip: '',
      region: '',
      probeStatus: 'unknown',
      totalServiceCount: allHostCards.length,
      totalInstanceCount: allHostCards.reduce((sum, c) => sum + c.hostInstances.length, 0),
      cards: filteredCards,
    })
  }

  return sections
})

const totalVisibleCards = computed(() =>
  hostSections.value.reduce((sum, sec) => sum + sec.cards.length, 0),
)

// 右侧滑出详情抽屉（全端统一，与 ?service=<id> 同步）
const drawerOpen = ref(false)
const selectedServiceId = ref<string>('')
const selectedHostId = ref<string>('')

function getQueryServiceId(): string {
  const raw = route.query.service
  return typeof raw === 'string' ? raw : ''
}

watch(
  [() => route.query.service, allServices],
  ([rawId]) => {
    const qId = typeof rawId === 'string' ? rawId : ''
    if (qId && opsStore.serviceById(qId)) {
      selectedServiceId.value = qId
      drawerOpen.value = true
    } else if (!qId && drawerOpen.value) {
      drawerOpen.value = false
    }
  },
  { immediate: true },
)

const selectedService = computed<BusinessService | undefined>(() => {
  if (!selectedServiceId.value) return undefined
  return opsStore.serviceById(selectedServiceId.value)
})

function openServiceDrawer(card: HostServiceCardModel) {
  selectedServiceId.value = card.service.id
  selectedHostId.value = card.hostId
  drawerOpen.value = true
  if (getQueryServiceId() !== card.service.id) {
    router.replace({
      query: {
        ...route.query,
        service: card.service.id,
      },
    })
  }
}

function handleDrawerOpenChange(open: boolean) {
  if (!open && hasPendingConfirm.value) return
  drawerOpen.value = open
  if (!open && getQueryServiceId()) {
    const nextQuery = { ...route.query }
    delete nextQuery.service
    router.replace({ query: nextQuery })
  }
}

function handleDiscover(hostId?: string) {
  void opsStore.discoverHostAssets(hostId)
}

function goHostDetail(hostId: string) {
  router.push(`/hosts/${hostId}`)
}

function jumpToHostRuntime(card: HostServiceCardModel) {
  const provider = getRuntimeProviderMeta(card.firstInst)
  router.push({
    path: `/hosts/${card.hostId}`,
    query: {
      tab: provider.hostTab,
      focus: card.firstInst.targetObjectId,
    },
  })
}

function probeDotClass(status: HostSectionModel['probeStatus']): string {
  if (status === 'online') return 'bg-status-ok'
  if (status === 'stale') return 'bg-status-stale'
  return 'bg-status-danger'
}
</script>

<template>
  <div class="mx-auto flex w-full max-w-[1440px] flex-col gap-3">
    <!-- 紧凑单行页头 -->
    <header class="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-2.5">
      <div class="flex min-w-0 flex-wrap items-center gap-2">
        <Layers class="h-4 w-4 shrink-0 text-foreground" />
        <h1 class="font-hand text-[17px] font-semibold tracking-tight text-ink">服务总览</h1>
        <span class="font-mono-num text-xs text-ink-muted">
          {{ stats.totalServices }} 项服务 · {{ stats.totalInstances }} 实例 · {{ stats.totalHosts }} 台主机
        </span>
        <button
          v-if="stats.attention > 0"
          type="button"
          class="inline-flex cursor-pointer items-center rounded-full focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          :title="statusFilter === 'attention' ? '取消仅看异常筛选' : '只看需关注服务'"
          @click="setStatusFilter(statusFilter === 'attention' ? 'all' : 'attention')"
        >
          <Badge
            variant="warn"
            size="xs"
            mono
            class="transition-all hover:brightness-95 dark:hover:brightness-110"
            :class="statusFilter === 'attention' ? 'ring-1 ring-current/45' : ''"
          >
            {{ stats.attention }} 需关注
          </Badge>
        </button>
        <Badge v-if="stats.entryFailed > 0" variant="danger" size="xs" mono>
          {{ stats.entryFailed }} 入口异常
        </Badge>
      </div>

      <Button
        size="xs"
        variant="outline"
        :disabled="opsStore.isDiscovering.value"
        title="从所有在线主机自动扫描 Docker Compose、工作池、宝塔项目与 Nginx 域名"
        @click="handleDiscover()"
      >
        <RefreshCw
          class="h-3 w-3"
          :class="opsStore.isDiscovering.value ? 'animate-spin' : ''"
        />
        <span>{{ opsStore.isDiscovering.value ? '发现同步中…' : '发现并同步资产' }}</span>
      </Button>
    </header>

    <!-- 紧凑单行筛选条 -->
    <div v-if="allServices.length > 0 || allServers.length > 0" class="flex flex-wrap items-center justify-between gap-2">
      <div class="relative min-w-[200px] flex-1 sm:max-w-xs">
        <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" />
        <Input
          v-model="searchQuery"
          size="sm"
          placeholder="搜索服务、容器、端口、域名或目录…"
          class="pl-8"
        />
      </div>

      <div class="flex flex-wrap items-center gap-1.5">
        <Select
          v-if="allServers.length > 1"
          v-model="hostFilter"
          :options="hostFilterOptions"
          aria-label="按宿主机筛选"
          size="sm"
          class="min-w-[140px]"
        />

        <Select
          :model-value="runtimeFilter"
          :options="runtimeFilterOptions"
          aria-label="按运行时类型筛选"
          size="sm"
          class="min-w-[132px]"
          @update:model-value="(v) => (runtimeFilter = v as 'all' | ServiceRuntimeCategory)"
        />

        <Select
          :model-value="statusFilter"
          :options="statusFilterOptions"
          aria-label="按运行状态筛选"
          size="sm"
          class="min-w-[116px]"
          @update:model-value="(v) => setStatusFilter(v as 'all' | 'attention' | 'healthy')"
        />

        <Button
          v-if="hasActiveFilters"
          variant="ghost"
          size="xs"
          class="h-7 px-2"
          @click="resetFilters"
        >
          <RotateCcw class="h-3 w-3" />
          <span>重置</span>
        </Button>
      </div>
    </div>

    <!-- 全局空态 -->
    <InkCard
      v-if="allServices.length === 0 && allServers.length === 0"
      seed="services-empty-live"
      density="crisp"
      padding="md"
    >
      <div class="flex flex-col items-center justify-center gap-2 py-8 text-center">
        <p class="font-hand text-sm font-semibold text-ink">当前暂无纳管业务服务</p>
        <p class="max-w-md text-xs text-ink-muted">
          尚未接入受管主机或同步服务资产，可先在「服务器总览」接入主机后同步主机资产。
        </p>
      </div>
    </InkCard>

    <!-- 筛选无结果 -->
    <InkCard
      v-else-if="hasActiveFilters && totalVisibleCards === 0"
      seed="services-filter-empty"
      density="crisp"
      padding="md"
    >
      <div class="flex flex-col items-center justify-center gap-2 py-6 text-center">
        <p class="font-hand text-sm font-semibold text-ink">没有符合当前筛选条件的服务</p>
        <Button variant="outline" size="xs" @click="resetFilters">清空筛选条件</Button>
      </div>
    </InkCard>

    <!-- 按宿主机分段 + 3 列应用卡片栅格 -->
    <div v-else class="space-y-5">
      <section
        v-for="section in hostSections"
        :key="section.hostId"
        class="space-y-2.5"
      >
        <!-- 宿主机锚定分段头 -->
        <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card px-3 py-2">
          <div class="flex min-w-0 flex-wrap items-center gap-2 text-xs">
            <span
              class="h-2 w-2 shrink-0 rounded-full"
              :class="probeDotClass(section.probeStatus)"
              :title="
                section.probeStatus === 'online'
                  ? '探针在线'
                  : section.probeStatus === 'stale'
                    ? '旧样本'
                    : '探针断联'
              "
            />
            <Server class="h-3.5 w-3.5 shrink-0 text-ink-muted" />
            <h2 class="font-hand text-[14.5px] font-semibold tracking-tight text-ink">{{ section.name }}</h2>
            <span v-if="section.ip" class="font-mono-num text-[11px] text-ink-muted">
              {{ section.ip }}
            </span>
            <span v-if="section.region" class="text-[11px] text-ink-faint">
              · {{ section.region }}
            </span>
            <span class="font-mono-num text-[11px] text-ink-muted">
              · {{ section.cards.length }} 项服务 · {{ section.totalInstanceCount }} 实例
            </span>
          </div>

          <div class="flex shrink-0 items-center gap-1.5">
            <Button
              v-if="section.host"
              size="xs"
              variant="outline"
              class="h-6 px-2 text-[11px]"
              :disabled="opsStore.isDiscovering.value"
              @click="handleDiscover(section.hostId)"
            >
              <RefreshCw
                class="h-3 w-3"
                :class="opsStore.isDiscovering.value ? 'animate-spin' : ''"
              />
              <span>同步</span>
            </Button>
            <Button
              v-if="section.host"
              size="xs"
              variant="ghost"
              class="h-6 px-2 text-[11px] text-ink-2 hover:text-ink"
              @click="goHostDetail(section.hostId)"
            >
              <span>主机详情</span>
              <ArrowUpRight class="h-3 w-3" />
            </Button>
          </div>
        </div>

        <!-- 在线主机尚无服务时的单行克制提示 -->
        <div
          v-if="section.cards.length === 0"
          class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-dashed border-border bg-muted/25 px-3 py-2 text-xs text-ink-muted"
        >
          <span>
            {{
              section.probeStatus === 'online'
                ? '该主机尚未发现业务服务'
                : '该主机探针未在线，暂未发现业务服务'
            }}
          </span>
          <Button
            v-if="section.probeStatus === 'online'"
            size="xs"
            variant="outline"
            :disabled="opsStore.isDiscovering.value"
            @click="handleDiscover(section.hostId)"
          >
            <RefreshCw
              class="h-3 w-3"
              :class="opsStore.isDiscovering.value ? 'animate-spin' : ''"
            />
            <span>立即发现同步</span>
          </Button>
        </div>

        <!-- 3 列等高服务应用卡片栅格（复用共享 ServiceAppCard） -->
        <div
          v-else
          class="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3"
        >
          <ServiceAppCard
            v-for="card in section.cards"
            :key="card.key"
            :card="card"
            seed-prefix="svc-card"
            :selected="drawerOpen && selectedServiceId === card.service.id && (!selectedHostId || selectedHostId === card.hostId)"
            @select="openServiceDrawer"
            @jump-runtime="jumpToHostRuntime"
          />
        </div>
      </section>
    </div>

    <!-- 全端统一右侧滑出服务详情抽屉 -->
    <Sheet
      :open="drawerOpen && Boolean(selectedService)"
      :prevent-close="hasPendingConfirm"
      side="right"
      size="lg"
      :title="selectedService?.name ?? '服务详情'"
      :description="
        selectedService
          ? `${selectedService.instances.length} 个部署实例 · 点击可控制实例或跳转所属主机`
          : undefined
      "
      @update:open="handleDrawerOpenChange"
    >
      <ServiceDetailPanel
        v-if="selectedService"
        :service="selectedService"
        :focus-host-id="selectedHostId || undefined"
        @close-drawer="drawerOpen = false"
      />
    </Sheet>
  </div>
</template>
