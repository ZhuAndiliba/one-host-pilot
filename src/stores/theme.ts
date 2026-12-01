import { computed, ref, watch } from 'vue'
import type { ThemeMode, ThemeSkin } from '../types/domain'
import { usePluginStore } from './plugins'

const THEME_STORAGE_KEY = 'sc_theme_mode'
const THEME_SKIN_STORAGE_KEY = 'sc_theme_skin'

const VALID_MODES: readonly ThemeMode[] = ['light', 'dark', 'system']

function readStoredMode(): ThemeMode {
  if (typeof window === 'undefined') return 'system'
  try {
    const raw = window.localStorage.getItem(THEME_STORAGE_KEY)
    if (raw && (VALID_MODES as readonly string[]).includes(raw)) {
      return raw as ThemeMode
    }
  } catch {
    // 忽略隐私模式或配额导致的 localStorage 访问异常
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
const systemPrefersDark = ref<boolean>(getSystemPrefersDark())
let initialized = false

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

function applyDomTheme(theme: 'light' | 'dark'): void {
  if (typeof document === 'undefined') return
  const root = document.documentElement
  root.classList.toggle('dark', theme === 'dark')
  root.dataset.theme = theme
  root.style.colorScheme = theme
}

function syncSkinToDom(skin: ThemeSkin): void {
  if (typeof document !== 'undefined') {
    document.documentElement.dataset.skin = skin
  }
  writeStoredSkin(skin)
}

function initTheme(): void {
  if (initialized) return
  initialized = true

  applyDomTheme(resolvedTheme.value)
  syncSkinToDom(activeSkin.value)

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
    resolvedTheme,
    (next) => {
      applyDomTheme(next)
    },
    { immediate: true },
  )

  watch(
    activeSkin,
    (next) => {
      syncSkinToDom(next)
    },
    { immediate: true, flush: 'sync' },
  )
}

function setMode(next: ThemeMode): void {
  mode.value = next
  writeStoredMode(next)
  applyDomTheme(resolvedTheme.value)
}

function cycleMode(): void {
  const idx = VALID_MODES.indexOf(mode.value)
  const next = VALID_MODES[(idx + 1) % VALID_MODES.length] ?? 'system'
  setMode(next)
}

function toggleLooseleafTheme(): boolean {
  return pluginStore.togglePlugin('looseleaf-theme')
}

export function useThemeStore() {
  initTheme()

  return {
    mode,
    systemPrefersDark,
    resolvedTheme,
    isDark,
    activeSkin,
    isLooseleaf,
    setMode,
    cycleMode,
    toggleLooseleafTheme,
    initTheme,
  }
}
