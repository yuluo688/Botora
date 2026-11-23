import { TASK_STATE_LABELS } from '@/constants/taskStates'
import type { AttachmentInfo, ChatTurn, Task } from '@/types'

export function formatTaskState(task?: { kind?: string; state?: string } | null): string {
  if (!task) return TASK_STATE_LABELS.idle
  if (task.kind === 'chat' && task.state === 'succeeded') return '已回复'
  return TASK_STATE_LABELS[task.state ?? ''] ?? task.state ?? ''
}

export function formatTimeShort(value?: string): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.valueOf())) return ''
  return date.toLocaleTimeString('zh-CN', { hour: 'numeric', minute: '2-digit' })
}

export function formatSidebarTime(value?: string): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.valueOf())) return ''
  const today = date.toDateString() === new Date().toDateString()
  return date.toLocaleString(
    'zh-CN',
    today ? { hour: 'numeric', minute: '2-digit' } : { month: 'numeric', day: 'numeric' },
  )
}

export function normalizeAttachments(turn: Pick<ChatTurn, 'attachment' | 'attachments'>): AttachmentInfo[] {
  if (turn.attachments?.length) return turn.attachments
  return turn.attachment ? [turn.attachment] : []
}

export function releaseButtonLabel(task?: Pick<Task, 'kind'> | null): string {
  if (task?.kind === 'desktop') return '交还并保存文本'
  if (task?.kind === 'lesson') return '结束示教'
  if (task?.kind === 'profile') return '结束并保存资料'
  return '交还 Bot'
}

export function formatErrorMessage(err: unknown, fallback = '操作失败'): string {
  if (err instanceof Error && err.message) return err.message
  if (typeof err === 'string' && err) return err
  return fallback
}
