import { TASK_STATE_LABELS } from '@/constants/taskStates'
import type { AttachmentInfo, ChatTurn, Task } from '@/types'

const countFormatter = new Intl.NumberFormat('zh-CN')

export function formatCount(value: number): string {
  return countFormatter.format(value)
}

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

const messageClock = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
  hour12: false,
})

export function formatMessageClock(value: string): string {
  const date = new Date(value)
  return Number.isNaN(date.valueOf()) ? '' : messageClock.format(date)
}

export function formatMessageDividerTime(value?: string, nowInput?: Date): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.valueOf())) return ''
  const now = nowInput ?? new Date()
  const time = messageClock.format(date)
  const dayStart = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).valueOf()
  const diffDays = Math.round((dayStart(now) - dayStart(date)) / 86_400_000)

  if (diffDays === 0) return `今天 ${time}`
  if (diffDays === 1) return `昨天 ${time}`
  if (date.getFullYear() === now.getFullYear()) {
    return `${date.getMonth() + 1}月${date.getDate()}日 ${time}`
  }
  return `${date.getFullYear()}年${date.getMonth() + 1}月${date.getDate()}日 ${time}`
}

export function shouldShowMessageTime(
  previousISO?: string,
  currentISO?: string,
  gapMs = 30 * 60 * 1000,
): boolean {
  if (!currentISO) return false
  if (!previousISO) return true
  const prev = new Date(previousISO)
  const curr = new Date(currentISO)
  if (Number.isNaN(prev.valueOf()) || Number.isNaN(curr.valueOf())) return false
  if (prev.toDateString() !== curr.toDateString()) return true
  return curr.valueOf() - prev.valueOf() >= gapMs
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

const EMPTY_ATTACHMENTS: AttachmentInfo[] = []

export function normalizeAttachments(turn: Pick<ChatTurn, 'attachment' | 'attachments'>): AttachmentInfo[] {
  if (turn.attachments?.length) return turn.attachments
  return turn.attachment ? [turn.attachment] : EMPTY_ATTACHMENTS
}

export function releaseButtonLabel(task?: Pick<Task, 'kind'> | null): string {
  if (task?.kind === 'desktop') return '交还并保存文本'
  if (task?.kind === 'lesson') return '结束示教'
  if (task?.kind === 'profile') return '结束并保存资料'
  return '交还 Bot'
}

export function formatSidebarPreview(text?: string): string {
  if (!text) return ''
  return text
    .replace(/`{3,}[ \t]*(?:[a-zA-Z0-9_+#.-]+[ \t]*(?=\r?\n|$))?\s*/g, ' ')
    .replace(/`{3,}/g, ' ')
    .replace(/!\[([^\]]*)\]\([^)]+\)/g, (_, alt: string) =>
      alt.trim() ? `[图片: ${alt.trim()}]` : '[图片]',
    )
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .replace(/`([^`]*)`/g, '$1')
    .replace(/^\s{0,3}(?:#{1,6}|>+)\s+/gm, '')
    .replace(/(\*\*|__|~~)/g, '')
    .replace(/\s+/g, ' ')
    .trim()
}

export function formatErrorMessage(err: unknown, fallback = '操作失败'): string {
  if (err instanceof Error && err.message) return err.message
  if (typeof err === 'string' && err) return err
  return fallback
}
