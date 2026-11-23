<script setup lang="ts">
import { ref } from 'vue'
import { createBotRoutine, testLessonTask } from '@/api'
import { formatErrorMessage } from '@/utils/format'
import type { Task, TaskDetail } from '@/types'

const props = defineProps<{
  task: TaskDetail
  enabled?: boolean
}>()

const emit = defineEmits<{
  task: [task: Task]
}>()

const routine = ref({ name: '', at: '09:00', zone: 'Asia/Shanghai' })
const actionLabels: Record<string, string> = {
  open: '打开公开链接',
  up: '向上滚动',
  down: '向下滚动',
}
const busy = ref(false)
const error = ref('')
const saved = ref('')
let testKey: string | null = null

async function run(fn: () => Promise<void>): Promise<void> {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await fn()
  } catch (err) {
    error.value = formatErrorMessage(err)
  } finally {
    busy.value = false
  }
}

async function test(): Promise<void> {
  testKey ??= crypto.randomUUID()
  const job = await testLessonTask(props.task.id, testKey)
  testKey = null
  emit('task', job)
}

async function schedule(): Promise<void> {
  const item = await createBotRoutine(props.task.bot_id, {
    ...routine.value,
    goal: routine.value.name,
    lesson_task: props.task.id,
  })
  saved.value = item.name
}
</script>

<template>
  <section class="panel diagnostics">
    <h2>已保存的公开浏览示教</h2>
    <p class="muted note">
      复跑使用独立的公开浏览会话，不调用模型；链接不可见或页面与记录不符即停止。
    </p>
    <ol>
      <li v-for="(step, index) in task.lesson" :key="index" class="digest">
        {{ actionLabels[step.action] || step.action }} · <code>{{ step.to }}</code>
      </li>
    </ol>
    <template v-if="enabled">
      <button type="button" :disabled="busy" @click="run(test)">派发一次试跑</button>
      <p v-if="task.state === 'manual'" class="muted note">
        先交还当前任务，试跑才会轮到此 Bot。
      </p>
      <details>
        <summary>安排每日复跑</summary>
        <form @submit.prevent="run(schedule)">
          <label for="lesson-name">例程名称</label>
          <input id="lesson-name" v-model="routine.name" maxlength="40" required>
          <label for="lesson-at">每日时间</label>
          <input id="lesson-at" v-model="routine.at" type="time" required>
          <label for="lesson-zone">时区</label>
          <input id="lesson-zone" v-model="routine.zone" maxlength="80" required>
          <button :disabled="busy || !!saved">保存例程</button>
          <p v-if="saved" role="status">已保存「{{ saved }}」</p>
        </form>
      </details>
    </template>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
  </section>
</template>
