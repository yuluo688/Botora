<script setup lang="ts">
import { ref, watch } from 'vue'
import { auditEventRules, deleteEventRule, listEventRules, saveEventRule } from '@/api'
import DarkSelect, { type DarkSelectOption } from '@/components/common/DarkSelect.vue'
import { formatErrorMessage } from '@/utils/format'
import type { EventRuleItem, RuleActionType, RuleAuditItem, RuleLogicType } from '@/types'

const props = defineProps<{
  botId: string
}>()

const rules = ref<EventRuleItem[]>([])
const audits = ref<Record<string, RuleAuditItem>>({})
const loading = ref(false)
const notice = ref('')

const name = ref('')
const topic = ref('task.completed')
const logicType = ref<RuleLogicType>('single')
const conditionExpr = ref('payload["state"] == "succeeded"')
const actionType = ref<RuleActionType>('enqueue_task')
const actionGoal = ref('')

const TOPIC_OPTIONS: DarkSelectOption[] = [
  { value: 'task.completed', label: '任务完成 (task.completed)' },
  { value: 'task.failed', label: '任务失败 (task.failed)' },
  { value: 'memory.updated', label: '记忆更新 (memory.updated)' },
  { value: 'skill.updated', label: '技能进化 (skill.updated)' },
  { value: 'workspace.changed', label: '工作区文件变化 (workspace.changed)' },
  { value: 'browser.event', label: '浏览器事件 (browser.event)' },
]

const LOGIC_OPTIONS: DarkSelectOption[] = [
  { value: 'single', label: '单事件触发' },
  { value: 'or', label: '任一满足 (OR)' },
  { value: 'and', label: '窗口汇合 (AND)' },
  { value: 'chain', label: '有序链式 (CHAIN)' },
]

const ACTION_OPTIONS: DarkSelectOption[] = [
  { value: 'enqueue_task', label: '派发 Bot 任务' },
  { value: 'save_memory', label: '写入长期记忆' },
  { value: 'emit_event', label: '转发新事件' },
]

async function load(): Promise<void> {
  if (!props.botId) return
  loading.value = true
  try {
    const [rRes, aRes] = await Promise.all([listEventRules(props.botId), auditEventRules()])
    rules.value = rRes.items ?? []
    const map: Record<string, RuleAuditItem> = {}
    for (const item of aRes.items ?? []) {
      map[item.rule_id] = item
    }
    audits.value = map
  } catch (err) {
    notice.value = formatErrorMessage(err)
  } finally {
    loading.value = false
  }
}

watch(
  () => props.botId,
  () => {
    void load()
  },
  { immediate: true },
)

async function createRule(): Promise<void> {
  if (!name.value.trim()) return
  notice.value = ''
  const actionConfig: Record<string, unknown> =
    actionType.value === 'save_memory'
      ? { content: actionGoal.value.trim() || '事件规则自动记录' }
      : { goal: actionGoal.value.trim() || '处理自动触发的事件规则' }

  try {
    await saveEventRule({
      name: name.value.trim(),
      bot_id: props.botId,
      enabled: true,
      logic_type: logicType.value,
      triggers: [{ topic: topic.value }],
      condition_expr: conditionExpr.value.trim() || 'true',
      cooldown_seconds: 60,
      max_per_hour: 30,
      action_type: actionType.value,
      action_config: actionConfig,
    })
    name.value = ''
    actionGoal.value = ''
    await load()
  } catch (err) {
    notice.value = formatErrorMessage(err)
  }
}

async function toggleRule(rule: EventRuleItem): Promise<void> {
  try {
    await saveEventRule({ ...rule, enabled: !rule.enabled })
    await load()
  } catch (err) {
    notice.value = formatErrorMessage(err)
  }
}

async function removeRule(id?: string): Promise<void> {
  if (!id) return
  try {
    await deleteEventRule(id)
    await load()
  } catch (err) {
    notice.value = formatErrorMessage(err)
  }
}
</script>

