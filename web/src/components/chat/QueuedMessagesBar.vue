<script setup lang="ts">
import { ref } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'

export interface QueuedMessageEntry {
  id: string
  text: string
  imageCount?: number
  fileCount?: number
  hasQuote?: boolean
}

defineProps<{
  items: QueuedMessageEntry[]
  subtitle: string
  busyId?: string
  disabled?: boolean
}>()

const emit = defineEmits<{
  'send-now': [id: string]
  edit: [id: string]
  delete: [id: string]
}>()

const { t } = useLocale()
const collapsed = ref(false)
</script>

<template>
  <div
    v-if="items.length"
    class="queued-bar"
    :class="{ 'is-collapsed': collapsed }"
    role="region"
    :aria-label="t('queued.title')"
  >
    <button
      type="button"
      class="queued-bar-head"
      :aria-expanded="!collapsed"
      :aria-label="t('queued.toggle')"
      @click="collapsed = !collapsed"
    >
      <span class="queued-bar-head-main">
        <span class="queued-bar-title">{{ t('queued.title') }}</span>
        <span class="queued-bar-count">{{ items.length }}</span>
        <span class="queued-bar-subtitle">{{ subtitle }}</span>
      </span>
      <Icon
        name="down"
        :size="14"
        class="queued-bar-chevron"
        :class="{ collapsed }"
      />
    </button>

    <ul v-show="!collapsed" class="queued-bar-list">
      <li v-for="item in items" :key="item.id" class="queued-bar-item">
        <div class="queued-bar-content">
          <p v-if="item.text" class="queued-bar-text">{{ item.text }}</p>
          <div
            v-if="item.hasQuote || item.imageCount || item.fileCount"
            class="queued-bar-tags"
          >
            <span v-if="item.hasQuote" class="queued-bar-tag">
              <Icon name="quote" :size="11" />
              {{ t('queued.quoteTag') }}
            </span>
            <span v-if="item.imageCount" class="queued-bar-tag">
              <Icon name="image" :size="11" />
              {{ t('queued.imageTag') }}{{ item.imageCount > 1 ? ` ×${item.imageCount}` : '' }}
            </span>
            <span v-if="item.fileCount" class="queued-bar-tag">
              <Icon name="file" :size="11" />
              {{ t('queued.fileTag') }}{{ item.fileCount > 1 ? ` ×${item.fileCount}` : '' }}
            </span>
          </div>
        </div>
        <div class="queued-bar-actions">
          <button
            type="button"
            class="queued-bar-action"
            :title="t('queued.sendNow')"
            :aria-label="t('queued.sendNow')"
            :disabled="disabled || busyId === item.id"
            @click="emit('send-now', item.id)"
          >
            <Icon name="arrowRight" :size="14" />
          </button>
          <button
            type="button"
            class="queued-bar-action"
            :title="t('queued.edit')"
            :aria-label="t('queued.edit')"
            :disabled="disabled || busyId === item.id"
            @click="emit('edit', item.id)"
          >
            <Icon name="edit" :size="14" />
          </button>
          <button
            type="button"
            class="queued-bar-action danger"
            :title="t('queued.delete')"
            :aria-label="t('queued.delete')"
            :disabled="disabled || busyId === item.id"
            @click="emit('delete', item.id)"
          >
            <Icon name="delete" :size="14" />
          </button>
        </div>
      </li>
    </ul>
  </div>
</template>
