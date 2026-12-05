<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import AppLogo from '@/components/common/AppLogo.vue'
import Icon from '@/components/common/Icon.vue'
import GroupAvatar from '@/components/group/GroupAvatar.vue'
import GlobalRail from './GlobalRail.vue'
import { useListReorder, type ReorderResult } from '@/composables/useListReorder'
import { formatSyncStatus } from '@/composables/useEventSync'
import { useLocale } from '@/composables/useLocale'
import { BUSY_BOT_STATES, getTaskStateLabel } from '@/constants/taskStates'
import { formatSidebarPreview } from '@/utils/format'
import type { Bot, ChatGroup, ContextMenuItem, TaskState } from '@/types'

const { t } = useLocale()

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
  'reorder-bots': [payload: ReorderResult]
  'reorder-groups': [payload: ReorderResult]
  navigate: [page: 'chat' | 'routines' | 'files' | 'usage']
  settings: []
  account: [event: MouseEvent]
}>()

const SIDEBAR_COLLAPSE_STORAGE_KEY = 'botora.sidebarCollapsed'

interface SidebarCollapsedState {
  bots: boolean
  groups: boolean
}

function readCollapsedState(): SidebarCollapsedState {
  if (typeof window === 'undefined') return { bots: false, groups: false }
  try {
    const raw = window.localStorage.getItem(SIDEBAR_COLLAPSE_STORAGE_KEY)
    if (!raw) return { bots: false, groups: false }
    const parsed = JSON.parse(raw) as Partial<SidebarCollapsedState> | null
    return {
      bots: Boolean(parsed?.bots),
      groups: Boolean(parsed?.groups),
    }
  } catch {
    return { bots: false, groups: false }
  }
}

function writeCollapsedState(state: SidebarCollapsedState): void {
  if (typeof window === 'undefined') return
  try {
    if (!state.bots && !state.groups) {
      window.localStorage.removeItem(SIDEBAR_COLLAPSE_STORAGE_KEY)
    } else {
      window.localStorage.setItem(SIDEBAR_COLLAPSE_STORAGE_KEY, JSON.stringify(state))
    }
  } catch {
    // Collapse state still works in memory when browser storage is unavailable.
  }
}

const listRef = ref<HTMLElement | null>(null)
const botSectionRef = ref<HTMLElement | null>(null)
const groupSectionRef = ref<HTMLElement | null>(null)
const botSectionListId = useId()
const groupSectionListId = useId()

const persistedCollapsed = readCollapsedState()
const collapsedState = ref<SidebarCollapsedState>(persistedCollapsed)
const searchCollapseOverride = ref<Record<keyof SidebarCollapsedState, boolean | null>>({
  bots: null,
  groups: null,
})

const hasSearch = computed(() => Boolean(props.search.trim()))

watch(
  () => props.search,
  () => {
    searchCollapseOverride.value = { bots: null, groups: null }
  },
)

const botRows = computed(() =>
  props.filteredBots.map((bot) => ({ bot, activityState: botActivityState(bot) })),
)

function resolveCollapsed(section: keyof SidebarCollapsedState, matchCount: number): boolean {
  if (hasSearch.value) {
    const override = searchCollapseOverride.value[section]
    if (override !== null) return override
    if (matchCount > 0) return false
  }
  return collapsedState.value[section]
}

const isBotsCollapsed = computed(() => resolveCollapsed('bots', botRows.value.length))
const isGroupsCollapsed = computed(() => resolveCollapsed('groups', props.filteredGroups.length))

const hasBusyBots = computed(() =>
  botRows.value.some(({ activityState }) => Boolean(activityState)),
)
const hasBusyGroups = computed(() =>
  props.filteredGroups.some((group) => isGroupRunning(group)),
)

function toggleSectionCollapsed(
  section: keyof SidebarCollapsedState,
  currentCollapsed: boolean,
): void {
  if (hasSearch.value) {
    searchCollapseOverride.value[section] = !currentCollapsed
    return
  }
  collapsedState.value[section] = !currentCollapsed
  writeCollapsedState(collapsedState.value)
}

const canReorderBots = computed(
  () =>
    !isBotsCollapsed.value &&
    !props.search.trim() &&
    botRows.value.length > 1 &&
    props.view !== 'control' &&
    !props.locking,
)
const canReorderGroups = computed(
  () =>
    !isGroupsCollapsed.value &&
    !props.search.trim() &&
    props.filteredGroups.length > 1 &&
    props.view !== 'control' &&
    !props.locking,
)
const pinnedBotCount = computed(() => botRows.value.filter(({ bot }) => bot.pinned).length)
const pinnedGroupCount = computed(() => props.filteredGroups.filter((group) => group.pinned).length)

