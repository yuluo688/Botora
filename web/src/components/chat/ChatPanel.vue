<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { cancelTask, deleteChatMessage, getConversation } from '@/api'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import ContextMenu from '@/components/common/ContextMenu.vue'
import Icon from '@/components/common/Icon.vue'
import ImageLightbox, { type LightboxImageItem } from '@/components/common/ImageLightbox.vue'
import ToastNotification from '@/components/common/ToastNotification.vue'
import { useComposerImages } from '@/composables/useComposerImages'
import { useContextMenu } from '@/composables/useContextMenu'
import { useMediaQuery } from '@/composables/useMediaQuery'
import { useToast } from '@/composables/useToast'
import { BUSY_BOT_STATES } from '@/constants/taskStates'
import {
  formatErrorMessage,
  formatMessageDividerTime,
  normalizeAttachments,
  shouldShowMessageTime,
} from '@/utils/format'
import { isHttpsUrl } from '@/utils/url'
import {
  buildDisplayNotices,
  isActiveTaskState,
  isTerminalErrorState,
  syncChatLogScrollbarVar,
} from '@/utils/chatTurn'
import BotTurnBody from './BotTurnBody.vue'
import ComposerAttachmentBar from './ComposerAttachmentBar.vue'
import ScreenshotAttachment from './ScreenshotAttachment.vue'
import UserAttachmentList from './UserAttachmentList.vue'
import UserInputCard from './UserInputCard.vue'
import type {
  Bot,
  ChatGroup,
  ChatImageInfo,
  ChatTurn,
  ContextMenuItem,
  Conversation,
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
  send: [payload: { imageIds: string[]; fileIds: string[] }]
  'retry-send': []
  'abandon-send': []
  settings: []
  takeover: [task: Task]
  'open-screen': []
  'forward-image-group': [image: ChatImageInfo, groupId: string]
  'update:draft': [value: string]
  refresh: []
  resend: [value: string]
}>()

const messageMenu = useContextMenu<MessageContextData>()
const isCoarsePointer = useMediaQuery('(pointer: coarse)')
const { toast: menuNotice, showToast } = useToast(2000)

const composerImages = useComposerImages(4, showToast)
const imageInput = ref<HTMLInputElement | null>(null)
const lightbox = ref<{ images: LightboxImageItem[]; index: number } | null>(null)

const quote = ref<{ text: string; role: MessageRole } | null>(null)
const deleted = ref<Set<string>>(new Set())
const deleteTarget = ref<MessageContextData | null>(null)
const deleteBusy = ref(false)
const deleteError = ref('')
const stoppingTask = ref(false)
const bannerCollapsed = ref(false)

const composer = ref<HTMLTextAreaElement | null>(null)
const content = ref<HTMLDivElement | null>(null)
const log = ref<HTMLDivElement | null>(null)
const older = ref<ChatTurn[]>([])
const cursor = ref<number | null>(null)
const loadingOlder = ref(false)
const historyError = ref('')
const following = ref(true)

let scrollObserver: ResizeObserver | undefined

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
const urlOnly = computed(() => !props.session.chat && Boolean(props.session.chat_open))

const hasUploadingImage = computed(() =>
  composerImages.items.value.some((i) => i.uploading),
)
const hasFailedImage = computed(() =>
  composerImages.items.value.some((i) => Boolean(i.error)),
)
const uploadedImageIds = computed(() =>
  composerImages.items.value
    .filter((i) => i.kind === 'image')
    .map((i) => i.uploaded?.id)
    .filter((id): id is string => Boolean(id)),
)
const uploadedFileIds = computed(() =>
  composerImages.items.value
    .filter((i) => i.kind === 'file')
    .map((i) => i.uploadedFile?.id)
    .filter((id): id is string => Boolean(id)),
)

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

const isStopMode = computed(() =>
  Boolean(
    !hasDraftInput.value &&
      activeTaskForStop.value &&
      canSend.value &&
      !props.submission?.busy &&
      !props.submission?.error,
  ),
)

