import { defineAsyncComponent } from 'vue'
import { Boxes, Plug } from 'lucide-vue-next'
import { definePlugin } from '../types'
import { ONE_PANEL_ID } from './api'

export default definePlugin({
  id: ONE_PANEL_ID,
  name: '1Panel',
  shortDesc: '按主机接入 1Panel 应用、站点、防火墙、计划任务和数据库',
  longDesc: '接入 1Panel API v1 或 v2，在各清单查看数据和记录；经过确认后可提交应用、站点、端口规则、任务和单库本地备份操作。',
  category: 'integration',
  categoryLabel: '第三方桥接',
  scope: 'host',
  author: 'OH Pilot',
  version: '0.1.0',
  builtin: true,
  toggleable: true,
  defaultEnabled: false,
  order: 92,
  icon: Boxes,
  iconTileClass: 'border-border bg-muted text-foreground',
  tags: ['1Panel', 'OpenResty', '防火墙', '计划任务', '数据库备份'],
  prerequisites: ['在 1Panel 启用 API，并将 OH Pilot 控制面的出口 IP 加入 API 白名单。'],
  contributes: { hostTabs: ['1Panel', '站点'] },
  disableImpactNote: '停用后隐藏 1Panel 入口，并从「站点」移除 1Panel 的记录；保留接入配置，不影响应用或网站运行。',
  hostTab: {
    id: ONE_PANEL_ID,
    label: '1Panel',
    description: '配置 1Panel 接入并查看已安装应用',
    group: 'integrations',
    order: 20,
    icon: Plug,
    component: defineAsyncComponent(() => import('./OnePanelHostTab.vue')),
    getProps: ({ host }) => ({ host }),
  },
  hostSettingsSection: {
    id: 'one-panel-link',
    title: '1Panel 接入',
    order: 20,
    component: defineAsyncComponent(() => import('./OnePanelHostSettingsCard.vue')),
  },
})
