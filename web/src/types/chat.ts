import type { AttachmentInfo, ScreenshotInfo, TaskKind, TaskState } from './task'

export interface ChatTurn {
  id: number
  task_id: string
  kind: TaskKind
  site?: string
  prompt: string
  reply?: string
  browse_artifact_url?: string
  browse_evidence?: string
  authorized_source_url?: string
  screenshot?: ScreenshotInfo
  attachment?: AttachmentInfo
  attachments?: AttachmentInfo[]
  workspace_opened?: boolean
  progress?: string
  state: TaskState
  message: string
  notice?: string
  created_at: string
  prompt_deleted?: boolean
  reply_deleted?: boolean
}

export interface Conversation {
  id: string
  turns: ChatTurn[]
  next_before?: number
}

export interface MessageSubmissionRequest {
  text: string
  client_request_id: string
}

export interface MessageSubmissionState {
  request?: MessageSubmissionRequest
  sentDraft?: string
  busy?: boolean
  error?: string
  accepted: string
}
