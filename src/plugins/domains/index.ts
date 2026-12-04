import { Globe } from 'lucide-vue-next'
import { definePlugin } from '../types'

export default definePlugin({
  id: 'domains',
  name: '域名资产',
  shortDesc: '域名到期、权威 DNS 解析与站点探活',
  longDesc:
    '集中管理多账号 Cloudflare 与阿里云 DNS 域名资产，提供域名到期提醒、权威解析记录增删改查、解析一致性核验与 HTTPS 站点单点探活。',
  category: 'edge',
  categoryLabel: '网络',
  scope: 'global',
  hasGlobalSettings: true,
  author: 'OH Pilot Core',
  version: '1.0.0',
  builtin: true,
  toggleable: true,
  order: 60,
  icon: Globe,
  iconTileClass:
    'bg-orange-50 text-orange-600 border-orange-200/80 dark:bg-orange-950/60 dark:text-orange-400 dark:border-orange-800/60',
  tags: ['DNS', 'Cloudflare', '阿里云', '域名', 'TLS'],
  prerequisites: ['可选配置 Cloudflare API Token 或阿里云 AccessKey 以同步权威 DNS 记录'],
  contributes: {
    navItems: ['域名资产'],
  },
  defaultEnabled: true,
  disableImpactNote: '停用后仅隐藏域名资产入口，数据已保留。',
})
