<script setup lang="ts">
import { shallowRef, useId, watch } from 'vue'
import { Button, Input, Select } from '@/components/ui'
import { InkCard } from '@/components/looseleaf'
import type { OnePanelBinding, OnePanelFirewallRule } from './api'
import OnePanelPagedList from './OnePanelPagedList.vue'
import { useOnePanelActions } from './useOnePanelActions'
import type { OnePanelInventoryState } from './useOnePanelInventory'

const props = defineProps<{
  hostId: string
  apiVersion: OnePanelBinding['apiVersion']
  state: OnePanelInventoryState<OnePanelFirewallRule>
}>()
const emit = defineEmits<{ 'load-page': [page: number]; 'binding-changed': [] }>()
const fieldId = useId()
const port = shallowRef('')
const source = shallowRef('')
const protocol = shallowRef('tcp')
const error = shallowRef('')
const protocols = [{ value: 'tcp', label: 'TCP' }, { value: 'udp', label: 'UDP' }]
const { available, request } = useOnePanelActions(() => props.hostId, () => props.state.data?.bindingRevision, () => emit('binding-changed'))
watch(() => props.hostId, () => { port.value = ''; source.value = ''; protocol.value = 'tcp'; error.value = '' })

function allow() {
  const trimmedPort = port.value.trim()
  const value = Number(trimmedPort)
  const address = source.value.trim()
  const proto = protocol.value
  if (!/^\d{1,5}$/.test(trimmedPort) || value < 1 || value > 65535 || !address || (proto !== 'tcp' && proto !== 'udp')) {
    error.value = '请填写 1–65535 的单个端口、协议和明确的 IP/CIDR 来源。'
    return
  }
  error.value = ''
  request({ action: 'firewall_allow', port: value, protocol: proto, source: address }, {
    label: '放行端口', target: `${value}/${proto.toUpperCase()} ← ${address}`, targetType: 'firewall', risk: 'high',
    impact: '将在 1Panel 防火墙添加一条仅允许该来源访问指定端口的规则，放行后请确认服务具备必要的鉴权。',
    onAccepted: () => {
      port.value = ''
      source.value = ''
      emit('load-page', 1)
    },
  })
}

function remove(rule: OnePanelFirewallRule) {
  if (props.apiVersion !== 'v2' || !rule.canDelete) return
  request({ action: 'firewall_delete', ruleId: rule.id }, {
    label: '删除指定防火墙规则', target: `${rule.port}/${rule.protocol.toUpperCase()} · ${rule.address || '任意来源'}`,
    targetType: 'firewall', risk: 'high',
    impact: '删除可能影响此端口的访问；仅提交面板能精确识别的一条规则，不执行清空或关闭防火墙。',
    onAccepted: () => emit('load-page', props.state.page),
  })
}
</script>

<template>
  <div class="flex min-w-0 flex-col gap-2.5">
    <InkCard :seed="`one-panel-firewall-add-${hostId}`" density="subtle" padding="sm">
      <form class="flex flex-wrap items-end gap-2" @submit.prevent="allow">
        <div class="flex flex-col gap-1">
          <label :for="`${fieldId}-port`" class="text-xs text-ink-muted">端口</label>
          <Input :id="`${fieldId}-port`" v-model="port" size="sm" inputmode="numeric" maxlength="5" placeholder="8080" class="w-28" :disabled="!available" />
        </div>
        <Select v-model="protocol" :options="protocols" size="sm" aria-label="传输协议" class="min-w-20" :disabled="!available" />
        <div class="flex min-w-[170px] flex-1 flex-col gap-1">
          <label :for="`${fieldId}-source`" class="text-xs text-ink-muted">允许来源 IP / CIDR</label>
          <Input :id="`${fieldId}-source`" v-model="source" size="sm" maxlength="80" placeholder="192.0.2.10/32" :disabled="!available" />
        </div>
        <Button type="submit" size="sm" :disabled="!available">放行端口</Button>
        <p v-if="error" class="basis-full text-xs text-status-danger" role="alert">{{ error }}</p>
      </form>
      <p class="mt-2 text-xs text-ink-muted">
        {{ apiVersion === 'v1'
          ? '规则来自 1Panel v1。该代接口无法精确标识单条规则，删除请在原面板核对后操作。'
          : '规则来自 1Panel。只允许删除能精确识别的单条端口规则。' }}
      </p>
    </InkCard>

    <OnePanelPagedList
      :seed="`one-panel-firewall-${hostId}`" label="1Panel 防火墙规则" :state="state"
      empty-text="1Panel 未返回端口规则。" note="这是经 1Panel 读取的规则，不与主机原生防火墙清单合并。"
      @load-page="emit('load-page', $event)"
    >
      <table class="w-full min-w-[620px] border-collapse text-left text-xs">
        <caption class="sr-only">经 1Panel 读取的防火墙端口规则</caption>
        <thead class="border-b border-border bg-muted/40 text-ink-muted">
          <tr>
            <th scope="col" class="px-3 py-2 font-medium">端口 / 协议</th>
            <th scope="col" class="px-3 py-2 font-medium">来源</th>
            <th scope="col" class="px-3 py-2 font-medium">策略</th>
            <th scope="col" class="px-3 py-2 font-medium">备注</th>
            <th scope="col" class="px-3 py-2 text-right font-medium">操作</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-border">
          <tr v-for="rule in state.data?.items" :key="rule.id" class="hover:bg-surface-hover">
            <th scope="row" class="px-3 py-1.5 font-mono-num font-medium text-ink">{{ rule.port || '—' }} / {{ rule.protocol || '—' }}</th>
            <td class="px-3 py-1.5 font-mono-num text-ink-2">{{ rule.address || '—' }}</td>
            <td class="px-3 py-1.5 text-ink-2">{{ rule.action === 'accept' ? '放行' : rule.action === 'drop' ? '拒绝' : rule.action === 'reject' ? '拒收' : rule.action || '—' }}</td>
            <td class="px-3 py-1.5 text-ink-muted wrap-anywhere">{{ rule.comment || '—' }}</td>
            <td class="px-3 py-1.5 text-right whitespace-nowrap">
              <Button v-if="apiVersion === 'v2' && rule.canDelete" size="xs" :disabled="!available" @click="remove(rule)">删除规则</Button>
              <span v-else class="text-ink-muted">仅查看</span>
            </td>
          </tr>
        </tbody>
      </table>
    </OnePanelPagedList>
  </div>
</template>
