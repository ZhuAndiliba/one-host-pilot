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
  DialogOverlay,
  DialogPortal,
  DialogRoot,
  DialogTitle,
  DialogTrigger,
} from 'reka-ui'
import { AlertTriangle, ShieldAlert, X } from 'lucide-vue-next'
import Button from './Button.vue'
import Input from './Input.vue'
import { buildInkDoubleRectPath, buildInkHighlightPath } from '@/lib/ink'
import { registerOverlayEscape } from '@/lib/overlayStack'
import { cn } from '@/lib/utils'
import { THEME_SETTLED_EVENT, useThemeStore } from '@/stores/theme'

export type DialogTone = 'default' | 'warn' | 'danger'
export type DialogSize = 'sm' | 'md' | 'lg'

export interface DialogProps {
  open?: boolean
  defaultOpen?: boolean
  title?: string
  description?: string
  /** Semantic severity tone; 'danger' / 'warn' emphasize kernel high-risk confirmation */
  tone?: DialogTone
  size?: DialogSize
  /** When set, renders a standard Confirm / Cancel footer if no custom #footer slot is supplied */
  confirmText?: string
  cancelText?: string
  /** Optional keyword the operator must type before confirming a destructive kernel action */
  confirmKeyword?: string
  confirmDisabled?: boolean
  confirmLoading?: boolean
  /** Optional subtle audit reminder line above footer (e.g. '该操作将写入内核审计日志') */
  auditNote?: string
  showClose?: boolean
  /** Prevent dismissing via backdrop click or Escape when confirming critical action */
  preventClose?: boolean
  class?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<DialogProps>(), {
  tone: 'default',
  size: 'md',
  cancelText: '取消',
  confirmDisabled: false,
  confirmLoading: false,
  showClose: true,
  preventClose: false,
})

const emit = defineEmits<{
  'update:open': [open: boolean]
  confirm: []
  cancel: []
}>()

const { isLooseleaf } = useThemeStore()
const uid = useId()
const typedKeyword = ref('')
const contentRef = ref<ComponentPublicInstance | HTMLElement | null>(null)
const box = ref({ width: 460, height: 280 })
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
  const h = Math.max(80, Math.round(rect.height))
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

watch(
  () => props.open,
  (isOpen) => {
    if (!isOpen) {
      typedKeyword.value = ''
    }
  }
)

const keywordMismatch = computed(() => {
  if (!props.confirmKeyword) return false
  return typedKeyword.value.trim() !== props.confirmKeyword.trim()
})

const canConfirm = computed(
  () => !props.confirmDisabled && !props.confirmLoading && !keywordMismatch.value
)

const sizeClass = computed(() => {
  switch (props.size) {
    case 'sm':
      return 'max-w-[380px]'
    case 'lg':
      return 'max-w-[600px]'
    default:
      return 'max-w-[460px]'
  }
})

const dialogFramePaths = computed(() =>
  isLooseleaf.value
    ? buildInkDoubleRectPath({
        width: box.value.width,
        height: box.value.height,
        seed: `dialog:${props.title ?? uid}`,
        radius: 7,
        inset: 2.75,
        density: 'crisp',
      })
    : null
)

const toneBarColor = computed(() => {
  if (props.tone === 'danger') return 'var(--ll-danger-bar)'
  if (props.tone === 'warn') return 'var(--ll-warn-bar)'
  return null
})

const toneBarPath = computed(() =>
  isLooseleaf.value && toneBarColor.value
    ? buildInkHighlightPath({
        width: Math.max(40, box.value.width - 20),
        height: 6,
        seed: `dialog:bar:${uid}`,
        variant: 'bracket-top',
        jitter: 1.0,
      })
    : ''
)

const localOpen = ref<boolean>(Boolean(props.open ?? props.defaultOpen))
watch(
  () => props.open,
  (next) => {
    if (next !== undefined) {
      localOpen.value = next
    }
  }
)
const isDialogOpen = computed(() => (props.open !== undefined ? props.open : localOpen.value))

let unregisterEsc: (() => void) | null = null

