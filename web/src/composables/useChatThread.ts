import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
  watch,
  type Ref,
} from 'vue'
import type { LightboxImageItem } from '@/components/common/ImageLightbox.vue'
import type { ChatImageInfo, ContextMenuItem, MessageSubmissionState } from '@/types'
import { useContextMenu } from '@/composables/useContextMenu'
import { translate } from '@/composables/useLocale'
import { syncChatLogScrollbarVar } from '@/utils/chatTurn'
import { copyTextToClipboard } from '@/utils/clipboard'
import { formatErrorMessage } from '@/utils/format'

function buildLightboxItems(images: ChatImageInfo[]): LightboxImageItem[] {
  return images.map((img) => ({
    src: `/api/chat-images/${img.id}`,
    name: img.name,
    caption: `${img.width} × ${img.height} · ${Math.max(1, Math.ceil(img.size / 1024))} KB`,
    downloadUrl: `/api/chat-images/${img.id}?download=1`,
    chatImage: img,
  }))
}

export async function copyMessageToClipboard(
  value: string,
  showToast: (msg: string) => void,
  errorText = translate('common.clipboardUnavailable'),
): Promise<void> {
  if (await copyTextToClipboard(value)) {
    showToast(translate('common.copiedToClipboard'))
  } else {
    showToast(errorText)
  }
}

export function isTouchContextMenu(event: Event): boolean {
  if (event.type !== 'contextmenu') return false
  const pointer = event as MouseEvent & {
    pointerType?: string
    sourceCapabilities?: { firesTouchEvents?: boolean }
  }
  if (pointer.pointerType === 'touch' || pointer.sourceCapabilities?.firesTouchEvents) {
    return true
  }
  if (
    pointer.pointerType !== 'mouse' &&
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(hover: none) and (pointer: coarse)').matches
  ) {
    return true
  }
  return false
}

function useMessageTap() {
  let downState: {
    x: number
    y: number
    at: number
    hadSelection: boolean
    wasOpen: boolean
  } | null = null

  function hasActiveSelection(): boolean {
    if (typeof window === 'undefined') return false
    const selection = window.getSelection()
    return Boolean(selection && !selection.isCollapsed && selection.toString().trim())
  }

  function onPointerDown(event: PointerEvent, wasOpen = false): void {
    if (event.pointerType === 'mouse') {
      downState = null
      return
    }
    downState = {
      x: event.clientX,
      y: event.clientY,
      at: Date.now(),
      hadSelection: hasActiveSelection(),
      wasOpen,
    }
  }

  function onPointerCancel(): void {
    downState = null
  }

  function shouldOpenOnClick(
    event: MouseEvent,
    enabled: boolean,
    currentlyOpen = false,
  ): 'open' | 'close' | 'ignore' {
    const down = downState
    downState = null
    if (!enabled) return 'ignore'
    const target = event.target as HTMLElement | null
    if (
      target?.closest(
        'a, button, input, textarea, select, summary, [role="button"], .message-hover-actions',
      )
    ) {
      return 'ignore'
    }
    if (hasActiveSelection()) return 'ignore'
    if (down) {
      const elapsed = Date.now() - down.at
      const moved = Math.hypot(event.clientX - down.x, event.clientY - down.y)
      if (down.hadSelection || elapsed >= 300 || moved > 12) return 'ignore'
      if (down.wasOpen) return 'close'
    } else if (currentlyOpen) {
      return 'close'
    }
    return 'open'
  }

  return {
    onPointerDown,
    onPointerCancel,
    shouldOpenOnClick,
  }
}

