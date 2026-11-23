<script setup>
import { ref, watch } from 'vue'

const props = defineProps({ task: Object, connected: Boolean, token: String, api: Function })
const emit = defineEmits(['recording', 'refresh'])
const panel = ref({}), busy = ref(false), error = ref(''), notice = ref('')
let epoch = 0
async function doAction(action, target = '') {
  if (busy.value || !props.connected) return
  const marker = ++epoch
  busy.value = true; error.value = ''; notice.value = ''
  try {
    const next = await props.api(`/tasks/${props.task.id}/teaching`, 'POST', { version: props.task.version, token: props.token, action, target })
    if (marker !== epoch) return
    panel.value = next; emit('recording', !!next.recording)
    if (action === 'save') { notice.value = '已保存；结束示教或交还后，可回任务详情试跑。'; emit('refresh') }
  } catch (err) {
    if (marker !== epoch) return
    error.value = err.message
    if (action !== 'status') {
      try {
        const next = await props.api(`/tasks/${props.task.id}/teaching`, 'POST', { version: props.task.version, token: props.token, action: 'status' })
        if (marker === epoch) { panel.value = next; emit('recording', !!next.recording) }
      } catch { /* Reconnect will refresh the recording state. */ }
    }
  } finally { if (marker === epoch) busy.value = false }
}
watch(() => props.connected, connected => {
  if (connected) doAction('status')
  else { epoch++; busy.value = false; panel.value = {}; emit('recording', false) }
}, { immediate: true })
</script>

<template>
  <details class="panel diagnostics">
    <summary>示教公开浏览</summary>
    <p class="muted note">开始会返回此站的起始页。只保存以下按钮确认过的链接和滚动方向，不记坐标、输入、画面或登录资料。</p>
    <p v-if="notice" role="status">{{ notice }}</p><p v-if="error" role="alert" class="error">{{ error }}</p>
    <button v-if="!panel.recording && !task.lesson && !notice" :disabled="!connected || busy" @click="doAction('start')">开始示教</button>
    <template v-if="panel.recording">
      <p class="digest"><code>{{ panel.url }}</code> · {{ panel.steps?.length ?? 0 }}/6 步</p>
      <footer>
        <button :disabled="!connected || busy || panel.steps?.length >= 6" @click="doAction('up')">向上滚动</button>
        <button :disabled="!connected || busy || panel.steps?.length >= 6" @click="doAction('down')">向下滚动</button>
      </footer>
      <ul><li v-for="link in panel.links" :key="link.url"><button class="digest" :title="link.url" :disabled="!connected || busy || panel.steps?.length >= 6" @click="doAction('open', link.url)">{{ link.label }}</button></li></ul>
      <footer><button class="accent" :disabled="!connected || busy || !panel.steps?.length" @click="doAction('save')">保存已核对步骤</button><button :disabled="!connected || busy" @click="doAction('discard')">丢弃</button></footer>
    </template>
  </details>
</template>
