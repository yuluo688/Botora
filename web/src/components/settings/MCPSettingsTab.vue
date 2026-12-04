<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { testMCPServer } from '@/api'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { formatErrorMessage } from '@/utils/format'
import type { MCPServer, MCPTransport, TestMCPServerResponse } from '@/types'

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

const TRANSPORT_OPTIONS = [
  { value: 'streamable_http', label: 'Streamable HTTP' },
  { value: 'sse', label: 'HTTP SSE' },
  { value: 'stdio', label: '本地 Stdio 命令' },
] as const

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
  const action = editingIndex.value < 0 ? '添加' : '编辑'
  emit('subpage', page.value === 'edit' ? `${action} MCP · ${transport}` : '')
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
    localError.value = '请填写 MCP 服务名称'
    return null
  }
  if (draftTransport.value === 'stdio') {
    const command = draftCommand.value.trim()
    if (!command) {
      localError.value = 'Stdio 模式必须填写启动命令'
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
    localError.value = '请填写 MCP 服务地址'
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
  emit('persist', next, 'MCP 服务配置已保存')
}

function toggleEnabled(idx: number): void {
  const next = props.servers.map((srv, i) =>
    i === idx ? { ...srv, enabled: !srv.enabled } : srv,
  )
  emit('persist', next, next[idx].enabled ? '已启用 MCP 服务' : '已停用 MCP 服务')
}

function removeServer(idx: number): void {
  const next = props.servers.filter((_, i) => i !== idx)
  page.value = 'list'
  emit('dirtyChange', false)
  emit('persist', next, '已删除 MCP 服务')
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
      <h3>MCP 服务</h3>
      <button id="add-mcp-btn" type="button" class="accent settings-compact-btn" :disabled="anyBusy" @click="openCreate">
        <Icon name="plus" :size="14" />添加 MCP 服务
      </button>
    </div>
    <div v-if="servers.length === 0" class="provider-empty-card">
      <Icon name="settings" :size="22" />
      <p>尚未添加 MCP 服务</p>
    </div>
    <div v-else class="settings-table">
      <table aria-label="MCP 服务列表">
        <thead><tr><th>服务名称</th><th>地址或启动方式</th><th>状态</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-for="(srv, idx) in servers" :key="srv.id">
            <th scope="row">{{ srv.name }}</th>
            <td>
              <span class="settings-cell-text">{{ srv.transport === 'stdio' ? [srv.command, ...(srv.args ?? [])].filter(Boolean).join(' ') : srv.url }}</span>
              <small class="muted">{{ transportLabel(srv.transport) }}</small>
            </td>
            <td><span class="provider-default-badge" :class="{ 'is-muted': !srv.enabled }">{{ srv.enabled ? '已启用' : '已停用' }}</span></td>
            <td class="settings-table-controls">
              <button type="button" class="text-button" :disabled="anyBusy" @click="toggleEnabled(idx)">{{ srv.enabled ? '停用' : '启用' }}</button>
              <button type="button" :disabled="anyBusy" @click="openEdit(idx)">编辑</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <footer v-if="!page" class="settings-footer">
      <div class="settings-footer-actions">
        <button type="button" :disabled="anyBusy" @click="emit('close')">完成</button>
      </div>
    </footer>
  </template>

  <template v-else>
    <div class="settings-subpage-head">
      <button type="button" class="icon-button settings-back-btn" aria-label="返回 MCP 列表" :disabled="anyBusy" @click="cancelEdit">
        <Icon name="left" :size="18" />
      </button>
      <h3>{{ editingIndex >= 0 ? '编辑 MCP 服务' : '添加 MCP 服务' }}</h3>
    </div>

    <div class="settings-form-columns">
      <section class="modal-card">
        <h4>连接配置</h4>
        <div class="modal-card-content">
          <div class="settings-grid-2">
            <label class="modal-field">
              <span>服务名称</span>
              <input id="mcp-name" v-model="draftName" maxlength="80" :disabled="anyBusy" @input="clearFeedback">
            </label>
            <div class="modal-field">
              <label for="mcp-transport">传输方式</label>
              <DarkSelect id="mcp-transport" v-model="draftTransport" :options="TRANSPORT_OPTIONS" aria-label="传输方式" :disabled="anyBusy" @change="clearFeedback" />
            </div>
          </div>

          <div v-if="draftTransport === 'stdio'" class="settings-grid-2">
            <label class="modal-field">
              <span>启动命令</span>
              <input id="mcp-command" v-model="draftCommand" maxlength="512" placeholder="输入命令" :disabled="anyBusy" @input="clearFeedback">
            </label>
            <label class="modal-field">
              <span>启动参数（每行一项）</span>
              <textarea id="mcp-args" v-model="draftArgsText" rows="2" placeholder="输入参数" :disabled="anyBusy" @input="clearFeedback" />
            </label>
          </div>
          <label v-else class="modal-field">
            <span>服务地址</span>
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
              <span>环境变量</span>
              <button type="button" class="text-button" :disabled="anyBusy" @click="addRow('env')">
                <Icon name="plus" :size="14" />添加变量
              </button>
            </div>
            <div v-for="(row, index) in envRows" :key="index" class="kv-row">
              <input v-model="row.key" aria-label="变量名称" placeholder="变量名称" :disabled="anyBusy">
              <input v-model="row.value" aria-label="变量值" type="password" autocomplete="off" :placeholder="row.hadSavedValue ? '已保存，留空保留' : '变量值'" :disabled="anyBusy">
              <button type="button" class="icon-button" aria-label="移除变量" :disabled="anyBusy" @click="removeRow('env', index)"><Icon name="delete" :size="16" /></button>
            </div>
          </div>
          <div v-else class="settings-field">
            <div class="settings-label-row">
              <span>自定义请求头</span>
              <button type="button" class="text-button" :disabled="anyBusy" @click="addRow('headers')">
                <Icon name="plus" :size="14" />添加请求头
              </button>
            </div>
            <div v-for="(row, index) in headerRows" :key="index" class="kv-row">
              <input v-model="row.key" aria-label="请求头名称" placeholder="请求头名称" :disabled="anyBusy">
              <input v-model="row.value" aria-label="请求头值" type="password" autocomplete="off" :placeholder="row.hadSavedValue ? '已保存，留空保留' : '请求头值'" :disabled="anyBusy">
              <button type="button" class="icon-button" aria-label="移除请求头" :disabled="anyBusy" @click="removeRow('headers', index)"><Icon name="delete" :size="16" /></button>
            </div>
          </div>
        </div>
      </section>

      <section class="modal-card">
        <h4>执行设置</h4>
        <div class="modal-card-content">
          <label class="settings-toggle-card">
            <span>启用此 MCP 服务</span>
            <input v-model="draftEnabled" class="settings-switch" type="checkbox" role="switch" :disabled="anyBusy">
          </label>
          <label class="settings-toggle-card">
            <span>工具调用前无需确认</span>
            <input v-model="draftSkipConfirm" class="settings-switch" type="checkbox" role="switch" :disabled="anyBusy">
          </label>
          <div class="settings-connection-test">
            <button type="button" class="provider-probe-btn" :disabled="anyBusy" @click="runTest">
              <Icon name="refresh" :size="14" />{{ testBusy ? '测试连接中…' : '测试连接并获取工具' }}
            </button>
            <p v-if="testError" class="error small" role="alert">{{ testError }}</p>
            <div v-else-if="testResult" class="settings-notice small" role="status">
              <p class="settings-connection-feedback">
                <span class="provider-default-badge">连接成功</span>
                <span>发现 {{ testResult.tools.length }} 个工具 · {{ testResult.latency_ms }} ms</span>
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
          <Icon name="delete" :size="15" />删除服务
        </button>
        <button type="button" :disabled="anyBusy" @click="cancelEdit">取消</button>
        <button type="button" class="accent" :disabled="anyBusy" @click="saveDraft">保存服务</button>
      </div>
    </footer>
  </template>
</template>