const canLogin = (turn: ChatTurn): boolean =>
  Boolean(
    props.workspace?.task?.id === turn.task_id &&
      props.workspace?.login_read_url &&
      props.workspace?.can_takeover,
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

const turns = computed<ChatTurn[]>(() => {
  const merged = new Map<number, ChatTurn>(older.value.map((turn) => [turn.id, turn]))
  for (const turn of props.conversation?.turns ?? []) merged.set(turn.id, turn)
  return Array.from(merged.values()).sort((a, b) => a.id - b.id)
})

function buildActions(turn: ChatTurn, role: MessageRole): ContextMenuItem[] {
  return [
    { id: 'copy', label: '复制文本', icon: 'copy' },
    { id: 'quote', label: '引用回复', icon: 'quote' },
    ...(role === 'user'
      ? [{ id: 'edit', label: '编辑并重发', icon: 'rename' as const }]
      : [
          { id: 'markdown', label: '复制 Markdown', icon: 'markdown' as const },
          {
            id: 'retry',
            label: '重新生成',
            icon: 'retry' as const,
            disabled: botBusy.value || !turn.prompt,
            hint: botBusy.value ? '工作中' : '',
          },
        ]),
    { separator: true },
    {
      id: 'delete',
      label: '删除消息',
      icon: 'delete',
      danger: true,
      disabled: botBusy.value,
      hint: botBusy.value ? '工作中' : '',
    },
  ]
}

function openContext(e: MouseEvent, turn: ChatTurn, role: MessageRole): void {
  messageMenu.open(e, buildActions(turn, role), '消息操作', { turn, role })
}

function handleMessageKey(e: KeyboardEvent, turn: ChatTurn, role: MessageRole): void {
  messageMenu.keyboard(e, buildActions(turn, role), '消息操作', { turn, role })
}

function handleMessagePress(e: PointerEvent, turn: ChatTurn, role: MessageRole): void {
  messageMenu.start(e, buildActions(turn, role), '消息操作', { turn, role })
}

async function runMessageAction(id: string, data: MessageContextData): Promise<void> {
  const { turn, role } = data
  const value = (role === 'user' ? turn.prompt : turn.reply) ?? ''

  if (id === 'delete') {
    deleteTarget.value = data
    deleteError.value = ''
    return
  }
  if (id === 'quote') {
    quote.value = { text: value, role }
    await nextTick()
    composer.value?.focus()
    return
  }
  if (id === 'edit') {
    text.value = value
    quote.value = null
    await nextTick()
    composer.value?.focus()
    return
  }
  if (id === 'retry') {
    if (turn.prompt) emit('resend', turn.prompt)
    return
  }
  try {
    await navigator.clipboard.writeText(value)
    showToast('已复制')
  } catch {
    showToast('无法访问剪贴板，请选择消息文本复制。')
  }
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
    showToast('已发送停止指令')
  } catch (err) {
    showToast(formatErrorMessage(err))
  } finally {
    stoppingTask.value = false
  }
}

function openImageLightbox(images: ChatImageInfo[], index: number): void {
  lightbox.value = {
    index,
    images: images.map((img) => ({
      src: `/api/chat-images/${img.id}`,
      name: img.name,
      caption: `${img.width} × ${img.height} · ${Math.max(1, Math.ceil(img.size / 1024))} KB`,
      downloadUrl: `/api/chat-images/${img.id}?download=1`,
      chatImage: img,
    })),
  }
}

function isDeleted(turn: ChatTurn, role: MessageRole): boolean {
  return deleted.value.has(`${turn.task_id}/${role}`)
}

function pinToLatest(): void {
  if (props.visible && following.value && log.value) {
    log.value.scrollTop = log.value.scrollHeight
  }
}

function syncLogLayout(): void {
  if (!props.visible) return
  syncChatLogScrollbarVar(log.value)
  pinToLatest()
}

function showLatest(): void {
  following.value = true
  void nextTick(pinToLatest)
}

