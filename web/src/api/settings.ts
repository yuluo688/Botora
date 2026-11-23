import type { AppSettings, SettingsResponse } from '@/types'
import { apiRequest } from './client'

export function getAppSettings(): Promise<SettingsResponse> {
  return apiRequest<SettingsResponse>('/settings')
}

export function saveAppSettings(payload: AppSettings): Promise<SettingsResponse> {
  return apiRequest<SettingsResponse>('/settings', 'PUT', payload)
}
