<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import AppLogo from '@/components/common/AppLogo.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import type { SetupStatus } from '@/types'
import { describePasswordPolicy, passwordValidationError } from '@/utils/password'

const { locale, localeOptions, setLocalePreference, t } = useLocale()

const props = withDefaults(
  defineProps<{
    setup: SetupStatus | null
    setupToken: string
    locking: boolean
    message: string
  }>(),
  {
    setup: null,
  },
)

export interface AuthSubmitPayload {
  password: string
  newPassword: string
  confirmPassword: string
  setupToken: string
}

const emit = defineEmits<{
  submit: [payload: AuthSubmitPayload]
}>()

const password = ref('')
const newPassword = ref('')
const confirmPassword = ref('')
const setupCode = ref('')
const visible = reactive({ password: false, next: false, confirm: false })

const minLen = computed(() => props.setup?.password_minimum ?? 8)
const passwordIssue = computed(() => passwordValidationError(newPassword.value, minLen.value))
const activeSetupToken = computed(() => props.setupToken || setupCode.value.trim())
const setupTokenMissing = computed(() => Boolean(props.setup?.setup_link_required && !activeSetupToken.value))

const passwordMatchText = computed(() => {
  if (!confirmPassword.value) return ''
  return newPassword.value === confirmPassword.value
    ? t('auth.passwordsMatch')
    : t('auth.passwordsMismatch')
})

function handleSubmit(): void {
  if (props.setup?.required && (passwordIssue.value || setupTokenMissing.value)) return
  emit('submit', {
    password: password.value,
    newPassword: newPassword.value,
    confirmPassword: confirmPassword.value,
    setupToken: activeSetupToken.value,
  })
}

function clearInputs(): void {
  password.value = ''
  newPassword.value = ''
  confirmPassword.value = ''
  setupCode.value = ''
  Object.assign(visible, { password: false, next: false, confirm: false })
}

defineExpose({ clearInputs })
</script>

<template>
  <div class="signin">
    <main class="panel login" :class="{ 'auth-unlock': !setup?.required }">
      <div class="auth-brand">
        <AppLogo :size="39" />
        <strong>Botora</strong>
        <DarkSelect
          :model-value="locale"
          :options="localeOptions"
          variant="compact"
          align="right"
          class="auth-locale-select"
          :aria-label="t('locale.label')"
          @update:model-value="setLocalePreference"
        />
      </div>

      <h1>{{ setup?.required ? t('auth.setupTitle') : t('auth.unlockTitle') }}</h1>
      <form class="auth-form" @submit.prevent="handleSubmit">
        <div v-if="!setup?.required" class="auth-field">
          <label for="password">{{ t('auth.adminPassword') }}</label>
          <div class="input-with-action">
            <input
              id="password"
              v-model="password"
              :type="visible.password ? 'text' : 'password'"
              autocomplete="current-password"
              :placeholder="t('auth.passwordPlaceholder')"
              required
              :disabled="locking"
            >
            <button
              type="button"
              class="input-visibility-btn"
              :aria-label="visible.password ? t('auth.hideCurrentPassword') : t('auth.showCurrentPassword')"
              @click="visible.password = !visible.password"
            >
              {{ visible.password ? t('auth.hide') : t('auth.show') }}
            </button>
          </div>
        </div>

        <template v-else>
          <div v-if="setup?.setup_link_required && !setupToken" class="auth-field">
            <label for="setup-code">{{ t('auth.setupCode') }}</label>
            <input
              id="setup-code"
              v-model="setupCode"
              type="password"
              autocomplete="off"
              :placeholder="t('auth.setupCodePlaceholder')"
              required
              :disabled="locking"
            >
          </div>

          <div class="auth-field">
            <label for="setup-password">{{ t('auth.newPassword') }}</label>
            <div class="input-with-action">
              <input
                id="setup-password"
                v-model="newPassword"
                :type="visible.next ? 'text' : 'password'"
                autocomplete="new-password"
                :placeholder="t('auth.newPasswordPlaceholder')"
                aria-describedby="setup-password-requirements"
                :minlength="minLen"
                required
                :disabled="locking"
              >
              <button
                type="button"
                class="input-visibility-btn"
                :aria-label="visible.next ? t('auth.hideNewPassword') : t('auth.showNewPassword')"
                @click="visible.next = !visible.next"
              >
                {{ visible.next ? t('auth.hide') : t('auth.show') }}
              </button>
            </div>
            <p id="setup-password-requirements" class="small password-requirements" :data-ok="newPassword ? !passwordIssue : undefined">
              {{ newPassword ? (passwordIssue || t('auth.passwordMatchesPolicy')) : describePasswordPolicy(minLen) }}
            </p>
          </div>

          <div class="auth-field">
            <label for="confirm-password">{{ t('auth.confirmNewPassword') }}</label>
            <div class="input-with-action">
              <input
                id="confirm-password"
                v-model="confirmPassword"
                :type="visible.confirm ? 'text' : 'password'"
                autocomplete="new-password"
                :placeholder="t('auth.confirmPasswordPlaceholder')"
                required
                :disabled="locking"
              >
              <button
                type="button"
                class="input-visibility-btn"
                :aria-label="visible.confirm ? t('auth.hideConfirmPassword') : t('auth.showConfirmPassword')"
                @click="visible.confirm = !visible.confirm"
              >
                {{ visible.confirm ? t('auth.hide') : t('auth.show') }}
              </button>
            </div>
            <p v-if="passwordMatchText" class="small auth-match" :data-ok="newPassword === confirmPassword">
              {{ passwordMatchText }}
            </p>
          </div>
        </template>

        <p v-if="message" role="alert" class="auth-feedback error">
          <Icon name="info" :size="16" />{{ message }}
        </p>
        <button
          type="submit"
          class="accent full"
          :disabled="locking || (setup?.required && (Boolean(passwordIssue) || setupTokenMissing))"
        >
          <Icon name="arrowRight" class="auth-submit-icon" :size="14" />
          {{ setup?.required ? t('auth.setupSubmit') : t('auth.loginSubmit') }}
        </button>
      </form>
    </main>
  </div>
</template>
