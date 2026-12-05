<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  ArrowUpDown,
  Box,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  ChevronsDownUp,
  ChevronsUpDown,
  Download,
  FileCode2,
  FolderKanban,
  Globe,
  Layers,
  LayoutGrid,
  List,
  RotateCcw,
  Sparkles,
  Terminal,
} from 'lucide-vue-next'
import type { CollectorState, DockerContainer, ServerNode } from '@/types/domain'
import { useClaudeStore } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { InkCard } from '@/components/looseleaf'
import { Badge, Button, Input } from '@/components/ui'
import CollectorStatusNotice from './CollectorStatusNotice.vue'
import DockerComposeEditorSheet from './DockerComposeEditorSheet.vue'
import DockerContainerDrawer from './DockerContainerDrawer.vue'
import {
  focusFrameClass,
  formatFullLocalTime,
  formatMemoryMb,
  formatUptimeSince,
} from './hostFormat'

const props = defineProps<{
  host: ServerNode
  containers: DockerContainer[]
  collectorState?: CollectorState
  focusId: string | null
}>()

const opsStore = useOpsStore()
const claudeStore = useClaudeStore()

function diagnoseContainer(ctr: DockerContainer) {
  claudeStore.askWithScope(
    {
      type: 'host',
      targetId: props.host.id,
      label: props.host.name,
      sublabel: `Docker · ${ctr.name}`,
      routePath: `/hosts/${props.host.id}?tab=docker&focus=${encodeURIComponent(ctr.id)}`,
    },
    `请排查主机「${props.host.name}」(${props.host.id}) 上的 Docker 容器 ${ctr.name}（镜像：${ctr.image}，状态：${formatContainerState(ctr.state)}，健康：${ctr.health}，重启次数：${ctr.restarts}）。请先读取容器日志与配置详情，分析是否存在异常或隐患。`,
  )
}

function diagnoseDockerCard(card: DockerAppCard) {
  if (card.items.length === 1 && card.items[0]) {
    diagnoseContainer(card.items[0])
    return
  }
  const names = card.items.map((c) => `${c.name}(${c.state})`).join('、')
  claudeStore.askWithScope(
    {
      type: 'host',
      targetId: props.host.id,
      label: props.host.name,
      sublabel: `Docker · ${card.title}`,
      routePath: `/hosts/${props.host.id}?tab=docker`,
    },
    `请排查主机「${props.host.name}」(${props.host.id}) 上的 Docker 应用组「${card.title}」（容器：${names}，异常数：${card.abnormalCount}）。请先检查相关容器日志与 compose 配置并给出排查结论。`,
  )
}

type ContainerFilter = 'all' | 'running' | 'abnormal'
type SortMode = 'default' | 'mem_desc' | 'cpu_desc'
type ViewMode = 'cards' | 'list'
type GroupKind = 'compose' | 'standalone' | 'pool'

const REPLICA_NAME_RE = /^(.+?)([-_])(\d+)$/

const filter = ref<ContainerFilter>('all')
const onlyPublishedPorts = ref(false)
const sortMode = ref<SortMode>('default')
const keyword = ref('')
const viewMode = ref<ViewMode>('cards')

/**
 * 列表视图：显式记录用户对分组折叠/展开的操作，避免 10s 轮询刷新时丢失状态。
 * 未操作过的分组默认：工作池（pool）折叠，Compose 与独立容器展开。
 */
const groupCollapseOverrides = ref<Map<string, boolean>>(new Map())

/**
 * 卡片视图：记录工作池卡片是否展开内部滚动副本列表（默认折叠）。
 */
const expandedPoolCards = ref<Map<string, boolean>>(new Map())

// Slide-over drawers
const drawerOpen = ref(false)
const activeContainerName = ref<string | null>(null)
const composeEditorOpen = ref(false)
const editingComposeProject = ref<string | null>(null)

const activeContainer = computed<DockerContainer | null>(() => {
  if (!activeContainerName.value) return null
  return (
    props.containers.find(
      (c) => c.name === activeContainerName.value || c.id === activeContainerName.value,
    ) ?? null
  )
})

const isCollectorDegraded = computed(
  () => Boolean(props.collectorState && props.collectorState.status !== 'ok'),
)

const hasAnyMetrics = computed(() =>
  props.containers.some((c) => c.cpuPct !== null || c.memMb !== null),
)

const totalStats = computed(() => {
  let cpu = 0
  let memMb = 0
  let hasCpu = false
  let hasMem = false
  for (const c of props.containers) {
    if (c.cpuPct !== null && Number.isFinite(c.cpuPct)) {
      cpu += c.cpuPct
      hasCpu = true
    }
    if (c.memMb !== null && Number.isFinite(c.memMb)) {
      memMb += c.memMb
      hasMem = true
    }
  }
  return { cpu, memMb, hasCpu, hasMem }
})

function compareNamesNaturally(a: string, b: string): number {
  return a.localeCompare(b, undefined, { numeric: true, sensitivity: 'base' })
}

/**
 * 仅提取宿主机对外发布的端口并去重 IPv4/IPv6 成对条目（如 0.0.0.0:8990->8990/tcp + :::8990->8990/tcp -> :8990）。
 * 容器内部未发布端口（如 5432/tcp）留给详情抽屉，不在主视图制造噪音。
 */
function getPublishedPorts(rawPorts: string[]): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const raw of rawPorts) {
    const trimmed = raw.trim()
    const arrowIdx = trimmed.indexOf('->')
    if (arrowIdx === -1) continue

    const left = trimmed.slice(0, arrowIdx).trim()
    const lastColon = left.lastIndexOf(':')
    let hostAddr = ''
    let pubPort = left
    if (lastColon !== -1) {
      hostAddr = left.slice(0, lastColon).replace(/^\[|\]$/g, '')
      pubPort = left.slice(lastColon + 1)
    }

    const isWildcard = hostAddr === '' || hostAddr === '0.0.0.0' || hostAddr === '::'
    const label = isWildcard ? `:${pubPort}` : `${hostAddr}:${pubPort}`
    if (!seen.has(label)) {
      seen.add(label)
      out.push(label)
    }
  }
  return out
}

function splitImageTag(image: string): { repo: string; tag: string } {
  const withoutRegistry = image.replace(/^docker\.io\/(library\/)?/, '')
  const digestIdx = withoutRegistry.indexOf('@sha256:')
  if (digestIdx !== -1) {
    return {
      repo: withoutRegistry.slice(0, digestIdx),
      tag: 'sha256',
    }
  }
  const lastSlash = withoutRegistry.lastIndexOf('/')
  const lastColon = withoutRegistry.lastIndexOf(':')
  if (lastColon > lastSlash) {
    return {
      repo: withoutRegistry.slice(0, lastColon),
      tag: withoutRegistry.slice(lastColon + 1),
    }
  }
  return { repo: withoutRegistry, tag: '' }
}

const isAbnormal = (c: DockerContainer) =>
  c.state !== 'running' || c.health === 'unhealthy' || c.restarts >= 5

const abnormalCount = computed(() => props.containers.filter(isAbnormal).length)
const runningCount = computed(
  () => props.containers.filter((c) => c.state === 'running').length,
)
const publishedCount = computed(
  () => props.containers.filter((c) => getPublishedPorts(c.ports).length > 0).length,
)

interface ReplicaPoolMeta {
  key: string
  label: string
  image: string
}

/**
 * 在独立容器（无 composeProject）中自动识别编号工作池：
 * 名称匹配 /^(.+?)[-_](\d+)$/ 且同前缀 + 同镜像数量 >= 3（如 wk-browser-1..20）。
 */
