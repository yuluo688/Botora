<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import {
  cancelTask,
  deleteChatMessage,
  deleteQueuedChatMessage,
  dequeueChatMessage,
  getConversation,
  regenerateChatMessage,
  sendQueuedChatMessageNow,
} from '@/api'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import ContextMenu from '@/components/common/ContextMenu.vue'
import Icon from '@/components/common/Icon.vue'
import ImageLightbox from '@/components/common/ImageLightbox.vue'
import MessageActionPopover from '@/components/common/MessageActionPopover.vue'
import ToastNotification from '@/components/common/ToastNotification.vue'
import {
  copyMessageToClipboard,
  useChatThread,
  useMessageMenuController,
} from '@/composables/useChatThread'
import { useComposerImages } from '@/composables/useComposerImages'
import { useLocale } from '@/composables/useLocale'
import { useMediaQuery } from '@/composables/useMediaQuery'
import { useSendLongPressPopover } from '@/composables/useSendLongPressPopover'
import { useToast } from '@/composables/useToast'
import { BUSY_BOT_STATES } from '@/constants/taskStates'
import {
  formatErrorMessage,
  formatMessageDividerTime,
  normalizeAttachments,
  shouldShowMessageTime,
} from '@/utils/format'
import { isHttpUrl } from '@/utils/url'
import {
  buildDisplayNotices,
  isActiveTaskState,
  isTerminalErrorState,
} from '@/utils/chatTurn'
import { jumpToMessageElement } from '@/utils/quote'
import BotTurnBody from './BotTurnBody.vue'
import ChatArtifactList from './ChatArtifactList.vue'
import ComposerAttachmentBar from './ComposerAttachmentBar.vue'
import EditMessageDialog from './EditMessageDialog.vue'
import MessageQuoteCard from './MessageQuoteCard.vue'
import QueuedMessagesBar, { type QueuedMessageEntry } from './QueuedMessagesBar.vue'
import QuoteComposerStrip from './QuoteComposerStrip.vue'
import ScreenshotAttachment from './ScreenshotAttachment.vue'
import SubmissionWarning from './SubmissionWarning.vue'
import UserAttachmentList from './UserAttachmentList.vue'
import UserInputCard from './UserInputCard.vue'
import { ApiError } from '@/types'
import type {
  Bot,
  ChatGroup,
  ChatImageInfo,
  ChatTurn,
  ContextMenuItem,
  Conversation,
  LiveChatTurn,
  MessageQuote,
  MessageSubmissionState,
  SessionInfo,
  Task,
  Workspace,
} from '@/types'

type MessageRole = 'user' | 'assistant'

interface MessageContextData {
  turn: ChatTurn
  role: MessageRole
}

const props = withDefaults(
  defineProps<{
    bot: Bot
    bots?: Bot[]
    groups?: ChatGroup[]
    draft: string
    submission?: MessageSubmissionState
    conversation?: Conversation | null
    liveChat?: Record<string, LiveChatTurn>
    workspace?: Workspace | null
    session: SessionInfo
    taskState: (entry?: { kind?: string; state?: string } | null) => string
    visible?: boolean
    controlsActive?: boolean
  }>(),
  {
    bots: () => [],
    groups: () => [],
    submission: undefined,
    conversation: null,
    workspace: null,
    visible: true,
    controlsActive: true,
  },
)

const emit = defineEmits<{
  task: [target: { id: string; bot_id: string }]
  skillDraft: [taskId: string]
  send: [payload: { imageIds: string[]; fileIds: string[]; quote?: MessageQuote; newTask?: boolean; direct?: boolean }]
  'retry-send': []
  'abandon-send': []
  settings: []
  takeover: [task: Task]
  'forward-image-group': [image: ChatImageInfo, groupId: string]
  'update:draft': [value: string]
  refresh: []
  resend: [value: string, quote?: MessageQuote]
}>()

const { t } = useLocale()
const isCoarsePointer = useMediaQuery('(pointer: coarse)')
const isTouchActions = useMediaQuery('(max-width: 850px), (hover: none), (pointer: coarse)')
const messageMenu = useMessageMenuController<MessageContextData>(isTouchActions)
const { toast: menuNotice, showToast } = useToast(2000)

watch(() => props.bot.id, () => messageMenu.close())
watch(() => props.visible, (visible) => {
  if (!visible) messageMenu.close()
})

const composerImages = useComposerImages(() => props.session.limits, showToast)
const imageInput = ref<HTMLInputElement | null>(null)

const quote = ref<MessageQuote | null>(null)
const deleted = ref<Set<string>>(new Set())
const deleteTarget = ref<MessageContextData | null>(null)
const deleteBusy = ref(false)
const deleteError = ref('')
const editTarget = ref<ChatTurn | null>(null)
const stoppingTask = ref(false)
const regeneratingTaskId = ref('')
const watchingOlderTurn = ref<{ id: number; taskId: string } | null>(null)
let olderRefreshSeq = 0

const composer = ref<HTMLTextAreaElement | null>(null)
const content = ref<HTMLDivElement | null>(null)
const log = ref<HTMLDivElement | null>(null)
const {
  lightbox,
  openImageLightbox,
  cursor,
  loadingOlder,
  historyError,
  following,
  items: turns,
  showLatest,
  onScroll,
  loadOlder,
  patchOlderItem,
  mergeOlderItems,
} = useChatThread<ChatTurn>({
  content,
  log,
  visible: () => props.visible,
  currentItems: () => props.conversation?.turns,
  nextBefore: () => props.conversation?.next_before,
  submission: () => props.submission,
  live: () => props.liveChat,
  fetchOlder: async (before) => {
    const page = await getConversation(props.bot.id, before)
    return { items: page.turns, nextBefore: page.next_before }
  },
  onAccepted: (preserveDraft) => {
    if (!preserveDraft) {
      composerImages.clearAll()
      quote.value = null
    }
  },
})

