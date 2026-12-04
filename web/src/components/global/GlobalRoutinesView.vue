<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  deleteBotRoutine,
  listAllRoutines,
  toggleBotRoutine,
} from '@/api'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import RoutineHistoryDialog from '@/components/bot/RoutineHistoryDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import { formatErrorMessage } from '@/utils/format'
import {
  formatRoutineDate,
  getScheduleOptions,
  routineExpired,
  routineScheduleLabel,
  routineStatus,
} from '@/utils/routines'
import type { Bot, Routine } from '@/types'

const { t } = useLocale()

const props = defineProps<{
  bots: Bot[]
  revision?: number
}>()

const emit = defineEmits<{
  back: []
  'open-bot': [botId: string]
  task: [target: { id: string; bot_id?: string }]
}>()

const items = ref<Routine[]>([])
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const search = ref('')
const filterBotId = ref('')
const filterSchedule = ref('')
const deleteTarget = ref<Routine | null>(null)
const historyTarget = ref<Routine | null>(null)
const deleteError = ref('')
let listRequest = 0

const scheduleFilters = computed(() => [
  { value: '', label: t('globalRoutines.allSchedules') },
  ...getScheduleOptions(),
])
const hasFilters = computed(() => search.value.trim() || filterBotId.value || filterSchedule.value)

watch(
  () => props.bots,
  (list) => {
    if (filterBotId.value && !list.some((b) => b.id === filterBotId.value)) {
      filterBotId.value = ''
    }
  },
)

const botMap = computed(() => {
  const map = new Map<string, Bot>()
  for (const b of props.bots) map.set(b.id, b)
  return map
})

const countsByBot = computed(() => {
  const map = new Map<string, number>()
  for (const r of items.value) {
    map.set(r.bot_id, (map.get(r.bot_id) ?? 0) + 1)
  }
  return map
})

const filteredItems = computed(() => {
  const q = search.value.trim().toLowerCase()
  return items.value.filter((item) => {
    if (filterBotId.value && item.bot_id !== filterBotId.value) return false
    if (filterSchedule.value && (item.schedule ?? 'daily') !== filterSchedule.value) return false
    if (!q) return true
    const botName = botMap.value.get(item.bot_id)?.name ?? ''
    return (
      item.name.toLowerCase().includes(q) ||
      item.goal.toLowerCase().includes(q) ||
      botName.toLowerCase().includes(q)
    )
  })
})

async function load(): Promise<void> {
  const request = ++listRequest
  loading.value = true
  try {
    const result = await listAllRoutines()
    if (request === listRequest) items.value = result
  } catch (err) {
    if (request === listRequest) error.value = formatErrorMessage(err)
  } finally {
    if (request === listRequest) loading.value = false
  }
}

async function toggle(item: Routine): Promise<void> {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await toggleBotRoutine(item.bot_id, item.id, !item.enabled)
    await load()
  } catch (err) {
    error.value = formatErrorMessage(err)
  } finally {
    busy.value = false
  }
}

async function confirmDelete(): Promise<void> {
  const target = deleteTarget.value
  if (!target || busy.value) return
  busy.value = true
  deleteError.value = ''
  try {
    await deleteBotRoutine(target.bot_id, target.id)
    deleteTarget.value = null
    await load()
  } catch (err) {
    deleteError.value = formatErrorMessage(err)
  } finally {
    busy.value = false
  }
}

onMounted(() => {
  void load()
})

watch(() => props.revision, () => void load())
</script>

