<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  Activity,
  Boxes,
  Container,
  Globe,
  Layers,
  RefreshCw,
  RotateCcw,
  Search,
  Server,
  Terminal,
} from 'lucide-vue-next'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Input, Sheet } from '@/components/ui'
import ServiceDetailPanel from '@/components/services/ServiceDetailPanel.vue'
import UnmappedProcessesSection from '@/components/services/UnmappedProcessesSection.vue'
import {
  ENV_LABELS,
  getEntryCheckMeta,
  getEntrySummaryText,
  getHostShortRegion,
  getInstanceStatusMeta,
  getRollupMeta,
  getRunningRatioText,
  getRuntimeProviderMeta,
  getServiceCardStatus,
  TIER_LABELS,
} from '@/components/services/serviceFormat'
import { useOpsStore } from '@/stores/ops'
import { useThemeStore } from '@/stores/theme'
import type { BusinessService, Project } from '@/types/domain'

const route = useRoute()
const router = useRouter()
const opsStore = useOpsStore()
const { isLooseleaf } = useThemeStore()

// 响应式断点监测（lg: 1024px 以上采用左右双栏，以下使用 Sheet 抽屉）
const isDesktop = ref(
  typeof window !== 'undefined' ? window.matchMedia('(min-width: 1024px)').matches : true,
)
let mediaQuery: MediaQueryList | null = null

function handleMediaChange(e: MediaQueryListEvent) {
  isDesktop.value = e.matches
  if (e.matches) {
    mobileSheetOpen.value = false
  }
}

onMounted(() => {
  if (typeof window === 'undefined') return
  mediaQuery = window.matchMedia('(min-width: 1024px)')
  isDesktop.value = mediaQuery.matches
  mediaQuery.addEventListener('change', handleMediaChange)
})

onBeforeUnmount(() => {
  mediaQuery?.removeEventListener('change', handleMediaChange)
})

// 筛选条件（绝不因点击列表项更新右栏详情而被打断）
const projectFilter = ref<string>('all')
const envOrTierFilter = ref<string>('all')
const statusFilter = ref<'all' | 'attention' | 'degraded' | 'down' | 'healthy'>('all')
const searchQuery = ref<string>('')

const hasActiveFilters = computed(
  () =>
    projectFilter.value !== 'all' ||
    envOrTierFilter.value !== 'all' ||
    statusFilter.value !== 'all' ||
    searchQuery.value.trim() !== '',
)

function resetFilters() {
  projectFilter.value = 'all'
  envOrTierFilter.value = 'all'
  statusFilter.value = 'all'
  searchQuery.value = ''
}

const allServices = computed(() => opsStore.services.value)
const projects = computed(() => opsStore.projects.value)

const filteredServices = computed<BusinessService[]>(() => {
  const keyword = searchQuery.value.trim().toLowerCase()
  return allServices.value.filter((svc) => {
    const proj = opsStore.projectById(svc.projectId)

    if (projectFilter.value !== 'all' && svc.projectId !== projectFilter.value) {
      return false
    }

    if (envOrTierFilter.value !== 'all') {
      if (envOrTierFilter.value.startsWith('env:')) {
        const targetEnv = envOrTierFilter.value.slice(4) as Project['environment']
        if (proj?.environment !== targetEnv) return false
      } else if (envOrTierFilter.value.startsWith('tier:')) {
        const targetTier = envOrTierFilter.value.slice(5) as BusinessService['tier']
        if (svc.tier !== targetTier) return false
      }
    }

    if (statusFilter.value === 'attention') {
      const needsAttention =
        svc.runtimeRollupStatus !== 'healthy' ||
        svc.entryCheck.status === 'fail' ||
        svc.entryCheck.status === 'warn'
      if (!needsAttention) return false
    } else if (statusFilter.value === 'degraded') {
      if (svc.runtimeRollupStatus !== 'degraded' && svc.entryCheck.status !== 'warn') return false
    } else if (statusFilter.value === 'down') {
      if (
        svc.runtimeRollupStatus !== 'down' &&
        svc.runtimeRollupStatus !== 'unknown' &&
        svc.entryCheck.status !== 'fail'
      ) {
        return false
      }
    } else if (statusFilter.value === 'healthy') {
      if (
        svc.runtimeRollupStatus !== 'healthy' ||
        svc.entryCheck.status === 'fail' ||
        svc.entryCheck.status === 'warn'
      ) {
        return false
      }
    }

    if (keyword) {
      const hostHaystack = svc.instances
        .map((inst) => {
          const host = opsStore.serverById(inst.hostId)
          const provider = getRuntimeProviderMeta(inst)
          return `${inst.hostId} ${host?.name ?? ''} ${host?.region ?? ''} ${inst.targetObjectId} ${inst.runtimeType} ${provider.label}`
        })
        .join(' ')
      const haystack = `${svc.name} ${svc.summary} ${svc.id} ${proj?.name ?? ''} ${proj?.code ?? ''} ${svc.entryCheck.url} ${hostHaystack}`.toLowerCase()
      if (!haystack.includes(keyword)) return false
    }

    return true
  })
})

