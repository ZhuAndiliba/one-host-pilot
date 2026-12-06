<script setup lang="ts">
import { Badge, Button } from '@/components/ui'
import type { OnePanelApp } from './api'
import OnePanelPagedList from './OnePanelPagedList.vue'
import { useOnePanelActions } from './useOnePanelActions'
import type { OnePanelInventoryState } from './useOnePanelInventory'

const props = defineProps<{ hostId: string; state: OnePanelInventoryState<OnePanelApp> }>()
const emit = defineEmits<{ 'load-page': [page: number]; 'binding-changed': [] }>()
const { available, request } = useOnePanelActions(() => props.hostId, () => props.state.data?.bindingRevision, () => emit('binding-changed'))
const commands = [{ id: 'app_start', label: '启动' }, { id: 'app_stop', label: '停止' }, { id: 'app_restart', label: '重启' }] as const

function operate(app: OnePanelApp, command: typeof commands[number]) {
  request({ action: command.id, id: app.id, name: app.name }, {
    label: command.label,
    target: app.name,
    risk: command.id === 'app_start' ? 'medium' : 'high',
    impact: app.appKey === 'openresty'
      ? '这是对整个 OpenResty 应用的操作，可能影响它提供的所有站点。若只处理一个站点，请使用单站启停。'
      : '操作会改变此 1Panel 应用的运行状态，可能影响依赖该应用的服务。',
    onAccepted: () => emit('load-page', props.state.page),
  })
}
</script>

<template>
  <OnePanelPagedList
    :seed="`one-panel-apps-${hostId}`"
    label="已安装应用"
    :state="state"
    empty-text="面板中没有已安装应用。"
    note="不主动同步应用状态；「有响应」仅指 OpenResty 状态接口可用。"
    @load-page="emit('load-page', $event)"
  >
    <table class="w-full min-w-[500px] border-collapse text-left text-xs">
      <caption class="sr-only">1Panel 已安装应用</caption>
      <thead class="border-b border-border bg-muted/40 text-ink-muted">
        <tr>
          <th scope="col" class="px-3 py-2 font-medium">应用名称</th>
          <th scope="col" class="px-3 py-2 font-medium">应用标识</th>
          <th scope="col" class="px-3 py-2 font-medium">状态</th>
          <th scope="col" class="px-3 py-2 text-right font-medium">操作</th>
        </tr>
      </thead>
      <tbody class="divide-y divide-border">
        <tr v-for="app in state.data?.items" :key="app.id" class="hover:bg-surface-hover">
          <th scope="row" class="px-3 py-1.5 font-semibold text-ink wrap-anywhere">{{ app.name || app.appKey || '未命名应用' }}</th>
          <td class="px-3 py-1.5 font-mono-num text-ink-muted wrap-anywhere">{{ app.appKey || '—' }}</td>
          <td class="px-3 py-1.5">
            <Badge :variant="app.openRestyResponsive ? 'ok' : 'muted'" size="xs">
              {{ app.openRestyResponsive ? '有响应' : '状态未读取' }}
            </Badge>
          </td>
          <td class="px-3 py-1.5 text-right">
            <div class="inline-flex flex-wrap justify-end gap-1.5">
              <Button v-for="command in commands" :key="command.id" size="xs" :disabled="!available || !app.name || !app.appKey" @click="operate(app, command)">
                {{ command.label }}
              </Button>
            </div>
          </td>
        </tr>
      </tbody>
    </table>
  </OnePanelPagedList>
</template>
