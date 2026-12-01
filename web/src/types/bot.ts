import type { BotAppearance } from './appearance'
import type { ReasoningEffort } from './settings'
import type { Task } from './task'

export type HostControlLevel = 'standard' | 'full' | 'off'

export interface Bot {
  id: string
  name: string
  role: string
  task?: Task
  queued: number
  preview?: string
  last_message_at?: string
  appearance: BotAppearance
  host_control?: HostControlLevel
  model_provider_id?: string
  model_id?: string
  reasoning_effort?: ReasoningEffort
  mcp_servers?: string[]
  skills?: string[]
  pinned: boolean
  archived?: boolean
}

export interface CreateBotPayload {
  name: string
  role: string
  appearance: BotAppearance
  host_control?: HostControlLevel
  model_provider_id?: string
  model_id?: string
  mcp_servers?: string[]
  skills?: string[]
  client_request_id: string
}

export interface UpdateBotPayload {
  name: string
  role: string
  appearance: BotAppearance
  host_control?: HostControlLevel
  model_provider_id?: string
  model_id?: string
  mcp_servers?: string[]
  skills?: string[]
}

export interface UpdateBotUIPayload {
  appearance?: BotAppearance
  pinned?: boolean
  model_provider_id?: string
  model_id?: string
  reasoning_effort?: ReasoningEffort
}

export type RoutineKind = 'bot' | 'reminder'
export type RoutineSchedule = 'once' | 'daily' | 'weekly' | 'interval'

export interface RoutineTiming {
  schedule?: RoutineSchedule
  at?: string
  zone?: string
  run_at?: number
  interval_seconds?: number
  weekdays?: number[]
}

export interface Routine extends RoutineTiming {
  id: string
  bot_id: string
  name: string
  goal: string
  site: string
  kind?: RoutineKind
  enabled: boolean
  next_at: number
  last_task?: string
  source_task?: string
  expected_url?: string
  lesson_task?: string
}

export interface RoutineRun {
  task_id: string
  scheduled_at: number
  attempts: number
  retry_at?: number
  state: string
  message: string
  updated_at: string
}

export interface SavedLesson {
  task_id: string
  site: string
  created_at: string
}
