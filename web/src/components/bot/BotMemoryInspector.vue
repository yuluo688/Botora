<script setup lang="ts">
import { ref, watch } from 'vue'
import {
  createBotMemory,
  deleteBotMemoryItem,
  listBotMemories,
  sweepBotMemories,
  updateBotMemory,
} from '@/api'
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
      <div>
        <h4>结构化长期记忆</h4>
        <p class="hint">自动提炼、FTS5 混合检索并按重要度与时效自然衰减，敏感密钥会自动脱敏。</p>
      </div>
      <button type="button" class="secondary" :disabled="loading" @click="runSweep">
        清理衰减记忆
      </button>
    </div>

    <form class="memory-add-row" @submit.prevent="addItem">
      <select v-model="newKind" aria-label="记忆类型">
        <option value="fact">事实</option>
        <option value="preference">偏好</option>
        <option value="procedural">流程</option>
        <option value="lesson">教训</option>
        <option value="episodic">经历</option>
      </select>
      <input
        v-model="newContent"
        type="text"
        maxlength="600"
        placeholder="新增记忆条（例如：部署统一使用 2核2G 配置与 SQLite WAL）"
      >
      <label class="memory-pin-toggle">
        <input v-model="newPinned" type="checkbox">
        置顶
      </label>
      <button type="submit" :disabled="!newContent.trim()">添加</button>
    </form>

    <div class="memory-filter-row">
      <input
        v-model="query"
        type="search"
        placeholder="检索长期记忆关键词（支持中文/英文）"
        @keyup.enter="load"
      >
      <select v-model="kindFilter" aria-label="按类别筛选">
        <option value="">全部类别</option>
        <option value="preference">偏好</option>
        <option value="fact">事实</option>
        <option value="procedural">流程</option>
        <option value="lesson">教训</option>
        <option value="episodic">经历</option>
      </select>
      <label class="memory-pin-toggle">
        <input v-model="showArchived" type="checkbox">
        含已归档
      </label>
      <button type="button" class="secondary" @click="load">检索</button>
    </div>

    <p v-if="notice" class="hint">{{ notice }}</p>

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
          <button type="button" class="secondary" @click="togglePin(item)">
            {{ item.pinned ? '取消置顶' : '置顶' }}
          </button>
          <button type="button" class="secondary" @click="toggleArchive(item)">
            {{ item.archived_at ? '恢复' : '归档' }}
          </button>
          <button type="button" class="danger-link" @click="removeItem(item)">删除</button>
        </div>
      </li>
    </ul>
    <p v-else class="hint">{{ loading ? '正在加载结构化记忆…' : '暂无匹配的结构化记忆条目。' }}</p>
  </div>
</template>

<style scoped>
.memory-inspector {
  margin-top: 20px;
  padding-top: 16px;
  border-top: 1px solid var(--border);
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.memory-inspector-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}
.memory-inspector-head h4 {
  margin: 0 0 4px;
  font-size: 14px;
}
.memory-add-row,
.memory-filter-row {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
  align-items: center;
}
.memory-add-row input[type='text'],
.memory-filter-row input[type='search'] {
  flex: 1 1 200px;
  min-width: 0;
}
.memory-pin-toggle {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 13px;
  color: var(--ink-muted);
}
.memory-card-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-height: 320px;
  overflow-y: auto;
}
.memory-card {
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm, 8px);
  background: var(--surface-subtle, rgba(255, 255, 255, 0.02));
  display: flex;
  flex-direction: column;
  gap: 6px;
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
  padding: 1px 6px;
  border-radius: 4px;
  background: var(--surface-alt, rgba(128, 128, 128, 0.14));
  color: var(--ink);
}
.memory-tag.pin {
  background: var(--accent-soft, rgba(16, 185, 129, 0.18));
}
.memory-tag.warn {
  background: rgba(245, 158, 11, 0.18);
}
.memory-stat {
  color: var(--ink-muted);
  margin-left: auto;
}
.memory-card-body {
  margin: 0;
  font-size: 13px;
  line-height: 1.5;
  word-break: break-word;
}
.memory-card-actions {
  display: flex;
  gap: 8px;
  justify-content: flex-end;
}
.danger-link {
  color: var(--danger, #ef4444);
}
</style>