function onScroll(): void {
  if (!props.visible || !log.value) return
  const { scrollHeight, scrollTop, clientHeight } = log.value
  following.value = scrollHeight - scrollTop - clientHeight < 72
}

onMounted(() => {
  if (typeof ResizeObserver === 'function' && content.value && log.value) {
    scrollObserver = new ResizeObserver(syncLogLayout)
    scrollObserver.observe(content.value)
    scrollObserver.observe(log.value)
  }
  syncLogLayout()
})

onBeforeUnmount(() => {
  scrollObserver?.disconnect()
})

watch(() => props.visible, syncLogLayout, { flush: 'post' })

watch(
  () => props.submission?.accepted,
  (id) => {
    if (id) {
      composerImages.clearAll()
      showLatest()
    }
  },
)

// Retain turns pushed out of the latest page by new messages while this chat is open.
watch(
  () => props.conversation?.turns,
  (current, previous) => {
    if (!current?.length || !previous?.length) return
    const firstId = current[0].id
    const evicted = previous.filter((turn) => turn.id < firstId)
    if (evicted.length) older.value = [...older.value, ...evicted]
  },
)

function send(): void {
  const hasText = Boolean(text.value.trim())
  const imageIds = uploadedImageIds.value
  const fileIds = uploadedFileIds.value
  if (
    (!hasText && imageIds.length === 0 && fileIds.length === 0) ||
    hasUploadingImage.value ||
    hasFailedImage.value ||
    !canSend.value ||
    !props.conversation ||
    props.submission?.busy ||
    props.submission?.error
  ) {
    return
  }
  if (quote.value) {
    const body = `「${quote.value.text}」\n${text.value.trim()}`
    text.value = body
    quote.value = null
  }
  emit('send', { imageIds, fileIds })
}

function handleFileSelect(event: Event): void {
  const input = event.target as HTMLInputElement | null
  if (input?.files?.length) {
    void composerImages.addFiles(input.files)
    input.value = ''
  }
}

function onEnter(event: KeyboardEvent): void {
  if (event.isComposing || event.keyCode === 229 || event.shiftKey || event.altKey) {
    return
  }
  if (!event.ctrlKey && !event.metaKey && isCoarsePointer.value) return
  event.preventDefault()
  send()
}

function suggest(prompt: string): void {
  if (!text.value.trim()) text.value = prompt
  void nextTick(() => composer.value?.focus())
}

async function loadOlder(): Promise<void> {
  const before = cursor.value ?? props.conversation?.next_before
  if (!before || loadingOlder.value) return
  loadingOlder.value = true
  historyError.value = ''
  try {
    const page = await getConversation(props.bot.id, before)
    const oldHeight = log.value?.scrollHeight ?? 0
    const oldTop = log.value?.scrollTop ?? 0
    following.value = false
    older.value = [...page.turns, ...older.value]
    cursor.value = page.next_before ?? 0
    await nextTick()
    if (props.visible && log.value) {
      log.value.scrollTop = oldTop + log.value.scrollHeight - oldHeight
      onScroll()
    }
  } catch (err) {
    historyError.value = formatErrorMessage(err, '加载失败，请重试。')
  } finally {
    loadingOlder.value = false
  }
}
</script>

