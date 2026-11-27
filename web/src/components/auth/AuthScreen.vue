<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import AppLogo from '@/components/common/AppLogo.vue'
import Icon from '@/components/common/Icon.vue'
import type { SetupStatus } from '@/types'

const props = withDefaults(
  defineProps<{
    pending: boolean
    setup: SetupStatus | null
    upgradePassword: boolean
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
}

const emit = defineEmits<{
  submit: [payload: AuthSubmitPayload]
}>()

const password = ref('')
const newPassword = ref('')
const confirmPassword = ref('')
const visible = reactive({ password: false, next: false, confirm: false })
const mobileVisible = computed({
  get: () => visible.password && visible.next && visible.confirm,
  set: (value) => Object.assign(visible, { password: value, next: value, confirm: value }),
})

const minLen = computed(() => props.setup?.password_minimum || 14)

const passwordStrength = computed(() => {
  const val = newPassword.value
  if (!val) return { level: 0, label: '' }
  let score = 0
  if (val.length >= minLen.value) score++
  if (val.length >= minLen.value + 4) score++
  if (/[A-Z]/.test(val) && /[a-z]/.test(val)) score++
  if (/[0-9]/.test(val) || /[^A-Za-z0-9]/.test(val)) score++
  if (val.length < minLen.value) return { level: 1, label: `还需 ${minLen.value - val.length} 位` }
  if (score <= 2) return { level: 2, label: '可用' }
  if (score === 3) return { level: 3, label: '较强' }
  return { level: 4, label: '极佳' }
})

const passwordMatchText = computed(() => {
  if (!confirmPassword.value) return ''
  return newPassword.value === confirmPassword.value ? '两次输入一致' : '两次密码不一致'
})

function handleSubmit(): void {
  emit('submit', {
    password: password.value,
    newPassword: newPassword.value,
    confirmPassword: confirmPassword.value,
  })
}

function clearInputs(): void {
  password.value = ''
  newPassword.value = ''
  confirmPassword.value = ''
  Object.assign(visible, { password: false, next: false, confirm: false })
}

defineExpose({ clearInputs })
</script>

<template>
  <div class="signin">
    <main class="panel login" :class="{ 'auth-connecting': pending, 'auth-unlock': !pending && !setup?.required && !upgradePassword }">
      <div class="auth-brand">
        <AppLogo :size="39" />
        <strong>Botora</strong>
      </div>

      <div v-if="pending" class="auth-progress" role="status">
        <span class="dot online" />正在连接 Botora…
      </div>
      <template v-else>
        <h1>{{ setup?.required ? '首次初始化' : upgradePassword ? '更新管理员密码' : '解锁工作台' }}</h1>
        <form class="auth-form" @submit.prevent="handleSubmit">
          <div v-if="!setup?.required" class="auth-field">
            <label for="password">{{ upgradePassword ? '当前管理员密码' : '管理员密码' }}</label>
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

          <template v-if="setup?.required || upgradePassword">
            <div class="auth-field">
              <label for="setup-password">新密码</label>
              <div class="input-with-action">
                <input
                  id="setup-password"
                  v-model="newPassword"
                  :type="visible.next ? 'text' : 'password'"
                  autocomplete="new-password"
                  :placeholder="minLen + ' 个字符起'"
                  :minlength="minLen"
                  required
                  :disabled="locking"
                >
                <button type="button" class="input-visibility-btn" :aria-label="visible.next ? '隐藏新密码' : '显示新密码'" @click="visible.next = !visible.next">
                  {{ visible.next ? '隐藏' : '显示' }}
                </button>
              </div>
              <div v-if="newPassword" class="auth-strength">
                <div class="auth-strength-track" aria-hidden="true">
                  <span
                    v-for="n in 4"
                    :key="n"
                    class="auth-strength-bar"
                    :data-active="n <= passwordStrength.level"
                    :data-level="passwordStrength.level"
                  />
                </div>
                <small class="muted">{{ passwordStrength.label }}</small>
              </div>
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

          <p v-if="setup?.required && setup.setup_link_required && !setupToken" class="auth-feedback auth-feedback-warn">
            <Icon name="info" :size="16" />请从服务启动日志打开一次性 HTTPS 初始化链接。
          </p>
          <p v-if="message" role="alert" class="auth-feedback error">
            <Icon name="info" :size="16" />{{ message }}
          </p>
          <button
            type="submit"
            class="accent full"
            :disabled="locking || (setup?.required && setup.setup_link_required && !setupToken)"
          >
            <Icon name="arrowRight" class="auth-submit-icon" :size="14" />
            {{ setup?.required ? '设置密码并进入' : upgradePassword ? '更新密码并登录' : '登录' }}
          </button>
          <label class="auth-mobile-reveal">
            <input v-model="mobileVisible" type="checkbox">显示输入内容
          </label>
        </form>
      </template>
    </main>
  </div>
</template>
