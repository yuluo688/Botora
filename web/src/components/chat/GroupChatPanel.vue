<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import {
  deleteGroupMessage,
  deleteQueuedGroupMessage,
  dequeueGroupMessage,
  getGroupConversation,
  sendQueuedGroupMessageNow,
  stopGroupRun,
} from '@/api'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import ContextMenu from '@/components/common/ContextMenu.vue'
import Icon from '@/components/common/Icon.vue'
import ImageLightbox from '@/components/common/ImageLightbox.vue'
import MessageActionPopover from '@/components/common/MessageActionPopover.vue'
import ToastNotification from '@/components/common/ToastNotification.vue'
import GroupAvatar from '@/components/group/GroupAvatar.vue'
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
import { formatErrorMessage, formatMessageClock, formatMessageDividerTime, shouldShowMessageTime } from '@/utils/format'
import { jumpToMessageElement } from '@/utils/quote'
import { isHttpsUrl } from '@/utils/url'
import BotTurnBody from './BotTurnBody.vue'
import ChatArtifactList from './ChatArtifactList.vue'
import ComposerAttachmentBar from './ComposerAttachmentBar.vue'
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
  ContextMenuItem,
  GroupConversation,
  GroupMessage,
  LiveChatTurn,
  MessageQuote,
  MessageSubmissionState,
  SessionInfo,
} from '@/types'

const props = withDefaults(
  defineProps<{
    group: ChatGroup
    bots: Bot[]
    groups?: ChatGroup[]
    forwardedImages?: ChatImageInfo[]
    draft: string
    submission?: MessageSubmissionState
    conversation?: GroupConversation | null
    liveChat?: Record<string, LiveChatTurn>
    session: SessionInfo
    taskState: (entry?: { kind?: string; state?: string } | null) => string
    visible?: boolean
    controlsActive?: boolean
  }>(),
  {
    groups: () => [],
    forwardedImages: () => [],
    submission: undefined,
    conversation: null,
    visible: true,
    controlsActive: true,
  },
)

const emit = defineEmits<{
  task: [target: { id: string; bot_id: string }]
  send: [payload: { mentions: string[]; imageIds: string[]; fileIds: string[]; quote?: MessageQuote; newTask?: boolean; direct?: boolean }]
  'retry-send': []
  'abandon-send': []
  settings: []
  'edit-group': []
  'takeover-bot': [botId: string, taskId: string]
  'forward-image-group': [image: ChatImageInfo, groupId: string]
  'consume-forwarded-images': []
  'update:draft': [value: string]
  refresh: []
}>()

const { t } = useLocale()
const isCoarsePointer = useMediaQuery('(pointer: coarse)')
const isNarrow = useMediaQuery('(max-width: 850px)')
const isTouchActions = useMediaQuery('(max-width: 850px), (hover: none), (pointer: coarse)')
const messageMenu = useMessageMenuController<GroupMessage>(isTouchActions)
const { toast: notice, showToast } = useToast(2000)

watch(() => props.visible, (visible) => {
  if (!visible) messageMenu.close()
})

const composerImages = useComposerImages(() => props.session.limits, showToast)
const imageInput = ref<HTMLInputElement | null>(null)

const quote = ref<MessageQuote | null>(null)
const deleteTarget = ref<GroupMessage | null>(null)
const deleteBusy = ref(false)
const deleteError = ref('')
const controlBusy = ref(false)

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
  items: messages,
  showLatest,
  onScroll,
  loadOlder,
} = useChatThread<GroupMessage>({
  content,
  log,
  visible: () => props.visible,
  currentItems: () => props.conversation?.messages,
  nextBefore: () => props.conversation?.next_before,
  submission: () => props.submission,
  live: () => props.liveChat,
  fetchOlder: async (before) => {
    const page = await getGroupConversation(props.group.id, before)
    return { items: page.messages, nextBefore: page.next_before }
  },
  onAccepted: () => {
    composerImages.clearAll()
    quote.value = null
  },
})

// @ mention autocomplete state
const mentionOpen = ref(false)
const mentionQuery = ref('')
const mentionStart = ref(-1)
const mentionIndex = ref(0)
const mentionListId = useId()
const selectedMentionIDs = new Map<string, string>()
const queueBusyId = ref('')
const replaceDraftMsgId = ref<number | null>(null)
const directPopover = ref<HTMLButtonElement | null>(null)
const sendButton = ref<HTMLButtonElement | null>(null)

