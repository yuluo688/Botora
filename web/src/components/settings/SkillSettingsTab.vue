<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { deleteSkill, listSkills, saveSkill } from '@/api'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { formatErrorMessage } from '@/utils/format'
import type { SkillItem } from '@/types'

const emit = defineEmits<{
  changed: []
  loaded: [count: number]
  dirtyChange: [dirty: boolean]
}>()

const CONTEXT_OPTIONS = [
  { value: '', label: '默认（内联加载到当前对话）' },
  { value: 'fork', label: 'Fork（独立子任务执行）' },
  { value: 'fork_with_context', label: 'Fork + 历史（携带对话子任务执行）' },
] as const

const skills = ref<SkillItem[]>([])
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
})
</script>

<template>
  <input
    ref="fileInput"
    type="file"
    accept=".md,.markdown,.txt"
    hidden
    @change="handleImportFile"
  >

  <template v-if="page === 'list'">
    <div class="settings-panel-head">
      <h3>Skill 技能</h3>
      <div class="provider-card-actions">
        <button type="button" class="settings-compact-btn" :disabled="anyBusy" @click="triggerImport">
          导入 SKILL.md
        </button>
        <button
          id="add-skill-btn"
          type="button"
          class="accent settings-compact-btn"
          :disabled="anyBusy"
          @click="openCreate"
        >
          <Icon name="plus" :size="12" /> 新建 Skill
        </button>
      </div>
    </div>

    <p class="muted small settings-tab-intro">
      Skill 仅从本机数据目录（data_dir/skills）读取，由 Eino 中间件按需加载并按 Bot 授权启用。
    </p>

    <p v-if="error" class="error small" role="alert">{{ error }}</p>
    <p v-else-if="notice" class="settings-notice small" role="status">
      <Icon name="check" :size="13" /> {{ notice }}
    </p>

    <div v-if="loading && skills.length === 0" class="settings-state-card">
      <p class="muted">正在读取 Skill 列表…</p>
    </div>

    <div v-else-if="skills.length === 0" class="provider-empty-card">
      <Icon name="file" :size="20" class="muted" />
      <p>尚未添加任何 SKILL.md</p>
      <button type="button" class="accent settings-compact-btn" :disabled="anyBusy" @click="openCreate">
        <Icon name="plus" :size="12" /> 创建第一个 Skill
      </button>
    </div>

    <div v-else class="provider-list">
      <div v-for="item in skills" :key="item.id" class="provider-card">
        <div class="provider-card-head">
          <div class="provider-card-title">
            <strong>{{ item.name || item.id }}</strong>
            <span class="provider-proto-tag">{{ item.id }}</span>
            <span class="provider-proto-tag">{{ item.enabled ? '已启用' : '已停用' }}</span>
          </div>
          <div class="provider-card-actions">
            <button type="button" class="text-button" :disabled="anyBusy" @click="toggleSkill(item)">
              {{ item.enabled ? '停用' : '启用' }}
            </button>
            <button type="button" class="text-button" :disabled="anyBusy" @click="openEdit(item)">
              编辑
            </button>
          </div>
        </div>
        <div class="provider-card-url">{{ item.description }}</div>
      </div>
    </div>
  </template>

  <template v-else>
    <div class="settings-subpage-head">
      <button type="button" class="text-button settings-back-btn" :disabled="anyBusy" @click="cancelEdit">
        <Icon name="left" :size="14" /> 返回 Skill 列表
      </button>
      <h3>{{ isNew ? '新建 Skill' : `编辑 Skill · ${draftId}` }}</h3>
    </div>

    <div class="settings-card-group">
      <div class="settings-grid-2">
        <div class="settings-field">
          <label for="skill-id">Skill ID（目录名）</label>
          <input
            id="skill-id"
            v-model="draftId"
            maxlength="64"
            placeholder="例如：weekly-digest"
            :disabled="anyBusy || !isNew"
          >
        </div>
        <div class="settings-field">
          <label for="skill-name">名称</label>
          <input
            id="skill-name"
            v-model="draftName"
            maxlength="80"
            placeholder="默认同 Skill ID"
            :disabled="anyBusy"
          >
        </div>
      </div>

      <div class="settings-field">
        <label for="skill-desc">简介（用于模型判断是否按需载入）</label>
        <input
          id="skill-desc"
          v-model="draftDescription"
          maxlength="400"
          placeholder="例如：按团队规范整理每周进展与风险摘要"
          :disabled="anyBusy"
        >
      </div>

      <div class="settings-field">
        <label for="skill-context">执行模式</label>
        <DarkSelect
          id="skill-context"
          v-model="draftContext"
          :options="CONTEXT_OPTIONS"
          aria-label="执行模式"
          :disabled="anyBusy"
        />
      </div>

      <label class="provider-check-pill inline-toggle-pill">
        <input v-model="draftEnabled" type="checkbox" :disabled="anyBusy">
        <span>启用此 Skill</span>
      </label>

      <div class="settings-field">
        <label for="skill-content">Skill 正文（Markdown）</label>
        <textarea
          id="skill-content"
          v-model="draftContent"
          rows="8"
          placeholder="# 使用说明&#10;写下分步流程、输出格式或约束……"
          :disabled="anyBusy"
        />
      </div>

      <p v-if="error" class="error small" role="alert">{{ error }}</p>
    </div>

    <div class="settings-footer">
      <div class="settings-footer-actions">
        <button
          v-if="!isNew"
          type="button"
          class="danger-button"
          :disabled="anyBusy"
          @click="removeSkill(draftId)"
        >
          删除 Skill
        </button>
        <button type="button" :disabled="anyBusy" @click="cancelEdit">取消</button>
        <button type="button" class="accent" :disabled="anyBusy" @click="submitSkill">
          {{ busy ? '保存中…' : '保存 Skill' }}
        </button>
      </div>
    </div>
  </template>
</template>
