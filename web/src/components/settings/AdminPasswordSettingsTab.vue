<script setup lang="ts">
import { computed, ref } from 'vue'
import { changeAdminPassword } from '@/api'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import { ApiError, type SessionInfo } from '@/types'
import { formatErrorMessage } from '@/utils/format'
import { describePasswordPolicy, passwordValidationError } from '@/utils/password'

const props = defineProps<{
  passwordMinimum: number
  page?: boolean
  mobile: boolean
}>()

const emit = defineEmits<{
  close: []
  expired: []
  session: [session: SessionInfo]
}>()

const { t } = useLocale()
const passwordBusy = ref(false)
const passwordError = ref('')
const passwordNotice = ref('')
const current = ref('')
const next = ref('')
const confirmPassword = ref('')
const showCurrentPassword = ref(false)
const showNewPassword = ref(false)
const showConfirmPassword = ref(false)

const hasUnsavedChanges = computed(() => Boolean(current.value || next.value || confirmPassword.value))
const passwordIssue = computed(() => passwordValidationError(next.value, props.passwordMinimum))

const passwordMatchState = computed<'empty' | 'match' | 'mismatch'>(() => {
  if (!confirmPassword.value) return 'empty'
  return next.value === confirmPassword.value ? 'match' : 'mismatch'
})

function clearPasswordFeedback(): void {
  passwordError.value = ''
  passwordNotice.value = ''
}

function reset(): void {
  current.value = ''
  next.value = ''
  confirmPassword.value = ''
  showCurrentPassword.value = false
  showNewPassword.value = false
  showConfirmPassword.value = false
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
    reset()
    passwordNotice.value = t('settings.passwordUpdatedNotice')
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else passwordError.value = formatErrorMessage(err)
  } finally {
    passwordBusy.value = false
  }
}

defineExpose({ busy: passwordBusy, hasUnsavedChanges, reset })
</script>

<template>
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
              {{ next ? (passwordIssue || t('auth.passwordMatchesPolicy')) : describePasswordPolicy(passwordMinimum) }}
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
        <button v-if="!page" type="button" :disabled="passwordBusy" @click="emit('close')">{{ t('common.close') }}</button>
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
</template>
