<script setup lang="ts">
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
  useId,
  watch,
  type ComponentPublicInstance,
  type HTMLAttributes,
} from 'vue'
import {
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogPortal,
  DialogRoot,
  DialogTitle,
  DialogTrigger,
} from 'reka-ui'
import { X } from 'lucide-vue-next'
import { buildInkLinePath } from '@/lib/ink'
import { registerOverlayEscape } from '@/lib/overlayStack'
import { cn } from '@/lib/utils'
import { THEME_SETTLED_EVENT, useThemeStore } from '@/stores/theme'
import { useClaudeStore, useViewportXl } from '@/stores/claude'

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
  preventClose?: boolean
  /** Render on the elevated sheet layer (above assistant drawer & PiP) with a single unified scrim */
  elevated?: boolean
  /** Outside interaction selector ignored by non-elevated sheets (default: '[data-overlay-layer]') */
  ignoreOutsideSelector?: string
  class?: HTMLAttributes['class']
  bodyClass?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<SheetProps>(), {
  side: 'right',
  size: 'md',
  showClose: true,
  preventClose: false,
  elevated: false,
  ignoreOutsideSelector: '[data-overlay-layer]',
})

const emit = defineEmits<{
  'update:open': [open: boolean]
}>()

const { isLooseleaf } = useThemeStore()
const claudeStore = useClaudeStore()
const isXlViewport = useViewportXl()

/** True when Claude is docked side-by-side on the right edge (440px on xl+) */
const isClaudeDockedRight = computed(
  () =>
    !props.elevated &&
    claudeStore.isOpen.value &&
    claudeStore.dockMode.value === 'docked' &&
    isXlViewport.value
)

/** True when Claude is open as an overlay right drawer with its own scrim */
const isClaudeOverlayDrawerOpen = computed(
  () =>
    !props.elevated &&
    claudeStore.isOpen.value &&
    (claudeStore.dockMode.value === 'drawer' ||
      (claudeStore.dockMode.value === 'docked' && !isXlViewport.value))
)

const uid = useId()
const contentRef = ref<ComponentPublicInstance | HTMLElement | null>(null)
const box = ref({ width: 440, height: 680 })
let observer: ResizeObserver | null = null
let rafId: number | null = null

function resolveContentEl(): HTMLElement | null {
  const raw = contentRef.value
  if (!raw) return null
  if (raw instanceof HTMLElement) return raw
  const el = (raw as ComponentPublicInstance).$el
  return el instanceof HTMLElement ? el : null
}

function measureContent() {
  const el = resolveContentEl()
  if (!el) return
  const rect = el.getBoundingClientRect()
  const w = Math.max(120, Math.round(rect.width))
  const h = Math.max(120, Math.round(rect.height))
  if (w !== box.value.width || h !== box.value.height) {
    box.value = { width: w, height: h }
  }
}

function scheduleMeasureContent() {
  measureContent()
  if (typeof window === 'undefined') return
  if (rafId !== null) window.cancelAnimationFrame(rafId)
  rafId = window.requestAnimationFrame(() => {
    rafId = null
    measureContent()
  })
}

function handleThemeSettled() {
  if (isLooseleaf.value) {
    scheduleMeasureContent()
  }
}

function bindObserver() {
  observer?.disconnect()
  observer = null
  const el = resolveContentEl()
  if (!el) return
  scheduleMeasureContent()
  if (typeof ResizeObserver !== 'undefined') {
    observer = new ResizeObserver(measureContent)
    observer.observe(el)
  }
}

onMounted(() => {
  if (typeof window !== 'undefined') {
    window.addEventListener(THEME_SETTLED_EVENT, handleThemeSettled)
  }
})

watch(
  [contentRef, () => props.open, isLooseleaf],
  async () => {
    await nextTick()
    bindObserver()
  },
  { flush: 'post' }
)

onBeforeUnmount(() => {
  observer?.disconnect()
  observer = null
  if (typeof window !== 'undefined') {
    if (rafId !== null) {
      window.cancelAnimationFrame(rafId)
      rafId = null
    }
    window.removeEventListener(THEME_SETTLED_EVENT, handleThemeSettled)
  }
})

