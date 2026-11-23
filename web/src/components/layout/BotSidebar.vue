<script setup lang="ts">
import { computed } from 'vue'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import Icon from '@/components/common/Icon.vue'
import { ACTIVE_BOT_STATES, BUSY_BOT_STATES } from '@/constants/taskStates'
import { formatSidebarTime, formatTaskState } from '@/utils/format'
import type { Bot, ContextMenuItem } from '@/types'

const props = defineProps<{
  bots: Bot[]
  filteredBots: Bot[]
  activeBot: string
  search: string
  isNarrow: boolean
  view: 'dashboard' | 'detail' | 'control'
  locking: boolean
  status: string
  syncError: string
  updated: string
  getMenuItems: (bot: Bot) => ContextMenuItem[]
  onMenuOpen: (e: MouseEvent, items: ContextMenuItem[], title: string, data: Bot) => void
  onMenuKeyboard: (e: KeyboardEvent, items: ContextMenuItem[], title: string, data: Bot) => void
  onMenuPressStart: (e: PointerEvent, items: ContextMenuItem[], title: string, data: Bot) => void
  onMenuMove: (e: PointerEvent) => void
  onMenuCancel: () => void
  onMenuClick: (e: MouseEvent) => boolean
}>()

const emit = defineEmits<{
  'update:search': [value: string]
  'close-mobile': []
  create: []
  select: [id: string]
  'show-removed': []
}>()

const activeCount = computed(
  () => props.bots.filter((b) => ACTIVE_BOT_STATES.has(b.task?.state ?? '')).length,
)

const isBusyBot = (bot: Bot): boolean =>
  (bot.queued ?? 0) > 0 || BUSY_BOT_STATES.has(bot.task?.state ?? '')

const isLiveState = (state?: string): boolean =>
  Boolean(state && ['running', 'waiting_user', 'manual', 'pausing'].includes(state))

function handleRowClick(event: MouseEvent, id: string): void {
  if (props.onMenuClick(event)) emit('select', id)
}

function handleSearchInput(event: Event): void {
  emit('update:search', (event.target as HTMLInputElement | null)?.value ?? '')
}
</script>

<template>
  <aside class="bot-sidebar" aria-label="Bot 列表">
    <header class="sidebar-head">
      <strong id="sidebar-title" tabindex="-1">BotHub</strong>
      <button
        v-if="isNarrow"
        class="icon-button"
        type="button"
        aria-label="关闭 Bot 列表"
        @click="emit('close-mobile')"
      >
        <Icon name="close" />
      </button>
      <Icon v-else name="chevron-down" :size="14" />
    </header>

    <div class="sidebar-tools">
      <div class="bot-search">
        <Icon name="search" :size="14" />
        <input
          :value="search"
          type="search"
          placeholder="搜索 Bot"
          aria-label="搜索 Bot"
          @input="handleSearchInput"
        >
        <kbd class="desktop-only">Ctrl K</kbd>
      </div>
      <div class="sidebar-section-title">
        <span>我的 Bot</span>
        <button
          class="new-bot"
          type="button"
          aria-label="新建 Bot"
          :disabled="view === 'control' || locking"
          @click="emit('create')"
        >
          <Icon name="plus" :size="14" />新建
        </button>
      </div>
    </div>

    <nav class="bot-list" aria-label="选择 Bot">
      <button
        v-for="bot in filteredBots"
        :key="bot.id"
        class="bot-row"
        type="button"
        aria-haspopup="menu"
        :aria-current="bot.id === activeBot ? 'true' : undefined"
        :disabled="view === 'control' || locking"
        @click="handleRowClick($event, bot.id)"
        @contextmenu="onMenuOpen($event, getMenuItems(bot), 'Bot 操作', bot)"
        @keydown="onMenuKeyboard($event, getMenuItems(bot), 'Bot 操作', bot)"
        @pointerdown="onMenuPressStart($event, getMenuItems(bot), 'Bot 操作', bot)"
        @pointermove="onMenuMove"
        @pointerup="onMenuCancel"
        @pointercancel="onMenuCancel"
      >
        <BotAvatar :id="bot.id" :appearance="bot.appearance" :state="bot.task?.state" />
        <span class="bot-row-copy">
          <span class="bot-row-head">
            <strong>{{ bot.name }}</strong>
            <time v-if="bot.last_message_at" :datetime="bot.last_message_at">
              {{ formatSidebarTime(bot.last_message_at) }}
            </time>
          </span>
          <span class="bot-snippet">
            {{
              isLiveState(bot.task?.state)
                ? formatTaskState(bot.task)
                : bot.preview || bot.role || '还没有消息'
            }}<template v-if="bot.queued"> · {{ bot.queued }} 排队</template>
          </span>
        </span>
        <Icon v-if="bot.pinned" class="bot-pin" name="pin" :size="10" />
        <span v-else-if="isBusyBot(bot)" class="bot-activity-dot" />
      </button>

      <div v-if="search.trim() && !filteredBots.length" class="sidebar-empty">
        <p>未找到匹配的 Bot</p>
        <button class="text-button" type="button" @click="emit('update:search', '')">
          清除搜索
        </button>
      </div>
    </nav>

    <div class="capacity-block">
      <span><Icon name="sparkle" :size="14" />后台任务</span>
      <small>{{ activeCount }} / 3</small>
      <progress :value="activeCount" max="3" aria-label="活动任务数量" />
    </div>

    <footer class="sidebar-foot" :title="updated ? `上次同步 ${updated}` : ''">
      <span class="dot" :class="{ online: status === '已连接' && !syncError }" />
      <span>{{ syncError ? '同步异常' : '本机工作区' }}</span>
      <button
        class="icon-button"
        type="button"
        title="已删除的 Bot"
        aria-label="已删除的 Bot"
        @click="emit('show-removed')"
      >
        <Icon name="more" :size="15" />
      </button>
    </footer>
  </aside>
</template>
