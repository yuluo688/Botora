import type {
  LessonPanelState,
  Publication,
  Task,
  TaskDetail,
  TaskPage,
  UserInputSubmission,
} from '@/types'
import { apiRequest } from './client'

export function getTaskDetail(taskId: string): Promise<TaskDetail> {
  return apiRequest<TaskDetail>(`/tasks/${taskId}`)
}

export function submitTaskInput(
  taskId: string,
  payload: UserInputSubmission,
): Promise<Task> {
  return apiRequest<Task>(`/tasks/${taskId}/input`, 'POST', payload)
}

export function listBotTasks(botId: string, before = ''): Promise<TaskPage> {
  const query = before ? `?before=${encodeURIComponent(before)}` : ''
  return apiRequest<TaskPage>(`/bots/${botId}/tasks${query}`)
}

export function cancelTask(taskId: string, version: number): Promise<Task> {
  return apiRequest<Task>(`/tasks/${taskId}/cancel`, 'POST', { version })
}

export function handoffTask(
  taskId: string,
  payload: { bot_id: string; goal: string },
): Promise<Task> {
  return apiRequest<Task>(`/tasks/${taskId}/handoff`, 'POST', payload)
}

export function listTaskPublications(taskId: string): Promise<Publication[]> {
  return apiRequest<Publication[]>(`/tasks/${taskId}/publications`)
}

export function testLessonTask(taskId: string, clientRequestId: string): Promise<Task> {
  return apiRequest<Task>(`/tasks/${taskId}/lesson-test`, 'POST', {
    client_request_id: clientRequestId,
  })
}

export function teachAction(
  taskId: string,
  payload: { version: number; token: string; action: string; target: string },
): Promise<LessonPanelState> {
  return apiRequest<LessonPanelState>(`/tasks/${taskId}/teaching`, 'POST', payload)
}
