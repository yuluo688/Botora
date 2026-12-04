import type { ApplyUpdatePayload, SystemUpdateStatus } from '@/types'
import { apiRequest } from './client'

export function getSystemUpdateStatus(): Promise<SystemUpdateStatus> {
  return apiRequest<SystemUpdateStatus>('/system/update')
}

export function checkSystemUpdate(): Promise<SystemUpdateStatus> {
  return apiRequest<SystemUpdateStatus>('/system/update/check', 'POST')
}

export function downloadSystemUpdate(): Promise<SystemUpdateStatus> {
  return apiRequest<SystemUpdateStatus>('/system/update/download', 'POST')
}

export function applySystemUpdate(payload: ApplyUpdatePayload = {}): Promise<SystemUpdateStatus> {
  return apiRequest<SystemUpdateStatus>('/system/update/apply', 'POST', payload)
}

export function cancelWaitIdleUpdate(): Promise<SystemUpdateStatus> {
  return apiRequest<SystemUpdateStatus>('/system/update/apply', 'DELETE')
}
