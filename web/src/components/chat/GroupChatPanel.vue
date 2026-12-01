<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import {
  deleteGroupMessage,
  getGroupConversation,
  stopGroupRun,
} from '@/api'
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
import { formatFileSize, getFileBadgeInfo } from '@/utils/fileTypes'
import { formatErrorMessage, formatMessageClock, formatMessageDividerTime, shouldShowMessageTime } from '@/utils/format'
import { syncChatLogScrollbarVar } from '@/utils/chatTurn'
import { isHttpsUrl } from '@/utils/url'
import BotTurnBody from './BotTurnBody.vue'
import ComposerAttachmentBar from './ComposerAttachmentBar.vue'
import ScreenshotAttachment from './ScreenshotAttachment.vue'
import SubmissionWarning from './SubmissionWarning.vue'
import UserAttachmentList from './UserAttachmentList.vue'
import UserInputCard from './UserInputCard.vue'
import type {
  Bot,
  ChatGroup,
  ChatImageInfo,
  ContextMenuItem,
  GroupConversation,
  GroupMessage,
  LiveChatTurn,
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
  send: [payload: { mentions: string[]; imageIds: string[]; fileIds: string[] }]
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

const messageMenu = useContextMenu<GroupMessage>()
const isCoarsePointer = useMediaQuery('(pointer: coarse)')
const isNarrow = useMediaQuery('(max-width: 850px)')
const { toast: notice, showToast } = useToast(2000)

const composerImages = useComposerImages(4, showToast)
const imageInput = ref<HTMLInputElement | null>(null)
const lightbox = ref<{ images: LightboxImageItem[]; index: number } | null>(null)

const quote = ref<string | null>(null)
const deleteTarget = ref<GroupMessage | null>(null)
const deleteBusy = ref(false)
const deleteError = ref('')
const controlBusy = ref(false)

const composer = ref<HTMLTextAreaElement | null>(null)
const content = ref<HTMLDivElement | null>(null)
const log = ref<HTMLDivElement | null>(null)
const older = ref<GroupMessage[]>([])
const cursor = ref<number | null>(null)
const loadingOlder = ref(false)
const historyError = ref('')
const following = ref(true)

// @ mention autocomplete state
const mentionOpen = ref(false)
const mentionQuery = ref('')
const mentionStart = ref(-1)
const mentionIndex = ref(0)
const mentionListId = useId()
const selectedMentionIDs = new Map<string, string>()
watch(() => props.group.id, () => selectedMentionIDs.clear())

let scrollObserver: ResizeObserver | undefined

const members = computed(() => props.group.members ?? [])
const activeRun = computed(() => props.conversation?.group?.active_run ?? props.group.active_run)
const isDiscussing = computed(() => activeRun.value?.state === 'running')

const text = computed({
  get: () => props.draft,
  set: (value: string) => emit('update:draft', value),
})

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

const filteredMentionBots = computed(() => {
  const q = mentionQuery.value.trim().toLowerCase()
  return members.value.filter(
    (b) =>
      !q ||
      b.name.toLowerCase().includes(q) ||
      b.role.toLowerCase().includes(q),
  )
})

const messages = computed<GroupMessage[]>(() => {
  const merged = new Map<number, GroupMessage>(older.value.map((m) => [m.id, m]))
  for (const m of props.conversation?.messages ?? []) merged.set(m.id, m)
  return Array.from(merged.values()).sort((a, b) => a.id - b.id)
})

function findBot(botId?: string): Bot | undefined {
  if (!botId) return undefined
  return props.bots.find((b) => b.id === botId) ?? members.value.find((b) => b.id === botId)
}

function isSameSenderAsPrev(index: number): boolean {
  if (index <= 0) return false
  const prev = messages.value[index - 1]
  const curr = messages.value[index]
  if (!prev || !curr) return false
  if (shouldShowMessageTime(prev.created_at, curr.created_at)) return false
  if (prev.sender_type !== curr.sender_type) return false
  if (curr.sender_type === 'user') return true
  return Boolean(curr.sender_bot_id) && prev.sender_bot_id === curr.sender_bot_id
}

function buildActions(msg: GroupMessage): ContextMenuItem[] {
  return [
    { id: 'copy', label: '复制文本', icon: 'copy' },
    { id: 'quote', label: '引用回复', icon: 'quote' },
    ...(msg.sender_type === 'bot' && msg.sender_bot_id
      ? [{ id: 'mention', label: `@ ${findBot(msg.sender_bot_id)?.name || '成员'}`, icon: 'at' as const }]
      : []),
    { separator: true },
    {
      id: 'delete',
      label: '删除消息',
      icon: 'delete',
      danger: true,
      disabled: isDiscussing.value,
      hint: isDiscussing.value ? '讨论中' : '',
    },
  ]
}

function messageMenuTitle(msg: GroupMessage): string {
  return msg.sender_type === 'user' ? '你的消息' : `${findBot(msg.sender_bot_id)?.name || '成员'} · 回复`
}

async function runMessageAction(id: string, msg: GroupMessage): Promise<void> {
  if (id === 'delete') {
    deleteTarget.value = msg
    deleteError.value = ''
    return
  }
  if (id === 'quote') {
    quote.value = msg.body
    await nextTick()
    composer.value?.focus()
    return
  }
  if (id === 'mention' && msg.sender_bot_id) {
    const bot = findBot(msg.sender_bot_id)
    if (bot) insertMention(bot.name)
    return
  }
  try {
    await navigator.clipboard.writeText(msg.body || '')
    showToast('已复制到剪贴板')
  } catch {
    showToast('无法访问剪贴板，请选择文本复制。')
  }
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
    showToast('已停止群聊讨论')
  } catch (err) {
    showToast(formatErrorMessage(err))
  } finally {
    controlBusy.value = false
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
    if (!event.ctrlKey && !event.metaKey && isCoarsePointer.value) return
    event.preventDefault()
    send()
  }
}

