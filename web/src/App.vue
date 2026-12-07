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
  continueGroupRun,
  createBot,
  createGroup,
  getSession,
  getSetupStatus,
  loginSession,
  logoutSession,
  reorderBots,
  reorderGroups,
  restoreWorkspacePages,
  setCsrfProvider,
  setupAdmin,
  stopGroupRun,
  updateBot,
  updateBotUI,
  updateGroup,
  updateGroupUI,
} from '@/api'
import AuthScreen, { type AuthSubmitPayload } from '@/components/auth/AuthScreen.vue'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import BotFormDialog from '@/components/bot/BotFormDialog.vue'
import BotModelControl from '@/components/chat/BotModelControl.vue'
import ChatModelPicker from '@/components/chat/ChatModelPicker.vue'
import ChatPanel from '@/components/chat/ChatPanel.vue'
import GroupChatPanel from '@/components/chat/GroupChatPanel.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import ContextMenu from '@/components/common/ContextMenu.vue'
import Icon from '@/components/common/Icon.vue'
import ToastNotification from '@/components/common/ToastNotification.vue'
import GroupAvatar from '@/components/group/GroupAvatar.vue'
import GroupFormDialog from '@/components/group/GroupFormDialog.vue'
import GroupInspector from '@/components/group/GroupInspector.vue'
import BotSidebar from '@/components/layout/BotSidebar.vue'
import MobileNav from '@/components/layout/MobileNav.vue'
import OnboardingCard from '@/components/layout/OnboardingCard.vue'
import TaskDetailView from '@/components/task/TaskDetail.vue'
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
import { useMessageSubmissions } from '@/composables/useMessageSubmissions'
import { useModelCatalog } from '@/composables/useModelCatalog'
import { useLocale } from '@/composables/useLocale'
import { CHATGPT_USAGE_MANAGE_URL, normalizeAuthType } from '@/utils/settings'
import { useSystemUpdate } from '@/composables/useSystemUpdate'
import { useToast } from '@/composables/useToast'
import { normalizeAppearance, randomAppearance } from '@/utils/avatarSvg'
import { syncInspectorScrollbarVar } from '@/utils/chatTurn'
import {
  formatErrorMessage,
  formatTaskState,
} from '@/utils/format'
import { formatReasoningEffortLabel } from '@/utils/settings'
import { createClientRequestId } from '@/utils/requestId'
import {
  ApiError,
  type Bot,
  type ChatGroup,
  type ContextMenuItem,
  type CreateBotPayload,
  type CreateGroupPayload,
  type HostControlLevel,
  type MessageQuote,
  type NormalizedBotAppearance,
  type ReasoningEffort,
  type ReorderPayload,
  type SessionInfo,
  type SetupStatus,
  type Task,
  type WorkspaceDraft,
  type WorkspaceRestore,
} from '@/types'

type InspectorTabId = 'screen' | 'files' | 'manage'
type GlobalPage = 'chat' | 'routines' | 'files' | 'usage' | 'settings'
type BotDialogTab = 'profile' | 'appearance' | 'permissions'

const ApplicationSettings = defineAsyncComponent(() => import('@/components/settings/ApplicationSettings.vue'))
const BotManagePanel = defineAsyncComponent(() => import('@/components/bot/BotManagePanel.vue'))
const GlobalFilesView = defineAsyncComponent(() => import('@/components/global/GlobalFilesView.vue'))
const GlobalRoutinesView = defineAsyncComponent(() => import('@/components/global/GlobalRoutinesView.vue'))
const RemoteViewer = defineAsyncComponent(() => import('@/components/workspace/RemoteViewer.vue'))
const SkillDraftDialog = defineAsyncComponent(() => import('@/components/settings/SkillDraftDialog.vue'))
const TokenUsageView = defineAsyncComponent(() => import('@/components/global/TokenUsageView.vue'))

const inspectorTabs = computed(() => [
  { id: 'screen', name: t('app.tabScreen'), icon: 'screen' },
  { id: 'files', name: t('app.tabFiles'), icon: 'folder' },
  { id: 'manage', name: t('app.tabManage'), icon: 'sliders' },
] as const)

const auth = ref<SessionInfo | null>(null)
setCsrfProvider(() => auth.value?.csrf)

const sessionCheck = ref<'checking' | 'ready' | 'failed'>('checking')
const message = ref('')
const setup = ref<SetupStatus | null>(null)
const appSettings = ref<'general' | 'first-model' | null>(null)
const settingsInitialTab = ref<'model' | 'mcp' | 'skills' | 'password' | 'vault' | 'remote' | 'system' | 'update'>('model')
const appSettingsRef = ref<InstanceType<typeof ApplicationSettings> | null>(null)
const skillDraft = ref<{ taskId: string; create: boolean } | null>(null)
const skillDraftRefresh = ref(0)
const settingsReturnPane = ref<'list' | 'chat'>('list')
const onboardingCard = ref<InstanceType<typeof OnboardingCard> | null>(null)
const authScreen = ref<InstanceType<typeof AuthScreen> | null>(null)

const setupToken = ref(
  typeof location !== 'undefined'
    ? new URLSearchParams(location.hash.slice(1)).get('setup') || ''
    : '',
)
if (setupToken.value && typeof history !== 'undefined') {
  history.replaceState(history.state, '', location.pathname + location.search)
}

const activeBotStorageKey = 'botora.activeBot'
const activeGroupStorageKey = 'botora.activeGroup'
const activeMode = ref<'bot' | 'group'>('bot')
const activeBot = ref('')
const activeGroup = ref('')
const selected = ref('')
const view = ref<'dashboard' | 'detail' | 'control'>('dashboard')
const detailReturnTarget = ref<'workspace' | 'chat'>('workspace')
const inspectorTab = ref<InspectorTabId>('screen')
const groupInspectorView = ref<'overview' | 'member'>('overview')
const groupInspectorMemberId = ref('')
const manageMounted = ref(false)
const fullWorkspace = ref(false)
const globalPage = ref<GlobalPage>('chat')
const manageSection = ref<'profile' | 'preferences' | 'routines'>('profile')

