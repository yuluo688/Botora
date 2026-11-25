import { ApiError, type ChatImageInfo, type ChatInputFileInfo } from '@/types'
import { getCsrfToken } from '@/api/client'

async function uploadBinaryAttachment<T>(
  endpoint: string,
  blob: Blob,
  name: string,
  mimeType: string,
  fallbackError: string,
): Promise<T> {
  const csrf = getCsrfToken()
  const headers: Record<string, string> = {
    Accept: 'application/json',
    'Content-Type': mimeType || 'application/octet-stream',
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
        throw new ApiError(`${fallbackError}返回无效响应`, response.status, 'invalid_response')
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
  throw new ApiError(problem.message || `${fallbackError}失败`, response.status, problem.code || '')
}

export function uploadChatImage(
  blob: Blob,
  name: string,
  mimeType: 'image/jpeg' | 'image/png' | 'image/webp',
): Promise<ChatImageInfo> {
  return uploadBinaryAttachment<ChatImageInfo>('/api/chat-images', blob, name, mimeType, '图片上传')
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
    '附件上传',
  )
}
