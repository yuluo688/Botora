import {
  ApiError,
  type UnifiedFileItem,
  type WorkspaceFileEntry,
  type WorkspaceTextFile,
} from '@/types'
import { getResolvedLocale, translate } from '@/composables/useLocale'
import { apiRequest, getCsrfToken } from './client'

export function listAllUnifiedFiles(sourceBot = ''): Promise<UnifiedFileItem[]> {
  const query = sourceBot ? `?source_bot=${encodeURIComponent(sourceBot)}` : ''
  return apiRequest<UnifiedFileItem[]>(`/all-files${query}`)
}

export function listWorkspaceFiles(botId: string, path = ''): Promise<WorkspaceFileEntry[]> {
  return apiRequest<WorkspaceFileEntry[]>(`/bots/${botId}/files?path=${encodeURIComponent(path)}`)
}

export function readWorkspaceText(botId: string, path: string): Promise<WorkspaceTextFile> {
  return apiRequest<WorkspaceTextFile>(`/bots/${botId}/files/text?path=${encodeURIComponent(path)}`)
}

export function createWorkspaceDirectory(
  botId: string,
  payload: { parent: string; name: string },
): Promise<{ created: boolean }> {
  return apiRequest<{ created: boolean }>(`/bots/${botId}/files/directories`, 'POST', payload)
}

export function saveWorkspaceTextCopy(
  botId: string,
  payload: { path: string; version: string; name: string; content: string },
): Promise<{ saved: boolean }> {
  return apiRequest<{ saved: boolean }>(`/bots/${botId}/files/text-copy`, 'POST', payload)
}

export async function uploadWorkspaceFile(
  botId: string,
  targetPath: string,
  file: File,
  csrf = getCsrfToken() ?? '',
): Promise<{ uploaded: boolean }> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/octet-stream',
    'X-Botora-Locale': getResolvedLocale(),
  }
  if (csrf) {
    headers['X-CSRF-Token'] = csrf
  }
  const response = await fetch(`/api/bots/${botId}/files?path=${encodeURIComponent(targetPath)}`, {
    method: 'POST',
    headers,
    body: file,
  })
  const raw = await response.text()
  let parsed: { uploaded?: boolean; message?: string; code?: string } = {}
  if (raw) {
    try {
      parsed = JSON.parse(raw)
    } catch {
      if (response.ok) {
        throw new ApiError(translate('api.uploadInvalidResponse'), response.status)
      }
    }
  }
  if (!response.ok) {
    throw new ApiError(parsed.message || translate('api.uploadFailed'), response.status, parsed.code || '')
  }
  return { uploaded: !!parsed.uploaded }
}
