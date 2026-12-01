export type ModelProtocol = 'responses' | 'chat_completions' | 'anthropic' | 'gemini' | (string & {})

export type MCPTransport = 'stdio' | 'streamable_http' | 'sse' | (string & {})

export interface MCPServer {
  id: string
  name: string
  enabled: boolean
  transport: MCPTransport
  command?: string
  args?: string[]
  env?: Record<string, string>
  has_env?: boolean
  url?: string
  headers?: Record<string, string>
  has_headers?: boolean
  skip_confirmation?: boolean
}

export interface MCPToolSummary {
  name: string
  safe_name: string
  description?: string
}

export interface TestMCPServerResponse {
  ok: boolean
  tools: MCPToolSummary[]
  latency_ms: number
}

export interface SkillItem {
  id: string
  name: string
  description: string
  enabled: boolean
  context?: '' | 'inline' | 'fork' | 'fork_with_context' | (string & {})
  agent?: string
  model?: string
  content: string
  base_directory?: string
  updated_at?: string
}

export type ReasoningEffort =
  | ''
  | 'none'
  | 'minimal'
  | 'low'
  | 'medium'
  | 'high'
  | 'xhigh'
  | 'max'
  | (string & {})

export interface ProviderModel {
  id: string
  context_tokens?: number
  reasoning_effort?: ReasoningEffort
  include_encrypted_reasoning?: boolean
}

export interface ModelProvider {
  id: string
  name: string
  protocol: ModelProtocol
  endpoint: string
  api_key?: string
  has_key?: boolean
  models: ProviderModel[]
}

export interface ModelConfig {
  endpoint: string
  model: string
  models?: string[]
  protocol?: ModelProtocol
  reasoning_effort?: '' | 'none' | 'minimal' | 'low' | 'medium' | 'high' | 'xhigh' | 'max' | (string & {})
  api_key?: string
  include_encrypted_reasoning: boolean
  context_tokens?: number
}

export interface AppSettings {
  revision: number
  providers?: ModelProvider[]
  mcp_servers?: MCPServer[]
  default_provider_id?: string
  default_model_id?: string
  use_default_for_unspecified?: boolean
  backup_model?: { provider_id: string; model_id: string } | null
  fixture_model?: ModelConfig | null
  github_login?: boolean
  workspace_patches?: boolean
  desktop_image?: string
  x_account_id?: string
  x_user_token?: string
  github_event_repository?: string
  github_event_bot?: string
  github_event_secret?: string
  update_auto_check?: boolean
  update_auto_download?: boolean
  update_channel?: 'stable' | 'beta' | (string & {})
  update_mirror_url?: string
  auto_start?: boolean
  token_usage_enabled?: boolean
  system_log_enabled?: boolean
}

export interface ProbeProviderPayload {
  provider_id?: string
  protocol: ModelProtocol
  endpoint: string
  api_key?: string
}

export interface ProbeProviderResponse {
  ok: boolean
  normalized_endpoint: string
  models: string[]
  latency_ms: number
}

export interface SettingsResponse {
  settings: AppSettings
  session: import('./api').SessionInfo
  https: boolean
  linux: boolean
  auto_start_supported?: boolean
  notice?: string
}

export interface WebsiteLogin {
  id: string
  name: string
  login_url: string
  revision: number
  bot_id?: string
}

export interface WebsiteLoginPayload {
  name: string
  login_url: string
  username?: string
  password?: string
  revision?: number
}

export interface PersonalVaultField {
  label: string
  value: string
}

export interface PersonalVaultSummary {
  id: string
  name: string
  revision: number
}

export interface PersonalVaultEntry extends PersonalVaultSummary {
  fields: PersonalVaultField[]
}

export interface PersonalVaultPayload {
  name: string
  fields: PersonalVaultField[]
  revision?: number
}
