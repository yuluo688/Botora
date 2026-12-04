import type { TaskActionResult, Workspace } from '@/types'
import { apiRequest } from './client'

export function getWorkspace(botId: string): Promise<Workspace> {
  return apiRequest<Workspace>(`/bots/${botId}/workspace`)
}

export function restoreWorkspacePages(
  botId: string,
  revision: string,
): Promise<{ restored: boolean }> {
  return apiRequest<{ restored: boolean }>(`/bots/${botId}/workspace/restore`, 'POST', {
    revision,
    confirm: true,
  })
}

export function runWorkspaceAction(
  botId: string,
  kind: 'takeover' | 'release',
  payload: { saved_revision?: string; task_id?: string; version?: number },
): Promise<TaskActionResult> {
  return apiRequest<TaskActionResult>(`/bots/${botId}/workspace/${kind}`, 'POST', payload)
}
