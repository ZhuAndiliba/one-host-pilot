<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Info, RefreshCw, RotateCcw, Search, Terminal } from 'lucide-vue-next'
import type {
  BusinessService,
  ServerNode,
  UnmappedHostProcess,
} from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { InkCard, InkDivider, MetricReading } from '@/components/looseleaf'
import { Badge, Button, Input, Sheet } from '@/components/ui'
import ServiceAppCard from '@/components/services/ServiceAppCard.vue'
import ServiceDetailPanel from '@/components/services/ServiceDetailPanel.vue'
import {
  buildHostServiceCard,
  getRuntimeProviderMeta,
  isServiceCardAttention,
  matchesServiceCardFilter,
  sortHostServiceCards,
  type HostServiceCardModel,
  type ServiceRuntimeCategory,
} from '@/components/services/serviceFormat'
import { focusFrameClass, type HostDetailTabId } from './hostFormat'

const props = defineProps<{
  host: ServerNode
  focusId: string | null
}>()

const emit = defineEmits<{
  focusObject: [payload: { tab: HostDetailTabId; objectId: string }]
}>()

const opsStore = useOpsStore()
const hasPendingConfirm = computed(() => opsStore.pendingAction.value !== null)

const searchQuery = ref('')
const runtimeFilter = ref<'all' | ServiceRuntimeCategory>('all')

const drawerOpen = ref(false)
const selectedServiceId = ref<string>('')

const hostServices = computed(() => opsStore.getHostServices(props.host.id))

const hostCards = computed<HostServiceCardModel[]>(() => {
  const list: HostServiceCardModel[] = []
  for (const svc of hostServices.value) {
    const localInstances = svc.instances.filter((i) => i.hostId === props.host.id)
    if (localInstances.length === 0) continue
    list.push(
      buildHostServiceCard({
        hostId: props.host.id,
        service: svc,
        hostInstances: localInstances,
        project: opsStore.projectById(svc.projectId),
        linkedEndpoints: opsStore.getEndpointsByService(svc.id),
        resolveHostName: (id) => opsStore.serverById(id)?.name ?? id,
      }),
    )
  }
  return sortHostServiceCards(list)
})

const totalLocalInstances = computed(() =>
  hostCards.value.reduce((sum, c) => sum + c.hostInstances.length, 0),
)

const abnormalCardCount = computed(
  () => hostCards.value.filter((c) => isServiceCardAttention(c)).length,
)

const availableCategories = computed<ServiceRuntimeCategory[]>(() => {
  const present = new Set(hostCards.value.map((c) => c.runtimeCategory))
  const order: ServiceRuntimeCategory[] = ['compose', 'standalone_pool', 'bt', 'systemd']
  return order.filter((cat) => present.has(cat))
})

const categoryLabels: Record<ServiceRuntimeCategory, string> = {
  compose: 'Compose',
  standalone_pool: '独立与工作池',
  bt: '宝塔',
  systemd: 'systemd',
}

const filteredCards = computed<HostServiceCardModel[]>(() =>
  hostCards.value.filter((card) =>
    matchesServiceCardFilter(card, {
      keyword: searchQuery.value,
      runtime: runtimeFilter.value,
      host: props.host,
    }),
  ),
)

const hasActiveFilters = computed(
  () => searchQuery.value.trim() !== '' || runtimeFilter.value !== 'all',
)

const unmappedProcesses = computed<UnmappedHostProcess[]>(() =>
  opsStore.getHostUnmappedProcesses(props.host.id),
)

const selectedService = computed<BusinessService | undefined>(() =>
  selectedServiceId.value ? opsStore.serviceById(selectedServiceId.value) : undefined,
)

watch(
  () => props.host.id,
  () => {
    drawerOpen.value = false
    selectedServiceId.value = ''
    searchQuery.value = ''
    runtimeFilter.value = 'all'
  },
)

function resetFilters() {
  searchQuery.value = ''
  runtimeFilter.value = 'all'
}

function isCardFocused(card: HostServiceCardModel): boolean {
  if (!props.focusId) return false
  if (props.focusId === card.service.id) return true
  return card.hostInstances.some(
    (inst) => inst.id === props.focusId || inst.targetObjectId === props.focusId,
  )
}

function openCardDrawer(card: HostServiceCardModel) {
  selectedServiceId.value = card.service.id
  drawerOpen.value = true
}

function handleDrawerOpenChange(open: boolean) {
  if (!open && hasPendingConfirm.value) return
  drawerOpen.value = open
}

function handleJumpRuntime(card: HostServiceCardModel) {
  const provider = getRuntimeProviderMeta(card.firstInst)
  emit('focusObject', {
    tab: provider.hostTab,
    objectId: card.firstInst.targetObjectId,
  })
}

function handleFocusLocalObject(payload: { tab: HostDetailTabId; objectId: string }) {
  drawerOpen.value = false
  emit('focusObject', payload)
}

function handleDiscover() {
  void opsStore.discoverHostAssets(props.host.id)
}
</script>

