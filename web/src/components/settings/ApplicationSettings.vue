<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import {
  changeAdminPassword,
  getAppSettings,
  saveAppSettings,
  testModelProvider,
  updateLocalePreference,
} from '@/api'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale, type LocalePreference } from '@/composables/useLocale'
import { useMediaQuery } from '@/composables/useMediaQuery'
import { themeOptions, useTheme, type ThemePreference } from '@/composables/useTheme'
import { formatErrorMessage } from '@/utils/format'
import { describePasswordPolicy, passwordValidationError } from '@/utils/password'
import {
  analyzeEndpoint,
  blankProvider,
  buildModelSelectOptions,
  CHATGPT_RESPONSES_ENDPOINT,
  CHATGPT_USAGE_MANAGE_URL,
  cloneProvider,
  CONTEXT_TOKEN_PRESETS,
  endpointPlaceholderForProtocol,
  extractProvidersFromSettings,
  formatContextWindowHint,
  formatProtocolLabel,
  isProvidersStateEqual,
  makeProviderId,
  normalizeAuthType,
  normalizeProtocol,
  normalizeWireAuthType,
} from '@/utils/settings'
import {
  ApiError,
  type AppSettings,
  type ChatGPTModelSummary,
  type ChatGPTOAuthAccount,
  type ChatGPTOAuthState,
  type MCPServer,
  type ModelProvider,
  type ProbeProviderResponse,
  type ProviderAuthType,
  type RemoteAccessConfig,
  type SessionInfo,
  type SettingsResponse,
  type SystemUpdateStatus,
  type TailscaleConfig,
  type UpdateChannel,
} from '@/types'
import ChatGPTOAuthPanel from './ChatGPTOAuthPanel.vue'
import MCPSettingsTab from './MCPSettingsTab.vue'
import PasswordVaultTab from './PasswordVaultTab.vue'
import SkillSettingsTab from './SkillSettingsTab.vue'
import SystemUpdateTab from './SystemUpdateTab.vue'
import TailscaleSettingsTab from './TailscaleSettingsTab.vue'

type SettingsTab = 'model' | 'mcp' | 'skills' | 'remote' | 'password' | 'vault' | 'system' | 'update'
type ModelPage = 'list' | 'edit-provider'
type SystemToggle = 'auto_start' | 'token_usage_enabled' | 'system_log_enabled'

const props = defineProps<{
  session: SessionInfo
  setupModel?: boolean
  page?: boolean
  canReturn?: boolean
  updateStatus?: SystemUpdateStatus | null
  initialTab?: SettingsTab
  skillDraftRefresh?: number
}>()

const emit = defineEmits<{
  close: []
  session: [session: SessionInfo]
  expired: []
  updateStatus: [status: SystemUpdateStatus]
  restarting: [version: string]
  skillDraft: [taskId: string]
  oauthState: [state: ChatGPTOAuthState | null]
}>()

const { locale, localeOptions, setLocalePreference, t } = useLocale()

function handleLocaleChange(value: string): void {
  const next = value as LocalePreference
  setLocalePreference(next)
  void updateLocalePreference(next).catch(() => {})
}

const dialog = ref<HTMLDialogElement | null>(null)
const pageContainer = ref<HTMLElement | null>(null)
const portalTarget = computed(() => (props.page ? pageContainer.value : dialog.value))
const main = ref<HTMLElement | null>(null)
const continueEditingButton = ref<HTMLButtonElement | null>(null)
const apiKeyInput = ref<HTMLInputElement | null>(null)
const customModelInput = ref<HTMLInputElement | null>(null)
const mcpTab = ref<InstanceType<typeof MCPSettingsTab> | null>(null)
const skillTab = ref<InstanceType<typeof SkillSettingsTab> | null>(null)
const vaultTab = ref<InstanceType<typeof PasswordVaultTab> | null>(null)

const PROTOCOL_OPTIONS = [
  { value: 'responses', label: 'OpenAI Responses' },
  { value: 'chat_completions', label: 'OpenAI Chat Completions' },
  { value: 'anthropic', label: 'Anthropic Messages (/v1/messages)' },
  { value: 'gemini', label: 'Google Gemini (generateContent)' },
] as const

const settingsTabs = computed(() => [
  { id: 'model', name: t('settings.tabModels'), short: t('settings.tabModelsShort'), icon: 'sparkle' },
  { id: 'mcp', name: t('mcp.title'), short: 'MCP', icon: 'settings' },
  { id: 'skills', name: t('bot.ext.skills'), short: 'Skills', icon: 'file' },
  { id: 'remote', name: t('tailscale.title'), short: t('settings.tabRemoteShort'), icon: 'globe' },
  { id: 'password', name: t('auth.adminPassword'), short: t('auth.adminPassword'), icon: 'lock' },
  { id: 'vault', name: t('settings.tabVault'), short: t('settings.tabVault'), icon: 'folder' },
  { id: 'system', name: t('settings.tabSystem'), short: t('settings.tabSystem'), icon: 'sliders' },
  { id: 'update', name: t('sysUpdate.title'), short: t('settings.tabUpdatesShort'), icon: 'download' },
] as const)

const systemToggles = computed<{ key: SystemToggle; label: string; description: string; defaultValue: boolean }[]>(() => [
  { key: 'auto_start', label: t('settings.toggle.autoStartLabel'), description: t('settings.toggle.autoStartDesc'), defaultValue: true },
  { key: 'token_usage_enabled', label: t('usage.title'), description: t('settings.toggle.tokenUsageDesc'), defaultValue: true },
  { key: 'system_log_enabled', label: t('settings.toggle.systemLogLabel'), description: t('settings.toggle.systemLogDesc'), defaultValue: false },
])

const activeTab = ref<SettingsTab>(props.initialTab ?? 'model')
const modelPage = ref<ModelPage>('list')
const narrow = useMediaQuery('(max-width: 850px)')
const mobile = computed(() => Boolean(props.page) || narrow.value)
const childTitles = reactive({ mcp: '', skills: '', vault: '' })
const mobileSubpage = computed(() => {
  if (!mobile.value) return null
  if (activeTab.value === 'model' && modelPage.value === 'edit-provider') {
    return { title: editingIndex.value >= 0 ? t('settings.editProviderTitle') : t('settings.addProviderTitle'), icon: 'sparkle' }
  }
  if (activeTab.value === 'mcp' && childTitles.mcp) return { title: childTitles.mcp, icon: 'settings' }
  if (activeTab.value === 'skills' && childTitles.skills) return { title: childTitles.skills, icon: 'file' }
  if (activeTab.value === 'vault' && childTitles.vault) return { title: childTitles.vault, icon: 'lock' }
  return null
})
const mobileHeader = computed(() => mobileSubpage.value ?? (
  mobile.value && activeTab.value === 'password'
    ? { title: t('auth.adminPassword'), icon: 'lock' }
    : mobile.value && activeTab.value === 'remote'
      ? { title: t('tailscale.title'), icon: 'globe' }
      : mobile.value && activeTab.value === 'update'
        ? { title: t('sysUpdate.title'), icon: 'download' }
        : null
))

watch(mobileSubpage, async () => {
  await nextTick()
  if (main.value) main.value.scrollTop = 0
})

const savedSettings = ref<AppSettings | null>(null)
const settingsNotice = ref('')
const providers = ref<ModelProvider[]>([])
const mcpServers = ref<MCPServer[]>([])
const skillsTabVisited = ref(false)
const vaultTabVisited = ref(false)
const remoteTabVisited = ref(props.initialTab === 'remote')
const updateTabVisited = ref(props.initialTab === 'update')
const vaultDirty = ref(false)
const vaultBusy = ref(false)
const remoteAccess = ref<RemoteAccessConfig>()
const remoteAccessError = ref('')
const remoteDirty = ref(false)
const remoteBusy = ref(false)
const remotePrefsBusy = ref(false)
const remotePrefsNotice = ref('')
const remotePrefsError = ref('')
const updateDirty = ref(false)
const updateBusy = ref(false)
const updatePrefsBusy = ref(false)
const updatePrefsNotice = ref('')
const updatePrefsError = ref('')
const autoStartSupported = ref(false)
const systemBusy = ref(false)
const systemError = ref('')
const mcpDirty = ref(false)
const skillDirty = ref(false)
const mcpBusy = ref(false)
const mcpError = ref('')
const mcpNotice = ref('')
const defaultProviderId = ref('')
const defaultModelId = ref('')
const useDefaultForUnspecified = ref(true)
const backupModel = ref('')
const backupOptions = computed(() =>
  buildModelSelectOptions(providers.value, '', t('settings.noBackupModel')).filter(
    (option) => option.value !== `${defaultProviderId.value}\0${defaultModelId.value}`,
  ),
)

interface ProviderDraftSnapshot {
  name: string
  authType: string
  oauthAccountId: string
  protocol: string
  endpoint: string
  apiKey: string
  models: string[]
  customModel: string
  contextTokens: number
}

