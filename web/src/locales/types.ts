export type Locale = 'zh-CN' | 'zh-TW' | 'en' | 'ja'

export type LocalePreference = 'system' | Locale

export type TranslationParams = Record<string, string | number>
