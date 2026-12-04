import { computed, onBeforeUnmount, ref, toValue, type MaybeRefOrGetter } from 'vue'
import { uploadChatFile, uploadChatImage } from '@/api'
import type { CapacityLimits, ChatImageInfo, ChatInputFileInfo } from '@/types'
import { formatErrorMessage } from '@/utils/format'
import { prepareImageForUpload } from '@/utils/imageUpload'
import { formatByteLimit, resolveCapacityLimits } from '@/utils/limits'

const VISION_IMAGE_MIME_TYPES = new Set(['image/png', 'image/jpeg', 'image/webp'])
const VISION_IMAGE_EXTENSIONS = new Set(['png', 'jpg', 'jpeg', 'webp'])

export interface PendingImageItem {
  localId: string
  kind: 'image' | 'file'
  name: string
  size: number
  previewUrl: string
  uploading: boolean
  error?: string
  uploaded?: ChatImageInfo
  uploadedFile?: ChatInputFileInfo
}

function isVisionImageFile(file: Blob): boolean {
  const mime = (file.type || '').toLowerCase()
  if (VISION_IMAGE_MIME_TYPES.has(mime)) return true
  if (mime && mime.startsWith('image/')) return false
  if (file instanceof File && file.name) {
    const ext = file.name.split('.').pop()?.toLowerCase() ?? ''
    return VISION_IMAGE_EXTENSIONS.has(ext)
  }
  return false
}

