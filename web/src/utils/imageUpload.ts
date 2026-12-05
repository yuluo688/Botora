import { uploadAvatarImage } from '@/api/images'
import { translate } from '@/composables/useLocale'
import type { ChatImageInfo } from '@/types'
import { DEFAULT_CAPACITY_LIMITS } from './limits'

export type SupportedImageMime = 'image/jpeg' | 'image/png' | 'image/webp'

export interface PreparedImageUpload {
  blob: Blob
  mimeType: SupportedImageMime
  name: string
  previewUrl: string
}

export interface PrepareImageOptions {
  maxDimension?: number
  maxBytes?: number
  directKeepBytes?: number
  preserveTransparency?: boolean
}

const DIRECT_KEEP_BYTES = 700 * 1024
const AVATAR_MAX_DIMENSION = 512
const AVATAR_DIRECT_KEEP_BYTES = 512 * 1024

function normalizeMime(type: string): SupportedImageMime | null {
  if (type === 'image/jpeg' || type === 'image/jpg') return 'image/jpeg'
  if (type === 'image/png') return 'image/png'
  if (type === 'image/webp') return 'image/webp'
  return null
}

function replaceExtension(name: string, ext: string): string {
  const clean = (name || 'image').trim() || 'image'
  const dot = clean.lastIndexOf('.')
  const base = dot > 0 ? clean.slice(0, dot) : clean
  return `${base}.${ext}`
}

function loadImageElement(url: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const img = new Image()
    img.onload = () => resolve(img)
    img.onerror = () => reject(new Error(translate('imageUpload.readError')))
    img.src = url
  })
}

function encodeCanvas(
  canvas: HTMLCanvasElement,
  mimeType: SupportedImageMime,
  quality?: number,
): Promise<Blob | null> {
  return new Promise((resolve) => canvas.toBlob(resolve, mimeType, quality))
}

export async function prepareImageForUpload(
  file: Blob,
  rawName = 'image.png',
  options?: PrepareImageOptions,
): Promise<PreparedImageUpload> {
  const maxDimension =
    options?.maxDimension && options.maxDimension > 0
      ? options.maxDimension
      : DEFAULT_CAPACITY_LIMITS.image_resample_max_dimension
  const maxBytes =
    options?.maxBytes && options.maxBytes > 0
      ? options.maxBytes
      : DEFAULT_CAPACITY_LIMITS.chat_input_image_max_bytes
  const directKeepBytes =
    options?.directKeepBytes && options.directKeepBytes > 0
      ? options.directKeepBytes
      : DIRECT_KEEP_BYTES
  const preserveTransparency = Boolean(options?.preserveTransparency)

  const mime = normalizeMime(file.type)
  const isGif = file.type === 'image/gif'
  if (!mime && !isGif) {
    throw new Error(translate('imageUpload.unsupportedType'))
  }

  const previewUrl = URL.createObjectURL(file)
  if (
    typeof document === 'undefined' ||
    typeof HTMLCanvasElement === 'undefined' ||
    (mime && !isGif && file.size <= directKeepBytes && file.size <= maxBytes)
  ) {
    if (mime) {
      return { blob: file, mimeType: mime, name: rawName, previewUrl }
    }
  }

  try {
    const img = await loadImageElement(previewUrl)
    const srcW = img.naturalWidth || img.width
    const srcH = img.naturalHeight || img.height
    if (!srcW || !srcH) {
      if (mime) return { blob: file, mimeType: mime, name: rawName, previewUrl }
      throw new Error(translate('imageUpload.dimensionError'))
    }

    const scale = Math.min(1, maxDimension / Math.max(srcW, srcH))
    const width = Math.max(1, Math.round(srcW * scale))
    const height = Math.max(1, Math.round(srcH * scale))

    if (scale === 1 && !isGif && mime && file.size <= directKeepBytes && file.size <= maxBytes) {
      return { blob: file, mimeType: mime, name: rawName, previewUrl }
    }

    const canvas = document.createElement('canvas')
    canvas.width = width
    canvas.height = height
    const ctx = canvas.getContext('2d')
    if (!ctx) {
      if (mime) return { blob: file, mimeType: mime, name: rawName, previewUrl }
      throw new Error(translate('imageUpload.canvasUnsupported'))
    }
    ctx.drawImage(img, 0, 0, width, height)

    let targetMime: SupportedImageMime = preserveTransparency
      ? mime === 'image/webp'
        ? 'image/webp'
        : mime === 'image/jpeg'
          ? 'image/jpeg'
          : 'image/png'
      : mime === 'image/png' && file.size <= 1.2 * 1024 * 1024
        ? 'image/png'
        : 'image/jpeg'

    let encoded = await encodeCanvas(canvas, targetMime, targetMime === 'image/png' ? undefined : 0.88)
    if (encoded && encoded.size > maxBytes && targetMime === 'image/png') {
      const webpFallback = await encodeCanvas(canvas, 'image/webp', 0.86)
      if (webpFallback && webpFallback.size <= maxBytes) {
        encoded = webpFallback
        targetMime = 'image/webp'
      } else {
        const jpegFallback = await encodeCanvas(canvas, 'image/jpeg', 0.86)
        if (jpegFallback) {
          encoded = jpegFallback
          targetMime = 'image/jpeg'
        }
      }
    }
    if (!encoded) {
      if (mime) return { blob: file, mimeType: mime, name: rawName, previewUrl }
      throw new Error(translate('imageUpload.compressFailed'))
    }
    const ext = targetMime === 'image/png' ? 'png' : targetMime === 'image/webp' ? 'webp' : 'jpg'
    return {
      blob: encoded,
      mimeType: targetMime,
      name: replaceExtension(rawName, ext),
      previewUrl,
    }
  } catch (err) {
    if (mime && file.size <= maxBytes) {
      return { blob: file, mimeType: mime, name: rawName, previewUrl }
    }
    URL.revokeObjectURL(previewUrl)
    throw err
  }
}

export function prepareAvatarForUpload(
  file: Blob,
  rawName = 'avatar.png',
  options?: PrepareImageOptions,
): Promise<PreparedImageUpload> {
  return prepareImageForUpload(file, rawName, {
    maxDimension: AVATAR_MAX_DIMENSION,
    directKeepBytes: AVATAR_DIRECT_KEEP_BYTES,
    preserveTransparency: true,
    ...options,
  })
}

export async function uploadCustomAvatar(file: Blob, rawName = 'avatar.png'): Promise<ChatImageInfo> {
  const prepared = await prepareAvatarForUpload(file, rawName)
  try {
    return await uploadAvatarImage(prepared.blob, prepared.name, prepared.mimeType)
  } finally {
    URL.revokeObjectURL(prepared.previewUrl)
  }
}
