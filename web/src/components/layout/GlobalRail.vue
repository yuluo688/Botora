<script setup lang="ts">
import { computed } from 'vue'
import Icon from '@/components/common/Icon.vue'

const props = withDefaults(defineProps<{
  globalPage: 'chat' | 'routines' | 'files' | 'usage' | 'settings'
  view: 'dashboard' | 'detail' | 'control'
  tokenUsageEnabled?: boolean
}>(), { tokenUsageEnabled: true })

const emit = defineEmits<{
  navigate: [page: 'chat' | 'routines' | 'files' | 'usage']
}>()

const routes = [
  { id: 'chat', label: '对话', icon: 'chat' },
  { id: 'routines', label: '定时任务', accessibleLabel: '全部定时任务', icon: 'repeat' },
  { id: 'files', label: '文件', accessibleLabel: '全部文件', icon: 'folder' },
  { id: 'usage', label: 'Token 用量', icon: 'list' },
] as const

const visibleRoutes = computed(() => routes.filter((route) => route.id !== 'usage' || props.tokenUsageEnabled !== false))
</script>

<template>
  <nav class="global-rail" aria-label="主导航">
    <button
      v-for="route in visibleRoutes"
      :key="route.id"
      class="rail-button"
      type="button"
      :aria-current="globalPage === route.id ? 'page' : undefined"
      :aria-label="'accessibleLabel' in route ? route.accessibleLabel : route.label"
      :disabled="view === 'control'"
      @click="emit('navigate', route.id)"
    >
      <Icon :name="route.icon" :size="16" />
      {{ route.label }}
    </button>
  </nav>
</template>
