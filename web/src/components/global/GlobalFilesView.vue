<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { listAllUnifiedFiles } from '@/api'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import ImageLightbox, { type LightboxImageItem } from '@/components/common/ImageLightbox.vue'
import { useLocale } from '@/composables/useLocale'
import { useMediaQuery } from '@/composables/useMediaQuery'
import { classifyFileCategory, formatFileSize, getFileBadgeInfo, type FileCategory } from '@/utils/fileTypes'
import { formatErrorMessage, formatSidebarTime } from '@/utils/format'
import type { Bot, UnifiedFileItem } from '@/types'

const props = defineProps<{ bots: Bot[] }>()

const emit = defineEmits<{
  back: []
}>()

const { t } = useLocale()

type ViewMode = 'masonry' | 'list'

const items = ref<UnifiedFileItem[]>([])
const loading = ref(false)
const error = ref('')
const search = ref('')
const filterCategory = ref<FileCategory>('all')
const selectedBot = ref('')
const sourceBot = computed(() =>
  props.bots.some((bot) => bot.id === selectedBot.value) ? selectedBot.value : '',
)
const sourceOptions = computed(() => [
  { value: '', label: t('globalFiles.allBots') },
  ...props.bots.map((bot) => ({ value: bot.id, label: bot.name })),
])
const isNarrow = useMediaQuery('(max-width: 850px)')
const viewMode = ref<ViewMode>('masonry')
const lightboxIndex = ref(-1)
const bodyRef = ref<HTMLElement | null>(null)
const columnCount = ref(4)

let resizeObserver: ResizeObserver | null = null
let request = 0

function updateColumnCount(width: number): void {
  if (width >= 980) {
    columnCount.value = 4
  } else if (width >= 680) {
    columnCount.value = 3
  } else if (width >= 340) {
    columnCount.value = 2
  } else {
    columnCount.value = 1
  }
}

function syncColumns(): void {
  const w = bodyRef.value?.clientWidth || (typeof window !== 'undefined' ? window.innerWidth : 1200)
  updateColumnCount(w)
}

const categoryCounts = computed(() => {
  let image = 0
  let video = 0
  let code = 0
  let other = 0
  for (const item of items.value) {
    const cat = classifyFileCategory(item)
    if (cat === 'image') image += 1
    else if (cat === 'video') video += 1
    else if (cat === 'code') code += 1
    else other += 1
  }
  return { all: items.value.length, image, video, code, other }
})

const categoryTabs = computed<{ id: FileCategory; label: string; count: number }[]>(() => [
  { id: 'all', label: t('common.all'), count: categoryCounts.value.all },
  { id: 'image', label: t('common.image'), count: categoryCounts.value.image },
  { id: 'video', label: t('globalFiles.cat.video'), count: categoryCounts.value.video },
  { id: 'code', label: t('common.code'), count: categoryCounts.value.code },
  { id: 'other', label: t('globalFiles.cat.other'), count: categoryCounts.value.other },
])

const filteredItems = computed(() => {
  const q = search.value.trim().toLowerCase()
  return items.value.filter((item) => {
    if (filterCategory.value !== 'all' && classifyFileCategory(item) !== filterCategory.value) {
      return false
    }
    if (!q) return true
    const label = (item.path || item.name || '').toLowerCase()
    return label.includes(q) || item.name.toLowerCase().includes(q)
  })
})

const masonryColumns = computed(() => {
  const count = Math.max(1, columnCount.value)
  const cols: UnifiedFileItem[][] = Array.from({ length: count }, () => [])
  const heights = new Array<number>(count).fill(0)
  for (let i = 0; i < filteredItems.value.length; i += 1) {
    const item = filteredItems.value[i]
    let targetCol = 0
    if (i < count) {
      targetCol = i
    } else {
      for (let c = 1; c < count; c += 1) {
        if (heights[c] < heights[targetCol]) targetCol = c
      }
    }
    cols[targetCol].push(item)
    const estRatio =
      isImageItem(item) && item.width && item.height
        ? Math.min(2.2, Math.max(0.45, item.height / item.width))
        : isPreviewable(item)
          ? 0.72
          : 0.36
    heights[targetCol] += estRatio + 0.08
  }
  return cols
})