// 顶部汇总统计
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
    total: list.length,
    attention,
    entryFailed,
    totalInstances,
    unmapped: opsStore.unmappedHostProcesses.value.length,
  }
})

function handleDiscover() {
  void opsStore.discoverHostAssets()
}

// 选中状态与 URL ?service=<id> 双向同步
const selectedServiceId = ref<string>('')
const mobileSheetOpen = ref<boolean>(false)

function getQueryServiceId(): string {
  const raw = route.query.service
  return typeof raw === 'string' ? raw : ''
}

watch(
  () => route.query.service,
  (rawId) => {
    const qId = typeof rawId === 'string' ? rawId : ''
    if (qId && opsStore.serviceById(qId)) {
      selectedServiceId.value = qId
      if (!isDesktop.value) {
        mobileSheetOpen.value = true
      }
    } else if (!selectedServiceId.value && allServices.value.length > 0) {
      selectedServiceId.value = allServices.value[0]!.id
    }
  },
  { immediate: true },
)

const selectedService = computed<BusinessService | undefined>(() => {
  if (selectedServiceId.value) {
    const exact = opsStore.serviceById(selectedServiceId.value)
    if (exact) return exact
  }
  return filteredServices.value[0] ?? allServices.value[0]
})

const isSelectedOutsideFilter = computed(() => {
  if (!selectedService.value) return false
  return !filteredServices.value.some((s) => s.id === selectedService.value!.id)
})

function selectService(service: BusinessService) {
  selectedServiceId.value = service.id
  if (!isDesktop.value) {
    mobileSheetOpen.value = true
  }
  if (getQueryServiceId() !== service.id) {
    router.replace({
      query: {
        ...route.query,
        service: service.id,
      },
    })
  }
}

function handleSheetOpenChange(open: boolean) {
  mobileSheetOpen.value = open
}

const statusFilterOptions: Array<{
  value: 'all' | 'attention' | 'degraded' | 'down' | 'healthy'
  label: string
}> = [
  { value: 'all', label: '全部状态' },
  { value: 'attention', label: '异常 / 降级' },
  { value: 'degraded', label: '降级 / 告警' },
  { value: 'down', label: '中断 / 未知' },
  { value: 'healthy', label: '健康正常' },
]
</script>