const replicaPoolLookup = computed(() => {
  const buckets = new Map<
    string,
    { prefix: string; sep: string; image: string; ids: string[] }
  >()

  for (const c of props.containers) {
    if (c.composeProject?.trim()) continue
    const match = c.name.match(REPLICA_NAME_RE)
    if (!match) continue
    const prefix = match[1]
    const sep = match[2]
    const image = c.image.trim()
    const bucketKey = `${prefix}\0${image}`
    const existing = buckets.get(bucketKey)
    if (existing) {
      existing.ids.push(c.id)
    } else {
      buckets.set(bucketKey, { prefix, sep, image, ids: [c.id] })
    }
  }

  const byContainerId = new Map<string, ReplicaPoolMeta>()
  for (const bucket of buckets.values()) {
    if (bucket.ids.length < 3) continue
    const meta: ReplicaPoolMeta = {
      key: `pool:${bucket.prefix}::${bucket.image}`,
      label: `${bucket.prefix}${bucket.sep}*`,
      image: bucket.image,
    }
    for (const id of bucket.ids) {
      byContainerId.set(id, meta)
    }
  }
  return byContainerId
})

const hasAnyGroups = computed(
  () =>
    props.containers.some((c) => Boolean(c.composeProject?.trim())) ||
    replicaPoolLookup.value.size > 0,
)

const hasActiveSearch = computed(() => keyword.value.trim().length > 0)

function sortContainers(list: DockerContainer[]): DockerContainer[] {
  return [...list].sort((a, b) => {
    if (sortMode.value === 'mem_desc') {
      const diff = (b.memMb ?? -1) - (a.memMb ?? -1)
      if (diff !== 0) return diff
    } else if (sortMode.value === 'cpu_desc') {
      const diff = (b.cpuPct ?? -1) - (a.cpuPct ?? -1)
      if (diff !== 0) return diff
    }
    return compareNamesNaturally(a.name, b.name)
  })
}

const filteredContainers = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  const matched = props.containers.filter((c) => {
    if (filter.value === 'abnormal' && !isAbnormal(c)) return false
    if (filter.value === 'running' && c.state !== 'running') return false
    if (onlyPublishedPorts.value && getPublishedPorts(c.ports).length === 0) return false
    if (kw) {
      return (
        c.name.toLowerCase().includes(kw) ||
        c.composeProject.toLowerCase().includes(kw) ||
        (c.composeService ?? '').toLowerCase().includes(kw) ||
        c.image.toLowerCase().includes(kw) ||
        c.ports.some((p) => p.toLowerCase().includes(kw))
      )
    }
    return true
  })
  return sortContainers(matched)
})

function buildAggregateStats(items: DockerContainer[]) {
  const seenPorts = new Set<string>()
  const ports: string[] = []
  let totalMemMb = 0
  let memCount = 0
  let totalCpuPct = 0
  let hasCpu = false
  let running = 0
  let abnormal = 0
  let oldestRunningTs = Number.POSITIVE_INFINITY
  let oldestRunningRaw = ''
  let fallbackStartedAt = ''

  for (const c of items) {
    for (const p of getPublishedPorts(c.ports)) {
      if (!seenPorts.has(p)) {
        seenPorts.add(p)
        ports.push(p)
      }
    }
    if (c.memMb !== null && Number.isFinite(c.memMb)) {
      totalMemMb += c.memMb
      memCount += 1
    }
    if (c.cpuPct !== null && Number.isFinite(c.cpuPct)) {
      totalCpuPct += c.cpuPct
      hasCpu = true
    }
    if (c.state === 'running') {
      running += 1
      if (c.startedAt) {
        const ts = Date.parse(c.startedAt)
        if (Number.isFinite(ts) && ts < oldestRunningTs) {
          oldestRunningTs = ts
          oldestRunningRaw = c.startedAt
        } else if (!oldestRunningRaw) {
          oldestRunningRaw = c.startedAt
        }
      }
    }
    if (!fallbackStartedAt && c.startedAt) {
      fallbackStartedAt = c.startedAt
    }
    if (isAbnormal(c)) {
      abnormal += 1
    }
  }

  return {
    ports,
    totalMemMb,
    hasMem: memCount > 0,
    avgMemMb: memCount > 0 ? totalMemMb / memCount : null,
    totalCpuPct,
    hasCpu,
    runningCount: running,
    abnormalCount: abnormal,
    oldestStartedAt: oldestRunningRaw || fallbackStartedAt,
  }
}

/* ============================================================================
 * 1. 卡片视图数据结构（Compose 栈卡 + 独立容器卡 + 工作池聚合卡）
 * ========================================================================== */

interface DockerAppCard {
  key: string
  kind: GroupKind
  title: string
  composeProject: string
  titleMeta: string
  workdir: string
  imageLabel: string
  ports: string[]
  totalMemMb: number
  hasMem: boolean
  avgMemMb: number | null
  totalCpuPct: number
  hasCpu: boolean
  runningCount: number
  abnormalCount: number
  oldestStartedAt: string
  items: DockerContainer[]
}

const appCards = computed<DockerAppCard[]>(() => {
  const composeMap = new Map<string, DockerContainer[]>()
  const standaloneItems: DockerContainer[] = []
  const poolMap = new Map<string, { meta: ReplicaPoolMeta; items: DockerContainer[] }>()

  for (const c of filteredContainers.value) {
    const project = c.composeProject?.trim()
    if (project) {
      const list = composeMap.get(project)
      if (list) list.push(c)
      else composeMap.set(project, [c])
      continue
    }

    const pool = replicaPoolLookup.value.get(c.id)
    if (pool) {
      const entry = poolMap.get(pool.key)
      if (entry) entry.items.push(c)
      else poolMap.set(pool.key, { meta: pool, items: [c] })
      continue
    }

    standaloneItems.push(c)
  }

  const cards: DockerAppCard[] = []

  // Compose 栈卡片（1 卡 / composeProject）
  for (const [project, rawItems] of composeMap.entries()) {
    const items = sortContainers(rawItems)
    const stats = buildAggregateStats(items)
    const workdir = items.find((c) => c.composeWorkdir)?.composeWorkdir ?? ''
    const single = items.length === 1 ? items[0] : undefined
    const useContainerTitle =
      Boolean(single) && single!.name.toLowerCase() !== project.toLowerCase()

    cards.push({
      key: `compose:${project}`,
      kind: 'compose',
      title: useContainerTitle ? single!.name : project,
      composeProject: project,
      titleMeta: useContainerTitle ? project : '',
      workdir,
      imageLabel: '',
      ...stats,
      items,
    })
  }

  // 独立容器卡片（1 卡 / 容器）
  for (const c of standaloneItems) {
    const items = [c]
    const stats = buildAggregateStats(items)
    const img = splitImageTag(c.image)
    cards.push({
      key: `standalone:${c.id}`,
      kind: 'standalone',
      title: c.name,
      composeProject: '',
      titleMeta: '',
      workdir: '',
      imageLabel: img.tag ? `${img.repo}:${img.tag}` : img.repo,
      ...stats,
      items,
    })
  }

  // 工作池聚合卡片（1 卡 / 编号副本池）
  for (const entry of poolMap.values()) {
    const items = sortContainers(entry.items)
    const stats = buildAggregateStats(items)
    const img = splitImageTag(entry.meta.image)
    cards.push({
      key: entry.meta.key,
      kind: 'pool',
      title: entry.meta.label,
      composeProject: '',
      titleMeta: '',
      workdir: '',
      imageLabel: img.tag ? `${img.repo}:${img.tag}` : img.repo,
      ...stats,
      items,
    })
  }

  const kindRank: Record<GroupKind, number> = {
    compose: 0,
    standalone: 1,
    pool: 2,
  }

  return cards.sort((a, b) => {
    if (sortMode.value === 'mem_desc') {
      const diff = (b.hasMem ? b.totalMemMb : -1) - (a.hasMem ? a.totalMemMb : -1)
      if (diff !== 0) return diff
      return compareNamesNaturally(a.title, b.title)
    }
    if (sortMode.value === 'cpu_desc') {
      const diff = (b.hasCpu ? b.totalCpuPct : -1) - (a.hasCpu ? a.totalCpuPct : -1)
      if (diff !== 0) return diff
      return compareNamesNaturally(a.title, b.title)
    }
    // default: 异常优先 -> Compose -> 独立容器 -> 工作池，组内自然字母序
    const abDiff = (a.abnormalCount > 0 ? 0 : 1) - (b.abnormalCount > 0 ? 0 : 1)
    if (abDiff !== 0) return abDiff
    const rankDiff = kindRank[a.kind] - kindRank[b.kind]
    if (rankDiff !== 0) return rankDiff
    return compareNamesNaturally(a.title, b.title)
  })
})

