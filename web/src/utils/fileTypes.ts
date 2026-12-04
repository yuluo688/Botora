import type { UnifiedFileItem } from '@/types'

export type FileCategory = 'all' | 'image' | 'video' | 'code' | 'other'

export interface FileExtBadge {
  label: string
  tone: 'amber' | 'teal' | 'lime' | 'blue' | 'coral' | 'neutral'
}

const CODE_EXTENSIONS = new Set([
  'html',
  'htm',
  'css',
  'scss',
  'less',
  'js',
  'jsx',
  'mjs',
  'cjs',
  'ts',
  'tsx',
  'vue',
  'svelte',
  'py',
  'go',
  'rs',
  'java',
  'kt',
  'c',
  'cpp',
  'h',
  'hpp',
  'cs',
  'php',
  'rb',
  'sh',
  'bash',
  'zsh',
  'ps1',
  'bat',
  'sql',
  'json',
  'yaml',
  'yml',
  'toml',
  'xml',
  'patch',
])

const VIDEO_EXTENSIONS = new Set(['mp4', 'm4v', 'webm', 'mov', 'ogv'])

export function isVideoFileName(name?: string): boolean {
  return VIDEO_EXTENSIONS.has(extractFileExtension(name))
}

function extractFileExtension(name?: string): string {
  const clean = (name || '').trim()
  const base = clean.split('/').pop() || clean
  const dot = base.lastIndexOf('.')
  if (dot <= 0 || dot === base.length - 1) return ''
  return base.slice(dot + 1).toLowerCase()
}

export function classifyFileCategory(item: Pick<UnifiedFileItem, 'kind' | 'name' | 'path'>): Exclude<FileCategory, 'all'> {
  if (item.kind === 'image') return 'image'
  if (item.kind === 'video' || isVideoFileName(item.name || item.path)) return 'video'
  const ext = extractFileExtension(item.name || item.path)
  if (CODE_EXTENSIONS.has(ext)) return 'code'
  return 'other'
}

export function getFileBadgeInfo(item: Pick<UnifiedFileItem, 'name' | 'path'>): FileExtBadge {
  const ext = extractFileExtension(item.name || item.path)
  if (!ext) return { label: 'FILE', tone: 'neutral' }
  const label = ext.length > 5 ? ext.slice(0, 5).toUpperCase() : ext.toUpperCase()

  if (['zip', 'tar', 'gz', '7z', 'rar'].includes(ext)) {
    return { label, tone: 'amber' }
  }
  if (['html', 'htm', 'css', 'scss', 'vue', 'svelte'].includes(ext)) {
    return { label, tone: 'amber' }
  }
  if (['js', 'jsx', 'mjs', 'ts', 'tsx', 'go', 'py', 'rs', 'json', 'sql', 'sh', 'ps1'].includes(ext)) {
    return { label, tone: 'teal' }
  }
  if (['md', 'txt', 'log', 'csv', 'tsv'].includes(ext)) {
    return { label, tone: 'lime' }
  }
  if (['pdf', 'doc', 'docx', 'patch'].includes(ext)) {
    return { label, tone: 'coral' }
  }
  return { label, tone: 'blue' }
}

export function formatFileSize(bytes?: number): string {
  const n = Math.max(0, Number(bytes ?? 0))
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KiB`
  if (n < 1024 * 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(1)} MiB`
  return `${(n / (1024 * 1024 * 1024)).toFixed(2).replace(/\.00$/, '')} GiB`
}
