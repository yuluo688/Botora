<script setup lang="ts">
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  reactive,
  ref,
  watch,
} from 'vue'
import {
  archiveBot,
  createBot,
  getSession,
  getSetupStatus,
  listBots,
  listRemovedBots,
  loginSession,
  logoutSession,
  restoreBot as restoreBotApi,
  restoreWorkspacePages,
  sendChatMessage,
  setCsrfProvider,
  setupAdmin,
  startBrowserLogin,
  updateBot,
  updateBotUI,
} from '@/api'
import AuthScreen, { type AuthSubmitPayload } from '@/components/auth/AuthScreen.vue'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import BotFormDialog from '@/components/bot/BotFormDialog.vue'
import BotManagePanel from '@/components/bot/BotManagePanel.vue'
import RemovedBotsDialog from '@/components/bot/RemovedBotsDialog.vue'
import ChatPanel from '@/components/chat/ChatPanel.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import ContextMenu from '@/components/common/ContextMenu.vue'
import Icon from '@/components/common/Icon.vue'
import ToastNotification from '@/components/common/ToastNotification.vue'
import BotSidebar from '@/components/layout/BotSidebar.vue'
import GlobalRail from '@/components/layout/GlobalRail.vue'
import MobileNav from '@/components/layout/MobileNav.vue'
import ApplicationSettings from '@/components/settings/ApplicationSettings.vue'
import TaskDetailView from '@/components/task/TaskDetail.vue'
import RemoteViewer from '@/components/workspace/RemoteViewer.vue'
import ScreenPreview, { type ScreenEntry } from '@/components/workspace/ScreenPreview.vue'
import WorkspaceFiles from '@/components/workspace/WorkspaceFiles.vue'
import {
  ATTENTION_STATES,
  BUSY_BOT_STATES,
  LIVE_WORKSPACE_REVISION,
} from '@/constants/taskStates'
import { useBrowserControl, type ControlActionKind } from '@/composables/useBrowserControl'
import { useContextMenu } from '@/composables/useContextMenu'
import { useEventSync } from '@/composables/useEventSync'
import { useMediaQuery } from '@/composables/useMediaQuery'
import { useToast } from '@/composables/useToast'
import { normalizeAppearance } from '@/utils/avatarSvg'
import {
  formatErrorMessage,
  formatTaskState,
  releaseButtonLabel,
} from '@/utils/format'
import {
  ApiError,
  type Bot,
  type ContextMenuItem,
  type CreateBotPayload,
  type MessageSubmissionState,
  type NormalizedBotAppearance,
  type SessionInfo,
  type SetupStatus,
  type Task,
  type WorkspaceDraft,
  type WorkspaceRestore,
} from '@/types'

type InspectorTabId = 'screen' | 'files' | 'manage'

const inspectorTabs = [
  { id: 'screen', name: '画面', icon: 'screen' },
  { id: 'files', name: '文件', icon: 'folder' },
  { id: 'manage', name: '管理', icon: 'sliders' },
] as const

const auth = ref<SessionInfo | null>(null)
setCsrfProvider(() => auth.value?.csrf)

const pending = ref(true)
const message = ref('')
const setup = ref<SetupStatus | null>(null)
const upgradePassword = ref(false)
const appSettings = ref(false)
const authScreen = ref<InstanceType<typeof AuthScreen> | null>(null)

let setupToken =
  typeof location !== 'undefined'
    ? new URLSearchParams(location.hash.slice(1)).get('setup') || ''
    : ''
if (setupToken && typeof history !== 'undefined') {
  history.replaceState(history.state, '', location.pathname + location.search)
}

const activeBot = ref('b1')
const selected = ref('')
const view = ref<'dashboard' | 'detail' | 'control'>('dashboard')
const inspectorTab = ref<InspectorTabId>('screen')
const manageMounted = ref(false)
const fullWorkspace = ref(false)
const manageSection = ref<'profile' | 'preferences' | 'routines'>('profile')

const drafts = ref<Record<string, string>>({})
const submissions = ref<Record<string, MessageSubmissionState>>({})
const fileDrafts = ref<Record<string, WorkspaceDraft>>({})

const search = ref('')
const mobilePane = ref<'list' | 'chat' | 'inspector'>('chat')
const sidebarOpen = ref(true)
const isNarrow = useMediaQuery('(max-width: 850px)')
const inspectorContent = ref<HTMLDivElement | null>(null)

