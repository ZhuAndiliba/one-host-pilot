<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch, type HTMLAttributes } from 'vue'
import { buildInkDoubleRectPath, buildInkMarkerSweepPath } from '@/lib/ink'
import { cn } from '@/lib/utils'
import { THEME_SETTLED_EVENT, useThemeStore } from '@/stores/theme'

export interface InputProps {
  modelValue?: string | number
  type?: string
  placeholder?: string
  disabled?: boolean
  readonly?: boolean
  /** Use monospace tabular font for IPs, ports, fingerprints, hostnames */
  mono?: boolean
  size?: 'sm' | 'default'
  id?: string
  name?: string
  autocomplete?: string
  maxlength?: number | string
  class?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<InputProps>(), {
  type: 'text',
  disabled: false,
  readonly: false,
  mono: false,
  size: 'default',
})

const emit = defineEmits<{
  'update:modelValue': [value: string]
}>()

const { isLooseleaf, isDark, themeRevision } = useThemeStore()
const uid = useId()
const inputRef = ref<HTMLInputElement | null>(null)
const box = ref({ width: 220, height: 32 })
const isFocused = ref(false)

/**
 * Treat non-login `type="password"` fields (API keys, tokens, secrets) as masked secret
 * inputs rather than browser credentials so Chrome/Edge/Safari/1Password/Bitwarden never
 * autofill the OH Pilot admin login key into Claude, Baota, Cloudflare, or Aliyun fields.
 * True login fields pass `autocomplete="current-password"` and keep native password behavior.
 */
const supportsTextSecurity =
  typeof window !== 'undefined' &&
  typeof CSS !== 'undefined' &&
  typeof CSS.supports === 'function' &&
  (CSS.supports('-webkit-text-security', 'disc') || CSS.supports('text-security', 'disc'))

const isNonLoginSecret = computed(
  () => props.type === 'password' && props.autocomplete !== 'current-password',
)
const useCssSecretMask = computed(() => isNonLoginSecret.value && supportsTextSecurity)
const secretFallbackUnlocked = ref(false)

const effectiveType = computed(() => (useCssSecretMask.value ? 'text' : props.type))
const effectiveAutocomplete = computed(() => {
  if (isNonLoginSecret.value) {
    return useCssSecretMask.value ? 'off' : 'new-password'
  }
  return props.autocomplete
})
const effectiveReadonly = computed(() => {
  if (props.readonly) return true
  // Fallback for browsers without `-webkit-text-security` (e.g. Firefox): keep empty
  // non-login password inputs readonly until explicit user focus/pointer interaction.
  if (
    isNonLoginSecret.value &&
    !useCssSecretMask.value &&
    !secretFallbackUnlocked.value &&
    String(props.modelValue ?? '').length === 0
  ) {
    return true
  }
  return false
})
const shouldApplySecretMaskClass = computed(
  () => useCssSecretMask.value && String(props.modelValue ?? '').length > 0,
)

function handleFocus() {
  isFocused.value = true
  if (isNonLoginSecret.value && !useCssSecretMask.value) {
    secretFallbackUnlocked.value = true
  }
}

function handlePointerDown() {
  if (isNonLoginSecret.value && !useCssSecretMask.value) {
    secretFallbackUnlocked.value = true
  }
}

let resizeObserver: ResizeObserver | null = null
let rafId: number | null = null

function measure() {
  const el = inputRef.value
  if (!el) return
  const rect = el.getBoundingClientRect()
  const w = Math.max(40, Math.round(rect.width))
  const h = Math.max(24, Math.round(rect.height))
  if (w !== box.value.width || h !== box.value.height) {
    box.value = { width: w, height: h }
  }
}

function scheduleMeasure() {
  measure()
  if (typeof window === 'undefined') return
  if (rafId !== null) window.cancelAnimationFrame(rafId)
  rafId = window.requestAnimationFrame(() => {
    rafId = null
    measure()
  })
}

function handleThemeSettled() {
  if (isLooseleaf.value) {
    scheduleMeasure()
  }
}

onMounted(() => {
  if (!inputRef.value) return
  scheduleMeasure()
  if (typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver(measure)
    resizeObserver.observe(inputRef.value)
  }
  if (typeof window !== 'undefined') {
    window.addEventListener(THEME_SETTLED_EVENT, handleThemeSettled)
  }
})

watch(isLooseleaf, async (active) => {
  if (active) {
    await nextTick()
    scheduleMeasure()
  }
})

onBeforeUnmount(() => {
  resizeObserver?.disconnect()
  resizeObserver = null
  if (typeof window !== 'undefined') {
    if (rafId !== null) {
      window.cancelAnimationFrame(rafId)
      rafId = null
    }
    window.removeEventListener(THEME_SETTLED_EVENT, handleThemeSettled)
  }
})

