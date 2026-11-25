<script setup lang="ts">
import { ref } from 'vue'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import Icon from '@/components/common/Icon.vue'
import { BUSY_BOT_STATES } from '@/constants/taskStates'
import { formatSidebarPreview, formatSidebarTime, formatTaskState } from '@/utils/format'
import type { Bot, ChatGroup, ContextMenuItem } from '@/types'

const props = withDefaults(
  defineProps<{
    bots: Bot[]
    filteredBots: Bot[]
    activeBot: string
    groups?: ChatGroup[]
    filteredGroups?: ChatGroup[]
    activeGroup?: string
    activeMode?: 'bot' | 'group'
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
    getGroupMenuItems?: (group: ChatGroup) => ContextMenuItem[]
    onGroupMenuOpen?: (
      e: MouseEvent,
      items: ContextMenuItem[],
      title: string,
      data: ChatGroup,
    ) => void
    onGroupMenuKeyboard?: (
      e: KeyboardEvent,
      items: ContextMenuItem[],
      title: string,
      data: ChatGroup,
    ) => void
    onGroupMenuPressStart?: (
      e: PointerEvent,
      items: ContextMenuItem[],
      title: string,
      data: ChatGroup,
    ) => void
  }>(),
  {
    groups: () => [],
    filteredGroups: () => [],
    activeGroup: '',
    activeMode: 'bot',
    getGroupMenuItems: () => [],
    onGroupMenuOpen: undefined,
    onGroupMenuKeyboard: undefined,
    onGroupMenuPressStart: undefined,
  },
)

const emit = defineEmits<{
  'update:search': [value: string]
  'close-mobile': []
  create: []
  'create-group': []
  select: [id: string]
  'select-group': [id: string]
  'open-routines': []
  'open-files': []
}>()

const isBusyBot = (bot: Bot): boolean =>
  (bot.queued ?? 0) > 0 || BUSY_BOT_STATES.has(bot.task?.state ?? '')

const isLiveState = (state?: string): boolean =>
  Boolean(state && ['running', 'waiting_user', 'manual', 'pausing'].includes(state))

const isGroupRunning = (group: ChatGroup): boolean => group.active_run?.state === 'running'

function groupMembers(group: ChatGroup): Bot[] {
  if (group.members?.length) return group.members.slice(0, 3)
  return group.member_ids
    .map((id) => props.bots.find((b) => b.id === id))
    .filter((b): b is Bot => Boolean(b))
    .slice(0, 3)
}

function groupSnippet(group: ChatGroup): string {
  if (isGroupRunning(group)) {
    return '正在讨论…'
  }
  const cleanPreview = formatSidebarPreview(group.preview)
  if (cleanPreview) return cleanPreview
  if (group.topic) return group.topic
  return `${group.member_ids.length} 位成员 · 点击发起协作`
}

const filterTab = ref<'all' | 'bot' | 'group'>('all')

function handleRowClick(event: MouseEvent, id: string): void {
  if (props.onMenuClick(event)) emit('select', id)
}

function handleGroupRowClick(event: MouseEvent, id: string): void {
  if (props.onMenuClick(event)) emit('select-group', id)
}

function handleSearchInput(event: Event): void {
  emit('update:search', (event.target as HTMLInputElement | null)?.value ?? '')
}
</script>