const botDialog = ref<InstanceType<typeof BotFormDialog> | null>(null)
const removedDialog = ref<InstanceType<typeof RemovedBotsDialog> | null>(null)
const editing = ref(false)
const botName = ref('')
const botRole = ref('')
const appearance = ref<NormalizedBotAppearance>(normalizeAppearance())
const botError = ref('')
const botSaving = ref(false)

const removedBots = ref<Bot[]>([])
const deleteTarget = ref<Bot | null>(null)
const deleteBusy = ref(false)
const deleteError = ref('')
const workspaceError = ref('')

const botMenu = useContextMenu<Bot>()
const { toast, showToast: notify } = useToast(3000)

let sessionCycle = 0
let botRequest: CreateBotPayload | null = null
const loginRequests = new Map<string, string>()

const syncState = useEventSync({
  auth,
  activeBot,
  selectedTaskId: selected,
  view,
  getSavedReview: () => control.savedReview,
  inspectorTab,
  manageMounted,
  onUnauthorized: signedOut,
  onTaskError: (msg) => {
    message.value = msg
  },
  onCloseViewer: () => control.closeViewer(),
})

const { bots, conversation, workspace, task, status, updated, syncError, selection, bumpSelection, sync, scheduleSync, startEvents, resetSyncState } =
  syncState

const control = reactive(
  useBrowserControl({
    activeBot,
    selectedTaskId: selected,
    task,
    workspace,
    view,
    inspectorTab,
    mobilePane,
    sidebarOpen,
    isNarrow,
    selection,
    bumpSelection,
    sync,
    scheduleSync,
    notifyMessage: (msg) => {
      message.value = msg
    },
    onWorkspaceError: (msg) => {
      workspaceError.value = msg
    },
  }),
)

const currentBot = computed(() => bots.value.find((b) => b.id === activeBot.value))

const inspectorVisible = computed(() =>
  isNarrow.value ? mobilePane.value === 'inspector' : sidebarOpen.value || view.value === 'control',
)

const chatVisible = computed(() =>
  isNarrow.value
    ? mobilePane.value === 'chat'
    : !(view.value === 'control' && (control.publicFrame || control.interactiveWeb) && control.wideViewer),
)

const filteredBots = computed(() => {
  const needle = search.value.trim().toLowerCase()
  return [...bots.value]
    .filter((b) =>
      !needle ||
      [b.name, b.role, b.preview].some((s) => s?.toLowerCase().includes(needle)),
    )
    .sort(
      (a, b) =>
        Number(b.pinned) - Number(a.pinned) ||
        (b.last_message_at || '').localeCompare(a.last_message_at || ''),
    )
})

const activeTask = computed(() => workspace.value?.task ?? currentBot.value?.task)
const needsAttention = computed(() =>
  ATTENTION_STATES.has(activeTask.value?.state ?? ''),
)
const attentionAction = computed(() =>
  workspace.value?.can_takeover && workspace.value?.task?.id === activeTask.value?.id
    ? workspace.value.login_read_url
      ? '接管并登录'
      : activeTask.value?.state === 'manual'
        ? '重新接管 Bot'
        : '接管 Bot'
    : activeTask.value?.state === 'manual'
      ? '查看接管状态'
      : '查看画面',
)
const botStatus = computed(() =>
  [
    ['running', 'pausing', 'waiting_user', 'manual'].includes(activeTask.value?.state ?? '')
      ? formatTaskState(activeTask.value)
      : '',
    currentBot.value?.queued ? `${currentBot.value.queued} 项排队` : '',
  ]
    .filter(Boolean)
    .join(' · '),
)

const isBusyBot = (bot?: Bot): boolean =>
  (bot?.queued ?? 0) > 0 || BUSY_BOT_STATES.has(bot?.task?.state ?? '')

function hasUnsavedWork(): boolean {
  return (
    Object.values(fileDrafts.value).some(
      (draft) => draft.text !== draft.original || Boolean(draft.name),
    ) ||
    Object.values(submissions.value).some((item) => item.busy || Boolean(item.error))
  )
}

function fileDraftBeforeUnload(event: BeforeUnloadEvent): void {
  if (hasUnsavedWork()) {
    event.preventDefault()
    event.returnValue = ''
  }
}

function botActions(bot: Bot): ContextMenuItem[] {
  return [
    { id: 'pin', label: bot.pinned ? '取消置顶' : '置顶', icon: 'pin' },
    { id: 'rename', label: '重命名', icon: 'rename' },
    { separator: true },
    { id: 'workspace', label: '打开工作区', icon: 'workspace' },
    { id: 'settings', label: 'Bot 设置', icon: 'settings' },
    { id: 'routines', label: '定时例程', icon: 'routines' },
    { separator: true },
    {
      id: 'delete',
      label: '删除 Bot',
      icon: 'delete',
      danger: true,
      disabled: isBusyBot(bot) || view.value === 'control',
      hint: isBusyBot(bot) ? '工作中' : '',
    },
  ]
}

