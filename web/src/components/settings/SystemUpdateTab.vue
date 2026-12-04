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
import { useLocale } from '@/composables/useLocale'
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

const { t, resolvedLocale } = useLocale()

const channelOptions = computed(() => [
  { value: 'stable', label: t('sysUpdate.channel.stable') },
  { value: 'beta', label: t('sysUpdate.channel.beta') },
] as const)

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
      return t('sysUpdate.install.winInstaller')
    case 'windows-portable':
      return t('sysUpdate.install.winPortable')
    case 'macos-app':
      return t('sysUpdate.install.macApp')
    case 'linux-writable':
      return t('sysUpdate.install.linuxNative')
    case 'linux-readonly':
      return t('sysUpdate.install.linuxRestricted')
    case 'dev':
      return t('sysUpdate.install.dev')
    default:
      return status.value?.install_kind || t('sysUpdate.install.localFallback')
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
  if (b.active_tasks > 0) parts.push(t('sysUpdate.blocker.activeTasks', { count: b.active_tasks }))
  if (b.queued_tasks > 0) parts.push(t('sysUpdate.blocker.queuedTasks', { count: b.queued_tasks }))
  if (b.manual_takeovers > 0) parts.push(t('sysUpdate.blocker.manualTakeovers', { count: b.manual_takeovers }))
  return parts.join(t('routines.listSeparator'))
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
      feedbackNotice.value = t('sysUpdate.upToDate', { version: res.current_version })
    } else if (res.latest) {
      feedbackNotice.value = t('sysUpdate.foundLatest', { version: res.latest.version })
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
      feedbackNotice.value = t('sysUpdate.downloadedVerified')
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
      feedbackNotice.value = t('sysUpdate.scheduledIdle')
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
    feedbackNotice.value = t('sysUpdate.canceledIdle')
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
    feedbackError.value = t('sysUpdate.errMirrorHttps')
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
    t('sysUpdate.prefsSaved'),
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
      <h3>{{ t('sysUpdate.title') }}</h3>
      <button
        id="check-update-btn"
        type="button"
        class="accent settings-compact-btn"
        :disabled="anyBusy || status?.state === 'checking' || status?.state === 'downloading'"
        @click="runCheck"
      >
        <Icon name="refresh" :size="13" />
        {{ status?.state === 'checking' ? t('sysUpdate.checking') : t('sysUpdate.checkNow') }}
      </button>
    </div>

    <section class="modal-card">
      <h4>{{ t('sysUpdate.runtimeSection') }}</h4>
      <div class="modal-card-content update-meta-grid">
        <div class="update-meta-item">
          <span class="muted small">{{ t('sysUpdate.currentVersion') }}</span>
          <strong>{{ status?.current_version || t('sysUpdate.reading') }}</strong>
        </div>
        <div class="update-meta-item">
          <span class="muted small">{{ t('sysUpdate.buildCommit') }}</span>
          <strong>{{ status?.commit || 'dev' }}</strong>
        </div>
        <div class="update-meta-item">
          <span class="muted small">{{ t('sysUpdate.dbSchema') }}</span>
          <strong>Schema v{{ status?.schema_version ?? '-' }}</strong>
        </div>
        <div class="update-meta-item">
          <span class="muted small">{{ t('sysUpdate.installKind') }}</span>
          <strong>{{ installKindLabel }}</strong>
        </div>
      </div>
    </section>

    <section v-if="status" class="modal-card update-status-card">
      <div class="update-status-head">
        <div>
          <h4 v-if="status.update_available && status.latest">
            {{ t('sysUpdate.newVersionFoundHeading', { version: status.latest.version }) }}
          </h4>
          <h4 v-else>{{ t('sysUpdate.versionStatusHeading') }}</h4>
          <p v-if="status.checked_at" class="muted small">
            {{ t('sysUpdate.lastCheckedAt', { time: new Date(status.checked_at).toLocaleString(resolvedLocale) }) }}
          </p>
        </div>
        <span v-if="status.ready_to_install" class="badge provider-default-badge">{{ t('sysUpdate.badgeVerifiedReady') }}</span>
        <span v-else-if="status.update_available" class="badge">{{ t('sysUpdate.badgeAvailable') }}</span>
      </div>

      <div class="modal-card-content settings-fields">
        <template v-if="status.update_available && status.latest">
          <div class="update-release-meta">
            <span v-if="status.asset?.size" class="provider-ctx-tag">{{ formatBytes(status.asset.size) }}</span>
            <span class="provider-ctx-tag">
              {{ status.signature_verified ? t('sysUpdate.sigVerified') : t('sysUpdate.shaVerified') }}
            </span>
            <span v-if="!status.schema_compatible" class="settings-key-status" data-tone="warn">
              {{ t('sysUpdate.schemaChangedLabel', { from: status.schema_version, to: status.latest.schema_version }) }}
            </span>
          </div>

          <p v-if="status.latest.release_notes" class="update-release-notes">
            {{ status.latest.release_notes }}
          </p>

          <div v-if="status.state === 'downloading'" class="update-progress-wrap">
            <div class="update-progress-bar">
              <div class="update-progress-fill" :style="{ width: `${status.progress}%` }" />
            </div>
            <span class="muted small">{{ t('sysUpdate.downloadingPct', { pct: status.progress }) }}</span>
          </div>

          <div v-if="!status.schema_compatible" class="settings-disabled-card">
            <p class="small">
              {{ t('sysUpdate.schemaChangedHint', { from: status.schema_version, to: status.latest.schema_version }) }}
            </p>
          </div>

          <div v-else-if="status.install_kind === 'macos-app'" class="settings-disabled-card">
            <p class="small">{{ status.env_reason }}</p>
            <a v-if="isHttpsUrl(status.latest.release_url)" :href="status.latest.release_url" target="_blank" rel="noopener noreferrer">
              {{ t('sysUpdate.downloadMacInstaller') }}
            </a>
          </div>

          <div v-else-if="status.ready_to_install">
            <p v-if="status.can_self_update" class="muted small">
              {{ t('sysUpdate.autoBackupRestartHint') }}
            </p>
            <div v-else-if="status.install_kind === 'linux-readonly'" class="settings-disabled-card">
              <p class="small">{{ status.env_reason }}</p>
              <code class="update-cli-code">sudo botora update apply -yes</code>
            </div>
            <p v-else-if="status.env_reason" class="muted small">{{ status.env_reason }}</p>

            <div v-if="status.can_self_update && hasBlockers" class="update-blocker-box">
              <p class="small">
                {{ t('sysUpdate.blockerWarning', { summary: blockerSummary }) }}
              </p>
              <div class="update-action-row">
                <button
                  v-if="!status.wait_idle_pending"
                  type="button"
                  class="accent"
                  :disabled="anyBusy"
                  @click="runApply({ wait_idle: true })"
                >
                  {{ t('sysUpdate.waitIdleBtn') }}
                </button>
                <button
                  v-else
                  type="button"
                  :disabled="anyBusy"
                  @click="cancelWaitIdle"
                >
                  {{ t('sysUpdate.cancelIdleBtn') }}
                </button>
                <button
                  type="button"
                  class="settings-danger-action"
                  :disabled="anyBusy"
                  @click="confirmForceRestart = true"
                >
                  {{ t('sysUpdate.forceRestartBtn') }}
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
                <Icon name="download" :size="14" /> {{ t('sysUpdate.backupInstallRestartBtn') }}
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
              <Icon name="download" :size="14" /> {{ t('sysUpdate.downloadPackageBtn') }}
            </button>
          </div>
        </template>

        <p v-else class="muted small">
          {{ (status.install_kind === 'macos-app' ? '' : status.env_reason) || t('sysUpdate.upToDateHint') }}
        </p>

        <p v-if="status.error && !feedbackError" class="error small" role="alert">
          {{ status.error }}
        </p>
      </div>
    </section>

    <section class="modal-card">
      <h4>{{ t('sysUpdate.policySection') }}</h4>
      <div class="modal-card-content settings-fields">
        <div class="settings-toggle-card">
          <div class="settings-toggle-copy">
            <label for="update-auto-check" class="settings-toggle-title">{{ t('sysUpdate.autoCheckLabel') }}</label>
            <p class="muted small">{{ t('sysUpdate.autoCheckDesc') }}</p>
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
            <label for="update-auto-download" class="settings-toggle-title">{{ t('sysUpdate.autoDownloadLabel') }}</label>
            <p class="muted small">{{ t('sysUpdate.autoDownloadDesc') }}</p>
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
            <label for="update-channel">{{ t('sysUpdate.channelLabel') }}</label>
            <DarkSelect
              id="update-channel"
              v-model="channel"
              :options="[...channelOptions]"
              :aria-label="t('sysUpdate.channelLabel')"
              :disabled="anyBusy"
              @change="clearFeedback"
            />
          </div>

          <div class="settings-field">
            <label for="update-mirror">{{ t('sysUpdate.mirrorLabel') }}</label>
            <input
              id="update-mirror"
              v-model="mirrorUrl"
              type="url"
              :placeholder="t('sysUpdate.mirrorPlaceholder')"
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
          {{ t('sysUpdate.revert') }}
        </button>
        <button v-else-if="!page" type="button" :disabled="anyBusy" @click="emit('close')">{{ t('common.close') }}</button>
        <button
          type="button"
          class="accent"
          :disabled="anyBusy || !isDirty"
          @click="savePreferences"
        >
          {{ t('sysUpdate.savePolicy') }}
        </button>
      </div>
    </div>

    <ConfirmDialog
      v-if="confirmForceRestart"
      :title="t('sysUpdate.confirmForceTitle')"
      :text="t('sysUpdate.confirmForceText', { summary: blockerSummary })"
      :confirm="t('sysUpdate.confirmForceBtn')"
      icon="info"
      @confirm="confirmForceRestart = false; runApply({ force: true })"
      @close="confirmForceRestart = false"
    />
  </div>
</template>