<template>
  <div class="space-y-3">
    <!-- 简洁单行工具栏（对齐 HostDockerTab 风格） -->
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex flex-wrap items-center gap-1.5">
        <span
          class="font-mono-num inline-flex h-7 items-center gap-1.5 rounded-md border border-border bg-muted/40 px-2.5 text-[11.5px] text-ink-2"
        >
          <span
            class="h-1.5 w-1.5 shrink-0 rounded-full"
            :class="abnormalCardCount > 0 ? 'bg-status-warn' : 'bg-status-ok'"
          />
          <span class="font-medium text-ink">{{ hostCards.length }} 项服务</span>
          <span class="text-ink-faint">·</span>
          <span>{{ totalLocalInstances }} 实例</span>
        </span>

        <Badge v-if="abnormalCardCount > 0" variant="warn" size="xs" mono>
          异常 {{ abnormalCardCount }}
        </Badge>

        <!-- 仅当本机存在 >1 种运行时分类时展示筛选胶囊 -->
        <div
          v-if="availableCategories.length > 1"
          role="group"
          aria-label="按运行时类型筛选"
          class="inline-flex h-7 items-center rounded-md border border-border bg-muted/40 p-0.5"
        >
          <button
            type="button"
            class="inline-flex h-5.5 cursor-pointer items-center rounded px-2 text-[11px] font-medium whitespace-nowrap transition-colors"
            :class="
              runtimeFilter === 'all'
                ? 'bg-card text-foreground shadow-xs'
                : 'text-muted-foreground hover:text-foreground'
            "
            @click="runtimeFilter = 'all'"
          >
            全部
          </button>
          <button
            v-for="cat in availableCategories"
            :key="cat"
            type="button"
            class="inline-flex h-5.5 cursor-pointer items-center rounded px-2 text-[11px] font-medium whitespace-nowrap transition-colors"
            :class="
              runtimeFilter === cat
                ? 'bg-card text-foreground shadow-xs'
                : 'text-muted-foreground hover:text-foreground'
            "
            @click="runtimeFilter = cat"
          >
            {{ categoryLabels[cat] }}
          </button>
        </div>
      </div>

      <div class="flex flex-wrap items-center gap-1.5">
        <div v-if="hostCards.length > 0" class="relative w-44 sm:w-56">
          <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" />
          <Input
            v-model="searchQuery"
            size="sm"
            placeholder="搜索服务、容器、端口、域名或目录…"
            class="pl-8"
          />
        </div>

        <Button
          v-if="hasActiveFilters"
          size="xs"
          variant="ghost"
          class="h-7 px-2"
          @click="resetFilters"
        >
          <RotateCcw class="h-3 w-3" />
          <span>重置</span>
        </Button>

        <Button
          size="xs"
          variant="outline"
          class="h-7"
          :disabled="opsStore.isDiscovering.value"
          title="从当前主机扫描 Docker Compose、工作池、宝塔项目与 Nginx 域名并同步"
          @click="handleDiscover"
        >
          <RefreshCw
            class="h-3 w-3"
            :class="opsStore.isDiscovering.value ? 'animate-spin' : ''"
          />
          <span>{{ opsStore.isDiscovering.value ? '发现同步中…' : '从真机发现 / 同步' }}</span>
        </Button>
      </div>
    </div>

    <!-- 空状态：尚未发现服务 -->
    <InkCard
      v-if="hostCards.length === 0"
      :seed="`host-proj-empty-${host.id}`"
      density="crisp"
      padding="md"
    >
      <div class="flex flex-wrap items-center justify-between gap-2">
        <p class="text-xs text-ink-muted">
          当前主机尚未发现业务服务，可点击右侧按钮扫描 Docker Compose、工作池与宝塔项目。
        </p>
        <Button
          size="xs"
          variant="outline"
          :disabled="opsStore.isDiscovering.value"
          @click="handleDiscover"
        >
          <RefreshCw
            class="h-3 w-3"
            :class="opsStore.isDiscovering.value ? 'animate-spin' : ''"
          />
          <span>{{ opsStore.isDiscovering.value ? '发现同步中…' : '从真机发现 / 同步' }}</span>
        </Button>
      </div>
    </InkCard>

    <!-- 筛选无匹配 -->
    <InkCard
      v-else-if="filteredCards.length === 0"
      :seed="`host-proj-filter-empty-${host.id}`"
      density="crisp"
      padding="md"
    >
      <div class="flex flex-wrap items-center justify-between gap-2">
        <p class="text-xs text-ink-muted">当前筛选条件下无匹配服务。</p>
        <Button size="xs" variant="outline" @click="resetFilters">清空筛选</Button>
      </div>
    </InkCard>

    <!-- 3 列响应式服务应用卡片栅格 -->
    <div
      v-else
      class="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3"
    >
      <ServiceAppCard
        v-for="card in filteredCards"
        :key="card.key"
        :card="card"
        seed-prefix="host-proj-card"
        :selected="drawerOpen && selectedServiceId === card.service.id"
        :focused="isCardFocused(card)"
        @select="openCardDrawer"
        @jump-runtime="handleJumpRuntime"
      />
    </div>

    <!-- 未归并主机进程审计：仅存在未归并进程时才渲染，0 条时彻底隐藏 -->
    <template v-if="unmappedProcesses.length > 0">
      <InkDivider :seed="`host-proj-divider-${host.id}`" label="未归并主机进程审计" />

      <InkCard
        :seed="`host-unmapped-${host.id}`"
        status="warn"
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

        <div class="space-y-2">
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
    </template>

    <!-- 右侧滑出服务详情抽屉 -->
    <Sheet
      :open="drawerOpen && Boolean(selectedService)"
      :prevent-close="hasPendingConfirm"
      side="right"
      size="lg"
      :title="selectedService?.name ?? '服务详情'"
      :description="
        selectedService
          ? `${selectedService.instances.length} 个部署实例 · 点击可受控启停或跳转本机运行时`
          : undefined
      "
      @update:open="handleDrawerOpenChange"
    >
      <ServiceDetailPanel
        v-if="selectedService"
        :service="selectedService"
        :focus-host-id="host.id"
        show-overview-link
        in-host-detail
        @focus-local-object="handleFocusLocalObject"
        @close-drawer="drawerOpen = false"
      />
    </Sheet>
  </div>
</template>
