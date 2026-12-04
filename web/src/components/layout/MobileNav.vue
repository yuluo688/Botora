<script setup lang="ts">
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import type { SessionInfo } from '@/types'

const { t } = useLocale()

defineProps<{
  mobilePane: 'list' | 'chat' | 'inspector'
  view: 'dashboard' | 'detail' | 'control'
  session: SessionInfo
  globalPage: 'chat' | 'routines' | 'files' | 'usage' | 'settings'
  updateReady?: boolean
  updateAvailable?: boolean
}>()

const emit = defineEmits<{
  'update:mobilePane': [pane: 'list' | 'chat' | 'inspector']
  usage: []
  settings: []
}>()
</script>

<template>
  <nav class="mobile-nav" :aria-label="t('nav.mobileAria')">
    <button
      type="button"
      :aria-current="globalPage === 'chat' && mobilePane === 'list' ? 'page' : undefined"
      :disabled="view === 'control'"
      @click="emit('update:mobilePane', 'list')"
    >
      <Icon name="bot" :size="19" />{{ t('nav.list') }}
    </button>
    <button
      v-if="session.token_usage_enabled !== false"
      type="button"
      :aria-label="t('nav.tokenUsage')"
      :aria-current="globalPage === 'usage' ? 'page' : undefined"
      :disabled="view === 'control'"
      @click="emit('usage')"
    >
      <Icon name="grid" :size="19" />{{ t('nav.usage') }}
    </button>
    <button
      v-if="session.settings"
      type="button"
      :aria-label="t('sidebar.settings')"
      :aria-current="globalPage === 'settings' ? 'page' : undefined"
      :disabled="view === 'control'"
      @click="emit('settings')"
    >
      <span class="mobile-nav-icon">
        <Icon name="sliders" :size="19" />
        <span v-if="updateReady || updateAvailable" class="mobile-nav-dot" aria-hidden="true" />
      </span>
      {{ t('nav.settingsShort') }}
    </button>
  </nav>
</template>
