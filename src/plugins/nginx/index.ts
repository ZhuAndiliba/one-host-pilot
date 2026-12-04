import { defineAsyncComponent } from 'vue'
import { Globe, Waypoints } from 'lucide-vue-next'
import { definePlugin } from '../types'

export default definePlugin({
  id: 'nginx',
  name: 'Nginx 站点',
  shortDesc: '反代站点、TLS 证书与配置重载',
  longDesc:
    '自动发现宿主机 Nginx 反向代理站点、上游目标与 TLS 证书有效期，支持配置片段检视、域名/服务关联跳转及 nginx -t 校验后平滑重载。',
  category: 'edge',
  categoryLabel: '网络',
  scope: 'none',
  author: 'OH Pilot Core',
  version: '1.0.0',
  builtin: true,
  toggleable: true,
  order: 50,
  icon: Waypoints,
  iconTileClass:
    'border-[var(--ds-teal-400)] bg-[var(--ds-teal-100)] text-[var(--ds-teal-900)]',
  tags: ['Nginx', '反代', 'TLS', '证书'],
  contributes: {
    cardSummaries: ['Nginx 站点异常直达'],
    hostTabs: ['Nginx'],
  },
  defaultEnabled: true,
  disableImpactNote: '停用后仅隐藏 Nginx 页签，不影响站点运行。',
  hostTab: {
    id: 'nginx',
    label: 'Nginx 站点',
    shortLabel: 'Nginx',
    description: '反代站点、TLS 证书与域名/服务互跳',
    group: 'runtime',
    order: 30,
    icon: Globe,
    component: defineAsyncComponent(() => import('@/components/host/HostNginxTab.vue')),
    getProps: ({ host, detail, focusId }) => ({
      host,
      sites: detail.nginxSites,
      collectorState: detail.collectorStatus?.nginx,
      focusId,
    }),
    countFromDetail: (detail) => {
      const badSites = detail.nginxSites.filter(
        (s) => s.status === 'error' || s.status === 'warn',
      ).length
      const cs = detail.collectorStatus?.nginx
      return {
        count: detail.nginxSites.length,
        alert: badSites > 0,
        missing: Boolean(cs && cs.status !== 'ok'),
      }
    },
  },
})
