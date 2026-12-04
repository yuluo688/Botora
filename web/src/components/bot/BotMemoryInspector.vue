<script setup lang="ts">
import { ref, watch } from 'vue'
import {
  createBotMemory,
  deleteBotMemoryItem,
  listBotMemories,
  sweepBotMemories,
  updateBotMemory,
} from '@/api'
import DarkSelect, { type DarkSelectOption } from '@/components/common/DarkSelect.vue'
import { formatErrorMessage } from '@/utils/format'
import type { BotMemoryItem, MemoryKind } from '@/types'

const props = defineProps<{
  botId: string
}>()

const items = ref<BotMemoryItem[]>([])
const loading = ref(false)
const query = ref('')
const kindFilter = ref('')
const showArchived = ref(false)
const newContent = ref('')
const newKind = ref<MemoryKind>('fact')
const newPinned = ref(false)
const notice = ref('')

const KIND_LABELS: Record<string, string> = {
  preference: '偏好',
  fact: '事实',
  procedural: '流程',
  lesson: '教训',
  episodic: '经历',
}

const ADD_KIND_OPTIONS: DarkSelectOption[] = [
  { value: 'fact', label: '事实' },
  { value: 'preference', label: '偏好' },
  { value: 'procedural', label: '流程' },
  { value: 'lesson', label: '教训' },
  { value: 'episodic', label: '经历' },
]

const FILTER_KIND_OPTIONS: DarkSelectOption[] = [
  { value: '', label: '全部类别' },
  ...ADD_KIND_OPTIONS,
]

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
    notice.value = res.archived > 0 ? `已归档 ${res.archived} 条过期或低频记忆` : '暂无需要清理的记忆'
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
        <h4>长期记忆</h4>
        <button type="button" class="memory-sweep-btn" :disabled="loading" @click="runSweep">
          清理衰减记忆
        </button>
      </div>
      <p class="hint memory-subhint">自动记录跨会话偏好、长期事实与排错经验，敏感密钥自动脱敏。</p>
    </div>

    <form class="memory-add-row" @submit.prevent="addItem">
      <input
        v-model="newContent"
        type="text"
        maxlength="600"
        placeholder="新增记忆条（例如：部署统一使用 SQLite WAL）"
      >
      <div class="memory-row-actions">
        <DarkSelect
          v-model="newKind"
          class="memory-kind-select"
          variant="compact"
          :options="ADD_KIND_OPTIONS"
          aria-label="记忆类型"
        />
        <label class="memory-check-pill">
          <input v-model="newPinned" type="checkbox">
          <span>置顶</span>
        </label>
        <button type="submit" class="accent memory-submit-btn" :disabled="!newContent.trim()">
          添加
        </button>
      </div>
    </form>

    <div class="memory-filter-row">
      <div class="memory-search-bar">
        <input
          v-model="query"
          type="search"
          placeholder="搜索长期记忆关键词…"
          @keyup.enter="load"
        >
        <button type="button" class="memory-search-btn" @click="load">检索</button>
      </div>
      <div class="memory-row-actions">
        <DarkSelect
          v-model="kindFilter"
          class="memory-kind-select"
          variant="compact"
          :options="FILTER_KIND_OPTIONS"
          aria-label="按类别筛选"
        />
        <label class="memory-check-pill">
          <input v-model="showArchived" type="checkbox">
          <span>含已归档</span>
        </label>
        <span v-if="items.length" class="memory-count">{{ items.length }} 条</span>
      </div>
    </div>

    <p v-if="notice" class="hint memory-notice">{{ notice }}</p>

    <ul v-if="items.length" class="memory-card-list">
      <li v-for="item in items" :key="item.id" :class="['memory-card', { archived: !!item.archived_at }]">
        <div class="memory-card-meta">
          <span class="memory-tag">{{ KIND_LABELS[item.kind] || item.kind }}</span>
          <span v-if="item.pinned" class="memory-tag pin">置顶</span>
          <span v-if="item.trust_level === 'untrusted'" class="memory-tag warn">外部参考</span>
          <span class="memory-stat">检索 {{ item.access_count }} 次</span>
        </div>
        <p class="memory-card-body">{{ item.content }}</p>
        <div class="memory-card-actions">
          <button type="button" class="memory-action-btn" @click="togglePin(item)">
            {{ item.pinned ? '取消置顶' : '置顶' }}
          </button>
          <button type="button" class="memory-action-btn" @click="toggleArchive(item)">
            {{ item.archived_at ? '恢复' : '归档' }}
          </button>
          <button type="button" class="memory-action-btn danger-link" @click="removeItem(item)">删除</button>
        </div>
      </li>
    </ul>
    <p v-else class="hint memory-empty">{{ loading ? '正在加载长期记忆…' : '暂无匹配的长期记忆条目。' }}</p>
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
