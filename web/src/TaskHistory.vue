<script setup>
import { ref, watch } from 'vue'
import Icon from './Icon.vue'

const props = defineProps({ bot: Object, active: Boolean, api: Function, taskState: Function })
const emit = defineEmits(['task'])
const tasks = ref([]), next = ref(''), ready = ref(false), busy = ref(false), error = ref('')

async function load(before = '') {
  if (busy.value) return
  busy.value = true; error.value = ''
  try {
    const page = await props.api(`/bots/${props.bot.id}/tasks${before ? `?before=${encodeURIComponent(before)}` : ''}`)
    tasks.value = before ? [...tasks.value, ...page.tasks.filter(task => !tasks.value.some(t => t.id === task.id))] : page.tasks
    next.value = page.next_before || ''; ready.value = true
  } catch (err) { error.value = err.message }
  finally { busy.value = false }
}
watch(() => props.active, active => { if (active && !ready.value) load() }, { immediate: true })
</script>

<template>
  <section class="task-history-panel" aria-labelledby="task-history-title">
    <header class="section-header"><h3 id="task-history-title">任务历史</h3><button class="text-button" type="button" :disabled="busy" @click="load()">刷新</button></header>
    <p v-if="busy && !ready" role="status" class="muted small">正在加载任务…</p>
    <div v-if="ready && !tasks.length" class="panel workspace-placeholder"><Icon name="clock" :size="24" /><strong>还没有任务</strong><p class="muted small">从对话给 Bot 发一条消息，任务就会显示在这里。</p></div>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <ul v-if="tasks.length" class="task-history">
      <li v-for="task in tasks" :key="task.id"><button type="button" @click="emit('task', task)"><strong>{{ task.goal }}</strong><small><span class="badge" :data-state="task.state">{{ taskState(task) }}</span><time :datetime="task.created_at">{{ new Date(task.created_at).toLocaleDateString('zh-CN') }}</time></small></button></li>
    </ul>
    <button v-if="next" type="button" :disabled="busy" @click="load(next)">{{ busy ? '正在加载…' : '加载更早任务' }}</button>
  </section>
</template>