async function handleBotMenuAction(id: string): Promise<void> {
  const bot = botMenu.menu.value?.data
  if (!bot) return
  try {
    if (id === 'pin') {
      const saved = await updateBotUI(bot.id, { pinned: !bot.pinned })
      Object.assign(bot, saved)
      return
    }
    if (id === 'delete') {
      deleteTarget.value = bot
      deleteError.value = ''
      return
    }
    selectBot(bot.id)
    if (id === 'rename') {
      showBotDialog(true)
      return
    }
    if (id === 'settings') {
      openWorkspace('manage')
      manageSection.value = 'profile'
    } else if (id === 'workspace') {
      openWorkspace('files')
    } else if (id === 'routines') {
      openWorkspace('manage')
      manageSection.value = 'routines'
    }
  } catch (err) {
    notify(formatErrorMessage(err))
  }
}

async function removeBot(): Promise<void> {
  if (!deleteTarget.value) return
  deleteBusy.value = true
  deleteError.value = ''
  try {
    const id = deleteTarget.value.id
    await archiveBot(id)
    bots.value = bots.value.filter((b) => b.id !== id)
    if (id === activeBot.value) {
      activeBot.value = bots.value[0]?.id || ''
      conversation.value = null
      workspace.value = null
      selected.value = ''
      task.value = null
      view.value = 'dashboard'
      bumpSelection()
    }
    deleteTarget.value = null
    notify('Bot 已移至已删除，可从左下角恢复')
    void sync()
  } catch (err) {
    deleteError.value = formatErrorMessage(err)
  } finally {
    deleteBusy.value = false
  }
}

async function showRemoved(): Promise<void> {
  try {
    removedBots.value = await listRemovedBots()
    removedDialog.value?.showModal()
  } catch (err) {
    notify(formatErrorMessage(err))
  }
}

async function restoreBot(bot: Bot): Promise<void> {
  try {
    await restoreBotApi(bot.id)
    removedBots.value = removedBots.value.filter((b) => b.id !== bot.id)
    bots.value = await listBots()
    selectBot(bot.id)
    notify('已恢复 Bot')
  } catch (err) {
    notify(formatErrorMessage(err))
  }
}

function openWorkspace(tab: InspectorTabId): void {
  if (view.value === 'control') return
  home(tab)
  fullWorkspace.value = tab !== 'screen'
  sidebarOpen.value = true
  mobilePane.value = 'inspector'
}

function globalShortcut(event: KeyboardEvent): void {
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k' && auth.value) {
    event.preventDefault()
    if (isNarrow.value) mobilePane.value = 'list'
    void nextTick(() =>
      document.querySelector<HTMLInputElement>('.bot-search input')?.focus(),
    )
  }
}

watch([view, inspectorTab, activeBot, selected], () => {
  if (inspectorContent.value) inspectorContent.value.scrollTop = 0
}, { flush: 'post' })

watch(mobilePane, (pane) => {
  if (!isNarrow.value) return
  const targetId = {
    list: 'sidebar-title',
    chat: 'chat-title',
    inspector: 'workspace-title',
  }[pane]
  document.getElementById(targetId)?.focus({ preventScroll: true })
}, { flush: 'post' })

async function handleLogin(payload: AuthSubmitPayload): Promise<void> {
  if (control.locking) return
  control.locking = true
  message.value = ''
  try {
    const first = Boolean(setup.value?.required)
    if ((first || upgradePassword.value) && payload.newPassword !== payload.confirmPassword) {
      throw new Error('两次输入的密码不一致')
    }
    const nextAuth = first
      ? await setupAdmin({
          password: payload.newPassword,
          confirm_password: payload.confirmPassword,
          setup_token: setupToken,
        })
      : upgradePassword.value
        ? await loginSession({
            password: payload.password,
            new_password: payload.newPassword,
            confirm_password: payload.confirmPassword,
          })
        : await loginSession({ password: payload.password })

    auth.value = nextAuth
    authScreen.value?.clearInputs()
    upgradePassword.value = false
    setupToken = ''
    setup.value = {
      required: false,
      password_minimum: nextAuth.password_minimum,
      setup_link_required: false,
    }
    startEvents()
    if (first && nextAuth.settings && !nextAuth.chat) appSettings.value = true
  } catch (err) {
    if (err instanceof ApiError) {
      if (err.code === 'password_upgrade_required') upgradePassword.value = true
      if (err.code === 'already_initialized' && setup.value) {
        setup.value.required = false
        authScreen.value?.clearInputs()
      }
    }
    message.value = formatErrorMessage(err)
  } finally {
    control.locking = false
  }
}

