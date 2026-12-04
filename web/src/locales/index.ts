import zhCN, { type MessageKey } from './zh-CN'
import zhTW from './zh-TW'
import en from './en'
import ja from './ja'
import type { Locale, LocalePreference, TranslationParams } from './types'

export type { Locale, LocalePreference, MessageKey, TranslationParams }

export const LOCALE_CATALOGS: Record<Locale, Record<MessageKey, string>> = {
  'zh-CN': zhCN,
  'zh-TW': zhTW,
  en,
  ja,
}

export function interpolate(template: string, params?: TranslationParams): string {
  if (!params) return template
  return template.replace(/\{([a-zA-Z0-9_]+)\}/g, (_, name: string) => {
    const val = params[name]
    return val !== undefined ? String(val) : `{${name}}`
  })
}
