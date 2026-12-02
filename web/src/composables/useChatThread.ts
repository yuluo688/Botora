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
import type { ChatImageInfo, MessageSubmissionState } from '@/types'
import { syncChatLogScrollbarVar } from '@/utils/chatTurn'
import { formatErrorMessage } from '@/utils/format'

export function buildLightboxItems(images: ChatImageInfo[]): LightboxImageItem[] {
  return images.map((img) => ({
    src: `/api/chat-images/${img.id}`,
    name: img.name,
    caption: `${img.width} × ${img.height} · ${Math.max(1, Math.ceil(img.size / 1024))} KB`,
    downloadUrl: `/api/chat-images/${img.id}?download=1`,
    chatImage: img,
  }))
}

export async function copyTextToClipboard(value: string): Promise<boolean> {
  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(value)
      return true
    } catch {
      // Fall back to execCommand for non-HTTPS LAN origins or restricted mobile browsers.
    }
  }
  if (typeof document === 'undefined' || !document.body) return false
  const textarea = document.createElement('textarea')
  textarea.value = value
  textarea.setAttribute('readonly', '')
  textarea.style.position = 'fixed'
  textarea.style.top = '0'
  textarea.style.left = '-9999px'
  textarea.style.fontSize = '16px'
  textarea.style.opacity = '0'
  const activeElement = document.activeElement as HTMLElement | null
  const selection = typeof window !== 'undefined' ? window.getSelection() : null
  const savedRanges: Range[] = []
  if (selection) {
    for (let i = 0; i < selection.rangeCount; i += 1) {
      savedRanges.push(selection.getRangeAt(i).cloneRange())
    }
  }
  document.body.appendChild(textarea)
  try {
    textarea.focus({ preventScroll: true })
    textarea.select()
    textarea.setSelectionRange(0, value.length)
    return typeof document.execCommand === 'function' && document.execCommand('copy')
  } catch {
    return false
  } finally {
    textarea.remove()
    if (selection) {
      selection.removeAllRanges()
      for (const range of savedRanges) selection.addRange(range)
    }
    activeElement?.focus?.({ preventScroll: true })
  }
}

export async function copyMessageToClipboard(
  value: string,
  showToast: (msg: string) => void,
  errorText = '无法访问剪贴板，请长按文本选择复制。',
): Promise<void> {
  if (await copyTextToClipboard(value)) {
    showToast('已复制到剪贴板')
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

export function useMessageActionBar() {
  const activeKey = ref<string | null>(null)
  let downState: { x: number; y: number; at: number; hadSelection: boolean } | null = null

  function hasActiveSelection(): boolean {
    if (typeof window === 'undefined') return false
    const selection = window.getSelection()
    return Boolean(selection && !selection.isCollapsed && selection.toString().trim())
  }

  function onPointerDown(event: PointerEvent): void {
    if (event.pointerType === 'mouse') {
      downState = null
      return
    }
    downState = {
      x: event.clientX,
      y: event.clientY,
      at: Date.now(),
      hadSelection: hasActiveSelection(),
    }
  }

  function onPointerCancel(): void {
    downState = null
  }

  function toggle(event: MouseEvent, key: string, enabled: boolean): void {
    const down = downState
    downState = null
    if (!enabled) return
    const target = event.target as HTMLElement | null
    if (
      target?.closest(
        'a, button, input, textarea, select, summary, [role="button"], .message-hover-actions',
      )
    ) {
      return
    }
    if (hasActiveSelection()) return
    if (down) {
      const elapsed = Date.now() - down.at
      const moved = Math.hypot(event.clientX - down.x, event.clientY - down.y)
      if (down.hadSelection || elapsed >= 300 || moved > 12) return
    }
    activeKey.value = activeKey.value === key ? null : key
  }

  function toggleDirect(key: string): void {
    activeKey.value = activeKey.value === key ? null : key
  }

  function close(): void {
    activeKey.value = null
  }

  function onLogClick(event: MouseEvent): void {
    if (!activeKey.value) return
    const target = event.target as HTMLElement | null
    if (target?.closest('.message-hover-actions')) return
    const owner = target?.closest<HTMLElement>('[data-action-key]')
    if (owner?.dataset.actionKey === activeKey.value) return
    activeKey.value = null
  }

  return {
    activeKey,
    onPointerDown,
    onPointerCancel,
    toggle,
    toggleDirect,
    close,
    onLogClick,
  }
}

export function useChatThread<T extends { id: number }>(options: {
  content: Ref<HTMLDivElement | null>
  log: Ref<HTMLDivElement | null>
  visible: () => boolean
  currentItems: () => T[] | undefined
  nextBefore: () => number | undefined
  submission: () => MessageSubmissionState | undefined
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

  const items = computed(() => {
    const merged = new Map<number, T>(older.value.map((item) => [item.id, item]))
    for (const item of options.currentItems() ?? []) merged.set(item.id, item)
    return Array.from(merged.values()).sort((a, b) => a.id - b.id)
  })

  function openImageLightbox(images: ChatImageInfo[], index: number): void {
    lightbox.value = { index, images: buildLightboxItems(images) }
  }

  function pinToLatest(): void {
    if (options.visible() && following.value && log.value) {
      log.value.scrollTop = log.value.scrollHeight
    }
  }

  function syncLogLayout(): void {
    if (!options.visible()) return
    syncChatLogScrollbarVar(log.value)
    pinToLatest()
  }

  function showLatest(): void {
    following.value = true
    void nextTick(pinToLatest)
  }

  function onScroll(): void {
    if (!options.visible() || !log.value) return
    const { scrollHeight, scrollTop, clientHeight } = log.value
    following.value = scrollHeight - scrollTop - clientHeight < 72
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
      historyError.value = formatErrorMessage(err, '加载失败，请重试。')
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
    () => options.submission()?.accepted,
    (id) => {
      if (!id) return
      options.onAccepted?.(Boolean(options.submission()?.preserveDraft))
      showLatest()
    },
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
  }
}
