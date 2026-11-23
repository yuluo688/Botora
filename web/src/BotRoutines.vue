<script setup>
import { onMounted, ref } from 'vue'
import Icon from './Icon.vue'

const props = defineProps({ bot: Object, session: Object, api: Function })
const emit = defineEmits(['task'])
const items = ref([]), ready = ref(false), adding = ref(false), busy = ref(false), error = ref('')
const form = ref({ name: '', goal: '', at: '09:00', zone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'Asia/Shanghai' })
const needsAddress = (item) => item.site && !item.site.startsWith('https://') && !item.lesson_task

async function run(fn) {
  if (busy.value) return
  busy.value = true; error.value = ''
  try { await fn() } catch (err) { error.value = err.message }
  finally { busy.value = false }
}
async function load() { items.value = await props.api(`/bots/${props.bot.id}/routines`); ready.value = true }
onMounted(() => run(load))
async function create() {
  await props.api(`/bots/${props.bot.id}/routines`, 'POST', form.value)
  form.value.name = ''; form.value.goal = ''; adding.value = false; await load()
}
async function toggle(item) {
  await props.api(`/bots/${props.bot.id}/routines/${item.id}`, 'PATCH', { enabled: !item.enabled }); await load()
}
async function remove(item) {
  if (!confirm(`删除例程「${item.name}」？已派发的任务不会取消。`)) return
  await props.api(`/bots/${props.bot.id}/routines/${item.id}`, 'DELETE'); await load()
}
</script>

<template>
  <section class="routine-panel" aria-labelledby="routine-title">
    <div class="section-header"><h2 id="routine-title">定时例程</h2><button v-if="session.chat" type="button" :aria-expanded="adding" :disabled="busy" @click="adding = !adding">{{ adding ? '收起表单' : '新建例程' }}</button></div>
    <p v-if="!ready && busy" role="status" class="muted small">正在加载例程…</p>
    <p v-if="ready && !items.length && !adding" class="muted small">{{ session.chat ? '设置每天自动执行的任务。' : '配置对话模型后可新建例程。' }}</p>
    <details v-for="item in items" :key="item.id" class="routine-item">
      <summary><Icon name="clock" :size="17" /><span><strong>{{ item.name }}</strong><small>{{ needsAddress(item) ? '旧站点例程 · 不再运行' : item.enabled ? `每天 ${item.at} · ${item.zone}` : '已暂停' }}</small></span></summary>
      <p v-if="needsAddress(item)" class="muted small">记录仍保留。请新建例程，在目标中写明公开 HTTPS 网址。</p>
      <p class="small preserve">{{ item.goal }}</p><footer><button :disabled="busy" @click="run(() => toggle(item))">{{ item.enabled ? '暂停' : '启用' }}</button><button :disabled="busy" @click="run(() => remove(item))">删除</button><button v-if="item.last_task" @click="emit('task', { id: item.last_task, bot_id: bot.id })">查看上次结果</button></footer>
    </details>
    <form v-if="adding" class="routine-form" @submit.prevent="run(create)">
      <label for="routine-name">名称</label><input id="routine-name" v-model.trim="form.name" maxlength="40" required>
      <label for="routine-goal">要交办的事</label><textarea id="routine-goal" v-model.trim="form.goal" maxlength="1000" rows="2" required />
      <label for="routine-at">每日时间</label><input id="routine-at" v-model="form.at" type="time" required>
      <label for="routine-zone">时区</label><input id="routine-zone" v-model.trim="form.zone" maxlength="80" required>
      <p class="muted small">错过的执行不会补跑。例程不会发帖。</p>
      <button class="accent" :disabled="busy">保存例程</button>
    </form>
    <p v-if="error" class="error" role="alert">{{ error }} <button v-if="!ready" @click="run(load)">重试</button></p>
  </section>
</template>
