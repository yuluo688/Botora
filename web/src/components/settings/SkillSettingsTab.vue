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
import { formatErrorMessage } from '@/utils/format'
import { formatByteLimit, resolveCapacityLimits } from '@/utils/limits'
import type { CapacityLimits, SkillDraftSummary, SkillItem, SkillTelemetryItem } from '@/types'

const props = defineProps<{ page?: boolean; draftRefresh?: number; limits?: Partial<CapacityLimits> }>()
const activeLimits = computed(() => resolveCapacityLimits(props.limits))

const emit = defineEmits<{
  close: []
  subpage: [title: string]
  changed: []
  loaded: [count: number]
  dirtyChange: [dirty: boolean]
  skillDraft: [taskId: string]
}>()

const CONTEXT_OPTIONS = [
  { value: '', label: '默认（内联加载到当前对话）' },
  { value: 'fork', label: 'Fork（独立子任务执行）' },
  { value: 'fork_with_context', label: 'Fork + 历史（携带对话子任务执行）' },
] as const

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
  emit('subpage', page.value === 'edit' ? (isNew.value ? '新建 Skill' : '编辑 Skill') : '')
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
    evoNotice.value = rep.safe
      ? `安全扫描通过（风险分 ${rep.risk_score}）`
      : `安全告警：${rep.findings?.[0]?.detail ?? '存在高风险片段'}`
  } catch (err) {
    evoNotice.value = formatErrorMessage(err)
  }
}

async function runStaticVerification(id: string): Promise<void> {
  evoNotice.value = ''
  try {
    const rep = await verifySkill(id)
    evoNotice.value = rep.ok
      ? `静态验证通过（${rep.checks_passed}/${rep.checks_total}）`
      : `静态验证未通过（${rep.checks_passed}/${rep.checks_total}）：${rep.output}`
    await refreshTelemetry()
  } catch (err) {
    evoNotice.value = formatErrorMessage(err)
  }
}

