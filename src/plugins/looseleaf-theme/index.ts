import { Palette } from 'lucide-vue-next'
import { definePlugin } from '../types'

export default definePlugin({
  id: 'looseleaf-theme',
  name: '纸墨手绘主题',
  shortDesc: '手绘墨线与点阵纸外观',
  longDesc: '切换为活页点阵纸与手绘墨线视觉主题层，可在系统设置的外观主题色卡中随时切换。',
  category: 'appearance',
  categoryLabel: '外观',
  scope: 'none',
  author: 'OH Pilot Core',
  version: '1.0.0',
  builtin: true,
  toggleable: true,
  order: 100,
  icon: Palette,
  iconTileClass:
    'bg-amber-50 text-amber-700 border-amber-200/80 dark:bg-amber-950/60 dark:text-amber-300 dark:border-amber-800/60',
  tags: ['主题', '手绘', '纸墨', '外观'],
  contributes: {
    themeLayers: ['纸墨手绘外观'],
  },
  defaultEnabled: false,
  disableImpactNote: '关闭后切回默认界面风格。',
})
