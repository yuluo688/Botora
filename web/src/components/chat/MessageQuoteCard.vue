<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import type { MessageQuote } from '@/types'
import { formatQuotePreview, formatQuoteSender } from '@/utils/quote'

const { t } = useLocale()

const props = withDefaults(
  defineProps<{
    quote: MessageQuote
    fallbackSender?: string
    onJump?: (quote: MessageQuote) => boolean
  }>(),
  {
    fallbackSender: '',
    onJump: undefined,
  },
)

const expanded = ref(false)
watch(
  () => props.quote,
  () => {
    expanded.value = false
  },
)

const senderLabel = computed(() => formatQuoteSender(props.quote, props.fallbackSender))
const displayText = computed(() =>
  expanded.value ? props.quote.text : formatQuotePreview(props.quote.text),
)

function handleClick(): void {
  if (props.onJump?.(props.quote)) return
  expanded.value = !expanded.value
}
</script>

<template>
  <button
    type="button"
    class="message-quote-card"
    :class="{ expanded }"
    :aria-expanded="expanded"
    :title="expanded ? t('chat.collapseQuote') : t('chat.expandOrJumpQuote')"
    @click.stop="handleClick"
  >
    <Icon name="quote" :size="12" class="message-quote-icon" />
    <span class="message-quote-body">
      <strong v-if="senderLabel" class="message-quote-sender">{{ senderLabel }}：</strong>
      <span class="message-quote-text">{{ displayText }}</span>
    </span>
  </button>
</template>
