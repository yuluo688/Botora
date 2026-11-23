<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import ChatPanel from './ChatPanel.vue'
import BotPreferences from './BotPreferences.vue'
import TaskTools from './TaskTools.vue'
import LessonPanel from './LessonPanel.vue'
import LessonReplay from './LessonReplay.vue'
import BotAvatar from './BotAvatar.vue'
import BotRoutines from './BotRoutines.vue'
import ScreenPreview from './ScreenPreview.vue'
import ScreenshotAttachment from './ScreenshotAttachment.vue'
import Icon from './Icon.vue'
import ApplicationSettings from './ApplicationSettings.vue'
import WorkspaceFiles from './WorkspaceFiles.vue'
import AppearanceEditor from './AppearanceEditor.vue'
import ContextMenu from './ContextMenu.vue'
import ConfirmDialog from './ConfirmDialog.vue'
import {useContextMenu} from './useContextMenu.js'
import {normalizeAppearance} from './botAppearance.js'

const names = { idle: '空闲', queued: '排队中', running: '运行中', waiting_user: '等待人工', pausing: '正在切换', manual: '已暂停 · 人工控制', succeeded: '已完成', failed: '失败', cancelled: '已取消', interrupted: '已中断' }
const state = (task) => task?.kind === 'chat' && task.state === 'succeeded' ? '已回复' : names[task?.state ?? 'idle'] ?? task.state
const auth = ref(null), pending = ref(true), password = ref(''), message = ref('')
const setup = ref(null), newPassword = ref(''), confirmPassword = ref(''), upgradePassword = ref(false), appSettings = ref(false)
let setupToken = new URLSearchParams(location.hash.slice(1)).get('setup') || ''
if (setupToken) history.replaceState(history.state, '', location.pathname + location.search)
const bots = ref([]), task = ref(null), selected = ref(''), status = ref('连接中'), updated = ref('')
const activeBot = ref('b1'), conversation = ref(null)
const drafts = ref({}), submissions = ref({})
const fileDrafts = ref({})
function fileDraftBeforeUnload(event) {
  if (Object.values(fileDrafts.value).some(draft => draft.text !== draft.original || draft.name) || Object.values(submissions.value).some(item => item.busy || item.error)) {
    event.preventDefault(); event.returnValue = ''
  }
}
const syncError = ref('')
const workspace = ref(null)
const currentBot = computed(() => bots.value.find(b => b.id === activeBot.value))
const search = ref(''), mobilePane = ref('chat'), sidebarOpen = ref(true), botDialog = ref(null)
const fullWorkspace=ref(false),manageSection=ref('profile'),textControls=ref(false),moreControls=ref(false)
const appearance=ref(normalizeAppearance()),profileName=ref(''),profileRole=ref(''),profileBusy=ref(false),profileNotice=ref('')
const botMenu=useContextMenu(),removedDialog=ref(null),removedBots=ref([]),deleteTarget=ref(null),deleteBusy=ref(false),deleteError=ref('')
const toast=ref('');let toastTimer
function notify(text){toast.value=text;clearTimeout(toastTimer);toastTimer=setTimeout(()=>toast.value='',3000)}
const busyBot=bot=>bot?.queued>0||['running','queued','pausing','waiting_user','manual'].includes(bot?.task?.state)
const activeCount=computed(()=>bots.value.filter(b=>['running','pausing','waiting_user','manual'].includes(b.task?.state)).length)
function botActions(bot){return [{id:'pin',label:bot.pinned?'取消置顶':'置顶',icon:'pin'},{id:'rename',label:'重命名',icon:'edit'},{separator:true},{id:'workspace',label:'打开工作区',icon:'folder'},{id:'settings',label:'Bot 设置',icon:'settings'},{id:'routines',label:'定时例程',icon:'repeat'},{separator:true},{id:'delete',label:'删除 Bot',icon:'trash',danger:true,disabled:busyBot(bot)||view.value==='control',hint:busyBot(bot)?'工作中':''}]}
async function botMenuAction(id){const bot=botMenu.menu.value?.data;if(!bot)return
 try{if(id==='pin'){const saved=await api(`/bots/${bot.id}/ui`,'PATCH',{pinned:!bot.pinned});Object.assign(bot,saved);return}
 if(id==='delete'){deleteTarget.value=bot;deleteError.value='';return}
 selectBot(bot.id)
 if(id==='rename'){showBotDialog(true);return}
 if(id==='settings'){openWorkspace('manage');manageSection.value='profile'}
 if(id==='workspace')openWorkspace('files')
 if(id==='routines'){openWorkspace('manage');manageSection.value='routines'}
 }catch(err){notify(err.message)}}
async function removeBot(){deleteBusy.value=true;deleteError.value='';try{const id=deleteTarget.value.id;await api(`/bots/${id}`,'DELETE');bots.value=bots.value.filter(b=>b.id!==id);if(id===activeBot.value){activeBot.value=bots.value[0]?.id||'';conversation.value=null;workspace.value=null;selected.value='';task.value=null;view.value='dashboard';selection++}deleteTarget.value=null;notify('Bot 已移至已删除，可从左下角恢复');sync()}catch(err){deleteError.value=err.message}finally{deleteBusy.value=false}}
async function showRemoved(){try{removedBots.value=await api('/bots/removed');removedDialog.value.showModal()}catch(err){notify(err.message)}}
async function restoreBot(bot){try{await api(`/bots/${bot.id}/restore`,'POST',{});removedBots.value=removedBots.value.filter(b=>b.id!==bot.id);bots.value=await api('/bots');selectBot(bot.id);notify('已恢复 Bot')}catch(err){notify(err.message)}}
function openWorkspace(tab){if(view.value==='control')return;home(tab);fullWorkspace.value=tab!=='screen';sidebarOpen.value=true;mobilePane.value='inspector'}
async function saveProfile(){profileBusy.value=true;profileNotice.value='';try{const saved=await api(`/bots/${activeBot.value}`,'PATCH',{name:profileName.value,role:profileRole.value});Object.assign(currentBot.value,saved);profileNotice.value='已保存'}catch(err){profileNotice.value=err.message}finally{profileBusy.value=false}}
watch(()=>[currentBot.value?.id,currentBot.value?.name,currentBot.value?.role],(next,prev)=>{const bot=currentBot.value;if(bot){if(!prev||next[0]!==prev[0]||profileName.value===prev[1])profileName.value=bot.name;if(!prev||next[0]!==prev[0]||profileRole.value===prev[2])profileRole.value=bot.role}},{immediate:true})
function globalShortcut(event){if((event.ctrlKey||event.metaKey)&&event.key.toLowerCase()==='k'&&auth.value){event.preventDefault();if(isNarrow.value)mobilePane.value='list';nextTick(()=>document.querySelector('.bot-search input')?.focus())}}
const inspectorTab = ref('screen'), manageMounted = ref(false)
const inspectorContent = ref(null)
const inspectorTabs = [{ id: 'screen', name: '画面', icon: 'screen' }, { id: 'files', name: '文件', icon: 'folder' }, { id: 'manage', name: '管理', icon: 'sliders' }]
const narrow = matchMedia('(max-width: 850px)'), isNarrow = ref(narrow.matches)
const onNarrowChange = (event) => { isNarrow.value = event.matches }
const inspectorVisible = computed(() => isNarrow.value ? mobilePane.value === 'inspector' : sidebarOpen.value || view.value === 'control')
const chatVisible = computed(() => isNarrow.value ? mobilePane.value === 'chat' : !(view.value === 'control' && (publicFrame.value || interactiveWeb.value) && wideViewer.value))
const editing = ref(false), botName = ref(''), botRole = ref(''), botError = ref(''), botSaving = ref(false)
const filteredBots = computed(() => [...bots.value].filter(b => [b.name, b.role, b.preview].some(s => s?.toLowerCase().includes(search.value.trim().toLowerCase()))).sort((a,b) => Number(b.pinned)-Number(a.pinned)||(b.last_message_at || '').localeCompare(a.last_message_at || '')))
const sidebarTime = (value) => { const date = new Date(value); const today = date.toDateString() === new Date().toDateString(); return date.toLocaleString('zh-CN', today ? { hour: 'numeric', minute: '2-digit' } : { month: 'numeric', day: 'numeric' }) }
const view = ref('dashboard'), locking = ref(false)
const savedReview = ref(''), openingReview = ref(false)
const pageID = ref(''), switchingPage = ref('')
const pages = computed(() => workspace.value?.pages ?? [])
const currentPage = computed(() => pages.value.find(p => p.id === pageID.value))
const loginRead = computed(() => workspace.value?.task?.id === selected.value ? workspace.value?.login_read_url : '')
const interactiveWeb = ref(false), webState = ref(null), address = ref(''), dialogText = ref('')
const browserHost = computed(() => { try { return new URL(webState.value?.url).hostname } catch { return '' } })
const readOnly = (task) => !interactiveWeb.value && (!!savedReview.value || (currentPage.value?.read_only ?? ['chat', 'chat_browse', 'lesson'].includes(task?.kind)))
const releaseLabel = (task) => task?.kind === 'desktop' ? '交还并保存文本' : task?.kind === 'lesson' ? '结束示教' : task?.kind === 'profile' ? '结束并保存资料' : '交还 Bot'
const controlState = ref('连接中'), controlHint = ref(''), canvas = ref(null), typed = ref(''), scrolling = ref(false)
const credentialCard = ref(false), credentialUser = ref(''), credentialPassword = ref('')
const workspaceError = ref('')
const controllable = ref(false), hasFrame = ref(false), socketActive = ref(false)
const publicFrame = ref(false)
const wideViewer = ref(false)
const teaching = ref(false)
const primary = computed(() => task.value?.allowed_actions?.includes('takeover'))
const activeTask = computed(() => workspace.value?.task ?? currentBot.value?.task)
const needsAttention = computed(() => ['waiting_user', 'manual'].includes(activeTask.value?.state))
const attentionAction = computed(() => workspace.value?.can_takeover && workspace.value?.task?.id === activeTask.value?.id
  ? workspace.value.login_read_url ? '接管并登录' : activeTask.value.state === 'manual' ? '重新接管 Bot' : '接管 Bot'
  : activeTask.value?.state === 'manual' ? '查看接管状态' : '查看画面')
