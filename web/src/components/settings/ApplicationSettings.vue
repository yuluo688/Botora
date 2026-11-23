<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { changeAdminPassword, getAppSettings, saveAppSettings } from '@/api'
import Icon from '@/components/common/Icon.vue'
import { formatErrorMessage } from '@/utils/format'
import { ApiError, type AppSettings, type ModelConfig, type SessionInfo } from '@/types'

defineProps<{
  session: SessionInfo
}>()

const emit = defineEmits<{
  close: []
  session: [session: SessionInfo]
  expired: []
}>()

const dialog = ref<HTMLDialogElement | null>(null)
const form = ref<AppSettings | null>(null)
const busy = ref(false)
const error = ref('')
const notice = ref('')
const passwordNotice = ref('')
const advanced = ref<HTMLDetailsElement | null>(null)
const current = ref('')
const next = ref('')
const confirmPassword = ref('')
const modelList = ref('')

let disabledModel: ModelConfig | null = null

const blankModel = (): ModelConfig => ({
  endpoint: '',
  model: '',
  models: [],
  protocol: 'responses',
  reasoning_effort: '',
  api_key: '',
  include_encrypted_reasoning: false,
})

const modelOptions = computed(() =>
  Array.from(
    new Set(
      modelList.value
        .split('\n')
        .map((s) => s.trim())
        .filter(Boolean),
    ),
  ),
)

function handleModelToggle(event: Event): void {
  if (!form.value) return
  const enabled = (event.target as HTMLInputElement | null)?.checked ?? false
  if (enabled) {
    form.value.production_model = disabledModel ?? blankModel()
  } else {
    disabledModel = form.value.production_model ?? null
    form.value.production_model = null
  }
}

function handleProtocolChange(event: Event): void {
  if (!form.value?.production_model) return
  form.value.production_model.protocol =
    ((event.target as HTMLSelectElement | null)?.value as ModelConfig['protocol']) ||
    'responses'
}

function handleModelListInput(event: Event): void {
  modelList.value = (event.target as HTMLTextAreaElement | null)?.value ?? ''
  const model = form.value?.production_model
  if (model && modelOptions.value.length && !modelOptions.value.includes(model.model)) {
    model.model = modelOptions.value[0]
  }
}

function handleContextTokensInput(event: Event): void {
  if (!form.value?.production_model) return
  const input = event.target as HTMLInputElement | null
  form.value.production_model.context_tokens = input?.valueAsNumber || 0
}

function handleCancel(event: Event): void {
  if (busy.value) event.preventDefault()
}

function handleAdvancedInvalid(): void {
  if (advanced.value) advanced.value.open = true
}

async function run(action: () => Promise<void>): Promise<void> {
  if (busy.value) return
  busy.value = true
  error.value = ''
  notice.value = ''
  passwordNotice.value = ''
  try {
    await action()
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else error.value = formatErrorMessage(err)
  } finally {
    busy.value = false
  }
}

function receive(data: { settings: AppSettings; session: SessionInfo }): void {
  form.value = data.settings
  const model = form.value.production_model
  modelList.value = (model?.models ?? []).join('\n')
  disabledModel = null
}

const load = (): void => {
  void run(async () => receive(await getAppSettings()))
}

function save(): void {
  void run(async () => {
    if (!form.value) return
    const model = form.value.production_model
    const data = await saveAppSettings({
      ...form.value,
      production_model: model
        ? {
            ...model,
            models: modelOptions.value,
            context_tokens: model.context_tokens || 0,
          }
        : null,
    })
    receive(data)
    emit('session', data.session)
    notice.value = '应用设置已保存。新领取的任务会使用新设置。'
  })
}

function updatePassword(): void {
  void run(async () => {
    if (next.value !== confirmPassword.value) {
      throw new Error('两次输入的密码不一致')
    }
    const updatedSession = await changeAdminPassword({
      current_password: current.value,
      new_password: next.value,
      confirm_password: confirmPassword.value,
    })
    current.value = ''
    next.value = ''
    confirmPassword.value = ''
    emit('session', updatedSession)
    passwordNotice.value = '密码已更新，其他会话已退出。'
  })
}

onMounted(() => {
  dialog.value?.showModal?.()
  load()
})
</script>

