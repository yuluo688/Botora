<script setup lang="ts">
import { computed } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'

const { t } = useLocale()

const props = withDefaults(defineProps<{
  globalPage: 'chat' | 'routines' | 'files' | 'usage' | 'settings'
  view: 'dashboard' | 'detail' | 'control'
  tokenUsageEnabled?: boolean
}>(), { tokenUsageEnabled: true })

const emit = defineEmits<{
  navigate: [page: 'chat' | 'routines' | 'files' | 'usage']
}>()

const visibleRoutes = computed(() => {
  const routes = [
    { id: 'chat', label: t('nav.chat'), accessibleLabel: t('nav.chat'), icon: 'chat' },
    { id: 'routines', label: t('sidebar.routines'), accessibleLabel: t('nav.allRoutines'), icon: 'repeat' },
    { id: 'files', label: t('nav.files'), accessibleLabel: t('sidebar.allFiles'), icon: 'folder' },
    { id: 'usage', label: t('nav.tokenUsage'), accessibleLabel: t('nav.tokenUsage'), icon: 'list' },
  ] as const
  return routes.filter((route) => route.id !== 'usage' || props.tokenUsageEnabled !== false)
})
</script>

<template>
  <nav class="global-rail" :aria-label="t('nav.mainAria')">
    <button
      v-for="route in visibleRoutes"
      :key="route.id"
      class="rail-button"
      type="button"
      :aria-current="globalPage === route.id ? 'page' : undefined"
      :aria-label="route.accessibleLabel"
      :disabled="view === 'control'"
      @click="emit('navigate', route.id)"
    >
      <Icon :name="route.icon" :size="16" />
      {{ route.label }}
    </button>
  </nav>
</template>
