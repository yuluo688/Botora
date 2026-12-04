<script setup lang="ts">
import { onMounted, ref, useId } from 'vue'
import Icon from '@/components/common/Icon.vue'

const props = defineProps<{
  kind: string
  host: string
  message: string
  isNarrow: boolean
}>()

const text = defineModel<string>({ required: true })
const emit = defineEmits<{
  accept: [text: string]
  dismiss: []
}>()

const dialog = ref<HTMLDialogElement | null>(null)
const titleId = useId()
const descriptionId = useId()

function close(): void {
  if (props.kind === 'alert') emit('accept', text.value)
  else emit('dismiss')
}

onMounted(() => {
  dialog.value?.showModal?.()
})
</script>

<template>
  <Teleport to="body">
    <dialog
      ref="dialog"
      class="browser-dialog action-dialog action-dialog--divided"
      :class="{ 'browser-dialog--prompt': kind === 'prompt' }"
      :aria-labelledby="titleId"
      :aria-describedby="descriptionId"
      @cancel.prevent="close"
    >
      <form class="browser-dialog-form" @submit.prevent="emit('accept', text)">
        <header class="action-dialog-title">
          <span class="modal-glyph"><Icon name="globe" :size="16" /></span>
          <h2 :id="titleId">
            网页提示 · {{ isNarrow ? (host || '当前页面') : kind === 'alert' ? '通知' : kind === 'prompt' ? '输入' : '确认' }}
          </h2>
          <button v-if="!isNarrow" class="icon-button" type="button" aria-label="关闭" @click="close">
            <Icon name="close" :size="17" />
          </button>
        </header>
        <div class="action-dialog-body">
          <p v-if="!isNarrow" class="browser-dialog-host">{{ host || '当前页面' }}</p>
          <p :id="descriptionId">{{ message }}</p>
          <input
            v-if="kind === 'prompt'"
            v-model="text"
            aria-label="网页提示的输入"
            maxlength="160"
            autocomplete="off"
            autofocus
          >
        </div>
        <footer class="action-dialog-actions">
          <button
            v-if="kind !== 'alert'"
            type="button"
            class="secondary-action"
            :autofocus="kind !== 'prompt'"
            @click="emit('dismiss')"
          >
            取消
          </button>
          <button class="accent" type="submit" :autofocus="kind === 'alert'">确定</button>
        </footer>
      </form>
    </dialog>
  </Teleport>
</template>

<style scoped>
.browser-dialog {
  width: 478px;
}

.browser-dialog--prompt {
  min-height: 305px;
}

.browser-dialog-form {
  display: flex;
  flex: 1;
  flex-direction: column;
}

.action-dialog-body .browser-dialog-host {
  margin-bottom: 11px;
  color: var(--faint);
  font-size: 13px;
  line-height: 21px;
}

.browser-dialog-host + p {
  color: var(--text);
  font-size: 15px;
  line-height: 24px;
}

.action-dialog-body input {
  height: 42px;
  margin-top: 15px;
}

@media (min-width: 851px) {
  .action-dialog-actions {
    gap: 11px;
  }

  .action-dialog-actions .secondary-action {
    min-width: 92px;
  }

  .action-dialog-actions .accent {
    min-width: 108px;
  }
}

@media (max-width: 850px) {
  .browser-dialog {
    min-height: 229px;
  }

  .browser-dialog--prompt {
    min-height: 289px;
  }
}
</style>