const previewableItems = computed(() =>
  filteredItems.value.filter((item) => isPreviewable(item)),
)

const lightboxImages = computed<LightboxImageItem[]>(() =>
  previewableItems.value.map((item) => ({
    src: item.preview_url!,
    name: item.name,
    caption: buildCaption(item),
    downloadUrl: item.download_url,
    kind: isVideoItem(item) ? 'video' : 'image',
  })),
)

function buildCaption(item: UnifiedFileItem): string {
  const parts: string[] = []
  if (item.width && item.height) parts.push(`${item.width} × ${item.height}`)
  if (item.size > 0) parts.push(formatFileSize(item.size))
  const timeText = formatSidebarTime(item.created_at)
  if (timeText) parts.push(timeText)
  return parts.join(' · ')
}

function displayName(item: UnifiedFileItem): string {
  return item.path || item.name
}

function isImageItem(item: UnifiedFileItem): boolean {
  return item.kind === 'image' && Boolean(item.preview_url)
}

function isVideoItem(item: UnifiedFileItem): boolean {
  return item.kind === 'video' && Boolean(item.preview_url)
}

function isPreviewable(item: UnifiedFileItem): boolean {
  return isImageItem(item) || isVideoItem(item)
}

function imageBoxStyle(item: UnifiedFileItem): Record<string, string> | undefined {
  if (item.width && item.height) {
    return { aspectRatio: `${item.width} / ${item.height}` }
  }
  return undefined
}

function openPreview(item: UnifiedFileItem): void {
  if (!isPreviewable(item)) return
  const idx = previewableItems.value.findIndex((entry) => entry.id === item.id)
  if (idx >= 0) {
    lightboxIndex.value = idx
  }
}

async function load(): Promise<void> {
  const marker = ++request
  loading.value = true
  error.value = ''
  try {
    const files = await listAllUnifiedFiles(sourceBot.value)
    if (marker === request) items.value = files
  } catch (err) {
    if (marker === request) error.value = formatErrorMessage(err)
  } finally {
    if (marker === request) loading.value = false
  }
}

watch(sourceBot, () => {
  items.value = []
  lightboxIndex.value = -1
  void load()
}, { immediate: true })

onMounted(() => {
  syncColumns()
  if (typeof ResizeObserver !== 'undefined' && bodyRef.value) {
    resizeObserver = new ResizeObserver((entries) => {
      const entry = entries[0]
      if (entry) updateColumnCount(entry.contentRect.width)
    })
    resizeObserver.observe(bodyRef.value)
  } else if (typeof window !== 'undefined') {
    window.addEventListener('resize', syncColumns)
  }
})

onBeforeUnmount(() => {
  request += 1
  resizeObserver?.disconnect()
  if (typeof window !== 'undefined') {
    window.removeEventListener('resize', syncColumns)
  }
})
</script>