const editingIndex = ref(-1) // -1 means creating new provider
const draftProvider = ref<ModelProvider>(blankProvider())
const customModelDraft = ref('')
const providerContextDraft = ref<number | ''>('')
const draftBaseline = ref<ProviderDraftSnapshot | null>(null)
const discoveredModels = ref<string[]>([])
const discoveredModelNames = ref<Record<string, string>>({})
const chatGPTOAuth = ref<ChatGPTOAuthState | null>(null)
const probeBusy = ref(false)
const probeResult = ref<ProbeProviderResponse | null>(null)
const probeError = ref('')

const loading = ref(false)
const loadError = ref('')
const modelBusy = ref(false)
const modelError = ref('')
const modelNotice = ref('')

const passwordBusy = ref(false)
const passwordError = ref('')
const passwordNotice = ref('')
const current = ref('')
const next = ref('')
const confirmPassword = ref('')
const showApiKey = ref(false)
const showCurrentPassword = ref(false)
const showNewPassword = ref(false)
const showConfirmPassword = ref(false)
const confirmDiscard = ref(false)
const confirmDeleteProvider = ref(false)

let closeEmitted = false
let suppressedCloses = 0
let pendingLeave: (() => void) | null = null

function snapshotDraft(): ProviderDraftSnapshot {
  return {
    name: draftProvider.value.name.trim(),
    authType: normalizeAuthType(draftProvider.value.auth_type),
    oauthAccountId: draftProvider.value.oauth_account_id ?? '',
    protocol: normalizeProtocol(draftProvider.value.protocol),
    endpoint: draftProvider.value.endpoint.trim(),
    apiKey: (draftProvider.value.api_key ?? '').trim(),
    models: draftProvider.value.models.map((m) => m.id),
    customModel: customModelDraft.value.trim(),
    contextTokens: normalizedContextTokens(),
  }
}

function isDraftModified(): boolean {
  const base = draftBaseline.value
  if (!base) return false
  const cur = snapshotDraft()
  if (
    cur.name !== base.name ||
    cur.authType !== base.authType ||
    cur.oauthAccountId !== base.oauthAccountId ||
    cur.protocol !== base.protocol ||
    cur.endpoint !== base.endpoint ||
    cur.apiKey !== base.apiKey ||
    cur.customModel !== base.customModel ||
    cur.contextTokens !== base.contextTokens
  ) {
    return true
  }
  if (cur.models.length !== base.models.length) return true
  return cur.models.some((id, idx) => id !== base.models[idx])
}

const anyBusy = computed(
  () => loading.value || modelBusy.value || mcpBusy.value || passwordBusy.value || probeBusy.value || vaultBusy.value || remoteBusy.value || remotePrefsBusy.value || updateBusy.value || updatePrefsBusy.value || systemBusy.value,
)

const isModelDirty = computed(() => {
  if (!savedSettings.value) return false
  const listDirty = !isProvidersStateEqual(
    providers.value,
    defaultProviderId.value,
    defaultModelId.value,
    useDefaultForUnspecified.value,
    savedSettings.value,
  ) || backupModel.value !== backupValue(savedSettings.value)
  if (modelPage.value === 'edit-provider') {
    return listDirty || isDraftModified()
  }
  return listDirty
})

const isPasswordDirty = computed(() =>
  Boolean(current.value || next.value || confirmPassword.value),
)

const hasUnsavedChanges = computed(
  () => isModelDirty.value || isPasswordDirty.value || mcpDirty.value || skillDirty.value || vaultDirty.value || remoteDirty.value || updateDirty.value,
)

watch(hasUnsavedChanges, (dirty) => {
  if (!dirty) confirmDiscard.value = false
})

const endpointAnalysis = computed(() =>
  analyzeEndpoint(draftProvider.value.endpoint, draftProvider.value.protocol),
)

const isDraftChatGPTOAuth = computed(
  () => normalizeAuthType(draftProvider.value.auth_type) === 'chatgpt_oauth',
)

const selectedChatGPTAccount = computed(() => {
  const id = draftProvider.value.oauth_account_id
  if (!id || !chatGPTOAuth.value) return undefined
  return chatGPTOAuth.value.accounts.find((a) => a.id === id)
})

function providerOAuthAccount(p: ModelProvider): ChatGPTOAuthAccount | undefined {
  if (normalizeAuthType(p.auth_type) !== 'chatgpt_oauth' || !p.oauth_account_id) return undefined
  return chatGPTOAuth.value?.accounts.find((a) => a.id === p.oauth_account_id)
}

function oauthAccountStatusLabel(status?: string): string {
  switch (status) {
    case 'connected':
      return t('settings.oauthStatus.connected')
    case 'plan_disabled':
      return t('settings.oauthStatus.planDisabled')
    case 'reauth_required':
      return t('chat.reauthorizeRequired')
    case 'signed_out':
      return t('oauth.status.signedOut')
    default:
      return ''
  }
}

function providerOAuthStatusText(p: ModelProvider): string {
  const acct = providerOAuthAccount(p)
  if (!acct) return ''
  const status = oauthAccountStatusLabel(acct.status)
  const acctLabel = (acct.label || acct.email || '').trim()
  const provName = (p.name || p.id || '').trim()
  if (acctLabel && acctLabel !== provName) {
    return status ? `${acctLabel} · ${status}` : acctLabel
  }
  return status
}

function modelCheckboxLabel(id: string): string {
  const display = discoveredModelNames.value[id]?.trim()
  return display && display !== id ? `${display} (${id})` : id
}

function handleOAuthStateUpdate(next: ChatGPTOAuthState): void {
  chatGPTOAuth.value = next
  emit('oauthState', next)
}

function populateModelsFromAccount(acct: ChatGPTOAuthAccount | undefined): void {
  if (!acct?.cached_models?.length) return
  const nextNames = { ...discoveredModelNames.value }
  const ids: string[] = []
  for (const item of acct.cached_models) {
    ids.push(item.id)
    if (item.display_name) nextNames[item.id] = item.display_name
  }
  discoveredModels.value = ids
  discoveredModelNames.value = nextNames
  if (draftProvider.value.models.length === 0 && acct.cached_models[0]) {
    draftProvider.value.models.push({
      id: acct.cached_models[0].id,
      display_name: acct.cached_models[0].display_name || undefined,
    })
  }
}

function setDraftAuthType(nextType: ProviderAuthType): void {
  const normalized = normalizeAuthType(nextType)
  if (normalizeAuthType(draftProvider.value.auth_type) === normalized) return
  clearModelFeedback()
  probeError.value = ''
  probeResult.value = null
  draftProvider.value.auth_type = normalized
  if (normalized === 'chatgpt_oauth') {
    draftProvider.value.protocol = 'responses'
    draftProvider.value.endpoint = CHATGPT_RESPONSES_ENDPOINT
    draftProvider.value.api_key = ''
    discoveredModels.value = []
    const accounts = chatGPTOAuth.value?.accounts ?? []
    const preferred = accounts.find((a) => a.status === 'connected') ?? accounts[0]
    if (preferred) {
      draftProvider.value.oauth_account_id = preferred.id
      if (!draftProvider.value.name.trim()) {
        draftProvider.value.name = preferred.label || preferred.email || 'ChatGPT'
      }
      populateModelsFromAccount(preferred)
    } else {
      draftProvider.value.oauth_account_id = ''
    }
  } else {
    draftProvider.value.oauth_account_id = ''
    if (draftProvider.value.endpoint === CHATGPT_RESPONSES_ENDPOINT) {
      draftProvider.value.endpoint = ''
    }
  }
}

function handleSelectOAuthAccount(accountId: string): void {
  clearModelFeedback()
  draftProvider.value.oauth_account_id = accountId
  const acct = chatGPTOAuth.value?.accounts.find((a) => a.id === accountId)
  if (acct) {
    if (!draftProvider.value.name.trim()) {
      draftProvider.value.name = acct.label || acct.email || 'ChatGPT'
    }
    discoveredModels.value = []
    populateModelsFromAccount(acct)
  }
}

function handleOAuthModelsDiscovered(acct: ChatGPTOAuthAccount, models: ChatGPTModelSummary[]): void {
  clearModelFeedback()
  probeError.value = ''
  const names: Record<string, string> = { ...discoveredModelNames.value }
  const ids: string[] = []
  for (const m of models) {
    ids.push(m.id)
    if (m.display_name) names[m.id] = m.display_name
  }
  discoveredModels.value = ids
  discoveredModelNames.value = names
  draftProvider.value.oauth_account_id = acct.id
  if (!draftProvider.value.name.trim()) {
    draftProvider.value.name = acct.label || acct.email || 'ChatGPT'
  }
  if (draftProvider.value.models.length === 0 && models[0]) {
    draftProvider.value.models.push({
      id: models[0].id,
      display_name: models[0].display_name || undefined,
    })
  } else {
    // Keep existing model selections synchronized with refreshed display names.
    draftProvider.value.models = draftProvider.value.models.map((m) => ({
      ...m,
      display_name: names[m.id] || m.display_name,
    }))
  }
}

