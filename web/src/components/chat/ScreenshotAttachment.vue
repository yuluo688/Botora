<script setup lang="ts">
import { computed } from 'vue'
import { extractHostname, isHttpUrl } from '@/utils/url'
import type { ScreenshotInfo } from '@/types'

const props = defineProps<{
  botId: string
  taskId: string
  screenshot: ScreenshotInfo
}>()

const path = computed(
  () => `/api/bots/${props.botId}/tasks/${props.taskId}/screenshot`,
)
const width = computed(() => props.screenshot.width || 520)
const height = computed(() => props.screenshot.height || 760)
const landscape = computed(() => width.value > height.value)
const host = computed(
  () => extractHostname(props.screenshot.url) || props.screenshot.url,
)
</script>

<template>
  <figure class="screenshot-attachment" :class="{ landscape }">
    <a
      class="screenshot-preview"
      :href="path"
      target="_blank"
      rel="noopener"
      aria-label="打开原图（新标签页）"
    >
      <img
        :src="path"
        :alt="screenshot.workspace ? '持久浏览器视口截图' : '已核对公开网页的视口截图'"
        :width="width"
        :height="height"
        loading="lazy"
      >
    </a>
    <figcaption>
      <p class="muted small">
        {{
          screenshot.reopened
            ? '重新打开后截取，不是之前的画面'
            : screenshot.workspace && height > 810
              ? '本次任务截取 · 整页'
              : '本次任务截取 · 当前视口'
        }}
      </p>
      <p class="muted small">
        {{ host }} · {{ width }} × {{ height }} ·
        {{
          screenshot.workspace
            ? '持久浏览器，画面可能包含登录信息'
            : landscape
              ? '匿名浏览'
              : '旧版竖屏截图'
        }}
      </p>
      <div class="screenshot-actions">
        <a :href="path" target="_blank" rel="noopener">打开原图 ↗</a>
        <a
          v-if="isHttpUrl(screenshot.url)"
          :href="screenshot.url"
          target="_blank"
          rel="noreferrer"
        >
          截图来源 ↗
        </a>
        <a :href="`${path}?download=1`" download="bothub-public-page.jpg">下载截图 ↓</a>
      </div>
    </figcaption>
  </figure>
</template>