function isPoolCardExpanded(card: DockerAppCard): boolean {
  if (hasActiveSearch.value) return true
  return expandedPoolCards.value.get(card.key) ?? false
}

function togglePoolCardExpand(card: DockerAppCard) {
  const next = new Map(expandedPoolCards.value)
  next.set(card.key, !isPoolCardExpanded(card))
  expandedPoolCards.value = next
}

function cardStatusDotClass(card: DockerAppCard): string {
  if (card.items.some((c) => c.state !== 'running' && c.state !== 'restarting' && c.state !== 'paused')) {
    return 'bg-status-danger'
  }
  if (card.items.some((c) => c.health === 'unhealthy' || c.restarts >= 5)) {
    return 'bg-status-danger'
  }
  if (
    card.items.some(
      (c) => c.state === 'restarting' || c.state === 'paused' || c.health === 'starting',
    )
  ) {
    return 'bg-status-warn'
  }
  return 'bg-status-ok'
}

function cardHasFocus(card: DockerAppCard): boolean {
  if (!props.focusId) return false
  return card.items.some((c) => c.id === props.focusId || c.name === props.focusId)
}

/* ============================================================================
 * 2. 列表视图数据结构（保留 Phase 7.1 紧凑分组表）
 * ========================================================================== */

interface ContainerGroup {
  key: string
  kind: GroupKind
  label: string
  subtitle: string
  workdir: string
  ports: string[]
  totalMemMb: number
  hasMem: boolean
  totalCpuPct: number
  hasCpu: boolean
  abnormalCount: number
  items: DockerContainer[]
}

function getGroupKeyForContainer(c: DockerContainer): string {
  const project = c.composeProject?.trim()
  if (project) return `compose:${project}`
  const pool = replicaPoolLookup.value.get(c.id)
  if (pool) return pool.key
  return '__standalone__'
}

const groupedContainers = computed<ContainerGroup[]>(() => {
  const composeMap = new Map<string, DockerContainer[]>()
  const standaloneItems: DockerContainer[] = []
  const poolMap = new Map<string, { meta: ReplicaPoolMeta; items: DockerContainer[] }>()

  for (const c of filteredContainers.value) {
    const project = c.composeProject?.trim()
    if (project) {
      const list = composeMap.get(project)
      if (list) list.push(c)
      else composeMap.set(project, [c])
      continue
    }

    const pool = replicaPoolLookup.value.get(c.id)
    if (pool) {
      const entry = poolMap.get(pool.key)
      if (entry) entry.items.push(c)
      else poolMap.set(pool.key, { meta: pool, items: [c] })
      continue
    }

    standaloneItems.push(c)
  }

  const groups: ContainerGroup[] = []

  const composeKeys = Array.from(composeMap.keys()).sort(compareNamesNaturally)
  for (const project of composeKeys) {
    const items = sortContainers(composeMap.get(project) ?? [])
    const workdir = items.find((c) => c.composeWorkdir)?.composeWorkdir ?? ''
    const stats = buildAggregateStats(items)
    groups.push({
      key: `compose:${project}`,
      kind: 'compose',
      label: project,
      subtitle: workdir,
      workdir,
      ports: stats.ports,
      totalMemMb: stats.totalMemMb,
      hasMem: stats.hasMem,
      totalCpuPct: stats.totalCpuPct,
      hasCpu: stats.hasCpu,
      abnormalCount: stats.abnormalCount,
      items,
    })
  }

  if (standaloneItems.length > 0) {
    const items = sortContainers(standaloneItems)
    const stats = buildAggregateStats(items)
    groups.push({
      key: '__standalone__',
      kind: 'standalone',
      label: '独立容器',
      subtitle: '',
      workdir: '',
      ports: stats.ports,
      totalMemMb: stats.totalMemMb,
      hasMem: stats.hasMem,
      totalCpuPct: stats.totalCpuPct,
      hasCpu: stats.hasCpu,
      abnormalCount: stats.abnormalCount,
      items,
    })
  }

  const poolEntries = Array.from(poolMap.values()).sort((a, b) =>
    compareNamesNaturally(a.meta.label, b.meta.label),
  )
  for (const entry of poolEntries) {
    const items = sortContainers(entry.items)
    const stats = buildAggregateStats(items)
    const img = splitImageTag(entry.meta.image)
    const subtitle = img.tag ? `${img.repo}:${img.tag}` : img.repo
    groups.push({
      key: entry.meta.key,
      kind: 'pool',
      label: entry.meta.label,
      subtitle,
      workdir: '',
      ports: stats.ports,
      totalMemMb: stats.totalMemMb,
      hasMem: stats.hasMem,
      totalCpuPct: stats.totalCpuPct,
      hasCpu: stats.hasCpu,
      abnormalCount: stats.abnormalCount,
      items,
    })
  }

  return groups
})

function isGroupCollapsed(group: ContainerGroup): boolean {
  if (hasActiveSearch.value) return false
  const override = groupCollapseOverrides.value.get(group.key)
  if (override !== undefined) return override
  return group.kind === 'pool'
}

const allGroupsCollapsed = computed(
  () =>
    groupedContainers.value.length > 0 &&
    groupedContainers.value.every((g) => isGroupCollapsed(g)),
)

function toggleGroupCollapse(group: ContainerGroup) {
  const next = new Map(groupCollapseOverrides.value)
  next.set(group.key, !isGroupCollapsed(group))
  groupCollapseOverrides.value = next
}

function toggleAllGroups() {
  const targetCollapsed = !allGroupsCollapsed.value
  const next = new Map(groupCollapseOverrides.value)
  for (const g of groupedContainers.value) {
    next.set(g.key, targetCollapsed)
  }
  groupCollapseOverrides.value = next
}

const renderedListGroups = computed<ContainerGroup[]>(() => {
  if (hasAnyGroups.value) {
    return groupedContainers.value
  }
  return [
    {
      key: '__all__',
      kind: 'standalone',
      label: '',
      subtitle: '',
      workdir: '',
      ports: [],
      totalMemMb: 0,
      hasMem: false,
      totalCpuPct: 0,
      hasCpu: false,
      abnormalCount: 0,
      items: filteredContainers.value,
    },
  ]
})

