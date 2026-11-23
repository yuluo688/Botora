<script setup lang="ts">
import { onMounted, ref } from 'vue'

const props = withDefaults(
  defineProps<{
    title: string
    text: string
    confirm?: string
    busy?: boolean
    error?: string
  }>(),
  {
    confirm: '删除',
    busy: false,
    error: '',
  },
)

const emit = defineEmits<{
  confirm: []
  close: []
}>()

const dialog = ref<HTMLDialogElement | null>(null)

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
      class="confirm-dialog"
      aria-labelledby="confirm-title"
      @cancel="handleCancel"
    >
      <h2 id="confirm-title">{{ title }}</h2>
      <p>{{ text }}</p>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <footer>
        <button type="button" :disabled="busy" autofocus @click="emit('close')">取消</button>
        <button type="button" class="danger-button" :disabled="busy" @click="emit('confirm')">
          {{ busy ? '处理中…' : confirm }}
        </button>
      </footer>
    </dialog>
  </Teleport>
</template>
