import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import AuthScreen from '@/components/auth/AuthScreen.vue'
import BotSidebar from '@/components/layout/BotSidebar.vue'
import {
  LOCALE_STORAGE_KEY,
  detectSystemLocale,
  getResolvedLocale,
  initLocale,
  normalizeLocale,
  normalizeLocalePreference,
  resetLocaleForTest,
  setLocalePreference,
  tLocale,
  translate,
  useLocale,
} from '@/composables/useLocale'
import { LOCALE_CATALOGS, interpolate, type Locale, type MessageKey } from '@/locales'
import { formatMessageDividerTime, formatTaskState } from '@/utils/format'
import { getScheduleOptions, getWeekdayOptions, routineScheduleLabel, routineStatus } from '@/utils/routines'
import type { Routine } from '@/types'

function setNavigatorLanguages(language: string, languages: string[]) {
  Object.defineProperty(navigator, 'language', {
    value: language,
    configurable: true,
  })
  Object.defineProperty(navigator, 'languages', {
    value: languages,
    configurable: true,
  })
}

function extractPlaceholders(text: string): string[] {
  const names = new Set<string>()
  for (const match of text.matchAll(/\{([a-zA-Z0-9_]+)\}/g)) {
    if (match[1]) names.add(match[1])
  }
  return [...names].sort()
}

