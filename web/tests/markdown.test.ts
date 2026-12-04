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

  it('adapts sandbox/file/workspace links to authenticated download URLs while blocking unsafe paths', () => {
    const ctx = {
      botId: 'b3',
      taskId: 't-1080p',
      attachments: [{ name: 'image_1080p.png' }, { name: 'notes.txt' }],
    }

    expect(
      parseInlineMarkdown(
        '完成：[下载 1080p 图片](sandbox:/D:/FallingPoject/BotHub/data/ui-dev-preview/bots/b3/workspace/image_1080p.png) 与 [说明](sandbox:/mnt/data/notes.txt)',
        ctx,
      ),
    ).toEqual([
      { type: 'text', text: '完成：' },
      {
        type: 'link',
        label: '下载 1080p 图片',
        href: '/api/bots/b3/tasks/t-1080p/attachment',
        download: 'image_1080p.png',
      },
      { type: 'text', text: ' 与 ' },
      {
        type: 'link',
        label: '说明',
        href: '/api/bots/b3/tasks/t-1080p/attachments/1',
        download: 'notes.txt',
      },
    ])

    // Workspace-only files without turn attachments fall back to the bot workspace download endpoint.
    expect(
      parseInlineMarkdown(
        '[报告](sandbox:///D:/FallingPoject/BotHub/data/ui-dev-preview/bots/b3/workspace/out/report%20v2.md) 和 [图](file:///workspace/charts/sum.png) 与 [空格](sandbox:/my folder/img 1.png)',
        { botId: 'b3' },
      ),
    ).toEqual([
      {
        type: 'link',
        label: '报告',
        href: '/api/bots/b3/files/download?path=out%2Freport%20v2.md',
        download: 'report v2.md',
      },
      { type: 'text', text: ' 和 ' },
      {
        type: 'link',
        label: '图',
        href: '/api/bots/b3/files/download?path=charts%2Fsum.png',
        download: 'sum.png',
      },
      { type: 'text', text: ' 与 ' },
      {
        type: 'link',
        label: '空格',
        href: '/api/bots/b3/files/download?path=my%20folder%2Fimg%201.png',
        download: 'img 1.png',
      },
    ])

    // Cross-bot references, parent traversal, OS system paths, and dangerous schemes must remain text.
    const blocked = parseInlineMarkdown(
      '[cross](sandbox:/D:/data/bots/b2/workspace/secret.txt) [trav](sandbox:/workspace/../secret.txt) [sys](sandbox:/D:/Windows/System32/win.ini) [etc](file:///etc/passwd) [data](data:text/html,hi)',
      ctx,
    )
    expect(blocked.every((node) => node.type === 'text')).toBe(true)
  })
})
