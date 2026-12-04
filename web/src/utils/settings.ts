import { getResolvedLocale, translate, type MessageKey } from '@/composables/useLocale'
import type {
  AppSettings,
  HostControlLevel,
  ModelProvider,
  ProviderAuthType,
  ReasoningEffort,
} from '@/types'

export const CHATGPT_RESPONSES_ENDPOINT = 'https://api.openai.com/v1/responses'
export const CHATGPT_USAGE_MANAGE_URL = 'https://chatgpt.com/settings/usage'

export function normalizeAuthType(authType?: string): 'api_key' | 'chatgpt_oauth' {
  return authType === 'chatgpt_oauth' ? 'chatgpt_oauth' : 'api_key'
}

export function normalizeWireAuthType(authType?: ProviderAuthType | string): 'chatgpt_oauth' | undefined {
  return authType === 'chatgpt_oauth' ? 'chatgpt_oauth' : undefined
}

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

const REASONING_EFFORT_DEFS: ReadonlyArray<{
  value: ReasoningEffort
  key: MessageKey
}> = [
  { value: '', key: 'settingsUtil.effort.default' },
  { value: 'none', key: 'settingsUtil.effort.none' },
  { value: 'minimal', key: 'settingsUtil.effort.minimal' },
  { value: 'low', key: 'settingsUtil.effort.low' },
  { value: 'medium', key: 'settingsUtil.effort.medium' },
  { value: 'high', key: 'settingsUtil.effort.high' },
  { value: 'xhigh', key: 'settingsUtil.effort.xhigh' },
  { value: 'max', key: 'settingsUtil.effort.max' },
]

export function getChatReasoningEffortOptions(): Array<{
  value: ReasoningEffort
  label: string
  triggerLabel: string
}> {
  return REASONING_EFFORT_DEFS.map((opt) => ({
    value: opt.value,
    label: translate(opt.key),
    triggerLabel: opt.value
      ? formatReasoningEffortLabel(opt.value)
      : translate('settingsUtil.effortTrigger.default'),
  }))
}

export const CHAT_REASONING_EFFORT_OPTIONS: ReadonlyArray<{
  value: ReasoningEffort
  label: string
  triggerLabel: string
}> = [
  { value: '', label: '默认（由模型决定）', triggerLabel: '思考: 默认' },
  { value: 'none', label: '关闭思考 (none)', triggerLabel: '不思考' },
  { value: 'minimal', label: '极低 (minimal)', triggerLabel: '思考: 极低' },
  { value: 'low', label: '低 (low)', triggerLabel: '思考: 低' },
  { value: 'medium', label: '中 (medium)', triggerLabel: '思考: 中' },
  { value: 'high', label: '高 (high)', triggerLabel: '思考: 高' },
  { value: 'xhigh', label: '超高 (xhigh)', triggerLabel: '思考: 超高' },
  { value: 'max', label: '最大 (max)', triggerLabel: '思考: 最大' },
]

export function getHostControlOptions(): Array<{ value: HostControlLevel; label: string }> {
  return [
    { value: 'standard', label: translate('settingsUtil.host.standard') },
    { value: 'full', label: translate('settingsUtil.host.full') },
    { value: 'off', label: translate('settingsUtil.host.off') },
  ]
}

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
  const keyMap: Record<string, MessageKey> = {
    none: 'settingsUtil.effortChip.none',
    minimal: 'settingsUtil.effortChip.minimal',
    low: 'settingsUtil.effortChip.low',
    medium: 'settingsUtil.effortChip.medium',
    high: 'settingsUtil.effortChip.high',
    xhigh: 'settingsUtil.effortChip.xhigh',
    max: 'settingsUtil.effortChip.max',
  }
  const key = keyMap[val]
  return key ? translate(key) : translate('settingsUtil.effortChip.custom', { effort: val })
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
      message: translate('settingsUtil.endpoint.invalidUrl'),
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
      message: translate('settingsUtil.endpoint.noCredentialsOrQuery'),
    }
  }

  if (parsed.protocol !== 'https:') {
    if (parsed.protocol !== 'http:' || !isLoopbackIpHost(parsed.hostname)) {
      return {
        status: 'invalid',
        normalized: '',
        suggestedEndpoint: '',
        message: translate('settingsUtil.endpoint.httpsRequired'),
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
        message: translate('settingsUtil.endpoint.mismatchAnthropic'),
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
      message: translate('settingsUtil.endpoint.willComplete', { url: normalized }),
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
        message: translate('settingsUtil.endpoint.mismatchGemini'),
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
          message: translate('settingsUtil.endpoint.geminiExample'),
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
      message: translate('settingsUtil.endpoint.willNormalize', { url: normalized }),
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
      message: translate('settingsUtil.endpoint.mismatchSuffix', {
        opposite: oppositeSuffix,
        protocol: protocolLabel,
      }),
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
      message: translate('settingsUtil.endpoint.willComplete', { url: normalized }),
    }
  }

  return {
    status: 'unsupported_path',
    normalized: '',
    suggestedEndpoint: '',
    message: translate('settingsUtil.endpoint.unsupportedSuffix', { expected: expectedSuffix }),
  }
}

