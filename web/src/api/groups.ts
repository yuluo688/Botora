import type {
  ChatGroup,
  CreateGroupPayload,
  DequeuedGroupMessage,
  GroupConversation,
  GroupMessage,
  GroupMessageSubmissionRequest,
  GroupRun,
  ReorderPayload,
  UpdateGroupPayload,
} from '@/types'
import { apiRequest } from './client'

export function listGroups(): Promise<ChatGroup[]> {
  return apiRequest<ChatGroup[]>('/groups')
}

export function createGroup(payload: CreateGroupPayload): Promise<ChatGroup> {
  return apiRequest<ChatGroup>('/groups', 'POST', payload)
}

export function updateGroup(groupId: string, payload: UpdateGroupPayload): Promise<ChatGroup> {
  return apiRequest<ChatGroup>(`/groups/${groupId}`, 'PATCH', payload)
}

export function updateGroupUI(
  groupId: string,
  payload: { pinned?: boolean; avatar_image_id?: string },
): Promise<ChatGroup> {
  return apiRequest<ChatGroup>(`/groups/${groupId}/ui`, 'PATCH', payload)
}

export function reorderGroups(payload: ReorderPayload): Promise<ChatGroup[]> {
  return apiRequest<ChatGroup[]>('/groups/order', 'PUT', payload)
}

export function archiveGroup(groupId: string): Promise<ChatGroup> {
  return apiRequest<ChatGroup>(`/groups/${groupId}`, 'DELETE')
}

export function getGroupConversation(
  groupId: string,
  before?: number,
): Promise<GroupConversation> {
  const query = before ? `?before=${before}` : ''
  return apiRequest<GroupConversation>(`/groups/${groupId}/conversation${query}`)
}

export function sendGroupMessage(
  groupId: string,
  payload: GroupMessageSubmissionRequest,
): Promise<{ run: GroupRun; message: GroupMessage }> {
  return apiRequest<{ run: GroupRun; message: GroupMessage }>(
    `/groups/${groupId}/messages`,
    'POST',
    payload,
  )
}

export function stopGroupRun(groupId: string): Promise<ChatGroup> {
  return apiRequest<ChatGroup>(`/groups/${groupId}/stop`, 'POST', {})
}

export function continueGroupRun(groupId: string): Promise<GroupRun> {
  return apiRequest<GroupRun>(`/groups/${groupId}/continue`, 'POST', {})
}

export function deleteGroupMessage(groupId: string, msgId: number): Promise<null> {
  return apiRequest<null>(`/groups/${groupId}/messages/${msgId}`, 'DELETE')
}

export function sendQueuedGroupMessageNow(
  groupId: string,
  msgId: number,
): Promise<{ run: GroupRun; message: GroupMessage }> {
  return apiRequest<{ run: GroupRun; message: GroupMessage }>(
    `/groups/${encodeURIComponent(groupId)}/messages/${msgId}/send-now`,
    'POST',
    {},
  )
}

export function dequeueGroupMessage(
  groupId: string,
  msgId: number,
): Promise<DequeuedGroupMessage> {
  return apiRequest<DequeuedGroupMessage>(
    `/groups/${encodeURIComponent(groupId)}/messages/${msgId}/dequeue`,
    'POST',
    {},
  )
}

export function deleteQueuedGroupMessage(
  groupId: string,
  msgId: number,
): Promise<null> {
  return apiRequest<null>(
    `/groups/${encodeURIComponent(groupId)}/messages/${msgId}/queued`,
    'DELETE',
  )
}
