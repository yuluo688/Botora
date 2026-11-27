<script setup lang="ts">
import Icon from '@/components/common/Icon.vue'
import type { MessageSubmissionState } from '@/types'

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
    <strong><Icon name="info" :size="15" />发送结果待确认</strong>
    <p>消息可能已经提交。</p>
    <p v-if="submission.request?.text && submission.request.text !== draft.trim()" class="preserve">
      待确认消息：{{ submission.request.text }}
    </p>
    <div class="send-error-actions">
      <button type="button" aria-label="放弃确认" :disabled="submission.busy" @click="emit('abandon')">
        放弃
      </button>
      <button
        type="button"
        class="accent"
        aria-label="重试确认原消息"
        :disabled="!canSend || submission.busy"
        @click="emit('retry')"
      >
        重试确认
      </button>
    </div>
  </div>
</template>
