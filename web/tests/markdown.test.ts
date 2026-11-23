import { describe, expect, it } from 'vitest'
import { parseInlineMarkdown, parseMarkdown } from '@/utils/markdown'

describe('markdown parser', () => {
  it('only converts http/https links and blocks unsafe schemes', () => {
    const inline = parseInlineMarkdown(
      'Click [safe](https://example.com) and [xss](javascript:alert(1)) plus **bold** `code`',
    )

    expect(inline).toEqual([
      { type: 'text', text: 'Click ' },
      { type: 'link', label: 'safe', href: 'https://example.com' },
      { type: 'text', text: ' and [xss](javascript:alert(1)) plus ' },
      { type: 'strong', text: 'bold' },
      { type: 'text', text: ' ' },
      { type: 'code', text: 'code' },
    ])
  })

  it('parses headings, lists, blockquotes, code fences, and paragraphs', () => {
    const blocks = parseMarkdown(
      '# Title\n\n- item 1\n- item 2\n\n> quoted line\n\n```\n<script>alert(1)</script>\n```\n\nplain text',
    )

    expect(blocks[0]).toEqual({
      type: 'heading',
      level: 2,
      inlines: [{ type: 'text', text: 'Title' }],
    })
    expect(blocks[1]).toEqual({
      type: 'list',
      ordered: false,
      items: [[{ type: 'text', text: 'item 1' }], [{ type: 'text', text: 'item 2' }]],
    })
    expect(blocks[2]).toEqual({
      type: 'blockquote',
      inlines: [{ type: 'text', text: 'quoted line' }],
    })
    expect(blocks[3]).toEqual({
      type: 'code',
      code: '<script>alert(1)</script>',
    })
    expect(blocks[4]).toEqual({
      type: 'paragraph',
      inlines: [{ type: 'text', text: 'plain text' }],
    })
  })
})