export function useMessageMenuController<T>(isTouchActions: Ref<boolean>) {
  const context = useContextMenu<T>()
  const tap = useMessageTap()
  let handledOpenEvent: Event | null = null

  function isOpenFor(anchorKey: string): boolean {
    return context.menu.value?.anchorKey === anchorKey
  }

  function openContext(
    event: MouseEvent,
    items: ContextMenuItem[],
    title: string,
    data: T,
    anchorKey?: string,
    anchorEl?: HTMLElement | null,
  ): void {
    if (isTouchContextMenu(event)) return
    handledOpenEvent = event
    if (isTouchActions.value) {
      const hasCursorPoint = Boolean(event.clientX || event.clientY)
      const target = hasCursorPoint
        ? null
        : (anchorEl ?? (event.currentTarget as HTMLElement | null))
      context.openAnchored(target, items, title, data, {
        anchorKey,
        event,
        popover: true,
      })
      return
    }
    context.open(event, items, title, data)
  }

  function handleKey(
    event: KeyboardEvent,
    items: ContextMenuItem[],
    title: string,
    data: T,
    anchorKey?: string,
    anchorEl?: HTMLElement | null,
  ): void {
    if (event.key !== 'ContextMenu' && !(event.shiftKey && event.key === 'F10')) return
    handledOpenEvent = event
    if (isTouchActions.value) {
      const target = anchorEl ?? (event.currentTarget as HTMLElement | null)
      context.openAnchored(target, items, title, data, {
        anchorKey,
        event,
        popover: true,
      })
      return
    }
    context.keyboard(event, items, title, data)
  }

  function toggleAnchored(
    event: MouseEvent,
    anchorKey: string,
    items: ContextMenuItem[],
    title: string,
    data: T,
    anchorEl?: HTMLElement | null,
  ): void {
    if (isOpenFor(anchorKey)) {
      context.close()
      return
    }
    handledOpenEvent = event
    const target = anchorEl ?? (event.currentTarget as HTMLElement | null)
    context.openAnchored(target, items, title, data, {
      anchorKey,
      event,
      popover: true,
    })
  }

  function onTapPointerDown(event: PointerEvent, anchorKey: string): void {
    tap.onPointerDown(event, isOpenFor(anchorKey))
  }

  function onTap(
    event: MouseEvent,
    anchorKey: string,
    getItems: () => ContextMenuItem[],
    title: string,
    data: T,
    getAnchorEl?: () => HTMLElement | null,
  ): void {
    const action = tap.shouldOpenOnClick(event, isTouchActions.value, isOpenFor(anchorKey))
    if (action === 'close') {
      context.close()
      return
    }
    if (action === 'open') {
      handledOpenEvent = event
      const current = event.currentTarget as HTMLElement | null
      const target = getAnchorEl?.() ?? current
      context.openAnchored(target, getItems(), title, data, {
        anchorKey,
        event,
        popover: true,
      })
    }
  }

  function onContainerClick(event: MouseEvent): void {
    if (!context.menu.value) return
    if (event === handledOpenEvent) {
      handledOpenEvent = null
      return
    }
    const target = event.target as HTMLElement | null
    if (target?.closest('.message-action-popover, [data-message-menu-toggle]')) return
    context.close()
  }

  return {
    menu: context.menu,
    close: context.close,
    isOpenFor,
    openContext,
    handleKey,
    toggleAnchored,
    onTapPointerDown,
    onTap,
    onTapPointerCancel: tap.onPointerCancel,
    onContainerClick,
  }
}

