<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { handoffTask, listTaskPublications } from '@/api'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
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
const canHandoff = computed(() =>
  props.session.chat && props.bots.length > 1 && !props.task.handoff_parent && !props.task.handoff_child,
)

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
  <section
    v-if="task.handoff_parent || task.handoff_child || canHandoff || items.length || error"
    class="panel diagnostics task-tools"
  >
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
    <details v-if="canHandoff">
      <summary><Icon name="bot" :size="15" /> 交接给 Bot</summary>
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
        <button class="accent" :disabled="busy">提交交接</button>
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
