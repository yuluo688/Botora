<script setup lang="ts">
import {
  computed,
  defineAsyncComponent,
  nextTick,
  onBeforeUnmount,
  onMounted,
  reactive,
  ref,
  watch,
} from 'vue'
import {
  archiveBot,
  archiveGroup,
  applySystemUpdate,
  continueGroupRun,
  createBot,
  createGroup,
  getAppSettings,
  getSession,
  getSetupStatus,
  getSystemUpdateStatus,
  listSkills,
  loginSession,
  logoutSession,
  restoreWorkspacePages,
  sendChatMessage,
  sendGroupMessage,
  setCsrfProvider,
  setupAdmin,
  startBrowserLogin,
  stopGroupRun,
  updateBot,
  updateBotUI,
  updateGroup,
  updateGroupUI,
} from '@/api'
import AuthScreen, { type AuthSubmitPayload } from '@/components/auth/AuthScreen.vue'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import BotFormDialog from '@/components/bot/BotFormDialog.vue'
import BotManagePanel from '@/components/bot/BotManagePanel.vue'
import ChatModelPicker from '@/components/chat/ChatModelPicker.vue'
import ChatPanel from '@/components/chat/ChatPanel.vue'
import GroupChatPanel from '@/components/chat/GroupChatPanel.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import ContextMenu from '@/components/common/ContextMenu.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import ToastNotification from '@/components/common/ToastNotification.vue'
import GroupFormDialog from '@/components/group/GroupFormDialog.vue'
import GroupInspector from '@/components/group/GroupInspector.vue'
import GlobalFilesView from '@/components/global/GlobalFilesView.vue'
import GlobalRoutinesView from '@/components/global/GlobalRoutinesView.vue'
import TokenUsageView from '@/components/global/TokenUsageView.vue'
import BotSidebar from '@/components/layout/BotSidebar.vue'
import MobileNav from '@/components/layout/MobileNav.vue'
import ApplicationSettings from '@/components/settings/ApplicationSettings.vue'
import TaskDetailView from '@/components/task/TaskDetail.vue'
import RemoteViewer from '@/components/workspace/RemoteViewer.vue'
import ScreenPreview, { type ScreenEntry } from '@/components/workspace/ScreenPreview.vue'
import WorkspaceFiles from '@/components/workspace/WorkspaceFiles.vue'
import {
  ATTENTION_STATES,
  BUSY_BOT_STATES,
} from '@/constants/taskStates'
import { useBrowserControl, type ControlActionKind } from '@/composables/useBrowserControl'
import { useConfirmation } from '@/composables/useConfirmation'
import { useContextMenu } from '@/composables/useContextMenu'
import { useEventSync } from '@/composables/useEventSync'
import { useMediaQuery } from '@/composables/useMediaQuery'
import { useToast } from '@/composables/useToast'
import { normalizeAppearance, randomAppearance } from '@/utils/avatarSvg'
import { buildModelSelectOptions, extractProvidersFromSettings } from '@/utils/settings'
import {
  formatErrorMessage,
  formatTaskState,
  releaseButtonLabel,
} from '@/utils/format'
import {
  ApiError,
  type Bot,
  type ChatGroup,
  type ChatImageInfo,
  type ContextMenuItem,
  type CreateBotPayload,
  type CreateGroupPayload,
  type GroupMessageSubmissionRequest,
  type HostControlLevel,
  type MessageSubmissionState,
  type MCPServer,
  type ModelProvider,
  type NormalizedBotAppearance,
  type SessionInfo,
  type SetupStatus,
  type SkillItem,
  type SystemUpdateStatus,
  type Task,
  type WorkspaceDraft,
  type WorkspaceRestore,
} from '@/types'

type InspectorTabId = 'screen' | 'files' | 'manage'
type GlobalPage = 'chat' | 'routines' | 'files' | 'usage' | 'settings'
type BotDialogTab = 'profile' | 'appearance' | 'permissions'

const SkillDraftDialog = defineAsyncComponent(() => import('@/components/settings/SkillDraftDialog.vue'))

const inspectorTabs = [
  { id: 'screen', name: '画面', icon: 'screen' },
  { id: 'files', name: '文件', icon: 'folder' },
  { id: 'manage', name: '管理', icon: 'sliders' },
] as const

const auth = ref<SessionInfo | null>(null)
setCsrfProvider(() => auth.value?.csrf)

const sessionCheck = ref<'checking' | 'ready' | 'failed'>('checking')
const message = ref('')
const setup = ref<SetupStatus | null>(null)
const appSettings = ref<'general' | 'first-model' | null>(null)
const settingsInitialTab = ref<'model' | 'mcp' | 'skills' | 'password' | 'vault' | 'system' | 'update'>('model')
const systemUpdate = ref<SystemUpdateStatus | null>(null)
const updateBannerDismissed = ref('')
const restartingUpdate = reactive({ active: false, version: '' })
const updateApplying = ref(false)
const appSettingsRef = ref<InstanceType<typeof ApplicationSettings> | null>(null)
const skillDraft = ref<{ taskId: string; create: boolean } | null>(null)
const skillDraftRefresh = ref(0)
const settingsReturnPane = ref<'list' | 'chat'>('chat')
const createFirstBotButton = ref<HTMLButtonElement | null>(null)
const authScreen = ref<InstanceType<typeof AuthScreen> | null>(null)

let setupToken =
  typeof location !== 'undefined'
    ? new URLSearchParams(location.hash.slice(1)).get('setup') || ''
    : ''
if (setupToken && typeof history !== 'undefined') {
  history.replaceState(history.state, '', location.pathname + location.search)
}

type GroupSubmissionState = Omit<MessageSubmissionState, 'request'> & {
  request?: GroupMessageSubmissionRequest
}

const activeBotStorageKey = 'botora.activeBot'
const activeMode = ref<'bot' | 'group'>('bot')
const activeBot = ref('')
const activeGroup = ref('')
const selected = ref('')
const view = ref<'dashboard' | 'detail' | 'control'>('dashboard')
const inspectorTab = ref<InspectorTabId>('screen')
const groupInspectorView = ref<'overview' | 'member'>('overview')
const groupInspectorMemberId = ref('')
const manageMounted = ref(false)
const fullWorkspace = ref(false)
const globalPage = ref<GlobalPage>('chat')
const manageSection = ref<'profile' | 'preferences' | 'routines'>('profile')

const drafts = ref<Record<string, string>>({})
const groupDrafts = ref<Record<string, string>>({})
const forwardedGroupImages = ref<Record<string, ChatImageInfo[]>>({})
const submissions = ref<Record<string, MessageSubmissionState>>({})
const groupSubmissions = ref<Record<string, GroupSubmissionState>>({})
const fileDrafts = ref<Record<string, WorkspaceDraft>>({})

const search = ref('')
const mobilePane = ref<'list' | 'chat' | 'inspector'>('chat')
const sidebarOpen = ref(false)
const isNarrow = useMediaQuery('(max-width: 850px)')
const settingsPageActive = computed(() => Boolean(isNarrow.value && appSettings.value && globalPage.value === 'settings'))
const mobileModelOpen = ref(false)
const inspectorContent = ref<HTMLDivElement | null>(null)

const botDialog = ref<InstanceType<typeof BotFormDialog> | null>(null)
const groupDialog = ref<InstanceType<typeof GroupFormDialog> | null>(null)
const editing = ref(false)
const botName = ref('')
const botRole = ref('')
const botModelProviderId = ref('')
const botModelId = ref('')
const botHostControl = ref<HostControlLevel>('standard')
const botMcpIds = ref<string[]>([])
const botSkillIds = ref<string[]>([])
const appearance = ref<NormalizedBotAppearance>(normalizeAppearance())
const botError = ref('')
const botSaving = ref(false)
const returnGroupId = ref('')
const modelProviders = ref<ModelProvider[]>([])
const availableMCPServers = ref<MCPServer[]>([])
const availableSkills = ref<SkillItem[]>([])
const defaultProviderId = ref('')
const defaultModelId = ref('')

const defaultModelLabel = computed(() => {
  if (!defaultModelId.value) return ''
  const prov = modelProviders.value.find((p) => p.id === defaultProviderId.value)
  return prov ? `${prov.name} · ${defaultModelId.value}` : defaultModelId.value
})

const headerModelOptions = computed(() =>
  buildModelSelectOptions(
    modelProviders.value,
    '',
    '使用全局默认模型',
    defaultModelId.value || '默认',
  ).map((option) => option.value ? option : { ...option, icon: 'sparkle' as const }),
)

async function loadModelProviders(): Promise<void> {
  if (!auth.value?.settings) return
  try {
    const [res, skillRes] = await Promise.all([
      getAppSettings(),
      listSkills().catch(() => ({ skills: [] as SkillItem[] })),
    ])
    const extracted = extractProvidersFromSettings(res.settings)
    modelProviders.value = extracted
    availableMCPServers.value = res.settings.mcp_servers ?? []
    availableSkills.value = skillRes.skills ?? []
    defaultProviderId.value = res.settings.default_provider_id ?? ''
    defaultModelId.value = res.settings.default_model_id ?? ''
  } catch {
    // ignore transient settings lookup failure
  }
}

