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
import { initTheme } from '@/composables/useTheme'

initTheme()
createApp(App).mount('#app')
