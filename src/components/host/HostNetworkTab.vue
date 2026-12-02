<script setup lang="ts">
import { computed, ref } from 'vue'
import { Info, Network, Search, Shield } from 'lucide-vue-next'
import type { CollectorState, FirewallRule, ListeningPort, ServerNode } from '@/types/domain'
import { InkBadge, InkCard } from '@/components/looseleaf'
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

const isNetworkDegraded = computed(
  () => Boolean(props.networkCollectorState && props.networkCollectorState.status !== 'ok'),
)
const isFirewallDegraded = computed(
  () => Boolean(props.firewallCollectorState && props.firewallCollectorState.status !== 'ok'),
)

type ExposureFilter = 'all' | 'public' | 'private' | 'loopback'
const exposureFilter = ref<ExposureFilter>('all')
const searchQuery = ref('')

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

    <!-- 2. 防火墙策略规则（只读基线展示） -->
    <InkCard :seed="`network-fw-${host.id}`" density="crisp" padding="sm">
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <Shield class="h-4 w-4 text-marker" />
            <h2 class="font-hand text-[14.5px] font-semibold text-ink">防火墙策略规则</h2>
            <Badge variant="secondary" size="xs" mono>
              {{ rules.filter((r) => r.enabled).length }}/{{ rules.length }} 生效
            </Badge>
          </div>
          <span class="inline-flex items-center gap-1 text-[11px] text-ink-muted">
            <Info class="h-3.5 w-3.5 text-ink-faint" />
            只读审计视图 · 防火墙规则变更待后续接入受控执行器
          </span>
        </div>
      </template>

      <CollectorStatusNotice
        v-if="isFirewallDegraded"
        :state="firewallCollectorState"
        label="防火墙规则"
        class="mb-2"
      />

      <div v-if="filteredRules.length === 0 && !isFirewallDegraded" class="py-2 text-xs text-ink-muted">
        {{ rules.length === 0 ? '当前主机未读取到托管防火墙规则。' : '当前筛选条件下没有匹配的防火墙规则。' }}
      </div>

      <div v-else-if="filteredRules.length > 0" class="overflow-x-auto">
        <table class="w-full min-w-[520px] border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-border text-[11px] text-ink-muted">
              <th class="py-1.5 pr-3 font-medium">引擎 / 方向</th>
              <th class="py-1.5 px-3 font-medium">端口与协议</th>
              <th class="py-1.5 px-3 font-medium">来源段</th>
              <th class="py-1.5 px-3 font-medium">动作</th>
              <th v-if="hasAnyRuleComment" class="py-1.5 px-3 font-medium">规则说明</th>
              <th class="py-1.5 pl-3 text-right font-medium">状态</th>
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
                {{ rule.portProto }}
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
              <td class="py-1.5 pl-3 text-right">
                <InkBadge
                  :status="rule.enabled ? 'ok' : 'muted'"
                  :label="rule.enabled ? '已生效 · 只读' : '未启用 · 只读'"
                  size="xs"
                />
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </InkCard>
  </div>
</template>