/**
 * In Looseleaf mode, render deterministic hand-drawn double-pass ink frame directly as
 * an SVG data URI on the native <input>. In Geist mode, returns undefined for pure crisp CSS.
 */
const inkBgStyle = computed(() => {
  void themeRevision.value
  if (!isLooseleaf.value) return undefined

  const w = box.value.width
  const h = box.value.height
  const seed = `input:${props.name ?? props.id ?? uid}`
  const { primary, secondary } = buildInkDoubleRectPath({
    width: w,
    height: h,
    seed,
    radius: 6,
    inset: 2,
    density: isFocused.value ? 'crisp' : 'subtle',
    jitter: isFocused.value ? 1.25 : 0.95,
    overshoot: isFocused.value ? 1.9 : 1.4,
    segmentLength: 28,
  })

  const stroke = isFocused.value
    ? isDark.value
      ? '#6cb7a4'
      : '#245a4f'
    : isDark.value
      ? 'rgba(236,229,213,0.62)'
      : 'rgba(28,25,21,0.74)'

  const hiFill = isDark.value ? 'rgba(234,204,108,0.22)' : 'rgba(243,220,122,0.48)'
  const focusSweep = isFocused.value
    ? `<path d="${buildInkMarkerSweepPath({
        width: w,
        height: h,
        seed: `${seed}:hi`,
        paddingX: 4,
        paddingY: Math.max(4, h - 9),
        slant: 2.5,
        jitter: 0.7,
      })}" fill="${hiFill}" />`
    : ''

  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}">${focusSweep}<path d="${secondary}" fill="none" stroke="${stroke}" stroke-width="${isFocused.value ? 1.25 : 1}" opacity="${isFocused.value ? 0.36 : 0.28}" stroke-linecap="round" stroke-linejoin="round"/><path d="${primary}" fill="none" stroke="${stroke}" stroke-width="${isFocused.value ? 1.85 : 1.5}" stroke-linecap="round" stroke-linejoin="round"/></svg>`

  return {
    backgroundImage: `url("data:image/svg+xml,${encodeURIComponent(svg)}")`,
    backgroundRepeat: 'no-repeat',
    backgroundSize: '100% 100%',
  }
})

function onInput(event: Event) {
  const target = event.target as HTMLInputElement
  emit('update:modelValue', target.value)
}
</script>

<template>
  <input
    ref="inputRef"
    :id="id"
    :name="name"
    :type="effectiveType"
    :value="modelValue ?? ''"
    :placeholder="placeholder"
    :disabled="disabled"
    :readonly="effectiveReadonly"
    :autocomplete="effectiveAutocomplete"
    :spellcheck="isNonLoginSecret ? false : undefined"
    :autocorrect="isNonLoginSecret ? 'off' : undefined"
    :autocapitalize="isNonLoginSecret ? 'off' : undefined"
    :data-lpignore="isNonLoginSecret ? 'true' : undefined"
    :data-1p-ignore="isNonLoginSecret ? 'true' : undefined"
    :data-bwignore="isNonLoginSecret ? 'true' : undefined"
    :maxlength="maxlength"
    :style="inkBgStyle"
    :class="
      cn(
        isLooseleaf
          ? 'flex w-full rounded-[var(--ll-radius)] border-0 bg-surface text-ink placeholder:text-ink-faint shadow-[var(--ll-shadow-sm)] transition-[background-color,box-shadow] duration-150 focus:outline-none focus:shadow-[var(--ll-shadow)] disabled:cursor-not-allowed disabled:bg-paper-2 disabled:opacity-60'
          : 'flex w-full rounded-[6px] border border-border bg-card text-foreground placeholder:text-muted-foreground transition-[border-color,box-shadow] duration-150 focus:border-[var(--ds-gray-alpha-600)] focus:shadow-[0_0_0_3px_var(--ds-gray-alpha-200)] focus:outline-none focus-visible:outline-none focus-visible:shadow-[0_0_0_3px_var(--ds-gray-alpha-200)] disabled:cursor-not-allowed disabled:bg-[var(--ds-gray-100)] disabled:opacity-50',
        size === 'sm' ? 'h-7 px-2.5 text-xs' : 'h-8 px-3 text-[13px]',
        mono && 'font-mono-num',
        shouldApplySecretMaskClass && 'ohp-secret-mask',
        props.class
      )
    "
    @pointerdown="handlePointerDown"
    @focus="handleFocus"
    @blur="isFocused = false"
    @input="onInput"
  />
</template>

<style scoped>
.ohp-secret-mask {
  -webkit-text-security: disc;
}

.ohp-secret-mask::placeholder {
  -webkit-text-security: none;
}
</style>
