<script setup lang="ts">
import { computed } from 'vue'
import ScreenshotAttachment from '@/components/chat/ScreenshotAttachment.vue'
import Icon from '@/components/common/Icon.vue'
import { formatCount, formatTaskState, releaseButtonLabel } from '@/utils/format'
import { isHttpsUrl } from '@/utils/url'
import LessonReplay from './LessonReplay.vue'
import TaskTools from './TaskTools.vue'
import type { Bot, SessionInfo, Task, TaskDetail } from '@/types'

const props = withDefaults(
  defineProps<{
    task: TaskDetail | null
    bots: Bot[]
    session: SessionInfo
    locking: boolean
    message: string
    loginRead?: string
  }>(),
  {
    loginRead: '',
  },
)

const emit = defineEmits<{
  back: []
  retry: []
  action: [kind: 'takeover' | 'release' | 'cancel']
  task: [target: Partial<Task> & { id: string }]
}>()

const canTakeover = computed(() =>
  Boolean(props.task?.allowed_actions?.includes('takeover')),
)

const reversedEvents = computed(() =>
  props.task ? [...props.task.recent_events].reverse() : [],
)
</script>

<template>
  <div class="task-inspector">
    <button
      class="quiet back"
      type="button"
      :disabled="locking"
      @click="emit('back')"
    >
      <Icon name="back" :size="16" /> 返回工作区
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
        <p class="muted">{{ task.message }}</p>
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
                : task.kind === 'desktop'
                  ? '接管编辑器'
                  : '接管页面'
            }}
          </button>
          <button
            v-if="!loginRead && task.allowed_actions.includes('release')"
            type="button"
            :disabled="locking"
            @click="emit('action', 'release')"
          >
            {{ releaseButtonLabel(task) }}
          </button>
          <button
            v-if="task.allowed_actions.includes('cancel')"
            type="button"
            :disabled="locking"
            @click="emit('action', 'cancel')"
          >
            取消任务
          </button>
        </footer>
      </section>

      <section v-if="task.token_usage" class="panel diagnostics">
        <h2>Token 用量</h2>
        <p v-if="task.token_usage.reported_responses" class="muted">
          输入 {{ formatCount(task.token_usage.input_tokens) }} ·
          输出 {{ formatCount(task.token_usage.output_tokens) }} ·
          合计 {{ formatCount(task.token_usage.total_tokens) }}
        </p>
        <p class="muted small">
          {{ formatCount(task.token_usage.responses) }} 次模型响应
          <template v-if="task.token_usage.responses > task.token_usage.reported_responses">
            · {{ formatCount(task.token_usage.responses - task.token_usage.reported_responses) }} 次未返回用量
          </template>
        </p>
      </section>

      <section v-if="task.reply" class="panel diagnostics">
        <h2>{{ task.authorized_source_url ? '本次授权的只读交付' : 'Bot 回复' }}</h2>
        <p class="preserve digest">{{ task.reply }}</p>
        <a
          v-if="isHttpsUrl(task.authorized_source_url)"
          :href="task.authorized_source_url"
          target="_blank"
          rel="noreferrer"
        >
          打开原网页 ↗
        </a>
        <ScreenshotAttachment
          v-if="task.screenshot"
          :screenshot="task.screenshot"
          :bot-id="task.bot_id"
          :task-id="task.id"
        />
      </section>

      <section v-if="isHttpsUrl(task.browse_artifact_url)" class="panel diagnostics">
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

      <section v-if="task.work_patch" class="panel diagnostics">
        <h2>工作区补丁</h2>
        <p class="muted">{{ task.work_patch.path }} · 未修改源文件、未运行测试</p>
        <template v-if="task.work_patch.diff">
          <p class="digest">
            原文件 SHA-256：<code>{{ task.work_patch.input_sha256 }}</code>
          </p>
          <a :href="`/api/tasks/${task.id}/patch`" download>下载补丁</a>
          <pre class="patch-preview">{{ task.work_patch.diff }}</pre>
        </template>
      </section>

      <TaskTools
        v-if="
          task.state === 'succeeded' &&
          !task.authorized_read &&
          ['chat', 'chat_browse'].includes(task.kind)
        "
        :key="task.id"
        :task="task"
        :session="session"
        :bots="bots"
        @task="emit('task', $event)"
      />

      <LessonReplay
        v-if="task.lesson"
        :key="`lesson-${task.id}`"
        :task="task"
        :enabled="session.chat_open"
        @task="emit('task', $event)"
      />

      <section v-if="task.note_sha256" class="panel diagnostics">
        <h2>隔离编辑器产物</h2>
        <a :href="`/api/tasks/${task.id}/note`" download>下载编辑后的文本</a>
        <p class="digest">
          SHA-256：<code>{{ task.note_sha256 }}</code>
        </p>
      </section>

      <details class="panel events">
        <summary>最近事件</summary>
        <ol>
          <li v-for="event in reversedEvents" :key="event.id">
            <time>{{ new Date(event.time).toLocaleTimeString('zh-CN') }}</time>
            <span>{{ event.message }}</span>
          </li>
        </ol>
      </details>
    </template>
  </div>
</template>