watch(
  () => props.focusId,
  (id) => {
    if (!id) return
    const target = props.containers.find((c) => c.id === id || c.name === id)
    if (target) {
      filter.value = 'all'
      onlyPublishedPorts.value = false
      keyword.value = ''

      const groupKey = getGroupKeyForContainer(target)
      const nextList = new Map(groupCollapseOverrides.value)
      nextList.set(groupKey, false)
      groupCollapseOverrides.value = nextList

      const pool = replicaPoolLookup.value.get(target.id)
      if (pool) {
        const nextPools = new Map(expandedPoolCards.value)
        nextPools.set(pool.key, true)
        expandedPoolCards.value = nextPools
      }
    }
  },
  { immediate: true },
)

function formatContainerState(state: string): string {
  switch (state.toLowerCase()) {
    case 'running':
      return '运行中'
    case 'exited':
      return '已退出'
    case 'restarting':
      return '重启中'
    case 'dead':
      return '已终止'
    case 'created':
      return '已创建'
    case 'paused':
      return '已暂停'
    default:
      return state
  }
}

function statusDotClass(c: DockerContainer): string {
  if (c.state === 'running') {
    if (c.health === 'unhealthy') return 'bg-status-danger'
    if (c.health === 'starting') return 'bg-status-warn'
    return 'bg-status-ok'
  }
  if (c.state === 'restarting' || c.state === 'paused') return 'bg-status-warn'
  return 'bg-status-danger'
}

function openContainerDrawer(c: DockerContainer) {
  activeContainerName.value = c.name
  drawerOpen.value = true
}

function openComposeEditor(project: string) {
  editingComposeProject.value = project
  composeEditorOpen.value = true
}

function requestDockerAction(
  c: DockerContainer,
  verb: 'restart' | 'update',
) {
  opsStore.requestDockerAction(props.host.id, c.id, verb)
}

function requestComposeAction(
  project: string,
  workdir: string,
  verb: 'restart' | 'update',
) {
  if (!project) return
  opsStore.requestComposeAction(props.host.id, project, verb, workdir || undefined)
}
</script>