const fileDrafts = ref<Record<string, WorkspaceDraft>>({})

const search = ref('')
const isNarrow = useMediaQuery('(max-width: 850px)')
const mobilePane = ref<'list' | 'chat' | 'inspector'>(isNarrow.value ? 'list' : 'chat')
const sidebarOpen = ref(false)
const settingsPageActive = computed(() => Boolean(isNarrow.value && appSettings.value && globalPage.value === 'settings'))
const settingsSubpageActive = computed(() =>
  Boolean(settingsPageActive.value && (appSettings.value === 'first-model' || appSettingsRef.value?.isSubpage)),
)
const showMobileNav = computed(() => {
  if (!isNarrow.value || view.value === 'control') return false
  if (globalPage.value === 'chat') return mobilePane.value === 'list'
  if (globalPage.value === 'usage') return true
  if (globalPage.value === 'settings') return Boolean(appSettings.value && !settingsSubpageActive.value)
  return false
})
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

const groupEditing = ref(false)
const groupFormName = ref('')
const groupFormTopic = ref('')
const groupFormMode = ref<'discuss' | 'mention'>('discuss')
const groupFormMemberIds = ref<string[]>([])
const groupFormAvatarImageId = ref('')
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

const {
  modelProviders,
  availableMCPServers,
  availableSkills,
  defaultProviderId,
  defaultModelLabel,
  headerModelOptions,
  chatGPTOAuthState,
  loadModelProviders,
  resetModelCatalog,
} = useModelCatalog(auth)

const { t } = useLocale()

const activeChatGPTProvider = computed(() => {
  const pid = currentBot.value?.model_provider_id || defaultProviderId.value
  if (!pid) return undefined
  const prov = modelProviders.value.find((p) => p.id === pid)
  return prov && normalizeAuthType(prov.auth_type) === 'chatgpt_oauth' ? prov : undefined
})

const activeChatGPTAccount = computed(() => {
  const id = activeChatGPTProvider.value?.oauth_account_id
  if (!id || !chatGPTOAuthState.value) return undefined
  return chatGPTOAuthState.value.accounts.find((a) => a.id === id)
})

const {
  systemUpdate,
  updateBannerDismissed,
  updateApplying,
  restartingUpdate,
  showUpdateBanner,
  loadSystemUpdateStatus,
  handleRestartForUpdate,
  triggerBannerUpdate,
  resetSystemUpdateState,
} = useSystemUpdate({
  auth,
  stopEvents: () => stopEvents(),
  onSignedOut: signedOut,
  onBeforeRestart: () => { appSettings.value = null },
  notify,
  openUpdateSettings: () => openSettings('general', 'chat', 'update'),
})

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
    notify(t('app.reminderToast', { summary }))
  },
  onRoutineFailure: (text) => notify(text),
  onRoutineChange: () => { routineRevision.value += 1 },
  onSystemUpdate: (st) => { systemUpdate.value = st },
})

const {
  bots,
  groups,
  applyBots,
  applyGroups,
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

const {
  drafts,
  groupDrafts,
  forwardedGroupImages,
  submissions,
  groupSubmissions,
  hasPendingSend,
  sendMessage,
  abandonSend,
  sendGroupChatMessage,
  abandonGroupSend,
  forwardImageToGroup,
  consumeForwardedImages,
  resetSubmissions,
} = useMessageSubmissions({
  auth,
  groups,
  isNarrow,
  sessionCycle: () => sessionCycle,
  onSignedOut: signedOut,
  sync,
  requestConfirmation,
  notify,
  selectGroup: (id) => selectGroup(id),
})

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
    : !(view.value === 'control' && (control.interactiveWeb || control.hostDesktop) && control.wideViewer),
)

const filteredBots = computed(() => {
  const needle = search.value.trim().toLowerCase()
  return [...bots.value]
    .filter((b) =>
      !needle ||
      [b.name, b.role, b.preview].some((s) => s?.toLowerCase().includes(needle)),
    )
    .sort((a, b) => Number(b.pinned) - Number(a.pinned))
})

const filteredGroups = computed(() => {
  const needle = search.value.trim().toLowerCase()
  return [...groups.value]
    .filter((g) =>
      !needle ||
      [g.name, g.topic, g.preview].some((s) => s?.toLowerCase().includes(needle)),
    )
    .sort((a, b) => Number(b.pinned) - Number(a.pinned))
})

const activeTask = computed(() => workspace.value?.task ?? currentBot.value?.task)
const needsAttention = computed(() =>
  ATTENTION_STATES.has(activeTask.value?.state ?? ''),
)
const attentionAction = computed(() => {
  if (workspace.value?.can_takeover && workspace.value?.task?.id === activeTask.value?.id) {
    const hasHostDesktop = workspace.value.pages?.some((p) => p.host_desktop)
    const hasWebPage = workspace.value.pages?.some((p) => !p.host_desktop)
    if (hasHostDesktop && !hasWebPage) {
      return activeTask.value?.state === 'manual' ? t('app.reTakeoverDesktop') : t('chat.takeoverDesktop')
    }
    return activeTask.value?.state === 'manual' ? t('app.reTakeoverBot') : t('app.takeoverBot')
  }
  return activeTask.value?.state === 'manual' ? t('app.viewTakeoverStatus') : t('app.viewScreen')
})
const botStatus = computed(() =>
  [
    ['running', 'pausing', 'waiting_user', 'manual'].includes(activeTask.value?.state ?? '')
      ? formatTaskState(activeTask.value)
      : '',
    currentBot.value?.queued ? t('app.queuedCount', { count: currentBot.value.queued }) : '',
  ]
    .filter(Boolean)
    .join(' · '),
)

