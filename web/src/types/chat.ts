import type { Bot } from './bot'
import type {
  AttachmentInfo,
  ScreenshotInfo,
  TaskEvent,
  TaskKind,
  TaskState,
  UserInputPrompt,
  UserInputReceipt,
} from './task'

export interface ChatImageInfo {
  id: string
  name: string
  mime_type: string
  width: number
  height: number
  size: number
}

export interface ChatInputFileInfo {
  id: string
  name: string
  mime_type: string
  size: number
}

export interface BotExchange {
  id: string
  parent_task_id?: string
  child_task_id?: string
  seq: number
  from_bot_id: string
  to_bot_id: string
  to_bot_name?: string
  prompt: string
  reply?: string
  state: 'running' | 'succeeded' | 'failed' | (string & {})
  created_at: string
}

export interface MessageQuote {
  text: string
  role?: 'user' | 'assistant' | 'bot'
  sender_name?: string
  task_id?: string
  message_id?: number
}

export interface ChatTurn {
  id: number
  task_id: string
  task_version?: number
  kind: TaskKind
  site?: string
  prompt: string
  quote?: MessageQuote
  reply?: string
  browse_artifact_url?: string
  browse_evidence?: string
  authorized_source_url?: string
  screenshot?: ScreenshotInfo
  attachment?: AttachmentInfo
  attachments?: AttachmentInfo[]
  input_images?: ChatImageInfo[]
  input_files?: ChatInputFileInfo[]
  exchanges?: BotExchange[]
  steps?: TaskEvent[]
  workspace_opened?: boolean
  progress?: string
  state: TaskState
  message: string
  notice?: string
  notices?: string[]
  pending_input?: UserInputPrompt
  input_receipt?: UserInputReceipt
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
  image_ids?: string[]
  file_ids?: string[]
  quote?: MessageQuote
  new_task?: boolean
  direct?: boolean
}

export interface DequeuedChatMessage {
  text: string
  quote?: MessageQuote
  images?: ChatImageInfo[]
  files?: ChatInputFileInfo[]
}

export interface MessageSubmissionState {
  request?: MessageSubmissionRequest
  sentDraft?: string
  preserveDraft?: boolean
  busy?: boolean
  error?: string
  accepted: string
}

export interface GroupRun {
  id: string
  group_id: string
  trigger_message_id: number
  state: 'running' | 'stopped' | 'completed' | 'failed' | (string & {})
  current_round: number
  max_rounds: number
  bot_reply_count?: number
  created_at: string
  updated_at: string
}

export interface ChatGroup {
  id: string
  name: string
  topic: string
  mode: 'discuss' | 'mention' | (string & {})
  max_rounds: number
  avatar_image_id?: string
  pinned: boolean
  archived?: boolean
  member_ids: string[]
  members?: Bot[]
  preview?: string
  last_message_at?: string
  active_run?: GroupRun | null
  last_run?: GroupRun | null
}

export interface GroupMessage {
  id: number
  group_id: string
  sender_type: 'user' | 'bot' | 'system'
  sender_bot_id?: string
  task_id?: string
  group_run_id?: string
  round?: number
  body: string
  quote?: MessageQuote
  state: TaskState
  status_text?: string
  progress?: string
  notice?: string
  notices?: string[]
  steps?: TaskEvent[]
  input_images?: ChatImageInfo[]
  input_files?: ChatInputFileInfo[]
  screenshot?: ScreenshotInfo
  attachment?: AttachmentInfo
  attachments?: AttachmentInfo[]
  browse_artifact_url?: string
  browse_evidence?: string
  authorized_source_url?: string
  exchanges?: BotExchange[]
  pending_input?: UserInputPrompt
  input_receipt?: UserInputReceipt
  created_at: string
  deleted?: boolean
}

export interface LiveChatTurn {
  task_id: string
  text?: string
  tool?: string
}

export interface GroupConversation {
  id: string
  group: ChatGroup
  messages: GroupMessage[]
  next_before?: number
}

export interface GroupMessageSubmissionRequest {
  text: string
  client_request_id: string
  mentions?: string[]
  image_ids?: string[]
  file_ids?: string[]
  quote?: MessageQuote
  new_task?: boolean
  direct?: boolean
}

export interface DequeuedGroupMessage {
  text: string
  mentions?: string[]
  quote?: MessageQuote
  images?: ChatImageInfo[]
  files?: ChatInputFileInfo[]
}

export type GroupSubmissionState = Omit<MessageSubmissionState, 'request'> & {
  request?: GroupMessageSubmissionRequest
}

export interface CreateGroupPayload {
  name: string
  topic: string
  mode: 'discuss' | 'mention'
  max_rounds: number
  member_ids: string[]
  avatar_image_id?: string
  client_request_id: string
}

export interface UpdateGroupPayload {
  name: string
  topic: string
  mode: 'discuss' | 'mention'
  max_rounds: number
  member_ids: string[]
  avatar_image_id?: string
}
