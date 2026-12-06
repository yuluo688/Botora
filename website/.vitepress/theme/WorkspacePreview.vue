<script setup lang="ts">
import { useData } from 'vitepress'
import { computed, defineAsyncComponent, onBeforeMount, reactive, ref, watch } from 'vue'
import { continueGroupRun, sendChatMessage, sendGroupMessage } from '@/api'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import BotModelControl from '@/components/chat/BotModelControl.vue'
import ChatPanel from '@/components/chat/ChatPanel.vue'
import GroupChatPanel from '@/components/chat/GroupChatPanel.vue'
import Icon from '@/components/common/Icon.vue'
import ToastNotification from '@/components/common/ToastNotification.vue'
import GlobalFilesView from '@/components/global/GlobalFilesView.vue'
import GlobalRoutinesView from '@/components/global/GlobalRoutinesView.vue'
import GroupAvatar from '@/components/group/GroupAvatar.vue'
import GroupFormDialog from '@/components/group/GroupFormDialog.vue'
import GroupInspector from '@/components/group/GroupInspector.vue'
import BotSidebar from '@/components/layout/BotSidebar.vue'
import MobileNav from '@/components/layout/MobileNav.vue'
import ScreenPreview from '@/components/workspace/ScreenPreview.vue'
import WorkspaceFiles from '@/components/workspace/WorkspaceFiles.vue'
import { setLocalePreference, useLocale } from '@/composables/useLocale'
import { useMediaQuery } from '@/composables/useMediaQuery'
import { setThemePreference } from '@/composables/useTheme'
import { useToast } from '@/composables/useToast'
import type { ChatGroup, MessageQuote, MessageSubmissionState, ReasoningEffort, ReorderPayload, WorkspaceDraft } from '@/types'
import { formatErrorMessage, formatTaskState } from '@/utils/format'
import { buildModelSelectOptions } from '@/utils/settings'
import base from '@/styles/base.css?inline'
import layout from '@/styles/layout.css?inline'
import chat from '@/styles/chat.css?inline'
import inspector from '@/styles/inspector.css?inline'
import dialogs from '@/styles/dialogs.css?inline'
import avatarMotion from '@/styles/avatar-motion.css?inline'
import responsive from '@/styles/responsive.css?inline'
import { openPreview } from './previewApi'

const ApplicationSettings = defineAsyncComponent(() => import('@/components/settings/ApplicationSettings.vue'))
const { isDark, lang } = useData()
const { t } = useLocale()
const notifications = useToast()
const english = lang.value !== 'zh-CN'
onBeforeMount(() => setLocalePreference(english ? 'en' : 'zh-CN'))
watch(isDark, dark => setThemePreference(dark ? 'dark' : 'light'), { immediate: true })

