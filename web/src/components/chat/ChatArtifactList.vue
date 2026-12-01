<script setup lang="ts">
import Icon from '@/components/common/Icon.vue'
import type { AttachmentInfo } from '@/types'
import { formatFileSize, getFileBadgeInfo } from '@/utils/fileTypes'

defineProps<{
  attachments: AttachmentInfo[]
  botId: string
  taskId: string
}>()
</script>

<template>
  <div v-for="(file, index) in attachments" :key="index" class="chat-artifact">
    <a
      :href="
        index === 0
          ? `/api/bots/${botId}/tasks/${taskId}/attachment`
          : `/api/bots/${botId}/tasks/${taskId}/attachments/${index}`
      "
      download
    >
      <span class="file-chip-badge">
        <Icon name="file" :size="14" />
      </span>
      <span>
        <strong>{{ file.name }}</strong>
        <small>{{ getFileBadgeInfo(file).label }} · {{ formatFileSize(file.size) }}</small>
      </span>
      <Icon name="download" :size="16" />
    </a>
  </div>
</template>