const members = computed(() => props.group.members ?? [])
const activeRun = computed(() => props.conversation?.group?.active_run ?? props.group.active_run)
const isDiscussing = computed(() => activeRun.value?.state === 'running')

const queuedMessages = computed(() =>
  messages.value.filter(
    (msg) => msg.sender_type === 'user' && msg.state === 'queued',
  ),
)
const queuedMessageIds = computed(() => new Set(queuedMessages.value.map((msg) => msg.id)))
const visibleMessages = computed(() =>
  messages.value.filter((msg) => !queuedMessageIds.value.has(msg.id)),
)
const queuedBarItems = computed<QueuedMessageEntry[]>(() =>
  queuedMessages.value.map((msg) => ({
    id: String(msg.id),
    text: msg.body,
    imageCount: msg.input_images?.length ?? 0,
    fileCount: msg.input_files?.length ?? 0,
    hasQuote: Boolean(msg.quote),
  })),
)

const text = computed({
  get: () => props.draft,
  set: (value: string) => emit('update:draft', value),
})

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

const canSubmitDraft = computed(() =>
  Boolean(text.value.trim() || uploadedImageIds.value.length || uploadedFileIds.value.length) &&
  !hasUploadingImage.value &&
  !hasFailedImage.value &&
  Boolean(props.session.chat) &&
  Boolean(props.conversation) &&
  !props.submission?.busy &&
  !props.submission?.error,
)

const canDirectDraft = computed(() =>
  Boolean(isDiscussing.value && canSubmitDraft.value),
)

const isStopMode = computed(() =>
  Boolean(
    isDiscussing.value &&
      !isNarrow.value &&
      !hasDraftInput.value &&
      props.session.chat &&
      !props.submission?.busy &&
      !props.submission?.error,
  ),
)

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
  onStop: () => void handleStop(),
  onPopoverAction: () => send({ direct: true }),
})

watch(() => props.group.id, () => {
  selectedMentionIDs.clear()
  messageMenu.close()
  resetDirectPopover()
  queueBusyId.value = ''
  replaceDraftMsgId.value = null
})

const filteredMentionBots = computed(() => {
  const q = mentionQuery.value.trim().toLowerCase()
  return members.value.filter(
    (b) =>
      !q ||
      b.name.toLowerCase().includes(q) ||
      b.role.toLowerCase().includes(q),
  )
})

function findBot(botId?: string): Bot | undefined {
  if (!botId) return undefined
  return props.bots.find((b) => b.id === botId) ?? members.value.find((b) => b.id === botId)
}

function isSameSenderAsPrev(index: number): boolean {
  if (index <= 0) return false
  const prev = visibleMessages.value[index - 1]
  const curr = visibleMessages.value[index]
  if (!prev || !curr) return false
  if (shouldShowMessageTime(prev.created_at, curr.created_at)) return false
  if (prev.sender_type !== curr.sender_type) return false
  if (curr.sender_type === 'user') return true
  return Boolean(curr.sender_bot_id) && prev.sender_bot_id === curr.sender_bot_id
}

function buildActions(msg: GroupMessage): ContextMenuItem[] {
  const hasText = Boolean(msg.body)
  const hasMention = Boolean(msg.sender_type === 'bot' && msg.sender_bot_id)
  return [
    ...(hasText
      ? [
          { id: 'copy', label: t('chat.copyText'), icon: 'copy' as const },
          { id: 'quote', label: t('chat.quoteReply'), icon: 'quote' as const },
        ]
      : []),
    ...(hasMention
      ? [{ id: 'mention', label: `@ ${findBot(msg.sender_bot_id)?.name || t('group.memberFallback')}`, icon: 'at' as const }]
      : []),
    ...(hasText || hasMention ? [{ separator: true as const }] : []),
    {
      id: 'delete',
      label: t('chat.deleteMessage'),
      icon: 'delete',
      danger: true,
      disabled: isDiscussing.value,
      hint: isDiscussing.value ? t('group.discussing') : '',
    },
  ]
}

function messageMenuTitle(msg: GroupMessage): string {
  return msg.sender_type === 'user'
    ? t('chat.yourMessageTitle')
    : t('group.memberReplyTitle', {
        name: findBot(msg.sender_bot_id)?.name || t('group.memberFallback'),
      })
}

function messageAnchorKey(msg: GroupMessage): string {
  return `${msg.sender_type === 'user' ? 'user' : 'bot'}:${msg.id}`
}

