import { onBeforeUnmount, ref, type Ref } from 'vue'
import {
  getConversation,
  getTaskDetail,
  getWorkspace,
  listBots,
} from '@/api'
import { formatErrorMessage } from '@/utils/format'
import {
  ApiError,
  type Bot,
  type Conversation,
  type SessionInfo,
  type TaskDetail,
  type Workspace,
} from '@/types'

export type SyncStatus = '连接中' | '已连接' | '正在重连'

export interface UseEventSyncOptions {
  auth: Ref<SessionInfo | null>
  activeBot: Ref<string>
  selectedTaskId: Ref<string>
  view: Ref<'dashboard' | 'detail' | 'control'>
  getSavedReview: () => string
  inspectorTab: Ref<'screen' | 'files' | 'manage'>
  manageMounted: Ref<boolean>
  onUnauthorized: () => void
  onTaskError: (msg: string) => void
  onCloseViewer: () => void
}

export function useEventSync(options: UseEventSyncOptions) {
  const bots = ref<Bot[]>([])
  const conversation = ref<Conversation | null>(null)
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
    task.value = null
    conversation.value = null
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

    try {
      const initialList = await listBots()
      if (!initialList.some((b) => b.id === bot)) {
        if (options.auth.value !== session || marker !== selection.value) return
        bots.value = initialList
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
    source = new EventSource('/api/events')
    source.onopen = () => {
      status.value = '已连接'
      scheduleSync()
    }
    source.onmessage = () => scheduleSync()
    source.onerror = () => {
      status.value = '正在重连'
      scheduleSync()
    }
  }

  onBeforeUnmount(() => {
    stopEvents()
  })

  return {
    bots,
    conversation,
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