function updateSession(session: SessionInfo): void {
  const rotated = auth.value?.csrf !== session.csrf
  auth.value = session
  if (rotated) startEvents()
  else scheduleSync()
}

function signedOut(): void {
  control.stopControl()
  resetSyncState()
  auth.value = null
  selected.value = ''
  sessionCycle += 1
  view.value = 'dashboard'
  activeBot.value = 'b1'
  workspaceError.value = ''
  drafts.value = {}
  fileDrafts.value = {}
  submissions.value = {}
  message.value = ''
  botDialog.value?.close()
  botRequest = null
  search.value = ''
  mobilePane.value = 'chat'
  sidebarOpen.value = false
  inspectorTab.value = 'screen'
  manageMounted.value = false
  loginRequests.clear()
  appSettings.value = false
}

async function logout(): Promise<void> {
  if (
    Object.values(fileDrafts.value).some(
      (draft) => draft.text !== draft.original || Boolean(draft.name),
    ) &&
    !window.confirm('有未保存的文件编辑草稿。退出登录会丢弃草稿，确定退出吗？')
  ) {
    return
  }
  if (
    Object.values(submissions.value).some((item) => item.busy || Boolean(item.error)) &&
    !window.confirm('有发送结果尚未确认的消息。退出后无法继续以相同请求确认，可能导致重复执行，确定退出吗？')
  ) {
    return
  }
  try {
    await logoutSession()
    signedOut()
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) signedOut()
    else message.value = formatErrorMessage(err)
  }
}

function updateDraft(bot: string, value: string): void {
  drafts.value[bot] = value
}

async function sendMessage(bot: string, retry = false): Promise<void> {
  const previous = submissions.value[bot]
  const draft = retry ? previous?.sentDraft : (drafts.value[bot] ?? '')
  const trimmed = draft?.trim()
  const cycle = sessionCycle

  if (
    !trimmed ||
    previous?.busy ||
    !auth.value ||
    !(auth.value.chat || auth.value.chat_open) ||
    (retry ? !previous?.error : Boolean(previous?.error))
  ) {
    return
  }

  const request =
    retry && previous?.request
      ? previous.request
      : { text: trimmed, client_request_id: crypto.randomUUID() }

  submissions.value[bot] = {
    request,
    sentDraft: draft,
    busy: true,
    error: '',
    accepted: previous?.accepted || '',
  }

  try {
    const sent = await sendChatMessage(bot, request)
    if (cycle !== sessionCycle) return
    if (drafts.value[bot] === draft) drafts.value[bot] = ''
    submissions.value[bot] = { accepted: sent.id }
    void sync()
  } catch (err) {
    if (cycle !== sessionCycle) return
    if (err instanceof ApiError && err.status === 401) {
      signedOut()
      return
    }
    submissions.value[bot].error = formatErrorMessage(err, '网络或服务暂时不可用。')
  } finally {
    if (cycle === sessionCycle && submissions.value[bot]) {
      submissions.value[bot].busy = false
    }
  }
}

function abandonSend(bot: string): void {
  const entry = submissions.value[bot]
  if (!entry?.error) return
  if (
    !window.confirm('这条消息可能已经提交，放弃确认后再次发送可能重复执行。确定放弃确认吗？')
  ) {
    return
  }
  submissions.value[bot] = { accepted: entry.accepted || '' }
}

function openTask(entry: Partial<Task> & { id: string }): void {
  if (view.value === 'control' || control.locking) return
  if (entry.bot_id && entry.bot_id !== activeBot.value) {
    selectBot(entry.bot_id)
    inspectorTab.value = 'screen'
  }
  bumpSelection()
  selected.value = entry.id
  task.value = null
  message.value = ''
  view.value = 'detail'
  mobilePane.value = 'inspector'
  sidebarOpen.value = true
  void sync()
}

function selectBot(id: string): void {
  if (view.value === 'control' || control.locking) return
  mobilePane.value = 'chat'
  fullWorkspace.value = false
  if (activeBot.value === id) return
  bumpSelection()
  activeBot.value = id
  conversation.value = null
  workspace.value = null
  workspaceError.value = ''
  message.value = ''
  task.value = null
  selected.value = ''
  view.value = 'dashboard'
  inspectorTab.value = 'screen'
  manageMounted.value = false
  void sync()
}

