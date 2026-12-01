<script setup lang="ts">
import Icon from '@/components/common/Icon.vue'
import type { Bot, SessionInfo } from '@/types'

defineProps<{
  mobilePane: 'list' | 'chat' | 'inspector'
  view: 'dashboard' | 'detail' | 'control'
  currentBot?: Bot
  session: SessionInfo
  globalPage: 'chat' | 'routines' | 'files' | 'usage' | 'settings'
}>()

const emit = defineEmits<{
  'update:mobilePane': [pane: 'list' | 'chat' | 'inspector']
  inspector: []
  usage: []
  settings: []
}>()
</script>

<template>
  <nav class="mobile-nav" aria-label="移动导航">
    <button
      type="button"
      :aria-current="mobilePane === 'list' && globalPage !== 'settings' ? 'page' : undefined"
      :disabled="view === 'control'"
      @click="emit('update:mobilePane', 'list')"
    >
      <Icon name="bot" :size="19" />列表
    </button>
    <button
      type="button"
      :aria-current="mobilePane === 'chat' && globalPage === 'chat' ? 'page' : undefined"
      @click="emit('update:mobilePane', 'chat')"
    >
      <Icon name="chat" :size="19" />对话
    </button>
    <button
      type="button"
      :aria-current="mobilePane === 'inspector' && globalPage !== 'settings' ? 'page' : undefined"
      :disabled="!currentBot"
      @click="emit('inspector')"
    >
      <Icon name="screen" :size="19" />{{ view === 'control' ? '接管画面' : '工作区' }}
    </button>
    <button
      v-if="session.token_usage_enabled !== false"
      type="button"
      aria-label="Token 用量"
      :aria-current="globalPage === 'usage' ? 'page' : undefined"
      :disabled="view === 'control'"
      @click="emit('usage')"
    >
      <Icon name="grid" :size="19" />用量
    </button>
    <button
      v-if="session.settings"
      type="button"
      aria-label="应用设置"
      :aria-current="globalPage === 'settings' ? 'page' : undefined"
      :disabled="view === 'control'"
      @click="emit('settings')"
    >
      <Icon name="sliders" :size="19" />设置
    </button>
  </nav>
</template>
