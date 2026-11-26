<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { deleteWebsiteLogin, listWebsiteLogins, saveWebsiteLogin } from '@/api'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { ApiError, type Bot, type WebsiteLogin } from '@/types'
import { formatErrorMessage } from '@/utils/format'

const props = defineProps<{ bots: Bot[] }>()
const emit = defineEmits<{ dirtyChange: [dirty: boolean]; busyChange: [busy: boolean]; expired: [] }>()

const items = ref<WebsiteLogin[]>([])
const editing = ref<WebsiteLogin | null>(null)
const draft = ref<{ name: string; loginURL: string; botID: string; username: string; password: string } | null>(null)
const updateAccount = ref(false)
const deleteTarget = ref<WebsiteLogin | null>(null)
const loading = ref(false)
const loaded = ref(false)
const busy = ref(false)
const error = ref('')
const deleteError = ref('')
const notice = ref('')

const botOptions = computed(() => props.bots.map(({ id, name }) => ({ value: id, label: name })))
const scopeChanged = computed(() => !!editing.value &&
  (draft.value?.loginURL.trim() !== editing.value.login_url || draft.value?.botID !== editing.value.bot_id))
const requiresPassword = computed(() => !editing.value || scopeChanged.value || updateAccount.value)
const dirty = computed(() => !!draft.value && (
  draft.value.name !== (editing.value?.name ?? '') ||
  draft.value.loginURL !== (editing.value?.login_url ?? '') ||
  draft.value.botID !== (editing.value?.bot_id ?? '') ||
  updateAccount.value || Boolean(draft.value.username || draft.value.password)
))
const canSave = computed(() => draft.value &&
  draft.value.name.trim() && draft.value.loginURL.trim() &&
  botOptions.value.some((bot) => bot.value === draft.value?.botID) &&
  (!requiresPassword.value || draft.value.password))

watch(dirty, (value) => emit('dirtyChange', value))
watch(busy, (value) => emit('busyChange', value))

function failure(err: unknown): string {
  if (err instanceof ApiError && err.status === 401) emit('expired')
  return formatErrorMessage(err)
}

async function load(): Promise<void> {
  loading.value = true
  error.value = ''
  try {
    items.value = await listWebsiteLogins()
    loaded.value = true
  } catch (err) {
    error.value = failure(err)
  } finally {
    loading.value = false
  }
}

function openForm(item: WebsiteLogin | null): void {
  editing.value = item
  draft.value = {
    name: item?.name ?? '',
    loginURL: item?.login_url ?? '',
    botID: item?.bot_id ?? '',
    username: '',
    password: '',
  }
  updateAccount.value = false
  error.value = notice.value = ''
}

function closeForm(): void {
  if (draft.value) draft.value.password = draft.value.username = ''
  draft.value = null
  editing.value = null
  updateAccount.value = false
  error.value = ''
}

async function save(): Promise<void> {
  const values = draft.value
  const previous = editing.value
  if (!values || !canSave.value || busy.value) return
  busy.value = true
  error.value = ''
  try {
    const item = await saveWebsiteLogin({
      name: values.name.trim(),
      login_url: values.loginURL.trim(),
      bot_id: values.botID,
      username: requiresPassword.value ? values.username : undefined,
      password: values.password || undefined,
      revision: previous?.revision,
    }, previous?.id)
    items.value = [...items.value.filter(({ id }) => id !== item.id), item]
      .sort((a, b) => a.name.localeCompare(b.name, 'zh-CN'))
    closeForm()
    notice.value = '凭据已保存'
  } catch (err) {
    error.value = failure(err)
  } finally {
    busy.value = false
  }
}

async function remove(): Promise<void> {
  const item = deleteTarget.value
  if (!item || busy.value) return
  busy.value = true
  deleteError.value = ''
  try {
    await deleteWebsiteLogin(item.id, item.revision)
    items.value = items.value.filter(({ id }) => id !== item.id)
    deleteTarget.value = null
    notice.value = '凭据已删除'
  } catch (err) {
    deleteError.value = failure(err)
  } finally {
    busy.value = false
  }
}

onMounted(() => void load())
</script>

