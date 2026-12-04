import { computed, ref } from 'vue'
import {
  LOCALE_CATALOGS,
  interpolate,
  type Locale,
  type LocalePreference,
  type MessageKey,
  type TranslationParams,
} from '@/locales'

export type { Locale, LocalePreference, MessageKey, TranslationParams }

export const LOCALE_STORAGE_KEY = 'botora.locale'
export const LOCALE_COOKIE_NAME = 'botora_locale'

export const LOCALE_OPTIONS: ReadonlyArray<{ value: LocalePreference; label: string }> = [
  { value: 'system', label: '跟随系统' },
  { value: 'zh-CN', label: '简体中文' },
  { value: 'zh-TW', label: '繁體中文' },
  { value: 'en', label: 'English' },
  { value: 'ja', label: '日本語' },
]

export function normalizeLocale(raw: string | null | undefined): Locale | null {
  const norm = (raw ?? '').trim().toLowerCase().replace(/_/g, '-')
  if (!norm) return null
  if (
    norm === 'zh-tw' ||
    norm === 'zh-hk' ||
    norm === 'zh-mo' ||
    norm === 'zh-hant' ||
    norm.startsWith('zh-hant-')
  ) {
    return 'zh-TW'
  }
  if (
    norm === 'zh' ||
    norm === 'zh-cn' ||
    norm === 'zh-sg' ||
    norm === 'zh-hans' ||
    norm.startsWith('zh-hans-') ||
    norm.startsWith('zh-')
  ) {
    return 'zh-CN'
  }
  if (norm === 'ja' || norm.startsWith('ja-')) {
    return 'ja'
  }
  if (norm === 'en' || norm.startsWith('en-')) {
    return 'en'
  }
  return null
}

export function normalizeLocalePreference(raw: string | null | undefined): LocalePreference {
  const trimmed = (raw ?? '').trim()
  if (!trimmed || trimmed.toLowerCase() === 'system') return 'system'
  return normalizeLocale(trimmed) ?? 'system'
}

export function detectSystemLocale(): Locale {
  if (typeof navigator === 'undefined') return 'zh-CN'
  const candidates =
    Array.isArray(navigator.languages) && navigator.languages.length > 0
      ? navigator.languages
      : navigator.language
        ? [navigator.language]
        : []
  for (const tag of candidates) {
    const matched = normalizeLocale(tag)
    if (matched) return matched
  }
  return candidates.length > 0 ? 'en' : 'zh-CN'
}

function readStoredPreference(): LocalePreference {
  if (typeof window === 'undefined') return 'system'
  try {
    return normalizeLocalePreference(window.localStorage.getItem(LOCALE_STORAGE_KEY))
  } catch {
    return 'system'
  }
}

function writeStoredPreference(pref: LocalePreference): void {
  if (typeof window === 'undefined') return
  try {
    if (pref === 'system') {
      window.localStorage.removeItem(LOCALE_STORAGE_KEY)
    } else {
      window.localStorage.setItem(LOCALE_STORAGE_KEY, pref)
    }
  } catch {
    // Ignore storage write restriction.
  }
}

function applyResolvedLocaleToDocument(loc: Locale): void {
  if (typeof document === 'undefined') return
  document.documentElement.lang = loc
  try {
    document.cookie = `${LOCALE_COOKIE_NAME}=${loc}; Path=/; Max-Age=2592000; SameSite=Lax`
  } catch {
    // Ignore restricted cookie access in non-standard environments.
  }
}

const localeState = ref<LocalePreference>(readStoredPreference())
const systemLocaleState = ref<Locale>(detectSystemLocale())
const resolvedLocale = computed<Locale>(() =>
  localeState.value === 'system' ? systemLocaleState.value : localeState.value,
)

let initialized = false

function handleBrowserLanguageChange(): void {
  systemLocaleState.value = detectSystemLocale()
  applyResolvedLocaleToDocument(resolvedLocale.value)
}

export function initLocale(): void {
  systemLocaleState.value = detectSystemLocale()
  localeState.value = readStoredPreference()
  applyResolvedLocaleToDocument(resolvedLocale.value)

  if (initialized || typeof window === 'undefined') return
  initialized = true
  if (typeof window.addEventListener === 'function') {
    window.addEventListener('languagechange', handleBrowserLanguageChange)
  }
}

export function getResolvedLocale(): Locale {
  return resolvedLocale.value
}

export function setLocalePreference(next: LocalePreference | string): void {
  const normalized = normalizeLocalePreference(next)
  localeState.value = normalized
  systemLocaleState.value = detectSystemLocale()
  writeStoredPreference(normalized)
  applyResolvedLocaleToDocument(resolvedLocale.value)
}

export function resetLocaleForTest(): void {
  if (initialized && typeof window !== 'undefined' && typeof window.removeEventListener === 'function') {
    window.removeEventListener('languagechange', handleBrowserLanguageChange)
  }
  initialized = false
  systemLocaleState.value = detectSystemLocale()
  localeState.value = readStoredPreference()
  applyResolvedLocaleToDocument(resolvedLocale.value)
}

export function translate(key: MessageKey, params?: TranslationParams): string {
  const active = resolvedLocale.value
  const catalog = LOCALE_CATALOGS[active] ?? LOCALE_CATALOGS['zh-CN']
  const template = catalog[key] ?? LOCALE_CATALOGS['zh-CN'][key] ?? String(key)
  return interpolate(template, params)
}

export function tLocale(key: MessageKey, params?: TranslationParams): string
export function tLocale(zh: string, en: string): string
export function tLocale(keyOrZh: MessageKey | string, enOrParams?: string | TranslationParams): string {
  if (typeof enOrParams === 'string') {
    if (keyOrZh in LOCALE_CATALOGS['zh-CN']) {
      return translate(keyOrZh as MessageKey)
    }
    return resolvedLocale.value === 'en' ? enOrParams : keyOrZh
  }
  return translate(keyOrZh as MessageKey, enOrParams)
}

const localeOptions = computed<ReadonlyArray<{ value: LocalePreference; label: string }>>(() => {
  const sysLang = translate(
    systemLocaleState.value === 'zh-TW'
      ? 'locale.zhTW'
      : systemLocaleState.value === 'en'
        ? 'locale.en'
        : systemLocaleState.value === 'ja'
          ? 'locale.ja'
          : 'locale.zhCN',
  )
  return [
    { value: 'system', label: translate('locale.systemCurrent', { language: sysLang }) },
    { value: 'zh-CN', label: '简体中文' },
    { value: 'zh-TW', label: '繁體中文' },
    { value: 'en', label: 'English' },
    { value: 'ja', label: '日本語' },
  ]
})

export function useLocale() {
  if (!initialized && typeof window !== 'undefined') {
    initLocale()
  }
  const isEnglish = computed(() => resolvedLocale.value === 'en')

  return {
    locale: localeState,
    resolvedLocale,
    systemLocale: systemLocaleState,
    isEnglish,
    localeOptions,
    setLocalePreference,
    t: tLocale,
  }
}
