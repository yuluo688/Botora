<script setup lang="ts">
import { computed, ref } from 'vue'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import Icon from '@/components/common/Icon.vue'
import type { BotAppearance, SetupStatus } from '@/types'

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
const revealPasswords = ref(false)

const showcaseBots: ReadonlyArray<{ label: string; appearance: BotAppearance; state: 'idle' | 'working' | 'waiting' }> = [
  {
    label: '领航 · 六边',
    appearance: { color: 'lime', shape: 'hexagon', style: 'volume', eyes: 'curious', followState: true },
    state: 'idle',
  },
  {
    label: '执行 · 方糖',
    appearance: { color: 'sky', shape: 'square', style: 'volume', eyes: 'natural', followState: true },
    state: 'working',
  },
  {
    label: '协作 · 猫耳',
    appearance: { color: 'lavender', shape: 'cat', style: 'volume', eyes: 'sparkle', followState: true },
    state: 'idle',
  },
]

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
  revealPasswords.value = false
}

defineExpose({ clearInputs })
</script>

<template>
  <div class="signin">
    <div v-if="pending" class="panel login auth-connecting">
      <Icon name="brand-face" :size="28" />
      <span>正在连接 BotHub…</span>
    </div>

    <div v-else class="auth-shell">
      <section class="auth-stage" aria-label="BotHub 概览">
        <div class="auth-stage-brand">
          <span class="brand-mark">
            <Icon name="brand-face" :size="32" />
          </span>
          <div>
            <strong>BotHub</strong>
            <span class="muted small">自托管多 Bot 工作台</span>
          </div>
        </div>

        <div class="auth-mascot-row" aria-hidden="true">
          <div v-for="bot in showcaseBots" :key="bot.label" class="auth-mascot-tile">
            <BotAvatar :appearance="bot.appearance" :state="bot.state" />
          </div>
        </div>

        <h2 class="auth-stage-title">统一编排 · 实时人工接管</h2>
        <ul class="auth-highlights">
          <li><Icon name="globe" :size="14" /> <span>每个 Bot 独立浏览器会话与沙箱工作区</span></li>
          <li><Icon name="hand" :size="14" /> <span>遇登录、验证码或确认随时平滑接管并回交</span></li>
          <li><Icon name="lock" :size="14" /> <span>API 密钥与凭证仅本地 AES-GCM 加密保存</span></li>
        </ul>
      </section>

      <main class="panel login">
        <div class="auth-card-head">
          <h1>{{ setup?.required ? '首次初始化' : upgradePassword ? '更新管理员密码' : '解锁工作台' }}</h1>
          <p v-if="setup?.required || upgradePassword" class="muted small">
            {{ setup?.required ? '设置实例管理员密码以进入控制台。' : '请升级为符合当前安全长度的密码。' }}
          </p>
        </div>

        <form @submit.prevent="handleSubmit">
          <template v-if="!setup?.required">
            <label for="password">{{ upgradePassword ? '当前管理员密码' : '管理员密码' }}</label>
            <input
              id="password"
              v-model="password"
              :type="revealPasswords ? 'text' : 'password'"
              autocomplete="current-password"
              placeholder="输入管理员密码"
              required
              :disabled="locking"
            >
          </template>

          <template v-if="setup?.required || upgradePassword">
            <label for="setup-password">
              新密码（至少 {{ minLen }} 个字符）
            </label>
            <input
              id="setup-password"
              v-model="newPassword"
              :type="revealPasswords ? 'text' : 'password'"
              autocomplete="new-password"
              placeholder="输入新密码"
              required
              :disabled="locking"
            >
            <div v-if="newPassword" class="auth-strength">
              <div class="auth-strength-track">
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

            <label for="confirm-password">确认新密码</label>
            <input
              id="confirm-password"
              v-model="confirmPassword"
              :type="revealPasswords ? 'text' : 'password'"
              autocomplete="new-password"
              placeholder="再次输入新密码"
              required
              :disabled="locking"
            >
            <p
              v-if="passwordMatchText"
              class="small auth-match"
              :data-ok="newPassword === confirmPassword"
            >
              {{ passwordMatchText }}
            </p>
          </template>

          <p
            v-if="setup?.required && setup.setup_link_required && !setupToken"
            class="muted small"
          >
            请从服务启动日志打开一次性 HTTPS 初始化链接。
          </p>
          <p v-if="message" role="alert" class="error">{{ message }}</p>
          <button
            type="submit"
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

        <label class="auth-reveal-toggle">
          <input v-model="revealPasswords" type="checkbox">
          <span>显示输入内容</span>
        </label>
      </main>
    </div>
  </div>
</template>
