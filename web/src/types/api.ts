export interface ApiProblem {
  code?: string
  message?: string
  request_id?: string
}

export class ApiError extends Error {
  readonly status: number
  readonly code: string

  constructor(message: string, status: number, code = '') {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

export type HttpMethod = 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'

export interface SessionInfo {
  csrf: string
  settings: boolean
  password_minimum: number
  chat: boolean
  chat_open: boolean
  x_account_id: string
  github_login: boolean
  workspace_patches: boolean
  desktop_editor: boolean
  browser_login_url: string
  token_usage_enabled?: boolean
}

export interface SetupStatus {
  required: boolean
  password_minimum: number
  setup_link_required: boolean
}
