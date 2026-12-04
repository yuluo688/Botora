<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import type { DarkSelectOption } from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import {
  CHATGPT_USAGE_MANAGE_URL,
  formatReasoningEffortLabel,
  getChatReasoningEffortOptions,
  groupSelectOptions,
} from '@/utils/settings'

const props = withDefaults(
  defineProps<{
    id?: string
    options: ReadonlyArray<DarkSelectOption>
    modelValue: string
    effort?: string
    effortDisabled?: boolean
    usingChatgptPlan?: boolean
    chatgptAccountStatus?: string
    usageManageUrl?: string
  }>(),
  {
    id: undefined,
    effort: '',
    effortDisabled: false,
    usingChatgptPlan: false,
    chatgptAccountStatus: '',
    usageManageUrl: CHATGPT_USAGE_MANAGE_URL,
  },
)

const emit = defineEmits<{
  'change-model': [value: string]
  'change-effort': [value: string]
  'open-settings': []
}>()

const { t } = useLocale()

const root = ref<HTMLDivElement | null>(null)
const trigger = ref<HTMLButtonElement | null>(null)
const open = ref(false)
const alignRight = ref(false)

const selectedOption = computed(() =>
  props.options.find((opt) => opt.value === props.modelValue),
)

const groupedSections = computed(() => groupSelectOptions(props.options))

const reasoningEffortOptions = computed(() => getChatReasoningEffortOptions())

const modelLabel = computed(() => {
  const opt = selectedOption.value
  if (opt) return opt.triggerLabel || opt.label
  const sep = props.modelValue.indexOf('\0')
  const rawModel = sep >= 0 ? props.modelValue.slice(sep + 1) : props.modelValue
  return rawModel || t('chat.selectModel')
})

const effortLabel = computed(
  () => formatReasoningEffortLabel(props.effort) || t('settingsUtil.effortTrigger.default'),
)

const triggerAriaLabel = computed(() =>
  t('chat.modelPillAria', { model: modelLabel.value, effort: effortLabel.value }),
)

function updatePlacement(): void {
  if (!trigger.value || typeof window === 'undefined') {
    alignRight.value = false
    return
  }
  const rect = trigger.value.getBoundingClientRect()
  alignRight.value = rect.left + 320 > window.innerWidth - 16 && rect.right >= 320
}

function toggleMenu(): void {
  if (open.value) {
    open.value = false
    return
  }
  updatePlacement()
  open.value = true
}

function closeMenu(focusTrigger = false): void {
  if (!open.value) return
  open.value = false
  if (focusTrigger) {
    trigger.value?.focus()
  }
}

function onTriggerKeydown(event: KeyboardEvent): void {
  if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
    event.preventDefault()
    if (!open.value) {
      updatePlacement()
      open.value = true
    }
    return
  }
  if (event.key === 'Escape' && open.value) {
    event.preventDefault()
    event.stopPropagation()
    closeMenu(true)
  }
}

function pickModel(value: string): void {
  open.value = false
  if (value !== props.modelValue) {
    emit('change-model', value)
  }
}

function pickEffort(value: string): void {
  if (props.effortDisabled) return
  if (value !== props.effort) {
    emit('change-effort', value)
  }
}

function onDocumentPointerDown(event: PointerEvent): void {
  if (!open.value || !root.value) return
  const target = event.target as Node | null
  if (target && !root.value.contains(target)) {
    open.value = false
  }
}

watch(open, (isOpen) => {
  if (typeof document === 'undefined') return
  if (isOpen) {
    document.addEventListener('pointerdown', onDocumentPointerDown, true)
  } else {
    document.removeEventListener('pointerdown', onDocumentPointerDown, true)
  }
})

onBeforeUnmount(() => {
  if (typeof document !== 'undefined') {
    document.removeEventListener('pointerdown', onDocumentPointerDown, true)
  }
})
</script>

<template>
  <div
    ref="root"
    class="bot-model-pill"
    :class="{ open, 'align-right': alignRight }"
  >
    <button
      :id="id"
      ref="trigger"
      type="button"
      class="bot-model-trigger"
      aria-haspopup="dialog"
      :aria-expanded="open"
      :aria-label="triggerAriaLabel"
      :data-effort="effort || ''"
      :data-active="Boolean(effort)"
      @click="toggleMenu"
      @keydown="onTriggerKeydown"
    >
      <Icon class="bot-model-mark" name="sparkle" :size="14" />
      <span class="bot-model-trigger-name">{{ modelLabel }}</span>
      <span class="bot-model-trigger-sep" aria-hidden="true" />
      <span class="bot-model-trigger-effort" :data-active="Boolean(effort)">{{ effortLabel }}</span>
      <Icon name="chevron-down" :size="12" class="bot-model-chevron" />
    </button>

    <div
      v-if="open"
      class="bot-model-menu"
      role="dialog"
      :aria-label="t('chat.modelDialogAria')"
      @keydown.esc.stop.prevent="closeMenu(true)"
    >
      <div class="bot-model-menu-head">{{ t('chat.chatModelHeading') }}</div>
      <div class="bot-model-menu-list" role="listbox" :aria-label="t('chat.chatModelHeading')">
        <div
          v-for="(section, sIdx) in groupedSections"
          :key="`g-${section.group}-${sIdx}`"
          :role="section.group ? 'group' : 'presentation'"
          :aria-label="section.group || undefined"
          class="dark-select-section"
        >
          <div v-if="section.group" class="dark-select-group" aria-hidden="true">
            {{ section.group }}
          </div>
          <button
            v-for="item in section.items"
            :key="`o-${item.value}-${item.flatIndex}`"
            type="button"
            role="option"
            class="dark-select-option"
            :class="{ selected: item.value === modelValue }"
            :aria-selected="item.value === modelValue"
            :disabled="item.disabled"
            @click="pickModel(item.value)"
          >
            <Icon v-if="item.icon" :name="item.icon" :size="15" class="dark-select-option-icon" />
            <span class="dark-select-option-label">{{ item.label }}</span>
            <Icon v-if="item.value === modelValue" name="check" :size="13" class="dark-select-check" />
          </button>
        </div>
      </div>

      <div class="bot-model-effort-section" role="group" :aria-label="t('chat.reasoningEffort')">
        <div class="bot-model-menu-head">{{ t('chat.reasoningEffort') }}</div>
        <div class="bot-model-effort-grid">
          <button
            v-for="opt in reasoningEffortOptions"
            :key="opt.value || 'default'"
            type="button"
            class="bot-effort-chip"
            :aria-pressed="opt.value === effort"
            :disabled="effortDisabled"
            @click="pickEffort(opt.value)"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div v-if="usingChatgptPlan" class="bot-model-plan-footer">
        <span class="bot-model-plan-label">
          {{ t('chat.usingChatgptPlan') }}
        </span>
        <button
          v-if="chatgptAccountStatus && chatgptAccountStatus !== 'connected'"
          type="button"
          class="text-button danger-text"
          @click="open = false; emit('open-settings')"
        >
          {{ chatgptAccountStatus === 'plan_disabled' ? t('chat.enablePlanUsage') : t('chat.reauthorizeRequired') }}
        </button>
        <a
          v-else
          class="chatgpt-usage-link small"
          :href="usageManageUrl || CHATGPT_USAGE_MANAGE_URL"
          target="_blank"
          rel="noopener noreferrer"
        >
          <span>{{ t('chat.manageUsage') }}</span>
          <Icon name="external" :size="12" />
        </a>
      </div>
    </div>
  </div>
</template>
