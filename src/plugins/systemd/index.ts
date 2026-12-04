import { defineAsyncComponent } from 'vue'
import { Cog, Cpu, Terminal } from 'lucide-vue-next'
import { definePlugin } from '../types'

export default definePlugin({
  id: 'systemd',
  name: 'systemd 服务',
  shortDesc: '系统服务状态、日志与启停重启',
  longDesc:
    '查看 Linux 主机 systemd 单元运行态与 journald 实时日志，支持单元文件检视编辑及经统一确认弹窗保护的启停、重载与重启操作。',
  category: 'runtime',
  categoryLabel: '运行时',
  scope: 'none',
  author: 'OH Pilot Core',
  version: '1.0.0',
  builtin: true,
  toggleable: true,
  order: 20,
  icon: Cpu,
  iconTileClass:
    'bg-amber-50 text-amber-600 border-amber-200/80 dark:bg-amber-950/60 dark:text-amber-400 dark:border-amber-800/60',
  tags: ['systemd', '守护进程', 'journald', '服务管理'],
  contributes: {
    cardSummaries: ['systemd 异常直达'],
    hostTabs: ['systemd'],
  },
  defaultEnabled: true,
  disableImpactNote: '停用后仅隐藏 systemd 页签，不影响主机服务。',
  hostTab: {
    id: 'systemd',
    label: 'systemd',
    shortLabel: 'systemd',
    description: '系统服务状态、journald 日志与经确认控制',
    group: 'runtime',
    order: 20,
    icon: Cog,
    component: defineAsyncComponent(() => import('@/components/host/HostSystemdTab.vue')),
    getProps: ({ host, detail, focusId }) => ({
      host,
      units: detail.systemdUnits,
      collectorState: detail.collectorStatus?.systemd,
      focusId,
    }),
    countFromDetail: (detail) => {
      const failedUnits = detail.systemdUnits.filter((u) => u.activeState !== 'active').length
      const cs = detail.collectorStatus?.systemd
      return {
        count: detail.systemdUnits.length,
        alert: failedUnits > 0,
        missing: Boolean(cs && cs.status !== 'ok'),
      }
    },
  },
  runtimeProviders: [
    {
      runtimeType: 'systemd',
      label: 'systemd',
      shortLabel: 'systemd',
      hostTabId: 'systemd',
      targetObjectLabel: '单元',
      badgeVariant: 'secondary',
      icon: Terminal,
      category: 'systemd',
      supportsActions: true,
      supportsLogs: true,
    },
  ],
})
