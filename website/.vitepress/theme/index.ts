import { inBrowser, useData } from 'vitepress'
import DefaultTheme from 'vitepress/theme-without-fonts'
import { watch, watchEffect } from 'vue'
import './site.css'

const LOCALE_STORAGE_KEY = 'botora.website.locale'

export default {
  extends: DefaultTheme,
  setup() {
    const { isDark, localeIndex } = useData()
    if (inBrowser) {
      watchEffect(() => {
        document.documentElement.dataset.theme = isDark.value ? 'dark' : 'light'
      })
      watch(localeIndex, (nextLocale, prevLocale) => {
        if (prevLocale && nextLocale !== prevLocale) {
          try {
            localStorage.setItem(LOCALE_STORAGE_KEY, nextLocale === 'zh-CN' ? 'zh-CN' : 'en')
          } catch {}
        }
      })
    }
  }
}
