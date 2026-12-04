<script setup lang="ts">
import { onMounted, ref, useId, watch } from 'vue'
import { listRoutineRuns } from '@/api'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import type { Routine, RoutineRun } from '@/types'
import { formatErrorMessage, formatTaskState } from '@/utils/format'
import { formatRoutineDate } from '@/utils/routines'

const { t } = useLocale()

const props = defineProps<{ routine: Routine; revision?: number }>()
const emit = defineEmits<{
  close: []
  task: [target: { id: string; bot_id: string }]
}>()

const dialog = ref<HTMLDialogElement | null>(null)
const titleId = useId()
const runs = ref<RoutineRun[]>([])
const loading = ref(false)
const hasMore = ref(false)
const error = ref('')
let requestId = 0

function close(): void {
  dialog.value?.close?.()
  emit('close')
}

function openTask(id: string): void {
  dialog.value?.close?.()
  emit('task', { id, bot_id: props.routine.bot_id })
}

async function load(before?: number): Promise<void> {
  const request = ++requestId
  loading.value = true
  error.value = ''
  try {
    const batch = await listRoutineRuns(props.routine.bot_id, props.routine.id, before)
    if (request !== requestId) return
    runs.value = before ? [...runs.value, ...batch] : batch
    hasMore.value = batch.length === 30
  } catch (err) {
    if (request === requestId) error.value = formatErrorMessage(err)
  } finally {
    if (request === requestId) loading.value = false
  }
}

onMounted(() => {
  dialog.value?.showModal?.()
  void load()
})

watch(() => props.revision, () => {
  if (runs.value.length <= 30 && !loading.value) void load()
})
</script>

<template>
  <Teleport to="body">
    <dialog ref="dialog" class="confirm-dialog action-dialog action-dialog--divided routine-history" :aria-labelledby="titleId" @cancel.prevent="close">
      <header class="action-dialog-title">
        <span class="modal-glyph"><Icon name="clock" :size="16" /></span>
        <h2 :id="titleId">{{ t('bot.history.title', { name: routine.name }) }}</h2>
        <button type="button" class="icon-button" :aria-label="t('common.close')" @click="close">
          <Icon name="close" :size="17" />
        </button>
      </header>
      <div class="action-dialog-body routine-history-body">
        <p v-if="error" class="error" role="alert">{{ error }}</p>
        <p v-else-if="!runs.length" class="muted" role="status">{{ loading ? t('bot.history.loading') : t('bot.history.empty') }}</p>
        <ul v-else>
          <li v-for="run in runs" :key="run.task_id">
            <div class="routine-history-heading">
              <strong>{{ formatRoutineDate(run.scheduled_at, true) }}</strong>
              <span class="badge" :data-state="run.state">{{ run.retry_at ? t('bot.history.waitingRetry') : formatTaskState(run) }}</span>
            </div>
            <p v-if="run.retry_at" class="small">{{ t('bot.history.nextAttempt', { time: formatRoutineDate(run.retry_at) }) }}</p>
            <p v-else-if="run.attempts > 1" class="small">{{ t('bot.history.attemptCount', { count: run.attempts }) }}</p>
            <p v-if="run.message" class="muted small">{{ run.message }}</p>
            <button type="button" class="text-button" @click="openTask(run.task_id)">{{ t('bot.history.viewTask') }}</button>
          </li>
        </ul>
        <button v-if="hasMore" type="button" class="text-button" :disabled="loading" @click="load(runs.at(-1)?.scheduled_at)">{{ t('bot.history.loadOlder') }}</button>
      </div>
      <footer class="action-dialog-actions">
        <button type="button" class="secondary-action" :disabled="loading" @click="load()">{{ t('common.refresh') }}</button>
        <button type="button" class="accent" autofocus @click="close">{{ t('common.done') }}</button>
      </footer>
    </dialog>
  </Teleport>
</template>

<style scoped>
.routine-history-body {
  max-height: min(55vh, 25rem);
  overflow-y: auto;
  overflow-wrap: anywhere;
}

.routine-history-body ul {
  list-style: none;
  margin: 0;
  padding: 0;
}

.routine-history-body li {
  display: grid;
  justify-items: start;
  gap: 6px;
  padding-block: 10px;
  border-bottom: 1px solid var(--line);
}

.routine-history-body li p {
  margin: 0;
}

.routine-history-heading {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
</style>