function resolveMessageAnchor(target: HTMLElement | null, msg: GroupMessage): HTMLElement | null {
  if (!target) return null
  if (msg.sender_type === 'user') {
    return target.querySelector<HTMLElement>('.chat-bubble.prompt') ?? target
  }
  return target.querySelector<HTMLElement>('.group-actions-toggle') ?? target
}

function openContext(e: MouseEvent, msg: GroupMessage): void {
  messageMenu.openContext(
    e,
    buildActions(msg),
    messageMenuTitle(msg),
    msg,
    messageAnchorKey(msg),
    resolveMessageAnchor(e.currentTarget as HTMLElement | null, msg),
  )
}

function handleMessageKey(e: KeyboardEvent, msg: GroupMessage): void {
  messageMenu.handleKey(
    e,
    buildActions(msg),
    messageMenuTitle(msg),
    msg,
    messageAnchorKey(msg),
    resolveMessageAnchor(e.currentTarget as HTMLElement | null, msg),
  )
}

function onUserMessageTap(e: MouseEvent, msg: GroupMessage): void {
  const stack = e.currentTarget as HTMLElement | null
  messageMenu.onTap(
    e,
    `user:${msg.id}`,
    () => buildActions(msg),
    messageMenuTitle(msg),
    msg,
    () => resolveMessageAnchor(stack, msg),
  )
}

function toggleBotMoreMenu(e: MouseEvent, msg: GroupMessage): void {
  messageMenu.toggleAnchored(
    e,
    `bot:${msg.id}`,
    buildActions(msg),
    messageMenuTitle(msg),
    msg,
    e.currentTarget as HTMLElement | null,
  )
}

async function runMessageAction(id: string, msg: GroupMessage): Promise<void> {
  messageMenu.close()
  if (id === 'delete') {
    deleteTarget.value = msg
    deleteError.value = ''
    return
  }
  if (id === 'quote') {
    const senderName =
      msg.sender_type === 'user'
        ? t('common.you')
        : (findBot(msg.sender_bot_id)?.name || msg.sender_bot_id || t('common.bot'))
    quote.value = {
      text: msg.body,
      role: msg.sender_type === 'user' ? 'user' : 'bot',
      sender_name: senderName,
      message_id: msg.id,
    }
    await nextTick()
    composer.value?.focus()
    return
  }
  if (id === 'mention' && msg.sender_bot_id) {
    const bot = findBot(msg.sender_bot_id)
    if (bot) insertMention(bot.name)
    return
  }
  await copyMessageToClipboard(msg.body || '', showToast)
}

async function handleMenuAction(id: string): Promise<void> {
  const msg = messageMenu.menu.value?.data
  if (!msg) return
  await runMessageAction(id, msg)
}

async function confirmDelete(): Promise<void> {
  if (!deleteTarget.value) return
  deleteBusy.value = true
  try {
    await deleteGroupMessage(props.group.id, deleteTarget.value.id)
    deleteTarget.value = null
    emit('refresh')
  } catch (err) {
    deleteError.value = formatErrorMessage(err)
  } finally {
    deleteBusy.value = false
  }
}

async function handleStop(): Promise<void> {
  if (controlBusy.value) return
  controlBusy.value = true
  try {
    await stopGroupRun(props.group.id)
    emit('refresh')
    showToast(t('group.stoppedDiscussion'))
  } catch (err) {
    showToast(formatErrorMessage(err))
  } finally {
    controlBusy.value = false
  }
}

function handleInputUpdate(): void {
  const el = composer.value
  if (!el) return
  const before = el.value.slice(0, el.selectionStart)
  const atPos = before.lastIndexOf('@')
  if (atPos >= 0 && (atPos === 0 || /\s/.test(before[atPos - 1]))) {
    const query = before.slice(atPos + 1)
    if (!/\s/.test(query)) {
      mentionStart.value = atPos
      mentionQuery.value = query
      mentionOpen.value = true
      mentionIndex.value = 0
      return
    }
  }
  mentionOpen.value = false
}

function selectMention(bot: Bot): void {
  selectedMentionIDs.set(bot.name.toLowerCase(), bot.id)
  const el = composer.value
  const pos = el?.selectionStart ?? text.value.length
  if (mentionStart.value >= 0) {
    const prefix = text.value.slice(0, mentionStart.value)
    const suffix = text.value.slice(pos)
    const inserted = `@${bot.name} `
    text.value = prefix + inserted + suffix
    mentionOpen.value = false
    mentionStart.value = -1
    void nextTick(() => {
      if (el) {
        const nextPos = prefix.length + inserted.length
        el.focus()
        el.setSelectionRange(nextPos, nextPos)
      }
    })
    return
  }
  insertMention(bot.name)
}

