<script setup lang="ts">
import { computed, ref } from 'vue'
import { Info, Lock, Network, Plus, Search, Shield, Trash2 } from 'lucide-vue-next'
import type { CollectorState, FirewallRule, ListeningPort, ServerNode } from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { InkCard } from '@/components/looseleaf'
import { Badge, Button, Input } from '@/components/ui'
import CollectorStatusNotice from './CollectorStatusNotice.vue'
import { focusFrameClass } from './hostFormat'

const props = defineProps<{
  host: ServerNode
  ports: ListeningPort[]
  rules: FirewallRule[]
  networkCollectorState?: CollectorState
  firewallCollectorState?: CollectorState
  focusId: string | null
}>()

const opsStore = useOpsStore()

const isNetworkDegraded = computed(
  () => Boolean(props.networkCollectorState && props.networkCollectorState.status !== 'ok'),
)
const isFirewallDegraded = computed(
  () => Boolean(props.firewallCollectorState && props.firewallCollectorState.status !== 'ok'),
)

type ExposureFilter = 'all' | 'public' | 'private' | 'loopback'
const exposureFilter = ref<ExposureFilter>('all')
const searchQuery = ref('')

// Inline UFW add-rule form state
const newPort = ref('')
const newProto = ref<'tcp' | 'udp' | 'any'>('tcp')
const newAction = ref<'allow' | 'deny'>('allow')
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

function isProtectedSshPortSpec(rawSpec: string): boolean {
  if (portSpecCoversTarget(rawSpec, 22)) return true
  if (hostSshPort.value !== 22 && portSpecCoversTarget(rawSpec, hostSshPort.value)) return true
  return false
}

function isProtectedSshRule(rule: FirewallRule): boolean {
  return isProtectedSshPortSpec(rule.portProto)
}

const hasAnyProcessInfo = computed(() =>
  props.ports.some((p) => Boolean(p.processName?.trim()) || p.pid !== null),
)

const hasAnyRuleComment = computed(() =>
  props.rules.some((r) => Boolean(r.comment?.trim())),
)

const filteredPorts = computed(() => {
  const kw = searchQuery.value.trim().toLowerCase()
  return props.ports.filter((p) => {
    if (exposureFilter.value !== 'all' && p.exposure !== exposureFilter.value) {
      return false
    }
    if (!kw) return true
    const haystack = `${p.proto} ${p.bindAddr} ${p.port} ${p.processName} ${p.pid ?? ''} ${p.exposure} ${p.firewallAction}`.toLowerCase()
    return haystack.includes(kw)
  })
})

const filteredRules = computed(() => {
  const kw = searchQuery.value.trim().toLowerCase()
  if (!kw) return props.rules
  return props.rules.filter((r) => {
    const haystack = `${r.engine} ${r.direction} ${r.portProto} ${r.source} ${r.action} ${r.comment}`.toLowerCase()
    return haystack.includes(kw)
  })
})

const publicCount = computed(() => props.ports.filter((p) => p.exposure === 'public').length)
const privateCount = computed(() => props.ports.filter((p) => p.exposure === 'private').length)
const loopbackCount = computed(() => props.ports.filter((p) => p.exposure === 'loopback').length)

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

