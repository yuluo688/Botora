import { ApiError, type ChatImageInfo, type ChatInputFileInfo } from '@/types'
import { getCsrfToken } from '@/api/client'
import { getResolvedLocale, translate, type MessageKey } from '@/composables/useLocale'

async function uploadBinaryAttachment<T>(
  endpoint: string,
  blob: Blob,
  name: string,
  mimeType: string,
  actionKey: MessageKey,
): Promise<T> {
  const csrf = getCsrfToken()
  const headers: Record<string, string> = {
    Accept: 'application/json',
    'Content-Type': mimeType || 'application/octet-stream',
    'X-Botora-Locale': getResolvedLocale(),
  }
  if (csrf) {
    headers['X-CSRF-Token'] = csrf
  }
  const response = await fetch(`${endpoint}?name=${encodeURIComponent(name)}`, {
    method: 'POST',
    headers,
    body: blob,
  })
  const raw = await response.text()
  let parsed: unknown = null
  if (raw) {
    try {
      parsed = JSON.parse(raw)
    } catch {
      if (response.ok) {
        throw new ApiError(
          translate('api.actionInvalidResponse', { action: translate(actionKey) }),
          response.status,
          'invalid_response',
        )
      }
    }
  }
  if (response.ok) {
    return parsed as T
  }
  const problem = (parsed && typeof parsed === 'object' ? parsed : {}) as {
    message?: string
    code?: string
  }
  throw new ApiError(
    problem.message || translate('api.actionFailed', { action: translate(actionKey) }),
    response.status,
    problem.code || '',
  )
}

export function uploadChatImage(
  blob: Blob,
  name: string,
  mimeType: 'image/jpeg' | 'image/png' | 'image/webp',
): Promise<ChatImageInfo> {
  return uploadBinaryAttachment<ChatImageInfo>('/api/chat-images', blob, name, mimeType, 'api.imageUploadLabel')
}

export function uploadAvatarImage(
  blob: Blob,
  name: string,
  mimeType: 'image/jpeg' | 'image/png' | 'image/webp',
): Promise<ChatImageInfo> {
  return uploadBinaryAttachment<ChatImageInfo>('/api/avatars', blob, name, mimeType, 'api.imageUploadLabel')
}

export function uploadChatFile(
  blob: Blob,
  name: string,
  mimeType?: string,
): Promise<ChatInputFileInfo> {
  return uploadBinaryAttachment<ChatInputFileInfo>(
    '/api/chat-files',
    blob,
    name,
    mimeType || blob.type || 'application/octet-stream',
    'api.fileUploadLabel',
  )
}
