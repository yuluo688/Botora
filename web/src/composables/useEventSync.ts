import { onBeforeUnmount, ref, type Ref } from 'vue'
import {
  getConversation,
  getGroupConversation,
  getTaskDetail,
  getWorkspace,
  listBots,
  listGroups,
} from '@/api'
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
  let syncing = false
  let syncAgain = false

  function bumpSelection(): number {
    selection.value += 1
    return selection.value
  }

  function scheduleSync(): void {
    if (!syncTimer) {
      syncTimer = setTimeout(() => {
        syncTimer = undefined
        void sync()
      }, 150)
    }
  }

  function stopEvents(): void {
    source?.close()
    source = null
    clearTimeout(syncTimer)
    syncTimer = undefined
  }

  function resetSyncState(): void {
    stopEvents()
    bots.value = []
    groups.value = []
    task.value = null
    conversation.value = null
    groupConversation.value = null
    liveChat.value = {}
    workspace.value = null
    syncError.value = ''
    status.value = '连接中'
    updated.value = ''
    syncing = false
    syncAgain = false
    bumpSelection()
  }

  async function sync(): Promise<void> {
    const session = options.auth.value
    if (!session) return
    if (syncing) {
      syncAgain = true
      return
    }
    syncing = true
    const marker = selection.value
    const id = options.selectedTaskId.value
    const bot = options.activeBot.value
    const mode = options.activeMode?.value ?? 'bot'
    const groupId = options.activeGroup?.value ?? ''

    try {
      const [initialList, initialGroups] = await Promise.all([listBots(), listGroups()])

      if (mode === 'group') {
        if (!groupId || !initialGroups.some((g) => g.id === groupId)) {
          if (options.auth.value !== session || marker !== selection.value) return
          bots.value = initialList
          groups.value = initialGroups
          if (initialGroups.length && options.activeGroup) {
            options.activeGroup.value = initialGroups[0]!.id
            groupConversation.value = null
            bumpSelection()
            syncAgain = true
          } else {
            if (options.activeMode) options.activeMode.value = 'bot'
            if (options.activeGroup) options.activeGroup.value = ''
            groupConversation.value = null
            if (!initialList.some((b) => b.id === options.activeBot.value)) {
              options.activeBot.value = initialList[0]?.id || ''
            }
            bumpSelection()
            if (options.activeBot.value) syncAgain = true
          }
          return
        }

        const activeGroupObj = initialGroups.find((g) => g.id === groupId)
        let targetBot = bot
        if (!initialList.some((b) => b.id === targetBot)) {
          targetBot =
            activeGroupObj?.member_ids.find((mid) => initialList.some((b) => b.id === mid)) ||
            initialList[0]?.id ||
            ''
          if (targetBot) options.activeBot.value = targetBot
        }

        const taskPromise: Promise<
          { value: TaskDetail; error?: never } | { error: unknown; value?: never }
        > | null = id
          ? getTaskDetail(id).then(
              (value) => ({ value }),
              (error: unknown) => ({ error }),
            )
          : null

        const [detail, groupThread, computer] = await Promise.all([
          taskPromise,
          getGroupConversation(groupId),
          targetBot ? getWorkspace(targetBot) : Promise.resolve(null),
        ])

        if (options.auth.value !== session || marker !== selection.value) return

        bots.value = initialList
        groups.value = initialGroups
        syncError.value = ''
        updated.value = new Date().toLocaleTimeString('zh-CN')
        if (groupThread) groupConversation.value = groupThread
        workspace.value = computer

        const currentReview = options.getSavedReview()
        if (
          computer &&
          currentReview &&
          (computer.saved_revision !== currentReview || !computer.can_release)
        ) {
          options.onCloseViewer()
        }

        const details = detail?.value
        if (details) {
          task.value = details
          if (details.bot_id !== options.activeBot.value && options.view.value !== 'control') {
            options.activeBot.value = details.bot_id
            workspace.value = null
            options.manageMounted.value = false
            options.inspectorTab.value = 'screen'
            syncAgain = true
          }
          if (
            options.view.value === 'control' &&
            !['manual', 'pausing'].includes(details.state)
          ) {
            options.onCloseViewer()
          }
        }
        return
      }

      if (!initialList.some((b) => b.id === bot)) {
        if (options.auth.value !== session || marker !== selection.value) return
        bots.value = initialList
        groups.value = initialGroups
        syncError.value = ''
        updated.value = new Date().toLocaleTimeString('zh-CN')
        options.activeBot.value = initialList[0]?.id || ''
        conversation.value = null
        workspace.value = null
        bumpSelection()
        if (options.activeBot.value) syncAgain = true
        return
      }

      const taskPromise: Promise<
        { value: TaskDetail; error?: never } | { error: unknown; value?: never }
      > | null = id
        ? getTaskDetail(id).then(
            (value) => ({ value }),
            (error: unknown) => ({ error }),
          )
        : null

      const [list, detail, thread, computer] = await Promise.all([
        Promise.resolve(initialList),
        taskPromise,
        getConversation(bot),
        getWorkspace(bot),
      ])

      if (options.auth.value !== session || marker !== selection.value) return

      bots.value = list
      groups.value = initialGroups
      syncError.value = ''
      updated.value = new Date().toLocaleTimeString('zh-CN')
      if (thread) conversation.value = thread
      workspace.value = computer

      if (detail?.error && !task.value) {
        options.onTaskError(formatErrorMessage(detail.error))
      }

      const currentReview = options.getSavedReview()
      if (
        currentReview &&
        (computer.saved_revision !== currentReview || !computer.can_release)
      ) {
        options.onCloseViewer()
      }

      const details = detail?.value
      if (details) {
        task.value = details
        if (details.bot_id !== options.activeBot.value && options.view.value !== 'control') {
          bumpSelection()
          options.activeBot.value = details.bot_id
          conversation.value = null
          workspace.value = null
          options.manageMounted.value = false
          options.inspectorTab.value = 'screen'
          syncAgain = true
        }
        if (
          options.view.value === 'control' &&
          !['manual', 'pausing'].includes(details.state)
        ) {
          options.onCloseViewer()
        }
      }
    } catch (err) {
      if (err instanceof ApiError && err.status === 401 && options.auth.value === session) {
        options.onUnauthorized()
      } else if (options.auth.value === session && marker === selection.value) {
        syncError.value = '暂时无法同步 Bot 数据。'
        if (id && !task.value) {
          options.onTaskError(formatErrorMessage(err))
        }
      }
    } finally {
      syncing = false
      if (syncAgain) {
        syncAgain = false
        scheduleSync()
      }
    }
  }

  function startEvents(): void {
    void sync()
    source?.close()
    const stream = new EventSource('/api/events')
    source = stream
    let ready = false
    stream.addEventListener('ready', () => { ready = true })
    stream.addEventListener('chat_stream', (event: MessageEvent<string>) => {
      if (source !== stream) return
      try {
        const turns = JSON.parse(event.data) as LiveChatTurn[]
        liveChat.value = Object.fromEntries(turns.map((turn) => [turn.task_id, turn]))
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
      status.value = '已连接'
      liveChat.value = {}
      scheduleSync()
    }
    stream.onmessage = (message: MessageEvent<string>) => {
      if (source !== stream) return
      scheduleSync()
      if (!ready) return
      try {
        const event = JSON.parse(message.data) as TaskEvent
        if (event.type === 'routine_reminder' && event.message) options.onReminder(event.message)
        if (event.type === 'routine_failed' && event.message) options.onRoutineFailure?.(event.message)
        if (event.type.startsWith('routine_')) options.onRoutineChange()
      } catch {
        // Synchronization also covers event streams without task payloads.
      }
    }
    stream.onerror = () => {
      status.value = '正在重连'
      scheduleSync()
    }
  }

  onBeforeUnmount(() => {
    stopEvents()
  })

  return {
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
  }
}
