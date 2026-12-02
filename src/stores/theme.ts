import { computed, ref, watch } from 'vue'
import type { ThemeMode, ThemePreset, ThemeSkin } from '../types/domain'
import { usePluginStore } from './plugins'

export const THEME_SETTLED_EVENT = 'ohp:theme-settled'

const THEME_STORAGE_KEY = 'sc_theme_mode'
const THEME_SKIN_STORAGE_KEY = 'sc_theme_skin'
const THEME_PRESET_STORAGE_KEY = 'sc_theme_preset'

const VALID_MODES: readonly ThemeMode[] = ['light', 'dark', 'system']
const VALID_PRESETS: readonly ThemePreset[] = ['console', 'teal']

function readStoredMode(): ThemeMode {
  if (typeof window === 'undefined') return 'system'
  try {
    const raw = window.localStorage.getItem(THEME_STORAGE_KEY)
    if (raw && (VALID_MODES as readonly string[]).includes(raw)) {
      return raw as ThemeMode
    }
  } catch {
    // ignore storage errors
  }
  return 'system'
}

function writeStoredMode(next: ThemeMode): void {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(THEME_STORAGE_KEY, next)
  } catch {
    // ignore
  }
}

function readStoredPreset(): ThemePreset {
  if (typeof window === 'undefined') return 'console'
  try {
    const raw = window.localStorage.getItem(THEME_PRESET_STORAGE_KEY)
    if (raw && (VALID_PRESETS as readonly string[]).includes(raw)) {
      return raw as ThemePreset
    }
  } catch {
    // ignore
  }
  return 'console'
}

function writeStoredPreset(next: ThemePreset): void {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(THEME_PRESET_STORAGE_KEY, next)
  } catch {
    // ignore
  }
}

function writeStoredSkin(skin: ThemeSkin): void {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(THEME_SKIN_STORAGE_KEY, skin)
  } catch {
    // ignore
  }
}

function getSystemPrefersDark(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return false
  }
  return window.matchMedia('(prefers-color-scheme: dark)').matches
}

const mode = ref<ThemeMode>(readStoredMode())
const preset = ref<ThemePreset>(readStoredPreset())
const systemPrefersDark = ref<boolean>(getSystemPrefersDark())
const themeRevision = ref<number>(0)
let initialized = false
let raf1: number | null = null
let raf2: number | null = null

const pluginStore = usePluginStore()

const resolvedTheme = computed<'light' | 'dark'>(() => {
  if (mode.value === 'system') {
    return systemPrefersDark.value ? 'dark' : 'light'
  }
  return mode.value
})

const isDark = computed<boolean>(() => resolvedTheme.value === 'dark')

const activeSkin = computed<ThemeSkin>(() =>
  pluginStore.isEnabled('looseleaf-theme') ? 'looseleaf' : 'shadcn',
)

const isLooseleaf = computed<boolean>(() => activeSkin.value === 'looseleaf')

const activeThemeChoice = computed<ThemePreset | 'looseleaf'>(() =>
  isLooseleaf.value ? 'looseleaf' : preset.value,
)

function dispatchThemeSettled(): void {
  if (typeof window === 'undefined') return
  window.dispatchEvent(new CustomEvent(THEME_SETTLED_EVENT))
}

function scheduleThemeRepaint(): void {
  themeRevision.value += 1
  if (typeof window === 'undefined') return

  if (raf1 !== null) {
    window.cancelAnimationFrame(raf1)
    raf1 = null
  }
  if (raf2 !== null) {
    window.cancelAnimationFrame(raf2)
    raf2 = null
  }

  raf1 = window.requestAnimationFrame(() => {
    raf1 = null
    dispatchThemeSettled()
    raf2 = window.requestAnimationFrame(() => {
      raf2 = null
      dispatchThemeSettled()
    })
  })

  if (typeof document !== 'undefined' && 'fonts' in document && document.fonts?.ready) {
    void document.fonts.ready.then(() => {
      dispatchThemeSettled()
    })
  }
}

function syncDomThemeState(): void {
  const theme = resolvedTheme.value
  const skin = activeSkin.value
  const nextPreset = preset.value

  if (typeof document !== 'undefined') {
    const root = document.documentElement
    root.classList.toggle('dark', theme === 'dark')
    root.dataset.theme = theme
    root.dataset.skin = skin
    root.dataset.preset = nextPreset
    root.style.colorScheme = theme
  }

  writeStoredSkin(skin)
  writeStoredPreset(nextPreset)
  scheduleThemeRepaint()
}

function initTheme(): void {
  if (initialized) return
  initialized = true

  syncDomThemeState()

  if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
    const media = window.matchMedia('(prefers-color-scheme: dark)')
    systemPrefersDark.value = media.matches
    const handleChange = (event: MediaQueryListEvent) => {
      systemPrefersDark.value = event.matches
    }
    if (typeof media.addEventListener === 'function') {
      media.addEventListener('change', handleChange)
    } else if (typeof media.addListener === 'function') {
      media.addListener(handleChange)
    }
  }

  watch(
    [resolvedTheme, activeSkin, preset],
    () => {
      syncDomThemeState()
    },
    { flush: 'sync' },
  )
}

function setMode(next: ThemeMode): void {
  mode.value = next
  writeStoredMode(next)
  syncDomThemeState()
}

function cycleMode(): void {
  const idx = VALID_MODES.indexOf(mode.value)
  const next = VALID_MODES[(idx + 1) % VALID_MODES.length] ?? 'system'
  setMode(next)
}

function setPreset(next: ThemePreset): void {
  preset.value = next
  syncDomThemeState()
}

function selectTheme(choice: ThemePreset | 'looseleaf'): void {
  if (choice === 'looseleaf') {
    pluginStore.setPluginEnabled('looseleaf-theme', true)
    syncDomThemeState()
    return
  }
  preset.value = choice
  if (pluginStore.isEnabled('looseleaf-theme')) {
    pluginStore.setPluginEnabled('looseleaf-theme', false)
  }
  syncDomThemeState()
}

function toggleLooseleafTheme(): boolean {
  const res = pluginStore.togglePlugin('looseleaf-theme')
  syncDomThemeState()
  return res
}

export function useThemeStore() {
  initTheme()

  return {
    mode,
    preset,
    themeRevision,
    systemPrefersDark,
    resolvedTheme,
    isDark,
    activeSkin,
    isLooseleaf,
    activeThemeChoice,
    setMode,
    cycleMode,
    setPreset,
    selectTheme,
    toggleLooseleafTheme,
    scheduleThemeRepaint,
    initTheme,
  }
}
