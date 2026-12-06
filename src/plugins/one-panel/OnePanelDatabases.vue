<script setup lang="ts">
import { shallowRef, watch } from 'vue'
import { Badge, Button, Select } from '@/components/ui'
import { ONE_PANEL_DB_ENGINES, onePanelApi, type OnePanelDatabase, type OnePanelDatabaseEngine, type OnePanelDatabaseInstance } from './api'
import OnePanelEvidenceSheet from './OnePanelEvidenceSheet.vue'
import OnePanelPagedList from './OnePanelPagedList.vue'
import { useOnePanelActions } from './useOnePanelActions'
import { useOnePanelInventory, type OnePanelInventoryState } from './useOnePanelInventory'

const props = defineProps<{ hostId: string; engine: OnePanelDatabaseEngine; state: OnePanelInventoryState<OnePanelDatabaseInstance> }>()
const emit = defineEmits<{ 'load-page': [page: number]; 'update:engine': [engine: OnePanelDatabaseEngine]; 'binding-changed': [] }>()
const bindingChanged = () => emit('binding-changed')
const selected = shallowRef<{ instance: OnePanelDatabaseInstance; bindingRevision: string } | null>(null)
const { state: databases, load, reset } = useOnePanelInventory((hostId, page, signal) => {
  const snapshot = selected.value
  if (!snapshot) throw new Error('No 1Panel database instance selected')
  return onePanelApi.databases(hostId, snapshot.instance, page, signal, snapshot.bindingRevision)
}, '无法读取 1Panel 数据库名录。', bindingChanged)
const { available, request } = useOnePanelActions(() => props.hostId, () => databases.value.data?.bindingRevision, bindingChanged)

function setEngine(value: string) {
  const engine = ONE_PANEL_DB_ENGINES.find((item) => item.value === value)?.value
  if (engine !== undefined) emit('update:engine', engine)
}
function listDatabases(page: number) {
  if (selected.value) void load(props.hostId, page)
}
function selectInstance(instance: OnePanelDatabaseInstance, bindingRevision?: string) {
  if (!instance.name || !bindingRevision) return
  selected.value = { instance, bindingRevision }
  reset()
  listDatabases(1)
}
function backup(db: OnePanelDatabase) {
  if (!db.canBackup || !db.name) return
  request({ action: 'database_backup', engine: db.engine, instance: db.instance, id: db.id, name: db.name }, {
    label: '本地备份', target: `${db.instance} / ${db.name}`, risk: 'medium',
    impact: '只备份选中的单个数据库到 1Panel 的本地存储。备份可能增加磁盘及数据库负载；提交后查看实际备份记录，不要重复执行。',
  })
}
watch([() => props.hostId, () => props.engine, () => props.state.data?.bindingRevision], () => { selected.value = null; reset() })
</script>

<template>
  <div class="flex min-w-0 flex-col gap-2.5">
    <div class="flex flex-wrap items-center gap-2 text-xs text-ink-muted">
      <Select :model-value="engine" :options="ONE_PANEL_DB_ENGINES" size="xs" aria-label="数据库引擎" @update:model-value="setEngine" />
      仅展示实例与数据库标识，不读取连接密码。支持的本地数据库可单库备份。
    </div>
    <OnePanelPagedList
      :seed="`one-panel-db-instances-${hostId}-${engine}`" label="数据库实例" :state="state"
      empty-text="1Panel 中没有此引擎的数据库实例。" @load-page="emit('load-page', $event)"
    >
      <table class="w-full border-collapse text-left text-xs">
        <caption class="sr-only">1Panel 数据库实例</caption>
        <thead class="border-b border-border bg-muted/40 text-ink-muted">
          <tr><th scope="col" class="px-3 py-2 font-medium">实例</th><th scope="col" class="px-3 py-2 font-medium">范围</th><th scope="col" class="px-3 py-2 text-right font-medium">数据库</th></tr>
        </thead>
        <tbody class="divide-y divide-border">
          <tr v-for="instance in state.data?.items" :key="instance.id" :class="{ 'bg-muted/40': selected?.instance.id === instance.id }">
            <th scope="row" class="px-3 py-1.5 font-medium text-ink">{{ instance.name || '—' }}</th>
            <td class="px-3 py-1.5"><Badge size="xs" variant="outline">{{ instance.scope === 'local' ? '本地' : instance.scope === 'remote' ? '远端' : '未知' }}</Badge></td>
            <td class="px-3 py-1.5 text-right">
              <Button size="xs" :disabled="!instance.name || !state.data?.bindingRevision" @click="selectInstance(instance, state.data?.bindingRevision)">查看数据库</Button>
            </td>
          </tr>
        </tbody>
      </table>
    </OnePanelPagedList>

    <template v-if="selected">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h3 class="text-xs font-semibold text-ink">{{ selected.instance.name }} · 数据库</h3>
        <Button size="xs" :loading="databases.loading" @click="listDatabases(databases.page)">刷新数据库</Button>
      </div>
      <OnePanelPagedList
        :seed="`one-panel-dbs-${hostId}-${selected.instance.name}`" label="数据库名录" :state="databases"
        empty-text="此实例没有可见的数据库。" note="备份记录不代表文件可恢复；不提供下载或恢复。" @load-page="listDatabases"
      >
        <table class="w-full min-w-[420px] border-collapse text-left text-xs">
          <caption class="sr-only">选中实例的数据库名录</caption>
          <thead class="border-b border-border bg-muted/40 text-ink-muted">
            <tr><th scope="col" class="px-3 py-2 font-medium">数据库</th><th scope="col" class="px-3 py-2 text-right font-medium">备份</th></tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr v-for="db in databases.data?.items" :key="`${databases.data?.bindingRevision ?? ''}:${db.id}`" class="hover:bg-surface-hover">
              <th scope="row" class="px-3 py-1.5 font-mono-num font-medium text-ink wrap-anywhere">{{ db.name || '—' }}</th>
              <td class="px-3 py-1.5 text-right">
                <div class="inline-flex flex-wrap items-center justify-end gap-1.5">
                  <OnePanelEvidenceSheet
                    :host-id="hostId" :target="{ kind: 'database', db }"
                    :binding-revision="databases.data?.bindingRevision" @binding-changed="bindingChanged"
                  />
                  <Button size="xs" :disabled="!available || !db.canBackup || !db.name" @click="backup(db)">立即备份</Button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </OnePanelPagedList>
    </template>
  </div>
</template>
