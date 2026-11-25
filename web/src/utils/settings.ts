import type {
  AppSettings,
  HostControlLevel,
  ModelConfig,
  ModelProvider,
  ProviderModel,
  ReasoningEffort,
} from '@/types'

export type ModelProtocol = 'responses' | 'chat_completions' | 'anthropic' | 'gemini'

export function formatProtocolLabel(protocol?: string): string {
  switch (normalizeProtocol(protocol)) {
    case 'chat_completions':
      return 'Chat Completions'
    case 'anthropic':
      return 'Anthropic'
    case 'gemini':
      return 'Gemini'
    default:
      return 'Responses'
  }
}

export function endpointPlaceholderForProtocol(protocol?: string): string {
  switch (normalizeProtocol(protocol)) {
    case 'chat_completions':
      return 'https://api.openai.com/v1/chat/completions'
    case 'anthropic':
      return 'https://api.anthropic.com/v1/messages'
    case 'gemini':
      return 'https://generativelanguage.googleapis.com/v1beta'
    default:
      return 'https://api.openai.com/v1/responses'
  }
}

export const REASONING_EFFORT_OPTIONS: ReadonlyArray<{
  value: ReasoningEffort
  label: string
}> = [
  { value: '', label: '默认（由模型决定）' },
  { value: 'none', label: '关闭思考 (none)' },
  { value: 'minimal', label: '极低 (minimal)' },
  { value: 'low', label: '低 (low)' },
  { value: 'medium', label: '中 (medium)' },
  { value: 'high', label: '高 (high)' },
  { value: 'xhigh', label: '超高 (xhigh)' },
  { value: 'max', label: '最大 (max)' },
] as const

export const HOST_CONTROL_OPTIONS: ReadonlyArray<{
  value: HostControlLevel
  label: string
}> = [
  { value: 'standard', label: '标准控制（桌面键鼠与敏感操作需确认）' },
  { value: 'full', label: '完整自由控制（常规桌面/文件/应用免确认）' },
  { value: 'off', label: '关闭（禁止宿主机控制）' },
] as const

export function formatReasoningEffortLabel(effort?: string): string {
  const val = (effort ?? '').trim()
  if (!val) return ''
  const map: Record<string, string> = {
    none: '不思考',
    minimal: '思考: 极低',
    low: '思考: 低',
    medium: '思考: 中',
    high: '思考: 高',
    xhigh: '思考: 超高',
    max: '思考: 最大',
  }
  return map[val] ?? `思考: ${val}`
}

export const CONTEXT_TOKEN_PRESETS = [
  { label: '32K', value: 32768 },
  { label: '64K', value: 65536 },
  { label: '128K', value: 131072 },
  { label: '200K', value: 200000 },
  { label: '1M', value: 1048576 },
] as const

export interface EndpointAnalysis {
  status: 'empty' | 'exact' | 'will_normalize' | 'protocol_mismatch' | 'unsupported_path' | 'invalid'
  normalized: string
  suggestedEndpoint: string
  message: string
}

export interface ParsedModelList {
  unique: string[]
  duplicates: string[]
}

export function blankModelConfig(): ModelConfig {
  return {
    endpoint: '',
    model: '',
    models: [],
    protocol: 'responses',
    reasoning_effort: '',
    api_key: '',
    include_encrypted_reasoning: false,
    context_tokens: 0,
  }
}

export function cloneModelConfig(model: ModelConfig | null | undefined): ModelConfig | null {
  if (!model) return null
  return {
    endpoint: model.endpoint ?? '',
    model: model.model ?? '',
    models: [...(model.models ?? [])],
    protocol: model.protocol || 'responses',
    reasoning_effort: model.reasoning_effort ?? '',
    api_key: '',
    include_encrypted_reasoning: Boolean(model.include_encrypted_reasoning),
    context_tokens: model.context_tokens || 0,
  }
}

export function parseModelList(raw: string): ParsedModelList {
  const seen = new Set<string>()
  const unique: string[] = []
  const duplicates: string[] = []

  for (const line of raw.split(/\r?\n/)) {
    const trimmed = line.trim()
    if (!trimmed) continue
    if (seen.has(trimmed)) {
      if (!duplicates.includes(trimmed)) duplicates.push(trimmed)
      continue
    }
    seen.add(trimmed)
    unique.push(trimmed)
  }

  return { unique, duplicates }
}

