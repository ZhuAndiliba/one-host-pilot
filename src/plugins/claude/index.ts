import { Sparkles } from 'lucide-vue-next'
import { definePlugin } from '../types'

export default definePlugin({
  id: 'claude',
  name: 'Claude AI 助手',
  shortDesc: '全局运维排障与带审批变更的 AI 对话助手',
  longDesc:
    '内置 AI 运维助手，结合主机、服务与域名上下文提供只读诊断、审批后执行变更及实时终端输出，作为系统内置核心功能常驻。',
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
  tags: ['AI', 'Claude', '排障助手', '审批变更'],
  contributes: {
    navItems: ['AI 对话抽屉'],
  },
  defaultEnabled: true,
  disableImpactNote: '系统内置核心功能，默认常驻运行。',
})
