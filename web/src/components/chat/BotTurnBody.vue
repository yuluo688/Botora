<script setup lang="ts">
import { computed } from 'vue'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import Icon from '@/components/common/Icon.vue'
import MarkdownText from '@/components/common/MarkdownText.vue'
import { useLocale } from '@/composables/useLocale'
import { CHATGPT_USAGE_MANAGE_URL } from '@/utils/settings'
import {
  buildDisplayNotices,
  formatLiveStatusLabel,
  isActiveTaskState,
  isTerminalErrorState,
  sanitizeTerminalMessage,
} from '@/utils/chatTurn'
import type { Bot, BotExchange, LiveChatTurn, TaskState } from '@/types'

const props = withDefaults(
  defineProps<{
    state?: TaskState | string
    message?: string
    progress?: string
    notices?: string[]
    fallbackNotice?: string
    reply?: string
    live?: LiveChatTurn
    replyDeleted?: boolean
    pendingInputTitle?: string
    inputReceiptTitle?: string
    exchanges?: BotExchange[]
    bots?: Bot[]
    canTakeover?: boolean
    canViewProcess?: boolean
    hostDesktop?: boolean
    controlsActive?: boolean
    botId?: string
    taskId?: string
    attachments?: { name: string }[]
  }>(),
  {
    state: 'succeeded',
    message: '',
    progress: '',
    notices: () => [],
    fallbackNotice: '',
    reply: '',
    replyDeleted: false,
    pendingInputTitle: '',
    inputReceiptTitle: '',
    exchanges: () => [],
    bots: () => [],
    canTakeover: false,
    canViewProcess: false,
    hostDesktop: false,
    controlsActive: true,
    botId: '',
    taskId: '',
    attachments: () => [],
  },
)

const emit = defineEmits<{
  takeover: []
  task: [target: { id: string; bot_id: string }]
  'open-settings': []
}>()

const { t } = useLocale()

const hasVisibleReply = computed(() => Boolean(props.reply?.trim()) && !props.replyDeleted)
const liveOutput = computed(() =>
  props.state === 'running' && !props.replyDeleted && !hasVisibleReply.value ? props.live : undefined,
)
const hasLiveReply = computed(() => Boolean(liveOutput.value?.text?.trim()))

const showTakeoverCard = computed(
  () =>
    props.state === 'waiting_user' &&
    !hasVisibleReply.value &&
    !props.replyDeleted &&
    !props.pendingInputTitle &&
    (Boolean(props.fallbackNotice?.trim()) || props.canTakeover),
)

const takeoverText = computed(
  () =>
    props.fallbackNotice?.trim() ||
    formatLiveStatusLabel('waiting_user', props.progress || props.message) ||
    (props.hostDesktop ? t('chat.hostDesktopNeedTakeover') : t('chat.browserNeedTakeover')),
)

const displayNotices = computed(() => {
  const excluded: (string | undefined)[] = [props.pendingInputTitle, props.inputReceiptTitle]
  if (showTakeoverCard.value) {
    excluded.push(takeoverText.value)
  }
  return buildDisplayNotices({
    notices: props.notices,
    fallbackNotice: props.fallbackNotice,
    reply: props.replyDeleted ? '' : props.reply,
    excludedTitles: excluded,
  })
})

const showLiveStatus = computed(
  () =>
    !hasVisibleReply.value &&
    !hasLiveReply.value &&
    !props.replyDeleted &&
    !showTakeoverCard.value &&
    isActiveTaskState(props.state) &&
    !(props.state === 'waiting_user' && Boolean(props.pendingInputTitle)),
)

const liveStatusText = computed(() => {
  const status = formatLiveStatusLabel(props.state, props.progress || props.message)
  const tool = liveOutput.value?.tool
  const hasElapsed = /已耗[时時]\s+\d+\s+秒|\d+\s+s elapsed|経過時間:\s*\d+\s*秒/.test(status)
  return tool && !hasElapsed ? t('chat.callingTool', { tool }) : status
})

const terminalNoteText = computed(() => sanitizeTerminalMessage(props.state, props.message))
const showTerminalNote = computed(
  () =>
    !props.replyDeleted &&
    isTerminalErrorState(props.state) &&
    props.reply?.trim() !== terminalNoteText.value,
)
const isQuotaExceededNote = computed(
  () =>
    terminalNoteText.value.includes('chatgpt.com/settings/usage') ||
    terminalNoteText.value.includes('subscription_sharing_usage_limit_exceeded'),
)
const isOAuthSettingsNote = computed(() =>
  /重新登录授权|重新登入授權|Sign in again|再認証|启用套餐额度|啟用方案額度|enable plan usage|プラン利用枠を有効|重新绑定账号|重新綁定帳號|reconnect account|再連携/i.test(
    terminalNoteText.value,
  ),
)

function findBot(id: string): Bot | undefined {
  return props.bots.find((item) => item.id === id)
}

function exchangeStateLabel(state: string): string {
  switch (state) {
    case 'running':
      return t('chat.exchangeRunning')
    case 'succeeded':
      return t('chat.exchangeReplied')
    default:
      return t('chat.exchangeFailed')
  }
}
</script>

