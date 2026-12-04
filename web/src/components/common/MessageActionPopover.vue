<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch, type CSSProperties } from 'vue'
import { useLocale } from '@/composables/useLocale'
import type { ContextMenuState, MenuActionItem } from '@/types'
import Icon from './Icon.vue'

const { t } = useLocale()

type PopoverPlacement = 'above' | 'below' | 'none'

const props = defineProps<{
  menu: ContextMenuState
}>()

const emit = defineEmits<{
  close: []
  action: [id: string]
}>()

const root = ref<HTMLDivElement | null>(null)
const placement = ref<PopoverPlacement>('above')
const popoverStyle = ref<CSSProperties>({})
const previousFocus =
  typeof document !== 'undefined' ? (document.activeElement as HTMLElement | null) : null

let armed = false
let closed = false
let unmounted = false

const actionItems = computed<MenuActionItem[]>(() =>
  props.menu.items.filter((item): item is MenuActionItem => !item.separator),
)

const columns = computed<number>(() => {
  const count = actionItems.value.length
  if (count <= 4) return Math.max(1, count)
  if (count <= 6) return 3
  return 4
})

function armOutsideClick(): void {
  armed = false
  closed = false
  void Promise.resolve().then(() => {
    if (!unmounted && !closed) armed = true
  })
}

function emitClose(): void {
  if (closed) return
  closed = true
  armed = false
  emit('close')
}

function isSameToggleButton(target: Node | null): boolean {
  if (!(target instanceof Element) || !props.menu.anchorKey) return false
  const toggle = target.closest<HTMLElement>('[data-message-menu-toggle]')
  return toggle?.dataset.messageMenuToggle === props.menu.anchorKey
}

function handlePointerDownOutside(event: PointerEvent): void {
  if (closed) return
  const target = event.target as Node | null
  if (target && root.value?.contains(target)) return
  if (isSameToggleButton(target)) return
  emitClose()
}

function handleClickOutside(event: MouseEvent): void {
  if (!armed || closed) return
  const target = event.target as Node | null
  if (target && root.value?.contains(target)) return
  if (isSameToggleButton(target)) return
  emitClose()
}

function handleScroll(event: Event): void {
  if (closed) return
  const target = event.target
  if (target instanceof Node && root.value?.contains(target)) return
  emitClose()
}

function closeFromWindow(): void {
  emitClose()
}

function pickAction(id: string): void {
  if (closed) return
  closed = true
  armed = false
  emit('action', id)
  emit('close')
}

function handleKeyDown(event: KeyboardEvent): void {
  if (!root.value) return
  if (event.key === 'Escape' || event.key === 'Tab') {
    event.preventDefault()
    emitClose()
    previousFocus?.focus?.({ preventScroll: true })
    return
  }

  const buttons = Array.from(
    root.value.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:not(:disabled)'),
  )
  if (!buttons.length) return
  const at = buttons.indexOf(document.activeElement as HTMLButtonElement)
  const cols = columns.value
  let nextIndex: number | undefined

  if (event.key === 'ArrowRight') nextIndex = (at + 1) % buttons.length
  if (event.key === 'ArrowLeft') nextIndex = at <= 0 ? buttons.length - 1 : at - 1
  if (event.key === 'ArrowDown') {
    nextIndex = at < 0 ? 0 : Math.min(buttons.length - 1, at + cols)
  }
  if (event.key === 'ArrowUp') {
    nextIndex = at < 0 ? buttons.length - 1 : Math.max(0, at - cols)
  }
  if (event.key === 'Home') nextIndex = 0
  if (event.key === 'End') nextIndex = buttons.length - 1

  if (nextIndex !== undefined) {
    event.preventDefault()
    buttons[nextIndex]?.focus({ preventScroll: true })
  }
}

function defaultPopoverSize(cols: number, count: number): { width: number; height: number } {
  const widthMap: Record<number, number> = { 1: 108, 2: 188, 3: 304, 4: 328 }
  const rows = Math.max(1, Math.ceil(count / cols))
  return {
    width: Math.min(widthMap[cols] ?? 304, Math.max(100, window.innerWidth - 20)),
    height: rows === 1 ? 74 : 136,
  }
}

