<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  createBotRoutine,
  deleteBotRoutine,
  listAllRoutines,
  toggleBotRoutine,
} from '@/api'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { formatErrorMessage } from '@/utils/format'
import { isHttpsUrl } from '@/utils/url'
import type { Bot, CreateRoutinePayload, Routine, SessionInfo } from '@/types'

const props = defineProps<{
  bots: Bot[]
  session: SessionInfo
  initialBotId?: string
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
const adding = ref(false)
const deleteTarget = ref<Routine | null>(null)
const deleteError = ref('')

const targetBotId = ref(props.initialBotId || props.bots[0]?.id || '')
const form = ref<CreateRoutinePayload>({
  name: '',
  goal: '',
  at: '09:00',
  zone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'Asia/Shanghai',
})

watch(
  () => props.bots,
  (list) => {
    if (!targetBotId.value || !list.some((b) => b.id === targetBotId.value)) {
      targetBotId.value = list[0]?.id || ''
    }
    if (filterBotId.value && !list.some((b) => b.id === filterBotId.value)) {
      filterBotId.value = ''
    }
  },
  { immediate: true },
)

const botSelectOptions = computed(() =>
  props.bots.map((b) => ({ value: b.id, label: b.name })),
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

const enabledCount = computed(() => items.value.filter((r) => r.enabled).length)

const filteredItems = computed(() => {
  const q = search.value.trim().toLowerCase()
  return items.value.filter((item) => {
    if (filterBotId.value && item.bot_id !== filterBotId.value) return false
    if (!q) return true
    const botName = botMap.value.get(item.bot_id)?.name ?? ''
    return (
      item.name.toLowerCase().includes(q) ||
      item.goal.toLowerCase().includes(q) ||
      botName.toLowerCase().includes(q)
    )
  })
})

const needsAddress = (item: Routine): boolean =>
  Boolean(item.site && !isHttpsUrl(item.site) && !item.lesson_task)

function formatNextAt(unix?: number): string {
  if (!unix) return ''
  const d = new Date(unix * 1000)
  return d.toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

async function load(): Promise<void> {
  if (loading.value) return
  loading.value = true
  error.value = ''
  try {
    items.value = await listAllRoutines()
  } catch (err) {
    error.value = formatErrorMessage(err)
  } finally {
    loading.value = false
  }
}

async function createRoutine(): Promise<void> {
  if (busy.value || !targetBotId.value) return
  busy.value = true
  error.value = ''
  try {
    await createBotRoutine(targetBotId.value, form.value)
    form.value.name = ''
    form.value.goal = ''
    adding.value = false
    await load()
  } catch (err) {
    error.value = formatErrorMessage(err)
  } finally {
    busy.value = false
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
</script>

<template>
  <section class="global-hub" aria-labelledby="global-routines-title">
    <header class="global-hub-head">
      <div class="global-hub-title">
        <button
          class="icon-button mobile-only"
          type="button"
          aria-label="返回对话"
          @click="emit('back')"
        >
          <Icon name="back" />
        </button>
        <Icon name="repeat" :size="18" class="hub-head-icon" />
        <div>
          <h2 id="global-routines-title">全部定时任务</h2>
          <p class="muted small">共 {{ items.length }} 个例程 · {{ enabledCount }} 个运行中</p>
        </div>
      </div>

      <div class="global-hub-actions">
        <button
          class="icon-button"
          type="button"
          title="刷新定时任务"
          aria-label="刷新定时任务"
          :disabled="loading || busy"
          @click="load"
        >
          <Icon name="refresh" :size="16" />
        </button>
        <button
          v-if="session.chat && bots.length"
          type="button"
          class="accent settings-compact-btn"
          :disabled="busy"
          @click="adding = !adding"
        >
          <Icon :name="adding ? 'close' : 'plus'" :size="12" />
          {{ adding ? '收起' : '新建定时任务' }}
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
            placeholder="搜索定时任务名称、执行目标或 Bot…"
            aria-label="搜索全部定时任务"
          >
        </div>

        <div v-if="bots.length" class="global-hub-pills" role="tablist" aria-label="按 Bot 筛选">
          <button
            type="button"
            role="tab"
            class="global-filter-pill"
            :aria-selected="filterBotId === ''"
            @click="filterBotId = ''"
          >
            全部 ({{ items.length }})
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
            <BotAvatar :id="b.id" :appearance="b.appearance" static />
            <span>{{ b.name }}</span>
            <small>{{ countsByBot.get(b.id) ?? 0 }}</small>
          </button>
        </div>
      </div>

      <p v-if="error" class="error small" role="alert">{{ error }}</p>

      <form v-if="adding" class="global-hub-form" @submit.prevent="createRoutine">
        <div class="global-hub-form-head">
          <strong>新建定时任务</strong>
          <span class="muted small">每天按设定时间自动派发给指定 Bot</span>
        </div>
        <div class="settings-grid-2">
          <div class="settings-field">
            <label for="global-routine-bot">执行 Bot</label>
            <DarkSelect
              id="global-routine-bot"
              v-model="targetBotId"
              :options="botSelectOptions"
              aria-label="执行 Bot"
              required
              :disabled="busy"
            />
          </div>
          <div class="settings-field">
            <label for="global-routine-name">任务名称</label>
            <input
              id="global-routine-name"
              v-model.trim="form.name"
              maxlength="40"
              placeholder="如：每日早报汇总"
              required
              :disabled="busy"
            >
          </div>
        </div>
        <div class="settings-field">
          <label for="global-routine-goal">执行目标</label>
          <textarea
            id="global-routine-goal"
            v-model.trim="form.goal"
            maxlength="1000"
            rows="2"
            placeholder="描述 Bot 每天需要完成的工作..."
            required
            :disabled="busy"
          />
        </div>
        <div class="settings-grid-2">
          <div class="settings-field">
            <label for="global-routine-at">每日时间</label>
            <input id="global-routine-at" v-model="form.at" type="time" required :disabled="busy">
          </div>
          <div class="settings-field">
            <label for="global-routine-zone">时区</label>
            <input
              id="global-routine-zone"
              v-model.trim="form.zone"
              maxlength="80"
              required
              :disabled="busy"
            >
          </div>
        </div>
        <div class="global-hub-form-foot">
          <span class="muted small">错过触发窗口不会补跑，也不会自动外发消息。</span>
          <div class="global-hub-form-btns">
            <button type="button" :disabled="busy" @click="adding = false">取消</button>
            <button type="submit" class="accent" :disabled="busy || !targetBotId">
              {{ busy ? '保存中…' : '保存任务' }}
            </button>
          </div>
        </div>
      </form>

      <div v-if="loading && !items.length" class="global-hub-empty">
        <p class="muted">正在加载全部定时任务…</p>
      </div>

      <div v-else-if="!filteredItems.length" class="global-hub-empty">
        <Icon name="clock" :size="24" class="muted" />
        <p>{{ search.trim() || filterBotId ? '没有匹配的定时任务' : '尚未创建任何定时任务' }}</p>
        <button
          v-if="!search.trim() && !filterBotId && session.chat && bots.length && !adding"
          type="button"
          class="accent settings-compact-btn"
          @click="adding = true"
        >
          <Icon name="plus" :size="12" /> 新建定时任务
        </button>
      </div>

      <div v-else class="global-routine-grid">
        <article v-for="item in filteredItems" :key="item.id" class="global-routine-card">
          <div class="global-routine-top">
            <button
              type="button"
              class="global-bot-chip"
              :title="`进入 ${botMap.get(item.bot_id)?.name || item.bot_id} 对话`"
              @click="emit('open-bot', item.bot_id)"
            >
              <BotAvatar
                :id="item.bot_id"
                :appearance="botMap.get(item.bot_id)?.appearance"
                static
              />
              <span>{{ botMap.get(item.bot_id)?.name || item.bot_id }}</span>
              <Icon name="arrowRight" :size="12" />
            </button>
            <span
              class="badge"
              :data-state="needsAddress(item) ? 'failed' : item.enabled ? 'succeeded' : 'paused'"
            >
              {{ needsAddress(item) ? '旧站点停用' : item.enabled ? '运行中' : '已暂停' }}
            </span>
          </div>

          <div class="global-routine-main">
            <strong>{{ item.name }}</strong>
            <div class="global-routine-schedule">
              <span><Icon name="clock" :size="12" /> 每天 {{ item.at }} · {{ item.zone }}</span>
              <span v-if="item.enabled && item.next_at">下次：{{ formatNextAt(item.next_at) }}</span>
            </div>
            <p class="preserve global-routine-goal">{{ item.goal }}</p>
          </div>

          <footer class="global-routine-foot">
            <button type="button" :disabled="busy" @click="toggle(item)">
              {{ item.enabled ? '暂停' : '启用' }}
            </button>
            <button
              v-if="item.last_task"
              type="button"
              @click="emit('task', { id: item.last_task, bot_id: item.bot_id })"
            >
              上次结果
            </button>
            <button
              type="button"
              class="icon-button global-routine-del"
              aria-label="删除定时任务"
              title="删除定时任务"
              :disabled="busy"
              @click="deleteTarget = item; deleteError = ''"
            >
              <Icon name="delete" :size="14" />
            </button>
          </footer>
        </article>
      </div>
    </div>

    <ConfirmDialog
      v-if="deleteTarget"
      title="删除定时任务"
      :text="`确定删除「${deleteTarget.name}」吗？已派发的任务不会被取消。`"
      confirm="删除"
      :busy="busy"
      :error="deleteError"
      @confirm="confirmDelete"
      @close="deleteTarget = null"
    />
  </section>
</template>
