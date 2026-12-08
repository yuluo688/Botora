import type { Locale, LocalePreference } from '@/composables/useLocale'
import type {
  AppSettings,
  ChatGPTModelSummary,
  ChatGPTOAuthAccount,
  ChatGPTOAuthFlow,
  ChatGPTOAuthState,
  MCPServer,
  PersonalVaultEntry,
  PersonalVaultPayload,
  PersonalVaultSummary,
  ProbeProviderPayload,
  ProbeProviderResponse,
  SettingsResponse,
  SkillItem,
  TailscaleStatus,
  TestMCPServerResponse,
  WebsiteLogin,
  WebsiteLoginPayload,
} from '@/types'
import { apiRequest } from './client'

export function getAppSettings(): Promise<SettingsResponse> {
  return apiRequest<SettingsResponse>('/settings')
}

export function saveAppSettings(payload: AppSettings): Promise<SettingsResponse> {
  return apiRequest<SettingsResponse>('/settings', 'PUT', payload)
}

export function updateLocalePreference(
  locale: LocalePreference,
): Promise<{ locale: LocalePreference; resolved: Locale }> {
  return apiRequest<{ locale: LocalePreference; resolved: Locale }>('/locale', 'PUT', { locale })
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

export function listWebsiteLogins(): Promise<WebsiteLogin[]> {
  return apiRequest<WebsiteLogin[]>('/settings/password-vault')
}

export function saveWebsiteLogin(payload: WebsiteLoginPayload, id?: string): Promise<WebsiteLogin> {
  const path = id ? `/settings/password-vault/${encodeURIComponent(id)}` : '/settings/password-vault'
  return apiRequest<WebsiteLogin>(path, id ? 'PUT' : 'POST', payload)
}

export function deleteWebsiteLogin(id: string, revision: number): Promise<null> {
  return apiRequest<null>(`/settings/password-vault/${encodeURIComponent(id)}`, 'DELETE', { revision })
}

const personalVaultPath = '/settings/password-vault/personal'

export function listPersonalVaultEntries(): Promise<PersonalVaultSummary[]> {
  return apiRequest<PersonalVaultSummary[]>(personalVaultPath)
}

export function readPersonalVaultEntry(id: string): Promise<PersonalVaultEntry> {
  return apiRequest<PersonalVaultEntry>(`${personalVaultPath}/${encodeURIComponent(id)}`)
}

export function savePersonalVaultEntry(payload: PersonalVaultPayload, id?: string): Promise<PersonalVaultSummary> {
  const path = id ? `${personalVaultPath}/${encodeURIComponent(id)}` : personalVaultPath
  return apiRequest<PersonalVaultSummary>(path, id ? 'PUT' : 'POST', payload)
}

export function deletePersonalVaultEntry(id: string, revision: number): Promise<null> {
  return apiRequest<null>(`${personalVaultPath}/${encodeURIComponent(id)}`, 'DELETE', { revision })
}

export function getTailscaleStatus(): Promise<TailscaleStatus> {
  return apiRequest<TailscaleStatus>('/settings/tailscale')
}

export function logoutTailscaleTSNet(): Promise<TailscaleStatus> {
  return apiRequest<TailscaleStatus>('/settings/tailscale/logout', 'POST', {})
}

export function getChatGPTOAuthState(): Promise<ChatGPTOAuthState> {
  return apiRequest<ChatGPTOAuthState>('/settings/chatgpt-oauth')
}

export function ackChatGPTOAuthWelcome(): Promise<ChatGPTOAuthState> {
  return apiRequest<ChatGPTOAuthState>('/settings/chatgpt-oauth/welcome-ack', 'POST', {})
}

export function startChatGPTOAuthFlow(payload: {
  mode?: 'new_account' | 'reauthorize' | 'enable_plan'
  account_id?: string
  label?: string
}): Promise<ChatGPTOAuthFlow> {
  return apiRequest<ChatGPTOAuthFlow>('/settings/chatgpt-oauth/flows', 'POST', payload)
}

export function getChatGPTOAuthFlow(flowId: string): Promise<ChatGPTOAuthFlow> {
  return apiRequest<ChatGPTOAuthFlow>(`/settings/chatgpt-oauth/flows/${encodeURIComponent(flowId)}`)
}

export function submitChatGPTOAuthCallback(flowId: string, callbackUrl: string): Promise<ChatGPTOAuthFlow> {
  return apiRequest<ChatGPTOAuthFlow>(
    `/settings/chatgpt-oauth/flows/${encodeURIComponent(flowId)}/callback`,
    'POST',
    { callback_url: callbackUrl },
  )
}

export function cancelChatGPTOAuthFlow(flowId: string): Promise<ChatGPTOAuthFlow> {
  return apiRequest<ChatGPTOAuthFlow>(`/settings/chatgpt-oauth/flows/${encodeURIComponent(flowId)}`, 'DELETE')
}

export function discoverChatGPTOAuthModels(accountId: string): Promise<{
  ok: boolean
  account: ChatGPTOAuthAccount
  models: ChatGPTModelSummary[]
  latency_ms: number
}> {
  return apiRequest(`/settings/chatgpt-oauth/accounts/${encodeURIComponent(accountId)}/models`, 'POST', {})
}

export function renameChatGPTOAuthAccount(accountId: string, label: string): Promise<{
  ok: boolean
  account: ChatGPTOAuthAccount
}> {
  return apiRequest(`/settings/chatgpt-oauth/accounts/${encodeURIComponent(accountId)}`, 'PATCH', { label })
}

export function logoutChatGPTOAuthAccount(accountId: string): Promise<{
  ok: boolean
  account: ChatGPTOAuthAccount
  warning?: string
}> {
  return apiRequest(`/settings/chatgpt-oauth/accounts/${encodeURIComponent(accountId)}/logout`, 'POST', {})
}

export function removeChatGPTOAuthAccount(accountId: string): Promise<{ ok: boolean }> {
  return apiRequest(`/settings/chatgpt-oauth/accounts/${encodeURIComponent(accountId)}`, 'DELETE')
}