const edgePrimaryPath = computed(() => {
  if (!isLooseleaf.value) return ''
  const isHorizontal = props.side === 'bottom'
  return buildInkLinePath({
    length: isHorizontal ? box.value.width : box.value.height,
    seed: `sheet:edge:${props.side}:${uid}`,
    orientation: isHorizontal ? 'horizontal' : 'vertical',
    center: 4,
    padding: 2,
    density: 'crisp',
  })
})

const edgeSecondaryPath = computed(() => {
  if (!isLooseleaf.value) return ''
  const isHorizontal = props.side === 'bottom'
  return buildInkLinePath({
    length: isHorizontal ? box.value.width : box.value.height,
    seed: `sheet:edge2:${props.side}:${uid}`,
    orientation: isHorizontal ? 'horizontal' : 'vertical',
    center: 4.8,
    padding: 4,
    density: 'crisp',
  })
})

const sideClasses = computed(() => {
  if (props.side === 'left') {
    const widthMap: Record<SheetSize, string> = {
      sm: 'w-[260px] max-w-[86vw]',
      md: 'w-[300px] max-w-[88vw]',
      lg: 'w-[380px] max-w-[92vw]',
      xl: 'w-[480px] max-w-[94vw]',
      full: 'w-screen',
    }
    return cn(
      'll-animate-sheet-left inset-y-0 left-0 h-full',
      isLooseleaf.value
        ? 'shadow-[4px_0_0_rgba(28,25,21,0.84)] dark:shadow-[5px_0_0_rgba(5,7,10,0.95)]'
        : 'border-r border-border shadow-[var(--ds-shadow-modal)]',
      widthMap[props.size]
    )
  }

  if (props.side === 'bottom') {
    const heightMap: Record<SheetSize, string> = {
      sm: 'max-h-[42vh]',
      md: 'max-h-[62vh]',
      lg: 'max-h-[78vh]',
      xl: 'max-h-[88vh]',
      full: 'h-[94vh]',
    }
    return cn(
      'll-animate-sheet-bottom bottom-0 transition-[right] duration-200',
      isClaudeDockedRight.value ? 'left-0 right-[440px]' : 'inset-x-0 w-full',
      isLooseleaf.value
        ? 'rounded-t-[8px] shadow-[0_-4px_0_rgba(28,25,21,0.84)] dark:shadow-[0_-5px_0_rgba(5,7,10,0.95)]'
        : 'rounded-t-xl border-t border-border shadow-[var(--ds-shadow-modal)]',
      heightMap[props.size]
    )
  }

  const widthMap: Record<SheetSize, string> = {
    sm: 'w-[340px] max-w-[92vw]',
    md: 'w-[440px] max-w-[94vw]',
    lg: 'w-[560px] max-w-[96vw]',
    xl: 'w-[680px] max-w-[96vw]',
    full: 'w-screen',
  }
  return cn(
    'll-animate-sheet-right inset-y-0 h-full transition-[right] duration-200',
    isLooseleaf.value
      ? 'shadow-[-4px_0_0_rgba(28,25,21,0.84)] dark:shadow-[-5px_0_0_rgba(5,7,10,0.95)]'
      : 'border-l border-border shadow-[var(--ds-shadow-modal)]',
    widthMap[props.size],
    isClaudeDockedRight.value
      ? 'right-[440px] max-w-[calc(100vw-440px-1rem)]'
      : 'right-0'
  )
})
const localOpen = ref<boolean>(Boolean(props.open ?? props.defaultOpen))
watch(
  () => props.open,
  (next) => {
    if (next !== undefined) {
      localOpen.value = next
    }
  }
)
const isSheetOpen = computed(() => (props.open !== undefined ? props.open : localOpen.value))

const sheetZClass = computed(() =>
  props.elevated ? 'z-[var(--z-elevated-sheet)]' : 'z-[var(--z-sheet)]'
)

let unregisterEsc: (() => void) | null = null

function clearEscRegistration() {
  if (unregisterEsc) {
    unregisterEsc()
    unregisterEsc = null
  }
}

