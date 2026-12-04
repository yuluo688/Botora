import { createApp } from 'vue'
import '@/styles/tokens.css'
import '@/styles/base.css'
import '@/styles/layout.css'
import '@/styles/chat.css'
import '@/styles/inspector.css'
import '@/styles/dialogs.css'
import '@/styles/avatar-motion.css'
import '@/styles/responsive.css'
import App from './App.vue'
import { initLocale } from '@/composables/useLocale'
import { initTheme } from '@/composables/useTheme'

initLocale()
initTheme()
createApp(App).mount('#app')
