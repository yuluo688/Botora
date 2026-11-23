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

export interface Task {
  id: string
  bot_id: string
  goal: string
  state: TaskState
  version: number
  run_id?: string
  message: string
  notice?: string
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
  lesson?: LessonStep[]
  can_teach?: boolean
  note_sha256?: string
  authorized_read?: boolean
  authorized_source_url?: string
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
