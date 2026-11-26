import type { TokenUsageReport } from '@/types'
import { apiRequest } from './client'

export function getTokenUsage(since: number): Promise<TokenUsageReport> {
  const query = since ? `?since=${since}` : ''
  return apiRequest<TokenUsageReport>(`/token-usage${query}`)
}
