<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useLocale } from '@/composables/useLocale'
import { useMediaQuery } from '@/composables/useMediaQuery'
import type { ChatGroup, ChatImageInfo } from '@/types'
import DarkSelect, { type DarkSelectOption } from './DarkSelect.vue'
import Icon from './Icon.vue'

const { t } = useLocale()

export interface LightboxImageItem {
  src: string
  name?: string
  caption?: string
  downloadUrl?: string
  sourceUrl?: string
  kind?: 'image' | 'video'
  chatImage?: ChatImageInfo
}

const props = withDefaults(
  defineProps<{
    images: LightboxImageItem[]
    startIndex?: number
    canReuse?: boolean
    groups?: ChatGroup[]
  }>(),
  {
    startIndex: 0,
    canReuse: false,
    groups: () => [],
  },
)

const emit = defineEmits<{
  close: []
  reuse: [image: ChatImageInfo]
  'forward-group': [image: ChatImageInfo, groupId: string]
}>()

const index = ref(Math.max(0, Math.min(props.startIndex, props.images.length - 1)))
const zoomed = ref(false)
const mobile = useMediaQuery('(max-width: 850px)')

const current = computed(() => props.images[index.value])
const isVideo = computed(() => current.value?.kind === 'video')

const forwardGroupOptions = computed<DarkSelectOption[]>(() => props.groups.map((group) => ({
  value: group.id,
  label: group.name,
  group: mobile.value ? t('lightbox.forwardGroupTitleMobile') : t('lightbox.forwardGroupTitle'),
  icon: 'users',
})))

function handleGroupSelect(groupId: string): void {
  if (groupId && current.value?.chatImage) {
    emit('forward-group', current.value.chatImage, groupId)
    emit('close')
  }
}

function prev(): void {
  if (props.images.length <= 1) return
  zoomed.value = false
  index.value = (index.value - 1 + props.images.length) % props.images.length
}

function next(): void {
  if (props.images.length <= 1) return
  zoomed.value = false
  index.value = (index.value + 1) % props.images.length
}

function handleKey(event: KeyboardEvent): void {
  if (event.defaultPrevented) return
  if (event.key === 'Escape') {
    event.preventDefault()
    emit('close')
  } else if (event.key === 'ArrowLeft') {
    prev()
  } else if (event.key === 'ArrowRight') {
    next()
  }
}

onMounted(() => window.addEventListener('keydown', handleKey))
onBeforeUnmount(() => window.removeEventListener('keydown', handleKey))
</script>

<template>
  <Teleport to="body">
    <div
      class="lightbox-backdrop"
      role="dialog"
      aria-modal="true"
      :aria-label="isVideo ? t('lightbox.videoPreview') : t('lightbox.imagePreview')"
      @click.self="emit('close')"
    >
      <header class="lightbox-bar">
        <div class="lightbox-meta">
          <strong>{{ current?.name || (isVideo ? t('lightbox.videoPreview') : t('lightbox.imagePreview')) }}</strong>
          <small v-if="current?.caption">{{ current.caption }}</small>
          <small v-else-if="images.length > 1" class="lightbox-mobile-count">{{ index + 1 }} / {{ images.length }}</small>
        </div>
        <div class="lightbox-header-actions">
          <a
            v-if="current?.sourceUrl"
            :href="current.sourceUrl"
            target="_blank"
            rel="noreferrer"
            class="icon-button lightbox-mobile-link"
            :aria-label="t('common.sourceWebpage')"
          >
            <Icon name="external" :size="17" />
          </a>
          <a
            v-if="current?.downloadUrl || current?.src"
            :href="current?.downloadUrl || current?.src"
            :download="current?.name || 'image'"
            class="icon-button lightbox-mobile-link"
            :aria-label="t('common.download')"
          >
            <Icon name="download" :size="17" />
          </a>
          <button
            type="button"
            class="icon-button lightbox-close"
            :aria-label="t('lightbox.closePreview')"
            @click="emit('close')"
          >
            <Icon name="close" :size="17" />
          </button>
        </div>
      </header>

      <div class="lightbox-stage" :class="{ zoomed: zoomed && !isVideo }" @click.self="emit('close')">
        <video
          v-if="current && isVideo"
          :key="current.src"
          :src="current.src"
          controls
          playsinline
          preload="metadata"
          class="lightbox-video"
        />
        <img
          v-else-if="current"
          :src="current.src"
          :alt="current.name || t('common.image')"
          @click="zoomed = !zoomed"
        >
      </div>
      <template v-if="images.length > 1">
        <button
          type="button"
          class="lightbox-nav prev"
          :aria-label="t('lightbox.prevImage')"
          @click="prev"
        >
          <Icon name="left" :size="17" />
        </button>
        <button
          type="button"
          class="lightbox-nav next"
          :aria-label="t('lightbox.nextImage')"
          @click="next"
        >
          <Icon name="chevron" :size="17" />
        </button>
      </template>

      <div class="lightbox-actions">
          <span v-if="images.length > 1" class="lightbox-count">{{ index + 1 }} / {{ images.length }}</span>
          <button
            v-if="canReuse && current?.chatImage"
            type="button"
            class="lightbox-btn lightbox-reuse"
            @click="emit('reuse', current.chatImage); emit('close')"
          >
            <Icon :name="mobile ? 'quote' : 'image'" :size="15" />
            <span class="lightbox-desktop-label">{{ t('lightbox.reuseInComposer') }}</span>
            <span class="lightbox-mobile-label">{{ t('lightbox.reuseMobile') }}</span>
          </button>
          <DarkSelect
            v-if="current?.chatImage && groups.length"
            model-value=""
            :options="forwardGroupOptions"
            class="lightbox-forward"
            variant="compact"
            align="right"
            :aria-label="t('lightbox.forwardGroupTitleMobile')"
            trigger-icon="users"
            @change="handleGroupSelect"
          >
            <template #trigger-label>
              <span class="lightbox-desktop-label">{{ t('lightbox.forwardGroupTitle') }}</span>
              <span class="lightbox-mobile-label">{{ t('lightbox.forwardMobile') }}</span>
            </template>
          </DarkSelect>
          <button
            v-if="!isVideo"
            type="button"
            class="lightbox-btn lightbox-zoom"
            @click="zoomed = !zoomed"
          >
            <Icon name="expand" :size="15" /> {{ zoomed ? t('lightbox.fitWindow') : t('lightbox.zoomIn') }}
          </button>
          <a
            v-if="current?.sourceUrl"
            :href="current.sourceUrl"
            target="_blank"
            rel="noreferrer"
            class="lightbox-btn lightbox-desktop-link"
          >
            <Icon name="external" :size="15" /> {{ t('common.sourceWebpage') }}
          </a>
          <a
            v-if="current?.downloadUrl || current?.src"
            :href="current?.downloadUrl || current?.src"
            :download="current?.name || 'image'"
            class="lightbox-btn lightbox-desktop-link lightbox-download"
          >
            <Icon name="download" :size="15" /> {{ t('common.download') }}
          </a>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.lightbox-backdrop {
  position: fixed;
  inset: 0;
  z-index: 235;
  display: grid;
  grid-template-rows: 94px minmax(0, 1fr) 58px;
  gap: 20px;
  padding-bottom: clamp(26px, 10.45dvh, 94px);
  background: var(--lightbox-backdrop);
}

