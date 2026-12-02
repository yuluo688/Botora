import type { BotExchange, ChatImageInfo } from './chat'
import type { TokenUsageTotals } from './tokenUsage'

export type TaskState =
  | 'idle'
  | 'queued'
  | 'running'
  | 'waiting_user'
  | 'pausing'
  | 'manual'
  | 'succeeded'
  | 'failed'
  | 'cancelled'
  | 'interrupted'
  | (string & {})

export type TaskKind =
  | 'fixture'
  | 'preview'
  | 'public'
  | 'chat'
  | 'chat_browse'
  | 'profile'
  | 'patch'
  | 'lesson'
  | 'desktop'
  | (string & {})

export interface UserInputOption {
  id: string
  label: string
  description?: string
}

export interface UserInputField {
  name: string
  label: string
  type: 'text' | 'password' | 'number' | (string & {})
  placeholder?: string
  required?: boolean
}

export interface UserInputPrompt {
  prompt_id: string
  title: string
  description?: string
  multi_select?: boolean
  allow_custom?: boolean
  custom_label?: string
  confirmation?: boolean
  options?: UserInputOption[]
  fields?: UserInputField[]
}

export interface UserInputSubmission {
  version: number
  prompt_id: string
  skipped?: boolean
  selected_options?: string[]
  custom_text?: string
  values?: Record<string, string>
}

export interface UserInputReceiptField {
  name: string
  label: string
  masked?: boolean
  value?: string
}

export interface UserInputReceipt {
  prompt_id: string
  title: string
  skipped?: boolean
  selected_labels?: string[]
  custom_text?: string
  fields?: UserInputReceiptField[]
}

export interface Task {
  id: string
  bot_id: string
  goal: string
  state: TaskState
  version: number
  run_id?: string
  message: string
  notice?: string
  pending_input?: UserInputPrompt
  input_receipt?: UserInputReceipt
  created_at: string
  updated_at: string
  site?: string
  tabs?: number
  automate?: boolean
  kind: TaskKind
}

export interface TaskEvent {
  id: number
  task_id: string
  bot_id?: string
  group_id?: string
  type: string
  message: string
  time: string
}

export interface WorkPatch {
  path: string
  input_sha256?: string
  diff?: string
}

export interface ScreenshotInfo {
  url: string
  reopened?: boolean
  width: number
  height: number
  workspace?: boolean
  host?: boolean
}

export interface AttachmentInfo {
  name: string
  size: number
}

export interface LessonStep {
  from: string
  to: string
  action: 'open' | 'up' | 'down' | (string & {})
}

export interface TaskDetail extends Task {
  recent_events: TaskEvent[]
  allowed_actions: string[]
  handoff_parent?: string
  handoff_child?: string
  work_patch?: WorkPatch
  browse_artifact_url?: string
  browse_evidence?: string
  screenshot?: ScreenshotInfo
  reply?: string
  attachments?: Array<AttachmentInfo & { position: number }>
  lesson?: LessonStep[]
  can_teach?: boolean
  note_sha256?: string
  authorized_read?: boolean
  authorized_source_url?: string
  input_images?: ChatImageInfo[]
  exchanges?: BotExchange[]
  token_usage?: TokenUsageTotals
  can_draft_skill?: boolean
}

export interface TaskActionResult extends Partial<Task> {
  token?: string
}

export interface TaskPage {
  tasks: Task[]
  next_before?: string
}

export interface Publication {
  id: string
  bot_id: string
  account_id: string
  text: string
  state: 'draft' | 'approved' | 'sending' | 'published' | 'unknown' | 'rejected' | (string & {})
  version: number
  message: string
  post_id?: string
  created_at: string
  source_task: string
  started_at?: number
}
