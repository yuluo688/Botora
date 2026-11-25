<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { createBotRoutine, handoffTask, listTaskPublications } from '@/api'
import DarkSelect from '@/components/common/DarkSelect.vue'
import { formatErrorMessage } from '@/utils/format'
import type { Bot, Publication, SessionInfo, TaskDetail } from '@/types'

const props = defineProps<{
  task: TaskDetail
  bots: Bot[]
  session: SessionInfo
}>()

const emit = defineEmits<{
  task: [target: { id: string }]
}>()

const bot = ref('')
const goal = ref('')
const items = ref<Publication[]>([])
const error = ref('')
const busy = ref(false)
const routine = ref({ name: '', at: '09:00', zone: 'Asia/Shanghai' })
const routineNotice = ref('')

const handoffOptions = computed(() => [
  { value: '', label: '请选择' },
  ...props.bots
    .filter((b) => b.id !== props.task.bot_id)
    .map((target) => ({ value: target.id, label: target.name })),
])

const statusLabels: Record<string, string> = {
  draft: '待批准',
  approved: '已批准',
  sending: '正在发布',
  published: '已发布',
  unknown: '待核实',
  rejected: '未发布',
}

let timer: ReturnType<typeof setInterval> | undefined
let epoch = 0

async function refresh(): Promise<void> {
  const marker = ++epoch
  const list = await listTaskPublications(props.task.id)
  if (epoch !== marker) return
  items.value = list
}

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

async function send(): Promise<void> {
  const child = await handoffTask(props.task.id, {
    bot_id: bot.value,
    goal: goal.value.trim(),
  })
  emit('task', child)
}

async function saveRoutine(): Promise<void> {
  const result = await createBotRoutine(props.task.bot_id, {
    ...routine.value,
    goal: routine.value.name,
    source_task: props.task.id,
  })
  routineNotice.value = `已保存「${result.name}」，可在对应 Bot 的例程列表中暂停。`
}

onMounted(() => {
  void run(refresh)
  timer = setInterval(() => {
    if (!busy.value && !document.hidden) {
      refresh().catch(() => {})
    }
  }, 2500)
})

onBeforeUnmount(() => {
  clearInterval(timer)
  epoch += 1
})
</script>

<template>
  <section class="panel diagnostics">
    <h2>任务交付</h2>
    <button
      v-if="task.handoff_parent"
      type="button"
      @click="emit('task', { id: task.handoff_parent })"
    >
      查看源任务
    </button>
    <button
      v-if="task.handoff_child"
      type="button"
      @click="emit('task', { id: task.handoff_child })"
    >
      查看交接任务
    </button>
    <details
      v-if="
        (task.kind === 'chat' || task.automate) &&
        task.browse_artifact_url &&
        session.chat &&
        session.chat_open
      "
    >
      <summary>把本次公开浏览保存为每日例程</summary>
      <p class="muted note">
        保留目标和最后页面检查点
        <code class="digest">{{ task.browse_artifact_url }}</code>，不记录坐标、输入、画面或账号。
      </p>
      <form @submit.prevent="run(saveRoutine)">
        <label for="save-routine-name">例程名称</label>
        <input
          id="save-routine-name"
          v-model="routine.name"
          maxlength="40"
          :disabled="busy"
          required
        >
        <label for="save-routine-at">每日时间</label>
        <input id="save-routine-at" v-model="routine.at" type="time" :disabled="busy" required>
        <label for="save-routine-zone">时区</label>
        <input
          id="save-routine-zone"
          v-model="routine.zone"
          maxlength="80"
          :disabled="busy"
          required
        >
        <button :disabled="busy || !!routineNotice">保存例程</button>
        <p v-if="routineNotice" role="status">{{ routineNotice }}</p>
      </form>
    </details>
    <details v-if="session.chat && bots.length > 1 && !task.handoff_parent && !task.handoff_child">
      <summary>交接给另一 Bot</summary>
      <p class="muted note">
        接手 Bot 收到目标和本任务回答的节选，不会继承工具权限或账号。
      </p>
      <form @submit.prevent="run(send)">
        <label for="handoff-bot">目标 Bot</label>
        <DarkSelect
          id="handoff-bot"
          v-model="bot"
          :options="handoffOptions"
          aria-label="目标 Bot"
          required
          :disabled="busy"
        />
        <label for="handoff-goal">交接目标</label>
        <textarea id="handoff-goal" v-model="goal" maxlength="1000" rows="2" required :disabled="busy" />
        <button :disabled="busy">提交交接</button>
      </form>
    </details>
    <details v-if="items.length">
      <summary>历史发布记录</summary>
      <article v-for="item in items" :key="item.id" class="workflow-item">
        <strong>
          {{ statusLabels[item.state] || item.state }} · 账号 {{ item.account_id }} · v{{ item.version }}
        </strong>
        <p class="preserve">{{ item.text }}</p>
        <p class="muted">{{ item.message }}</p>
        <a
          v-if="item.post_id"
          :href="`https://x.com/i/web/status/${item.post_id}`"
          rel="noreferrer"
          target="_blank"
        >
          查看帖子 {{ item.post_id }}
        </a>
      </article>
    </details>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
  </section>
</template>
