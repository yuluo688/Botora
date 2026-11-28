<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import type { IconName } from '@/types'

export interface DarkSelectOption {
  value: string
  label: string
  triggerLabel?: string
  group?: string
  disabled?: boolean
  icon?: IconName
}

const props = withDefaults(
  defineProps<{
    modelValue: string
    options: ReadonlyArray<DarkSelectOption>
    id?: string
    ariaLabel?: string
    placeholder?: string
    triggerIcon?: IconName
    disabled?: boolean
    required?: boolean
    variant?: 'field' | 'pill' | 'compact'
    align?: 'left' | 'right'
  }>(),
  {
    id: undefined,
    ariaLabel: undefined,
    placeholder: '请选择',
    disabled: false,
    required: false,
    variant: 'field',
    align: 'left',
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: string]
  change: [value: string]
}>()

const uid = useId()
const root = ref<HTMLDivElement | null>(null)
const trigger = ref<HTMLButtonElement | null>(null)
const open = ref(false)
const openUp = ref(false)
const activeIndex = ref(-1)
let ignoreNextClick = false

const selectedOption = computed(() =>
  props.options.find((opt) => opt.value === props.modelValue),
)

const displayLabel = computed(
  () => selectedOption.value?.triggerLabel || selectedOption.value?.label || props.placeholder,
)

function optionDomId(flatIndex: number): string {
  return `${uid}-opt-${flatIndex}`
}

const groupedSections = computed(() => {
  const sections: Array<{
    group: string
    items: Array<DarkSelectOption & { flatIndex: number }>
  }> = []
  const byName = new Map<string, Array<DarkSelectOption & { flatIndex: number }>>()

  props.options.forEach((opt, flatIndex) => {
    const groupName = opt.group || ''
    let list = byName.get(groupName)
    if (!list) {
      list = []
      byName.set(groupName, list)
      sections.push({ group: groupName, items: list })
    }
    list.push({ ...opt, flatIndex })
  })
  return sections
})

function updateDirection(): void {
  if (!trigger.value || typeof window === 'undefined') {
    openUp.value = false
    return
  }
  const rect = trigger.value.getBoundingClientRect()
  const dialog = trigger.value.closest('dialog')
  const scrollContainer = dialog ?? trigger.value.closest('.app-settings-main')
  const containerBottom = scrollContainer
    ? Math.min(window.innerHeight, scrollContainer.getBoundingClientRect().bottom)
    : window.innerHeight
  const containerTop = scrollContainer
    ? Math.max(0, scrollContainer.getBoundingClientRect().top)
    : 0
  const spaceBelow = containerBottom - rect.bottom
  const spaceAbove = rect.top - containerTop
  openUp.value = spaceBelow < 220 && spaceAbove > spaceBelow
}

function scrollActiveIntoView(): void {
  if (!open.value || activeIndex.value < 0) return
  const el = root.value?.querySelector<HTMLElement>(`#${CSS.escape(optionDomId(activeIndex.value))}`)
  el?.scrollIntoView?.({ block: 'nearest' })
}

function findFirstEnabled(fromEnd = false): number {
  const len = props.options.length
  if (!len) return -1
  for (let i = 0; i < len; i++) {
    const idx = fromEnd ? len - 1 - i : i
    if (!props.options[idx]?.disabled) return idx
  }
  return -1
}

function openMenu(): void {
  if (props.disabled || open.value) return
  updateDirection()
  open.value = true
  const currentIdx = props.options.findIndex((o) => o.value === props.modelValue && !o.disabled)
  activeIndex.value = currentIdx >= 0 ? currentIdx : findFirstEnabled()
  void nextTick(scrollActiveIntoView)
}

function toggleOpen(): void {
  if (props.disabled) return
  if (open.value) {
    closeMenu()
    return
  }
  openMenu()
}

function onTriggerClick(): void {
  if (ignoreNextClick) {
    ignoreNextClick = false
    return
  }
  toggleOpen()
}

function clearClickGuard(): void {
  ignoreNextClick = false
}

function onTriggerKeyup(event: KeyboardEvent): void {
  if (event.key === 'Enter') {
    ignoreNextClick = false
  }
}

function closeMenu(restoreFocus = false): void {
  ignoreNextClick = false
  open.value = false
  activeIndex.value = -1
  if (restoreFocus) {
    void nextTick(() => trigger.value?.focus())
  }
}

function pickOption(opt: DarkSelectOption): void {
  if (opt.disabled) return
  if (opt.value !== props.modelValue) {
    emit('update:modelValue', opt.value)
  }
  emit('change', opt.value)
  closeMenu(true)
}

function onNativeChange(event: Event): void {
  const val = (event.target as HTMLSelectElement | null)?.value ?? ''
  if (val !== props.modelValue) {
    emit('update:modelValue', val)
  }
  emit('change', val)
}

