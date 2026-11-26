<script setup lang="ts">
import Icon from '@/components/common/Icon.vue'
import type { SessionInfo } from '@/types'

defineProps<{
  globalPage: 'chat' | 'routines' | 'files' | 'usage'
  activeMode?: 'bot' | 'group'
  view: 'dashboard' | 'detail' | 'control'
  session: SessionInfo
}>()

const emit = defineEmits<{
  chat: []
  routines: []
  files: []
  usage: []
  settings: []
  logout: []
}>()
</script>

<template>
  <nav class="global-rail" aria-label="主导航">
    <span class="brand-mark">
      <Icon name="bot" :size="18" />
    </span>
    <button
      class="rail-button"
      :class="{ active: globalPage === 'chat' }"
      type="button"
      :title="activeMode === 'group' ? '群协作对话' : '对话'"
      :aria-label="activeMode === 'group' ? '群协作对话' : '对话'"
      :disabled="view === 'control'"
      @click="emit('chat')"
    >
      <Icon :name="activeMode === 'group' ? 'users' : 'chat'" />
    </button>
    <button
      class="rail-button"
      :class="{ active: globalPage === 'routines' }"
      type="button"
      title="全部定时任务"
      aria-label="全部定时任务"
      :disabled="view === 'control'"
      @click="emit('routines')"
    >
      <Icon name="repeat" />
    </button>
    <button
      class="rail-button"
      :class="{ active: globalPage === 'files' }"
      type="button"
      title="全部文件"
      aria-label="全部文件"
      :disabled="view === 'control'"
      @click="emit('files')"
    >
      <Icon name="folder" />
    </button>
    <button
      class="rail-button"
      :class="{ active: globalPage === 'usage' }"
      :aria-current="globalPage === 'usage' ? 'page' : undefined"
      type="button"
      title="Token 用量"
      aria-label="Token 用量"
      :disabled="view === 'control'"
      @click="emit('usage')"
    >
      <Icon name="grid" />
    </button>
    <div class="rail-bottom">
      <button
        v-if="session.settings"
        class="rail-button"
        type="button"
        title="应用设置"
        aria-label="应用设置"
        :disabled="view === 'control'"
        @click="emit('settings')"
      >
        <Icon name="sliders" />
      </button>
      <button
        class="rail-account"
        type="button"
        aria-label="退出登录"
        title="退出登录"
        @click="emit('logout')"
      >
        F
      </button>
    </div>
  </nav>
</template>
