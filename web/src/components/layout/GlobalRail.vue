<script setup lang="ts">
import Icon from '@/components/common/Icon.vue'
import type { Bot, SessionInfo } from '@/types'

defineProps<{
  fullWorkspace: boolean
  inspectorTab: 'screen' | 'files' | 'manage'
  manageSection: 'profile' | 'preferences' | 'routines'
  view: 'dashboard' | 'detail' | 'control'
  currentBot?: Bot
  session: SessionInfo
}>()

const emit = defineEmits<{
  chat: []
  routines: []
  files: []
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
      :class="{ active: !fullWorkspace }"
      type="button"
      title="对话"
      aria-label="对话"
      :disabled="view === 'control'"
      @click="emit('chat')"
    >
      <Icon name="chat" />
    </button>
    <button
      class="rail-button"
      :class="{
        active: fullWorkspace && manageSection === 'routines' && inspectorTab === 'manage',
      }"
      type="button"
      title="定时例程"
      aria-label="定时例程"
      :disabled="view === 'control' || !currentBot"
      @click="emit('routines')"
    >
      <Icon name="repeat" />
    </button>
    <button
      class="rail-button"
      :class="{ active: fullWorkspace && inspectorTab === 'files' }"
      type="button"
      title="文件"
      aria-label="文件"
      :disabled="view === 'control' || !currentBot"
      @click="emit('files')"
    >
      <Icon name="folder" />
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