function toggleMentionPicker(): void {
  const field = composer.value
  if (!field) return
  if (mentionOpen.value) {
    mentionOpen.value = false
    field.focus()
    return
  }
  const before = text.value.slice(0, field.selectionStart)
  const after = text.value.slice(field.selectionEnd)
  const separator = before && !/\s$/.test(before) ? ' ' : ''
  mentionStart.value = before.length + separator.length
  mentionQuery.value = ''
  mentionIndex.value = 0
  mentionOpen.value = true
  text.value = `${before}${separator}@${after}`
  void nextTick(() => {
    field.focus()
    const position = mentionStart.value + 1
    field.setSelectionRange(position, position)
  })
}

function insertMention(botName: string): void {
  const sep = text.value && !text.value.endsWith(' ') ? ' ' : ''
  text.value = `${text.value}${sep}@${botName} `
  mentionOpen.value = false
  void nextTick(() => composer.value?.focus())
}

function onKeyDown(event: KeyboardEvent): void {
  if (mentionOpen.value && filteredMentionBots.value.length) {
    if (event.key === 'ArrowDown') {
      event.preventDefault()
      mentionIndex.value = (mentionIndex.value + 1) % filteredMentionBots.value.length
      return
    }
    if (event.key === 'ArrowUp') {
      event.preventDefault()
      mentionIndex.value =
        (mentionIndex.value - 1 + filteredMentionBots.value.length) %
        filteredMentionBots.value.length
      return
    }
    if (event.key === 'Enter' || event.key === 'Tab') {
      event.preventDefault()
      selectMention(filteredMentionBots.value[mentionIndex.value])
      return
    }
    if (event.key === 'Escape') {
      event.preventDefault()
      mentionOpen.value = false
      return
    }
  }
  if (
    event.key === 'Enter' &&
    !event.isComposing &&
    event.keyCode !== 229 &&
    !event.shiftKey &&
    !event.altKey
  ) {
    const directRequested = event.ctrlKey || event.metaKey
    if (!directRequested && isCoarsePointer.value) return
    event.preventDefault()
    if (directRequested) {
      send({ direct: true })
    } else {
      send({ newTask: isDiscussing.value })
    }
  }
}

function jumpToQuotedMessage(targetQuote: MessageQuote): boolean {
  if (!targetQuote.message_id) return false
  return jumpToMessageElement(log.value, `group:${targetQuote.message_id}`)
}

function send(mode: { newTask?: boolean; direct?: boolean } = {}): void {
  if (!canSubmitDraft.value) return
  closeDirectPopover()
  const rawText = text.value.trim()
  const imageIds = uploadedImageIds.value
  const fileIds = uploadedFileIds.value
  const mentions = mentionTargets(rawText)
  selectedMentionIDs.clear()
  const direct = Boolean(mode.direct && isDiscussing.value)
  const newTask = !direct && Boolean(mode.newTask ?? isDiscussing.value)
  emit('send', {
    mentions,
    imageIds,
    fileIds,
    ...(quote.value ? { quote: quote.value } : {}),
    ...(newTask ? { newTask: true } : {}),
    ...(direct ? { direct: true } : {}),
  })
}

async function sendQueuedNow(idStr: string): Promise<void> {
  const msgId = Number(idStr)
  if (!msgId || queueBusyId.value || !props.controlsActive) return
  const groupId = props.group.id
  queueBusyId.value = idStr
  try {
    await sendQueuedGroupMessageNow(groupId, msgId)
    emit('refresh')
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('refresh')
    showToast(formatErrorMessage(err))
  } finally {
    if (queueBusyId.value === idStr) queueBusyId.value = ''
  }
}

async function performEditQueued(msgId: number): Promise<void> {
  const idStr = String(msgId)
  if (!msgId || queueBusyId.value || !props.controlsActive) return
  const groupId = props.group.id
  queueBusyId.value = idStr
  try {
    const res = await dequeueGroupMessage(groupId, msgId)
    if (props.group.id !== groupId) return
    selectedMentionIDs.clear()
    for (const botId of res.mentions ?? []) {
      const member = findBot(botId)
      if (member) selectedMentionIDs.set(member.name.toLowerCase(), member.id)
    }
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
    if (queueBusyId.value === idStr) queueBusyId.value = ''
  }
}