function selectAllDiscoveredModels(): void {
  clearModelFeedback()
  for (const id of mergedModelOptions.value) {
    if (!isModelChecked(id)) {
      draftProvider.value.models.push({
        id,
        display_name: discoveredModelNames.value[id] || undefined,
      })
    }
  }
}

const hasSavedProviderKey = computed(() => {
  if (editingIndex.value < 0) return false
  const saved = savedSettings.value?.providers?.find(
    (p) => p.id === draftProvider.value.id,
  )
  const hadKey = saved ? Boolean(saved.has_key) : Boolean(draftProvider.value.has_key)
  if (!hadKey) return false
  const prevEndpoint = (saved?.endpoint || draftProvider.value.endpoint).trim()
  const entered = draftProvider.value.endpoint.trim()
  return (
    entered === prevEndpoint || endpointAnalysis.value.normalized === prevEndpoint
  )
})

const mergedModelOptions = computed(() => {
  const seen = new Set<string>()
  const out: string[] = []
  for (const m of draftProvider.value.models) {
    if (!seen.has(m.id)) {
      seen.add(m.id)
      out.push(m.id)
    }
  }
  for (const id of discoveredModels.value) {
    if (!seen.has(id)) {
      seen.add(id)
      out.push(id)
    }
  }
  return out
})

const passwordIssue = computed(() => passwordValidationError(next.value, props.session.password_minimum))

const passwordMatchState = computed<'empty' | 'match' | 'mismatch'>(() => {
  if (!confirmPassword.value) return 'empty'
  return next.value === confirmPassword.value ? 'match' : 'mismatch'
})

function clearModelFeedback(): void {
  modelError.value = ''
  modelNotice.value = ''
}

function clearPasswordFeedback(): void {
  passwordError.value = ''
  passwordNotice.value = ''
}

function resetPasswordVisibility(): void {
  showApiKey.value = false
  showCurrentPassword.value = false
  showNewPassword.value = false
  showConfirmPassword.value = false
}

function emitCloseOnce(): void {
  if (closeEmitted) return
  closeEmitted = true
  emit('close')
}

function closeDialogSilently(): void {
  if (dialog.value?.open) {
    suppressedCloses += 1
    dialog.value.close()
  }
}

function handleNativeClose(): void {
  if (suppressedCloses > 0) {
    suppressedCloses -= 1
    return
  }
  emitCloseOnce()
}

function cancelDiscard(): void {
  confirmDiscard.value = false
  pendingLeave = null
}

function forceClose(): void {
  const afterLeave = pendingLeave
  pendingLeave = null
  confirmDiscard.value = false
  confirmDeleteProvider.value = false
  resetPasswordVisibility()
  current.value = ''
  next.value = ''
  confirmPassword.value = ''
  if (dialog.value?.open) {
    closeDialogSilently()
    queueMicrotask(() => {
      if (afterLeave) afterLeave()
      else emitCloseOnce()
    })
  } else {
    if (afterLeave) afterLeave()
    else emitCloseOnce()
  }
}

function requestLeave(afterLeave?: () => void): void {
  if (anyBusy.value) return
  if (hasUnsavedChanges.value) {
    pendingLeave = afterLeave ?? null
    confirmDiscard.value = true
    if (mobile.value && mobileSubpage.value) {
      if (main.value) main.value.scrollTop = 0
      void nextTick(() => continueEditingButton.value?.focus())
    }
    return
  }
  pendingLeave = afterLeave ?? null
  forceClose()
}

function requestClose(): void {
  requestLeave()
}

function handlePageBack(): void {
  if (anyBusy.value) return
  if (!props.setupModel && mobileSubpage.value) {
    cancelDiscard()
    if (activeTab.value === 'model' && modelPage.value === 'edit-provider') cancelProviderEdit()
    else if (activeTab.value === 'mcp') mcpTab.value?.cancelEdit()
    else if (activeTab.value === 'skills') skillTab.value?.cancelEdit()
    else if (activeTab.value === 'vault') vaultTab.value?.closeForm()
    return
  }
  requestClose()
}

function handleCancel(event: Event): void {
  event.preventDefault()
  requestClose()
}

function handleDialogClick(event: MouseEvent): void {
  if (event.target === dialog.value) {
    requestClose()
  }
}

function receive(data: Pick<SettingsResponse, 'settings' | 'session' | 'notice' | 'auto_start_supported' | 'remote_access' | 'remote_access_error' | 'chatgpt_oauth'>): void {
  savedSettings.value = data.settings
  if (data.chatgpt_oauth !== undefined) {
    chatGPTOAuth.value = data.chatgpt_oauth
    emit('oauthState', data.chatgpt_oauth)
  }
  if (data.remote_access) {
    remoteAccess.value = data.remote_access
    remoteAccessError.value = data.remote_access_error ?? ''
  }
  settingsNotice.value = data.notice ?? ''
  if (data.auto_start_supported !== undefined) autoStartSupported.value = data.auto_start_supported
  const extracted = extractProvidersFromSettings(data.settings)
  providers.value = extracted
  mcpServers.value = (data.settings.mcp_servers ?? []).map((srv) => ({
    ...srv,
    args: [...(srv.args ?? [])],
    env: srv.env ? { ...srv.env } : undefined,
    headers: srv.headers ? { ...srv.headers } : undefined,
  }))
  defaultProviderId.value = data.settings.default_provider_id ?? ''
  defaultModelId.value = data.settings.default_model_id ?? ''
  useDefaultForUnspecified.value = data.settings.use_default_for_unspecified ?? true
  backupModel.value = backupValue(data.settings)
}

const { themePreference, setThemePreference } = useTheme()

function handleThemeChange(value: string): void {
  setThemePreference(value as ThemePreference)
}

async function changeSystemSetting(option: typeof systemToggles.value[number], event: Event): Promise<void> {
  const input = event.currentTarget as HTMLInputElement
  const enabled = input.checked
  const settings = savedSettings.value
  input.checked = settings?.[option.key] ?? option.defaultValue
  if (!settings || anyBusy.value) return
  systemBusy.value = true
  systemError.value = ''
  try {
    const res = await saveAppSettings({ ...settings, [option.key]: enabled })
    Object.assign(settings, res.settings)
    emit('session', res.session)
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else systemError.value = formatErrorMessage(err)
  } finally {
    systemBusy.value = false
  }
}

async function persistUpdatePreferences(
  prefs: {
    update_auto_check: boolean
    update_auto_download: boolean
    update_channel: UpdateChannel
    update_mirror_url: string
  },
  noticeText: string,
): Promise<void> {
  if (!savedSettings.value || updatePrefsBusy.value) return
  updatePrefsBusy.value = true
  updatePrefsError.value = ''
  updatePrefsNotice.value = ''
  try {
    const res = await saveAppSettings({
      ...savedSettings.value,
      ...prefs,
    })
    receive(res)
    emit('session', res.session)
    updateDirty.value = false
    updatePrefsNotice.value = noticeText
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else updatePrefsError.value = formatErrorMessage(err)
  } finally {
    updatePrefsBusy.value = false
  }
}

async function persistRemoteAccessConfig(
  access: RemoteAccessConfig,
  tailscale: TailscaleConfig | undefined,
  noticeText: string,
): Promise<void> {
  if (!savedSettings.value || remotePrefsBusy.value) return
  remotePrefsBusy.value = true
  remotePrefsError.value = ''
  remotePrefsNotice.value = ''
  try {
    const res = await saveAppSettings({
      ...savedSettings.value,
      remote_access: access,
      tailscale,
    })
    receive(res)
    emit('session', res.session)
    remoteDirty.value = false
    remotePrefsNotice.value = noticeText
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else remotePrefsError.value = formatErrorMessage(err)
  } finally {
    remotePrefsBusy.value = false
  }
}

async function persistMCPServers(nextServers: MCPServer[], noticeText: string): Promise<void> {
  if (!savedSettings.value || mcpBusy.value) return
  mcpBusy.value = true
  mcpError.value = ''
  mcpNotice.value = ''
  try {
    const res = await saveAppSettings({
      ...savedSettings.value,
      mcp_servers: nextServers,
    })
    receive(res)
    emit('session', res.session)
    mcpNotice.value = noticeText
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else mcpError.value = formatErrorMessage(err)
  } finally {
    mcpBusy.value = false
  }
}

async function load(): Promise<void> {
  if (loading.value) return
  loading.value = true
  loadError.value = ''
  try {
    const res = await getAppSettings()
    receive(res)
    if (props.setupModel) {
      if (res.session.chat) {
        emit('session', res.session)
        forceClose()
      } else {
        openCreateProvider()
      }
    }
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else loadError.value = formatErrorMessage(err)
  } finally {
    loading.value = false
  }
}

function openCreateProvider(): void {
  clearModelFeedback()
  probeError.value = ''
  probeResult.value = null
  discoveredModels.value = []
  discoveredModelNames.value = {}
  editingIndex.value = -1
  draftProvider.value = {
    ...blankProvider(),
    id: makeProviderId(),
  }
  customModelDraft.value = ''
  providerContextDraft.value = ''
  showApiKey.value = false
  draftBaseline.value = snapshotDraft()
  modelPage.value = 'edit-provider'
}