const botReorder = useListReorder({
  items: () => props.filteredBots,
  enabled: () => canReorderBots.value,
  containerEl: () => listRef.value,
  sectionEl: () => botSectionRef.value,
  onCommit: (payload) => emit('reorder-bots', payload),
  onStart: () => props.onMenuCancel(),
})

const groupReorder = useListReorder({
  items: () => props.filteredGroups,
  enabled: () => canReorderGroups.value,
  containerEl: () => listRef.value,
  sectionEl: () => groupSectionRef.value,
  onCommit: (payload) => emit('reorder-groups', payload),
  onStart: () => props.onMenuCancel(),
})

const isAnyReordering = computed(() =>
  Boolean(botReorder.draggingId.value || groupReorder.draggingId.value),
)

function botActivityState(bot: Bot): TaskState | undefined {
  const state = bot.task?.state
  if (state && BUSY_BOT_STATES.has(state)) return state
  return bot.queued > 0 ? 'queued' : undefined
}

function botActivityLabel(state: TaskState): string {
  if (state === 'running') return t('sidebar.botWorking')
  if (state === 'manual') return t('sidebar.botManual')
  return getTaskStateLabel(state)
}

const isGroupRunning = (group: ChatGroup): boolean => group.active_run?.state === 'running'

function groupSnippet(group: ChatGroup): string {
  if (isGroupRunning(group)) {
    return t('sidebar.groupDiscussing')
  }
  const cleanPreview = formatSidebarPreview(group.preview)
  if (cleanPreview) return cleanPreview
  return t('sidebar.groupMembersCount', { count: group.member_ids.length })
}

function botSnippet(bot: Bot): string {
  const preview = formatSidebarPreview(bot.preview) || bot.role || t('sidebar.noMessages')
  return bot.queued > 0
    ? t('sidebar.queuedSnippet', { count: bot.queued, preview })
    : preview
}

function displaySyncStatus(value: string): string {
  if (value === '连接中' || value === '已连接' || value === '正在重连') {
    return formatSyncStatus(value)
  }
  return value
}

function handleRowClick(event: MouseEvent, id: string): void {
  if (botReorder.consumeClick()) {
    event.preventDefault()
    return
  }
  if (props.onMenuClick(event)) emit('select', id)
}

function handleGroupRowClick(event: MouseEvent, id: string): void {
  if (groupReorder.consumeClick()) {
    event.preventDefault()
    return
  }
  if (props.onMenuClick(event)) emit('select-group', id)
}

function isDragHandleTarget(target: EventTarget | null): boolean {
  return target instanceof Element && Boolean(target.closest('.drag-handle'))
}

function handleBotPointerDown(event: PointerEvent, bot: Bot): void {
  const viaHandle = isDragHandleTarget(event.target)
  if (!viaHandle) {
    props.onMenuPressStart(event, props.getMenuItems(bot), bot.name, bot)
  }
  botReorder.onPointerDown(event, bot.id, viaHandle)
}

function handleGroupPointerDown(event: PointerEvent, group: ChatGroup): void {
  const viaHandle = isDragHandleTarget(event.target)
  if (!viaHandle) {
    props.onGroupMenuPressStart?.(event, props.getGroupMenuItems(group), group.name, group)
  }
  groupReorder.onPointerDown(event, group.id, viaHandle)
}

function handleBotKeyDown(event: KeyboardEvent, bot: Bot, index: number): void {
  if (botReorder.onKeyDown(event, index)) return
  props.onMenuKeyboard(event, props.getMenuItems(bot), bot.name, bot)
}

function handleGroupKeyDown(event: KeyboardEvent, group: ChatGroup, index: number): void {
  if (groupReorder.onKeyDown(event, index)) return
  props.onGroupMenuKeyboard?.(event, props.getGroupMenuItems(group), group.name, group)
}

function handleSearchInput(event: Event): void {
  emit('update:search', (event.target as HTMLInputElement | null)?.value ?? '')
}
</script>

