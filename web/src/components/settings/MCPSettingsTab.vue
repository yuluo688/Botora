<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { testMCPServer } from '@/api'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import { formatErrorMessage } from '@/utils/format'
import type { MCPServer, MCPTransport, TestMCPServerResponse } from '@/types'

const { t } = useLocale()

const props = withDefaults(
  defineProps<{
    servers: MCPServer[]
    busy?: boolean
    savedServers?: MCPServer[]
    page?: boolean
  }>(),
  {
    busy: false,
    savedServers: () => [],
    page: false,
  },
)

const emit = defineEmits<{
  close: []
  subpage: [title: string]
  persist: [servers: MCPServer[], notice: string]
  dirtyChange: [dirty: boolean]
}>()

interface KeyValRow {
  key: string
  value: string
  hadSavedValue?: boolean
}

const transportOptions = computed(() => [
  { value: 'streamable_http', label: 'Streamable HTTP' },
  { value: 'sse', label: 'HTTP SSE' },
  { value: 'stdio', label: t('mcp.transport.stdio') },
] as const)

const page = ref<'list' | 'edit'>('list')
const editingIndex = ref(-1)
const draftId = ref('')
const draftName = ref('')
const draftEnabled = ref(true)
const draftTransport = ref<MCPTransport>('streamable_http')
const draftCommand = ref('')
const draftArgsText = ref('')
const draftUrl = ref('')
const draftSkipConfirm = ref(false)
const envRows = ref<KeyValRow[]>([])
const headerRows = ref<KeyValRow[]>([])

const testBusy = ref(false)
const testResult = ref<TestMCPServerResponse | null>(null)
const testError = ref('')
const localError = ref('')

const anyBusy = computed(() => props.busy || testBusy.value)

watch([page, editingIndex, draftTransport], () => {
  const transport = transportLabel(draftTransport.value).replace('Streamable ', '')
  emit('subpage', page.value === 'edit' ? t(editingIndex.value < 0 ? 'mcp.subpageAdd' : 'mcp.subpageEdit', { transport }) : '')
})

function makeMCPId(): string {
  return `mcp_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`
}

function transportLabel(t: string): string {
  if (t === 'stdio') return 'Stdio'
  if (t === 'sse') return 'SSE'
  return 'Streamable HTTP'
}

function toRows(record: Record<string, string> | undefined, hadSecret: boolean | undefined): KeyValRow[] {
  if (!record) return []
  return Object.entries(record).map(([key, value]) => ({
    key,
    value,
    hadSavedValue: value === '' && Boolean(hadSecret),
  }))
}

function rowsToRecord(rows: KeyValRow[]): Record<string, string> | undefined {
  const out: Record<string, string> = {}
  let count = 0
  for (const row of rows) {
    const key = row.key.trim()
    if (!key) continue
    out[key] = row.value
    count++
  }
  return count > 0 ? out : undefined
}

function clearFeedback(): void {
  localError.value = ''
  testError.value = ''
  testResult.value = null
}

function openCreate(): void {
  clearFeedback()
  editingIndex.value = -1
  draftId.value = makeMCPId()
  draftName.value = ''
  draftEnabled.value = true
  draftTransport.value = 'streamable_http'
  draftCommand.value = ''
  draftArgsText.value = ''
  draftUrl.value = ''
  draftSkipConfirm.value = false
  envRows.value = []
  headerRows.value = []
  page.value = 'edit'
  emit('dirtyChange', true)
}

function openEdit(idx: number): void {
  const srv = props.servers[idx]
  if (!srv) return
  clearFeedback()
  editingIndex.value = idx
  draftId.value = srv.id
  draftName.value = srv.name
  draftEnabled.value = srv.enabled
  draftTransport.value = srv.transport || 'streamable_http'
  draftCommand.value = srv.command || ''
  draftArgsText.value = (srv.args ?? []).join('\n')
  draftUrl.value = srv.url || ''
  draftSkipConfirm.value = Boolean(srv.skip_confirmation)
  const saved = props.savedServers.find((s) => s.id === srv.id)
  envRows.value = toRows(srv.env, saved?.has_env ?? srv.has_env)
  headerRows.value = toRows(srv.headers, saved?.has_headers ?? srv.has_headers)
  page.value = 'edit'
  emit('dirtyChange', true)
}

