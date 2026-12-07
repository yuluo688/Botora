import { computed, onBeforeUnmount, onMounted, reactive, ref, useTemplateRef, watch, type Ref } from 'vue'
import { restoreWorkspacePages } from '@/api'
import { ATTENTION_STATES } from '@/constants/taskStates'
import { useBrowserControl } from '@/composables/useBrowserControl'
import type { ConfirmationRequest } from '@/composables/useConfirmation'
import { useEventSync, type UseEventSyncOptions } from '@/composables/useEventSync'
import { useLocale } from '@/composables/useLocale'
import type { Bot, Task, WorkspaceRestore } from '@/types'
import { syncInspectorScrollbarVar } from '@/utils/chatTurn'
import { formatErrorMessage } from '@/utils/format'

type InspectorTabId = 'screen' | 'files' | 'manage'
type GlobalPage = 'chat' | 'routines' | 'files' | 'usage' | 'settings'

type UseAppWorkspaceOptions = Pick<
  UseEventSyncOptions,
  'auth' | 'onUnauthorized' | 'onReminder' | 'onRoutineFailure' | 'onRoutineChange' | 'onSystemUpdate'
> & {
  isNarrow: Ref<boolean>
  message: Ref<string>
  requestConfirmation: ConfirmationRequest
}

export function useAppWorkspace({
  auth,
  isNarrow,
  message,
  requestConfirmation,
  ...eventHandlers
}: UseAppWorkspaceOptions) {
  const { t } = useLocale()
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

  const mobilePane = ref<'list' | 'chat' | 'inspector'>(isNarrow.value ? 'list' : 'chat')
  const sidebarOpen = ref(false)
  const inspectorContent = useTemplateRef<HTMLDivElement>('inspectorContent')
  const returnGroupId = ref('')
  const workspaceError = ref('')

  const syncState = useEventSync({
    ...eventHandlers,
    auth,
    activeMode,
    activeBot,
    activeGroup,
    selectedTaskId: selected,
    view,
    getSavedReview: () => control.savedReview,
    inspectorTab,
    manageMounted,
    onTaskError: (msg) => { message.value = msg },
    onCloseViewer: () => control.closeViewer(),
  })

  const {
    bots,
    groups,
    conversation,
    groupConversation,
    workspace,
    task,
    updated,
    syncError,
    selection,
    bumpSelection,
    sync,
    scheduleSync,
    resetSyncState,
  } = syncState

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

  watch([isNarrow, () => bots.value.length, updated, syncError, globalPage], ([narrow, count, isUpdated, hasError, page]) => {
    if (narrow && isUpdated && !hasError && count === 0 && page === 'chat' && mobilePane.value !== 'list') {
      mobilePane.value = 'list'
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

  function startWorkspace(): void {
    restoreActiveSelection()
    syncState.startEvents()
  }

  function resetWorkspace(): void {
    control.stopControl()
    resetSyncState()
    selected.value = ''
    view.value = 'dashboard'
    detailReturnTarget.value = 'workspace'
    activeMode.value = 'bot'
    activeBot.value = ''
    activeGroup.value = ''
    returnGroupId.value = ''
    groupInspectorView.value = 'overview'
    groupInspectorMemberId.value = ''
    workspaceError.value = ''
    mobilePane.value = isNarrow.value ? 'list' : 'chat'
    sidebarOpen.value = false
    inspectorTab.value = 'screen'
    manageMounted.value = false
    globalPage.value = 'chat'
  }

  function navigateGlobal(page: GlobalPage): void {
    if (page === 'usage' && auth.value?.token_usage_enabled === false) return
    globalPage.value = page
    fullWorkspace.value = false
    mobilePane.value = page === 'chat' && isNarrow.value ? 'list' : 'chat'
  }

  function openWorkspace(tab: InspectorTabId): void {
    if (view.value === 'control') return
    globalPage.value = 'chat'
    home(tab)
    sidebarOpen.value = true
    mobilePane.value = 'inspector'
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

  function removeArchivedBot(id: string): void {
    syncState.applyBots(bots.value.filter((bot) => bot.id !== id))
    if (id !== activeBot.value) return
    activeBot.value = bots.value[0]?.id || ''
    conversation.value = null
    workspace.value = null
    selected.value = ''
    task.value = null
    view.value = 'dashboard'
    if (isNarrow.value) mobilePane.value = 'list'
    bumpSelection()
  }

  function removeArchivedGroup(id: string): void {
    syncState.applyGroups(groups.value.filter((group) => group.id !== id))
    if (activeMode.value !== 'group' || id !== activeGroup.value) return
    if (groups.value.length) {
      selectGroup(groups.value[0]!.id)
      return
    }
    activeMode.value = 'bot'
    activeGroup.value = ''
    groupConversation.value = null
    selected.value = ''
    task.value = null
    view.value = 'dashboard'
    if (isNarrow.value) mobilePane.value = 'list'
    bumpSelection()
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
    await control.runAction('takeover', { id: taskId, bot_id: botId })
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
      void control.runAction('takeover', workspace.value.task)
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

  // Review leases are not task events. Refresh the workspace so another
  // session's review, release or lease expiry becomes visible here too.
  let workspaceTimer: ReturnType<typeof setInterval> | undefined

  onMounted(() => {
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
  })
  onBeforeUnmount(() => clearInterval(workspaceTimer))

  return {
    activeMode,
    activeBot,
    activeGroup,
    currentBot,
    currentGroup,
    currentGroupMembers,
    returnGroupId,
    view,
    detailReturnTarget,
    inspectorTab,
    groupInspectorView,
    groupInspectorMemberId,
    manageMounted,
    fullWorkspace,
    globalPage,
    manageSection,
    mobilePane,
    sidebarOpen,
    inspectorVisible,
    chatVisible,
    workspaceError,
    activeTask,
    needsAttention,
    attentionAction,
    bots,
    groups,
    conversation,
    groupConversation,
    liveChat: syncState.liveChat,
    status: syncState.status,
    updated,
    syncError,
    workspace,
    task,
    applyBots: syncState.applyBots,
    applyGroups: syncState.applyGroups,
    bumpSelection,
    sync,
    scheduleSync,
    startEvents: syncState.startEvents,
    stopEvents: syncState.stopEvents,
    control,
    startWorkspace,
    resetWorkspace,
    navigateGlobal,
    openWorkspace,
    openTask,
    selectBot,
    selectGroup,
    removeArchivedBot,
    removeArchivedGroup,
    home,
    closeTaskDetail,
    showGroupInspectorOverview,
    openGroupMemberWorkspace,
    takeoverFromGroup,
    handleAttention,
    returnToChat,
    toggleInspector,
    action: control.runAction,
    restoreWorkspace,
  }
}
