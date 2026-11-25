import { isHttpUrl } from './url'

export interface MarkdownAttachmentRef {
  name: string
}

export interface MarkdownLinkContext {
  botId?: string | null
  taskId?: string | null
  attachments?: MarkdownAttachmentRef[] | null
}

export type MarkdownInline =
  | { type: 'text'; text: string }
  | { type: 'code'; text: string }
  | { type: 'strong'; text: string }
  | { type: 'link'; label: string; href: string; download?: string }

export type MarkdownBlock =
  | { type: 'code'; code: string; lang?: string }
  | { type: 'heading'; level: 2 | 3 | 4 | 5 | 6; inlines: MarkdownInline[] }
  | { type: 'list'; ordered: boolean; items: MarkdownInline[][] }
  | { type: 'blockquote'; inlines: MarkdownInline[] }
  | { type: 'paragraph'; inlines: MarkdownInline[] }

const INLINE_PATTERN =
  /(`[^`]+`|\*\*[^*]+\*\*|\[[^\]]+\]\((?:(?:sandbox|file):[^)\r\n]+|[a-zA-Z]:[\\/][^)\r\n]+|[^\s)]+)\))/g
const LINK_PATTERN = /^\[([^\]]+)\]\(([^)]+)\)$/
const HEADING_PATTERN = /^(#{1,6})\s+(.+)$/
const UNORDERED_ITEM_PATTERN = /^\s*[-*]\s/
const ORDERED_ITEM_PATTERN = /^\d+\.\s/
const BLOCKQUOTE_PATTERN = /^>\s?/
const BLOCK_START_PATTERN = /^(```|#{1,6}\s|[-*]\s|\d+\.\s|>\s)/
const OS_ROOT_DIR_PATTERN =
  /^(?:etc|var|usr|bin|sbin|lib|lib64|opt|proc|sys|dev|tmp|run|root|home|users|windows|program files|program files \(x86\)|system32|bots)$/i

function safeDecodeURIComponent(raw: string): string {
  try {
    return decodeURIComponent(raw)
  } catch {
    return raw
  }
}

function findAttachmentUrl(
  fileName: string,
  ctx?: MarkdownLinkContext,
): { href: string; download: string } | null {
  const botId = ctx?.botId?.trim()
  const taskId = ctx?.taskId?.trim()
  const attachments = ctx?.attachments
  if (!botId || !taskId || !attachments?.length || !fileName) {
    return null
  }
  const targetLower = fileName.toLowerCase()
  const idx = attachments.findIndex((item) => item?.name?.trim().toLowerCase() === targetLower)
  if (idx < 0) {
    return null
  }
  const exactName = attachments[idx].name.trim()
  const bot = encodeURIComponent(botId)
  const task = encodeURIComponent(taskId)
  return {
    href:
      idx === 0
        ? `/api/bots/${bot}/tasks/${task}/attachment`
        : `/api/bots/${bot}/tasks/${task}/attachments/${idx}`,
    download: exactName,
  }
}

/**
 * Resolve safe Markdown link targets: allows http/https URLs and safely maps
 * sandbox:/, file:/, local workspace paths, or turn attachment references to
 * authenticated BotHub download endpoints while blocking unsafe schemes.
 */
