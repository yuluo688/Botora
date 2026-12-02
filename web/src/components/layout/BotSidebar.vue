<script setup lang="ts">
import { computed } from 'vue'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import AppLogo from '@/components/common/AppLogo.vue'
import Icon from '@/components/common/Icon.vue'
import GlobalRail from './GlobalRail.vue'
import { BUSY_BOT_STATES, TASK_STATE_LABELS } from '@/constants/taskStates'
import { formatSidebarPreview } from '@/utils/format'
import type { Bot, ChatGroup, ContextMenuItem, TaskState } from '@/types'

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
    globalPage: 'chat' | 'routines' | 'files' | 'usage' | 'settings'
    canManageSettings: boolean
    tokenUsageEnabled?: boolean
    needsModelSetup?: boolean
    showOnboarding?: boolean
    view: 'dashboard' | 'detail' | 'control'
    locking: boolean
    status: string
    syncError: string
    updated: string
    updateReady?: boolean
    updateAvailable?: boolean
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
    tokenUsageEnabled: true,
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
  create: []
  'create-group': []
  select: [id: string]
  'select-group': [id: string]
  navigate: [page: 'chat' | 'routines' | 'files' | 'usage']
  settings: []
  account: [event: MouseEvent]
}>()

const botRows = computed(() =>
  props.filteredBots.map((bot) => ({ bot, activityState: botActivityState(bot) })),
)

function botActivityState(bot: Bot): TaskState | undefined {
  const state = bot.task?.state
  if (state && BUSY_BOT_STATES.has(state)) return state
  return bot.queued > 0 ? 'queued' : undefined
}

function botActivityLabel(state: TaskState): string {
  if (state === 'running') return '工作中'
  if (state === 'manual') return '人工控制'
  return TASK_STATE_LABELS[state] ?? state
}

const isGroupRunning = (group: ChatGroup): boolean => group.active_run?.state === 'running'

function groupSnippet(group: ChatGroup): string {
  if (isGroupRunning(group)) {
    return '正在讨论…'
  }
  const cleanPreview = formatSidebarPreview(group.preview)
  if (cleanPreview) return cleanPreview
  return `${group.member_ids.length} 位成员`
}

