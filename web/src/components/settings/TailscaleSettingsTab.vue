<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { getTailscaleStatus, logoutTailscaleTSNet } from '@/api'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import {
  ApiError,
  type AppSettings,
  type RemoteAccessConfig,
  type TailscaleConfig,
  type TailscaleMode,
  type TailscaleStatus,
} from '@/types'
import { copyTextToClipboard } from '@/utils/clipboard'
import { formatErrorMessage } from '@/utils/format'

const props = withDefaults(
  defineProps<{
    savedSettings: AppSettings
    access?: RemoteAccessConfig
    accessError?: string
    busy?: boolean
    saveNotice?: string
    saveError?: string
    page?: boolean
  }>(),
  {
    busy: false,
    saveNotice: '',
    saveError: '',
    page: false,
  },
)

const emit = defineEmits<{
  close: []
  persist: [access: RemoteAccessConfig, tailscale: TailscaleConfig | undefined, notice: string]
  dirtyChange: [dirty: boolean]
  busyChange: [busy: boolean]
  expired: []
}>()

const { t } = useLocale()

const HOSTNAME_RE = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/

const modeOptions = computed<{
  id: TailscaleMode
  title: string
  subtitle: string
}[]>(() => [
  {
    id: 'off',
    title: t('tailscale.mode.offTitle'),
    subtitle: t('tailscale.mode.offSub'),
  },
  {
    id: 'client',
    title: t('tailscale.mode.clientTitle'),
    subtitle: t('tailscale.mode.clientSub'),
  },
  {
    id: 'tsnet',
    title: t('tailscale.mode.tsnetTitle'),
    subtitle: t('tailscale.mode.tsnetSub'),
  },
])

const status = ref<TailscaleStatus | null>(null)
const loadingStatus = ref(false)
const actionBusy = ref(false)
const feedbackError = ref('')
const feedbackNotice = ref('')
const copiedTarget = ref('')
const confirmLogout = ref(false)

const localOnly = ref(true)
const requireHTTPS = ref(false)
const listen = ref('')
const originsInput = ref('')
const mode = ref<TailscaleMode>('off')
const clientDirect = ref(true)
const clientServe = ref(false)
const clientPortInput = ref('')
const servePortInput = ref('443')
const hostname = ref('botora')
const authKey = ref('')
const clearAuthKey = ref(false)
const showAuthKey = ref(false)
const controlUrl = ref('')
const tsnetHttp = ref(true)
const tsnetHttps = ref(false)

let pollTimer: number | null = null
let copyResetTimer: number | null = null

function savedAccess(settings: AppSettings): RemoteAccessConfig {
  return settings.remote_access ?? props.access ?? {
    local_only: false,
    require_https: false,
  }
}

function syncFromSettings(settings: AppSettings): void {
  const access = savedAccess(settings)
  localOnly.value = access.local_only
  requireHTTPS.value = access.require_https
  listen.value = access.listen ?? ''
  originsInput.value = (access.origins ?? []).join('\n')
  const ts = settings.tailscale
  const m = ts?.mode
  mode.value = m === 'client' || m === 'tsnet' ? m : 'off'
  clientDirect.value = ts?.client_direct ?? true
  clientServe.value = ts?.client_serve ?? false
  clientPortInput.value = ts?.client_port ? String(ts.client_port) : ''
  servePortInput.value = ts?.serve_port ? String(ts.serve_port) : '443'
  hostname.value = ts?.hostname || 'botora'
  authKey.value = ''
  clearAuthKey.value = false
  showAuthKey.value = false
  controlUrl.value = ts?.control_url ?? ''
  tsnetHttp.value = ts?.tsnet_http ?? true
  tsnetHttps.value = ts?.tsnet_https ?? false
}

syncFromSettings(props.savedSettings)

watch(
  () => props.savedSettings,
  (next) => {
    syncFromSettings(next)
    void refreshStatus()
  },
)

const isConfigManaged = computed(() => Boolean(status.value?.config_managed))
const hasSavedAuthKey = computed(() => Boolean(props.savedSettings.tailscale?.has_auth_key))
const anyBusy = computed(() => Boolean(props.busy || actionBusy.value))

