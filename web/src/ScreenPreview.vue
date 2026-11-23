<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import Icon from './Icon.vue'

const props = defineProps({ bot: Object, workspace: Object, enabled: Boolean, locked: Boolean, opening: Boolean, error: String, loginUrl: String })
const emit = defineEmits(['task', 'takeover', 'release', 'clear', 'login', 'restore'])
const image = ref('')
const visible = ref(!document.hidden)
const task = computed(() => props.workspace?.task)
const pages = computed(() => props.workspace?.pages ?? [])
const saved = computed(() => props.workspace?.saved_revision ? { saved_revision: props.workspace.saved_revision } : null)
const live = computed(() => props.workspace?.saved_revision === '000000000000000000000000000000000000000000000000')
const entry = computed(() => task.value || saved.value)
const savedStatus = { saved: '页面已保存', opening: '正在重新核对', manual: '复查中', closing: '正在结束复查' }
const status = computed(() => live.value ? (props.workspace?.can_release ? '人工控制' : '浏览器已打开') : task.value?.state === 'manual' ? '人工控制'
  : task.value?.state === 'pausing' ? '正在移交控制权'
  : task.value?.state === 'waiting_user' ? '等待回复'
  : task.value ? '运行中' : savedStatus[props.workspace?.saved_state] || '空闲')
const syncVisibility = () => { visible.value = !document.hidden }
let request, timer, generation = 0
const inspectable = (task) => task && !props.workspace?.login_read_url && ['running', 'waiting_user'].includes(task.state) && !['profile', 'desktop'].includes(task.kind)
function replaceImage(url = '') {
  if (image.value) URL.revokeObjectURL(image.value)
  image.value = url
}
function stop() { generation++; clearTimeout(timer); request?.abort(); replaceImage() }
watch([() => props.enabled && visible.value, () => task.value?.id, () => task.value?.state, () => props.workspace?.selected_page, () => props.workspace?.login_read_url], ([enabled, id, , page]) => {
  stop()
  if (!enabled || !id || !page || !inspectable(task.value)) return
  const marker = generation
  async function capture() {
    request = new AbortController()
    try {
      const res = await fetch(`/api/tasks/${id}/screen`, { signal: request.signal })
      if (res.status === 200 && res.headers.get('Content-Type') === 'image/jpeg') {
        const data = await res.blob()
        if (marker === generation) replaceImage(URL.createObjectURL(data))
      }
    } catch { /* Transient busy state; the control action is still available. */ }
    if (marker === generation) timer = setTimeout(capture, 2000)
  }
  capture()
}, { immediate: true })
onMounted(() => document.addEventListener('visibilitychange', syncVisibility))
onBeforeUnmount(() => { document.removeEventListener('visibilitychange', syncVisibility); stop() })
</script>

<template>
  <section class="bot-screen" :aria-label="`${bot.name}的工作区`">
    <header class="section-header"><h2>浏览器画面</h2><span v-if="workspace" class="badge" :data-state="task?.state || 'idle'">{{ status }}</span></header>
    <section v-if="workspace?.restore_candidates" class="panel">
      <strong>上次浏览器的恢复候选</strong>
      <p class="muted small">可重新打开 {{ workspace.restore_candidates.origins?.length || 0 }} 个站点根地址；{{ workspace.restore_candidates.omitted }} 个其他页面未保存。重新打开会访问网站，表单、历史和实时状态不会恢复。</p>
      <ul><li v-for="(url, i) in workspace.restore_candidates.origins" :key="i">{{ url }}</li></ul>
      <button v-if="workspace.restore_candidates.origins?.length" type="button" :disabled="locked || !!task" @click="emit('restore', workspace.restore_candidates)">重新打开这些标签</button>
    </section>
    <div v-if="workspace?.can_takeover || opening || workspace?.can_release || task" class="workspace-actions">
      <button v-if="workspace?.can_takeover || opening" class="accent" :disabled="locked" type="button" @click="emit('takeover', entry)">{{ opening ? '正在连接…' : locked ? '处理中…' : live ? '接管浏览器' : saved ? '接管已保存页面' : workspace.login_read_url ? '接管并登录' : task?.state === 'manual' ? '重新接管 Bot' : '接管 Bot' }}</button>
      <button v-if="workspace?.can_release && !workspace?.login_read_url" :disabled="locked" type="button" @click="emit('release', entry)">{{ live ? '交还 Bot' : saved ? '结束复查' : task?.kind === 'desktop' ? '交还并保存文本' : task?.kind === 'lesson' ? '结束示教' : task?.kind === 'profile' ? '结束并保存资料' : '交还 Bot' }}</button>
      <button v-if="task" class="text-button" :disabled="locked" type="button" @click="emit('task', task)">当前任务 →</button>
    </div>
    <div v-if="pages.length" class="screen-tile">
      <img v-if="image" :src="image" alt="当前浏览器画面（只读预览）">
      <p v-else class="muted small"><Icon name="screen" :size="20" /> {{ live ? '接管后可见当前页面' : saved ? '接管时重新打开并核对' : workspace?.login_read_url || ['profile', 'desktop'].includes(task?.kind) || task?.state === 'manual' ? '接管后可见' : '暂无预览' }}</p>
    </div>
    <ul v-if="pages.length" class="workspace-pages" aria-label="可控页面">
      <li v-for="p in pages" :key="p.id" :title="p.url || p.title"><span><strong>{{ p.title || p.url }}</strong><small v-if="p.url" class="muted">{{ p.url }}</small></span><small v-if="p.id === workspace.selected_page" class="badge">当前</small></li>
    </ul>
    <div v-else class="panel workspace-placeholder"><Icon name="screen" :size="26" /><strong>{{ workspace ? '暂无可接管的画面' : '正在同步画面…' }}</strong><p v-if="workspace" class="muted small">Bot 打开可控页面后，画面和接管按钮会显示在这里。</p></div>
    <p v-if="error" role="alert" class="error small workspace-empty">{{ error }}</p>
    <footer v-if="workspace?.can_clear || (image && pages.some(p => p.id === workspace?.selected_page && p.public_frame))" class="workspace-actions">
      <button v-if="workspace?.can_clear" class="text-button" :disabled="locked" type="button" @click="emit('clear', saved)">清空已保存页面</button>
      <a v-if="image && pages.some(p => p.id === workspace?.selected_page && p.public_frame)" class="save-preview text-button" :href="image" download="bothub-public-page.jpg">保存预览截图</a>
    </footer>
    <p v-if="workspace?.login_read_url" class="muted small workspace-address">需要你正常登录；原任务仅可读取 {{ workspace.login_read_url }}。</p>
    <template v-if="loginUrl && workspace && !task && !bot.queued && !['opening', 'manual', 'closing'].includes(workspace.saved_state)">
      <p class="muted small workspace-address">人工登录站点：{{ loginUrl }}。资料仅供此 Bot 的人工会话使用。</p>
      <button class="text-button workspace-login" :disabled="locked" type="button" @click="emit('login')">打开登录会话</button>
    </template>
  </section>
</template>
