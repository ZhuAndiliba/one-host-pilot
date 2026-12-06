import { Globe } from 'lucide-vue-next'
import { definePlugin } from '../types'

export default definePlugin({
  id: 'domains',
  name: '域名资产',
  shortDesc: '域名到期、权威 DNS 解析与站点探活',
  longDesc:
    '集中管理多账号 Cloudflare、阿里云、腾讯云 DNS 与 DNSPod 域名资产，提供域名到期提醒、权威解析记录增删改查、解析一致性核验与 HTTPS 站点单点探活。',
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
    'border-[var(--ds-amber-400)] bg-[var(--ds-amber-100)] text-[var(--ds-amber-900)]',
  tags: ['DNS', 'Cloudflare', '阿里云', '腾讯云', 'DNSPod', '域名', 'TLS'],
  prerequisites: ['可选配置 Cloudflare、阿里云、腾讯云 API 3.0 或 DNSPod Token 凭据以同步权威 DNS 记录'],
  contributes: {
    navItems: ['域名资产'],
  },
  defaultEnabled: true,
  disableImpactNote: '停用后仅隐藏域名资产入口，数据已保留。',
})
