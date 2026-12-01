import type { HTMLAttributes } from 'vue'
import type { InkDensity, InkSeed } from '@/lib/ink'

export type InkCardStatus =
  | 'none'
  | 'ok'
  | 'normal'
  | 'online'
  | 'warn'
  | 'degraded'
  | 'danger'
  | 'error'
  | 'stale'
  | 'offline'
  | 'muted'

export interface InkCardProps {
  seed?: InkSeed
  density?: InkDensity
  radius?: number
  status?: InkCardStatus
  statusPosition?: 'left' | 'top'
  padding?: 'none' | 'xs' | 'sm' | 'md'
  interactive?: boolean
  selected?: boolean
  stale?: boolean
  as?: 'div' | 'section' | 'article' | 'aside'
  class?: HTMLAttributes['class']
}

export interface InkDividerProps {
  seed?: InkSeed
  orientation?: 'horizontal' | 'vertical'
  dashed?: boolean
  tone?: 'subtle' | 'default' | 'strong'
  density?: InkDensity
  label?: string
  class?: HTMLAttributes['class']
}

export type InkBadgeStatus =
  | 'online'
  | 'degraded'
  | 'offline'
  | 'stale'
  | 'missing'
  | 'ok'
  | 'normal'
  | 'warn'
  | 'error'
  | 'danger'
  | 'unknown'
  | 'muted'
  | 'accent'

export interface InkBadgeProps {
  status?: InkBadgeStatus
  label?: string
  dot?: boolean
  size?: 'xs' | 'sm'
  dashed?: boolean
  seed?: InkSeed
  class?: HTMLAttributes['class']
}

export type MetricReadingTone = 'auto' | 'normal' | 'ok' | 'warn' | 'danger' | 'muted'

export interface MetricReadingProps {
  label?: string
  value: number | string | null | undefined
  unit?: string
  decimals?: number
  secondary?: string | null
  percent?: number | null
  showBar?: boolean
  stale?: boolean
  staleText?: string
  missingText?: string
  warnAt?: number
  dangerAt?: number
  tone?: MetricReadingTone
  layout?: 'stacked' | 'row' | 'inline'
  align?: 'left' | 'right'
  title?: string
  class?: HTMLAttributes['class']
}