<template>
  <div class="space-y-3">
    <CollectorStatusNotice
      v-if="isCollectorDegraded"
      :state="collectorState"
      label="Docker 容器"
    />

    <InkCard
      v-if="containers.length === 0 && !isCollectorDegraded"
      :seed="`docker-none-${host.id}`"
      padding="md"
    >
      <div class="flex items-center gap-2 text-xs text-ink-muted">
        <Box class="h-4 w-4 text-ink-faint" />
        <span class="font-hand text-[13.5px] font-semibold text-ink-2">
          当前主机未检测到运行或历史 Docker 容器
        </span>
      </div>
    </InkCard>

    <template v-else-if="containers.length > 0">
      <!-- 简洁单行控制与汇总条 -->
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-1.5">
          <!-- 实时汇总胶囊 -->
          <span
            class="font-mono-num inline-flex h-7 items-center gap-1.5 rounded-md border border-border bg-muted/40 px-2.5 text-[11.5px] text-ink-2"
          >
            <span
              class="h-1.5 w-1.5 shrink-0 rounded-full"
              :class="abnormalCount > 0 ? 'bg-status-danger' : 'bg-status-ok'"
            />
            <span class="font-medium text-ink">
              {{
                runningCount === containers.length
                  ? `${runningCount} 运行中`
                  : `${runningCount}/${containers.length} 运行中`
              }}
            </span>
            <template v-if="totalStats.hasMem">
              <span class="text-ink-faint">·</span>
              <span class="font-medium text-ink">{{ formatMemoryMb(totalStats.memMb) }}</span>
            </template>
            <template v-if="totalStats.hasCpu && totalStats.cpu >= 0.5">
              <span class="text-ink-faint">·</span>
              <span>CPU {{ totalStats.cpu.toFixed(1) }}%</span>
            </template>
          </span>

          <!-- 仅存在异常容器或手动切换时展示状态过滤胶囊 -->
          <template v-if="abnormalCount > 0 || filter !== 'all'">
            <Button
              size="xs"
              class="h-7"
              :variant="filter === 'all' ? 'default' : 'outline'"
              @click="filter = 'all'"
            >
              全部 ({{ containers.length }})
            </Button>
            <Button
              size="xs"
              class="h-7"
              :variant="filter === 'running' ? 'default' : 'outline'"
              @click="filter = 'running'"
            >
              运行中 ({{ runningCount }})
            </Button>
            <Button
              v-if="abnormalCount > 0 || filter === 'abnormal'"
              size="xs"
              class="h-7"
              :variant="filter === 'abnormal' ? 'destructive' : 'destructive-outline'"
              @click="filter = 'abnormal'"
            >
              异常 ({{ abnormalCount }})
            </Button>
          </template>
        </div>

        <div class="flex flex-wrap items-center gap-1.5">
          <!-- 搜索框 -->
          <div class="w-40 sm:w-44 lg:w-48">
            <Input
              v-model="keyword"
              size="sm"
              placeholder="搜索容器、镜像或端口…"
            />
          </div>

          <!-- 仅对外端口筛选胶囊 -->
          <button
            type="button"
            class="inline-flex h-7 cursor-pointer items-center gap-1 rounded-md border px-2 text-[11px] font-medium whitespace-nowrap transition-colors"
            :class="
              onlyPublishedPorts
                ? 'border-primary bg-secondary text-foreground'
                : 'border-border bg-card text-muted-foreground hover:bg-accent hover:text-foreground'
            "
            @click="onlyPublishedPorts = !onlyPublishedPorts"
          >
            <Globe class="h-3 w-3 shrink-0" />
            <span>仅对外端口</span>
            <span class="font-mono-num">({{ publishedCount }})</span>
          </button>

          <!-- 排序选择 -->
          <label
            v-if="hasAnyMetrics"
            class="inline-flex items-center gap-1 text-xs text-ink-muted"
          >
            <ArrowUpDown class="h-3 w-3 shrink-0" />
            <select
              v-model="sortMode"
              aria-label="容器排序方式"
              class="h-7 rounded-md border border-border bg-card px-2 text-[11.5px] text-foreground focus:border-ring focus:outline-none"
            >
              <option value="default">默认</option>
              <option value="mem_desc">内存↓</option>
              <option value="cpu_desc">CPU↓</option>
            </select>
          </label>

          <!-- 卡片 / 列表视图切换 -->
          <div
            role="group"
            aria-label="容器视图切换"
            class="inline-flex h-7 items-center rounded-md border border-border bg-muted/40 p-0.5"
          >
            <button
              type="button"
              class="inline-flex h-5.5 cursor-pointer items-center gap-1 rounded px-2 text-[11px] font-medium whitespace-nowrap transition-colors"
              :class="
                viewMode === 'cards'
                  ? 'bg-card text-foreground shadow-xs'
                  : 'text-muted-foreground hover:text-foreground'
              "
              @click="viewMode = 'cards'"
            >
              <LayoutGrid class="h-3 w-3" />
              卡片
            </button>
            <button
              type="button"
              class="inline-flex h-5.5 cursor-pointer items-center gap-1 rounded px-2 text-[11px] font-medium whitespace-nowrap transition-colors"
              :class="
                viewMode === 'list'
                  ? 'bg-card text-foreground shadow-xs'
                  : 'text-muted-foreground hover:text-foreground'
              "
              @click="viewMode = 'list'"
            >
              <List class="h-3 w-3" />
              列表
            </button>
          </div>

          <!-- 全部折叠 / 全部展开（仅列表分组视图展示） -->
          <Button
            v-if="viewMode === 'list' && hasAnyGroups && groupedContainers.length > 0 && !hasActiveSearch"
            size="icon-sm"
            variant="outline"
            :title="allGroupsCollapsed ? '全部展开分组' : '全部折叠分组'"
            :aria-label="allGroupsCollapsed ? '全部展开分组' : '全部折叠分组'"
            @click="toggleAllGroups"
          >
            <ChevronsUpDown v-if="allGroupsCollapsed" class="h-3.5 w-3.5" />
            <ChevronsDownUp v-else class="h-3.5 w-3.5" />
          </Button>
        </div>
      </div>

      <InkCard
        v-if="filteredContainers.length === 0"
        :seed="`docker-filter-empty-${host.id}`"
        padding="md"
      >
        <p class="font-hand text-sm font-semibold text-ink-2">当前筛选条件下无匹配容器</p>
      </InkCard>

      <!-- ================================================================
           默认视图：多列逻辑应用/栈卡片栅格
           ================================================================ -->
      <div
        v-else-if="viewMode === 'cards'"
        class="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3"
      >
        <InkCard
          v-for="card in appCards"
          :key="card.key"
          :seed="`docker-card-${host.id}-${card.key}`"
          density="crisp"
          padding="none"
          :selected="cardHasFocus(card)"
          :status="card.abnormalCount > 0 ? 'danger' : 'none'"
          class="flex h-full flex-col [&>div:last-child]:flex [&>div:last-child]:h-full [&>div:last-child]:flex-1 [&>div:last-child]:flex-col"
        >
          <div class="flex flex-1 flex-col gap-2.5 p-3">
            <!-- Layer 1: Header（状态点 + 标题 + 类型计数 + 右侧对外端口） -->
            <div class="flex items-start justify-between gap-2">
              <div class="min-w-0 flex-1 space-y-1">
                <div class="flex min-w-0 items-center gap-1.5">
                  <span
                    class="h-2 w-2 shrink-0 rounded-full"
                    :class="cardStatusDotClass(card)"
                  />
                  <h3
                    class="font-mono-num truncate text-[13.5px] font-semibold text-ink"
                    :title="card.title"
                  >
                    {{ card.title }}
                  </h3>
                  <span
                    v-if="card.titleMeta"
                    class="font-mono-num shrink-0 rounded border border-border/80 bg-muted/40 px-1 py-0.5 text-[10px] leading-none text-ink-muted"
                    :title="`Compose 项目：${card.titleMeta}`"
                  >
                    {{ card.titleMeta }}
                  </span>
                </div>

                <div class="flex flex-wrap items-center gap-1">
                  <span
                    class="font-mono-num inline-flex items-center gap-1 rounded border px-1.5 py-0.5 text-[10px] font-medium leading-none"
                    :class="
                      card.kind === 'compose'
                        ? 'border-[var(--ds-blue-400)] bg-[var(--ds-blue-100)] text-[var(--ds-blue-900)]'
                        : card.kind === 'pool'
                          ? 'border-[var(--ds-teal-400)] bg-[var(--ds-teal-100)] text-[var(--ds-teal-900)]'
                          : 'border-[var(--ds-purple-400)] bg-[var(--ds-purple-100)] text-[var(--ds-purple-900)]'
                    "
                  >
                    <FolderKanban v-if="card.kind === 'compose'" class="h-2.5 w-2.5 shrink-0" />
                    <Layers v-else-if="card.kind === 'pool'" class="h-2.5 w-2.5 shrink-0" />
                    <Box v-else class="h-2.5 w-2.5 shrink-0" />
                    <template v-if="card.kind === 'compose'">
                      Compose · {{ card.runningCount }}/{{ card.items.length }}
                    </template>
                    <template v-else-if="card.kind === 'pool'">
                      工作池 · {{ card.runningCount }}/{{ card.items.length }}
                    </template>
                    <template v-else>独立</template>
                  </span>
                  <Badge
                    v-if="card.abnormalCount > 0"
                    variant="danger"
                    size="xs"
                    mono
                  >
                    异常 {{ card.abnormalCount }}
                  </Badge>
                </div>
              </div>

              <!-- 对外发布端口（最多 3 个 + +N） -->
              <div
                v-if="card.ports.length > 0"
                class="flex max-w-[46%] shrink-0 flex-wrap items-center justify-end gap-1"
              >
                <span
                  v-for="p in card.ports.slice(0, 3)"
                  :key="p"
                  class="font-mono-num rounded border border-[var(--ds-blue-400)] bg-[var(--ds-blue-100)] px-1.5 py-0.5 text-[10.5px] font-semibold leading-none text-[var(--ds-blue-900)]"
                >
                  {{ p }}
                </span>
                <span
                  v-if="card.ports.length > 3"
                  class="font-mono-num text-[10px] text-ink-muted"
                >
                  +{{ card.ports.length - 3 }}
                </span>
              </div>
            </div>

            <!-- Layer 2: Metrics Strip（总内存 + CPU + 运行时长 + Compose 工作目录） -->
            <div class="space-y-0.5">
              <div class="font-mono-num flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-[11px]">
                <span
                  :class="
                    card.hasMem && card.totalMemMb >= 2048
                      ? 'font-semibold text-status-warn'
                      : card.hasMem
                        ? 'font-medium text-ink'
                        : 'text-ink-faint'
                  "
                >
                  {{ card.hasMem ? formatMemoryMb(card.totalMemMb) : '—' }}
                </span>
                <span class="text-ink-faint">·</span>
                <span
                  :class="
                    card.hasCpu && card.totalCpuPct >= 50
                      ? 'font-semibold text-status-warn'
                      : card.hasCpu && card.totalCpuPct >= 1
                        ? 'text-ink-2'
                        : 'text-ink-faint'
                  "
                >
                  CPU {{ card.hasCpu ? `${card.totalCpuPct.toFixed(1)}%` : '—' }}
                </span>
                <span class="text-ink-faint">·</span>
                <span
                  class="text-ink-muted"
                  :title="formatFullLocalTime(card.oldestStartedAt)"
                >
                  {{
                    card.runningCount > 0 && card.oldestStartedAt
                      ? `运行 ${formatUptimeSince(card.oldestStartedAt)}`
                      : card.items[0]?.state || '未运行'
                  }}
                </span>
              </div>

              <div
                v-if="card.kind === 'compose' && card.workdir"
                class="font-mono-num truncate text-[10.5px] text-ink-faint"
                :title="card.workdir"
              >
                {{ card.workdir }}
              </div>
            </div>

            <!-- Layer 3: Inner Container Micro-List（flex-1 撑开对齐底部） -->
            <div class="min-h-0 flex-1">
              <!-- 3A. Compose 栈内容器微列表 -->
              <div
                v-if="card.kind === 'compose'"
                class="space-y-0.5 rounded-md border border-border/60 bg-muted/20 p-1"
              >
                <button
                  v-for="ctr in card.items"
                  :key="ctr.id"
                  type="button"
                  :data-focus-id="ctr.id"
                  class="flex w-full cursor-pointer items-center justify-between gap-2 rounded px-1.5 py-1 text-left transition-colors hover:bg-muted/60"
                  :class="[
                    ctr.state !== 'running' ? 'opacity-75' : '',
                    focusFrameClass(focusId === ctr.id || focusId === ctr.name),
                  ]"
                  @click="openContainerDrawer(ctr)"
                >
                  <div class="flex min-w-0 items-center gap-1.5">
                    <span
                      class="h-1.5 w-1.5 shrink-0 rounded-full"
                      :class="statusDotClass(ctr)"
                    />
                    <span
                      class="font-mono-num truncate text-[11.5px] font-medium text-ink"
                      :title="`${ctr.name} · ${ctr.image}`"
                    >
                      {{ ctr.name }}
                    </span>
                    <span
                      v-if="splitImageTag(ctr.image).tag"
                      class="font-mono-num hidden shrink-0 text-[10px] text-ink-faint sm:inline"
                    >
                      :{{ splitImageTag(ctr.image).tag }}
                    </span>
                    <Badge
                      v-if="ctr.restarts > 0"
                      :variant="ctr.restarts >= 5 ? 'danger' : 'warn'"
                      size="xs"
                      mono
                    >
                      ↺{{ ctr.restarts }}
                    </Badge>
                  </div>

                  <span
                    class="font-mono-num shrink-0 text-[11px]"
                    :class="
                      ctr.memMb !== null && ctr.memMb >= 1024
                        ? 'font-semibold text-status-warn'
                        : ctr.memMb !== null
                          ? 'text-ink-2'
                          : 'text-ink-faint'
                    "
                  >
                    {{ ctr.memMb !== null ? formatMemoryMb(ctr.memMb) : '—' }}
                  </span>
                </button>
              </div>

              <!-- 3B. 独立容器精简详情块 -->
              <button
                v-else-if="card.kind === 'standalone' && card.items[0]"
                type="button"
                :data-focus-id="card.items[0].id"
                class="flex w-full cursor-pointer flex-col gap-1 rounded-md border border-border/60 bg-muted/20 px-2.5 py-2 text-left transition-colors hover:bg-muted/55"
                :class="focusFrameClass(focusId === card.items[0].id || focusId === card.items[0].name)"
                @click="openContainerDrawer(card.items[0])"
              >
                <div class="flex min-w-0 items-center gap-1.5" :title="card.items[0].image">
                  <span class="font-mono-num truncate text-[11.5px] font-medium text-ink-2">
                    {{ splitImageTag(card.items[0].image).repo }}
                  </span>
                  <span
                    v-if="splitImageTag(card.items[0].image).tag"
                    class="font-mono-num shrink-0 rounded border border-border bg-card px-1 py-0.5 text-[10px] leading-none text-ink-muted"
                  >
                    :{{ splitImageTag(card.items[0].image).tag }}
                  </span>
                </div>
                <div class="flex items-center justify-between gap-2 text-[10.5px] text-ink-faint">
                  <span>点击查看实时日志与配置</span>
                  <Badge
                    v-if="card.items[0].restarts > 0"
                    :variant="card.items[0].restarts >= 5 ? 'danger' : 'warn'"
                    size="xs"
                    mono
                  >
                    重启 {{ card.items[0].restarts }}
                  </Badge>
                </div>
              </button>

              <!-- 3C. 工作池聚合卡（默认摘要块，展开后内部可滚动） -->
              <template v-else-if="card.kind === 'pool'">
                <div
                  v-if="!isPoolCardExpanded(card)"
                  class="cursor-pointer space-y-1 rounded-md border border-border/60 bg-muted/20 px-2.5 py-2 text-[11.5px] transition-colors hover:bg-muted/45"
                  @click="togglePoolCardExpand(card)"
                >
                  <div class="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-ink-2">
                    <span class="font-mono-num font-medium text-ink">
                      {{ card.items.length }} 个副本
                    </span>
                    <span class="text-ink-faint">·</span>
                    <span
                      class="font-mono-num min-w-0 truncate text-[11px] text-ink-muted"
                      :title="card.imageLabel"
                    >
                      镜像 {{ card.imageLabel }}
                    </span>
                  </div>
                  <div class="font-mono-num flex flex-wrap items-center gap-x-1.5 text-[11px] text-ink-muted">
                    <span v-if="card.avgMemMb !== null">
                      均值 {{ formatMemoryMb(card.avgMemMb) }}/个
                    </span>
                    <span v-if="card.avgMemMb !== null" class="text-ink-faint">·</span>
                    <span
                      :class="card.abnormalCount > 0 ? 'font-medium text-status-danger' : 'text-ink-muted'"
                    >
                      {{
                        card.abnormalCount > 0
                          ? `${card.abnormalCount} 个异常`
                          : '全部运行正常'
                      }}
                    </span>
                  </div>
                </div>

                <div
                  v-else
                  class="max-h-52 space-y-0.5 overflow-y-auto rounded-md border border-border/60 bg-muted/20 p-1"
                >
                  <button
                    v-for="ctr in card.items"
                    :key="ctr.id"
                    type="button"
                    :data-focus-id="ctr.id"
                    class="flex w-full cursor-pointer items-center justify-between gap-2 rounded px-1.5 py-1 text-left transition-colors hover:bg-muted/60"
                    :class="[
                      ctr.state !== 'running' ? 'opacity-75' : '',
                      focusFrameClass(focusId === ctr.id || focusId === ctr.name),
                    ]"
                    @click="openContainerDrawer(ctr)"
                  >
                    <div class="flex min-w-0 items-center gap-1.5">
                      <span
                        class="h-1.5 w-1.5 shrink-0 rounded-full"
                        :class="statusDotClass(ctr)"
                      />
                      <span
                        class="font-mono-num truncate text-[11.5px] font-medium text-ink"
                        :title="ctr.name"
                      >
                        {{ ctr.name }}
                      </span>
                      <Badge
                        v-if="ctr.restarts > 0"
                        :variant="ctr.restarts >= 5 ? 'danger' : 'warn'"
                        size="xs"
                        mono
                      >
                        ↺{{ ctr.restarts }}
                      </Badge>
                    </div>
                    <span
                      class="font-mono-num shrink-0 text-[11px]"
                      :class="
                        ctr.memMb !== null && ctr.memMb >= 1024
                          ? 'font-semibold text-status-warn'
                          : ctr.memMb !== null
                            ? 'text-ink-2'
                            : 'text-ink-faint'
                      "
                    >
                      {{ ctr.memMb !== null ? formatMemoryMb(ctr.memMb) : '—' }}
                    </span>
                  </button>
                </div>
              </template>
            </div>

            <!-- Layer 4: Footer（mt-auto 齐平卡片底边） -->
            <div class="mt-auto flex items-center justify-between gap-1 border-t border-border/60 pt-2">
              <!-- Compose 卡片操作 -->
              <template v-if="card.kind === 'compose'">
                <Button
                  size="xs"
                  variant="ghost"
                  class="h-6 px-1.5 text-[11px] text-ink-2 hover:text-ink"
                  title="编辑 docker-compose.yml"
                  @click="openComposeEditor(card.composeProject)"
                >
                  <FileCode2 class="h-3 w-3" />
                  编辑 Compose
                </Button>
                <div class="flex items-center gap-0.5">
                  <Button
                    size="xs"
                    variant="ghost"
                    class="h-6 px-1.5 text-[11px] text-marker hover:bg-marker/10 hover:text-marker"
                    title="让 Claude AI 诊断该 Compose 应用组"
                    aria-label="AI 诊断"
                    @click="diagnoseDockerCard(card)"
                  >
                    <Sparkles class="h-3 w-3" />
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    class="h-6 px-1.5 text-[11px] text-ink-2 hover:text-ink"
                    title="整组重启 Compose 服务"
                    @click="requestComposeAction(card.composeProject, card.workdir, 'restart')"
                  >
                    <RotateCcw class="h-3 w-3" />
                    重启
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    class="h-6 px-1.5 text-[11px] text-ink-2 hover:text-ink"
                    title="整组拉取最新镜像并重建"
                    @click="requestComposeAction(card.composeProject, card.workdir, 'update')"
                  >
                    <Download class="h-3 w-3" />
                    更新
                  </Button>
                </div>
              </template>

              <!-- 独立容器卡片操作 -->
              <template v-else-if="card.kind === 'standalone' && card.items[0]">
                <Button
                  size="xs"
                  variant="ghost"
                  class="h-6 px-1.5 text-[11px] text-ink-2 hover:text-ink"
                  @click="openContainerDrawer(card.items[0])"
                >
                  <Terminal class="h-3 w-3" />
                  日志/详情
                </Button>
                <div class="flex items-center gap-0.5">
                  <Button
                    size="xs"
                    variant="ghost"
                    class="h-6 px-1.5 text-[11px] text-marker hover:bg-marker/10 hover:text-marker"
                    title="让 Claude AI 诊断该容器"
                    aria-label="AI 诊断"
                    @click="diagnoseContainer(card.items[0])"
                  >
                    <Sparkles class="h-3 w-3" />
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    class="h-6 px-1.5 text-[11px] text-ink-2 hover:text-ink"
                    title="重启容器"
                    @click="requestDockerAction(card.items[0], 'restart')"
                  >
                    <RotateCcw class="h-3 w-3" />
                    重启
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    class="h-6 px-1.5 text-[11px] text-ink-2 hover:text-ink"
                    title="拉取最新镜像"
                    @click="requestDockerAction(card.items[0], 'update')"
                  >
                    <Download class="h-3 w-3" />
                    更新
                  </Button>
                </div>
              </template>

              <!-- 工作池卡片操作 -->
              <template v-else-if="card.kind === 'pool'">
                <Button
                  size="xs"
                  variant="ghost"
                  class="h-6 px-1.5 text-[11px] text-ink-2 hover:text-ink"
                  :disabled="hasActiveSearch"
                  @click="togglePoolCardExpand(card)"
                >
                  <ChevronUp v-if="isPoolCardExpanded(card)" class="h-3 w-3" />
                  <ChevronDown v-else class="h-3 w-3" />
                  {{
                    isPoolCardExpanded(card)
                      ? '收起副本'
                      : `展开副本 (${card.items.length})`
                  }}
                </Button>
                <span class="text-[10.5px] text-ink-faint">点击副本查看日志</span>
              </template>
            </div>
          </div>
        </InkCard>
      </div>

      <!-- ================================================================
           列表视图：保留 Phase 7.1 高密度紧凑 6 列表格
           ================================================================ -->
      <InkCard
        v-else
        :seed="`docker-table-${host.id}`"
        density="crisp"
        padding="none"
      >
        <div class="overflow-x-auto">
          <table class="w-full min-w-[680px] border-collapse text-left text-xs">
            <thead>
              <tr class="border-b border-border bg-muted/40 text-[11px] text-ink-muted">
                <th class="py-2 pl-3 pr-2 font-medium">容器名称</th>
                <th class="py-2 px-2 font-medium">运行时长</th>
                <th v-if="hasAnyMetrics" class="py-2 px-2 text-right font-medium">CPU / 内存</th>
                <th class="py-2 px-2 font-medium">镜像与版本</th>
                <th class="py-2 px-2 font-medium">对外端口</th>
                <th class="w-[104px] py-2 pl-2 pr-3 text-right font-medium">操作</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border/60">
              <template v-for="group in renderedListGroups" :key="group.key">
                <!-- 可折叠分组头（Compose / 独立容器 / 自动识别工作池） -->
                <tr
                  v-if="hasAnyGroups"
                  class="cursor-pointer bg-muted/30 transition-colors hover:bg-muted/55"
                  @click="toggleGroupCollapse(group)"
                >
                  <td
                    :colspan="hasAnyMetrics ? 6 : 5"
                    class="px-3 py-1.5"
                  >
                    <div class="flex flex-wrap items-center justify-between gap-2">
                      <div class="flex min-w-0 flex-wrap items-center gap-1.5 text-[11.5px] font-semibold text-ink-2">
                        <ChevronRight
                          v-if="isGroupCollapsed(group)"
                          class="h-3.5 w-3.5 shrink-0 text-ink-muted"
                        />
                        <ChevronDown
                          v-else
                          class="h-3.5 w-3.5 shrink-0 text-ink-muted"
                        />
                        <FolderKanban
                          v-if="group.kind === 'compose'"
                          class="h-3.5 w-3.5 shrink-0 text-ink-muted"
                        />
                        <Layers
                          v-else-if="group.kind === 'pool'"
                          class="h-3.5 w-3.5 shrink-0 text-ink-muted"
                        />
                        <Box v-else class="h-3.5 w-3.5 shrink-0 text-ink-muted" />

                        <span class="font-mono-num text-ink">{{ group.label }}</span>

                        <Badge
                          v-if="group.kind === 'pool'"
                          variant="outline"
                          size="xs"
                          class="font-normal text-ink-muted"
                        >
                          工作池
                        </Badge>

                        <Badge variant="secondary" size="xs" mono>
                          {{ group.items.length }}
                        </Badge>

                        <Badge
                          v-if="group.abnormalCount > 0"
                          variant="danger"
                          size="xs"
                          mono
                        >
                          异常 {{ group.abnormalCount }}
                        </Badge>

                        <!-- 组内聚合对外端口（最多 3 个 + +N） -->
                        <template v-if="group.ports.length > 0">
                          <span
                            v-for="p in group.ports.slice(0, 3)"
                            :key="p"
                            class="font-mono-num rounded border border-border bg-card/80 px-1 py-0.5 text-[10px] font-medium leading-none text-ink-2"
                          >
                            {{ p }}
                          </span>
                          <span
                            v-if="group.ports.length > 3"
                            class="font-mono-num text-[10px] font-normal text-ink-muted"
                          >
                            +{{ group.ports.length - 3 }}
                          </span>
                        </template>

                        <!-- 组内聚合内存与活跃 CPU -->
                        <span
                          v-if="group.hasMem || (group.hasCpu && group.totalCpuPct >= 0.5)"
                          class="font-mono-num inline-flex items-center gap-1 text-[10.5px] font-normal text-ink-muted"
                        >
                          <span v-if="group.hasMem" class="font-medium text-ink-2">
                            {{ formatMemoryMb(group.totalMemMb) }}
                          </span>
                          <span
                            v-if="group.hasMem && group.hasCpu && group.totalCpuPct >= 0.5"
                            class="text-ink-faint"
                          >
                            ·
                          </span>
                          <span v-if="group.hasCpu && group.totalCpuPct >= 0.5">
                            CPU {{ group.totalCpuPct.toFixed(1) }}%
                          </span>
                        </span>

                        <!-- 宽屏附带工作目录（Compose）或镜像名（工作池） -->
                        <span
                          v-if="group.subtitle"
                          class="hidden max-w-[260px] truncate font-mono-num text-[10.5px] font-normal text-ink-muted xl:inline"
                          :title="group.subtitle"
                        >
                          · {{ group.subtitle }}
                        </span>
                      </div>

                      <!-- Compose 整组操作按钮（阻止冒泡，避免误折叠分组） -->
                      <div
                        v-if="group.kind === 'compose'"
                        class="flex shrink-0 items-center gap-0.5"
                        @click.stop
                      >
                        <Button
                          size="xs"
                          variant="ghost"
                          class="h-6 px-1.5 text-[11px] text-ink-2 hover:text-ink"
                          title="编辑 docker-compose.yml"
                          @click="openComposeEditor(group.label)"
                        >
                          <FileCode2 class="h-3 w-3" />
                          编辑
                        </Button>
                        <Button
                          size="xs"
                          variant="ghost"
                          class="h-6 px-1.5 text-[11px] text-ink-2 hover:text-ink"
                          title="整组重启 Compose 服务"
                          @click="requestComposeAction(group.label, group.workdir, 'restart')"
                        >
                          <RotateCcw class="h-3 w-3" />
                          重启
                        </Button>
                        <Button
                          size="xs"
                          variant="ghost"
                          class="h-6 px-1.5 text-[11px] text-ink-2 hover:text-ink"
                          title="整组拉取最新镜像并重建"
                          @click="requestComposeAction(group.label, group.workdir, 'update')"
                        >
                          <Download class="h-3 w-3" />
                          更新
                        </Button>
                      </div>
                    </div>
                  </td>
                </tr>

                <!-- 容器行（点击行打开实时日志与 Inspect 详情抽屉） -->
                <template v-if="!hasAnyGroups || !isGroupCollapsed(group)">
                  <tr
                    v-for="ctr in group.items"
                    :key="ctr.id"
                    :data-focus-id="ctr.id"
                    class="cursor-pointer transition-colors hover:bg-surface-hover"
                    :class="[
                      ctr.state !== 'running' ? 'opacity-75' : '',
                      focusFrameClass(focusId === ctr.id || focusId === ctr.name),
                    ]"
                    @click="openContainerDrawer(ctr)"
                  >
                    <!-- 1. 容器名称 + 状态圆点 -->
                    <td class="py-1.5 pl-3 pr-2">
                      <div class="flex items-center gap-2">
                        <span
                          class="h-2 w-2 shrink-0 rounded-full"
                          :class="statusDotClass(ctr)"
                          :title="formatContainerState(ctr.state)"
                        />
                        <span
                          class="font-mono-num max-w-[260px] truncate font-medium text-ink"
                          :title="ctr.name"
                        >
                          {{ ctr.name }}
                        </span>
                        <Badge
                          v-if="ctr.health === 'unhealthy'"
                          variant="danger"
                          size="xs"
                        >
                          不健康
                        </Badge>
                        <Badge
                          v-if="ctr.restarts > 0"
                          :variant="ctr.restarts >= 5 ? 'danger' : 'warn'"
                          size="xs"
                          mono
                        >
                          重启 {{ ctr.restarts }}
                        </Badge>
                      </div>
                    </td>

                    <!-- 2. 运行时长 -->
                    <td
                      class="whitespace-nowrap py-1.5 px-2 font-mono-num text-[11px] text-ink-muted"
                      :title="formatFullLocalTime(ctr.startedAt)"
                    >
                      {{ ctr.state === 'running' ? formatUptimeSince(ctr.startedAt) : formatContainerState(ctr.state) }}
                    </td>

                    <!-- 3. CPU / 内存（内存主强调，空转 CPU 弱化） -->
                    <td
                      v-if="hasAnyMetrics"
                      class="whitespace-nowrap py-1.5 px-2 text-right font-mono-num text-[11px]"
                    >
                      <span
                        :class="
                          ctr.cpuPct !== null && ctr.cpuPct >= 50
                            ? 'font-semibold text-status-warn'
                            : ctr.cpuPct !== null && ctr.cpuPct >= 1
                              ? 'text-ink-2'
                              : 'text-ink-faint'
                        "
                      >
                        {{ ctr.cpuPct !== null ? `${ctr.cpuPct.toFixed(1)}%` : '—' }}
                      </span>
                      <span class="mx-1 text-ink-faint">·</span>
                      <span
                        :class="
                          ctr.memMb !== null && ctr.memMb >= 1024
                            ? 'font-semibold text-status-warn'
                            : ctr.memMb !== null
                              ? 'font-medium text-ink'
                              : 'text-ink-faint'
                        "
                      >
                        {{ ctr.memMb !== null ? formatMemoryMb(ctr.memMb) : '—' }}
                      </span>
                    </td>

                    <!-- 4. 镜像与版本（分离仓库名与 tag） -->
                    <td class="py-1.5 px-2" :title="ctr.image">
                      <div class="flex max-w-[280px] items-center gap-1">
                        <span class="font-mono-num truncate text-[11px] text-ink-2">
                          {{ splitImageTag(ctr.image).repo }}
                        </span>
                        <span
                          v-if="splitImageTag(ctr.image).tag"
                          class="shrink-0 rounded border border-border bg-muted/50 px-1 py-0.5 font-mono-num text-[10px] leading-none text-ink-muted"
                        >
                          :{{ splitImageTag(ctr.image).tag }}
                        </span>
                      </div>
                    </td>

                    <!-- 5. 仅对外发布端口 -->
                    <td class="py-1.5 px-2">
                      <div class="flex max-w-[180px] flex-wrap items-center gap-1">
                        <template v-if="getPublishedPorts(ctr.ports).length > 0">
                          <span
                            v-for="p in getPublishedPorts(ctr.ports).slice(0, 2)"
                            :key="p"
                            class="font-mono-num rounded border border-border bg-secondary/70 px-1 py-0.5 text-[10.5px] font-medium text-ink"
                          >
                            {{ p }}
                          </span>
                          <span
                            v-if="getPublishedPorts(ctr.ports).length > 2"
                            class="font-mono-num text-[10px] text-ink-muted"
                          >
                            +{{ getPublishedPorts(ctr.ports).length - 2 }}
                          </span>
                        </template>
                        <span v-else class="text-[11px] text-ink-faint">—</span>
                      </div>
                    </td>

                    <!-- 6. 紧凑图标操作：AI 诊断 + 日志详情 + 重启 + 更新 -->
                    <td class="w-[132px] whitespace-nowrap py-1.5 pl-2 pr-3 text-right" @click.stop>
                      <div class="inline-flex items-center justify-end gap-0.5">
                        <Button
                          size="icon-sm"
                          variant="ghost"
                          class="text-marker hover:bg-marker/10 hover:text-marker"
                          title="让 Claude AI 诊断该容器"
                          aria-label="AI 诊断容器"
                          @click="diagnoseContainer(ctr)"
                        >
                          <Sparkles class="h-3.5 w-3.5" />
                        </Button>
                        <Button
                          size="icon-sm"
                          variant="ghost"
                          class="text-ink-2 hover:text-ink"
                          title="查看日志与详情"
                          aria-label="查看日志与详情"
                          @click="openContainerDrawer(ctr)"
                        >
                          <Terminal class="h-3.5 w-3.5" />
                        </Button>
                        <Button
                          size="icon-sm"
                          variant="ghost"
                          class="text-ink-2 hover:text-ink"
                          title="重启容器"
                          aria-label="重启容器"
                          @click="requestDockerAction(ctr, 'restart')"
                        >
                          <RotateCcw class="h-3.5 w-3.5" />
                        </Button>
                        <Button
                          size="icon-sm"
                          variant="ghost"
                          class="text-ink-2 hover:text-ink"
                          :title="
                            ctr.composeService
                              ? `拉取更新 (${ctr.composeService})`
                              : '拉取更新'
                          "
                          aria-label="拉取更新"
                          @click="requestDockerAction(ctr, 'update')"
                        >
                          <Download class="h-3.5 w-3.5" />
                        </Button>
                      </div>
                    </td>
                  </tr>
                </template>
              </template>
            </tbody>
          </table>
        </div>
      </InkCard>
    </template>

    <!-- 容器实时日志 & 配置挂载详情抽屉 -->
    <DockerContainerDrawer
      v-model:open="drawerOpen"
      :host="host"
      :container="activeContainer"
      @open-compose="openComposeEditor"
    />

    <!-- docker-compose.yml 编辑器 & Diff 预览抽屉 -->
    <DockerComposeEditorSheet
      v-model:open="composeEditorOpen"
      :host="host"
      :project="editingComposeProject"
    />
  </div>
</template>
