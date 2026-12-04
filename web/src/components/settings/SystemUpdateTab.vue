<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  applySystemUpdate,
  cancelWaitIdleUpdate,
  checkSystemUpdate,
  downloadSystemUpdate,
  getSystemUpdateStatus,
} from '@/api'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { formatErrorMessage } from '@/utils/format'
import { isHttpsUrl } from '@/utils/url'
import {
  ApiError,
  type AppSettings,
  type SystemUpdateStatus,
  type UpdateChannel,
} from '@/types'

const props = withDefaults(
  defineProps<{
    savedSettings: AppSettings
    externalStatus?: SystemUpdateStatus | null
    busy?: boolean
    prefsNotice?: string
    prefsError?: string
    page?: boolean
  }>(),
  {
    externalStatus: null,
    busy: false,
    prefsNotice: '',
    prefsError: '',
    page: false,
  },
)

const emit = defineEmits<{
  close: []
  persist: [
    prefs: {
      update_auto_check: boolean
      update_auto_download: boolean
      update_channel: UpdateChannel
      update_mirror_url: string
    },
    notice: string,
  ]
  dirtyChange: [dirty: boolean]
  busyChange: [busy: boolean]
  status: [status: SystemUpdateStatus]
  restarting: [version: string]
  expired: []
}>()

const CHANNEL_OPTIONS = [
  { value: 'stable', label: '正式版（Stable）' },
  { value: 'beta', label: '预览版（Beta）' },
] as const

const status = ref<SystemUpdateStatus | null>(props.externalStatus)
const loadingStatus = ref(false)
const actionBusy = ref(false)
const feedbackError = ref('')
const feedbackNotice = ref('')
const confirmForceRestart = ref(false)

const autoCheck = ref(props.savedSettings.update_auto_check ?? true)
const autoDownload = ref(props.savedSettings.update_auto_download ?? true)
const channel = ref<UpdateChannel>(
  props.savedSettings.update_channel === 'beta' ? 'beta' : 'stable',
)
const mirrorUrl = ref(props.savedSettings.update_mirror_url ?? '')

watch(
  () => props.externalStatus,
  (next) => {
    if (next) status.value = next
  },
)

watch(
  () => props.savedSettings,
  (next) => {
    autoCheck.value = next.update_auto_check ?? true
    autoDownload.value = next.update_auto_download ?? true
    channel.value = next.update_channel === 'beta' ? 'beta' : 'stable'
    mirrorUrl.value = next.update_mirror_url ?? ''
  },
)

const anyBusy = computed(() => Boolean(props.busy || loadingStatus.value || actionBusy.value))

watch(anyBusy, (val) => emit('busyChange', val))

const isDirty = computed(() => {
  const baseAutoCheck = props.savedSettings.update_auto_check ?? true
  const baseAutoDownload = props.savedSettings.update_auto_download ?? true
  const baseChannel = props.savedSettings.update_channel === 'beta' ? 'beta' : 'stable'
  const baseMirror = (props.savedSettings.update_mirror_url ?? '').trim()
  return (
    autoCheck.value !== baseAutoCheck ||
    autoDownload.value !== baseAutoDownload ||
    channel.value !== baseChannel ||
    mirrorUrl.value.trim() !== baseMirror
  )
})

watch(isDirty, (dirty) => emit('dirtyChange', dirty), { immediate: true })

const installKindLabel = computed(() => {
  switch (status.value?.install_kind) {
    case 'windows-installer':
      return 'Windows 安装版'
    case 'windows-portable':
      return 'Windows 便携版'
    case 'macos-app':
      return 'macOS 应用版'
    case 'linux-writable':
      return 'Linux 原生部署（支持自更新）'
    case 'linux-readonly':
      return 'Linux 受限目录（需命令行提权更新）'
    case 'dev':
      return '开发构建（不执行自替换）'
    default:
      return status.value?.install_kind || '本地运行环境'
  }
})

const hasBlockers = computed(() => {
  const b = status.value?.blockers
  return Boolean(b && (b.active_tasks > 0 || b.queued_tasks > 0 || b.manual_takeovers > 0))
})