const botBusy = computed(
  () =>
    (props.bot?.queued ?? 0) > 0 ||
    BUSY_BOT_STATES.has(props.bot?.task?.state ?? ''),
)

const text = computed({
  get: () => props.draft,
  set: (value: string) => emit('update:draft', value),
})

const canSend = computed(() => Boolean(props.session.chat || props.session.chat_open))
const canResend = computed(() =>
  canSend.value && props.controlsActive && !props.submission?.busy && !props.submission?.error,
)
const urlOnly = computed(() => !props.session.chat && Boolean(props.session.chat_open))

const {
  hasUploading: hasUploadingImage,
  hasFailed: hasFailedImage,
  uploadedImageIds,
  uploadedFileIds,
  handleFileSelect,
} = composerImages

const hasDraftInput = computed(() =>
  Boolean(text.value.trim() || composerImages.items.value.length > 0),
)

const activeTaskForStop = computed<Task | null>(() => {
  if (props.bot.task?.id && BUSY_BOT_STATES.has(props.bot.task.state)) {
    return props.bot.task
  }
  if (props.workspace?.task?.id && BUSY_BOT_STATES.has(props.workspace.task.state)) {
    return props.workspace.task
  }
  return null
})

const isApprovalPending = computed(() =>
  Boolean(
    activeTaskForStop.value?.state === 'waiting_user' &&
      activeTaskForStop.value?.pending_input?.confirmation,
  ),
)

const isStopMode = computed(() =>
  Boolean(
    !hasDraftInput.value &&
      activeTaskForStop.value &&
      canSend.value &&
      !props.submission?.busy &&
      !props.submission?.error,
  ),
)

const canTurnTakeover = (turn: ChatTurn): boolean =>
  Boolean(
    props.workspace?.task?.id === turn.task_id &&
      props.workspace?.can_takeover,
  )

const displayTurnNotices = (turn: ChatTurn): string[] =>
  buildDisplayNotices({
    notices: turn.notices,
    fallbackNotice: turn.notice,
    reply: turn.reply_deleted ? '' : turn.reply,
    excludedTitles: [turn.pending_input?.title, turn.input_receipt?.title],
  })

const showAssistantMessage = (turn: ChatTurn): boolean => {
  if (isDeleted(turn, 'assistant')) return false
  if (turn.reply && !turn.reply_deleted) return true
  if (turn.reply_deleted) return false
  if (displayTurnNotices(turn).length > 0) return true
  if (turn.exchanges?.length) return true
  return isActiveTaskState(turn.state) || isTerminalErrorState(turn.state)
}

const pendingSync = computed(
  () =>
    Boolean(props.submission?.accepted) &&
    !props.conversation?.turns?.some((turn) => turn.task_id === props.submission?.accepted),
)

const hasTurnInput = (turn: ChatTurn): boolean =>
  !turn.prompt_deleted &&
  !isDeleted(turn, 'user') &&
  Boolean(turn.prompt || turn.input_images?.length || turn.input_files?.length)

const hasAssistantReply = (turn: ChatTurn): boolean =>
  Boolean(turn.reply) && !turn.reply_deleted && !isDeleted(turn, 'assistant')

const canRegenerateTurn = (turn: ChatTurn): boolean =>
  hasTurnInput(turn) &&
  !turn.reply_deleted &&
  !isDeleted(turn, 'assistant') &&
  !isActiveTaskState(turn.state)

const hasAssistantActions = (turn: ChatTurn): boolean =>
  hasAssistantReply(turn) || (isTerminalErrorState(turn.state) && canRegenerateTurn(turn))

const isRegenerateDisabled = (turn: ChatTurn): boolean =>
  botBusy.value ||
  Boolean(regeneratingTaskId.value) ||
  Boolean(props.submission?.busy) ||
  !props.controlsActive ||
  !canSend.value ||
  !canRegenerateTurn(turn)

function processSummary(turn: ChatTurn): string {
  const status = props.taskState(turn)
  const count = turn.steps?.length ?? 0
  if (!count) return status
  return status
    ? t('chat.processStepsWithStatus', { status, count })
    : t('chat.processStepsOnly', { count })
}