export function useChatThread<T extends { id: number }>(options: {
  content: Ref<HTMLDivElement | null>
  log: Ref<HTMLDivElement | null>
  visible: () => boolean
  currentItems: () => T[] | undefined
  nextBefore: () => number | undefined
  submission: () => MessageSubmissionState | undefined
  live?: () => unknown
  fetchOlder: (before: number) => Promise<{ items: T[]; nextBefore?: number }>
  onAccepted?: (preserveDraft: boolean) => void
}) {
  const { content, log } = options
  const lightbox = ref<{ images: LightboxImageItem[]; index: number } | null>(null)
  const older = ref([]) as Ref<T[]>
  const cursor = ref<number | null>(null)
  const loadingOlder = ref(false)
  const historyError = ref('')
  const following = ref(true)

  let scrollObserver: ResizeObserver | undefined
  let lastScrollTop = 0
  let lastViewportBottom = 0

  const items = computed(() => {
    const merged = new Map<number, T>(older.value.map((item) => [item.id, item]))
    for (const item of options.currentItems() ?? []) merged.set(item.id, item)
    return Array.from(merged.values()).sort((a, b) => a.id - b.id)
  })

  function patchOlderItem(id: number, updater: (item: T) => T): void {
    const idx = older.value.findIndex((item) => item.id === id)
    if (idx === -1) return
    const next = [...older.value]
    next[idx] = updater(next[idx]!)
    older.value = next
  }

  function mergeOlderItems(freshItems: T[]): void {
    if (!older.value.length || !freshItems.length) return
    const byId = new Map(freshItems.map((item) => [item.id, item]))
    let changed = false
    const next = older.value.map((item) => {
      const updated = byId.get(item.id)
      if (!updated) return item
      changed = true
      return updated
    })
    if (changed) older.value = next
  }

  function openImageLightbox(images: ChatImageInfo[], index: number): void {
    lightbox.value = { index, images: buildLightboxItems(images) }
  }

  function recordScrollPosition(el: HTMLElement): void {
    const maxTop = Math.max(0, el.scrollHeight - el.clientHeight)
    const effectiveTop = Math.min(el.scrollTop, maxTop)
    lastScrollTop = effectiveTop
    lastViewportBottom = effectiveTop + el.clientHeight
  }

  function pinToLatest(): void {
    if (!options.visible() || !following.value || !log.value) return
    const el = log.value
    el.scrollTop = el.scrollHeight
    recordScrollPosition(el)
  }

  function syncLogLayout(): void {
    if (!options.visible()) return
    syncChatLogScrollbarVar(log.value)
    if (following.value) {
      pinToLatest()
    } else if (log.value) {
      recordScrollPosition(log.value)
    }
  }

  function showLatest(): void {
    following.value = true
    pinToLatest()
    void nextTick(pinToLatest)
  }

  function onScroll(): void {
    if (!options.visible() || !log.value) return
    const el = log.value
    const { scrollHeight, scrollTop, clientHeight } = el
    if (scrollHeight - scrollTop - clientHeight < 72) {
      following.value = true
      recordScrollPosition(el)
      return
    }
    if (following.value) {
      const viewportBottom = scrollTop + clientHeight
      if (scrollTop < lastScrollTop && viewportBottom < lastViewportBottom) {
        following.value = false
      }
    }
    recordScrollPosition(el)
  }

  async function loadOlder(): Promise<void> {
    const before = cursor.value ?? options.nextBefore()
    if (!before || loadingOlder.value) return
    loadingOlder.value = true
    historyError.value = ''
    try {
      const page = await options.fetchOlder(before)
      const oldHeight = log.value?.scrollHeight ?? 0
      const oldTop = log.value?.scrollTop ?? 0
      following.value = false
      older.value = [...page.items, ...older.value]
      cursor.value = page.nextBefore ?? 0
      await nextTick()
      if (options.visible() && log.value) {
        log.value.scrollTop = oldTop + log.value.scrollHeight - oldHeight
        onScroll()
      }
    } catch (err) {
      historyError.value = formatErrorMessage(err, translate('common.loadingFailedRetry'))
    } finally {
      loadingOlder.value = false
    }
  }

  onMounted(() => {
    if (typeof ResizeObserver === 'function' && content.value && log.value) {
      scrollObserver = new ResizeObserver(syncLogLayout)
      scrollObserver.observe(content.value)
      scrollObserver.observe(log.value)
    }
    syncLogLayout()
  })

  onBeforeUnmount(() => scrollObserver?.disconnect())
  watch(options.visible, syncLogLayout, { flush: 'post' })

  watch(
    () => Boolean(options.submission()?.busy),
    (busy) => {
      if (busy) showLatest()
    },
  )

  watch(
    () => options.submission()?.accepted,
    (id) => {
      if (!id) return
      options.onAccepted?.(Boolean(options.submission()?.preserveDraft))
      showLatest()
    },
  )

  watch(
    options.live ? [items, options.live] : items,
    () => {
      pinToLatest()
    },
    { flush: 'post' },
  )

  watch(options.currentItems, (current, previous) => {
    if (!current?.length || !previous?.length) return
    const firstId = current[0]!.id
    const evicted = previous.filter((item) => item.id < firstId)
    if (evicted.length) older.value = [...older.value, ...evicted]
  })

  return {
    lightbox,
    openImageLightbox,
    older,
    cursor,
    loadingOlder,
    historyError,
    following,
    items,
    pinToLatest,
    syncLogLayout,
    showLatest,
    onScroll,
    loadOlder,
    patchOlderItem,
    mergeOlderItems,
  }
}
