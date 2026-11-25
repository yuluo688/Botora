<script setup lang="ts">
import Icon from '@/components/common/Icon.vue'
import type { PendingImageItem } from '@/composables/useComposerImages'
import { formatFileSize, getFileBadgeInfo } from '@/utils/fileTypes'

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
        v-if="item.kind === 'image'"
        class="composer-image-chip"
        :class="{ failed: Boolean(item.error) }"
      >
        <img :src="item.previewUrl" :alt="item.name">
        <span v-if="item.uploading" class="composer-image-status">上传中…</span>
        <span v-else-if="item.error" class="composer-image-status error">失败</span>
        <button
          type="button"
          class="composer-image-remove"
          aria-label="移除图片"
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
        <span class="file-ext-badge compact" :data-tone="getFileBadgeInfo({ name: item.name }).tone">
          {{ getFileBadgeInfo({ name: item.name }).label }}
        </span>
        <div class="composer-file-meta">
          <span class="composer-file-name" :title="item.name">{{ item.name }}</span>
          <span v-if="item.uploading" class="composer-file-state">上传中…</span>
          <span v-else-if="item.error" class="composer-file-state error">失败</span>
          <span v-else class="composer-file-state">{{ formatFileSize(item.size) }}</span>
        </div>
        <button
          type="button"
          class="composer-file-remove"
          :aria-label="`移除附件 ${item.name}`"
          @click="emit('remove', item.localId)"
        >
          <Icon name="close" :size="11" />
        </button>
      </div>
    </template>
  </div>
</template>
