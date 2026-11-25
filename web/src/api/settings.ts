import type {
  AppSettings,
  MCPServer,
  ProbeProviderPayload,
  ProbeProviderResponse,
  SettingsResponse,
  SkillItem,
  TestMCPServerResponse,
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

export function testMCPServer(payload: MCPServer): Promise<TestMCPServerResponse> {
  return apiRequest<TestMCPServerResponse>('/settings/mcp/test', 'POST', payload)
}

export function listSkills(): Promise<{ skills: SkillItem[] }> {
  return apiRequest<{ skills: SkillItem[] }>('/skills')
}

export function saveSkill(id: string, payload: SkillItem): Promise<SkillItem> {
  return apiRequest<SkillItem>(`/skills/${encodeURIComponent(id)}`, 'PUT', payload)
}

export function deleteSkill(id: string): Promise<{ deleted: boolean }> {
  return apiRequest<{ deleted: boolean }>(`/skills/${encodeURIComponent(id)}`, 'DELETE')
}
