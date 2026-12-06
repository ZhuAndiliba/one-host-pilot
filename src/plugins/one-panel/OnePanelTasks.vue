<script setup lang="ts">
import { Badge, Button } from '@/components/ui'
import { onePanelResultStatus, type OnePanelCronjob } from './api'
import OnePanelEvidenceSheet from './OnePanelEvidenceSheet.vue'
import OnePanelPagedList from './OnePanelPagedList.vue'
import { useOnePanelActions } from './useOnePanelActions'
import type { OnePanelInventoryState } from './useOnePanelInventory'

const props = defineProps<{ hostId: string; state: OnePanelInventoryState<OnePanelCronjob> }>()
const emit = defineEmits<{ 'load-page': [page: number]; 'binding-changed': [] }>()
const bindingChanged = () => emit('binding-changed')
const { available, request } = useOnePanelActions(() => props.hostId, () => props.state.data?.bindingRevision, bindingChanged)

function isEnabled(job: OnePanelCronjob) { return job.status.toLowerCase() === 'enable' }
function knownSchedule(job: OnePanelCronjob) { return ['enable', 'disable'].includes(job.status.toLowerCase()) }

function operate(job: OnePanelCronjob, runOnce: boolean) {
  if (!runOnce && !knownSchedule(job)) return
  const enabled = isEnabled(job)
  request({ action: runOnce ? 'task_run' : enabled ? 'task_disable' : 'task_enable', id: job.id, name: job.name }, {
    label: runOnce ? '立即执行' : enabled ? '停用调度' : '启用调度', target: job.name,
    risk: runOnce ? 'high' : 'medium',
    impact: runOnce
      ? '1Panel 将以任务既有配置执行一次。可能产生写入、流量或备份，请先核对任务用途；本页不修改脚本或参数。'
      : '只切换后续调度，不会中止正在运行的任务。',
    onAccepted: () => emit('load-page', props.state.page),
  })
}

function taskStatus(value: string) {
  switch (value.toLowerCase()) {
    case 'enable': return { variant: 'ok', label: '已启用' } as const
    case 'disable': return { variant: 'muted', label: '已停用' } as const
    default: return { variant: 'muted', label: '未知' } as const
  }
}
</script>

<template>
  <OnePanelPagedList
    :seed="`one-panel-tasks-${hostId}`"
    label="计划任务"
    :state="state"
    empty-text="面板中没有计划任务。"
    note="调度状态与每次执行结果分开显示；立即执行不会修改任务配置。"
    @load-page="emit('load-page', $event)"
  >
    <table class="w-full min-w-[690px] border-collapse text-left text-xs">
      <caption class="sr-only">1Panel 计划任务</caption>
      <thead class="border-b border-border bg-muted/40 text-ink-muted">
        <tr>
          <th scope="col" class="px-3 py-2 font-medium">任务名称</th>
          <th scope="col" class="px-3 py-2 font-medium">调度</th>
          <th scope="col" class="px-3 py-2 font-medium">任务状态</th>
          <th scope="col" class="px-3 py-2 font-medium">最近执行</th>
          <th scope="col" class="px-3 py-2 text-right font-medium">明细</th>
        </tr>
      </thead>
      <tbody class="divide-y divide-border">
        <tr v-for="job in state.data?.items" :key="`${state.data?.bindingRevision ?? ''}:${job.id}`" class="hover:bg-surface-hover">
          <th scope="row" class="px-3 py-1.5 font-semibold text-ink wrap-anywhere">{{ job.name || '未命名任务' }}</th>
          <td class="px-3 py-1.5 font-mono-num text-ink-muted">{{ job.spec || '—' }}</td>
          <td class="px-3 py-1.5 whitespace-nowrap"><Badge size="xs" :variant="taskStatus(job.status).variant">{{ taskStatus(job.status).label }}</Badge></td>
          <td class="px-3 py-1.5">
            <div class="flex flex-wrap items-center gap-1.5 font-mono-num text-ink-muted">
              <span>{{ job.lastRecordTime && job.lastRecordTime !== '-' ? job.lastRecordTime : '—' }}</span>
              <Badge v-if="job.lastRecordStatus" size="xs" :variant="onePanelResultStatus(job.lastRecordStatus).variant">{{ onePanelResultStatus(job.lastRecordStatus).label }}</Badge>
            </div>
          </td>
          <td class="px-3 py-1.5 text-right">
            <div class="inline-flex flex-wrap justify-end gap-1.5">
              <OnePanelEvidenceSheet
                :host-id="hostId" :target="{ kind: 'cronjob', id: job.id, name: job.name }"
                :binding-revision="state.data?.bindingRevision" @binding-changed="bindingChanged"
              />
              <Button size="xs" :disabled="!available || !job.name" @click="operate(job, true)">立即执行</Button>
              <Button v-if="knownSchedule(job)" size="xs" :disabled="!available || !job.name" @click="operate(job, false)">{{ isEnabled(job) ? '停用调度' : '启用调度' }}</Button>
            </div>
          </td>
        </tr>
      </tbody>
    </table>
  </OnePanelPagedList>
</template>
