export type ModelProtocol = 'responses' | 'chat_completions' | (string & {})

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
  production_model: ModelConfig | null
  providers?: ModelProvider[]
  default_provider_id?: string
  default_model_id?: string
  use_default_for_unspecified?: boolean
  fixture_model?: ModelConfig | null
  github_login?: boolean
  workspace_patches?: boolean
  desktop_image?: string
  x_account_id?: string
  x_user_token?: string
  github_event_repository?: string
  github_event_bot?: string
  github_event_secret?: string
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
  notice?: string
}
