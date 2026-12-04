<script setup lang="ts">
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import type { ChatInputFileInfo } from '@/types'
import { formatFileSize, getFileBadgeInfo } from '@/utils/fileTypes'

const { t } = useLocale()

defineProps<{
  files?: ChatInputFileInfo[]
}>()
</script>

<template>
  <div v-if="files?.length" class="user-file-list">
    <a
      v-for="file in files"
      :key="file.id"
      class="user-file-chip"
      :href="`/api/chat-files/${file.id}`"
      :download="file.name"
      :title="t('chat.downloadFileTitle', { name: file.name })"
      @click.stop
    >
      <span class="file-ext-badge compact" :data-tone="getFileBadgeInfo({ name: file.name }).tone">
        {{ getFileBadgeInfo({ name: file.name }).label }}
      </span>
      <span class="user-file-meta">
        <span class="user-file-name">{{ file.name }}</span>
        <span class="user-file-size">{{ formatFileSize(file.size) }}</span>
      </span>
      <Icon name="download" :size="13" class="user-file-dl" />
    </a>
  </div>
</template>