watch(anyBusy, (val) => emit('busyChange', val))

function parsePort(raw: string, fallback = 0): number | null {
  const trimmed = raw.trim()
  if (!trimmed) return fallback
  if (!/^\d+$/.test(trimmed)) return null
  const n = Number(trimmed)
  if (!Number.isInteger(n) || n < 1 || n > 65535) return null
  return n
}

const isDirty = computed(() => {
  const access = savedAccess(props.savedSettings)
  if (localOnly.value !== access.local_only || requireHTTPS.value !== access.require_https ||
      listen.value.trim() !== (access.listen ?? '') || originsInput.value.trim() !== (access.origins ?? []).join('\n')) {
    return true
  }
  if (localOnly.value || isConfigManaged.value) return false
  const saved = props.savedSettings.tailscale
  const baseMode: TailscaleMode = saved?.mode === 'client' || saved?.mode === 'tsnet' ? saved.mode : 'off'
  if (mode.value !== baseMode) return true
  if (mode.value === 'client') {
    if (clientDirect.value !== (saved?.client_direct ?? true)) return true
    if (clientServe.value !== (saved?.client_serve ?? false)) return true
    const cp = parsePort(clientPortInput.value, 0)
    if (cp === null || cp !== (saved?.client_port ?? 0)) return true
    const sp = parsePort(servePortInput.value, 443)
    if (sp === null || sp !== (saved?.serve_port || 443)) return true
  }
  if (mode.value === 'tsnet') {
    const cleanHost = hostname.value.trim().toLowerCase() || 'botora'
    if (cleanHost !== (saved?.hostname || 'botora')) return true
    if (Boolean(authKey.value.trim()) || clearAuthKey.value) return true
    if (controlUrl.value.trim() !== (saved?.control_url ?? '')) return true
    if (tsnetHttp.value !== (saved?.tsnet_http ?? true)) return true
    if (tsnetHttps.value !== (saved?.tsnet_https ?? false)) return true
  }
  return false
})

watch(isDirty, (dirty) => emit('dirtyChange', dirty), { immediate: true })

const statusBadge = computed(() => {
  switch (status.value?.state) {
    case 'running':
      return { label: t('tailscale.state.running'), tone: 'ok' as const }
    case 'needs_login':
      return { label: t('tailscale.state.needsLogin'), tone: 'warn' as const }
    case 'needs_approval':
      return { label: t('tailscale.state.needsApproval'), tone: 'warn' as const }
    case 'starting':
      return { label: t('tailscale.state.starting'), tone: 'info' as const }
    case 'unavailable':
      return { label: t('tailscale.state.notReady'), tone: 'warn' as const }
    case 'error':
      return { label: t('tailscale.state.error'), tone: 'warn' as const }
    default:
      return { label: t('tailscale.state.disabled'), tone: 'muted' as const }
  }
})

function clearFeedback(): void {
  feedbackError.value = ''
  feedbackNotice.value = ''
}

function schedulePolling(next: TailscaleStatus): void {
  if (pollTimer !== null) {
    window.clearTimeout(pollTimer)
    pollTimer = null
  }
  if (next.state === 'starting' || next.state === 'needs_login' || next.state === 'needs_approval') {
    pollTimer = window.setTimeout(() => {
      void refreshStatus()
    }, 3500)
  }
}

async function refreshStatus(): Promise<void> {
  if (loadingStatus.value) return
  loadingStatus.value = true
  try {
    const res = await getTailscaleStatus()
    status.value = res
    schedulePolling(res)
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else feedbackError.value = formatErrorMessage(err)
  } finally {
    loadingStatus.value = false
  }
}

async function copyText(key: string, text: string): Promise<void> {
  feedbackError.value = ''
  if (!(await copyTextToClipboard(text))) {
    copiedTarget.value = ''
    feedbackError.value = t('tailscale.copyFailedManual')
    return
  }
  copiedTarget.value = key
  if (copyResetTimer !== null) window.clearTimeout(copyResetTimer)
  copyResetTimer = window.setTimeout(() => {
    copiedTarget.value = ''
  }, 1800)
}