function cancelEdit(): void {
  clearFeedback()
  page.value = 'list'
  emit('dirtyChange', false)
}

function buildDraftPayload(): MCPServer | null {
  const name = draftName.value.trim()
  if (!name) {
    localError.value = t('mcp.errNameRequired')
    return null
  }
  if (draftTransport.value === 'stdio') {
    const command = draftCommand.value.trim()
    if (!command) {
      localError.value = t('mcp.errCommandRequired')
      return null
    }
    const args = draftArgsText.value
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter(Boolean)
    return {
      id: draftId.value || makeMCPId(),
      name,
      enabled: draftEnabled.value,
      transport: 'stdio',
      command,
      args,
      env: rowsToRecord(envRows.value),
      skip_confirmation: draftSkipConfirm.value,
    }
  }
  const url = draftUrl.value.trim()
  if (!url) {
    localError.value = t('mcp.errUrlRequired')
    return null
  }
  return {
    id: draftId.value || makeMCPId(),
    name,
    enabled: draftEnabled.value,
    transport: draftTransport.value,
    url,
    headers: rowsToRecord(headerRows.value),
    skip_confirmation: draftSkipConfirm.value,
  }
}

async function runTest(): Promise<void> {
  clearFeedback()
  const payload = buildDraftPayload()
  if (!payload) return
  testBusy.value = true
  try {
    testResult.value = await testMCPServer(payload)
  } catch (err) {
    testError.value = formatErrorMessage(err)
  } finally {
    testBusy.value = false
  }
}

function saveDraft(): void {
  clearFeedback()
  const payload = buildDraftPayload()
  if (!payload) return
  const next = [...props.servers]
  if (editingIndex.value >= 0) {
    next[editingIndex.value] = payload
  } else {
    next.push(payload)
  }
  page.value = 'list'
  emit('dirtyChange', false)
  emit('persist', next, t('mcp.savedNotice'))
}

function toggleEnabled(idx: number): void {
  const next = props.servers.map((srv, i) =>
    i === idx ? { ...srv, enabled: !srv.enabled } : srv,
  )
  emit('persist', next, next[idx].enabled ? t('mcp.enabledNotice') : t('mcp.disabledNotice'))
}

function removeServer(idx: number): void {
  const next = props.servers.filter((_, i) => i !== idx)
  page.value = 'list'
  emit('dirtyChange', false)
  emit('persist', next, t('mcp.deletedNotice'))
}

function addRow(target: 'env' | 'headers'): void {
  if (target === 'env') envRows.value.push({ key: '', value: '' })
  else headerRows.value.push({ key: '', value: '' })
}

function removeRow(target: 'env' | 'headers', idx: number): void {
  if (target === 'env') envRows.value.splice(idx, 1)
  else headerRows.value.splice(idx, 1)
}

defineExpose({ cancelEdit })
</script>

