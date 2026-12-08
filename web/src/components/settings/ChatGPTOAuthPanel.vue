<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import {
  ackChatGPTOAuthWelcome,
  cancelChatGPTOAuthFlow,
  discoverChatGPTOAuthModels,
  getChatGPTOAuthFlow,
  getChatGPTOAuthState,
  logoutChatGPTOAuthAccount,
  removeChatGPTOAuthAccount,
  renameChatGPTOAuthAccount,
  startChatGPTOAuthFlow,
  submitChatGPTOAuthCallback,
} from '@/api'
import { ApiError } from '@/types'
import type {
  ChatGPTModelSummary,
  ChatGPTOAuthAccount,
  ChatGPTOAuthFlow,
  ChatGPTOAuthState,
} from '@/types'
import { useLocale } from '@/composables/useLocale'
import { formatErrorMessage } from '@/utils/format'
import { CHATGPT_USAGE_MANAGE_URL } from '@/utils/settings'
import Icon from '@/components/common/Icon.vue'

const props = defineProps<{
  state: ChatGPTOAuthState | null
  selectedAccountId: string
  busy?: boolean
}>()

const emit = defineEmits<{
  'update:selectedAccountId': [id: string]
  'update:state': [next: ChatGPTOAuthState]
  'models-discovered': [account: ChatGPTOAuthAccount, models: ChatGPTModelSummary[]]
  expired: []
}>()

const { t } = useLocale()

const localState = ref<ChatGPTOAuthState | null>(props.state)
const activeFlow = ref<ChatGPTOAuthFlow | null>(props.state?.active_flow ?? null)
const welcomePromptMode = ref<'new_account' | 'reauthorize' | 'enable_plan' | null>(null)
const welcomePromptAccountId = ref('')
const loadingState = ref(false)
const actionBusy = ref(false)
const submittingCallback = ref(false)
const discoveringId = ref('')
const editingLabelId = ref('')
const labelDraft = ref('')
const callbackUrlDraft = ref('')
const oauthError = ref('')
const oauthNotice = ref('')
const copiedUrl = ref(false)
let pollTimer: number | null = null

watch(
  () => props.state,
  (next) => {
    if (next) {
      localState.value = next
      if (next.active_flow && next.active_flow.status === 'pending') {
        activeFlow.value = next.active_flow
        startPolling(next.active_flow.flow_id)
      }
    }
  },
  { immediate: true },
)

const accounts = computed(() => localState.value?.accounts ?? [])
const canStartOAuth = computed(() => localState.value?.can_start_oauth ?? false)
const usageManageUrl = computed(() => localState.value?.usage_manage_url || CHATGPT_USAGE_MANAGE_URL)
const isManualFlow = computed(() =>
  Boolean(activeFlow.value && (activeFlow.value.manual_required || !localState.value?.loopback_request)),
)

function stopPolling(): void {
  if (pollTimer !== null) {
    window.clearInterval(pollTimer)
    pollTimer = null
  }
}

onBeforeUnmount(() => {
  stopPolling()
})

async function refreshState(): Promise<void> {
  loadingState.value = true
  try {
    const next = await getChatGPTOAuthState()
    localState.value = next
    emit('update:state', next)
    if (next.active_flow?.status === 'pending') {
      activeFlow.value = next.active_flow
      startPolling(next.active_flow.flow_id)
    }
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else oauthError.value = formatErrorMessage(err)
  } finally {
    loadingState.value = false
  }
}

if (!localState.value) {
  void refreshState()
}

function startPolling(flowId: string): void {
  stopPolling()
  pollTimer = window.setInterval(() => {
    void pollFlow(flowId)
  }, 1000)
}

