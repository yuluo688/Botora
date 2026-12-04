import { onBeforeUnmount, ref, watch, type CSSProperties } from 'vue'

export interface ReorderItem {
  id: string
  pinned: boolean
}

export interface ReorderResult {
  ids: string[]
  pinned?: Record<string, boolean>
}

export interface UseListReorderOptions<T extends ReorderItem> {
  items: () => readonly T[]
  enabled: () => boolean
  containerEl: () => HTMLElement | null
  sectionEl: () => HTMLElement | null
  onCommit: (result: ReorderResult) => void
  onStart?: () => void
}

interface PendingDrag {
  itemId: string
  pointerId: number
  startX: number
  startY: number
  threshold: number
  active: boolean
  startScrollTop: number
  fromIndex: number
  step: number
  tops: number[]
  heights: number[]
  centers: number[]
  lastClientY: number
}

export function computeReorderedList<T extends ReorderItem>(
  items: readonly T[],
  fromIndex: number,
  targetIndex: number,
): ReorderResult | null {
  if (
    fromIndex < 0 ||
    targetIndex < 0 ||
    fromIndex >= items.length ||
    targetIndex >= items.length ||
    fromIndex === targetIndex
  ) {
    return null
  }
  const next = [...items]
  const [moved] = next.splice(fromIndex, 1)
  if (!moved) return null
  next.splice(targetIndex, 0, moved)

  const pinnedCount = items.reduce((count, item) => count + (item.pinned ? 1 : 0), 0)
  const nextPinned = targetIndex < pinnedCount
  const pinned = nextPinned !== moved.pinned ? { [moved.id]: nextPinned } : undefined
  return {
    ids: next.map((item) => item.id),
    pinned,
  }
}