const blockerSummary = computed(() => {
  const b = status.value?.blockers
  if (!b) return ''
  const parts: string[] = []
  if (b.active_tasks > 0) parts.push(`${b.active_tasks} 个执行中任务`)
  if (b.queued_tasks > 0) parts.push(`${b.queued_tasks} 个排队任务`)
  if (b.manual_takeovers > 0) parts.push(`${b.manual_takeovers} 个浏览器人工接管`)
  return parts.join('、')
})

function formatBytes(size?: number): string {
  if (!size || size <= 0) return ''
  if (size < 1024 * 1024) return `${Math.max(1, Math.round(size / 1024))} KiB`
  return `${(size / (1024 * 1024)).toFixed(1)} MiB`
}

function clearFeedback(): void {
  feedbackError.value = ''
  feedbackNotice.value = ''
}

function applyStatus(next: SystemUpdateStatus): void {
  status.value = next
  emit('status', next)
}

async function refreshStatus(): Promise<void> {
  if (loadingStatus.value) return
  loadingStatus.value = true
  try {
    const res = await getSystemUpdateStatus()
    applyStatus(res)
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else feedbackError.value = formatErrorMessage(err)
  } finally {
    loadingStatus.value = false
  }
}

async function runCheck(): Promise<void> {
  if (anyBusy.value) return
  clearFeedback()
  actionBusy.value = true
  try {
    const res = await checkSystemUpdate()
    applyStatus(res)
    if (!res.update_available) {
      feedbackNotice.value = `当前版本 ${res.current_version} 已是最新`
    } else if (res.latest) {
      feedbackNotice.value = `发现新版本 ${res.latest.version}`
    }
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else feedbackError.value = formatErrorMessage(err)
  } finally {
    actionBusy.value = false
  }
}

async function runDownload(): Promise<void> {
  if (anyBusy.value) return
  clearFeedback()
  actionBusy.value = true
  try {
    const res = await downloadSystemUpdate()
    applyStatus(res)
    if (res.ready_to_install) {
      feedbackNotice.value = '更新包已完成下载与完整性校验'
    }
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else feedbackError.value = formatErrorMessage(err)
  } finally {
    actionBusy.value = false
  }
}

async function runApply(opts: { force?: boolean; wait_idle?: boolean } = {}): Promise<void> {
  if (anyBusy.value) return
  clearFeedback()
  actionBusy.value = true
  try {
    const res = await applySystemUpdate(opts)
    applyStatus(res)
    if (res.wait_idle_pending) {
      feedbackNotice.value = '已设置空闲后自动备份并重启更新'
    } else {
      emit('restarting', res.staged_version || res.latest?.version || '')
    }
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else feedbackError.value = formatErrorMessage(err)
  } finally {
    actionBusy.value = false
  }
}

async function cancelWaitIdle(): Promise<void> {
  if (anyBusy.value) return
  clearFeedback()
  actionBusy.value = true
  try {
    const res = await cancelWaitIdleUpdate()
    applyStatus(res)
    feedbackNotice.value = '已取消空闲自动更新'
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else feedbackError.value = formatErrorMessage(err)
  } finally {
    actionBusy.value = false
  }
}

function savePreferences(): void {
  clearFeedback()
  const trimmedMirror = mirrorUrl.value.trim()
  if (trimmedMirror && !trimmedMirror.startsWith('https://')) {
    feedbackError.value = '镜像加速地址必须以 https:// 开头'
    return
  }
  emit(
    'persist',
    {
      update_auto_check: autoCheck.value,
      update_auto_download: autoDownload.value,
      update_channel: channel.value,
      update_mirror_url: trimmedMirror,
    },
    '更新偏好已保存',
  )
}

function resetPreferences(): void {
  clearFeedback()
  autoCheck.value = props.savedSettings.update_auto_check ?? true
  autoDownload.value = props.savedSettings.update_auto_download ?? true
  channel.value = props.savedSettings.update_channel === 'beta' ? 'beta' : 'stable'
  mirrorUrl.value = props.savedSettings.update_mirror_url ?? ''
}

onMounted(() => {
  void refreshStatus()
})
</script>