export function formatContextWindowHint(tokens?: number): string {
  if (!tokens || tokens <= 0) return translate('settingsUtil.context.default')
  if (tokens === 1048576) return translate('settingsUtil.context.approxM')
  if (tokens % 1024 === 0) {
    return translate('settingsUtil.context.approxK', { k: tokens / 1024 })
  }
  return translate('settingsUtil.context.exact', { count: tokens.toLocaleString(getResolvedLocale()) })
}

export interface SelectMenuOption {
  value: string
  label: string
  triggerLabel?: string
  group?: string
  disabled?: boolean
}

export interface GroupedSelectSection<T extends SelectMenuOption> {
  group: string
  items: Array<T & { flatIndex: number }>
}

export function groupSelectOptions<T extends SelectMenuOption>(
  options: ReadonlyArray<T>,
): Array<GroupedSelectSection<T>> {
  const sections: Array<GroupedSelectSection<T>> = []
  const byName = new Map<string, Array<T & { flatIndex: number }>>()

  options.forEach((opt, flatIndex) => {
    const groupName = opt.group || ''
    let list = byName.get(groupName)
    if (!list) {
      list = []
      byName.set(groupName, list)
      sections.push({ group: groupName, items: list })
    }
    list.push({ ...opt, flatIndex })
  })
  return sections
}

export function buildModelSelectOptions(
  providers: ReadonlyArray<ModelProvider>,
  defaultModelLabel = '',
  defaultPrefix = translate('settingsUtil.defaultModelPrefix'),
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
      const display = (m.display_name ?? '').trim()
      options.push({
        value: `${prov.id}\0${m.id}`,
        label: display && display !== m.id ? `${display} (${m.id})` : m.id,
        triggerLabel: display || m.id,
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
    auth_type: 'api_key',
    oauth_account_id: '',
    protocol: 'responses',
    endpoint: '',
    api_key: '',
    has_key: false,
    models: [],
  }
}

export function cloneProvider(p: ModelProvider): ModelProvider {
  const authType = normalizeAuthType(p.auth_type)
  return {
    id: p.id,
    name: p.name ?? '',
    auth_type: authType,
    oauth_account_id: authType === 'chatgpt_oauth' ? (p.oauth_account_id ?? '') : '',
    protocol: authType === 'chatgpt_oauth' ? 'responses' : normalizeProtocol(p.protocol),
    endpoint: authType === 'chatgpt_oauth' ? (p.endpoint || CHATGPT_RESPONSES_ENDPOINT) : (p.endpoint ?? ''),
    api_key: '',
    has_key: authType === 'api_key' && Boolean(p.has_key),
    models: (p.models ?? []).map((m) => ({
      id: m.id,
      display_name: m.display_name || undefined,
      context_tokens: m.context_tokens || 0,
      reasoning_effort: (m.reasoning_effort ?? '').trim(),
      include_encrypted_reasoning: m.include_encrypted_reasoning || undefined,
    })),
  }
}

export function extractProvidersFromSettings(s: AppSettings | null | undefined): ModelProvider[] {
  return (s?.providers ?? []).map(cloneProvider)
}

export function isProvidersStateEqual(
  aProviders: ModelProvider[],
  aDefaultProvider: string,
  aDefaultModel: string,
  aFallback: boolean,
  saved: AppSettings | null | undefined,
): boolean {
  const bProviders = extractProvidersFromSettings(saved)
  const bDefaultProvider = saved?.default_provider_id ?? ''
  const bDefaultModel = saved?.default_model_id ?? ''
  const bFallback = saved?.use_default_for_unspecified ?? true

  if (aDefaultProvider !== bDefaultProvider) return false
  if (aDefaultModel !== bDefaultModel) return false
  if (aFallback !== bFallback) return false
  if (aProviders.length !== bProviders.length) return false

  return aProviders.every((p, idx) => {
    const o = bProviders[idx]
    const pAuth = normalizeAuthType(p.auth_type)
    const oAuth = normalizeAuthType(o.auth_type)
    if (
      p.id !== o.id ||
      p.name.trim() !== o.name.trim() ||
      pAuth !== oAuth ||
      (pAuth === 'chatgpt_oauth' && (p.oauth_account_id ?? '') !== (o.oauth_account_id ?? '')) ||
      normalizeProtocol(p.protocol) !== normalizeProtocol(o.protocol) ||
      p.endpoint.trim() !== o.endpoint.trim() ||
      (pAuth === 'api_key' && (p.api_key ?? '').trim() !== '')
    ) {
      return false
    }
    if (p.models.length !== o.models.length) return false
    return p.models.every(
      (m, j) =>
        m.id === o.models[j].id &&
        (m.context_tokens || 0) === (o.models[j].context_tokens || 0) &&
        (m.reasoning_effort ?? '').trim() === (o.models[j].reasoning_effort ?? '').trim() &&
        Boolean(m.include_encrypted_reasoning) === Boolean(o.models[j].include_encrypted_reasoning),
    )
  })
}
