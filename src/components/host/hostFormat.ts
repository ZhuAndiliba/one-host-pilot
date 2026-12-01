import type { HostTabId, PluginId } from '@/types/domain'
import { useThemeStore } from '@/stores/theme'

export type HostDetailTabId =
  | 'projects'
  | 'disks'
  | 'systemd'
  | 'docker'
  | 'network'
  | 'nginx'
  | 'ssh'
  | 'audit'

export interface HostTabDefinition {
  id: HostDetailTabId
  label: string
  shortLabel: string
  /** null 表示微内核常驻栏目，不可停用 */
  pluginId: PluginId | null
  description: string
}

export const HOST_TAB_DEFINITIONS: readonly HostTabDefinition[] = [
  {
    id: 'projects',
    label: '部署项目',
    shortLabel: '项目',
    pluginId: null,
    description: '本机承载的业务项目、部署实例与未归并进程',
  },
  {
    id: 'disks',
    label: '监控与磁盘',
    shortLabel: '磁盘监控',
    pluginId: 'monitoring',
    description: '探针采样轨迹与去重后的真实挂载点容量',
  },
  {
    id: 'systemd',
    label: 'systemd',
    shortLabel: 'systemd',
    pluginId: 'systemd',
    description: '系统服务状态、journald 日志与经确认控制',
  },
  {
    id: 'docker',
    label: 'Docker',
    shortLabel: 'Docker',
    pluginId: 'docker',
    description: '容器健康度、日志预览与经确认重启',
  },
  {
    id: 'network',
    label: '网络与防火墙',
    shortLabel: '网络防墙',
    pluginId: 'network',
    description: '监听端口暴露面与 UFW / nftables 策略',
  },
  {
    id: 'nginx',
    label: 'Nginx 站点',
    shortLabel: 'Nginx',
    pluginId: 'nginx',
    description: '反代站点、TLS 证书与域名/服务互跳',
  },
  {
    id: 'ssh',
    label: 'SSH 与公钥',
    shortLabel: 'SSH',
    pluginId: 'ssh',
    description: 'sshd 安全基线与授权公钥生命周期管理',
  },
  {
    id: 'audit',
    label: '操作记录',
    shortLabel: '审计',
    pluginId: null,
    description: '本机微内核确认操作与拦截审计流水',
  },
] as const

/**
 * 将路由或异常中的 tab 参数统一映射到单机详情页 8 个标准栏目。
 * 兼容 data-core 中的 `monitoring` 与前端直跳参数 `disks`。
 */
export function normalizeHostTab(raw: unknown): HostDetailTabId | null {
  if (typeof raw !== 'string') return null
  const value = raw.trim().toLowerCase()
  if (value === 'monitoring' || value === 'disks') return 'disks'
  if (
    value === 'projects' ||
    value === 'systemd' ||
    value === 'docker' ||
    value === 'network' ||
    value === 'nginx' ||
    value === 'ssh' ||
    value === 'audit'
  ) {
    return value
  }
  return null
}

/**
 * 将 HostAnomaly.targetTab 映射到标准 HostDetailTabId。
 */
export function anomalyTabToDetailTab(tab: HostTabId): HostDetailTabId {
  return tab === 'monitoring' ? 'disks' : tab
}

export function getTabDefinition(id: HostDetailTabId): HostTabDefinition {
  return HOST_TAB_DEFINITIONS.find((t) => t.id === id) ?? HOST_TAB_DEFINITIONS[0]!
}

export function formatTimeShort(iso: string | null | undefined): string {
  if (!iso) return '—'
  // 2026-11-30T08:39:52Z -> 11-30 08:39:52
  if (iso.length >= 19 && iso.includes('T')) {
    return `${iso.slice(5, 10)} ${iso.slice(11, 19)}`
  }
  return iso
}

export function formatClockOnly(iso: string | null | undefined): string {
  if (!iso) return '—'
  if (iso.length >= 19 && iso.includes('T')) {
    return iso.slice(11, 19)
  }
  return iso
}

export function formatDateShort(iso: string | null | undefined): string {
  if (!iso) return '—'
  if (iso.length >= 10) return iso.slice(0, 10)
  return iso
}

export function formatSampleAge(ageSec: number): string {
  if (!Number.isFinite(ageSec) || ageSec < 0) return '—'
  if (ageSec < 60) return `${Math.round(ageSec)} 秒前`
  if (ageSec < 3600) {
    const mins = Math.floor(ageSec / 60)
    const secs = Math.round(ageSec % 60)
    return secs > 0 ? `${mins} 分 ${secs} 秒前` : `${mins} 分钟前`
  }
  const hours = Math.floor(ageSec / 3600)
  const mins = Math.floor((ageSec % 3600) / 60)
  return mins > 0 ? `${hours} 小时 ${mins} 分前` : `${hours} 小时前`
}

export function formatMemoryMb(memMb: number | null | undefined): string {
  if (memMb === null || memMb === undefined || !Number.isFinite(memMb)) return '缺测'
  if (memMb >= 1024) return `${(memMb / 1024).toFixed(2)} GB`
  return `${Math.round(memMb)} MB`
}

export function focusFrameClass(isFocused: boolean): string {
  if (!isFocused) return ''
  const { isLooseleaf } = useThemeStore()
  return isLooseleaf.value
    ? 'll-marker-highlight outline-2 outline-offset-1 outline-[var(--ll-border-strong)] ring-2 ring-[var(--ll-marker)] shadow-[var(--ll-shadow-hover)] transition-all duration-200'
    : 'rounded-md bg-accent/60 ring-2 ring-ring/35 transition-all duration-200'
}

/** 用于包裹 InkCard 的异常直达高亮外壳：双主题自适应高亮，不破坏栅格对齐 */
export function focusCardWrapperClass(isFocused: boolean): string {
  if (!isFocused) return ''
  const { isLooseleaf } = useThemeStore()
  return isLooseleaf.value
    ? 'll-marker-highlight -m-1 rounded-[9px] p-1 outline-2 outline-offset-1 outline-[var(--ll-border-strong)] shadow-[var(--ll-shadow-hover)] transition-all duration-200'
    : '-m-1 rounded-[calc(var(--radius)+3px)] bg-accent/40 p-1 ring-2 ring-ring/35 transition-all duration-200'
}
