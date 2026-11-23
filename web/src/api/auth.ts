import type { SessionInfo, SetupStatus } from '@/types'
import { apiRequest } from './client'

export function getSession(): Promise<SessionInfo> {
  return apiRequest<SessionInfo>('/session')
}

export function getSetupStatus(): Promise<SetupStatus> {
  return apiRequest<SetupStatus>('/setup')
}

export function setupAdmin(payload: {
  password: string
  confirm_password: string
  setup_token: string
}): Promise<SessionInfo> {
  return apiRequest<SessionInfo>('/setup', 'POST', payload)
}

export function loginSession(payload: {
  password: string
  new_password?: string
  confirm_password?: string
}): Promise<SessionInfo> {
  return apiRequest<SessionInfo>('/session', 'POST', payload)
}

export function logoutSession(): Promise<null> {
  return apiRequest<null>('/session', 'DELETE')
}

export function changeAdminPassword(payload: {
  current_password: string
  new_password: string
  confirm_password: string
}): Promise<SessionInfo> {
  return apiRequest<SessionInfo>('/password', 'PUT', payload)
}
