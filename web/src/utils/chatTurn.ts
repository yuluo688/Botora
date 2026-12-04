import type { TaskState } from '@/types'

const ACTIVE_STATES = new Set<string>(['queued', 'running', 'pausing', 'waiting_user', 'manual'])
const TERMINAL_ERROR_STATES = new Set<string>(['failed', 'cancelled', 'interrupted'])

export function isActiveTaskState(state?: TaskState | string | null): boolean {
  return Boolean(state && ACTIVE_STATES.has(state))
}

export function isTerminalErrorState(state?: TaskState | string | null): boolean {
  return Boolean(state && TERMINAL_ERROR_STATES.has(state))
}

function isLegacyMachineMessage(text: string): boolean {
  return (
    text.includes('已领取') ||
    text === '已加入队列' ||
    text.includes('等待模型判断如何处理')
  )
}

export function formatLiveStatusLabel(state?: TaskState | string | null, message?: string | null): string {
  const clean = (message || '').trim()
  if (clean && !isLegacyMachineMessage(clean)) {
    return clean
  }
  switch (state) {
    case 'queued':
      return '排队等待中'
    case 'pausing':
      return '正在暂停处理'
    case 'waiting_user':
      return '等待你的确认'
    case 'manual':
      return '正在由你手动操作'
    case 'running':
      return '等待任务报告进度'
    default:
      return ''
  }
}

export function sanitizeTerminalMessage(state?: TaskState | string | null, message?: string | null): string {
  const clean = (message || '').trim()
  if (clean && !isLegacyMachineMessage(clean)) {
    return clean
  }
  switch (state) {
    case 'cancelled':
      return '已停止处理'
    case 'interrupted':
      return '处理意外中断，请重试'
    case 'failed':
      return '任务失败，未记录具体原因。'
    default:
      return clean
  }
}

export interface BuildDisplayNoticesOptions {
  notices?: string[] | null
  fallbackNotice?: string | null
  reply?: string | null
  excludedTitles?: (string | null | undefined)[]
}

export function buildDisplayNotices(opts: BuildDisplayNoticesOptions): string[] {
  const rawList: string[] = []
  if (Array.isArray(opts.notices) && opts.notices.length > 0) {
    rawList.push(...opts.notices)
  } else if (opts.fallbackNotice) {
    rawList.push(opts.fallbackNotice)
  }

  const excluded = new Set(
    (opts.excludedTitles || [])
      .map((item) => (item || '').trim())
      .filter(Boolean),
  )
  const replyClean = (opts.reply || '').trim()
  const out: string[] = []
  const seen = new Set<string>()

  for (const item of rawList) {
    const text = (item || '').trim()
    if (!text) continue
    if (isLegacyMachineMessage(text)) continue
    if (excluded.has(text)) continue
    if (replyClean && text === replyClean) continue
    if (seen.has(text)) continue
    seen.add(text)
    out.push(text)
  }

  return out
}

function syncScrollbarWidthVar(el: HTMLElement | null, cssVar: string): void {
  if (!el || el.offsetWidth <= 0 || el.clientWidth <= 0) return
  const scrollbarWidth = Math.max(0, el.offsetWidth - el.clientWidth)
  const next = `${scrollbarWidth}px`
  if (el.style.getPropertyValue(cssVar) !== next) {
    el.style.setProperty(cssVar, next)
  }
}

/**
 * Syncs `.chat-log`'s reserved scrollbar gutter into `--chat-scrollbar-width`
 * so the thread width aligns with `.composer-inner` regardless of scrollbar width.
 */
export function syncChatLogScrollbarVar(el: HTMLElement | null): void {
  syncScrollbarWidthVar(el, '--chat-scrollbar-width')
}

/**
 * Syncs `.inspector-content`'s reserved scrollbar gutter into `--inspector-scrollbar-width`
 * so inspector panels align with `.inspector-tabs` regardless of scrollbar width.
 */
export function syncInspectorScrollbarVar(el: HTMLElement | null): void {
  syncScrollbarWidthVar(el, '--inspector-scrollbar-width')
}
