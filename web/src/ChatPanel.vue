<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import Icon from './Icon.vue'
import BotAvatar from './BotAvatar.vue'
import ScreenshotAttachment from './ScreenshotAttachment.vue'
import ContextMenu from './ContextMenu.vue'
import ConfirmDialog from './ConfirmDialog.vue'
import {useContextMenu} from './useContextMenu.js'
import MarkdownText from './MarkdownText.vue'

const props = defineProps({ bot: Object, draft: String, submission: Object, conversation: Object, workspace: Object, session: Object, api: Function, taskState: Function, visible: Boolean, controlsActive: Boolean })
const emit = defineEmits(['task', 'send', 'retry-send', 'abandon-send', 'settings', 'takeover', 'update:draft','refresh','resend'])
const messageMenu=useContextMenu(),quote=ref(null),deleted=ref(new Set()),deleteTarget=ref(null),deleteBusy=ref(false),deleteError=ref(''),menuNotice=ref('')
const botBusy=computed(()=>props.bot?.queued>0||['queued','running','pausing','waiting_user','manual'].includes(props.bot?.task?.state))
function actions(turn,role){return [{id:'copy',label:'复制文本',icon:'copy'},{id:'quote',label:'引用回复',icon:'reply'},...(role==='user'?[{id:'edit',label:'编辑并重发',icon:'edit'}]:[{id:'markdown',label:'复制 Markdown',icon:'file'},{id:'retry',label:'重新生成',icon:'repeat',disabled:botBusy.value||!turn.prompt,hint:botBusy.value?'工作中':''}]),{separator:true},{id:'delete',label:'删除消息',icon:'trash',danger:true,disabled:botBusy.value,hint:botBusy.value?'工作中':''}]}
function context(e,turn,role){messageMenu.open(e,actions(turn,role),'消息操作',{turn,role})}
function messageKey(e,turn,role){messageMenu.keyboard(e,actions(turn,role),'消息操作',{turn,role})}
function messagePress(e,turn,role){messageMenu.start(e,actions(turn,role),'消息操作',{turn,role})}
async function menuAction(id){const data=messageMenu.menu.value?.data;if(!data)return;const {turn,role}=data,value=role==='user'?turn.prompt:turn.reply
 if(id==='delete'){deleteTarget.value=data;deleteError.value='';return}
 if(id==='quote'){quote.value={text:value,role};nextTick(()=>composer.value?.focus());return}
 if(id==='edit'){text.value=value;quote.value=null;nextTick(()=>composer.value?.focus());return}
 if(id==='retry'){emit('resend',turn.prompt);return}
 try{await navigator.clipboard.writeText(value);menuNotice.value='已复制';setTimeout(()=>menuNotice.value='',1800)}catch{menuNotice.value='无法访问剪贴板，请选择消息文本复制。'}
}
async function deleteMessage(){const {turn,role}=deleteTarget.value;deleteBusy.value=true;try{await props.api(`/bots/${props.bot.id}/messages/${turn.task_id}/${role}`,'DELETE');deleted.value.add(`${turn.task_id}/${role}`);deleteTarget.value=null;emit('refresh')}catch(err){deleteError.value=err.message}finally{deleteBusy.value=false}}
function isDeleted(turn,role){return deleted.value.has(`${turn.task_id}/${role}`)}
const text = computed({ get: () => props.draft, set: value => emit('update:draft', value) })
const composer = ref(null), content = ref(null)
const older = ref([]), cursor = ref(null), log = ref(null), loadingOlder = ref(false), historyError = ref('')
const canSend = computed(() => props.session.chat || props.session.chat_open)
const urlOnly = computed(() => !props.session.chat && props.session.chat_open)
const canLogin = turn => props.workspace?.task?.id === turn.task_id && props.workspace?.login_read_url && props.workspace?.can_takeover
const pendingSync = computed(() => props.submission?.accepted && !props.conversation?.turns?.some(turn => turn.task_id === props.submission.accepted))
const following = ref(true)
let scrollObserver

const turns = computed(() => {
  const merged = new Map(older.value.map(turn => [turn.id, turn]))
  for (const turn of props.conversation?.turns ?? []) merged.set(turn.id, turn)
  return [...merged.values()].sort((a, b) => a.id - b.id)
})

