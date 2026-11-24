<script setup lang="ts">
import { ref } from 'vue'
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
}

defineExpose({ clearInputs })
</script>

<template>
  <div class="signin">
    <div class="signin-brand">
      <span class="brand-mark">
        <Icon name="brand-face" :size="36" />
      </span>
      <strong>BotHub</strong>
    </div>
    <main v-if="pending" class="panel login">正在连接 BotHub…</main>
    <main v-else class="panel login">
      <h1>{{ setup?.required ? '首次使用' : upgradePassword ? '更新管理员密码' : '登录' }}</h1>
      <p v-if="setup?.required || upgradePassword" class="muted">
        {{ setup?.required ? '设置管理员密码。' : '请设置符合 HTTPS 要求的新密码。' }}
      </p>
      <form @submit.prevent="handleSubmit">
        <template v-if="!setup?.required">
          <label for="password">{{ upgradePassword ? '当前管理员密码' : '管理员密码' }}</label>
          <input
            id="password"
            v-model="password"
            type="password"
            autocomplete="current-password"
            required
            :disabled="locking"
          >
        </template>
        <template v-if="setup?.required || upgradePassword">
          <label for="setup-password">
            新密码（至少 {{ setup?.password_minimum || 14 }} 个字符）
          </label>
          <input
            id="setup-password"
            v-model="newPassword"
            type="password"
            autocomplete="new-password"
            required
            :disabled="locking"
          >
          <label for="confirm-password">确认新密码</label>
          <input
            id="confirm-password"
            v-model="confirmPassword"
            type="password"
            autocomplete="new-password"
            required
            :disabled="locking"
          >
        </template>
        <p
          v-if="setup?.required && setup.setup_link_required && !setupToken"
          class="muted small"
        >
          请从服务启动日志打开一次性 HTTPS 初始化链接。密码仍在网页中设置。
        </p>
        <p v-if="message" role="alert" class="error">{{ message }}</p>
        <button
          class="accent full"
          :disabled="locking || (setup?.required && setup.setup_link_required && !setupToken)"
        >
          <Icon name="arrowRight" :size="13" />
          {{
            setup?.required
              ? '设置密码并进入'
              : upgradePassword
                ? '更新密码并登录'
                : '登录'
          }}
        </button>
      </form>
    </main>
  </div>
</template>
