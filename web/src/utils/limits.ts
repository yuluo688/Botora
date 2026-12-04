import type { CapacityLimits } from '@/types'

const KIB = 1024
const MIB = 1024 * KIB
const GIB = 1024 * MIB

export const DEFAULT_CAPACITY_LIMITS: CapacityLimits = {
  chat_input_file_max_bytes: 128 * MIB,
  chat_message_max_total_bytes: 512 * MIB,
  chat_input_file_max_count: 20,
  chat_input_image_max_bytes: 16 * MIB,
  chat_input_image_max_count: 10,
  workspace_file_max_bytes: 2 * GIB,
  bot_attachment_max_bytes: 256 * MIB,
  bot_turn_attachment_total_bytes: 512 * MIB,
  bot_attachment_max_count: 10,
  browser_download_attachment_max_bytes: 256 * MIB,
  browser_recording_max_bytes: 256 * MIB,
  screenshot_max_bytes: 16 * MIB,
  workspace_text_editor_max_bytes: 4 * MIB,
  workspace_tool_read_max_bytes: 128 * KIB,
  bot_text_attachment_max_bytes: 1 * MIB,
  host_read_max_bytes: 128 * KIB,
  host_write_max_bytes: 4 * MIB,
  host_edit_max_bytes: 32 * MIB,
  host_grep_max_file_bytes: 4 * MIB,
  workspace_patch_max_bytes: 1 * MIB,
  skill_max_bytes: 1 * MIB,
  attachment_text_preview_bytes: 32 * KIB,
  attachment_text_preview_total_bytes: 128 * KIB,
  model_image_base64_max_bytes: 24 * MIB,
  image_resample_max_dimension: 4096,
  standard_json_max_bytes: 128 * KIB,
  chat_json_max_bytes: 4 * MIB,
}

export function resolveCapacityLimits(limits?: Partial<CapacityLimits> | null): CapacityLimits {
  if (!limits) {
    return { ...DEFAULT_CAPACITY_LIMITS }
  }
  const merged = { ...DEFAULT_CAPACITY_LIMITS }
  for (const key of Object.keys(DEFAULT_CAPACITY_LIMITS) as (keyof CapacityLimits)[]) {
    const v = limits[key]
    if (typeof v === 'number' && Number.isFinite(v) && v > 0) {
      merged[key] = v
    }
  }
  return merged
}

export function formatByteLimit(bytes?: number): string {
  const n = Math.max(0, Number(bytes ?? 0))
  if (n <= 0) return '0 B'
  const units: [number, string][] = [
    [GIB, 'GiB'],
    [MIB, 'MiB'],
    [KIB, 'KiB'],
  ]
  for (const [size, label] of units) {
    if (n >= size) {
      if (n % size === 0) return `${n / size} ${label}`
      return `${(n / size).toFixed(1).replace(/\.0$/, '')} ${label}`
    }
  }
  return `${n} B`
}
