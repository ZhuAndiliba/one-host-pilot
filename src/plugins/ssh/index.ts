import { defineAsyncComponent } from 'vue'
import { KeyRound } from 'lucide-vue-next'
import { definePlugin } from '../types'

export default definePlugin({
  id: 'ssh',
  name: 'SSH 与公钥',
  shortDesc: '主机授权公钥与 sshd 安全策略查看',
  longDesc:
    '巡检宿主机 sshd 安全基线（端口、root 登录、密码认证、fail2ban 状态）并安全管理 authorized_keys 公钥生命周期。',
  category: 'security',
  categoryLabel: '安全',
  scope: 'none',
  author: 'OH Pilot Core',
  version: '1.0.0',
  builtin: true,
  toggleable: true,
  order: 70,
  icon: KeyRound,
  iconTileClass:
    'bg-slate-100 text-slate-600 border-slate-200/80 dark:bg-slate-800/70 dark:text-slate-300 dark:border-slate-700/60',
  tags: ['SSH', '公钥', 'sshd', '安全基线'],
  contributes: {
    hostTabs: ['SSH 与公钥'],
  },
  defaultEnabled: true,
  disableImpactNote: '停用后仅隐藏 SSH 页签，不改动主机配置。',
  hostTab: {
    id: 'ssh',
    label: 'SSH 与公钥',
    shortLabel: 'SSH',
    description: 'sshd 安全基线与授权公钥生命周期管理',
    group: 'security',
    order: 20,
    icon: KeyRound,
    component: defineAsyncComponent(() => import('@/components/host/HostSshTab.vue')),
    getProps: ({ host, detail, focusId }) => ({
      host,
      sshPolicy: detail.sshPolicy,
      sshKeys: detail.sshKeys,
      collectorState: detail.collectorStatus?.ssh,
      focusId,
    }),
    countFromDetail: (detail) => {
      const activeKeys = detail.sshKeys.filter((k) => k.status === 'active').length
      const cs = detail.collectorStatus?.ssh
      return {
        count: activeKeys,
        alert: false,
        missing: Boolean(cs && cs.status !== 'ok'),
      }
    },
  },
})
