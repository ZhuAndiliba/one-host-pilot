import { defineAsyncComponent } from 'vue'
import { Activity, HardDrive } from 'lucide-vue-next'
import { definePlugin } from '../types'

export default definePlugin({
  id: 'monitoring',
  name: '监控与磁盘',
  shortDesc: 'CPU、内存、负载与磁盘容量监控',
  longDesc:
    '基于主机只读探针采集的 CPU、内存、系统负载、网络吞吐及去重真实挂载点容量趋势监控，支持高水位磁盘告警与旧样本状态识别。',
  category: 'observability',
  categoryLabel: '监控',
  scope: 'none',
  author: 'OH Pilot Core',
  version: '1.0.0',
  builtin: true,
  toggleable: true,
  order: 10,
  icon: Activity,
  iconTileClass:
    'bg-blue-50 text-blue-600 border-blue-200/80 dark:bg-blue-950/60 dark:text-blue-400 dark:border-blue-800/60',
  tags: ['CPU', '内存', '磁盘', '探针指标'],
  contributes: {
    cardSummaries: ['CPU / 内存 / 负载', '磁盘使用率'],
    hostTabs: ['监控与磁盘'],
  },
  defaultEnabled: true,
  disableImpactNote: '停用后仅隐藏监控页签，历史数据已保留。',
  hostTab: {
    id: 'disks',
    label: '监控与磁盘',
    shortLabel: '磁盘监控',
    description: '探针采样轨迹与去重后的真实挂载点容量',
    group: 'overview',
    order: 20,
    icon: HardDrive,
    aliases: ['monitoring'],
    component: defineAsyncComponent(() => import('@/components/host/HostDisksTab.vue')),
    getProps: ({ host, detail, focusId }) => ({
      host,
      detail,
      focusId,
    }),
    countFromDetail: (detail, host) => {
      const badDisks = detail.disks.filter((dk) => (dk.usedPct ?? 0) >= 90).length
      return {
        count: detail.disks.length,
        alert: badDisks > 0 || host.probeStatus === 'stale',
      }
    },
  },
})