<template>
  <div class="settings-panel-head">
    <h3>{{ draft ? (editing ? '编辑凭据' : '新增凭据') : '密码库' }}</h3>
    <button
      v-if="!draft && loaded"
      type="button"
      class="accent"
      :disabled="!bots.length || busy"
      @click="openForm(null)"
    >
      <Icon name="plus" :size="14" /> 新增凭据
    </button>
  </div>

  <p v-if="error" class="error small" role="alert">{{ error }}</p>
  <p v-else-if="notice" class="settings-notice small" role="status">{{ notice }}</p>
  <form v-if="draft" class="settings-fields website-login-form" autocomplete="off" @submit.prevent="save">
    <div class="settings-field">
      <label for="vault-name">名称</label>
      <input id="vault-name" v-model="draft.name" :disabled="busy" maxlength="80" placeholder="例如 公司工单系统" required>
    </div>
    <div class="settings-field">
      <label for="vault-login-url">登录页地址</label>
      <input
        id="vault-login-url"
        v-model="draft.loginURL"
        :disabled="busy"
        type="url"
        maxlength="2048"
        placeholder="https://example.com/login"
        required
      >
      <p class="settings-hint muted">匹配当前页面的网站、端口和路径。查询参数和片段不会保存。</p>
    </div>
    <div class="settings-field">
      <label for="vault-bot">授权 Bot</label>
      <DarkSelect id="vault-bot" v-model="draft.botID" :options="botOptions" :disabled="busy" placeholder="选择可使用此凭据的 Bot" />
    </div>
    <label v-if="editing && !scopeChanged" class="website-login-check">
      <input v-model="updateAccount" type="checkbox" :disabled="busy"> 更新登录账号
    </label>
    <div v-if="requiresPassword" class="settings-field">
      <label for="vault-username">登录账号（选填）</label>
      <input id="vault-username" v-model="draft.username" :disabled="busy" maxlength="512" autocomplete="off">
    </div>
    <div class="settings-field">
      <label for="vault-password">登录密码</label>
      <input
        id="vault-password"
        v-model="draft.password"
        :disabled="busy"
        :required="requiresPassword"
        :placeholder="requiresPassword ? '' : '留空保留当前密码'"
        type="password"
        maxlength="1024"
        autocomplete="new-password"
      >
    </div>
    <div class="settings-footer-actions">
      <button type="button" :disabled="busy" @click="closeForm">取消</button>
      <button type="submit" class="accent" :disabled="busy || !canSave">{{ busy ? '保存中…' : '保存凭据' }}</button>
    </div>
  </form>

  <template v-else>
    <p class="settings-hint muted">授权的 Bot 可以用加密保存的凭据提交匹配的网页登录表单。密码库只向模型报告操作结果。</p>
    <div v-if="loading" class="settings-state-card" role="status"><p>正在读取密码库…</p></div>
    <button v-else-if="!loaded" type="button" @click="load">重新读取</button>
    <div v-else-if="!items.length" class="settings-state-card">
      <p class="muted">{{ bots.length ? '还没有保存的登录凭据。' : '创建 Bot 后即可授权它使用登录凭据。' }}</p>
    </div>
    <ul v-else class="website-login-list">
      <li v-for="item in items" :key="item.id" class="website-login-card">
        <div>
          <strong>{{ item.name }}</strong>
          <p class="muted small">{{ item.login_url }}</p>
          <p class="muted small">授权给 {{ item.bot_name }}{{ item.bot_archived ? '（已删除，授权暂停）' : '' }}</p>
        </div>
        <div class="settings-inline-tools">
          <button type="button" :disabled="busy" @click="openForm(item)">编辑</button>
          <button type="button" class="danger-button" :disabled="busy" @click="deleteError = ''; deleteTarget = item">删除</button>
        </div>
      </li>
    </ul>
  </template>
  <ConfirmDialog
    v-if="deleteTarget"
    title="删除登录凭据"
    :text="`删除「${deleteTarget.name}」将撤销这条凭据的自动登录授权。`"
    :busy="busy"
    :error="deleteError"
    @close="deleteTarget = null"
    @confirm="remove"
  />
</template>