function onTriggerKeydown(event: KeyboardEvent): void {
  if (props.disabled) return
  if (!open.value) {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp' || event.key === 'Enter' || event.key === ' ') {
      event.preventDefault()
      event.stopPropagation()
      if (event.key === 'Enter' || event.key === ' ') {
        ignoreNextClick = true
      }
      openMenu()
    }
    return
  }
  if (event.key === 'Escape') {
    event.preventDefault()
    event.stopPropagation()
    closeMenu(true)
    return
  }
  if (event.key === 'Home') {
    event.preventDefault()
    activeIndex.value = findFirstEnabled(false)
    void nextTick(scrollActiveIntoView)
    return
  }
  if (event.key === 'End') {
    event.preventDefault()
    activeIndex.value = findFirstEnabled(true)
    void nextTick(scrollActiveIntoView)
    return
  }
  if (event.key === 'ArrowDown') {
    event.preventDefault()
    if (!props.options.length) return
    let next = activeIndex.value
    for (let step = 0; step < props.options.length; step++) {
      next = (next + 1) % props.options.length
      if (!props.options[next]?.disabled) {
        activeIndex.value = next
        void nextTick(scrollActiveIntoView)
        break
      }
    }
    return
  }
  if (event.key === 'ArrowUp') {
    event.preventDefault()
    if (!props.options.length) return
    let prev = activeIndex.value <= 0 ? props.options.length : activeIndex.value
    for (let step = 0; step < props.options.length; step++) {
      prev = (prev - 1 + props.options.length) % props.options.length
      if (!props.options[prev]?.disabled) {
        activeIndex.value = prev
        void nextTick(scrollActiveIntoView)
        break
      }
    }
    return
  }
  if (event.key === 'Enter' || event.key === ' ') {
    event.preventDefault()
    event.stopPropagation()
    const target = props.options[activeIndex.value]
    if (target) pickOption(target)
  }
}

function onDocumentPointerDown(event: PointerEvent): void {
  if (!open.value || !root.value) return
  const target = event.target as Node | null
  if (target && !root.value.contains(target)) {
    closeMenu()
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

onMounted(() => {
  if (!props.id || typeof document === 'undefined') return
  const selectEl = root.value?.querySelector('select')
  if (selectEl) {
    selectEl.addEventListener('focus', () => trigger.value?.focus())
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
    class="dark-select"
    :class="[`variant-${variant}`, { open, 'open-up': openUp, 'align-right': align === 'right' }]"
  >
    <select
      :id="id"
      class="sr-only dark-select-native"
      tabindex="-1"
      aria-hidden="true"
      :value="modelValue"
      :disabled="disabled"
      :required="required"
      @change="onNativeChange"
    >
      <option
        v-for="opt in options"
        :key="`n-${opt.value}`"
        :value="opt.value"
        :disabled="opt.disabled"
      >
        {{ opt.label }}
      </option>
    </select>

    <button
      ref="trigger"
      type="button"
      class="dark-select-trigger"
      role="combobox"
      :aria-expanded="open"
      :aria-label="ariaLabel"
      :aria-activedescendant="open && activeIndex >= 0 ? optionDomId(activeIndex) : undefined"
      aria-haspopup="listbox"
      :disabled="disabled"
      @pointerdown="clearClickGuard"
      @click="onTriggerClick"
      @keydown="onTriggerKeydown"
      @keyup="onTriggerKeyup"
    >
      <Icon v-if="triggerIcon" :name="triggerIcon" :size="15" />
      <span class="dark-select-value" :class="{ placeholder: !selectedOption }">
        <slot name="trigger-label">{{ displayLabel }}</slot>
      </span>
      <Icon name="chevron-down" :size="variant === 'pill' ? 12 : 14" class="dark-select-chevron" />
    </button>

    <div
      v-if="open"
      class="dark-select-menu"
      role="listbox"
      :aria-label="ariaLabel || '选项列表'"
    >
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
          :id="optionDomId(item.flatIndex)"
          :key="`o-${item.value}-${item.flatIndex}`"
          type="button"
          role="option"
          class="dark-select-option"
          :class="{
            selected: item.value === modelValue,
            highlighted: item.flatIndex === activeIndex,
          }"
          :aria-selected="item.value === modelValue"
          :disabled="item.disabled"
          @mouseenter="activeIndex = item.flatIndex"
          @click="pickOption(item)"
        >
          <Icon v-if="item.icon" :name="item.icon" :size="17" class="dark-select-option-icon" />
          <span class="dark-select-option-label">{{ item.label }}</span>
          <Icon v-if="item.value === modelValue" name="check" :size="13" class="dark-select-check" />
        </button>
      </div>
    </div>
  </div>
</template>
