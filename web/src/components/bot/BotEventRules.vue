<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { auditEventRules, deleteEventRule, listEventRules, saveEventRule } from '@/api'
import DarkSelect, { type DarkSelectOption } from '@/components/common/DarkSelect.vue'
import { useLocale } from '@/composables/useLocale'
import { formatErrorMessage } from '@/utils/format'
import type { EventRuleItem, RuleActionType, RuleAuditItem, RuleLogicType } from '@/types'

const props = defineProps<{
  botId: string
}>()

const { t } = useLocale()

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

const topicOptions = computed<DarkSelectOption[]>(() => [
  { value: 'task.completed', label: t('eventRules.topic.taskCompleted') },
  { value: 'task.failed', label: t('eventRules.topic.taskFailed') },
  { value: 'memory.updated', label: t('eventRules.topic.memoryUpdated') },
  { value: 'skill.updated', label: t('eventRules.topic.skillUpdated') },
  { value: 'workspace.changed', label: t('eventRules.topic.workspaceChanged') },
  { value: 'browser.event', label: t('eventRules.topic.browserEvent') },
])

const logicOptions = computed<DarkSelectOption[]>(() => [
  { value: 'single', label: t('eventRules.logic.single') },
  { value: 'or', label: t('eventRules.logic.or') },
  { value: 'and', label: t('eventRules.logic.and') },
  { value: 'chain', label: t('eventRules.logic.chain') },
])

const actionOptions = computed<DarkSelectOption[]>(() => [
  { value: 'enqueue_task', label: t('eventRules.action.enqueueTask') },
  { value: 'save_memory', label: t('eventRules.action.saveMemory') },
  { value: 'emit_event', label: t('eventRules.action.emitEvent') },
])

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
      ? { content: actionGoal.value.trim() || t('eventRules.defaultMemoryContent') }
      : { goal: actionGoal.value.trim() || t('eventRules.defaultGoal') }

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
      <h4>{{ t('eventRules.title') }}</h4>
      <p class="event-rules-hint">
        {{ t('eventRules.descPrefix') }}<code>expr</code>{{ t('eventRules.descSuffix') }}
      </p>
    </div>

    <form class="event-rule-form" @submit.prevent="createRule">
      <input
        v-model="name"
        class="event-rule-name"
        type="text"
        maxlength="60"
        :placeholder="t('eventRules.namePlaceholder')"
      >
      <DarkSelect v-model="topic" :options="topicOptions" :aria-label="t('eventRules.listenEventAria')" />
      <DarkSelect v-model="logicType" :options="logicOptions" :aria-label="t('eventRules.logicModeAria')" />
      <input v-model="conditionExpr" type="text" :placeholder="t('eventRules.conditionPlaceholder')">
      <DarkSelect v-model="actionType" :options="actionOptions" :aria-label="t('eventRules.actionAria')" />
      <div class="event-rule-submit-row">
        <input v-model="actionGoal" type="text" maxlength="300" :placeholder="t('eventRules.goalPlaceholder')">
        <button type="submit" class="accent event-rule-submit" :disabled="!name.trim() || loading">
          {{ t('eventRules.addRule') }}
        </button>
      </div>
    </form>

    <p v-if="notice" class="event-rules-notice error">{{ notice }}</p>

    <ul v-if="rules.length" class="event-rule-list">
      <li v-for="rule in rules" :key="rule.id" class="event-rule-card">
        <div class="event-rule-meta">
          <strong>{{ rule.name }}</strong>
          <span class="rule-badge">{{ rule.logic_type.toUpperCase() }}</span>
          <span class="rule-badge">{{ rule.enabled ? t('common.enable') : t('common.pause') }}</span>
          <span v-if="rule.id && audits[rule.id]?.status === 'dead'" class="rule-badge warn">{{ t('eventRules.deadBadge') }}</span>
          <span class="rule-stat">{{ t('eventRules.ruleStats', { hit: rule.hit_count || 0, pass: rule.pass_count || 0, inhibited: rule.inhibited_count || 0 }) }}</span>
        </div>
        <div class="event-rule-summary">
          {{ t('eventRules.triggerPrefix') }}{{ (rule.triggers || []).map(tr => tr.topic).join(' -> ') }}{{ t('eventRules.conditionPrefix') }}<code>{{ rule.condition_expr }}</code>
        </div>
        <div class="event-rule-actions">
          <button type="button" class="event-rule-action-btn" @click="toggleRule(rule)">
            {{ rule.enabled ? t('common.pause') : t('common.enable') }}
          </button>
          <button type="button" class="event-rule-action-btn danger-link" @click="removeRule(rule.id)">
            {{ t('common.delete') }}
          </button>
        </div>
      </li>
    </ul>
    <p v-else class="event-rules-empty">{{ t('eventRules.empty') }}</p>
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