<template>
  <section class="global-hub" aria-labelledby="global-files-title">
    <header class="global-hub-head global-files-head">
      <div class="global-hub-title">
        <button
          class="icon-button mobile-only"
          type="button"
          :aria-label="t('globalFiles.backToList')"
          @click="emit('back')"
        >
          <Icon name="back" />
        </button>
        <h2 id="global-files-title">{{ t('globalFiles.title') }}</h2>
      </div>

      <div class="global-hub-actions global-files-controls">
        <div class="global-hub-search global-files-search">
          <Icon name="search" :size="14" />
          <input
            v-model="search"
            type="search"
            :placeholder="t('globalFiles.searchPlaceholder')"
            :aria-label="t('globalFiles.searchAria')"
          >
        </div>

        <div v-if="!isNarrow" class="view-mode-switch" role="group" :aria-label="t('globalFiles.viewModeAria')">
          <button
            type="button"
            class="view-mode-btn"
            :aria-pressed="viewMode === 'masonry'"
            :title="t('globalFiles.masonryView')"
            :aria-label="t('globalFiles.masonryView')"
            @click="viewMode = 'masonry'"
          >
            <Icon name="grid" :size="15" />
          </button>
          <button
            type="button"
            class="view-mode-btn"
            :aria-pressed="viewMode === 'list'"
            :title="t('globalFiles.listView')"
            :aria-label="t('globalFiles.listView')"
            @click="viewMode = 'list'"
          >
            <Icon name="list" :size="15" />
          </button>
        </div>

        <button
          class="icon-button"
          type="button"
          :title="t('globalFiles.refresh')"
          :aria-label="t('globalFiles.refresh')"
          :disabled="loading"
          @click="load"
        >
          <Icon name="refresh" :size="16" />
        </button>
      </div>
    </header>

    <div class="global-files-tabs-bar" role="tablist" :aria-label="t('globalFiles.filterTypeAria')">
      <button
        v-for="tab in categoryTabs"
        :key="tab.id"
        type="button"
        role="tab"
        class="global-files-tab"
        :aria-selected="filterCategory === tab.id"
        @click="filterCategory = tab.id"
      >
        <span>{{ tab.label }}</span>
        <small>{{ tab.count }}</small>
      </button>
    </div>

    <div v-if="bots.length && (isNarrow || sourceBot)" class="global-file-source">
      <label for="global-files-source">{{ t('globalFiles.sourceLabel') }}</label>
      <DarkSelect
        id="global-files-source"
        :model-value="sourceBot"
        :options="sourceOptions"
        :aria-label="t('globalFiles.sourceAria')"
        @update:model-value="selectedBot = $event"
      />
    </div>

    <div ref="bodyRef" class="global-hub-body global-files-gallery-body">
      <p v-if="error" class="error small" role="alert">{{ error }}</p>

      <div v-if="loading && !items.length" class="global-hub-empty">
        <p class="muted">{{ t('globalFiles.loading') }}</p>
      </div>

      <div v-else-if="!filteredItems.length" class="global-hub-empty">
        <Icon name="folder" :size="24" class="muted" />
        <p>{{ search.trim() || sourceBot ? t('globalFiles.emptyMatched') : t('globalFiles.empty') }}</p>
      </div>

      <div v-else-if="isNarrow" class="global-files-card">
        <div class="global-files-rows">
          <component
            :is="isPreviewable(item) ? 'button' : 'a'"
            v-for="item in filteredItems"
            :key="item.id"
            class="global-file-row mobile-file-entry"
            :type="isPreviewable(item) ? 'button' : undefined"
            :href="isPreviewable(item) ? undefined : item.download_url"
            :download="isPreviewable(item) ? undefined : item.name"
            :aria-label="`${isPreviewable(item) ? t('globalFiles.previewAction') : t('globalFiles.downloadAction')} ${displayName(item)}`"
            @click="openPreview(item)"
          >
            <Icon :name="isVideoItem(item) ? 'play' : isImageItem(item) ? 'image' : 'file'" :size="17" />
            <span class="global-file-info">
              <span class="global-file-path">{{ displayName(item) }}</span>
              <span class="global-file-meta">{{ formatFileSize(item.size) }}</span>
            </span>
            <Icon name="chevron" :size="15" />
          </component>
        </div>
      </div>

      <div
        v-else-if="viewMode === 'masonry'"
        class="global-masonry-grid"
        :style="{ '--masonry-cols': String(columnCount) }"
      >
        <div
          v-for="(col, colIdx) in masonryColumns"
          :key="colIdx"
          class="global-masonry-col"
        >
          <template v-for="item in col" :key="item.id">
            <article v-if="isImageItem(item)" class="global-masonry-item is-image">
              <button
                type="button"
                class="global-masonry-image-trigger"
                :style="imageBoxStyle(item)"
                :aria-label="t('globalFiles.zoomAria', { name: item.name })"
                @click="openPreview(item)"
              >
                <img :src="item.preview_url" :alt="item.name" loading="lazy">
              </button>
              <div class="global-masonry-caption">
                <strong>{{ displayName(item) }}</strong>
                <small>{{ buildCaption(item) }}</small>
              </div>
              <a
                class="global-masonry-dl"
                :href="item.download_url"
                :download="item.name"
                :title="t('globalFiles.downloadFile')"
                :aria-label="t('globalFiles.downloadFile')"
                @click.stop
              >
                <Icon name="download" :size="13" />
              </a>
            </article>

            <article v-else-if="isVideoItem(item)" class="global-masonry-item is-image is-video">
              <div class="global-masonry-video-wrap">
                <video
                  :src="item.preview_url"
                  controls
                  playsinline
                  preload="metadata"
                  :aria-label="t('globalFiles.playVideoAria', { name: item.name })"
                />
                <button
                  type="button"
                  class="global-masonry-expand"
                  :aria-label="t('globalFiles.zoomAria', { name: item.name })"
                  :title="t('globalFiles.expandPlay')"
                  @click="openPreview(item)"
                >
                  <Icon name="expand" :size="13" />
                </button>
              </div>
              <div class="global-masonry-caption">
                <strong>{{ displayName(item) }}</strong>
                <small>{{ buildCaption(item) }}</small>
              </div>
              <a
                class="global-masonry-dl"
                :href="item.download_url"
                :download="item.name"
                :title="t('globalFiles.downloadFile')"
                :aria-label="t('globalFiles.downloadFile')"
                @click.stop
              >
                <Icon name="download" :size="13" />
              </a>
            </article>

            <article v-else class="global-masonry-item is-file">
              <div class="global-masonry-file-top">
                <span class="file-ext-badge" :data-tone="getFileBadgeInfo(item).tone">
                  {{ getFileBadgeInfo(item).label }}
                </span>
                <strong class="global-masonry-file-title" :title="displayName(item)">
                  {{ displayName(item) }}
                </strong>
                <a
                  class="icon-button global-card-dl"
                  :href="item.download_url"
                  :download="item.name"
                  :title="t('globalFiles.downloadFile')"
                  :aria-label="t('globalFiles.downloadFile')"
                >
                  <Icon name="download" :size="14" />
                </a>
              </div>
              <div class="global-masonry-file-meta">
                <span>{{ formatFileSize(item.size) }}</span>
                <span v-if="item.created_at">{{ formatSidebarTime(item.created_at) }}</span>
              </div>
            </article>
          </template>
        </div>
      </div>

      <div v-else class="global-files-card">
        <div class="global-files-rows">
          <div v-for="item in filteredItems" :key="item.id" class="global-file-row">
            <button
              v-if="isPreviewable(item)"
              type="button"
              class="global-file-main previewable"
              @click="openPreview(item)"
            >
              <span class="global-file-thumb" :class="{ 'is-video': isVideoItem(item) }">
                <Icon v-if="isVideoItem(item)" name="play" :size="17" />
                <img v-else :src="item.preview_url" :alt="item.name" loading="lazy">
              </span>
              <span class="global-file-info">
                <span class="global-file-path">{{ displayName(item) }}</span>
                <span class="global-file-meta">
                  <span>{{ formatFileSize(item.size) }}</span>
                  <span v-if="item.width && item.height">{{ item.width }} × {{ item.height }}</span>
                  <span v-if="item.created_at">{{ formatSidebarTime(item.created_at) }}</span>
                </span>
              </span>
            </button>

            <div v-else class="global-file-main">
              <span class="global-file-icon-box">
                <span class="file-ext-badge compact" :data-tone="getFileBadgeInfo(item).tone">
                  {{ getFileBadgeInfo(item).label }}
                </span>
              </span>
              <span class="global-file-info">
                <span class="global-file-path">{{ displayName(item) }}</span>
                <span class="global-file-meta">
                  <span>{{ formatFileSize(item.size) }}</span>
                  <span v-if="item.created_at">{{ formatSidebarTime(item.created_at) }}</span>
                </span>
              </span>
            </div>

            <div class="global-file-actions">
              <button
                v-if="isPreviewable(item)"
                type="button"
                class="icon-button"
                :title="t('globalFiles.zoomView')"
                :aria-label="t('globalFiles.zoomView')"
                @click="openPreview(item)"
              >
                <Icon name="expand" :size="14" />
              </button>
              <a
                class="icon-button"
                :href="item.download_url"
                :download="item.name"
                :title="t('globalFiles.downloadFile')"
                :aria-label="t('globalFiles.downloadFile')"
              >
                <Icon name="download" :size="14" />
              </a>
            </div>
          </div>
        </div>
      </div>
    </div>

    <ImageLightbox
      v-if="lightboxIndex >= 0 && lightboxImages.length"
      :images="lightboxImages"
      :start-index="lightboxIndex"
      @close="lightboxIndex = -1"
    />
  </section>
</template>