function editQueued(idStr: string): void {
  const msgId = Number(idStr)
  if (!msgId || queueBusyId.value || !props.controlsActive) return
  if (hasDraftInput.value || Boolean(quote.value)) {
    replaceDraftMsgId.value = msgId
    return
  }
  void performEditQueued(msgId)
}

function confirmReplaceDraftWithQueued(): void {
  const msgId = replaceDraftMsgId.value
  replaceDraftMsgId.value = null
  if (msgId) void performEditQueued(msgId)
}

async function deleteQueued(idStr: string): Promise<void> {
  const msgId = Number(idStr)
  if (!msgId || queueBusyId.value || !props.controlsActive) return
  const groupId = props.group.id
  queueBusyId.value = idStr
  try {
    await deleteQueuedGroupMessage(groupId, msgId)
    emit('refresh')
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('refresh')
    showToast(formatErrorMessage(err))
  } finally {
    if (queueBusyId.value === idStr) queueBusyId.value = ''
  }
}

function mentionTargets(body: string): string[] {
  const ids = new Map<string, string>()
  for (const bot of members.value) {
    const name = bot.name.toLowerCase()
    if (!ids.has(name) || selectedMentionIDs.get(name) === bot.id) ids.set(name, bot.id)
  }
  const names = [...ids.keys()].sort((a, b) => b.length - a.length)
    .map((name) => name.replace(/[.*+?^\${}()|[\]\\]/g, '\\$&'))
  if (!names.length) return []
  const word = String.raw`[\p{L}\p{Nd}\p{M}_]`
  const pattern = new RegExp(`(?<!${word})@(${names.join('|')})(?!${word})`, 'gu')
  return [...new Set(Array.from(body.toLowerCase().matchAll(pattern), (match) => ids.get(match[1]!)!))]
}

function suggest(prompt: string): void {
  text.value = prompt
  void nextTick(() => composer.value?.focus())
}

watch(
  () => props.forwardedImages,
  (list) => {
    if (!list?.length) return
    for (const img of list) {
      void composerImages.addExistingImage(img)
    }
    emit('consume-forwarded-images')
    void nextTick(() => composer.value?.focus())
  },
  { immediate: true },
)
</script>