export function useComposerImages(
  limitsSource?: MaybeRefOrGetter<Partial<CapacityLimits> | undefined>,
  onToast?: (msg: string) => void,
) {
  const limits = computed(() => resolveCapacityLimits(toValue(limitsSource)))
  const items = ref<PendingImageItem[]>([])
  const dragging = ref(false)
  let dragDepth = 0

  function revokeItem(item: PendingImageItem): void {
    if (item.previewUrl.startsWith('blob:')) {
      URL.revokeObjectURL(item.previewUrl)
    }
  }

  function clearAll(): void {
    for (const item of items.value) revokeItem(item)
    items.value = []
  }

  function removeAt(localId: string): void {
    const found = items.value.find((i) => i.localId === localId)
    if (found) revokeItem(found)
    items.value = items.value.filter((i) => i.localId !== localId)
  }

  function countByKind(kind: 'image' | 'file'): number {
    return items.value.filter((i) => i.kind === kind).length
  }

  function totalPendingBytes(): number {
    return items.value.reduce((sum, item) => sum + Math.max(0, Number(item.size || 0)), 0)
  }

  async function addImageEntry(file: Blob): Promise<boolean> {
    const active = limits.value
    if (countByKind('image') >= active.chat_input_image_max_count) {
      onToast?.(`单条消息最多附带 ${active.chat_input_image_max_count} 张图片`)
      return false
    }
    const rawName = file instanceof File && file.name ? file.name : 'pasted-image.png'
    const localId = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
    let prepared: Awaited<ReturnType<typeof prepareImageForUpload>>
    try {
      prepared = await prepareImageForUpload(file, rawName, {
        maxDimension: active.image_resample_max_dimension,
        maxBytes: active.chat_input_image_max_bytes,
      })
    } catch (err) {
      onToast?.(formatErrorMessage(err, '无法读取所选图片'))
      return true
    }

    if (prepared.blob.size > active.chat_input_image_max_bytes) {
      URL.revokeObjectURL(prepared.previewUrl)
      onToast?.(`${rawName} 超过 ${formatByteLimit(active.chat_input_image_max_bytes)} 图片大小限制`)
      return true
    }
    if (totalPendingBytes() + prepared.blob.size > active.chat_message_max_total_bytes) {
      URL.revokeObjectURL(prepared.previewUrl)
      onToast?.(`单条消息附件与图片合计不能超过 ${formatByteLimit(active.chat_message_max_total_bytes)}`)
      return false
    }

    const entry: PendingImageItem = {
      localId,
      kind: 'image',
      name: prepared.name,
      size: prepared.blob.size,
      previewUrl: prepared.previewUrl,
      uploading: true,
    }
    items.value = [...items.value, entry]

    void uploadChatImage(prepared.blob, prepared.name, prepared.mimeType)
      .then((info) => {
        const current = items.value.find((i) => i.localId === localId)
        if (!current) return
        current.uploading = false
        current.uploaded = info
        current.size = info.size
        current.error = undefined
      })
      .catch((err) => {
        const current = items.value.find((i) => i.localId === localId)
        if (!current) return
        current.uploading = false
        current.error = formatErrorMessage(err, '图片上传失败')
        onToast?.(current.error)
      })
    return true
  }

  function addGenericFileEntry(file: Blob): boolean {
    const active = limits.value
    if (countByKind('file') >= active.chat_input_file_max_count) {
      onToast?.(`单条消息最多附带 ${active.chat_input_file_max_count} 个文件`)
      return false
    }
    const rawName = file instanceof File && file.name ? file.name : 'attachment.bin'
    if (file.size > active.chat_input_file_max_bytes) {
      onToast?.(`${rawName} 超过 ${formatByteLimit(active.chat_input_file_max_bytes)} 大小限制`)
      return true
    }
    if (totalPendingBytes() + file.size > active.chat_message_max_total_bytes) {
      onToast?.(`单条消息附件与图片合计不能超过 ${formatByteLimit(active.chat_message_max_total_bytes)}`)
      return false
    }
    const localId = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
    const entry: PendingImageItem = {
      localId,
      kind: 'file',
      name: rawName,
      size: file.size,
      previewUrl: '',
      uploading: true,
    }
    items.value = [...items.value, entry]

    void uploadChatFile(file, rawName, file.type || 'application/octet-stream')
      .then((info) => {
        const current = items.value.find((i) => i.localId === localId)
        if (!current) return
        current.uploading = false
        current.uploadedFile = info
        current.size = info.size
        current.name = info.name
        current.error = undefined
      })
      .catch((err) => {
        const current = items.value.find((i) => i.localId === localId)
        if (!current) return
        current.uploading = false
        current.error = formatErrorMessage(err, '附件上传失败')
        onToast?.(current.error)
      })
    return true
  }

  async function addFiles(files: Iterable<File | Blob>): Promise<void> {
    const list = Array.from(files)
    if (!list.length) return

    let warnImageLimit = false
    let warnFileLimit = false
    for (const file of list) {
      const active = limits.value
      if (isVisionImageFile(file)) {
        if (countByKind('image') >= active.chat_input_image_max_count) {
          if (!warnImageLimit) {
            onToast?.(`单条消息最多附带 ${active.chat_input_image_max_count} 张图片`)
            warnImageLimit = true
          }
          continue
        }
        await addImageEntry(file)
      } else {
        if (countByKind('file') >= active.chat_input_file_max_count) {
          if (!warnFileLimit) {
            onToast?.(`单条消息最多附带 ${active.chat_input_file_max_count} 个文件`)
            warnFileLimit = true
          }
          continue
        }
        addGenericFileEntry(file)
      }
    }
  }

  function onPaste(event: ClipboardEvent): void {
    const clipboardFiles: File[] = []
    for (const item of Array.from(event.clipboardData?.items ?? [])) {
      if (item.kind === 'file') {
        const file = item.getAsFile()
        if (file) clipboardFiles.push(file)
      }
    }
    if (!clipboardFiles.length && event.clipboardData?.files?.length) {
      clipboardFiles.push(...Array.from(event.clipboardData.files))
    }
    if (clipboardFiles.length) {
      event.preventDefault()
      void addFiles(clipboardFiles)
    }
  }

  function onDragEnter(event: DragEvent): void {
    if (Array.from(event.dataTransfer?.types ?? []).includes('Files')) {
      dragDepth += 1
      dragging.value = true
    }
  }

  function onDragLeave(): void {
    dragDepth = Math.max(0, dragDepth - 1)
    if (dragDepth === 0) dragging.value = false
  }

  function onDrop(event: DragEvent): void {
    dragDepth = 0
    dragging.value = false
    const files = Array.from(event.dataTransfer?.files ?? [])
    if (files.length) {
      event.preventDefault()
      void addFiles(files)
    }
  }

  async function addExistingImage(info: ChatImageInfo): Promise<void> {
    const active = limits.value
    if (countByKind('image') >= active.chat_input_image_max_count) {
      onToast?.(`单条消息最多附带 ${active.chat_input_image_max_count} 张图片`)
      return
    }
    if (info.size > active.chat_input_image_max_bytes) {
      onToast?.(`${info.name || '图片'} 超过 ${formatByteLimit(active.chat_input_image_max_bytes)} 图片大小限制`)
      return
    }
    if (totalPendingBytes() + Math.max(0, info.size) > active.chat_message_max_total_bytes) {
      onToast?.(`单条消息附件与图片合计不能超过 ${formatByteLimit(active.chat_message_max_total_bytes)}`)
      return
    }
    const localId = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
    const previewUrl = `/api/chat-images/${info.id}`
    const entry: PendingImageItem = {
      localId,
      kind: 'image',
      name: info.name || 'image.png',
      size: info.size || 0,
      previewUrl,
      uploading: true,
    }
    items.value = [...items.value, entry]
    try {
      const resp = await fetch(previewUrl)
      if (!resp.ok) throw new Error('无法读取原图')
      const blob = await resp.blob()
      const rawMime = info.mime_type || blob.type
      const mimeType: 'image/jpeg' | 'image/png' | 'image/webp' =
        rawMime === 'image/jpeg' || rawMime === 'image/webp' ? rawMime : 'image/png'
      const uploaded = await uploadChatImage(
        blob,
        info.name || 'image.png',
        mimeType,
      )
      const current = items.value.find((i) => i.localId === localId)
      if (!current) return
      current.uploading = false
      current.uploaded = uploaded
      current.size = uploaded.size
      current.error = undefined
    } catch (err) {
      const current = items.value.find((i) => i.localId === localId)
      if (!current) return
      current.uploading = false
      current.error = formatErrorMessage(err, '引用图片失败')
      onToast?.(current.error)
    }
  }

  const hasUploading = computed(() => items.value.some((i) => i.uploading))
  const hasFailed = computed(() => items.value.some((i) => Boolean(i.error)))
  const maxTotalItems = computed(
    () => limits.value.chat_input_image_max_count + limits.value.chat_input_file_max_count,
  )
  const uploadedImageIds = computed(() =>
    items.value
      .filter((i) => i.kind === 'image')
      .map((i) => i.uploaded?.id)
      .filter((id): id is string => Boolean(id)),
  )
  const uploadedFileIds = computed(() =>
    items.value
      .filter((i) => i.kind === 'file')
      .map((i) => i.uploadedFile?.id)
      .filter((id): id is string => Boolean(id)),
  )

  function handleFileSelect(event: Event): void {
    const input = event.target as HTMLInputElement | null
    if (input?.files?.length) {
      void addFiles(input.files)
      input.value = ''
    }
  }

  onBeforeUnmount(() => clearAll())

  return {
    items,
    limits,
    maxTotalItems,
    dragging,
    hasUploading,
    hasFailed,
    uploadedImageIds,
    uploadedFileIds,
    handleFileSelect,
    addFiles,
    addExistingImage,
    removeAt,
    clearAll,
    onPaste,
    onDragEnter,
    onDragLeave,
    onDrop,
  }
}