const groupEditing = ref(false)
const groupFormName = ref('')
const groupFormTopic = ref('')
const groupFormMode = ref<'discuss' | 'mention'>('discuss')
const groupFormMemberIds = ref<string[]>([])
const groupError = ref('')
const groupSaving = ref(false)

const deleteTarget = ref<Bot | null>(null)
const deleteBusy = ref(false)
const deleteError = ref('')
const groupDeleteTarget = ref<ChatGroup | null>(null)
const groupDeleteBusy = ref(false)
const groupDeleteError = ref('')
const workspaceError = ref('')

const botMenu = useContextMenu<Bot>()
const groupMenu = useContextMenu<ChatGroup>()
const accountMenu = useContextMenu()
const { confirmation, requestConfirmation, resolveConfirmation } = useConfirmation()
const { toast, showToast: notify } = useToast(3000)
const routineRevision = ref(0)

let sessionCycle = 0
let botRequest: CreateBotPayload | null = null
let groupRequest: CreateGroupPayload | null = null
const loginRequests = new Map<string, string>()

const syncState = useEventSync({
  auth,
  activeMode,
  activeBot,
  activeGroup,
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
  onReminder: (text) => {
    const chars = Array.from(text)
    const summary = chars.length > 80 ? `${chars.slice(0, 80).join('')}…` : text
    notify(`定时提醒：${summary}`)
  },
  onRoutineFailure: (text) => notify(text),
  onRoutineChange: () => { routineRevision.value += 1 },
  onSystemUpdate: (st) => { systemUpdate.value = st },
})

const {
  bots,
  groups,
  conversation,
  groupConversation,
  liveChat,
  workspace,
  task,
  status,
  updated,
  syncError,
  selection,
  bumpSelection,
  sync,
  scheduleSync,
  startEvents,
  stopEvents,
  resetSyncState,
} = syncState

const needsModelSetup = computed(() =>
  Boolean(auth.value?.settings && !auth.value.chat && !bots.value.length),
)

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
    requestConfirmation,
    notifyMessage: (msg) => {
      message.value = msg
    },
    onWorkspaceError: (msg) => {
      workspaceError.value = msg
    },
  }),
)

const currentBot = computed(() => bots.value.find((b) => b.id === activeBot.value))
watch(
  () => JSON.stringify([currentBot.value?.mcp_servers ?? [], currentBot.value?.skills ?? []]),
  () => { void loadModelProviders() },
)
const currentGroup = computed(() => groups.value.find((g) => g.id === activeGroup.value))
const currentGroupMembers = computed(() => {
  const g = currentGroup.value
  if (!g) return []
  return g.member_ids
    .map((id) => bots.value.find((b) => b.id === id))
    .filter((b): b is Bot => Boolean(b))
})

const inspectorVisible = computed(() =>
  isNarrow.value ? mobilePane.value === 'inspector' : sidebarOpen.value || view.value === 'control',
)

