<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { getTailscaleStatus, logoutTailscaleTSNet } from '@/api'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/common/Icon.vue'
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

const HOSTNAME_RE = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/

const MODE_OPTIONS: {
  id: TailscaleMode
  title: string
  subtitle: string
}[] = [
  {
    id: 'off',
    title: '不使用 Tailscale',
    subtitle: '通过配置的 IP 或域名直接访问 Botora。',
  },
  {
    id: 'client',
    title: '本机 Tailscale 客户端（推荐）',
    subtitle: '复用 Windows / macOS / Linux 已安装的 Tailscale，支持私网 HTTP 直连与 Tailscale Serve HTTPS。',
  },
  {
    id: 'tsnet',
    title: '内置 tsnet 节点（免装客户端）',
    subtitle: '无需安装桌面版 Tailscale，由 Botora 作为独立设备直接加入 Tailnet 并支持 HTTPS 证书。',
  },
]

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
      return { label: '运行中', tone: 'ok' as const }
    case 'needs_login':
      return { label: '等待登录', tone: 'warn' as const }
    case 'needs_approval':
      return { label: '等待管理员批准', tone: 'warn' as const }
    case 'starting':
      return { label: '启动中', tone: 'info' as const }
    case 'unavailable':
      return { label: '未就绪', tone: 'warn' as const }
    case 'error':
      return { label: '异常', tone: 'warn' as const }
    default:
      return { label: '未启用', tone: 'muted' as const }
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
    feedbackError.value = '无法复制到剪贴板，请手动选中复制'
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
  const notice = '远程访问配置已保存并应用'
  if (localOnly.value || isConfigManaged.value) {
    emit('persist', access, undefined, notice)
    return
  }
  const payload: TailscaleConfig = { mode: mode.value }
  if (mode.value === 'client') {
    if (!clientDirect.value && !clientServe.value) {
      feedbackError.value = '本机客户端模式至少需要开启「网段直连 HTTP」或「Tailscale Serve」之一'
      return
    }
    const cPort = parsePort(clientPortInput.value, 0)
    if (cPort === null) {
      feedbackError.value = '直连监听端口须在 1 至 65535 之间（留空表示复用当前主端口）'
      return
    }
    const sPort = parsePort(servePortInput.value, 443)
    if (sPort === null) {
      feedbackError.value = 'Tailscale Serve 端口须在 1 至 65535 之间（默认 443）'
      return
    }
    payload.client_direct = clientDirect.value
    payload.client_serve = clientServe.value
    payload.client_port = cPort
    payload.serve_port = sPort
  } else if (mode.value === 'tsnet') {
    const cleanHost = hostname.value.trim().toLowerCase() || 'botora'
    if (!HOSTNAME_RE.test(cleanHost)) {
      feedbackError.value = '节点名称须为 1 至 63 位小写字母、数字或连字符，且不能以连字符开头或结尾'
      return
    }
    if (!tsnetHttp.value && !tsnetHttps.value) {
      feedbackError.value = '内置 tsnet 模式至少需要启用 HTTP (:80) 或 HTTPS (:443) 访问之一'
      return
    }
    const trimmedControl = controlUrl.value.trim()
    if (trimmedControl && !trimmedControl.startsWith('https://') && !trimmedControl.startsWith('http://')) {
      feedbackError.value = '控制服务器地址必须是有效的 HTTP(S) URL'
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
    feedbackNotice.value = '已注销内置节点状态，可重新登录接入'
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
      <h3>远程访问</h3>
      <button
        id="refresh-tailscale-btn"
        type="button"
        class="settings-compact-btn"
        :disabled="loadingStatus"
        @click="refreshStatus"
      >
        <Icon name="refresh" :size="13" />
        {{ loadingStatus ? '刷新中…' : '刷新状态' }}
      </button>
    </div>

    <section class="modal-card">
      <h4>访问策略</h4>
      <div class="modal-card-content settings-fields">
        <div class="settings-toggle-card">
          <div class="settings-toggle-copy">
            <label for="remote-local-only" class="settings-toggle-title">仅本机访问</label>
            <p class="muted small">开启时只允许本机回环地址访问。关闭后可配置 IP、域名或 Tailscale 入口。</p>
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
            <label for="remote-require-https" class="settings-toggle-title">远程强制 HTTPS</label>
            <p class="muted small">关闭时允许 HTTP。开启后远程访问使用 HTTPS 反代或 Tailscale HTTPS，本机入口仍可使用 HTTP。</p>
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
            <label for="remote-listen">HTTP 直连监听地址</label>
            <input
              id="remote-listen"
              v-model="listen"
              type="text"
              placeholder="192.168.1.20:8796"
              aria-describedby="remote-listen-help"
              :disabled="anyBusy || requireHTTPS"
              @input="clearFeedback"
            >
            <p id="remote-listen-help" class="muted small settings-field-help">需要另开直连端口时填写本机网卡 IP 和端口。使用默认端口、反向代理或 Tailscale 时可留空。</p>
          </div>
          <div class="settings-field">
            <label for="remote-origins">允许访问的 IP 或域名</label>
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
            <p id="remote-origins-help" class="muted small settings-field-help">默认部署留空时允许通过任意 IP 或域名访问。需要限制访问地址时，每行填写一个带协议和端口的完整地址。</p>
          </div>
        </template>
        <p v-if="accessError" class="error small" role="alert">{{ accessError }}</p>
      </div>
    </section>

    <section class="modal-card">
      <div class="update-status-head">
        <div>
          <h4>Tailscale 连接状态</h4>
          <p class="muted small">{{ status?.summary || '正在读取 Tailscale 运行状态…' }}</p>
        </div>
        <div class="tailscale-badges">
          <span v-if="isConfigManaged" class="badge">配置文件托管</span>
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
            <strong>需要完成 Tailscale 节点登录授权</strong>
            <span class="muted small">在新窗口打开授权页面并使用 Tailscale 账号批准当前设备即可上线。</span>
          </div>
          <div class="tailscale-url-actions">
            <a
              class="tailscale-link-btn accent"
              :href="status.auth_url"
              target="_blank"
              rel="noopener noreferrer"
            >
              <Icon name="external" :size="13" /> 打开授权链接
            </a>
            <button
              type="button"
              class="settings-compact-btn"
              @click="copyText('auth_url', status.auth_url)"
            >
              <Icon :name="copiedTarget === 'auth_url' ? 'check' : 'copy'" :size="13" />
              {{ copiedTarget === 'auth_url' ? '已复制' : '复制' }}
            </button>
          </div>
        </div>

        <div v-if="status?.access_urls?.length" class="tailscale-endpoints">
          <span class="muted small">可用远程访问地址</span>
          <div class="tailscale-url-list">
            <div v-for="url in status.access_urls" :key="url" class="tailscale-url-row">
              <a :href="url" target="_blank" rel="noopener noreferrer" class="tailscale-url-text">{{ url }}</a>
              <div class="tailscale-url-actions">
                <a
                  :href="url"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="settings-compact-btn tailscale-open-link"
                  aria-label="在新标签页打开"
                >
                  <Icon name="external" :size="13" /> 打开
                </a>
                <button
                  type="button"
                  class="settings-compact-btn"
                  @click="copyText(url, url)"
                >
                  <Icon :name="copiedTarget === url ? 'check' : 'copy'" :size="13" />
                  {{ copiedTarget === url ? '已复制' : '复制' }}
                </button>
              </div>
            </div>
          </div>
        </div>

        <div class="update-meta-grid">
          <div class="update-meta-item">
            <span class="muted small">本机入口</span>
            <strong>{{ status?.local_url || '-' }}</strong>
          </div>
          <div class="update-meta-item">
            <span class="muted small">本机客户端</span>
            <strong>
              {{
                status?.client_installed
                  ? (status?.client_state || '已检测到')
                  : '未检测到安装'
              }}
            </strong>
          </div>
          <div class="update-meta-item">
            <span class="muted small">私网 IP</span>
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
                  ? (status?.tsnet_cert_ready ? 'HTTPS 证书就绪' : (status?.tsnet_dns_name || '未启用 HTTPS 证书'))
                  : (status?.client_https_ready ? 'HTTPS 证书就绪' : (status?.client_dns_name || '仅 IP 直连'))
              }}
            </strong>
          </div>
        </div>

        <div v-if="isConfigManaged" class="settings-disabled-card">
          <p class="small">
            当前 Tailscale 设置由启动配置文件（<code>tailscale</code> 字段）托管。如需在网页端直接编辑，请移除配置文件中的 <code>tailscale</code> 项后重启服务。
          </p>
        </div>
      </div>
    </section>

    <section v-if="!localOnly" class="modal-card">
      <h4>Tailscale 接入方式</h4>
      <div class="modal-card-content tailscale-mode-list">
        <label
          v-for="opt in MODE_OPTIONS"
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
      <h4>本机客户端选项</h4>
      <div class="modal-card-content settings-fields">
        <div class="settings-toggle-card">
          <div class="settings-toggle-copy">
            <label for="tailscale-client-direct" class="settings-toggle-title">网段直连 HTTP（100.x.y.z）</label>
            <p class="muted small">
              直接在 Tailscale 虚拟网卡 IP 上开放访问。流量经 WireGuard 端到端加密，无需申请证书或管理员权限。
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
          <label for="tailscale-client-port">直连监听端口（可选）</label>
          <input
            id="tailscale-client-port"
            v-model="clientPortInput"
            type="text"
            inputmode="numeric"
            placeholder="留空则自动复用本机主端口"
            :disabled="anyBusy || isConfigManaged"
            @input="clearFeedback"
          >
        </div>

        <div class="settings-toggle-card">
          <div class="settings-toggle-copy">
            <label for="tailscale-client-serve" class="settings-toggle-title">自动配置 Tailscale Serve (HTTPS)</label>
            <p class="muted small">
              通过本机 Tailscale 提供 <code>https://*.ts.net</code> 访问入口（需在 Tailscale 控制台启用 MagicDNS 与 HTTPS Certificates）。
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
          <label for="tailscale-serve-port">Tailscale Serve 对外 HTTPS 端口</label>
          <input
            id="tailscale-serve-port"
            v-model="servePortInput"
            type="text"
            inputmode="numeric"
            placeholder="默认 443"
            :disabled="anyBusy || isConfigManaged"
            @input="clearFeedback"
          >
        </div>

        <div v-if="clientServe && status?.client_serve_cmd" class="tailscale-cmd-box">
          <div class="tailscale-cmd-head">
            <span class="muted small">手工 Serve 命令参考（若本机权限受限可在终端执行）</span>
            <button
              type="button"
              class="settings-compact-btn"
              @click="copyText('serve_cmd', status.client_serve_cmd)"
            >
              <Icon :name="copiedTarget === 'serve_cmd' ? 'check' : 'copy'" :size="13" />
              {{ copiedTarget === 'serve_cmd' ? '已复制' : '复制命令' }}
            </button>
          </div>
          <code>{{ status.client_serve_cmd }}</code>
        </div>
      </div>
    </section>

    <section v-if="!localOnly && mode === 'tsnet'" class="modal-card">
      <h4>内置 tsnet 节点选项</h4>
      <div class="modal-card-content settings-fields">
        <div class="settings-grid-2">
          <div class="settings-field">
            <label for="tailscale-hostname">节点主机名（Hostname）</label>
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
              <label for="tailscale-auth-key">Auth Key（可选）</label>
              <span
                v-if="hasSavedAuthKey && !clearAuthKey"
                class="settings-key-status"
                data-tone="ok"
              >
                已加密保存
              </span>
              <span v-else-if="clearAuthKey" class="settings-key-status" data-tone="warn">
                保存后将清除
              </span>
            </div>
            <div class="input-with-action">
              <input
                id="tailscale-auth-key"
                v-model="authKey"
                :type="showAuthKey ? 'text' : 'password'"
                autocomplete="off"
                :placeholder="hasSavedAuthKey && !clearAuthKey ? '已保存 Auth Key，留空保持不变' : '留空将生成网页授权链接登录'"
                :disabled="anyBusy || isConfigManaged"
                @input="clearAuthKey = false; clearFeedback()"
              >
              <button
                type="button"
                class="input-visibility-btn"
                @click="showAuthKey = !showAuthKey"
              >
                {{ showAuthKey ? '隐藏' : '显示' }}
              </button>
            </div>
            <button
              v-if="hasSavedAuthKey && !clearAuthKey && !isConfigManaged"
              type="button"
              class="text-button tailscale-clear-key-btn"
              :disabled="anyBusy"
              @click="clearAuthKey = true; authKey = ''; clearFeedback()"
            >
              清除已保存的 Auth Key
            </button>
          </div>
        </div>

        <div class="settings-toggle-card">
          <div class="settings-toggle-copy">
            <label for="tailscale-tsnet-http" class="settings-toggle-title">启用私网 HTTP (:80)</label>
            <p class="muted small">允许在 Tailnet 内直接通过 http://{{ hostname || 'botora' }} 或私网 IP 访问（无需 HTTPS 证书）。</p>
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
            <label for="tailscale-tsnet-https" class="settings-toggle-title">启用 MagicDNS HTTPS (:443)</label>
            <p class="muted small">节点上线且 Tailnet 开启 HTTPS Certificates 后自动申请并监听 443 端口证书。</p>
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
          <label for="tailscale-control-url">自定义控制服务器（可选，Headscale）</label>
          <input
            id="tailscale-control-url"
            v-model="controlUrl"
            type="url"
            placeholder="官方 Tailscale 请留空；自建 Headscale 如 https://hs.example.com"
            :disabled="anyBusy || isConfigManaged"
            @input="clearFeedback"
          >
        </div>

        <div v-if="status?.tsnet_state" class="tailscale-logout-row">
          <span class="muted small">如需切换 Tailnet 账号或重新分配设备名称，可注销并清除本地 tsnet 状态。</span>
          <button
            id="tailscale-tsnet-logout"
            type="button"
            class="warn-button settings-compact-btn"
            :disabled="anyBusy"
            @click="confirmLogout = true"
          >
            注销并重连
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
          还原
        </button>
        <button v-else-if="!page" type="button" :disabled="anyBusy" @click="emit('close')">关闭</button>
        <button
          id="save-tailscale-btn"
          type="button"
          class="accent"
          :disabled="anyBusy || !isDirty"
          @click="saveChanges"
        >
          {{ anyBusy ? '应用中…' : '保存并应用' }}
        </button>
      </div>
    </div>

    <ConfirmDialog
      v-if="confirmLogout"
      title="注销内置 Tailscale 节点？"
      text="将断开当前 tsnet 连接并清理本地节点状态，随后会重新生成登录授权链接（原有加密 Auth Key 设置仍保留）。"
      confirm="注销并重连"
      cancel="取消"
      icon="info"
      @confirm="handleLogoutTSNet"
      @close="confirmLogout = false"
    />
  </div>
</template>