function openEditProvider(idx: number): void {
  const source = providers.value[idx]
  if (!source) return
  clearModelFeedback()
  probeError.value = ''
  probeResult.value = null
  discoveredModels.value = []
  discoveredModelNames.value = {}
  for (const m of source.models) {
    if (m.display_name) discoveredModelNames.value[m.id] = m.display_name
  }
  editingIndex.value = idx
  draftProvider.value = cloneProvider(source)
  if (normalizeAuthType(source.auth_type) === 'chatgpt_oauth') {
    const acct = providerOAuthAccount(source)
    populateModelsFromAccount(acct)
  }
  customModelDraft.value = ''
  providerContextDraft.value = source.models[0]?.context_tokens || ''
  showApiKey.value = false
  draftBaseline.value = snapshotDraft()
  modelPage.value = 'edit-provider'
}

function cancelProviderEdit(): void {
  clearModelFeedback()
  probeError.value = ''
  probeResult.value = null
  draftBaseline.value = null
  modelPage.value = 'list'
}

function applySuggestedEndpoint(): void {
  if (!endpointAnalysis.value.suggestedEndpoint) return
  draftProvider.value.endpoint = endpointAnalysis.value.suggestedEndpoint
  clearModelFeedback()
}

function normalizedContextTokens(): number {
  return typeof providerContextDraft.value === 'number' &&
    Number.isFinite(providerContextDraft.value) &&
    providerContextDraft.value > 0
    ? Math.trunc(providerContextDraft.value)
    : 0
}

function isModelChecked(modelId: string): boolean {
  return draftProvider.value.models.some((m) => m.id === modelId)
}

function toggleDraftModel(modelId: string): void {
  const idx = draftProvider.value.models.findIndex((m) => m.id === modelId)
  if (idx >= 0) {
    draftProvider.value.models.splice(idx, 1)
  } else {
    draftProvider.value.models.push({
      id: modelId,
      display_name: discoveredModelNames.value[modelId] || undefined,
    })
  }
  clearModelFeedback()
}

function addCustomModel(): void {
  const id = customModelDraft.value.trim()
  if (!id) return
  if (!isModelChecked(id)) {
    draftProvider.value.models.push({ id })
  }
  customModelDraft.value = ''
  clearModelFeedback()
  void nextTick(() => customModelInput.value?.focus())
}

async function runProviderProbe(): Promise<void> {
  if (probeBusy.value) return
  probeError.value = ''
  probeResult.value = null
  clearModelFeedback()
  const key = draftProvider.value.api_key?.trim() ?? ''
  if (!key && !hasSavedProviderKey.value) {
    probeError.value = t('settings.errEnterKeyFirst')
    void nextTick(() => apiKeyInput.value?.focus())
    return
  }
  probeBusy.value = true
  try {
    const res = await testModelProvider({
      provider_id: editingIndex.value >= 0 ? draftProvider.value.id : '',
      protocol: normalizeProtocol(draftProvider.value.protocol),
      endpoint: draftProvider.value.endpoint.trim(),
      api_key: key,
    })
    probeResult.value = res
    draftProvider.value.endpoint = res.normalized_endpoint
    discoveredModels.value = res.models
    if (res.models.length > 0 && draftProvider.value.models.length === 0) {
      draftProvider.value.models.push({ id: res.models[0] })
    }
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else probeError.value = formatErrorMessage(err)
  } finally {
    probeBusy.value = false
  }
}

async function persistSettings(
  nextProviders: ModelProvider[],
  nextDefaultProvider: string,
  nextDefaultModel: string,
  nextFallback: boolean,
  noticeText: string,
): Promise<boolean> {
  if (!savedSettings.value) return false
  modelBusy.value = true
  clearModelFeedback()
  try {
    const [backupProvider, backupId] = backupModel.value.split('\0')
    const validBackup = (backupProvider !== nextDefaultProvider || backupId !== nextDefaultModel) &&
      nextProviders.some((p) => p.id === backupProvider && p.models.some((m) => m.id === backupId))
    const res = await saveAppSettings({
      ...savedSettings.value,
      providers: nextProviders.map((prov) => {
        const wireAuth = normalizeWireAuthType(prov.auth_type)
        return {
          id: prov.id,
          name: prov.name,
          ...(wireAuth ? { auth_type: wireAuth, oauth_account_id: prov.oauth_account_id } : {}),
          protocol: normalizeProtocol(prov.protocol),
          endpoint: prov.endpoint,
          api_key: wireAuth === 'chatgpt_oauth' ? '' : prov.api_key,
          models: prov.models,
        }
      }),
      default_provider_id: nextDefaultProvider,
      default_model_id: nextDefaultModel,
      use_default_for_unspecified: nextFallback,
      backup_model: validBackup ? { provider_id: backupProvider, model_id: backupId } : null,
    })
    receive(res)
    emit('session', res.session)
    confirmDiscard.value = false
    modelNotice.value = noticeText
    if (props.setupModel && res.session.chat) forceClose()
    return true
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else modelError.value = formatErrorMessage(err)
    return false
  } finally {
    modelBusy.value = false
  }
}

function backupValue(settings: AppSettings): string {
  const backup = settings.backup_model
  return backup ? `${backup.provider_id}\0${backup.model_id}` : ''
}

watch(backupOptions, (options) => {
  if (!options.some((option) => option.value === backupModel.value)) backupModel.value = ''
})

async function saveDraftProvider(): Promise<void> {
  clearModelFeedback()
  const pendingCustom = customModelDraft.value.trim()
  if (pendingCustom && !isModelChecked(pendingCustom)) {
    draftProvider.value.models.push({ id: pendingCustom })
    customModelDraft.value = ''
  }

  const p = draftProvider.value
  const oauthMode = isDraftChatGPTOAuth.value
  const name = p.name.trim() || (oauthMode
    ? (selectedChatGPTAccount.value?.label || selectedChatGPTAccount.value?.email || 'ChatGPT')
    : (() => {
        try {
          return new URL(p.endpoint.trim()).hostname || t('settings.providerFallbackName')
        } catch {
          return ''
        }
      })())
  if (!name) {
    modelError.value = t('settings.errInvalidProviderOrEndpoint')
    return
  }
  if (oauthMode && !(p.oauth_account_id ?? '').trim()) {
    modelError.value = t('settings.errSelectChatGPTAccount')
    return
  }
  if (p.models.length === 0) {
    modelError.value = oauthMode
      ? t('settings.errSelectDiscoveredModel')
      : t('settings.errSelectModelId')
    return
  }
  const key = oauthMode ? '' : (p.api_key ?? '').trim()
  if (!oauthMode && !key && !hasSavedProviderKey.value) {
    modelError.value = t('settings.errEnterApiKey')
    void nextTick(() => apiKeyInput.value?.focus())
    return
  }

  const prepared: ModelProvider = {
    id: p.id,
    name,
    auth_type: oauthMode ? 'chatgpt_oauth' : 'api_key',
    oauth_account_id: oauthMode ? p.oauth_account_id : '',
    protocol: oauthMode ? 'responses' : normalizeProtocol(p.protocol),
    endpoint: oauthMode ? CHATGPT_RESPONSES_ENDPOINT : p.endpoint.trim(),
    api_key: key,
    models: p.models.map((m) => ({
      id: m.id,
      display_name: discoveredModelNames.value[m.id] || m.display_name || undefined,
      context_tokens: normalizedContextTokens() || m.context_tokens || 0,
      reasoning_effort: '',
      include_encrypted_reasoning: (oauthMode || normalizeProtocol(p.protocol) === 'responses') && m.include_encrypted_reasoning || undefined,
    })),
  }

  const nextList = providers.value.map(cloneProvider)
  if (editingIndex.value >= 0 && editingIndex.value < nextList.length) {
    nextList[editingIndex.value] = prepared
  } else {
    nextList.push(prepared)
  }

  let nextDefProv = defaultProviderId.value
  let nextDefMod = defaultModelId.value
  const defStillValid = nextList.some(
    (prov) => prov.id === nextDefProv && prov.models.some((m) => m.id === nextDefMod),
  )
  if (!defStillValid) {
    nextDefProv = prepared.id
    nextDefMod = prepared.models[0].id
  }

  const ok = await persistSettings(
    nextList,
    nextDefProv,
    nextDefMod,
    useDefaultForUnspecified.value,
    t('settings.providerSaved'),
  )
  if (ok) {
    draftBaseline.value = null
    modelPage.value = 'list'
  }
}

async function confirmRemoveEditingProvider(): Promise<void> {
  confirmDeleteProvider.value = false
  if (editingIndex.value < 0) return
  const removedId = draftProvider.value.id
  const nextList = providers.value.filter((_, i) => i !== editingIndex.value)
  let nextDefProv = defaultProviderId.value
  let nextDefMod = defaultModelId.value
  if (nextDefProv === removedId) {
    nextDefProv = nextList[0]?.id ?? ''
    nextDefMod = nextList[0]?.models[0]?.id ?? ''
  }
  const ok = await persistSettings(
    nextList,
    nextDefProv,
    nextDefMod,
    useDefaultForUnspecified.value,
    t('settings.providerDeleted'),
  )
  if (ok) {
    draftBaseline.value = null
    modelPage.value = 'list'
  }
}