<template>
  <section
    class="chat group-chat"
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
      :aria-label="t('group.messagesAria')"
      tabindex="0"
      @scroll.passive="onScroll"
    >
      <div
        ref="content"
        class="thread-flow"
        :class="{ 'thread-empty': conversation && !visibleMessages.length && !queuedBarItems.length }"
      >
        <p v-if="!conversation" class="muted">{{ t('group.syncing') }}</p>
        <div v-else-if="!visibleMessages.length && !queuedBarItems.length" class="chat-empty">
          <GroupAvatar
            v-if="group.avatar_image_id"
            :avatar-image-id="group.avatar_image_id"
            class="group-empty-custom-avatar"
          />
          <div v-else class="group-empty-avatars">
            <BotAvatar
              v-for="m in members"
              :key="m.id"
              :id="m.id"
              :appearance="m.appearance"
              :state="m.task?.state"
            />
          </div>
          <h2>{{ group.name }}</h2>
          <p v-if="group.topic" class="muted preserve empty-role">{{ group.topic }}</p>
          <div v-if="session.chat" class="suggestions">
            <button type="button" @click="suggest(t('group.suggestDiscussPrompt'))">
              {{ t('group.suggestDiscussBtn') }}
            </button>
            <button
              v-for="m in members.slice(0, 3)"
              :key="m.id"
              type="button"
              @click="insertMention(m.name)"
            >
              @{{ m.name }}
            </button>
          </div>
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

        <article
          v-for="(msg, idx) in visibleMessages"
          :key="msg.id"
          class="chat-turn"
          :class="{ 'same-sender': isSameSenderAsPrev(idx) }"
        >
          <time
            v-if="shouldShowMessageTime(visibleMessages[idx - 1]?.created_at, msg.created_at)"
            class="message-time"
            :datetime="msg.created_at"
          >
            {{ formatMessageDividerTime(msg.created_at) }}
          </time>

          <div
            v-if="msg.sender_type === 'user'"
            class="message-hover-wrap user"
          >
            <div class="message-hover-actions" :aria-label="t('chat.quickUserActions')">
              <button
                v-if="msg.body"
                type="button"
                :title="t('common.copy')"
                @click.stop="runMessageAction('copy', msg)"
              >
                <Icon name="copy" :size="13" />
              </button>
              <button
                v-if="msg.body"
                type="button"
                :title="t('chat.quote')"
                @click.stop="runMessageAction('quote', msg)"
              >
                <Icon name="quote" :size="13" />
              </button>
              <button
                type="button"
                :title="t('common.delete')"
                :disabled="isDiscussing"
                @click.stop="runMessageAction('delete', msg)"
              >
                <Icon name="delete" :size="13" />
              </button>
            </div>
            <div
              class="user-message-stack"
              :class="{ 'menu-active': messageMenu.isOpenFor(`user:${msg.id}`) }"
              :data-message-key="`group:${msg.id}`"
              role="group"
              tabindex="0"
              :title="formatMessageDividerTime(msg.created_at)"
              aria-haspopup="menu"
              @contextmenu="openContext($event, msg)"
              @keydown="handleMessageKey($event, msg)"
              @pointerdown="messageMenu.onTapPointerDown($event, `user:${msg.id}`)"
              @pointercancel="messageMenu.onTapPointerCancel"
              @click="onUserMessageTap($event, msg)"
            >
              <div
                v-if="msg.input_images?.length"
                class="user-image-grid"
                :class="{ single: msg.input_images.length === 1 }"
              >
                <button
                  v-for="(img, imgIdx) in msg.input_images"
                  :key="img.id"
                  type="button"
                  class="user-image-tile"
                  @click.stop="openImageLightbox(msg.input_images!, imgIdx)"
                >
                  <img :src="`/api/chat-images/${img.id}`" :alt="img.name" loading="lazy">
                </button>
              </div>
              <UserAttachmentList :files="msg.input_files" />
              <div v-if="msg.body" class="chat-bubble prompt">
                <p>{{ msg.body }}</p>
              </div>
              <MessageQuoteCard
                v-if="msg.quote"
                :quote="msg.quote"
                :on-jump="jumpToQuotedMessage"
              />
            </div>
          </div>

          <template v-else>
            <div
              class="assistant-message message-hover-wrap assistant"
              :data-message-key="`group:${msg.id}`"
              role="group"
              tabindex="0"
              aria-haspopup="menu"
              @contextmenu="openContext($event, msg)"
              @keydown="handleMessageKey($event, msg)"
            >
              <header :title="formatMessageDividerTime(msg.created_at)">
                <BotAvatar
                  v-if="findBot(msg.sender_bot_id)"
                  :id="msg.sender_bot_id!"
                  :appearance="findBot(msg.sender_bot_id)!.appearance"
                  :state="msg.state"
                  static
                />
                <strong>{{ findBot(msg.sender_bot_id)?.name || msg.sender_bot_id || 'Bot' }}</strong>
                <time class="group-message-clock" :datetime="msg.created_at">{{ formatMessageClock(msg.created_at) }}</time>
                <button
                  v-if="msg.body"
                  type="button"
                  class="group-actions-toggle"
                  :data-message-menu-toggle="`bot:${msg.id}`"
                  :aria-expanded="messageMenu.isOpenFor(`bot:${msg.id}`)"
                  :aria-label="t('common.messageActions')"
                  @click.stop="toggleBotMoreMenu($event, msg)"
                >
                  <Icon name="more" :size="14" />
                </button>
                <div v-if="msg.body" class="message-hover-actions inline">
                  <button type="button" :title="t('common.copy')" @click.stop="runMessageAction('copy', msg)">
                    <Icon name="copy" :size="13" />
                  </button>
                  <button type="button" :title="t('chat.quote')" @click.stop="runMessageAction('quote', msg)">
                    <Icon name="quote" :size="13" />
                  </button>
                  <button
                    v-if="msg.sender_bot_id"
                    type="button"
                    :title="t('group.mentionAsk')"
                    @click.stop="runMessageAction('mention', msg)"
                  >
                    <Icon name="at" :size="13" />
                  </button>
                  <button
                    type="button"
                    :title="t('common.delete')"
                    :disabled="isDiscussing"
                    @click.stop="runMessageAction('delete', msg)"
                  >
                    <Icon name="delete" :size="13" />
                  </button>
                </div>
              </header>
              <BotTurnBody
                :state="msg.state"
                :message="msg.status_text"
                :progress="msg.progress"
                :notices="msg.notices"
                :fallback-notice="msg.notice"
                :reply="msg.body"
                :live="msg.task_id ? liveChat?.[msg.task_id] : undefined"
                :pending-input-title="msg.pending_input?.title"
                :input-receipt-title="msg.input_receipt?.title"
                :exchanges="msg.exchanges"
                :bots="bots"
                :can-takeover="Boolean(msg.sender_bot_id && ['waiting_user', 'manual'].includes(msg.state) && !msg.pending_input)"
                :controls-active="controlsActive"
                :bot-id="msg.sender_bot_id"
                :task-id="msg.task_id"
                :attachments="msg.attachments ?? (msg.attachment ? [msg.attachment] : [])"
                @task="emit('task', $event)"
                @takeover="msg.sender_bot_id && msg.task_id && emit('takeover-bot', msg.sender_bot_id, msg.task_id)"
              />
            </div>

            <UserInputCard
              v-if="msg.task_id && ((msg.pending_input && msg.state === 'waiting_user') || msg.input_receipt)"
              :key="`${msg.task_id}:${msg.pending_input?.prompt_id || msg.input_receipt?.prompt_id || ''}`"
              :task-id="msg.task_id"
              :prompt="msg.state === 'waiting_user' ? msg.pending_input : null"
              :receipt="msg.input_receipt"
              :disabled="!controlsActive"
              @submitted="emit('refresh')"
            />

            <div v-if="isHttpsUrl(msg.browse_artifact_url)" class="chat-artifact">
              <a :href="msg.browse_artifact_url" target="_blank" rel="noreferrer">
                {{ msg.browse_evidence ? t('chat.openExcerptSource') : t('chat.openVisitedWebpage') }}
              </a>
              <p v-if="msg.browse_evidence" class="muted small browse-evidence">
                {{ t('chat.verifiedExcerpt', { excerpt: msg.browse_evidence }) }}
              </p>
            </div>

            <ScreenshotAttachment
              v-if="msg.screenshot && msg.sender_bot_id && msg.task_id"
              :screenshot="msg.screenshot"
              :bot-id="msg.sender_bot_id"
              :task-id="msg.task_id"
            />

            <ChatArtifactList
              v-if="msg.sender_bot_id && msg.task_id"
              :attachments="msg.attachments ?? (msg.attachment ? [msg.attachment] : [])"
              :bot-id="msg.sender_bot_id"
              :task-id="msg.task_id"
            />
          </template>
        </article>
      </div>
    </div>

    <div class="composer-wrap">
      <div class="composer-inner">
        <button
          v-if="!following && visibleMessages.length && !(directPopoverOpen && canDirectDraft)"
          class="jump-latest"
          type="button"
          @click="showLatest"
        >
          <Icon name="down" :size="16" /> {{ t('chat.jumpLatest') }}
        </button>

        <div v-if="!session.chat" class="model-offline">
          <span>{{ t('group.modelRequiredHint') }}</span>
          <button
            v-if="session.settings"
            type="button"
            class="text-button"
            :disabled="!controlsActive"
            @click="emit('settings')"
          >
            {{ t('chat.configureModelBtn') }} <Icon name="arrowRight" :size="12" />
          </button>
        </div>

        <SubmissionWarning
          v-if="submission?.error"
          :submission="submission"
          :draft="draft"
          :can-send="session.chat"
          @retry="emit('retry-send')"
          @abandon="emit('abandon-send')"
        />

        <div v-if="mentionOpen && filteredMentionBots.length" class="mention-popover">
          <p :id="`${mentionListId}-title`">{{ isNarrow ? t('group.selectMembersNarrow') : t('group.mentionMembers') }}</p>
          <div :id="mentionListId" role="listbox" :aria-labelledby="`${mentionListId}-title`">
            <button
              v-for="(m, idx) in filteredMentionBots"
              :key="m.id"
              type="button"
              role="option"
              :aria-selected="idx === mentionIndex"
              :class="{ active: idx === mentionIndex }"
              @mousedown.prevent
              @click="selectMention(m)"
            >
              <BotAvatar :id="m.id" :appearance="m.appearance" state="idle" static />
              <span class="mention-person">
                <strong>{{ m.name }}</strong>
                <small v-if="m.role">{{ m.role }}</small>
              </span>
              <Icon v-if="idx === mentionIndex" :name="isNarrow ? 'check' : 'at'" :size="16" />
            </button>
          </div>
        </div>

        <div v-if="isDiscussing && isNarrow" class="mobile-group-run">
          <span class="badge" data-state="running">{{ t('group.discussing') }}</span>
          <button type="button" :disabled="controlBusy || !controlsActive" @click="handleStop">
            <Icon name="stop" :size="14" />{{ controlBusy ? t('group.stopping') : t('group.stopDiscussion') }}
          </button>
        </div>

        <QueuedMessagesBar
          :items="queuedBarItems"
          :subtitle="isDiscussing ? t('queued.afterDiscussion') : t('queued.stoppedHint')"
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
          <QuoteComposerStrip :quote="quote" @clear="quote = null" />

          <ComposerAttachmentBar
            :items="composerImages.items.value"
            @remove="composerImages.removeAt($event)"
          />

          <div class="composer-bar">
            <label class="sr-only" for="group-chat-message">{{ t('group.composerLabel', { name: group.name }) }}</label>
            <textarea
              id="group-chat-message"
              ref="composer"
              v-model="text"
              rows="1"
              :disabled="!session.chat"
              :placeholder="
                isDiscussing
                  ? isTouchActions
                    ? t('group.composerPlaceholderBusyTouch')
                    : t('group.composerPlaceholderBusy')
                  : isNarrow
                    ? t('chat.placeholderMessage')
                    : t('group.composerPlaceholderWide')
              "
              @input="handleInputUpdate"
              @keydown="onKeyDown"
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
              type="button"
              class="composer-tool-btn"
              :title="t('chat.uploadAttachmentTitle')"
              :aria-label="t('chat.uploadAttachment')"
              :disabled="!session.chat || composerImages.items.value.length >= composerImages.maxTotalItems.value"
              @click="imageInput?.click()"
            >
              <Icon name="attachment" :size="15" />
            </button>
            <button
              type="button"
              class="composer-tool-btn mobile-mention-trigger"
              :aria-label="t('group.selectMembersNarrow')"
              :aria-controls="mentionOpen && filteredMentionBots.length ? mentionListId : undefined"
              :aria-expanded="Boolean(mentionOpen && filteredMentionBots.length)"
              :disabled="!session.chat || !members.length"
              @mousedown.prevent
              @click="toggleMentionPicker"
            >
              <Icon name="at" :size="17" />
            </button>
            <button
              ref="sendButton"
              :type="isStopMode ? 'button' : 'submit'"
              class="send-button"
              :class="{ 'is-stop': isStopMode }"
              :title="
                isStopMode
                  ? t('group.stopDiscussionTitle')
                  : isDiscussing
                    ? isTouchActions
                      ? t('group.sendQueueLongPress')
                      : t('group.sendQueueCtrlEnter')
                    : t('group.sendMessage')
              "
              :aria-label="
                isStopMode
                  ? controlBusy
                    ? t('chat.stopping')
                    : t('group.stopDiscussion')
                  : isDiscussing
                    ? t('chat.queueSend')
                    : t('group.sendMessage')
              "
              :disabled="
                isStopMode
                  ? Boolean(controlBusy || !controlsActive)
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
    :wide="messageMenu.menu.value.data.sender_type === 'user'"
    @close="messageMenu.close()"
    @action="handleMenuAction"
  />
  <ConfirmDialog
    v-if="deleteTarget"
    :title="t('group.deleteMessageTitle')"
    :text="t('group.deleteMessageConfirm')"
    :busy="deleteBusy"
    :error="deleteError"
    @close="deleteTarget = null"
    @confirm="confirmDelete"
  />
  <ConfirmDialog
    v-if="replaceDraftMsgId !== null"
    :title="t('queued.editReplaceTitle')"
    :text="t('queued.editReplaceText')"
    :confirm="t('queued.editReplaceConfirm')"
    @close="replaceDraftMsgId = null"
    @confirm="confirmReplaceDraftWithQueued"
  />
  <ImageLightbox
    v-if="lightbox"
    :images="lightbox.images"
    :start-index="lightbox.index"
    :can-reuse="Boolean(session.chat)"
    :groups="(groups ?? []).filter((g) => g.id !== group.id)"
    @close="lightbox = null"
    @reuse="composerImages.addExistingImage($event)"
    @forward-group="(img, gid) => emit('forward-image-group', img, gid)"
  />
  <ToastNotification :message="notice" />
</template>