function handleAddRule() {
  addFormError.value = null
  const port = newPort.value.trim()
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

  if (comment.length > 64 || /[\r\n\0'"]/.test(comment)) {
    addFormError.value = '备注最多 64 字符，且不可包含引号或换行符。'
    return
  }

  if (newAction.value === 'deny' && isProtectedSshPortSpec(port)) {
    addFormError.value = '禁止封禁 SSH 管理端口，防止服务器失联。'
    return
  }

  opsStore.requestUfwAddRule(props.host.id, {
    port,
    proto: newProto.value,
    ruleAction: newAction.value,
    comment: comment || undefined,
    onSuccess: () => {
      newPort.value = ''
      newComment.value = ''
    },
  })
}

function handleDeleteRule(rule: FirewallRule) {
  if (isProtectedSshRule(rule) || rule.engine !== 'ufw') return
  opsStore.requestUfwDeleteRule(props.host.id, rule)
}
</script>

<template>
  <div class="space-y-4">
    <!-- 全局搜索框：同时过滤监听端口与防火墙规则 -->
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="relative w-full sm:w-72">
        <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" />
        <Input
          v-model="searchQuery"
          size="sm"
          placeholder="搜索端口号、协议、来源 IP 或规则…"
          class="pl-8"
        />
      </div>
      <div class="font-mono-num flex items-center gap-2 text-[11px] text-ink-muted">
        <span>端口 {{ filteredPorts.length }}/{{ ports.length }}</span>
        <span>·</span>
        <span>规则 {{ filteredRules.length }}/{{ rules.length }}</span>
      </div>
    </div>

    <!-- 1. 监听端口暴露面 -->
    <InkCard :seed="`network-ports-${host.id}`" density="crisp" padding="sm">
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <Network class="h-4 w-4 text-marker" />
            <h2 class="font-hand text-[14.5px] font-semibold text-ink">监听端口与暴露面</h2>
            <Badge variant="secondary" size="xs" mono>
              {{ ports.length }} 端口
            </Badge>
          </div>

          <div class="flex flex-wrap items-center gap-1">
            <Button
              size="xs"
              :variant="exposureFilter === 'all' ? 'default' : 'outline'"
              @click="exposureFilter = 'all'"
            >
              全部 ({{ ports.length }})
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
        v-if="ports.length > 0 && !hasAnyProcessInfo"
        class="mb-2 flex items-center gap-1.5 text-[11px] text-ink-muted"
      >
        <Info class="h-3.5 w-3.5 shrink-0 text-ink-faint" />
        <span>只读非特权探针不越权读取其他用户的进程描述符，因此已省略「进程 / PID」列。</span>
      </div>

      <div v-if="filteredPorts.length === 0 && !isNetworkDegraded" class="py-2 text-xs text-ink-muted">
        当前筛选条件下暂无监听端口。
      </div>

      <div v-else-if="filteredPorts.length > 0" class="overflow-x-auto">
        <table class="w-full min-w-[480px] border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-border text-[11px] text-ink-muted">
              <th class="py-1.5 pr-3 font-medium">协议</th>
              <th class="py-1.5 px-3 font-medium">绑定地址</th>
              <th class="py-1.5 px-3 font-medium">端口</th>
              <th v-if="hasAnyProcessInfo" class="py-1.5 px-3 font-medium">进程 / PID</th>
              <th class="py-1.5 px-3 font-medium">暴露面</th>
              <th class="py-1.5 pl-3 text-right font-medium">防火墙策略</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border/60">
            <tr
              v-for="item in filteredPorts"
              :key="item.id"
              :data-focus-id="item.id"
              class="transition-colors hover:bg-surface-hover"
              :class="focusFrameClass(focusId === item.id)"
            >
              <td class="py-1.5 pr-3">
                <Badge variant="outline" size="xs" mono>
                  {{ item.proto.toUpperCase() }}
                </Badge>
              </td>
              <td class="py-1.5 px-3 font-mono-num text-ink-2">
                {{ item.bindAddr }}
              </td>
              <td class="py-1.5 px-3 font-mono-num font-semibold text-ink">
                :{{ item.port }}
              </td>
              <td v-if="hasAnyProcessInfo" class="py-1.5 px-3 font-mono-num text-ink">
                {{ item.processName || '—' }}
                <span class="text-ink-muted">({{ item.pid ?? '—' }})</span>
              </td>
              <td class="py-1.5 px-3">
                <Badge :variant="exposureVariant(item.exposure)" size="xs">
                  {{ exposureLabel(item.exposure) }}
                </Badge>
              </td>
              <td class="py-1.5 pl-3 text-right">
                <Badge :variant="fwActionVariant(item.firewallAction)" size="xs" mono>
                  {{ fwActionLabel(item.firewallAction) }}
                </Badge>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </InkCard>

    <!-- 2. 原生 UFW 防火墙策略规则（经内核二次确认受控增删，带 SSH 防锁死保护） -->
    <InkCard :seed="`network-fw-${host.id}`" density="crisp" padding="sm">
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <Shield class="h-4 w-4 text-marker" />
            <h2 class="font-hand text-[14.5px] font-semibold text-ink">原生防火墙策略规则 (UFW)</h2>
            <Badge variant="secondary" size="xs" mono>
              {{ rules.filter((r) => r.enabled).length }}/{{ rules.length }} 生效
            </Badge>
          </div>
          <span class="inline-flex items-center gap-1 text-[11px] text-ink-muted">
            <Lock class="h-3 w-3 shrink-0 text-ink-faint" />
            SSH 管理端口（:{{ hostSshPort }}）受防锁死保护 · 变更后约 15 秒同步规则表
          </span>
        </div>
      </template>

      <CollectorStatusNotice
        v-if="isFirewallDegraded"
        :state="firewallCollectorState"
        label="防火墙规则"
        class="mb-2"
      />

      <!-- 单行紧凑 UFW 规则添加栏 -->
      <form
        class="mb-3 flex flex-wrap items-center gap-2 rounded-md border border-border bg-muted/30 p-2"
        @submit.prevent="handleAddRule"
      >
        <Input
          v-model="newPort"
          size="sm"
          mono
          placeholder="端口或范围（如 18091 或 8000:8010）"
          class="w-full sm:w-48"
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
          <option value="allow">放行</option>
          <option value="deny">拒绝</option>
        </select>

        <Input
          v-model="newComment"
          size="sm"
          placeholder="可选备注（如 OH Pilot 探针上报）"
          class="min-w-[160px] flex-1"
        />

        <Button type="submit" size="xs">
          <Plus class="h-3 w-3" />
          <span>添加规则</span>
        </Button>

        <p v-if="addFormError" class="w-full text-[11px] text-status-danger">
          {{ addFormError }}
        </p>
      </form>

      <div v-if="filteredRules.length === 0 && !isFirewallDegraded" class="py-2 text-xs text-ink-muted">
        {{ rules.length === 0 ? '当前主机未读取到托管防火墙规则。' : '当前筛选条件下没有匹配的防火墙规则。' }}
      </div>

      <div v-else-if="filteredRules.length > 0" class="overflow-x-auto">
        <table class="w-full min-w-[540px] border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-border text-[11px] text-ink-muted">
              <th class="py-1.5 pr-3 font-medium">引擎 / 方向</th>
              <th class="py-1.5 px-3 font-medium">端口与协议</th>
              <th class="py-1.5 px-3 font-medium">来源段</th>
              <th class="py-1.5 px-3 font-medium">动作</th>
              <th v-if="hasAnyRuleComment" class="py-1.5 px-3 font-medium">规则说明</th>
              <th class="py-1.5 pl-3 text-right font-medium">操作</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border/60">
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
              <td class="py-1.5 pr-3">
                <div class="flex items-center gap-1">
                  <Badge variant="outline" size="xs" mono>
                    {{ rule.engine }}
                  </Badge>
                  <Badge variant="secondary" size="xs" mono>
                    {{ rule.direction.toUpperCase() }}
                  </Badge>
                </div>
              </td>
              <td class="py-1.5 px-3 font-mono-num font-semibold text-ink">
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
              <td class="py-1.5 px-3 font-mono-num text-ink-2">
                {{ rule.source }}
              </td>
              <td class="py-1.5 px-3">
                <Badge :variant="fwActionVariant(rule.action)" size="xs" mono>
                  {{ fwActionLabel(rule.action) }}
                </Badge>
              </td>
              <td v-if="hasAnyRuleComment" class="py-1.5 px-3 text-ink-2">
                {{ rule.comment || '—' }}
              </td>
              <td class="whitespace-nowrap py-1.5 pl-3 text-right">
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
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </InkCard>
  </div>
</template>
