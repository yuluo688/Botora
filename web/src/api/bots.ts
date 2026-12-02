import type {
  Bot,
  BotMemoryHistoryItem,
  BotMemoryItem,
  CreateBotMemoryPayload,
  CreateBotPayload,
  EventRuleItem,
  HostControlLevel,
  Routine,
  RoutineRun,
  RuleAuditItem,
  SavedLesson,
  UpdateBotPayload,
  UpdateBotUIPayload,
} from '@/types'
import { apiRequest } from './client'

export function listBots(): Promise<Bot[]> {
  return apiRequest<Bot[]>('/bots')
}

export function createBot(payload: CreateBotPayload): Promise<Bot> {
  return apiRequest<Bot>('/bots', 'POST', payload)
}

export function updateBot(botId: string, payload: UpdateBotPayload): Promise<Bot> {
  return apiRequest<Bot>(`/bots/${botId}`, 'PATCH', payload)
}

export function updateBotProfile(
  botId: string,
  payload: {
    name: string
    role: string
    host_control?: HostControlLevel
    model_provider_id?: string
    model_id?: string
    mcp_servers?: string[]
    skills?: string[]
  },
): Promise<Bot> {
  return apiRequest<Bot>(`/bots/${botId}`, 'PATCH', payload)
}

export function updateBotUI(botId: string, payload: UpdateBotUIPayload): Promise<Bot> {
  return apiRequest<Bot>(`/bots/${botId}/ui`, 'PATCH', payload)
}

export function archiveBot(botId: string): Promise<Bot> {
  return apiRequest<Bot>(`/bots/${botId}`, 'DELETE')
}

export function getBotMemory(botId: string): Promise<{ text: string }> {
  return apiRequest<{ text: string }>(`/bots/${botId}/memory`)
}

export function saveBotMemory(botId: string, text: string): Promise<{ text: string }> {
  return apiRequest<{ text: string }>(`/bots/${botId}/memory`, 'PUT', { text })
}

export function deleteBotMemory(botId: string): Promise<void> {
  return apiRequest<void>(`/bots/${botId}/memory`, 'DELETE')
}

export function listBotLessons(botId: string): Promise<SavedLesson[]> {
  return apiRequest<SavedLesson[]>(`/bots/${botId}/lessons`)
}

export function listAllRoutines(): Promise<Routine[]> {
  return apiRequest<Routine[]>('/routines')
}

export function listBotRoutines(botId: string): Promise<Routine[]> {
  return apiRequest<Routine[]>(`/bots/${botId}/routines`)
}

export function listRoutineRuns(botId: string, routineId: string, before?: number): Promise<RoutineRun[]> {
  const query = before ? `?before=${before}` : ''
  return apiRequest<RoutineRun[]>(`/bots/${botId}/routines/${routineId}/runs${query}`)
}

export function toggleBotRoutine(
  botId: string,
  routineId: string,
  enabled: boolean,
): Promise<Routine> {
  return apiRequest<Routine>(`/bots/${botId}/routines/${routineId}`, 'PATCH', { enabled })
}

export function deleteBotRoutine(botId: string, routineId: string): Promise<null> {
  return apiRequest<null>(`/bots/${botId}/routines/${routineId}`, 'DELETE')
}

export function listBotMemories(
  botId: string,
  params?: { q?: string; kind?: string; archived?: boolean },
): Promise<{ items: BotMemoryItem[] }> {
  const sp = new URLSearchParams()
  if (params?.q) sp.set('q', params.q)
  if (params?.kind) sp.set('kind', params.kind)
  if (params?.archived) sp.set('archived', '1')
  const qs = sp.toString()
  return apiRequest<{ items: BotMemoryItem[] }>(`/bots/${botId}/memories${qs ? `?${qs}` : ''}`)
}

export function createBotMemory(botId: string, payload: CreateBotMemoryPayload): Promise<BotMemoryItem> {
  return apiRequest<BotMemoryItem>(`/bots/${botId}/memories`, 'POST', payload)
}

export function updateBotMemory(
  memoryId: string,
  payload: { content?: string; kind?: string; pinned?: boolean; action?: 'archive' | 'restore' },
): Promise<BotMemoryItem> {
  return apiRequest<BotMemoryItem>(`/memories/${memoryId}`, 'PATCH', payload)
}

export function deleteBotMemoryItem(memoryId: string): Promise<void> {
  return apiRequest<void>(`/memories/${memoryId}`, 'DELETE')
}

export function sweepBotMemories(botId: string): Promise<{ archived: number }> {
  return apiRequest<{ archived: number }>(`/bots/${botId}/memories/sweep`, 'POST', {})
}

export function listMemoryHistory(memoryId: string): Promise<{ items: BotMemoryHistoryItem[] }> {
  return apiRequest<{ items: BotMemoryHistoryItem[] }>(`/memories/${memoryId}/history`)
}

export function listGroupMemories(groupId: string, q?: string): Promise<{ items: BotMemoryItem[] }> {
  const qs = q ? `?q=${encodeURIComponent(q)}` : ''
  return apiRequest<{ items: BotMemoryItem[] }>(`/groups/${groupId}/memories${qs}`)
}

export function createGroupMemory(groupId: string, payload: CreateBotMemoryPayload): Promise<BotMemoryItem> {
  return apiRequest<BotMemoryItem>(`/groups/${groupId}/memories`, 'POST', payload)
}

export function listEventRules(botId?: string): Promise<{ items: EventRuleItem[] }> {
  const qs = botId ? `?bot_id=${encodeURIComponent(botId)}` : ''
  return apiRequest<{ items: EventRuleItem[] }>(`/rules${qs}`)
}

export function saveEventRule(rule: EventRuleItem): Promise<EventRuleItem> {
  return apiRequest<EventRuleItem>('/rules', 'POST', rule)
}

export function deleteEventRule(ruleId: string): Promise<void> {
  return apiRequest<void>(`/rules/${encodeURIComponent(ruleId)}`, 'DELETE')
}

export function auditEventRules(): Promise<{ items: RuleAuditItem[] }> {
  return apiRequest<{ items: RuleAuditItem[] }>('/rules/audit')
}