function home(tab: InspectorTabId = inspectorTab.value): void {
  if (control.locking || view.value === 'control') return
  inspectorTab.value = tab
  fullWorkspace.value = tab !== 'screen'
  if (tab === 'manage') manageMounted.value = true
  if (view.value !== 'detail') return
  bumpSelection()
  selected.value = ''
  task.value = null
  message.value = ''
  view.value = 'dashboard'
  void sync()
}

function showScreen(): void {
  home('screen')
  sidebarOpen.value = true
  mobilePane.value = 'inspector'
}

function handleAttention(): void {
  showScreen()
  if (workspace.value?.can_takeover && workspace.value?.task?.id === activeTask.value?.id) {
    void action('takeover', workspace.value.task)
  }
}

function returnToChat(): void {
  mobilePane.value = 'chat'
  fullWorkspace.value = false
  if (!isNarrow.value) sidebarOpen.value = false
}

function toggleInspector(): void {
  if (inspectorVisible.value) returnToChat()
  else {
    sidebarOpen.value = true
    mobilePane.value = 'inspector'
  }
}

function showBotDialog(edit = false): void {
  if (edit && !currentBot.value) return
  editing.value = edit
  botName.value = edit && currentBot.value ? currentBot.value.name : ''
  botRole.value = edit && currentBot.value ? currentBot.value.role : ''
  botError.value = ''
  appearance.value = normalizeAppearance(
    edit && currentBot.value ? currentBot.value.appearance : {},
  )
  botDialog.value?.showModal()
}

async function saveBot(): Promise<void> {
  if (botSaving.value || !botName.value.trim()) return
  const payload = {
    name: botName.value.trim(),
    role: botRole.value.trim(),
    appearance: normalizeAppearance(appearance.value),
  }
  const session = auth.value
  const edit = editing.value
  botSaving.value = true
  botError.value = ''

  try {
    if (
      !edit &&
      (!botRequest ||
        botRequest.name !== payload.name ||
        botRequest.role !== payload.role ||
        JSON.stringify(botRequest.appearance) !== JSON.stringify(payload.appearance))
    ) {
      botRequest = { ...payload, client_request_id: crypto.randomUUID() }
    }
    const bot = edit
      ? await updateBot(activeBot.value, payload)
      : await createBot(botRequest!)
    if (auth.value !== session) return
    if (!edit) {
      botRequest = null
      search.value = ''
      bots.value = [...bots.value.filter((b) => b.id !== bot.id), bot]
      selectBot(bot.id)
    } else {
      bots.value = bots.value.map((b) => (b.id === bot.id ? { ...b, ...bot } : b))
      bumpSelection()
      void sync()
    }
    botDialog.value?.close()
  } catch (err) {
    botError.value = formatErrorMessage(err)
  } finally {
    botSaving.value = false
  }
}

async function action(kind: ControlActionKind, entry?: ScreenEntry): Promise<void> {
  await control.runAction(kind, entry)
}

async function restoreWorkspace(candidates: WorkspaceRestore): Promise<void> {
  if (
    control.locking ||
    !candidates?.revision ||
    !window.confirm('重新访问列出的站点？这会向网站发送请求；未保存的表单、历史和页面状态不能恢复。')
  ) {
    return
  }
  control.locking = true
  workspaceError.value = ''
  const marker = selection.value
  const bot = activeBot.value
  try {
    await restoreWorkspacePages(bot, candidates.revision)
  } catch (err) {
    if (marker === selection.value) workspaceError.value = formatErrorMessage(err)
  } finally {
    control.locking = false
    void sync()
  }
}

function openChatTask(entry: { id: string; bot_id?: string }): void {
  if (
    entry.id === workspace.value?.task?.id &&
    workspace.value?.login_read_url &&
    workspace.value?.can_takeover
  ) {
    showScreen()
    void action('takeover', workspace.value.task)
  } else {
    openTask(entry)
  }
}

async function openLoginSession(): Promise<void> {
  if (control.locking || !auth.value?.browser_login_url || !currentBot.value) return
  const bot = activeBot.value
  const session = auth.value
  const key = loginRequests.get(bot) || crypto.randomUUID()
  loginRequests.set(bot, key)
  control.locking = true
  workspaceError.value = ''

  let created: Task | undefined
  try {
    created = await startBrowserLogin(bot, key)
    loginRequests.delete(bot)
  } catch (err) {
    if (err instanceof ApiError && err.status && err.status < 500) {
      loginRequests.delete(bot)
    }
    if (auth.value === session && activeBot.value === bot) {
      workspaceError.value = formatErrorMessage(err)
    }
  } finally {
    control.locking = false
  }
  if (created && auth.value === session && activeBot.value === bot) {
    openTask(created)
  }
}