const botStatus = computed(() => [
  ['running', 'pausing', 'waiting_user', 'manual'].includes(activeTask.value?.state) ? state(activeTask.value) : '',
  currentBot.value?.queued ? `${currentBot.value.queued} 项排队` : '',
].filter(Boolean).join(' · '))
watch([view, inspectorTab, activeBot, selected], () => { if (inspectorContent.value) inspectorContent.value.scrollTop = 0 }, { flush: 'post' })
watch(mobilePane, pane => {
  if (isNarrow.value) document.getElementById({ list: 'sidebar-title', chat: 'chat-title', inspector: 'workspace-title' }[pane])?.focus({ preventScroll: true })
}, { flush: 'post' })
let source, ws, token, seq = 0, frame, latest, painting = false, paintEpoch = 0, gesture
let syncTimer, syncing = false, syncAgain = false
let selection = 0, sessionCycle = 0, botRequest
const loginRequests = new Map()

async function api(path, method = 'GET', body) {
  const headers = { Accept: 'application/json' }
  if (auth.value && method !== 'GET') headers['X-CSRF-Token'] = auth.value.csrf
  if (body) headers['Content-Type'] = 'application/json'
  const result = await fetch(`/api${path}`, { method, headers, body: body && JSON.stringify(body) })
  if (result.status === 204) return null
  const data = await result.json()
  if (result.ok) return data
  throw Object.assign(new Error(data.message), { status: result.status, code: data.code })
}

async function login() {
  if (locking.value) return
  locking.value = true
  message.value = ''
  try {
    const first = setup.value?.required
    if ((first || upgradePassword.value) && newPassword.value !== confirmPassword.value) throw new Error('两次输入的密码不一致')
    const body = first ? { password: newPassword.value, confirm_password: confirmPassword.value, setup_token: setupToken }
      : upgradePassword.value ? { password: password.value, new_password: newPassword.value, confirm_password: confirmPassword.value } : { password: password.value }
    auth.value = await api(first ? '/setup' : '/session', 'POST', body)
    password.value = ''; newPassword.value = ''; confirmPassword.value = ''; upgradePassword.value = false; setupToken = ''
    setup.value = { required: false, password_minimum: auth.value.password_minimum }
    startEvents()
    if (first && auth.value.settings && !auth.value.chat) appSettings.value = true
  } catch (err) {
    if (err.code === 'password_upgrade_required') upgradePassword.value = true
    if (err.code === 'already_initialized') { setup.value.required = false; newPassword.value = ''; confirmPassword.value = '' }
    message.value = err.message
  }
  finally { locking.value = false }
}

function updateSession(session) {
  const rotated = auth.value?.csrf !== session.csrf
  auth.value = session
  if (rotated) startEvents()
  else scheduleSync()
}

function signedOut() {
  source?.close(); source = null; stopControl(); auth.value = null; bots.value = []; task.value = null; selected.value = ''; selection++; sessionCycle++
  view.value = 'dashboard'
  activeBot.value = 'b1'; conversation.value = null; workspace.value = null; workspaceError.value = ''
  drafts.value = {}; fileDrafts.value = {}; submissions.value = {}; syncError.value = ''; status.value = '连接中'; updated.value = ''; message.value = ''
  botDialog.value?.close(); botRequest = null; search.value = ''; mobilePane.value = 'chat'; sidebarOpen.value = false
  inspectorTab.value = 'screen'; manageMounted.value = false
  loginRequests.clear()
  appSettings.value = false
}

async function logout() {
  if (Object.values(fileDrafts.value).some(draft => draft.text !== draft.original || draft.name) && !window.confirm('有未保存的文件编辑草稿。退出登录会丢弃草稿，确定退出吗？')) return
  if (Object.values(submissions.value).some(item => item.busy || item.error) && !window.confirm('有发送结果尚未确认的消息。退出后无法继续以相同请求确认，可能导致重复执行，确定退出吗？')) return
  try { await api('/session', 'DELETE'); signedOut() }
  catch (err) { if (err.status === 401) signedOut(); else message.value = err.message }
}

async function sync() {
  if (!auth.value) return
  if (syncing) { syncAgain = true; return }
  syncing = true
  const marker = selection, id = selected.value, session = auth.value, bot = activeBot.value
  try {
    const initialList=await api('/bots')
    if(!initialList.some(b=>b.id===bot)){if(auth.value!==session||marker!==selection)return;bots.value=initialList;activeBot.value=initialList[0]?.id||'';conversation.value=null;workspace.value=null;selection++;if(activeBot.value)syncAgain=true;return}
    const [list, detail, thread, computer] = await Promise.all([Promise.resolve(initialList), id ? api(`/tasks/${id}`).then(value => ({ value }), error => ({ error })) : null,
      api(`/bots/${bot}/conversation`), api(`/bots/${bot}/workspace`)])
    if (auth.value !== session || marker !== selection) return
    const details = detail?.value
    bots.value = list
    syncError.value = ''
    updated.value = new Date().toLocaleTimeString('zh-CN')
    if (thread) conversation.value = thread
    workspace.value = computer
    if (detail?.error && !task.value) message.value = detail.error.message
    if (savedReview.value && (computer.saved_revision !== savedReview.value || !computer.can_release)) closeViewer()
    if (details) {
      task.value = details
      if (details.bot_id !== activeBot.value && view.value !== 'control') {
        selection++; activeBot.value = details.bot_id; conversation.value = null; workspace.value = null; manageMounted.value = false; inspectorTab.value = 'screen'; syncAgain = true
      }
      if (view.value === 'control' && !['manual', 'pausing'].includes(details.state)) closeViewer()
    }
  } catch (err) {
    if (err.status === 401 && auth.value === session) signedOut()
    else if (auth.value === session && marker === selection) {
      syncError.value = '暂时无法同步 Bot 数据。'
      if (id && !task.value) message.value = err.message
    }
  } finally {
    syncing = false
    if (syncAgain) { syncAgain = false; scheduleSync() }
  }
}

function scheduleSync() {
  if (!syncTimer) syncTimer = setTimeout(() => { syncTimer = null; sync() }, 150)
}