watch(
  isSheetOpen,
  (openNow) => {
    clearEscRegistration()
    if (openNow) {
      // Prevent stacking a standard Sheet underneath an open overlay Claude drawer.
      if (isClaudeOverlayDrawerOpen.value) {
        claudeStore.closeDrawer()
      }
      unregisterEsc = registerOverlayEscape(`sheet:${uid}`, () => {
        if (!props.preventClose) {
          handleOpenChange(false)
        }
      })
    }
  },
  { immediate: true }
)

// When Claude opens as an overlay drawer (non-docked, non-floating), dismiss any
// underlying non-elevated Sheet so two right-side overlay drawers & scrims never stack.
watch(isClaudeOverlayDrawerOpen, (overlayOpen) => {
  if (overlayOpen && isSheetOpen.value && !props.preventClose) {
    handleOpenChange(false)
  }
})

onBeforeUnmount(() => {
  clearEscRegistration()
})

function handleOpenChange(next: boolean) {
  localOpen.value = next
  emit('update:open', next)
}

function isTargetMatchingSelector(
  target: EventTarget | null | undefined,
  selector: string,
): boolean {
  if (!target || !selector || typeof Element === 'undefined') return false
  if (target instanceof Element) {
    return Boolean(target.closest(selector))
  }
  if (target instanceof Node && target.parentElement) {
    return Boolean(target.parentElement.closest(selector))
  }
  return false
}

function isEventInsideIgnoredLayer(e: Event): boolean {
  if (props.elevated) return false
  const selector = props.ignoreOutsideSelector?.trim()
  if (!selector) return false
  if (isTargetMatchingSelector(e.target, selector)) return true
  const detail = (e as CustomEvent<{ originalEvent?: Event }>).detail
  const orig = detail?.originalEvent
  if (orig) {
    if (isTargetMatchingSelector(orig.target, selector)) return true
    if (typeof orig.composedPath === 'function') {
      for (const node of orig.composedPath()) {
        if (isTargetMatchingSelector(node, selector)) return true
      }
    }
  }
  return false
}

function onOutsideGuard(e: Event) {
  if (props.preventClose || isEventInsideIgnoredLayer(e)) {
    e.preventDefault()
  }
}

function onEscapeKeyDown(e: KeyboardEvent) {
  // Handled centrally in LIFO order by overlayStack.ts
  e.preventDefault()
}
</script>

