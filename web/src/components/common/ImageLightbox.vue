<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import type { ChatGroup, ChatImageInfo } from '@/types'
import DarkSelect from './DarkSelect.vue'
import Icon from './Icon.vue'

export interface LightboxImageItem {
  src: string
  name?: string
  caption?: string
  downloadUrl?: string
  sourceUrl?: string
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

const current = computed(() => props.images[index.value])

const forwardGroupOptions = computed(() => [
  { value: '', label: '转发到群聊…' },
  ...props.groups.map((g) => ({ value: g.id, label: `发到「${g.name}」` })),
])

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
      aria-label="图片预览"
      @click.self="emit('close')"
    >
      <header class="lightbox-bar">
        <div class="lightbox-meta">
          <strong>{{ current?.name || '图片预览' }}</strong>
          <small v-if="current?.caption">{{ current.caption }}</small>
          <small v-if="images.length > 1">{{ index + 1 }} / {{ images.length }}</small>
        </div>
        <div class="lightbox-actions">
          <button
            v-if="canReuse && current?.chatImage"
            type="button"
            class="lightbox-btn"
            @click="emit('reuse', current.chatImage); emit('close')"
          >
            <Icon name="image" :size="13" /> 引用到输入栏
          </button>
          <button
            v-if="current?.chatImage && groups.length === 1"
            type="button"
            class="lightbox-btn"
            @click="emit('forward-group', current.chatImage, groups[0]!.id); emit('close')"
          >
            <Icon name="users" :size="13" /> 发到 {{ groups[0]!.name }}
          </button>
          <DarkSelect
            v-else-if="current?.chatImage && groups.length > 1"
            model-value=""
            :options="forwardGroupOptions"
            variant="compact"
            align="right"
            aria-label="转发图片到群聊"
            @change="handleGroupSelect"
          />
          <button
            type="button"
            class="lightbox-btn"
            @click="zoomed = !zoomed"
          >
            {{ zoomed ? '适应窗口' : '放大查看' }}
          </button>
          <a
            v-if="current?.sourceUrl"
            :href="current.sourceUrl"
            target="_blank"
            rel="noreferrer"
            class="lightbox-btn"
          >
            原网页 <Icon name="external" :size="12" />
          </a>
          <a
            v-if="current?.downloadUrl || current?.src"
            :href="current?.downloadUrl || current?.src"
            :download="current?.name || 'image'"
            class="lightbox-btn"
          >
            <Icon name="download" :size="13" /> 下载
          </a>
          <button
            type="button"
            class="icon-button lightbox-close"
            aria-label="关闭预览"
            @click="emit('close')"
          >
            <Icon name="close" :size="16" />
          </button>
        </div>
      </header>

      <div class="lightbox-stage" :class="{ zoomed }" @click.self="emit('close')">
        <button
          v-if="images.length > 1"
          type="button"
          class="lightbox-nav prev"
          aria-label="上一张"
          @click.stop="prev"
        >
          <Icon name="left" :size="18" />
        </button>
        <img
          v-if="current"
          :src="current.src"
          :alt="current.name || '图片'"
          @click="zoomed = !zoomed"
        >
        <button
          v-if="images.length > 1"
          type="button"
          class="lightbox-nav next"
          aria-label="下一张"
          @click.stop="next"
        >
          <Icon name="chevron" :size="18" />
        </button>
      </div>
    </div>
  </Teleport>
</template>
