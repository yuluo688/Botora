import type {
  Task,
  TaskDetail,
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

export function cancelTask(taskId: string, version: number): Promise<Task> {
  return apiRequest<Task>(`/tasks/${taskId}/cancel`, 'POST', { version })
}
