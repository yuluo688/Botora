<script setup lang="ts">
import { onMounted, ref } from 'vue'
import {
  createBotRoutine,
  deleteBotRoutine,
  listBotRoutines,
  toggleBotRoutine,
} from '@/api'
import Icon from '@/components/common/Icon.vue'
import { formatErrorMessage } from '@/utils/format'
import { isHttpsUrl } from '@/utils/url'
import type { Bot, CreateRoutinePayload, Routine, SessionInfo } from '@/types'

const props = defineProps<{
  bot: Bot
  session: SessionInfo
}>()

const emit = defineEmits<{
  task: [target: { id: string; bot_id?: string }]
}>()

const items = ref<Routine[]>([])
const ready = ref(false)
const adding = ref(false)
const busy = ref(false)
const error = ref('')
const form = ref<CreateRoutinePayload>({
  name: '',
  goal: '',
  at: '09:00',
  zone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'Asia/Shanghai',
})

const needsAddress = (item: Routine): boolean =>
  Boolean(item.site && !isHttpsUrl(item.site) && !item.lesson_task)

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

async function load(): Promise<void> {
  items.value = await listBotRoutines(props.bot.id)
  ready.value = true
}

async function create(): Promise<void> {
  await createBotRoutine(props.bot.id, form.value)
  form.value.name = ''
  form.value.goal = ''
  adding.value = false
  await load()
}

async function toggle(item: Routine): Promise<void> {
  await toggleBotRoutine(props.bot.id, item.id, !item.enabled)
  await load()
}

async function remove(item: Routine): Promise<void> {
  if (!window.confirm(`删除例程「${item.name}」？已派发的任务不会取消。`)) return
  await deleteBotRoutine(props.bot.id, item.id)
  await load()
}

onMounted(() => {
  void run(load)
})
</script>

<template>
  <section class="routine-panel" aria-labelledby="routine-title">
    <div class="section-header">
      <h2 id="routine-title">定时例程</h2>
      <button
        v-if="session.chat"
        type="button"
        :aria-expanded="adding"
        :disabled="busy"
        @click="adding = !adding"
      >
        {{ adding ? '收起表单' : '新建例程' }}
      </button>
    </div>
    <p v-if="!ready && busy" role="status" class="muted small">正在加载例程…</p>
    <p v-if="ready && !items.length && !adding" class="muted small">
      {{ session.chat ? '设置每天自动执行的任务。' : '配置对话模型后可新建例程。' }}
    </p>
    <details v-for="item in items" :key="item.id" class="routine-item">
      <summary>
        <Icon name="clock" :size="17" />
        <span>
          <strong>{{ item.name }}</strong>
          <small>{{
            needsAddress(item)
              ? '旧站点例程 · 不再运行'
              : item.enabled
                ? `每天 ${item.at} · ${item.zone}`
                : '已暂停'
          }}</small>
        </span>
      </summary>
      <p v-if="needsAddress(item)" class="muted small">
        记录仍保留。请新建例程，在目标中写明公开 HTTPS 网址。
      </p>
      <p class="small preserve">{{ item.goal }}</p>
      <footer>
        <button type="button" :disabled="busy" @click="run(() => toggle(item))">
          {{ item.enabled ? '暂停' : '启用' }}
        </button>
        <button type="button" :disabled="busy" @click="run(() => remove(item))">删除</button>
        <button
          v-if="item.last_task"
          type="button"
          @click="emit('task', { id: item.last_task, bot_id: bot.id })"
        >
          查看上次结果
        </button>
      </footer>
    </details>
    <form v-if="adding" class="routine-form" @submit.prevent="run(create)">
      <label for="routine-name">名称</label>
      <input id="routine-name" v-model.trim="form.name" maxlength="40" required>
      <label for="routine-goal">要交办的事</label>
      <textarea id="routine-goal" v-model.trim="form.goal" maxlength="1000" rows="2" required />
      <label for="routine-at">每日时间</label>
      <input id="routine-at" v-model="form.at" type="time" required>
      <label for="routine-zone">时区</label>
      <input id="routine-zone" v-model.trim="form.zone" maxlength="80" required>
      <p class="muted small">错过的执行不会补跑。例程不会发帖。</p>
      <button class="accent" :disabled="busy">保存例程</button>
    </form>
    <p v-if="error" class="error" role="alert">
      {{ error }}
      <button v-if="!ready" type="button" @click="run(load)">重试</button>
    </p>
  </section>
</template>
