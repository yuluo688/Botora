<script setup lang="ts">
import { computed, onMounted, ref, useId } from 'vue'
import type { DarkSelectOption } from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import { getChatReasoningEffortOptions } from '@/utils/settings'

const { t } = useLocale()
const reasoningEffortOptions = computed(() => getChatReasoningEffortOptions())

const props = withDefaults(
  defineProps<{
    options: DarkSelectOption[]
    value: string
    effort?: string
    disabled?: boolean
  }>(),
  {
    effort: '',
    disabled: false,
  },
)

const emit = defineEmits<{
  close: []
  change: [value: string]
  'change-effort': [value: string]
}>()

const dialog = ref<HTMLDialogElement | null>(null)
const titleId = useId()

onMounted(() => dialog.value?.showModal?.())

function pick(value: string): void {
  emit('close')
  if (value !== props.value) emit('change', value)
}

function pickEffort(value: string): void {
  if (props.disabled) return
  if (value !== props.effort) emit('change-effort', value)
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
        <div class="chat-model-picker-head">
          <h2 :id="titleId">{{ t('chat.chooseChatModel') }}</h2>
          <button
            type="button"
            class="chat-model-picker-close"
            :aria-label="t('common.close')"
            @click="emit('close')"
          >
            <Icon name="close" :size="14" />
          </button>
        </div>
        <button
          v-for="option in options"
          :key="option.value"
          type="button"
          class="chat-model-option"
          :aria-pressed="option.value === value"
          :autofocus="option.value === value"
          :title="option.group"
          @click="pick(option.value)"
        >
          <Icon name="sparkle" :size="17" />
          <span>{{ option.label }}</span>
          <Icon v-if="option.value === value" name="check" :size="15" />
        </button>

        <div class="chat-model-picker-effort" role="group" :aria-label="t('chat.reasoningEffort')">
          <p class="chat-model-picker-subhead">{{ t('chat.reasoningEffort') }}</p>
          <div class="chat-model-effort-grid">
            <button
              v-for="opt in reasoningEffortOptions"
              :key="opt.value || 'default'"
              type="button"
              class="chat-effort-chip"
              :aria-pressed="opt.value === effort"
              :disabled="disabled"
              @click="pickEffort(opt.value)"
            >
              {{ opt.label }}
            </button>
          </div>
        </div>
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
  box-shadow: var(--shadow-menu);
}

.chat-model-picker::backdrop {
  background: transparent;
}

.chat-model-picker-content {
  padding: 5px;
}

.chat-model-picker-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin: 0 5px 4px;
  padding: 4px 2px 6px;
  border-bottom: 1px solid var(--line);
}

.chat-model-picker h2 {
  margin: 0;
  color: var(--faint);
  font-size: 12px;
}

.chat-model-picker-close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  min-height: 28px;
  padding: 0;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: var(--muted);
}

.chat-model-picker-close:hover {
  background: var(--tile-hover);
  color: var(--text);
}

.chat-model-option {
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

.chat-model-option span {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}

.chat-model-option[aria-pressed='true'] {
  background: var(--accent-soft);
  color: var(--accent);
}

.chat-model-picker-effort {
  margin: 6px 5px 2px;
  padding: 8px 4px 4px;
  border-top: 1px solid var(--line);
}

.chat-model-picker-subhead {
  margin: 0 0 8px;
  color: var(--faint);
  font-size: 12px;
}

.chat-model-effort-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.chat-effort-chip {
  min-height: 34px;
  padding: 4px 10px;
  border-radius: 999px;
  border: 1px solid var(--line);
  background: var(--surface);
  color: var(--muted);
  font-size: 12px;
}

.chat-effort-chip[aria-pressed='true'] {
  border-color: var(--accent-border);
  background: var(--accent-soft);
  color: var(--accent);
}
</style>
