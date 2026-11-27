<script setup lang="ts">
import { ref } from 'vue'
import { testLessonTask } from '@/api'
import Icon from '@/components/common/Icon.vue'
import { formatErrorMessage } from '@/utils/format'
import type { Task, TaskDetail } from '@/types'

const props = defineProps<{
  task: TaskDetail
  enabled?: boolean
}>()

const emit = defineEmits<{
  task: [task: Task]
}>()

const actionLabels: Record<string, string> = {
  open: '打开公开链接',
  up: '向上滚动',
  down: '向下滚动',
}
const busy = ref(false)
const error = ref('')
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
</script>

<template>
  <section class="panel diagnostics lesson-replay">
    <h2>已保存的公开浏览示教</h2>
    <p class="muted note">
      复跑使用独立的公开浏览会话，不调用模型；链接不可见或页面与记录不符即停止。
    </p>
    <ol>
      <li v-for="(step, index) in task.lesson" :key="index" class="digest">
        <Icon :name="step.action === 'open' ? 'globe' : 'down'" :size="14" />
        <span><strong>{{ actionLabels[step.action] || step.action }}</strong><code>{{ step.to }}</code></span>
      </li>
    </ol>
    <template v-if="enabled">
      <button type="button" :disabled="busy" @click="run(test)"><Icon name="play" :size="14" /> 派发一次试跑</button>
      <p v-if="task.state === 'manual'" class="muted note">
        先交还当前任务，试跑才会轮到此 Bot。
      </p>
    </template>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
  </section>
</template>
