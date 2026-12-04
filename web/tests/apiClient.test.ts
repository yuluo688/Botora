import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  apiRequest,
  getCsrfToken,
  setCsrfProvider,
} from '@/api/client'
import { ApiError } from '@/types'

describe('api client', () => {
  afterEach(() => {
    setCsrfProvider(() => undefined)
    vi.unstubAllGlobals()
  })

  it('injects X-CSRF-Token on mutating requests', async () => {
    setCsrfProvider(() => 'csrf-secret')
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ ok: true }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)

    expect(getCsrfToken()).toBe('csrf-secret')
    const data = await apiRequest<{ ok: boolean }>('/bots', 'POST', { name: 'helper' })

    expect(data).toEqual({ ok: true })
    expect(fetchMock).toHaveBeenCalledTimes(1)
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/bots')
    expect(init.method).toBe('POST')
    expect(init.headers['X-CSRF-Token']).toBe('csrf-secret')
    expect(init.headers['Content-Type']).toBe('application/json')
  })

  it('returns null for 204 No Content without parsing body', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(null, { status: 204 }))
    vi.stubGlobal('fetch', fetchMock)

    const result = await apiRequest<null>('/session', 'DELETE')
    expect(result).toBeNull()
  })

  it('handles non-JSON 502 HTML/text error bodies gracefully', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response('<html>Bad Gateway</html>', {
        status: 502,
        statusText: 'Bad Gateway',
      }),
    )
    vi.stubGlobal('fetch', fetchMock)

    await expect(apiRequest('/bots')).rejects.toMatchObject({
      name: 'ApiError',
      status: 502,
      message: 'Bad Gateway',
    })
  })

  it('preserves structured ApiError fields', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ message: '未授权', code: 'unauthorized' }), {
        status: 401,
      }),
    )
    vi.stubGlobal('fetch', fetchMock)

    try {
      await apiRequest('/session')
      expect.unreachable('expected ApiError')
    } catch (err) {
      expect(err).toBeInstanceOf(ApiError)
      const apiErr = err as ApiError
      expect(apiErr.status).toBe(401)
      expect(apiErr.code).toBe('unauthorized')
      expect(apiErr.message).toBe('未授权')
    }
  })

  it('uses same-origin cookies for authenticated requests', async () => {
    const fetchMock = vi.fn().mockResolvedValue(Response.json({ ok: true }))
    vi.stubGlobal('fetch', fetchMock)

    await apiRequest('/bots')
    const [, init] = fetchMock.mock.calls[0]
    expect(init.credentials).toBe('same-origin')
    expect(init.headers.Authorization).toBeUndefined()
  })
})
