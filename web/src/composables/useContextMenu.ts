import { onBeforeUnmount, ref } from 'vue'
import type { ContextMenuItem, ContextMenuState, MenuAnchorRect } from '@/types'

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

export interface AnchoredMenuOptions {
  anchorKey?: string
  event?: MouseEvent | KeyboardEvent
  popover?: boolean
}

function readAnchorRect(
  anchorEl: HTMLElement | null,
  event?: MouseEvent | KeyboardEvent,
): { anchor: MenuAnchorRect; x: number; y: number } {
  const rect = anchorEl?.getBoundingClientRect()
  const mouse = event as Partial<MouseEvent> | undefined
  const clientX = typeof mouse?.clientX === 'number' ? mouse.clientX : 0
  const clientY = typeof mouse?.clientY === 'number' ? mouse.clientY : 0

  if (rect && (rect.width > 0 || rect.height > 0)) {
    return {
      anchor: {
        left: rect.left,
        top: rect.top,
        right: rect.right,
        bottom: rect.bottom,
        width: rect.width,
        height: rect.height,
      },
      x: clientX || rect.left + rect.width / 2,
      y: clientY || rect.top,
    }
  }

  const x = clientX || 16
  const y = clientY || 16
  return {
    anchor: { left: x, top: y, right: x, bottom: y, width: 0, height: 0 },
    x,
    y,
  }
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

  function openAnchored(
    anchorEl: HTMLElement | null,
    items: ContextMenuItem[],
    title: string,
    data: T,
    options?: AnchoredMenuOptions,
  ): void {
    options?.event?.preventDefault?.()
    const { anchor, x, y } = readAnchorRect(anchorEl, options?.event)
    menu.value = {
      x,
      y,
      items,
      title,
      data,
      anchor,
      anchorKey: options?.anchorKey,
      popover: options?.popover ?? true,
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
    openAnchored,
    close,
    keyboard,
    start,
    cancel,
    move,
    click,
  }
}
