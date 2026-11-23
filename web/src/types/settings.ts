export interface ModelConfig {
  endpoint: string
  model: string
  models?: string[]
  protocol?: 'responses' | 'chat_completions' | (string & {})
  reasoning_effort?: '' | 'none' | 'minimal' | 'low' | 'medium' | 'high' | 'xhigh' | 'max' | (string & {})
  api_key?: string
  include_encrypted_reasoning: boolean
  context_tokens?: number
}

export interface AppSettings {
  revision: number
  production_model: ModelConfig | null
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

export interface SettingsResponse {
  settings: AppSettings
  session: import('./api').SessionInfo
  https: boolean
  linux: boolean
  notice?: string
}