<template>
  <DialogRoot
    :open="open"
    :default-open="defaultOpen"
    :modal="false"
    @update:open="handleOpenChange"
  >
    <DialogTrigger v-if="$slots.trigger" as-child>
      <slot name="trigger" />
    </DialogTrigger>

    <DialogPortal>
      <div
        v-if="isSheetOpen"
        aria-hidden="true"
        :data-overlay-layer="elevated ? 'true' : undefined"
        :class="
          cn(
            'll-animate-fade-in fixed bg-[var(--ll-scrim)] backdrop-blur-[1px] transition-[right] duration-200',
            isClaudeDockedRight ? 'inset-y-0 left-0 right-[440px]' : 'inset-0',
            sheetZClass
          )
        "
        @click="!preventClose && handleOpenChange(false)"
      />
      <DialogContent
        ref="contentRef"
        :data-overlay-layer="elevated ? 'true' : undefined"
        :class="
          cn(
            'fixed flex flex-col focus:outline-none focus-visible:outline-none focus-visible:shadow-none',
            sheetZClass,
            isLooseleaf ? 'll-surface-paper text-ink' : 'bg-card text-card-foreground',
            sideClasses,
            props.class
          )
        "
        @interact-outside="onOutsideGuard"
        @pointer-down-outside="onOutsideGuard"
        @focus-outside="onOutsideGuard"
        @escape-key-down="onEscapeKeyDown"
      >
        <!-- Looseleaf Mode: Hand-Drawn Double Ink Border along Sheet Opening Edge -->
        <template v-if="isLooseleaf">
          <svg
            v-if="side === 'right'"
            aria-hidden="true"
            class="pointer-events-none absolute inset-y-0 -left-[3px] z-[20] h-full w-[8px] overflow-visible"
            :viewBox="`0 0 8 ${box.height}`"
            preserveAspectRatio="none"
          >
            <path
              :d="edgeSecondaryPath"
              fill="none"
              stroke="var(--ll-border-strong)"
              stroke-width="1.3"
              opacity="0.34"
              stroke-linecap="round"
            />
            <path
              :d="edgePrimaryPath"
              fill="none"
              stroke="var(--ll-border-strong)"
              stroke-width="2"
              stroke-linecap="round"
            />
          </svg>

          <svg
            v-else-if="side === 'left'"
            aria-hidden="true"
            class="pointer-events-none absolute inset-y-0 -right-[3px] z-[20] h-full w-[8px] overflow-visible"
            :viewBox="`0 0 8 ${box.height}`"
            preserveAspectRatio="none"
          >
            <path
              :d="edgeSecondaryPath"
              fill="none"
              stroke="var(--ll-border-strong)"
              stroke-width="1.3"
              opacity="0.34"
              stroke-linecap="round"
            />
            <path
              :d="edgePrimaryPath"
              fill="none"
              stroke="var(--ll-border-strong)"
              stroke-width="2"
              stroke-linecap="round"
            />
          </svg>

          <svg
            v-else
            aria-hidden="true"
            class="pointer-events-none absolute inset-x-0 -top-[3px] z-[20] h-[8px] w-full overflow-visible"
            :viewBox="`0 0 ${box.width} 8`"
            preserveAspectRatio="none"
          >
            <path
              :d="edgeSecondaryPath"
              fill="none"
              stroke="var(--ll-border-strong)"
              stroke-width="1.3"
              opacity="0.34"
              stroke-linecap="round"
            />
            <path
              :d="edgePrimaryPath"
              fill="none"
              stroke="var(--ll-border-strong)"
              stroke-width="2"
              stroke-linecap="round"
            />
          </svg>
        </template>

        <!-- Header -->
        <div
          v-if="$slots.header || title || description || showClose"
          :class="
            isLooseleaf
              ? 'relative z-[2] flex shrink-0 items-start justify-between gap-3 border-b border-ink-border-subtle bg-paper-2/70 px-4 py-3'
              : 'relative z-[2] flex shrink-0 items-start justify-between gap-3 border-b border-border bg-card px-4 py-3'
          "
        >
          <div class="min-w-0 flex-1">
            <slot name="header">
              <DialogTitle v-if="title" class="font-hand truncate text-[15px] font-semibold leading-snug text-ink">
                {{ title }}
              </DialogTitle>
              <DialogDescription v-if="description" class="mt-0.5 text-xs leading-snug text-ink-muted">
                {{ description }}
              </DialogDescription>
            </slot>
          </div>

          <div class="flex shrink-0 items-center gap-1.5">
            <slot name="headerExtra" />
            <DialogClose
              v-if="showClose"
              :class="
                isLooseleaf
                  ? 'inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-[5px] border border-[var(--ll-border)] bg-surface text-ink-muted shadow-[var(--ll-shadow-sm)] transition-[background-color,color,transform,box-shadow] duration-120 hover:bg-surface-hover hover:text-ink active:translate-x-[1px] active:translate-y-[1px] active:shadow-none'
                  : 'inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-[6px] border border-transparent text-muted-foreground transition-colors hover:bg-[var(--ds-gray-alpha-100)] hover:text-foreground focus-visible:outline-none focus-visible:shadow-[var(--ds-focus-ring)]'
              "
              aria-label="关闭抽屉"
            >
              <X class="h-4 w-4" />
            </DialogClose>
          </div>
        </div>

        <!-- Scrollable Body -->
        <div :class="cn('relative z-[2] min-h-0 flex-1 overflow-y-auto px-4 py-3', bodyClass)">
          <slot />
        </div>

        <!-- Optional Footer -->
        <div
          v-if="$slots.footer"
          :class="
            isLooseleaf
              ? 'relative z-[2] shrink-0 border-t border-ink-border-subtle bg-paper-2/75 px-4 py-2.5'
              : 'relative z-[2] shrink-0 border-t border-border bg-background px-4 py-2.5'
          "
        >
          <slot name="footer" />
        </div>
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
</template>