const productStyles = [base, layout, chat, inspector, dialogs, avatarMotion, responsive].join('\n')
const preview = openPreview(english)
const activeBot = ref(preview.bots[0].id)
const bot = computed(() => preview.bots.find(item => item.id === activeBot.value)!)
const activeGroup = ref('')
const groupConversation = computed(() => preview.groupConversations[activeGroup.value])
const group = computed(() => groupConversation.value?.group)
const search = ref('')
const searchTerm = computed(() => search.value.trim().toLowerCase())
const filteredBots = computed(() => preview.bots.filter(item => item.name.toLowerCase().includes(searchTerm.value)))
const filteredGroups = computed(() => preview.groups.filter(item =>
  item.name.toLowerCase().includes(searchTerm.value) || item.topic.toLowerCase().includes(searchTerm.value)
))
const page = ref<'chat' | 'routines' | 'files'>('chat')
const isNarrow = useMediaQuery('(max-width: 850px)')
const mobilePane = ref<'list' | 'chat' | 'inspector'>('chat')
const settingsOpen = ref(false)
const settingsDialog = ref<InstanceType<typeof ApplicationSettings> | null>(null)
const settingsPage = computed(() => settingsOpen.value && isNarrow.value)
const globalPage = computed(() => settingsPage.value ? 'settings' : page.value)
const showMobileNav = computed(() => isNarrow.value && (settingsPage.value
  ? !settingsDialog.value?.isSubpage
  : page.value === 'chat' && mobilePane.value === 'list'
))
const inspectorOpen = ref(false)
const workspaceMemberId = ref('')
const workspaceTab = ref<'files' | 'screen'>('files')
const workspaceBot = computed(() => preview.bots.find(item => item.id === workspaceMemberId.value) ?? bot.value)
const drafts = reactive<Record<string, string>>({})
const fileDrafts = reactive<Record<string, WorkspaceDraft>>({})
const submissions = reactive<Record<string, MessageSubmissionState>>({})
const groupDialog = ref<InstanceType<typeof GroupFormDialog> | null>(null)
const groupEditing = ref<ChatGroup>()
const groupForm = reactive({ name: '', topic: '', mode: 'discuss' as 'discuss' | 'mention', memberIds: [] as string[] })
const defaultModel = computed(() => {
  const settings = preview.appSettings.settings
  const model = settings.providers?.find(provider => provider.id === settings.default_provider_id)
    ?.models.find(item => item.id === settings.default_model_id)
  return model?.display_name || model?.id || t('common.default')
})
const models = computed(() => buildModelSelectOptions(
  preview.appSettings.settings.providers ?? [], '', t('modelCatalog.globalDefault'), defaultModel.value
))
const selectedModel = computed(() => models.value.find(option =>
  option.value === `${bot.value.model_provider_id}\0${bot.value.model_id}`
)?.value ?? '')
const capabilities = preview.appSettings.session
let submissionId = 0

function showUnavailable() {
  notifications.showToast(preview.unavailable)
}

function menuItems() {
  return []
}

function ignoreMenuEvent() {
  return false
}

function reorderItems(items: Array<{ id: string; pinned?: boolean }>, { ids, pinned }: ReorderPayload) {
  const order = new Map(ids.map((id, index) => [id, index]))
  items.sort((a, b) => (order.get(a.id) ?? ids.length) - (order.get(b.id) ?? ids.length))
  for (const item of items) {
    if (pinned?.[item.id] !== undefined) item.pinned = pinned[item.id]
  }
}

function openConversation() {
  page.value = 'chat'
  mobilePane.value = 'chat'
  inspectorOpen.value = false
}

function selectBot(id: string) {
  activeBot.value = id
  activeGroup.value = ''
  openConversation()
}

function selectGroup(id: string) {
  activeGroup.value = id
  openConversation()
}

function changeModel(value: string) {
  const [providerId, modelId] = value.split('\0')
  bot.value.model_provider_id = providerId
  bot.value.model_id = modelId ?? ''
}

function bringPreviewIntoView() {
  window.frameElement?.scrollIntoView({ block: 'center' })
}

function openSettings() {
  if (settingsOpen.value) return
  bringPreviewIntoView()
  settingsOpen.value = true
}

function returnToConversationList() {
  const showList = () => {
    settingsOpen.value = false
    navigate('chat')
  }
  if (settingsPage.value && settingsDialog.value) settingsDialog.value.requestLeave(showList)
  else showList()
}

function showGroupDialog(editing?: ChatGroup) {
  groupEditing.value = editing
  groupForm.name = editing?.name ?? ''
  groupForm.topic = editing?.topic ?? ''
  groupForm.mode = editing?.mode === 'mention' ? 'mention' : 'discuss'
  groupForm.memberIds = [...(editing?.member_ids ?? preview.bots.map(item => item.id))]
  bringPreviewIntoView()
  groupDialog.value?.showModal()
}

