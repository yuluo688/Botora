<script setup lang="ts">
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import type { PendingImageItem } from '@/composables/useComposerImages'
import { formatFileSize, getFileBadgeInfo } from '@/utils/fileTypes'

const { t } = useLocale()

defineProps<{
  items: PendingImageItem[]
}>()

const emit = defineEmits<{
  remove: [localId: string]
}>()
</script>

<template>
  <div v-if="items.length" class="composer-images">
    <template v-for="item in items" :key="item.localId">
      <div
        v-if="item.kind === 'image' && !item.uploading && !item.error"
        class="composer-image-chip"
      >
        <img :src="item.previewUrl" :alt="item.name">
        <button
          type="button"
          class="composer-image-remove"
          :aria-label="t('chat.removeImage')"
          @click="emit('remove', item.localId)"
        >
          <Icon name="close" :size="11" />
        </button>
      </div>
      <div
        v-else
        class="composer-file-chip"
        :class="{ failed: Boolean(item.error) }"
      >
        <Icon
          v-if="item.kind === 'image' || item.uploading || item.error"
          :name="item.kind === 'image' ? 'image' : 'file'"
          class="composer-file-icon"
          :size="16"
        />
        <span v-else class="file-ext-badge compact" :data-tone="getFileBadgeInfo({ name: item.name }).tone">
          {{ getFileBadgeInfo({ name: item.name }).label }}
        </span>
        <div class="composer-file-meta">
          <span class="composer-file-name" :title="item.name">{{ item.name }}</span>
          <span v-if="item.uploading" class="composer-file-state">{{ t('chat.uploading') }}</span>
          <span v-else-if="item.error" class="composer-file-state error">{{ t('chat.uploadFailed') }}</span>
          <span v-else class="composer-file-state">{{ formatFileSize(item.size) }}</span>
        </div>
        <button
          type="button"
          class="composer-file-remove"
          :aria-label="t('chat.removeAttachment', { name: item.name })"
          @click="emit('remove', item.localId)"
        >
          <Icon name="close" :size="11" />
        </button>
      </div>
    </template>
  </div>
</template>