function startEvents() {
  sync()
  source?.close()
  source = new EventSource('/api/events')
  source.onopen = () => { status.value = '已连接'; scheduleSync() }
  source.onmessage = scheduleSync
  source.onerror = () => { status.value = '正在重连'; scheduleSync() }
}

function updateDraft(bot, value) {
  drafts.value[bot] = value
}

async function sendMessage(bot, retry = false) {
  const previous = submissions.value[bot]
  const draft = retry ? previous?.sentDraft : (drafts.value[bot] ?? ''), text = draft?.trim(), cycle = sessionCycle
  if (!text || previous?.busy || !auth.value || !(auth.value.chat || auth.value.chat_open) || (retry ? !previous?.error : !!previous?.error)) return
  const request = retry ? previous.request : { text, client_request_id: crypto.randomUUID() }
  submissions.value[bot] = { request, sentDraft: draft, busy: true, error: '', accepted: previous?.accepted || '' }
  try {
    const sent = await api(`/bots/${bot}/messages`, 'POST', request)
    if (cycle !== sessionCycle) return
    if (drafts.value[bot] === draft) drafts.value[bot] = ''
    submissions.value[bot] = { accepted: sent.id }
    sync()
  } catch (err) {
    if (cycle !== sessionCycle) return
    if (err.status === 401) { signedOut(); return }
    submissions.value[bot].error = err.message || '网络或服务暂时不可用。'
  } finally {
    if (cycle === sessionCycle) submissions.value[bot].busy = false
  }
}

function abandonSend(bot) {
  if (!submissions.value[bot]?.error) return
  if (!window.confirm('这条消息可能已经提交，放弃确认后再次发送可能重复执行。确定放弃确认吗？')) return
  submissions.value[bot] = { accepted: submissions.value[bot].accepted || '' }
}

function openTask(t) {
  if (view.value === 'control' || locking.value) return
  if (t.bot_id && t.bot_id !== activeBot.value) { selectBot(t.bot_id); inspectorTab.value = 'screen' }
  selection++; selected.value = t.id; task.value = null; message.value = ''; view.value = 'detail'; mobilePane.value = 'inspector'; sidebarOpen.value = true; sync()
}

function selectBot(id) {
  if (view.value === 'control' || locking.value) return
  mobilePane.value = 'chat';fullWorkspace.value=false
  if (activeBot.value === id) return
  selection++; activeBot.value = id; conversation.value = null; workspace.value = null; workspaceError.value = ''; message.value = ''; task.value = null; selected.value = ''; view.value = 'dashboard'
  inspectorTab.value = 'screen'; manageMounted.value = false; sync()
}

function home(tab = inspectorTab.value) {
  if (locking.value || view.value === 'control') return
  inspectorTab.value = tab
  fullWorkspace.value=tab!=='screen'
  if (tab === 'manage') manageMounted.value = true
  if (view.value !== 'detail') return
  selection++; selected.value = ''; task.value = null; message.value = ''; view.value = 'dashboard'; sync()
}
function showScreen() {
  home('screen')
  sidebarOpen.value = true; mobilePane.value = 'inspector'
}
function handleAttention() {
  showScreen()
  if (workspace.value?.can_takeover && workspace.value?.task?.id === activeTask.value?.id) action('takeover', workspace.value.task)
}
function returnToChat() {
  mobilePane.value = 'chat';fullWorkspace.value=false
  if (!isNarrow.value) sidebarOpen.value = false
}
function toggleInspector() {
  if (inspectorVisible.value) returnToChat()
  else { sidebarOpen.value = true; mobilePane.value = 'inspector' }
}
function showBotDialog(edit = false) {
  if (edit && !currentBot.value) return
  editing.value = edit; botName.value = edit ? currentBot.value.name : ''; botRole.value = edit ? currentBot.value.role : ''; botError.value = ''
  appearance.value=normalizeAppearance(edit?currentBot.value.appearance:{})
  botDialog.value?.showModal()
}
async function saveBot() {
  if (botSaving.value || !botName.value.trim()) return
  const body = { name: botName.value.trim(), role: botRole.value.trim(),appearance:normalizeAppearance(appearance.value) }, session = auth.value
  const edit = editing.value
  botSaving.value = true; botError.value = ''
  try {
    if (!edit && (botRequest?.name !== body.name || botRequest?.role !== body.role||JSON.stringify(botRequest?.appearance)!==JSON.stringify(body.appearance))) botRequest = { ...body, client_request_id: crypto.randomUUID() }
    const bot = edit ? await api(`/bots/${activeBot.value}`, 'PATCH', body) : await api('/bots', 'POST', botRequest)
    if (auth.value !== session) return
    if (!edit) { botRequest = null; search.value = ''; bots.value = [...bots.value.filter(b => b.id !== bot.id), bot]; selectBot(bot.id) }
    else { bots.value = bots.value.map(b => b.id === bot.id ? { ...b,...bot } : b); selection++; sync() }
    botDialog.value?.close()
  } catch (err) { botError.value = err.message }
  finally { botSaving.value = false }
}

async function action(kind, entry = task.value) {
  const revision = entry?.saved_revision || (view.value === 'control' ? savedReview.value : '')
  if ((!entry && !revision) || locking.value) return
  if (kind === 'clear' && !confirm('清空已保存页面？对话和已交付的内容不会删除。')) return
  if (kind === 'cancel' && !confirm('确定取消这项任务？任务不会继续执行，已完成的操作不会撤销；接管页面可能关闭，未保存的网页内容可能丢失。')) return
  locking.value = true
  openingReview.value = !!revision && kind === 'takeover'
  message.value = ''; controlHint.value = ''; workspaceError.value = ''
  const marker = selection, bot = activeBot.value
  try {
    const inWorkspace = kind !== 'cancel'
    const route = inWorkspace ? `/bots/${bot}/workspace/${kind}` : `/tasks/${entry.id}/${kind}`
    const request = revision ? { saved_revision: revision } : inWorkspace ? { task_id: entry.id, version: entry.version } : { version: entry.version }
    const changed = await api(route, 'POST', request)
    if (marker !== selection) return
    selection++ // Ignore an SSE-triggered snapshot started before the mutation.
    const { token: credential, ...snapshot } = changed
    if (!revision && selected.value === entry.id) task.value = { ...task.value, ...snapshot }
    if (kind === 'takeover') {
      credentialCard.value = !!(entry?.message?.includes('需要人工登录'))
      savedReview.value = revision
      selected.value = revision ? '' : entry.id
      task.value = revision ? null : task.value?.id === entry.id ? { ...task.value, ...snapshot } : snapshot
      pageID.value = workspace.value?.selected_page || ''
      token = credential; scrolling.value = !!readOnly(task.value)
      wideViewer.value = !isNarrow.value
      view.value = 'control'; mobilePane.value = 'inspector'; sidebarOpen.value = true
      controlState.value = '正在取得控制权'
      await nextTick()
      connect()
    } else if (['release', 'authorize-login-read', 'cancel'].includes(kind) && view.value === 'control') {
      closeViewer()
      if (kind === 'authorize-login-read') {
        if (['failed', 'interrupted'].includes(snapshot.state)) workspaceError.value = snapshot.message
        mobilePane.value = 'chat'
      }
      if (entry?.kind === 'profile') {
        if (snapshot.state === 'succeeded') message.value = snapshot.message
        else workspaceError.value = snapshot.message
      }
    }
  } catch (err) {
    if (marker === selection) {
      if (view.value === 'dashboard') workspaceError.value = err.message
      else { message.value = err.message; controlHint.value = err.message }
    }
  }
  finally { openingReview.value = false; locking.value = false; sync() }
}

async function restoreWorkspace(candidates) {
  if (locking.value || !candidates?.revision || !confirm('重新访问列出的站点？这会向网站发送请求；未保存的表单、历史和页面状态不能恢复。')) return
  locking.value = true; workspaceError.value = ''
  const marker = selection, bot = activeBot.value
  try {
    await api(`/bots/${bot}/workspace/restore`, 'POST', { revision: candidates.revision, confirm: true })
  } catch (err) { if (marker === selection) workspaceError.value = err.message }
  finally { locking.value = false; sync() }
}

function openChatTask(entry) {
  if (entry.id === workspace.value?.task?.id && workspace.value?.login_read_url && workspace.value?.can_takeover) {
    showScreen()
    action('takeover', workspace.value.task)
  } else {
    openTask(entry)
  }
}

