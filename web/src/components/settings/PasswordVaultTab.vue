<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import {
  deletePersonalVaultEntry,
  deleteWebsiteLogin,
  listPersonalVaultEntries,
  listWebsiteLogins,
  readPersonalVaultEntry,
  savePersonalVaultEntry,
  saveWebsiteLogin,
} from '@/api'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/common/Icon.vue'
import { getResolvedLocale, useLocale } from '@/composables/useLocale'
import { ApiError, type PersonalVaultEntry, type PersonalVaultField, type PersonalVaultSummary, type WebsiteLogin } from '@/types'
import { formatErrorMessage } from '@/utils/format'

defineProps<{ page?: boolean }>()

const emit = defineEmits<{ close: []; subpage: [title: string]; dirtyChange: [dirty: boolean]; busyChange: [busy: boolean]; expired: [] }>()

const { t } = useLocale()

type Category = 'login' | 'personal'
type PersonalFieldDraft = PersonalVaultField & { key: number }

const maxPersonalFields = 16
const category = ref<Category>('login')
const panels = reactive({
  login: { loading: false, loaded: false, error: '', notice: '' },
  personal: { loading: false, loaded: false, error: '', notice: '' },
})
const panel = computed(() => panels[category.value])
const logins = ref<WebsiteLogin[]>([])
const personalEntries = ref<PersonalVaultSummary[]>([])
const editing = ref<WebsiteLogin | null>(null)
const draft = ref<{ name: string; loginURL: string; username: string; password: string } | null>(null)
const personalEditing = ref<PersonalVaultEntry | null>(null)
const personalDraft = ref<{ name: string; fields: PersonalFieldDraft[] } | null>(null)
const updateAccount = ref(false)
const passwordVisible = ref(false)
const deleteTarget = ref<PersonalVaultSummary | null>(null)
const busy = ref(false)
const deleteError = ref('')
let nextFieldKey = 0

const loginPageChanged = computed(() => !!editing.value && draft.value?.loginURL.trim() !== editing.value.login_url)
const requiresPassword = computed(() => !editing.value || loginPageChanged.value || updateAccount.value)
const loginDirty = computed(() => !!draft.value && (
  draft.value.name !== (editing.value?.name ?? '') ||
  draft.value.loginURL !== (editing.value?.login_url ?? '') ||
  updateAccount.value || Boolean(draft.value.username || draft.value.password)
))
const canSaveLogin = computed(() => draft.value &&
  draft.value.name.trim() && draft.value.loginURL.trim() &&
  (!requiresPassword.value || draft.value.password))
const personalDirty = computed(() => {
  const values = personalDraft.value
  const previous = personalEditing.value
  if (!values) return false
  if (!previous) return Boolean(values.name || values.fields.some(({ label, value }) => label || value))
  return values.name !== previous.name || values.fields.length !== previous.fields.length ||
    values.fields.some(({ label, value }, index) => label !== previous.fields[index]?.label || value !== previous.fields[index]?.value)
})
const canSavePersonal = computed(() => personalDraft.value?.name.trim() &&
  personalDraft.value.fields.every(({ label, value }) => label.trim() && value.trim()))
const formTitle = computed(() => {
  if (draft.value) return editing.value ? t('vault.titleEditLogin') : t('vault.titleNewLogin')
  if (personalDraft.value) return personalEditing.value ? t('vault.titleEditPersonal') : t('vault.titleNewPersonal')
  return ''
})

watch(() => loginDirty.value || personalDirty.value, (value) => emit('dirtyChange', value))
watch(busy, (value) => emit('busyChange', value))
watch(formTitle, (value) => emit('subpage', value))

function failure(err: unknown): string {
  if (err instanceof ApiError && err.status === 401) emit('expired')
  return formatErrorMessage(err)
}

function compareNames(a: PersonalVaultSummary, b: PersonalVaultSummary): number {
  return a.name.localeCompare(b.name, getResolvedLocale())
}

async function load(): Promise<void> {
  const kind = category.value
  const state = panels[kind]
  if (state.loading) return
  state.loading = true
  state.loaded = false
  state.error = state.notice = ''
  try {
    if (kind === 'login') {
      logins.value = await listWebsiteLogins()
    } else {
      personalEntries.value = (await listPersonalVaultEntries()).sort(compareNames)
    }
    state.loaded = true
  } catch (err) {
    state.error = failure(err)
  } finally {
    state.loading = false
  }
}

