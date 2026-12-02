<script setup lang="ts">
import { computed, ref } from 'vue'
import { CheckCircle2, ScrollText, ShieldCheck, XCircle } from 'lucide-vue-next'
import type { AuditLogEntry, AuditResult, ServerNode } from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import { formatAuditAction, formatFullLocalTime, formatTimeShort } from './hostFormat'

const props = defineProps<{
  host: ServerNode
}>()

const opsStore = useOpsStore()

type ResultFilter = 'all' | AuditResult
const resultFilter = ref<ResultFilter>('all')

const hostLogs = computed<AuditLogEntry[]>(() =>
  opsStore.getHostAuditLogs(props.host.id),
)

const successCount = computed(
  () => hostLogs.value.filter((l) => l.result === 'success').length,
)
const blockedCount = computed(
  () => hostLogs.value.filter((l) => l.result === 'blocked').length,
)
const failedCount = computed(
  () => hostLogs.value.filter((l) => l.result === 'failed').length,
)

const filteredLogs = computed(() => {
  if (resultFilter.value === 'all') return hostLogs.value
  return hostLogs.value.filter((l) => l.result === resultFilter.value)
})

function resultBadgeStatus(result: AuditResult) {
  if (result === 'success') return 'ok'
  if (result === 'blocked') return 'warn'
  return 'danger'
}

function resultLabel(result: AuditResult): string {
  if (result === 'success') return '成功'
  if (result === 'blocked') return '已拦截'
  return '失败'
}

function targetTypeLabel(type: AuditLogEntry['targetType']): string {
  switch (type) {
    case 'host':
      return '主机'
    case 'systemd':
      return 'systemd'
    case 'docker':
      return 'Docker'
    case 'firewall':
      return '防火墙'
    case 'nginx':
      return 'Nginx'
    case 'ssh_key':
      return 'SSH 公钥'
    case 'service':
      return '业务服务'
    case 'domain':
      return '注册域'
    case 'endpoint':
      return '域名入口'
    case 'plugin':
      return '插件'
    case 'claude':
      return 'Claude 只读'
    case 'bt_panel':
      return '宝塔面板'
    default:
      return type
  }
}
</script>

<template>
  <div class="space-y-3">
    <!-- 顶部统计与筛选 -->
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex flex-wrap items-center gap-1.5">
        <Button
          size="xs"
          :variant="resultFilter === 'all' ? 'default' : 'outline'"
          @click="resultFilter = 'all'"
        >
          全部 ({{ hostLogs.length }})
        </Button>
        <Button
          size="xs"
          :variant="resultFilter === 'success' ? 'default' : 'outline'"
          @click="resultFilter = 'success'"
        >
          成功 ({{ successCount }})
        </Button>
        <Button
          size="xs"
          :variant="resultFilter === 'blocked' ? 'default' : 'outline'"
          @click="resultFilter = 'blocked'"
        >
          内核拦截 ({{ blockedCount }})
        </Button>
        <Button
          v-if="failedCount > 0"
          size="xs"
          :variant="resultFilter === 'failed' ? 'default' : 'outline'"
          @click="resultFilter = 'failed'"
        >
          失败 ({{ failedCount }})
        </Button>
      </div>

      <span class="inline-flex items-center gap-1 text-[11px] text-ink-muted">
        <ScrollText class="h-3.5 w-3.5 text-marker" />
        微内核实时审计流水（本机写操作、断联拦截与只读保护均在此即时留痕）
      </span>
    </div>

    <InkCard :seed="`audit-list-${host.id}`" density="crisp" padding="none">
      <div v-if="filteredLogs.length === 0" class="p-4 text-xs text-ink-muted">
        当前主机在该筛选条件下暂无操作审计记录。
      </div>

      <div v-else class="overflow-x-auto">
        <table class="w-full min-w-[680px] border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-[var(--ll-border)] bg-paper/70 text-[11px] text-ink-muted">
              <th class="py-2 pl-3 pr-2 font-medium">时间</th>
              <th class="py-2 px-2 font-medium">操作者</th>
              <th class="py-2 px-2 font-medium">动作与对象</th>
              <th class="py-2 px-2 font-medium">确认标记</th>
              <th class="py-2 px-2 font-medium">结果</th>
              <th class="py-2 pl-2 pr-3 font-medium">审计明细</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-[var(--ll-border-subtle)]">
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
                    {{ targetTypeLabel(entry.targetType) }}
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
                  内核二次确认
                </Badge>
                <Badge v-else variant="secondary" size="xs">
                  直接记录
                </Badge>
              </td>
              <td class="whitespace-nowrap py-2 px-2">
                <InkBadge
                  :status="resultBadgeStatus(entry.result)"
                  :label="resultLabel(entry.result)"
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
                    v-else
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