async function openLoginSession() {
  if (locking.value || !auth.value?.browser_login_url || !currentBot.value) return
  const bot = activeBot.value, session = auth.value
  const key = loginRequests.get(bot) || crypto.randomUUID()
  loginRequests.set(bot, key)
  locking.value = true; workspaceError.value = ''
  let created
  try {
    created = await api(`/bots/${bot}/workspace/login`, 'POST', { client_request_id: key })
    loginRequests.delete(bot)
  } catch (err) {
    if (err.status && err.status < 500) loginRequests.delete(bot)
    if (auth.value === session && activeBot.value === bot) workspaceError.value = err.message
  } finally { locking.value = false }
  if (created && auth.value === session && activeBot.value === bot) openTask(created)
}

function connect() {
  if (!token || ws || view.value !== 'control') return
  seq = 0; frame = null; hasFrame.value = false; publicFrame.value = false; interactiveWeb.value = false; webState.value = null; latest = null; paintEpoch++
  controlState.value = '正在取得控制权'; controlHint.value = ''
  const taskID = selected.value, revision = savedReview.value
  const socket = new WebSocket(`${location.protocol === 'https:' ? 'wss:' : 'ws:'}//${location.host}/api/bots/${activeBot.value}/workspace/control`)
  ws = socket
  socketActive.value = true
  socket.onopen = () => { if (ws === socket) socket.send(JSON.stringify(revision ? { token, saved_revision: revision } : { token, task_id: taskID })) }
  socket.onmessage = (event) => {
    if (ws !== socket) return
    const packet = JSON.parse(event.data)
    if (packet.workspace_pages) {
      if (workspace.value) workspace.value = { ...workspace.value, pages: packet.workspace_pages }
      return
    }
    if (packet.ack !== undefined) {
      if (packet.selected_page) {
        const changed = pageID.value !== packet.selected_page || interactiveWeb.value !== !!packet.interactive_web
        pageID.value = packet.selected_page
        publicFrame.value = packet.public_frame === true
        interactiveWeb.value = packet.interactive_web === true
        switchingPage.value = ''
        if (changed) { frame = null; latest = null; paintEpoch++; hasFrame.value = false; typed.value = '' }
        controllable.value = !!frame
        if (changed || readOnly(task.value)) scrolling.value = readOnly(task.value)
      }
      if (packet.notice) controlHint.value = packet.notice
      return
    }
    if (packet.web) {
      if (webState.value?.url !== packet.web.url) address.value = packet.web.url
      if (webState.value?.dialog !== packet.web.dialog) dialogText.value = ''
      webState.value = packet.web
      return
    }
    if (switchingPage.value) return
    latest = packet; paint()
  }
  socket.onclose = () => {
    if (ws !== socket) return
    ws = null; socketActive.value = false; frame = null; latest = null; gesture = null; paintEpoch++; controllable.value = false; switchingPage.value = ''; hasFrame.value = false; publicFrame.value = false; typed.value = ''
    interactiveWeb.value = false; webState.value = null; address.value = ''; dialogText.value = ''
    controlState.value = savedReview.value ? '连接中断 · 原页面仍已保存' : '连接中断 · 任务仍暂停'
    controlHint.value = '短时间内可重连，超时请回到工作区重新接管。'
    scheduleSync()
  }
}

function switchPage(id) {
  if (!id || id === pageID.value || !controllable.value || switchingPage.value || locking.value || teaching.value || ws?.readyState !== WebSocket.OPEN) return
  cancelGesture()
  switchingPage.value = id; latest = null; paintEpoch++; controllable.value = false; controlHint.value = ''
  ws.send(JSON.stringify({ kind: 'select_page', seq: ++seq, page_id: id }))
}

function closePage(p) {
  if (!p?.shared_browser || pages.value.length <= 1 || !controllable.value || switchingPage.value || locking.value || teaching.value || ws?.readyState !== WebSocket.OPEN) return
  if (!window.confirm(`关闭标签“${p.title || '浏览器页面'}”？未保存的页面内容可能丢失。`)) return
  cancelGesture()
  switchingPage.value = p.id; latest = null; paintEpoch++; controllable.value = false; controlHint.value = ''
  ws.send(JSON.stringify({ kind: 'close_page', seq: ++seq, page_id: p.id }))
}

async function paint() {
  if (painting) return
  painting = true
  try {
    while (latest && canvas.value) {
      const packet = latest, epoch = paintEpoch
      latest = null
      const image = new Image()
      image.src = `data:image/jpeg;base64,${packet.jpeg}`
      try { await image.decode() } catch { continue }
      await new Promise(requestAnimationFrame)
      if (epoch !== paintEpoch || !canvas.value) continue
      if (frame && (frame.navigation !== packet.navigation || frame.viewport !== packet.viewport || frame.target_id !== packet.target_id)) cancelGesture()
      const target = canvas.value
      if (target.width !== packet.width || target.height !== packet.height) {
        target.width = packet.width; target.height = packet.height
        target.style.setProperty('--frame-width', `${packet.width}px`)
        target.style.setProperty('--frame-ratio', packet.width / packet.height)
      }
      target.getContext('2d', { alpha: false }).drawImage(image, 0, 0)
      frame = packet; hasFrame.value = true; controllable.value = true; controlState.value = '由你控制'
    }
  } finally { painting = false }
}

function send(kind, data = {}) {
  if (!frame || switchingPage.value || !ws || ws.readyState !== WebSocket.OPEN) return
  if (ws.bufferedAmount > 24_000 && ['move', 'scroll', 'hover'].includes(kind)) return
  const { frame_id, navigation, viewport, target_id } = frame
  ws.send(JSON.stringify({ kind, seq: ++seq, frame_id, navigation, viewport, target_id, ...data }))
}

function saveFrame() {
  if ((!publicFrame.value && !interactiveWeb.value) || !frame?.jpeg || !controllable.value || switchingPage.value || ws?.readyState !== WebSocket.OPEN) return
  if (interactiveWeb.value && !window.confirm('截图可能包含登录状态、个人信息或验证码。确定保存当前画面到本机？截图不会自动发送到对话。')) return
  const link = document.createElement('a')
  link.href = `data:image/jpeg;base64,${frame.jpeg}`
  link.download = interactiveWeb.value ? 'bothub-browser-screen.jpg' : 'bothub-public-page.jpg'
  link.click()
}

function point(event) {
  const bounds = canvas.value.getBoundingClientRect()
  return { x: Math.max(0, Math.min(frame.css_width - 1, (event.clientX - bounds.left) * frame.css_width / bounds.width)), y: Math.max(0, Math.min(frame.css_height - 1, (event.clientY - bounds.top) * frame.css_height / bounds.height)) }
}

function down(e) {
  if (!frame || switchingPage.value || teaching.value || webState.value?.dialog || gesture || e.button !== 0) return
  if (interactiveWeb.value) canvas.value.focus({ preventScroll: true })
  canvas.value.setPointerCapture(e.pointerId)
  const p = point(e)
  gesture = { id: e.pointerId, x: p.x, y: p.y, moved: false, scroll: scrolling.value || (interactiveWeb.value && e.pointerType === 'touch') }
  if (!gesture.scroll) send('down', p)
}
let lastHover = 0
function move(e) {
  if (!frame || switchingPage.value || webState.value?.dialog) return
  if (!gesture) {
    if (interactiveWeb.value && e.pointerType === 'mouse' && e.timeStamp - lastHover >= 50) { lastHover = e.timeStamp; send('hover', point(e)) }
    return
  }
  if (gesture.id !== e.pointerId) return
  const p = point(e)
  if (!gesture.scroll) { send('move', p); return }
  const delta = gesture.y - p.y
  if (Math.abs(delta) >= 2) { gesture.moved = true; gesture.y = p.y; send('scroll', { ...p, delta }) }
}
function up(e) {
  if (!frame || !gesture || gesture.id !== e.pointerId) return
  const g = gesture; gesture = null
  if (!g.scroll) send('up', point(e))
  else if (!g.moved && !readOnly(task.value)) send('tap', point(e))
}
function cancelGesture() { if (gesture) { gesture = null; send('cancel') } }
function wheel(e) { if (frame && !teaching.value) send('scroll', { ...point(e), delta: Math.max(-1200, Math.min(1200, e.deltaY)) }) }
function sendText() { if (controllable.value && typed.value) { send('text', { text: typed.value }); typed.value = '' } }
function sendCredential(field) {
  if (!controllable.value || !interactiveWeb.value || webState.value?.dialog || !frame || switchingPage.value || ws?.readyState !== WebSocket.OPEN) return
  const value = field === 'user' ? credentialUser.value : credentialPassword.value
  if (!value) return
  send('text', { text: value })
  if (field === 'user') credentialUser.value = ''
  else credentialPassword.value = ''
}
function sendKey(e) {
  if (!interactiveWeb.value || !controllable.value || webState.value?.dialog || e.isComposing || e.ctrlKey || e.altKey || e.metaKey) return
  const name = { Enter: 'enter', Backspace: 'backspace' }[e.key]
  if (name) { e.preventDefault(); send(name) }
  else if (['Tab', 'Escape', 'PageUp', 'PageDown', 'End', 'Home', 'ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Delete'].includes(e.key)) { e.preventDefault(); send('key', { key: e.key }) }
  else if ([...e.key].length === 1) { e.preventDefault(); send('text', { text: e.key }) }
}
function navigateWeb() { if (address.value.trim()) send('navigate', { text: address.value.trim() }) }