const groupStatus = computed(() => {
  const g = currentGroup.value
  if (!g) return ''
  if (g.active_run?.state === 'running') {
    return g.active_run.max_rounds > 0
      ? t('app.groupDiscussingProgress', { current: g.active_run.current_round, max: g.active_run.max_rounds })
      : t('app.groupDiscussingRound', { current: g.active_run.current_round })
  }
  return ''
})

const isBusyBot = (bot?: Bot): boolean =>
  (bot?.queued ?? 0) > 0 || BUSY_BOT_STATES.has(bot?.task?.state ?? '')

const unsavedFileDrafts = computed(() =>
  Object.values(fileDrafts.value).filter((draft) => draft.text !== draft.original || Boolean(draft.name)),
)

function fileDraftBeforeUnload(event: BeforeUnloadEvent): void {
  if (unsavedFileDrafts.value.length || hasPendingSend()) {
    event.preventDefault()
    event.returnValue = ''
  }
}

function botActions(bot: Bot, fromChat = false): ContextMenuItem[] {
  return [
    ...(fromChat && isNarrow.value && modelProviders.value.length
      ? [{ id: 'model', label: t('app.menu.switchModel'), icon: 'sparkle' as const }]
      : []),
    { id: 'pin', label: bot.pinned ? t('app.menu.unpin') : t('app.menu.pin'), icon: 'pin' },
    { id: 'rename', label: t('app.menu.editBot'), icon: 'rename' },
    { id: 'workspace', label: t('app.menu.openWorkspace'), icon: 'workspace' },
    { id: 'settings', label: t('bot.form.titleSettings'), icon: 'settings' },
    { id: 'routines', label: t('bot.manage.tabRoutines'), icon: 'routines' },
    ...(fromChat && isNarrow.value
      ? [{ id: 'logout', label: t('app.menu.logout'), icon: 'logout' as const }]
      : []),
    { separator: true },
    {
      id: 'delete',
      label: t('app.menu.deleteBot'),
      icon: 'delete',
      danger: true,
      disabled: isBusyBot(bot) || view.value === 'control',
      hint: isBusyBot(bot) ? t('sidebar.botWorking') : '',
    },
  ]
}

let botReorderSeq = 0
let groupReorderSeq = 0

function applyLocalOrder<T extends { id: string; pinned: boolean }>(
  list: readonly T[],
  ids: string[],
  pinned?: Record<string, boolean>,
): T[] {
  const byId = new Map(list.map((item) => [item.id, item]))
  const next: T[] = []
  const used = new Set<string>()
  for (const id of ids) {
    const item = byId.get(id)
    if (!item || used.has(id)) continue
    used.add(id)
    const wantPinned = pinned && id in pinned ? Boolean(pinned[id]) : item.pinned
    next.push(wantPinned === item.pinned ? item : { ...item, pinned: wantPinned })
  }
  for (const item of list) {
    if (!used.has(item.id)) next.push(item)
  }
  return next.sort((a, b) => Number(b.pinned) - Number(a.pinned))
}

function applyLocalPinMove<T extends { id: string; pinned: boolean }>(
  list: readonly T[],
  updated: T,
): T[] {
  const prev = list.find((item) => item.id === updated.id)
  const merged = list.map((item) => (item.id === updated.id ? { ...item, ...updated } : item))
  if (!prev || prev.pinned === updated.pinned) return merged
  const rest = merged.filter((item) => item.id !== updated.id)
  const target = merged.find((item) => item.id === updated.id) ?? updated
  if (target.pinned) return [target, ...rest]
  const firstUnpinned = rest.findIndex((item) => !item.pinned)
  if (firstUnpinned < 0) return [...rest, target]
  return [...rest.slice(0, firstUnpinned), target, ...rest.slice(firstUnpinned)]
}

async function commitListReorder<T extends { id: string; pinned: boolean }>(
  payload: ReorderPayload,
  getList: () => T[],
  applyList: (next: T[]) => void,
  persist: (req: ReorderPayload) => Promise<T[]>,
  nextSeq: () => number,
  currentSeq: () => number,
): Promise<void> {
  const previous = getList()
  const seq = nextSeq()
  applyList(applyLocalOrder(previous, payload.ids, payload.pinned))
  try {
    const saved = await persist(payload)
    if (seq === currentSeq()) {
      applyList(saved)
    }
  } catch (err) {
    if (seq === currentSeq()) {
      applyList(previous)
    }
    notify(formatErrorMessage(err))
  }
}

function reorderBotList(payload: ReorderPayload): void {
  void commitListReorder(
    payload,
    () => bots.value,
    applyBots,
    reorderBots,
    () => ++botReorderSeq,
    () => botReorderSeq,
  )
}