export function resolveMarkdownLink(
  rawHref: string,
  ctx?: MarkdownLinkContext,
): { href: string; download?: string } | null {
  const target = rawHref.trim()
  if (!target || /[\x00-\x1f\x7f]/.test(target)) {
    return null
  }
  if (isHttpUrl(target)) {
    return { href: target }
  }

  const isWindowsDrive = /^[a-zA-Z]:[\\/]/.test(target)
  const schemeMatch = isWindowsDrive ? null : target.match(/^([a-zA-Z][a-zA-Z0-9+.-]*):(.*)$/)
  let rawPath = target
  let scheme = ''
  if (schemeMatch) {
    scheme = schemeMatch[1].toLowerCase()
    if (scheme !== 'sandbox' && scheme !== 'file') {
      return null
    }
    rawPath = schemeMatch[2]
  } else if (!isWindowsDrive) {
    // Allow bare relative links only when they explicitly match an attached file of this turn.
    if (target.startsWith('/') || target.includes('..') || /[?#\\]/.test(target)) {
      return null
    }
    const cleanRel = target.replace(/^\.\//, '')
    if (!cleanRel || cleanRel.includes('/')) {
      return null
    }
    return findAttachmentUrl(cleanRel, ctx)
  }

  let normalized = rawPath.replace(/\\/g, '/').replace(/[?#].*$/, '')
  if (scheme === 'file') {
    normalized = normalized.replace(/^\/\/localhost\//i, '/')
  }
  normalized = safeDecodeURIComponent(normalized)
  if (!normalized || /[\x00-\x1f\x7f]/.test(normalized)) {
    return null
  }
  const hasLeadingSlash = normalized.startsWith('/')
  normalized = normalized.replace(/^\/+/, '/').replace(/\/{2,}/g, '/').replace(/\/+$/, '')

  const rawSegments = normalized.split('/').filter((seg) => seg !== '' && seg !== '.')
  if (!rawSegments.length || rawSegments.some((seg) => seg === '..')) {
    return null
  }
  const slashPath = (hasLeadingSlash ? '/' : '') + rawSegments.join('/')
  const botId = ctx?.botId?.trim() ?? ''

  const botWorkspaceMatch = slashPath.match(/(?:^|\/)bots\/([^/]+)\/workspace\/(.+)$/)
  if (botWorkspaceMatch) {
    if (!botId || botWorkspaceMatch[1] !== botId) {
      return null
    }
  }

  const baseName = rawSegments[rawSegments.length - 1]
  const attachmentMatch = findAttachmentUrl(baseName, ctx)
  if (attachmentMatch) {
    return attachmentMatch
  }

  if (!botId) {
    return null
  }

  let relPath = ''
  if (botWorkspaceMatch) {
    relPath = botWorkspaceMatch[2]
  } else if (!isWindowsDrive && !/^[a-zA-Z]:$/.test(rawSegments[0])) {
    const containerWsMatch = slashPath.match(/^\/(?:workspace|mnt\/data)\/(.+)$/i)
    if (containerWsMatch) {
      relPath = containerWsMatch[1]
    } else if (!OS_ROOT_DIR_PATTERN.test(rawSegments[0])) {
      relPath = rawSegments.join('/')
    }
  }

  if (!relPath) {
    return null
  }
  const cleanRel = relPath.split('/').filter((s) => s !== '' && s !== '.')
  if (!cleanRel.length || cleanRel.some((s) => s === '..')) {
    return null
  }
  const workspaceRel = cleanRel.join('/')
  return {
    href: `/api/bots/${encodeURIComponent(botId)}/files/download?path=${encodeURIComponent(workspaceRel)}`,
    download: cleanRel[cleanRel.length - 1],
  }
}

/**
 * Parse inline markdown tokens while keeping raw text escaped and allowing
 * only safe http/https URLs or resolved BotHub attachment/workspace downloads.
 */
export function parseInlineMarkdown(
  text: string,
  linkContext?: MarkdownLinkContext,
): MarkdownInline[] {
  const nodes: MarkdownInline[] = []
  for (const part of text.split(INLINE_PATTERN).filter(Boolean)) {
    let next: MarkdownInline
    if (part.startsWith('`') && part.endsWith('`') && part.length >= 2) {
      next = { type: 'code', text: part.slice(1, -1) }
    } else if (part.startsWith('**') && part.endsWith('**') && part.length >= 4) {
      next = { type: 'strong', text: part.slice(2, -2) }
    } else {
      const link = part.match(LINK_PATTERN)
      const resolved = link ? resolveMarkdownLink(link[2], linkContext) : null
      next =
        link && resolved
          ? { type: 'link', label: link[1], href: resolved.href, ...(resolved.download ? { download: resolved.download } : {}) }
          : { type: 'text', text: part }
    }
    const last = nodes[nodes.length - 1]
    if (next.type === 'text' && last?.type === 'text') {
      last.text += next.text
    } else {
      nodes.push(next)
    }
  }
  return nodes
}

/**
 * Parse block-level markdown safely into structured nodes without raw HTML.
 */
export function parseMarkdown(
  text: string | undefined | null,
  linkContext?: MarkdownLinkContext,
): MarkdownBlock[] {
  const lines = (text ?? '').replace(/\r\n?/g, '\n').split('\n')
  const blocks: MarkdownBlock[] = []
  let i = 0

  while (i < lines.length) {
    const line = lines[i]
    if (!line.trim()) {
      i += 1
      continue
    }

    if (line.startsWith('```')) {
      const lang = line.slice(3).trim()
      const codeLines: string[] = []
      i += 1
      while (i < lines.length && !lines[i].startsWith('```')) {
        codeLines.push(lines[i])
        i += 1
      }
      i += 1
      const block: MarkdownBlock = lang
        ? { type: 'code', code: codeLines.join('\n'), lang }
        : { type: 'code', code: codeLines.join('\n') }
      blocks.push(block)
      continue
    }

    const heading = line.match(HEADING_PATTERN)
    if (heading) {
      const level = Math.min(heading[1].length + 1, 6) as 2 | 3 | 4 | 5 | 6
      blocks.push({
        type: 'heading',
        level,
        inlines: parseInlineMarkdown(heading[2], linkContext),
      })
      i += 1
      continue
    }

    if (UNORDERED_ITEM_PATTERN.test(line)) {
      const items: MarkdownInline[][] = []
      while (i < lines.length && UNORDERED_ITEM_PATTERN.test(lines[i])) {
        items.push(parseInlineMarkdown(lines[i].replace(UNORDERED_ITEM_PATTERN, ''), linkContext))
        i += 1
      }
      blocks.push({ type: 'list', ordered: false, items })
      continue
    }

    if (ORDERED_ITEM_PATTERN.test(line)) {
      const items: MarkdownInline[][] = []
      while (i < lines.length && ORDERED_ITEM_PATTERN.test(lines[i])) {
        items.push(parseInlineMarkdown(lines[i].replace(ORDERED_ITEM_PATTERN, ''), linkContext))
        i += 1
      }
      blocks.push({ type: 'list', ordered: true, items })
      continue
    }

    if (BLOCKQUOTE_PATTERN.test(line)) {
      blocks.push({
        type: 'blockquote',
        inlines: parseInlineMarkdown(line.replace(BLOCKQUOTE_PATTERN, ''), linkContext),
      })
      i += 1
      continue
    }

    const paragraph: string[] = []
    while (
      i < lines.length &&
      lines[i].trim() &&
      !BLOCK_START_PATTERN.test(lines[i])
    ) {
      paragraph.push(lines[i])
      i += 1
    }
    if (!paragraph.length) {
      paragraph.push(lines[i])
      i += 1
    }
    blocks.push({
      type: 'paragraph',
      inlines: parseInlineMarkdown(paragraph.join('\n'), linkContext),
    })
  }

  return blocks
}