function isLoopbackIpHost(hostname: string): boolean {
  const bare = hostname.replace(/^\[|\]$/g, '')
  if (bare === '::1') return true
  const parts = bare.split('.')
  if (parts.length !== 4) return false
  const octets = parts.map((p) => Number(p))
  if (octets.some((n) => !Number.isInteger(n) || n < 0 || n > 255)) return false
  return octets[0] === 127
}

export function normalizeProtocol(protocol?: string): ModelProtocol {
  switch (protocol) {
    case 'chat_completions':
    case 'anthropic':
    case 'gemini':
      return protocol
    default:
      return 'responses'
  }
}

export function analyzeEndpoint(raw: string, protocolInput?: string): EndpointAnalysis {
  const trimmed = raw.trim()
  const protocol = normalizeProtocol(protocolInput)

  if (!trimmed) {
    return { status: 'empty', normalized: '', suggestedEndpoint: '', message: '' }
  }

  let parsed: URL
  try {
    parsed = new URL(trimmed)
  } catch {
    return {
      status: 'invalid',
      normalized: '',
      suggestedEndpoint: '',
      message: '请输入以 https://（或本机 http://127.0.0.1）开头的完整 API 地址',
    }
  }

  if (
    !parsed.hostname ||
    parsed.username ||
    parsed.password ||
    parsed.search ||
    trimmed.includes('?') ||
    parsed.hash ||
    trimmed.includes('#')
  ) {
    return {
      status: 'invalid',
      normalized: '',
      suggestedEndpoint: '',
      message: '请输入完整 API 地址，不要包含用户名、密码、查询参数或 #',
    }
  }

  if (parsed.protocol !== 'https:') {
    if (parsed.protocol !== 'http:' || !isLoopbackIpHost(parsed.hostname)) {
      return {
        status: 'invalid',
        normalized: '',
        suggestedEndpoint: '',
        message: '外部模型服务须使用 https://；本机调试请使用 http://127.0.0.1',
      }
    }
  }

  const pathname = parsed.pathname
  const stripped = pathname.replace(/\/+$/, '')

  if (protocol === 'anthropic') {
    if (
      stripped.endsWith('/responses') ||
      stripped.endsWith('/chat/completions') ||
      stripped.endsWith(':generateContent') ||
      stripped.endsWith(':streamGenerateContent')
    ) {
      const fixUrl = new URL(trimmed)
      fixUrl.pathname = '/v1/messages'
      return {
        status: 'protocol_mismatch',
        normalized: '',
        suggestedEndpoint: fixUrl.toString(),
        message: '当前地址看起来是其他协议格式，Anthropic 需使用 /v1/messages',
      }
    }
    if (pathname.endsWith('/messages')) {
      return {
        status: 'exact',
        normalized: trimmed,
        suggestedEndpoint: '',
        message: '',
      }
    }
    const nextUrl = new URL(trimmed)
    nextUrl.pathname = stripped.endsWith('/v1') ? `${stripped}/messages` : `${stripped}/v1/messages`
    const normalized = nextUrl.toString()
    return {
      status: 'will_normalize',
      normalized,
      suggestedEndpoint: normalized,
      message: `保存后将补全为：${normalized}`,
    }
  }

  if (protocol === 'gemini') {
    if (
      stripped.endsWith('/responses') ||
      stripped.endsWith('/chat/completions') ||
      stripped.endsWith('/messages')
    ) {
      const fixUrl = new URL(trimmed)
      fixUrl.pathname = '/v1beta'
      return {
        status: 'protocol_mismatch',
        normalized: '',
        suggestedEndpoint: fixUrl.toString(),
        message: '当前地址看起来是其他协议格式，Gemini 需使用 /v1beta',
      }
    }
    let cleanPath = stripped
    if (cleanPath.endsWith(':generateContent') || cleanPath.endsWith(':streamGenerateContent')) {
      const modelsIdx = cleanPath.lastIndexOf('/models/')
      if (modelsIdx < 0) {
        return {
          status: 'unsupported_path',
          normalized: '',
          suggestedEndpoint: '',
          message: '请填写 Gemini API 地址，例如 https://generativelanguage.googleapis.com/v1beta',
        }
      }
      cleanPath = cleanPath.slice(0, modelsIdx)
    } else if (cleanPath.endsWith('/models')) {
      cleanPath = cleanPath.slice(0, -'/models'.length)
    }
    if (/\/(v1beta|v1alpha|v1)$/.test(cleanPath) && cleanPath === pathname) {
      return {
        status: 'exact',
        normalized: trimmed,
        suggestedEndpoint: '',
        message: '',
      }
    }
    const nextUrl = new URL(trimmed)
    nextUrl.pathname = /\/(v1beta|v1alpha|v1)$/.test(cleanPath) ? cleanPath : `${cleanPath}/v1beta`
    const normalized = nextUrl.toString()
    return {
      status: 'will_normalize',
      normalized,
      suggestedEndpoint: normalized,
      message: `保存后将规范化为：${normalized}`,
    }
  }

  const expectedSuffix = protocol === 'chat_completions' ? '/chat/completions' : '/responses'
  const oppositeSuffix = protocol === 'chat_completions' ? '/responses' : '/chat/completions'

  if (pathname.endsWith(expectedSuffix)) {
    return {
      status: 'exact',
      normalized: trimmed,
      suggestedEndpoint: '',
      message: '',
    }
  }

  if (pathname.endsWith(oppositeSuffix)) {
    const fixedUrl = new URL(trimmed)
    fixedUrl.pathname = `${pathname.slice(0, -oppositeSuffix.length)}${expectedSuffix}`
    const protocolLabel = protocol === 'chat_completions' ? 'Chat Completions' : 'OpenAI Responses'
    return {
      status: 'protocol_mismatch',
      normalized: '',
      suggestedEndpoint: fixedUrl.toString(),
      message: `当前地址以 ${oppositeSuffix} 结尾，与所选 ${protocolLabel} 协议不匹配`,
    }
  }

  if (stripped.endsWith('/v1')) {
    const nextUrl = new URL(trimmed)
    nextUrl.pathname = `${stripped}${expectedSuffix}`
    const normalized = nextUrl.toString()
    return {
      status: 'will_normalize',
      normalized,
      suggestedEndpoint: normalized,
      message: `保存后将补全为：${normalized}`,
    }
  }

  return {
    status: 'unsupported_path',
    normalized: '',
    suggestedEndpoint: '',
    message: `地址需以 /v1 或 ${expectedSuffix} 结尾`,
  }
}

