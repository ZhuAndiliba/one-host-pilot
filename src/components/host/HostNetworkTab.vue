<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  Box,
  Cog,
  Cpu,
  Info,
  Lock,
  Network,
  Plus,
  Power,
  RefreshCw,
  RotateCw,
  Search,
  Shield,
  ShieldAlert,
  ShieldCheck,
  ShieldOff,
  SlidersHorizontal,
  Trash2,
  Zap,
} from 'lucide-vue-next'
import type {
  CollectorState,
  FirewallRule,
  ListeningPort,
  NetworkLiveResponse,
  ServerNode,
} from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Input } from '@/components/ui'
import CollectorStatusNotice from './CollectorStatusNotice.vue'
import { focusFrameClass, formatClockOnly, type HostDetailTabId } from './hostFormat'

const props = defineProps<{
  host: ServerNode
  ports: ListeningPort[]
  rules: FirewallRule[]
  networkCollectorState?: CollectorState
  firewallCollectorState?: CollectorState
  focusId: string | null
}>()

const emit = defineEmits<{
  focusObject: [payload: { tab: HostDetailTabId; objectId: string }]
}>()

const opsStore = useOpsStore()

const liveData = ref<NetworkLiveResponse | null>(null)
const isRefreshingLive = ref(false)
const liveError = ref<string | null>(null)

async function refreshLiveNetwork(options?: { silent?: boolean }) {
  if (isRefreshingLive.value) return
  if (!options?.silent) {
    isRefreshingLive.value = true
  }
  liveError.value = null
  try {
    const res = await opsStore.getHostLiveNetwork(props.host.id)
    liveData.value = res
  } catch (err) {
    liveError.value = err instanceof Error ? err.message : '拉取实时网络状态失败'
  } finally {
    isRefreshingLive.value = false
  }
}

watch(
  () => props.host.id,
  () => {
    liveData.value = null
    liveError.value = null
    void refreshLiveNetwork({ silent: true })
  },
  { immediate: true },
)

const effectivePorts = computed<ListeningPort[]>(() => {
  if (liveData.value && liveData.value.source === 'live' && liveData.value.listeningPorts.length > 0) {
    return liveData.value.listeningPorts
  }
  return props.ports
})

const effectiveRules = computed<FirewallRule[]>(() => {
  if (liveData.value && liveData.value.source === 'live') {
    return liveData.value.firewallRules
  }
  return props.rules
})

const firewallActive = computed<boolean>(() => {
  if (liveData.value) {
    return liveData.value.firewallActive
  }
  if (props.firewallCollectorState?.reason?.toLowerCase().includes('inactive')) {
    return false
  }
  return effectiveRules.value.some((r) => r.enabled)
})

const defaultPolicyLabel = computed<string | null>(() => {
  const dIn = liveData.value?.defaultIncoming
  const dOut = liveData.value?.defaultOutgoing
  if (!dIn && !dOut) return null
  const parts: string[] = []
  if (dIn) parts.push(`默认入站 ${dIn}`)
  if (dOut) parts.push(`出站 ${dOut}`)
  return parts.join(' · ')
})

const isNetworkDegraded = computed(
  () =>
    effectivePorts.value.length === 0 &&
    Boolean(props.networkCollectorState && props.networkCollectorState.status !== 'ok'),
)
const isFirewallDegraded = computed(
  () =>
    !(liveData.value && liveData.value.source === 'live') &&
    Boolean(props.firewallCollectorState && props.firewallCollectorState.status !== 'ok'),
)

type ExposureFilter = 'all' | 'public' | 'private' | 'loopback'
type ProtoFilter = 'all' | 'tcp' | 'udp'
type RuleActionFilter = 'all' | 'allow' | 'limit' | 'deny'

const exposureFilter = ref<ExposureFilter>('all')
const protoFilter = ref<ProtoFilter>('all')
const ruleActionFilter = ref<RuleActionFilter>('all')
const searchQuery = ref('')

// Enhanced UFW add-rule form state
const newPort = ref('')
const newProto = ref<'tcp' | 'udp' | 'any'>('tcp')
const newAction = ref<'allow' | 'limit' | 'deny'>('allow')
const newDirection = ref<'in' | 'out'>('in')
const newSource = ref('')
const newComment = ref('')
const addFormError = ref<string | null>(null)

const hostSshPort = computed<number>(() => {
  const p = opsStore.hostDetailById(props.host.id)?.sshPolicy?.port
  return typeof p === 'number' && Number.isFinite(p) && p >= 1 && p <= 65535 ? p : 22
})