function setAsGlobalDefault(providerId: string, modelId: string): void {
  defaultProviderId.value = providerId
  defaultModelId.value = modelId
  clearModelFeedback()
}

function removeModelFromList(providerIdx: number, modelId: string): void {
  const list = providers.value
  const p = list[providerIdx]
  if (!p) return
  if (p.models.length <= 1) {
    providers.value = list.filter((_, i) => i !== providerIdx)
    if (defaultProviderId.value === p.id) {
      defaultProviderId.value = providers.value[0]?.id ?? ''
      defaultModelId.value = providers.value[0]?.models[0]?.id ?? ''
    }
  } else {
    p.models = p.models.filter((m) => m.id !== modelId)
    if (defaultProviderId.value === p.id && defaultModelId.value === modelId) {
      defaultModelId.value = p.models[0]?.id ?? ''
    }
  }
  clearModelFeedback()
}

async function saveListChanges(): Promise<void> {
  await persistSettings(
    providers.value,
    defaultProviderId.value,
    defaultModelId.value,
    useDefaultForUnspecified.value,
    t('settings.modelSettingsSaved'),
  )
}

function resetListChanges(): void {
  if (!savedSettings.value) return
  clearModelFeedback()
  receive({ settings: savedSettings.value, session: props.session, notice: settingsNotice.value })
}

async function updatePassword(): Promise<void> {
  if (passwordBusy.value) return
  clearPasswordFeedback()
  if (passwordIssue.value) {
    passwordError.value = passwordIssue.value
    return
  }
  if (next.value !== confirmPassword.value) {
    passwordError.value = t('auth.passwordsMismatch')
    return
  }
  passwordBusy.value = true
  try {
    const updatedSession = await changeAdminPassword({
      current_password: current.value,
      new_password: next.value,
      confirm_password: confirmPassword.value,
    })
    emit('session', updatedSession)
    current.value = ''
    next.value = ''
    confirmPassword.value = ''
    resetPasswordVisibility()
    confirmDiscard.value = false
    passwordNotice.value = t('settings.passwordUpdatedNotice')
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else passwordError.value = formatErrorMessage(err)
  } finally {
    passwordBusy.value = false
  }
}

function switchTab(tab: SettingsTab): void {
  activeTab.value = tab
  if (tab === 'vault') vaultTabVisited.value = true
  if (tab === 'remote') remoteTabVisited.value = true
  if (tab === 'update') updateTabVisited.value = true
  if (tab === 'skills') {
    skillsTabVisited.value = true
  }
  if (tab === 'model') {
    draftBaseline.value = null
    modelPage.value = 'list'
  }
}

watch(
  () => Boolean(props.page),
  async (isPage) => {
    if (isPage) {
      closeDialogSilently()
      await nextTick()
      pageContainer.value?.focus({ preventScroll: true })
    } else {
      await nextTick()
      dialog.value?.showModal?.()
      dialog.value?.focus()
    }
  },
)

onMounted(() => {
  if (props.page) {
    pageContainer.value?.focus({ preventScroll: true })
  } else {
    dialog.value?.showModal?.()
    dialog.value?.focus()
  }
  void load()
})

onBeforeUnmount(() => {
  closeDialogSilently()
})

const isSubpage = computed(() => Boolean(props.setupModel || mobileSubpage.value))

defineExpose({ requestLeave, hasUnsavedChanges, isSubpage })
</script>

