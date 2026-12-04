import { onBeforeUnmount, onMounted, watch, type Ref } from 'vue'

interface GazeEntry {
  el: HTMLElement
  isActive: () => boolean
}

interface RectBounds {
  left: number
  top: number
  right: number
  bottom: number
  width: number
  height: number
}

const entries = new Set<GazeEntry>()
let rafId = 0
let listenersAttached = false
let pointerX = 0
let pointerY = 0
let pointerInside = false
let reducedMotion = false

const HOVER_TARGET_SELECTOR =
  '.bot-form-dialog, .appearance-editor, .bot-sidebar, .bot-row, .group-member-list, .group-member-card'

function setNeutral(el: HTMLElement): void {
  el.removeAttribute('data-gaze-active')
  el.style.setProperty('--look-x', '0')
  el.style.setProperty('--look-y', '0')
  el.style.setProperty('--look-tilt', '0')
}

function resolveHoverTarget(el: HTMLElement): HTMLElement {
  return (
    (el.closest('.bot-form-dialog') as HTMLElement | null) ??
    (el.closest('.bot-sidebar') as HTMLElement | null) ??
    (el.closest('.group-member-list') as HTMLElement | null) ??
    (el.closest(HOVER_TARGET_SELECTOR) as HTMLElement | null) ??
    el
  )
}

function resolveHoverRect(
  hoverEl: HTMLElement,
  avatarEl: HTMLElement,
  avatarRect: DOMRect,
): RectBounds | null {
  if (hoverEl === avatarEl) return avatarRect
  if (hoverEl instanceof HTMLDialogElement && hoverEl.open && typeof window !== 'undefined') {
    const width = document.documentElement?.clientWidth || window.innerWidth
    const height = document.documentElement?.clientHeight || window.innerHeight
    if (width > 0 && height > 0) {
      return { left: 0, top: 0, right: width, bottom: height, width, height }
    }
  }
  const rect = hoverEl.getBoundingClientRect()
  return rect.width > 0 && rect.height > 0 ? rect : null
}

function isPointInsideRect(x: number, y: number, rect: RectBounds): boolean {
  return x >= rect.left && x <= rect.right && y >= rect.top && y <= rect.bottom
}

function isTopmostTarget(x: number, y: number, hoverEl: HTMLElement, avatarEl: HTMLElement): boolean {
  if (typeof document === 'undefined' || typeof document.elementFromPoint !== 'function') {
    return true
  }
  const hit = document.elementFromPoint(x, y)
  if (!hit) return true
  return hoverEl.contains(hit) || hit.contains(avatarEl)
}

function isHoverPointer(e: PointerEvent): boolean {
  return !e.pointerType || e.pointerType === 'mouse' || e.pointerType === 'pen'
}