<template>
  <div class="event-rules-box">
    <div class="event-rules-head">
      <h4>事件驱动触发规则</h4>
      <p class="event-rules-hint">
        基于沙盒化 <code>expr</code> 表达式监听任务、记忆、工作区与浏览器事件并自动串联后续流程。
      </p>
    </div>

    <form class="event-rule-form" @submit.prevent="createRule">
      <input
        v-model="name"
        class="event-rule-name"
        type="text"
        maxlength="60"
        placeholder="规则名称（如：任务失败自动复盘）"
      >
      <DarkSelect v-model="topic" :options="TOPIC_OPTIONS" aria-label="监听事件" />
      <DarkSelect v-model="logicType" :options="LOGIC_OPTIONS" aria-label="逻辑模式" />
      <input v-model="conditionExpr" type="text" placeholder="expr 条件表达式（默认 true）">
      <DarkSelect v-model="actionType" :options="ACTION_OPTIONS" aria-label="触发动作" />
      <div class="event-rule-submit-row">
        <input v-model="actionGoal" type="text" maxlength="300" placeholder="执行目标 / 记忆正文">
        <button type="submit" class="accent event-rule-submit" :disabled="!name.trim() || loading">
          新增规则
        </button>
      </div>
    </form>

    <p v-if="notice" class="event-rules-notice error">{{ notice }}</p>

    <ul v-if="rules.length" class="event-rule-list">
      <li v-for="rule in rules" :key="rule.id" class="event-rule-card">
        <div class="event-rule-meta">
          <strong>{{ rule.name }}</strong>
          <span class="rule-badge">{{ rule.logic_type.toUpperCase() }}</span>
          <span class="rule-badge">{{ rule.enabled ? '启用' : '暂停' }}</span>
          <span v-if="rule.id && audits[rule.id]?.status === 'dead'" class="rule-badge warn">长期未命中</span>
          <span class="rule-stat">命中 {{ rule.hit_count || 0 }} · 放行 {{ rule.pass_count || 0 }} · 抑制 {{ rule.inhibited_count || 0 }}</span>
        </div>
        <div class="event-rule-summary">
          监听: {{ (rule.triggers || []).map(t => t.topic).join(' -> ') }} · 条件: <code>{{ rule.condition_expr }}</code>
        </div>
        <div class="event-rule-actions">
          <button type="button" class="event-rule-action-btn" @click="toggleRule(rule)">
            {{ rule.enabled ? '暂停' : '启用' }}
          </button>
          <button type="button" class="event-rule-action-btn danger-link" @click="removeRule(rule.id)">
            删除
          </button>
        </div>
      </li>
    </ul>
    <p v-else class="event-rules-empty">暂无事件驱动规则。</p>
  </div>
</template>

<style scoped>
.event-rules-box {
  container-type: inline-size;
  margin-top: 20px;
  padding-top: 16px;
  border-top: 1px solid var(--line);
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-width: 0;
}

.event-rules-head {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.event-rules-head h4 {
  margin: 0;
  font-size: 15px;
  line-height: 22px;
  font-weight: 700;
  color: var(--text);
}

.event-rules-hint,
.event-rules-empty,
.event-rules-notice {
  margin: 0;
  font-size: 12px;
  line-height: 1.5;
}

.event-rules-hint,
.event-rules-empty {
  color: var(--muted);
}

.event-rules-hint code,
.event-rule-summary code {
  padding: 1px 5px;
  border-radius: 4px;
  background: var(--tile);
  color: var(--text);
  font-size: 11px;
}

.event-rule-form {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 8px;
  min-width: 0;
}

@container (min-width: 480px) {
  .event-rule-form {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .event-rule-name,
  .event-rule-submit-row {
    grid-column: 1 / -1;
  }
}

.event-rule-form input[type='text'] {
  width: 100%;
  min-width: 0;
  height: 40px;
  min-height: 40px;
}

.event-rule-submit-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.event-rule-submit-row input[type='text'] {
  flex: 1;
  min-width: 0;
}

.event-rule-submit {
  flex: none;
  height: 40px;
  min-height: 40px;
  margin: 0;
  padding: 0 14px;
  white-space: nowrap;
}

.event-rule-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.event-rule-card {
  padding: 12px;
  border: 1px solid var(--line);
  border-radius: 10px;
  background: var(--surface);
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.event-rule-meta {
  display: flex;
  gap: 6px;
  flex-wrap: wrap;
  align-items: center;
  font-size: 13px;
}

.rule-badge {
  font-size: 11px;
  padding: 2px 7px;
  border-radius: 5px;
  background: var(--tile);
  color: var(--muted);
  font-weight: 550;
}

.rule-badge.warn {
  background: var(--warn-soft);
  color: var(--warn-text);
}

.rule-stat {
  margin-left: auto;
  font-size: 11px;
  color: var(--faint);
}

.event-rule-summary {
  font-size: 12px;
  line-height: 1.5;
  color: var(--muted);
  overflow-wrap: anywhere;
}

.event-rule-actions {
  display: flex;
  justify-content: flex-end;
  gap: 6px;
  padding-top: 2px;
}

.event-rule-action-btn {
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

.event-rule-action-btn:hover:not(:disabled) {
  background: var(--tile-hover);
  color: var(--text);
}

.event-rule-action-btn.danger-link {
  border-color: transparent;
  background: transparent;
  color: var(--danger-text);
}

.event-rule-action-btn.danger-link:hover:not(:disabled) {
  background: var(--danger-soft);
  border-color: var(--danger-border);
  color: var(--danger-hover);
}
</style>
