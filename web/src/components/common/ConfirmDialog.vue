<script setup lang="ts">
import { onMounted, ref, useId } from 'vue'
import Icon from './Icon.vue'

const props = withDefaults(
  defineProps<{
    title: string
    text: string
    confirm?: string
    cancel?: string
    icon?: string
    tone?: 'danger' | 'primary'
    busy?: boolean
    error?: string
  }>(),
  {
    confirm: '删除',
    cancel: '取消',
    icon: 'delete',
    tone: 'danger',
    busy: false,
    error: '',
  },
)

const emit = defineEmits<{
  confirm: []
  close: []
}>()

const dialog = ref<HTMLDialogElement | null>(null)
const titleId = useId()
const descriptionId = useId()

function handleCancel(event: Event): void {
  if (props.busy) {
    event.preventDefault()
    return
  }
  emit('close')
}

onMounted(() => {
  dialog.value?.showModal?.()
})
</script>

<template>
  <Teleport to="body">
    <dialog
      ref="dialog"
      class="confirm-dialog action-dialog"
      :class="{ 'action-dialog--divided': tone === 'primary' }"
      :aria-labelledby="titleId"
      :aria-describedby="descriptionId"
      @cancel="handleCancel"
    >
      <header class="action-dialog-title">
        <span class="modal-glyph" :class="{ 'confirm-glyph': tone === 'danger' }">
          <Icon :name="icon" :size="16" />
        </span>
        <h2 :id="titleId">{{ title }}</h2>
        <button type="button" class="icon-button" aria-label="关闭" :disabled="busy" @click="emit('close')">
          <Icon name="close" :size="17" />
        </button>
      </header>
      <div class="action-dialog-body">
        <p :id="descriptionId">{{ text }}</p>
        <p v-if="error" class="error" role="alert">{{ error }}</p>
      </div>
      <footer class="action-dialog-actions">
        <button type="button" class="secondary-action" :disabled="busy" autofocus @click="emit('close')">{{ cancel }}</button>
        <button type="button" :class="tone === 'primary' ? 'accent' : 'danger-button'" :disabled="busy" @click="emit('confirm')">
          {{ busy ? '处理中…' : confirm }}
        </button>
      </footer>
    </dialog>
  </Teleport>
</template>
