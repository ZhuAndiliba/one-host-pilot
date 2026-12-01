<script setup lang="ts">
import { computed, ref } from 'vue'
import { Network, Shield, ShieldCheck } from 'lucide-vue-next'
import type { FirewallRule, ListeningPort, ServerNode } from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Switch } from '@/components/ui'
import { focusFrameClass } from './hostFormat'

const props = defineProps<{
  host: ServerNode
  ports: ListeningPort[]
  rules: FirewallRule[]
  focusId: string | null
}>()

const opsStore = useOpsStore()

type ExposureFilter = 'all' | 'public' | 'private' | 'loopback'
const exposureFilter = ref<ExposureFilter>('all')

const filteredPorts = computed(() => {
  if (exposureFilter.value === 'all') return props.ports
  return props.ports.filter((p) => p.exposure === exposureFilter.value)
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

function requestToggleRule(rule: FirewallRule) {
  opsStore.requestToggleFirewallRule(props.host.id, rule.id)
}
</script>

<template>
  <div class="space-y-4">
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

      <div v-if="filteredPorts.length === 0" class="py-2 text-xs text-ink-muted">
        当前暴露面筛选下暂无监听端口。
      </div>

      <div v-else class="overflow-x-auto">
        <table class="w-full min-w-[560px] border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-[var(--ll-border)] text-[11px] text-ink-muted">
              <th class="py-1.5 pr-3 font-medium">协议</th>
              <th class="py-1.5 px-3 font-medium">绑定地址</th>
              <th class="py-1.5 px-3 font-medium">端口</th>
              <th class="py-1.5 px-3 font-medium">进程 / PID</th>
              <th class="py-1.5 px-3 font-medium">暴露面</th>
              <th class="py-1.5 pl-3 text-right font-medium">防火墙动作</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-[var(--ll-border-subtle)]">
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
              <td class="py-1.5 px-3 font-mono-num text-ink">
                {{ item.processName }}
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

    <!-- 2. 防火墙策略规则（交互切换，走内核二次确认） -->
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
            <ShieldCheck class="h-3.5 w-3.5 text-marker" />
            切换规则开关将触发内核二次确认并写入审计日志
          </span>
        </div>
      </template>

      <div v-if="rules.length === 0" class="py-2 text-xs text-ink-muted">
        当前主机未读取到托管防火墙规则。
      </div>

      <div v-else class="overflow-x-auto">
        <table class="w-full min-w-[640px] border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-[var(--ll-border)] text-[11px] text-ink-muted">
              <th class="py-1.5 pr-3 font-medium">引擎 / 方向</th>
              <th class="py-1.5 px-3 font-medium">端口与协议</th>
              <th class="py-1.5 px-3 font-medium">来源段</th>
              <th class="py-1.5 px-3 font-medium">动作</th>
              <th class="py-1.5 px-3 font-medium">规则说明</th>
              <th class="py-1.5 px-3 font-medium">状态</th>
              <th class="py-1.5 pl-3 text-right font-medium">启用 / 停用</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-[var(--ll-border-subtle)]">
            <tr
              v-for="rule in rules"
              :key="rule.id"
              :data-focus-id="rule.id"
              class="transition-colors hover:bg-surface-hover"
              :class="[
                !rule.enabled ? 'opacity-65' : '',
                focusFrameClass(focusId === rule.id),
              ]"
            >
              <td class="py-2 pr-3">
                <div class="flex items-center gap-1">
                  <Badge variant="outline" size="xs" mono>
                    {{ rule.engine }}
                  </Badge>
                  <Badge variant="secondary" size="xs" mono>
                    {{ rule.direction.toUpperCase() }}
                  </Badge>
                </div>
              </td>
              <td class="py-2 px-3 font-mono-num font-semibold text-ink">
                {{ rule.portProto }}
              </td>
              <td class="py-2 px-3 font-mono-num text-ink-2">
                {{ rule.source }}
              </td>
              <td class="py-2 px-3">
                <Badge :variant="fwActionVariant(rule.action)" size="xs" mono>
                  {{ fwActionLabel(rule.action) }}
                </Badge>
              </td>
              <td class="py-2 px-3 text-ink-2">
                {{ rule.comment }}
              </td>
              <td class="py-2 px-3">
                <InkBadge
                  :status="rule.enabled ? 'ok' : 'muted'"
                  :label="rule.enabled ? '已启用' : '已停用'"
                  size="xs"
                />
              </td>
              <td class="py-2 pl-3 text-right">
                <div class="inline-flex items-center justify-end gap-2">
                  <Switch
                    :model-value="rule.enabled"
                    size="sm"
                    :aria-label="`${rule.enabled ? '停用' : '启用'}规则 ${rule.portProto}`"
                    @update:model-value="requestToggleRule(rule)"
                  />
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </InkCard>
  </div>
</template>