function saveGroup() {
  const fields = {
    name: groupForm.name.trim(), topic: groupForm.topic.trim(), mode: groupForm.mode,
    member_ids: groupForm.memberIds, members: preview.bots.filter(item => groupForm.memberIds.includes(item.id))
  }
  if (groupEditing.value) {
    Object.assign(groupEditing.value, fields)
  } else {
    const id = 'demo-group-' + preview.nextTurn()
    const saved: ChatGroup = { id, pinned: false, max_rounds: 0, ...fields }
    preview.groups.push(saved)
    preview.groupConversations[id] = { id, group: saved, messages: [] }
    search.value = ''
    selectGroup(id)
  }
  groupDialog.value?.close()
}

function navigate(destination: 'chat' | 'routines' | 'files' | 'usage') {
  if (destination === 'usage') {
    showUnavailable()
    return
  }

  page.value = destination
  mobilePane.value = destination === 'chat' && isNarrow.value ? 'list' : 'chat'
  inspectorOpen.value = false
}

function closeWorkspace() {
  inspectorOpen.value = false
  mobilePane.value = 'chat'
}

function toggleWorkspace() {
  if (inspectorOpen.value) {
    closeWorkspace()
    return
  }
  workspaceMemberId.value = ''
  workspaceTab.value = 'files'
  inspectorOpen.value = true
  if (isNarrow.value) mobilePane.value = 'inspector'
}

function openMemberWorkspace(id: string, tab: 'files' | 'screen') {
  workspaceMemberId.value = id
  workspaceTab.value = tab
}

async function sendMessage(value: string, quote?: MessageQuote) {
  const id = activeBot.value
  const text = value.trim()
  if (!text || submissions[id]?.busy) return

  submissions[id] = { accepted: '', busy: true }
  try {
    const task = await sendChatMessage(id, {
      text, quote, client_request_id: 'preview-' + ++submissionId
    })
    if (drafts[id] === value) drafts[id] = ''
    submissions[id] = { accepted: task.id }
  } catch (error) {
    submissions[id] = { accepted: '' }
    notifications.showToast(formatErrorMessage(error))
  }
}

async function sendGroup({ mentions, quote }: { mentions: string[]; quote?: MessageQuote }) {
  const id = activeGroup.value
  const draft = drafts[id] ?? ''
  const text = draft.trim()
  if (!text || submissions[id]?.busy) return

  submissions[id] = { accepted: '', busy: true }
  try {
    const { message } = await sendGroupMessage(id, { text, mentions, quote, client_request_id: 'preview-' + ++submissionId })
    if (drafts[id] === draft) drafts[id] = ''
    submissions[id] = { accepted: String(message.id) }
  } catch (error) {
    submissions[id] = { accepted: '' }
    notifications.showToast(formatErrorMessage(error))
  }
}

async function continueDiscussion() {
  try {
    await continueGroupRun(activeGroup.value)
  } catch (error) {
    notifications.showToast(formatErrorMessage(error))
  }
}

function prepareDownload(event: MouseEvent) {
  if (!(event.target instanceof Element)) return
  const anchor = event.target.closest<HTMLAnchorElement>('a[href^="/api/"]')
  if (!anchor) return

  const url = new URL(anchor.href)
  const botId = url.pathname.split('/')[3]
  const file = preview.files.find(entry => entry.botId === botId && entry.path === url.searchParams.get('path'))
  if (file && url.pathname.endsWith('/files/download')) {
    anchor.href = file.downloadUrl
    anchor.download = file.name
    return
  }

  event.preventDefault()
  showUnavailable()
}
</script>

