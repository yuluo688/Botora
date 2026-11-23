<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { getBotMemory, listBotLessons, saveBotMemory } from '@/api'
import { formatErrorMessage } from '@/utils/format'
import type { Bot, SavedLesson } from '@/types'

const props = defineProps<{
  bot: Bot
}>()

const emit = defineEmits<{
  task: [target: { id: string }]
}>()

const memory = ref('')
const ready = ref(false)
const busy = ref(false)
const error = ref('')
const notice = ref('')
const lessons = ref<SavedLesson[]>([])

async function run(fn: () => Promise<void>): Promise<void> {
  if (busy.value) return
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    await fn()
  } catch (err) {
    error.value = formatErrorMessage(err)
  } finally {
    busy.value = false
  }
}

async function load(): Promise<void> {
  const [saved, examples] = await Promise.all([
    getBotMemory(props.bot.id),
    listBotLessons(props.bot.id),
  ])
  memory.value = saved.text
  lessons.value = examples
  ready.value = true
}

async function save(): Promise<void> {
  const saved = await saveBotMemory(props.bot.id, memory.value)
  memory.value = saved.text
  notice.value = '已保存记忆'
}

function handleToggle(event: Event): void {
  const details = event.currentTarget as HTMLDetailsElement | null
  if (details?.open && !ready.value) {
    void run(load)
  }
}

onMounted(() => {
  void run(load)
})
</script>

<template>
  <details open class="panel diagnostics bot-preferences" @toggle="handleToggle">
    <summary>长期偏好与示教</summary>
    <details v-if="lessons.length">
      <summary>已保存的示教</summary>
      <ul>
        <li v-for="item in lessons" :key="item.task_id">
          <button type="button" @click="emit('task', { id: item.task_id })">
            {{ item.site }} · {{ new Date(item.created_at).toLocaleString('zh-CN') }}
          </button>
        </li>
      </ul>
    </details>
    <button v-if="!ready && !busy" type="button" @click="run(load)">加载偏好</button>
    <template v-if="ready">
      <form @submit.prevent="run(save)">
        <label for="bot-memory">长期偏好</label>
        <textarea id="bot-memory" v-model="memory" maxlength="1200" rows="3" :disabled="busy" />
        <p class="muted note">仅对当前 Bot 生效，会随任务发送给模型。请勿填写密钥。</p>
        <button :disabled="busy">保存记忆</button>
      </form>
    </template>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
  </details>
</template>