async function applyFlowResult(flow: ChatGPTOAuthFlow): Promise<void> {
  activeFlow.value = flow
  if (flow.status === 'pending') return
  stopPolling()
  callbackUrlDraft.value = ''
  if (flow.status === 'completed' && flow.account) {
    await refreshState()
    emit('update:selectedAccountId', flow.account.id)
    if (flow.account.plan_usage_enabled) {
      oauthNotice.value = t('oauth.signedInAccount', {
        name: flow.account.email || flow.account.label || flow.account.id,
      })
      await runDiscoverModels(flow.account.id, true)
    } else {
      oauthError.value = t('oauth.planDisabledWarning')
    }
    return
  }
  oauthError.value = flow.error_message || t('oauth.authIncomplete')
}

async function pollFlow(flowId: string): Promise<void> {
  if (submittingCallback.value) return
  try {
    const flow = await getChatGPTOAuthFlow(flowId)
    if (activeFlow.value?.flow_id !== flowId || activeFlow.value?.status !== 'pending') return
    await applyFlowResult(flow)
  } catch (err) {
    stopPolling()
    if (err instanceof ApiError && err.status === 401) emit('expired')
  }
}

async function submitCallbackUrl(): Promise<void> {
  const flowId = activeFlow.value?.flow_id
  const raw = callbackUrlDraft.value.trim()
  if (!flowId || !raw || actionBusy.value || submittingCallback.value) return
  actionBusy.value = true
  submittingCallback.value = true
  oauthError.value = ''
  oauthNotice.value = ''
  try {
    const flow = await submitChatGPTOAuthCallback(flowId, raw)
    await applyFlowResult(flow)
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else oauthError.value = formatErrorMessage(err)
  } finally {
    submittingCallback.value = false
    actionBusy.value = false
  }
}

async function requestSignIn(mode: 'new_account' | 'reauthorize' | 'enable_plan', accountId = ''): Promise<void> {
  oauthError.value = ''
  oauthNotice.value = ''
  if (!localState.value) {
    await refreshState()
  }
  if (localState.value && !localState.value.can_start_oauth) {
    oauthError.value = localState.value.start_block_reason || t('oauth.remoteLoopbackUnsupported')
    return
  }
  if (localState.value && !localState.value.welcome_acked) {
    welcomePromptMode.value = mode
    welcomePromptAccountId.value = accountId
    return
  }
  await beginFlow(mode, accountId)
}

async function confirmWelcomeModal(): Promise<void> {
  if (actionBusy.value) return
  actionBusy.value = true
  oauthError.value = ''
  try {
    const next = await ackChatGPTOAuthWelcome()
    localState.value = next
    emit('update:state', next)
    const mode = welcomePromptMode.value ?? 'new_account'
    const acctId = welcomePromptAccountId.value
    welcomePromptMode.value = null
    welcomePromptAccountId.value = ''
    actionBusy.value = false
    await beginFlow(mode, acctId)
  } catch (err) {
    actionBusy.value = false
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else oauthError.value = formatErrorMessage(err)
  }
}

function dismissWelcomeModal(): void {
  welcomePromptMode.value = null
  welcomePromptAccountId.value = ''
}

async function beginFlow(mode: 'new_account' | 'reauthorize' | 'enable_plan', accountId = ''): Promise<void> {
  if (actionBusy.value) return
  actionBusy.value = true
  oauthError.value = ''
  oauthNotice.value = ''
  try {
    const flow = await startChatGPTOAuthFlow({
      mode,
      account_id: accountId || undefined,
    })
    activeFlow.value = flow
    callbackUrlDraft.value = ''
    copiedUrl.value = false
    if (flow.status === 'pending') {
      startPolling(flow.flow_id)
    }
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else oauthError.value = formatErrorMessage(err)
  } finally {
    actionBusy.value = false
  }
}

async function handleCancelFlow(): Promise<void> {
  if (!activeFlow.value || actionBusy.value) return
  actionBusy.value = true
  stopPolling()
  try {
    const cancelled = await cancelChatGPTOAuthFlow(activeFlow.value.flow_id)
    activeFlow.value = cancelled
    callbackUrlDraft.value = ''
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else oauthError.value = formatErrorMessage(err)
  } finally {
    actionBusy.value = false
  }
}

