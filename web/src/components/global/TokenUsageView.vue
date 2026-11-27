<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { getTokenUsage } from '@/api'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import Icon from '@/components/common/Icon.vue'
import type { Bot, TokenUsageReport, TokenUsageTotals } from '@/types'
import { formatCount, formatErrorMessage } from '@/utils/format'
import { formatProtocolLabel } from '@/utils/settings'

const props = defineProps<{ bots?: Bot[] }>()
const emit = defineEmits<{ back: [] }>()

const periods = [
  { days: 1, label: '今日' },
  { days: 7, label: '近 7 天' },
  { days: 30, label: '近 30 天' },
  { days: 0, label: '全部' },
]
const metrics = [
  { key: 'total_tokens', label: '合计 Token' },
  { key: 'input_tokens', label: '输入 Token' },
  { key: 'output_tokens', label: '输出 Token' },
  { key: 'responses', label: '模型响应' },
] as const

const days = ref(7)
const groupBy = ref<'bot' | 'model'>('bot')
const report = ref<TokenUsageReport | null>(null)
const loading = ref(false)
const error = ref('')
let lastRequest = 0

const breakdown = computed(() => {
  if (!report.value) return []
  if (groupBy.value === 'bot') {
    return report.value.by_bot.map((bot) => ({
      key: bot.bot_id,
      name: bot.name,
      bot: props.bots?.find((entry) => entry.id === bot.bot_id),
      description: bot.archived ? '已删除的 Bot' : '',
      usage: bot,
    }))
  }
  return report.value.by_model.map((model) => ({
    key: JSON.stringify([model.provider_id, model.protocol, model.model_id]),
    name: model.model_id,
    bot: undefined,
    description: [model.provider_name || model.provider_id, formatProtocolLabel(model.protocol)]
      .filter(Boolean)
      .join(' · '),
    usage: model,
  }))
})

function metricValue(usage: TokenUsageTotals, key: typeof metrics[number]['key']): string {
  return key === 'responses' || usage.reported_responses > 0 ? formatCount(usage[key]) : '—'
}

async function load(): Promise<void> {
  const request = ++lastRequest
  loading.value = true
  error.value = ''
  let since = 0
  if (days.value) {
    const start = new Date()
    start.setHours(0, 0, 0, 0)
    start.setDate(start.getDate() - (days.value - 1))
    since = Math.floor(start.getTime() / 1000)
  }
  try {
    const result = await getTokenUsage(since)
    if (request === lastRequest) report.value = result
  } catch (err) {
    if (request === lastRequest) error.value = formatErrorMessage(err, '无法读取 Token 用量')
  } finally {
    if (request === lastRequest) loading.value = false
  }
}

watch(days, () => {
  report.value = null
  void load()
}, { immediate: true })
</script>

<template>
  <section class="global-hub token-usage" aria-labelledby="token-usage-title">
    <header class="global-hub-head">
      <div class="global-hub-title">
        <button class="icon-button mobile-only" type="button" aria-label="返回对话" @click="emit('back')">
          <Icon name="back" />
        </button>
        <h2 id="token-usage-title">Token 用量</h2>
      </div>
      <button class="usage-refresh" type="button" aria-label="刷新 Token 用量" :disabled="loading" @click="load">
        <Icon name="refresh" :size="15" /> <span>刷新</span>
      </button>
    </header>

    <div class="global-hub-body token-usage-body" :aria-busy="loading">
      <div class="global-hub-pills" role="group" aria-label="统计时间">
        <button
          v-for="period in periods"
          :key="period.days"
          type="button"
          class="global-filter-pill"
          :aria-pressed="days === period.days"
          @click="days = period.days"
        >
          {{ period.label }}
        </button>
      </div>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <div v-if="loading && !report" class="global-hub-empty" role="status">
        <p>正在读取 Token 用量…</p>
      </div>

      <template v-if="report">
        <dl class="token-usage-totals" aria-label="用量总览">
          <div v-for="metric in metrics" :key="metric.key">
            <dt>{{ metric.label }}</dt>
            <dd>{{ metricValue(report.total, metric.key) }}</dd>
          </div>
        </dl>
        <p
          v-if="report.total.responses > report.total.reported_responses"
          class="muted small token-usage-caption"
        >
          <Icon name="info" :size="13" />
          {{ formatCount(report.total.responses - report.total.reported_responses) }} 次响应未返回用量
        </p>

        <div v-if="!report.total.responses" class="global-hub-empty">
          <p>此时间范围内暂无用量记录</p>
        </div>
        <section v-else class="token-usage-breakdown" aria-label="用量明细">
          <div class="global-hub-pills" role="group" aria-label="明细分组">
            <button type="button" class="global-filter-pill" :aria-pressed="groupBy === 'bot'" @click="groupBy = 'bot'">
              按 Bot
            </button>
            <button type="button" class="global-filter-pill" :aria-pressed="groupBy === 'model'" @click="groupBy = 'model'">
              按模型
            </button>
          </div>
          <div class="token-usage-list">
            <div class="token-usage-row token-usage-head" aria-hidden="true">
              <span>{{ groupBy === 'bot' ? 'Bot' : '模型' }}</span>
              <span v-for="metric in metrics" :key="metric.key">{{ metric.label }}</span>
            </div>
            <div v-for="row in breakdown" :key="row.key" class="token-usage-row">
              <div class="token-usage-name">
                <BotAvatar v-if="row.bot" class="usage-bot" :id="row.bot.id" :appearance="row.bot.appearance" static />
                <div>
                  <strong>{{ row.name }}</strong>
                  <small v-if="row.description" class="muted">{{ row.description }}</small>
                  <small v-if="row.usage.responses > row.usage.reported_responses" class="muted">
                    {{ formatCount(row.usage.responses - row.usage.reported_responses) }} 次未返回用量
                  </small>
                </div>
              </div>
              <dl class="token-usage-values">
                <div v-for="metric in metrics" :key="metric.key">
                  <dt>{{ metric.label }}</dt>
                  <dd>{{ metricValue(row.usage, metric.key) }}</dd>
                </div>
              </dl>
            </div>
          </div>
        </section>
      </template>
    </div>
  </section>
</template>
