<script setup lang="ts">
import { computed, ref } from 'vue'
import ImageLightbox, { type LightboxImageItem } from '@/components/common/ImageLightbox.vue'
import { useLocale } from '@/composables/useLocale'
import { formatFileSize, getFileBadgeInfo } from '@/utils/fileTypes'

const { t } = useLocale()

const props = defineProps<{
  name: string
  size?: number
  url: string
}>()

const lightboxOpen = ref(false)

const inlineUrl = computed(() => {
  const sep = props.url.includes('?') ? '&' : '?'
  return `${props.url}${sep}inline=1`
})

const badge = computed(() => getFileBadgeInfo({ name: props.name }))

const caption = computed(() => {
  const parts = [badge.value.label]
  if (props.size !== undefined && props.size > 0) {
    parts.push(formatFileSize(props.size))
  }
  return parts.join(' · ')
})

const lightboxItems = computed<LightboxImageItem[]>(() => [
  {
    src: inlineUrl.value,
    name: props.name,
    caption: caption.value,
    downloadUrl: props.url,
    kind: 'video',
  },
])
</script>

<template>
  <figure class="screenshot-attachment landscape video-attachment">
    <div class="video-preview-stage">
      <video
        :src="inlineUrl"
        controls
        playsinline
        preload="metadata"
        :aria-label="t('chat.browserRecordingAria', { name })"
      />
    </div>
    <figcaption>
      <p class="video-attachment-title">
        <strong>{{ name }}</strong>
      </p>
      <p class="muted small">
        {{ caption }} · {{ t('chat.botBrowserRecording') }}
      </p>
      <div class="screenshot-actions">
        <button type="button" class="text-button" @click="lightboxOpen = true">
          {{ t('chat.zoomPlay') }}
        </button>
        <a :href="inlineUrl" target="_blank" rel="noopener">{{ t('chat.openInNewWindow') }}</a>
        <a :href="url" :download="name">{{ t('chat.downloadVideo') }}</a>
      </div>
    </figcaption>
    <ImageLightbox
      v-if="lightboxOpen"
      :images="lightboxItems"
      @close="lightboxOpen = false"
    />
  </figure>
</template>
