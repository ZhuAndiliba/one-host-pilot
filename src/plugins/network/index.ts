import { defineAsyncComponent } from 'vue'
import { Network, Shield } from 'lucide-vue-next'
import { definePlugin } from '../types'

export default definePlugin({
  id: 'network',
  name: '网络与防火墙',
  shortDesc: '监听端口与 UFW 防火墙规则管理',
  longDesc:
    '实时扫描宿主机 TCP/UDP 监听端口、进程归属与公网暴露面，并支持 UFW / nftables 防火墙规则查看与安全变更。',
  category: 'edge',
  categoryLabel: '网络',
  scope: 'none',
  author: 'OH Pilot Core',
  version: '1.0.0',
  builtin: true,
  toggleable: true,
  order: 40,
  icon: Network,
  iconTileClass:
    'bg-emerald-50 text-emerald-600 border-emerald-200/80 dark:bg-emerald-950/60 dark:text-emerald-400 dark:border-emerald-800/60',
  tags: ['端口', '防火墙', 'UFW', 'nftables'],
  contributes: {
    hostTabs: ['网络与防火墙'],
  },
  defaultEnabled: true,
  disableImpactNote: '停用后仅隐藏网络页签，主机防火墙规则不变。',
  hostTab: {
    id: 'network',
    label: '网络与防火墙',
    shortLabel: '网络防墙',
    description: '监听端口暴露面与 UFW / nftables 策略',
    group: 'security',
    order: 10,
    icon: Shield,
    component: defineAsyncComponent(() => import('@/components/host/HostNetworkTab.vue')),
    getProps: ({ host, detail, focusId }) => ({
      host,
      ports: detail.listeningPorts,
      rules: detail.firewallRules,
      networkCollectorState: detail.collectorStatus?.network,
      firewallCollectorState: detail.collectorStatus?.firewall,
      focusId,
    }),
    countFromDetail: (detail) => {
      const netCs = detail.collectorStatus?.network
      const fwCs = detail.collectorStatus?.firewall
      return {
        count: detail.listeningPorts.length,
        alert: false,
        missing: Boolean((netCs && netCs.status !== 'ok') || (fwCs && fwCs.status !== 'ok')),
      }
    },
  },
})