<template>
  <div class="system-update-tab">
    <div class="settings-panel-head">
      <h3>系统更新</h3>
      <button
        id="check-update-btn"
        type="button"
        class="accent settings-compact-btn"
        :disabled="anyBusy || status?.state === 'checking' || status?.state === 'downloading'"
        @click="runCheck"
      >
        <Icon name="refresh" :size="13" />
        {{ status?.state === 'checking' ? '检查中…' : '检查更新' }}
      </button>
    </div>

    <section class="modal-card">
      <h4>当前版本与运行形态</h4>
      <div class="modal-card-content update-meta-grid">
        <div class="update-meta-item">
          <span class="muted small">当前版本</span>
          <strong>{{ status?.current_version || '读取中…' }}</strong>
        </div>
        <div class="update-meta-item">
          <span class="muted small">构建提交</span>
          <strong>{{ status?.commit || 'dev' }}</strong>
        </div>
        <div class="update-meta-item">
          <span class="muted small">数据库结构</span>
          <strong>Schema v{{ status?.schema_version ?? '-' }}</strong>
        </div>
        <div class="update-meta-item">
          <span class="muted small">部署形态</span>
          <strong>{{ installKindLabel }}</strong>
        </div>
      </div>
    </section>

    <section v-if="status" class="modal-card update-status-card">
      <div class="update-status-head">
        <div>
          <h4 v-if="status.update_available && status.latest">
            发现新版本 v{{ status.latest.version }}
          </h4>
          <h4 v-else>版本状态</h4>
          <p v-if="status.checked_at" class="muted small">
            上次检查：{{ new Date(status.checked_at).toLocaleString('zh-CN') }}
          </p>
        </div>
        <span v-if="status.ready_to_install" class="badge provider-default-badge">已校验就绪</span>
        <span v-else-if="status.update_available" class="badge">可更新</span>
      </div>

      <div class="modal-card-content settings-fields">
        <template v-if="status.update_available && status.latest">
          <div class="update-release-meta">
            <span v-if="status.asset?.size" class="provider-ctx-tag">{{ formatBytes(status.asset.size) }}</span>
            <span class="provider-ctx-tag">
              {{ status.signature_verified ? 'Ed25519 签名已验证' : 'SHA-256 已校验' }}
            </span>
            <span v-if="!status.schema_compatible" class="settings-key-status" data-tone="warn">
              数据库结构变更（v{{ status.schema_version }} → v{{ status.latest.schema_version }}）
            </span>
          </div>

          <p v-if="status.latest.release_notes" class="update-release-notes">
            {{ status.latest.release_notes }}
          </p>

          <div v-if="status.state === 'downloading'" class="update-progress-wrap">
            <div class="update-progress-bar">
              <div class="update-progress-fill" :style="{ width: `${status.progress}%` }" />
            </div>
            <span class="muted small">正在下载更新包… {{ status.progress }}%</span>
          </div>

          <div v-if="!status.schema_compatible" class="settings-disabled-card">
            <p class="small">
              目标版本包含数据库结构变更（v{{ status.schema_version }} → v{{ status.latest.schema_version }}）。为保护现有对话和工作区数据，不支持直接原地覆盖，请先停机备份后再升级。
            </p>
          </div>

          <div v-else-if="status.install_kind === 'macos-app'" class="settings-disabled-card">
            <p class="small">{{ status.env_reason }}</p>
            <a v-if="isHttpsUrl(status.latest.release_url)" :href="status.latest.release_url" target="_blank" rel="noopener noreferrer">
              前往发布页下载 macOS 安装包
            </a>
          </div>

          <div v-else-if="status.ready_to_install">
            <p v-if="status.can_self_update" class="muted small">
              点击安装后将先自动备份本地数据目录，再替换主程序并重启服务。
            </p>
            <div v-else-if="status.install_kind === 'linux-readonly'" class="settings-disabled-card">
              <p class="small">{{ status.env_reason }}</p>
              <code class="update-cli-code">sudo botora update apply -yes</code>
            </div>
            <p v-else-if="status.env_reason" class="muted small">{{ status.env_reason }}</p>

            <div v-if="status.can_self_update && hasBlockers" class="update-blocker-box">
              <p class="small">
                检测到 {{ blockerSummary }}，直接重启会中断正在进行的任务。
              </p>
              <div class="update-action-row">
                <button
                  v-if="!status.wait_idle_pending"
                  type="button"
                  class="accent"
                  :disabled="anyBusy"
                  @click="runApply({ wait_idle: true })"
                >
                  等待空闲后自动更新
                </button>
                <button
                  v-else
                  type="button"
                  :disabled="anyBusy"
                  @click="cancelWaitIdle"
                >
                  取消空闲等待
                </button>
                <button
                  type="button"
                  class="settings-danger-action"
                  :disabled="anyBusy"
                  @click="confirmForceRestart = true"
                >
                  强制中断并更新
                </button>
              </div>
            </div>

            <div v-else-if="status.can_self_update" class="update-action-row">
              <button
                type="button"
                class="accent"
                :disabled="anyBusy"
                @click="runApply()"
              >
                <Icon name="download" :size="14" /> 备份并更新重启
              </button>
            </div>
          </div>

          <div v-else-if="status.state === 'available'" class="update-action-row">
            <button
              type="button"
              class="accent"
              :disabled="anyBusy"
              @click="runDownload"
            >
              <Icon name="download" :size="14" /> 下载更新包
            </button>
          </div>
        </template>

        <p v-else class="muted small">
          {{ (status.install_kind === 'macos-app' ? '' : status.env_reason) || '当前已处于最新可用版本，无需更新。' }}
        </p>

        <p v-if="status.error && !feedbackError" class="error small" role="alert">
          {{ status.error }}
        </p>
      </div>
    </section>

    <section class="modal-card">
      <h4>更新策略</h4>
      <div class="modal-card-content settings-fields">
        <div class="settings-toggle-card">
          <div class="settings-toggle-copy">
            <label for="update-auto-check" class="settings-toggle-title">自动检查更新</label>
            <p class="muted small">启动后及每隔 6 小时向官方发行源查询新版本。</p>
          </div>
          <input
            id="update-auto-check"
            v-model="autoCheck"
            type="checkbox"
            role="switch"
            class="settings-switch"
            :disabled="anyBusy"
            @change="clearFeedback"
          >
        </div>

        <div v-if="status?.install_kind !== 'macos-app'" class="settings-toggle-card">
          <div class="settings-toggle-copy">
            <label for="update-auto-download" class="settings-toggle-title">自动后台下载更新包</label>
            <p class="muted small">发现兼容新版本时静默下载并校验，重启前不会中断当前任务。</p>
          </div>
          <input
            id="update-auto-download"
            v-model="autoDownload"
            type="checkbox"
            role="switch"
            class="settings-switch"
            :disabled="anyBusy"
            @change="clearFeedback"
          >
        </div>

        <div class="settings-grid-2">
          <div class="settings-field">
            <label for="update-channel">更新渠道</label>
            <DarkSelect
              id="update-channel"
              v-model="channel"
              :options="CHANNEL_OPTIONS"
              aria-label="更新渠道"
              :disabled="anyBusy"
              @change="clearFeedback"
            />
          </div>

          <div class="settings-field">
            <label for="update-mirror">HTTPS 镜像加速前缀（可选）</label>
            <input
              id="update-mirror"
              v-model="mirrorUrl"
              type="url"
              placeholder="留空则直连官方发行源，如 https://mirror.example.com"
              :disabled="anyBusy"
              @input="clearFeedback"
            >
          </div>
        </div>
      </div>
    </section>

    <div class="settings-footer">
      <div class="settings-footer-status">
        <p v-if="feedbackError || prefsError" class="error small" role="alert">{{ feedbackError || prefsError }}</p>
        <p v-else-if="feedbackNotice || prefsNotice" class="settings-notice small" role="status">
          <Icon name="check" :size="13" /> {{ feedbackNotice || prefsNotice }}
        </p>
      </div>
      <div class="settings-footer-actions">
        <button
          v-if="isDirty"
          type="button"
          :disabled="anyBusy"
          @click="resetPreferences"
        >
          还原
        </button>
        <button v-else-if="!page" type="button" :disabled="anyBusy" @click="emit('close')">关闭</button>
        <button
          type="button"
          class="accent"
          :disabled="anyBusy || !isDirty"
          @click="savePreferences"
        >
          保存策略
        </button>
      </div>
    </div>

    <ConfirmDialog
      v-if="confirmForceRestart"
      title="确认中断任务并重启更新？"
      :text="`当前仍有 ${blockerSummary}。强制更新将中止这些会话、自动备份数据后重启到新版本。`"
      confirm="强制更新并重启"
      icon="info"
      @confirm="confirmForceRestart = false; runApply({ force: true })"
      @close="confirmForceRestart = false"
    />
  </div>
</template>
