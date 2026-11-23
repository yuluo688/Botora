import { onBeforeUnmount, ref } from 'vue'
import type { ContextMenuItem, ContextMenuState } from '@/types'

interface PressState {
  x: number
  y: number
  timer: ReturnType<typeof setTimeout>
}

interface SuppressedPointer {
  id: number
  x: number
  y: number
}

export function useContextMenu<T = unknown>() {
  const menu = ref<ContextMenuState<T> | null>(null)
  let press: PressState | null = null
  let suppressedUntil = 0
  let suppressedPointer: SuppressedPointer | null = null

  function open(
    event: MouseEvent | KeyboardEvent,
    items: ContextMenuItem[],
    title: string,
    data: T,
  ): void {
    event.preventDefault()
    const currentTarget = event.currentTarget as HTMLElement | null
    const rect = currentTarget?.getBoundingClientRect() ?? { left: 16, bottom: 16 }
    const mouseEvent = event as Partial<MouseEvent>
    menu.value = {
      x: mouseEvent.clientX || rect.left + 16,
      y: mouseEvent.clientY || rect.bottom + 4,
      items,
      title,
      data,
    }
  }

  function close(): void {
    menu.value = null
  }

  function keyboard(
    event: KeyboardEvent,
    items: ContextMenuItem[],
    title: string,
    data: T,
  ): void {
    if (event.key === 'ContextMenu' || (event.shiftKey && event.key === 'F10')) {
      open(event, items, title, data)
    }
  }

  function cancel(): void {
    if (press) {
      clearTimeout(press.timer)
      press = null
    }
  }

  function start(
    event: PointerEvent,
    items: ContextMenuItem[],
    title: string,
    data: T,
  ): void {
    if (event.pointerType !== 'touch') return
    cancel()
    const target = event.currentTarget as HTMLElement | null
    const x = event.clientX
    const y = event.clientY
    press = {
      x,
      y,
      timer: setTimeout(() => {
        const rect = target?.getBoundingClientRect() ?? { left: x, bottom: y }
        menu.value = { x: rect.left, y: rect.bottom, items, title, data }
        suppressedUntil = Date.now() + 700
        suppressedPointer = { id: event.pointerId, x, y }
        press = null
      }, 500),
    }
  }

  function move(event: PointerEvent): void {
    if (press && Math.hypot(event.clientX - press.x, event.clientY - press.y) > 10) {
      cancel()
    }
  }

  function click(event: MouseEvent): boolean {
    if (Date.now() < suppressedUntil) {
      event.preventDefault()
      event.stopImmediatePropagation()
      return false
    }
    return true
  }

  function suppressRelease(event: MouseEvent): void {
    const pointerEvent = event as MouseEvent & { pointerId?: number }
    const pointerId = pointerEvent.pointerId ?? -1
    if (
      Date.now() < suppressedUntil &&
      suppressedPointer &&
      (pointerId === suppressedPointer.id ||
        (pointerId < 0 && Math.hypot(event.clientX - suppressedPointer.x, event.clientY - suppressedPointer.y) < 12))
    ) {
      event.preventDefault()
      event.stopImmediatePropagation()
      suppressedUntil = 0
      suppressedPointer = null
    }
  }

  if (typeof document !== 'undefined') {
    document.addEventListener('click', suppressRelease, true)
  }

  onBeforeUnmount(() => {
    cancel()
    if (typeof document !== 'undefined') {
      document.removeEventListener('click', suppressRelease, true)
    }
  })

  return {
    menu,
    open,
    close,
    keyboard,
    start,
    cancel,
    move,
    click,
  }
}
