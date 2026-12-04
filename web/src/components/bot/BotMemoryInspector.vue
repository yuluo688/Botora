<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  createBotMemory,
  deleteBotMemoryItem,
  listBotMemories,
  sweepBotMemories,
  updateBotMemory,
} from '@/api'
import DarkSelect, { type DarkSelectOption } from '@/components/common/DarkSelect.vue'
import { useLocale } from '@/composables/useLocale'
import { formatErrorMessage } from '@/utils/format'
import type { BotMemoryItem, MemoryKind } from '@/types'

const props = defineProps<{
  botId: string
}>()

const { t } = useLocale()

const items = ref<BotMemoryItem[]>([])
const loading = ref(false)
const query = ref('')
const kindFilter = ref('')
const showArchived = ref(false)
const newContent = ref('')
const newKind = ref<MemoryKind>('fact')
const newPinned = ref(false)
const notice = ref('')

const kindLabels = computed<Record<string, string>>(() => ({
  preference: t('memory.kind.preference'),
  fact: t('memory.kind.fact'),
  procedural: t('memory.kind.procedural'),
  lesson: t('memory.kind.lesson'),
  episodic: t('memory.kind.episodic'),
}))

const addKindOptions = computed<DarkSelectOption[]>(() => [
  { value: 'fact', label: t('memory.kind.fact') },
  { value: 'preference', label: t('memory.kind.preference') },
  { value: 'procedural', label: t('memory.kind.procedural') },
  { value: 'lesson', label: t('memory.kind.lesson') },
  { value: 'episodic', label: t('memory.kind.episodic') },
])

const filterKindOptions = computed<DarkSelectOption[]>(() => [
  { value: '', label: t('memory.filterAll') },
  ...addKindOptions.value,
])

async function load(): Promise<void> {
  if (!props.botId) return
  loading.value = true
  try {
    const res = await listBotMemories(props.botId, {
      q: query.value.trim() || undefined,
      kind: kindFilter.value || undefined,
      archived: showArchived.value,
    })
    items.value = res.items ?? []
  } catch (err) {
    notice.value = formatErrorMessage(err)
  } finally {
    loading.value = false
  }
}

watch(
  () => [props.botId, kindFilter.value, showArchived.value] as const,
  () => {
    void load()
  },
  { immediate: true },
)

async function addItem(): Promise<void> {
  if (!newContent.value.trim()) return
  notice.value = ''
  try {
    await createBotMemory(props.botId, {
      content: newContent.value.trim(),
      kind: newKind.value,
      pinned: newPinned.value,
      importance: newPinned.value ? 0.9 : 0.65,
    })
    newContent.value = ''
    newPinned.value = false
    await load()
  } catch (err) {
    notice.value = formatErrorMessage(err)
  }
}

async function togglePin(item: BotMemoryItem): Promise<void> {
  try {
    await updateBotMemory(item.id, { pinned: !item.pinned })
    await load()
  } catch (err) {
    notice.value = formatErrorMessage(err)
  }
}

async function toggleArchive(item: BotMemoryItem): Promise<void> {
  try {
    await updateBotMemory(item.id, { action: item.archived_at ? 'restore' : 'archive' })
    await load()
  } catch (err) {
    notice.value = formatErrorMessage(err)
  }
}

async function removeItem(item: BotMemoryItem): Promise<void> {
  try {
    await deleteBotMemoryItem(item.id)
    await load()
  } catch (err) {
    notice.value = formatErrorMessage(err)
  }
}

async function runSweep(): Promise<void> {
  try {
    const res = await sweepBotMemories(props.botId)
    notice.value = res.archived > 0
      ? t('memory.sweepArchived', { count: res.archived })
      : t('memory.sweepEmpty')
    await load()
  } catch (err) {
    notice.value = formatErrorMessage(err)
  }
}
</script>

