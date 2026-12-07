import { ShieldCheck } from 'lucide-vue-next'
import { definePlugin } from '../types'

export default definePlugin({
  id: 'certificates',
  name: '自动证书',
  shortDesc: '多 CA 自动签发与续期 TLS 证书，共享 DNS 账号池并支持多目标安全下发',
  longDesc:
    '集中管理多个 ACME 账户（Let\'s Encrypt 生产与 Staging、ZeroSSL EAB、Google Trust Services EAB 及自定义 HTTPS CA）与跨插件共享 DNS 账号凭据池，不依赖域名资产插件开启即可独立完成证书基础设施配置与自动托管。',
  category: 'security',
  categoryLabel: '安全',
  scope: 'global',
  hasGlobalSettings: true,
  author: 'OH Pilot Core',
  version: '1.0.0',
  builtin: true,
  toggleable: true,
  order: 65,
  icon: ShieldCheck,
  iconTileClass:
    'border-[var(--ds-green-400)] bg-[var(--ds-green-100)] text-[var(--ds-green-900)]',
  tags: ['TLS', 'SSL', 'ACME', 'Let\'s Encrypt', 'ZeroSSL', 'Google Trust Services', 'DNS-01', '证书'],
  prerequisites: [
    '在「自动证书」页创建至少一个 ACME 账户，并配置跨插件共享 DNS 账号凭据（支持 Cloudflare、阿里云、腾讯云 DNS、DNSPod）',
  ],
  contributes: {
    navItems: ['自动证书'],
  },
  defaultEnabled: true,
  disableImpactNote:
    '停用后隐藏顶层「自动证书」入口、阻断证书管理接口并暂停后台自动续期与补发；既有 ACME 账户、证书记录与目标主机证书文件全部保留。',
})
