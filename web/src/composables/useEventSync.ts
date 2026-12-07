import { onBeforeUnmount, ref, watch, type Ref } from 'vue'
import {
  getConversation,
  getGroupConversation,
  getSession,
  getTaskDetail,
  getWorkspace,
  listBots,
  listGroups,
} from '@/api'
import { getResolvedLocale, useLocale } from '@/composables/useLocale'
import { formatErrorMessage } from '@/utils/format'
import {
  ApiError,
  type Bot,
  type ChatGroup,
  type Conversation,
  type GroupConversation,
  type LiveChatTurn,
  type SessionInfo,
  type SystemUpdateStatus,
  type TaskDetail,
  type TaskEvent,
  type Workspace,
} from '@/types'

export type SyncStatus = '连接中' | '已连接' | '正在重连'

export function formatSyncStatus(value: SyncStatus): string {
  const { t } = useLocale()
  switch (value) {
    case '已连接':
      return t('sync.connected')
    case '正在重连':
      return t('sync.reconnecting')
    default:
      return t('sync.connecting')
  }
}

type RefreshTarget = 'bots' | 'groups' | 'thread' | 'workspace' | 'task'
const allTargets: readonly RefreshTarget[] = ['bots', 'groups', 'thread', 'workspace', 'task']
const stateEvents = new Set(['queued', 'running', 'waiting_user', 'manual', 'pausing', 'succeeded', 'failed', 'cancelled', 'interrupted'])

export interface UseEventSyncOptions {
  auth: Ref<SessionInfo | null>
  activeMode?: Ref<'bot' | 'group'>
  activeBot: Ref<string>
  activeGroup?: Ref<string>
  selectedTaskId: Ref<string>
  view: Ref<'dashboard' | 'detail' | 'control'>
  getSavedReview: () => string
  inspectorTab: Ref<'screen' | 'files' | 'manage'>
  manageMounted: Ref<boolean>
  onUnauthorized: () => void
  onTaskError: (msg: string) => void
  onCloseViewer: () => void
  onReminder: (message: string) => void
  onRoutineFailure?: (message: string) => void
  onRoutineChange: () => void
  onSystemUpdate?: (status: SystemUpdateStatus) => void
}