function buildActions(turn: ChatTurn, role: MessageRole): ContextMenuItem[] {
  if (role === 'user') {
    const hasText = Boolean(turn.prompt)
    return [
      ...(hasText
        ? [
            { id: 'copy', label: t('chat.copyText'), icon: 'copy' as const },
            { id: 'quote', label: t('chat.quoteReply'), icon: 'quote' as const },
            { id: 'edit', label: t('chat.editAndResend'), icon: 'rename' as const },
            { separator: true as const },
          ]
        : []),
      {
        id: 'delete',
        label: t('chat.deleteMessage'),
        icon: 'delete',
        danger: true,
        disabled: botBusy.value,
        hint: botBusy.value ? t('sidebar.botWorking') : '',
      },
    ]
  }
  const hasReply = hasAssistantReply(turn)
  const items: ContextMenuItem[] = []
  if (hasReply) {
    items.push(
      { id: 'copy', label: t('chat.copyText'), icon: 'copy' },
      { id: 'quote', label: t('chat.quoteReply'), icon: 'quote' },
      { id: 'markdown', label: t('chat.copyMarkdown'), icon: 'markdown' as const },
    )
  }
  items.push({
    id: 'retry',
    label: t('chat.regenerate'),
    icon: 'retry' as const,
    disabled: isRegenerateDisabled(turn),
    hint: botBusy.value ? t('sidebar.botWorking') : '',
  })
  if (
    hasReply &&
    props.session.settings &&
    turn.state === 'succeeded' &&
    hasTurnInput(turn)
  ) {
    items.push({ id: 'skill-draft', label: t('chat.saveAsSkill'), icon: 'file' as const })
  }
  if (hasReply) {
    items.push(
      { separator: true },
      {
        id: 'delete',
        label: t('chat.deleteMessage'),
        icon: 'delete',
        danger: true,
        disabled: botBusy.value,
        hint: botBusy.value ? t('sidebar.botWorking') : '',
      },
    )
  }
  return items
}

function resolveMessageAnchor(target: HTMLElement | null, role: MessageRole): HTMLElement | null {
  if (!target) return null
  if (role === 'user') {
    return target.querySelector<HTMLElement>('.chat-bubble.prompt') ?? target
  }
  return target.querySelector<HTMLElement>('.mobile-action-more') ?? target
}

function openContext(e: MouseEvent, turn: ChatTurn, role: MessageRole): void {
  messageMenu.openContext(
    e,
    buildActions(turn, role),
    messageMenuTitle(role),
    { turn, role },
    `${role}:${turn.id}`,
    resolveMessageAnchor(e.currentTarget as HTMLElement | null, role),
  )
}

function handleMessageKey(e: KeyboardEvent, turn: ChatTurn, role: MessageRole): void {
  messageMenu.handleKey(
    e,
    buildActions(turn, role),
    messageMenuTitle(role),
    { turn, role },
    `${role}:${turn.id}`,
    resolveMessageAnchor(e.currentTarget as HTMLElement | null, role),
  )
}

function onUserMessageTap(e: MouseEvent, turn: ChatTurn): void {
  const stack = e.currentTarget as HTMLElement | null
  messageMenu.onTap(
    e,
    `user:${turn.id}`,
    () => buildActions(turn, 'user'),
    messageMenuTitle('user'),
    { turn, role: 'user' },
    () => resolveMessageAnchor(stack, 'user'),
  )
}

function toggleAssistantMoreMenu(e: MouseEvent, turn: ChatTurn): void {
  messageMenu.toggleAnchored(
    e,
    `assistant:${turn.id}`,
    buildActions(turn, 'assistant'),
    messageMenuTitle('assistant'),
    { turn, role: 'assistant' },
    e.currentTarget as HTMLElement | null,
  )
}

function messageMenuTitle(role: MessageRole): string {
  return role === 'user'
    ? t('chat.yourMessageTitle')
    : t('chat.botReplyTitle', { name: props.bot.name })
}

async function runMessageAction(id: string, data: MessageContextData): Promise<void> {
  messageMenu.close()
  const { turn, role } = data
  const value = (role === 'user' ? turn.prompt : turn.reply) ?? ''

  if (id === 'delete') {
    deleteTarget.value = data
    deleteError.value = ''
    return
  }
  if (id === 'quote') {
    quote.value = {
      text: value,
      role,
      sender_name: role === 'user' ? t('common.you') : props.bot.name,
      task_id: turn.task_id,
    }
    await nextTick()
    composer.value?.focus()
    return
  }
  if (id === 'edit') {
    editTarget.value = turn
    return
  }
  if (id === 'retry') {
    await regenerateTurn(turn)
    return
  }
  if (id === 'skill-draft') {
    emit('skillDraft', turn.task_id)
    return
  }
  await copyMessageToClipboard(value, showToast)
}

function inCurrentTurns(turnId: number): boolean {
  return Boolean(props.conversation?.turns.some((item) => item.id === turnId))
}

async function refreshWatchingOlderTurn(target: { id: number; taskId: string }): Promise<void> {
  if (inCurrentTurns(target.id)) {
    watchingOlderTurn.value = null
    return
  }
  const botId = props.bot.id
  const seq = ++olderRefreshSeq
  try {
    const page = await getConversation(botId, target.id + 1)
    if (seq !== olderRefreshSeq || props.bot.id !== botId) return
    mergeOlderItems(page.turns)
    const updated = page.turns.find((item) => item.id === target.id)
    if (updated && !isActiveTaskState(updated.state)) {
      watchingOlderTurn.value = null
    }
  } catch {
    // Ignore transient sync errors; the next event or refresh will retry.
  }
}

