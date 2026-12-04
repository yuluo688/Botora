<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import AppLogo from '@/components/common/AppLogo.vue'
import Icon from '@/components/common/Icon.vue'
import type { SetupStatus } from '@/types'
import { describePasswordPolicy, passwordValidationError } from '@/utils/password'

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
  return newPassword.value === confirmPassword.value ? '两次输入一致' : '两次密码不一致'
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
      </div>

      <h1>{{ setup?.required ? '首次初始化' : '解锁工作台' }}</h1>
      <form class="auth-form" @submit.prevent="handleSubmit">
        <div v-if="!setup?.required" class="auth-field">
          <label for="password">管理员密码</label>
          <div class="input-with-action">
            <input
              id="password"
              v-model="password"
              :type="visible.password ? 'text' : 'password'"
              autocomplete="current-password"
              placeholder="输入密码"
              required
              :disabled="locking"
            >
            <button type="button" class="input-visibility-btn" :aria-label="visible.password ? '隐藏当前密码' : '显示当前密码'" @click="visible.password = !visible.password">
              {{ visible.password ? '隐藏' : '显示' }}
            </button>
          </div>
        </div>

        <template v-else>
          <div v-if="setup?.setup_link_required && !setupToken" class="auth-field">
            <label for="setup-code">一次性初始化码</label>
            <input
              id="setup-code"
              v-model="setupCode"
              type="password"
              autocomplete="off"
              placeholder="从服务启动日志复制"
              required
              :disabled="locking"
            >
          </div>

          <div class="auth-field">
            <label for="setup-password">新密码</label>
            <div class="input-with-action">
              <input
                id="setup-password"
                v-model="newPassword"
                :type="visible.next ? 'text' : 'password'"
                autocomplete="new-password"
                placeholder="输入新密码"
                aria-describedby="setup-password-requirements"
                :minlength="minLen"
                required
                :disabled="locking"
              >
              <button type="button" class="input-visibility-btn" :aria-label="visible.next ? '隐藏新密码' : '显示新密码'" @click="visible.next = !visible.next">
                {{ visible.next ? '隐藏' : '显示' }}
              </button>
            </div>
            <p id="setup-password-requirements" class="small password-requirements" :data-ok="newPassword ? !passwordIssue : undefined">
              {{ newPassword ? (passwordIssue || '符合密码要求') : describePasswordPolicy(minLen) }}
            </p>
          </div>

          <div class="auth-field">
            <label for="confirm-password">确认新密码</label>
            <div class="input-with-action">
              <input
                id="confirm-password"
                v-model="confirmPassword"
                :type="visible.confirm ? 'text' : 'password'"
                autocomplete="new-password"
                placeholder="再次输入新密码"
                required
                :disabled="locking"
              >
              <button type="button" class="input-visibility-btn" :aria-label="visible.confirm ? '隐藏确认密码' : '显示确认密码'" @click="visible.confirm = !visible.confirm">
                {{ visible.confirm ? '隐藏' : '显示' }}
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
          {{ setup?.required ? '设置密码并进入' : '登录' }}
        </button>
      </form>
    </main>
  </div>
</template>
