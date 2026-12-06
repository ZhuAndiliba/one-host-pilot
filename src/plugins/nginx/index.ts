import { Waypoints } from 'lucide-vue-next'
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
    hostTabs: ['站点'],
  },
  defaultEnabled: true,
  disableImpactNote: '停用后隐藏「站点」里的本机 Nginx 记录及重载入口，不影响站点运行。',
})