async function copyAuthorizeUrl(): Promise<void> {
  const url = activeFlow.value?.authorize_url
  if (!url) return
  try {
    await navigator.clipboard?.writeText(url)
    copiedUrl.value = true
    window.setTimeout(() => {
      copiedUrl.value = false
    }, 2000)
  } catch {
    // Fallback: user can still copy directly from input/link.
  }
}

async function runDiscoverModels(accountId: string, silentError = false): Promise<void> {
  if (!accountId || discoveringId.value) return
  discoveringId.value = accountId
  if (!silentError) {
    oauthError.value = ''
  }
  try {
    const res = await discoverChatGPTOAuthModels(accountId)
    if (localState.value) {
      localState.value = {
        ...localState.value,
        accounts: localState.value.accounts.map((a) => (a.id === res.account.id ? res.account : a)),
      }
      emit('update:state', localState.value)
    }
    emit('models-discovered', res.account, res.models)
    oauthNotice.value = t('oauth.syncedModels', {
      count: res.models.length,
      ms: res.latency_ms,
    })
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else oauthError.value = formatErrorMessage(err)
  } finally {
    discoveringId.value = ''
  }
}

function startRename(acct: ChatGPTOAuthAccount): void {
  editingLabelId.value = acct.id
  labelDraft.value = acct.label || acct.email || acct.name || ''
  oauthError.value = ''
}

async function submitRename(accountId: string): Promise<void> {
  const label = labelDraft.value.trim()
  if (!label || actionBusy.value) return
  actionBusy.value = true
  try {
    const res = await renameChatGPTOAuthAccount(accountId, label)
    if (localState.value) {
      localState.value = {
        ...localState.value,
        accounts: localState.value.accounts.map((a) => (a.id === res.account.id ? res.account : a)),
      }
      emit('update:state', localState.value)
    }
    editingLabelId.value = ''
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else oauthError.value = formatErrorMessage(err)
  } finally {
    actionBusy.value = false
  }
}

async function handleLogout(accountId: string): Promise<void> {
  if (actionBusy.value) return
  actionBusy.value = true
  oauthError.value = ''
  oauthNotice.value = ''
  try {
    const res = await logoutChatGPTOAuthAccount(accountId)
    if (localState.value) {
      localState.value = {
        ...localState.value,
        accounts: localState.value.accounts.map((a) => (a.id === res.account.id ? res.account : a)),
      }
      emit('update:state', localState.value)
    }
    oauthNotice.value = res.warning || t('oauth.signedOutSession')
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else oauthError.value = formatErrorMessage(err)
  } finally {
    actionBusy.value = false
  }
}

async function handleRemove(accountId: string): Promise<void> {
  if (actionBusy.value) return
  actionBusy.value = true
  oauthError.value = ''
  oauthNotice.value = ''
  try {
    await removeChatGPTOAuthAccount(accountId)
    if (localState.value) {
      const remaining = localState.value.accounts.filter((a) => a.id !== accountId)
      localState.value = { ...localState.value, accounts: remaining }
      emit('update:state', localState.value)
      if (props.selectedAccountId === accountId) {
        emit('update:selectedAccountId', remaining[0]?.id ?? '')
      }
    }
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) emit('expired')
    else oauthError.value = formatErrorMessage(err)
  } finally {
    actionBusy.value = false
  }
}

function accountStatusText(status: string): string {
  switch (status) {
    case 'connected':
      return t('oauth.status.connectedPlanReady')
    case 'plan_disabled':
      return t('settings.oauthStatus.planDisabled')
    case 'reauth_required':
      return t('oauth.status.reauthRequired')
    case 'signed_out':
      return t('oauth.status.signedOut')
    default:
      return status
  }
}
</script>

