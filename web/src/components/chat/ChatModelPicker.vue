<script setup lang="ts">
import { onMounted, ref, useId } from 'vue'
import type { DarkSelectOption } from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'

const props = defineProps<{
  options: DarkSelectOption[]
  value: string
}>()

const emit = defineEmits<{
  close: []
  change: [value: string]
}>()

const dialog = ref<HTMLDialogElement | null>(null)
const titleId = useId()

onMounted(() => dialog.value?.showModal?.())

function pick(value: string): void {
  emit('close')
  if (value !== props.value) emit('change', value)
}

function closeOutside(event: MouseEvent): void {
  if (event.target === dialog.value) emit('close')
}
</script>

<template>
  <Teleport to="body">
    <dialog
      ref="dialog"
      class="chat-model-picker"
      :aria-labelledby="titleId"
      @cancel.prevent="emit('close')"
      @click="closeOutside"
    >
      <div class="chat-model-picker-content">
        <h2 :id="titleId">选择对话模型</h2>
        <button
          v-for="option in options"
          :key="option.value"
          type="button"
          :aria-pressed="option.value === value"
          :autofocus="option.value === value"
          :title="option.group"
          @click="pick(option.value)"
        >
          <Icon name="sparkle" :size="17" />
          <span>{{ option.label }}</span>
          <Icon v-if="option.value === value" name="check" :size="15" />
        </button>
      </div>
    </dialog>
  </Teleport>
</template>

<style scoped>
.chat-model-picker {
  inset: 82px 16px auto;
  width: min(540px, calc(100vw - 32px));
  max-height: calc(100dvh - 164px);
  margin: 0 auto;
  padding: 0;
  overflow: auto;
  border: 1px solid var(--menu-line);
  border-radius: 12px;
  background: var(--menu);
  color: var(--text);
  box-shadow: 0 8px 24px rgb(5 7 5 / 35%);
}

.chat-model-picker::backdrop {
  background: transparent;
}

.chat-model-picker-content {
  padding: 5px;
}

.chat-model-picker h2 {
  margin: 0 5px 4px;
  padding: 6px 2px;
  border-bottom: 1px solid var(--line);
  color: var(--faint);
  font-size: 12px;
}

.chat-model-picker button {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  min-height: 44px;
  padding: 6px 10px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  text-align: left;
}

.chat-model-picker button span {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}

.chat-model-picker button[aria-pressed='true'] {
  background: var(--accent-soft);
  color: var(--accent);
}
</style>
