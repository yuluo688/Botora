export interface CapacityLimits {
  chat_input_file_max_bytes: number
  chat_message_max_total_bytes: number
  chat_input_file_max_count: number
  chat_input_image_max_bytes: number
  chat_input_image_max_count: number
  workspace_file_max_bytes: number
  bot_attachment_max_bytes: number
  bot_turn_attachment_total_bytes: number
  bot_attachment_max_count: number
  browser_download_attachment_max_bytes: number
  browser_recording_max_bytes: number
  screenshot_max_bytes: number
  workspace_text_editor_max_bytes: number
  workspace_tool_read_max_bytes: number
  bot_text_attachment_max_bytes: number
  host_read_max_bytes: number
  host_write_max_bytes: number
  host_edit_max_bytes: number
  host_grep_max_file_bytes: number
  workspace_patch_max_bytes: number
  skill_max_bytes: number
  attachment_text_preview_bytes: number
  attachment_text_preview_total_bytes: number
  model_image_base64_max_bytes: number
  image_resample_max_dimension: number
  standard_json_max_bytes: number
  chat_json_max_bytes: number
}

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
  token_usage_enabled?: boolean
  limits?: CapacityLimits
}

export interface SetupStatus {
  required: boolean
  password_minimum: number
  setup_link_required: boolean
}

export interface ReorderPayload {
  ids: string[]
  pinned?: Record<string, boolean>
}
