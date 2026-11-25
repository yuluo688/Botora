import type {
  AppSettings,
  ProbeProviderPayload,
  ProbeProviderResponse,
  SettingsResponse,
} from '@/types'
import { apiRequest } from './client'

export function getAppSettings(): Promise<SettingsResponse> {
  return apiRequest<SettingsResponse>('/settings')
}

export function saveAppSettings(payload: AppSettings): Promise<SettingsResponse> {
  return apiRequest<SettingsResponse>('/settings', 'PUT', payload)
}

export function testModelProvider(
  payload: ProbeProviderPayload,
): Promise<ProbeProviderResponse> {
  return apiRequest<ProbeProviderResponse>('/settings/provider/test', 'POST', payload)
}
