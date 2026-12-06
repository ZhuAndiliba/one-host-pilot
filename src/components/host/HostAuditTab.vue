<script setup lang="ts">
import { computed, ref } from 'vue'
import { CheckCircle2, ShieldCheck, XCircle } from 'lucide-vue-next'
import type { AuditResult, ServerNode } from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import {
  AUDIT_RESULT_FILTERS,
  AUDIT_RESULT_META,
  formatAuditAction,
  formatAuditTargetType,
  formatFullLocalTime,
  formatTimeShort,
  summarizeAuditResults,
} from './hostFormat'

const props = defineProps<{
  host: ServerNode
}>()

const opsStore = useOpsStore()

type ResultFilter = 'all' | AuditResult
const resultFilter = ref<ResultFilter>('all')

const audit = computed(() => summarizeAuditResults(opsStore.getHostAuditLogs(props.host.id)))
const filteredLogs = computed(() => {
  if (resultFilter.value === 'all') return audit.value.entries
  return audit.value.entries.filter((entry) => entry.result === resultFilter.value)
})
</script>

<template>
  <div class="space-y-3">
    <!-- 顶部统计与筛选 -->
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex flex-wrap items-center gap-1.5">
        <Button
          size="xs"
          :variant="resultFilter === 'all' ? 'default' : 'outline'"
          :aria-pressed="resultFilter === 'all'"
          @click="resultFilter = 'all'"
        >
          全部 ({{ audit.entries.length }})
        </Button>
        <Button
          v-for="result in AUDIT_RESULT_FILTERS"
          :key="result"
          size="xs"
          :variant="resultFilter === result ? 'default' : 'outline'"
          :aria-pressed="resultFilter === result"
          @click="resultFilter = result"
        >
          {{ AUDIT_RESULT_META[result].label }} ({{ audit.counts[result] }})
        </Button>
      </div>
    </div>

    <InkCard :seed="`audit-list-${host.id}`" density="crisp" padding="none">
      <div v-if="filteredLogs.length === 0" class="p-4 text-xs text-ink-muted">
        当前主机在该筛选条件下暂无操作审计记录。
      </div>

      <div v-else class="overflow-x-auto">
        <table class="w-full min-w-[680px] border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-border bg-muted/50 text-xs font-medium text-muted-foreground">
              <th class="py-2 pl-3 pr-2 font-medium">时间</th>
              <th class="py-2 px-2 font-medium">操作者</th>
              <th class="py-2 px-2 font-medium">动作与对象</th>
              <th class="py-2 px-2 font-medium">确认标记</th>
              <th class="py-2 px-2 font-medium">结果</th>
              <th class="py-2 pl-2 pr-3 font-medium">审计明细</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr
              v-for="entry in filteredLogs"
              :key="entry.id"
              class="align-top transition-colors hover:bg-surface-hover"
            >
              <td
                class="whitespace-nowrap py-2 pl-3 pr-2 font-mono-num text-[11px] text-ink-2"
                :title="formatFullLocalTime(entry.timestamp)"
              >
                {{ formatTimeShort(entry.timestamp) }}
              </td>
              <td class="whitespace-nowrap py-2 px-2 font-mono-num text-[11px] text-ink">
                {{ entry.actor }}
              </td>
              <td class="py-2 px-2">
                <div class="font-medium text-ink" :title="entry.action">
                  {{ formatAuditAction(entry.action) }}
                </div>
                <div class="mt-0.5 flex flex-wrap items-center gap-1">
                  <Badge variant="outline" size="xs">
                    {{ formatAuditTargetType(entry.targetType) }}
                  </Badge>
                  <span class="font-mono-num text-[11px] text-ink-muted">
                    {{ entry.targetLabel }}
                  </span>
                </div>
              </td>
              <td class="whitespace-nowrap py-2 px-2">
                <Badge
                  v-if="entry.viaConfirmation"
                  variant="default"
                  size="xs"
                >
                  <ShieldCheck class="h-3 w-3" />
                  已确认
                </Badge>
                <Badge v-else variant="secondary" size="xs">
                  直接记录
                </Badge>
              </td>
              <td class="whitespace-nowrap py-2 px-2">
                <InkBadge
                  :status="AUDIT_RESULT_META[entry.result]?.status ?? 'muted'"
                  :label="AUDIT_RESULT_META[entry.result]?.label ?? '未知'"
                  size="xs"
                />
              </td>
              <td class="py-2 pl-2 pr-3 text-[11px] leading-relaxed text-ink-2">
                <div class="flex items-start gap-1">
                  <CheckCircle2
                    v-if="entry.result === 'success'"
                    class="mt-0.5 h-3 w-3 shrink-0 text-status-ok"
                  />
                  <XCircle
                    v-else-if="entry.result === 'blocked' || entry.result === 'failed'"
                    class="mt-0.5 h-3 w-3 shrink-0 text-status-warn"
                  />
                  <span>{{ entry.detail }}</span>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </InkCard>
  </div>
</template>