<template>
  <dialog
    ref="dialog"
    class="bot-dialog app-settings"
    aria-labelledby="app-settings-title"
    @close="emit('close')"
    @cancel="handleCancel"
  >
    <header class="section-header">
      <h2 id="app-settings-title">应用设置</h2>
      <button
        type="button"
        class="icon-button"
        aria-label="关闭应用设置"
        :disabled="busy"
        @click="dialog?.close()"
      >
        <Icon name="close" />
      </button>
    </header>
    <p v-if="!form && !error" class="muted">正在读取设置…</p>
    <button v-if="!form && error" type="button" :disabled="busy" @click="load">
      重新读取设置
    </button>

    <form v-if="form" class="bot-settings settings-model" autocomplete="off" @submit.prevent="save">
      <h3>对话模型</h3>
      <label class="settings-toggle">
        <input
          id="model-enabled"
          type="checkbox"
          :checked="!!form.production_model"
          :disabled="busy"
          @change="handleModelToggle"
        >
        启用对话模型
      </label>

      <div v-if="form.production_model" class="bot-settings settings-fields">
        <label for="model-protocol">API 协议</label>
        <select
          id="model-protocol"
          :value="form.production_model.protocol || 'responses'"
          :disabled="busy"
          @change="handleProtocolChange"
        >
          <option value="responses">OpenAI Responses</option>
          <option value="chat_completions">OpenAI 兼容 Chat Completions</option>
        </select>

        <label for="model-endpoint">API 地址</label>
        <input
          id="model-endpoint"
          v-model="form.production_model.endpoint"
          inputmode="url"
          maxlength="2048"
          placeholder="https://服务商地址/v1"
          aria-describedby="model-endpoint-help"
          :disabled="busy"
          required
        >
        <p id="model-endpoint-help" class="muted small">
          填写 /v1 基础地址或所选协议的完整地址。更换地址或协议需重新填写密钥；外部模型服务须用 HTTPS。
        </p>

        <template v-if="modelOptions.length">
          <label for="model-select">当前模型</label>
          <select id="model-select" v-model="form.production_model.model" :disabled="busy" required>
            <option v-for="name in modelOptions" :key="name" :value="name">{{ name }}</option>
          </select>
        </template>
        <template v-else>
          <label for="model-name">模型 ID</label>
          <input
            id="model-name"
            v-model.trim="form.production_model.model"
            maxlength="256"
            placeholder="服务商提供的模型名称"
            :disabled="busy"
            required
          >
        </template>

        <label for="model-key">API Key</label>
        <input
          id="model-key"
          v-model="form.production_model.api_key"
          type="password"
          maxlength="2048"
          placeholder="已有密钥留空保留；更换地址需重填"
          :disabled="busy"
          autocomplete="new-password"
        >

        <details
          ref="advanced"
          class="settings-section model-advanced"
          @invalid.capture="handleAdvancedInvalid"
        >
          <summary>更多模型选项</summary>
          <label for="model-list">同一服务的模型 ID（每行一个）</label>
          <textarea
            id="model-list"
            :value="modelList"
            rows="3"
            placeholder="留空则使用单模型"
            :disabled="busy"
            @input="handleModelListInput"
          />
          <label for="model-window">上下文窗口（可选）</label>
          <input
            id="model-window"
            :value="form.production_model.context_tokens || ''"
            type="number"
            min="16384"
            max="1048576"
            step="1"
            placeholder="不确定时留空"
            :disabled="busy"
            @input="handleContextTokensInput"
          >
          <label for="model-effort">思考程度</label>
          <select id="model-effort" v-model="form.production_model.reasoning_effort" :disabled="busy">
            <option value="">服务商默认</option>
            <option value="none">关闭（none）</option>
            <option value="minimal">最少（minimal）</option>
            <option value="low">低（low）</option>
            <option value="medium">中（medium）</option>
            <option value="high">高（high）</option>
            <option value="xhigh">超高（xhigh）</option>
            <option value="max">最高（max）</option>
          </select>
          <p class="muted small">
            是否支持各档位取决于服务商和模型；不支持时请改为默认或可用档位。
          </p>
          <label v-if="form.production_model.protocol !== 'chat_completions'" class="settings-toggle">
            <input
              v-model="form.production_model.include_encrypted_reasoning"
              type="checkbox"
              :disabled="busy"
            >
            包含加密推理（服务商要求时启用）
          </label>
        </details>
      </div>

      <p class="muted small">
        仅支持文本和函数工具调用；密钥保存后不回显，模型切换在保存后生效。
      </p>
      <p v-if="notice" class="settings-notice" role="status">{{ notice }}</p>
      <button id="save-app-settings" type="submit" class="accent" :disabled="busy">
        {{ busy ? '正在处理…' : '保存应用设置' }}
      </button>
    </form>

    <details class="settings-section password-settings">
      <summary>管理员密码</summary>
      <form class="bot-settings" @submit.prevent="updatePassword">
        <label for="current-password">当前密码</label>
        <input
          id="current-password"
          v-model="current"
          type="password"
          autocomplete="current-password"
          required
          :disabled="busy"
        >
        <label for="next-password">新密码（至少 {{ session.password_minimum }} 个字符）</label>
        <input
          id="next-password"
          v-model="next"
          type="password"
          autocomplete="new-password"
          required
          :disabled="busy"
        >
        <label for="confirm-next-password">确认新密码</label>
        <input
          id="confirm-next-password"
          v-model="confirmPassword"
          type="password"
          autocomplete="new-password"
          required
          :disabled="busy"
        >
        <button :disabled="busy">更新密码</button>
      </form>
      <p v-if="passwordNotice" class="settings-notice" role="status">{{ passwordNotice }}</p>
    </details>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
  </dialog>
</template>