async function regenerateTurn(turn: ChatTurn): Promise<void> {
  if (isRegenerateDisabled(turn)) return
  const botId = props.bot.id
  regeneratingTaskId.value = turn.task_id
  try {
    await regenerateChatMessage(botId, turn.task_id)
    if (props.bot.id !== botId) return
    const key = `${turn.task_id}/assistant`
    if (deleted.value.has(key)) {
      const nextDeleted = new Set(deleted.value)
      nextDeleted.delete(key)
      deleted.value = nextDeleted
    }
    if (!inCurrentTurns(turn.id)) {
      patchOlderItem(turn.id, (prev) => ({
        ...prev,
        state: 'queued',
        message: t('chatTurn.queued'),
        progress: '',
        reply: '',
        notice: '',
        notices: undefined,
        steps: undefined,
        exchanges: undefined,
        screenshot: undefined,
        attachment: undefined,
        attachments: undefined,
        browse_artifact_url: undefined,
        browse_evidence: undefined,
        pending_input: undefined,
        input_receipt: undefined,
        workspace_opened: false,
      }))
      watchingOlderTurn.value = { id: turn.id, taskId: turn.task_id }
    }
    emit('refresh')
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      emit('refresh')
    }
    showToast(formatErrorMessage(err))
  } finally {
    if (regeneratingTaskId.value === turn.task_id) {
      regeneratingTaskId.value = ''
    }
  }
}

function resendEditedMessage(value: string, editedQuote?: MessageQuote): void {
  if (!canResend.value || !editTarget.value) return
  editTarget.value = null
  emit('resend', value, editedQuote)
}

function jumpToQuotedMessage(targetQuote: MessageQuote): boolean {
  if (!targetQuote.task_id) return false
  const targetRole = targetQuote.role === 'user' ? 'user' : 'assistant'
  return jumpToMessageElement(log.value, `${targetRole}:${targetQuote.task_id}`)
}

async function handleMenuAction(id: string): Promise<void> {
  const data = messageMenu.menu.value?.data
  if (!data) return
  await runMessageAction(id, data)
}

async function deleteMessage(): Promise<void> {
  if (!deleteTarget.value) return
  const { turn, role } = deleteTarget.value
  deleteBusy.value = true
  try {
    await deleteChatMessage(props.bot.id, turn.task_id, role)
    deleted.value = new Set([...deleted.value, `${turn.task_id}/${role}`])
    deleteTarget.value = null
    emit('refresh')
  } catch (err) {
    deleteError.value = formatErrorMessage(err)
  } finally {
    deleteBusy.value = false
  }
}

async function stopActiveTask(targetTask?: Task | null): Promise<void> {
  const taskToStop = targetTask ?? activeTaskForStop.value ?? props.bot.task
  if (!taskToStop?.id || stoppingTask.value) return
  stoppingTask.value = true
  try {
    await cancelTask(taskToStop.id, taskToStop.version)
    emit('refresh')
    showToast(t('chat.stopSent'))
  } catch (err) {
    showToast(formatErrorMessage(err))
  } finally {
    stoppingTask.value = false
  }
}

function isDeleted(turn: ChatTurn, role: MessageRole): boolean {
  return deleted.value.has(`${turn.task_id}/${role}`)
}

const hasNonQueuedActiveTurn = computed(() =>
  turns.value.some((turn) =>
    ['running', 'waiting_user', 'manual', 'pausing'].includes(turn.state),
  ),
)
const hasActiveOrIdleSession = computed(() =>
  hasNonQueuedActiveTurn.value ||
  ['running', 'waiting_user', 'manual', 'pausing'].includes(props.bot?.task?.state ?? '') ||
  Boolean(props.workspace?.saved_revision),
)
const trailingQueuedStart = computed(() => {
  const list = turns.value
  let idx = list.length
  while (idx > 0 && list[idx - 1]!.state === 'queued') {
    idx -= 1
  }
  return idx
})
const queuedTurns = computed<ChatTurn[]>(() => {
  const trailing = turns.value.slice(trailingQueuedStart.value)
  if (!trailing.length) return []
  if (hasActiveOrIdleSession.value) return trailing
  return trailing.length > 1 ? trailing.slice(1) : []
})
const queuedTurnIds = computed(() => new Set(queuedTurns.value.map((turn) => turn.task_id)))
const visibleTurns = computed(() =>
  turns.value.filter((turn) => !queuedTurnIds.value.has(turn.task_id)),
)
const queuedBarItems = computed<QueuedMessageEntry[]>(() =>
  queuedTurns.value.map((turn) => ({
    id: turn.task_id,
    text: turn.prompt,
    imageCount: turn.input_images?.length ?? 0,
    fileCount: turn.input_files?.length ?? 0,
    hasQuote: Boolean(turn.quote),
  })),
)
const queueBusyId = ref('')
const replaceDraftTaskId = ref('')

const canSubmitDraft = computed(() =>
  Boolean(text.value.trim() || uploadedImageIds.value.length || uploadedFileIds.value.length) &&
  !hasUploadingImage.value &&
  !hasFailedImage.value &&
  canSend.value &&
  Boolean(props.conversation) &&
  !props.submission?.busy &&
  !props.submission?.error,
)

const canDirectDraft = computed(() =>
  Boolean((botBusy.value || props.workspace?.saved_revision) && canSubmitDraft.value),
)

const directPopover = ref<HTMLButtonElement | null>(null)
const sendButton = ref<HTMLButtonElement | null>(null)

const {
  popoverOpen: directPopoverOpen,
  closePopover: closeDirectPopover,
  reset: resetDirectPopover,
  onPointerDown: onSendPointerDown,
  onPointerMove: onSendPointerMove,
  onPointerEnd: onSendPointerEnd,
  onButtonClick: onSendButtonClick,
  onButtonContextMenu: onSendButtonContextMenu,
  triggerPopoverAction: sendDirectDraftMessage,
} = useSendLongPressPopover({
  enabled: canDirectDraft,
  triggerButton: sendButton,
  popoverEl: directPopover,
  isStopMode,
  onStop: () => void stopActiveTask(activeTaskForStop.value),
  onPopoverAction: () => send({ direct: true }),
})