function handleProfileUpdated(saved: Bot): void {
  if (currentBot.value) Object.assign(currentBot.value, saved)
}

function handleResend(value: string): void {
  const id = currentBot.value?.id
  if (!id) return
  updateDraft(id, value)
  void sendMessage(id)
}

function handleDraftChange(value: string): void {
  const id = currentBot.value?.id
  if (id) updateDraft(id, value)
}

// Review leases are not task events. Refresh the workspace so another
// session's review, release or lease expiry becomes visible here too.
let workspaceTimer: ReturnType<typeof setInterval> | undefined

onMounted(async () => {
  workspaceTimer = setInterval(() => {
    if (
      auth.value &&
      workspace.value?.saved_revision &&
      !control.locking &&
      !document.hidden &&
      inspectorVisible.value
    ) {
      scheduleSync()
    }
  }, 2500)

  window.addEventListener('beforeunload', fileDraftBeforeUnload)
  window.addEventListener('keydown', globalShortcut)

  try {
    auth.value = await getSession()
    startEvents()
  } catch (err) {
    try {
      if (!(err instanceof ApiError) || err.status !== 401) throw err
      setup.value = await getSetupStatus()
    } catch {
      message.value = '无法连接到工作台，请刷新重试。'
    }
  } finally {
    pending.value = false
  }
})

onBeforeUnmount(() => {
  signedOut()
  clearInterval(workspaceTimer)
  window.removeEventListener('keydown', globalShortcut)
  window.removeEventListener('beforeunload', fileDraftBeforeUnload)
})
</script>

