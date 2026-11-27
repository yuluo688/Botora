<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { deleteWebsiteLogin, listWebsiteLogins, saveWebsiteLogin } from '@/api'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { ApiError, type Bot, type WebsiteLogin } from '@/types'
import { formatErrorMessage } from '@/utils/format'

const props = defineProps<{ bots: Bot[] }>()
const emit = defineEmits<{ close: []; subpage: [title: string]; dirtyChange: [dirty: boolean]; busyChange: [busy: boolean]; expired: [] }>()

const items = ref<WebsiteLogin[]>([])
const editing = ref<WebsiteLogin | null>(null)
const draft = ref<{ name: string; loginURL: string; botID: string; username: string; password: string } | null>(null)
const updateAccount = ref(false)
const passwordVisible = ref(false)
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
watch([draft, editing], () => {
  emit('subpage', draft.value ? (editing.value ? '编辑凭据' : '新增凭据') : '')
})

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
  passwordVisible.value = false
  error.value = notice.value = ''
}

function closeForm(): void {
  if (draft.value) draft.value.password = draft.value.username = ''
  draft.value = null
  editing.value = null
  updateAccount.value = false
  passwordVisible.value = false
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
  <div v-if="draft" class="settings-subpage-head">
    <button type="button" class="icon-button settings-back-btn" aria-label="返回密码库" :disabled="busy" @click="closeForm"><Icon name="left" :size="18" /></button>
    <h3>{{ editing ? '编辑凭据' : '新增凭据' }}</h3>
  </div>
  <div v-else class="settings-panel-head">
    <h3>登录凭据</h3>
    <button v-if="loaded" type="button" class="accent" :disabled="!bots.length || busy" @click="openForm(null)"><Icon name="plus" :size="14" />新增凭据</button>
  </div>

  <p v-if="error" class="error small" role="alert">{{ error }}</p>
  <p v-else-if="notice" class="settings-notice small" role="status">{{ notice }}</p>
  <form v-if="draft" class="website-login-form" autocomplete="off" @submit.prevent="save">
    <div class="settings-form-columns">
      <section class="modal-card">
        <h4>授权范围</h4>
        <div class="modal-card-content">
          <div class="settings-grid-2">
            <label class="modal-field">
              <span>名称</span>
              <input id="vault-name" v-model="draft.name" :disabled="busy" maxlength="80" required>
            </label>
            <div class="modal-field">
              <label for="vault-bot">授权 Bot</label>
              <DarkSelect id="vault-bot" v-model="draft.botID" :options="botOptions" :disabled="busy" placeholder="选择 Bot" />
            </div>
          </div>
          <label class="modal-field">
            <span>登录页地址</span>
            <input id="vault-login-url" v-model="draft.loginURL" :disabled="busy" type="url" maxlength="2048" placeholder="https://example.com/login" required>
          </label>
          <p class="settings-hint">只匹配网站、端口和路径。</p>
        </div>
      </section>
      <section class="modal-card">
        <h4>登录信息</h4>
        <div class="modal-card-content">
          <label v-if="editing && !scopeChanged" class="website-login-check">
            <input v-model="updateAccount" type="checkbox" :disabled="busy">更新登录账号
          </label>
          <label v-if="requiresPassword" class="modal-field">
            <span>登录账号（选填）</span>
            <input id="vault-username" v-model="draft.username" :disabled="busy" maxlength="512" autocomplete="off">
          </label>
          <div class="modal-field">
            <label for="vault-password">登录密码</label>
            <div class="input-with-action">
              <input
                id="vault-password"
                v-model="draft.password"
                :disabled="busy"
                :required="requiresPassword"
                :placeholder="requiresPassword ? '输入密码' : '留空保留当前密码'"
                :type="passwordVisible ? 'text' : 'password'"
                maxlength="1024"
                autocomplete="new-password"
              >
              <button type="button" class="input-visibility-btn" :aria-label="passwordVisible ? '隐藏登录密码' : '显示登录密码'" @click="passwordVisible = !passwordVisible">
                {{ passwordVisible ? '隐藏' : '显示' }}
              </button>
            </div>
          </div>
        </div>
      </section>
    </div>
    <footer class="settings-footer">
      <div class="settings-footer-actions">
        <button type="button" :disabled="busy" @click="closeForm">取消</button>
        <button type="submit" class="accent" :disabled="busy || !canSave">{{ busy ? '保存中…' : '保存凭据' }}</button>
      </div>
    </footer>
  </form>

  <template v-else>
    <div v-if="loading" class="settings-state-card" role="status"><p>正在读取密码库…</p></div>
    <div v-else-if="!loaded" class="settings-state-card"><button type="button" @click="load">重新读取</button></div>
    <div v-else-if="!items.length" class="settings-state-card">
      <p class="muted">{{ bots.length ? '还没有保存的登录凭据。' : '创建 Bot 后即可授权它使用登录凭据。' }}</p>
    </div>
    <div v-else class="settings-table">
      <table aria-label="登录凭据">
        <thead><tr><th>名称</th><th>登录页地址</th><th>授权 Bot</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-for="item in items" :key="item.id">
            <th scope="row">{{ item.name }}</th>
            <td><span class="settings-cell-text" :title="item.login_url">{{ item.login_url }}</span></td>
            <td>{{ item.bot_name }}<small v-if="item.bot_archived" class="muted">授权暂停</small></td>
            <td class="settings-table-controls">
              <button type="button" class="text-button settings-danger-action" :disabled="busy" @click="deleteError = ''; deleteTarget = item">删除</button>
              <button type="button" :disabled="busy" @click="openForm(item)">编辑</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <footer class="settings-footer">
      <div class="settings-footer-actions"><button type="button" :disabled="busy" @click="emit('close')">完成</button></div>
    </footer>
  </template>
  <ConfirmDialog
    v-if="deleteTarget"
    title="删除登录凭据"
    :text="'删除「' + deleteTarget.name + '」将撤销这条凭据的自动登录授权。'"
    confirm="删除凭据"
    icon="lock"
    :busy="busy"
    :error="deleteError"
    @close="deleteTarget = null"
    @confirm="remove"
  />
</template>