<template>
  <div class="chatgpt-oauth-panel">
    <div
      v-if="localState && (!canStartOAuth || (!localState.loopback_request && activeFlow?.status !== 'pending'))"
      class="chatgpt-oauth-banner"
      :class="canStartOAuth ? 'is-info' : 'is-warn'"
      role="status"
    >
      <Icon name="info" :size="15" />
      <div class="chatgpt-oauth-banner-body">
        <template v-if="!canStartOAuth">
          <p>{{ localState.start_block_reason || t('oauth.remoteNotice') }}</p>
        </template>
        <template v-else>
          <strong>{{ t('oauth.remoteBannerTitle') }}</strong>
          <p>{{ t('oauth.remoteBannerBody') }}</p>
        </template>
      </div>
    </div>

    <div class="chatgpt-oauth-actions-bar">
      <button
        type="button"
        class="accent chatgpt-siwc-btn"
        data-oai-siwc-button
        :disabled="busy || actionBusy || loadingState || !canStartOAuth"
        @click="requestSignIn('new_account')"
      >
        <Icon name="sparkle" :size="14" />
        <span>{{ accounts.length ? t('oauth.addAccount') : t('oauth.continueWithChatGPT') }}</span>
      </button>

      <a
        class="chatgpt-usage-link"
        :href="usageManageUrl"
        target="_blank"
        rel="noopener noreferrer"
      >
        <span>{{ t('chat.manageUsage') }}</span>
        <Icon name="external" :size="12" />
      </a>
    </div>

    <div
      v-if="activeFlow && activeFlow.status === 'pending'"
      class="chatgpt-oauth-flow-card"
      role="status"
    >
      <div class="chatgpt-oauth-flow-head">
        <strong>{{ t('oauth.waitingAuth') }}</strong>
        <button type="button" class="text-button" :disabled="actionBusy" @click="handleCancelFlow">
          {{ t('common.cancel') }}
        </button>
      </div>
      <p v-if="isManualFlow" class="muted small">
        {{ t('oauth.manualCallbackHint') }}
      </p>
      <div v-if="activeFlow.authorize_url" class="chatgpt-oauth-manual-row">
        <a
          :href="activeFlow.authorize_url"
          target="_blank"
          rel="noopener noreferrer"
          :class="isManualFlow ? 'chatgpt-open-auth-link' : 'text-button'"
        >
          <Icon name="external" :size="13" />
          {{ t('oauth.openAuthPage') }}
        </a>
        <button type="button" class="text-button" @click="copyAuthorizeUrl">
          <Icon :name="copiedUrl ? 'check' : 'copy'" :size="13" />
          {{ copiedUrl ? t('oauth.copiedLink') : t('oauth.copyAuthLink') }}
        </button>
      </div>
      <div v-if="isManualFlow" class="chatgpt-callback-row">
        <input
          v-model="callbackUrlDraft"
          type="url"
          data-oai-callback-input
          :aria-label="t('oauth.callbackInputAria')"
          :placeholder="t('oauth.callbackPlaceholder')"
          :disabled="actionBusy"
          @keydown.enter.prevent="submitCallbackUrl"
        >
        <button
          type="button"
          class="accent settings-compact-btn"
          data-oai-callback-submit
          :disabled="actionBusy || !callbackUrlDraft.trim()"
          @click="submitCallbackUrl"
        >
          <Icon name="check" :size="13" />
          {{ submittingCallback ? t('oauth.completingLogin') : t('oauth.completeLogin') }}
        </button>
      </div>
      <p class="muted small chatgpt-oauth-callback-uri">
        {{ t('oauth.loopbackCallback') }}<code>{{ activeFlow.redirect_uri }}</code>
      </p>
    </div>

    <p v-if="oauthError" class="error small" role="alert">{{ oauthError }}</p>
    <p v-else-if="oauthNotice" class="settings-notice small" role="status">
      <Icon name="check" :size="13" /> {{ oauthNotice }}
    </p>

    <div v-if="accounts.length" class="chatgpt-account-list" role="radiogroup" :aria-label="t('oauth.authorizedAccountsAria')">
      <div
        v-for="acct in accounts"
        :key="acct.id"
        class="chatgpt-account-card"
        :class="{ 'is-selected': selectedAccountId === acct.id }"
      >
        <label class="chatgpt-account-select">
          <input
            type="radio"
            name="chatgpt-oauth-account"
            :value="acct.id"
            :checked="selectedAccountId === acct.id"
            :disabled="busy"
            @change="emit('update:selectedAccountId', acct.id)"
          >
          <div class="chatgpt-account-meta">
            <div class="chatgpt-account-title">
              <strong>{{ acct.label || acct.email || acct.name || 'ChatGPT' }}</strong>
              <span class="chatgpt-status-pill" :data-status="acct.status">
                {{ accountStatusText(acct.status) }}
              </span>
            </div>
            <p class="muted small">
              <span v-if="acct.email">{{ acct.email }} · </span>
              <span>{{ acct.client_id }}</span>
            </p>
            <p v-if="acct.last_error_message" class="error small">{{ acct.last_error_message }}</p>
          </div>
        </label>

        <div v-if="editingLabelId === acct.id" class="chatgpt-rename-row">
          <input
            v-model="labelDraft"
            maxlength="64"
            :placeholder="t('oauth.accountLabelPlaceholder')"
            @keydown.enter.prevent="submitRename(acct.id)"
          >
          <button type="button" class="accent settings-compact-btn" :disabled="actionBusy" @click="submitRename(acct.id)">
            {{ t('common.save') }}
          </button>
          <button type="button" class="settings-compact-btn" @click="editingLabelId = ''">
            {{ t('common.cancel') }}
          </button>
        </div>

        <div class="chatgpt-account-ops">
          <button
            v-if="acct.status === 'connected'"
            type="button"
            class="text-button"
            :disabled="busy || discoveringId === acct.id"
            @click="runDiscoverModels(acct.id)"
          >
            <Icon name="refresh" :size="12" />
            {{ discoveringId === acct.id ? t('oauth.syncing') : t('oauth.syncModels') }}
          </button>
          <button
            v-if="acct.status === 'plan_disabled'"
            type="button"
            class="text-button"
            :disabled="busy || actionBusy || !canStartOAuth"
            @click="requestSignIn('enable_plan', acct.id)"
          >
            <Icon name="sparkle" :size="12" />
            {{ t('chat.enablePlanUsage') }}
          </button>
          <button
            type="button"
            class="text-button"
            :disabled="busy || actionBusy || !canStartOAuth"
            @click="requestSignIn('reauthorize', acct.id)"
          >
            <Icon name="refresh" :size="12" />
            {{ t('oauth.reauthorize') }}
          </button>
          <button
            type="button"
            class="text-button"
            :disabled="busy || actionBusy"
            @click="startRename(acct)"
          >
            <Icon name="edit" :size="12" />
            {{ t('oauth.rename') }}
          </button>
          <button
            v-if="acct.status !== 'signed_out'"
            type="button"
            class="text-button"
            :disabled="busy || actionBusy"
            @click="handleLogout(acct.id)"
          >
            <Icon name="logout" :size="12" />
            {{ t('oauth.signOutBtn') }}
          </button>
          <button
            type="button"
            class="text-button danger-text"
            :disabled="busy || actionBusy"
            @click="handleRemove(acct.id)"
          >
            <Icon name="delete" :size="12" />
            {{ t('oauth.remove') }}
          </button>
        </div>
      </div>
    </div>

    <p v-else-if="!loadingState" class="muted small">
      {{ t('oauth.emptyAccounts') }}
    </p>

    <div
      v-if="welcomePromptMode"
      class="chatgpt-welcome-card"
      role="dialog"
      :aria-label="t('oauth.welcomeTitle')"
    >
      <div class="chatgpt-welcome-head">
        <Icon name="sparkle" :size="16" />
        <strong>{{ t('oauth.welcomeTitle') }}</strong>
      </div>
      <p class="small">
        {{ t('oauth.welcomeBody') }}
      </p>
      <div class="chatgpt-welcome-actions">
        <button type="button" :disabled="actionBusy" @click="dismissWelcomeModal">
          {{ t('common.cancel') }}
        </button>
        <button type="button" class="accent" :disabled="actionBusy" @click="confirmWelcomeModal">
          {{ t('oauth.gotItContinue') }}
        </button>
      </div>
    </div>
  </div>
</template>