function reorderGroupList(payload: ReorderPayload): void {
  void commitListReorder(
    payload,
    () => groups.value,
    applyGroups,
    reorderGroups,
    () => ++groupReorderSeq,
    () => groupReorderSeq,
  )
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
      applyBots(applyLocalPinMove(bots.value, saved))
      scheduleSync(['bots'])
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
    applyBots(bots.value.filter((b) => b.id !== id))
    if (id === activeBot.value) {
      activeBot.value = bots.value[0]?.id || ''
      conversation.value = null
      workspace.value = null
      selected.value = ''
      task.value = null
      view.value = 'dashboard'
      if (isNarrow.value) mobilePane.value = 'list'
      bumpSelection()
    }
    deleteTarget.value = null
    notify(t('app.botDeleted'))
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
    { id: 'pin', label: group.pinned ? t('app.menu.unpin') : t('app.menu.pinGroup'), icon: 'pin' },
    { id: 'edit', label: t('app.menu.editGroupMembersTopic'), icon: 'edit' },
    ...(running ? [{ id: 'stop', label: t('groupInspector.stopDiscussion'), icon: 'stop' as const }] : []),
    ...(fromChat && isNarrow.value
      ? [{ id: 'logout', label: t('app.menu.logout'), icon: 'logout' as const }]
      : []),
    { separator: true },
    {
      id: 'delete',
      label: t('app.menu.deleteGroup'),
      icon: 'delete',
      danger: true,
      disabled: running || view.value === 'control',
      hint: running ? t('group.discussing') : '',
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
      applyGroups(applyLocalPinMove(groups.value, saved))
      scheduleSync(['groups'])
      return
    }
    if (id === 'stop') {
      await stopGroupRun(group.id)
      notify(t('group.stoppedDiscussion'))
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
    applyGroups(groups.value.filter((g) => g.id !== id))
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
        if (isNarrow.value) mobilePane.value = 'list'
        bumpSelection()
      }
    }
    groupDeleteTarget.value = null
    notify(t('app.groupDeleted'))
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
  mobilePane.value = page === 'chat' && isNarrow.value ? 'list' : 'chat'
}