watch(() => props.bot.id, () => {
  resetDirectPopover()
  regeneratingTaskId.value = ''
  watchingOlderTurn.value = null
  olderRefreshSeq += 1
  queueBusyId.value = ''
  replaceDraftTaskId.value = ''
})

watch(
  [() => props.conversation, () => props.bot.task],
  () => {
    if (watchingOlderTurn.value) {
      void refreshWatchingOlderTurn(watchingOlderTurn.value)
    }
  },
)

function send(mode: { newTask?: boolean; direct?: boolean } = {}): void {
  if (!canSubmitDraft.value) return
  closeDirectPopover()
  const direct = Boolean(mode.direct && (botBusy.value || props.workspace?.saved_revision))
  const newTask = !direct && Boolean(mode.newTask ?? botBusy.value)
  emit('send', {
    imageIds: uploadedImageIds.value,
    fileIds: uploadedFileIds.value,
    ...(quote.value ? { quote: quote.value } : {}),
    ...(newTask ? { newTask: true } : {}),
    ...(direct ? { direct: true } : {}),
  })
}

function onEnter(event: KeyboardEvent): void {
  if (event.isComposing || event.keyCode === 229 || event.shiftKey || event.altKey) {
    return
  }
  const directRequested = event.ctrlKey || event.metaKey
  if (!directRequested && isCoarsePointer.value) return
  event.preventDefault()
  if (directRequested) {
    send({ direct: true })
  } else {
    send({ newTask: botBusy.value })
  }
}

async function sendQueuedNow(taskId: string): Promise<void> {
  if (queueBusyId.value || !props.controlsActive) return
  const botId = props.bot.id
  queueBusyId.value = taskId
  try {
    await sendQueuedChatMessageNow(botId, taskId)
    emit('refresh')
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('refresh')
    showToast(formatErrorMessage(err))
  } finally {
    if (queueBusyId.value === taskId) queueBusyId.value = ''
  }
}

async function performEditQueued(taskId: string): Promise<void> {
  if (queueBusyId.value || !props.controlsActive) return
  const botId = props.bot.id
  queueBusyId.value = taskId
  try {
    const res = await dequeueChatMessage(botId, taskId)
    if (props.bot.id !== botId) return
    text.value = res.text ?? ''
    quote.value = res.quote ?? null
    composerImages.restoreUploadedMedia(res.images, res.files)
    emit('refresh')
    await nextTick()
    composer.value?.focus()
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('refresh')
    showToast(formatErrorMessage(err))
  } finally {
    if (queueBusyId.value === taskId) queueBusyId.value = ''
  }
}

function editQueued(taskId: string): void {
  if (queueBusyId.value || !props.controlsActive) return
  if (hasDraftInput.value || Boolean(quote.value)) {
    replaceDraftTaskId.value = taskId
    return
  }
  void performEditQueued(taskId)
}

function confirmReplaceDraftWithQueued(): void {
  const taskId = replaceDraftTaskId.value
  replaceDraftTaskId.value = ''
  if (taskId) void performEditQueued(taskId)
}

async function deleteQueued(taskId: string): Promise<void> {
  if (queueBusyId.value || !props.controlsActive) return
  const botId = props.bot.id
  queueBusyId.value = taskId
  try {
    await deleteQueuedChatMessage(botId, taskId)
    emit('refresh')
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('refresh')
    showToast(formatErrorMessage(err))
  } finally {
    if (queueBusyId.value === taskId) queueBusyId.value = ''
  }
}
</script>