function stopControl() {
  cancelGesture(); const socket = ws; ws = null; socket?.close(); token = null
  socketActive.value = false; frame = null; latest = null; paintEpoch++; controllable.value = false; hasFrame.value = false; publicFrame.value = false; typed.value = ''
  teaching.value = false; wideViewer.value = false
  switchingPage.value = ''; pageID.value = ''; savedReview.value = ''
  interactiveWeb.value = false; webState.value = null; address.value = ''; dialogText.value = ''
  credentialCard.value = false; credentialUser.value = ''; credentialPassword.value = ''
}
function closeViewer() { stopControl(); selection++; selected.value = ''; task.value = null; view.value = 'dashboard'; inspectorTab.value = 'screen'; scheduleSync() }

// Review leases are not task events. Refresh the workspace so another
// session's review, release or lease expiry becomes visible here too.
let workspaceTimer

onMounted(async () => {
  workspaceTimer = setInterval(() => { if (auth.value && workspace.value?.saved_revision && !locking.value && !document.hidden && inspectorVisible.value) scheduleSync() }, 2500)
  addEventListener('resize', cancelGesture)
  addEventListener('beforeunload', fileDraftBeforeUnload)
  addEventListener('keydown',globalShortcut)
  narrow.addEventListener('change', onNarrowChange)
  try { auth.value = await api('/session'); startEvents() }
  catch (err) {
    try { if (err.status !== 401) throw err; setup.value = await api('/setup') }
    catch { message.value = '无法连接到工作台，请刷新重试。' }
  }
  finally { pending.value = false }
})
onBeforeUnmount(() => { signedOut(); clearInterval(workspaceTimer); clearTimeout(syncTimer);clearTimeout(toastTimer); removeEventListener('keydown',globalShortcut); removeEventListener('resize', cancelGesture); removeEventListener('beforeunload', fileDraftBeforeUnload); narrow.removeEventListener('change', onNarrowChange) })
</script>

