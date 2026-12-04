import type { HTMLAttributes } from 'vue'
import type { PrimitiveProps } from 'reka-ui'

export type ButtonVariant =
  | 'default'
  | 'outline'
  | 'secondary'
  | 'ghost'
  | 'destructive'
  | 'destructive-outline'
  | 'link'

export type ButtonSize = 'xs' | 'sm' | 'default' | 'lg' | 'icon' | 'icon-sm'

export interface ButtonProps extends PrimitiveProps {
  variant?: ButtonVariant
  size?: ButtonSize
  type?: 'button' | 'submit' | 'reset'
  disabled?: boolean
  loading?: boolean
  class?: HTMLAttributes['class']
}

export interface InputProps {
  modelValue?: string | number
  type?: string
  placeholder?: string
  disabled?: boolean
  readonly?: boolean
  mono?: boolean
  size?: 'sm' | 'default'
  id?: string
  name?: string
  autocomplete?: string
  class?: HTMLAttributes['class']
}

export interface SwitchProps {
  modelValue?: boolean
  defaultValue?: boolean
  disabled?: boolean
  id?: string
  name?: string
  ariaLabel?: string
  size?: 'sm' | 'default'
  class?: HTMLAttributes['class']
}

export type BadgeVariant =
  | 'default'
  | 'secondary'
  | 'outline'
  | 'ok'
  | 'warn'
  | 'danger'
  | 'stale'
  | 'muted'

export type BadgeSize = 'xs' | 'sm'

export interface BadgeProps {
  variant?: BadgeVariant
  size?: BadgeSize
  mono?: boolean
  class?: HTMLAttributes['class']
}

export interface TabsProps {
  modelValue?: string | number
  defaultValue?: string | number
  orientation?: 'horizontal' | 'vertical'
  activationMode?: 'automatic' | 'manual'
  class?: HTMLAttributes['class']
}

export interface TabsListProps {
  variant?: 'underline' | 'pill'
  loop?: boolean
  class?: HTMLAttributes['class']
}

export interface TabsTriggerProps {
  value: string | number
  disabled?: boolean
  class?: HTMLAttributes['class']
}

export interface TabsContentProps {
  value: string | number
  forceMount?: boolean
  class?: HTMLAttributes['class']
}

export type DialogTone = 'default' | 'warn' | 'danger'
export type DialogSize = 'sm' | 'md' | 'lg'

export interface DialogProps {
  open?: boolean
  defaultOpen?: boolean
  title?: string
  description?: string
  tone?: DialogTone
  size?: DialogSize
  confirmText?: string
  cancelText?: string
  confirmKeyword?: string
  confirmDisabled?: boolean
  confirmLoading?: boolean
  auditNote?: string
  showClose?: boolean
  preventClose?: boolean
  class?: HTMLAttributes['class']
}

export type SheetSide = 'right' | 'left' | 'bottom'
export type SheetSize = 'sm' | 'md' | 'lg' | 'xl' | 'full'

export interface SheetProps {
  open?: boolean
  defaultOpen?: boolean
  side?: SheetSide
  size?: SheetSize
  title?: string
  description?: string
  showClose?: boolean
  class?: HTMLAttributes['class']
  bodyClass?: HTMLAttributes['class']
}

export type SelectSize = 'xs' | 'sm' | 'default'

export interface SelectOption {
  value: string
  label: string
  disabled?: boolean
}

export interface SelectProps {
  modelValue?: string
  options: readonly SelectOption[]
  placeholder?: string
  ariaLabel?: string
  size?: SelectSize
  disabled?: boolean
  class?: HTMLAttributes['class']
  contentClass?: HTMLAttributes['class']
}

export interface TooltipProps {
  content?: string
  side?: 'top' | 'right' | 'bottom' | 'left'
  align?: 'start' | 'center' | 'end'
  sideOffset?: number
  delayDuration?: number
  disabled?: boolean
  class?: HTMLAttributes['class']
}
