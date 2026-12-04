<script setup lang="ts">
import { computed, onMounted, ref, useId } from 'vue'
import { useLocale } from '@/composables/useLocale'
import Icon from './Icon.vue'

const { t } = useLocale()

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
const confirmLabel = computed(() => props.confirm || t('common.delete'))
const cancelLabel = computed(() => props.cancel || t('common.cancel'))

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
        <button type="button" class="icon-button" :aria-label="t('common.close')" :disabled="busy" @click="emit('close')">
          <Icon name="close" :size="17" />
        </button>
      </header>
      <div class="action-dialog-body">
        <p :id="descriptionId">{{ text }}</p>
        <p v-if="error" class="error" role="alert">{{ error }}</p>
      </div>
      <footer class="action-dialog-actions">
        <button type="button" class="secondary-action" :disabled="busy" autofocus @click="emit('close')">{{ cancelLabel }}</button>
        <button type="button" :class="tone === 'primary' ? 'accent' : 'danger-button'" :disabled="busy" @click="emit('confirm')">
          {{ busy ? t('common.processing') : confirmLabel }}
        </button>
      </footer>
    </dialog>
  </Teleport>
</template>