function selectCategory(kind: Category): void {
  if (category.value === kind || busy.value) return
  category.value = kind
  void load()
}

function openLoginForm(item: WebsiteLogin | null): void {
  editing.value = item
  draft.value = {
    name: item?.name ?? '',
    loginURL: item?.login_url ?? '',
    username: '',
    password: '',
  }
  updateAccount.value = false
  passwordVisible.value = false
  panel.value.error = panel.value.notice = ''
}

function fieldDraft(field: PersonalVaultField = { label: '', value: '' }): PersonalFieldDraft {
  return { ...field, key: nextFieldKey++ }
}

async function openPersonalForm(item?: PersonalVaultSummary): Promise<void> {
  if (busy.value) return
  panel.value.error = panel.value.notice = ''
  if (!item) {
    personalDraft.value = { name: '', fields: [fieldDraft()] }
    return
  }
  busy.value = true
  try {
    const entry = await readPersonalVaultEntry(item.id)
    const { fields, ...summary } = entry
    personalEntries.value = personalEntries.value.map((previous) => previous.id === entry.id ? summary : previous).sort(compareNames)
    personalEditing.value = entry
    personalDraft.value = { name: summary.name, fields: fields.map(fieldDraft) }
  } catch (err) {
    panel.value.error = failure(err)
  } finally {
    busy.value = false
  }
}

function closeForm(): void {
  if (draft.value) draft.value.password = draft.value.username = ''
  draft.value = null
  editing.value = null
  personalDraft.value = null
  personalEditing.value = null
  updateAccount.value = false
  passwordVisible.value = false
  panel.value.error = ''
}

async function saveLogin(): Promise<void> {
  const values = draft.value
  const previous = editing.value
  if (!values || !canSaveLogin.value || busy.value) return
  busy.value = true
  panel.value.error = ''
  try {
    const item = await saveWebsiteLogin({
      name: values.name.trim(),
      login_url: values.loginURL.trim(),
      username: requiresPassword.value ? values.username : undefined,
      password: values.password || undefined,
      revision: previous?.revision,
    }, previous?.id)
    logins.value = [...logins.value.filter(({ id }) => id !== item.id), item].sort(compareNames)
    closeForm()
    panel.value.notice = t('vault.savedLogin')
  } catch (err) {
    panel.value.error = failure(err)
  } finally {
    busy.value = false
  }
}

async function savePersonal(): Promise<void> {
  const values = personalDraft.value
  const previous = personalEditing.value
  if (!values || !canSavePersonal.value || busy.value) return
  busy.value = true
  panel.value.error = ''
  try {
    const item = await savePersonalVaultEntry({
      name: values.name.trim(),
      fields: values.fields.map(({ label, value }) => ({ label: label.trim(), value })),
      revision: previous?.revision,
    }, previous?.id)
    personalEntries.value = [...personalEntries.value.filter(({ id }) => id !== item.id), item].sort(compareNames)
    closeForm()
    panel.value.notice = t('vault.savedPersonal')
  } catch (err) {
    panel.value.error = failure(err)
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
    if (category.value === 'login') {
      await deleteWebsiteLogin(item.id, item.revision)
      logins.value = logins.value.filter(({ id }) => id !== item.id)
      panel.value.notice = t('vault.deletedLogin')
    } else {
      await deletePersonalVaultEntry(item.id, item.revision)
      personalEntries.value = personalEntries.value.filter(({ id }) => id !== item.id)
      panel.value.notice = t('vault.deletedPersonal')
    }
    deleteTarget.value = null
  } catch (err) {
    deleteError.value = failure(err)
  } finally {
    busy.value = false
  }
}

onMounted(() => void load())

defineExpose({ closeForm })
</script>