.lightbox-bar {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  padding: 23px 30px 0;
}

.lightbox-meta {
  display: grid;
  gap: 6px;
  min-width: 0;
}

.lightbox-meta strong,
.lightbox-meta small {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.lightbox-meta strong {
  font-size: 17px;
  line-height: 25px;
}

.lightbox-meta small {
  color: var(--faint);
  font-size: 12px;
  line-height: 18px;
}

.lightbox-header-actions {
  display: flex;
  gap: 8px;
  flex: none;
}

.lightbox-close,
.lightbox-nav {
  color: var(--muted);
  background: var(--surface-elevated);
  border: 1px solid var(--line-strong);
  border-radius: 8px;
}

.lightbox-close {
  width: 32px;
  height: 32px;
  margin-top: 10px;
}

.lightbox-stage {
  display: grid;
  place-items: center;
  min-width: 0;
  min-height: 0;
  padding: 0 min(13vw, 160px) 14px;
}

.lightbox-stage img,
.lightbox-stage .lightbox-video {
  display: block;
  max-width: min(100%, 956px);
  max-height: 100%;
  min-height: 0;
  border-radius: 10px;
}

.lightbox-stage img {
  object-fit: contain;
  cursor: zoom-in;
}

.lightbox-stage .lightbox-video {
  width: min(100%, 956px);
  background: #000;
}

.lightbox-stage.zoomed {
  display: block;
  overflow: auto;
  padding: 0 72px;
}

.lightbox-stage.zoomed img {
  max-width: none;
  max-height: none;
  margin-inline: auto;
  cursor: zoom-out;
}

.lightbox-nav {
  position: absolute;
  top: 46.3%;
  display: grid;
  place-items: center;
  width: 46px;
  height: 46px;
  padding: 0;
  transform: translateY(-50%);
}

.lightbox-nav.prev {
  left: clamp(14px, 6vw, 88px);
}

.lightbox-nav.next {
  right: clamp(14px, 6vw, 88px);
}

.lightbox-actions {
  z-index: 1;
  display: flex;
  align-items: center;
  justify-content: flex-start;
  gap: 10px;
  max-width: calc(100% - 32px);
  min-width: min(382px, calc(100% - 32px));
  min-height: 58px;
  margin: 0 auto;
  padding: 8px 12px;
  background: var(--menu);
  border: 1px solid var(--menu-line);
  border-radius: 11px;
}

.lightbox-actions:has(.lightbox-btn .lightbox-desktop-label) {
  min-width: min(646px, calc(100% - 32px));
}

.lightbox-count {
  display: inline-grid;
  place-items: center;
  flex: none;
  width: 52px;
  height: 28px;
  margin-right: 8px;
  border-radius: 7px;
  background: var(--main);
  color: var(--muted);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.lightbox-btn,
.lightbox-actions :deep(.dark-select-trigger) {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  flex: none;
  height: 40px;
  padding: 0 13px;
  border: 1px solid var(--line-strong);
  border-radius: 8px;
  background: var(--surface-elevated);
  color: var(--text);
  font-size: 13px;
  white-space: nowrap;
}

.lightbox-btn:not(:disabled):hover {
  background: var(--tile-hover);
  text-decoration: none;
}

.lightbox-reuse {
  min-width: 127px;
}

.lightbox-forward,
.lightbox-download {
  min-width: 115px;
}

.lightbox-zoom {
  min-width: 111px;
}

.lightbox-actions .lightbox-forward :deep(.dark-select-menu) {
  right: auto;
  left: -4px;
  min-width: min(244px, calc(100vw - 32px));
  padding: 6px;
}

.lightbox-forward.open-up :deep(.dark-select-menu) {
  bottom: calc(100% + 26px);
}

.lightbox-forward :deep(.dark-select-trigger) {
  min-width: 100%;
  padding-inline: 9px;
}

.lightbox-forward :deep(.dark-select-chevron) {
  display: none;
}

.lightbox-forward :deep(.dark-select-value) {
  flex: none;
  color: var(--text);
}

.lightbox-forward :deep(.dark-select-option-icon) {
  color: var(--muted);
}

.lightbox-forward :deep(.dark-select-group) {
  margin: 0 2px 8px;
  padding: 4px 3px 8px;
  border-bottom: 1px solid var(--line);
  font-size: 12px;
  line-height: 18px;
}

.lightbox-forward :deep(.dark-select-option) {
  min-height: 42px;
  padding-inline: 10px;
  font-weight: 400;
  line-height: 20px;
}

.lightbox-forward:not(:has(.dark-select-trigger:focus-visible)) :deep(.dark-select-option.highlighted:not(:hover)) {
  background: transparent;
}

.lightbox-mobile-link,
.lightbox-mobile-count,
.lightbox-mobile-label {
  display: none;
}

@media (max-width: 850px) {
  .lightbox-backdrop {
    grid-template-rows: 72px minmax(0, 1fr) calc(97px + env(safe-area-inset-bottom));
    gap: 0;
    padding: 0;
    background: var(--lightbox-mobile-backdrop);
  }

  .lightbox-bar {
    align-items: flex-start;
    padding: 13px 14px 10px 16px;
    background: var(--main);
    border-bottom: 1px solid var(--line);
  }

  .lightbox-header-actions {
    align-items: center;
  }

  .lightbox-mobile-link,
  .lightbox-close {
    display: inline-grid;
    width: 38px;
    height: 44px;
    margin: 0;
    background: transparent;
    border-color: transparent;
  }

  .lightbox-mobile-count,
  .lightbox-mobile-label {
    display: inline;
  }

  .lightbox-desktop-label,
  .lightbox-desktop-link,
  .lightbox-count {
    display: none;
  }

  .lightbox-stage {
    padding: 16px 21px 44px;
  }

  .lightbox-stage.zoomed {
    padding: 0;
  }

  .lightbox-nav {
    top: auto;
    bottom: calc(190px + env(safe-area-inset-bottom));
    width: 44px;
    height: 44px;
    transform: none;
  }

  .lightbox-actions,
  .lightbox-actions:has(.lightbox-btn .lightbox-desktop-label) {
    position: relative;
    align-items: flex-start;
    gap: clamp(6px, 3.34vw, 13px);
    width: 100%;
    min-width: 0;
    max-width: none;
    margin: 0;
    padding: 10px 17px calc(20px + env(safe-area-inset-bottom)) 14px;
    background: var(--sidebar);
    border: 0;
    border-top: 1px solid var(--line);
    border-radius: 0;
  }

  .lightbox-btn,
  .lightbox-actions :deep(.dark-select) {
    flex: 1;
    min-width: 0;
  }

  .lightbox-btn,
  .lightbox-actions :deep(.dark-select-trigger) {
    width: 100%;
    height: 43px;
    padding: 0 6px;
    background: var(--surface);
    font-size: 12px;
  }

  .lightbox-zoom {
    order: -1;
  }

  .lightbox-actions .lightbox-forward :deep(.dark-select-menu) {
    right: -2px;
    left: auto;
    min-width: min(204px, calc(100vw - 28px));
    padding: 5px 5px 11px;
  }

  .lightbox-forward.open-up :deep(.dark-select-menu) {
    bottom: calc(100% + 46px);
  }

  .lightbox-forward :deep(.dark-select-group) {
    margin: 0 4px 5px;
    padding: 3px 3px 6px;
    line-height: 19px;
  }

  .lightbox-forward :deep(.dark-select-option) {
    min-height: 44px;
  }
}
</style>