async function layout(): Promise<void> {
  await nextTick()
  if (!root.value || typeof window === 'undefined') return

  const popRect = root.value.getBoundingClientRect()
  const fallback = defaultPopoverSize(columns.value, actionItems.value.length)
  const popWidth = popRect.width > 0 ? popRect.width : fallback.width
  const popHeight = popRect.height > 0 ? popRect.height : fallback.height

  const vw = window.innerWidth
  const vh = window.innerHeight
  const EDGE_X = 10
  const EDGE_Y = 10
  const SAFE_TOP = 64
  const GAP = 10

  const anchor = props.menu.anchor ?? {
    left: props.menu.x,
    top: props.menu.y,
    right: props.menu.x,
    bottom: props.menu.y,
    width: 0,
    height: 0,
  }

  let nextPlacement: PopoverPlacement = 'above'
  let top = EDGE_Y

  if (anchor.top - GAP - popHeight >= SAFE_TOP && anchor.top <= vh) {
    nextPlacement = 'above'
    top = Math.min(anchor.top - GAP - popHeight, vh - popHeight - EDGE_Y)
  } else if (anchor.bottom + GAP + popHeight <= vh - EDGE_Y && anchor.bottom >= SAFE_TOP - 24) {
    nextPlacement = 'below'
    top = Math.max(SAFE_TOP, anchor.bottom + GAP)
  } else if (props.menu.y - GAP - popHeight >= SAFE_TOP) {
    nextPlacement = 'above'
    top = props.menu.y - GAP - popHeight
  } else if (props.menu.y + GAP + popHeight <= vh - EDGE_Y) {
    nextPlacement = 'below'
    top = props.menu.y + GAP
  } else {
    nextPlacement = 'none'
    top = Math.max(EDGE_Y, Math.min(props.menu.y - popHeight / 2, vh - popHeight - EDGE_Y))
  }

  let targetX = props.menu.x || anchor.left + anchor.width / 2
  if (anchor.width > 0 && anchor.width <= popWidth) {
    targetX = anchor.left + anchor.width / 2
  } else if (anchor.width > popWidth && props.menu.x > 0) {
    targetX = Math.max(anchor.left + 24, Math.min(props.menu.x, anchor.right - 24))
  } else if (anchor.width > 0) {
    targetX = anchor.left + anchor.width / 2
  }

  const left = Math.max(EDGE_X, Math.min(targetX - popWidth / 2, vw - popWidth - EDGE_X))
  const arrowX = Math.max(22, Math.min(targetX - left, popWidth - 22))

  placement.value = nextPlacement
  popoverStyle.value = {
    left: `${Math.round(left)}px`,
    top: `${Math.round(top)}px`,
    '--popover-cols': String(columns.value),
    '--arrow-x': `${Math.round(arrowX)}px`,
  }

  root.value.focus({ preventScroll: true })
}

onMounted(() => {
  armOutsideClick()
  void layout()
  document.addEventListener('pointerdown', handlePointerDownOutside)
  document.addEventListener('click', handleClickOutside)
  window.addEventListener('scroll', handleScroll, true)
  window.addEventListener('blur', closeFromWindow)
  window.addEventListener('resize', closeFromWindow)
})

watch(
  () => props.menu,
  () => {
    armOutsideClick()
    void layout()
  },
)

onBeforeUnmount(() => {
  unmounted = true
  document.removeEventListener('pointerdown', handlePointerDownOutside)
  document.removeEventListener('click', handleClickOutside)
  window.removeEventListener('scroll', handleScroll, true)
  window.removeEventListener('blur', closeFromWindow)
  window.removeEventListener('resize', closeFromWindow)
})
</script>

