<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  deleteSkill,
  listEvolutionTelemetry,
  listSkillDrafts,
  listSkills,
  lockSkill,
  saveSkill,
  scanSkill,
  verifySkill,
} from '@/api'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import { formatErrorMessage } from '@/utils/format'
import { formatByteLimit, resolveCapacityLimits } from '@/utils/limits'
import type { CapacityLimits, SkillDraftSummary, SkillItem, SkillTelemetryItem } from '@/types'

const props = defineProps<{ page?: boolean; draftRefresh?: number; limits?: Partial<CapacityLimits> }>()
const activeLimits = computed(() => resolveCapacityLimits(props.limits))

const { t } = useLocale()

const emit = defineEmits<{
  close: []
  subpage: [title: string]
  changed: []
  loaded: [count: number]
  dirtyChange: [dirty: boolean]
  skillDraft: [taskId: string]
}>()

const contextOptions = computed(() => [
  { value: '', label: t('skills.context.default') },
  { value: 'fork', label: t('skills.context.fork') },
  { value: 'fork_with_context', label: t('skills.context.forkContext') },
] as const)

const skills = ref<SkillItem[]>([])
const taskSkills = ref<SkillDraftSummary[]>([])
const draftError = ref('')
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const notice = ref('')
const page = ref<'list' | 'edit'>('list')
const isNew = ref(true)

const draftId = ref('')
const draftName = ref('')
const draftDescription = ref('')
const draftEnabled = ref(true)
const draftContext = ref('')
const draftContent = ref('')
const fileInput = ref<HTMLInputElement | null>(null)

const anyBusy = computed(() => loading.value || busy.value)

watch([page, isNew], () => {
  emit('subpage', page.value === 'edit' ? (isNew.value ? t('skills.newTitle') : t('skills.editTitle')) : '')
})

async function refresh(): Promise<void> {
  if (loading.value) return
  loading.value = true
  error.value = ''
  try {
    const res = await listSkills()
    skills.value = res.skills ?? []
    emit('loaded', skills.value.length)
  } catch (err) {
    error.value = formatErrorMessage(err)
  } finally {
    loading.value = false
  }
}

async function refreshDrafts(): Promise<void> {
  draftError.value = ''
  try {
    taskSkills.value = await listSkillDrafts()
  } catch (err) {
    draftError.value = formatErrorMessage(err)
  }
}

watch(() => props.draftRefresh, () => void refreshDrafts())

function openCreate(): void {
  error.value = ''
  notice.value = ''
  isNew.value = true
  draftId.value = ''
  draftName.value = ''
  draftDescription.value = ''
  draftEnabled.value = true
  draftContext.value = ''
  draftContent.value = ''
  page.value = 'edit'
  emit('dirtyChange', true)
}

function openEdit(item: SkillItem): void {
  error.value = ''
  notice.value = ''
  isNew.value = false
  draftId.value = item.id
  draftName.value = item.name
  draftDescription.value = item.description
  draftEnabled.value = item.enabled
  draftContext.value = item.context || ''
  draftContent.value = item.content
  page.value = 'edit'
  emit('dirtyChange', true)
}

const telemetryMap = ref<Record<string, SkillTelemetryItem>>({})
const evoNotice = ref('')
const evoTone = ref<'ok' | 'warn' | 'error'>('ok')

function formatSkillMeta(raw: string): string {
  return raw.replace(/^\s*·\s*/, '').trim()
}

async function refreshTelemetry(): Promise<void> {
  try {
    const res = await listEvolutionTelemetry()
    const next: Record<string, SkillTelemetryItem> = {}
    for (const item of res.items ?? []) {
      next[item.skill_id] = item
    }
    telemetryMap.value = next
  } catch {
    // Ignore optional telemetry fetch errors cleanly.
  }
}

async function runSecurityScan(id: string): Promise<void> {
  evoNotice.value = ''
  try {
    const rep = await scanSkill(id)
    evoTone.value = rep.safe ? 'ok' : 'warn'
    evoNotice.value = rep.safe
      ? t('skills.scanPassed', { score: rep.risk_score })
      : t('skills.scanAlert', { detail: rep.findings?.[0]?.detail ?? t('skills.scanFallbackDetail') })
  } catch (err) {
    evoTone.value = 'error'
    evoNotice.value = formatErrorMessage(err)
  }
}