function clearEscRegistration() {
  if (unregisterEsc) {
    unregisterEsc()
    unregisterEsc = null
  }
}

watch(
  isDialogOpen,
  (openNow) => {
    clearEscRegistration()
    if (openNow) {
      unregisterEsc = registerOverlayEscape(`dialog:${uid}`, () => {
        if (!props.preventClose && !props.confirmLoading) {
          handleOpenChange(false)
        }
      })
    }
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  clearEscRegistration()
})

function handleOpenChange(next: boolean) {
  localOpen.value = next
  emit('update:open', next)
  if (!next) {
    emit('cancel')
  }
}

function handleCancel() {
  localOpen.value = false
  emit('cancel')
  emit('update:open', false)
}

function handleConfirm() {
  if (!canConfirm.value) return
  emit('confirm')
}

function onInteractOutside(e: Event) {
  if (props.preventClose || props.confirmLoading) {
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
    @update:open="handleOpenChange"
  >
    <DialogTrigger v-if="$slots.trigger" as-child>
      <slot name="trigger" />
    </DialogTrigger>

    <DialogPortal>
      <DialogOverlay
        data-overlay-layer="true"
        class="ll-animate-fade-in fixed inset-0 z-[var(--z-modal)] bg-[var(--ll-scrim)] backdrop-blur-[1px]"
      />
      <DialogContent
        ref="contentRef"
        data-overlay-layer="true"
        :class="
          cn(
            'll-animate-dialog-in fixed left-1/2 top-1/2 z-[var(--z-modal)] w-[calc(100vw-2rem)] -translate-x-1/2 -translate-y-1/2 focus:outline-none focus-visible:outline-none focus-visible:shadow-none',
            isLooseleaf
              ? 'll-surface-paper rounded-[var(--ll-radius)] text-ink shadow-[var(--ll-shadow-sheet)]'
              : 'overflow-hidden rounded-xl border border-border bg-card text-card-foreground shadow-[var(--ds-shadow-modal)]',
            sizeClass,
            props.class
          )
        "
        @interact-outside="onInteractOutside"
        @escape-key-down="onEscapeKeyDown"
      >
        <!-- Looseleaf Mode: Double-Pass Outer Ink Frame & Brushed Tone Bar -->
        <template v-if="isLooseleaf">
          <svg
            v-if="dialogFramePaths"
            aria-hidden="true"
            class="ll-ink-svg z-[20]"
            :viewBox="`0 0 ${box.width} ${box.height}`"
            preserveAspectRatio="none"
          >
            <path
              :d="dialogFramePaths.secondary"
              fill="none"
              stroke="var(--ll-border-strong)"
              stroke-width="1.35"
              opacity="0.34"
              stroke-linecap="round"
              stroke-linejoin="round"
            />
            <path
              :d="dialogFramePaths.primary"
              fill="none"
              stroke="var(--ll-border-strong)"
              stroke-width="2"
              stroke-linecap="round"
              stroke-linejoin="round"
            />
          </svg>

          <svg
            v-if="toneBarColor && toneBarPath"
            aria-hidden="true"
            class="pointer-events-none absolute left-[10px] top-[5px] z-[15] h-[6px] w-[calc(100%-20px)] overflow-visible"
            :viewBox="`0 0 ${Math.max(40, box.width - 20)} 6`"
            preserveAspectRatio="none"
          >
            <path
              :d="toneBarPath"
              fill="none"
              :stroke="toneBarColor"
              stroke-width="3.6"
              stroke-linecap="round"
            />
          </svg>
        </template>

        <!-- Header -->
        <div
          v-if="$slots.header || title || description"
          :class="
            cn(
              'relative z-[2] flex items-start justify-between gap-3 border-b border-border px-4 py-3',
              isLooseleaf && toneBarColor && 'pt-4'
            )
          "
        >
          <slot name="header">
            <div class="flex items-start gap-2.5 min-w-0">
              <span
                v-if="tone === 'danger'"
                :class="
                  isLooseleaf
                    ? 'mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-[5px] border-[1.5px] border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger shadow-[var(--ll-shadow-sm)]'
                    : 'mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-[6px] border border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
                "
                aria-hidden="true"
              >
                <ShieldAlert class="h-3.5 w-3.5" />
              </span>
              <span
                v-else-if="tone === 'warn'"
                :class="
                  isLooseleaf
                    ? 'mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-[5px] border-[1.5px] border-[var(--ll-warn-border)] bg-status-warn-bg text-status-warn shadow-[var(--ll-shadow-sm)]'
                    : 'mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-[6px] border border-[var(--ll-warn-border)] bg-status-warn-bg text-status-warn'
                "
                aria-hidden="true"
              >
                <AlertTriangle class="h-3.5 w-3.5" />
              </span>

              <div class="min-w-0">
                <DialogTitle v-if="title" class="font-hand text-[15px] font-semibold leading-snug text-ink">
                  {{ title }}
                </DialogTitle>
                <DialogDescription v-if="description" class="mt-0.5 text-xs leading-relaxed text-ink-muted">
                  {{ description }}
                </DialogDescription>
              </div>
            </div>
          </slot>

          <DialogClose
            v-if="showClose && !preventClose"
            :class="
              isLooseleaf
                ? 'inline-flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded-md border border-transparent text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink'
                : 'inline-flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded-[6px] border border-transparent text-muted-foreground transition-colors hover:bg-[var(--ds-gray-alpha-100)] hover:text-foreground focus-visible:outline-none focus-visible:shadow-[var(--ds-focus-ring)]'
            "
            aria-label="关闭对话框"
          >
            <X class="h-3.5 w-3.5" />
          </DialogClose>
        </div>

        <!-- Body -->
        <div class="relative z-[2] max-h-[70vh] overflow-y-auto px-4 py-3 text-[13px] leading-relaxed text-ink-2">
          <slot />

          <!-- Optional high-risk keyword confirmation input -->
          <div
            v-if="confirmKeyword"
            :class="
              isLooseleaf
                ? 'mt-3 rounded-[5px] border-[1.5px] border-dashed border-[var(--ll-border)] bg-paper-2/90 p-2.5'
                : 'mt-3 rounded-lg border border-dashed border-border bg-background p-2.5'
            "
          >
            <label class="block text-xs text-ink-2">
              请输入
              <code
                class="font-mono-num ll-marker-highlight mx-1 px-1.5 py-0.5 text-[11px] font-semibold text-ink select-all"
              >
                {{ confirmKeyword }}
              </code>
              以确认执行：
            </label>
            <Input
              v-model="typedKeyword"
              mono
              size="sm"
              class="mt-2"
              :placeholder="confirmKeyword"
              autocomplete="off"
              @keyup.enter="handleConfirm"
            />
          </div>

          <p
            v-if="auditNote"
            class="mt-3 flex items-center gap-1.5 text-[11px] text-ink-muted"
          >
            <span class="inline-block h-1.5 w-1.5 rounded-full bg-[var(--ll-marker)]" aria-hidden="true" />
            <span>{{ auditNote }}</span>
          </p>
        </div>

        <!-- Footer -->
        <div
          v-if="$slots.footer || confirmText"
          :class="
            isLooseleaf
              ? 'relative z-[2] flex items-center justify-end gap-2 rounded-b-[var(--ll-radius)] border-t border-ink-border-subtle bg-paper-2/75 px-4 py-2.5'
              : 'relative z-[2] flex items-center justify-end gap-2 border-t border-border bg-background px-4 py-2.5'
          "
        >
          <slot name="footer">
            <Button
              variant="outline"
              size="sm"
              :disabled="confirmLoading"
              @click="handleCancel"
            >
              {{ cancelText }}
            </Button>
            <Button
              :variant="tone === 'danger' ? 'destructive' : 'default'"
              size="sm"
              :disabled="!canConfirm"
              :loading="confirmLoading"
              @click="handleConfirm"
            >
              {{ confirmText }}
            </Button>
          </slot>
        </div>
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
</template>
