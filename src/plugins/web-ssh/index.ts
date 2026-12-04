import { defineAsyncComponent } from 'vue'
import { Terminal } from 'lucide-vue-next'
import { definePlugin } from '../types'

export default definePlugin({
  id: 'web-ssh',
  name: 'SSH 网页终端',
  shortDesc: '浏览器内交互式 SSH 终端，复用主控密钥与主机连接配置',
  longDesc:
    '在浏览器内直接打开低延迟交互式 xterm.js SSH 终端，通过主控 ohpd 密钥中继连接目标主机，支持终端连接前预检、字号缩放与审计追踪。',
  category: 'security',
  categoryLabel: '安全',
  scope: 'none',
  author: 'OH Pilot Core',
  version: '1.0.0',
  builtin: true,
  toggleable: true,
  order: 80,
  icon: Terminal,
  iconTileClass:
    'bg-indigo-50 text-indigo-600 border-indigo-200/80 dark:bg-indigo-950/60 dark:text-indigo-400 dark:border-indigo-800/60',
  tags: ['终端', 'WebSSH', 'xterm', '远程交互'],
  prerequisites: ['目标主机需在「主机设置」中完成主控 SSH 公钥连通测试（主控本机除外）'],
  contributes: {
    hostTabs: ['SSH 终端'],
  },
  defaultEnabled: true,
  disableImpactNote: '停用后隐藏网页终端入口并拒绝新建终端会话，不改动主机 SSH 配置。',
  hostTab: {
    id: 'terminal',
    label: 'SSH 终端',
    shortLabel: '终端',
    description: '浏览器交互式 SSH 终端，复用主控密钥与主机 SSH 连接配置',
    group: 'overview',
    order: 40,
    icon: Terminal,
    aliases: ['web-ssh'],
    component: defineAsyncComponent(() => import('@/components/host/HostTerminalTab.vue')),
    getProps: ({ host }) => ({
      host,
    }),
  },
})
