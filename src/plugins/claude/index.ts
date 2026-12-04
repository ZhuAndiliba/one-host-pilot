import { Sparkles } from 'lucide-vue-next'
import { definePlugin } from '../types'

export default definePlugin({
  id: 'claude',
  name: 'Claude 排查助手',
  shortDesc: '只读故障排查对话抽屉',
  longDesc:
    '内置原生 AI 运维排查中枢，结合主机、服务、域名作用域上下文提供只读诊断与受控调试建议，作为系统原生核心组件常驻。',
  category: 'assistant',
  categoryLabel: '助手',
  scope: 'global',
  author: 'OH Pilot Core',
  version: '1.0.0',
  builtin: true,
  toggleable: false,
  order: 95,
  icon: Sparkles,
  iconTileClass:
    'border-[var(--ds-purple-400)] bg-[var(--ds-purple-100)] text-[var(--ds-purple-900)]',
  tags: ['AI', 'Claude', '只读排查', '核心组件'],
  contributes: {
    navItems: ['排查抽屉'],
  },
  defaultEnabled: true,
  disableImpactNote: '停用后隐藏排查入口，历史会话仍保留。',
})
