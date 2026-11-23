import { describe, expect, it } from 'vitest'
import {
  formatErrorMessage,
  formatTaskState,
  normalizeAttachments,
  releaseButtonLabel,
} from '@/utils/format'
import { extractHostname, isHttpUrl, isHttpsUrl } from '@/utils/url'

describe('format helpers', () => {
  it('formats chat succeeded state as reply instead of done', () => {
    expect(formatTaskState({ kind: 'chat', state: 'succeeded' })).toBe('已回复')
    expect(formatTaskState({ kind: 'chat_browse', state: 'succeeded' })).toBe('已完成')
    expect(formatTaskState(null)).toBe('空闲')
  })

  it('normalizes legacy single attachment and multi-attachment lists', () => {
    expect(
      normalizeAttachments({
        attachment: { name: 'legacy.txt', size: 10 },
      }),
    ).toEqual([{ name: 'legacy.txt', size: 10 }])

    expect(
      normalizeAttachments({
        attachment: { name: 'legacy.txt', size: 10 },
        attachments: [{ name: 'a.pdf', size: 20 }],
      }),
    ).toEqual([{ name: 'a.pdf', size: 20 }])
  })

  it('maps release button labels by task kind', () => {
    expect(releaseButtonLabel({ kind: 'desktop' })).toBe('交还并保存文本')
    expect(releaseButtonLabel({ kind: 'lesson' })).toBe('结束示教')
    expect(releaseButtonLabel({ kind: 'profile' })).toBe('结束并保存资料')
    expect(releaseButtonLabel({ kind: 'chat' })).toBe('交还 Bot')
  })

  it('extracts error messages safely', () => {
    expect(formatErrorMessage(new Error('network down'))).toBe('network down')
    expect(formatErrorMessage('plain error')).toBe('plain error')
    expect(formatErrorMessage(null, 'fallback')).toBe('fallback')
  })
})

describe('url helpers', () => {
  it('validates http and https schemes strictly', () => {
    expect(isHttpUrl('https://example.com/a')).toBe(true)
    expect(isHttpUrl('http://localhost:8080')).toBe(true)
    expect(isHttpUrl('javascript:alert(1)')).toBe(false)
    expect(isHttpsUrl('https://example.com')).toBe(true)
    expect(isHttpsUrl('http://example.com')).toBe(false)
  })

  it('extracts hostnames without throwing on invalid urls', () => {
    expect(extractHostname('https://sub.example.com/path')).toBe('sub.example.com')
    expect(extractHostname('not a url')).toBe('')
    expect(extractHostname(undefined)).toBe('')
  })
})
