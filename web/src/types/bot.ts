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

export type MemoryKind = 'fact' | 'preference' | 'episodic' | 'procedural' | 'lesson'

export interface BotMemoryItem {
  id: string
  bot_id?: string
  group_id?: string
  scope: 'bot' | 'group' | 'user' | 'global'
  kind: MemoryKind
  content: string
  summary?: string
  keywords?: string
  entities?: string[]
  importance: number
  confidence: number
  access_count: number
  source_type: string
  trust_level: 'trusted' | 'untrusted'
  pinned: boolean
  archived_at?: number
  created_at: number
  updated_at: number
  score?: number
}

export interface BotMemoryHistoryItem {
  id: number
  memory_id: string
  event: string
  old_content?: string
  new_content?: string
  actor: string
  reason?: string
  created_at: number
}

export interface CreateBotMemoryPayload {
  content: string
  kind?: MemoryKind
  keywords?: string
  importance?: number
  pinned?: boolean
}

export type RuleLogicType = 'single' | 'and' | 'or' | 'chain'
export type RuleActionType = 'enqueue_task' | 'send_group_message' | 'emit_event' | 'save_memory' | 'run_skill'

export interface RuleTriggerSpec {
  name?: string
  topic: string
  condition?: string
}

export interface EventRuleItem {
  id?: string
  name: string
  bot_id?: string
  group_id?: string
  enabled: boolean
  logic_type: RuleLogicType
  triggers: RuleTriggerSpec[]
  condition_expr: string
  guard_expr?: string
  window_seconds?: number
  cooldown_seconds?: number
  max_per_hour?: number
  action_type: RuleActionType
  action_config: Record<string, unknown>
  hit_count?: number
  pass_count?: number
  inhibited_count?: number
  last_fired_at?: number
  last_error?: string
}

export interface RuleAuditItem {
  rule_id: string
  name: string
  status: 'healthy' | 'dead' | 'tripped' | 'noisy' | 'disabled'
  hit_count: number
  pass_count: number
  inhibited_count: number
  reason: string
}