<template>
  <template v-if="page === 'list'">
    <div class="settings-panel-head">
      <h3>{{ t('mcp.title') }}</h3>
      <button id="add-mcp-btn" type="button" class="accent settings-compact-btn" :disabled="anyBusy" @click="openCreate">
        <Icon name="plus" :size="14" />{{ t('mcp.addBtn') }}
      </button>
    </div>
    <div v-if="servers.length === 0" class="provider-empty-card">
      <Icon name="settings" :size="22" />
      <p>{{ t('mcp.empty') }}</p>
    </div>
    <div v-else class="settings-table">
      <table :aria-label="t('mcp.tableAria')">
        <thead><tr><th>{{ t('mcp.colName') }}</th><th>{{ t('mcp.colEndpointOrCommand') }}</th><th>{{ t('mcp.colStatus') }}</th><th>{{ t('mcp.colActions') }}</th></tr></thead>
        <tbody>
          <tr v-for="(srv, idx) in servers" :key="srv.id">
            <th scope="row">{{ srv.name }}</th>
            <td>
              <span class="settings-cell-text">{{ srv.transport === 'stdio' ? [srv.command, ...(srv.args ?? [])].filter(Boolean).join(' ') : srv.url }}</span>
              <small class="muted">{{ transportLabel(srv.transport) }}</small>
            </td>
            <td><span class="provider-default-badge" :class="{ 'is-muted': !srv.enabled }">{{ srv.enabled ? t('routines.status.enabled') : t('mcp.statusDisabled') }}</span></td>
            <td class="settings-table-controls">
              <button type="button" class="text-button" :disabled="anyBusy" @click="toggleEnabled(idx)">{{ srv.enabled ? t('mcp.disable') : t('common.enable') }}</button>
              <button type="button" :disabled="anyBusy" @click="openEdit(idx)">{{ t('common.edit') }}</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <footer v-if="!page" class="settings-footer">
      <div class="settings-footer-actions">
        <button type="button" :disabled="anyBusy" @click="emit('close')">{{ t('common.done') }}</button>
      </div>
    </footer>
  </template>

  <template v-else>
    <div class="settings-subpage-head">
      <button type="button" class="icon-button settings-back-btn" :aria-label="t('mcp.backAria')" :disabled="anyBusy" @click="cancelEdit">
        <Icon name="left" :size="18" />
      </button>
      <h3>{{ editingIndex >= 0 ? t('mcp.editHeading') : t('mcp.addBtn') }}</h3>
    </div>

    <div class="settings-form-columns">
      <section class="modal-card">
        <h4>{{ t('mcp.sectionConnection') }}</h4>
        <div class="modal-card-content">
          <div class="settings-grid-2">
            <label class="modal-field">
              <span>{{ t('mcp.colName') }}</span>
              <input id="mcp-name" v-model="draftName" maxlength="80" :disabled="anyBusy" @input="clearFeedback">
            </label>
            <div class="modal-field">
              <label for="mcp-transport">{{ t('mcp.transportLabel') }}</label>
              <DarkSelect id="mcp-transport" v-model="draftTransport" :options="[...transportOptions]" :aria-label="t('mcp.transportLabel')" :disabled="anyBusy" @change="clearFeedback" />
            </div>
          </div>

          <div v-if="draftTransport === 'stdio'" class="settings-grid-2">
            <label class="modal-field">
              <span>{{ t('mcp.commandLabel') }}</span>
              <input id="mcp-command" v-model="draftCommand" maxlength="512" :placeholder="t('mcp.commandPlaceholder')" :disabled="anyBusy" @input="clearFeedback">
            </label>
            <label class="modal-field">
              <span>{{ t('mcp.argsLabel') }}</span>
              <textarea id="mcp-args" v-model="draftArgsText" rows="2" :placeholder="t('mcp.argsPlaceholder')" :disabled="anyBusy" @input="clearFeedback" />
            </label>
          </div>
          <label v-else class="modal-field">
            <span>{{ t('mcp.urlLabel') }}</span>
            <input
              id="mcp-url"
              v-model="draftUrl"
              inputmode="url"
              maxlength="2048"
              :placeholder="draftTransport === 'sse' ? 'https://mcp.example.com/sse' : 'https://mcp.example.com/mcp'"
              :disabled="anyBusy"
              @input="clearFeedback"
            >
          </label>

          <div v-if="draftTransport === 'stdio'" class="settings-field">
            <div class="settings-label-row">
              <span>{{ t('mcp.envLabel') }}</span>
              <button type="button" class="text-button" :disabled="anyBusy" @click="addRow('env')">
                <Icon name="plus" :size="14" />{{ t('mcp.addEnv') }}
              </button>
            </div>
            <div v-for="(row, index) in envRows" :key="index" class="kv-row">
              <input v-model="row.key" :aria-label="t('mcp.envKeyLabel')" :placeholder="t('mcp.envKeyLabel')" :disabled="anyBusy">
              <input v-model="row.value" :aria-label="t('mcp.envValueLabel')" type="password" autocomplete="off" :placeholder="row.hadSavedValue ? t('mcp.savedKeepPlaceholder') : t('mcp.envValueLabel')" :disabled="anyBusy">
              <button type="button" class="icon-button" :aria-label="t('mcp.removeEnvAria')" :disabled="anyBusy" @click="removeRow('env', index)"><Icon name="delete" :size="16" /></button>
            </div>
          </div>
          <div v-else class="settings-field">
            <div class="settings-label-row">
              <span>{{ t('mcp.headersLabel') }}</span>
              <button type="button" class="text-button" :disabled="anyBusy" @click="addRow('headers')">
                <Icon name="plus" :size="14" />{{ t('mcp.addHeader') }}
              </button>
            </div>
            <div v-for="(row, index) in headerRows" :key="index" class="kv-row">
              <input v-model="row.key" :aria-label="t('mcp.headerKeyLabel')" :placeholder="t('mcp.headerKeyLabel')" :disabled="anyBusy">
              <input v-model="row.value" :aria-label="t('mcp.headerValueLabel')" type="password" autocomplete="off" :placeholder="row.hadSavedValue ? t('mcp.savedKeepPlaceholder') : t('mcp.headerValueLabel')" :disabled="anyBusy">
              <button type="button" class="icon-button" :aria-label="t('mcp.removeHeaderAria')" :disabled="anyBusy" @click="removeRow('headers', index)"><Icon name="delete" :size="16" /></button>
            </div>
          </div>
        </div>
      </section>

      <section class="modal-card">
        <h4>{{ t('mcp.sectionExecution') }}</h4>
        <div class="modal-card-content">
          <label class="settings-toggle-card">
            <span>{{ t('mcp.enableServer') }}</span>
            <input v-model="draftEnabled" class="settings-switch" type="checkbox" role="switch" :disabled="anyBusy">
          </label>
          <label class="settings-toggle-card">
            <span>{{ t('mcp.skipConfirmation') }}</span>
            <input v-model="draftSkipConfirm" class="settings-switch" type="checkbox" role="switch" :disabled="anyBusy">
          </label>
          <div class="settings-connection-test">
            <button type="button" class="provider-probe-btn" :disabled="anyBusy" @click="runTest">
              <Icon name="refresh" :size="14" />{{ testBusy ? t('mcp.testing') : t('mcp.testConnection') }}
            </button>
            <p v-if="testError" class="error small" role="alert">{{ testError }}</p>
            <div v-else-if="testResult" class="settings-notice small" role="status">
              <p class="settings-connection-feedback">
                <span class="provider-default-badge">{{ t('mcp.connectSuccess') }}</span>
                <span>{{ t('mcp.discoveredTools', { count: testResult.tools.length, ms: testResult.latency_ms }) }}</span>
              </p>
              <div v-if="testResult.tools.length" class="provider-check-grid mcp-tool-tags">
                <span v-for="tool in testResult.tools" :key="tool.safe_name" class="provider-proto-tag" :title="tool.description">{{ tool.name }}</span>
              </div>
            </div>
          </div>
        </div>
      </section>
    </div>

    <footer class="settings-footer">
      <p v-if="localError" class="settings-footer-status error small" role="alert">{{ localError }}</p>
      <div class="settings-footer-actions">
        <button v-if="editingIndex >= 0" type="button" class="settings-danger-action" :disabled="anyBusy" @click="removeServer(editingIndex)">
          <Icon name="delete" :size="15" />{{ t('mcp.deleteServer') }}
        </button>
        <button type="button" :disabled="anyBusy" @click="cancelEdit">{{ t('common.cancel') }}</button>
        <button type="button" class="accent" :disabled="anyBusy" @click="saveDraft">{{ t('mcp.saveServer') }}</button>
      </div>
    </footer>
  </template>
</template>
