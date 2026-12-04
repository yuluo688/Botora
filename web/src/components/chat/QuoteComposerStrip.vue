<script setup lang="ts">
import { computed } from 'vue'
import Icon from '@/components/common/Icon.vue'
import type { MessageQuote } from '@/types'
import { formatQuotePreview, formatQuoteSender } from '@/utils/quote'

const props = withDefaults(
  defineProps<{
    quote: MessageQuote | null
    fallbackSender?: string
  }>(),
  {
    fallbackSender: '',
  },
)

const emit = defineEmits<{
  clear: []
}>()

const senderLabel = computed(() =>
  props.quote ? formatQuoteSender(props.quote, props.fallbackSender) : '',
)
const srLabel = computed(() =>
  props.quote?.role === 'user' ? '引用你的消息' : '引用回复',
)
const previewText = computed(() =>
  props.quote ? formatQuotePreview(props.quote.text) : '',
)
</script>

<template>
  <div v-if="quote" class="quote-strip">
    <Icon name="quote" :size="14" />
    <span class="sr-only">{{ srLabel }}</span>
    <span v-if="senderLabel" class="quote-sender">{{ senderLabel }}</span>
    <span class="quote-excerpt">{{ previewText }}</span>
    <button type="button" aria-label="取消引用" @click="emit('clear')">
      <Icon name="close" :size="12" />
    </button>
  </div>
</template>
