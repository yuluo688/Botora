import { ref, useTemplateRef, type Ref } from 'vue'
import { getSession, getSetupStatus, loginSession, setCsrfProvider, setupAdmin } from '@/api'
import type { default as AuthScreen, AuthSubmitPayload } from '@/components/auth/AuthScreen.vue'
import { useLocale } from '@/composables/useLocale'
import { ApiError, type SessionInfo, type SetupStatus } from '@/types'
import { formatErrorMessage } from '@/utils/format'

interface UseAppSessionOptions {
  message: Ref<string>
  onSignedIn: () => void
}

export function useAppSession({ message, onSignedIn }: UseAppSessionOptions) {
  const { t } = useLocale()
  const auth = ref<SessionInfo | null>(null)
  setCsrfProvider(() => auth.value?.csrf)

  const sessionCheck = ref<'checking' | 'ready' | 'failed'>('checking')
  const setup = ref<SetupStatus | null>(null)
  const authScreen = useTemplateRef<InstanceType<typeof AuthScreen>>('authScreen')
  const setupToken = ref(
    typeof location !== 'undefined'
      ? new URLSearchParams(location.hash.slice(1)).get('setup') || ''
      : '',
  )
  if (setupToken.value && typeof history !== 'undefined') {
    history.replaceState(history.state, '', location.pathname + location.search)
  }

  async function restoreSession(): Promise<void> {
    try {
      auth.value = await getSession()
    } catch (err) {
      try {
        if (!(err instanceof ApiError) || err.status !== 401) throw err
        setup.value = await getSetupStatus()
      } catch {
        sessionCheck.value = 'failed'
        return
      }
    }

    sessionCheck.value = 'ready'
    if (auth.value) onSignedIn()
  }

  async function signIn(payload: AuthSubmitPayload): Promise<void> {
    message.value = ''
    try {
      const first = Boolean(setup.value?.required)
      if (first && payload.newPassword !== payload.confirmPassword) {
        throw new Error(t('auth.passwordsMismatch'))
      }
      const nextAuth = first
        ? await setupAdmin({
            password: payload.newPassword,
            confirm_password: payload.confirmPassword,
            setup_token: payload.setupToken,
          })
        : await loginSession({ password: payload.password })

      auth.value = nextAuth
      authScreen.value?.clearInputs()
      setupToken.value = ''
      setup.value = {
        required: false,
        password_minimum: nextAuth.password_minimum,
        setup_link_required: false,
      }
      onSignedIn()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'already_initialized' && setup.value) {
        setup.value.required = false
        authScreen.value?.clearInputs()
      } else if (err instanceof ApiError && err.code === 'setup_link_required') {
        setupToken.value = ''
      } else if (err instanceof ApiError && err.code === 'setup_required') {
        setup.value = {
          required: true,
          password_minimum: setup.value?.password_minimum ?? 8,
          setup_link_required: setup.value?.setup_link_required ?? false,
        }
        authScreen.value?.clearInputs()
      }
      message.value = formatErrorMessage(err)
    }
  }

  return { auth, sessionCheck, setup, setupToken, restoreSession, signIn }
}
