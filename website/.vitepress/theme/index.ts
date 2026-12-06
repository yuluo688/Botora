import { inBrowser, useData } from 'vitepress'
import DefaultTheme from 'vitepress/theme-without-fonts'
import { watchEffect } from 'vue'
import './site.css'

export default {
  extends: DefaultTheme,
  setup() {
    const { isDark } = useData()
    if (inBrowser) {
      watchEffect(() => {
        document.documentElement.dataset.theme = isDark.value ? 'dark' : 'light'
      })
    }
  }
}
