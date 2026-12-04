<script setup lang="ts">
import { computed } from 'vue'
import { ShieldAlert, Terminal, WifiOff } from 'lucide-vue-next'
import { InkBadge } from '@/components/looseleaf'
import { Badge, Dialog } from '@/components/ui'
import { useOpsStore } from '@/stores/ops'
import { useThemeStore } from '@/stores/theme'
import type { AuditTargetType } from '@/types/domain'

const opsStore = useOpsStore()
const { isLooseleaf } = useThemeStore()

const action = computed(() => opsStore.pendingAction.value)
const isOpen = computed(() => action.value !== null)

const targetHost = computed(() =>
  action.value?.hostId ? opsStore.serverById(action.value.hostId) : undefined,
)

const isTargetDisconnected = computed(
  () => targetHost.value?.probeStatus === 'disconnected',
)

const dialogTone = computed<'warn' | 'danger'>(() =>
  action.value?.riskLevel === 'high' ? 'danger' : 'warn',
)

const TARGET_TYPE_LABELS: Record<AuditTargetType, string> = {
  host: '主机节点',
  process: '系统进程',
  systemd: 'systemd 单元',
  docker: 'Docker 容器',
  firewall: '防火墙规则',
  nginx: 'Nginx 站点',
  ssh_key: 'SSH 公钥',
  service: '业务服务',
  domain: '注册域',
  endpoint: '主机名入口',
  plugin: '内置插件',
  claude: 'Claude 只读助手',
  bt_panel: '宝塔面板',
}

function handleConfirm() {
  void opsStore.confirmPendingAction()
}

function handleCancel() {
  opsStore.cancelPendingAction()
}
</script>

<template>
  <Dialog
    :open="isOpen"
    :title="action?.title"
    :description="action?.description"
    :tone="dialogTone"
    size="md"
    :confirm-text="action?.confirmButtonText || '确认执行'"
    :confirm-loading="opsStore.isExecutingAction.value"
    :prevent-close="opsStore.isExecutingAction.value"
    cancel-text="取消"
    audit-note="确认后执行并记录操作日志"
    @confirm="handleConfirm"
    @cancel="handleCancel"
  >
    <div v-if="action" class="space-y-3">
      <!-- Structured operation metadata -->
      <div
        class="p-2.5 text-xs"
        :class="
          isLooseleaf
            ? 'll-ink-shadow-sm rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-paper-2/75'
            : 'rounded-lg border border-border bg-muted/40'
        "
      >
        <dl class="grid grid-cols-[74px_minmax(0,1fr)] gap-x-2 gap-y-1.5">
          <dt class="text-ink-muted">操作对象</dt>
          <dd class="flex flex-wrap items-center gap-1.5 font-medium text-ink">
            <span class="font-mono-num break-all">{{ action.targetLabel }}</span>
            <Badge variant="outline" size="xs">
              {{ TARGET_TYPE_LABELS[action.targetType] ?? action.targetType }}
            </Badge>
          </dd>

          <template v-if="targetHost">
            <dt class="text-ink-muted">目标节点</dt>
            <dd class="flex flex-wrap items-center gap-1.5 text-ink">
              <span class="font-hand text-[13px] font-semibold">{{ targetHost.name }}</span>
              <span class="font-mono-num text-[11px] text-ink-muted">({{ targetHost.id }})</span>
              <InkBadge
                :status="
                  targetHost.probeStatus === 'online'
                    ? 'online'
                    : targetHost.probeStatus === 'stale'
                      ? 'stale'
                      : 'offline'
                "
                :label="
                  targetHost.probeStatus === 'online'
                    ? '探针在线'
                    : targetHost.probeStatus === 'stale'
                      ? '旧样本'
                      : '探针断联'
                "
              />
            </dd>
          </template>

          <dt class="text-ink-muted">风险等级</dt>
          <dd class="flex flex-wrap items-center gap-1.5">
            <InkBadge
              :status="action.riskLevel === 'high' ? 'danger' : 'warn'"
              :label="action.riskLevel === 'high' ? '高风险变更' : '中风险变更'"
            />
            <Badge variant="secondary" size="xs" mono>
              {{ action.actionCode }}
            </Badge>
          </dd>
        </dl>
      </div>

      <!-- Disconnected host interception warning -->
      <div
        v-if="isTargetDisconnected"
        class="flex items-center gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-2.5 py-2 text-xs text-status-danger"
      >
        <WifiOff class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
        <span>目标主机探针已断联，操作将被拦截。</span>
      </div>

      <!-- Command preview -->
      <div v-if="action.commandPreview" class="space-y-1">
        <div class="font-hand flex items-center gap-1 text-[11.5px] font-semibold text-ink-2">
          <Terminal class="h-3 w-3 text-ink-muted" aria-hidden="true" />
          <span>受控动作预览</span>
        </div>
        <pre
          class="font-mono-num overflow-x-auto px-2.5 py-2 text-[11px] leading-relaxed text-ink"
          :class="
            isLooseleaf
              ? 'll-ink-shadow-sm rounded-[5px] border-[1.5px] border-[var(--ll-border)] bg-paper-2'
              : 'rounded-md border border-border bg-muted/50'
          "
        >{{ action.commandPreview }}</pre>
      </div>

      <!-- Impact summary -->
      <div class="flex items-start gap-2 rounded-[5px] border border-[var(--ll-border-subtle)] bg-paper/70 px-2.5 py-2 text-xs text-ink-2">
        <ShieldAlert class="mt-0.5 h-3.5 w-3.5 shrink-0 text-ink-muted" aria-hidden="true" />
        <p class="leading-relaxed">{{ action.impactSummary }}</p>
      </div>
    </div>
  </Dialog>
</template>
