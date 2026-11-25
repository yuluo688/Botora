import { isHttpUrl } from './url'

export type MarkdownInline =
  | { type: 'text'; text: string }
  | { type: 'code'; text: string }
  | { type: 'strong'; text: string }
  | { type: 'link'; label: string; href: string }

export type MarkdownBlock =
  | { type: 'code'; code: string; lang?: string }
  | { type: 'heading'; level: 2 | 3 | 4 | 5 | 6; inlines: MarkdownInline[] }
  | { type: 'list'; ordered: boolean; items: MarkdownInline[][] }
  | { type: 'blockquote'; inlines: MarkdownInline[] }
  | { type: 'paragraph'; inlines: MarkdownInline[] }

const INLINE_PATTERN = /(`[^`]+`|\*\*[^*]+\*\*|\[[^\]]+\]\([^\s)]+\))/g
const LINK_PATTERN = /^\[([^\]]+)\]\(([^)]+)\)$/
const HEADING_PATTERN = /^(#{1,6})\s+(.+)$/
const UNORDERED_ITEM_PATTERN = /^\s*[-*]\s/
const ORDERED_ITEM_PATTERN = /^\d+\.\s/
const BLOCKQUOTE_PATTERN = /^>\s?/
const BLOCK_START_PATTERN = /^(```|#{1,6}\s|[-*]\s|\d+\.\s|>\s)/

/**
 * Parse inline markdown tokens while keeping raw text escaped and allowing
 * only http/https links.
 */
export function parseInlineMarkdown(text: string): MarkdownInline[] {
  const nodes: MarkdownInline[] = []
  for (const part of text.split(INLINE_PATTERN).filter(Boolean)) {
    let next: MarkdownInline
    if (part.startsWith('`') && part.endsWith('`') && part.length >= 2) {
      next = { type: 'code', text: part.slice(1, -1) }
    } else if (part.startsWith('**') && part.endsWith('**') && part.length >= 4) {
      next = { type: 'strong', text: part.slice(2, -2) }
    } else {
      const link = part.match(LINK_PATTERN)
      next =
        link && isHttpUrl(link[2])
          ? { type: 'link', label: link[1], href: link[2] }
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
export function parseMarkdown(text: string | undefined | null): MarkdownBlock[] {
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
        inlines: parseInlineMarkdown(heading[2]),
      })
      i += 1
      continue
    }

    if (UNORDERED_ITEM_PATTERN.test(line)) {
      const items: MarkdownInline[][] = []
      while (i < lines.length && UNORDERED_ITEM_PATTERN.test(lines[i])) {
        items.push(parseInlineMarkdown(lines[i].replace(UNORDERED_ITEM_PATTERN, '')))
        i += 1
      }
      blocks.push({ type: 'list', ordered: false, items })
      continue
    }

    if (ORDERED_ITEM_PATTERN.test(line)) {
      const items: MarkdownInline[][] = []
      while (i < lines.length && ORDERED_ITEM_PATTERN.test(lines[i])) {
        items.push(parseInlineMarkdown(lines[i].replace(ORDERED_ITEM_PATTERN, '')))
        i += 1
      }
      blocks.push({ type: 'list', ordered: true, items })
      continue
    }

    if (BLOCKQUOTE_PATTERN.test(line)) {
      blocks.push({
        type: 'blockquote',
        inlines: parseInlineMarkdown(line.replace(BLOCKQUOTE_PATTERN, '')),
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
      inlines: parseInlineMarkdown(paragraph.join('\n')),
    })
  }

  return blocks
}
