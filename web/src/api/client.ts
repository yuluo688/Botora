import { ApiError, type ApiProblem, type HttpMethod } from '@/types'
import { getResolvedLocale, translate } from '@/composables/useLocale'

let csrfProvider: () => string | undefined = () => undefined

export function setCsrfProvider(provider: () => string | undefined): void {
  csrfProvider = provider
}

export function getCsrfToken(): string | undefined {
  return csrfProvider()
}

export async function apiRequest<T>(
  path: string,
  method: HttpMethod = 'GET',
  body?: unknown,
): Promise<T> {
  const csrf = csrfProvider()
  const headers: Record<string, string> = {
    Accept: 'application/json',
    'X-Botora-Locale': getResolvedLocale(),
  }
  if (csrf && method !== 'GET') {
    headers['X-CSRF-Token'] = csrf
  }
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
  }
  const response = await fetch(`/api${path}`, {
    method,
    credentials: 'same-origin',
    headers,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  if (response.status === 204) {
    return null as T
  }
  const rawText = await response.text()
  let parsed: unknown = null
  if (rawText) {
    try {
      parsed = JSON.parse(rawText)
    } catch {
      if (response.ok) {
        throw new ApiError(translate('api.invalidResponse'), response.status, 'invalid_response')
      }
    }
  }
  if (response.ok) {
    return parsed as T
  }
  const problem = (parsed && typeof parsed === 'object' ? parsed : {}) as ApiProblem
  const fallback = response.statusText || `HTTP ${response.status}`
  throw new ApiError(problem.message || fallback, response.status, problem.code || '')
}
