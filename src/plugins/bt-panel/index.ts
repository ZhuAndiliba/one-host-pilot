import { defineAsyncComponent } from 'vue'
import { Boxes, Globe, Plug } from 'lucide-vue-next'
import type { DeploymentInstance } from '@/types/domain'
import { definePlugin } from '../types'

function resolveBtProjectLabel(inst: DeploymentInstance): string {
  const rawType = (inst.providerMeta?.projectType || '').trim()
  const normalized = rawType.toLowerCase()
  const lang =
    normalized === 'node' || normalized === 'nodejs'
      ? 'Node'
      : normalized === 'go' || normalized === 'golang'
        ? 'Go'
        : normalized === 'python'
          ? 'Python'
          : rawType
  return lang ? `宝塔 ${lang}` : '宝塔项目'
}

export default definePlugin({
  id: 'bt-panel',
  name: '宝塔面板',
  shortDesc: '按主机桥接宝塔项目、站点、任务与备份',
  longDesc:
    '按单台主机独立绑定宝塔面板 OpenAPI，桥接 Node/Go/Python 项目、网站站点、带备注防火墙、计划任务与数据库备份，并自动融入服务总览。',
  category: 'integration',
  categoryLabel: '桥接',
  scope: 'host',
  author: 'OH Pilot Core',
  version: '1.0.0',
  builtin: true,
  toggleable: true,
  order: 90,
  icon: Boxes,
  iconTileClass:
    'bg-purple-50 text-purple-600 border-purple-200/80 dark:bg-purple-950/60 dark:text-purple-400 dark:border-purple-800/60',
  tags: ['宝塔', '面板桥接', 'Node/Go/Python', '备份'],
  prerequisites: ['需在目标主机宝塔面板开启 API 接口并将主控 IP 加入白名单，随后在单机页签或主机设置中绑定'],
  contributes: {
    hostTabs: ['宝塔面板'],
    runtimeProviders: ['bt-project', 'bt-site'],
    serviceActions: ['宝塔项目启停与日志'],
    hostActions: ['项目启停', '站点启停', '防火墙', '计划任务', '数据库备份'],
  },
  defaultEnabled: false,
  disableImpactNote: '停用后隐藏宝塔页签，已保存绑定与历史数据保留。',
  hostTab: {
    id: 'bt-panel',
    label: '宝塔面板',
    shortLabel: '宝塔',
    description: '宝塔面板桥接：站点启停、带备注防火墙、计划任务与托管数据库备份',
    group: 'integrations',
    order: 10,
    icon: Plug,
    aliases: ['bt'],
    component: defineAsyncComponent(() => import('@/components/host/HostBtPanelTab.vue')),
    getProps: ({ host, focusId }) => ({
      host,
      focusId,
    }),
  },
  hostSettingsSection: {
    id: 'bt-panel-binding',
    title: '宝塔面板接入',
    order: 10,
    component: defineAsyncComponent(() => import('./BtHostSettingsCard.vue')),
  },
  runtimeProviders: [
    {
      runtimeType: 'bt-project',
      label: '宝塔项目',
      hostTabId: 'bt-panel',
      targetObjectLabel: '宝塔项目',
      badgeVariant: 'outline',
      icon: Boxes,
      category: 'bt',
      resolveLabel: resolveBtProjectLabel,
      supportsActions: true,
      supportsLogs: true,
    },
    {
      runtimeType: 'bt-site',
      label: '宝塔站点',
      shortLabel: '宝塔站点',
      hostTabId: 'bt-panel',
      targetObjectLabel: '宝塔站点',
      badgeVariant: 'outline',
      icon: Globe,
      category: 'bt',
      supportsActions: true,
      supportsLogs: false,
    },
  ],
})