export function isModelConfigEqual(
  current: ModelConfig | null | undefined,
  saved: ModelConfig | null | undefined,
  currentModels: string[],
): boolean {
  if (!current && !saved) return true
  if (!current || !saved) return false
  if ((current.api_key ?? '').trim() !== '') return false
  if (normalizeProtocol(current.protocol) !== normalizeProtocol(saved.protocol)) return false
  if ((current.endpoint ?? '').trim() !== (saved.endpoint ?? '').trim()) return false
  if ((current.model ?? '').trim() !== (saved.model ?? '').trim()) return false
  if ((current.context_tokens || 0) !== (saved.context_tokens || 0)) return false
  if ((current.reasoning_effort ?? '') !== (saved.reasoning_effort ?? '')) return false
  const currentEncrypted =
    normalizeProtocol(current.protocol) === 'chat_completions'
      ? false
      : Boolean(current.include_encrypted_reasoning)
  if (currentEncrypted !== Boolean(saved.include_encrypted_reasoning)) return false

  const savedModels = saved.models ?? []
  if (currentModels.length !== savedModels.length) return false
  return currentModels.every((item, idx) => item === savedModels[idx])
}

export function formatContextWindowHint(tokens?: number): string {
  if (!tokens || tokens <= 0) return '留空时由模型默认值决定'
  if (tokens === 1048576) return '约 1M tokens'
  if (tokens % 1024 === 0) return `约 ${tokens / 1024}K tokens`
  return `${tokens.toLocaleString('en-US')} tokens`
}

export interface SelectMenuOption {
  value: string
  label: string
  triggerLabel?: string
  group?: string
  disabled?: boolean
}

