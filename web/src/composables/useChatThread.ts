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

export async function copyMessageToClipboard(
  value: string,
  showToast: (msg: string) => void,
  errorText = '无法访问剪贴板，请选择文本复制。',
): Promise<void> {
  try {
    await navigator.clipboard.writeText(value)
    showToast('已复制到剪贴板')
  } catch {
    showToast(errorText)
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
