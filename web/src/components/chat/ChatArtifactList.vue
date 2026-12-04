<script setup lang="ts">
import Icon from '@/components/common/Icon.vue'
import type { AttachmentInfo } from '@/types'
import { formatFileSize, getFileBadgeInfo, isVideoFileName } from '@/utils/fileTypes'
import VideoAttachment from './VideoAttachment.vue'

defineProps<{
  attachments: AttachmentInfo[]
  botId: string
  taskId: string
}>()

function attachmentUrl(botId: string, taskId: string, index: number): string {
  const base = `/api/bots/${encodeURIComponent(botId)}/tasks/${encodeURIComponent(taskId)}`
  return index === 0 ? `${base}/attachment` : `${base}/attachments/${index}`
}
</script>

<template>
  <template v-for="(file, index) in attachments" :key="index">
    <VideoAttachment
      v-if="isVideoFileName(file.name)"
      :name="file.name"
      :size="file.size"
      :url="attachmentUrl(botId, taskId, index)"
    />
    <div v-else class="chat-artifact">
      <a
        :href="attachmentUrl(botId, taskId, index)"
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
</template>
