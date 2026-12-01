<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import {
  deleteBotRoutine,
  listBotRoutines,
  toggleBotRoutine,
} from '@/api'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/common/Icon.vue'
import RoutineHistoryDialog from './RoutineHistoryDialog.vue'
import { formatErrorMessage } from '@/utils/format'
import {
  routineExpired,
  routineNeedsAddress,
  routineScheduleLabel,
  routineStatus,
} from '@/utils/routines'
import type { Bot, Routine } from '@/types'

const props = defineProps<{
  bot: Bot
  revision?: number
}>()

const emit = defineEmits<{
  task: [target: { id: string; bot_id?: string }]
}>()

const items = ref<Routine[]>([])
const ready = ref(false)
const busy = ref(false)
const error = ref('')
const deleteTarget = ref<Routine | null>(null)
const historyTarget = ref<Routine | null>(null)
const deleteError = ref('')
let listRequest = 0

async function run(fn: () => Promise<void>): Promise<void> {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await fn()
  } catch (err) {
    error.value = formatErrorMessage(err)
  } finally {
    busy.value = false
  }
}

async function load(): Promise<void> {
  const request = ++listRequest
  try {
    const result = await listBotRoutines(props.bot.id)
    if (request === listRequest) {
      items.value = result
      ready.value = true
    }
  } catch (err) {
    if (request === listRequest) throw err
  }
}

async function toggle(item: Routine): Promise<void> {
  await toggleBotRoutine(props.bot.id, item.id, !item.enabled)
  await load()
}

async function confirmRemove(): Promise<void> {
  const item = deleteTarget.value
  if (!item || busy.value) return
  busy.value = true
  deleteError.value = ''
  try {
    await deleteBotRoutine(props.bot.id, item.id)
    items.value = items.value.filter(({ id }) => id !== item.id)
    deleteTarget.value = null
    await load().catch((err) => { error.value = formatErrorMessage(err) })
  } catch (err) {
    deleteError.value = formatErrorMessage(err)
  } finally {
    busy.value = false
  }
}

onMounted(() => {
  void run(load)
})

watch(() => props.revision, () => {
  void load().catch((err) => { error.value = formatErrorMessage(err) })
})
</script>

<template>
  <section class="routine-panel" aria-labelledby="routine-title">
    <div class="section-header">
      <h2 id="routine-title">定时例程</h2>
    </div>
    <p v-if="!ready && busy" role="status" class="muted small">正在加载例程…</p>
    <p v-if="ready && !items.length" class="muted small">
      暂无定时例程。在此 Bot 的对话中说明任务和触发时间。
    </p>
    <details v-for="item in items" :key="item.id" class="routine-item">
      <summary>
        <Icon name="clock" :size="17" />
        <span>
          <strong>{{ item.name }}</strong>
          <small v-if="item.enabled">{{ routineScheduleLabel(item) }}</small>
          <small v-else>{{ routineStatus(item).label }}</small>
        </span>
        <Icon class="routine-disclosure-icon" name="chevron" :size="14" />
      </summary>
      <p v-if="routineNeedsAddress(item)" class="muted small">
        旧站点地址已停用。可在对话中提供公开 HTTPS 网址，请 Bot 创建新例程。
      </p>
      <p class="small preserve">{{ item.goal }}</p>
      <p v-if="item.zone" class="muted small">{{ item.zone }}</p>
      <footer>
        <button v-if="!routineExpired(item)" type="button" :disabled="busy" @click="run(() => toggle(item))">
          {{ item.enabled ? '暂停' : '启用' }}
        </button>
        <button
          v-if="item.last_task"
          type="button"
          @click="emit('task', { id: item.last_task, bot_id: bot.id })"
        >
          <Icon name="external" :size="14" />上次结果
        </button>
        <button v-if="item.last_task" type="button" class="icon-button" aria-label="执行历史" title="执行历史" @click="historyTarget = item">
          <Icon name="clock" :size="14" />
        </button>
        <button class="icon-button routine-delete" type="button" aria-label="删除例程" :disabled="busy" @click="deleteError = ''; deleteTarget = item">
          <Icon name="delete" :size="15" />
        </button>
      </footer>
    </details>
    <p v-if="error" class="error" role="alert">
      {{ error }}
      <button v-if="!ready" type="button" @click="run(load)">重试</button>
    </p>
    <RoutineHistoryDialog
      v-if="historyTarget"
      :routine="historyTarget"
      :revision="revision"
      @close="historyTarget = null"
      @task="historyTarget = null; emit('task', $event)"
    />
    <ConfirmDialog
      v-if="deleteTarget"
      title="删除 Bot 例程"
      :text="`删除「${deleteTarget.name}」？\n已经派发的任务会继续。`"
      icon="clock"
      :busy="busy"
      :error="deleteError"
      @confirm="confirmRemove"
      @close="deleteTarget = null"
    />
  </section>
</template>