<template>
  <div class="assistant-turn-body">
    <div
      v-if="displayNotices.length"
      :class="hasVisibleReply ? 'assistant-progress-list' : 'bot-notice assistant-progress-list'"
      :role="hasVisibleReply ? undefined : 'status'"
    >
      <div
        v-for="(item, idx) in displayNotices"
        :key="`${idx}:${item}`"
        class="chat-bubble bot-progress-bubble"
        :class="{ reply: !hasVisibleReply }"
      >
        <MarkdownText
          :text="item"
          :bot-id="botId"
          :task-id="taskId"
          :attachments="attachments"
        />
      </div>
    </div>

    <div v-if="exchanges?.length" class="bot-exchanges">
      <div v-for="ex in exchanges" :key="ex.id" class="bot-exchange-item">
        <div class="bot-exchange-head">
          <BotAvatar
            v-if="findBot(ex.to_bot_id)"
            :id="ex.to_bot_id"
            :appearance="findBot(ex.to_bot_id)!.appearance"
            :state="ex.state === 'running' ? 'running' : 'idle'"
            static
          />
          <span>
            {{ t('chat.delegateToLead') }}<strong>{{ ex.to_bot_name || findBot(ex.to_bot_id)?.name || ex.to_bot_id }}</strong>{{ ex.child_task_id ? t('chat.delegateTaskSuffix') : t('chat.collaborateAskSuffix') }}
          </span>
          <span class="badge" :data-state="ex.state">
            {{ exchangeStateLabel(ex.state) }}
          </span>
        </div>
        <p class="bot-exchange-prompt">{{ ex.prompt }}</p>
        <div v-if="ex.reply" class="bot-exchange-reply">
          <MarkdownText
            :text="ex.reply"
            :bot-id="ex.to_bot_id || botId"
            :task-id="ex.child_task_id || taskId"
          />
        </div>
        <button
          v-if="ex.child_task_id"
          type="button"
          class="text-button"
          @click="emit('task', { id: ex.child_task_id, bot_id: ex.to_bot_id })"
        >
          {{ t('chat.viewDelegatedTask') }}
        </button>
      </div>
    </div>

    <div v-if="hasVisibleReply" class="chat-bubble reply">
      <MarkdownText
        :text="reply!"
        :bot-id="botId"
        :task-id="taskId"
        :attachments="attachments"
      />
    </div>
    <div v-else-if="hasLiveReply" class="chat-bubble reply" aria-busy="true">
      <MarkdownText :text="liveOutput!.text!" :bot-id="botId" :task-id="taskId" />
    </div>

    <div v-if="showTakeoverCard" class="takeover-card" role="status">
      <div class="chat-bubble reply">
        <MarkdownText
          :text="takeoverText"
          :bot-id="botId"
          :task-id="taskId"
          :attachments="attachments"
        />
      </div>
      <div v-if="canTakeover" class="takeover-actions">
        <button
          type="button"
          class="accent"
          :disabled="!controlsActive"
          @click="emit('takeover')"
        >
          {{ hostDesktop ? t('chat.takeoverDesktop') : t('chat.takeoverBrowser') }}
        </button>
      </div>
    </div>

    <div v-if="showLiveStatus" class="bot-live-status" :data-state="state" role="status">
      <span class="bot-live-main">
        <span class="step-pulse" aria-hidden="true" />
        <span class="bot-live-text">{{ liveStatusText }}</span>
      </span>
      <div v-if="canTakeover || (canViewProcess && taskId && botId)" class="bot-live-actions">
        <button
          v-if="canTakeover"
          type="button"
          class="text-button"
          :disabled="!controlsActive"
          @click="emit('takeover')"
        >
          <Icon name="screen" :size="13" />
          {{ t('chat.takeover') }}
        </button>
        <button
          v-if="canViewProcess && taskId && botId"
          type="button"
          class="text-button bot-live-process-btn"
          :disabled="!controlsActive"
          @click="emit('task', { id: taskId, bot_id: botId })"
        >
          {{ t('chat.viewProcess') }}
          <Icon name="chevron" :size="12" />
        </button>
      </div>
    </div>

    <div v-if="showTerminalNote" class="bot-terminal-note" :data-state="state">
      <span>{{ terminalNoteText }}</span>
      <div v-if="isQuotaExceededNote || isOAuthSettingsNote" class="bot-terminal-actions">
        <a
          v-if="isQuotaExceededNote"
          class="bot-quota-cta accent"
          :href="CHATGPT_USAGE_MANAGE_URL"
          target="_blank"
          rel="noopener noreferrer"
        >
          <Icon name="external" :size="12" />
          <span>{{ t('chat.manageUsage') }}</span>
        </a>
        <button
          v-if="isOAuthSettingsNote"
          type="button"
          class="bot-quota-cta accent"
          @click="emit('open-settings')"
        >
          <Icon name="settings" :size="12" />
          <span>{{ t('chat.modelSettings') }}</span>
        </button>
      </div>
    </div>
  </div>
</template>