export function useEventSync(options: UseEventSyncOptions) {
  const { resolvedLocale, t } = useLocale()
  const bots = ref<Bot[]>([])
  const groups = ref<ChatGroup[]>([])
  const conversation = ref<Conversation | null>(null)
  const groupConversation = ref<GroupConversation | null>(null)
  const liveChat = ref<Record<string, LiveChatTurn>>({})
  const workspace = ref<Workspace | null>(null)
  const task = ref<TaskDetail | null>(null)
  const status = ref<SyncStatus>('连接中')
  const updated = ref('')
  const syncError = ref('')
  const selection = ref(0)

  let source: EventSource | null = null
  let syncTimer: ReturnType<typeof setTimeout> | undefined
  let reconnectTimer: ReturnType<typeof setTimeout> | undefined
  let syncing = false
  const pending = new Set<RefreshTarget>()
  let liveStreamIds = new Set<string>()
  let botsEpoch = 0
  let groupsEpoch = 0

  function applyBots(next: Bot[]): void {
    botsEpoch += 1
    bots.value = next
  }

  function applyGroups(next: ChatGroup[]): void {
    groupsEpoch += 1
    groups.value = next
  }

  function shouldRetainFinishedLiveTurn(taskId: string, turn: LiveChatTurn): boolean {
    if (!turn.text?.trim() && !turn.tool) return false
    if (options.activeMode?.value === 'group') {
      const groupMsg = groupConversation.value?.messages.find((item) => item.task_id === taskId)
      return Boolean(groupMsg && groupMsg.state === 'running' && !groupMsg.body?.trim())
    }
    const chatTurn = conversation.value?.turns.find((item) => item.task_id === taskId)
    if (chatTurn) {
      return Boolean(chatTurn.state === 'running' && !chatTurn.reply?.trim() && !chatTurn.reply_deleted)
    }
    return bots.value.some((bot) => bot.task?.id === taskId && bot.task.state === 'running')
  }

  function applyLiveChatTurns(turns: LiveChatTurn[]): void {
    liveStreamIds = new Set(turns.map((turn) => turn.task_id))
    const next: Record<string, LiveChatTurn> = {}
    for (const turn of turns) {
      next[turn.task_id] = turn
    }
    for (const [taskId, prev] of Object.entries(liveChat.value)) {
      if (!liveStreamIds.has(taskId) && shouldRetainFinishedLiveTurn(taskId, prev)) {
        next[taskId] = prev
      }
    }
    liveChat.value = next
  }

  function pruneLiveChat(): void {
    let changed = false
    const next: Record<string, LiveChatTurn> = {}
    for (const [taskId, turn] of Object.entries(liveChat.value)) {
      if (liveStreamIds.has(taskId) || shouldRetainFinishedLiveTurn(taskId, turn)) {
        next[taskId] = turn
      } else {
        changed = true
      }
    }
    if (changed) {
      liveChat.value = next
    }
  }

  function bumpSelection(): number {
    selection.value += 1
    return selection.value
  }

  function scheduleSync(targets: readonly RefreshTarget[] = allTargets): void {
    targets.forEach((target) => pending.add(target))
    if (pending.size && !syncTimer && !syncing) {
      syncTimer = setTimeout(() => {
        syncTimer = undefined
        const targets = [...pending]
        pending.clear()
        void refresh(targets)
      }, 150)
    }
  }

  function stopEvents(): void {
    source?.close()
    source = null
    clearTimeout(syncTimer)
    syncTimer = undefined
    clearTimeout(reconnectTimer)
    reconnectTimer = undefined
    pending.clear()
  }

  function resetSyncState(): void {
    stopEvents()
    applyBots([])
    applyGroups([])
    task.value = null
    conversation.value = null
    groupConversation.value = null
    liveStreamIds.clear()
    liveChat.value = {}
    workspace.value = null
    syncError.value = ''
    status.value = '连接中'
    updated.value = ''
    bumpSelection()
  }

  function sync(): Promise<void> {
    return refresh(allTargets)
  }

  async function refresh(targets: readonly RefreshTarget[]): Promise<void> {
    const session = options.auth.value
    if (!session) return
    if (syncing) {
      scheduleSync(targets)
      return
    }
    syncing = true
    const marker = selection.value
    const id = options.selectedTaskId.value
    let botId = options.activeBot.value
    let groupId = options.activeGroup?.value ?? ''
    let mode = options.activeMode?.value ?? 'bot'
    const selected = () => options.auth.value === session && marker === selection.value

    try {
      const bEpoch = botsEpoch
      const gEpoch = groupsEpoch
      const [botList, groupList] = await Promise.all([
        targets.includes('bots') ? listBots() : bots.value,
        targets.includes('groups') ? listGroups() : groups.value,
      ])
      if (!selected()) return
      if (targets.includes('bots') && bEpoch === botsEpoch) bots.value = botList
      if (targets.includes('groups') && gEpoch === groupsEpoch) groups.value = groupList

      const firstBot = botList[0]?.id ?? ''
      let groupChanged = false
      if (mode === 'group' && !groupList.some((group) => group.id === groupId)) {
        groupId = groupList[0]?.id ?? ''
        if (options.activeGroup) options.activeGroup.value = groupId
        groupConversation.value = null
        groupChanged = true
        if (!groupId && options.activeMode) {
          options.activeMode.value = 'bot'
          mode = 'bot'
        }
      }
      const activeGroupObj = mode === 'group' ? groupList.find((group) => group.id === groupId) : undefined
      const botValid =
        botList.some((bot) => bot.id === botId) &&
        (!groupChanged || !activeGroupObj || activeGroupObj.member_ids.includes(botId))
      let botChanged = false
      if (!botValid) {
        const nextBot = activeGroupObj?.member_ids.find((id) => botList.some((bot) => bot.id === id)) ?? firstBot
        if (nextBot !== botId) {
          botId = nextBot
          options.activeBot.value = botId
          conversation.value = null
          workspace.value = null
          botChanged = true
        }
      }
      if (groupChanged || botChanged) {
        const missingTargets: RefreshTarget[] = []
        if (!targets.includes('thread')) missingTargets.push('thread')
        if (!targets.includes('workspace')) missingTargets.push('workspace')
        if (id && !targets.includes('task')) missingTargets.push('task')
        if (missingTargets.length) scheduleSync(missingTargets)
      }

      const [thread, groupThread, computer, detail] = await Promise.all([
        targets.includes('thread') && mode === 'bot' && botId ? getConversation(botId) : undefined,
        targets.includes('thread') && mode === 'group' && groupId ? getGroupConversation(groupId) : undefined,
        targets.includes('workspace') && botId ? getWorkspace(botId) : undefined,
        targets.includes('task') && id ? getTaskDetail(id).then(
          (value) => ({ value, error: undefined }),
          (error: unknown) => ({ value: undefined, error }),
        ) : undefined,
      ])
      if (!selected()) return

      syncError.value = ''
      updated.value = new Date().toLocaleTimeString(getResolvedLocale())
      if (thread) conversation.value = thread
      if (groupThread) groupConversation.value = groupThread
      pruneLiveChat()

      if (computer) {
        workspace.value = computer
        const review = options.getSavedReview()
        if (review && (computer.saved_revision !== review || !computer.can_release)) {
          options.onCloseViewer()
        }
      }
      if (detail?.error && !task.value) {
        if (detail.error instanceof ApiError && detail.error.status === 401) {
          options.onUnauthorized()
        } else {
          options.onTaskError(formatErrorMessage(detail.error))
        }
      }
      if (detail?.value) {
        task.value = detail.value
        if (detail.value.bot_id !== options.activeBot.value && options.view.value !== 'control') {
          bumpSelection()
          options.activeBot.value = detail.value.bot_id
          conversation.value = null
          workspace.value = null
          options.manageMounted.value = false
          options.inspectorTab.value = 'screen'
          scheduleSync(['thread', 'workspace'])
        }
        if (options.view.value === 'control' && !['manual', 'pausing'].includes(detail.value.state)) {
          options.onCloseViewer()
        }
      }
    } catch (err) {
      if (err instanceof ApiError && err.status === 401 && options.auth.value === session) {
        options.onUnauthorized()
      } else if (selected()) {
        syncError.value = t('sync.error')
        if (id && !task.value) options.onTaskError(formatErrorMessage(err))
      }
    } finally {
      syncing = false
      scheduleSync([])
    }
  }

  function handleTaskEvent(event: TaskEvent): void {
    if (event.type === 'routine_reminder' && event.message) options.onReminder(event.message)
    if (event.type === 'routine_failed' && event.message) options.onRoutineFailure?.(event.message)
    if (event.type.startsWith('routine_')) options.onRoutineChange()

    const targets: RefreshTarget[] = []
    const stateChanged = stateEvents.has(event.type)
    if (stateChanged || event.type === 'bots_changed') {
      targets.push('bots')
    }
    if (
      stateChanged ||
      event.type === 'groups_changed' ||
      event.type === 'bots_changed' ||
      (event.group_id && event.type === 'group_run_changed')
    ) {
      targets.push('groups')
    }
    if (event.task_id === options.selectedTaskId.value) targets.push('task')
    const isActiveBot = event.bot_id === options.activeBot.value
    const currentThread = options.activeMode?.value === 'group'
      ? event.group_id && event.group_id === options.activeGroup?.value
      : !event.group_id && isActiveBot
    if (currentThread) targets.push('thread')
    if (isActiveBot) targets.push('workspace')
    scheduleSync(targets)
  }

  function startEvents(): void {
    source?.close()
    clearTimeout(reconnectTimer)
    reconnectTimer = undefined
    const stream = new EventSource(`/api/events?locale=${encodeURIComponent(resolvedLocale.value)}`)
    source = stream
    let opened = false
    let checkingSession = false
    function afterReconnectDelay(callback: () => void): void {
      reconnectTimer = setTimeout(() => {
        reconnectTimer = undefined
        if (source === stream) callback()
      }, 2000)
    }

    async function reconnectClosedStream(): Promise<void> {
      if (source !== stream || checkingSession || reconnectTimer !== undefined) return
      checkingSession = true
      try {
        await getSession()
        if (source !== stream) return
        if (opened) startEvents()
        else afterReconnectDelay(startEvents)
      } catch (err) {
        if (source !== stream) return
        if (err instanceof ApiError && err.status === 401) {
          options.onUnauthorized()
        } else {
          afterReconnectDelay(() => void reconnectClosedStream())
        }
      } finally {
        checkingSession = false
      }
    }

    stream.addEventListener('ready', (event: MessageEvent<string>) => {
      if (source === stream && (JSON.parse(event.data) as { fresh: boolean }).fresh) {
        scheduleSync()
      }
    })
    stream.addEventListener('chat_stream', (event: MessageEvent<string>) => {
      if (source !== stream) return
      try {
        const turns = JSON.parse(event.data) as LiveChatTurn[]
        applyLiveChatTurns(turns)
      } catch {
        // The next snapshot replaces transient output after a reconnect.
      }
    })
    stream.addEventListener('system_update', (event: MessageEvent<string>) => {
      if (source !== stream) return
      try {
        const update = JSON.parse(event.data) as SystemUpdateStatus
        options.onSystemUpdate?.(update)
      } catch {
        // Ignore malformed update payload.
      }
    })
    stream.onopen = () => {
      if (source !== stream) return
      opened = true
      status.value = '已连接'
      liveStreamIds.clear()
      pruneLiveChat()
    }
    stream.onmessage = (message: MessageEvent<string>) => {
      if (source !== stream) return
      handleTaskEvent(JSON.parse(message.data) as TaskEvent)
    }
    stream.onerror = () => {
      if (source !== stream) return
      status.value = '正在重连'
      if (stream.readyState === EventSource.CLOSED) {
        void reconnectClosedStream()
      }
    }
  }

  watch(resolvedLocale, () => {
    if (!options.auth.value) return
    if (source) {
      startEvents()
    }
    scheduleSync(allTargets)
  })

  onBeforeUnmount(() => {
    stopEvents()
  })

  return {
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
  }
}