<template>
  <div class="memory-inspector">
    <div class="memory-inspector-head">
      <div class="memory-head-top">
        <h4>{{ t('memory.title') }}</h4>
        <button type="button" class="memory-sweep-btn" :disabled="loading" @click="runSweep">
          {{ t('memory.sweepBtn') }}
        </button>
      </div>
      <p class="hint memory-subhint">{{ t('memory.subhint') }}</p>
    </div>

    <form class="memory-add-row" @submit.prevent="addItem">
      <input
        v-model="newContent"
        type="text"
        maxlength="600"
        :placeholder="t('memory.addPlaceholder')"
      >
      <div class="memory-row-actions">
        <DarkSelect
          v-model="newKind"
          class="memory-kind-select"
          variant="compact"
          :options="addKindOptions"
          :aria-label="t('memory.kindAria')"
        />
        <label class="memory-check-pill">
          <input v-model="newPinned" type="checkbox">
          <span>{{ t('memory.pin') }}</span>
        </label>
        <button type="submit" class="accent memory-submit-btn" :disabled="!newContent.trim()">
          {{ t('memory.addBtn') }}
        </button>
      </div>
    </form>

    <div class="memory-filter-row">
      <div class="memory-search-bar">
        <input
          v-model="query"
          type="search"
          :placeholder="t('memory.searchPlaceholder')"
          @keyup.enter="load"
        >
        <button type="button" class="memory-search-btn" @click="load">{{ t('memory.searchBtn') }}</button>
      </div>
      <div class="memory-row-actions">
        <DarkSelect
          v-model="kindFilter"
          class="memory-kind-select"
          variant="compact"
          :options="filterKindOptions"
          :aria-label="t('memory.filterKindAria')"
        />
        <label class="memory-check-pill">
          <input v-model="showArchived" type="checkbox">
          <span>{{ t('memory.includeArchived') }}</span>
        </label>
        <span v-if="items.length" class="memory-count">{{ t('memory.count', { count: items.length }) }}</span>
      </div>
    </div>

    <p v-if="notice" class="hint memory-notice">{{ notice }}</p>

    <ul v-if="items.length" class="memory-card-list">
      <li v-for="item in items" :key="item.id" :class="['memory-card', { archived: !!item.archived_at }]">
        <div class="memory-card-meta">
          <span class="memory-tag">{{ kindLabels[item.kind] || item.kind }}</span>
          <span v-if="item.pinned" class="memory-tag pin">{{ t('memory.pin') }}</span>
          <span v-if="item.trust_level === 'untrusted'" class="memory-tag warn">{{ t('memory.untrustedBadge') }}</span>
          <span class="memory-stat">{{ t('memory.accessCount', { count: item.access_count }) }}</span>
        </div>
        <p class="memory-card-body">{{ item.content }}</p>
        <div class="memory-card-actions">
          <button type="button" class="memory-action-btn" @click="togglePin(item)">
            {{ item.pinned ? t('memory.unpin') : t('memory.pin') }}
          </button>
          <button type="button" class="memory-action-btn" @click="toggleArchive(item)">
            {{ item.archived_at ? t('memory.restore') : t('memory.archive') }}
          </button>
          <button type="button" class="memory-action-btn danger-link" @click="removeItem(item)">{{ t('common.delete') }}</button>
        </div>
      </li>
    </ul>
    <p v-else class="hint memory-empty">{{ loading ? t('memory.loading') : t('memory.empty') }}</p>
  </div>
</template>

<style scoped>
.memory-inspector {
  display: flex;
  flex-direction: column;
  gap: 14px;
  min-width: 0;
}