<template>
  <div v-if="formTitle" class="settings-subpage-head">
    <button type="button" class="icon-button settings-back-btn" :aria-label="t('vault.backAria')" :disabled="busy" @click="closeForm"><Icon name="left" :size="18" /></button>
    <h3>{{ formTitle }}</h3>
  </div>
  <div v-else class="settings-panel-head">
    <div class="visual-tabs vault-categories" role="group" :aria-label="t('vault.categoriesAria')">
      <button type="button" :aria-pressed="category === 'login'" :disabled="busy" @click="selectCategory('login')">{{ t('vault.catLogin') }}</button>
      <button type="button" :aria-pressed="category === 'personal'" :disabled="busy" @click="selectCategory('personal')">{{ t('vault.catPersonal') }}</button>
    </div>
    <template v-if="panel.loaded">
      <button v-if="category === 'login'" type="button" class="accent" :disabled="busy" @click="openLoginForm(null)"><Icon name="plus" :size="14" />{{ t('vault.addLogin') }}</button>
      <button v-else type="button" class="accent" :disabled="busy" @click="openPersonalForm()"><Icon name="plus" :size="14" />{{ t('vault.addPersonal') }}</button>
    </template>
  </div>

  <p v-if="panel.error" class="error small" role="alert">{{ panel.error }}</p>
  <p v-else-if="panel.notice" class="settings-notice small" role="status">{{ panel.notice }}</p>
  <form v-if="draft" class="website-login-form" autocomplete="off" @submit.prevent="saveLogin">
    <div class="settings-form-columns">
      <section class="modal-card">
        <h4>{{ t('vault.sectionCred') }}</h4>
        <div class="modal-card-content">
          <label class="modal-field">
            <span>{{ t('workspace.colName') }}</span>
            <input id="vault-name" v-model="draft.name" :disabled="busy" maxlength="80" required>
          </label>
          <label class="modal-field">
            <span>{{ t('vault.loginUrl') }}</span>
            <input id="vault-login-url" v-model="draft.loginURL" :disabled="busy" type="url" maxlength="2048" placeholder="https://example.com/login" required>
          </label>
          <p class="settings-hint">{{ t('vault.loginUrlHint') }}</p>
        </div>
      </section>
      <section class="modal-card">
        <h4>{{ t('vault.sectionLoginInfo') }}</h4>
        <div class="modal-card-content">
          <label v-if="editing && !loginPageChanged" class="website-login-check">
            <input v-model="updateAccount" type="checkbox" :disabled="busy">{{ t('vault.updateAccount') }}
          </label>
          <label v-if="requiresPassword" class="modal-field">
            <span>{{ t('vault.accountOptional') }}</span>
            <input id="vault-username" v-model="draft.username" :disabled="busy" maxlength="512" autocomplete="off">
          </label>
          <div class="modal-field">
            <label for="vault-password">{{ t('vault.loginPassword') }}</label>
            <div class="input-with-action">
              <input
                id="vault-password"
                v-model="draft.password"
                :disabled="busy"
                :required="requiresPassword"
                :placeholder="requiresPassword ? t('vault.enterPassword') : t('vault.keepPassword')"
                :type="passwordVisible ? 'text' : 'password'"
                maxlength="1024"
                autocomplete="new-password"
              >
              <button type="button" class="input-visibility-btn" :aria-label="passwordVisible ? t('vault.hideLoginPassword') : t('vault.showLoginPassword')" @click="passwordVisible = !passwordVisible">
                {{ passwordVisible ? t('auth.hide') : t('auth.show') }}
              </button>
            </div>
          </div>
        </div>
      </section>
    </div>
    <footer class="settings-footer">
      <div class="settings-footer-actions">
        <button type="button" :disabled="busy" @click="closeForm">{{ t('common.cancel') }}</button>
        <button type="submit" class="accent" :disabled="busy || !canSaveLogin">{{ busy ? t('vault.saving') : t('vault.saveLogin') }}</button>
      </div>
    </footer>
  </form>
  <form v-else-if="personalDraft" class="personal-vault-form" autocomplete="off" @submit.prevent="savePersonal">
    <div class="settings-form-columns">
      <div class="modal-card">
        <div class="modal-card-content">
          <label class="modal-field">
            <span>{{ t('vault.personalName') }}</span>
            <input id="vault-personal-name" v-model="personalDraft.name" :disabled="busy" maxlength="80" :placeholder="t('vault.personalNamePlaceholder')" spellcheck="false" required>
          </label>
          <div v-for="(field, index) in personalDraft.fields" :key="field.key" class="vault-personal-field">
            <label class="modal-field">
              <span>{{ t('vault.fieldName') }}</span>
              <input v-model="field.label" :disabled="busy" maxlength="40" :placeholder="t('vault.fieldNamePlaceholder')" spellcheck="false" required>
            </label>
            <label class="modal-field">
              <span>{{ t('vault.fieldContent') }}</span>
              <textarea v-model="field.value" :disabled="busy" rows="2" maxlength="1024" spellcheck="false" required />
            </label>
            <button
              v-if="personalDraft.fields.length > 1"
              type="button"
              class="icon-button"
              :aria-label="t('vault.removeFieldAria', { index: index + 1 })"
              :disabled="busy"
              @click="personalDraft.fields.splice(index, 1)"
            ><Icon name="delete" :size="16" /></button>
          </div>
          <button type="button" class="vault-add-field" :disabled="busy || personalDraft.fields.length >= maxPersonalFields" @click="personalDraft.fields.push(fieldDraft())">
            <Icon name="plus" :size="14" />{{ t('vault.addField') }}
          </button>
        </div>
      </div>
    </div>
    <footer class="settings-footer">
      <div class="settings-footer-actions">
        <button type="button" :disabled="busy" @click="closeForm">{{ t('common.cancel') }}</button>
        <button type="submit" class="accent" :disabled="busy || !canSavePersonal">{{ busy ? t('vault.saving') : t('vault.savePersonal') }}</button>
      </div>
    </footer>
  </form>

  <template v-else>
    <div v-if="panel.loading" class="settings-state-card" role="status"><p>{{ t('vault.loading') }}</p></div>
    <div v-else-if="!panel.loaded" class="settings-state-card"><button type="button" @click="load">{{ t('vault.reload') }}</button></div>
    <template v-else-if="category === 'login'">
      <p class="settings-hint">{{ t('vault.loginEmptyHint') }}</p>
      <div v-if="!logins.length" class="settings-state-card">
        <p class="muted">{{ t('vault.loginEmpty') }}</p>
      </div>
      <div v-else class="settings-table website-logins-table">
        <table :aria-label="t('vault.catLogin')">
          <thead><tr><th>{{ t('workspace.colName') }}</th><th>{{ t('vault.loginUrl') }}</th><th>{{ t('globalRoutines.colActions') }}</th></tr></thead>
          <tbody>
            <tr v-for="item in logins" :key="item.id">
              <th scope="row">{{ item.name }}</th>
              <td><span class="settings-cell-text" :title="item.login_url">{{ item.login_url }}</span></td>
              <td class="settings-table-controls">
                <button type="button" class="text-button settings-danger-action" :disabled="busy" @click="deleteError = ''; deleteTarget = item">{{ t('common.delete') }}</button>
                <button type="button" :disabled="busy" @click="openLoginForm(item)">{{ t('common.edit') }}</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
    <div v-else-if="!personalEntries.length" class="settings-state-card">
      <p class="muted">{{ t('vault.personalEmpty') }}</p>
    </div>
    <div v-else class="settings-table personal-vault-table">
      <table :aria-label="t('vault.catPersonal')">
        <thead><tr><th>{{ t('vault.personalName') }}</th><th>{{ t('globalRoutines.colActions') }}</th></tr></thead>
        <tbody>
          <tr v-for="item in personalEntries" :key="item.id">
            <th scope="row">{{ item.name }}</th>
            <td class="settings-table-controls">
              <button type="button" class="text-button settings-danger-action" :disabled="busy" @click="deleteError = ''; deleteTarget = item">{{ t('common.delete') }}</button>
              <button type="button" :disabled="busy" @click="openPersonalForm(item)">{{ t('vault.view') }}</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <footer v-if="!page" class="settings-footer">
      <div class="settings-footer-actions"><button type="button" :disabled="busy" @click="emit('close')">{{ t('common.done') }}</button></div>
    </footer>
  </template>
  <ConfirmDialog
    v-if="deleteTarget"
    :title="category === 'login' ? t('vault.deleteLoginTitle') : t('vault.deletePersonalTitle')"
    :text="category === 'login' ? t('vault.deleteLoginText', { name: deleteTarget.name }) : t('vault.deletePersonalText', { name: deleteTarget.name })"
    :confirm="category === 'login' ? t('vault.deleteLoginConfirm') : t('vault.deletePersonalConfirm')"
    icon="lock"
    :busy="busy"
    :error="deleteError"
    @close="deleteTarget = null"
    @confirm="remove"
  />
</template>