<template>
  <section class="global-hub global-routines" aria-labelledby="global-routines-title">
    <header class="global-hub-head">
      <div class="global-hub-title">
        <button
          class="icon-button mobile-only"
          type="button"
          :aria-label="t('globalFiles.backToList')"
          @click="emit('back')"
        >
          <Icon name="back" />
        </button>
        <h2 id="global-routines-title">{{ t('globalRoutines.title') }}</h2>
      </div>

      <div class="global-hub-actions">
        <button
          class="icon-button"
          type="button"
          :title="t('globalRoutines.refresh')"
          :aria-label="t('globalRoutines.refresh')"
          :disabled="loading || busy"
          @click="error = ''; load()"
        >
          <Icon name="refresh" :size="16" />
        </button>
      </div>
    </header>

    <div class="global-hub-body">
      <div class="global-hub-toolbar">
        <div class="global-hub-search">
          <Icon name="search" :size="14" />
          <input
            v-model="search"
            type="search"
            :placeholder="t('globalRoutines.searchPlaceholder')"
            :aria-label="t('globalRoutines.searchAria')"
          >
        </div>

        <DarkSelect
          v-if="items.length"
          v-model="filterSchedule"
          :options="scheduleFilters"
          variant="compact"
          :aria-label="t('globalRoutines.filterScheduleAria')"
        />

        <div v-if="bots.length" class="global-hub-pills" role="tablist" :aria-label="t('globalRoutines.filterBotAria')">
          <button
            type="button"
            role="tab"
            class="global-filter-pill"
            :aria-selected="filterBotId === ''"
            @click="filterBotId = ''"
          >
            {{ t('common.all') }} ({{ items.length }})
          </button>
          <button
            v-for="b in bots"
            :key="b.id"
            type="button"
            role="tab"
            class="global-filter-pill"
            :aria-selected="filterBotId === b.id"
            @click="filterBotId = b.id"
          >
            <span>{{ b.name }} ({{ countsByBot.get(b.id) ?? 0 }})</span>
          </button>
        </div>
      </div>

      <p v-if="error" class="error small" role="alert">{{ error }}</p>

      <div v-if="loading && !items.length" class="global-hub-empty">
        <p class="muted">{{ t('globalRoutines.loading') }}</p>
      </div>

      <div v-else-if="!filteredItems.length" class="global-hub-empty">
        <Icon name="clock" :size="24" class="muted" />
        <p>{{ hasFilters ? t('globalRoutines.emptyMatched') : t('globalRoutines.empty') }}</p>
        <p v-if="!hasFilters" class="muted">{{ t('globalRoutines.emptyHint') }}</p>
      </div>

      <div v-else class="global-routine-grid" role="table" :aria-label="t('globalRoutines.tableAria')">
        <div class="global-routine-head" role="row">
          <span role="columnheader">{{ t('globalRoutines.colTask') }}</span>
          <span role="columnheader">{{ t('globalRoutines.colBot') }}</span>
          <span role="columnheader">{{ t('globalRoutines.colSchedule') }}</span>
          <span role="columnheader">{{ t('globalRoutines.colStatus') }}</span>
          <span role="columnheader">{{ t('globalRoutines.colActions') }}</span>
        </div>
        <article v-for="item in filteredItems" :key="item.id" class="global-routine-card" role="row">
          <div class="global-routine-main" role="cell">
            <strong>{{ item.name }}</strong>
            <p class="preserve global-routine-goal" :title="item.goal">{{ item.goal }}</p>
          </div>
          <div class="global-routine-bot" role="cell">
            <button
              type="button"
              class="global-bot-chip"
              :title="t('globalRoutines.openBotTitle', { name: botMap.get(item.bot_id)?.name || item.bot_id })"
              @click="emit('open-bot', item.bot_id)"
            >
              <BotAvatar :id="item.bot_id" :appearance="botMap.get(item.bot_id)?.appearance" static />
              <span>{{ botMap.get(item.bot_id)?.name || item.bot_id }}</span>
              <Icon name="arrowRight" :size="12" />
            </button>
          </div>
          <div class="global-routine-schedule" role="cell">
            <span>{{ routineScheduleLabel(item) }} <small v-if="item.zone">{{ item.zone }}</small></span>
            <span v-if="item.enabled && item.next_at && item.schedule !== 'once'">{{ t('globalRoutines.nextRun', { date: formatRoutineDate(item.next_at) }) }}</span>
          </div>
          <div class="global-routine-status" role="cell">
            <span
              class="badge"
              :data-state="routineStatus(item).state"
            >
              {{ routineStatus(item).label }}
            </span>
          </div>
          <footer class="global-routine-foot" role="cell">
            <button v-if="!routineExpired(item)" type="button" :class="{ accent: !item.enabled }" :disabled="busy" @click="toggle(item)">
              {{ item.enabled ? t('common.pause') : t('common.enable') }}
            </button>
            <button
              v-if="item.last_task"
              type="button"
              class="text-button"
              @click="emit('task', { id: item.last_task, bot_id: item.bot_id })"
            >
              <Icon name="external" :size="14" /> {{ t('bot.routines.lastResult') }}
            </button>
            <button
              v-if="item.last_task"
              type="button"
              class="icon-button"
              :aria-label="t('bot.routines.history')"
              :title="t('bot.routines.history')"
              @click="historyTarget = item"
            >
              <Icon name="clock" :size="15" />
            </button>
            <button
              type="button"
              class="icon-button global-routine-del"
              :aria-label="t('globalRoutines.deleteTitle')"
              :title="t('globalRoutines.deleteTitle')"
              :disabled="busy"
              @click="deleteTarget = item; deleteError = ''"
            >
              <Icon name="delete" :size="15" />
            </button>
          </footer>
        </article>
      </div>
    </div>

    <RoutineHistoryDialog
      v-if="historyTarget"
      :routine="historyTarget"
      :revision="revision"
      @close="historyTarget = null"
      @task="historyTarget = null; emit('task', $event)"
    />
    <ConfirmDialog
      v-if="deleteTarget"
      :title="t('globalRoutines.deleteTitle')"
      :text="t('bot.routines.deleteConfirmText', { name: deleteTarget.name })"
      icon="clock"
      :confirm="t('common.delete')"
      :busy="busy"
      :error="deleteError"
      @confirm="confirmDelete"
      @close="deleteTarget = null"
    />
  </section>
</template>