function saveChanges(): void {
  if (anyBusy.value) return
  clearFeedback()

  const access: RemoteAccessConfig = localOnly.value
    ? { ...savedAccess(props.savedSettings), local_only: true, require_https: requireHTTPS.value }
    : {
        local_only: false,
        require_https: requireHTTPS.value,
        listen: listen.value.trim(),
        origins: originsInput.value.split(/\r?\n/).map((line) => line.trim()).filter(Boolean),
      }
  const notice = t('tailscale.savedApplied')
  if (localOnly.value || isConfigManaged.value) {
    emit('persist', access, undefined, notice)
    return
  }
  const payload: TailscaleConfig = { mode: mode.value }
  if (mode.value === 'client') {
    if (!clientDirect.value && !clientServe.value) {
      feedbackError.value = t('tailscale.errClientNeedOption')
      return
    }
    const cPort = parsePort(clientPortInput.value, 0)
    if (cPort === null) {
      feedbackError.value = t('tailscale.errDirectPort')
      return
    }
    const sPort = parsePort(servePortInput.value, 443)
    if (sPort === null) {
      feedbackError.value = t('tailscale.errServePort')
      return
    }
    payload.client_direct = clientDirect.value
    payload.client_serve = clientServe.value
    payload.client_port = cPort
    payload.serve_port = sPort
  } else if (mode.value === 'tsnet') {
    const cleanHost = hostname.value.trim().toLowerCase() || 'botora'
    if (!HOSTNAME_RE.test(cleanHost)) {
      feedbackError.value = t('tailscale.errHostname')
      return
    }
    if (!tsnetHttp.value && !tsnetHttps.value) {
      feedbackError.value = t('tailscale.errTsnetNeedScheme')
      return
    }
    const trimmedControl = controlUrl.value.trim()
    if (trimmedControl && !trimmedControl.startsWith('https://') && !trimmedControl.startsWith('http://')) {
      feedbackError.value = t('tailscale.errControlUrl')
      return
    }
    payload.hostname = cleanHost
    if (clearAuthKey.value) {
      payload.clear_auth_key = true
    } else if (authKey.value.trim()) {
      payload.auth_key = authKey.value.trim()
    }
    payload.control_url = trimmedControl
    payload.tsnet_http = tsnetHttp.value
    payload.tsnet_https = tsnetHttps.value
  }

  emit('persist', access, payload, notice)
}

function resetChanges(): void {
  clearFeedback()
  syncFromSettings(props.savedSettings)
}

async function handleLogoutTSNet(): Promise<void> {
  if (anyBusy.value) return
  confirmLogout.value = false
  clearFeedback()
  actionBusy.value = true
  try {
    const res = await logoutTailscaleTSNet()
    status.value = res
    feedbackNotice.value = t('tailscale.loggedOutTsnet')
    schedulePolling(res)
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else feedbackError.value = formatErrorMessage(err)
  } finally {
    actionBusy.value = false
  }
}

onMounted(() => {
  void refreshStatus()
})

onBeforeUnmount(() => {
  if (pollTimer !== null) {
    window.clearTimeout(pollTimer)
    pollTimer = null
  }
  if (copyResetTimer !== null) {
    window.clearTimeout(copyResetTimer)
    copyResetTimer = null
  }
  emit('dirtyChange', false)
})
</script>