<template>
  <aside class="bot-sidebar" :aria-label="t('sidebar.listAria')">
    <header class="sidebar-head">
      <AppLogo class="sidebar-logo" :size="32" />
      <strong id="sidebar-title" tabindex="-1">Botora</strong>
      <button
        v-if="canManageSettings"
        class="icon-button sidebar-settings-btn desktop-only"
        type="button"
        :aria-label="t('sidebar.settings')"
        :title="updateReady ? t('sidebar.settingsUpdateReady') : updateAvailable ? t('sidebar.settingsUpdateAvailable') : t('sidebar.settings')"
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
          :placeholder="t('sidebar.searchPlaceholder')"
          :aria-label="t('sidebar.searchPlaceholder')"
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
          <Icon name="folder" :size="16" /> {{ t('sidebar.allFiles') }}
        </button>
        <button
          type="button"
          class="sidebar-hub-btn"
          :disabled="view === 'control'"
          @click="emit('navigate', 'routines')"
        >
          <Icon name="clock" :size="16" /> {{ t('sidebar.routines') }}
        </button>
      </div>
    </div>

    <nav ref="listRef" class="bot-list" :class="{ 'is-reordering': isAnyReordering }" :aria-label="t('sidebar.selectSessionAria')">
      <section
        ref="botSectionRef"
        class="sidebar-section"
        :class="{
          'is-reordering': Boolean(botReorder.draggingId.value),
          'is-collapsed': isBotsCollapsed,
        }"
        aria-label="Bot"
      >
        <div class="sidebar-section-title">
          <button
            class="sidebar-section-toggle"
            type="button"
            :aria-expanded="!isBotsCollapsed"
            :aria-controls="isBotsCollapsed ? undefined : botSectionListId"
            :aria-label="isBotsCollapsed ? t('sidebar.expandBots') : t('sidebar.collapseBots')"
            :title="isBotsCollapsed ? t('sidebar.expandBots') : t('sidebar.collapseBots')"
            @click="toggleSectionCollapsed('bots', isBotsCollapsed)"
          >
            <span class="sidebar-section-label">Bot</span>
            <span v-if="isBotsCollapsed && botRows.length > 0" class="sidebar-section-count">
              {{ botRows.length }}
            </span>
            <span v-if="isBotsCollapsed && hasBusyBots" class="bot-activity-dot" aria-hidden="true" />
            <Icon class="sidebar-section-chevron" name="chevron" :size="14" />
          </button>
          <button
            class="new-bot"
            type="button"
            :aria-label="needsModelSetup ? t('sidebar.configureApi') : t('sidebar.newBot')"
            :title="needsModelSetup ? t('sidebar.configureApi') : t('sidebar.newBot')"
            :disabled="view === 'control' || locking"
            @click="emit('create')"
          >
            <Icon :name="needsModelSetup ? 'sparkle' : 'plus'" :size="16" />
            <span class="mobile-only">{{ needsModelSetup ? t('sidebar.configureApi') : t('sidebar.newBot') }}</span>
          </button>
        </div>

        <div v-if="!isBotsCollapsed" :id="botSectionListId" class="sidebar-section-items">
          <button
            v-for="({ bot, activityState }, index) in botRows"
            :key="bot.id"
            class="bot-row"
            :class="{
              'is-drag-ready': canReorderBots,
              'is-dragging': botReorder.draggingId.value === bot.id,
            }"
            :style="botReorder.rowStyle(index, bot.id)"
            :data-reorder-id="bot.id"
            type="button"
            aria-haspopup="menu"
            :aria-current="globalPage === 'chat' && activeMode === 'bot' && bot.id === activeBot ? 'true' : undefined"
            :title="`${bot.name} · ${botSnippet(bot)}`"
            :disabled="view === 'control' || locking"
            @click="handleRowClick($event, bot.id)"
            @contextmenu="onMenuOpen($event, getMenuItems(bot), bot.name, bot)"
            @keydown="handleBotKeyDown($event, bot, index)"
            @pointerdown="handleBotPointerDown($event, bot)"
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
              <Icon v-if="botReorder.predictedPinned(bot, pinnedBotCount)" class="bot-pin" name="pin" :size="10" />
              <span v-if="activityState" class="badge bot-activity-badge" :data-state="activityState">
                {{ botActivityLabel(activityState) }}
              </span>
              <span v-if="canReorderBots" class="drag-handle" aria-hidden="true" :title="t('sidebar.dragSort')">
                <Icon name="drag" :size="12" />
              </span>
              <Icon class="row-chevron" name="chevron" :size="14" />
            </span>
          </button>
        </div>
      </section>

      <section
        ref="groupSectionRef"
        class="sidebar-section"
        :class="{
          'is-reordering': Boolean(groupReorder.draggingId.value),
          'is-collapsed': isGroupsCollapsed,
        }"
        :aria-label="t('sidebar.groupsSection')"
      >
        <div class="sidebar-section-title">
          <button
            class="sidebar-section-toggle"
            type="button"
            :aria-expanded="!isGroupsCollapsed"
            :aria-controls="isGroupsCollapsed ? undefined : groupSectionListId"
            :aria-label="isGroupsCollapsed ? t('sidebar.expandGroups') : t('sidebar.collapseGroups')"
            :title="isGroupsCollapsed ? t('sidebar.expandGroups') : t('sidebar.collapseGroups')"
            @click="toggleSectionCollapsed('groups', isGroupsCollapsed)"
          >
            <span class="sidebar-section-label">{{ t('sidebar.groupsSection') }}</span>
            <span v-if="isGroupsCollapsed && filteredGroups.length > 0" class="sidebar-section-count">
              {{ filteredGroups.length }}
            </span>
            <span v-if="isGroupsCollapsed && hasBusyGroups" class="bot-activity-dot" aria-hidden="true" />
            <Icon class="sidebar-section-chevron" name="chevron" :size="14" />
          </button>
          <button
            class="new-bot"
            type="button"
            :aria-label="t('sidebar.newGroup')"
            :disabled="view === 'control' || locking || bots.length < 2"
            :title="bots.length < 2 ? t('sidebar.needTwoBots') : t('sidebar.newGroup')"
            @click="emit('create-group')"
          >
            <Icon name="plus" :size="16" /><span class="mobile-only">{{ t('sidebar.newGroup') }}</span>
          </button>
        </div>

        <div v-if="!isGroupsCollapsed" :id="groupSectionListId" class="sidebar-section-items">
          <button
            v-for="(group, index) in filteredGroups"
            :key="group.id"
            class="bot-row group-row"
            :class="{
              'is-drag-ready': canReorderGroups,
              'is-dragging': groupReorder.draggingId.value === group.id,
            }"
            :style="groupReorder.rowStyle(index, group.id)"
            :data-reorder-id="group.id"
            type="button"
            aria-haspopup="menu"
            :aria-current="globalPage === 'chat' && activeMode === 'group' && group.id === activeGroup ? 'true' : undefined"
            :title="groupSnippet(group)"
            :disabled="view === 'control' || locking"
            @click="handleGroupRowClick($event, group.id)"
            @contextmenu="onGroupMenuOpen?.($event, getGroupMenuItems(group), group.name, group)"
            @keydown="handleGroupKeyDown($event, group, index)"
            @pointerdown="handleGroupPointerDown($event, group)"
            @pointermove="onMenuMove"
            @pointerup="onMenuCancel"
            @pointercancel="onMenuCancel"
          >
            <GroupAvatar :avatar-image-id="group.avatar_image_id" mode="icon" :icon-size="17" />
            <span class="bot-row-copy">
              <strong>{{ group.name }}</strong>
              <span class="bot-snippet">{{ groupSnippet(group) }}</span>
            </span>
            <span class="bot-row-trailing">
              <Icon v-if="groupReorder.predictedPinned(group, pinnedGroupCount)" class="bot-pin" name="pin" :size="10" />
              <span v-else-if="isGroupRunning(group)" class="bot-activity-dot" />
              <span v-if="canReorderGroups" class="drag-handle" aria-hidden="true" :title="t('sidebar.dragSort')">
                <Icon name="drag" :size="12" />
              </span>
              <Icon class="row-chevron" name="chevron" :size="14" />
            </span>
          </button>
        </div>
      </section>

      <div v-if="search.trim() && !filteredBots.length && !filteredGroups.length" class="sidebar-empty">
        <p>{{ t('sidebar.noMatches') }}</p>
        <button class="text-button" type="button" @click="emit('update:search', '')">
          {{ t('sidebar.clearSearch') }}
        </button>
      </div>
    </nav>
    </template>

    <footer class="sidebar-foot desktop-only" :title="syncError || (updated ? `${displaySyncStatus(status)} · ${updated}` : displaySyncStatus(status))">
      <span class="sidebar-account-icon" aria-hidden="true">F</span>
      <span>{{ t('common.admin') }}</span>
      <button
        class="icon-button"
        type="button"
        :aria-label="t('sidebar.accountActions')"
        aria-haspopup="menu"
        :disabled="view === 'control'"
        @click="emit('account', $event)"
      >
        <Icon name="more" :size="16" />
      </button>
    </footer>
  </aside>
</template>
