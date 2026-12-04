import type { Conversation, MessageSubmissionRequest, Task } from '@/types'
import { apiRequest } from './client'

export function getConversation(botId: string, before?: number): Promise<Conversation> {
  const query = before ? `?before=${before}` : ''
  return apiRequest<Conversation>(`/bots/${botId}/conversation${query}`)
}

export function sendChatMessage(
  botId: string,
  payload: MessageSubmissionRequest,
): Promise<Task> {
  return apiRequest<Task>(`/bots/${botId}/messages`, 'POST', payload)
}

export function deleteChatMessage(
  botId: string,
  taskId: string,
  role: 'user' | 'assistant',
): Promise<null> {
  return apiRequest<null>(`/bots/${botId}/messages/${taskId}/${role}`, 'DELETE')
}

export function regenerateChatMessage(
  botId: string,
  taskId: string,
): Promise<Task> {
  return apiRequest<Task>(
    `/bots/${encodeURIComponent(botId)}/messages/${encodeURIComponent(taskId)}/regenerate`,
    'POST',
  )
}