function send(): void {
  const rawText = text.value.trim()
  const imageIds = uploadedImageIds.value
  const fileIds = uploadedFileIds.value
  if (
    (!rawText && imageIds.length === 0 && fileIds.length === 0) ||
    hasUploadingImage.value ||
    hasFailedImage.value ||
    !props.session.chat ||
    !props.conversation ||
    props.submission?.busy ||
    props.submission?.error
  ) {
    return
  }
  let finalText = rawText
  if (quote.value) {
    finalText = `「${quote.value}」\n${rawText}`
    text.value = finalText
    quote.value = null
  }
  const mentions = mentionTargets(finalText)
  selectedMentionIDs.clear()
  emit('send', { mentions, imageIds, fileIds })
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

function handleFileSelect(event: Event): void {
  const input = event.target as HTMLInputElement | null
  if (input?.files?.length) {
    void composerImages.addFiles(input.files)
    input.value = ''
  }
}

function suggest(prompt: string): void {
  text.value = prompt
  void nextTick(() => composer.value?.focus())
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

async function loadOlder(): Promise<void> {
  const before = cursor.value ?? props.conversation?.next_before
  if (!before || loadingOlder.value) return
  loadingOlder.value = true
  historyError.value = ''
  try {
    const page = await getGroupConversation(props.group.id, before)
    const oldHeight = log.value?.scrollHeight ?? 0
    const oldTop = log.value?.scrollTop ?? 0
    following.value = false
    older.value = [...page.messages, ...older.value]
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

onMounted(() => {
  if (typeof ResizeObserver === 'function' && content.value && log.value) {
    scrollObserver = new ResizeObserver(syncLogLayout)
    scrollObserver.observe(content.value)
    scrollObserver.observe(log.value)
  }
  syncLogLayout()
})

onBeforeUnmount(() => scrollObserver?.disconnect())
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
watch(
  () => props.conversation?.messages,
  (current, previous) => {
    if (!current?.length || !previous?.length) return
    const firstId = current[0].id
    const evicted = previous.filter((m) => m.id < firstId)
    if (evicted.length) older.value = [...older.value, ...evicted]
  },
)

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
    @dragenter="composerImages.onDragEnter"
    @dragover.prevent
    @dragleave="composerImages.onDragLeave"
    @drop="composerImages.onDrop"
  >
    <div v-if="composerImages.dragging.value && session.chat" class="drop-overlay">
      <Icon name="attachment" :size="28" />
      <strong>松开上传附件</strong>
    </div>

    <div
      ref="log"
      class="chat-log"
      role="log"
      aria-label="群聊消息"
      tabindex="0"
      @scroll.passive="onScroll"
    >
      <div
        ref="content"
        class="thread-flow"
        :class="{ 'thread-empty': conversation && !messages.length }"
      >
        <p v-if="!conversation" class="muted">正在同步群聊…</p>
        <div v-else-if="!messages.length" class="chat-empty">
          <div class="group-empty-avatars">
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
            <button type="button" @click="suggest('请各位从各自角度讨论一下这个问题，并给出可落地的方案：')">
              发起多角度讨论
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
          {{ loadingOlder ? '正在加载…' : '加载更早消息' }}
        </button>
        <p v-if="historyError" role="alert" class="error history-error">{{ historyError }}</p>

        <article
          v-for="(msg, idx) in messages"
          :key="msg.id"
          class="chat-turn"
          :class="{ 'same-sender': isSameSenderAsPrev(idx) }"
        >
          <time
            v-if="shouldShowMessageTime(messages[idx - 1]?.created_at, msg.created_at)"
            class="message-time"
            :datetime="msg.created_at"
          >
            {{ formatMessageDividerTime(msg.created_at) }}
          </time>

          <div v-if="msg.sender_type === 'user'" class="message-hover-wrap user">
            <div class="message-hover-actions" aria-label="快捷消息操作">
              <button
                v-if="msg.body"
                type="button"
                title="复制"
                @click="runMessageAction('copy', msg)"
              >
                <Icon name="copy" :size="13" />
              </button>
              <button
                v-if="msg.body"
                type="button"
                title="引用"
                @click="runMessageAction('quote', msg)"
              >
                <Icon name="quote" :size="13" />
              </button>
              <button
                type="button"
                title="删除"
                :disabled="isDiscussing"
                @click="runMessageAction('delete', msg)"
              >
                <Icon name="delete" :size="13" />
              </button>
            </div>
            <div
              class="user-message-stack"
              role="group"
              tabindex="0"
              :title="formatMessageDividerTime(msg.created_at)"
              aria-haspopup="menu"
              @contextmenu="messageMenu.open($event, buildActions(msg), messageMenuTitle(msg), msg)"
              @keydown="messageMenu.keyboard($event, buildActions(msg), messageMenuTitle(msg), msg)"
              @pointerdown="messageMenu.start($event, buildActions(msg), messageMenuTitle(msg), msg)"
              @pointermove="messageMenu.move"
              @pointerup="messageMenu.cancel"
              @pointercancel="messageMenu.cancel"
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
            </div>
          </div>

          <template v-else>
            <div
              class="assistant-message message-hover-wrap assistant"
              role="group"
              tabindex="0"
              aria-haspopup="menu"
              @contextmenu="messageMenu.open($event, buildActions(msg), messageMenuTitle(msg), msg)"
              @keydown="messageMenu.keyboard($event, buildActions(msg), messageMenuTitle(msg), msg)"
              @pointerdown="messageMenu.start($event, buildActions(msg), messageMenuTitle(msg), msg)"
              @pointermove="messageMenu.move"
              @pointerup="messageMenu.cancel"
              @pointercancel="messageMenu.cancel"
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
                <div v-if="msg.body" class="message-hover-actions inline">
                  <button type="button" title="复制" @click.stop="runMessageAction('copy', msg)">
                    <Icon name="copy" :size="13" />
                  </button>
                  <button type="button" title="引用" @click.stop="runMessageAction('quote', msg)">
                    <Icon name="quote" :size="13" />
                  </button>
                  <button
                    v-if="msg.sender_bot_id"
                    type="button"
                    title="@追问"
                    @click.stop="runMessageAction('mention', msg)"
                  >
                    <Icon name="at" :size="13" />
                  </button>
                  <button
                    type="button"
                    title="删除"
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
                {{ msg.browse_evidence ? '打开摘录来源 ↗' : '打开已访问的网页 ↗' }}
              </a>
              <p v-if="msg.browse_evidence" class="muted small browse-evidence">
                核对摘录：{{ msg.browse_evidence }}
              </p>
            </div>

            <ScreenshotAttachment
              v-if="msg.screenshot && msg.sender_bot_id && msg.task_id"
              :screenshot="msg.screenshot"
              :bot-id="msg.sender_bot_id"
              :task-id="msg.task_id"
            />

            <div
              v-for="(file, index) in msg.attachments ?? (msg.attachment ? [msg.attachment] : [])"
              :key="index"
              class="chat-artifact"
            >
              <a
                v-if="msg.sender_bot_id && msg.task_id"
                :href="
                  index === 0
                    ? `/api/bots/${msg.sender_bot_id}/tasks/${msg.task_id}/attachment`
                    : `/api/bots/${msg.sender_bot_id}/tasks/${msg.task_id}/attachments/${index}`
                "
                download
              >
                <span class="file-chip-badge">
                  <Icon name="file" :size="14" />
                </span>
                <span>
                  <strong>{{ file.name }}</strong>
                  <small>{{ getFileBadgeInfo(file).label }} · {{ formatFileSize(file.size) }}</small>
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
          v-if="!following && messages.length"
          class="jump-latest"
          type="button"
          @click="showLatest"
        >
          <Icon name="down" :size="16" /> 回到最新
        </button>

        <div v-if="!session.chat" class="model-offline">
          <span>群聊协作需要先配置对话模型</span>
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

        <SubmissionWarning
          v-if="submission?.error"
          :submission="submission"
          :draft="draft"
          :can-send="session.chat"
          @retry="emit('retry-send')"
          @abandon="emit('abandon-send')"
        />

        <div v-if="mentionOpen && filteredMentionBots.length" class="mention-popover">
          <p :id="`${mentionListId}-title`">{{ isNarrow ? '选择群成员' : '点名成员' }}</p>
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
          <span class="badge" data-state="running">讨论中</span>
          <button type="button" :disabled="controlBusy || !controlsActive" @click="handleStop">
            <Icon name="stop" :size="14" />{{ controlBusy ? '停止中…' : '停止讨论' }}
          </button>
        </div>

        <form class="chat-compose" @submit.prevent="send">
          <div v-if="quote" class="quote-strip">
            <Icon name="quote" :size="14" />
            <span class="sr-only">引用消息</span>
            <span class="quote-excerpt">{{ quote }}</span>
            <button type="button" aria-label="取消引用" @click="quote = null">
              <Icon name="close" :size="12" />
            </button>
          </div>

          <ComposerAttachmentBar
            :items="composerImages.items.value"
            @remove="composerImages.removeAt($event)"
          />

          <div class="composer-bar">
            <label class="sr-only" for="group-chat-message">在 {{ group.name }} 发言</label>
            <textarea
              id="group-chat-message"
              ref="composer"
              v-model="text"
              rows="1"
              :disabled="!session.chat"
              :placeholder="isNarrow ? '发送消息…' : '输入消息，或用 @ 点名 Bot'"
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
              title="上传附件（支持图片与任意类型文件，可粘贴或拖放）"
              aria-label="上传附件"
              :disabled="!session.chat || composerImages.items.value.length >= 12"
              @click="imageInput?.click()"
            >
              <Icon name="attachment" :size="15" />
            </button>
            <button
              type="button"
              class="composer-tool-btn mobile-mention-trigger"
              aria-label="选择群成员"
              :aria-controls="mentionOpen && filteredMentionBots.length ? mentionListId : undefined"
              :aria-expanded="Boolean(mentionOpen && filteredMentionBots.length)"
              :disabled="!session.chat || !members.length"
              @mousedown.prevent
              @click="toggleMentionPicker"
            >
              <Icon name="at" :size="17" />
            </button>
            <button
              :type="isStopMode ? 'button' : 'submit'"
              class="send-button"
              :class="{ 'is-stop': isStopMode }"
              :title="
                isStopMode
                  ? '停止当前讨论（输入文字或附件可插话）'
                  : isDiscussing
                    ? '发送群聊插话'
                    : '发送群聊消息'
              "
              :aria-label="
                isStopMode
                  ? controlBusy
                    ? '停止中'
                    : '停止讨论'
                  : isDiscussing
                    ? '发送群聊插话'
                    : '发送群聊消息'
              "
              :disabled="
                isStopMode
                  ? Boolean(controlBusy || !controlsActive)
                  : Boolean(
                      submission?.busy ||
                        submission?.error ||
                        !session.chat ||
                        !conversation ||
                        hasUploadingImage ||
                        hasFailedImage ||
                        (!text.trim() && uploadedImageIds.length === 0 && uploadedFileIds.length === 0),
                    )
              "
              @click="isStopMode && handleStop()"
            >
              <Icon :name="isStopMode ? 'stop' : 'send'" :size="isStopMode ? 14 : 16" />
            </button>
          </div>
        </form>
      </div>
    </div>
  </section>

  <ContextMenu
    v-if="messageMenu.menu.value"
    :menu="messageMenu.menu.value"
    :wide="messageMenu.menu.value.data.sender_type === 'user'"
    mobile-title="消息操作"
    @close="messageMenu.close()"
    @action="handleMenuAction"
  />
  <ConfirmDialog
    v-if="deleteTarget"
    title="删除群聊消息"
    text="从群聊记录中删除这条消息？之后的讨论上下文也会排除它。"
    :busy="deleteBusy"
    :error="deleteError"
    @close="deleteTarget = null"
    @confirm="confirmDelete"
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