function pinToLatest() { if (props.visible && following.value && log.value) log.value.scrollTop = log.value.scrollHeight }
function showLatest() { following.value = true; nextTick(pinToLatest) }
function onScroll() {
  if (!props.visible || !log.value) return
  const { scrollHeight, scrollTop, clientHeight } = log.value
  following.value = scrollHeight - scrollTop - clientHeight < 72
}
onMounted(() => {
  scrollObserver = new ResizeObserver(pinToLatest)
  scrollObserver.observe(content.value); scrollObserver.observe(log.value)
  pinToLatest()
})
onBeforeUnmount(() => scrollObserver?.disconnect())
watch(() => props.visible, pinToLatest, { flush: 'post' })
watch(() => props.submission?.accepted, id => {
  if (id) showLatest()
})
// Retain turns pushed out of the latest page by new messages while this chat is open.
watch(() => props.conversation?.turns, (current, previous) => {
  if (!current?.length || !previous?.length) return
  const first = current[0].id, evicted = previous.filter(turn => turn.id < first)
  if (evicted.length) older.value = [...older.value, ...evicted]
})

function send() { if (text.value.trim() && canSend.value && props.conversation && !props.submission?.busy && !props.submission?.error){if(quote.value){const body=`「${quote.value.text}」\n${text.value.trim()}`;if([...body].length>1000){menuNotice.value='引用和正文合计不能超过 1000 字符';return};text.value=body;quote.value=null}emit('send')} }

function onEnter(event) {
  if (event.isComposing || event.keyCode === 229 || event.shiftKey || event.altKey) return
  if (!event.ctrlKey && !event.metaKey && matchMedia('(pointer: coarse)').matches) return
  event.preventDefault(); send()
}
function suggest(prompt) {
  if (!text.value.trim()) text.value = prompt
  nextTick(() => composer.value?.focus())
}

function time(value) { const date = new Date(value); return Number.isNaN(date.valueOf()) ? '' : date.toLocaleTimeString('zh-CN', { hour: 'numeric', minute: '2-digit' }) }
function siteLabel(site) {
  if (site?.startsWith('https://')) { try { return new URL(site).hostname } catch { return '' } }
  return site
}

async function loadOlder() {
  const before = cursor.value ?? props.conversation?.next_before
  if (!before || loadingOlder.value) return
  loadingOlder.value = true; historyError.value = ''
  try {
    const page = await props.api(`/bots/${props.bot.id}/conversation?before=${before}`)
    const oldHeight = log.value?.scrollHeight ?? 0, oldTop = log.value?.scrollTop ?? 0
    following.value = false
    older.value = [...page.turns, ...older.value]
    cursor.value = page.next_before ?? 0
    await nextTick()
    if (props.visible && log.value) { log.value.scrollTop = oldTop + log.value.scrollHeight - oldHeight; onScroll() }
  } catch (err) { historyError.value = err.message || '加载失败，请重试。' }
  finally { loadingOlder.value = false }
}
</script>