<template>
  <section
    class="chat"
    aria-labelledby="chat-title"
    @click="messageMenu.onContainerClick"
    @dragenter="composerImages.onDragEnter"
    @dragover.prevent
    @dragleave="composerImages.onDragLeave"
    @drop="composerImages.onDrop"
  >
    <div v-if="composerImages.dragging.value && session.chat" class="drop-overlay">
      <Icon name="attachment" :size="28" />
      <strong>{{ t('chat.dropToUpload') }}</strong>
    </div>

    <div
      ref="log"
      class="chat-log"
      role="log"
      :aria-label="t('chat.historyAria')"
      tabindex="0"
      @scroll.passive="onScroll"
    >
      <div
        ref="content"
        class="thread-flow single-chat"
        :class="{ 'thread-empty': conversation && !turns.length }"
      >
        <p v-if="!conversation" class="muted">{{ t('chat.syncingConversation') }}</p>
        <div v-else-if="!visibleTurns.length && !queuedBarItems.length" class="chat-empty">
          <BotAvatar :id="bot.id" :appearance="bot.appearance" :state="bot.task?.state" />
          <h2>{{ session.chat ? bot.name : urlOnly ? t('chat.openWebpage') : t('chat.configureModel') }}</h2>
        </div>

        <button
          v-if="cursor ?? conversation?.next_before"
          class="older"
          type="button"
          :disabled="loadingOlder"
          @click="loadOlder"
        >
          {{ loadingOlder ? t('chat.loading') : t('chat.loadOlder') }}
        </button>
        <p v-if="historyError" role="alert" class="error history-error">{{ historyError }}</p>

        <article v-for="(turn, idx) in visibleTurns" :key="turn.id" class="chat-turn">
          <time
            v-if="shouldShowMessageTime(visibleTurns[idx - 1]?.created_at, turn.created_at)"
            class="message-time"
            :datetime="turn.created_at"
          >
            {{ formatMessageDividerTime(turn.created_at) }}
          </time>

          <div
            v-if="(turn.prompt || turn.quote || turn.input_images?.length || turn.input_files?.length) && !isDeleted(turn, 'user')"
            class="message-hover-wrap user"
          >
            <div class="message-hover-actions" :aria-label="t('chat.quickUserActions')">
              <button
                v-if="turn.prompt"
                type="button"
                :title="t('common.copy')"
                :aria-label="t('common.copy')"
                @click.stop="runMessageAction('copy', { turn, role: 'user' })"
              >
                <Icon name="copy" :size="13" />
              </button>
              <button
                v-if="turn.prompt"
                type="button"
                :title="t('chat.quote')"
                :aria-label="t('chat.quote')"
                @click.stop="runMessageAction('quote', { turn, role: 'user' })"
              >
                <Icon name="quote" :size="13" />
              </button>
              <button
                v-if="turn.prompt"
                type="button"
                :title="t('chat.editAndResend')"
                :aria-label="t('chat.editAndResend')"
                @click.stop="runMessageAction('edit', { turn, role: 'user' })"
              >
                <Icon name="rename" :size="13" />
              </button>
              <button
                type="button"
                :title="t('common.delete')"
                :aria-label="t('common.delete')"
                :disabled="botBusy"
                @click.stop="runMessageAction('delete', { turn, role: 'user' })"
              >
                <Icon name="delete" :size="13" />
              </button>
            </div>
            <div
              class="user-message-stack"
              :class="{ 'menu-active': messageMenu.isOpenFor(`user:${turn.id}`) }"
              :data-message-key="`user:${turn.task_id}`"
              role="group"
              tabindex="0"
              :aria-label="t('chat.yourMessageMore')"
              aria-haspopup="menu"
              @contextmenu="openContext($event, turn, 'user')"
              @keydown="handleMessageKey($event, turn, 'user')"
              @pointerdown="messageMenu.onTapPointerDown($event, `user:${turn.id}`)"
              @pointercancel="messageMenu.onTapPointerCancel"
              @click="onUserMessageTap($event, turn)"
            >
              <span class="sr-only">{{ t('common.you') }}</span>
              <div
                v-if="turn.input_images?.length"
                class="user-image-grid"
                :class="{ single: turn.input_images.length === 1 }"
              >
                <button
                  v-for="(img, idx) in turn.input_images"
                  :key="img.id"
                  type="button"
                  class="user-image-tile"
                  :aria-label="`${t('chat.zoomView')} ${img.name}`"
                  @click.stop="openImageLightbox(turn.input_images!, idx)"
                >
                  <img :src="`/api/chat-images/${img.id}`" :alt="img.name" loading="lazy">
                </button>
              </div>
              <UserAttachmentList :files="turn.input_files" />
              <div v-if="turn.prompt" class="chat-bubble prompt">
                <p>{{ turn.prompt }}</p>
              </div>
              <MessageQuoteCard
                v-if="turn.quote"
                :quote="turn.quote"
                :fallback-sender="bot.name"
                :on-jump="jumpToQuotedMessage"
              />
            </div>
          </div>

          <div
            v-if="showAssistantMessage(turn)"
            class="assistant-message"
            :class="{ 'message-hover-wrap assistant': hasAssistantActions(turn) }"
            :data-message-key="`assistant:${turn.task_id}`"
            :title="formatMessageDividerTime(turn.created_at)"
            :role="hasAssistantActions(turn) ? 'group' : undefined"
            :tabindex="hasAssistantActions(turn) ? 0 : undefined"
            :aria-label="hasAssistantActions(turn) ? t('chat.botReplyMore') : undefined"
            :aria-haspopup="hasAssistantActions(turn) ? 'menu' : undefined"
            @contextmenu="hasAssistantActions(turn) && openContext($event, turn, 'assistant')"
            @keydown="hasAssistantActions(turn) && handleMessageKey($event, turn, 'assistant')"
          >
            <BotTurnBody
              :state="turn.state"
              :message="turn.message"
              :progress="turn.progress"
              :notices="turn.notices"
              :fallback-notice="turn.notice"
              :reply="turn.reply"
              :live="liveChat?.[turn.task_id]"
              :reply-deleted="turn.reply_deleted"
              :pending-input-title="turn.pending_input?.title"
              :input-receipt-title="turn.input_receipt?.title"
              :exchanges="turn.exchanges"
              :bots="bots"
              :can-takeover="canTurnTakeover(turn) && !turn.pending_input"
              :can-view-process="Boolean(turn.steps?.length)"
              :host-desktop="Boolean(workspace?.pages?.some((p) => p.host_desktop) && !workspace?.pages?.some((p) => !p.host_desktop))"
              :controls-active="controlsActive"
              :bot-id="bot.id"
              :task-id="turn.task_id"
              :attachments="normalizeAttachments(turn)"
              @task="emit('task', $event)"
              @takeover="workspace?.task && emit('takeover', workspace.task)"
              @open-settings="emit('settings')"
            />
            <div
              v-if="hasAssistantActions(turn)"
              class="message-hover-actions assistant-actions"
              :aria-label="t('chat.quickAssistantActions')"
            >
              <button
                v-if="hasAssistantReply(turn)"
                type="button"
                :title="t('common.copy')"
                :aria-label="t('common.copy')"
                @click.stop="runMessageAction('copy', { turn, role: 'assistant' })"
              >
                <Icon name="copy" :size="13" />
              </button>
              <button
                v-if="hasAssistantReply(turn)"
                type="button"
                :title="t('chat.quote')"
                :aria-label="t('chat.quote')"
                @click.stop="runMessageAction('quote', { turn, role: 'assistant' })"
              >
                <Icon name="quote" :size="13" />
              </button>
              <button
                type="button"
                :title="canSend ? t('chat.regenerate') : t('chat.configureModelFirst')"
                :aria-label="t('chat.regenerate')"
                :disabled="isRegenerateDisabled(turn)"
                @click.stop="runMessageAction('retry', { turn, role: 'assistant' })"
              >
                <Icon name="retry" :size="13" />
              </button>
              <button
                v-if="hasAssistantReply(turn)"
                type="button"
                :title="t('common.delete')"
                :aria-label="t('common.delete')"
                :disabled="botBusy"
                @click.stop="runMessageAction('delete', { turn, role: 'assistant' })"
              >
                <Icon name="delete" :size="13" />
              </button>
              <button
                v-if="hasAssistantReply(turn)"
                type="button"
                class="mobile-action-more"
                :data-message-menu-toggle="`assistant:${turn.id}`"
                :aria-expanded="messageMenu.isOpenFor(`assistant:${turn.id}`)"
                :title="t('chat.moreActions')"
                :aria-label="t('chat.moreActions')"
                @click.stop="toggleAssistantMoreMenu($event, turn)"
              >
                <Icon name="more" :size="13" />
              </button>
            </div>
          </div>

          <UserInputCard
            v-if="
              !turn.reply_deleted &&
              !isDeleted(turn, 'assistant') &&
              ((turn.pending_input && turn.state === 'waiting_user') || turn.input_receipt)
            "
            :key="`${turn.task_id}:${turn.pending_input?.prompt_id || turn.input_receipt?.prompt_id || ''}`"
            :task-id="turn.task_id"
            :task-version="turn.task_version"
            :prompt="turn.state === 'waiting_user' ? turn.pending_input : null"
            :receipt="turn.input_receipt"
            :disabled="!controlsActive"
            @submitted="emit('refresh')"
          />

          <button
            v-if="turn.steps?.length && !isActiveTaskState(turn.state) && !isDeleted(turn, 'assistant')"
            class="chat-process"
            type="button"
            :disabled="!controlsActive"
            @click="emit('task', { id: turn.task_id, bot_id: bot.id })"
          >
            <span class="chat-process-icon"><Icon :name="turn.state === 'succeeded' ? 'check' : 'clock'" :size="15" /></span>
            <span class="chat-process-status">{{ processSummary(turn) }}</span>
            <span class="chat-process-action">{{ t('chat.viewProcess') }} <Icon name="chevron" :size="13" /></span>
          </button>

          <div
            v-if="isHttpUrl(turn.browse_artifact_url)"
            class="chat-artifact"
          >
            <a
              :href="turn.browse_artifact_url"
              target="_blank"
              rel="noreferrer"
            >
              {{ turn.browse_evidence ? t('chat.openExcerptSource') : t('chat.openVisitedWebpage') }}
            </a>
            <p
              v-if="turn.browse_artifact_url && !turn.browse_evidence"
              class="muted small browse-evidence"
            >
              {{ t('chat.pageOpenedUnverified') }}
            </p>
            <p v-if="turn.browse_evidence" class="muted small browse-evidence">
              {{ t('chat.verifiedExcerpt', { excerpt: turn.browse_evidence }) }}
            </p>
          </div>

          <ScreenshotAttachment
            v-if="turn.screenshot && !turn.reply_deleted && !isDeleted(turn, 'assistant')"
            :screenshot="turn.screenshot"
            :bot-id="bot.id"
            :task-id="turn.task_id"
          />

          <ChatArtifactList
            v-if="!turn.reply_deleted && !isDeleted(turn, 'assistant')"
            :attachments="normalizeAttachments(turn)"
            :bot-id="bot.id"
            :task-id="turn.task_id"
          />
        </article>
      </div>
    </div>

    <div class="composer-wrap">
      <div class="composer-inner">
        <button
          v-if="!following && visibleTurns.length && !(directPopoverOpen && canDirectDraft)"
          class="jump-latest"
          type="button"
          @click="showLatest"
        >
          <Icon name="down" :size="16" /> {{ t('chat.jumpLatest') }}
        </button>

        <div v-if="!session.chat" class="model-offline">
          <span><Icon name="sliders" :size="15" />{{ urlOnly ? t('chat.urlOnlyOfflineHint') : t('chat.modelOfflineHint') }}</span>
          <button
            v-if="session.settings"
            type="button"
            class="accent"
            :disabled="!controlsActive"
            @click="emit('settings')"
          >
            {{ t('chat.configureModelBtn') }}
          </button>
        </div>
        <SubmissionWarning
          v-if="submission?.error"
          :submission="submission"
          :draft="draft"
          :can-send="canSend"
          @retry="emit('retry-send')"
          @abandon="emit('abandon-send')"
        />
        <p v-else-if="pendingSync" role="status" class="muted small send-feedback">
          {{ t('chat.messageSubmittedSyncing') }}
        </p>

        <QueuedMessagesBar
          :items="queuedBarItems"
          :subtitle="t('queued.afterTask')"
          :busy-id="queueBusyId"
          :disabled="!controlsActive"
          @send-now="sendQueuedNow"
          @edit="editQueued"
          @delete="deleteQueued"
        />

        <div class="composer-compose-shell">
          <button
            v-if="directPopoverOpen && canDirectDraft"
            ref="directPopover"
            type="button"
            class="send-queue-popover"
            :title="t('chat.directSendTitle')"
            :aria-label="t('chat.directSend')"
            @click="sendDirectDraftMessage"
          >
            <Icon name="arrowRight" :size="15" />
            <span>{{ t('chat.directSend') }}</span>
          </button>

          <form class="chat-compose" @submit.prevent="send()">
          <QuoteComposerStrip
            :quote="quote"
            :fallback-sender="bot.name"
            @clear="quote = null"
          />

          <ComposerAttachmentBar
            :items="composerImages.items.value"
            @remove="composerImages.removeAt($event)"
          />

          <div class="composer-bar">
            <label class="sr-only" for="chat-message">{{ t('chat.composerLabel', { name: bot.name }) }}</label>
            <textarea
              id="chat-message"
              ref="composer"
              v-model="text"
              rows="1"
              :disabled="!canSend"
              :placeholder="
                urlOnly
                  ? t('chat.placeholderUrl')
                  : isApprovalPending
                    ? t('chat.placeholderApprovalPending')
                    : botBusy
                      ? isTouchActions
                        ? t('chat.placeholderBusyTouch')
                        : t('chat.placeholderBusy')
                      : t('chat.placeholderMessage')
              "
              aria-describedby="composer-help"
              @keydown.enter="onEnter"
              @paste="composerImages.onPaste"
            />
          </div>

          <div class="composer-toolbar">
            <input
              ref="imageInput"
              type="file"
              multiple
              class="sr-only"
              @change="handleFileSelect"
            >
            <button
              v-if="session.chat"
              type="button"
              class="composer-tool-btn"
              :title="t('chat.uploadAttachmentTitle')"
              :aria-label="t('chat.uploadAttachment')"
              :disabled="!canSend || composerImages.items.value.length >= composerImages.maxTotalItems.value"
              @click="imageInput?.click()"
            >
              <Icon name="attachment" :size="15" />
            </button>
            <button
              ref="sendButton"
              :type="isStopMode ? 'button' : 'submit'"
              class="send-button"
              :class="{ 'is-stop': isStopMode }"
              :title="
                isStopMode
                  ? t('chat.stopTaskTitle')
                  : botBusy
                    ? isTouchActions
                      ? t('chat.sendQueueLongPress')
                      : t('chat.sendQueueCtrlEnter')
                    : t('chat.sendMessage')
              "
              :aria-label="
                isStopMode
                  ? stoppingTask
                    ? t('chat.stopping')
                    : t('chat.stopTask')
                  : botBusy
                    ? t('chat.queueSend')
                    : t('chat.sendMessage')
              "
              :disabled="
                isStopMode
                  ? Boolean(stoppingTask || !controlsActive)
                    : !canSubmitDraft
              "
              @pointerdown="onSendPointerDown"
              @pointermove="onSendPointerMove"
              @pointerup="onSendPointerEnd"
              @pointercancel="onSendPointerEnd"
              @contextmenu="onSendButtonContextMenu"
              @click="onSendButtonClick"
            >
              <Icon :name="isStopMode ? 'stop' : 'send'" :size="isStopMode ? 13 : 15" />
            </button>
          </div>
        </form>
        </div>

        <p id="composer-help" class="sr-only">{{ t('chat.composerHelpSr') }}</p>
      </div>
    </div>
  </section>

  <MessageActionPopover
    v-if="messageMenu.menu.value && messageMenu.menu.value.popover"
    :menu="messageMenu.menu.value"
    @close="messageMenu.close()"
    @action="handleMenuAction"
  />
  <ContextMenu
    v-else-if="messageMenu.menu.value"
    :menu="messageMenu.menu.value"
    :wide="messageMenu.menu.value.data.role === 'user'"
    @close="messageMenu.close()"
    @action="handleMenuAction"
  />
  <ConfirmDialog
    v-if="deleteTarget"
    :title="t('chat.deleteMessage')"
    :text="t('chat.deleteMessageConfirm')"
    :busy="deleteBusy"
    :error="deleteError"
    @close="deleteTarget = null"
    @confirm="deleteMessage"
  />
  <ConfirmDialog
    v-if="replaceDraftTaskId"
    :title="t('queued.editReplaceTitle')"
    :text="t('queued.editReplaceText')"
    :confirm="t('queued.editReplaceConfirm')"
    @close="replaceDraftTaskId = ''"
    @confirm="confirmReplaceDraftWithQueued"
  />
  <EditMessageDialog
    v-if="editTarget"
    :text="editTarget.prompt"
    :quote="editTarget.quote"
    :fallback-sender="bot.name"
    :can-send="canResend"
    @close="editTarget = null"
    @send="resendEditedMessage"
  />
  <ImageLightbox
    v-if="lightbox"
    :images="lightbox.images"
    :start-index="lightbox.index"
    :can-reuse="canSend"
    :groups="groups"
    @close="lightbox = null"
    @reuse="composerImages.addExistingImage($event)"
    @forward-group="(img, gid) => emit('forward-image-group', img, gid)"
  />
  <ToastNotification :message="menuNotice" />
</template>
