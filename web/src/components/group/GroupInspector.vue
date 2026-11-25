<script setup lang="ts">
import BotAvatar from '@/components/bot/BotAvatar.vue'
import Icon from '@/components/common/Icon.vue'
import { BUSY_BOT_STATES } from '@/constants/taskStates'
import { formatTaskState } from '@/utils/format'
import type { Bot, ChatGroup } from '@/types'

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
  <section class="group-inspector" :aria-label="`${group.name} 群协作`">
    <div class="panel group-summary-card">
      <header class="section-header">
        <h3>群聊概览</h3>
        <button type="button" class="text-button" @click="emit('edit-group')">
          <Icon name="edit" :size="13" /> 编辑群聊
        </button>
      </header>
      <p v-if="group.topic" class="muted small preserve">{{ group.topic }}</p>
      <div class="group-summary-meta">
        <span class="badge">{{ group.mode === 'discuss' ? '自由互聊' : '仅 @ 触发' }}</span>
        <span v-if="group.active_run" class="badge" data-state="running">讨论中</span>
      </div>
      <div class="group-summary-actions">
        <button
          v-if="group.active_run"
          type="button"
          class="stop-task-btn"
          @click="emit('stop-run')"
        >
          <Icon name="stop" :size="13" /> 停止当前讨论
        </button>
        <button
          v-else
          type="button"
          @click="emit('continue-run')"
        >
          <Icon name="play" :size="13" /> 继续讨论
        </button>
      </div>
    </div>

    <div class="group-members-head">
      <h3>群成员与工作区（{{ group.members?.length ?? group.member_ids.length }}）</h3>
      <span class="muted small">各成员保留独立浏览器与文件</span>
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
            <small class="muted">{{ liveBot(member).role || '通用助手' }}</small>
            <small v-if="liveBot(member).model_id || defaultModelLabel" class="group-member-model">
              模型 · {{ liveBot(member).model_id || defaultModelLabel }}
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
            <Icon name="screen" :size="12" /> 画面
          </button>
          <button
            type="button"
            class="text-button"
            @click="emit('open-bot-workspace', member.id, 'files')"
          >
            <Icon name="folder" :size="12" /> 文件
          </button>
          <button
            type="button"
            class="text-button"
            @click="emit('select-member', member.id)"
          >
            单独对话 <Icon name="arrowRight" :size="12" />
          </button>
        </div>
      </li>
    </ul>
  </section>
</template>