<template>
  <div class="mx-auto flex w-full max-w-[1440px] flex-col gap-3">
    <!-- 紧凑页头 -->
    <header class="flex flex-wrap items-end justify-between gap-3 border-b border-[var(--ll-border-subtle)] pb-3">
      <div class="min-w-0">
        <div class="flex items-center gap-2">
          <Layers class="h-4 w-4 text-marker" />
          <h1 class="font-hand text-[18px] font-semibold tracking-tight text-ink">服务总览</h1>
          <Badge variant="secondary" size="xs">项目 → 服务 → 部署实例 → 服务器</Badge>
        </div>
        <p class="mt-1 text-xs text-ink-muted">
          按业务服务组织跨机部署，明确分离「实例运行态」与「入口可用性」；单实例退出不等于整项服务不可用。
        </p>
      </div>

      <!-- 紧凑状态读数条 + 从真机发现按钮 -->
      <div class="flex flex-wrap items-center gap-2">
        <Button
          size="xs"
          variant="outline"
          :disabled="opsStore.isDiscovering.value"
          title="从已接入主机扫描 Docker Compose、宝塔项目/站点与 Nginx 域名并同步到控制面"
          @click="handleDiscover"
        >
          <RefreshCw
            class="h-3 w-3"
            :class="opsStore.isDiscovering.value ? 'animate-spin' : ''"
          />
          <span>{{ opsStore.isDiscovering.value ? '发现同步中…' : '从真机发现 / 同步' }}</span>
        </Button>

        <div
          :class="
            isLooseleaf
              ? 'll-ink-shadow-sm flex items-center gap-1.5 rounded-[5px] border-[1.5px] border-[var(--ll-border)] bg-surface px-2.5 py-1 text-xs'
              : 'flex items-center gap-1.5 rounded-md border border-border bg-card px-2.5 py-1 text-xs'
          "
        >
          <span class="text-ink-muted">业务服务</span>
          <span class="font-mono-num font-semibold text-ink">{{ stats.total }}</span>
          <span class="text-ink-faint">/</span>
          <span class="font-mono-num text-[11px] text-ink-muted">{{ stats.totalInstances }} 实例</span>
        </div>
        <div
          class="flex items-center gap-1.5 px-2.5 py-1 text-xs"
          :class="[
            isLooseleaf ? 'll-ink-shadow-sm rounded-[5px] border-[1.5px]' : 'rounded-md border',
            stats.attention > 0
              ? 'border-[var(--ll-warn-border)] bg-status-warn-bg text-status-warn'
              : 'border-border bg-card text-ink-2',
          ]"
        >
          <span>需关注</span>
          <span class="font-mono-num font-semibold">{{ stats.attention }}</span>
        </div>
        <div
          class="flex items-center gap-1.5 px-2.5 py-1 text-xs"
          :class="[
            isLooseleaf ? 'll-ink-shadow-sm rounded-[5px] border-[1.5px]' : 'rounded-md border',
            stats.entryFailed > 0
              ? 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
              : 'border-border bg-card text-ink-2',
          ]"
        >
          <span>入口不可用</span>
          <span class="font-mono-num font-semibold">{{ stats.entryFailed }}</span>
        </div>
        <div
          v-if="stats.unmapped > 0"
          :class="
            isLooseleaf
              ? 'll-ink-shadow-sm flex items-center gap-1.5 rounded-[5px] border-[1.5px] border-dashed border-[var(--ll-border)] bg-paper-2/70 px-2.5 py-1 text-xs text-ink-2'
              : 'flex items-center gap-1.5 rounded-md border border-dashed border-border bg-muted/40 px-2.5 py-1 text-xs text-ink-2'
          "
        >
          <span>未归并同名进程</span>
          <span class="font-mono-num font-semibold text-ink">{{ stats.unmapped }}</span>
        </div>
      </div>
    </header>

    <!-- 空数据时直接呈现单栏简洁空态（避免右侧 460px 空白列） -->
    <template v-if="allServices.length === 0">
      <InkCard seed="services-empty-live" density="crisp" padding="md">
        <div class="flex flex-col items-center justify-center gap-2 py-8 text-center">
          <p class="font-hand text-sm font-semibold text-ink">当前暂无纳管业务服务</p>
          <p class="max-w-md text-xs text-ink-muted">
            控制面数据库尚未录入项目与业务服务映射；可点击下方按钮直接从真实主机自动发现 Compose 应用栈、工作池与宝塔项目。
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
      <UnmappedProcessesSection v-if="opsStore.unmappedHostProcesses.value.length > 0" />
    </template>

    <!-- 主体：桌面端中栏清单 + 右栏独立滚动详情；窄屏端单栏 + Sheet 抽屉 -->
    <div
      v-else
      class="grid grid-cols-1 items-start gap-4 lg:grid-cols-[minmax(0,1fr)_420px] xl:grid-cols-[minmax(0,1fr)_460px]"
    >
      <!-- 中栏：紧凑筛选 + 服务清单 + 底部未归并进程 -->
      <div class="flex min-w-0 flex-col gap-3">
        <!-- 紧凑筛选条 -->
        <InkCard seed="services-filter-bar" padding="xs" density="subtle">
          <div class="flex flex-col gap-2">
            <div class="flex flex-wrap items-center gap-2">
              <!-- 搜索框 -->
              <div class="relative min-w-[180px] flex-1">
                <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" />
                <Input
                  v-model="searchQuery"
                  size="sm"
                  placeholder="搜索服务名、项目、节点、容器或检查地址…"
                  class="pl-8"
                />
              </div>

              <!-- 项目筛选 -->
              <select
                v-model="projectFilter"
                aria-label="按项目筛选"
                class="ll-ink-shadow-sm h-7 rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-surface px-2 text-xs text-ink focus:border-[var(--ll-marker)] focus:outline-none"
              >
                <option value="all">全部项目 ({{ projects.length }})</option>
                <option v-for="proj in projects" :key="proj.id" :value="proj.id">
                  {{ proj.name }} ({{ proj.code }})
                </option>
              </select>

              <!-- 环境 / 层级筛选 -->
              <select
                v-model="envOrTierFilter"
                aria-label="按环境或层级筛选"
                class="ll-ink-shadow-sm h-7 rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-surface px-2 text-xs text-ink focus:border-[var(--ll-marker)] focus:outline-none"
              >
                <option value="all">全部环境与层级</option>
                <optgroup label="项目环境">
                  <option value="env:production">生产环境</option>
                  <option value="env:staging">预发环境</option>
                  <option value="env:shared-infra">基础设施</option>
                </optgroup>
                <optgroup label="服务层级">
                  <option value="tier:critical">核心业务</option>
                  <option value="tier:standard">标准服务</option>
                  <option value="tier:edge">边缘接入</option>
                  <option value="tier:batch">异步批处理</option>
                </optgroup>
              </select>

              <Button
                v-if="hasActiveFilters"
                variant="ghost"
                size="xs"
                @click="resetFilters"
              >
                <RotateCcw class="h-3 w-3" />
                <span>重置</span>
              </Button>
            </div>

            <!-- 状态快捷筛选胶囊 + 结果计数 -->
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex flex-wrap items-center gap-1.5">
                <button
                  v-for="opt in statusFilterOptions"
                  :key="opt.value"
                  type="button"
                  class="cursor-pointer rounded-md border px-2 py-0.5 text-[11px] font-medium transition-all"
                  :class="
                    statusFilter === opt.value
                      ? isLooseleaf
                        ? 'll-marker-highlight ll-ink-shadow-sm border-[1.5px] border-[var(--ll-border-strong)] font-semibold text-ink'
                        : 'border-primary bg-primary text-primary-foreground shadow-xs'
                      : 'border-transparent bg-paper-2/70 text-ink-muted hover:border-[var(--ll-border)] hover:text-ink'
                  "
                  @click="statusFilter = opt.value"
                >
                  {{ opt.label }}
                </button>
              </div>

              <span class="font-mono-num text-[11px] text-ink-muted">
                显示 {{ filteredServices.length }} / {{ allServices.length }} 项服务
              </span>
            </div>
          </div>
        </InkCard>

        <!-- 高密度服务清单 -->
        <div v-if="filteredServices.length > 0" class="flex flex-col gap-2">
          <InkCard
            v-for="svc in filteredServices"
            :key="svc.id"
            :seed="`svc-row-${svc.id}`"
            :status="getServiceCardStatus(svc)"
            :selected="selectedService?.id === svc.id"
            :stale="svc.runtimeRollupStatus === 'unknown'"
            interactive
            padding="sm"
            role="button"
            tabindex="0"
            @click="selectService(svc)"
            @keydown.enter.prevent="selectService(svc)"
            @keydown.space.prevent="selectService(svc)"
          >
            <div class="flex flex-col gap-2">
              <!-- 第一行：项目标签 + 服务名 + 层级 -->
              <div class="flex flex-wrap items-start justify-between gap-2">
                <div class="min-w-0 flex-1">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <Badge variant="default" size="xs">
                      {{ opsStore.projectById(svc.projectId)?.name ?? svc.projectId }}
                    </Badge>
                    <h2 class="font-hand truncate text-[14.5px] font-semibold text-ink">
                      {{ svc.name }}
                    </h2>
                    <Badge variant="outline" size="xs">{{ TIER_LABELS[svc.tier] }}</Badge>
                    <Badge
                      v-if="opsStore.projectById(svc.projectId)"
                      variant="secondary"
                      size="xs"
                    >
                      {{ ENV_LABELS[opsStore.projectById(svc.projectId)!.environment] }}
                    </Badge>
                  </div>
                  <p class="mt-0.5 truncate text-[11px] text-ink-muted">
                    {{ svc.summary }}
                  </p>
                </div>

                <!-- 右侧选中标签 -->
                <span
                  v-if="selectedService?.id === svc.id"
                  :class="
                    isLooseleaf
                      ? 'll-marker-highlight hidden shrink-0 rounded-[4px] border border-[var(--ll-border-strong)] px-1.5 py-0.5 text-[10px] font-semibold text-ink lg:inline-flex'
                      : 'hidden shrink-0 rounded-md border border-border bg-secondary px-1.5 py-0.5 text-[10px] font-medium text-foreground lg:inline-flex'
                  "
                >
                  详情已展开
                </span>
              </div>

              <!-- 第二行：跨机部署分布胶囊 -->
              <div class="flex flex-wrap items-center gap-1.5">
                <span class="text-[11px] text-ink-faint">部署分布：</span>
                <span
                  v-for="inst in svc.instances"
                  :key="inst.id"
                  class="inline-flex items-center gap-1 rounded-[4px] border border-ink-border-subtle bg-paper-2/75 px-1.5 py-0.5 text-[11px] text-ink-2"
                  :title="`${inst.hostId} · ${inst.targetObjectId} (${getInstanceStatusMeta(inst.status).label})`"
                >
                  <span
                    class="h-1.5 w-1.5 shrink-0 rounded-full"
                    :class="getInstanceStatusMeta(inst.status).dotClass"
                  />
                  <span>{{ getHostShortRegion(opsStore.serverById(inst.hostId)) }}</span>
                  <Container v-if="inst.runtimeType === 'docker'" class="h-3 w-3 text-ink-muted" />
                  <Boxes v-else-if="inst.runtimeType === 'bt-project'" class="h-3 w-3 text-ink-muted" />
                  <Globe v-else-if="inst.runtimeType === 'bt-site'" class="h-3 w-3 text-ink-muted" />
                  <Terminal v-else class="h-3 w-3 text-ink-muted" />
                  <span class="font-mono-num text-[10px] text-ink-muted">
                    {{ getRuntimeProviderMeta(inst).shortLabel }}
                  </span>
                </span>
              </div>

              <!-- 第三行：明确分离的「实例运行状态」与「入口检查状态」 -->
              <div class="grid grid-cols-1 gap-1.5 border-t border-ink-border-subtle pt-2 sm:grid-cols-2">
                <!-- 实例运行块 -->
                <div class="flex items-center justify-between gap-2 rounded-[4px] bg-paper-2/50 px-2 py-1">
                  <div class="flex min-w-0 items-center gap-1.5 text-[11px]">
                    <Server class="h-3 w-3 shrink-0 text-ink-muted" />
                    <span class="shrink-0 text-ink-muted">实例运行</span>
                    <span class="font-mono-num truncate font-medium text-ink">
                      {{ getRunningRatioText(svc) }}
                    </span>
                  </div>
                  <InkBadge
                    :status="getRollupMeta(svc.runtimeRollupStatus).badgeStatus"
                    :label="getRollupMeta(svc.runtimeRollupStatus).label"
                    size="xs"
                  />
                </div>

                <!-- 入口检查块 -->
                <div class="flex items-center justify-between gap-2 rounded-[4px] bg-paper-2/50 px-2 py-1">
                  <div class="flex min-w-0 items-center gap-1.5 text-[11px]">
                    <Activity class="h-3 w-3 shrink-0 text-ink-muted" />
                    <span class="shrink-0 text-ink-muted">入口检查</span>
                    <span class="font-mono-num truncate font-medium text-ink">
                      {{ getEntrySummaryText(svc.entryCheck) }}
                    </span>
                  </div>
                  <InkBadge
                    :status="getEntryCheckMeta(svc.entryCheck.status, svc.entryCheck).badgeStatus"
                    :label="getEntryCheckMeta(svc.entryCheck.status, svc.entryCheck).label"
                    size="xs"
                  />
                </div>
              </div>

              <!-- 差异提示句：实例降级但入口仍可用 / 实例健康但入口告警 -->
              <div
                v-if="svc.runtimeRollupStatus === 'degraded' && svc.entryCheck.status === 'ok'"
                class="text-[11px] text-status-ok"
              >
                ↳ 单实例异常未阻断服务：健康实例正承接流量，入口仍返回正常。
              </div>
              <div
                v-else-if="svc.runtimeRollupStatus === 'healthy' && svc.entryCheck.status === 'warn'"
                class="text-[11px] text-status-warn"
              >
                ↳ 实例运行健康，但入口检查触发告警：{{ svc.entryCheck.note }}
              </div>
            </div>
          </InkCard>
        </div>

        <!-- 空数据 / 筛选无结果占位 -->
        <InkCard
          v-else-if="allServices.length === 0"
          seed="services-empty-live"
          density="crisp"
          padding="md"
        >
          <div class="flex flex-col items-center justify-center gap-1.5 py-6 text-center">
            <p class="font-hand text-sm font-semibold text-ink">当前暂无纳管业务服务</p>
            <p class="text-[11px] text-ink-muted">
              控制面数据库尚未录入项目与业务服务映射；宿主机运行状态仍可在「服务器总览」与单机详情中实时查看。
            </p>
          </div>
        </InkCard>

        <InkCard v-else seed="services-empty-state" density="crisp" padding="md">
          <div class="flex flex-col items-center justify-center gap-2 py-6 text-center">
            <p class="font-hand text-sm font-semibold text-ink">没有符合当前筛选条件的业务服务</p>
            <p class="text-[11px] text-ink-muted">尝试放宽项目、状态筛选或清空搜索关键词。</p>
            <Button variant="outline" size="xs" @click="resetFilters">清空筛选条件</Button>
          </div>
        </InkCard>

        <!-- 页面底部独立区块：未归并的同名/独立主机进程 -->
        <UnmappedProcessesSection />
      </div>

      <!-- 宽屏右栏：固定且独立滚动的服务详情栏（绝不打断左栏筛选与滚动位置） -->
      <aside
        class="hidden lg:sticky lg:top-[calc(var(--sc-topbar-h,3rem)+0.75rem)] lg:block lg:max-h-[calc(100dvh-var(--sc-topbar-h,3rem)-1.75rem)] lg:overflow-y-auto lg:pr-0.5"
        aria-label="业务服务详情"
      >
        <InkCard
          v-if="selectedService"
          :seed="`svc-detail-shell-${selectedService.id}`"
          density="crisp"
          padding="md"
        >
          <ServiceDetailPanel
            :service="selectedService"
            :outside-filter="isSelectedOutsideFilter"
          />
        </InkCard>
      </aside>
    </div>

    <!-- 窄屏/移动端详情抽屉：关闭后列表与筛选保持原状 -->
    <Sheet
      :open="mobileSheetOpen && !isDesktop && Boolean(selectedService)"
      side="right"
      size="lg"
      :title="selectedService?.name ?? '服务详情'"
      :description="
        selectedService
          ? `${opsStore.projectById(selectedService.projectId)?.name ?? ''} · ${selectedService.instances.length} 个部署实例`
          : undefined
      "
      @update:open="handleSheetOpenChange"
    >
      <ServiceDetailPanel
        v-if="selectedService"
        :service="selectedService"
        :outside-filter="isSelectedOutsideFilter"
      />
    </Sheet>
  </div>
</template>