<template>
  <component :is="'style'" v-html="productStyles" />
  <div
    class="workspace"
    :class="{
      'inspector-closed': !inspectorOpen,
      'workspace-hub-mode': globalPage !== 'chat',
      'workspace-group': group,
      'workspace-settings-page': settingsPage,
      'has-mobile-nav': showMobileNav
    }"
    :data-mobile="mobilePane"
    @click.capture="prepareDownload"
    @auxclick.capture="prepareDownload"
    @contextmenu.capture="prepareDownload"
  >
    <BotSidebar
      :bots="preview.bots"
      :filtered-bots="filteredBots"
      :groups="preview.groups"
      :filtered-groups="filteredGroups"
      :active-bot="group ? '' : bot.id"
      :active-group="activeGroup"
      :active-mode="group ? 'group' : 'bot'"
      v-model:search="search"
      :global-page="globalPage"
      can-manage-settings
      :token-usage-enabled="false"
      view="dashboard"
      :locking="false"
      status=""
      sync-error=""
      updated=""
      :get-menu-items="menuItems"
      :on-menu-open="showUnavailable"
      :on-menu-keyboard="ignoreMenuEvent"
      :on-menu-press-start="ignoreMenuEvent"
      :on-menu-move="ignoreMenuEvent"
      :on-menu-cancel="ignoreMenuEvent"
      :on-menu-click="() => true"
      @select="selectBot"
      @select-group="selectGroup"
      @navigate="navigate"
      @reorder-bots="reorderItems(preview.bots, $event)"
      @reorder-groups="reorderItems(preview.groups, $event)"
      @create="showUnavailable"
      @create-group="showGroupDialog()"
      @settings="openSettings"
      @account="showUnavailable"
    />

    <main class="chat-pane">
      <GlobalRoutinesView
        v-if="page === 'routines'"
        :bots="preview.bots"
        @back="navigate('chat')"
        @open-bot="selectBot"
        @task="showUnavailable"
      />
      <GlobalFilesView v-else-if="page === 'files'" :bots="preview.bots" @back="navigate('chat')" />
      <template v-else>
        <header class="chat-head" :class="{ 'group-chat-head': group }">
          <button class="icon-button mobile-only" type="button" :aria-label="t('app.backToBotList')" @click="navigate('chat')">
            <Icon name="back" />
          </button>
          <template v-if="group">
            <GroupAvatar class="head-group-glyph" />
            <GroupAvatar class="head-group-avatars desktop-only" :members="group.members" mode="stack" />
            <div class="chat-heading">
              <h1 id="chat-title" tabindex="-1">{{ group.name }}</h1>
              <span class="chat-context">{{ t('sidebar.groupMembersCount', { count: group.member_ids.length }) }}</span>
            </div>
          </template>
          <template v-else>
            <BotAvatar :id="bot.id" :appearance="bot.appearance" />
            <div class="chat-heading">
              <h1 id="chat-title" tabindex="-1">{{ bot.name }}</h1>
              <div class="bot-model-controls">
                <BotModelControl
                  id="header-model-control"
                  :options="models"
                  :model-value="selectedModel"
                  :effort="bot.reasoning_effort"
                  @change-model="changeModel"
                  @change-effort="bot.reasoning_effort = $event as ReasoningEffort"
                  @open-settings="openSettings"
                />
              </div>
              <span class="chat-context">{{ t('app.botChat') }}</span>
            </div>
          </template>
          <div class="chat-head-actions">
            <button
              class="header-inspector"
              type="button"
              :aria-label="t(group ? 'app.groupWorkspaceAria' : 'app.botWorkspace')"
              :aria-expanded="inspectorOpen"
              aria-controls="bot-inspector"
              @click="toggleWorkspace"
            >
              <Icon name="panel" :size="17" /><span>{{ t(group ? 'app.groupCollab' : 'app.workspaceLabel') }}</span>
            </button>
            <button
              v-if="group" class="icon-button" type="button" :aria-label="t('app.menu.editGroupMembersTopic')"
              @click="showGroupDialog(group)"
            >
              <Icon name="edit" :size="16" />
            </button>
            <button v-else class="icon-button" type="button" :aria-label="t('app.botMoreActions')" @click="showUnavailable">
              <Icon name="more" :size="16" />
            </button>
          </div>
        </header>

        <GroupChatPanel
          v-if="group"
          :key="group.id"
          :group="group"
          :bots="preview.bots"
          :conversation="groupConversation"
          :draft="drafts[group.id] ?? ''"
          :submission="submissions[group.id]"
          :session="capabilities"
          :task-state="formatTaskState"
          :visible="mobilePane === 'chat'"
          @update:draft="drafts[group.id] = $event"
          @send="sendGroup"
          @edit-group="showGroupDialog(group)"
          @settings="openSettings"
        />
        <ChatPanel
          v-else
          :key="bot.id"
          :bot="bot"
          :bots="preview.bots"
          :conversation="preview.conversations[bot.id]"
          :draft="drafts[bot.id] ?? ''"
          :submission="submissions[bot.id]"
          :session="capabilities"
          :task-state="formatTaskState"
          :visible="mobilePane === 'chat'"
          @update:draft="drafts[bot.id] = $event"
          @send="sendMessage(drafts[bot.id] ?? '', $event.quote)"
          @resend="sendMessage"
          @settings="openSettings"
          @takeover="showUnavailable"
          @skill-draft="showUnavailable"
          @task="showUnavailable"
        />
      </template>
    </main>

    <aside v-if="inspectorOpen" id="bot-inspector" class="inspector" :aria-label="t(group ? 'app.groupWorkspaceAria' : 'app.botWorkspace')">
      <header class="inspector-head">
        <button class="icon-button mobile-only" type="button" :aria-label="t('app.backToChat')" @click="closeWorkspace">
          <Icon name="back" />
        </button>
        <div class="inspector-heading">
          <h2>{{ group && !workspaceMemberId ? t('app.groupCollab') : t('app.workspaceLabel') }}</h2>
        </div>
        <button class="icon-button desktop-only" type="button" :aria-label="t('app.collapseWorkspace')" @click="closeWorkspace">
          <Icon name="close" />
        </button>
      </header>
      <nav v-if="!group || workspaceMemberId" class="inspector-tabs" :aria-label="t('app.workspaceSectionsAria')">
        <button v-if="group" type="button" :aria-label="t('app.backToGroupCollab')" @click="workspaceMemberId = ''">
          <Icon name="users" :size="16" />{{ t('app.groupCollab') }}
        </button>
        <button type="button" data-tab="screen" :aria-pressed="workspaceTab === 'screen'" @click="workspaceTab = 'screen'">
          <Icon name="screen" :size="16" />{{ t('app.tabScreen') }}
        </button>
        <button type="button" data-tab="files" :aria-pressed="workspaceTab === 'files'" @click="workspaceTab = 'files'">
          <Icon name="folder" :size="16" />{{ t('app.tabFiles') }}
        </button>
      </nav>
      <div class="inspector-content">
        <GroupInspector
          v-if="group && !workspaceMemberId"
          :group="group"
          :bots="preview.bots"
          selected-member-id=""
          :default-model-label="defaultModel"
          @select-member="selectBot"
          @open-bot-workspace="openMemberWorkspace"
          @edit-group="showGroupDialog(group)"
          @continue-run="continueDiscussion"
        />
        <WorkspaceFiles v-else-if="workspaceTab === 'files'" :bot="workspaceBot" :session="capabilities" :drafts="fileDrafts" active />
        <ScreenPreview v-else :bot="workspaceBot" @takeover="showUnavailable" />
      </div>
    </aside>

    <GroupFormDialog
      ref="groupDialog"
      v-model:name="groupForm.name"
      v-model:topic="groupForm.topic"
      v-model:mode="groupForm.mode"
      v-model:member-ids="groupForm.memberIds"
      :bots="preview.bots"
      :editing="Boolean(groupEditing)"
      :saving="false"
      error=""
      @save="saveGroup"
    />
    <MobileNav
      v-if="showMobileNav"
      :mobile-pane="mobilePane"
      :global-page="globalPage"
      :session="capabilities"
      view="dashboard"
      @update:mobile-pane="returnToConversationList"
      @settings="openSettings"
    />
    <ApplicationSettings
      v-if="settingsOpen"
      ref="settingsDialog"
      :session="capabilities"
      :page="settingsPage"
      :can-return="mobilePane !== 'list'"
      @close="settingsOpen = false"
    />
    <ToastNotification :message="notifications.toast.value" />
  </div>
</template>

<style scoped>
.workspace {
  font-size: 14px;
}
</style>
