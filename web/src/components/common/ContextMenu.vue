<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch, type CSSProperties } from 'vue'
import { useLocale } from '@/composables/useLocale'
import { useMediaQuery } from '@/composables/useMediaQuery'
import type { ContextMenuState } from '@/types'
import Icon from './Icon.vue'

const { t } = useLocale()

const props = defineProps<{
  menu: ContextMenuState
  mobileTitle?: string
  wide?: boolean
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
  if (event.key === 'Escape' || event.key === 'Tab') {
    event.preventDefault()
    emit('close')
    previousFocus?.focus?.()
    return
  }
  const buttons = Array.from(
    root.value.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:not(:disabled)'),
  )
  if (!buttons.length) return
  const at = buttons.indexOf(document.activeElement as HTMLButtonElement)
  let index: number | undefined

  if (event.key === 'ArrowDown') index = (at + 1) % buttons.length
  if (event.key === 'ArrowUp') index = at <= 0 ? buttons.length - 1 : at - 1
  if (event.key === 'Home') index = 0
  if (event.key === 'End') index = buttons.length - 1

  if (index !== undefined) {
    event.preventDefault()
    buttons[index]?.focus()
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
  root.value.focus()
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
      :class="{ 'action-sheet': mobile, 'context-menu-wide': wide }"
      :style="position"
      role="menu"
      tabindex="-1"
      :aria-label="mobile ? (mobileTitle || menu.title) : menu.title"
      @keydown="handleKeyDown"
    >
      <div class="menu-heading" role="presentation">
        <span>{{ mobile ? (mobileTitle || menu.title) : menu.title }}</span>
        <button
          v-if="mobile"
          class="icon-button menu-close"
          type="button"
          tabindex="-1"
          :aria-label="t('common.closeMenu')"
          @click="emit('close')"
        ><Icon name="close" :size="17" /></button>
      </div>
      <div class="menu-items" role="presentation">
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
            <Icon v-if="item.icon" :name="item.icon" :size="17" />
            <span>{{ item.label }}</span>
            <small v-if="item.hint">{{ item.hint }}</small>
          </button>
        </template>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.context-menu {
  --icon-bg: var(--menu);
  position: fixed;
  z-index: 200;
  display: flex;
  flex-direction: column;
  width: min(224px, calc(100vw - 16px));
  max-height: calc(100dvh - 16px);
  padding: 0 6px 7px;
  border: 1px solid var(--menu-line);
  border-radius: 11px;
  background: var(--menu);
  box-shadow: var(--shadow-dialog);
}

.context-menu-wide {
  width: min(232px, calc(100vw - 16px));
}

.context-menu:focus {
  outline: 0;
}

.menu-heading {
  position: relative;
  display: flex;
  flex: 0 0 45px;
  min-width: 0;
  padding: 10px 5px 0;
  color: var(--faint);
  font-size: 12px;
  line-height: 18px;
}

.menu-heading span,
.menu-items button span {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.menu-heading::after {
  position: absolute;
  inset: auto 2px 8px;
  height: 1px;
  background: var(--line);
  content: '';
}

.menu-items {
  min-height: 0;
  overflow-y: auto;
}

.menu-items button {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  height: 40px;
  min-height: 40px;
  padding: 0 10px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--text);
  font-size: 13px;
  font-weight: 500;
  text-align: left;
}

.menu-items button svg {
  color: var(--muted);
}

.menu-items button:hover:not(:disabled),
.menu-items button:focus-visible {
  --icon-bg: var(--accent-soft);
  background: var(--accent-soft);
  outline: 0;
}

.menu-items small {
  flex: none;
  margin-left: auto;
  color: var(--faint);
  font-size: 11px;
}

.menu-items button.danger,
.menu-items button.danger svg {
  color: var(--danger-text);
}

.menu-separator {
  position: relative;
  height: 0;
  margin: 0 3px;
}

.menu-separator::after {
  position: absolute;
  inset: -1px 0 auto;
  height: 1px;
  background: var(--line);
  content: '';
}

.menu-scrim {
  position: fixed;
  inset: 0;
  z-index: 190;
  background: var(--scrim);
}

.action-sheet {
  inset: auto 0 0;
  width: 100%;
  max-height: calc(100dvh - 12px);
  padding: 0 15px calc(17px + env(safe-area-inset-bottom));
  border-bottom: 0;
  border-radius: 20px 20px 0 0;
}

.action-sheet::before {
  position: absolute;
  top: 8px;
  left: calc(50% - 16px);
  width: 32px;
  height: 4px;
  border-radius: 2px;
  background: var(--faint);
  content: '';
}

.action-sheet .menu-heading {
  flex-basis: 77px;
  padding: 27px 49px 0 1px;
  color: var(--text);
  font-size: 18px;
  font-weight: 700;
  line-height: 26px;
}

.action-sheet .menu-heading::after {
  inset: auto 1px 0;
}

.menu-close {
  position: absolute;
  top: 16px;
  right: 0;
  width: 44px;
  height: 44px;
}

.action-sheet .menu-items button {
  height: 48px;
  min-height: 48px;
}

.action-sheet .menu-separator {
  margin-inline: 0;
}
</style>