<template>
  <Teleport to="body">
    <div
      ref="root"
      class="context-menu message-action-popover"
      :class="[`placement-${placement}`, `cols-${columns}`]"
      :style="popoverStyle"
      role="menu"
      tabindex="-1"
      :aria-label="menu.title || t('common.messageActions')"
      @keydown="handleKeyDown"
    >
      <div class="message-popover-grid" role="presentation">
        <button
          v-for="item in actionItems"
          :key="item.id"
          type="button"
          role="menuitem"
          class="message-popover-item"
          :class="{ danger: item.danger }"
          :disabled="item.disabled"
          :title="item.hint ? `${item.label}（${item.hint}）` : item.label"
          :aria-label="item.hint ? `${item.label}（${item.hint}）` : item.label"
          @click="pickAction(item.id)"
        >
          <span class="message-popover-icon">
            <Icon v-if="item.icon" :name="item.icon" :size="18" />
          </span>
          <span class="message-popover-label">{{ item.label }}</span>
        </button>
      </div>
      <span v-if="placement !== 'none'" class="message-popover-arrow" aria-hidden="true" />
    </div>
  </Teleport>
</template>

<style scoped>
.message-action-popover {
  --icon-bg: var(--menu);
  --arrow-x: 50%;
  --popover-cols: 4;
  position: fixed;
  z-index: 200;
  padding: 8px;
  border: 1px solid var(--menu-line);
  border-radius: 14px;
  background: var(--menu);
  box-shadow: var(--shadow-menu);
  transform-origin: var(--arrow-x) bottom;
  animation: message-popover-in 0.12s cubic-bezier(0.2, 0.8, 0.2, 1);
}

.message-action-popover.placement-below {
  transform-origin: var(--arrow-x) top;
}

.message-action-popover.placement-none {
  transform-origin: center center;
}

.message-action-popover:focus {
  outline: 0;
}

.message-action-popover.cols-1 {
  width: min(108px, calc(100vw - 20px));
}

.message-action-popover.cols-2 {
  width: min(188px, calc(100vw - 20px));
}

.message-action-popover.cols-3 {
  width: min(304px, calc(100vw - 20px));
}

.message-action-popover.cols-4 {
  width: min(328px, calc(100vw - 20px));
}

.message-popover-grid {
  position: relative;
  z-index: 1;
  display: grid;
  grid-template-columns: repeat(var(--popover-cols), minmax(0, 1fr));
  gap: 4px;
  background: var(--menu);
}

.message-popover-item {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 5px;
  min-width: 0;
  min-height: 58px;
  padding: 8px 3px;
  border: 0;
  border-radius: 9px;
  background: transparent;
  color: var(--text);
  cursor: pointer;
  user-select: none;
  -webkit-user-select: none;
  transition: background-color 0.12s ease, transform 0.1s ease;
}

.message-popover-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  color: var(--muted);
  flex: none;
}

.message-popover-label {
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 11px;
  line-height: 15px;
  font-weight: 500;
}

.message-popover-item:hover:not(:disabled),
.message-popover-item:focus-visible {
  --icon-bg: var(--accent-soft);
  background: var(--accent-soft);
  outline: 0;
}

.message-popover-item:active:not(:disabled) {
  transform: scale(0.96);
}

.message-popover-item.danger,
.message-popover-item.danger .message-popover-icon {
  color: var(--danger-text);
}

.message-popover-item.danger:hover:not(:disabled),
.message-popover-item.danger:focus-visible {
  --icon-bg: var(--danger-soft);
  background: var(--danger-soft);
}

.message-popover-item:disabled {
  opacity: 0.42;
  cursor: not-allowed;
}

.message-popover-arrow {
  position: absolute;
  left: var(--arrow-x);
  width: 10px;
  height: 10px;
  background: var(--menu);
  pointer-events: none;
  z-index: 0;
}

.message-action-popover.placement-above .message-popover-arrow {
  bottom: -6px;
  transform: translateX(-50%) rotate(45deg);
  border-right: 1px solid var(--menu-line);
  border-bottom: 1px solid var(--menu-line);
}

.message-action-popover.placement-below .message-popover-arrow {
  top: -6px;
  transform: translateX(-50%) rotate(45deg);
  border-left: 1px solid var(--menu-line);
  border-top: 1px solid var(--menu-line);
}

@keyframes message-popover-in {
  from {
    opacity: 0;
    transform: scale(0.94);
  }
  to {
    opacity: 1;
    transform: scale(1);
  }
}

@media (prefers-reduced-motion: reduce) {
  .message-action-popover {
    animation: none;
  }
  .message-popover-item {
    transition: none;
  }
}
</style>