export function useListReorder<T extends ReorderItem>(options: UseListReorderOptions<T>) {
  const draggingId = ref<string | null>(null)
  const fromIndex = ref(-1)
  const targetIndex = ref(-1)
  const dragDeltaY = ref(0)
  const dragStep = ref(0)

  let pending: PendingDrag | null = null
  let suppressClick = false
  let suppressTimer: ReturnType<typeof setTimeout> | undefined
  let scrollRafId = 0

  function clearSuppressTimer(): void {
    if (suppressTimer !== undefined) {
      clearTimeout(suppressTimer)
      suppressTimer = undefined
    }
  }

  function armClickSuppression(): void {
    suppressClick = true
    clearSuppressTimer()
    suppressTimer = setTimeout(() => {
      suppressClick = false
      suppressTimer = undefined
    }, 120)
  }

  function stopAutoScroll(): void {
    if (scrollRafId !== 0 && typeof window !== 'undefined') {
      window.cancelAnimationFrame(scrollRafId)
      scrollRafId = 0
    }
  }

  function detachListeners(): void {
    if (typeof window === 'undefined') return
    window.removeEventListener('pointermove', onPointerMove)
    window.removeEventListener('pointerup', onPointerUp)
    window.removeEventListener('pointercancel', onPointerCancel)
    window.removeEventListener('keydown', onWindowKeyDown)
    window.removeEventListener('blur', onWindowBlur)
  }

  function resetDragState(): void {
    stopAutoScroll()
    detachListeners()
    pending = null
    draggingId.value = null
    fromIndex.value = -1
    targetIndex.value = -1
    dragDeltaY.value = 0
    dragStep.value = 0
  }

  function activatePendingDrag(): boolean {
    if (!pending) return false
    const list = options.items()
    const section = options.sectionEl()
    if (!section || list.length < 2) return false

    const idx = list.findIndex((item) => item.id === pending!.itemId)
    if (idx < 0) return false

    const rowMap = new Map<string, HTMLElement>()
    for (const el of section.querySelectorAll<HTMLElement>('[data-reorder-id]')) {
      const id = el.dataset.reorderId
      if (id) rowMap.set(id, el)
    }

    const container = options.containerEl()
    const scrollTop = container?.scrollTop ?? 0
    const tops: number[] = []
    const heights: number[] = []
    const centers: number[] = []
    let draggedHeight = 0

    for (let i = 0; i < list.length; i += 1) {
      const el = rowMap.get(list[i]!.id)
      if (!el) return false
      const rect = el.getBoundingClientRect()
      tops.push(rect.top + scrollTop)
      heights.push(rect.height)
      centers.push(rect.top + rect.height / 2 + scrollTop)
      if (i === idx) draggedHeight = rect.height
    }

    const step =
      idx < tops.length - 1
        ? tops[idx + 1]! - tops[idx]!
        : tops[idx]! - tops[idx - 1]!

    pending.active = true
    pending.startScrollTop = scrollTop
    pending.fromIndex = idx
    pending.step = step > 0 ? step : draggedHeight || 42
    pending.tops = tops
    pending.heights = heights
    pending.centers = centers

    draggingId.value = pending.itemId
    fromIndex.value = idx
    targetIndex.value = idx
    dragDeltaY.value = 0
    dragStep.value = pending.step

    options.onStart?.()
    startAutoScroll()
    return true
  }

  function updateDragMetrics(clientY: number): void {
    if (!pending || !pending.active) return
    pending.lastClientY = clientY
    const container = options.containerEl()
    const scrollTop = container?.scrollTop ?? 0
    const rawDelta = clientY + scrollTop - (pending.startY + pending.startScrollTop)
    const minDelta = pending.tops[0]! - pending.tops[pending.fromIndex]! - 6
    const maxDelta = pending.tops[pending.tops.length - 1]! - pending.tops[pending.fromIndex]! + 6
    const clampedDelta = Math.max(minDelta, Math.min(maxDelta, rawDelta))

    dragDeltaY.value = clampedDelta
    const draggedCenterY = pending.centers[pending.fromIndex]! + clampedDelta

    let next = targetIndex.value
    while (next < pending.centers.length - 1) {
      const nextIdx = next + 1
      const h = pending.heights[nextIdx]!
      const threshold = h > 0 ? pending.tops[nextIdx]! + h * 0.35 : pending.centers[nextIdx]!
      if (draggedCenterY >= threshold && (h > 0 || draggedCenterY > threshold)) {
        next = nextIdx
      } else {
        break
      }
    }
    while (next > 0) {
      const prevIdx = next - 1
      const h = pending.heights[prevIdx]!
      const threshold = h > 0 ? pending.tops[prevIdx]! + h * 0.65 : pending.centers[prevIdx]!
      if (draggedCenterY <= threshold && (h > 0 || draggedCenterY < threshold)) {
        next = prevIdx
      } else {
        break
      }
    }
    targetIndex.value = next
  }

  function stepAutoScroll(): void {
    scrollRafId = 0
    if (!pending || !pending.active || typeof window === 'undefined') return
    const container = options.containerEl()
    if (container && container.scrollHeight > container.clientHeight) {
      const rect = container.getBoundingClientRect()
      const edge = 36
      let speed = 0
      if (pending.lastClientY < rect.top + edge) {
        speed = -Math.max(2, Math.ceil(((rect.top + edge - pending.lastClientY) / edge) * 8))
      } else if (pending.lastClientY > rect.bottom - edge) {
        speed = Math.max(2, Math.ceil(((pending.lastClientY - (rect.bottom - edge)) / edge) * 8))
      }
      if (speed !== 0) {
        const before = container.scrollTop
        container.scrollTop += speed
        if (container.scrollTop !== before) {
          updateDragMetrics(pending.lastClientY)
        }
      }
    }
    scrollRafId = window.requestAnimationFrame(stepAutoScroll)
  }

  function startAutoScroll(): void {
    if (typeof window === 'undefined' || scrollRafId !== 0) return
    scrollRafId = window.requestAnimationFrame(stepAutoScroll)
  }

  function finishDrag(commit: boolean): void {
    const wasActive = Boolean(pending?.active)
    const from = fromIndex.value
    const to = targetIndex.value
    const list = options.items()

    resetDragState()

    if (!wasActive) return
    armClickSuppression()
    if (commit && from !== to) {
      const result = computeReorderedList(list, from, to)
      if (result) options.onCommit(result)
    }
  }

  function onPointerMove(event: PointerEvent): void {
    if (!pending || event.pointerId !== pending.pointerId) return
    if (!pending.active) {
      const dist = Math.hypot(event.clientX - pending.startX, event.clientY - pending.startY)
      if (dist < pending.threshold) return
      if (!activatePendingDrag()) {
        resetDragState()
        return
      }
    }
    updateDragMetrics(event.clientY)
  }

  function onPointerUp(event: PointerEvent): void {
    if (!pending || event.pointerId !== pending.pointerId) return
    finishDrag(true)
  }

  function onPointerCancel(event: PointerEvent): void {
    if (!pending || event.pointerId !== pending.pointerId) return
    finishDrag(false)
  }

  function onWindowKeyDown(event: KeyboardEvent): void {
    if (event.key === 'Escape' && pending?.active) {
      event.preventDefault()
      finishDrag(false)
    }
  }

  function onWindowBlur(): void {
    if (pending) finishDrag(false)
  }

  function onPointerDown(event: PointerEvent, itemId: string, viaHandle: boolean): void {
    if (!options.enabled()) return
    if (event.pointerType !== 'touch' && event.button !== 0) return
    if (event.pointerType === 'touch' && !viaHandle) return

    resetDragState()
    pending = {
      itemId,
      pointerId: event.pointerId,
      startX: event.clientX,
      startY: event.clientY,
      threshold: viaHandle && event.pointerType === 'touch' ? 3 : 5,
      active: false,
      startScrollTop: 0,
      fromIndex: -1,
      step: 0,
      tops: [],
      heights: [],
      centers: [],
      lastClientY: event.clientY,
    }

    if (typeof window !== 'undefined') {
      window.addEventListener('pointermove', onPointerMove)
      window.addEventListener('pointerup', onPointerUp)
      window.addEventListener('pointercancel', onPointerCancel)
      window.addEventListener('keydown', onWindowKeyDown)
      window.addEventListener('blur', onWindowBlur)
    }
  }

  function onKeyDown(event: KeyboardEvent, index: number): boolean {
    if (!options.enabled()) return false
    if (!event.altKey || (event.key !== 'ArrowUp' && event.key !== 'ArrowDown')) return false
    const list = options.items()
    const nextIndex = event.key === 'ArrowUp' ? index - 1 : index + 1
    if (nextIndex < 0 || nextIndex >= list.length) return false
    event.preventDefault()
    const result = computeReorderedList(list, index, nextIndex)
    if (result) options.onCommit(result)
    return true
  }

  function consumeClick(): boolean {
    if (!suppressClick) return false
    suppressClick = false
    clearSuppressTimer()
    return true
  }

  function rowStyle(index: number, itemId: string): CSSProperties | undefined {
    if (!draggingId.value) return undefined
    if (itemId === draggingId.value) {
      return { transform: `translate3d(0, ${dragDeltaY.value}px, 0) scale(1.015)` }
    }
    const from = fromIndex.value
    const to = targetIndex.value
    const step = dragStep.value
    if (from < to && index > from && index <= to) {
      return { transform: `translate3d(0, -${step}px, 0)` }
    }
    if (from > to && index >= to && index < from) {
      return { transform: `translate3d(0, ${step}px, 0)` }
    }
    return undefined
  }

  function predictedPinned(item: T, pinnedCount: number): boolean {
    if (draggingId.value === item.id && targetIndex.value >= 0) {
      return targetIndex.value < pinnedCount
    }
    return item.pinned
  }

  watch(
    () => options.enabled(),
    (ok) => {
      if (!ok && pending) finishDrag(false)
    },
  )

  onBeforeUnmount(() => {
    clearSuppressTimer()
    resetDragState()
  })

  return {
    draggingId,
    fromIndex,
    targetIndex,
    onPointerDown,
    onKeyDown,
    consumeClick,
    rowStyle,
    predictedPinned,
    cancel: () => finishDrag(false),
  }
}
