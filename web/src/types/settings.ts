export type ModelProtocol = 'responses' | 'chat_completions' | 'anthropic' | 'gemini' | (string & {})

export type ProviderAuthType = '' | 'api_key' | 'chatgpt_oauth'

export type ChatGPTOAuthStatus = 'connected' | 'reauth_required' | 'plan_disabled' | 'signed_out'

export interface ChatGPTModelSummary {
  id: string
  display_name?: string
}

export interface ChatGPTOAuthAccount {
  id: string
  label?: string
  issuer: string
  subject: string
  email?: string
  name?: string
  client_id: string
  has_refresh_token: boolean
  plan_usage_enabled: boolean
  status: ChatGPTOAuthStatus | (string & {})
  expires_at?: string
  saved_at?: string
  granted_scopes?: string[]
  last_error_code?: string
  last_error_message?: string
  cached_models?: ChatGPTModelSummary[]
  models_synced_at?: string
}

export interface ChatGPTOAuthFlow {
  flow_id: string
  mode: 'new_account' | 'reauthorize' | 'enable_plan' | (string & {})
  account_id?: string
  redirect_uri: string
  authorize_url?: string
  browser_opened: boolean
  manual_required: boolean
  status: 'pending' | 'completed' | 'failed' | 'cancelled' | 'expired' | (string & {})
  error_code?: string
  error_message?: string
  account?: ChatGPTOAuthAccount
  expires_at: string
}

export interface ChatGPTOAuthState {
  ext_agent_host_id: string
  welcome_acked: boolean
  usage_manage_url: string
  desktop_browser_supported: boolean
  loopback_request: boolean
  can_start_oauth: boolean
  start_block_reason?: string
  accounts: ChatGPTOAuthAccount[]
  active_flow?: ChatGPTOAuthFlow
}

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
  display_name?: string
  context_tokens?: number
  reasoning_effort?: ReasoningEffort
  include_encrypted_reasoning?: boolean
}

export interface ModelProvider {
  id: string
  name: string
  auth_type?: ProviderAuthType
  oauth_account_id?: string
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

export type TailscaleMode = 'off' | 'client' | 'tsnet'

export interface TailscaleConfig {
  mode: TailscaleMode
  client_direct?: boolean
  client_serve?: boolean
  client_port?: number
  serve_port?: number
  hostname?: string
  auth_key?: string
  has_auth_key?: boolean
  clear_auth_key?: boolean
  control_url?: string
  tsnet_http?: boolean
  tsnet_https?: boolean
}

export interface TailscaleStatus {
  mode: TailscaleMode | string
  active: boolean
  state: 'disabled' | 'starting' | 'needs_login' | 'needs_approval' | 'running' | 'unavailable' | 'error' | (string & {})
  summary: string
  error?: string
  auth_url?: string
  access_urls?: string[]
  allowed_origins?: string[]
  local_url?: string
  client_installed: boolean
  client_state?: string
  client_dns_name?: string
  client_ips?: string[]
  client_serve_urls?: string[]
  client_serve_cmd?: string
  client_https_ready: boolean
  tsnet_state?: string
  tsnet_dns_name?: string
  tsnet_ips?: string[]
  tsnet_cert_ready: boolean
  tsnet_urls?: string[]
  config_managed?: boolean
}

export interface RemoteAccessConfig {
  local_only: boolean
  require_https: boolean
  listen?: string
  origins?: string[]
}

export interface AppSettings {
  revision: number
  providers?: ModelProvider[]
  mcp_servers?: MCPServer[]
  default_provider_id?: string
  default_model_id?: string
  use_default_for_unspecified?: boolean
  backup_model?: { provider_id: string; model_id: string } | null
  update_auto_check?: boolean
  update_auto_download?: boolean
  update_channel?: 'stable' | 'beta' | (string & {})
  update_mirror_url?: string
  auto_start?: boolean
  token_usage_enabled?: boolean
  system_log_enabled?: boolean
  tailscale?: TailscaleConfig
  remote_access?: RemoteAccessConfig
}

export interface ProbeProviderPayload {
  provider_id?: string
  auth_type?: ProviderAuthType
  oauth_account_id?: string
  protocol: ModelProtocol
  endpoint: string
  api_key?: string
}

export interface ProbeProviderResponse {
  ok: boolean
  normalized_endpoint: string
  models: string[]
  model_items?: ChatGPTModelSummary[]
  latency_ms: number
  account?: ChatGPTOAuthAccount
}

export interface SettingsResponse {
  settings: AppSettings
  session: import('./api').SessionInfo
  https: boolean
  linux: boolean
  auto_start_supported?: boolean
  remote_access?: RemoteAccessConfig
  remote_access_error?: string
  notice?: string
  chatgpt_oauth?: ChatGPTOAuthState
}

export interface WebsiteLogin {
  id: string
  name: string
  login_url: string
  revision: number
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
