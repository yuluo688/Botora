<script setup lang="ts">
import Icon from '@/components/common/Icon.vue'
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

onMounted(() => {
  void run(load)
})
</script>

<template>
  <section class="panel bot-preferences">
    <button v-if="!ready && !busy" type="button" @click="run(load)">加载偏好</button>
    <form v-if="ready" @submit.prevent="run(save)">
      <label for="bot-memory">长期偏好</label>
      <div class="preference-input">
        <textarea id="bot-memory" v-model="memory" maxlength="1200" rows="5" :disabled="busy" />
        <span aria-hidden="true">{{ memory.length }} / 1200</span>
      </div>
      <p class="muted small">偏好会随任务发送给模型，请勿填写密钥。</p>
      <footer>
        <span v-if="notice" role="status">{{ notice }}</span>
        <button type="submit" class="accent" :disabled="busy">保存记忆</button>
      </footer>
    </form>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <section v-if="lessons.length" class="preference-lessons">
      <h3>已保存的示教</h3>
      <div class="preference-lesson-list">
        <button v-for="item in lessons" :key="item.task_id" type="button" @click="emit('task', { id: item.task_id })">
          <Icon name="globe" :size="17" />
          <span><strong>{{ item.site }}</strong><small>{{ new Date(item.created_at).toLocaleString('zh-CN') }}</small></span>
          <Icon name="chevron" :size="14" />
        </button>
      </div>
    </section>
  </section>
</template>
