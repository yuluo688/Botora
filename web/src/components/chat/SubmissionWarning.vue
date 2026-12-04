<script setup lang="ts">
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import type { MessageSubmissionState } from '@/types'

const { t } = useLocale()

defineProps<{
  submission: MessageSubmissionState
  draft: string
  canSend: boolean
}>()

const emit = defineEmits<{
  retry: []
  abandon: []
}>()
</script>

<template>
  <div class="send-error" role="alert" :title="submission.error">
    <strong><Icon name="info" :size="15" />{{ t('chat.submissionPendingTitle') }}</strong>
    <p>{{ t('chat.submissionPendingHint') }}</p>
    <p v-if="submission.request?.text && submission.request.text !== draft.trim()" class="preserve">
      {{ t('chat.submissionPendingText', { text: submission.request.text }) }}
    </p>
    <div class="send-error-actions">
      <button type="button" :aria-label="t('chat.abandonConfirmAria')" :disabled="submission.busy" @click="emit('abandon')">
        {{ t('chat.abandon') }}
      </button>
      <button
        type="button"
        class="accent"
        :aria-label="t('chat.retryConfirmAria')"
        :disabled="!canSend || submission.busy"
        @click="emit('retry')"
      >
        {{ t('chat.retryConfirm') }}
      </button>
    </div>
  </div>
</template>