const chatVisible = computed(() =>
  isNarrow.value
    ? mobilePane.value === 'chat'
    : !(view.value === 'control' && (control.publicFrame || control.interactiveWeb || control.hostDesktop) && control.wideViewer),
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

const filteredGroups = computed(() => {
  const needle = search.value.trim().toLowerCase()
  return [...groups.value]
    .filter((g) =>
      !needle ||
      [g.name, g.topic, g.preview].some((s) => s?.toLowerCase().includes(needle)),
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
const attentionAction = computed(() => {
  if (workspace.value?.can_takeover && workspace.value?.task?.id === activeTask.value?.id) {
    if (workspace.value.login_read_url) return '接管并登录'
    const hasHostDesktop = workspace.value.pages?.some((p) => p.host_desktop)
    const hasWebPage = workspace.value.pages?.some((p) => !p.host_desktop)
    if (hasHostDesktop && !hasWebPage) {
      return activeTask.value?.state === 'manual' ? '重新接管桌面' : '接管桌面'
    }
    return activeTask.value?.state === 'manual' ? '重新接管 Bot' : '接管 Bot'
  }
  return activeTask.value?.state === 'manual' ? '查看接管状态' : '查看画面'
})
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

const groupStatus = computed(() => {
  const g = currentGroup.value
  if (!g) return ''
  if (g.active_run?.state === 'running') {
    return g.active_run.max_rounds > 0
      ? `互聊进行中 · 第 ${g.active_run.current_round}/${g.active_run.max_rounds} 轮`
      : `互聊进行中 · 第 ${g.active_run.current_round} 轮`
  }
  return ''
})

const isBusyBot = (bot?: Bot): boolean =>
  (bot?.queued ?? 0) > 0 || BUSY_BOT_STATES.has(bot?.task?.state ?? '')

const unsavedFileDrafts = computed(() =>
  Object.values(fileDrafts.value).filter((draft) => draft.text !== draft.original || Boolean(draft.name)),
)

function hasPendingSend(): boolean {
  return (
    Object.values(submissions.value).some((item) => item.busy || Boolean(item.error)) ||
    Object.values(groupSubmissions.value).some((item) => item.busy || Boolean(item.error))
  )
}

function fileDraftBeforeUnload(event: BeforeUnloadEvent): void {
  if (unsavedFileDrafts.value.length || hasPendingSend()) {
    event.preventDefault()
    event.returnValue = ''
  }
}

function botActions(bot: Bot, fromChat = false): ContextMenuItem[] {
  return [
    ...(fromChat && isNarrow.value && modelProviders.value.length
      ? [{ id: 'model', label: '切换对话模型', icon: 'sparkle' as const }]
      : []),
    { id: 'pin', label: bot.pinned ? '取消置顶' : '置顶', icon: 'pin' },
    { id: 'rename', label: '重命名', icon: 'rename' },
    { id: 'workspace', label: '打开工作区', icon: 'workspace' },
    { id: 'settings', label: 'Bot 设置', icon: 'settings' },
    { id: 'routines', label: '定时例程', icon: 'routines' },
    ...(fromChat && isNarrow.value
      ? [{ id: 'logout', label: '退出登录', icon: 'logout' as const }]
      : []),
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
    if (id === 'logout') {
      botMenu.close()
      await logout()
      return
    }
    if (id === 'model') {
      mobileModelOpen.value = true
      return
    }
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
      showBotDialog(true, 'profile', true)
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
    notify('Bot 已删除')
    void sync()
  } catch (err) {
    deleteError.value = formatErrorMessage(err)
  } finally {
    deleteBusy.value = false
  }
}

function groupActions(group: ChatGroup, fromChat = false): ContextMenuItem[] {
  const running = group.active_run?.state === 'running'
  return [
    { id: 'pin', label: group.pinned ? '取消置顶' : '置顶群聊', icon: 'pin' },
    { id: 'edit', label: '编辑成员与话题', icon: 'edit' },
    ...(running ? [{ id: 'stop', label: '停止当前讨论', icon: 'stop' as const }] : []),
    ...(fromChat && isNarrow.value
      ? [{ id: 'logout', label: '退出登录', icon: 'logout' as const }]
      : []),
    { separator: true },
    {
      id: 'delete',
      label: '删除群聊',
      icon: 'delete',
      danger: true,
      disabled: running || view.value === 'control',
      hint: running ? '讨论中' : '',
    },
  ]
}

async function handleGroupMenuAction(id: string): Promise<void> {
  const group = groupMenu.menu.value?.data
  if (!group) return
  try {
    if (id === 'logout') {
      groupMenu.close()
      await logout()
      return
    }
    if (id === 'pin') {
      const saved = await updateGroupUI(group.id, { pinned: !group.pinned })
      Object.assign(group, saved)
      return
    }
    if (id === 'stop') {
      await stopGroupRun(group.id)
      notify('已停止群聊讨论')
      void sync()
      return
    }
    if (id === 'delete') {
      groupDeleteTarget.value = group
      groupDeleteError.value = ''
      return
    }
    selectGroup(group.id)
    if (id === 'edit') {
      showGroupDialog(true)
    }
  } catch (err) {
    notify(formatErrorMessage(err))
  }
}

async function removeGroup(): Promise<void> {
  if (!groupDeleteTarget.value) return
  groupDeleteBusy.value = true
  groupDeleteError.value = ''
  try {
    const id = groupDeleteTarget.value.id
    await archiveGroup(id)
    groups.value = groups.value.filter((g) => g.id !== id)
    if (activeMode.value === 'group' && activeGroup.value === id) {
      if (groups.value.length) {
        selectGroup(groups.value[0]!.id)
      } else {
        activeMode.value = 'bot'
        activeGroup.value = ''
        groupConversation.value = null
        selected.value = ''
        task.value = null
        view.value = 'dashboard'
        bumpSelection()
      }
    }
    groupDeleteTarget.value = null
    notify('群聊已删除')
    void sync()
  } catch (err) {
    groupDeleteError.value = formatErrorMessage(err)
  } finally {
    groupDeleteBusy.value = false
  }
}

function openTokenUsage(): void {
  navigateGlobal('usage')
}

function navigateGlobal(page: GlobalPage): void {
  if (page === 'usage' && auth.value?.token_usage_enabled === false) return
  globalPage.value = page
  fullWorkspace.value = false
  mobilePane.value = 'chat'
}

function openAccountMenu(event: MouseEvent): void {
  accountMenu.open(event, [{ id: 'logout', label: '退出登录', icon: 'logout' }], '账户操作', null)
}

function handleAccountMenuAction(id: string): void {
  accountMenu.close()
  if (id === 'logout') void logout()
}

function openWorkspace(tab: InspectorTabId): void {
  if (view.value === 'control') return
  globalPage.value = 'chat'
  home(tab)
  sidebarOpen.value = true
  mobilePane.value = 'inspector'
}

function globalShortcut(event: KeyboardEvent): void {
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k' && auth.value) {
    event.preventDefault()
    leaveSettingsIfNeeded(() => {
      globalPage.value = 'chat'
      if (isNarrow.value) mobilePane.value = 'list'
      void nextTick(() =>
        document.querySelector<HTMLInputElement>('.bot-search input')?.focus(),
      )
    })
    return
  }
  if (
    event.key === 'Escape' &&
    !event.defaultPrevented &&
    auth.value &&
    fullWorkspace.value &&
    view.value !== 'control' &&
    !appSettings.value &&
    !botMenu.menu.value &&
    !groupMenu.menu.value &&
    !accountMenu.menu.value &&
    !deleteTarget.value &&
    !groupDeleteTarget.value &&
    !document.querySelector('dialog[open], .lightbox-backdrop, .context-menu')
  ) {
    event.preventDefault()
    fullWorkspace.value = false
  }
}

watch([activeMode, activeBot], ([mode, id]) => {
  if (mode !== 'bot' || !auth.value) return
  try {
    if (id) window.sessionStorage.setItem(activeBotStorageKey, id)
    else window.sessionStorage.removeItem(activeBotStorageKey)
  } catch {
    // Bot selection still works when browser storage is unavailable.
  }
})

watch([view, inspectorTab, activeBot, selected], () => {
  if (inspectorContent.value) inspectorContent.value.scrollTop = 0
}, { flush: 'post' })

watch(mobilePane, (pane) => {
  if (!isNarrow.value || settingsPageActive.value) return
  const targetId = {
    list: 'sidebar-title',
    chat: 'chat-title',
    inspector: 'workspace-title',
  }[pane]
  document.getElementById(targetId)?.focus({ preventScroll: true })
}, { flush: 'post' })

watch(isNarrow, (narrow) => {
  if (!appSettings.value) return
  if (narrow) {
    globalPage.value = 'settings'
    mobilePane.value = 'chat'
    fullWorkspace.value = false
  } else if (globalPage.value === 'settings') {
    globalPage.value = 'chat'
  }
})

function restoreActiveBot(): void {
  try {
    activeBot.value = window.sessionStorage.getItem(activeBotStorageKey) || ''
  } catch {
    // The first available Bot is selected during synchronization.
  }
}

async function handleLogin(payload: AuthSubmitPayload): Promise<void> {
  if (control.locking) return
  control.locking = true
  message.value = ''
  try {
    const first = Boolean(setup.value?.required)
    if (first && payload.newPassword !== payload.confirmPassword) {
      throw new Error('两次输入的密码不一致')
    }
    const nextAuth = first
      ? await setupAdmin({
          password: payload.newPassword,
          confirm_password: payload.confirmPassword,
          setup_token: setupToken,
        })
      : await loginSession({ password: payload.password })

    auth.value = nextAuth
    restoreActiveBot()
    authScreen.value?.clearInputs()
    setupToken = ''
    setup.value = {
      required: false,
      password_minimum: nextAuth.password_minimum,
      setup_link_required: false,
    }
    startEvents()
    void loadModelProviders()
    void loadSystemUpdateStatus()
  } catch (err) {
    if (err instanceof ApiError && err.code === 'already_initialized' && setup.value) {
      setup.value.required = false
      authScreen.value?.clearInputs()
    }
    message.value = formatErrorMessage(err)
  } finally {
    control.locking = false
  }
}

function updateSession(session: SessionInfo): void {
  const rotated = auth.value?.csrf !== session.csrf
  auth.value = session
  if (session.token_usage_enabled === false && globalPage.value === 'usage') navigateGlobal('chat')
  void loadModelProviders()
  if (rotated) startEvents()
  else scheduleSync()
}

async function loadSystemUpdateStatus(): Promise<void> {
  if (!auth.value?.settings) return
  try {
    systemUpdate.value = await getSystemUpdateStatus()
  } catch {
    // Ignore transient errors during startup or minimal test mocks.
  }
}

const showUpdateBanner = computed(() =>
  Boolean(
    systemUpdate.value?.ready_to_install &&
    systemUpdate.value?.schema_compatible &&
    systemUpdate.value?.staged_version &&
    updateBannerDismissed.value !== systemUpdate.value.staged_version &&
    !restartingUpdate.active,
  ),
)

let restartPollTimer: ReturnType<typeof setInterval> | undefined

function handleRestartForUpdate(version: string): void {
  restartingUpdate.active = true
  restartingUpdate.version = version
  appSettings.value = null
  stopEvents()
  clearInterval(restartPollTimer)
  const startedAt = Date.now()
  restartPollTimer = setInterval(async () => {
    if (Date.now() - startedAt > 90_000) {
      clearInterval(restartPollTimer)
      return
    }
    try {
      await getSetupStatus()
      clearInterval(restartPollTimer)
      window.location.reload()
    } catch {
      // Server still restarting; wait for next poll.
    }
  }, 1200)
}

async function triggerBannerUpdate(): Promise<void> {
  if (updateApplying.value) return
  updateApplying.value = true
  try {
    const res = await applySystemUpdate()
    systemUpdate.value = res
    if (res.wait_idle_pending) {
      notify('已设置当前任务空闲后自动备份并更新重启')
    } else {
      handleRestartForUpdate(res.staged_version || res.latest?.version || '')
    }
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      signedOut()
    } else {
      openSettings('general', 'chat', 'update')
      notify(formatErrorMessage(err))
    }
  } finally {
    updateApplying.value = false
  }
}

function openSettings(
  mode: 'general' | 'first-model' = 'general',
  returnPane: 'list' | 'chat' = 'chat',
  tab: typeof settingsInitialTab.value = 'model',
): void {
  if (!auth.value?.settings) return
  settingsInitialTab.value = tab
  if (!appSettings.value) {
    settingsReturnPane.value = returnPane
    appSettings.value = mode
  }
  if (isNarrow.value) {
    globalPage.value = 'settings'
    mobilePane.value = 'chat'
    fullWorkspace.value = false
  }
}

function leaveSettingsIfNeeded(action: () => void): void {
  if (appSettings.value && isNarrow.value && appSettingsRef.value) {
    appSettingsRef.value.requestLeave(() => {
      appSettings.value = null
      void loadModelProviders()
      action()
    })
    return
  }
  action()
}

function startModelSetup(): void {
  openSettings('first-model', 'chat')
}

function closeSettings(): void {
  const advanceToBot = appSettings.value === 'first-model' && auth.value?.chat
  appSettings.value = null
  if (globalPage.value === 'settings') {
    globalPage.value = 'chat'
    if (isNarrow.value) mobilePane.value = advanceToBot ? 'chat' : settingsReturnPane.value
  }
  void loadModelProviders()
  if (advanceToBot) void nextTick(() => createFirstBotButton.value?.focus())
}

function openSkillDraft(taskId: string, create = true): void {
  skillDraft.value = { taskId, create }
}

function closeSkillDraft(): void {
  skillDraft.value = null
  skillDraftRefresh.value += 1
}

function signedOut(): void {
  control.stopControl()
  resetSyncState()
  auth.value = null
  selected.value = ''
  sessionCycle += 1
  view.value = 'dashboard'
  activeMode.value = 'bot'
  activeBot.value = ''
  activeGroup.value = ''
  returnGroupId.value = ''
  modelProviders.value = []
  availableMCPServers.value = []
  availableSkills.value = []
  defaultProviderId.value = ''
  defaultModelId.value = ''
  groupInspectorView.value = 'overview'
  groupInspectorMemberId.value = ''
  workspaceError.value = ''
  drafts.value = {}
  groupDrafts.value = {}
  forwardedGroupImages.value = {}
  fileDrafts.value = {}
  submissions.value = {}
  groupSubmissions.value = {}
  message.value = ''
  botDialog.value?.close()
  groupDialog.value?.close()
  accountMenu.close()
  mobileModelOpen.value = false
  resolveConfirmation(false)
  botRequest = null
  groupRequest = null
  groupDeleteTarget.value = null
  search.value = ''
  mobilePane.value = 'chat'
  sidebarOpen.value = false
  inspectorTab.value = 'screen'
  manageMounted.value = false
  loginRequests.clear()
  appSettings.value = null
  skillDraft.value = null
  settingsInitialTab.value = 'model'
  systemUpdate.value = null
  updateBannerDismissed.value = ''
  clearInterval(restartPollTimer)
  restartingUpdate.active = false
  restartingUpdate.version = ''
  globalPage.value = 'chat'
  settingsReturnPane.value = 'chat'
}

async function logout(): Promise<void> {
  if (!auth.value || confirmation.value) return
  const cycle = sessionCycle
  const [draft, ...otherDrafts] = unsavedFileDrafts.value
  if (draft) {
    const fileName = draft.name || draft.path.split('/').at(-1) || draft.path
    const confirmed = await requestConfirmation({
      title: isNarrow.value ? '退出并丢弃草稿' : '退出登录？',
      text: isNarrow.value
        ? '退出登录会丢弃未保存的文件编辑。'
        : otherDrafts.length
          ? '有多个文件包含未保存的更改，退出后会丢失。'
          : `「${fileName}」有未保存的更改，退出后会丢失。`,
      confirm: '退出登录',
      icon: 'logout',
    })
    if (!confirmed || cycle !== sessionCycle) return
  }
  if (hasPendingSend()) {
    const confirmed = await requestConfirmation({
      title: isNarrow.value ? '退出待确认的会话' : '退出登录？',
      text: isNarrow.value
        ? '退出后无法确认消息发送结果。\n再次发送可能重复执行。'
        : '退出后将无法继续确认已发出的消息。再次发送可能重复执行。',
      confirm: '退出登录',
      icon: 'logout',
    })
    if (!confirmed || cycle !== sessionCycle) return
  }
  stopEvents()
  try {
    await logoutSession()
    signedOut()
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      signedOut()
    } else {
      startEvents()
      message.value = formatErrorMessage(err)
    }
  }
}

function updateDraft(bot: string, value: string): void {
  drafts.value[bot] = value
}

function handleGroupDraftChange(value: string): void {
  if (activeGroup.value) groupDrafts.value[activeGroup.value] = value
}

async function sendMessage(
  bot: string,
  retry = false,
  media: string[] | { imageIds?: string[]; fileIds?: string[]; newTask?: boolean } = [],
  resendText?: string,
): Promise<void> {
  const previous = submissions.value[bot]
  const draft = retry ? previous?.sentDraft : (resendText ?? drafts.value[bot] ?? '')
  const preserveDraft = retry ? Boolean(previous?.preserveDraft) : resendText !== undefined
  const trimmed = draft?.trim() ?? ''
  const passedImages = Array.isArray(media) ? media : (media.imageIds ?? [])
  const passedFiles = Array.isArray(media) ? [] : (media.fileIds ?? [])
  const effectiveImages = retry ? (previous?.request?.image_ids ?? []) : passedImages
  const effectiveFiles = retry ? (previous?.request?.file_ids ?? []) : passedFiles
  const cycle = sessionCycle

  if (
    (!trimmed && effectiveImages.length === 0 && effectiveFiles.length === 0) ||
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
      : {
          text: trimmed,
          client_request_id: crypto.randomUUID(),
          ...(effectiveImages.length ? { image_ids: effectiveImages } : {}),
          ...(effectiveFiles.length ? { file_ids: effectiveFiles } : {}),
          ...(resendText !== undefined || (!Array.isArray(media) && media.newTask) ? { new_task: true } : {}),
        }

  submissions.value[bot] = {
    request,
    sentDraft: draft,
    preserveDraft,
    busy: true,
    error: '',
    accepted: previous?.accepted || '',
  }

  try {
    const sent = await sendChatMessage(bot, request)
    if (cycle !== sessionCycle) return
    if (!preserveDraft && drafts.value[bot] === draft) drafts.value[bot] = ''
    submissions.value[bot] = { accepted: sent.id, preserveDraft }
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

async function abandonSend(bot: string): Promise<void> {
  const entry = submissions.value[bot]
  if (!entry?.error || entry.busy) return
  const confirmed = await requestConfirmation({
    title: isNarrow.value ? '放弃确认发送结果' : '放弃确认原消息？',
    text: isNarrow.value
      ? '消息可能已经提交。\n再次发送可能让 Bot 重复执行。'
      : '原消息可能已提交。再次发送可能重复执行。',
    confirm: '放弃确认',
    icon: 'info',
  })
  if (!confirmed || submissions.value[bot] !== entry || !entry.error || entry.busy) return
  submissions.value[bot] = { accepted: entry.accepted || '' }
}

async function sendGroupChatMessage(
  groupId: string,
  retry = false,
  payload?: { mentions: string[]; imageIds: string[]; fileIds?: string[] },
): Promise<void> {
  const previous = groupSubmissions.value[groupId]
  const draft = retry ? previous?.sentDraft : (groupDrafts.value[groupId] ?? '')
  const trimmed = draft?.trim() ?? ''
  const mentions = retry ? (previous?.request?.mentions ?? []) : (payload?.mentions ?? [])
  const imageIds = retry ? (previous?.request?.image_ids ?? []) : (payload?.imageIds ?? [])
  const fileIds = retry ? (previous?.request?.file_ids ?? []) : (payload?.fileIds ?? [])
  const cycle = sessionCycle

  if (
    (!trimmed && imageIds.length === 0 && fileIds.length === 0) ||
    previous?.busy ||
    !auth.value ||
    !(auth.value.chat || auth.value.chat_open) ||
    (retry ? !previous?.error : Boolean(previous?.error))
  ) {
    return
  }

  const request: GroupMessageSubmissionRequest =
    retry && previous?.request
      ? previous.request
      : {
          text: trimmed,
          client_request_id: crypto.randomUUID(),
          ...(mentions.length ? { mentions } : {}),
          ...(imageIds.length ? { image_ids: imageIds } : {}),
          ...(fileIds.length ? { file_ids: fileIds } : {}),
        }

  groupSubmissions.value[groupId] = {
    request,
    sentDraft: draft,
    busy: true,
    error: '',
    accepted: previous?.accepted || '',
  }

  try {
    const sent = await sendGroupMessage(groupId, request)
    if (cycle !== sessionCycle) return
    if (groupDrafts.value[groupId] === draft) groupDrafts.value[groupId] = ''
    groupSubmissions.value[groupId] = { accepted: String(sent.message.id) }
    void sync()
  } catch (err) {
    if (cycle !== sessionCycle) return
    if (err instanceof ApiError && err.status === 401) {
      signedOut()
      return
    }
    groupSubmissions.value[groupId].error = formatErrorMessage(err, '网络或服务暂时不可用。')
  } finally {
    if (cycle === sessionCycle && groupSubmissions.value[groupId]) {
      groupSubmissions.value[groupId].busy = false
    }
  }
}

async function abandonGroupSend(groupId: string): Promise<void> {
  const entry = groupSubmissions.value[groupId]
  if (!entry?.error || entry.busy) return
  const confirmed = await requestConfirmation({
    title: isNarrow.value ? '放弃确认群聊发送' : '放弃确认群聊消息？',
    text: isNarrow.value
      ? '群聊消息可能已经提交。\n再次发送可能重复触发讨论。'
      : '原消息可能已提交。再次发送可能重复触发。',
    confirm: '放弃确认',
    icon: 'info',
  })
  if (!confirmed || groupSubmissions.value[groupId] !== entry || !entry.error || entry.busy) return
  groupSubmissions.value[groupId] = { accepted: entry.accepted || '' }
}

function forwardImageToGroup(image: ChatImageInfo, groupId: string): void {
  if (!groups.value.some((g) => g.id === groupId)) return
  const existing = forwardedGroupImages.value[groupId] ?? []
  forwardedGroupImages.value[groupId] = [...existing, image]
  selectGroup(groupId)
  const target = groups.value.find((g) => g.id === groupId)
  if (target) notify(`已将图片带入群聊「${target.name}」输入栏`)
}

function consumeForwardedImages(groupId: string): void {
  if (forwardedGroupImages.value[groupId]?.length) {
    delete forwardedGroupImages.value[groupId]
  }
}

function openTask(entry: Partial<Task> & { id: string }): void {
  if (view.value === 'control' || control.locking) return
  globalPage.value = 'chat'
  if (entry.bot_id && entry.bot_id !== activeBot.value) {
    if (activeMode.value === 'group') {
      activeBot.value = entry.bot_id
      groupInspectorMemberId.value = entry.bot_id
      workspace.value = null
      workspaceError.value = ''
    } else {
      selectBot(entry.bot_id)
    }
    inspectorTab.value = 'screen'
  }
  if (activeMode.value === 'group') groupInspectorView.value = 'member'
  bumpSelection()
  selected.value = entry.id
  task.value = null
  message.value = ''
  view.value = 'detail'
  mobilePane.value = 'inspector'
  sidebarOpen.value = true
  void sync()
}

function selectBot(id: string, fromGroup = ''): void {
  if (view.value === 'control' || control.locking) return
  globalPage.value = 'chat'
  mobilePane.value = 'chat'
  fullWorkspace.value = false
  returnGroupId.value = fromGroup
  if (activeMode.value === 'bot' && activeBot.value === id) return
  bumpSelection()
  activeMode.value = 'bot'
  activeGroup.value = ''
  groupConversation.value = null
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

function selectGroup(id: string): void {
  if (view.value === 'control' || control.locking) return
  globalPage.value = 'chat'
  mobilePane.value = 'chat'
  fullWorkspace.value = false
  returnGroupId.value = ''
  if (activeMode.value === 'group' && activeGroup.value === id) return
  const target = groups.value.find((g) => g.id === id)
  const memberBotId =
    target?.member_ids.find((mid) => bots.value.some((b) => b.id === mid)) ||
    target?.member_ids[0] ||
    activeBot.value
  bumpSelection()
  activeMode.value = 'group'
  activeGroup.value = id
  groupConversation.value = null
  if (memberBotId) {
    activeBot.value = memberBotId
    groupInspectorMemberId.value = memberBotId
  }
  workspace.value = null
  workspaceError.value = ''
  message.value = ''
  task.value = null
  selected.value = ''
  view.value = 'dashboard'
  inspectorTab.value = 'screen'
  groupInspectorView.value = 'overview'
  manageMounted.value = false
  void sync()
}

function home(tab: InspectorTabId = inspectorTab.value): void {
  if (control.locking || view.value === 'control') return
  inspectorTab.value = tab
  if (activeMode.value === 'group') groupInspectorView.value = 'member'
  if (tab === 'manage') manageMounted.value = true
  if (view.value !== 'detail') return
  bumpSelection()
  selected.value = ''
  task.value = null
  message.value = ''
  view.value = 'dashboard'
  void sync()
}

function closeTaskDetail(): void {
  if (activeMode.value === 'group' && groupInspectorView.value === 'overview') showGroupInspectorOverview()
  else home('screen')
}

function showGroupInspectorOverview(): void {
  if (control.locking || view.value === 'control') return
  groupInspectorView.value = 'overview'
  fullWorkspace.value = false
  if (view.value === 'detail') {
    bumpSelection()
    selected.value = ''
    task.value = null
    message.value = ''
    view.value = 'dashboard'
    void sync()
  }
}

function openGroupMemberWorkspace(botId: string, tab: 'screen' | 'files'): void {
  if (control.locking || view.value === 'control') return
  if (activeBot.value !== botId) {
    bumpSelection()
    activeBot.value = botId
    groupInspectorMemberId.value = botId
    workspace.value = null
    workspaceError.value = ''
    void sync()
  }
  groupInspectorView.value = 'member'
  home(tab)
  sidebarOpen.value = true
  mobilePane.value = 'inspector'
}

async function takeoverFromGroup(botId: string, taskId: string): Promise<void> {
  if (control.locking || view.value === 'control') return
  if (activeBot.value !== botId) {
    bumpSelection()
    activeBot.value = botId
    groupInspectorMemberId.value = botId
    workspace.value = null
    workspaceError.value = ''
  }
  groupInspectorView.value = 'member'
  showScreen()
  await action('takeover', { id: taskId, bot_id: botId })
}

function showScreen(): void {
  if (activeMode.value === 'group') groupInspectorView.value = 'member'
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
  if (view.value === 'control') control.wideViewer = false
  if (!isNarrow.value) sidebarOpen.value = false
}

function toggleInspector(): void {
  if (inspectorVisible.value) returnToChat()
  else {
    sidebarOpen.value = true
    mobilePane.value = 'inspector'
  }
}

function showGroupDialog(edit = false): void {
  if (edit && !currentGroup.value) return
  if (!edit && bots.value.length < 2) {
    notify('至少需要 2 个活跃 Bot 才能创建群聊')
    return
  }
  groupEditing.value = edit
  groupError.value = ''
  if (edit && currentGroup.value) {
    groupFormName.value = currentGroup.value.name
    groupFormTopic.value = currentGroup.value.topic
    groupFormMode.value = currentGroup.value.mode === 'mention' ? 'mention' : 'discuss'
    groupFormMemberIds.value = [...currentGroup.value.member_ids]
  } else {
    groupFormName.value = ''
    groupFormTopic.value = ''
    groupFormMode.value = 'discuss'
    groupFormMemberIds.value = bots.value.slice(0, 3).map((b) => b.id)
  }
  groupDialog.value?.showModal()
}

async function saveGroup(): Promise<void> {
  if (groupSaving.value || !groupFormName.value.trim() || groupFormMemberIds.value.length < 2) {
    return
  }
  const payload = {
    name: groupFormName.value.trim(),
    topic: groupFormTopic.value.trim(),
    mode: groupFormMode.value,
    max_rounds: 0,
    member_ids: [...groupFormMemberIds.value],
  }
  const session = auth.value
  const edit = groupEditing.value
  groupSaving.value = true
  groupError.value = ''
  try {
    if (
      !edit &&
      (!groupRequest ||
        groupRequest.name !== payload.name ||
        groupRequest.topic !== payload.topic ||
        groupRequest.mode !== payload.mode ||
        groupRequest.max_rounds !== payload.max_rounds ||
        JSON.stringify(groupRequest.member_ids) !== JSON.stringify(payload.member_ids))
    ) {
      groupRequest = { ...payload, client_request_id: crypto.randomUUID() }
    }
    const saved = edit
      ? await updateGroup(activeGroup.value, payload)
      : await createGroup(groupRequest!)
    if (auth.value !== session) return
    if (!edit) {
      groupRequest = null
      search.value = ''
      groups.value = [...groups.value.filter((g) => g.id !== saved.id), saved]
      selectGroup(saved.id)
      groupConversation.value = { id: saved.id, group: saved, messages: [] }
    } else {
      groups.value = groups.value.map((g) => (g.id === saved.id ? { ...g, ...saved } : g))
      bumpSelection()
      void sync()
    }
    groupDialog.value?.close()
  } catch (err) {
    groupError.value = formatErrorMessage(err)
  } finally {
    groupSaving.value = false
  }
}

async function stopCurrentGroupRun(): Promise<void> {
  if (!currentGroup.value) return
  try {
    await stopGroupRun(currentGroup.value.id)
    notify('已停止群聊讨论')
    void sync()
  } catch (err) {
    notify(formatErrorMessage(err))
  }
}

async function continueCurrentGroupRun(): Promise<void> {
  if (!currentGroup.value || !auth.value?.chat) return
  try {
    await continueGroupRun(currentGroup.value.id)
    void sync()
  } catch (err) {
    notify(formatErrorMessage(err))
  }
}

function showBotDialog(edit = false, tab: BotDialogTab = 'profile', focusName = false): void {
  if (edit && !currentBot.value) return
  if (!edit && needsModelSetup.value) {
    startModelSetup()
    return
  }
  editing.value = edit
  botName.value = edit && currentBot.value ? currentBot.value.name : ''
  botRole.value = edit && currentBot.value ? currentBot.value.role : ''
  botModelProviderId.value = edit && currentBot.value ? currentBot.value.model_provider_id || '' : ''
  botModelId.value = edit && currentBot.value ? currentBot.value.model_id || '' : ''
  botHostControl.value = edit && currentBot.value ? currentBot.value.host_control || 'standard' : 'standard'
  botMcpIds.value = edit && currentBot.value ? [...(currentBot.value.mcp_servers ?? [])] : []
  botSkillIds.value = edit && currentBot.value ? [...(currentBot.value.skills ?? [])] : []
  botError.value = ''
  appearance.value =
    edit && currentBot.value
      ? normalizeAppearance(currentBot.value.appearance)
      : randomAppearance()
  botDialog.value?.showModal(tab, focusName)
}

async function saveBot(): Promise<void> {
  if (botSaving.value || !botName.value.trim()) return
  const payload = {
    name: botName.value.trim(),
    role: botRole.value.trim(),
    appearance: normalizeAppearance(appearance.value),
    host_control: botHostControl.value,
    model_provider_id: botModelProviderId.value,
    model_id: botModelId.value,
    mcp_servers: [...botMcpIds.value],
    skills: [...botSkillIds.value],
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
        (botRequest.host_control ?? 'standard') !== payload.host_control ||
        botRequest.model_provider_id !== payload.model_provider_id ||
        botRequest.model_id !== payload.model_id ||
        JSON.stringify(botRequest.mcp_servers ?? []) !== JSON.stringify(payload.mcp_servers) ||
        JSON.stringify(botRequest.skills ?? []) !== JSON.stringify(payload.skills) ||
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

async function switchBotModel(val: string): Promise<void> {
  const bot = currentBot.value
  if (!bot) return
  const idx = val.indexOf('\0')
  const model_provider_id = idx >= 0 ? val.slice(0, idx) : ''
  const model_id = idx >= 0 ? val.slice(idx + 1) : ''
  try {
    const updatedBot = await updateBotUI(bot.id, { model_provider_id, model_id })
    bots.value = bots.value.map((b) => (b.id === bot.id ? { ...b, ...updatedBot } : b))
    notify(model_id ? `已切换为 ${model_id}` : '已恢复使用全局默认模型')
  } catch (err) {
    notify(formatErrorMessage(err))
  }
}

async function action(
  kind: ControlActionKind,
  entry?: ScreenEntry | (Partial<Task> & { saved_revision?: string }),
): Promise<void> {
  await control.runAction(kind, entry)
}

async function restoreWorkspace(candidates: WorkspaceRestore): Promise<void> {
  if (control.locking || !candidates.revision) return
  const bot = activeBot.value
  const marker = selection.value
  const confirmed = await requestConfirmation({
    title: isNarrow.value ? '重新访问站点' : '重新打开已保存页面？',
    text: isNarrow.value
      ? '将重新打开已保存的站点。\n表单、历史和页面状态无法恢复。'
      : '将重新访问这些网站。网页表单、历史记录和页面状态无法恢复。',
    confirm: '重新打开',
    icon: isNarrow.value ? 'globe' : 'refresh',
    tone: 'primary',
  })
  if (
    !confirmed ||
    control.locking ||
    marker !== selection.value ||
    bot !== activeBot.value ||
    workspace.value?.restore_candidates?.revision !== candidates.revision
  ) {
    return
  }
  control.locking = true
  workspaceError.value = ''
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
  void sendMessage(id, false, [], value)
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
      scheduleSync(['workspace'])
    }
  }, 2500)

  window.addEventListener('beforeunload', fileDraftBeforeUnload)
  window.addEventListener('keydown', globalShortcut)

  try {
    auth.value = await getSession()
  } catch (err) {
    try {
      if (!(err instanceof ApiError) || err.status !== 401) throw err
      setup.value = await getSetupStatus()
    } catch {
      sessionCheck.value = 'failed'
      return
    }
  }

  sessionCheck.value = 'ready'
  if (auth.value) {
    restoreActiveBot()
    startEvents()
    void loadModelProviders()
    void loadSystemUpdateStatus()
  }
})

onBeforeUnmount(() => {
  signedOut()
  clearInterval(workspaceTimer)
  clearInterval(restartPollTimer)
  window.removeEventListener('keydown', globalShortcut)
  window.removeEventListener('beforeunload', fileDraftBeforeUnload)
})
</script>

<template>
  <main v-if="sessionCheck !== 'ready'" class="session-status">
    <p v-if="sessionCheck === 'checking'" role="status">正在连接 Botora…</p>
    <p v-else role="alert">无法连接到工作台，请刷新重试。</p>
  </main>

  <AuthScreen
    v-else-if="!auth"
    ref="authScreen"
    :setup="setup"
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
      'workspace-hub-mode': globalPage !== 'chat' && view !== 'control',
      'workspace-settings-page': settingsPageActive,
      'workspace-group': activeMode === 'group',
      'expanded-workspace': globalPage === 'chat' && fullWorkspace && view !== 'control',
      'inspector-closed': !sidebarOpen && view !== 'control',
      'in-control': view === 'control',
      'viewer-wide':
        view === 'control' &&
        (control.publicFrame || control.interactiveWeb || control.hostDesktop) &&
        control.wideViewer,
    }"
  >
    <BotSidebar
      :bots="bots"
      :filtered-bots="filteredBots"
      :active-bot="activeBot"
      :groups="groups"
      :filtered-groups="filteredGroups"
      :active-group="activeGroup"
      :active-mode="activeMode"
      :search="search"
      :global-page="globalPage"
      :can-manage-settings="Boolean(auth.settings)"
      :token-usage-enabled="auth.token_usage_enabled"
      :needs-model-setup="needsModelSetup"
      :view="view"
      :locking="control.locking"
      :status="status"
      :sync-error="syncError"
      :updated="updated"
      :update-ready="Boolean(systemUpdate?.ready_to_install)"
      :update-available="Boolean(systemUpdate?.update_available)"
      :get-menu-items="botActions"
      :on-menu-open="botMenu.open"
      :on-menu-keyboard="botMenu.keyboard"
      :on-menu-press-start="botMenu.start"
      :on-menu-move="botMenu.move"
      :on-menu-cancel="botMenu.cancel"
      :on-menu-click="botMenu.click"
      :get-group-menu-items="groupActions"
      :on-group-menu-open="groupMenu.open"
      :on-group-menu-keyboard="groupMenu.keyboard"
      :on-group-menu-press-start="groupMenu.start"
      @update:search="search = $event"
      @create="showBotDialog()"
      @create-group="showGroupDialog()"
      @select="selectBot"
      @select-group="selectGroup"
      @navigate="navigateGlobal"
      @settings="openSettings('general', isNarrow && mobilePane === 'list' ? 'list' : 'chat')"
      @account="openAccountMenu"
    />

    <main class="chat-pane">
      <GlobalRoutinesView
        v-if="globalPage === 'routines'"
        :bots="bots"
        :revision="routineRevision"
        @back="globalPage = 'chat'; mobilePane = 'list'"
        @open-bot="selectBot($event)"
        @task="openChatTask($event)"
      />
      <GlobalFilesView
        v-else-if="globalPage === 'files'"
        :bots="bots"
        @back="globalPage = 'chat'; mobilePane = 'list'"
      />
      <TokenUsageView
        v-else-if="globalPage === 'usage'"
        :bots="bots"
        @back="globalPage = 'chat'; mobilePane = 'chat'"
      />
      <template v-else>
      <header class="chat-head" :class="{ 'group-chat-head': activeMode === 'group' }">
        <button
          class="icon-button mobile-only"
          type="button"
          aria-label="返回 Bot 列表"
          title="会话列表"
          :disabled="view === 'control' || control.locking"
          @click="mobilePane = 'list'"
        >
          <Icon name="back" />
        </button>

        <template v-if="activeMode === 'group' && currentGroup">
          <span class="group-row-avatar mobile-only head-group-glyph" aria-hidden="true">
            <Icon name="users" :size="18" />
          </span>
          <span class="group-avatar-stack head-group-avatars desktop-only" aria-hidden="true">
            <BotAvatar
              v-for="member in currentGroupMembers.slice(0, 3)"
              :id="member.id"
              :key="member.id"
              :appearance="member.appearance"
              :state="member.task?.state"
              static
            />
          </span>
          <div class="chat-heading">
            <h1 id="chat-title" tabindex="-1">{{ currentGroup.name }}</h1>
            <span class="chat-context">
              {{ currentGroupMembers.length }} 位成员
            </span>
          </div>
          <div class="chat-head-actions">
            <span v-if="groupStatus" class="badge" data-state="running">
              {{ groupStatus }}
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
              v-else
              class="header-inspector"
              type="button"
              aria-label="群协作与工作区"
              aria-controls="bot-inspector"
              :aria-expanded="inspectorVisible"
              @click="toggleInspector"
            >
              <Icon name="panel" :size="17" /><span>群协作</span>
            </button>
            <button
              v-if="view !== 'control'"
              class="icon-button"
              type="button"
              aria-label="群聊更多操作"
              @click="groupMenu.open($event, groupActions(currentGroup, true), currentGroup.name, currentGroup)"
            >
              <Icon name="more" :size="16" />
            </button>
          </div>
        </template>

        <template v-else>
          <BotAvatar
            v-if="currentBot"
            :id="currentBot.id"
            :appearance="currentBot.appearance"
            :state="activeTask?.state"
          />
          <div class="chat-heading">
            <h1 id="chat-title" tabindex="-1">{{ currentBot?.name || 'Botora' }}</h1>
            <button
              v-if="returnGroupId && groups.some((g) => g.id === returnGroupId)"
              type="button"
              class="group-return-pill"
              @click="selectGroup(returnGroupId)"
            >
              <Icon name="left" :size="12" /> 返回群协作
            </button>
            <span v-if="botStatus" class="badge" :data-state="activeTask?.state">
              {{ botStatus }}
            </span>
            <div
              v-if="currentBot && modelProviders.length && view !== 'control'"
              class="bot-model-pill"
            >
              <Icon class="bot-model-mark" name="sparkle" :size="15" />
              <DarkSelect
                :model-value="currentBot.model_provider_id && currentBot.model_id ? `${currentBot.model_provider_id}\0${currentBot.model_id}` : ''"
                :options="headerModelOptions"
                variant="pill"
                aria-label="切换此 Bot 模型"
                @change="switchBotModel"
              />
            </div>
            <span
              v-if="currentBot"
              class="chat-context"
              :class="{ attention: needsAttention }"
            >
              {{ botStatus || 'Bot 对话' }}
            </span>
          </div>
          <div class="chat-head-actions">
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
              <Icon name="panel" :size="17" /><span>工作区</span>
            </button>
            <button
              v-if="currentBot && view !== 'control'"
              class="icon-button"
              type="button"
              aria-label="Bot 更多操作"
              @click="botMenu.open($event, botActions(currentBot, true), currentBot.name, currentBot)"
            >
              <Icon name="more" :size="16" />
            </button>
          </div>
        </template>
      </header>

      <div
        v-if="syncError || status === '正在重连'"
        class="chat-connection"
        role="status"
      >
        <Icon name="refresh" :size="15" />
        <span>{{ syncError || '实时连接断开' }}</span>
        <button type="button" @click="startEvents">
          重试
        </button>
      </div>

      <div
        v-if="showUpdateBanner && view !== 'control'"
        class="update-ready-banner"
        role="status"
      >
        <Icon name="download" :size="15" />
        <span>
          <strong>新版本 v{{ systemUpdate?.staged_version }} 已就绪</strong>
          <small>已通过完整性校验，点击后将自动备份数据并重启</small>
        </span>
        <div class="update-banner-actions">
          <button
            type="button"
            class="accent"
            :disabled="updateApplying"
            @click="triggerBannerUpdate"
          >
            {{ updateApplying ? '正在准备…' : '更新并重启' }}
          </button>
          <button
            type="button"
            @click="openSettings('general', 'chat', 'update')"
          >
            详情
          </button>
          <button
            type="button"
            class="icon-button"
            aria-label="暂不提示此版本"
            @click="updateBannerDismissed = systemUpdate?.staged_version || ''"
          >
            <Icon name="close" :size="12" />
          </button>
        </div>
      </div>

      <div
        v-if="activeMode === 'bot' && needsAttention && activeTask?.notice && view !== 'control'"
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

      <GroupChatPanel
        v-if="activeMode === 'group' && currentGroup"
        :key="`group-${currentGroup.id}`"
        :group="currentGroup"
        :bots="bots"
        :groups="groups"
        :forwarded-images="forwardedGroupImages[currentGroup.id] || []"
        :draft="groupDrafts[currentGroup.id] || ''"
        :submission="groupSubmissions[currentGroup.id]"
        :conversation="groupConversation"
        :live-chat="liveChat"
        :session="auth"
        :task-state="formatTaskState"
        :visible="chatVisible"
        :controls-active="view !== 'control' && !control.locking"
        @update:draft="handleGroupDraftChange"
        @send="sendGroupChatMessage(currentGroup.id, false, $event)"
        @refresh="sync"
        @retry-send="sendGroupChatMessage(currentGroup.id, true)"
        @abandon-send="abandonGroupSend(currentGroup.id)"
        @task="openChatTask"
        @takeover-bot="takeoverFromGroup"
        @forward-image-group="forwardImageToGroup"
        @consume-forwarded-images="consumeForwardedImages(currentGroup.id)"
        @edit-group="showGroupDialog(true)"
        @settings="openSettings('general', 'chat')"
      />
      <ChatPanel
        v-else-if="currentBot"
        :key="`bot-${currentBot.id}`"
        :bot="currentBot"
        :bots="bots"
        :groups="groups"
        :draft="drafts[currentBot.id] || ''"
        :submission="submissions[currentBot.id]"
        :conversation="conversation"
        :live-chat="liveChat"
        :workspace="workspace"
        :session="auth"
        :task-state="formatTaskState"
        :visible="chatVisible"
        :controls-active="view !== 'control' && !control.locking"
        @update:draft="handleDraftChange"
        @send="sendMessage(currentBot.id, false, $event)"
        @refresh="sync"
        @resend="handleResend"
        @retry-send="sendMessage(currentBot.id, true)"
        @abandon-send="abandonSend(currentBot.id)"
        @task="openChatTask"
        @skill-draft="openSkillDraft"
        @takeover="action('takeover', $event)"
        @forward-image-group="forwardImageToGroup"
        @settings="openSettings('general', 'chat')"
      />
      <section v-else-if="updated && !syncError && !bots.length" class="no-bots" aria-labelledby="first-bot-title">
        <span class="no-bots-icon">
          <Icon :name="needsModelSetup ? 'sparkle' : 'bot'" :size="24" />
        </span>
        <p v-if="auth.settings" class="no-bots-step">第 {{ needsModelSetup ? 1 : 2 }} 步，共 2 步</p>
        <h2 id="first-bot-title">{{ needsModelSetup ? '配置模型 API' : '创建第一个 Bot' }}</h2>
        <p v-if="auth.settings">
          {{ needsModelSetup
            ? '填写 API 地址和密钥，然后选择模型。'
            : '给 Bot 起个名字，就可以开始对话。' }}
        </p>
        <button v-if="needsModelSetup" type="button" class="accent" @click="startModelSetup">
          <Icon name="arrowRight" :size="14" />配置 API
        </button>
        <button v-else ref="createFirstBotButton" type="button" class="accent" @click="showBotDialog(false, 'profile', true)">
          <Icon name="plus" :size="14" />新建 Bot
        </button>
      </section>
      <p v-if="message && view === 'dashboard'" role="alert" class="error chat-error">
        {{ message }}
      </p>
      </template>
    </main>

    <aside
      v-if="currentBot || (activeMode === 'group' && currentGroup)"
      id="bot-inspector"
      class="inspector"
      :aria-label="activeMode === 'group' ? '群协作与工作区' : 'Bot 工作区'"
    >
      <header v-if="view !== 'control'" class="inspector-head">
        <button
          class="icon-button mobile-only"
          type="button"
          :aria-label="view === 'detail' ? '返回工作区' : '返回对话'"
          @click="view === 'detail' ? closeTaskDetail() : returnToChat()"
        >
          <Icon name="back" />
        </button>
        <div class="inspector-heading">
          <h2 id="workspace-title" tabindex="-1">
            {{
              view === 'detail' && isNarrow
                ? '任务详情'
                : activeMode === 'group' && currentGroup
                  ? fullWorkspace
                    ? `${currentGroup.name} · ${groupInspectorView === 'overview' ? '群协作' : currentBot?.name || '成员工作区'}`
                    : '群协作'
                  : fullWorkspace && currentBot
                    ? `${currentBot.name} · ${inspectorTabs.find((t) => t.id === inspectorTab)?.name}`
                    : '工作区'
            }}
          </h2>
        </div>
        <button
          v-if="view === 'dashboard'"
          class="icon-button mobile-only"
          type="button"
          aria-label="工作区更多操作"
          @click="openAccountMenu"
        >
          <Icon name="more" :size="16" />
        </button>
        <button
          v-if="fullWorkspace"
          class="text-button desktop-only inspector-back-btn"
          type="button"
          title="退出全屏工作区（Esc）"
          @click="fullWorkspace = false"
        >
          <Icon name="back" :size="13" /> 返回对话
        </button>
        <button
          class="icon-button desktop-only"
          type="button"
          :title="fullWorkspace ? '缩小工作区' : '展开工作区'"
          :aria-label="fullWorkspace ? '缩小工作区' : '展开工作区'"
          @click="fullWorkspace = !fullWorkspace"
        >
          <Icon name="expand" :size="15" />
        </button>
        <button
          class="icon-button desktop-only"
          type="button"
          title="收起工作区"
          aria-label="收起工作区"
          @click="returnToChat"
        >
          <Icon name="close" />
        </button>
      </header>

      <nav v-if="view !== 'control' && !(view === 'detail' && isNarrow) && activeMode === 'group' && currentGroup && (groupInspectorView === 'member' || view === 'detail' || isNarrow)" class="inspector-tabs" aria-label="群工作区分区">
        <button
          data-tab="group"
          type="button"
          :aria-pressed="groupInspectorView === 'overview' && view === 'dashboard'"
          :disabled="control.locking"
          @click="showGroupInspectorOverview"
        >
          <Icon name="users" :size="16" />群协作
        </button>
        <button
          data-tab="screen"
          type="button"
          :aria-pressed="groupInspectorView === 'member' && inspectorTab === 'screen' && view === 'dashboard'"
          :disabled="control.locking || !currentBot"
          @click="home('screen')"
        >
          <Icon name="screen" :size="16" />成员画面
        </button>
        <button
          data-tab="files"
          type="button"
          :aria-pressed="groupInspectorView === 'member' && inspectorTab === 'files' && view === 'dashboard'"
          :disabled="control.locking || !currentBot"
          @click="home('files')"
        >
          <Icon name="folder" :size="16" />成员文件
        </button>
      </nav>
      <nav v-else-if="view !== 'control' && !(view === 'detail' && isNarrow) && activeMode !== 'group'" class="inspector-tabs" aria-label="工作区分区">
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
        v-if="activeMode === 'group' && currentGroup && view === 'dashboard' && groupInspectorView === 'member' && currentGroupMembers.length"
        class="group-member-switcher"
      >
        <button
          v-for="member in currentGroupMembers"
          :key="member.id"
          type="button"
          class="group-member-chip"
          :class="{ active: currentBot?.id === member.id }"
          @click="openGroupMemberWorkspace(member.id, inspectorTab === 'files' ? 'files' : 'screen')"
        >
          <BotAvatar :id="member.id" :appearance="member.appearance" static />
          <span>{{ member.name }}</span>
        </button>
      </div>

      <div
        :key="view === 'control' ? 'control' : `work-${activeMode}-${currentBot?.id || currentGroup?.id || 'none'}`"
        ref="inspectorContent"
        class="inspector-content"
      >
        <GroupInspector
          v-if="activeMode === 'group' && currentGroup && view === 'dashboard' && groupInspectorView === 'overview'"
          :group="currentGroup"
          :bots="bots"
          :selected-member-id="groupInspectorMemberId || activeBot"
          :default-model-label="defaultModelLabel"
          @select-member="selectBot($event, currentGroup.id)"
          @open-bot-workspace="openGroupMemberWorkspace"
          @edit-group="showGroupDialog(true)"
          @stop-run="stopCurrentGroupRun"
          @continue-run="continueCurrentGroupRun"
        />

        <ScreenPreview
          v-if="currentBot && view !== 'control'"
          v-show="view === 'dashboard' && inspectorTab === 'screen' && (activeMode === 'bot' || groupInspectorView === 'member')"
          :bot="currentBot"
          :workspace="workspace"
          :error="workspaceError"
          :locked="control.locking"
          :opening="control.openingReview"
          :login-url="auth.browser_login_url"
          :enabled="inspectorVisible && view === 'dashboard' && inspectorTab === 'screen' && (activeMode === 'bot' || groupInspectorView === 'member')"
          @task="openTask"
          @takeover="action('takeover', $event)"
          @release="action('release', $event)"
          @login="openLoginSession"
          @restore="restoreWorkspace"
        />

        <WorkspaceFiles
          v-if="currentBot && view !== 'control'"
          v-show="view === 'dashboard' && inspectorTab === 'files' && (activeMode === 'bot' || groupInspectorView === 'member')"
          :bot="currentBot"
          :drafts="fileDrafts"
          :active="inspectorVisible && view === 'dashboard' && inspectorTab === 'files' && (activeMode === 'bot' || groupInspectorView === 'member')"
        />

        <BotManagePanel
          v-if="manageMounted && currentBot && view !== 'control'"
          v-show="view === 'dashboard' && inspectorTab === 'manage' && (activeMode === 'bot' || groupInspectorView === 'member')"
          v-model:section="manageSection"
          :bot="currentBot"
          :task-state="activeTask?.state"
          :routine-revision="routineRevision"
          :providers="modelProviders"
          :mcp-servers="availableMCPServers"
          :skills="availableSkills"
          :default-model-label="defaultModelLabel"
          @appearance="showBotDialog(true, 'appearance')"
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
          :is-narrow="isNarrow"
          @back="closeTaskDetail"
          @retry="message = ''; sync()"
          @refresh="sync"
          @action="action($event)"
          @task="openTask"
          @skill-draft="openSkillDraft"
        />

        <RemoteViewer
          v-if="view === 'control'"
          :control="control"
          :task="task"
          :bot="currentBot"
          :session="auth"
          :is-narrow="isNarrow"
          @back="returnToChat"
          @refresh="sync"
        >
          <template #actions>
            <footer class="control-row handback">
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
                      : control.savedReview
                        ? '交还 Bot'
                        : releaseButtonLabel(task)
                  }}
                </button>
              </template>
            </footer>
          </template>
        </RemoteViewer>
      </div>
    </aside>

    <BotFormDialog
      ref="botDialog"
      v-model:name="botName"
      v-model:role="botRole"
      v-model:appearance="appearance"
      v-model:host-control="botHostControl"
      v-model:model-provider-id="botModelProviderId"
      v-model:model-id="botModelId"
      v-model:mcp-ids="botMcpIds"
      v-model:skill-ids="botSkillIds"
      :editing="editing"
      :saving="botSaving"
      :error="botError"
      :providers="modelProviders"
      :mcp-servers="availableMCPServers"
      :skills="availableSkills"
      :default-model-label="defaultModelLabel"
      @save="saveBot"
    />

    <GroupFormDialog
      ref="groupDialog"
      v-model:name="groupFormName"
      v-model:topic="groupFormTopic"
      v-model:mode="groupFormMode"
      v-model:member-ids="groupFormMemberIds"
      :bots="bots"
      :editing="groupEditing"
      :saving="groupSaving"
      :error="groupError"
      @save="saveGroup"
    />

    <ContextMenu
      v-if="botMenu.menu.value"
      :menu="botMenu.menu.value"
      @close="botMenu.close()"
      @action="handleBotMenuAction"
    />

    <ContextMenu
      v-if="groupMenu.menu.value"
      :menu="groupMenu.menu.value"
      @close="groupMenu.close()"
      @action="handleGroupMenuAction"
    />

    <ContextMenu
      v-if="accountMenu.menu.value"
      :menu="accountMenu.menu.value"
      @close="accountMenu.close()"
      @action="handleAccountMenuAction"
    />

    <ChatModelPicker
      v-if="mobileModelOpen && isNarrow && currentBot"
      :options="headerModelOptions"
      :value="currentBot.model_provider_id && currentBot.model_id ? `${currentBot.model_provider_id}\0${currentBot.model_id}` : ''"
      @change="switchBotModel"
      @close="mobileModelOpen = false"
    />

    <ConfirmDialog
      v-if="confirmation"
      v-bind="confirmation"
      @confirm="resolveConfirmation(true)"
      @close="resolveConfirmation(false)"
    />

    <ConfirmDialog
      v-if="deleteTarget"
      title="删除 Bot"
      :text="`删除「${deleteTarget.name}」？\n它将从列表移除，定时例程会停止。`"
      :icon="isNarrow ? 'bot' : 'delete'"
      :busy="deleteBusy"
      :error="deleteError"
      @close="deleteTarget = null"
      @confirm="removeBot"
    />

    <ConfirmDialog
      v-if="groupDeleteTarget"
      title="删除群聊"
      :text="`删除「${groupDeleteTarget.name}」？\n群内协作记录将从列表移除。`"
      icon="users"
      :busy="groupDeleteBusy"
      :error="groupDeleteError"
      @close="groupDeleteTarget = null"
      @confirm="removeGroup"
    />

    <ToastNotification :message="toast" />

    <MobileNav
      :mobile-pane="mobilePane"
      :view="view"
      :current-bot="currentBot"
      :session="auth"
      :global-page="globalPage"
      @update:mobile-pane="leaveSettingsIfNeeded(() => { globalPage = 'chat'; mobilePane = $event })"
      @inspector="leaveSettingsIfNeeded(() => { globalPage = 'chat'; sidebarOpen = true; mobilePane = 'inspector' })"
      @usage="leaveSettingsIfNeeded(() => openTokenUsage())"
      @settings="openSettings('general', 'chat')"
    />

    <ApplicationSettings
      v-if="appSettings && auth.settings"
      ref="appSettingsRef"
      :session="auth"
      :setup-model="appSettings === 'first-model'"
      :page="isNarrow"
      :update-status="systemUpdate"
      :initial-tab="settingsInitialTab"
      :skill-draft-refresh="skillDraftRefresh"
      @close="closeSettings"
      @session="updateSession"
      @update-status="systemUpdate = $event"
      @restarting="handleRestartForUpdate"
      @skill-draft="openSkillDraft($event, false)"
      @expired="signedOut"
    />

    <SkillDraftDialog
      v-if="skillDraft"
      :key="skillDraft.taskId"
      :task-id="skillDraft.taskId"
      :create="skillDraft.create"
      :bots="bots"
      @close="closeSkillDraft"
      @expired="signedOut"
    />

    <div
      v-if="restartingUpdate.active"
      class="update-restarting-overlay"
      role="status"
      aria-live="polite"
    >
      <div class="update-restarting-card">
        <Icon name="refresh" :size="22" />
        <h3>
          正在备份并更新 Botora{{ restartingUpdate.version ? `（v${restartingUpdate.version}）` : '' }}…
        </h3>
        <p class="muted small">服务正在安全停机、替换程序并重新启动，完成后将自动刷新页面。</p>
      </div>
    </div>
  </div>
</template>