function openAccountMenu(event: MouseEvent): void {
  accountMenu.open(event, [{ id: 'logout', label: t('app.menu.logout'), icon: 'logout' }], t('sidebar.accountActions'), null)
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

watch([activeMode, activeBot, activeGroup], ([mode, botId, groupId]) => {
  if (!auth.value) return
  try {
    if (mode === 'group' && groupId) {
      window.sessionStorage.setItem(activeGroupStorageKey, groupId)
    } else {
      window.sessionStorage.removeItem(activeGroupStorageKey)
    }
    if (botId) {
      window.sessionStorage.setItem(activeBotStorageKey, botId)
    } else {
      window.sessionStorage.removeItem(activeBotStorageKey)
    }
  } catch {
    // Active selection still works when browser storage is unavailable.
  }
})

watch([activeMode, currentGroup, currentGroupMembers], ([mode, group, members]) => {
  if (
    mode !== 'group' ||
    !group ||
    !members.length ||
    view.value !== 'dashboard' ||
    groupInspectorView.value !== 'overview'
  ) {
    return
  }
  if (!members.some((member) => member.id === activeBot.value)) {
    const nextBotId = members[0]!.id
    bumpSelection()
    activeBot.value = nextBotId
    groupInspectorMemberId.value = nextBotId
    workspace.value = null
    workspaceError.value = ''
    scheduleSync(['thread', 'workspace'])
  }
})

watch([view, inspectorTab, activeBot, selected], () => {
  if (inspectorContent.value) inspectorContent.value.scrollTop = 0
}, { flush: 'post' })

watch(inspectorContent, (el, _, onCleanup) => {
  syncInspectorScrollbarVar(el)
  if (!el || typeof ResizeObserver !== 'function') return
  const observer = new ResizeObserver(() => syncInspectorScrollbarVar(el))
  observer.observe(el)
  onCleanup(() => observer.disconnect())
}, { flush: 'post', immediate: true })

watch([view, inspectorTab, manageSection, activeBot, selected, inspectorVisible, fullWorkspace], () => {
  syncInspectorScrollbarVar(inspectorContent.value)
}, { flush: 'post' })

watch(mobilePane, (pane) => {
  if (!isNarrow.value || settingsPageActive.value || globalPage.value !== 'chat') return
  const targetId = {
    list: 'sidebar-title',
    chat: 'chat-title',
    inspector: 'workspace-title',
  }[pane]
  document.getElementById(targetId)?.focus({ preventScroll: true })
}, { flush: 'post' })

watch([isNarrow, () => bots.value.length, updated, syncError, globalPage], ([narrow, count, isUpdated, hasError, page]) => {
  if (narrow && isUpdated && !hasError && count === 0 && page === 'chat' && mobilePane.value !== 'list') {
    mobilePane.value = 'list'
  }
})

watch(isNarrow, (narrow) => {
  if (narrow) fullWorkspace.value = false
  if (!appSettings.value) return
  if (narrow) {
    globalPage.value = 'settings'
  } else if (globalPage.value === 'settings') {
    globalPage.value = 'chat'
  }
})

function restoreActiveSelection(): void {
  try {
    const storedGroup = window.sessionStorage.getItem(activeGroupStorageKey) || ''
    const storedBot = window.sessionStorage.getItem(activeBotStorageKey) || ''
    if (storedGroup) {
      activeMode.value = 'group'
      activeGroup.value = storedGroup
      activeBot.value = storedBot
      groupInspectorMemberId.value = ''
      return
    }
    activeMode.value = 'bot'
    activeGroup.value = ''
    activeBot.value = storedBot
    groupInspectorMemberId.value = ''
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
      throw new Error(t('auth.passwordsMismatch'))
    }
    const nextAuth = first
      ? await setupAdmin({
          password: payload.newPassword,
          confirm_password: payload.confirmPassword,
          setup_token: payload.setupToken,
        })
      : await loginSession({ password: payload.password })

    auth.value = nextAuth
    restoreActiveSelection()
    authScreen.value?.clearInputs()
    setupToken.value = ''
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
    } else if (err instanceof ApiError && err.code === 'setup_link_required') {
      setupToken.value = ''
    } else if (err instanceof ApiError && err.code === 'setup_required') {
      setup.value = {
        required: true,
        password_minimum: setup.value?.password_minimum ?? 8,
        setup_link_required: setup.value?.setup_link_required ?? false,
      }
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

function openSettings(
  mode: 'general' | 'first-model' = 'general',
  returnPane: 'list' | 'chat' = isNarrow.value ? 'list' : 'chat',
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
  openSettings('first-model', isNarrow.value ? 'list' : 'chat')
}

function closeSettings(): void {
  const advanceToBot = appSettings.value === 'first-model' && auth.value?.chat
  appSettings.value = null
  if (globalPage.value === 'settings') {
    globalPage.value = 'chat'
    if (isNarrow.value) mobilePane.value = advanceToBot ? 'list' : settingsReturnPane.value
  }
  void loadModelProviders()
  if (advanceToBot) void nextTick(() => onboardingCard.value?.focusAction())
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
  detailReturnTarget.value = 'workspace'
  activeMode.value = 'bot'
  activeBot.value = ''
  activeGroup.value = ''
  returnGroupId.value = ''
  resetModelCatalog()
  groupInspectorView.value = 'overview'
  groupInspectorMemberId.value = ''
  workspaceError.value = ''
  resetSubmissions()
  fileDrafts.value = {}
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
  mobilePane.value = isNarrow.value ? 'list' : 'chat'
  sidebarOpen.value = false
  inspectorTab.value = 'screen'
  manageMounted.value = false
  appSettings.value = null
  skillDraft.value = null
  settingsInitialTab.value = 'model'
  resetSystemUpdateState()
  globalPage.value = 'chat'
  settingsReturnPane.value = isNarrow.value ? 'list' : 'chat'
}

async function logout(): Promise<void> {
  if (!auth.value || confirmation.value) return
  const cycle = sessionCycle
  const [draft, ...otherDrafts] = unsavedFileDrafts.value
  if (draft) {
    const fileName = draft.name || draft.path.split('/').at(-1) || draft.path
    const confirmed = await requestConfirmation({
      title: isNarrow.value ? t('app.logoutDiscardTitleNarrow') : t('app.logoutConfirmTitle'),
      text: isNarrow.value
        ? t('app.logoutDiscardTextNarrow')
        : otherDrafts.length
          ? t('app.logoutDiscardMultiple')
          : t('app.logoutDiscardSingle', { name: fileName }),
      confirm: t('app.menu.logout'),
      icon: 'logout',
    })
    if (!confirmed || cycle !== sessionCycle) return
  }
  if (hasPendingSend()) {
    const confirmed = await requestConfirmation({
      title: isNarrow.value ? t('app.logoutPendingTitleNarrow') : t('app.logoutConfirmTitle'),
      text: isNarrow.value
        ? t('app.logoutPendingTextNarrow')
        : t('app.logoutPendingTextWide'),
      confirm: t('app.menu.logout'),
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

function openTask(
  entry: Partial<Task> & { id: string },
  origin?: 'chat' | 'workspace',
): void {
  if (view.value === 'control' || control.locking) return
  const wasDetail = view.value === 'detail'
  const nextReturnTarget: 'workspace' | 'chat' =
    origin === 'chat'
      ? isNarrow.value || !sidebarOpen.value || (wasDetail && detailReturnTarget.value === 'chat')
        ? 'chat'
        : 'workspace'
      : wasDetail
        ? detailReturnTarget.value
        : 'workspace'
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
  detailReturnTarget.value = nextReturnTarget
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
  detailReturnTarget.value = 'workspace'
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
  detailReturnTarget.value = 'workspace'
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
  detailReturnTarget.value = 'workspace'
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
  const returnToConversation = detailReturnTarget.value === 'chat'
  detailReturnTarget.value = 'workspace'
  if (activeMode.value === 'group' && groupInspectorView.value === 'overview') {
    showGroupInspectorOverview()
  } else {
    home('screen')
  }
  if (returnToConversation) returnToChat()
}

function showGroupInspectorOverview(): void {
  if (control.locking || view.value === 'control') return
  detailReturnTarget.value = 'workspace'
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
    notify(t('sidebar.needTwoBots'))
    return
  }
  groupEditing.value = edit
  groupError.value = ''
  if (edit && currentGroup.value) {
    groupFormName.value = currentGroup.value.name
    groupFormTopic.value = currentGroup.value.topic
    groupFormMode.value = currentGroup.value.mode === 'mention' ? 'mention' : 'discuss'
    groupFormMemberIds.value = [...currentGroup.value.member_ids]
    groupFormAvatarImageId.value = currentGroup.value.avatar_image_id || ''
  } else {
    groupFormName.value = ''
    groupFormTopic.value = ''
    groupFormMode.value = 'discuss'
    groupFormMemberIds.value = bots.value.slice(0, 3).map((b) => b.id)
    groupFormAvatarImageId.value = ''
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
    avatar_image_id: groupFormAvatarImageId.value,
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
        (groupRequest.avatar_image_id ?? '') !== payload.avatar_image_id ||
        JSON.stringify(groupRequest.member_ids) !== JSON.stringify(payload.member_ids))
    ) {
      groupRequest = { ...payload, client_request_id: createClientRequestId() }
    }
    const saved = edit
      ? await updateGroup(activeGroup.value, payload)
      : await createGroup(groupRequest!)
    if (auth.value !== session) return
    if (!edit) {
      groupRequest = null
      search.value = ''
      applyGroups([...groups.value.filter((g) => g.id !== saved.id), saved])
      selectGroup(saved.id)
      groupConversation.value = { id: saved.id, group: saved, messages: [] }
    } else {
      applyGroups(groups.value.map((g) => (g.id === saved.id ? { ...g, ...saved } : g)))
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
    notify(t('group.stoppedDiscussion'))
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
      botRequest = { ...payload, client_request_id: createClientRequestId() }
    }
    const bot = edit
      ? await updateBot(activeBot.value, payload)
      : await createBot(botRequest!)
    if (auth.value !== session) return
    if (!edit) {
      botRequest = null
      search.value = ''
      applyBots([...bots.value.filter((b) => b.id !== bot.id), bot])
      selectBot(bot.id)
    } else {
      applyBots(bots.value.map((b) => (b.id === bot.id ? { ...b, ...bot } : b)))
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
    notify(model_id ? t('app.modelSwitched', { model: model_id }) : t('app.modelRestoredDefault'))
  } catch (err) {
    notify(formatErrorMessage(err))
  }
}

async function switchBotReasoningEffort(val: string): Promise<void> {
  const bot = currentBot.value
  if (!bot || (bot.reasoning_effort || '') === val) return
  try {
    const updatedBot = await updateBotUI(bot.id, { reasoning_effort: val as ReasoningEffort })
    bots.value = bots.value.map((b) => (b.id === bot.id ? { ...b, ...updatedBot } : b))
    const label = formatReasoningEffortLabel(val)
    notify(label ? t('app.effortSet', { label }) : t('app.effortRestoredDefault'))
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
    title: isNarrow.value ? t('app.restoreTitleNarrow') : t('app.restoreTitleWide'),
    text: isNarrow.value
      ? t('app.restoreTextNarrow')
      : t('app.restoreTextWide'),
    confirm: t('app.restoreConfirm'),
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

function handleProfileUpdated(saved: Bot): void {
  if (currentBot.value) Object.assign(currentBot.value, saved)
}

function handleResend(value: string, quote?: MessageQuote): void {
  const id = currentBot.value?.id
  if (!id) return
  void sendMessage(id, false, quote ? { quote } : [], value)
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
    restoreActiveSelection()
    startEvents()
    void loadModelProviders()
    void loadSystemUpdateStatus()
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
  <main v-if="sessionCheck !== 'ready'" class="session-status">
    <p v-if="sessionCheck === 'checking'" role="status">{{ t('app.connectingBotora') }}</p>
    <p v-else role="alert">{{ t('app.connectFailedRefresh') }}</p>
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
      'has-mobile-nav': showMobileNav,
      'workspace-hub-mode': globalPage !== 'chat' && view !== 'control',
      'workspace-settings-page': settingsPageActive,
      'workspace-group': activeMode === 'group',
      'expanded-workspace': globalPage === 'chat' && fullWorkspace && view !== 'control',
      'inspector-closed': !sidebarOpen && view !== 'control',
      'in-control': view === 'control',
      'viewer-wide':
        view === 'control' &&
        (control.interactiveWeb || control.hostDesktop) &&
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
      :show-onboarding="isNarrow && Boolean(updated && !syncError && !bots.length)"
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
      @reorder-bots="reorderBotList"
      @reorder-groups="reorderGroupList"
      @navigate="navigateGlobal"
      @settings="openSettings('general', isNarrow && mobilePane === 'list' ? 'list' : 'chat')"
      @account="openAccountMenu"
    >
      <template v-if="isNarrow && updated && !syncError && !bots.length" #onboarding>
        <OnboardingCard
          ref="onboardingCard"
          :can-manage-settings="Boolean(auth.settings)"
          :needs-model-setup="needsModelSetup"
          @setup-model="startModelSetup"
          @create-bot="showBotDialog(false, 'profile', true)"
        />
      </template>
    </BotSidebar>

    <main class="chat-pane">
      <GlobalRoutinesView
        v-if="globalPage === 'routines'"
        :bots="bots"
        :revision="routineRevision"
        @back="globalPage = 'chat'; mobilePane = 'list'"
        @open-bot="selectBot($event)"
        @task="openTask($event)"
      />
      <GlobalFilesView
        v-else-if="globalPage === 'files'"
        :bots="bots"
        @back="globalPage = 'chat'; mobilePane = 'list'"
      />
      <TokenUsageView
        v-else-if="globalPage === 'usage'"
        :bots="bots"
        :providers="modelProviders"
        :chatgpt-oauth="chatGPTOAuthState"
      />
      <template v-else>
      <header class="chat-head" :class="{ 'group-chat-head': activeMode === 'group' }">
        <button
          class="icon-button mobile-only"
          type="button"
          :aria-label="t('app.backToBotList')"
          :title="t('app.sessionList')"
          :disabled="view === 'control' || control.locking"
          @click="mobilePane = 'list'"
        >
          <Icon name="back" />
        </button>

        <template v-if="activeMode === 'group' && currentGroup">
          <GroupAvatar
            v-if="currentGroup.avatar_image_id"
            :avatar-image-id="currentGroup.avatar_image_id"
            class="head-group-custom-avatar"
          />
          <template v-else>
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
          </template>
          <div class="chat-heading">
            <h1 id="chat-title" tabindex="-1">{{ currentGroup.name }}</h1>
            <span class="chat-context">
              {{ t('sidebar.groupMembersCount', { count: currentGroupMembers.length }) }}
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
              {{ t('app.returnTakeover') }}
            </button>
            <button
              v-else
              class="header-inspector"
              type="button"
              :aria-label="t('app.groupWorkspaceAria')"
              aria-controls="bot-inspector"
              :aria-expanded="inspectorVisible"
              @click="toggleInspector"
            >
              <Icon name="panel" :size="17" /><span>{{ t('app.groupCollab') }}</span>
            </button>
            <button
              v-if="view !== 'control'"
              class="icon-button"
              type="button"
              :aria-label="t('app.groupMoreActions')"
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
              <Icon name="left" :size="12" /> {{ t('app.backToGroupCollab') }}
            </button>
            <span v-if="botStatus" class="badge" :data-state="activeTask?.state">
              {{ botStatus }}
            </span>
            <div
              v-if="currentBot && modelProviders.length && view !== 'control'"
              class="bot-model-controls"
            >
              <BotModelControl
                id="header-model-control"
                :options="headerModelOptions"
                :model-value="currentBot.model_provider_id && currentBot.model_id ? `${currentBot.model_provider_id}\0${currentBot.model_id}` : ''"
                :effort="currentBot.reasoning_effort || ''"
                :effort-disabled="control.locking"
                :using-chatgpt-plan="Boolean(activeChatGPTProvider)"
                :chatgpt-account-status="activeChatGPTAccount?.status || ''"
                :usage-manage-url="chatGPTOAuthState?.usage_manage_url || CHATGPT_USAGE_MANAGE_URL"
                @change-model="switchBotModel"
                @change-effort="switchBotReasoningEffort"
                @open-settings="openSettings('general', 'chat')"
              />
            </div>
            <span
              v-if="currentBot"
              class="chat-context"
              :class="{ attention: needsAttention }"
            >
              {{ botStatus || t('app.botChat') }}
            </span>
          </div>
          <div class="chat-head-actions">
            <button
              v-if="view === 'control'"
              class="text-button mobile-only"
              type="button"
              @click="mobilePane = 'inspector'"
            >
              {{ t('app.returnTakeover') }}
            </button>
            <button
              v-else-if="currentBot"
              class="header-inspector"
              type="button"
              :aria-label="t('app.botWorkspace')"
              aria-controls="bot-inspector"
              :aria-expanded="inspectorVisible"
              @click="toggleInspector"
            >
              <Icon name="panel" :size="17" /><span>{{ t('app.workspaceLabel') }}</span>
            </button>
            <button
              v-if="currentBot && view !== 'control'"
              class="icon-button"
              type="button"
              :aria-label="t('app.botMoreActions')"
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
        <span>{{ syncError || t('app.realtimeDisconnected') }}</span>
        <button type="button" @click="startEvents">
          {{ t('task.retry') }}
        </button>
      </div>

      <div
        v-if="showUpdateBanner && view !== 'control'"
        class="update-ready-banner"
        role="status"
      >
        <Icon name="download" :size="15" />
        <span>
          <strong>{{ t('app.updateReadyTitle', { version: systemUpdate?.staged_version ?? '' }) }}</strong>
          <small>{{ t('app.updateReadyHint') }}</small>
        </span>
        <div class="update-banner-actions">
          <button
            type="button"
            class="accent"
            :disabled="updateApplying"
            @click="triggerBannerUpdate"
          >
            {{ updateApplying ? t('app.updatePreparing') : t('app.updateAndRestart') }}
          </button>
          <button
            type="button"
            @click="openSettings('general', 'chat', 'update')"
          >
            {{ t('app.details') }}
          </button>
          <button
            type="button"
            class="icon-button"
            :aria-label="t('app.dismissVersion')"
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
        @task="openTask($event, 'chat')"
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
        @task="openTask($event, 'chat')"
        @skill-draft="openSkillDraft"
        @takeover="action('takeover', $event)"
        @forward-image-group="forwardImageToGroup"
        @settings="openSettings('general', 'chat')"
      />
      <OnboardingCard
        v-else-if="!isNarrow && updated && !syncError && !bots.length"
        ref="onboardingCard"
        :can-manage-settings="Boolean(auth.settings)"
        :needs-model-setup="needsModelSetup"
        @setup-model="startModelSetup"
        @create-bot="showBotDialog(false, 'profile', true)"
      />
      <p v-if="message && view === 'dashboard'" role="alert" class="error chat-error">
        {{ message }}
      </p>
      </template>
    </main>

    <aside
      v-if="currentBot || (activeMode === 'group' && currentGroup)"
      id="bot-inspector"
      class="inspector"
      :aria-label="activeMode === 'group' ? t('app.groupWorkspaceAria') : t('app.botWorkspace')"
    >
      <header v-if="view !== 'control'" class="inspector-head">
        <button
          class="icon-button mobile-only"
          type="button"
          :aria-label="view === 'detail' && detailReturnTarget !== 'chat' ? t('task.backToWorkspace') : t('app.backToChat')"
          @click="view === 'detail' ? closeTaskDetail() : returnToChat()"
        >
          <Icon name="back" />
        </button>
        <div class="inspector-heading">
          <h2 id="workspace-title" tabindex="-1">
            {{
              view === 'detail' && isNarrow
                ? t('app.taskDetail')
                : activeMode === 'group' && currentGroup
                  ? fullWorkspace
                    ? `${currentGroup.name} · ${groupInspectorView === 'overview' ? t('app.groupCollab') : currentBot?.name || t('app.memberWorkspace')}`
                    : t('app.groupCollab')
                  : fullWorkspace && currentBot
                    ? `${currentBot.name} · ${inspectorTabs.find((tabItem) => tabItem.id === inspectorTab)?.name}`
                    : t('app.workspaceLabel')
            }}
          </h2>
        </div>
        <button
          v-if="view === 'dashboard'"
          class="icon-button mobile-only"
          type="button"
          :aria-label="t('app.workspaceMoreActions')"
          @click="openAccountMenu"
        >
          <Icon name="more" :size="16" />
        </button>
        <button
          v-if="fullWorkspace"
          class="text-button desktop-only inspector-back-btn"
          type="button"
          :title="t('app.exitFullscreenTitle')"
          @click="fullWorkspace = false"
        >
          <Icon name="back" :size="13" /> {{ t('app.backToChat') }}
        </button>
        <button
          class="icon-button desktop-only"
          type="button"
          :title="fullWorkspace ? t('app.shrinkWorkspace') : t('app.expandWorkspace')"
          :aria-label="fullWorkspace ? t('app.shrinkWorkspace') : t('app.expandWorkspace')"
          @click="fullWorkspace = !fullWorkspace"
        >
          <Icon name="expand" :size="15" />
        </button>
        <button
          class="icon-button desktop-only"
          type="button"
          :title="t('app.collapseWorkspace')"
          :aria-label="t('app.collapseWorkspace')"
          @click="returnToChat"
        >
          <Icon name="close" />
        </button>
      </header>

      <nav v-if="view !== 'control' && !(view === 'detail' && isNarrow) && activeMode === 'group' && currentGroup && (groupInspectorView === 'member' || view === 'detail' || isNarrow)" class="inspector-tabs" :aria-label="t('app.groupWorkspaceSectionsAria')">
        <button
          data-tab="group"
          type="button"
          :aria-pressed="groupInspectorView === 'overview' && view === 'dashboard'"
          :disabled="control.locking"
          @click="showGroupInspectorOverview"
        >
          <Icon name="users" :size="16" />{{ t('app.groupCollab') }}
        </button>
        <button
          data-tab="screen"
          type="button"
          :aria-pressed="groupInspectorView === 'member' && inspectorTab === 'screen' && view === 'dashboard'"
          :disabled="control.locking || !currentBot"
          @click="home('screen')"
        >
          <Icon name="screen" :size="16" />{{ t('app.memberScreen') }}
        </button>
        <button
          data-tab="files"
          type="button"
          :aria-pressed="groupInspectorView === 'member' && inspectorTab === 'files' && view === 'dashboard'"
          :disabled="control.locking || !currentBot"
          @click="home('files')"
        >
          <Icon name="folder" :size="16" />{{ t('app.memberFiles') }}
        </button>
      </nav>
      <nav v-else-if="view !== 'control' && !(view === 'detail' && isNarrow) && activeMode !== 'group'" class="inspector-tabs" :aria-label="t('app.workspaceSectionsAria')">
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
          :enabled="inspectorVisible && view === 'dashboard' && inspectorTab === 'screen' && (activeMode === 'bot' || groupInspectorView === 'member')"
          @task="openTask"
          @takeover="action('takeover', $event)"
          @release="action('release', $event)"
          @restore="restoreWorkspace"
        />

        <WorkspaceFiles
          v-if="currentBot && view !== 'control'"
          v-show="view === 'dashboard' && inspectorTab === 'files' && (activeMode === 'bot' || groupInspectorView === 'member')"
          :bot="currentBot"
          :session="auth"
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
          :is-narrow="isNarrow"
          :back-label="detailReturnTarget === 'chat' ? t('app.backToChat') : t('task.backToWorkspace')"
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
              <button
                v-if="!control.savedReview && task"
                type="button"
                class="cancel-controlled-task"
                :disabled="control.locking"
                @click="action('cancel')"
              >
                {{ t('app.cancelTask') }}
              </button>
              <button
                type="button"
                class="accent"
                :disabled="control.locking"
                @click="action('release')"
              >
                <Icon name="play" :size="14" />
                {{ control.locking ? t('common.processing') : t('task.releaseToBot') }}
              </button>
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
      v-model:avatar-image-id="groupFormAvatarImageId"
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
      :effort="currentBot.reasoning_effort || ''"
      :disabled="control.locking"
      @change="switchBotModel"
      @change-effort="switchBotReasoningEffort"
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
      :title="t('app.menu.deleteBot')"
      :text="t('app.deleteBotConfirmText', { name: deleteTarget.name })"
      :icon="isNarrow ? 'bot' : 'delete'"
      :busy="deleteBusy"
      :error="deleteError"
      @close="deleteTarget = null"
      @confirm="removeBot"
    />

    <ConfirmDialog
      v-if="groupDeleteTarget"
      :title="t('app.menu.deleteGroup')"
      :text="t('app.deleteGroupConfirmText', { name: groupDeleteTarget.name })"
      icon="users"
      :busy="groupDeleteBusy"
      :error="groupDeleteError"
      @close="groupDeleteTarget = null"
      @confirm="removeGroup"
    />

    <ToastNotification :message="toast" />

    <MobileNav
      v-if="showMobileNav"
      :mobile-pane="mobilePane"
      :view="view"
      :session="auth"
      :global-page="globalPage"
      :update-ready="Boolean(systemUpdate?.ready_to_install)"
      :update-available="Boolean(systemUpdate?.update_available)"
      @update:mobile-pane="leaveSettingsIfNeeded(() => { globalPage = 'chat'; mobilePane = $event })"
      @usage="leaveSettingsIfNeeded(() => openTokenUsage())"
      @settings="openSettings('general', 'list')"
    />

    <ApplicationSettings
      v-if="appSettings && auth.settings"
      ref="appSettingsRef"
      :session="auth"
      :setup-model="appSettings === 'first-model'"
      :page="isNarrow"
      :can-return="settingsReturnPane === 'chat'"
      :update-status="systemUpdate"
      :initial-tab="settingsInitialTab"
      :skill-draft-refresh="skillDraftRefresh"
      @close="closeSettings"
      @session="updateSession"
      @update-status="systemUpdate = $event"
      @restarting="handleRestartForUpdate"
      @skill-draft="openSkillDraft($event, false)"
      @oauth-state="chatGPTOAuthState = $event"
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
          {{ restartingUpdate.version ? t('app.restartingVersionTitle', { version: restartingUpdate.version }) : t('app.restartingTitle') }}
        </h3>
        <p class="muted small">{{ t('app.restartingDesc') }}</p>
      </div>
    </div>
  </div>
</template>
