import type {
  Bot,
  CreateBotPayload,
  HostControlLevel,
  Routine,
  RoutineRun,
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