<template>
  <section class="chat" aria-labelledby="chat-title">
    <div ref="log" class="chat-log" role="log" aria-label="对话历史" tabindex="0" @scroll.passive="onScroll">
      <div ref="content" class="thread-flow" :class="{ 'thread-empty': conversation && !turns.length }">
      <p v-if="!conversation" class="muted">正在同步对话…</p>
      <div v-else-if="!turns.length" class="chat-empty">
        <BotAvatar :id="bot.id" :appearance="bot.appearance" :state="bot.task?.state"/><h2>{{ session.chat ? '新对话' : urlOnly ? '打开公开网页' : '配置对话模型' }}</h2>
        <p v-if="bot.role" class="muted preserve empty-role">{{ bot.role }}</p>
        <p v-else-if="urlOnly" class="muted">在下方粘贴一个公开 HTTPS 网址。配置模型后，就能用自然语言交办任务。</p>
        <p v-else class="muted">启用模型后即可发送消息。</p>
        <div v-if="session.chat" class="suggestions"><button type="button" @click="suggest('帮我起草一份简短的中文说明。')">起草一份说明</button><button v-if="session.desktop_editor" type="button" @click="suggest('在隔离编辑器写一份说明：')">在隔离编辑器写作</button><button v-else type="button" @click="suggest('帮我把以下内容整理为行动清单：\n')">整理行动清单</button></div>
      </div>
      <button v-if="cursor ?? conversation?.next_before" class="older" type="button" :disabled="loadingOlder" @click="loadOlder">{{ loadingOlder ? '正在加载…' : '加载更早消息' }}</button>
      <p v-if="historyError" role="alert" class="error history-error">{{ historyError }}</p>
      <article v-for="turn in turns" :key="turn.id" class="chat-turn">
        <time class="message-time" :datetime="turn.created_at">{{ time(turn.created_at) }}</time>
        <div v-if="turn.prompt&&!isDeleted(turn,'user')" class="chat-bubble prompt" role="group" tabindex="0" aria-label="你的消息，更多操作" aria-haspopup="menu" @contextmenu="context($event,turn,'user')" @keydown="messageKey($event,turn,'user')" @pointerdown="messagePress($event,turn,'user')" @pointermove="messageMenu.move" @pointerup="messageMenu.cancel" @pointercancel="messageMenu.cancel"><span class="sr-only">你</span><p>{{ turn.prompt }}</p></div>
        <div v-if="turn.reply&&!isDeleted(turn,'assistant')" class="assistant-message" role="group" tabindex="0" aria-label="Bot 回复，更多操作" aria-haspopup="menu" @contextmenu="context($event,turn,'assistant')" @keydown="messageKey($event,turn,'assistant')" @pointerdown="messagePress($event,turn,'assistant')" @pointermove="messageMenu.move" @pointerup="messageMenu.cancel" @pointercancel="messageMenu.cancel"><header><BotAvatar :id="bot.id" :appearance="bot.appearance" state="idle" static/><strong>{{bot.name}}</strong><time>{{time(turn.created_at)}}</time></header><div class="chat-bubble reply"><MarkdownText :text="turn.reply"/></div></div>
         <div v-if="(!turn.reply&&!turn.reply_deleted&&!isDeleted(turn,'assistant'))||turn.state!=='succeeded'" class="chat-meta"><Icon name="sparkle" :size="14"/><span class="badge" :data-state="turn.state">{{taskState(turn)}}</span><button class="text-button" :class="{'chat-login':canLogin(turn)}" type="button" :disabled="!controlsActive" @click="emit('task',{id:turn.task_id,bot_id:bot.id})">{{canLogin(turn)?'接管并登录':['waiting_user','manual'].includes(turn.state)?'查看接管':'查看过程'}}</button></div>
         <div v-if="turn.notice && !turn.reply && !turn.reply_deleted && !isDeleted(turn,'assistant')" class="assistant-message bot-notice" :class="{ 'takeover-card': workspace?.task?.id === turn.task_id && turn.state === 'waiting_user' }" role="status">
           <header><BotAvatar :id="bot.id" :appearance="bot.appearance" :state="turn.state" static/><strong>{{ bot.name }}</strong></header>
           <div class="chat-bubble reply"><MarkdownText :text="turn.notice" /></div>
           <button v-if="workspace?.task?.id === turn.task_id && turn.state === 'waiting_user' && workspace?.can_takeover && controlsActive" type="button" class="accent" @click="emit('takeover', workspace.task)">接管浏览器</button>
         </div>
         <div v-if="turn.authorized_source_url?.startsWith('https://')" class="chat-artifact">
           <a :href="turn.authorized_source_url" target="_blank" rel="noreferrer">打开授权核对的原网页 ↗</a>
         </div>
         <div v-if="turn.browse_artifact_url?.startsWith('https://') || (turn.kind === 'patch' && turn.state === 'succeeded') || turn.kind === 'desktop'" class="chat-artifact">
           <a v-if="turn.browse_artifact_url?.startsWith('https://')" :href="turn.browse_artifact_url" target="_blank" rel="noreferrer">{{ turn.browse_evidence ? '打开摘录来源 ↗' : '打开已访问的网页 ↗' }}</a>
           <p v-if="turn.browse_artifact_url && !turn.browse_evidence" class="muted small browse-evidence">仅记录页面打开，未核对正文。</p>
          <p v-if="turn.browse_evidence" class="muted small browse-evidence">核对摘录：{{ turn.browse_evidence }}</p>
          <a v-if="turn.kind === 'patch' && turn.state === 'succeeded'" :href="`/api/tasks/${turn.task_id}/patch`" download>下载补丁 ↓</a>
          <a v-if="turn.kind === 'desktop'" :href="`/api/tasks/${turn.task_id}/note`" download>下载编辑结果 ↓</a>
        </div>
         <ScreenshotAttachment v-if="turn.screenshot&&!turn.reply_deleted&&!isDeleted(turn,'assistant')" :screenshot="turn.screenshot" :bot-id="bot.id" :task-id="turn.task_id" />
         <div v-for="(file, index) in (!turn.reply_deleted&&!isDeleted(turn,'assistant')?(turn.attachments?.length?turn.attachments:(turn.attachment?[turn.attachment]:[])):[])" :key="index" class="chat-artifact"><a :href="index === 0 ? `/api/bots/${bot.id}/tasks/${turn.task_id}/attachment` : `/api/bots/${bot.id}/tasks/${turn.task_id}/attachments/${index}`" download><Icon name="file" :size="18"/><span><strong>{{file.name}}</strong><small>对话附件 · {{Math.ceil(file.size/1024)}} KB</small></span><Icon name="down" :size="15"/></a></div>
      </article>
      </div>
    </div>
    <div class="composer-wrap">
      <div class="composer-inner">
      <button v-if="!following && turns.length" class="jump-latest" type="button" @click="showLatest"><Icon name="down" :size="16" /> 回到最新</button>
      <div v-if="!session.chat" class="model-offline"><span>{{ urlOnly ? '仅支持发送单个公开网址（HTTPS）' : '尚未配置对话模型' }}</span><button v-if="session.settings" type="button" class="text-button" :disabled="!controlsActive" @click="emit('settings')">配置模型 →</button></div>
      <div v-if="submission?.error" role="alert" class="error send-error"><p>发送结果未确认：{{ submission.error }}。消息可能已经提交；重试会使用同一请求，不会自动重发。刷新或退出后无法继续确认，请先核对对话。</p><p class="preserve">待确认消息：{{ submission.request.text }}</p><button type="button" :disabled="!canSend || submission?.busy" @click="emit('retry-send')">重试确认原消息</button><button type="button" :disabled="submission?.busy" @click="emit('abandon-send')">放弃确认</button></div>
      <p v-else-if="pendingSync" role="status" class="muted small send-feedback">消息已提交，正在同步到对话…</p>
      <form class="chat-compose" @submit.prevent="send">
        <div v-if="quote" class="quote-strip"><span>引用 · {{quote.text}}</span><button type="button" aria-label="取消引用" @click="quote=null">×</button></div>
        <div class="composer-bar">
          <label class="sr-only" for="chat-message">发消息给 {{ bot.name }}</label><textarea ref="composer" id="chat-message" v-model="text" rows="1" maxlength="1000" :disabled="!canSend" :placeholder="urlOnly ? '粘贴公开 HTTPS 网址…' : `发消息给 ${bot.name}…`" aria-describedby="composer-help" required @keydown.enter="onEnter" />
          <button type="submit" class="send-button" aria-label="发送消息" :disabled="submission?.busy || submission?.error || !canSend || !conversation || !text.trim()"><Icon name="send" :size="17" /></button>
        </div>
      </form>
      <div id="composer-help" class="composer-help"><span v-if="session.chat" class="composer-privacy" title="消息会发给已配置的模型；搜索只提交搜索词。">勿输入密码、密钥或隐私信息</span><span v-if="session.chat" class="composer-keys">Enter 发送 · Shift + Enter 换行</span><span v-if="text.length >= 900" class="char-count">{{ text.length }} / 1000</span></div>
      </div>
    </div>
  </section>
  <ContextMenu v-if="messageMenu.menu.value" :menu="messageMenu.menu.value" @close="messageMenu.menu.value=null" @action="menuAction"/>
  <ConfirmDialog v-if="deleteTarget" title="删除消息" text="从对话中删除这条消息？之后的模型上下文也会排除它。已经完成的网页操作不会撤销。" :busy="deleteBusy" :error="deleteError" @close="deleteTarget=null" @confirm="deleteMessage"/>
  <div v-if="menuNotice" class="toast" role="status">{{menuNotice}}</div>
</template>