<template>
  <aside class="bot-sidebar" aria-label="Bot 与群聊列表">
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
      <span v-else class="sidebar-head-mark" aria-hidden="true">
        <Icon name="list" :size="13" />
      </span>
    </header>

    <div class="sidebar-tools">
      <div class="bot-search">
        <Icon name="search" :size="14" />
        <input
          :value="search"
          type="search"
          placeholder="搜索 Bot 或群聊"
          aria-label="搜索 Bot"
          @input="handleSearchInput"
        >
        <kbd class="desktop-only">Ctrl K</kbd>
      </div>
      <div class="sidebar-segment" role="tablist" aria-label="列表筛选">
        <button
          type="button"
          role="tab"
          :aria-selected="filterTab === 'all'"
          @click="filterTab = 'all'"
        >
          全部 {{ bots.length + groups.length }}
        </button>
        <button
          type="button"
          role="tab"
          :aria-selected="filterTab === 'bot'"
          @click="filterTab = 'bot'"
        >
          Bot {{ bots.length }}
        </button>
        <button
          type="button"
          role="tab"
          :aria-selected="filterTab === 'group'"
          @click="filterTab = 'group'"
        >
          群聊 {{ groups.length }}
        </button>
      </div>
      <div class="sidebar-mobile-hubs mobile-only">
        <button
          type="button"
          class="sidebar-hub-btn"
          :disabled="view === 'control'"
          @click="emit('open-routines')"
        >
          <Icon name="repeat" :size="13" /> 全部定时任务
        </button>
        <button
          type="button"
          class="sidebar-hub-btn"
          :disabled="view === 'control'"
          @click="emit('open-files')"
        >
          <Icon name="folder" :size="13" /> 全部文件
        </button>
      </div>
    </div>

    <nav class="bot-list" aria-label="选择会话">
      <template v-if="filterTab !== 'group'">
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

        <button
          v-for="bot in filteredBots"
          :key="bot.id"
          class="bot-row"
          type="button"
          aria-haspopup="menu"
          :aria-current="activeMode === 'bot' && bot.id === activeBot ? 'true' : undefined"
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
                  : formatSidebarPreview(bot.preview) || bot.role || '新对话'
              }}<template v-if="bot.queued"> · {{ bot.queued }} 排队</template>
            </span>
          </span>
          <Icon v-if="bot.pinned" class="bot-pin" name="pin" :size="10" />
          <span v-else-if="isBusyBot(bot)" class="bot-activity-dot" />
        </button>
      </template>

      <template v-if="filterTab !== 'bot'">
        <div class="sidebar-section-title sidebar-group-head">
          <span>群聊协作</span>
          <button
            class="new-bot"
            type="button"
            aria-label="新建群聊"
            :disabled="view === 'control' || locking || bots.length < 2"
            :title="bots.length < 2 ? '至少需要 2 个活跃 Bot 才能创建群聊' : '新建群聊'"
            @click="emit('create-group')"
          >
            <Icon name="plus" :size="14" />新建
          </button>
        </div>

        <button
          v-for="group in filteredGroups"
          :key="group.id"
          class="bot-row group-row"
          type="button"
          aria-haspopup="menu"
          :aria-current="activeMode === 'group' && group.id === activeGroup ? 'true' : undefined"
          :disabled="view === 'control' || locking"
          @click="handleGroupRowClick($event, group.id)"
          @contextmenu="onGroupMenuOpen?.($event, getGroupMenuItems(group), '群聊操作', group)"
          @keydown="onGroupMenuKeyboard?.($event, getGroupMenuItems(group), '群聊操作', group)"
          @pointerdown="onGroupMenuPressStart?.($event, getGroupMenuItems(group), '群聊操作', group)"
          @pointermove="onMenuMove"
          @pointerup="onMenuCancel"
          @pointercancel="onMenuCancel"
        >
          <span class="group-avatar-stack" aria-hidden="true">
            <BotAvatar
              v-for="member in groupMembers(group)"
              :id="member.id"
              :key="member.id"
              :appearance="member.appearance"
              :state="member.task?.state"
              static
            />
            <span v-if="!groupMembers(group).length" class="group-avatar-fallback">
              <Icon name="users" :size="15" />
            </span>
          </span>
          <span class="bot-row-copy">
            <span class="bot-row-head">
              <strong>{{ group.name }}</strong>
              <time v-if="group.last_message_at" :datetime="group.last_message_at">
                {{ formatSidebarTime(group.last_message_at) }}
              </time>
            </span>
            <span class="bot-snippet">
              {{ groupSnippet(group) }}
            </span>
          </span>
          <Icon v-if="group.pinned" class="bot-pin" name="pin" :size="10" />
          <span v-else-if="isGroupRunning(group)" class="bot-activity-dot" />
        </button>

        <div v-if="!search.trim() && !groups.length" class="sidebar-group-empty">
          多 Bot 自动接力协同
        </div>
      </template>

      <div v-if="search.trim() && !filteredBots.length && !filteredGroups.length" class="sidebar-empty">
        <p>未找到匹配的 Bot 或群聊</p>
        <button class="text-button" type="button" @click="emit('update:search', '')">
          清除搜索
        </button>
      </div>
    </nav>

    <footer class="sidebar-foot" :title="updated ? `上次同步 ${updated}` : ''">
      <span class="dot" :class="{ online: status === '已连接' && !syncError }" />
      <span>{{ syncError ? '同步异常' : '本机工作区 · 已同步' }}</span>
    </footer>
  </aside>
</template>
