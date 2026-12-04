import { translate, type MessageKey } from '@/composables/useLocale'
import type { BotMotionState, TaskState } from '@/types'

const TASK_STATE_KEYS: Record<string, MessageKey> = {
  idle: 'state.idle',
  queued: 'state.queued',
  running: 'state.running',
  waiting_user: 'state.waiting_user',
  pausing: 'state.pausing',
  manual: 'state.manual',
  succeeded: 'state.succeeded',
  failed: 'state.failed',
  cancelled: 'state.cancelled',
  interrupted: 'state.interrupted',
}

export function getTaskStateLabel(state?: string): string {
  const key = TASK_STATE_KEYS[state ?? '']
  return key ? translate(key) : (state ?? '')
}

export const TASK_STATE_LABELS: Record<string, string> = {
  idle: '空闲',
  queued: '排队中',
  running: '运行中',
  waiting_user: '等待人工',
  pausing: '正在切换',
  manual: '已暂停 · 人工控制',
  succeeded: '已完成',
  failed: '失败',
  cancelled: '已取消',
  interrupted: '已中断',
}

export const BUSY_BOT_STATES = new Set<TaskState>(['running', 'queued', 'pausing', 'waiting_user', 'manual'])
export const ATTENTION_STATES = new Set<TaskState>(['waiting_user', 'manual'])

export const TASK_MOTION_MAP: Record<string, BotMotionState> = {
  running: 'working',
  queued: 'waiting',
  waiting_user: 'waiting',
  pausing: 'paused',
  manual: 'paused',
  succeeded: 'success',
  failed: 'error',
  cancelled: 'paused',
  interrupted: 'error',
}

export const LIVE_WORKSPACE_REVISION = '000000000000000000000000000000000000000000000000'