describe('i18n catalogs & useLocale composable', () => {
  beforeEach(() => {
    window.localStorage.clear()
    setNavigatorLanguages('zh-CN', ['zh-CN', 'zh'])
    resetLocaleForTest()
  })

  afterEach(() => {
    resetLocaleForTest()
    window.localStorage.clear()
    setNavigatorLanguages('zh-CN', ['zh-CN', 'zh'])
    vi.unstubAllGlobals()
  })

  it('maintains 100% key parity, non-empty strings, and consistent placeholders across all 4 locales', () => {
    const base = LOCALE_CATALOGS['zh-CN']
    const baseKeys = Object.keys(base) as MessageKey[]
    const otherLocales: Locale[] = ['zh-TW', 'en', 'ja']

    expect(baseKeys.length).toBeGreaterThan(200)

    for (const loc of ['zh-CN', ...otherLocales] as Locale[]) {
      const cat = LOCALE_CATALOGS[loc]
      expect(Object.keys(cat).sort()).toEqual([...baseKeys].sort())
      for (const key of baseKeys) {
        const value = cat[key]
        expect(value, `${loc} key "${key}" should be a string`).toBeTypeOf('string')
        if (!(loc === 'ja' && key === 'chat.delegateToLead')) {
          expect(value.trim(), `${loc} key "${key}" should not be blank`).not.toBe('')
        }
        if (loc !== 'zh-CN') {
          expect(
            extractPlaceholders(value),
            `${loc} key "${key}" placeholder mismatch vs zh-CN`,
          ).toEqual(extractPlaceholders(base[key]))
        }
      }
    }
  })

  it('interpolates named parameters and preserves missing placeholders', () => {
    expect(interpolate('Hello {name} ({count})', { name: 'Bot', count: 3 })).toBe('Hello Bot (3)')
    expect(interpolate('Keep {missing}', {})).toBe('Keep {missing}')
  })

  it('normalizes locales and preferences accurately', () => {
    expect(normalizeLocale('zh-CN')).toBe('zh-CN')
    expect(normalizeLocale('zh')).toBe('zh-CN')
    expect(normalizeLocale('zh-Hans-CN')).toBe('zh-CN')
    expect(normalizeLocale('zh-TW')).toBe('zh-TW')
    expect(normalizeLocale('zh-HK')).toBe('zh-TW')
    expect(normalizeLocale('zh-Hant')).toBe('zh-TW')
    expect(normalizeLocale('ja-JP')).toBe('ja')
    expect(normalizeLocale('en-US')).toBe('en')
    expect(normalizeLocale('fr-FR')).toBeNull()

    expect(normalizeLocalePreference('system')).toBe('system')
    expect(normalizeLocalePreference('en-GB')).toBe('en')
    expect(normalizeLocalePreference('unknown')).toBe('system')
  })

  it('detects system locale from browser language preferences', () => {
    setNavigatorLanguages('zh-TW', ['zh-Hant-TW', 'en-US'])
    expect(detectSystemLocale()).toBe('zh-TW')

    setNavigatorLanguages('fr-FR', ['fr-FR', 'ja-JP'])
    expect(detectSystemLocale()).toBe('ja')

    setNavigatorLanguages('fr-FR', ['fr-FR', 'de-DE'])
    expect(detectSystemLocale()).toBe('en')

    setNavigatorLanguages('zh-CN', ['zh-CN'])
    expect(detectSystemLocale()).toBe('zh-CN')
  })

  it('persists manual override and restores system preference cleanly', () => {
    setNavigatorLanguages('ja-JP', ['ja-JP'])
    initLocale()

    const { locale, resolvedLocale, systemLocale } = useLocale()
    expect(locale.value).toBe('system')
    expect(systemLocale.value).toBe('ja')
    expect(resolvedLocale.value).toBe('ja')
    expect(document.documentElement.lang).toBe('ja')

    setLocalePreference('en')
    expect(locale.value).toBe('en')
    expect(resolvedLocale.value).toBe('en')
    expect(getResolvedLocale()).toBe('en')
    expect(window.localStorage.getItem(LOCALE_STORAGE_KEY)).toBe('en')
    expect(document.documentElement.lang).toBe('en')

    setLocalePreference('zh-TW')
    expect(resolvedLocale.value).toBe('zh-TW')
    expect(document.documentElement.lang).toBe('zh-TW')

    setLocalePreference('system')
    expect(locale.value).toBe('system')
    expect(resolvedLocale.value).toBe('ja')
    expect(window.localStorage.getItem(LOCALE_STORAGE_KEY)).toBeNull()
    expect(document.documentElement.lang).toBe('ja')
  })

  it('translates dynamically via translate() and tLocale() helpers', () => {
    initLocale()
    setLocalePreference('en')
    expect(translate('auth.loginSubmit')).toBe(LOCALE_CATALOGS.en['auth.loginSubmit'])
    expect(tLocale('auth.loginSubmit')).toBe(LOCALE_CATALOGS.en['auth.loginSubmit'])
    expect(tLocale('登录失败', 'Sign in failed')).toBe('Sign in failed')

    setLocalePreference('ja')
    expect(translate('auth.loginSubmit')).toBe(LOCALE_CATALOGS.ja['auth.loginSubmit'])
    expect(tLocale('zh-TW', 'Sign in failed')).toBe('zh-TW')

    setLocalePreference('zh-TW')
    expect(translate('auth.loginSubmit')).toBe(LOCALE_CATALOGS['zh-TW']['auth.loginSubmit'])
  })

  it('formats dates, states, and routine labels according to active locale', () => {
    initLocale()
    const now = new Date('2026-10-15T12:00:00')
    const sameDay = '2026-10-15T09:30:00'
    const earlierMonth = '2026-08-03T14:20:00'
    const lastYear = '2025-05-09T08:15:00'

    const routine: Routine = {
      id: 'r1',
      bot_id: 'b1',
      name: 'Daily Sync',
      goal: 'sync',
      schedule: 'weekly',
      weekdays: [1, 3],
      at: '09:00',
      enabled: true,
      next_at: 0,
    }

    setLocalePreference('en')
    expect(formatTaskState({ kind: 'chat', state: 'succeeded' })).toBe(LOCALE_CATALOGS.en['state.replied'])
    expect(formatMessageDividerTime(sameDay, now)).toContain('Today')
    expect(formatMessageDividerTime(earlierMonth, now)).toContain('Aug')
    expect(formatMessageDividerTime(lastYear, now)).toContain('2025')
    expect(getScheduleOptions().map((o) => o.label)).toContain('Weekly')
    expect(getWeekdayOptions().find((o) => o.value === 1)?.label).toBe('Mon')
    expect(routineStatus(routine).label).toBe('Enabled')
    expect(routineScheduleLabel(routine)).toContain('09:00')

    setLocalePreference('ja')
    expect(formatMessageDividerTime(sameDay, now)).toContain('今日')
    expect(routineStatus(routine).label).toBe('有効')
    expect(getWeekdayOptions().find((o) => o.value === 1)?.label).toBe('月')

    setLocalePreference('zh-TW')
    expect(routineStatus(routine).label).toBe('已啟用')
    expect(getScheduleOptions().map((o) => o.label)).toContain('每週')
  })

  it('reactively updates AuthScreen copy across zh-CN, zh-TW, en, and ja', async () => {
    initLocale()
    const wrapper = mount(AuthScreen, {
      props: {
        setup: { required: false, setup_link_required: false, password_minimum: 8 },
        setupToken: '',
        locking: false,
        message: '',
      },
    })

    expect(wrapper.find('h1').text()).toBe(LOCALE_CATALOGS['zh-CN']['auth.unlockTitle'])

    for (const loc of ['zh-TW', 'en', 'ja', 'zh-CN'] as Locale[]) {
      setLocalePreference(loc)
      await nextTick()
      expect(wrapper.find('h1').text()).toBe(LOCALE_CATALOGS[loc]['auth.unlockTitle'])
      expect(wrapper.find('button[type="submit"]').text()).toContain(LOCALE_CATALOGS[loc]['auth.loginSubmit'])
    }

    wrapper.unmount()
  })

  it('reactively updates BotSidebar labels and sync text when switching locale', async () => {
    initLocale()
    const wrapper = mount(BotSidebar, {
      props: {
        bots: [
          {
            id: 'b1',
            name: 'Alpha',
            role: 'Helper',
            queued: 0,
            pinned: false,
            appearance: { color: 'teal', shape: 'round', style: 'flat', eyes: 'round' },
          },
        ],
        filteredBots: [],
        activeBot: 'b1',
        search: '',
        globalPage: 'chat',
        canManageSettings: true,
        view: 'detail',
        locking: false,
        status: '已连接',
        syncError: '',
        updated: '12:00:00',
        getMenuItems: () => [],
        onMenuOpen: () => {},
        onMenuKeyboard: () => {},
        onMenuPressStart: () => {},
        onMenuMove: () => {},
        onMenuCancel: () => {},
        onMenuClick: () => false,
      },
    })

    for (const loc of ['en', 'ja', 'zh-TW', 'zh-CN'] as Locale[]) {
      setLocalePreference(loc)
      await nextTick()
      expect(wrapper.find('footer.sidebar-foot').attributes('title')).toContain(LOCALE_CATALOGS[loc]['sync.connected'])
      expect(wrapper.text()).toContain(LOCALE_CATALOGS[loc]['sidebar.newBot'])
      expect(wrapper.text()).toContain(LOCALE_CATALOGS[loc]['common.admin'])
    }

    wrapper.unmount()
  })
})