async function toggleSkillLock(id: string): Promise<void> {
  const cur = telemetryMap.value[id]?.user_locked ?? false
  try {
    await lockSkill(id, !cur)
    await refreshTelemetry()
  } catch (err) {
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
    error.value = 'Skill ID 仅支持英文、数字、点、下划线和连字符（如 code-review）'
    return
  }
  const desc = draftDescription.value.trim()
  if (!desc) {
    error.value = '请填写 Skill 描述（模型据此判断是否加载该技能）'
    return
  }
  if (new Blob([draftContent.value]).size > activeLimits.value.skill_max_bytes) {
    error.value = `Skill 正文不能超过 ${formatByteLimit(activeLimits.value.skill_max_bytes)}`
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
    notice.value = `已保存 Skill「${id}」`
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
    notice.value = `已删除 Skill「${id}」`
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
    error.value = `SKILL.md 文件不能超过 ${formatByteLimit(activeLimits.value.skill_max_bytes)}`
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
      <h3>Skill 技能</h3>
      <div class="provider-card-actions">
        <button type="button" :disabled="anyBusy" @click="triggerImport"><Icon name="upload" :size="14" />导入 SKILL.md</button>
        <button id="add-skill-btn" type="button" class="accent" :disabled="anyBusy" @click="openCreate"><Icon name="plus" :size="14" />新建 Skill</button>
      </div>
    </div>

    <p v-if="error" class="error small" role="alert">{{ error }}</p>
    <p v-else-if="notice" class="settings-notice small" role="status"><Icon name="check" :size="13" />{{ notice }}</p>
    <div v-if="loading && skills.length === 0" class="settings-state-card"><p class="muted">正在读取 Skill 列表…</p></div>
    <div v-else-if="skills.length === 0" class="provider-empty-card"><Icon name="file" :size="22" /><p>尚未添加任何 SKILL.md</p></div>
    <div v-else class="settings-table">
      <table aria-label="技能列表">
        <thead><tr><th>技能名称</th><th>简介</th><th>状态</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-for="item in skills" :key="item.id">
            <th scope="row" :title="item.id">
              {{ item.name || item.id }}
              <small v-if="telemetryMap[item.id]" class="muted">
                · 置信度 {{ Math.round(telemetryMap[item.id].confidence * 100) }}%
                <template v-if="telemetryMap[item.id].user_locked"> · 已锁定</template>
              </small>
            </th>
            <td><span class="settings-cell-text" :title="item.description">{{ item.description }}</span></td>
            <td><span class="provider-default-badge" :class="{ 'is-muted': !item.enabled }">{{ item.enabled ? '已启用' : '已停用' }}</span></td>
            <td class="settings-table-controls">
              <button type="button" class="text-button" :disabled="anyBusy" @click="runSecurityScan(item.id)">扫描</button>
              <button type="button" class="text-button" :disabled="anyBusy" @click="runStaticVerification(item.id)">静态验证</button>
              <button type="button" class="text-button" :disabled="anyBusy" @click="toggleSkillLock(item.id)">{{ telemetryMap[item.id]?.user_locked ? '解锁' : '锁定' }}</button>
              <button type="button" class="text-button" :disabled="anyBusy" @click="toggleSkill(item)">{{ item.enabled ? '停用' : '启用' }}</button>
              <button type="button" :disabled="anyBusy" @click="openEdit(item)">编辑</button>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-if="evoNotice" class="hint small" style="margin-top:8px">{{ evoNotice }}</p>
    </div>
    <section v-if="taskSkills.length || draftError" class="skill-draft-library">
      <h3>从任务保存的 Skill</h3>
      <p v-if="draftError" class="error small" role="alert">{{ draftError }}</p>
      <ul v-else>
        <li v-for="item in taskSkills" :key="item.task_id">
          <div>
            <strong>{{ item.name }}</strong>
            <span class="muted small">
              {{ item.latest_version ? `已发布 v${item.latest_version}` : '未发布草稿' }}
              {{ item.latest_version && item.published_revision !== item.revision ? ' · 有新草稿' : '' }}
            </span>
          </div>
          <button type="button" @click="emit('skillDraft', item.task_id)">打开</button>
        </li>
      </ul>
    </section>
    <footer v-if="!page" class="settings-footer">
      <div class="settings-footer-actions"><button type="button" :disabled="anyBusy" @click="emit('close')">完成</button></div>
    </footer>
  </template>

  <template v-else>
    <div class="settings-subpage-head">
      <button type="button" class="icon-button settings-back-btn" aria-label="返回 Skill 列表" :disabled="anyBusy" @click="cancelEdit"><Icon name="left" :size="18" /></button>
      <h3>{{ isNew ? '新建 Skill' : '编辑 · ' + (draftName || draftId) }}</h3>
    </div>

    <div class="settings-form-columns settings-skill-columns">
      <section class="modal-card">
        <h4>技能资料</h4>
        <div class="modal-card-content">
          <label class="modal-field">
            <span>Skill ID（目录名）</span>
            <input id="skill-id" v-model="draftId" maxlength="64" placeholder="输入目录名" :disabled="anyBusy || !isNew">
          </label>
          <label class="modal-field">
            <span>名称</span>
            <input id="skill-name" v-model="draftName" maxlength="80" placeholder="输入名称" :disabled="anyBusy">
          </label>
          <label class="modal-field">
            <span>简介</span>
            <input id="skill-desc" v-model="draftDescription" maxlength="400" placeholder="输入简介" :disabled="anyBusy">
          </label>
          <div class="modal-field">
            <label for="skill-context">执行模式</label>
            <DarkSelect id="skill-context" v-model="draftContext" :options="CONTEXT_OPTIONS" aria-label="执行模式" :disabled="anyBusy" />
          </div>
          <label class="skill-enable-option"><input v-model="draftEnabled" type="checkbox" :disabled="anyBusy">启用此 Skill</label>
        </div>
      </section>

      <section class="modal-card skill-editor-card">
        <h4>Skill 正文 <span class="provider-proto-tag">Markdown</span></h4>
        <div class="modal-card-content">
          <label for="skill-content" class="skill-mobile-content-label">Skill 正文（Markdown）</label>
          <textarea id="skill-content" v-model="draftContent" aria-label="Skill 正文（Markdown）" rows="9" placeholder="# 使用说明" :disabled="anyBusy" />
        </div>
      </section>
    </div>

    <footer class="settings-footer">
      <p v-if="error" class="settings-footer-status error small" role="alert">{{ error }}</p>
      <div class="settings-footer-actions">
        <button v-if="!isNew" type="button" class="settings-danger-action" :disabled="anyBusy" @click="removeSkill(draftId)"><Icon name="delete" :size="15" />删除 Skill</button>
        <button type="button" :disabled="anyBusy" @click="cancelEdit">取消</button>
        <button type="button" class="accent" :disabled="anyBusy" @click="submitSkill">{{ busy ? '保存中…' : '保存 Skill' }}</button>
      </div>
    </footer>
  </template>
</template>
