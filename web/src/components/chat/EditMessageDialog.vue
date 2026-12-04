<script setup lang="ts">
import { onMounted, ref, useId } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import type { MessageQuote } from '@/types'
import QuoteComposerStrip from './QuoteComposerStrip.vue'

const { t } = useLocale()

const props = withDefaults(
  defineProps<{
    text: string
    quote?: MessageQuote
    fallbackSender?: string
    canSend: boolean
  }>(),
  {
    quote: undefined,
    fallbackSender: '',
  },
)

const emit = defineEmits<{
  close: []
  send: [message: string, quote?: MessageQuote]
}>()

const dialog = ref<HTMLDialogElement | null>(null)
const draft = ref(props.text)
const activeQuote = ref<MessageQuote | undefined>(props.quote)
const titleId = useId()
const descriptionId = useId()

onMounted(() => dialog.value?.showModal?.())

function submit(): void {
  if (props.canSend && draft.value.trim()) emit('send', draft.value, activeQuote.value)
}
</script>

<template>
  <Teleport to="body">
    <dialog
      ref="dialog"
      class="edit-message-dialog"
      :aria-labelledby="titleId"
      :aria-describedby="descriptionId"
      @cancel.prevent="emit('close')"
    >
      <form @submit.prevent="submit">
        <header class="modal-header">
          <div class="modal-title">
            <span class="modal-glyph"><Icon name="rename" :size="17" /></span>
            <h2 :id="titleId">{{ t('chat.editMessageTitle') }}</h2>
          </div>
          <button class="icon-button" type="button" :aria-label="t('common.close')" @click="emit('close')">
            <Icon name="close" :size="16" />
          </button>
        </header>
        <div class="edit-message-body">
          <QuoteComposerStrip
            v-if="activeQuote"
            :quote="activeQuote"
            :fallback-sender="fallbackSender"
            class="edit-message-quote"
            @clear="activeQuote = undefined"
          />
          <textarea v-model="draft" autofocus :aria-label="t('chat.messageContentAria')" />
          <p :id="descriptionId">{{ t('chat.editResendHint') }}</p>
        </div>
        <footer>
          <button type="button" @click="emit('close')">{{ t('common.cancel') }}</button>
          <button type="submit" class="accent" :disabled="!canSend || !draft.trim()">{{ t('chat.saveAndResend') }}</button>
        </footer>
      </form>
    </dialog>
  </Teleport>
</template>

<style scoped>
.edit-message-dialog {
  width: min(658px, calc(100vw - 32px));
  max-height: calc(100dvh - 32px);
  padding: 0;
  border: 1px solid var(--menu-line);
  border-radius: 16px;
  background: var(--menu);
  color: var(--text);
  box-shadow: var(--shadow-dialog);
}

.edit-message-dialog::backdrop {
  background: var(--scrim);
}

.edit-message-dialog header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  min-height: 66px;
  padding: 0 24px;
  border-bottom: 1px solid var(--line);
}

.edit-message-body {
  padding: 20px 24px 30px;
}

.edit-message-quote {
  margin: 0 0 12px;
}

.edit-message-body textarea {
  display: block;
  width: 100%;
  height: 120px;
  padding: 12px 14px;
  border-radius: 10px;
  background: var(--main);
  color: var(--text);
  font-size: 15px;
  line-height: 24px;
  resize: vertical;
}

.edit-message-body p {
  margin: 16px 0 0;
  color: var(--muted);
  font-size: 13px;
  line-height: 20px;
}

.edit-message-dialog footer {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
  min-height: 64px;
  padding: 12px 24px;
  border-top: 1px solid var(--line);
}

.edit-message-dialog footer button {
  min-width: 90px;
}

.edit-message-dialog footer button[type='button'] {
  border-color: var(--line-strong);
}

.edit-message-dialog footer button[type='submit'] {
  min-width: 134px;
}

@media (max-width: 540px) {
  .edit-message-dialog header,
  .edit-message-body,
  .edit-message-dialog footer {
    padding-inline: 16px;
  }
}
</style>
