import { onBeforeUnmount, onMounted, type Ref } from 'vue'

interface GazeEntry {
  el: HTMLElement
  isActive: () => boolean
}

const entries = new Set<GazeEntry>()
let rafId = 0
let listenersAttached = false
let pointerX = 0
let pointerY = 0
let pointerInside = false
let reducedMotion = false

const HOVER_TARGET_SELECTOR = '.bot-row, .auth-mascot-tile, .group-member-card'

function setNeutral(el: HTMLElement): void {
  el.removeAttribute('data-gaze-active')
  el.style.setProperty('--look-x', '0')
  el.style.setProperty('--look-y', '0')
  el.style.setProperty('--look-tilt', '0')
}

function resolveHoverTarget(el: HTMLElement): HTMLElement {
  return (el.closest(HOVER_TARGET_SELECTOR) as HTMLElement | null) ?? el
}

function isPointInsideRect(x: number, y: number, rect: DOMRect): boolean {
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
    const hoverRect = hoverEl === entry.el ? avatarRect : hoverEl.getBoundingClientRect()
    if (hoverRect.width <= 0 || hoverRect.height <= 0) {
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
    const spanX = dx < 0 ? Math.min(52, Math.max(leftDist * 0.84, 10)) : Math.min(56, Math.max(rightDist * 0.84, 10))
    const spanY = dy < 0 ? Math.min(28, Math.max(topDist * 0.8, 10)) : Math.min(28, Math.max(bottomDist * 0.8, 10))
    const nx = Math.max(-1, Math.min(1, dx / spanX))
    const ny = Math.max(-1, Math.min(1, dy / spanY))

    entry.el.setAttribute('data-gaze-active', 'true')
    entry.el.style.setProperty('--look-x', (nx * 7.8).toFixed(2))
    entry.el.style.setProperty('--look-y', (ny * 5.8).toFixed(2))
    entry.el.style.setProperty('--look-tilt', (nx * 13.5).toFixed(2))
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
  window.addEventListener('pointermove', onPointerMove, { passive: true })
  window.addEventListener('scroll', onViewportScroll, { passive: true, capture: true })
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
  window.removeEventListener('pointermove', onPointerMove)
  window.removeEventListener('scroll', onViewportScroll, true)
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

  onBeforeUnmount(() => {
    if (entry) {
      entries.delete(entry)
      setNeutral(entry.el)
      entry = null
    }
    detachListeners()
  })
}