async function runStaticVerification(id: string): Promise<void> {
  evoNotice.value = ''
  try {
    const rep = await verifySkill(id)
    evoTone.value = rep.ok ? 'ok' : 'error'
    evoNotice.value = rep.ok
      ? t('skills.verifyPassed', { passed: rep.checks_passed, total: rep.checks_total })
      : t('skills.verifyFailed', { passed: rep.checks_passed, total: rep.checks_total, output: rep.output })
    await refreshTelemetry()
  } catch (err) {
    evoTone.value = 'error'
    evoNotice.value = formatErrorMessage(err)
  }
}

async function toggleSkillLock(id: string): Promise<void> {
  const cur = telemetryMap.value[id]?.user_locked ?? false
  try {
    await lockSkill(id, !cur)
    await refreshTelemetry()
  } catch (err) {
    evoTone.value = 'error'
    evoNotice.value = formatErrorMessage(err)
  }
}

onMounted(() => {
  void refreshTelemetry()
})

function cancelEdit(): void {
  error.value = ''
  page.value = 'list'
  emit('dirtyChange', false)
}

async function submitSkill(): Promise<void> {
  if (busy.value) return
  error.value = ''
  notice.value = ''
  const id = (draftId.value || draftName.value).trim()
  if (!id || !/^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/.test(id)) {
    error.value = t('skills.errInvalidId')
    return
  }
  const desc = draftDescription.value.trim()
  if (!desc) {
    error.value = t('skills.errDescRequired')
    return
  }
  if (new Blob([draftContent.value]).size > activeLimits.value.skill_max_bytes) {
    error.value = t('skills.errContentMax', { limit: formatByteLimit(activeLimits.value.skill_max_bytes) })
    return
  }
  busy.value = true
  try {
    await saveSkill(id, {
      id,
      name: draftName.value.trim() || id,
      description: desc,
      enabled: draftEnabled.value,
      context: draftContext.value,
      content: draftContent.value,
    })
    await refresh()
    page.value = 'list'
    emit('dirtyChange', false)
    emit('changed')
    notice.value = t('skills.saved', { id })
  } catch (err) {
    error.value = formatErrorMessage(err)
  } finally {
    busy.value = false
  }
}

async function toggleSkill(item: SkillItem): Promise<void> {
  if (busy.value) return
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    await saveSkill(item.id, {
      ...item,
      enabled: !item.enabled,
    })
    await refresh()
    emit('changed')
  } catch (err) {
    error.value = formatErrorMessage(err)
  } finally {
    busy.value = false
  }
}

async function removeSkill(id: string): Promise<void> {
  if (busy.value) return
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    await deleteSkill(id)
    await refresh()
    page.value = 'list'
    emit('dirtyChange', false)
    emit('changed')
    notice.value = t('skills.deleted', { id })
  } catch (err) {
    error.value = formatErrorMessage(err)
  } finally {
    busy.value = false
  }
}

function triggerImport(): void {
  fileInput.value?.click()
}

