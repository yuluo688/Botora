<script setup lang="ts">
import { computed, ref } from 'vue'
import ImageLightbox, { type LightboxImageItem } from '@/components/common/ImageLightbox.vue'
import { useLocale } from '@/composables/useLocale'
import { extractHostname, isHttpUrl } from '@/utils/url'
import type { ScreenshotInfo } from '@/types'

const { t } = useLocale()

const props = defineProps<{
  botId: string
  taskId: string
  screenshot: ScreenshotInfo
}>()

const lightboxOpen = ref(false)

const path = computed(
  () => `/api/bots/${props.botId}/tasks/${props.taskId}/screenshot`,
)
const width = computed(() => props.screenshot.width || 520)
const height = computed(() => props.screenshot.height || 760)
const landscape = computed(() => width.value > height.value)
const isHostShot = computed(() => Boolean(props.screenshot.host))
const host = computed(() => {
  if (isHostShot.value) return t('chat.hostDesktop')
  return extractHostname(props.screenshot.url) || props.screenshot.url
})
const downloadName = computed(() =>
  isHostShot.value ? 'botora-host-screen.jpg' : 'botora-browser-screen.jpg',
)

const lightboxItems = computed<LightboxImageItem[]>(() => [
  {
    src: path.value,
    name: downloadName.value,
    caption: `${host.value} · ${width.value} × ${height.value}`,
    downloadUrl: `${path.value}?download=1`,
    sourceUrl: !isHostShot.value && isHttpUrl(props.screenshot.url) ? props.screenshot.url : undefined,
  },
])
</script>

<template>
  <figure class="screenshot-attachment" :class="{ landscape }">
    <a
      :href="path"
      target="_blank"
      rel="noopener"
      class="screenshot-preview screenshot-preview-btn"
      :aria-label="t('chat.zoomScreenshot')"
      @click.prevent="lightboxOpen = true"
    >
      <img
        :src="path"
        :alt="isHostShot ? t('chat.hostDesktopScreenshotAlt') : t('chat.browserViewportScreenshotAlt')"
        :width="width"
        :height="height"
        loading="lazy"
      >
    </a>
    <figcaption>
      <p class="muted small">
        {{
          isHostShot
            ? t('chat.captureHostScreen')
            : screenshot.workspace && height > 810
              ? t('chat.captureFullPage')
              : t('chat.captureViewport')
        }}
      </p>
      <p class="muted small">
        {{ host }} · {{ width }} × {{ height }} ·
        {{ isHostShot ? t('chat.hostDesktopScreenshotAlt') : t('chat.screenshotMayContainLogin') }}
      </p>
      <div class="screenshot-actions">
        <button type="button" class="text-button" @click="lightboxOpen = true">
          {{ t('chat.zoomView') }}
        </button>
        <a :href="path" target="_blank" rel="noopener">{{ t('chat.openOriginalImage') }}</a>
        <a
          v-if="!isHostShot && isHttpUrl(screenshot.url)"
          :href="screenshot.url"
          target="_blank"
          rel="noreferrer"
        >
          {{ t('chat.screenshotSource') }}
        </a>
        <a :href="`${path}?download=1`" :download="downloadName">{{ t('chat.downloadScreenshot') }}</a>
      </div>
    </figcaption>
    <ImageLightbox
      v-if="lightboxOpen"
      :images="lightboxItems"
      @close="lightboxOpen = false"
    />
  </figure>
</template>