<template>
  <div v-if="pending || !auth" class="signin">
    <div class="signin-brand"><span class="brand-mark"><Icon name="bot" :size="22"/></span><strong>BotHub</strong></div>
    <main v-if="pending" class="panel login">正在连接 BotHub…</main>
    <main v-else class="panel login">
      <h1>{{ setup?.required ? '首次使用' : upgradePassword ? '更新管理员密码' : '登录' }}</h1>
      <p v-if="setup?.required||upgradePassword" class="muted">{{ setup?.required ? '设置管理员密码。' : '请设置符合 HTTPS 要求的新密码。' }}</p>
      <form @submit.prevent="login">
        <template v-if="!setup?.required"><label for="password">{{ upgradePassword ? '当前管理员密码' : '管理员密码' }}</label><input id="password" v-model="password" type="password" autocomplete="current-password" required :disabled="locking"></template>
        <template v-if="setup?.required || upgradePassword">
          <label for="setup-password">新密码（至少 {{ setup?.password_minimum || 14 }} 个字符）</label><input id="setup-password" v-model="newPassword" type="password" autocomplete="new-password" required :disabled="locking">
          <label for="confirm-password">确认新密码</label><input id="confirm-password" v-model="confirmPassword" type="password" autocomplete="new-password" required :disabled="locking">
        </template>
        <p v-if="setup?.required && setup.setup_link_required && !setupToken" class="muted small">请从服务启动日志打开一次性 HTTPS 初始化链接。密码仍在网页中设置。</p>
        <p v-if="message" role="alert" class="error">{{ message }}</p>
        <button class="accent full" :disabled="locking || (setup?.required && setup.setup_link_required && !setupToken)">{{ setup?.required ? '设置密码并进入' : upgradePassword ? '更新密码并登录' : '登录' }}</button>
      </form>
    </main>
  </div>
  <div v-else class="workspace" :data-mobile="mobilePane" :class="{ 'expanded-workspace':fullWorkspace&&view!=='control','inspector-closed': !sidebarOpen && view !== 'control', 'in-control': view === 'control', 'viewer-wide': view === 'control' && (publicFrame || interactiveWeb) && wideViewer }">
    <nav class="global-rail" aria-label="主导航"><span class="brand-mark"><Icon name="bot" :size="18"/></span><button class="rail-button" :class="{active:!fullWorkspace}" title="对话" aria-label="对话" :disabled="view==='control'" @click="fullWorkspace=false;returnToChat()"><Icon name="chat"/></button><button class="rail-button" :class="{active:fullWorkspace&&manageSection==='routines'&&inspectorTab==='manage'}" title="定时例程" aria-label="定时例程" :disabled="view==='control'||!currentBot" @click="openWorkspace('manage');manageSection='routines'"><Icon name="repeat"/></button><button class="rail-button" :class="{active:fullWorkspace&&inspectorTab==='files'}" title="文件" aria-label="文件" :disabled="view==='control'||!currentBot" @click="openWorkspace('files')"><Icon name="folder"/></button><div class="rail-bottom"><button v-if="auth.settings" class="rail-button" title="应用设置" aria-label="应用设置" :disabled="view==='control'" @click="appSettings=true"><Icon name="sliders"/></button><button class="rail-account" aria-label="退出登录" title="退出登录" @click="logout">F</button></div></nav>
    <aside class="bot-sidebar" aria-label="Bot 列表">
      <header class="sidebar-head"><strong id="sidebar-title" tabindex="-1">BotHub</strong><button v-if="isNarrow" class="icon-button" type="button" aria-label="关闭 Bot 列表" @click="mobilePane = 'chat'"><Icon name="close" /></button><Icon v-else name="chevron-down" :size="14"/></header>
      <div class="sidebar-tools">
        <div class="bot-search"><Icon name="search" :size="14" /><input v-model="search" type="search" placeholder="搜索 Bot" aria-label="搜索 Bot"><kbd class="desktop-only">Ctrl K</kbd></div>
        <div class="sidebar-section-title"><span>我的 Bot</span><button class="new-bot" type="button" aria-label="新建 Bot" :disabled="view === 'control' || locking" @click="showBotDialog()"><Icon name="plus" :size="14"/>新建</button></div>
      </div>
      <nav class="bot-list" aria-label="选择 Bot">
        <button v-for="bot in filteredBots" :key="bot.id" class="bot-row" type="button" aria-haspopup="menu" :aria-current="bot.id === activeBot ? 'true' : undefined" :disabled="view === 'control' || locking" @click="e=>{if(botMenu.click(e))selectBot(bot.id)}" @contextmenu="botMenu.open($event,botActions(bot),'Bot 操作',bot)" @keydown="botMenu.keyboard($event,botActions(bot),'Bot 操作',bot)" @pointerdown="botMenu.start($event,botActions(bot),'Bot 操作',bot)" @pointermove="botMenu.move" @pointerup="botMenu.cancel" @pointercancel="botMenu.cancel">
          <BotAvatar :id="bot.id" :appearance="bot.appearance" :state="bot.task?.state" />
          <span class="bot-row-copy"><span class="bot-row-head"><strong>{{ bot.name }}</strong><time v-if="bot.last_message_at" :datetime="bot.last_message_at">{{ sidebarTime(bot.last_message_at) }}</time></span><span class="bot-snippet">{{ ['running', 'waiting_user', 'manual', 'pausing'].includes(bot.task?.state) ? state(bot.task) : bot.preview || bot.role || '还没有消息' }}<template v-if="bot.queued"> · {{ bot.queued }} 排队</template></span></span>
          <Icon v-if="bot.pinned" class="bot-pin" name="pin" :size="10"/><span v-else-if="busyBot(bot)" class="bot-activity-dot"/>
        </button>
        <div v-if="search.trim() && !filteredBots.length" class="sidebar-empty"><p>未找到匹配的 Bot</p><button class="text-button" type="button" @click="search = ''">清除搜索</button></div>
      </nav>
      <div class="capacity-block"><span><Icon name="sparkle" :size="14"/>后台任务</span><small>{{activeCount}} / 3</small><progress :value="activeCount" max="3" aria-label="活动任务数量"/></div>
      <footer class="sidebar-foot" :title="updated ? `上次同步 ${updated}` : ''"><span class="dot" :class="{ online: status === '已连接' && !syncError }"></span><span>{{ syncError ? '同步异常' : '本机工作区' }}</span><button class="icon-button" type="button" title="已删除的 Bot" aria-label="已删除的 Bot" @click="showRemoved"><Icon name="more" :size="15" /></button></footer>
    </aside>

    <main class="chat-pane">
      <header class="chat-head">
        <button class="icon-button mobile-only" type="button" aria-label="返回 Bot 列表" title="Bot 列表" :disabled="view === 'control' || locking" @click="mobilePane = 'list'"><Icon name="list" /></button>
        <BotAvatar v-if="currentBot" :id="currentBot.id" :appearance="currentBot.appearance" :state="activeTask?.state" />
        <div class="chat-heading"><h1 id="chat-title" tabindex="-1">{{ currentBot?.name || 'BotHub' }}</h1><span v-if="currentBot" class="chat-context" :class="{ attention: needsAttention }">{{ botStatus || 'Bot 对话' }}</span></div>
        <div class="chat-head-actions">
          <span v-if="botStatus" class="badge" :data-state="activeTask?.state">{{botStatus}}</span>
          <button v-if="view === 'control'" class="text-button mobile-only" type="button" @click="mobilePane = 'inspector'">返回接管</button>
          <button v-else-if="currentBot" class="header-inspector" type="button" aria-label="Bot 工作区" aria-controls="bot-inspector" :aria-expanded="inspectorVisible" @click="toggleInspector"><Icon name="panel" :size="17" /> 工作区</button>
          <button v-if="currentBot&&view!=='control'" class="icon-button" type="button" aria-label="Bot 更多操作" @click="botMenu.open($event,botActions(currentBot),'Bot 操作',currentBot)"><Icon name="more" :size="16"/></button>
        </div>
      </header>
      <div v-if="syncError || status === '正在重连'" class="chat-connection" role="status">{{ syncError || '实时连接已断开，正在重连。' }} <button v-if="syncError" class="text-button" type="button" @click="sync()">重试</button></div>
      <div v-if="needsAttention && activeTask.notice && view !== 'control'" class="attention-bar"><span><strong>{{ currentBot?.name }}</strong><small>{{ activeTask.notice }}</small></span><button type="button" :disabled="locking" @click="handleAttention">{{ attentionAction }} <Icon name="screen" :size="16" /></button></div>
      <ChatPanel v-if="currentBot" :key="currentBot.id" :bot="currentBot" :draft="drafts[currentBot.id] || ''" :submission="submissions[currentBot.id]" :conversation="conversation" :workspace="workspace" :session="auth" :api="api" :task-state="state" :visible="chatVisible" :controls-active="view !== 'control' && !locking" @update:draft="updateDraft(currentBot.id, $event)" @send="sendMessage(currentBot.id)" @refresh="sync" @resend="value=>{updateDraft(currentBot.id,value);sendMessage(currentBot.id)}" @retry-send="sendMessage(currentBot.id, true)" @abandon-send="abandonSend(currentBot.id)" @task="openChatTask" @takeover="action('takeover', $event)" @settings="appSettings = true" />
      <div v-else-if="!syncError" class="no-bots"><Icon name="bot" :size="40"/><h2>新建 Bot</h2><button class="accent" @click="showBotDialog()"><Icon name="plus" :size="14"/>新建 Bot</button></div>
      <p v-if="message && view === 'dashboard'" role="alert" class="error chat-error">{{ message }}</p>
    </main>

    <aside v-if="currentBot" id="bot-inspector" class="inspector" aria-label="Bot 工作区">
      <header class="inspector-head">
        <button class="icon-button mobile-only" type="button" aria-label="返回对话" @click="returnToChat"><Icon name="back" /></button>
        <div class="inspector-heading"><h2 id="workspace-title" tabindex="-1">{{ view === 'control' ? '人工接管' : fullWorkspace?currentBot.name+' · '+inspectorTabs.find(t=>t.id===inspectorTab)?.name:'工作区' }}</h2></div>
        <button v-if="view!=='control'" class="icon-button desktop-only" type="button" :title="fullWorkspace?'缩小工作区':'展开工作区'" :aria-label="fullWorkspace?'缩小工作区':'展开工作区'" @click="fullWorkspace=!fullWorkspace"><Icon name="expand" :size="15"/></button>
        <button v-if="view !== 'control'" class="icon-button desktop-only" type="button" title="收起工作区" aria-label="收起工作区" @click="returnToChat"><Icon name="close" /></button>
      </header>
      <nav v-if="view !== 'control'" class="inspector-tabs" aria-label="工作区分区">
        <button v-for="tab in inspectorTabs" :key="tab.id" :data-tab="tab.id" type="button" :aria-pressed="inspectorTab === tab.id && view === 'dashboard'" :disabled="locking" @click="home(tab.id)"><Icon :name="tab.icon" :size="16" />{{ tab.name }}</button>
      </nav>
      <div ref="inspectorContent" class="inspector-content" :key="view === 'control' ? 'control' : `work-${currentBot.id}`">
      <ScreenPreview v-if="view !== 'control'" v-show="view === 'dashboard' && inspectorTab === 'screen'" :bot="currentBot" :workspace="workspace" :error="workspaceError" :locked="locking" :opening="openingReview" :login-url="auth.browser_login_url" :enabled="inspectorVisible && view === 'dashboard' && inspectorTab === 'screen'" @task="openTask" @takeover="action('takeover', $event)" @release="action('release', $event)" @clear="action('clear', $event)" @login="openLoginSession" @restore="restoreWorkspace" />
      <WorkspaceFiles v-if="view !== 'control'" v-show="view === 'dashboard' && inspectorTab === 'files'" :bot="currentBot" :api="api" :csrf="auth.csrf" :drafts="fileDrafts" :active="inspectorVisible && view === 'dashboard' && inspectorTab === 'files'" />
      <div v-if="manageMounted && view !== 'control'" v-show="view === 'dashboard' && inspectorTab === 'manage'" class="manage-panels">
        <nav class="manage-nav" aria-label="Bot 管理"><BotAvatar :id="currentBot.id" :appearance="currentBot.appearance" :state="activeTask?.state"/><strong>{{currentBot.name}}</strong><button :aria-pressed="manageSection==='profile'" @click="manageSection='profile'"><Icon name="bot" :size="15"/>Bot 资料</button><button :aria-pressed="manageSection==='preferences'" @click="manageSection='preferences'"><Icon name="sparkle" :size="15"/>长期偏好</button><button :aria-pressed="manageSection==='routines'" @click="manageSection='routines'"><Icon name="repeat" :size="15"/>定时例程</button></nav>
        <div class="manage-body"><section v-show="manageSection==='profile'" class="panel bot-profile"><div class="profile-heading"><h3>Bot 资料</h3><button type="button" @click="showBotDialog(true)">外观设置</button></div><form @submit.prevent="saveProfile"><label for="profile-name">名称</label><input id="profile-name" v-model="profileName" maxlength="40" required><label for="profile-role">分工</label><textarea id="profile-role" v-model="profileRole" maxlength="500" rows="3"/><p class="muted small">分工会发送给模型，不影响工具权限。</p><footer><span role="status">{{profileNotice}}</span><button class="accent" :disabled="profileBusy">保存设置</button></footer></form></section>
        <BotRoutines v-if="manageSection==='routines'" :key="currentBot.id" :bot="currentBot" :session="auth" :api="api" @task="openTask" />
        <BotPreferences v-if="manageSection==='preferences'" :key="currentBot.id" :bot="currentBot" :api="api" @task="openTask" /></div>
      </div>
      <div v-if="view === 'detail'" class="task-inspector">
        <button class="quiet back" type="button" :disabled="locking" @click="home('screen')"><Icon name="back" :size="16" /> 返回工作区</button>
       <p v-if="!task && message" role="alert" class="error">{{ message }} <button @click="message = ''; sync()">重试</button></p>
       <p v-else-if="!task" class="muted">正在读取任务…</p>
      <template v-else>
        <section class="panel detail"><span class="badge" :data-state="task.state">{{ state(task) }}</span><h1>{{ task.goal }}</h1><p class="muted">{{ task.message }}</p><p v-if="message" role="alert" class="error">{{ message }}</p><footer>
             <button v-if="primary" class="accent" :disabled="locking" @click="action('takeover')">{{ task.state === 'manual' ? '重新认领控制权' : task.kind === 'desktop' ? '接管编辑器' : '接管页面' }}</button>
              <button v-if="!loginRead && task.allowed_actions.includes('release')" :disabled="locking" @click="action('release')">{{ releaseLabel(task) }}</button>
             <button v-if="task.allowed_actions.includes('cancel')" :disabled="locking" @click="action('cancel')">取消任务</button>
         </footer></section>
           <section v-if="task.reply" class="panel diagnostics"><h2>{{ task.authorized_source_url ? '本次授权的只读交付' : 'Bot 回复' }}</h2><p class="preserve digest">{{ task.reply }}</p><a v-if="task.authorized_source_url?.startsWith('https://')" :href="task.authorized_source_url" target="_blank" rel="noreferrer">打开原网页 ↗</a><ScreenshotAttachment v-if="task.screenshot" :screenshot="task.screenshot" :bot-id="task.bot_id" :task-id="task.id" /></section>
             <section v-if="task.browse_artifact_url?.startsWith('https://')" class="panel diagnostics"><h2>{{ task.browse_evidence ? '网页摘录' : '页面打开记录' }}</h2><a class="digest" :href="task.browse_artifact_url" target="_blank" rel="noreferrer">{{ task.browse_artifact_url }}</a><p v-if="task.browse_evidence" class="muted small browse-evidence">核对摘录：{{ task.browse_evidence }}</p><p v-else class="muted small">仅记录页面打开，未核对正文。</p></section>
         <section v-if="task.work_patch" class="panel diagnostics">
           <h2>工作区补丁</h2><p class="muted">{{ task.work_patch.path }} · 未修改源文件、未运行测试</p>
           <template v-if="task.work_patch.diff"><p class="digest">原文件 SHA-256：<code>{{ task.work_patch.input_sha256 }}</code></p><a :href="`/api/tasks/${task.id}/patch`" download>下载补丁</a><pre class="patch-preview">{{ task.work_patch.diff }}</pre></template>
         </section>
         <TaskTools v-if="task.state === 'succeeded' && !task.authorized_read && ['chat', 'chat_browse'].includes(task.kind)" :key="task.id" :task="task" :session="auth" :bots="bots" :api="api" @task="openTask" />
          <LessonReplay v-if="task.lesson" :key="`lesson-${task.id}`" :task="task" :enabled="auth.chat_open" :api="api" @task="openTask" />
         <section v-if="task.note_sha256" class="panel diagnostics"><h2>隔离编辑器产物</h2><a :href="`/api/tasks/${task.id}/note`" download>下载编辑后的文本</a><p class="digest">SHA-256：<code>{{ task.note_sha256 }}</code></p></section>
         <details class="panel events"><summary>最近事件</summary><ol><li v-for="event in [...task.recent_events].reverse()" :key="event.id"><time>{{ new Date(event.time).toLocaleTimeString('zh-CN') }}</time><span>{{ event.message }}</span></li></ol></details>
      </template>
     </div>
     <div v-if="view === 'control'" class="viewer">
         <div class="view-head"><button v-if="(publicFrame || interactiveWeb) && !isNarrow" class="text-button browser-layout-toggle" type="button" :aria-pressed="wideViewer" @click="cancelGesture(); wideViewer = !wideViewer">{{ wideViewer ? '返回对话' : '全屏浏览器' }}</button><strong role="status">{{ controllable && interactiveWeb ? '由你控制 · Bot 已暂停' : controllable && task?.kind === 'lesson' ? '公开浏览示教' : controlState }}</strong><button type="button" class="text-button" :aria-expanded="textControls" @click="textControls=!textControls">输入文字</button><button class="text-button" type="button" :aria-expanded="moreControls" @click="moreControls=!moreControls">更多</button><template v-if="!socketActive"><button class="reconnect-button" type="button" @click="connect">重连</button><button type="button" class="text-button" :disabled="locking" @click="closeViewer">返回工作区</button></template></div>
        <nav v-if="pages.length" class="workspace-tabs" aria-label="切换接管页面"><span v-for="p in pages" :key="p.id"><button type="button" :title="p.url || p.title" :aria-pressed="p.id === pageID" :disabled="!controllable || teaching || locking" @click="switchPage(p.id)">{{ p.title || p.url }}</button><button v-if="p.shared_browser" type="button" :aria-label="`关闭标签 ${p.title || '浏览器页面'}`" :disabled="pages.length <= 1 || !controllable || teaching || locking" @click="closePage(p)">×</button></span></nav>
         <form v-if="interactiveWeb" class="browser-toolbar" @submit.prevent="navigateWeb">
           <div class="browser-buttons">
             <button type="button" title="后退" aria-label="后退" :disabled="!controllable || !!webState?.dialog" @click="send('back')">←</button>
             <button type="button" title="前进" aria-label="前进" :disabled="!controllable || !!webState?.dialog" @click="send('forward')">→</button>
             <button type="button" title="刷新" aria-label="刷新" :disabled="!controllable || !!webState?.dialog" @click="send('reload')">↻</button>
           </div>
           <div class="browser-address"><input v-model="address" aria-label="浏览器地址" inputmode="url" autocomplete="off" spellcheck="false" maxlength="2048" :disabled="!controllable || !!webState?.dialog" placeholder="https://"><button :disabled="!controllable || !!webState?.dialog">打开</button></div>
         </form>
         <p v-if="interactiveWeb" class="muted small workspace-address">当前站点：<strong>{{ browserHost || '未打开 HTTPS 页面' }}</strong>。{{ currentPage?.shared_browser ? '你与 Bot 操作同一页面；交还后 Bot 可使用此浏览器的登录状态。请勿在对话中发送密码。' : '登录、表单和浏览状态不会随交还传给 Bot。' }}</p>
         <div v-if="interactiveWeb && !loginRead && (moreControls||credentialCard)" class="credential-card panel">
           <button type="button" class="text-button" :aria-expanded="credentialCard" @click="credentialCard = !credentialCard; credentialUser = ''; credentialPassword = ''">{{ credentialCard ? '收起账号密码输入' : '输入账号或密码' }}</button>
           <template v-if="credentialCard">
             <p class="muted small">先在下方画面中点选网页输入框，再发送对应内容。请确认当前站点可信；不会写入聊天记录，但网页可读取输入内容，交还后 Bot 也可能看到页面或登录状态。</p>
             <div class="input-row"><label class="sr-only" for="control-username">账号</label><input id="control-username" v-model="credentialUser" autocomplete="off" placeholder="账号" maxlength="160"><button type="button" :disabled="!controllable || !credentialUser || !!webState?.dialog" @click="sendCredential('user')">发送账号</button></div>
             <div class="input-row"><label class="sr-only" for="control-password">密码</label><input id="control-password" v-model="credentialPassword" type="password" autocomplete="off" placeholder="密码" maxlength="160"><button type="button" :disabled="!controllable || !credentialPassword || !!webState?.dialog" @click="sendCredential('password')">发送密码</button></div>
           </template>
         </div>
         <p v-else-if="currentPage?.url" class="muted small workspace-address" :title="currentPage.url">{{ currentPage.url }}</p>
         <p v-if="task?.kind === 'profile'" class="muted small workspace-address">人工登录 · {{ task.site === auth.browser_login_url ? auth.browser_login_url : '旧版站点' }}。确认站点后再输入，勿把凭据发到对话。</p>
          <p v-if="loginRead" class="muted small workspace-address">原页面限制了访问，登录不一定能解决。若站点允许，请在 {{ auth.browser_login_url || '下方网页' }} 正常登录，不用自己找正文或复制；若遇到验证码或其他限制，请停止，不要绕过。授权后，只把下方目标的指定可见正文发给当前模型；不发送密码、Cookie 或画面。取消任务会停止尚未完成的读取，不能撤回已发送的内容。</p>
          <p v-if="loginRead" class="muted small workspace-address">授权读取：<strong>{{ loginRead }}</strong></p>
        <p v-if="switchingPage" role="status" class="muted small">正在切换页面…</p>
         <div class="screen"><p v-if="!hasFrame && !switchingPage" class="muted">等待画面…</p><canvas v-show="hasFrame && !switchingPage" ref="canvas" width="520" height="760" aria-label="当前接管画面" :tabindex="interactiveWeb ? 0 : undefined" @keydown="sendKey" @pointerdown.prevent="down" @pointermove.prevent="move" @pointerup.prevent="up" @pointercancel="cancelGesture" @lostpointercapture="cancelGesture" @wheel.prevent="wheel" /></div>
        <form v-if="interactiveWeb && webState?.dialog" class="browser-dialog panel" @submit.prevent="send('dialog_accept', { text: dialogText })">
          <strong>网页提示 · {{ browserHost || '当前页面' }}</strong><p>{{ webState.message }}</p>
          <input v-if="webState.dialog === 'prompt'" v-model="dialogText" aria-label="网页提示的输入" maxlength="160" autocomplete="off">
          <div class="control-row"><button v-if="webState.dialog !== 'alert'" type="button" @click="send('dialog_dismiss')">取消</button><button class="accent">确定</button></div>
        </form>
       <p v-if="controlHint" role="status" class="error hint">{{ controlHint }}</p>
       <LessonPanel v-if="task?.can_teach || task?.lesson" :task="task" :connected="controllable" :token="token" :api="api" @recording="value => { cancelGesture(); teaching = value }" @refresh="sync" />
       <div class="controls">
           <button v-if="moreControls&&(publicFrame || interactiveWeb) && controllable && !switchingPage" type="button" class="save-frame" @click="saveFrame">保存截图</button>
            <form v-if="textControls&&!readOnly(task)" class="input-row" @submit.prevent="sendText" @keydown.enter="(e) => { if (e.isComposing || e.keyCode === 229) e.preventDefault() }"><input v-model="typed" :type="loginRead || task?.kind === 'profile' ? 'password' : 'text'" aria-label="发送到页面的文字" placeholder="点选页面输入框后在此输入" autocomplete="off" maxlength="160"><button :disabled="!controllable || !typed || !!webState?.dialog">发送文字</button></form>
             <div v-if="moreControls&&!readOnly(task)" class="control-row"><button v-if="!interactiveWeb || !isNarrow" :aria-pressed="scrolling" @click="scrolling = !scrolling; cancelGesture()">{{ scrolling ? '手势：滚动' : '手势：点击 / 拖动' }}</button><button :disabled="!controllable || !!webState?.dialog" @click="send('enter')">回车</button><button v-if="interactiveWeb || loginRead || ['desktop', 'profile'].includes(task?.kind)" :disabled="!controllable || !!webState?.dialog" @click="send('backspace')">退格</button></div>
       </div>
      </div>
      </div>
      <footer v-if="view === 'control'" class="control-row handback">
        <template v-if="loginRead"><button :disabled="locking" @click="action('cancel')">取消任务</button><button class="accent authorize-login-read" :disabled="locking || !controllable" @click="action('authorize-login-read')">授权读取并继续任务</button></template>
        <template v-else><small class="muted">{{ savedReview === '000000000000000000000000000000000000000000000000' ? '你正在操作 Bot 的浏览器' : savedReview ? '复查不会重跑原任务' : '交还前 Bot 保持暂停' }}</small><button v-if="!savedReview && task" type="button" class="cancel-controlled-task" :disabled="locking" @click="action('cancel')">取消任务</button><button class="accent" :disabled="locking" @click="action('release')">{{ locking ? '处理中…' : savedReview === '000000000000000000000000000000000000000000000000' ? '交还 Bot' : savedReview ? '结束复查' : releaseLabel(task) }}</button></template>
      </footer>
    </aside>

    <dialog ref="botDialog" class="bot-dialog" aria-labelledby="bot-dialog-title" @cancel="event => { if (botSaving) event.preventDefault() }">
      <header class="section-header"><h2 id="bot-dialog-title">{{ editing ? 'Bot 设置' : '新建 Bot' }}</h2><button type="button" class="icon-button" aria-label="关闭" :disabled="botSaving" @click="botDialog.close()"><Icon name="close" /></button></header>
      <form class="bot-settings" @submit.prevent="saveBot">
        <AppearanceEditor v-model="appearance" :disabled="botSaving"/>
        <label for="bot-name">名称</label><input id="bot-name" v-model="botName" maxlength="40" placeholder="例如：研究助手" :disabled="botSaving" required>
        <label for="bot-role">分工</label><textarea id="bot-role" v-model="botRole" maxlength="500" rows="3" placeholder="例如：核对资料并附来源链接" :disabled="botSaving" />
        <p class="muted small role-note">分工会发送给模型，请勿填写密钥。</p>
        <p v-if="botError" role="alert" class="error">{{ botError }}</p><footer class="create-actions"><button type="button" :disabled="botSaving" @click="botDialog.close()">取消</button><button class="accent" :disabled="botSaving">{{ editing ? '保存设置' : '创建 Bot' }}</button></footer>
      </form>
    </dialog>
    <dialog ref="removedDialog" class="bot-dialog removed-bots" aria-label="已删除的 Bot"><header class="section-header"><h2>已删除的 Bot</h2><button class="icon-button" aria-label="关闭已删除列表" @click="removedDialog.close()"><Icon name="close"/></button></header><p class="muted small">历史与文件保留，例程已暂停。</p><p v-if="!removedBots.length" class="muted">没有已删除的 Bot。</p><div v-for="bot in removedBots" :key="bot.id" class="removed-bot"><BotAvatar :appearance="bot.appearance" static/><span>{{bot.name}}</span><button @click="restoreBot(bot)">恢复</button></div></dialog>
    <ContextMenu v-if="botMenu.menu.value" :menu="botMenu.menu.value" @close="botMenu.menu.value=null" @action="botMenuAction"/>
    <ConfirmDialog v-if="deleteTarget" title="删除 Bot" :text="`删除「${deleteTarget.name}」？历史和文件可从已删除列表恢复，定时例程将暂停。`" :busy="deleteBusy" :error="deleteError" @close="deleteTarget=null" @confirm="removeBot"/>
    <div v-if="toast" class="toast" role="status">{{toast}}</div>
    <nav class="mobile-nav" aria-label="移动导航"><button :aria-current="mobilePane==='list'?'page':undefined" :disabled="view==='control'" @click="mobilePane='list'"><Icon name="bot" :size="19"/>Bot</button><button :aria-current="mobilePane==='chat'?'page':undefined" @click="mobilePane='chat'"><Icon name="chat" :size="19"/>对话</button><button :aria-current="mobilePane==='inspector'?'page':undefined" :disabled="!currentBot" @click="sidebarOpen=true;mobilePane='inspector'"><Icon name="screen" :size="19"/>工作区</button><button v-if="auth.settings" aria-label="应用设置" @click="appSettings=true"><Icon name="sliders" :size="19"/>设置</button></nav>
    <ApplicationSettings v-if="appSettings && auth.settings" :api="api" :session="auth" @close="appSettings = false" @session="updateSession" @expired="signedOut" />
  </div>
</template>
