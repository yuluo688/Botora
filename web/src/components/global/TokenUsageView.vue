<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { getTokenUsage } from '@/api'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import type { Bot, ChatGPTOAuthState, ModelProvider, TokenUsageReport, TokenUsageTotals } from '@/types'
import { formatCount, formatErrorMessage } from '@/utils/format'
import { CHATGPT_USAGE_MANAGE_URL, formatProtocolLabel, normalizeAuthType } from '@/utils/settings'

const props = defineProps<{
  bots?: Bot[]
  providers?: ModelProvider[]
  chatgptOAuth?: ChatGPTOAuthState | null
}>()

const { t } = useLocale()

const hasChatGPTPlanProvider = computed(() =>
  (props.providers ?? []).some((p) => normalizeAuthType(p.auth_type) === 'chatgpt_oauth'),
)
const usageManageUrl = computed(() => props.chatgptOAuth?.usage_manage_url || CHATGPT_USAGE_MANAGE_URL)

const periods = computed(() => [
  { days: 1, label: t('usage.period.1d') },
  { days: 7, label: t('usage.period.7d') },
  { days: 30, label: t('usage.period.30d') },
  { days: 0, label: t('common.all') },
])
const metrics = computed(() => [
  { key: 'total_tokens', label: t('usage.metric.totalTokens') },
  { key: 'input_tokens', label: t('usage.metric.inputTokens') },
  { key: 'output_tokens', label: t('usage.metric.outputTokens') },
  { key: 'responses', label: t('usage.metric.responses') },
] as const)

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
      description: bot.archived ? t('usage.deletedBot') : '',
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

function metricValue(usage: TokenUsageTotals, key: 'total_tokens' | 'input_tokens' | 'output_tokens' | 'responses'): string {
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
    if (request === lastRequest) error.value = formatErrorMessage(err, t('usage.loadError'))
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
        <h2 id="token-usage-title">{{ t('usage.title') }}</h2>
      </div>
      <button class="usage-refresh" type="button" :aria-label="t('usage.refreshAria')" :disabled="loading" @click="load">
        <Icon name="refresh" :size="15" /> <span>{{ t('common.refresh') }}</span>
      </button>
    </header>

    <div class="global-hub-body token-usage-body" :aria-busy="loading">
      <div v-if="hasChatGPTPlanProvider" class="chatgpt-usage-plan-banner" role="note">
        <div>
          <strong>{{ t('chat.usingChatgptPlan') }}</strong>
          <p class="muted small">
            {{ t('usage.planBannerNote') }}
          </p>
        </div>
        <a
          class="chatgpt-usage-link"
          :href="usageManageUrl"
          target="_blank"
          rel="noopener noreferrer"
        >
          <span>{{ t('chat.manageUsage') }}</span>
          <Icon name="external" :size="12" />
        </a>
      </div>
      <div class="global-hub-pills" role="group" :aria-label="t('usage.timeRangeAria')">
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
        <p>{{ t('usage.loading') }}</p>
      </div>

      <template v-if="report">
        <dl class="token-usage-totals" :aria-label="t('usage.totalsAria')">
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
          {{ t('task.unreportedUsageCount', { count: formatCount(report.total.responses - report.total.reported_responses) }) }}
        </p>

        <div v-if="!report.total.responses" class="global-hub-empty">
          <p>{{ t('usage.emptyRange') }}</p>
        </div>
        <section v-else class="token-usage-breakdown" :aria-label="t('usage.breakdownAria')">
          <div class="global-hub-pills" role="group" :aria-label="t('usage.groupByAria')">
            <button type="button" class="global-filter-pill" :aria-pressed="groupBy === 'bot'" @click="groupBy = 'bot'">
              {{ t('usage.byBot') }}
            </button>
            <button type="button" class="global-filter-pill" :aria-pressed="groupBy === 'model'" @click="groupBy = 'model'">
              {{ t('usage.byModel') }}
            </button>
          </div>
          <div class="token-usage-list">
            <div class="token-usage-row token-usage-head" aria-hidden="true">
              <span>{{ groupBy === 'bot' ? t('common.bot') : t('usage.modelLabel') }}</span>
              <span v-for="metric in metrics" :key="metric.key">{{ metric.label }}</span>
            </div>
            <div v-for="row in breakdown" :key="row.key" class="token-usage-row">
              <div class="token-usage-name">
                <BotAvatar v-if="row.bot" class="usage-bot" :id="row.bot.id" :appearance="row.bot.appearance" static />
                <div>
                  <strong>{{ row.name }}</strong>
                  <small v-if="row.description" class="muted">{{ row.description }}</small>
                  <small v-if="row.usage.responses > row.usage.reported_responses" class="muted">
                    {{ t('task.unreportedUsageCount', { count: formatCount(row.usage.responses - row.usage.reported_responses) }) }}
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
