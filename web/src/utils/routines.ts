import { getResolvedLocale, translate } from '@/composables/useLocale'
import type { Routine, RoutineSchedule } from '@/types'

export function getScheduleOptions(): Array<{ value: RoutineSchedule; label: string }> {
  return [
    { value: 'once', label: translate('routines.schedule.once') },
    { value: 'daily', label: translate('routines.schedule.daily') },
    { value: 'weekly', label: translate('routines.schedule.weekly') },
    { value: 'interval', label: translate('routines.schedule.interval') },
  ]
}

export const scheduleOptions = [
  { value: 'once', label: '仅一次' },
  { value: 'daily', label: '每天' },
  { value: 'weekly', label: '每周' },
  { value: 'interval', label: '固定间隔' },
] as const

export function getWeekdayOptions(): Array<{ value: number; label: string }> {
  return [
    { value: 1, label: translate('routines.weekday.1') },
    { value: 2, label: translate('routines.weekday.2') },
    { value: 3, label: translate('routines.weekday.3') },
    { value: 4, label: translate('routines.weekday.4') },
    { value: 5, label: translate('routines.weekday.5') },
    { value: 6, label: translate('routines.weekday.6') },
    { value: 0, label: translate('routines.weekday.0') },
  ]
}

export function getIntervalUnits(): Array<{ value: string; label: string }> {
  return [
    { value: '60', label: translate('routines.unit.60') },
    { value: '3600', label: translate('routines.unit.3600') },
    { value: '86400', label: translate('routines.unit.86400') },
    { value: '1', label: translate('routines.unit.1') },
  ]
}

export function routineExpired(item: Routine): boolean {
  return !item.enabled && item.schedule === 'once' && !!item.run_at && item.run_at <= Date.now() / 1000
}

export function routineStatus(item: Routine): { label: string; state: 'failed' | 'succeeded' | 'paused' } {
  if (item.enabled) return { label: translate('routines.status.enabled'), state: 'succeeded' }
  if (item.schedule === 'once' && item.last_task) {
    return { label: translate('routines.status.triggered'), state: 'succeeded' }
  }
  if (routineExpired(item)) return { label: translate('routines.status.expired'), state: 'paused' }
  return { label: translate('routines.status.paused'), state: 'paused' }
}

export function formatRoutineDate(unix?: number, showYear = false): string {
  if (!unix) return ''
  return new Intl.DateTimeFormat(getResolvedLocale(), {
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
      return translate('routines.label.once', { date: formatRoutineDate(item.run_at, true) })
    case 'interval': {
      const seconds = item.interval_seconds ?? 0
      const unit = [86400, 3600, 60, 1].find((size) => seconds % size === 0) ?? 1
      const unitLabel = getIntervalUnits().find(({ value }) => Number(value) === unit)?.label ?? ''
      return translate('routines.label.interval', {
        count: Math.round(seconds / unit),
        unit: unitLabel,
      })
    }
    case 'weekly': {
      const days = getWeekdayOptions().filter(({ value }) => item.weekdays?.includes(value))
      return translate('routines.label.weekly', {
        days: days.map(({ label }) => label).join(translate('routines.listSeparator')),
        time: item.at ?? '',
      })
    }
    default:
      return translate('routines.label.daily', { time: item.at ?? '' })
  }
}