function botSnippet(bot: Bot): string {
  const preview = formatSidebarPreview(bot.preview) || bot.role || '暂无消息'
  return bot.queued > 0 ? `${bot.queued} 排队 · ${preview}` : preview
}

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
      <AppLogo class="sidebar-logo" :size="32" />
      <strong id="sidebar-title" tabindex="-1">Botora</strong>
      <button
        v-if="canManageSettings"
        class="icon-button sidebar-settings-btn desktop-only"
        type="button"
        aria-label="应用设置"
        :title="updateReady ? '应用设置（新版本已就绪）' : updateAvailable ? '应用设置（发现新版本）' : '应用设置'"
        :disabled="view === 'control'"
        @click="emit('settings')"
      >
        <Icon name="settings" :size="16" />
        <span v-if="updateReady || updateAvailable" class="sidebar-update-dot" aria-hidden="true" />
      </button>
    </header>

    <slot v-if="showOnboarding" name="onboarding" />

    <template v-else>
    <div class="sidebar-tools">
      <div class="bot-search">
        <Icon name="search" :size="14" />
        <input
          :value="search"
          type="search"
          placeholder="搜索 Bot 或群聊"
          aria-label="搜索 Bot 或群聊"
          @input="handleSearchInput"
        >
      </div>
      <GlobalRail :global-page="globalPage" :view="view" :token-usage-enabled="tokenUsageEnabled" @navigate="emit('navigate', $event)" />
      <div class="sidebar-mobile-hubs mobile-only">
        <button
          type="button"
          class="sidebar-hub-btn"
          :disabled="view === 'control'"
          @click="emit('navigate', 'files')"
        >
          <Icon name="folder" :size="16" /> 所有文件
        </button>
        <button
          type="button"
          class="sidebar-hub-btn"
          :disabled="view === 'control'"
          @click="emit('navigate', 'routines')"
        >
          <Icon name="clock" :size="16" /> 定时任务
        </button>
      </div>
    </div>

    <nav class="bot-list" aria-label="选择会话">
      <section class="sidebar-section" aria-label="Bot">
        <div class="sidebar-section-title">
          <span>Bot</span>
          <button
            class="new-bot"
            type="button"
            :aria-label="needsModelSetup ? '配置 API' : '新建 Bot'"
            :disabled="view === 'control' || locking"
            @click="emit('create')"
          >
            <Icon :name="needsModelSetup ? 'sparkle' : 'plus'" :size="16" />
            <span class="mobile-only">{{ needsModelSetup ? '配置 API' : '新建 Bot' }}</span>
          </button>
        </div>

        <button
          v-for="{ bot, activityState } in botRows"
          :key="bot.id"
          class="bot-row"
          type="button"
          aria-haspopup="menu"
          :aria-current="globalPage === 'chat' && activeMode === 'bot' && bot.id === activeBot ? 'true' : undefined"
          :title="`${bot.name} · ${botSnippet(bot)}`"
          :disabled="view === 'control' || locking"
          @click="handleRowClick($event, bot.id)"
          @contextmenu="onMenuOpen($event, getMenuItems(bot), bot.name, bot)"
          @keydown="onMenuKeyboard($event, getMenuItems(bot), bot.name, bot)"
          @pointerdown="onMenuPressStart($event, getMenuItems(bot), bot.name, bot)"
          @pointermove="onMenuMove"
          @pointerup="onMenuCancel"
          @pointercancel="onMenuCancel"
        >
          <BotAvatar :id="bot.id" :appearance="bot.appearance" :state="bot.task?.state" />
          <span class="bot-row-copy">
            <strong>{{ bot.name }}</strong>
            <span class="bot-snippet">{{ botSnippet(bot) }}</span>
          </span>
          <span class="bot-row-trailing">
            <Icon v-if="bot.pinned" class="bot-pin" name="pin" :size="10" />
            <span v-if="activityState" class="badge bot-activity-badge" :data-state="activityState">
              {{ botActivityLabel(activityState) }}
            </span>
            <Icon class="row-chevron" name="chevron" :size="14" />
          </span>
        </button>
      </section>

      <section class="sidebar-section" aria-label="群聊">
        <div class="sidebar-section-title">
          <span>群聊</span>
          <button
            class="new-bot"
            type="button"
            aria-label="新建群聊"
            :disabled="view === 'control' || locking || bots.length < 2"
            :title="bots.length < 2 ? '至少需要 2 个活跃 Bot 才能创建群聊' : '新建群聊'"
            @click="emit('create-group')"
          >
            <Icon name="plus" :size="16" /><span class="mobile-only">新建群聊</span>
          </button>
        </div>

        <button
          v-for="group in filteredGroups"
          :key="group.id"
          class="bot-row group-row"
          type="button"
          aria-haspopup="menu"
          :aria-current="globalPage === 'chat' && activeMode === 'group' && group.id === activeGroup ? 'true' : undefined"
          :title="groupSnippet(group)"
          :disabled="view === 'control' || locking"
          @click="handleGroupRowClick($event, group.id)"
          @contextmenu="onGroupMenuOpen?.($event, getGroupMenuItems(group), group.name, group)"
          @keydown="onGroupMenuKeyboard?.($event, getGroupMenuItems(group), group.name, group)"
          @pointerdown="onGroupMenuPressStart?.($event, getGroupMenuItems(group), group.name, group)"
          @pointermove="onMenuMove"
          @pointerup="onMenuCancel"
          @pointercancel="onMenuCancel"
        >
          <span class="group-row-avatar" aria-hidden="true">
            <Icon name="users" :size="17" />
          </span>
          <span class="bot-row-copy">
            <strong>{{ group.name }}</strong>
            <span class="bot-snippet">{{ groupSnippet(group) }}</span>
          </span>
          <Icon v-if="group.pinned" class="bot-pin" name="pin" :size="10" />
          <span v-else-if="isGroupRunning(group)" class="bot-activity-dot" />
          <Icon class="row-chevron" name="chevron" :size="14" />
        </button>
      </section>

      <div v-if="search.trim() && !filteredBots.length && !filteredGroups.length" class="sidebar-empty">
        <p>未找到匹配的 Bot 或群聊</p>
        <button class="text-button" type="button" @click="emit('update:search', '')">
          清除搜索
        </button>
      </div>
    </nav>
    </template>

    <footer class="sidebar-foot desktop-only" :title="syncError || (updated ? `${status} · ${updated}` : status)">
      <span class="sidebar-account-icon" aria-hidden="true">F</span>
      <span>管理员</span>
      <button
        class="icon-button"
        type="button"
        aria-label="账户操作"
        aria-haspopup="menu"
        :disabled="view === 'control'"
        @click="emit('account', $event)"
      >
        <Icon name="more" :size="16" />
      </button>
    </footer>
  </aside>
</template>