<template>
  <div class="app-settings-host" :class="{ 'is-page': page }">
    <section
      v-show="page"
      ref="pageContainer"
      class="global-hub"
      :class="{ 'app-settings': page, 'app-settings-page': page, 'app-settings-editing': page && mobileSubpage }"
      aria-labelledby="app-settings-title"
      tabindex="-1"
    />
    <dialog
      v-show="!page"
      ref="dialog"
      class="bot-dialog"
      :class="{ 'app-settings': !page, 'app-settings-editing': !page && mobileSubpage }"
      aria-labelledby="app-settings-title"
      tabindex="-1"
      @click="handleDialogClick"
      @cancel="handleCancel"
      @close="handleNativeClose"
    />

    <Teleport v-if="portalTarget" :to="portalTarget">
      <div class="app-settings-shell">
        <header v-if="page" class="global-hub-head app-settings-page-head">
          <div class="global-hub-title">
            <button
              v-if="setupModel || mobileSubpage || canReturn"
              type="button"
              class="icon-button"
              :aria-label="mobileSubpage && !setupModel ? t('settings.backToSettingsList') : canReturn && !setupModel ? t('app.backToChat') : t('globalFiles.backToList')"
              :disabled="anyBusy"
              @click="handlePageBack"
            >
              <Icon name="back" />
            </button>
            <h2 id="app-settings-title">{{ setupModel ? t('settings.setupModelTitle') : (mobileSubpage?.title ?? t('sidebar.settings')) }}</h2>
          </div>
          <span v-if="hasUnsavedChanges && !mobileSubpage" class="badge settings-dirty-badge">{{ t('settings.dirtyBadge') }}</span>
        </header>
        <div v-else class="section-header modal-header">
          <div class="app-settings-heading modal-title">
            <span class="modal-glyph"><Icon :name="mobileHeader?.icon ?? (setupModel ? 'sparkle' : 'settings')" :size="18" /></span>
            <h2 id="app-settings-title">{{ setupModel ? t('settings.setupModelTitle') : (mobileHeader?.title ?? t('sidebar.settings')) }}</h2>
            <span v-if="hasUnsavedChanges && !mobileSubpage" class="badge settings-dirty-badge">{{ t('settings.dirtyBadge') }}</span>
          </div>
          <button
            type="button"
            class="icon-button"
            :aria-label="t('settings.closeAria')"
            :disabled="anyBusy"
            @click="requestClose"
          >
            <Icon name="close" :size="14" />
          </button>
        </div>

        <div class="app-settings-body">
          <nav v-if="!setupModel && !mobileSubpage" class="app-settings-nav" :aria-label="t('settings.navAria')">
            <button v-for="item in settingsTabs" :key="item.id" type="button" :aria-pressed="activeTab === item.id" :disabled="systemBusy" @click="switchTab(item.id)">
              <Icon :name="item.icon" :size="16" />
              <span class="settings-tab-full">{{ item.name }}</span><span class="settings-tab-short">{{ item.short }}</span>
            </button>
          </nav>
          <div ref="main" class="app-settings-main">
            <div v-if="confirmDiscard && mobileSubpage" class="mobile-settings-discard">
              <p role="alert"><Icon name="info" :size="16" />{{ t('settings.unsavedWarning') }}</p>
              <div>
                <button ref="continueEditingButton" type="button" @click="cancelDiscard">{{ t('skillDraft.continueEditing') }}</button>
                <button type="button" class="warn-button" @click="forceClose">{{ t('skillDraft.discardConfirm') }}</button>
              </div>
            </div>
        <!-- 模型配置主面板 -->
        <section v-show="activeTab === 'model'" class="app-settings-panel" :aria-label="t('settings.tabModels')">
          <div v-if="loading && !savedSettings" class="settings-state-card">
            <p class="muted">{{ t('settings.loadingModels') }}</p>
          </div>

          <div v-else-if="!savedSettings && loadError" class="settings-state-card">
            <p class="error" role="alert">{{ loadError }}</p>
            <button type="button" :disabled="loading" @click="load">
              <Icon name="refresh" :size="13" /> {{ t('vault.reload') }}
            </button>
          </div>

          <!-- 第一页 V3-07：模型列表首页 -->
          <template v-else-if="modelPage === 'list'">
            <p v-if="settingsNotice" class="muted small" role="status">{{ settingsNotice }}</p>
            <div class="settings-panel-head">
              <h3>{{ t('settings.modelListHeading') }}</h3>
              <button
                id="add-provider-btn"
                type="button"
                class="accent settings-compact-btn"
                :disabled="modelBusy"
                @click="openCreateProvider"
              >
                <Icon name="plus" :size="12" /> {{ t('settings.addProviderBtn') }}
              </button>
            </div>

            <div v-if="providers.length === 0" class="provider-empty-card">
              <Icon name="sparkle" :size="20" class="muted" />
              <p>{{ t('settings.noProviders') }}</p>
              <button
                type="button"
                class="accent settings-compact-btn"
                @click="openCreateProvider"
              >
                <Icon name="plus" :size="12" /> {{ t('settings.addFirstProvider') }}
              </button>
            </div>

            <div v-else class="provider-list">
              <div v-for="(p, pIdx) in providers" :key="p.id" class="provider-card">
                <div class="provider-card-head">
                  <Icon name="sparkle" class="provider-mobile-icon" :size="24" />
                  <div class="provider-card-title">
                    <strong>{{ p.name || p.id }}</strong>
                    <span class="provider-proto-label">
                      <template v-if="normalizeAuthType(p.auth_type) === 'chatgpt_oauth'">
                        {{ t('settings.chatgptPlanProto') }}
                      </template>
                      <template v-else>
                        {{ p.protocol === 'responses' ? 'Responses API' : formatProtocolLabel(p.protocol) }}
                      </template>
                    </span>
                    <span
                      v-if="normalizeAuthType(p.auth_type) === 'chatgpt_oauth' && providerOAuthAccount(p)"
                      class="chatgpt-status-pill"
                      :data-status="providerOAuthAccount(p)!.status"
                    >
                      {{ providerOAuthStatusText(p) }}
                    </span>
                  </div>
                  <div class="provider-card-actions">
                    <a
                      v-if="normalizeAuthType(p.auth_type) === 'chatgpt_oauth'"
                      class="chatgpt-usage-link small"
                      :href="chatGPTOAuth?.usage_manage_url || CHATGPT_USAGE_MANAGE_URL"
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      <span>{{ t('chat.manageUsage') }}</span>
                      <Icon name="external" :size="12" />
                    </a>
                    <button
                      type="button"
                      class="text-button"
                      :disabled="modelBusy"
                      @click="openEditProvider(pIdx)"
                    >
                      <Icon name="edit" :size="14" /><span class="settings-tab-full">{{ t('settings.editProviderBtn') }}</span><span class="settings-tab-short">{{ t('common.edit') }}</span>
                    </button>
                  </div>
                </div>

                <div class="provider-model-rows">
                  <div
                    v-for="m in p.models"
                    :key="m.id"
                    class="provider-model-row"
                    :class="{ 'is-default': defaultProviderId === p.id && defaultModelId === m.id }"
                  >
                    <div class="provider-model-id">
                      <span>{{ m.display_name && m.display_name !== m.id ? `${m.display_name} (${m.id})` : m.id }}</span>
                      <span v-if="m.context_tokens" class="provider-ctx-tag">
                        {{ formatContextWindowHint(m.context_tokens).replace(/^(?:约|約|Approx\.)\s*/, '').replace(/\s*(?:tokens|トークン)$/, '') }}
                      </span>
                    </div>
                    <div class="provider-model-ops">
                      <span
                        v-if="defaultProviderId === p.id && defaultModelId === m.id"
                        class="badge provider-default-badge"
                      >
                        {{ t('settings.globalDefaultBadge') }}
                      </span>
                      <button
                        v-else
                        type="button"
                        class="text-button"
                        :disabled="modelBusy"
                        @click="setAsGlobalDefault(p.id, m.id)"
                      >
                        {{ t('settings.setAsDefault') }}
                      </button>
                      <button
                        type="button"
                        class="icon-button"
                        :aria-label="t('settings.deleteModelAria')"
                        :disabled="modelBusy"
                        @click="removeModelFromList(pIdx, m.id)"
                      >
                        <Icon name="delete" :size="13" />
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            </div>

            <div v-if="providers.length > 0" class="settings-toggle-card">
              <div class="settings-toggle-copy">
                <label for="fallback-default-switch" class="settings-toggle-title">
                  {{ t('settings.unspecifiedDefaultToggle') }}
                </label>
              </div>
              <input
                id="fallback-default-switch"
                v-model="useDefaultForUnspecified"
                type="checkbox"
                role="switch"
                class="settings-switch"
                :disabled="modelBusy"
                @change="clearModelFeedback"
              >
            </div>

              <div v-if="providers.length > 0" class="settings-toggle-card settings-backup-model">
              <div class="settings-toggle-copy">
                <label for="backup-model" class="settings-toggle-title">{{ t('settings.backupModelLabel') }}</label>
              </div>
              <DarkSelect
                id="backup-model"
                v-model="backupModel"
                :aria-label="t('settings.backupModelLabel')"
                :options="backupOptions"
                :disabled="modelBusy"
                @change="clearModelFeedback"
              />
            </div>

            <div class="settings-footer">
              <div class="settings-footer-status">
                <p v-if="modelError" class="error small" role="alert">{{ modelError }}</p>
                <p v-else-if="modelNotice" class="settings-notice small" role="status">
                  <Icon name="check" :size="13" /> {{ modelNotice }}
                </p>
              </div>
              <div class="settings-footer-actions">
                <button
                  v-if="isModelDirty"
                  type="button"
                  :disabled="modelBusy"
                  @click="resetListChanges"
                >
                  {{ t('sysUpdate.revert') }}
                </button>
                <button v-else-if="!page" type="button" :disabled="modelBusy" @click="requestClose">{{ t('common.close') }}</button>
                <button
                  id="save-app-settings"
                  type="button"
                  class="accent"
                  :disabled="modelBusy || !isModelDirty"
                  @click="saveListChanges"
                >
                  {{ modelBusy ? t('vault.saving') : t('bot.form.saveSettings') }}
                </button>
              </div>
            </div>
          </template>

          <!-- 第二页 V3-08：添加 / 编辑提供商子页 -->
          <form v-else class="bot-settings settings-model" autocomplete="off" @submit.prevent="saveDraftProvider">
            <div v-if="!setupModel" class="settings-subpage-head">
              <button
                type="button"
                class="icon-button settings-back-btn"
                :aria-label="t('settings.backToModelListAria')"
                :disabled="anyBusy"
                @click="cancelProviderEdit"
              >
                <Icon name="left" :size="18" />
              </button>
              <h3>{{ editingIndex >= 0 ? t('settings.editProviderNamed', { name: draftProvider.name || t('settings.providerShortFallback') }) : t('settings.addProviderTitle') }}</h3>
            </div>

            <div class="settings-form-columns">
              <section class="modal-card">
                <h4>{{ t('mcp.sectionConnection') }}</h4>
                <div class="modal-card-content">
                  <div class="settings-field">
                    <label>{{ t('settings.authMethodLabel') }}</label>
                    <div class="auth-type-switch" role="group" :aria-label="t('settings.authMethodLabel')">
                      <button
                        type="button"
                        class="preset-chip"
                        :aria-pressed="!isDraftChatGPTOAuth"
                        :disabled="anyBusy"
                        @click="setDraftAuthType('api_key')"
                      >
                        {{ t('settings.authTypeApiKey') }}
                      </button>
                      <button
                        type="button"
                        class="preset-chip"
                        :aria-pressed="isDraftChatGPTOAuth"
                        :disabled="anyBusy"
                        @click="setDraftAuthType('chatgpt_oauth')"
                      >
                        {{ t('settings.authTypeChatGPTOAuth') }}
                      </button>
                    </div>
                  </div>

                  <template v-if="isDraftChatGPTOAuth">
                    <div class="settings-field">
                      <label for="provider-name">{{ setupModel ? t('settings.providerNameOptional') : t('settings.providerName') }}</label>
                      <input
                        id="provider-name"
                        v-model="draftProvider.name"
                        maxlength="80"
                        :placeholder="t('settings.oauthProviderNamePlaceholder')"
                        :disabled="anyBusy"
                        @input="clearModelFeedback"
                      >
                    </div>

                    <div class="settings-field">
                      <span class="muted small">
                        {{ t('settings.officialEndpointPrefix') }}
                        <code>{{ CHATGPT_RESPONSES_ENDPOINT }}</code>
                        ({{ t('chat.usingChatgptPlan') }})
                      </span>
                    </div>

                    <ChatGPTOAuthPanel
                      :state="chatGPTOAuth"
                      :selected-account-id="draftProvider.oauth_account_id ?? ''"
                      :busy="anyBusy"
                      @update:selected-account-id="handleSelectOAuthAccount"
                      @update:state="handleOAuthStateUpdate"
                      @models-discovered="handleOAuthModelsDiscovered"
                      @expired="emit('expired')"
                    />
                  </template>

                  <template v-else>
                  <div class="settings-grid-2">
                    <div class="settings-field">
                      <label for="provider-name">{{ setupModel ? t('settings.providerNameOptional') : t('settings.providerName') }}</label>
                      <input
                        id="provider-name"
                        v-model="draftProvider.name"
                        maxlength="80"
                        :placeholder="t('settings.apiProviderNamePlaceholder')"
                        :disabled="anyBusy"
                        @input="clearModelFeedback"
                      >
                    </div>

                    <div class="settings-field">
                      <label for="model-protocol">{{ t('settings.protocolLabel') }}</label>
                      <DarkSelect
                        id="model-protocol"
                        v-model="draftProvider.protocol"
                        :options="PROTOCOL_OPTIONS"
                        :aria-label="t('settings.protocolLabel')"
                        :disabled="anyBusy"
                        @change="clearModelFeedback"
                      />
                    </div>
                  </div>

                  <div class="settings-field">
                    <label for="model-endpoint">{{ t('settings.endpointLabel') }}</label>
                    <input
                      id="model-endpoint"
                      v-model="draftProvider.endpoint"
                      inputmode="url"
                      maxlength="2048"
                      :placeholder="endpointPlaceholderForProtocol(draftProvider.protocol)"
                      :disabled="anyBusy"
                      required
                      @input="clearModelFeedback"
                    >
                    <div class="settings-field-help">
                      <p v-if="endpointAnalysis.status === 'protocol_mismatch'" class="settings-hint warn">
                        <span>{{ endpointAnalysis.message }}</span>
                        <button type="button" class="text-button settings-inline-action" @click="applySuggestedEndpoint">
                          {{ t('settings.fixEndpointPath') }}
                        </button>
                      </p>
                      <p
                        v-else-if="endpointAnalysis.status === 'invalid' || endpointAnalysis.status === 'unsupported_path'"
                        class="settings-hint warn"
                      >
                        {{ endpointAnalysis.message }}
                      </p>
                      <p v-else-if="endpointAnalysis.status === 'will_normalize'" class="settings-hint accent-hint">
                        {{ endpointAnalysis.message }}
                      </p>
                    </div>
                  </div>

                  <div class="settings-field">
                    <label for="model-key">{{ t('settings.authTypeApiKey') }}</label>
                    <div class="input-with-action">
                      <input
                        id="model-key"
                        ref="apiKeyInput"
                        v-model="draftProvider.api_key"
                        :type="showApiKey ? 'text' : 'password'"
                        maxlength="2048"
                        :placeholder="hasSavedProviderKey ? t('mcp.savedKeepPlaceholder') : t('settings.apiKeyInputPlaceholder')"
                        :disabled="anyBusy"
                        autocomplete="new-password"
                        @input="clearModelFeedback"
                      >
                      <button
                        type="button"
                        class="input-visibility-btn"
                        :aria-label="showApiKey ? t('settings.hideKeyAria') : t('settings.showKeyAria')"
                        @click="showApiKey = !showApiKey"
                      >
                        {{ showApiKey ? t('auth.hide') : t('auth.show') }}
                      </button>
                    </div>
                  </div>
                  <button
                    type="button"
                    class="provider-probe-btn settings-panel-action"
                    :disabled="anyBusy || !draftProvider.endpoint.trim()"
                    @click="runProviderProbe"
                  >
                    <Icon name="refresh" :size="14" />{{ probeBusy ? t('settings.probing') : t('settings.testAndFetchModels') }}
                  </button>
                  </template>
                </div>
              </section>
              <section class="modal-card">
                <h4>{{ t('settings.availableModelsHeading') }}</h4>
                <div class="modal-card-content">
                  <p v-if="probeError" class="error small" role="alert">{{ probeError }}</p>
                  <p v-else-if="probeResult" class="settings-connection-feedback" role="status">
                    <span class="provider-default-badge">{{ t('mcp.connectSuccess') }}</span>
                    <span v-if="probeResult.models.length">{{ t('settings.discoveredModelsCount', { count: probeResult.models.length, ms: probeResult.latency_ms }) }}</span>
                    <span v-else>{{ probeResult.latency_ms }} ms</span>
                  </p>
                  <div class="settings-field">
                    <div v-if="isDraftChatGPTOAuth && mergedModelOptions.length" class="chatgpt-models-toolbar">
                      <span class="muted small">{{ t('settings.chatgptAccountModelsHint') }}</span>
                      <button type="button" class="text-button" :disabled="anyBusy" @click="selectAllDiscoveredModels">
                        {{ t('settings.selectAll') }}
                      </button>
                    </div>
                    <div v-if="mergedModelOptions.length" class="provider-check-grid">
                      <label v-for="id in mergedModelOptions" :key="id" class="provider-check-pill">
                        <input
                          type="checkbox"
                          :checked="isModelChecked(id)"
                          :disabled="anyBusy"
                          @change="toggleDraftModel(id)"
                        >
                        <span>{{ modelCheckboxLabel(id) }}</span>
                      </label>
                    </div>
                    <p v-else-if="isDraftChatGPTOAuth" class="muted small">
                      {{ t('settings.chatgptSyncModelsFirst') }}
                    </p>
                    <div v-if="!isDraftChatGPTOAuth" class="provider-add-model-row">
                      <input
                        id="model-name"
                        :aria-label="t('settings.modelIdLabel')"
                        ref="customModelInput"
                        v-model="customModelDraft"
                        maxlength="256"
                        :placeholder="t('settings.modelIdPlaceholder')"
                        :disabled="anyBusy"
                        @keydown.enter.prevent="addCustomModel"
                      >
                      <button type="button" :disabled="anyBusy || !customModelDraft.trim()" @click="addCustomModel">
                        <Icon name="plus" :size="12" /> {{ t('memory.addBtn') }}
                      </button>
                    </div>
                  </div>

                  <div class="settings-model-advanced">
                    <div class="settings-field">
                      <div class="settings-label-row">
                        <label for="model-window">{{ t('settings.contextWindowLabel') }}</label>
                        <span class="muted small">{{ formatContextWindowHint(normalizedContextTokens()) }}</span>
                      </div>
                      <input
                        id="model-window"
                        v-model.number="providerContextDraft"
                        type="number"
                        min="16384"
                        max="1048576"
                        :placeholder="t('settings.contextWindowPlaceholder')"
                        :disabled="anyBusy"
                      >
                      <div class="context-presets">
                        <button
                          v-for="preset in CONTEXT_TOKEN_PRESETS"
                          :key="preset.value"
                          type="button"
                          class="preset-chip"
                          :aria-pressed="normalizedContextTokens() === preset.value"
                          @click="providerContextDraft = preset.value"
                        >
                          {{ preset.label }}
                        </button>
                        <button
                          v-if="normalizedContextTokens()"
                          type="button"
                          class="preset-chip quiet"
                          @click="providerContextDraft = ''"
                        >
                          {{ t('settings.reset') }}
                        </button>
                      </div>
                    </div>
                  </div>
                </div>
              </section>
            </div>
            <div class="settings-footer">
              <div class="settings-footer-status">
                <p v-if="modelError" class="error small" role="alert">{{ modelError }}</p>
              </div>
              <div class="settings-footer-actions">
                <button
                  v-if="editingIndex >= 0"
                  type="button"
                  class="settings-danger-action"
                  :disabled="anyBusy"
                  @click="confirmDeleteProvider = true"
                >
                  <Icon name="delete" :size="15" />{{ t('settings.deleteProvider') }}
                </button>
                <button type="button" :disabled="anyBusy" @click="setupModel ? requestClose() : cancelProviderEdit()">{{ t('common.cancel') }}</button>
                <button id="save-provider-btn" type="submit" class="accent" :disabled="anyBusy">
                  {{ modelBusy ? t('vault.saving') : setupModel ? t('settings.saveAndContinue') : t('settings.saveProvider') }}
                </button>
              </div>
            </div>
          </form>
        </section>

        <!-- MCP 服务 -->
        <section v-show="activeTab === 'mcp'" class="app-settings-panel" :aria-label="t('mcp.title')">
          <div v-if="loading && !savedSettings" class="settings-state-card">
            <p class="muted">{{ t('settings.loadingMcp') }}</p>
          </div>
          <template v-else-if="savedSettings">
            <p v-if="mcpError" class="error small" role="alert">{{ mcpError }}</p>
            <p v-else-if="mcpNotice" class="settings-notice small" role="status">
              <Icon name="check" :size="13" /> {{ mcpNotice }}
            </p>
            <MCPSettingsTab
              ref="mcpTab"
              :servers="mcpServers"
              :saved-servers="savedSettings.mcp_servers ?? []"
              :busy="mcpBusy"
              :page="Boolean(page)"
              @close="requestClose"
              @subpage="childTitles.mcp = $event"
              @persist="persistMCPServers"
              @dirty-change="mcpDirty = $event"
            />
          </template>
        </section>

        <!-- Skill 技能 -->
        <section v-show="activeTab === 'skills'" class="app-settings-panel" :aria-label="t('bot.ext.skills')">
          <SkillSettingsTab
            v-if="skillsTabVisited"
            ref="skillTab"
            :page="Boolean(page)"
            :draft-refresh="skillDraftRefresh"
            :limits="props.session.limits"
            @close="requestClose"
            @subpage="childTitles.skills = $event"
            @dirty-change="skillDirty = $event"
            @skill-draft="emit('skillDraft', $event)"
          />
        </section>

        <section v-show="activeTab === 'vault'" class="app-settings-panel" :aria-label="t('settings.tabVault')">
          <PasswordVaultTab
            v-if="vaultTabVisited"
            ref="vaultTab"
            :page="Boolean(page)"
            @close="requestClose"
            @subpage="childTitles.vault = $event"
            @dirty-change="vaultDirty = $event"
            @busy-change="vaultBusy = $event"
            @expired="emit('expired')"
          />
        </section>

        <section v-show="activeTab === 'remote'" class="app-settings-panel" :aria-label="t('tailscale.title')">
          <TailscaleSettingsTab
            v-if="remoteTabVisited && savedSettings"
            :saved-settings="savedSettings"
            :access="remoteAccess"
            :access-error="remoteAccessError"
            :busy="remotePrefsBusy"
            :save-notice="remotePrefsNotice"
            :save-error="remotePrefsError"
            :page="Boolean(page)"
            @close="requestClose"
            @persist="persistRemoteAccessConfig"
            @dirty-change="remoteDirty = $event"
            @busy-change="remoteBusy = $event"
            @expired="emit('expired')"
          />
        </section>

        <section v-show="activeTab === 'system'" class="app-settings-panel" :aria-label="t('settings.tabSystem')" :aria-busy="systemBusy">
          <div class="settings-panel-head"><h3>{{ t('settings.tabSystem') }}</h3></div>
          <div class="settings-toggle-card settings-theme-card">
            <div class="settings-toggle-copy">
              <label for="system-theme" class="settings-toggle-title">{{ t('settings.appearanceLabel') }}</label>
              <p class="muted small">{{ t('settings.appearanceDesc') }}</p>
            </div>
            <DarkSelect
              id="system-theme"
              :model-value="themePreference"
              :options="[...themeOptions]"
              :aria-label="t('settings.appearanceLabel')"
              variant="compact"
              align="right"
              @change="handleThemeChange"
            />
          </div>
          <div class="settings-toggle-card settings-theme-card">
            <div class="settings-toggle-copy">
              <label for="system-locale" class="settings-toggle-title">{{ t('locale.label') }}</label>
              <p class="muted small">{{ t('settings.localeDesc') }}</p>
            </div>
            <DarkSelect
              id="system-locale"
              :model-value="locale"
              :options="[...localeOptions]"
              :aria-label="t('locale.label')"
              variant="compact"
              align="right"
              @change="handleLocaleChange"
            />
          </div>
          <div v-if="!savedSettings" class="settings-state-card">
            <p v-if="loading" class="muted" role="status">{{ t('settings.loadingSystem') }}</p>
            <template v-else-if="loadError">
              <p class="error" role="alert">{{ loadError }}</p>
              <button type="button" @click="load">{{ t('task.retry') }}</button>
            </template>
          </div>
          <template v-else>
            <div v-for="option in systemToggles" :key="option.key" class="settings-toggle-card">
              <div class="settings-toggle-copy">
                <label :for="`system-${option.key}`" class="settings-toggle-title">{{ option.label }}</label>
                <p :id="`system-${option.key}-description`" class="muted small">
                  {{ option.key === 'auto_start' && !autoStartSupported ? t('settings.toggle.autoStartUnsupported') : option.description }}
                </p>
              </div>
              <input
                :id="`system-${option.key}`"
                type="checkbox"
                role="switch"
                class="settings-switch"
                :aria-describedby="`system-${option.key}-description`"
                :checked="savedSettings[option.key] ?? option.defaultValue"
                :disabled="anyBusy || (option.key === 'auto_start' && !autoStartSupported)"
                @change="changeSystemSetting(option, $event)"
              >
            </div>
            <p v-if="systemError" class="error small" role="alert">{{ systemError }}</p>
            <div v-if="savedSettings.system_log_enabled">
              <a class="text-button" href="/api/settings/system-log" download="botora.log">
                <Icon name="download" :size="14" /> {{ t('settings.downloadSystemLog') }}
              </a>
            </div>
          </template>
        </section>

        <section v-show="activeTab === 'update'" class="app-settings-panel" :aria-label="t('sysUpdate.title')">
          <SystemUpdateTab
            v-if="updateTabVisited && savedSettings"
            :saved-settings="savedSettings"
            :external-status="updateStatus"
            :busy="updatePrefsBusy"
            :prefs-notice="updatePrefsNotice"
            :prefs-error="updatePrefsError"
            :page="Boolean(page)"
            @close="requestClose"
            @persist="persistUpdatePreferences"
            @dirty-change="updateDirty = $event"
            @busy-change="updateBusy = $event"
            @status="emit('updateStatus', $event)"
            @restarting="emit('restarting', $event)"
            @expired="emit('expired')"
          />
        </section>

        <!-- 管理员密码 -->
        <section v-show="activeTab === 'password'" class="app-settings-panel" :aria-label="t('auth.adminPassword')">
          <div class="settings-panel-head">
            <h3>{{ page ? t('settings.updateAdminPasswordHeading') : (mobile ? t('auth.adminPassword') : t('settings.updateAdminPasswordHeading')) }}</h3>
          </div>

          <form class="bot-settings password-settings" autocomplete="off" @submit.prevent="updatePassword">
            <section class="modal-card password-validation">
              <h4>{{ t('settings.passwordValidationHeading') }}</h4>
              <div class="modal-card-content settings-fields">
                <div class="settings-field">
                  <label for="current-password">{{ t('settings.currentPasswordLabel') }}</label>
                  <div class="input-with-action">
                    <input
                      id="current-password"
                      v-model="current"
                      :type="showCurrentPassword ? 'text' : 'password'"
                      autocomplete="current-password"
                      :placeholder="t('settings.currentPasswordPlaceholder')"
                      required
                      :disabled="passwordBusy"
                      @input="clearPasswordFeedback"
                    >
                    <button
                      type="button"
                      class="input-visibility-btn"
                      @click="showCurrentPassword = !showCurrentPassword"
                    >
                      {{ showCurrentPassword ? t('auth.hide') : t('auth.show') }}
                    </button>
                  </div>
                </div>

                <div class="password-fields">
                  <div class="settings-field">
                    <label for="next-password">{{ t('auth.newPassword') }}</label>
                    <div class="input-with-action">
                      <input
                        id="next-password"
                        v-model="next"
                        :type="showNewPassword ? 'text' : 'password'"
                        autocomplete="new-password"
                        :placeholder="t('auth.newPasswordPlaceholder')"
                        aria-describedby="next-password-requirements"
                        required
                        :disabled="passwordBusy"
                        @input="clearPasswordFeedback"
                      >
                      <button
                        type="button"
                        class="input-visibility-btn"
                        @click="showNewPassword = !showNewPassword"
                      >
                        {{ showNewPassword ? t('auth.hide') : t('auth.show') }}
                      </button>
                    </div>
                    <p id="next-password-requirements" class="small password-requirements" :data-ok="next ? !passwordIssue : undefined">
                      {{ next ? (passwordIssue || t('auth.passwordMatchesPolicy')) : describePasswordPolicy(session.password_minimum) }}
                    </p>
                  </div>

                  <div class="settings-field">
                    <div class="settings-label-row">
                      <label for="confirm-next-password">{{ t('auth.confirmNewPassword') }}</label>
                      <span
                        v-if="passwordMatchState !== 'empty'"
                        class="settings-key-status"
                        :data-tone="passwordMatchState === 'match' ? 'ok' : 'warn'"
                      >
                        {{ passwordMatchState === 'match' ? t('auth.passwordsMatch') : t('auth.passwordsMismatch') }}
                      </span>
                    </div>
                    <div class="input-with-action">
                      <input
                        id="confirm-next-password"
                        v-model="confirmPassword"
                        :type="showConfirmPassword ? 'text' : 'password'"
                          autocomplete="new-password"
                          :placeholder="t('auth.confirmPasswordPlaceholder')"
                        required
                        :disabled="passwordBusy"
                        @input="clearPasswordFeedback"
                      >
                      <button
                        type="button"
                        class="input-visibility-btn"
                        @click="showConfirmPassword = !showConfirmPassword"
                      >
                        {{ showConfirmPassword ? t('auth.hide') : t('auth.show') }}
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            </section>

            <div class="settings-footer">
              <div class="settings-footer-status">
                <p v-if="passwordError" class="error small" role="alert">{{ passwordError }}</p>
                <p v-else-if="passwordNotice" class="settings-notice small" role="status">
                  <Icon name="check" :size="13" /> {{ passwordNotice }}
                </p>
              </div>
              <div class="settings-footer-actions">
                <button v-if="!page" type="button" :disabled="passwordBusy" @click="requestClose">{{ t('common.close') }}</button>
                <button
                  type="submit"
                  class="accent"
                  :disabled="passwordBusy || !current || Boolean(passwordIssue) || !confirmPassword"
                >
                  {{ passwordBusy ? t('settings.updatingPassword') : t('settings.updatePasswordBtn') }}
                </button>
              </div>
            </div>
          </form>
        </section>
          </div>
        </div>
      </div>
    </Teleport>

    <ConfirmDialog
      v-if="confirmDiscard && !mobileSubpage"
      :title="t('settings.discardTitle')"
      :text="t('settings.discardText')"
      :confirm="t('skillDraft.discardConfirm')"
      :cancel="t('skillDraft.continueEditing')"
      icon="info"
      @confirm="forceClose"
      @close="cancelDiscard"
    />
    <ConfirmDialog
      v-if="confirmDeleteProvider"
      :title="t('settings.deleteProvider')"
      :text="t('settings.deleteProviderText', { name: draftProvider.name || t('settings.thisProviderFallback') })"
      :confirm="t('settings.deleteProvider')"
      icon="sparkle"
      @confirm="confirmRemoveEditingProvider"
      @close="confirmDeleteProvider = false"
    />
  </div>
</template>