function portSpecCoversTarget(rawSpec: string, targetPort: number): boolean {
  const stripped = rawSpec
    .replace(/\s*\(v6\)\s*$/i, '')
    .trim()
    .split('/')[0]
    ?.trim()
  if (!stripped) return false
  const lower = stripped.toLowerCase()
  if ((lower === 'ssh' || lower === 'openssh') && targetPort === 22) {
    return true
  }
  if (stripped.includes(':')) {
    const [aStr, bStr] = stripped.split(':')
    const a = Number.parseInt(aStr ?? '', 10)
    const b = Number.parseInt(bStr ?? '', 10)
    if (Number.isFinite(a) && Number.isFinite(b)) {
      return Math.min(a, b) <= targetPort && targetPort <= Math.max(a, b)
    }
    return false
  }
  const single = Number.parseInt(stripped, 10)
  return Number.isFinite(single) && single === targetPort
}

function isProtectedSshPort(port: number): boolean {
  return port === 22 || (hostSshPort.value !== 22 && port === hostSshPort.value)
}

function isProtectedSshPortSpec(rawSpec: string): boolean {
  if (portSpecCoversTarget(rawSpec, 22)) return true
  if (hostSshPort.value !== 22 && portSpecCoversTarget(rawSpec, hostSshPort.value)) return true
  return false
}

function isProtectedSshRule(rule: FirewallRule): boolean {
  return rule.direction !== 'out' && rule.action !== 'deny' && isProtectedSshPortSpec(rule.portProto)
}

const hasAnyProcessInfo = computed(() =>
  effectivePorts.value.some(
    (p) => Boolean(p.processName?.trim()) || p.pid !== null || Boolean(p.containerName),
  ),
)

const hasUdpPorts = computed(() =>
  effectivePorts.value.some((p) => p.proto === 'udp' || p.proto === 'udp6'),
)

/** Build port -> listening process labels so firewall rules display associated services */
const processesByPort = computed<Map<number, string[]>>(() => {
  const map = new Map<number, Set<string>>()
  for (const p of effectivePorts.value) {
    const label = p.containerName
      ? `${p.processName || 'docker-proxy'} (${p.containerName})`
      : p.processName?.trim()
    if (!label) continue
    let set = map.get(p.port)
    if (!set) {
      set = new Set<string>()
      map.set(p.port, set)
    }
    set.add(label)
  }
  const out = new Map<number, string[]>()
  for (const [port, set] of map.entries()) {
    out.set(port, Array.from(set))
  }
  return out
})

function matchedRuleProcesses(rule: FirewallRule): string[] {
  const clean = rule.portProto
    .replace(/\s*\(v6\)\s*$/i, '')
    .trim()
    .split('/')[0]
    ?.trim()
  if (!clean || clean.includes(':')) return []
  const portNum = Number.parseInt(clean, 10)
  if (!Number.isFinite(portNum)) return []
  return processesByPort.value.get(portNum) ?? []
}

function isPortFocused(item: ListeningPort): boolean {
  if (!props.focusId) return false
  if (props.focusId === item.id) return true
  return (
    props.focusId === `port-${item.proto}-${item.port}` ||
    props.focusId === `port-${item.port}`
  )
}

const filteredPorts = computed(() => {
  const kw = searchQuery.value.trim().toLowerCase()
  return effectivePorts.value.filter((p) => {
    if (exposureFilter.value !== 'all' && p.exposure !== exposureFilter.value) {
      return false
    }
    if (protoFilter.value === 'tcp' && !(p.proto === 'tcp' || p.proto === 'tcp6')) {
      return false
    }
    if (protoFilter.value === 'udp' && !(p.proto === 'udp' || p.proto === 'udp6')) {
      return false
    }
    if (!kw) return true
    const haystack =
      `${p.proto} ${p.bindAddr} ${p.port} ${p.processName} ${p.pid ?? ''} ${p.containerName ?? ''} ${p.systemdUnit ?? ''} ${p.exposure} ${p.firewallAction}`.toLowerCase()
    return haystack.includes(kw)
  })
})

const filteredRules = computed(() => {
  const kw = searchQuery.value.trim().toLowerCase()
  return effectiveRules.value.filter((r) => {
    if (ruleActionFilter.value !== 'all' && r.action !== ruleActionFilter.value) {
      return false
    }
    if (!kw) return true
    const matchedProcs = matchedRuleProcesses(r).join(' ')
    const haystack =
      `${r.engine} ${r.direction} ${r.portProto} ${r.source} ${r.action} ${r.comment} ${matchedProcs}`.toLowerCase()
    return haystack.includes(kw)
  })
})