<template>
  <section
    class="chat"
    aria-labelledby="chat-title"
    @dragenter="composerImages.onDragEnter"
    @dragover.prevent
    @dragleave="composerImages.onDragLeave"
    @drop="composerImages.onDrop"
  >
    <div v-if="composerImages.dragging.value && session.chat" class="drop-overlay">
      <Icon name="attachment" :size="28" />
      <strong>松开即可上传附件（图片最多 4 张，文件最多 8 个）</strong>
    </div>

    <div
      ref="log"
      class="chat-log"
      role="log"
      aria-label="对话历史"
      tabindex="0"
      @scroll.passive="onScroll"
    >
      <div
        ref="content"
        class="thread-flow single-chat"
        :class="{ 'thread-empty': conversation && !turns.length }"
      >
        <p v-if="!conversation" class="muted">正在同步对话…</p>
        <div v-else-if="!turns.length" class="chat-empty">
          <BotAvatar :id="bot.id" :appearance="bot.appearance" :state="bot.task?.state" />
          <h2>{{ session.chat ? '新对话' : urlOnly ? '打开公开网页' : '配置对话模型' }}</h2>
          <p v-if="bot.role" class="muted preserve empty-role">{{ bot.role }}</p>
          <p v-else-if="urlOnly" class="muted">
            在下方粘贴一个公开 HTTPS 网址。配置模型后，就能用自然语言交办任务。
          </p>
          <p v-else class="muted">启用模型后即可发送消息。</p>
          <div v-if="session.chat" class="suggestions">
            <button type="button" @click="suggest('帮我起草一份简短的中文说明。')">
              起草一份说明
            </button>
            <button
              v-if="session.desktop_editor"
              type="button"
              @click="suggest('在隔离编辑器写一份说明：')"
            >
              在隔离编辑器写作
            </button>
            <button
              v-else
              type="button"
              @click="suggest('帮我把以下内容整理为行动清单：\n')"
            >
              整理行动清单
            </button>
            <button
              v-if="bots.length > 1"
              type="button"
              @click="suggest('先问问其他协作成员的意见，再给我汇总结论：')"
            >
              跨 Bot 协作商讨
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
          {{ loadingOlder ? '正在加载…' : '加载更早消息' }}
        </button>
        <p v-if="historyError" role="alert" class="error history-error">{{ historyError }}</p>

        <article v-for="(turn, idx) in turns" :key="turn.id" class="chat-turn">
          <time
            v-if="shouldShowMessageTime(turns[idx - 1]?.created_at, turn.created_at)"
            class="message-time"
            :datetime="turn.created_at"
          >
            {{ formatMessageDividerTime(turn.created_at) }}
          </time>

          <div
            v-if="(turn.prompt || turn.input_images?.length || turn.input_files?.length) && !isDeleted(turn, 'user')"
            class="message-hover-wrap user"
          >
            <div class="message-hover-actions" aria-label="快捷消息操作">
              <button
                v-if="turn.prompt"
                type="button"
                title="复制"
                aria-label="复制"
                @click="runMessageAction('copy', { turn, role: 'user' })"
              >
                <Icon name="copy" :size="13" />
              </button>
              <button
                v-if="turn.prompt"
                type="button"
                title="引用"
                aria-label="引用"
                @click="runMessageAction('quote', { turn, role: 'user' })"
              >
                <Icon name="quote" :size="13" />
              </button>
              <button
                v-if="turn.prompt"
                type="button"
                title="编辑并重发"
                aria-label="编辑并重发"
                @click="runMessageAction('edit', { turn, role: 'user' })"
              >
                <Icon name="rename" :size="13" />
              </button>
              <button
                type="button"
                title="删除"
                aria-label="删除"
                :disabled="botBusy"
                @click="runMessageAction('delete', { turn, role: 'user' })"
              >
                <Icon name="delete" :size="13" />
              </button>
            </div>
            <div
              class="user-message-stack"
              role="group"
              tabindex="0"
              aria-label="你的消息，更多操作"
              aria-haspopup="menu"
              @contextmenu="openContext($event, turn, 'user')"
              @keydown="handleMessageKey($event, turn, 'user')"
              @pointerdown="handleMessagePress($event, turn, 'user')"
              @pointermove="messageMenu.move"
              @pointerup="messageMenu.cancel"
              @pointercancel="messageMenu.cancel"
            >
              <span class="sr-only">你</span>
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
                  :aria-label="`放大查看 ${img.name}`"
                  @click.stop="openImageLightbox(turn.input_images!, idx)"
                >
                  <img :src="`/api/chat-images/${img.id}`" :alt="img.name" loading="lazy">
                </button>
              </div>
              <UserAttachmentList :files="turn.input_files" />
              <div v-if="turn.prompt" class="chat-bubble prompt">
                <p>{{ turn.prompt }}</p>
              </div>
            </div>
          </div>

          <div
            v-if="showAssistantMessage(turn)"
            class="assistant-message"
            :class="{ 'message-hover-wrap assistant': Boolean(turn.reply) && !turn.reply_deleted }"
            :title="formatMessageDividerTime(turn.created_at)"
            :role="turn.reply && !turn.reply_deleted ? 'group' : undefined"
            :tabindex="turn.reply && !turn.reply_deleted ? 0 : undefined"
            :aria-label="turn.reply && !turn.reply_deleted ? 'Bot 回复，更多操作' : undefined"
            :aria-haspopup="turn.reply && !turn.reply_deleted ? 'menu' : undefined"
            @contextmenu="turn.reply && !turn.reply_deleted && openContext($event, turn, 'assistant')"
            @keydown="turn.reply && !turn.reply_deleted && handleMessageKey($event, turn, 'assistant')"
            @pointerdown="turn.reply && !turn.reply_deleted && handleMessagePress($event, turn, 'assistant')"
            @pointermove="messageMenu.move"
            @pointerup="messageMenu.cancel"
            @pointercancel="messageMenu.cancel"
          >
            <BotTurnBody
              :state="turn.state"
              :message="turn.message"
              :progress="turn.progress"
              :notices="turn.notices"
              :fallback-notice="turn.notice"
              :reply="turn.reply"
              :reply-deleted="turn.reply_deleted"
              :pending-input-title="turn.pending_input?.title"
              :input-receipt-title="turn.input_receipt?.title"
              :exchanges="turn.exchanges"
              :bots="bots"
              :can-takeover="canTurnTakeover(turn) && !turn.pending_input"
              :login-mode="canLogin(turn)"
              :controls-active="controlsActive"
              @takeover="workspace?.task && emit('takeover', workspace.task)"
            />
            <div
              v-if="turn.reply && !turn.reply_deleted"
              class="message-hover-actions assistant-actions"
              aria-label="快捷回复操作"
            >
              <button
                type="button"
                title="复制"
                aria-label="复制"
                @click.stop="runMessageAction('copy', { turn, role: 'assistant' })"
              >
                <Icon name="copy" :size="13" />
              </button>
              <button
                type="button"
                title="引用"
                aria-label="引用"
                @click.stop="runMessageAction('quote', { turn, role: 'assistant' })"
              >
                <Icon name="quote" :size="13" />
              </button>
              <button
                type="button"
                title="重新生成"
                aria-label="重新生成"
                :disabled="botBusy || !turn.prompt"
                @click.stop="runMessageAction('retry', { turn, role: 'assistant' })"
              >
                <Icon name="retry" :size="13" />
              </button>
              <button
                type="button"
                title="删除"
                aria-label="删除"
                :disabled="botBusy"
                @click.stop="runMessageAction('delete', { turn, role: 'assistant' })"
              >
                <Icon name="delete" :size="13" />
              </button>
            </div>
          </div>

          <UserInputCard
            v-if="
              !turn.reply_deleted &&
              !isDeleted(turn, 'assistant') &&
              ((turn.pending_input && turn.state === 'waiting_user') || turn.input_receipt)
            "
            :task-id="turn.task_id"
            :task-version="bot.task?.id === turn.task_id ? bot.task.version : 0"
            :prompt="turn.state === 'waiting_user' ? turn.pending_input : null"
            :receipt="turn.input_receipt"
            :disabled="!controlsActive"
            @submitted="emit('refresh')"
          />

          <div v-if="isHttpsUrl(turn.authorized_source_url)" class="chat-artifact">
            <a :href="turn.authorized_source_url" target="_blank" rel="noreferrer">
              打开授权核对的原网页 ↗
            </a>
          </div>

          <div
            v-if="
              isHttpsUrl(turn.browse_artifact_url) ||
              (turn.kind === 'patch' && turn.state === 'succeeded') ||
              turn.kind === 'desktop'
            "
            class="chat-artifact"
          >
            <a
              v-if="isHttpsUrl(turn.browse_artifact_url)"
              :href="turn.browse_artifact_url"
              target="_blank"
              rel="noreferrer"
            >
              {{ turn.browse_evidence ? '打开摘录来源 ↗' : '打开已访问的网页 ↗' }}
            </a>
            <p
              v-if="turn.browse_artifact_url && !turn.browse_evidence"
              class="muted small browse-evidence"
            >
              仅记录页面打开，未核对正文。
            </p>
            <p v-if="turn.browse_evidence" class="muted small browse-evidence">
              核对摘录：{{ turn.browse_evidence }}
            </p>
            <a
              v-if="turn.kind === 'patch' && turn.state === 'succeeded'"
              :href="`/api/tasks/${turn.task_id}/patch`"
              download
            >
              下载补丁 ↓
            </a>
            <a
              v-if="turn.kind === 'desktop'"
              :href="`/api/tasks/${turn.task_id}/note`"
              download
            >
              下载编辑结果 ↓
            </a>
          </div>

          <ScreenshotAttachment
            v-if="turn.screenshot && !turn.reply_deleted && !isDeleted(turn, 'assistant')"
            :screenshot="turn.screenshot"
            :bot-id="bot.id"
            :task-id="turn.task_id"
          />

          <template v-if="!turn.reply_deleted && !isDeleted(turn, 'assistant')">
            <div
              v-for="(file, index) in normalizeAttachments(turn)"
              :key="index"
              class="chat-artifact"
            >
              <a
                :href="
                  index === 0
                    ? `/api/bots/${bot.id}/tasks/${turn.task_id}/attachment`
                    : `/api/bots/${bot.id}/tasks/${turn.task_id}/attachments/${index}`
                "
                download
              >
                <span class="file-chip-badge">
                  <Icon name="file" :size="14" />
                </span>
                <span>
                  <strong>{{ file.name }}</strong>
                  <small>对话附件 · {{ Math.ceil(file.size / 1024) }} KB</small>
                </span>
                <Icon name="download" :size="16" />
              </a>
            </div>
          </template>
        </article>
      </div>
    </div>

    <div class="composer-wrap">
      <div class="composer-inner">
        <button
          v-if="!following && turns.length"
          class="jump-latest"
          type="button"
          @click="showLatest"
        >
          <Icon name="down" :size="16" /> 回到最新
        </button>

        <div v-if="botBusy && session.chat" class="working-banner">
          <button
            type="button"
            class="working-banner-main"
            @click="bannerCollapsed = !bannerCollapsed"
          >
            <span class="step-pulse" />
            <span>
              <strong>{{ bot.name }}</strong> 正在工作，输入可插话，清空可点击停止
            </span>
          </button>
          <div v-if="!bannerCollapsed && workspace?.pages?.length" class="working-banner-actions">
            <button
              type="button"
              class="text-button"
              @click="emit('open-screen')"
            >
              <Icon name="screen" :size="12" /> 查看画面
            </button>
          </div>
        </div>

        <div v-if="!session.chat" class="model-offline">
          <span>{{ urlOnly ? '仅支持发送单个公开网址（HTTPS）' : '尚未配置对话模型' }}</span>
          <button
            v-if="session.settings"
            type="button"
            class="text-button"
            :disabled="!controlsActive"
            @click="emit('settings')"
          >
            配置模型 <Icon name="arrowRight" :size="12" />
          </button>
        </div>
        <div v-if="submission?.error" role="alert" class="error send-error">
          <p>
            发送结果未确认：{{ submission.error }}。消息可能已经提交；重试会使用同一请求，不会自动重发。刷新或退出后无法继续确认，请先核对对话。
          </p>
          <p class="preserve">待确认消息：{{ submission.request?.text }}</p>
          <button
            type="button"
            :disabled="!canSend || submission?.busy"
            @click="emit('retry-send')"
          >
            重试确认原消息
          </button>
          <button type="button" :disabled="submission?.busy" @click="emit('abandon-send')">
            放弃确认
          </button>
        </div>
        <p v-else-if="pendingSync" role="status" class="muted small send-feedback">
          消息已提交，正在同步到对话…
        </p>

        <form class="chat-compose" @submit.prevent="send">
          <div v-if="quote" class="quote-strip">
            <span class="quote-badge">{{ quote.role === 'user' ? '引用 · 你的消息' : '引用 · Bot 回复' }}</span>
            <span class="quote-excerpt">{{ quote.text }}</span>
            <button type="button" aria-label="取消引用" @click="quote = null">
              <Icon name="close" :size="12" />
            </button>
          </div>

          <ComposerAttachmentBar
            :items="composerImages.items.value"
            @remove="composerImages.removeAt($event)"
          />

          <div class="composer-bar">
            <label class="sr-only" for="chat-message">发消息给 {{ bot.name }}</label>
            <textarea
              id="chat-message"
              ref="composer"
              v-model="text"
              rows="1"
              :disabled="!canSend"
              :placeholder="
                urlOnly
                  ? '粘贴公开 HTTPS 网址…'
                  : botBusy
                    ? `向 ${bot.name} 补充要求，或发送附件…`
                    : `发消息给 ${bot.name}…（支持粘贴或拖放文件）`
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
              title="上传附件（支持图片与任意类型文件，可粘贴或拖放）"
              aria-label="上传附件"
              :disabled="!canSend || composerImages.items.value.length >= 12"
              @click="imageInput?.click()"
            >
              <Icon name="attachment" :size="15" />
              <span>附件</span>
            </button>
            <span class="composer-hint">
              {{ isStopMode ? '未输入时点击右侧可停止' : '' }}
            </span>
            <button
              :type="isStopMode ? 'button' : 'submit'"
              class="send-button"
              :class="{ 'is-stop': isStopMode }"
              :title="
                isStopMode
                  ? '停止当前任务（输入文字或附件可插话）'
                  : botBusy
                    ? '发送插话'
                    : '发送消息'
              "
              :aria-label="
                isStopMode
                  ? stoppingTask
                    ? '停止中'
                    : '停止任务'
                  : botBusy
                    ? '发送插话'
                    : '发送消息'
              "
              :disabled="
                isStopMode
                  ? Boolean(stoppingTask || !controlsActive)
                  : Boolean(
                      submission?.busy ||
                        submission?.error ||
                        !canSend ||
                        !conversation ||
                        hasUploadingImage ||
                        hasFailedImage ||
                        (!text.trim() && uploadedImageIds.length === 0 && uploadedFileIds.length === 0),
                    )
              "
              @click="isStopMode && stopActiveTask(activeTaskForStop)"
            >
              <Icon :name="isStopMode ? 'stop' : 'send'" :size="isStopMode ? 14 : 16" />
            </button>
          </div>
        </form>

        <div id="composer-help" class="composer-help">
          <span
            v-if="session.chat"
            class="composer-privacy"
            title="消息会发给已配置的模型；搜索只提交搜索词。"
          >
            勿输入密码、密钥或隐私信息
          </span>
          <span v-if="session.chat" class="composer-keys">Enter 发送 · Shift + Enter 换行 · 支持粘贴或拖放文件</span>
        </div>
      </div>
    </div>
  </section>

  <ContextMenu
    v-if="messageMenu.menu.value"
    :menu="messageMenu.menu.value"
    @close="messageMenu.close()"
    @action="handleMenuAction"
  />
  <ConfirmDialog
    v-if="deleteTarget"
    title="删除消息"
    text="从对话中删除这条消息？之后的模型上下文也会排除它。已经完成的网页操作不会撤销。"
    :busy="deleteBusy"
    :error="deleteError"
    @close="deleteTarget = null"
    @confirm="deleteMessage"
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