.memory-inspector-head {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.memory-head-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.memory-head-top h4 {
  margin: 0;
  font-size: 14px;
  font-weight: 650;
  color: var(--text);
}

.memory-subhint,
.memory-notice,
.memory-empty {
  margin: 0;
  font-size: 12px;
  line-height: 1.5;
}

.memory-sweep-btn {
  flex: none;
  height: 30px;
  min-height: 30px;
  padding: 0 10px;
  border-radius: 7px;
  border: 1px solid var(--line-strong);
  background: var(--tile);
  color: var(--muted);
  font-size: 12px;
  white-space: nowrap;
}

.memory-sweep-btn:hover:not(:disabled) {
  background: var(--tile-hover);
  color: var(--text);
}

.memory-add-row {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 10px;
  border: 1px solid var(--line);
  border-radius: 10px;
  background: var(--surface);
}

.memory-add-row input[type='text'] {
  width: 100%;
  height: 36px;
  min-height: 36px;
}

.memory-filter-row {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.memory-search-bar {
  display: flex;
  align-items: center;
  gap: 8px;
}

.memory-search-bar input[type='search'] {
  flex: 1;
  min-width: 0;
  height: 36px;
  min-height: 36px;
}

.memory-search-btn {
  flex: none;
  height: 36px;
  min-height: 36px;
  padding: 0 12px;
  border-radius: 8px;
  border: 1px solid var(--line-strong);
  background: var(--tile);
  color: var(--text);
  font-size: 12px;
  font-weight: 550;
  white-space: nowrap;
}

.memory-search-btn:hover:not(:disabled) {
  background: var(--tile-hover);
}

.memory-row-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.memory-kind-select {
  flex: none;
  min-width: 92px;
}

.memory-check-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 30px;
  margin: 0;
  padding: 0 10px;
  border-radius: 7px;
  border: 1px solid var(--line);
  background: var(--tile);
  color: var(--muted);
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
  flex: none;
  cursor: pointer;
  user-select: none;
  transition: background-color 140ms ease, border-color 140ms ease, color 140ms ease;
}

.memory-check-pill:has(input:checked) {
  background: var(--accent-soft);
  border-color: var(--accent-border);
  color: var(--accent);
}

.memory-check-pill input[type='checkbox'] {
  width: 14px;
  height: 14px;
  min-height: 14px;
  padding: 0;
  margin: 0;
  border: 0;
  background: transparent;
  flex: none;
  accent-color: var(--accent);
  cursor: pointer;
}

.memory-submit-btn {
  margin-left: auto;
  height: 30px;
  min-height: 30px;
  padding: 0 14px;
  border-radius: 7px;
  font-size: 12px;
  font-weight: 600;
  white-space: nowrap;
}

.memory-count {
  margin-left: auto;
  font-size: 12px;
  color: var(--faint);
  white-space: nowrap;
}

.memory-card-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.memory-card {
  padding: 12px;
  border: 1px solid var(--line);
  border-radius: 10px;
  background: var(--surface);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.memory-card.archived {
  opacity: 0.65;
}

.memory-card-meta {
  display: flex;
  gap: 6px;
  align-items: center;
  flex-wrap: wrap;
  font-size: 12px;
}

.memory-tag {
  padding: 2px 7px;
  border-radius: 5px;
  background: var(--tile);
  color: var(--muted);
  font-size: 11px;
  font-weight: 550;
}

.memory-tag.pin {
  background: var(--accent-soft);
  color: var(--accent);
}

.memory-tag.warn {
  background: var(--warn-soft);
  color: var(--warn-text);
}

.memory-stat {
  color: var(--faint);
  font-size: 11px;
  margin-left: auto;
}

.memory-card-body {
  margin: 0;
  font-size: 13px;
  line-height: 1.55;
  color: var(--text);
  overflow-wrap: anywhere;
}

.memory-card-actions {
  display: flex;
  gap: 6px;
  justify-content: flex-end;
  padding-top: 2px;
}

.memory-action-btn {
  height: 28px;
  min-height: 28px;
  padding: 0 10px;
  border-radius: 7px;
  border: 1px solid var(--line);
  background: var(--tile);
  color: var(--muted);
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
}

.memory-action-btn:hover:not(:disabled) {
  background: var(--tile-hover);
  color: var(--text);
}

.memory-action-btn.danger-link {
  border-color: transparent;
  background: transparent;
  color: var(--danger-text);
}

.memory-action-btn.danger-link:hover:not(:disabled) {
  background: var(--danger-soft);
  border-color: var(--danger-border);
  color: var(--danger-hover);
}
</style>
