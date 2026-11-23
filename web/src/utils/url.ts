export function extractHostname(raw?: string | null): string {
  if (!raw) return ''
  try {
    return new URL(raw).hostname
  } catch {
    return ''
  }
}

export function isHttpUrl(raw?: string | null): boolean {
  return !!raw && /^https?:\/\//i.test(raw)
}

export function isHttpsUrl(raw?: string | null): boolean {
  return !!raw && raw.startsWith('https://')
}