async function handleImportFile(event: Event): Promise<void> {
  const input = event.currentTarget as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  error.value = ''
  if (file.size > activeLimits.value.skill_max_bytes) {
    error.value = t('skills.errFileMax', { limit: formatByteLimit(activeLimits.value.skill_max_bytes) })
    return
  }
  try {
    const raw = (await file.text()).replace(/^\uFEFF/, '').replace(/\r\n/g, '\n')
    let name = ''
    let description = ''
    let context = ''
    let body = raw
    if (raw.startsWith('---\n')) {
      const rest = raw.slice(4)
      const end = rest.indexOf('\n---')
      if (end >= 0) {
        const fm = rest.slice(0, end)
        body = rest.slice(end + 4).replace(/^\n+/, '')
        for (const line of fm.split('\n')) {
          const m = line.match(/^([a-zA-Z0-9_-]+)\s*:\s*(.*)$/)
          if (!m) continue
          const k = m[1]
          const v = m[2].trim().replace(/^['"]|['"]$/g, '')
          if (k === 'name') name = v
          else if (k === 'description') description = v
          else if (k === 'context') context = v
        }
      }
    }
    const slug = (name || file.name.replace(/\.md$/i, '') || 'custom-skill')
      .toLowerCase()
      .replace(/[^a-zA-Z0-9._-]+/g, '-')
      .replace(/^[^a-zA-Z0-9]+|[^a-zA-Z0-9]+$/g, '') || 'custom-skill'
    openCreate()
    draftId.value = slug
    draftName.value = name || slug
    draftDescription.value = description
    draftContext.value = context === 'fork' || context === 'fork_with_context' ? context : ''
    draftContent.value = body
  } catch (err) {
    error.value = formatErrorMessage(err)
  }
}

onMounted(() => {
  void refresh()
  void refreshDrafts()
})

defineExpose({ cancelEdit })
</script>

<template>
  <input ref="fileInput" type="file" accept=".md,.markdown,.txt" hidden @change="handleImportFile">

  <template v-if="page === 'list'">
    <div class="settings-panel-head">
      <h3>{{ t('bot.ext.skills') }}</h3>
      <div class="provider-card-actions">
        <button type="button" :disabled="anyBusy" @click="triggerImport"><Icon name="upload" :size="14" />{{ t('skills.importMd') }}</button>
        <button id="add-skill-btn" type="button" class="accent" :disabled="anyBusy" @click="openCreate"><Icon name="plus" :size="14" />{{ t('skills.newTitle') }}</button>
      </div>
    </div>

    <p v-if="error" class="error small" role="alert">{{ error }}</p>
    <p v-else-if="notice" class="settings-notice skills-status-notice small" role="status"><Icon name="check" :size="13" />{{ notice }}</p>
    <div v-if="loading && skills.length === 0" class="settings-state-card"><p class="muted">{{ t('skills.loading') }}</p></div>
    <div v-else-if="skills.length === 0" class="provider-empty-card"><Icon name="file" :size="22" /><p>{{ t('skills.empty') }}</p></div>
    <div v-else class="settings-table skills-table">
      <table :aria-label="t('skills.tableAria')">
        <thead><tr><th>{{ t('skills.colName') }}</th><th>{{ t('skills.colSummary') }}</th><th>{{ t('mcp.colStatus') }}</th><th>{{ t('mcp.colActions') }}</th></tr></thead>
        <tbody>
          <tr v-for="item in skills" :key="item.id">
            <th scope="row" class="skill-name-cell" :title="item.id">
              <div class="skill-name-title">{{ item.name || item.id }}</div>
              <div v-if="telemetryMap[item.id]" class="skill-meta-row">
                <span class="skill-meta-pill">{{ formatSkillMeta(t('skills.confidence', { pct: Math.round(telemetryMap[item.id].confidence * 100) })) }}</span>
                <span v-if="telemetryMap[item.id].user_locked" class="skill-meta-pill is-locked">
                  <Icon name="lock" :size="11" />{{ formatSkillMeta(t('skills.lockedBadge')) }}
                </span>
              </div>
            </th>
            <td><span class="settings-cell-text" :title="item.description">{{ item.description }}</span></td>
            <td><span class="provider-default-badge" :class="{ 'is-muted': !item.enabled }">{{ item.enabled ? t('routines.status.enabled') : t('mcp.statusDisabled') }}</span></td>
            <td class="settings-table-controls">
              <div class="skill-row-actions">
                <button type="button" class="skill-op-btn" :disabled="anyBusy" @click="runSecurityScan(item.id)">{{ t('skills.scanBtn') }}</button>
                <button type="button" class="skill-op-btn" :disabled="anyBusy" @click="runStaticVerification(item.id)">{{ t('skills.verifyBtn') }}</button>
                <button type="button" class="skill-op-btn" :class="{ 'is-active': telemetryMap[item.id]?.user_locked }" :disabled="anyBusy" @click="toggleSkillLock(item.id)">{{ telemetryMap[item.id]?.user_locked ? t('skills.unlockBtn') : t('skills.lockBtn') }}</button>
                <button type="button" class="skill-op-btn" :disabled="anyBusy" @click="toggleSkill(item)">{{ item.enabled ? t('mcp.disable') : t('common.enable') }}</button>
                <button type="button" class="skill-edit-btn" :disabled="anyBusy" @click="openEdit(item)">{{ t('common.edit') }}</button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-if="evoNotice" class="settings-table-feedback" :class="`is-${evoTone}`" role="status">
        <span class="settings-table-feedback-body">
          <Icon :name="evoTone === 'ok' ? 'check' : 'info'" :size="14" />
          <span>{{ evoNotice }}</span>
        </span>
        <button type="button" class="icon-button settings-table-feedback-close" :aria-label="t('common.close')" @click="evoNotice = ''">
          <Icon name="close" :size="12" />
        </button>
      </div>
    </div>
    <section v-if="taskSkills.length || draftError" class="skill-draft-library">
      <h3>{{ t('skills.savedFromTasksHeading') }}</h3>
      <p v-if="draftError" class="error small" role="alert">{{ draftError }}</p>
      <ul v-else>
        <li v-for="item in taskSkills" :key="item.task_id">
          <div>
            <strong>{{ item.name }}</strong>
            <span class="muted small">
              {{ item.latest_version ? t('skills.publishedVersion', { version: item.latest_version }) : t('skills.unpublishedDraft') }}
              {{ item.latest_version && item.published_revision !== item.revision ? t('skills.hasNewDraft') : '' }}
            </span>
          </div>
          <button type="button" @click="emit('skillDraft', item.task_id)">{{ t('skills.open') }}</button>
        </li>
      </ul>
    </section>
    <footer v-if="!page" class="settings-footer">
      <div class="settings-footer-actions"><button type="button" :disabled="anyBusy" @click="emit('close')">{{ t('common.done') }}</button></div>
    </footer>
  </template>

  <template v-else>
    <div class="settings-subpage-head">
      <button type="button" class="icon-button settings-back-btn" :aria-label="t('skills.backAria')" :disabled="anyBusy" @click="cancelEdit"><Icon name="left" :size="18" /></button>
      <h3>{{ isNew ? t('skills.newTitle') : t('skills.editNamedTitle', { name: draftName || draftId }) }}</h3>
    </div>

    <div class="settings-form-columns settings-skill-columns">
      <section class="modal-card">
        <h4>{{ t('skills.sectionProfile') }}</h4>
        <div class="modal-card-content">
          <label class="modal-field">
            <span>{{ t('skills.idLabel') }}</span>
            <input id="skill-id" v-model="draftId" maxlength="64" :placeholder="t('skills.idPlaceholder')" :disabled="anyBusy || !isNew">
          </label>
          <label class="modal-field">
            <span>{{ t('bot.form.name') }}</span>
            <input id="skill-name" v-model="draftName" maxlength="80" :placeholder="t('skills.namePlaceholder')" :disabled="anyBusy">
          </label>
          <label class="modal-field">
            <span>{{ t('skills.colSummary') }}</span>
            <input id="skill-desc" v-model="draftDescription" maxlength="400" :placeholder="t('skills.descPlaceholder')" :disabled="anyBusy">
          </label>
          <div class="modal-field">
            <label for="skill-context">{{ t('skills.contextLabel') }}</label>
            <DarkSelect id="skill-context" v-model="draftContext" :options="[...contextOptions]" :aria-label="t('skills.contextLabel')" :disabled="anyBusy" />
          </div>
          <label class="skill-enable-option"><input v-model="draftEnabled" type="checkbox" :disabled="anyBusy">{{ t('skills.enableSkill') }}</label>
        </div>
      </section>

      <section class="modal-card skill-editor-card">
        <h4>{{ t('skills.contentHeading') }}<span class="provider-proto-tag">Markdown</span></h4>
        <div class="modal-card-content">
          <label for="skill-content" class="skill-mobile-content-label">{{ t('skills.contentLabelMobile') }}</label>
          <textarea id="skill-content" v-model="draftContent" :aria-label="t('skills.contentLabelMobile')" rows="9" :placeholder="t('skills.contentPlaceholder')" :disabled="anyBusy" />
        </div>
      </section>
    </div>

    <footer class="settings-footer">
      <p v-if="error" class="settings-footer-status error small" role="alert">{{ error }}</p>
      <div class="settings-footer-actions">
        <button v-if="!isNew" type="button" class="settings-danger-action" :disabled="anyBusy" @click="removeSkill(draftId)"><Icon name="delete" :size="15" />{{ t('skills.deleteSkill') }}</button>
        <button type="button" :disabled="anyBusy" @click="cancelEdit">{{ t('common.cancel') }}</button>
        <button type="button" class="accent" :disabled="anyBusy" @click="submitSkill">{{ busy ? t('vault.saving') : t('skills.saveSkill') }}</button>
      </div>
    </footer>
  </template>
</template>