<template>
  <div class="tailscale-tab">
    <div class="settings-panel-head">
      <h3>{{ t('tailscale.title') }}</h3>
      <button
        id="refresh-tailscale-btn"
        type="button"
        class="settings-compact-btn"
        :disabled="loadingStatus"
        @click="refreshStatus"
      >
        <Icon name="refresh" :size="13" />
        {{ loadingStatus ? t('tailscale.refreshing') : t('tailscale.refreshStatus') }}
      </button>
    </div>

    <section class="modal-card">
      <h4>{{ t('tailscale.policySection') }}</h4>
      <div class="modal-card-content settings-fields">
        <div class="settings-toggle-card">
          <div class="settings-toggle-copy">
            <label for="remote-local-only" class="settings-toggle-title">{{ t('tailscale.localOnlyTitle') }}</label>
            <p class="muted small">{{ t('tailscale.localOnlyDesc') }}</p>
          </div>
          <input
            id="remote-local-only"
            v-model="localOnly"
            type="checkbox"
            role="switch"
            class="settings-switch"
            :disabled="anyBusy"
            @change="clearFeedback"
          >
        </div>
        <div class="settings-toggle-card">
          <div class="settings-toggle-copy">
            <label for="remote-require-https" class="settings-toggle-title">{{ t('tailscale.requireHttpsTitle') }}</label>
            <p class="muted small">{{ t('tailscale.requireHttpsDesc') }}</p>
          </div>
          <input
            id="remote-require-https"
            v-model="requireHTTPS"
            type="checkbox"
            role="switch"
            class="settings-switch"
            :disabled="anyBusy || localOnly"
            @change="clearFeedback"
          >
        </div>
        <template v-if="!localOnly">
          <div class="settings-field">
            <label for="remote-listen">{{ t('tailscale.listenLabel') }}</label>
            <input
              id="remote-listen"
              v-model="listen"
              type="text"
              placeholder="192.168.1.20:8796"
              aria-describedby="remote-listen-help"
              :disabled="anyBusy || requireHTTPS"
              @input="clearFeedback"
            >
            <p id="remote-listen-help" class="muted small settings-field-help">{{ t('tailscale.listenHelp') }}</p>
          </div>
          <div class="settings-field">
            <label for="remote-origins">{{ t('tailscale.originsLabel') }}</label>
            <textarea
              id="remote-origins"
              v-model="originsInput"
              rows="3"
              spellcheck="false"
              placeholder="http://botora.home:8796"
              aria-describedby="remote-origins-help"
              :disabled="anyBusy"
              @input="clearFeedback"
            />
            <p id="remote-origins-help" class="muted small settings-field-help">{{ t('tailscale.originsHelp') }}</p>
          </div>
        </template>
        <p v-if="accessError" class="error small" role="alert">{{ accessError }}</p>
      </div>
    </section>

    <section class="modal-card">
      <div class="update-status-head">
        <div>
          <h4>{{ t('tailscale.statusHeading') }}</h4>
          <p class="muted small">{{ status?.summary || t('tailscale.statusLoading') }}</p>
        </div>
        <div class="tailscale-badges">
          <span v-if="isConfigManaged" class="badge">{{ t('tailscale.configManagedBadge') }}</span>
          <span
            class="settings-key-status"
            :data-tone="statusBadge.tone === 'ok' ? 'ok' : (statusBadge.tone === 'warn' ? 'warn' : undefined)"
          >
            {{ statusBadge.label }}
          </span>
        </div>
      </div>

      <div class="modal-card-content settings-fields">
        <p v-if="status?.error" class="error small" role="alert">{{ status.error }}</p>

        <div v-if="status?.auth_url" class="tailscale-auth-banner">
          <div class="tailscale-auth-copy">
            <strong>{{ t('tailscale.needsLoginHeading') }}</strong>
            <span class="muted small">{{ t('tailscale.needsLoginDesc') }}</span>
          </div>
          <div class="tailscale-url-actions">
            <a
              class="tailscale-link-btn accent"
              :href="status.auth_url"
              target="_blank"
              rel="noopener noreferrer"
            >
              <Icon name="external" :size="13" /> {{ t('tailscale.openAuthLink') }}
            </a>
            <button
              type="button"
              class="settings-compact-btn"
              @click="copyText('auth_url', status.auth_url)"
            >
              <Icon :name="copiedTarget === 'auth_url' ? 'check' : 'copy'" :size="13" />
              {{ copiedTarget === 'auth_url' ? t('common.copied') : t('common.copy') }}
            </button>
          </div>
        </div>

        <div v-if="status?.access_urls?.length" class="tailscale-endpoints">
          <span class="muted small">{{ t('tailscale.availableUrls') }}</span>
          <div class="tailscale-url-list">
            <div v-for="url in status.access_urls" :key="url" class="tailscale-url-row">
              <a :href="url" target="_blank" rel="noopener noreferrer" class="tailscale-url-text">{{ url }}</a>
              <div class="tailscale-url-actions">
                <a
                  :href="url"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="settings-compact-btn tailscale-open-link"
                  :aria-label="t('tailscale.openNewTabAria')"
                >
                  <Icon name="external" :size="13" /> {{ t('tailscale.open') }}
                </a>
                <button
                  type="button"
                  class="settings-compact-btn"
                  @click="copyText(url, url)"
                >
                  <Icon :name="copiedTarget === url ? 'check' : 'copy'" :size="13" />
                  {{ copiedTarget === url ? t('common.copied') : t('common.copy') }}
                </button>
              </div>
            </div>
          </div>
        </div>

        <div class="update-meta-grid">
          <div class="update-meta-item">
            <span class="muted small">{{ t('tailscale.localEndpoint') }}</span>
            <strong>{{ status?.local_url || '-' }}</strong>
          </div>
          <div class="update-meta-item">
            <span class="muted small">{{ t('tailscale.localClient') }}</span>
            <strong>
              {{
                status?.client_installed
                  ? (status?.client_state || t('tailscale.clientDetected'))
                  : t('tailscale.clientNotInstalled')
              }}
            </strong>
          </div>
          <div class="update-meta-item">
            <span class="muted small">{{ t('tailscale.tailnetIp') }}</span>
            <strong>
              {{
                (mode === 'tsnet' ? status?.tsnet_ips : status?.client_ips)?.join(', ') || '-'
              }}
            </strong>
          </div>
          <div class="update-meta-item">
            <span class="muted small">MagicDNS / HTTPS</span>
            <strong>
              {{
                mode === 'tsnet'
                  ? (status?.tsnet_cert_ready ? t('tailscale.httpsCertReady') : (status?.tsnet_dns_name || t('tailscale.httpsCertDisabled')))
                  : (status?.client_https_ready ? t('tailscale.httpsCertReady') : (status?.client_dns_name || t('tailscale.directIpOnly')))
              }}
            </strong>
          </div>
        </div>

        <div v-if="isConfigManaged" class="settings-disabled-card">
          <p class="small">
            {{ t('tailscale.configManagedPrefix') }}<code>tailscale</code>{{ t('tailscale.configManagedMid') }}<code>tailscale</code>{{ t('tailscale.configManagedSuffix') }}
          </p>
        </div>
      </div>
    </section>

    <section v-if="!localOnly" class="modal-card">
      <h4>{{ t('tailscale.methodSection') }}</h4>
      <div class="modal-card-content tailscale-mode-list">
        <label
          v-for="opt in modeOptions"
          :key="opt.id"
          class="tailscale-mode-card"
          :class="{ active: mode === opt.id, disabled: anyBusy || isConfigManaged }"
        >
          <input
            v-model="mode"
            type="radio"
            name="tailscale-mode"
            :value="opt.id"
            :disabled="anyBusy || isConfigManaged"
            @change="clearFeedback"
          >
          <div class="tailscale-mode-copy">
            <strong>{{ opt.title }}</strong>
            <span class="muted small">{{ opt.subtitle }}</span>
          </div>
        </label>
      </div>
    </section>

    <section v-if="!localOnly && mode === 'client'" class="modal-card">
      <h4>{{ t('tailscale.clientOptionsSection') }}</h4>
      <div class="modal-card-content settings-fields">
        <div class="settings-toggle-card">
          <div class="settings-toggle-copy">
            <label for="tailscale-client-direct" class="settings-toggle-title">{{ t('tailscale.clientDirectTitle') }}</label>
            <p class="muted small">
              {{ t('tailscale.clientDirectDesc') }}
            </p>
          </div>
          <input
            id="tailscale-client-direct"
            v-model="clientDirect"
            type="checkbox"
            role="switch"
            class="settings-switch"
            :disabled="anyBusy || isConfigManaged || requireHTTPS"
            @change="clearFeedback"
          >
        </div>

        <div v-if="clientDirect" class="settings-field">
          <label for="tailscale-client-port">{{ t('tailscale.clientPortLabel') }}</label>
          <input
            id="tailscale-client-port"
            v-model="clientPortInput"
            type="text"
            inputmode="numeric"
            :placeholder="t('tailscale.clientPortPlaceholder')"
            :disabled="anyBusy || isConfigManaged"
            @input="clearFeedback"
          >
        </div>

        <div class="settings-toggle-card">
          <div class="settings-toggle-copy">
            <label for="tailscale-client-serve" class="settings-toggle-title">{{ t('tailscale.clientServeTitle') }}</label>
            <p class="muted small">
              {{ t('tailscale.clientServeDescPrefix') }}<code>https://*.ts.net</code>{{ t('tailscale.clientServeDescSuffix') }}
            </p>
          </div>
          <input
            id="tailscale-client-serve"
            v-model="clientServe"
            type="checkbox"
            role="switch"
            class="settings-switch"
            :disabled="anyBusy || isConfigManaged"
            @change="clearFeedback"
          >
        </div>

        <div v-if="clientServe" class="settings-field">
          <label for="tailscale-serve-port">{{ t('tailscale.servePortLabel') }}</label>
          <input
            id="tailscale-serve-port"
            v-model="servePortInput"
            type="text"
            inputmode="numeric"
            :placeholder="t('tailscale.servePortPlaceholder')"
            :disabled="anyBusy || isConfigManaged"
            @input="clearFeedback"
          >
        </div>

        <div v-if="clientServe && status?.client_serve_cmd" class="tailscale-cmd-box">
          <div class="tailscale-cmd-head">
            <span class="muted small">{{ t('tailscale.manualServeCmdHint') }}</span>
            <button
              type="button"
              class="settings-compact-btn"
              @click="copyText('serve_cmd', status.client_serve_cmd)"
            >
              <Icon :name="copiedTarget === 'serve_cmd' ? 'check' : 'copy'" :size="13" />
              {{ copiedTarget === 'serve_cmd' ? t('common.copied') : t('tailscale.copyCmd') }}
            </button>
          </div>
          <code>{{ status.client_serve_cmd }}</code>
        </div>
      </div>
    </section>

    <section v-if="!localOnly && mode === 'tsnet'" class="modal-card">
      <h4>{{ t('tailscale.tsnetOptionsSection') }}</h4>
      <div class="modal-card-content settings-fields">
        <div class="settings-grid-2">
          <div class="settings-field">
            <label for="tailscale-hostname">{{ t('tailscale.hostnameLabel') }}</label>
            <input
              id="tailscale-hostname"
              v-model="hostname"
              type="text"
              placeholder="botora"
              :disabled="anyBusy || isConfigManaged"
              @input="clearFeedback"
            >
          </div>

          <div class="settings-field">
            <div class="tailscale-field-label-row">
              <label for="tailscale-auth-key">{{ t('tailscale.authKeyOptional') }}</label>
              <span
                v-if="hasSavedAuthKey && !clearAuthKey"
                class="settings-key-status"
                data-tone="ok"
              >
                {{ t('tailscale.authKeySavedBadge') }}
              </span>
              <span v-else-if="clearAuthKey" class="settings-key-status" data-tone="warn">
                {{ t('tailscale.authKeyClearBadge') }}
              </span>
            </div>
            <div class="input-with-action">
              <input
                id="tailscale-auth-key"
                v-model="authKey"
                :type="showAuthKey ? 'text' : 'password'"
                autocomplete="off"
                :placeholder="hasSavedAuthKey && !clearAuthKey ? t('tailscale.authKeyKeepPlaceholder') : t('tailscale.authKeyWebPlaceholder')"
                :disabled="anyBusy || isConfigManaged"
                @input="clearAuthKey = false; clearFeedback()"
              >
              <button
                type="button"
                class="input-visibility-btn"
                @click="showAuthKey = !showAuthKey"
              >
                {{ showAuthKey ? t('auth.hide') : t('auth.show') }}
              </button>
            </div>
            <button
              v-if="hasSavedAuthKey && !clearAuthKey && !isConfigManaged"
              type="button"
              class="text-button tailscale-clear-key-btn"
              :disabled="anyBusy"
              @click="clearAuthKey = true; authKey = ''; clearFeedback()"
            >
              {{ t('tailscale.clearAuthKey') }}
            </button>
          </div>
        </div>

        <div class="settings-toggle-card">
          <div class="settings-toggle-copy">
            <label for="tailscale-tsnet-http" class="settings-toggle-title">{{ t('tailscale.tsnetHttpTitle') }}</label>
            <p class="muted small">{{ t('tailscale.tsnetHttpDesc', { host: hostname || 'botora' }) }}</p>
          </div>
          <input
            id="tailscale-tsnet-http"
            v-model="tsnetHttp"
            type="checkbox"
            role="switch"
            class="settings-switch"
            :disabled="anyBusy || isConfigManaged || requireHTTPS"
            @change="clearFeedback"
          >
        </div>

        <div class="settings-toggle-card">
          <div class="settings-toggle-copy">
            <label for="tailscale-tsnet-https" class="settings-toggle-title">{{ t('tailscale.tsnetHttpsTitle') }}</label>
            <p class="muted small">{{ t('tailscale.tsnetHttpsDesc') }}</p>
          </div>
          <input
            id="tailscale-tsnet-https"
            v-model="tsnetHttps"
            type="checkbox"
            role="switch"
            class="settings-switch"
            :disabled="anyBusy || isConfigManaged"
            @change="clearFeedback"
          >
        </div>

        <div class="settings-field">
          <label for="tailscale-control-url">{{ t('tailscale.controlUrlLabel') }}</label>
          <input
            id="tailscale-control-url"
            v-model="controlUrl"
            type="url"
            :placeholder="t('tailscale.controlUrlPlaceholder')"
            :disabled="anyBusy || isConfigManaged"
            @input="clearFeedback"
          >
        </div>

        <div v-if="status?.tsnet_state" class="tailscale-logout-row">
          <span class="muted small">{{ t('tailscale.logoutTsnetHint') }}</span>
          <button
            id="tailscale-tsnet-logout"
            type="button"
            class="warn-button settings-compact-btn"
            :disabled="anyBusy"
            @click="confirmLogout = true"
          >
            {{ t('tailscale.logoutAndReconnect') }}
          </button>
        </div>
      </div>
    </section>

    <div class="settings-footer">
      <div class="settings-footer-status">
        <p v-if="feedbackError || saveError" class="error small" role="alert">{{ feedbackError || saveError }}</p>
        <p v-else-if="feedbackNotice || saveNotice" class="settings-notice small" role="status">
          <Icon name="check" :size="13" /> {{ feedbackNotice || saveNotice }}
        </p>
      </div>
      <div class="settings-footer-actions">
        <button
          v-if="isDirty"
          type="button"
          :disabled="anyBusy"
          @click="resetChanges"
        >
          {{ t('sysUpdate.revert') }}
        </button>
        <button v-else-if="!page" type="button" :disabled="anyBusy" @click="emit('close')">{{ t('common.close') }}</button>
        <button
          id="save-tailscale-btn"
          type="button"
          class="accent"
          :disabled="anyBusy || !isDirty"
          @click="saveChanges"
        >
          {{ anyBusy ? t('tailscale.applying') : t('tailscale.saveAndApply') }}
        </button>
      </div>
    </div>

    <ConfirmDialog
      v-if="confirmLogout"
      :title="t('tailscale.logoutDialogTitle')"
      :text="t('tailscale.logoutDialogText')"
      :confirm="t('tailscale.logoutAndReconnect')"
      :cancel="t('common.cancel')"
      icon="info"
      @confirm="handleLogoutTSNet"
      @close="confirmLogout = false"
    />
  </div>
</template>