export function buildModelSelectOptions(
  providers: ReadonlyArray<ModelProvider>,
  defaultModelLabel = '',
  defaultPrefix = '使用全局默认',
  defaultTriggerLabel = '',
): SelectMenuOption[] {
  const options: SelectMenuOption[] = [
    {
      value: '',
      label: defaultModelLabel ? `${defaultPrefix} · ${defaultModelLabel}` : defaultPrefix,
      triggerLabel: defaultTriggerLabel || undefined,
    },
  ]
  for (const prov of providers) {
    const groupName = prov.name || prov.id
    for (const m of prov.models) {
      options.push({
        value: `${prov.id}\0${m.id}`,
        label: m.id,
        group: groupName,
      })
    }
  }
  return options
}

export function makeProviderId(): string {
  return `prov_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`
}

export function blankProvider(): ModelProvider {
  return {
    id: makeProviderId(),
    name: '',
    protocol: 'responses',
    endpoint: '',
    api_key: '',
    has_key: false,
    models: [],
  }
}

export function cloneProvider(p: ModelProvider): ModelProvider {
  return {
    id: p.id,
    name: p.name ?? '',
    protocol: normalizeProtocol(p.protocol),
    endpoint: p.endpoint ?? '',
    api_key: '',
    has_key: Boolean(p.has_key),
    models: (p.models ?? []).map((m) => ({
      id: m.id,
      context_tokens: m.context_tokens || 0,
      reasoning_effort: (m.reasoning_effort ?? '').trim(),
    })),
  }
}

export function extractProvidersFromSettings(s: AppSettings | null | undefined): ModelProvider[] {
  if (!s) return []
  if (s.providers && s.providers.length > 0) {
    return s.providers.map(cloneProvider)
  }
  if (!s.production_model?.endpoint) return []
  const m = s.production_model
  const seen = new Set<string>()
  const models: ProviderModel[] = []
  for (const id of [...(m.models ?? []), m.model]) {
    const trimmed = id.trim()
    if (!trimmed || seen.has(trimmed)) continue
    seen.add(trimmed)
    models.push({
      id: trimmed,
      context_tokens: m.context_tokens || 0,
      reasoning_effort: (m.reasoning_effort ?? '').trim(),
    })
  }
  let hostName = '默认提供商'
  try {
    hostName = new URL(m.endpoint).hostname || hostName
  } catch {
    // keep default label
  }
  return [
    {
      id: s.default_provider_id || 'default',
      name: hostName,
      protocol: normalizeProtocol(m.protocol),
      endpoint: m.endpoint,
      api_key: '',
      has_key: true,
      models,
    },
  ]
}

export function isProvidersStateEqual(
  aProviders: ModelProvider[],
  aDefaultProvider: string,
  aDefaultModel: string,
  aFallback: boolean,
  saved: AppSettings | null | undefined,
): boolean {
  const bProviders = extractProvidersFromSettings(saved)
  const bDefaultProvider = saved?.default_provider_id ?? (bProviders[0]?.id || '')
  const bDefaultModel =
    saved?.default_model_id ?? saved?.production_model?.model ?? ''
  const bFallback = saved?.use_default_for_unspecified ?? true

  if (aDefaultProvider !== bDefaultProvider) return false
  if (aDefaultModel !== bDefaultModel) return false
  if (aFallback !== bFallback) return false
  if (aProviders.length !== bProviders.length) return false

  return aProviders.every((p, idx) => {
    const o = bProviders[idx]
    if (
      p.id !== o.id ||
      p.name.trim() !== o.name.trim() ||
      normalizeProtocol(p.protocol) !== normalizeProtocol(o.protocol) ||
      p.endpoint.trim() !== o.endpoint.trim() ||
      (p.api_key ?? '').trim() !== ''
    ) {
      return false
    }
    if (p.models.length !== o.models.length) return false
    return p.models.every(
      (m, j) =>
        m.id === o.models[j].id &&
        (m.context_tokens || 0) === (o.models[j].context_tokens || 0) &&
        (m.reasoning_effort ?? '').trim() === (o.models[j].reasoning_effort ?? '').trim(),
    )
  })
}
