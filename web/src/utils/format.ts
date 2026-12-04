import { getTaskStateLabel } from '@/constants/taskStates'
import { getResolvedLocale, translate } from '@/composables/useLocale'
import type { AttachmentInfo, ChatTurn } from '@/types'

const countFormatters = new Map<string, Intl.NumberFormat>()
const messageClockFormatters = new Map<string, Intl.DateTimeFormat>()

function getCountFormatter(): Intl.NumberFormat {
  const loc = getResolvedLocale()
  let fmt = countFormatters.get(loc)
  if (!fmt) {
    fmt = new Intl.NumberFormat(loc)
    countFormatters.set(loc, fmt)
  }
  return fmt
}

function getMessageClockFormatter(): Intl.DateTimeFormat {
  const loc = getResolvedLocale()
  let fmt = messageClockFormatters.get(loc)
  if (!fmt) {
    fmt = new Intl.DateTimeFormat(loc, {
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    })
    messageClockFormatters.set(loc, fmt)
  }
  return fmt
}

export function formatCount(value: number): string {
  return getCountFormatter().format(value)
}

export function formatTaskState(task?: { kind?: string; state?: string } | null): string {
  if (!task) return getTaskStateLabel('idle')
  if (task.kind === 'chat' && task.state === 'succeeded') return translate('state.replied')
  return getTaskStateLabel(task.state)
}

export function formatMessageClock(value: string): string {
  const date = new Date(value)
  return Number.isNaN(date.valueOf()) ? '' : getMessageClockFormatter().format(date)
}

export function formatMessageDividerTime(value?: string, nowInput?: Date): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.valueOf())) return ''
  const now = nowInput ?? new Date()
  const time = getMessageClockFormatter().format(date)
  const dayStart = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).valueOf()
  const diffDays = Math.round((dayStart(now) - dayStart(date)) / 86_400_000)

  if (diffDays === 0) return translate('format.todayTime', { time })
  if (diffDays === 1) return translate('format.yesterdayTime', { time })
  const loc = getResolvedLocale()
  if (loc === 'en') {
    const sameYear = date.getFullYear() === now.getFullYear()
    const datePart = new Intl.DateTimeFormat('en', {
      month: 'short',
      day: 'numeric',
      ...(sameYear ? {} : { year: 'numeric' }),
    }).format(date)
    return `${datePart} ${time}`
  }
  if (date.getFullYear() === now.getFullYear()) {
    return translate('format.monthDayTime', {
      month: date.getMonth() + 1,
      day: date.getDate(),
      time,
    })
  }
  return translate('format.fullDateTime', {
    year: date.getFullYear(),
    month: date.getMonth() + 1,
    day: date.getDate(),
    time,
  })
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
    getResolvedLocale(),
    today ? { hour: 'numeric', minute: '2-digit' } : { month: 'numeric', day: 'numeric' },
  )
}

const EMPTY_ATTACHMENTS: AttachmentInfo[] = []

export function normalizeAttachments(turn: Pick<ChatTurn, 'attachment' | 'attachments'>): AttachmentInfo[] {
  if (turn.attachments?.length) return turn.attachments
  return turn.attachment ? [turn.attachment] : EMPTY_ATTACHMENTS
}

export function formatSidebarPreview(text?: string): string {
  if (!text) return ''
  return text
    .replace(/`{3,}[ \t]*(?:[a-zA-Z0-9_+#.-]+[ \t]*(?=\r?\n|$))?\s*/g, ' ')
    .replace(/`{3,}/g, ' ')
    .replace(/!\[([^\]]*)\]\([^)]+\)/g, (_, alt: string) =>
      alt.trim()
        ? translate('format.previewImageWithAlt', { alt: alt.trim() })
        : translate('format.previewImage'),
    )
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .replace(/`([^`]*)`/g, '$1')
    .replace(/^\s{0,3}(?:#{1,6}|>+)\s+/gm, '')
    .replace(/(\*\*|__|~~)/g, '')
    .replace(/\s+/g, ' ')
    .trim()
}

export function formatErrorMessage(err: unknown, fallback?: string): string {
  if (err instanceof Error && err.message) return err.message
  if (typeof err === 'string' && err) return err
  return fallback ?? translate('common.operationFailed')
}