const publicCount = computed(() => effectivePorts.value.filter((p) => p.exposure === 'public').length)
const privateCount = computed(() => effectivePorts.value.filter((p) => p.exposure === 'private').length)
const loopbackCount = computed(() => effectivePorts.value.filter((p) => p.exposure === 'loopback').length)
const allowRuleCount = computed(() => effectiveRules.value.filter((r) => r.action === 'allow').length)
const limitRuleCount = computed(() => effectiveRules.value.filter((r) => r.action === 'limit').length)
const denyRuleCount = computed(() => effectiveRules.value.filter((r) => r.action === 'deny').length)

function exposureVariant(exposure: ListeningPort['exposure']) {
  if (exposure === 'public') return 'warn'
  if (exposure === 'private') return 'default'
  return 'secondary'
}

function exposureLabel(exposure: ListeningPort['exposure']): string {
  if (exposure === 'public') return '公网暴露'
  if (exposure === 'private') return '私网可达'
  return '仅本机回环'
}

function fwActionVariant(action: ListeningPort['firewallAction'] | FirewallRule['action']) {
  if (action === 'allow') return 'ok'
  if (action === 'limit') return 'warn'
  return 'danger'
}

function fwActionLabel(action: ListeningPort['firewallAction'] | FirewallRule['action']): string {
  if (action === 'allow') return '允许 allow'
  if (action === 'limit') return '限速 limit'
  return '拒绝 deny'
}

function afterUfwMutation() {
  void refreshLiveNetwork({ silent: true })
}

function validateSourceInput(raw: string): boolean {
  const s = raw.trim()
  if (!s) return true
  const lower = s.toLowerCase()
  if (['any', 'anywhere', '0.0.0.0/0', '::/0'].includes(lower)) return true
  // Simple strict character check (backend validates with net.ParseIP / net.ParseCIDR)
  return /^[0-9a-fA-F.:/]+$/.test(s)
}

