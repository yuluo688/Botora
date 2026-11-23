<script setup>
import { onBeforeUnmount, onMounted, ref } from 'vue'

const props = defineProps({ task: Object, bots: Array, session: Object, api: Function })
const emit = defineEmits(['task', 'refresh'])
const bot = ref(''), goal = ref(''), items = ref([])
const error = ref(''), busy = ref(false)
const routine = ref({ name: '', at: '09:00', zone: 'Asia/Shanghai' }), routineNotice = ref('')
const status = { draft: '待批准', approved: '已批准', sending: '正在发布', published: '已发布', unknown: '待核实', rejected: '未发布' }
let timer, epoch = 0

async function refresh() {
  const marker = ++epoch
  const list = await props.api(`/tasks/${props.task.id}/publications`)
  if (epoch !== marker) return
  items.value = list
}
async function run(fn) {
  if (busy.value) return
  busy.value = true; error.value = ''
  try { await fn() } catch (err) { error.value = err.message }
  finally { busy.value = false }
}
onMounted(() => { run(refresh); timer = setInterval(() => { if (!busy.value) refresh().catch(() => {}) }, 2500) })
onBeforeUnmount(() => { clearInterval(timer); epoch++ })

async function send() {
  const child = await props.api(`/tasks/${props.task.id}/handoff`, 'POST', { bot_id: bot.value, goal: goal.value.trim() })
  emit('task', child)
}
async function saveRoutine() {
  const result = await props.api(`/bots/${props.task.bot_id}/routines`, 'POST', { ...routine.value, source_task: props.task.id })
  routineNotice.value = `已保存「${result.name}」，可在对应 Bot 的例程列表中暂停。`
}
</script>

<template>
  <section class="panel diagnostics">
    <h2>任务交付</h2>
    <button v-if="task.handoff_parent" @click="emit('task', { id: task.handoff_parent })">查看源任务</button>
    <button v-if="task.handoff_child" @click="emit('task', { id: task.handoff_child })">查看交接任务</button>
    <details v-if="(task.kind === 'chat' || task.automate) && task.browse_artifact_url && session.chat && session.chat_open">
      <summary>把本次公开浏览保存为每日例程</summary>
      <p class="muted note">保留目标和最后页面检查点 <code class="digest">{{ task.browse_artifact_url }}</code>，不记录坐标、输入、画面或账号。</p>
      <form @submit.prevent="run(saveRoutine)">
        <label for="save-routine-name">例程名称</label><input id="save-routine-name" v-model="routine.name" maxlength="40" :disabled="busy" required>
        <label for="save-routine-at">每日时间</label><input id="save-routine-at" v-model="routine.at" type="time" :disabled="busy" required>
        <label for="save-routine-zone">时区</label><input id="save-routine-zone" v-model="routine.zone" maxlength="80" :disabled="busy" required>
        <button :disabled="busy || !!routineNotice">保存例程</button><p v-if="routineNotice" role="status">{{ routineNotice }}</p>
      </form>
    </details>
    <details v-if="session.chat && bots.length > 1 && !task.handoff_parent && !task.handoff_child">
      <summary>交接给另一 Bot</summary>
      <p class="muted note">接手 Bot 收到目标和本任务回答的节选，不会继承工具权限或账号。</p>
      <form @submit.prevent="run(send)">
        <label for="handoff-bot">目标 Bot</label><select id="handoff-bot" v-model="bot" required :disabled="busy"><option value="">请选择</option><option v-for="target in bots.filter(b => b.id !== task.bot_id)" :key="target.id" :value="target.id">{{ target.name }}</option></select>
        <label for="handoff-goal">交接目标</label><textarea id="handoff-goal" v-model="goal" maxlength="1000" rows="2" required :disabled="busy" />
        <button :disabled="busy">提交交接</button>
      </form>
    </details>
    <details v-if="items.length">
      <summary>历史发布记录</summary>
      <article v-for="item in items" :key="item.id" class="workflow-item">
        <strong>{{ status[item.state] }} · 账号 {{ item.account_id }} · v{{ item.version }}</strong><p class="preserve">{{ item.text }}</p><p class="muted">{{ item.message }}</p>
        <a v-if="item.post_id" :href="`https://x.com/i/web/status/${item.post_id}`" rel="noreferrer" target="_blank">查看帖子 {{ item.post_id }}</a>
      </article>
    </details>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
  </section>
</template>
