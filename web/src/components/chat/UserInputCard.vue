<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { submitTaskInput } from '@/api'
import Icon from '@/components/common/Icon.vue'
import { formatErrorMessage } from '@/utils/format'
import type { UserInputPrompt, UserInputReceipt } from '@/types'

const props = withDefaults(
  defineProps<{
    taskId: string
    taskVersion?: number
    prompt?: UserInputPrompt | null
    receipt?: UserInputReceipt | null
    disabled?: boolean
  }>(),
  {
    taskVersion: 0,
    prompt: null,
    receipt: null,
    disabled: false,
  },
)

const emit = defineEmits<{
  submitted: []
}>()

const selectedIds = ref<string[]>([])
const customActive = ref(false)
const customText = ref('')
const fieldValues = reactive<Record<string, string>>({})
const revealedFields = reactive<Record<string, boolean>>({})
const submitting = ref(false)
const errorMessage = ref('')

const letterFor = (idx: number): string => String.fromCharCode(65 + idx)

const customBadge = computed(() => letterFor(props.prompt?.options?.length ?? 0))

const canSubmit = computed(() => {
  const p = props.prompt
  if (!p || submitting.value || props.disabled) return false
  for (const f of p.fields ?? []) {
    const raw = fieldValues[f.name] ?? ''
    const val = f.type === 'password' ? raw : raw.trim()
    if (f.required && !val) return false
  }
  const hasOption = selectedIds.value.length > 0
  const hasCustom = customActive.value && Boolean(customText.value.trim())
  const hasFieldVal = (p.fields ?? []).some((f) => {
    const raw = fieldValues[f.name] ?? ''
    return Boolean(f.type === 'password' ? raw : raw.trim())
  })
  return hasOption || hasCustom || hasFieldVal
})

function toggleOption(id: string): void {
  if (!props.prompt || submitting.value || props.disabled) return
  errorMessage.value = ''
  if (props.prompt.multi_select) {
    if (selectedIds.value.includes(id)) {
      selectedIds.value = selectedIds.value.filter((item) => item !== id)
    } else {
      selectedIds.value = [...selectedIds.value, id]
    }
  } else {
    selectedIds.value = selectedIds.value[0] === id ? [] : [id]
  }
}

function toggleCustom(): void {
  if (submitting.value || props.disabled) return
  customActive.value = !customActive.value
  errorMessage.value = ''
}

function clearSensitiveValues(): void {
  for (const key of Object.keys(fieldValues)) {
    fieldValues[key] = ''
  }
  for (const key of Object.keys(revealedFields)) {
    revealedFields[key] = false
  }
  customText.value = ''
}

