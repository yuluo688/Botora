import type { Routine } from '@/types'
import { isHttpsUrl } from './url'

export const scheduleOptions = [
  { value: 'once', label: '仅一次' },
  { value: 'daily', label: '每天' },
  { value: 'weekly', label: '每周' },
  { value: 'interval', label: '固定间隔' },
] as const

const weekdayOptions = [
  { value: 1, label: '周一' },
  { value: 2, label: '周二' },
  { value: 3, label: '周三' },
  { value: 4, label: '周四' },
  { value: 5, label: '周五' },
  { value: 6, label: '周六' },
  { value: 0, label: '周日' },
]

const intervalUnits = [
  { value: '60', label: '分钟' },
  { value: '3600', label: '小时' },
  { value: '86400', label: '天' },
  { value: '1', label: '秒' },
]

export function routineNeedsAddress(item: Routine): boolean {
  return Boolean(item.site && !isHttpsUrl(item.site) && !item.lesson_task)
}

export function routineExpired(item: Routine): boolean {
  return !item.enabled && item.schedule === 'once' && !!item.run_at && item.run_at <= Date.now() / 1000
}

export function routineStatus(item: Routine): { label: string; state: 'failed' | 'succeeded' | 'paused' } {
  if (routineNeedsAddress(item)) return { label: '旧站点停用', state: 'failed' }
  if (item.enabled) return { label: '已启用', state: 'succeeded' }
  if (item.schedule === 'once' && item.last_task) return { label: '已触发', state: 'succeeded' }
  if (routineExpired(item)) return { label: '已过期', state: 'paused' }
  return { label: '已暂停', state: 'paused' }
}

export function formatRoutineDate(unix?: number, showYear = false): string {
  if (!unix) return ''
  return new Intl.DateTimeFormat('zh-CN', {
    year: showYear ? 'numeric' : undefined,
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23',
  }).format(new Date(unix * 1000))
}

export function routineScheduleLabel(item: Routine): string {
  switch (item.schedule) {
    case 'once':
      return `仅一次 ${formatRoutineDate(item.run_at, true)}`
    case 'interval': {
      const seconds = item.interval_seconds ?? 0
      const unit = [86400, 3600, 60, 1].find((size) => seconds % size === 0) ?? 1
      return `每 ${seconds / unit} ${intervalUnits.find(({ value }) => Number(value) === unit)?.label}`
    }
    case 'weekly': {
      const days = weekdayOptions.filter(({ value }) => item.weekdays?.includes(value))
      return `每${days.map(({ label }) => label).join('、')} ${item.at}`
    }
    default:
      return `每天 ${item.at}`
  }
}
