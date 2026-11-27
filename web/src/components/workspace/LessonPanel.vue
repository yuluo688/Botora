<script setup lang="ts">
import { ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { teachAction } from '@/api'
import { formatErrorMessage } from '@/utils/format'
import type { LessonPanelState, TaskDetail } from '@/types'

type TeachingAction = 'status' | 'start' | 'up' | 'down' | 'open' | 'save' | 'discard'

const props = withDefaults(
  defineProps<{
    task: TaskDetail
    connected: boolean
    token?: string | null
  }>(),
  {
    token: null,
  },
)

const emit = defineEmits<{
  recording: [value: boolean]
  refresh: []
}>()

const panel = ref<LessonPanelState>({})
const busy = ref(false)
const error = ref('')
const notice = ref('')
let epoch = 0

async function doAction(action: TeachingAction, target = ''): Promise<void> {
  if (busy.value || !props.connected || !props.token) return
  const marker = ++epoch
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    const next = await teachAction(props.task.id, {
      version: props.task.version,
      token: props.token,
      action,
      target,
    })
    if (marker !== epoch) return
    panel.value = next
    emit('recording', Boolean(next.recording))
    if (action === 'save') {
      notice.value = '已保存；结束示教或交还后，可回任务详情试跑。'
      emit('refresh')
    }
  } catch (err) {
    if (marker !== epoch) return
    error.value = formatErrorMessage(err)
    if (action !== 'status') {
      try {
        const next = await teachAction(props.task.id, {
          version: props.task.version,
          token: props.token,
          action: 'status',
          target: '',
        })
        if (marker === epoch) {
          panel.value = next
          emit('recording', Boolean(next.recording))
        }
      } catch {
        // Reconnect will refresh the recording state.
      }
    }
  } finally {
    if (marker === epoch) busy.value = false
  }
}

watch(
  () => props.connected,
  (connected) => {
    if (connected) {
      void doAction('status')
    } else {
      epoch += 1
      busy.value = false
      panel.value = {}
      emit('recording', false)
    }
  },
  { immediate: true },
)
</script>

<template>
  <details class="panel diagnostics viewer-lesson">
    <summary>
      <Icon :name="notice ? 'check' : panel.recording ? 'clock' : 'play'" :size="15" />
      示教公开浏览
      <span v-if="panel.recording" class="badge">{{ panel.steps?.length ?? 0 }} / 6 步</span>
      <Icon class="lesson-chevron" name="down" :size="13" />
    </summary>
    <p v-if="!panel.recording && !notice" class="muted note">
      开始会返回此站的起始页。只保存以下按钮确认过的链接和滚动方向，不记坐标、输入、画面或登录资料。
    </p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <button
      v-if="!panel.recording && !task.lesson && !notice"
      type="button"
      class="accent lesson-start"
      :disabled="!connected || busy"
      @click="doAction('start')"
    >
      <Icon name="play" :size="14" /> 开始示教
    </button>
    <template v-if="panel.recording">
      <p class="digest lesson-address">
        <Icon name="globe" :size="14" /> <code>{{ panel.url }}</code>
      </p>
      <div class="lesson-scroll">
        <button
          type="button"
          :disabled="!connected || busy || (panel.steps?.length ?? 0) >= 6"
          @click="doAction('up')"
        >
          向上滚动
        </button>
        <button
          type="button"
          :disabled="!connected || busy || (panel.steps?.length ?? 0) >= 6"
          @click="doAction('down')"
        >
          向下滚动
        </button>
      </div>
      <ul class="lesson-links">
        <li v-for="link in panel.links" :key="link.url">
          <button
            type="button"
            class="digest"
            :title="link.url"
            :disabled="!connected || busy || (panel.steps?.length ?? 0) >= 6"
            @click="doAction('open', link.url)"
          >
            <Icon name="globe" :size="14" />
            <span>{{ link.label }}</span>
            <Icon name="chevron" :size="13" />
          </button>
        </li>
      </ul>
      <footer class="lesson-actions">
        <button class="text-button" type="button" :disabled="!connected || busy" @click="doAction('discard')">
          丢弃
        </button>
        <button
          type="button"
          class="accent"
          :disabled="!connected || busy || !panel.steps?.length"
          @click="doAction('save')"
        >
          保存已核对步骤
        </button>
      </footer>
    </template>
  </details>
</template>
