<script setup lang="ts">
import BotAvatar from '@/components/bot/BotAvatar.vue'
import Icon from '@/components/common/Icon.vue'
import GroupAvatar from './GroupAvatar.vue'
import { BUSY_BOT_STATES } from '@/constants/taskStates'
import { useLocale } from '@/composables/useLocale'
import { formatTaskState } from '@/utils/format'
import type { Bot, ChatGroup } from '@/types'

const { t } = useLocale()

const props = withDefaults(
  defineProps<{
    group: ChatGroup
    bots: Bot[]
    selectedMemberId: string
    defaultModelLabel?: string
  }>(),
  {
    defaultModelLabel: '',
  },
)

const emit = defineEmits<{
  'select-member': [botId: string]
  'open-bot-workspace': [botId: string, tab: 'screen' | 'files']
  'edit-group': []
  'stop-run': []
  'continue-run': []
}>()

function liveBot(member: Bot): Bot {
  return props.bots.find((b) => b.id === member.id) ?? member
}

function isBusy(bot: Bot): boolean {
  return (bot.queued ?? 0) > 0 || BUSY_BOT_STATES.has(bot.task?.state ?? '')
}
</script>

<template>
  <section class="group-inspector" :aria-label="t('groupInspector.ariaLabel', { name: group.name })">
    <div class="panel group-summary-card">
      <header class="section-header">
        <div class="group-summary-meta">
          <GroupAvatar v-if="group.avatar_image_id" :avatar-image-id="group.avatar_image_id" class="group-inspector-avatar" />
          <span>{{ group.mode === 'discuss' ? t('groupForm.mode.discussTrigger') : t('groupForm.mode.mentionTrigger') }}</span>
          <span v-if="group.active_run" class="badge" data-state="running">{{ t('group.discussing') }}</span>
        </div>
        <button type="button" class="text-button" @click="emit('edit-group')">
          <Icon name="edit" :size="14" /> {{ t('groupInspector.edit') }}
        </button>
      </header>
      <p v-if="group.topic" class="muted small preserve">{{ group.topic }}</p>
      <div class="group-summary-actions">
        <button
          v-if="group.active_run"
          type="button"
          class="stop-task-btn"
          @click="emit('stop-run')"
        >
          <Icon name="stop" :size="13" /> {{ t('groupInspector.stopDiscussion') }}
        </button>
        <button
          v-else
          type="button"
          @click="emit('continue-run')"
        >
          <Icon name="play" :size="13" /> {{ t('groupInspector.resumeDiscussion') }}
        </button>
      </div>
    </div>

    <div class="group-members-head">
      <h3>{{ t('groupInspector.members') }}</h3>
    </div>

    <ul class="group-member-list">
      <li
        v-for="member in group.members ?? []"
        :key="member.id"
        class="group-member-card"
        :class="{ active: member.id === selectedMemberId }"
      >
        <div class="group-member-top">
          <BotAvatar
            :id="member.id"
            :appearance="liveBot(member).appearance"
            :state="liveBot(member).task?.state"
          />
          <div class="group-member-info">
            <strong>{{ liveBot(member).name }}</strong>
            <small v-if="liveBot(member).role" class="muted">{{ liveBot(member).role }}</small>
            <small v-if="liveBot(member).model_id || defaultModelLabel" class="group-member-model">
              {{ liveBot(member).model_id || defaultModelLabel }}
            </small>
          </div>
          <span
            v-if="isBusy(liveBot(member))"
            class="badge"
            :data-state="liveBot(member).task?.state || 'queued'"
          >
            {{ formatTaskState(liveBot(member).task) }}
          </span>
        </div>
        <div class="group-member-actions">
          <button
            type="button"
            class="text-button"
            @click="emit('open-bot-workspace', member.id, 'screen')"
          >
            <Icon name="screen" :size="12" /> {{ t('groupInspector.screen') }}
          </button>
          <button
            type="button"
            class="text-button"
            @click="emit('open-bot-workspace', member.id, 'files')"
          >
            <Icon name="folder" :size="12" /> {{ t('groupInspector.files') }}
          </button>
          <button
            type="button"
            class="text-button"
            @click="emit('select-member', member.id)"
          >
            <Icon name="chat" :size="12" /> {{ t('groupInspector.directChat') }}
          </button>
        </div>
      </li>
    </ul>
  </section>
</template>