async function submit(skipped: boolean): Promise<void> {
  const p = props.prompt
  if (!p || submitting.value || props.disabled) return
  errorMessage.value = ''
  submitting.value = true
  try {
    const values: Record<string, string> = {}
    if (!skipped) {
      for (const f of p.fields ?? []) {
        const raw = fieldValues[f.name] ?? ''
        const val = f.type === 'password' ? raw : raw.trim()
        if (val) values[f.name] = val
      }
    }
    await submitTaskInput(props.taskId, {
      version: props.taskVersion || 0,
      prompt_id: p.prompt_id,
      skipped,
      selected_options: skipped ? [] : selectedIds.value,
      custom_text: skipped || !customActive.value ? '' : customText.value.trim(),
      values,
    })
    clearSensitiveValues()
    selectedIds.value = []
    customActive.value = false
    emit('submitted')
  } catch (err) {
    errorMessage.value = formatErrorMessage(err, '提交失败，请重试')
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <section v-if="prompt" class="user-input-card" aria-label="交互输入卡片">
    <div class="user-input-head">
      <div class="user-input-title-wrap">
        <strong>{{ prompt.title }}</strong>
        <p v-if="prompt.description" class="muted small">{{ prompt.description }}</p>
      </div>
      <span v-if="prompt.multi_select" class="provider-proto-tag">可多选</span>
    </div>

    <div v-if="prompt.options?.length || prompt.allow_custom" class="user-input-options">
      <button
        v-for="(opt, idx) in prompt.options"
        :key="opt.id"
        type="button"
        class="user-input-option"
        :class="{ selected: selectedIds.includes(opt.id) }"
        :disabled="submitting || disabled"
        @click="toggleOption(opt.id)"
      >
        <span class="user-input-badge">{{ letterFor(idx) }}</span>
        <span class="user-input-option-copy">
          <strong>{{ opt.label }}</strong>
          <small v-if="opt.description">{{ opt.description }}</small>
        </span>
        <Icon v-if="selectedIds.includes(opt.id)" name="check" :size="13" class="user-input-check" />
      </button>

      <div
        v-if="prompt.allow_custom"
        class="user-input-custom"
        :class="{ selected: customActive }"
      >
        <button
          type="button"
          class="user-input-custom-toggle"
          :disabled="submitting || disabled"
          @click="toggleCustom"
        >
          <span class="user-input-badge">{{ customBadge }}</span>
          <span>{{ prompt.custom_label || '其他 / 自定义输入' }}</span>
        </button>
        <input
          v-if="customActive"
          v-model="customText"
          class="user-input-custom-input"
          placeholder="输入自定义内容…"
          maxlength="1000"
          :disabled="submitting || disabled"
          @input="errorMessage = ''"
        >
      </div>
    </div>

    <div v-if="prompt.fields?.length" class="user-input-fields">
      <div v-for="field in prompt.fields" :key="field.name" class="user-input-field">
        <div class="settings-label-row">
          <label :for="`input-${prompt.prompt_id}-${field.name}`">
            {{ field.label }}
            <span v-if="field.required" class="required-mark">*</span>
          </label>
          <span v-if="field.type === 'password'" class="muted small">仅在当前任务中使用，历史中隐藏</span>
        </div>
        <div class="input-with-action">
          <input
            :id="`input-${prompt.prompt_id}-${field.name}`"
            v-model="fieldValues[field.name]"
            :type="field.type === 'password' && !revealedFields[field.name] ? 'password' : field.type === 'number' ? 'number' : 'text'"
            :placeholder="field.placeholder || `请输入${field.label}`"
            :disabled="submitting || disabled"
            autocomplete="off"
            @input="errorMessage = ''"
          >
          <button
            v-if="field.type === 'password'"
            type="button"
            class="input-visibility-btn"
            @click="revealedFields[field.name] = !revealedFields[field.name]"
          >
            {{ revealedFields[field.name] ? '隐藏' : '显示' }}
          </button>
        </div>
      </div>
    </div>

    <p v-if="errorMessage" role="alert" class="error small">{{ errorMessage }}</p>

    <div class="user-input-actions">
      <button
        type="button"
        class="quiet"
        :disabled="submitting || disabled"
        @click="submit(true)"
      >
        跳过
      </button>
      <button
        type="button"
        class="accent"
        :disabled="!canSubmit"
        @click="submit(false)"
      >
        {{ submitting ? '提交中…' : '完成' }}
      </button>
    </div>
  </section>

  <div v-else-if="receipt" class="user-input-receipt">
    <Icon name="check" :size="12" />
    <span class="receipt-title">{{ receipt.title }}：</span>
    <span v-if="receipt.skipped" class="muted">已跳过</span>
    <template v-else>
      <span v-for="label in receipt.selected_labels" :key="label" class="receipt-chip">
        {{ label }}
      </span>
      <span v-if="receipt.custom_text" class="receipt-chip">
        {{ receipt.custom_text }}
      </span>
      <span v-for="f in receipt.fields" :key="f.name" class="receipt-chip">
        {{ f.label }}: {{ f.value }}
      </span>
    </template>
  </div>
</template>
