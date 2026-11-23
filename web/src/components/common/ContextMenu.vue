<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch, type CSSProperties } from 'vue'
import { useMediaQuery } from '@/composables/useMediaQuery'
import type { ContextMenuState } from '@/types'
import Icon from './Icon.vue'

const props = defineProps<{
  menu: ContextMenuState
}>()

const emit = defineEmits<{
  close: []
  action: [id: string]
}>()

const root = ref<HTMLDivElement | null>(null)
const position = ref<CSSProperties>({})
const mobile = useMediaQuery('(max-width: 600px)')
const previousFocus =
  typeof document !== 'undefined' ? (document.activeElement as HTMLElement | null) : null

function closeFromOutside(event: Event): void {
  const target = event.target as Node | null
  if (!target || !root.value?.contains(target)) {
    emit('close')
  }
}

function handleKeyDown(event: KeyboardEvent): void {
  if (!root.value) return
  const buttons = Array.from(
    root.value.querySelectorAll<HTMLButtonElement>('button:not(:disabled)'),
  )
  const at = buttons.indexOf(document.activeElement as HTMLButtonElement)
  let index: number | undefined

  if (event.key === 'ArrowDown') index = (at + 1) % buttons.length
  if (event.key === 'ArrowUp') index = (at - 1 + buttons.length) % buttons.length
  if (event.key === 'Home') index = 0
  if (event.key === 'End') index = buttons.length - 1

  if (index !== undefined) {
    event.preventDefault()
    buttons[index]?.focus()
    return
  }

  if (event.key === 'Escape' || event.key === 'Tab') {
    event.preventDefault()
    emit('close')
    previousFocus?.focus?.()
  }
}

async function layout(): Promise<void> {
  await nextTick()
  if (!root.value) return
  if (mobile.value) {
    position.value = {}
  } else {
    const rect = root.value.getBoundingClientRect()
    position.value = {
      left: `${Math.max(8, Math.min(props.menu.x, window.innerWidth - rect.width - 8))}px`,
      top: `${Math.max(8, Math.min(props.menu.y, window.innerHeight - rect.height - 8))}px`,
    }
  }
  root.value.querySelector<HTMLButtonElement>('button:not(:disabled)')?.focus()
}

onMounted(() => {
  void layout()
  document.addEventListener('pointerdown', closeFromOutside)
  window.addEventListener('blur', closeFromOutside)
  window.addEventListener('resize', closeFromOutside)
})

watch(() => props.menu, () => void layout())
watch(mobile, () => void layout())

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', closeFromOutside)
  window.removeEventListener('blur', closeFromOutside)
  window.removeEventListener('resize', closeFromOutside)
})
</script>

<template>
  <Teleport to="body">
    <div v-if="mobile" class="menu-scrim" @click="emit('close')" />
    <div
      ref="root"
      class="context-menu"
      :class="{ 'action-sheet': mobile }"
      :style="position"
      role="menu"
      :aria-label="menu.title"
      @keydown="handleKeyDown"
    >
      <div v-if="mobile" class="sheet-heading">{{ menu.title }}</div>
      <template v-for="(item, index) in menu.items" :key="index">
        <div v-if="item.separator" class="menu-separator" role="separator" />
        <button
          v-else
          type="button"
          role="menuitem"
          :class="{ danger: item.danger }"
          :disabled="item.disabled"
          @click="emit('action', item.id); emit('close')"
        >
          <Icon v-if="item.icon" :name="item.icon" :size="14" />
          <span>{{ item.label }}</span>
          <small v-if="item.hint">{{ item.hint }}</small>
        </button>
      </template>
    </div>
  </Teleport>
</template>
