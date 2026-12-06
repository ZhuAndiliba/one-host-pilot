import { computed, onBeforeUnmount } from 'vue'
import { ApiError } from '@/lib/http'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import type { AuditTargetType, ConfirmRiskLevel } from '@/types/domain'
import {
  ONE_PANEL_BINDING_CHANGED,
  ONE_PANEL_ID,
  isOnePanelBindingChanged,
  onePanelApi,
  type OnePanelOperation,
} from './api'

interface ActionCopy {
  label: string
  target: string
  targetType?: AuditTargetType
  risk: ConfirmRiskLevel
  impact: string
  onAccepted?: () => void
}

export function useOnePanelActions(
  getHostId: () => string,
  getRevision: () => string | undefined,
  onBindingChanged?: () => void,
) {
  const ops = useOpsStore()
  const plugins = usePluginStore()
  const host = computed(() => ops.serverById(getHostId()))
  const available = computed(() => Boolean(getRevision() && host.value &&
    host.value.probeStatus !== 'disconnected' && plugins.isEnabled(ONE_PANEL_ID)))
  let mounted = true
  onBeforeUnmount(() => { mounted = false })

  function request(operation: OnePanelOperation, copy: ActionCopy) {
    const revision = getRevision()
    const node = host.value
    if (!available.value || !revision || !node) return
    const stillCurrent = () => mounted && node.id === getHostId() && revision === getRevision()
    const title = `${copy.label}「${copy.target}」`
    ops.requestConfirm({
      title,
      description: `通过 ${node.name} 的 1Panel 对「${copy.target}」执行${copy.label}。`,
      hostId: node.id,
      targetType: copy.targetType ?? 'host',
      targetObjectId: 'id' in operation ? String(operation.id) : undefined,
      targetLabel: copy.target,
      actionCode: `one_panel_${operation.action}`,
      riskLevel: copy.risk,
      confirmButtonText: `确认${copy.label}`,
      impactSummary: copy.impact,
      execute: async () => {
        try {
          const response = await onePanelApi.operate(node.id, revision, operation)
          if (!response?.ok) {
            ops.setFeedback('error', '1Panel 未确认操作，请查看当前状态，勿重复执行。')
            return
          }
          ops.setFeedback('success', response.message || '1Panel 已返回操作确认。')
          if (stillCurrent()) copy.onAccepted?.()
        } catch (error) {
          // 只采用控制面定制的反馈，不显示代理/上游的原始响应，不自动重试写请求。
          if (isOnePanelBindingChanged(error) && stillCurrent()) onBindingChanged?.()
          const body = error instanceof ApiError ? error.body as { message?: string; error?: string; result?: string } | null : null
          const isControlPlaneFeedback =
            typeof body?.result === 'string' || body?.error === ONE_PANEL_BINDING_CHANGED
          const trimmedMessage = typeof body?.message === 'string' ? body.message.trim() : ''
          const message = isControlPlaneFeedback && trimmedMessage
            ? trimmedMessage
            : body?.error === 'plugin_disabled' ? '1Panel 插件已停用。'
            : '未确认 1Panel 操作结果，请核对状态或记录，勿直接重试。'
          ops.setFeedback('error', message)
        } finally {
          void ops.refreshAuditLogs()
        }
      },
    })
  }

  return { available, request }
}