<template>
  <AuthScreen
    v-if="pending || !auth"
    ref="authScreen"
    :pending="pending"
    :setup="setup"
    :upgrade-password="upgradePassword"
    :setup-token="setupToken"
    :locking="control.locking"
    :message="message"
    @submit="handleLogin"
  />

  <div
    v-else
    class="workspace"
    :data-mobile="mobilePane"
    :class="{
      'expanded-workspace': fullWorkspace && view !== 'control',
      'inspector-closed': !sidebarOpen && view !== 'control',
      'in-control': view === 'control',
      'viewer-wide':
        view === 'control' &&
        (control.publicFrame || control.interactiveWeb) &&
        control.wideViewer,
    }"
  >
    <GlobalRail
      :full-workspace="fullWorkspace"
      :inspector-tab="inspectorTab"
      :manage-section="manageSection"
      :view="view"
      :current-bot="currentBot"
      :session="auth"
      @chat="fullWorkspace = false; returnToChat()"
      @routines="openWorkspace('manage'); manageSection = 'routines'"
      @files="openWorkspace('files')"
      @settings="appSettings = true"
      @logout="logout"
    />

    <BotSidebar
      :bots="bots"
      :filtered-bots="filteredBots"
      :active-bot="activeBot"
      :search="search"
      :is-narrow="isNarrow"
      :view="view"
      :locking="control.locking"
      :status="status"
      :sync-error="syncError"
      :updated="updated"
      :get-menu-items="botActions"
      :on-menu-open="botMenu.open"
      :on-menu-keyboard="botMenu.keyboard"
      :on-menu-press-start="botMenu.start"
      :on-menu-move="botMenu.move"
      :on-menu-cancel="botMenu.cancel"
      :on-menu-click="botMenu.click"
      @update:search="search = $event"
      @close-mobile="mobilePane = 'chat'"
      @create="showBotDialog()"
      @select="selectBot"
      @show-removed="showRemoved"
    />

    <main class="chat-pane">
      <header class="chat-head">
        <button
          class="icon-button mobile-only"
          type="button"
          aria-label="返回 Bot 列表"
          title="Bot 列表"
          :disabled="view === 'control' || control.locking"
          @click="mobilePane = 'list'"
        >
          <Icon name="list" />
        </button>
        <BotAvatar
          v-if="currentBot"
          :id="currentBot.id"
          :appearance="currentBot.appearance"
          :state="activeTask?.state"
        />
        <div class="chat-heading">
          <h1 id="chat-title" tabindex="-1">{{ currentBot?.name || 'BotHub' }}</h1>
          <span
            v-if="currentBot"
            class="chat-context"
            :class="{ attention: needsAttention }"
          >
            {{ botStatus || 'Bot 对话' }}
          </span>
        </div>
        <div class="chat-head-actions">
          <span v-if="botStatus" class="badge" :data-state="activeTask?.state">
            {{ botStatus }}
          </span>
          <button
            v-if="view === 'control'"
            class="text-button mobile-only"
            type="button"
            @click="mobilePane = 'inspector'"
          >
            返回接管
          </button>
          <button
            v-else-if="currentBot"
            class="header-inspector"
            type="button"
            aria-label="Bot 工作区"
            aria-controls="bot-inspector"
            :aria-expanded="inspectorVisible"
            @click="toggleInspector"
          >
            <Icon name="panel" :size="17" /> 工作区
          </button>
          <button
            v-if="currentBot && view !== 'control'"
            class="icon-button"
            type="button"
            aria-label="Bot 更多操作"
            @click="botMenu.open($event, botActions(currentBot), 'Bot 操作', currentBot)"
          >
            <Icon name="more" :size="16" />
          </button>
        </div>
      </header>

      <div
        v-if="syncError || status === '正在重连'"
        class="chat-connection"
        role="status"
      >
        {{ syncError || '实时连接已断开，正在重连。' }}
        <button v-if="syncError" class="text-button" type="button" @click="sync()">
          重试
        </button>
      </div>

      <div
        v-if="needsAttention && activeTask?.notice && view !== 'control'"
        class="attention-bar"
      >
        <span>
          <strong>{{ currentBot?.name }}</strong>
          <small>{{ activeTask.notice }}</small>
        </span>
        <button type="button" :disabled="control.locking" @click="handleAttention">
          {{ attentionAction }} <Icon name="screen" :size="16" />
        </button>
      </div>

      <ChatPanel
        v-if="currentBot"
        :key="currentBot.id"
        :bot="currentBot"
        :draft="drafts[currentBot.id] || ''"
        :submission="submissions[currentBot.id]"
        :conversation="conversation"
        :workspace="workspace"
        :session="auth"
        :task-state="formatTaskState"
        :visible="chatVisible"
        :controls-active="view !== 'control' && !control.locking"
        @update:draft="handleDraftChange"
        @send="sendMessage(currentBot.id)"
        @refresh="sync"
        @resend="handleResend"
        @retry-send="sendMessage(currentBot.id, true)"
        @abandon-send="abandonSend(currentBot.id)"
        @task="openChatTask"
        @takeover="action('takeover', $event)"
        @settings="appSettings = true"
      />
      <div v-else-if="!syncError" class="no-bots">
        <Icon name="bot" :size="40" />
        <h2>新建 Bot</h2>
        <button type="button" class="accent" @click="showBotDialog()">
          <Icon name="plus" :size="14" />新建 Bot
        </button>
      </div>
      <p v-if="message && view === 'dashboard'" role="alert" class="error chat-error">
        {{ message }}
      </p>
    </main>

    <aside v-if="currentBot" id="bot-inspector" class="inspector" aria-label="Bot 工作区">
      <header class="inspector-head">
        <button
          class="icon-button mobile-only"
          type="button"
          aria-label="返回对话"
          @click="returnToChat"
        >
          <Icon name="back" />
        </button>
        <div class="inspector-heading">
          <h2 id="workspace-title" tabindex="-1">
            {{
              view === 'control'
                ? '人工接管'
                : fullWorkspace
                  ? `${currentBot.name} · ${inspectorTabs.find((t) => t.id === inspectorTab)?.name}`
                  : '工作区'
            }}
          </h2>
        </div>
        <button
          v-if="view !== 'control'"
          class="icon-button desktop-only"
          type="button"
          :title="fullWorkspace ? '缩小工作区' : '展开工作区'"
          :aria-label="fullWorkspace ? '缩小工作区' : '展开工作区'"
          @click="fullWorkspace = !fullWorkspace"
        >
          <Icon name="expand" :size="15" />
        </button>
        <button
          v-if="view !== 'control'"
          class="icon-button desktop-only"
          type="button"
          title="收起工作区"
          aria-label="收起工作区"
          @click="returnToChat"
        >
          <Icon name="close" />
        </button>
      </header>

      <nav v-if="view !== 'control'" class="inspector-tabs" aria-label="工作区分区">
        <button
          v-for="tab in inspectorTabs"
          :key="tab.id"
          :data-tab="tab.id"
          type="button"
          :aria-pressed="inspectorTab === tab.id && view === 'dashboard'"
          :disabled="control.locking"
          @click="home(tab.id)"
        >
          <Icon :name="tab.icon" :size="16" />{{ tab.name }}
        </button>
      </nav>

      <div
        :key="view === 'control' ? 'control' : `work-${currentBot.id}`"
        ref="inspectorContent"
        class="inspector-content"
      >
        <ScreenPreview
          v-if="view !== 'control'"
          v-show="view === 'dashboard' && inspectorTab === 'screen'"
          :bot="currentBot"
          :workspace="workspace"
          :error="workspaceError"
          :locked="control.locking"
          :opening="control.openingReview"
          :login-url="auth.browser_login_url"
          :enabled="inspectorVisible && view === 'dashboard' && inspectorTab === 'screen'"
          @task="openTask"
          @takeover="action('takeover', $event)"
          @release="action('release', $event)"
          @clear="action('clear', $event)"
          @login="openLoginSession"
          @restore="restoreWorkspace"
        />

        <WorkspaceFiles
          v-if="view !== 'control'"
          v-show="view === 'dashboard' && inspectorTab === 'files'"
          :bot="currentBot"
          :drafts="fileDrafts"
          :active="inspectorVisible && view === 'dashboard' && inspectorTab === 'files'"
        />

        <BotManagePanel
          v-if="manageMounted && view !== 'control'"
          v-show="view === 'dashboard' && inspectorTab === 'manage'"
          v-model:section="manageSection"
          :bot="currentBot"
          :session="auth"
          :task-state="activeTask?.state"
          @appearance="showBotDialog(true)"
          @updated="handleProfileUpdated"
          @task="openTask"
        />

        <TaskDetailView
          v-if="view === 'detail'"
          :task="task"
          :bots="bots"
          :session="auth"
          :locking="control.locking"
          :message="message"
          :login-read="control.loginRead"
          @back="home('screen')"
          @retry="message = ''; sync()"
          @action="action($event)"
          @task="openTask"
        />

        <RemoteViewer
          v-if="view === 'control'"
          :control="control"
          :task="task"
          :session="auth"
          :is-narrow="isNarrow"
          @refresh="sync"
        />
      </div>

      <footer v-if="view === 'control'" class="control-row handback">
        <template v-if="control.loginRead">
          <button type="button" :disabled="control.locking" @click="action('cancel')">
            取消任务
          </button>
          <button
            type="button"
            class="accent authorize-login-read"
            :disabled="control.locking || !control.controllable"
            @click="action('authorize-login-read')"
          >
            授权读取并继续任务
          </button>
        </template>
        <template v-else>
          <small class="muted">{{
            control.savedReview === LIVE_WORKSPACE_REVISION
              ? '你正在操作 Bot 的浏览器'
              : control.savedReview
                ? '复查不会重跑原任务'
                : '交还前 Bot 保持暂停'
          }}</small>
          <button
            v-if="!control.savedReview && task"
            type="button"
            class="cancel-controlled-task"
            :disabled="control.locking"
            @click="action('cancel')"
          >
            取消任务
          </button>
          <button
            type="button"
            class="accent"
            :disabled="control.locking"
            @click="action('release')"
          >
            <Icon name="play" :size="14" />
            {{
              control.locking
                ? '处理中…'
                : control.savedReview === LIVE_WORKSPACE_REVISION
                  ? '交还 Bot'
                  : control.savedReview
                    ? '结束复查'
                    : releaseButtonLabel(task)
            }}
          </button>
        </template>
      </footer>
    </aside>

    <BotFormDialog
      ref="botDialog"
      v-model:name="botName"
      v-model:role="botRole"
      v-model:appearance="appearance"
      :editing="editing"
      :saving="botSaving"
      :error="botError"
      @save="saveBot"
    />

    <RemovedBotsDialog
      ref="removedDialog"
      :bots="removedBots"
      @restore="restoreBot"
    />

    <ContextMenu
      v-if="botMenu.menu.value"
      :menu="botMenu.menu.value"
      @close="botMenu.close()"
      @action="handleBotMenuAction"
    />

    <ConfirmDialog
      v-if="deleteTarget"
      title="删除 Bot"
      :text="`删除「${deleteTarget.name}」？历史和文件可从已删除列表恢复，定时例程将暂停。`"
      :busy="deleteBusy"
      :error="deleteError"
      @close="deleteTarget = null"
      @confirm="removeBot"
    />

    <ToastNotification :message="toast" />

    <MobileNav
      v-model:mobile-pane="mobilePane"
      :view="view"
      :current-bot="currentBot"
      :session="auth"
      @inspector="sidebarOpen = true; mobilePane = 'inspector'"
      @settings="appSettings = true"
    />

    <ApplicationSettings
      v-if="appSettings && auth.settings"
      :session="auth"
      @close="appSettings = false"
      @session="updateSession"
      @expired="signedOut"
    />
  </div>
</template>
