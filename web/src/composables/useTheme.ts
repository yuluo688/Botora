import { computed, readonly, ref } from 'vue'
import { translate } from '@/composables/useLocale'

export type ThemePreference = 'system' | 'light' | 'dark'
export type ResolvedTheme = 'light' | 'dark'

export const THEME_STORAGE_KEY = 'botora.theme'

export const THEME_OPTIONS: ReadonlyArray<{ value: ThemePreference; label: string }> = [
  { value: 'system', label: '跟随系统' },
  { value: 'light', label: '浅色模式' },
  { value: 'dark', label: '深色模式' },
]

export const themeOptions = computed<ReadonlyArray<{ value: ThemePreference; label: string }>>(() => [
  { value: 'system', label: translate('theme.system') },
  { value: 'light', label: translate('theme.light') },
  { value: 'dark', label: translate('theme.dark') },
])

const LIGHT_THEME_COLOR = '#f7f8f4'
const DARK_THEME_COLOR = '#131614'
const LIGHT_QUERY = '(prefers-color-scheme: light)'

const themePreference = ref<ThemePreference>('system')
const systemTheme = ref<ResolvedTheme>('dark')
const resolvedTheme = ref<ResolvedTheme>('dark')

let initialized = false
let mediaQuery: MediaQueryList | null = null

function parsePreference(raw: string | null): ThemePreference {
  return raw === 'light' || raw === 'dark' || raw === 'system' ? raw : 'system'
}

function readStoredPreference(): ThemePreference {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return 'system'
    return parsePreference(window.localStorage.getItem(THEME_STORAGE_KEY))
  } catch {
    return 'system'
  }
}

function writeStoredPreference(pref: ThemePreference): void {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return
    if (pref === 'system') window.localStorage.removeItem(THEME_STORAGE_KEY)
    else window.localStorage.setItem(THEME_STORAGE_KEY, pref)
  } catch {
    // Ignore storage failures in restricted browser contexts.
  }
}

function detectSystemTheme(): ResolvedTheme {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return 'dark'
  return window.matchMedia(LIGHT_QUERY).matches ? 'light' : 'dark'
}

function syncThemeColorMeta(pref: ThemePreference): void {
  if (typeof document === 'undefined') return
  const lightMeta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"][media*="light"]')
  const darkMeta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"][media*="dark"]')
  if (lightMeta && darkMeta) {
    if (pref === 'system') {
      lightMeta.content = LIGHT_THEME_COLOR
      darkMeta.content = DARK_THEME_COLOR
    } else {
      const color = pref === 'light' ? LIGHT_THEME_COLOR : DARK_THEME_COLOR
      lightMeta.content = color
      darkMeta.content = color
    }
    return
  }
  const singleMeta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]')
  if (singleMeta) {
    singleMeta.content = resolvedTheme.value === 'light' ? LIGHT_THEME_COLOR : DARK_THEME_COLOR
  }
}

function applyTheme(): void {
  const pref = themePreference.value
  const sys = systemTheme.value
  const next: ResolvedTheme = pref === 'system' ? sys : pref
  resolvedTheme.value = next

  if (typeof document !== 'undefined') {
    const root = document.documentElement
    if (pref === 'system') {
      delete root.dataset.theme
    } else {
      root.dataset.theme = pref
    }
  }
  syncThemeColorMeta(pref)
}

function handleSystemChange(event: MediaQueryListEvent): void {
  systemTheme.value = event.matches ? 'light' : 'dark'
  applyTheme()
}

export function initTheme(): void {
  systemTheme.value = detectSystemTheme()
  themePreference.value = readStoredPreference()
  applyTheme()

  if (initialized || typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return
  }
  initialized = true
  mediaQuery = window.matchMedia(LIGHT_QUERY)
  if (typeof mediaQuery.addEventListener === 'function') {
    mediaQuery.addEventListener('change', handleSystemChange)
  }
}

export function setThemePreference(next: ThemePreference): void {
  themePreference.value = parsePreference(next)
  writeStoredPreference(themePreference.value)
  applyTheme()
}

export function resetThemeForTest(): void {
  if (mediaQuery && typeof mediaQuery.removeEventListener === 'function') {
    mediaQuery.removeEventListener('change', handleSystemChange)
  }
  mediaQuery = null
  initialized = false
  themePreference.value = 'system'
  systemTheme.value = detectSystemTheme()
  applyTheme()
}

export function useTheme() {
  if (!initialized && typeof window !== 'undefined') {
    initTheme()
  }
  return {
    themePreference: readonly(themePreference),
    resolvedTheme: readonly(resolvedTheme),
    setThemePreference,
  }
}
