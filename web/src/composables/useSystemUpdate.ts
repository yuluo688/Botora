import { computed, onBeforeUnmount, reactive, ref, type Ref } from 'vue'
import { applySystemUpdate, getSetupStatus, getSystemUpdateStatus } from '@/api'
import { translate } from '@/composables/useLocale'
import { ApiError, type SessionInfo, type SystemUpdateStatus } from '@/types'
import { formatErrorMessage } from '@/utils/format'

export function useSystemUpdate(options: {
  auth: Ref<SessionInfo | null>
  stopEvents: () => void
  onSignedOut: () => void
  onBeforeRestart: () => void
  notify: (msg: string) => void
  openUpdateSettings: () => void
}) {
  const systemUpdate = ref<SystemUpdateStatus | null>(null)
  const updateBannerDismissed = ref('')
  const updateApplying = ref(false)
  const restartingUpdate = reactive({ active: false, version: '' })

  let restartPollTimer: ReturnType<typeof setInterval> | undefined

  const showUpdateBanner = computed(() =>
    Boolean(
      systemUpdate.value?.ready_to_install &&
      systemUpdate.value?.schema_compatible &&
      systemUpdate.value?.staged_version &&
      updateBannerDismissed.value !== systemUpdate.value.staged_version &&
      !restartingUpdate.active,
    ),
  )

  async function loadSystemUpdateStatus(): Promise<void> {
    if (!options.auth.value?.settings) return
    try {
      systemUpdate.value = await getSystemUpdateStatus()
    } catch {
      // Ignore transient errors during startup or minimal test mocks.
    }
  }

  function handleRestartForUpdate(version: string): void {
    restartingUpdate.active = true
    restartingUpdate.version = version
    options.onBeforeRestart()
    options.stopEvents()
    clearInterval(restartPollTimer)
    const startedAt = Date.now()
    restartPollTimer = setInterval(async () => {
      if (Date.now() - startedAt > 90_000) {
        clearInterval(restartPollTimer)
        return
      }
      try {
        await getSetupStatus()
        clearInterval(restartPollTimer)
        window.location.reload()
      } catch {
        // Server still restarting; wait for next poll.
      }
    }, 1200)
  }

  async function triggerBannerUpdate(): Promise<void> {
    if (updateApplying.value) return
    updateApplying.value = true
    try {
      const res = await applySystemUpdate()
      systemUpdate.value = res
      if (res.wait_idle_pending) {
        options.notify(translate('update.scheduledAfterIdle'))
      } else {
        handleRestartForUpdate(res.staged_version || res.latest?.version || '')
      }
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        options.onSignedOut()
      } else {
        options.openUpdateSettings()
        options.notify(formatErrorMessage(err))
      }
    } finally {
      updateApplying.value = false
    }
  }

  function resetSystemUpdateState(): void {
    systemUpdate.value = null
    updateBannerDismissed.value = ''
    clearInterval(restartPollTimer)
    restartingUpdate.active = false
    restartingUpdate.version = ''
  }

  onBeforeUnmount(() => clearInterval(restartPollTimer))

  return {
    systemUpdate,
    updateBannerDismissed,
    updateApplying,
    restartingUpdate,
    showUpdateBanner,
    loadSystemUpdateStatus,
    handleRestartForUpdate,
    triggerBannerUpdate,
    resetSystemUpdateState,
  }
}
