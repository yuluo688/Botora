<script setup lang="ts">
import { computed } from 'vue'
import ScreenshotAttachment from '@/components/chat/ScreenshotAttachment.vue'
import UserInputCard from '@/components/chat/UserInputCard.vue'
import VideoAttachment from '@/components/chat/VideoAttachment.vue'
import Icon from '@/components/common/Icon.vue'
import { formatLiveStatusLabel } from '@/utils/chatTurn'
import { formatFileSize, getFileBadgeInfo, isVideoFileName } from '@/utils/fileTypes'
import { formatCount, formatTaskState } from '@/utils/format'
import { isHttpUrl } from '@/utils/url'
import type { Bot, SessionInfo, Task, TaskDetail } from '@/types'

const props = withDefaults(
  defineProps<{
    task: TaskDetail | null
    bots: Bot[]
    session: SessionInfo
    locking: boolean
    message: string
    isNarrow?: boolean
    backLabel?: string
  }>(),
  {
    isNarrow: false,
    backLabel: '返回工作区',
  },
)

const emit = defineEmits<{
  back: []
  retry: []
  refresh: []
  action: [kind: 'takeover' | 'release' | 'cancel']
  task: [target: Partial<Task> & { id: string }]
  skillDraft: [taskId: string]
}>()

const canTakeover = computed(() =>
  Boolean(props.task?.allowed_actions?.includes('takeover')),
)

const reversedEvents = computed(() =>
  props.task ? props.task.recent_events.filter((event) => event.message?.trim()).reverse() : [],
)
const eventClock = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false,
})

const statusMessage = computed(() => {
  const task = props.task
  if (!task) return ''
  if (task.state !== 'running') return task.message
  const progress = reversedEvents.value.find(
    (event) => ['thinking', 'tool_step', 'tool_error'].includes(event.type),
  )
  return formatLiveStatusLabel(task.state, progress?.message || task.message)
})

function attachmentUrl(task: TaskDetail, position: number): string {
  const base = `/api/bots/${encodeURIComponent(task.bot_id)}/tasks/${encodeURIComponent(task.id)}`
  return position === 0 ? `${base}/attachment` : `${base}/attachments/${position}`
}

function formatEventTime(value: string): string {
  const time = new Date(value)
  return Number.isNaN(time.valueOf()) ? '' : eventClock.format(time)
}
</script>

<template>
  <div class="task-inspector">
    <button
      v-if="!isNarrow"
      class="quiet back"
      type="button"
      :disabled="locking"
      @click="emit('back')"
    >
      <Icon name="back" :size="16" /> {{ backLabel }}
    </button>

    <p v-if="!task && message" role="alert" class="error">
      {{ message }}
      <button type="button" @click="emit('retry')">重试</button>
    </p>
    <p v-else-if="!task" class="muted">正在读取任务…</p>

    <template v-else>
      <section class="panel detail">
        <span class="badge" :data-state="task.state">{{ formatTaskState(task) }}</span>
        <h1>{{ task.goal }}</h1>
        <p v-if="statusMessage" class="muted" :role="task.state === 'running' ? 'status' : undefined">
          {{ statusMessage }}
        </p>
        <p v-if="message" role="alert" class="error">{{ message }}</p>
        <footer>
          <button
            v-if="canTakeover"
            type="button"
            class="accent"
            :disabled="locking"
            @click="emit('action', 'takeover')"
          >
            {{
              task.state === 'manual'
                ? '重新认领控制权'
                : '接管页面'
            }}
          </button>
          <button
            v-if="task.allowed_actions.includes('release')"
            type="button"
            :disabled="locking"
            @click="emit('action', 'release')"
          >
            交还 Bot
          </button>
          <button
            v-if="task.allowed_actions.includes('cancel')"
            type="button"
            :disabled="locking"
            @click="emit('action', 'cancel')"
          >
            取消任务
          </button>
          <button
            v-if="task.can_draft_skill"
            type="button"
            :disabled="locking"
            @click="emit('skillDraft', task.id)"
          >
            <Icon name="file" :size="14" /> 保存为 Skill
          </button>
        </footer>
      </section>

      <UserInputCard
        v-if="(task.state === 'waiting_user' && task.pending_input) || task.input_receipt"
        :key="`${task.id}:${task.pending_input?.prompt_id || task.input_receipt?.prompt_id || ''}`"
        :task-id="task.id"
        :task-version="task.version"
        :prompt="task.state === 'waiting_user' ? task.pending_input : null"
        :receipt="task.input_receipt"
        :disabled="locking"
        @submitted="emit('refresh')"
      />

      <section v-if="task.token_usage && session.token_usage_enabled !== false" class="panel diagnostics">
        <h2>Token 用量</h2>
        <dl v-if="task.token_usage.reported_responses" class="task-usage">
          <div><dt>输入</dt><dd>{{ formatCount(task.token_usage.input_tokens) }}</dd></div>
          <div><dt>输出</dt><dd>{{ formatCount(task.token_usage.output_tokens) }}</dd></div>
          <div><dt>合计</dt><dd>{{ formatCount(task.token_usage.total_tokens) }}</dd></div>
        </dl>
        <p class="muted small">
          {{ formatCount(task.token_usage.responses) }} 次模型响应
          <template v-if="task.token_usage.responses > task.token_usage.reported_responses">
            · {{ formatCount(task.token_usage.responses - task.token_usage.reported_responses) }} 次未返回用量
          </template>
        </p>
      </section>

      <section v-if="task.reply || task.attachments?.length" class="panel diagnostics">
        <h2>Bot 回复</h2>
        <p v-if="task.reply" class="preserve digest">{{ task.reply }}</p>
        <ScreenshotAttachment
          v-if="task.screenshot"
          :screenshot="task.screenshot"
          :bot-id="task.bot_id"
          :task-id="task.id"
        />
        <template v-for="file in task.attachments" :key="file.position">
          <VideoAttachment
            v-if="isVideoFileName(file.name)"
            :name="file.name"
            :size="file.size"
            :url="attachmentUrl(task, file.position)"
          />
          <div
            v-else
            class="chat-artifact task-attachment"
          >
            <a :href="attachmentUrl(task, file.position)" :download="file.name">
              <Icon name="file" :size="16" />
              <span>
                <strong>{{ file.name }}</strong>
                <small>{{ getFileBadgeInfo(file).label }} · {{ formatFileSize(file.size) }}</small>
              </span>
              <Icon name="download" :size="16" />
            </a>
          </div>
        </template>
      </section>

      <section v-if="isHttpUrl(task.browse_artifact_url)" class="panel diagnostics">
        <h2>{{ task.browse_evidence ? '网页摘录' : '页面打开记录' }}</h2>
        <a
          class="digest"
          :href="task.browse_artifact_url"
          target="_blank"
          rel="noreferrer"
        >
          {{ task.browse_artifact_url }}
        </a>
        <p v-if="task.browse_evidence" class="muted small browse-evidence">
          核对摘录：{{ task.browse_evidence }}
        </p>
        <p v-else class="muted small">仅记录页面打开，未核对正文。</p>
      </section>

      <details v-if="reversedEvents.length" class="panel events" open>
        <summary>最近事件 <Icon name="chevron-down" :size="14" /></summary>
        <ol>
          <li v-for="event in reversedEvents" :key="event.id">
            <time :datetime="event.time">
              {{ formatEventTime(event.time) }}
            </time>
            <span>{{ event.message }}</span>
          </li>
        </ol>
      </details>
    </template>
  </div>
</template>