function flushGaze(): void {
  rafId = 0
  if (reducedMotion || !pointerInside) {
    for (const entry of entries) {
      setNeutral(entry.el)
    }
    return
  }

  for (const entry of entries) {
    if (!entry.isActive()) {
      setNeutral(entry.el)
      continue
    }
    const avatarRect = entry.el.getBoundingClientRect()
    if (avatarRect.width <= 0 || avatarRect.height <= 0) {
      setNeutral(entry.el)
      continue
    }
    const hoverEl = resolveHoverTarget(entry.el)
    const hoverRect = resolveHoverRect(hoverEl, entry.el, avatarRect)
    if (!hoverRect) {
      setNeutral(entry.el)
      continue
    }
    if (!isPointInsideRect(pointerX, pointerY, hoverRect) || !isTopmostTarget(pointerX, pointerY, hoverEl, entry.el)) {
      setNeutral(entry.el)
      continue
    }

    const cx = avatarRect.left + avatarRect.width / 2
    const cy = avatarRect.top + avatarRect.height / 2
    const dx = pointerX - cx
    const dy = pointerY - cy
    const leftDist = Math.max(cx - hoverRect.left, avatarRect.width * 0.5)
    const rightDist = Math.max(hoverRect.right - cx, avatarRect.width * 0.5)
    const topDist = Math.max(cy - hoverRect.top, avatarRect.height * 0.5)
    const bottomDist = Math.max(hoverRect.bottom - cy, avatarRect.height * 0.5)
    const maxSpanXLeft = Math.max(52, avatarRect.width)
    const maxSpanXRight = Math.max(56, avatarRect.width)
    const maxSpanY = hoverEl.classList.contains('bot-sidebar')
      ? Math.max(44, avatarRect.height * 1.2)
      : Math.max(28, avatarRect.height * 0.75)
    const spanX =
      dx < 0
        ? Math.min(maxSpanXLeft, Math.max(leftDist * 0.84, 10))
        : Math.min(maxSpanXRight, Math.max(rightDist * 0.84, 10))
    const spanY =
      dy < 0
        ? Math.min(maxSpanY, Math.max(topDist * 0.8, 10))
        : Math.min(maxSpanY, Math.max(bottomDist * 0.8, 10))
    const rx = dx / spanX
    const ry = dy / spanY
    const dist = Math.hypot(rx, ry)
    const scale = dist > 0 ? Math.tanh(dist * 1.35) / dist : 0
    const nx = rx * scale
    const ny = ry * scale

    entry.el.setAttribute('data-gaze-active', 'true')
    entry.el.style.setProperty('--look-x', (nx * 7.5).toFixed(2))
    entry.el.style.setProperty('--look-y', (ny * 6.5).toFixed(2))
    entry.el.style.setProperty('--look-tilt', (nx * 11.5).toFixed(2))
  }
}

function scheduleFlush(): void {
  if (typeof window === 'undefined' || rafId !== 0) return
  rafId = -1
  const id = window.requestAnimationFrame(flushGaze)
  if (rafId === -1) rafId = id
}

function onPointerMove(e: PointerEvent): void {
  if (!isHoverPointer(e)) {
    if (pointerInside) {
      pointerInside = false
      scheduleFlush()
    }
    return
  }
  pointerX = e.clientX
  pointerY = e.clientY
  pointerInside = true
  scheduleFlush()
}

function onPointerClear(): void {
  pointerInside = false
  scheduleFlush()
}

function onViewportScroll(): void {
  if (pointerInside) scheduleFlush()
}

function attachListeners(): void {
  if (listenersAttached || typeof window === 'undefined') return
  listenersAttached = true
  reducedMotion = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false
  window.addEventListener('pointermove', onPointerMove, { passive: true, capture: true })
  window.addEventListener('scroll', onViewportScroll, { passive: true, capture: true })
  window.addEventListener('resize', onViewportScroll, { passive: true })
  window.addEventListener('blur', onPointerClear)
  document.addEventListener('pointerleave', onPointerClear)
  document.documentElement?.addEventListener('mouseleave', onPointerClear)
}

function detachListeners(): void {
  if (!listenersAttached || entries.size > 0 || typeof window === 'undefined') return
  listenersAttached = false
  if (rafId !== 0) {
    window.cancelAnimationFrame(rafId)
    rafId = 0
  }
  window.removeEventListener('pointermove', onPointerMove, true)
  window.removeEventListener('scroll', onViewportScroll, true)
  window.removeEventListener('resize', onViewportScroll)
  window.removeEventListener('blur', onPointerClear)
  document.removeEventListener('pointerleave', onPointerClear)
  document.documentElement?.removeEventListener('mouseleave', onPointerClear)
}

export function usePointerGaze(
  elRef: Ref<HTMLElement | null>,
  isActive: () => boolean,
): void {
  let entry: GazeEntry | null = null

  onMounted(() => {
    const el = elRef.value
    if (!el) return
    entry = { el, isActive }
    entries.add(entry)
    attachListeners()
    if (pointerInside) scheduleFlush()
  })

  watch(
    isActive,
    (active) => {
      if (entry && pointerInside && (active || entry.el.hasAttribute('data-gaze-active'))) {
        scheduleFlush()
      }
    },
    { flush: 'post' },
  )

  onBeforeUnmount(() => {
    if (entry) {
      entries.delete(entry)
      setNeutral(entry.el)
      entry = null
    }
    detachListeners()
  })
}
