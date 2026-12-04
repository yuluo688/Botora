/// <reference types="node" />
import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  THEME_STORAGE_KEY,
  initTheme,
  resetThemeForTest,
  setThemePreference,
  useTheme,
} from '@/composables/useTheme'

function setupMatchMedia(initialLight = false) {
  let matches = initialLight
  const listeners = new Set<(event: MediaQueryListEvent) => void>()

  const mql = {
    get matches() {
      return matches
    },
    media: '(prefers-color-scheme: light)',
    onchange: null,
    addEventListener: (_type: string, cb: (event: MediaQueryListEvent) => void) => {
      listeners.add(cb)
    },
    removeEventListener: (_type: string, cb: (event: MediaQueryListEvent) => void) => {
      listeners.delete(cb)
    },
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => true,
  } as unknown as MediaQueryList

  vi.stubGlobal('matchMedia', vi.fn(() => mql))

  return {
    setLight(nextLight: boolean) {
      matches = nextLight
      const ev = { matches: nextLight, media: '(prefers-color-scheme: light)' } as MediaQueryListEvent
      for (const cb of listeners) cb(ev)
    },
  }
}

function setupThemeMeta() {
  document.head.innerHTML = `
    <meta name="theme-color" content="#f7f8f4" media="(prefers-color-scheme: light)">
    <meta name="theme-color" content="#131614" media="(prefers-color-scheme: dark)">
  `
}

describe('useTheme composable', () => {
  beforeEach(() => {
    window.localStorage.clear()
    delete document.documentElement.dataset.theme
    setupThemeMeta()
    resetThemeForTest()
  })

  afterEach(() => {
    resetThemeForTest()
    delete document.documentElement.dataset.theme
    document.head.innerHTML = ''
    vi.unstubAllGlobals()
  })

  it('defaults to system preference and updates reactively when system color scheme changes', () => {
    const media = setupMatchMedia(true)
    initTheme()
    const { themePreference, resolvedTheme } = useTheme()

    expect(themePreference.value).toBe('system')
    expect(resolvedTheme.value).toBe('light')
    expect(document.documentElement.dataset.theme).toBeUndefined()

    media.setLight(false)
    expect(resolvedTheme.value).toBe('dark')
    expect(document.documentElement.dataset.theme).toBeUndefined()

    media.setLight(true)
    expect(resolvedTheme.value).toBe('light')
  })

  it('persists manual light/dark override, updates theme-color meta, and restores system mode', () => {
    const media = setupMatchMedia(false)
    initTheme()
    const { themePreference, resolvedTheme } = useTheme()

    const lightMeta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"][media*="light"]')!
    const darkMeta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"][media*="dark"]')!

    setThemePreference('light')
    expect(themePreference.value).toBe('light')
    expect(resolvedTheme.value).toBe('light')
    expect(document.documentElement.dataset.theme).toBe('light')
    expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBe('light')
    expect(lightMeta.content).toBe('#f7f8f4')
    expect(darkMeta.content).toBe('#f7f8f4')

    // System change does not override explicit user selection
    media.setLight(true)
    media.setLight(false)
    expect(resolvedTheme.value).toBe('light')

    setThemePreference('dark')
    expect(resolvedTheme.value).toBe('dark')
    expect(document.documentElement.dataset.theme).toBe('dark')
    expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBe('dark')
    expect(lightMeta.content).toBe('#131614')
    expect(darkMeta.content).toBe('#131614')

    setThemePreference('system')
    expect(themePreference.value).toBe('system')
    expect(resolvedTheme.value).toBe('dark')
    expect(document.documentElement.dataset.theme).toBeUndefined()
    expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBeNull()
    expect(lightMeta.content).toBe('#f7f8f4')
    expect(darkMeta.content).toBe('#131614')
  })
})

describe('tokens.css light theme parity', () => {
  it('keeps @media (prefers-color-scheme: light) and :root[data-theme="light"] tokens identical', () => {
    const localPath = resolve(process.cwd(), 'src/styles/tokens.css')
    const tokensPath = existsSync(localPath)
      ? localPath
      : resolve(process.cwd(), 'web/src/styles/tokens.css')
    const tokensCss = readFileSync(tokensPath, 'utf8')
    const mediaMatch = tokensCss.match(
      /@media\s*\(prefers-color-scheme:\s*light\)\s*\{\s*:root:not\(\[data-theme='dark'\]\)\s*\{([\s\S]*?)\}\s*\}/,
    )
    const attrMatch = tokensCss.match(/:root\[data-theme='light'\]\s*\{([\s\S]*?)\}/)

    expect(mediaMatch?.[1]).toBeTruthy()
    expect(attrMatch?.[1]).toBeTruthy()

    const normalize = (block: string) =>
      block
        .split('\n')
        .map((line) => line.trim())
        .filter(Boolean)

    expect(normalize(mediaMatch![1]!)).toEqual(normalize(attrMatch![1]!))
  })
})