function handleAddRule() {
  addFormError.value = null
  const port = newPort.value.trim()
  const source = newSource.value.trim()
  const comment = newComment.value.trim()

  if (!/^\d{1,5}(:\d{1,5})?$/.test(port)) {
    addFormError.value = '端口格式需为单个端口（如 18091）或范围（如 8000:8010）。'
    return
  }

  if (port.includes(':')) {
    const [aStr, bStr] = port.split(':')
    const a = Number.parseInt(aStr ?? '', 10)
    const b = Number.parseInt(bStr ?? '', 10)
    if (!Number.isFinite(a) || !Number.isFinite(b) || a < 1 || b > 65535 || a > b) {
      addFormError.value = '端口范围需在 1–65535 之间且起始端口不大于结束端口。'
      return
    }
    if (newProto.value === 'any') {
      addFormError.value = '端口范围必须明确选择 TCP 或 UDP 协议（UFW 语法要求）。'
      return
    }
  } else {
    const p = Number.parseInt(port, 10)
    if (!Number.isFinite(p) || p < 1 || p > 65535) {
      addFormError.value = '端口号需在 1–65535 之间。'
      return
    }
  }

  if (!validateSourceInput(source)) {
    addFormError.value = '来源地址需为合法 IP 或 CIDR 网段（如 10.0.0.0/8 或 192.168.1.10），留空表示 Anywhere。'
    return
  }

  if (comment.length > 64 || /[\r\n\0'"]/.test(comment)) {
    addFormError.value = '备注最多 64 字符，且不可包含引号或换行符。'
    return
  }

  if (newAction.value === 'deny' && newDirection.value === 'in' && isProtectedSshPortSpec(port)) {
    addFormError.value = '禁止封禁 SSH 管理端口，防止服务器失联。'
    return
  }

  opsStore.requestUfwAddRule(props.host.id, {
    port,
    proto: newProto.value,
    ruleAction: newAction.value,
    direction: newDirection.value,
    source: source || undefined,
    comment: comment || undefined,
    onSuccess: () => {
      newPort.value = ''
      newSource.value = ''
      newComment.value = ''
      afterUfwMutation()
    },
  })
}

function handleQuickPortRule(portItem: ListeningPort, ruleAction: 'allow' | 'limit' | 'deny') {
  if (ruleAction === 'deny' && isProtectedSshPort(portItem.port)) return
  const proto: 'tcp' | 'udp' = portItem.proto.startsWith('udp') ? 'udp' : 'tcp'
  const autoComment = portItem.containerName
    ? `${portItem.containerName}`
    : portItem.processName
      ? `${portItem.processName}`
      : undefined

  opsStore.requestUfwAddRule(props.host.id, {
    port: String(portItem.port),
    proto,
    ruleAction,
    direction: 'in',
    comment: autoComment,
    onSuccess: afterUfwMutation,
  })
}

function prefillFromRule(rule: FirewallRule) {
  const clean = rule.portProto.replace(/\s*\(v6\)\s*$/i, '').trim()
  const [portPart, protoPart] = clean.split('/')
  newPort.value = portPart ?? ''
  if (protoPart === 'tcp' || protoPart === 'udp') {
    newProto.value = protoPart
  } else {
    newProto.value = 'any'
  }
  newDirection.value = rule.direction === 'out' ? 'out' : 'in'
  const srcLower = (rule.source ?? '').trim().toLowerCase()
  newSource.value =
    srcLower === 'anywhere' || srcLower === 'anywhere (v6)' || srcLower === 'any'
      ? ''
      : (rule.source ?? '').trim()
  newAction.value = rule.action === 'allow' ? 'deny' : 'allow'
  newComment.value = rule.comment || ''
  addFormError.value = null
}

function handleDeleteRule(rule: FirewallRule) {
  if (isProtectedSshRule(rule) || rule.engine !== 'ufw') return
  opsStore.requestUfwDeleteRule(props.host.id, rule, afterUfwMutation)
}

function handleUfwService(verb: 'reload' | 'enable' | 'disable') {
  opsStore.requestUfwServiceAction(props.host.id, verb, afterUfwMutation)
}

function jumpToProcess(pid: number) {
  emit('focusObject', { tab: 'processes', objectId: `pid-${pid}` })
}

function jumpToDocker(containerName: string) {
  emit('focusObject', { tab: 'docker', objectId: containerName })
}

function jumpToSystemd(unitName: string) {
  emit('focusObject', { tab: 'systemd', objectId: unitName })
}
</script>

<template>
  <div class="space-y-4">
    <!-- 全局搜索框 + 实时状态与手动刷新 -->
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="relative w-full sm:w-80">
        <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" />
        <Input
          v-model="searchQuery"
          size="sm"
          placeholder="搜索端口、进程名、PID、容器、来源 IP 或规则…"
          class="pl-8"
        />
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <div class="font-mono-num flex items-center gap-1.5 text-[11px] text-ink-muted">
          <span>端口 {{ filteredPorts.length }}/{{ effectivePorts.length }}</span>
          <span>·</span>
          <span>规则 {{ filteredRules.length }}/{{ effectiveRules.length }}</span>
          <template v-if="liveData?.fetchedAt">
            <span>·</span>
            <span>{{ liveData.source === 'live' ? '实时' : '快照' }} {{ formatClockOnly(liveData.fetchedAt) }}</span>
          </template>
        </div>
        <Button
          size="xs"
          variant="outline"
          class="h-7 px-2 text-[11px]"
          :disabled="isRefreshingLive"
          @click="refreshLiveNetwork()"
        >
          <RefreshCw class="h-3 w-3" :class="isRefreshingLive ? 'animate-spin' : ''" />
          <span>{{ isRefreshingLive ? '刷新中…' : '实时刷新' }}</span>
        </Button>
      </div>
    </div>

    <!-- 1. 监听端口暴露面（含进程名/PID/容器/systemd 联动 + 快捷防火墙控制） -->
    <InkCard :seed="`network-ports-${host.id}`" density="crisp" padding="sm">
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-1.5">
            <Network class="h-4 w-4 text-marker" />
            <h2 class="font-hand text-[14.5px] font-semibold text-ink">监听端口与进程归属</h2>
            <Badge variant="secondary" size="xs" mono>
              {{ effectivePorts.length }} 端口
            </Badge>
            <Badge
              v-if="liveData?.source === 'live'"
              variant="ok"
              size="xs"
            >
              进程实时关联
            </Badge>
          </div>

          <div class="flex flex-wrap items-center gap-1">
            <Button
              size="xs"
              :variant="exposureFilter === 'all' ? 'default' : 'outline'"
              @click="exposureFilter = 'all'"
            >
              全部 ({{ effectivePorts.length }})
            </Button>
            <Button
              size="xs"
              :variant="exposureFilter === 'public' ? 'default' : 'outline'"
              @click="exposureFilter = 'public'"
            >
              公网 ({{ publicCount }})
            </Button>
            <Button
              v-if="privateCount > 0 || exposureFilter === 'private'"
              size="xs"
              :variant="exposureFilter === 'private' ? 'default' : 'outline'"
              @click="exposureFilter = 'private'"
            >
              内网 ({{ privateCount }})
            </Button>
            <Button
              size="xs"
              :variant="exposureFilter === 'loopback' ? 'default' : 'outline'"
              @click="exposureFilter = 'loopback'"
            >
              回环 ({{ loopbackCount }})
            </Button>
            <template v-if="hasUdpPorts">
              <span class="mx-0.5 text-ink-faint">|</span>
              <Button
                size="xs"
                :variant="protoFilter === 'all' ? 'secondary' : 'ghost'"
                @click="protoFilter = 'all'"
              >
                全协议
              </Button>
              <Button
                size="xs"
                :variant="protoFilter === 'tcp' ? 'secondary' : 'ghost'"
                @click="protoFilter = 'tcp'"
              >
                TCP
              </Button>
              <Button
                size="xs"
                :variant="protoFilter === 'udp' ? 'secondary' : 'ghost'"
                @click="protoFilter = 'udp'"
              >
                UDP
              </Button>
            </template>
          </div>
        </div>
      </template>

      <CollectorStatusNotice
        v-if="isNetworkDegraded"
        :state="networkCollectorState"
        label="监听端口"
        class="mb-2"
      />

      <div
        v-if="effectivePorts.length > 0 && !hasAnyProcessInfo"
        class="mb-2 flex items-center gap-1.5 rounded-md border border-dashed border-border bg-muted/30 px-2.5 py-1.5 text-[11px] text-ink-muted"
      >
        <Info class="h-3.5 w-3.5 shrink-0 text-ink-faint" />
        <span>
          当前节点探针以非特权模式运行，尚未读取其他用户的进程描述符。在「主机设置」中完成主控 SSH 配置后，系统将自动补全每个端口对应的进程名与 PID。
        </span>
      </div>

      <div v-if="filteredPorts.length === 0 && !isNetworkDegraded" class="py-2 text-xs text-ink-muted">
        当前筛选条件下暂无监听端口。
      </div>

      <div v-else-if="filteredPorts.length > 0" class="overflow-x-auto">
        <table class="w-full min-w-[700px] border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-border bg-muted/50 text-xs font-medium text-muted-foreground">
              <th class="py-1.5 pl-2 pr-2 font-medium">协议</th>
              <th class="py-1.5 px-2 font-medium">绑定地址</th>
              <th class="py-1.5 px-2 font-medium">端口</th>
              <th class="py-1.5 px-2 font-medium">进程名 / PID / 归属</th>
              <th class="py-1.5 px-2 font-medium">暴露面</th>
              <th class="py-1.5 px-2 font-medium">防火墙策略</th>
              <th class="py-1.5 pl-2 pr-2 text-right font-medium">快捷操作</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr
              v-for="item in filteredPorts"
              :key="item.id"
              :data-focus-id="isPortFocused(item) && focusId ? focusId : item.id"
              class="transition-colors hover:bg-surface-hover"
              :class="focusFrameClass(isPortFocused(item))"
            >
              <td class="whitespace-nowrap py-1.5 pr-2">
                <Badge
                  :variant="item.proto.startsWith('udp') ? 'secondary' : 'outline'"
                  size="xs"
                  mono
                >
                  {{ item.proto.toUpperCase() }}
                </Badge>
              </td>
              <td class="whitespace-nowrap py-1.5 px-2 font-mono-num text-ink-2">
                {{ item.bindAddr }}
              </td>
              <td class="whitespace-nowrap py-1.5 px-2 font-mono-num font-semibold text-ink">
                :{{ item.port }}
              </td>
              <td class="py-1.5 px-2">
                <div class="flex flex-wrap items-center gap-1.5">
                  <button
                    v-if="item.pid !== null"
                    type="button"
                    class="inline-flex cursor-pointer items-center gap-1 rounded px-1 py-0.5 font-mono-num font-medium text-ink transition-colors hover:bg-accent hover:text-marker"
                    :title="`点击跳转到「进程」页签定位 PID ${item.pid}`"
                    @click="jumpToProcess(item.pid)"
                  >
                    <Cpu class="h-3 w-3 text-marker" />
                    <span>{{ item.processName || '未知进程' }}</span>
                    <span class="text-[11px] text-ink-muted">#{{ item.pid }}</span>
                  </button>
                  <span
                    v-else-if="item.processName"
                    class="inline-flex items-center gap-1 font-mono-num text-ink"
                  >
                    <Cpu class="h-3 w-3 text-ink-faint" />
                    <span>{{ item.processName }}</span>
                  </span>
                  <span v-else class="font-mono-num text-ink-faint">—</span>

                  <button
                    v-if="item.containerName"
                    type="button"
                    class="inline-flex cursor-pointer items-center gap-0.5 rounded border border-border bg-muted/50 px-1.5 py-0.5 font-mono-num text-[10.5px] text-ink-2 transition-colors hover:border-ring hover:text-ink"
                    :title="`查看 Docker 容器 ${item.containerName}`"
                    @click="jumpToDocker(item.containerName)"
                  >
                    <Box class="h-2.5 w-2.5 text-marker" />
                    <span>{{ item.containerName }}</span>
                  </button>

                  <button
                    v-if="item.systemdUnit"
                    type="button"
                    class="inline-flex cursor-pointer items-center gap-0.5 rounded border border-border bg-muted/50 px-1.5 py-0.5 font-mono-num text-[10.5px] text-ink-2 transition-colors hover:border-ring hover:text-ink"
                    :title="`查看 systemd 单元 ${item.systemdUnit}`"
                    @click="jumpToSystemd(item.systemdUnit)"
                  >
                    <Cog class="h-2.5 w-2.5 text-ink-muted" />
                    <span>{{ item.systemdUnit }}</span>
                  </button>
                </div>
              </td>
              <td class="whitespace-nowrap py-1.5 px-2">
                <Badge :variant="exposureVariant(item.exposure)" size="xs">
                  {{ exposureLabel(item.exposure) }}
                </Badge>
              </td>
              <td class="whitespace-nowrap py-1.5 px-2">
                <Badge :variant="fwActionVariant(item.firewallAction)" size="xs" mono>
                  {{ fwActionLabel(item.firewallAction) }}
                </Badge>
              </td>
              <td class="whitespace-nowrap py-1.5 pl-2 text-right">
                <div class="inline-flex items-center justify-end gap-1">
                  <span
                    v-if="item.exposure === 'loopback'"
                    class="text-[11px] text-ink-faint"
                  >
                    仅本机
                  </span>
                  <template v-else-if="isProtectedSshPort(item.port)">
                    <Badge
                      variant="outline"
                      size="xs"
                      class="font-normal text-ink-muted"
                      title="SSH 管理端口受防锁死保护"
                    >
                      <Lock class="h-2.5 w-2.5" />
                      SSH 保护
                    </Badge>
                    <Button
                      v-if="item.firewallAction !== 'limit'"
                      size="xs"
                      variant="outline"
                      class="h-6 px-1.5 text-[11px]"
                      title="为 SSH 端口配置 UFW limit 限速防爆破"
                      @click="handleQuickPortRule(item, 'limit')"
                    >
                      <Zap class="h-3 w-3" />
                      限速
                    </Button>
                  </template>
                  <template v-else>
                    <Button
                      v-if="item.firewallAction !== 'allow'"
                      size="xs"
                      variant="outline"
                      class="h-6 px-2 text-[11px] text-status-ok hover:border-status-ok"
                      :title="`通过 UFW 放行 ${item.port}/${item.proto.startsWith('udp') ? 'udp' : 'tcp'}`"
                      @click="handleQuickPortRule(item, 'allow')"
                    >
                      <ShieldCheck class="h-3 w-3" />
                      放行
                    </Button>
                    <Button
                      v-if="item.firewallAction !== 'limit'"
                      size="xs"
                      variant="ghost"
                      class="h-6 px-1.5 text-[11px] text-ink-2"
                      :title="`为 ${item.port} 配置 UFW limit 限速`"
                      @click="handleQuickPortRule(item, 'limit')"
                    >
                      <Zap class="h-3 w-3" />
                      限速
                    </Button>
                    <Button
                      v-if="item.firewallAction !== 'deny'"
                      size="xs"
                      variant="ghost"
                      class="h-6 px-1.5 text-[11px] text-status-danger hover:bg-status-danger-bg hover:text-status-danger"
                      :title="`通过 UFW 拒绝 ${item.port}/${item.proto.startsWith('udp') ? 'udp' : 'tcp'}`"
                      @click="handleQuickPortRule(item, 'deny')"
                    >
                      <ShieldOff class="h-3 w-3" />
                      拒绝
                    </Button>
                  </template>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </InkCard>

    <!-- 2. 原生 UFW 防火墙策略规则（全功能受控管理 + SSH 防锁死保护） -->
    <InkCard :seed="`network-fw-${host.id}`" density="crisp" padding="sm">
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-1.5">
            <Shield class="h-4 w-4 text-marker" />
            <h2 class="font-hand text-[14.5px] font-semibold text-ink">原生防火墙策略规则 (UFW)</h2>
            <InkBadge
              :status="firewallActive ? 'ok' : 'warn'"
              :label="firewallActive ? 'UFW 运行中' : 'UFW 未启用'"
              size="xs"
            />
            <Badge variant="secondary" size="xs" mono>
              {{ effectiveRules.length }} 条规则
            </Badge>
            <Badge v-if="defaultPolicyLabel" variant="outline" size="xs" mono>
              {{ defaultPolicyLabel }}
            </Badge>
          </div>

          <div class="flex flex-wrap items-center gap-1.5">
            <Button
              size="xs"
              variant="outline"
              class="h-6 px-2 text-[11px]"
              title="重新加载 UFW 规则集"
              @click="handleUfwService('reload')"
            >
              <RotateCw class="h-3 w-3" />
              <span>重载规则</span>
            </Button>
            <Button
              v-if="!firewallActive"
              size="xs"
              variant="default"
              class="h-6 px-2 text-[11px]"
              :title="`安全启用 UFW（自动预放行 SSH 端口 :${hostSshPort} 防失联）`"
              @click="handleUfwService('enable')"
            >
              <Power class="h-3 w-3" />
              <span>安全启用 UFW</span>
            </Button>
            <Button
              v-else
              size="xs"
              variant="ghost"
              class="h-6 px-2 text-[11px] text-status-danger hover:bg-status-danger-bg hover:text-status-danger"
              title="停用 UFW 防火墙（高危操作，需二次确认）"
              @click="handleUfwService('disable')"
            >
              <ShieldAlert class="h-3 w-3" />
              <span>停用</span>
            </Button>
          </div>
        </div>
      </template>

      <CollectorStatusNotice
        v-if="isFirewallDegraded"
        :state="firewallCollectorState"
        label="防火墙规则"
        class="mb-2"
      />

      <!-- 规则添加栏（支持端口/范围、协议、放行/限速/拒绝、方向、来源 IP/CIDR、备注） -->
      <form
        class="mb-3 space-y-2 rounded-md border border-border bg-muted/30 p-2.5"
        @submit.prevent="handleAddRule"
      >
        <div class="flex flex-wrap items-center gap-2">
          <Input
            v-model="newPort"
            size="sm"
            mono
            placeholder="端口或范围（如 18091 或 8000:8010）"
            class="w-full sm:w-44"
          />

          <select
            v-model="newProto"
            aria-label="协议"
            class="h-7 rounded-md border border-border bg-card px-2 font-mono-num text-xs text-foreground focus:border-ring focus:outline-none"
          >
            <option value="tcp">TCP</option>
            <option value="udp">UDP</option>
            <option value="any">TCP+UDP</option>
          </select>

          <select
            v-model="newAction"
            aria-label="防火墙动作"
            class="h-7 rounded-md border border-border bg-card px-2 text-xs text-foreground focus:border-ring focus:outline-none"
          >
            <option value="allow">放行 allow</option>
            <option value="limit">限速 limit</option>
            <option value="deny">拒绝 deny</option>
          </select>

          <select
            v-model="newDirection"
            aria-label="方向"
            class="h-7 rounded-md border border-border bg-card px-2 font-mono-num text-xs text-foreground focus:border-ring focus:outline-none"
          >
            <option value="in">入站 IN</option>
            <option value="out">出站 OUT</option>
          </select>

          <Input
            v-model="newSource"
            size="sm"
            mono
            placeholder="来源 IP/CIDR（留空=Anywhere）"
            class="w-full sm:w-48"
          />

          <Input
            v-model="newComment"
            size="sm"
            placeholder="可选备注（如业务名或用途）"
            class="min-w-[150px] flex-1"
          />

          <Button type="submit" size="xs" class="h-7">
            <Plus class="h-3 w-3" />
            <span>添加规则</span>
          </Button>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-2 text-[11px] text-ink-muted">
          <span class="inline-flex items-center gap-1">
            <Lock class="h-3 w-3 shrink-0 text-ink-faint" />
            SSH 管理端口（:{{ hostSshPort }}）受防锁死保护；支持单 IP/网段白名单与 limit 防爆破限速。
          </span>
          <p v-if="addFormError" class="font-medium text-status-danger">
            {{ addFormError }}
          </p>
        </div>
      </form>

      <!-- 规则动作筛选 -->
      <div
        v-if="effectiveRules.length > 0"
        class="mb-2 flex flex-wrap items-center gap-1"
      >
        <Button
          size="xs"
          :variant="ruleActionFilter === 'all' ? 'default' : 'outline'"
          @click="ruleActionFilter = 'all'"
        >
          全部 ({{ effectiveRules.length }})
        </Button>
        <Button
          size="xs"
          :variant="ruleActionFilter === 'allow' ? 'default' : 'outline'"
          @click="ruleActionFilter = 'allow'"
        >
          放行 ({{ allowRuleCount }})
        </Button>
        <Button
          v-if="limitRuleCount > 0 || ruleActionFilter === 'limit'"
          size="xs"
          :variant="ruleActionFilter === 'limit' ? 'default' : 'outline'"
          @click="ruleActionFilter = 'limit'"
        >
          限速 ({{ limitRuleCount }})
        </Button>
        <Button
          v-if="denyRuleCount > 0 || ruleActionFilter === 'deny'"
          size="xs"
          :variant="ruleActionFilter === 'deny' ? 'default' : 'outline'"
          @click="ruleActionFilter = 'deny'"
        >
          拒绝 ({{ denyRuleCount }})
        </Button>
      </div>

      <div v-if="filteredRules.length === 0 && !isFirewallDegraded" class="py-2 text-xs text-ink-muted">
        {{ effectiveRules.length === 0 ? '当前主机未读取到托管防火墙规则。' : '当前筛选条件下没有匹配的防火墙规则。' }}
      </div>

      <div v-else-if="filteredRules.length > 0" class="overflow-x-auto">
        <table class="w-full min-w-[640px] border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-border bg-muted/50 text-xs font-medium text-muted-foreground">
              <th class="py-1.5 pl-2 pr-2 font-medium">引擎 / 方向</th>
              <th class="py-1.5 px-2 font-medium">端口与协议</th>
              <th class="py-1.5 px-2 font-medium">关联监听进程</th>
              <th class="py-1.5 px-2 font-medium">来源段</th>
              <th class="py-1.5 px-2 font-medium">动作</th>
              <th class="py-1.5 px-2 font-medium">规则说明</th>
              <th class="py-1.5 pl-2 pr-2 text-right font-medium">操作</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr
              v-for="rule in filteredRules"
              :key="rule.id"
              :data-focus-id="rule.id"
              class="transition-colors hover:bg-surface-hover"
              :class="[
                !rule.enabled ? 'opacity-65' : '',
                focusFrameClass(focusId === rule.id),
              ]"
            >
              <td class="whitespace-nowrap py-1.5 pr-2">
                <div class="flex items-center gap-1">
                  <Badge variant="outline" size="xs" mono>
                    {{ rule.engine }}
                  </Badge>
                  <Badge variant="secondary" size="xs" mono>
                    {{ rule.direction.toUpperCase() }}
                  </Badge>
                </div>
              </td>
              <td class="whitespace-nowrap py-1.5 px-2 font-mono-num font-semibold text-ink">
                <div class="inline-flex items-center gap-1.5">
                  <span>{{ rule.portProto }}</span>
                  <Badge
                    v-if="isProtectedSshRule(rule)"
                    variant="outline"
                    size="xs"
                    class="font-normal text-ink-muted"
                    title="SSH 管理端口受防锁死保护"
                  >
                    <Lock class="h-2.5 w-2.5" />
                    SSH 保护
                  </Badge>
                </div>
              </td>
              <td class="py-1.5 px-2">
                <div
                  v-if="matchedRuleProcesses(rule).length > 0"
                  class="flex flex-wrap items-center gap-1"
                >
                  <Badge
                    v-for="procLabel in matchedRuleProcesses(rule)"
                    :key="procLabel"
                    variant="secondary"
                    size="xs"
                    mono
                  >
                    {{ procLabel }}
                  </Badge>
                </div>
                <span v-else class="text-[11px] text-ink-faint">—</span>
              </td>
              <td class="whitespace-nowrap py-1.5 px-2 font-mono-num text-ink-2">
                {{ rule.source }}
              </td>
              <td class="whitespace-nowrap py-1.5 px-2">
                <Badge :variant="fwActionVariant(rule.action)" size="xs" mono>
                  {{ fwActionLabel(rule.action) }}
                </Badge>
              </td>
              <td class="max-w-[200px] truncate py-1.5 px-2 text-ink-2" :title="rule.comment || undefined">
                {{ rule.comment || '—' }}
              </td>
              <td class="whitespace-nowrap py-1.5 pl-2 text-right">
                <div class="inline-flex items-center justify-end gap-1">
                  <Button
                    v-if="rule.engine === 'ufw'"
                    size="xs"
                    variant="ghost"
                    class="h-6 px-1.5 text-[11px] text-ink-2"
                    title="将该规则填入上方表单以快速修改策略或添加新规则"
                    @click="prefillFromRule(rule)"
                  >
                    <SlidersHorizontal class="h-3 w-3" />
                    <span>调整</span>
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    class="h-6 px-2 text-[11px]"
                    :class="
                      isProtectedSshRule(rule) || rule.engine !== 'ufw'
                        ? 'text-ink-faint'
                        : 'text-status-danger hover:bg-status-danger-bg hover:text-status-danger'
                    "
                    :disabled="isProtectedSshRule(rule) || rule.engine !== 'ufw'"
                    :title="
                      isProtectedSshRule(rule)
                        ? 'SSH 管理端口受防锁死保护'
                        : rule.engine !== 'ufw'
                          ? '当前仅支持 UFW 规则删除'
                          : `删除规则 ${rule.portProto}`
                    "
                    @click="handleDeleteRule(rule)"
                  >
                    <Trash2 class="h-3 w-3" />
                    <span>删除</span>
                  </Button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </InkCard>
  </div>
</template>
