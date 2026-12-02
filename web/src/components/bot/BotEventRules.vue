<script setup lang="ts">
import { ref, watch } from 'vue'
import { auditEventRules, deleteEventRule, listEventRules, saveEventRule } from '@/api'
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

const TOPIC_OPTIONS = [
  { value: 'task.completed', label: '任务完成 (task.completed)' },
  { value: 'task.failed', label: '任务失败 (task.failed)' },
  { value: 'memory.updated', label: '记忆更新 (memory.updated)' },
  { value: 'skill.updated', label: '技能进化 (skill.updated)' },
  { value: 'workspace.changed', label: '工作区文件变化 (workspace.changed)' },
  { value: 'browser.event', label: '浏览器事件 (browser.event)' },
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
      <p class="hint">基于沙盒化 `expr` 表达式监听任务、记忆、工作区与浏览器事件并自动串联后续流程。</p>
    </div>

    <form class="event-rule-form" @submit.prevent="createRule">
      <input v-model="name" type="text" maxlength="60" placeholder="规则名称（如：任务失败自动复盘）">
      <select v-model="topic" aria-label="监听事件">
        <option v-for="opt in TOPIC_OPTIONS" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
      </select>
      <select v-model="logicType" aria-label="逻辑模式">
        <option value="single">单事件触发</option>
        <option value="or">任一满足 (OR)</option>
        <option value="and">窗口汇合 (AND)</option>
        <option value="chain">有序链式 (CHAIN)</option>
      </select>
      <input v-model="conditionExpr" type="text" placeholder="expr 条件表达式（默认 true）">
      <select v-model="actionType" aria-label="触发动作">
        <option value="enqueue_task">派发 Bot 任务</option>
        <option value="save_memory">写入长期记忆</option>
        <option value="emit_event">转发新事件</option>
      </select>
      <input v-model="actionGoal" type="text" maxlength="300" placeholder="执行目标 / 记忆正文">
      <button type="submit" :disabled="!name.trim() || loading">新增规则</button>
    </form>

    <p v-if="notice" class="hint error">{{ notice }}</p>

    <ul v-if="rules.length" class="event-rule-list">
      <li v-for="rule in rules" :key="rule.id" class="event-rule-card">
        <div class="event-rule-meta">
          <strong>{{ rule.name }}</strong>
          <span class="rule-badge">{{ rule.logic_type.toUpperCase() }}</span>
          <span class="rule-badge">{{ rule.enabled ? '启用' : '暂停' }}</span>
          <span v-if="rule.id && audits[rule.id]?.status === 'dead'" class="rule-badge warn">长期未命中</span>
          <span class="rule-stat">命中 {{ rule.hit_count || 0 }} · 放行 {{ rule.pass_count || 0 }} · 抑制 {{ rule.inhibited_count || 0 }}</span>
        </div>
        <div class="hint small">
          监听: {{ (rule.triggers || []).map(t => t.topic).join(' -> ') }} · 条件: <code>{{ rule.condition_expr }}</code>
        </div>
        <div class="event-rule-actions">
          <button type="button" class="secondary" @click="toggleRule(rule)">{{ rule.enabled ? '暂停' : '启用' }}</button>
          <button type="button" class="danger-link" @click="removeRule(rule.id)">删除</button>
        </div>
      </li>
    </ul>
    <p v-else class="hint small">暂无事件驱动规则。</p>
  </div>
</template>

<style scoped>
.event-rules-box {
  margin-top: 20px;
  padding-top: 16px;
  border-top: 1px solid var(--border);
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.event-rules-head h4 {
  margin: 0 0 4px;
  font-size: 14px;
}
.event-rule-form {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
}
.event-rule-form input[type='text'] {
  flex: 1 1 170px;
  min-width: 0;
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
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm, 8px);
  display: flex;
  flex-direction: column;
  gap: 6px;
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
  padding: 1px 6px;
  border-radius: 4px;
  background: var(--surface-alt, rgba(128, 128, 128, 0.14));
}
.rule-badge.warn {
  background: rgba(245, 158, 11, 0.2);
}
.rule-stat {
  margin-left: auto;
  font-size: 12px;
  color: var(--ink-muted);
}
.event-rule-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
.danger-link {
  color: var(--danger, #ef4444);
}
</style>
