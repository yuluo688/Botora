<script setup lang="ts">
import { computed, nextTick, onMounted, ref, useId, watch } from 'vue'
import {
  bindSkillVersion,
  createSkillDraft,
  getSkillDraft,
  getSkillVersion,
  publishSkillDraft,
  saveSkillDraft,
  trialSkillDraft,
} from '@/api'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { formatErrorMessage, formatMessageDividerTime } from '@/utils/format'
import { ApiError, type Bot, type SkillDraftView, type SkillExample, type SkillExampleResult, type SkillVersion } from '@/types'

const props = defineProps<{ taskId: string; create?: boolean; bots: Bot[] }>()
const emit = defineEmits<{ close: []; expired: [] }>()

const stages = [
  { id: 'draft', label: '草稿与差异' },
  { id: 'examples', label: '样例试跑' },
  { id: 'publish', label: '发布与版本' },
] as const
const stage = ref<(typeof stages)[number]['id']>('draft')
const dialog = ref<HTMLDialogElement | null>(null)
const heading = ref<HTMLHeadingElement | null>(null)
const body = ref<HTMLDivElement | null>(null)
const titleId = useId()
const view = ref<SkillDraftView | null>(null)
const markdown = ref('')
const examples = ref<SkillExample[]>([])
const exampleChoice = ref('0')
const trialBot = ref('')
const trialResult = ref<SkillExampleResult | null>(null)
const targets = ref<string[]>([])
const bindingBot = ref('')
const bindingVersion = ref('0')
const preview = ref<SkillVersion | null>(null)
const pending = ref('')
const error = ref('')
const notice = ref('')
const stale = ref(false)
const discard = ref(false)

const draft = computed(() => view.value?.draft)
const activeBots = computed(() => props.bots.filter((bot) => !bot.archived))
const botOptions = computed(() => activeBots.value.map((bot) => ({ value: bot.id, label: bot.name })))
const selectedExample = computed(() => examples.value[Number(exampleChoice.value)])
const exampleOptions = computed(() => examples.value.map((example, index) => ({
  value: String(index),
  label: example.name.trim() || '新样例',
})))
const diffLines = computed(() => view.value?.diff ? view.value.diff.trimEnd().split('\n').slice(3) : [])
const dirty = computed(() => Boolean(draft.value && (
  markdown.value !== draft.value.markdown || JSON.stringify(examples.value) !== JSON.stringify(draft.value.examples)
)))
const blocked = computed(() => Boolean(pending.value) || stale.value)
const publishVersion = computed(() => {
  if (!draft.value) return 1
  return draft.value.latest_version + Number(draft.value.revision !== draft.value.published_revision)
})
const currentBinding = computed(() => draft.value?.bindings[bindingBot.value] || 0)
const versionOptions = computed(() => [
  { value: '0', label: '停用' },
  ...(view.value?.versions ?? []).map((version) => ({ value: String(version.version), label: `v${version.version} · ${version.name}` })),
])

watch([exampleChoice, trialBot], () => { trialResult.value = null })
watch([bindingBot, currentBinding], () => { bindingVersion.value = String(currentBinding.value) })

function selectStage(value: typeof stage.value): void {
  stage.value = value
  if (body.value) body.value.scrollTop = 0
}

async function perform(label: string, operation: () => Promise<void>): Promise<void> {
  if (pending.value) return
  pending.value = label
  error.value = ''
  notice.value = ''
  try {
    await operation()
  } catch (err) {
    if (err instanceof ApiError) {
      if (err.status === 401) emit('expired')
      stale.value = err.code === 'skill_changed'
    }
    error.value = formatErrorMessage(err)
  } finally {
    pending.value = ''
  }
}

function setEditor(next: SkillDraftView): void {
  view.value = next
  markdown.value = next.draft.markdown
  examples.value = next.draft.examples.map((example) => ({ ...example }))
  if (Number(exampleChoice.value) >= examples.value.length) exampleChoice.value = '0'
  trialResult.value = null
}

async function load(): Promise<void> {
  await perform(props.create && !view.value ? '正在从任务起草 Skill…' : '正在读取 Skill 草稿…', async () => {
    const next = await (props.create && !view.value ? createSkillDraft(props.taskId) : getSkillDraft(props.taskId))
    setEditor(next)
    stale.value = false
    const defaultBot = activeBots.value.find((bot) => bot.id === next.draft.bot_id) || activeBots.value[0]
    trialBot.value ||= defaultBot?.id || ''
    bindingBot.value ||= defaultBot?.id || ''
  })
}

function save(): void {
  if (!draft.value || !dirty.value || blocked.value) return
  const revision = draft.value.revision
  void perform('正在保存草稿…', async () => {
    setEditor(await saveSkillDraft(props.taskId, { revision, markdown: markdown.value, examples: examples.value }))
    notice.value = '草稿已保存'
  })
}

function addExample(): void {
  if (examples.value.length >= 16) return
  examples.value.push({ name: '', input: '', expected: '' })
  exampleChoice.value = String(examples.value.length - 1)
  void nextTick(() => dialog.value?.querySelector<HTMLInputElement>('#skill-example-name')?.focus())
}

function removeExample(): void {
  const index = Number(exampleChoice.value)
  examples.value.splice(index, 1)
  exampleChoice.value = String(Math.max(0, Math.min(index, examples.value.length - 1)))
  trialResult.value = null
}

function runExample(): void {
  if (!draft.value || !selectedExample.value || !trialBot.value || dirty.value || blocked.value) return
  const revision = draft.value.revision
  trialResult.value = null
  void perform('正在试跑样例…', async () => {
    trialResult.value = await trialSkillDraft(props.taskId, revision, trialBot.value, Number(exampleChoice.value))
  })
}

function publish(): void {
  const saved = draft.value
  if (!saved || !targets.value.length || dirty.value || blocked.value) return
  const selected = targets.value.map((bot) => ({ bot_id: bot, version: saved.bindings[bot] || 0 }))
  void perform('正在发布 Skill…', async () => {
    const next = await publishSkillDraft(props.taskId, saved.revision, selected)
    view.value = next
    bindingBot.value = selected[0]?.bot_id ?? bindingBot.value
    targets.value = []
    notice.value = `已将 v${next.draft.latest_version} 发布到所选 Bot`
  })
}

function applyBinding(): void {
  const botId = bindingBot.value
  const version = Number(bindingVersion.value)
  if (!botId || version === currentBinding.value || blocked.value || dirty.value) return
  void perform('正在切换 Skill 版本…', async () => {
    setEditor(await bindSkillVersion(props.taskId, botId, currentBinding.value, version))
    notice.value = version ? `此 Bot 已固定到 v${version}` : '此 Bot 已停用该 Skill'
  })
}

function inspectVersion(version: number): void {
  void perform('正在读取发布版本…', async () => {
    preview.value = await getSkillVersion(props.taskId, version)
  })
}

function close(): void {
  dialog.value?.close()
  emit('close')
}

function requestClose(): void {
  if (pending.value) return
  if (dirty.value) discard.value = true
  else close()
}

onMounted(() => {
  dialog.value?.showModal?.()
  heading.value?.focus()
  void load()
})
</script>

<template>
  <Teleport to="body">
    <dialog
      ref="dialog"
      class="bot-dialog skill-draft-dialog"
      :class="{ 'is-ready': draft }"
      :aria-labelledby="titleId"
      @cancel.prevent="requestClose"
    >
      <header class="section-header modal-header">
        <div class="modal-title">
          <span class="modal-glyph"><Icon name="file" :size="17" /></span>
          <div class="skill-draft-title">
            <h2 :id="titleId" ref="heading" tabindex="-1">{{ draft?.name || 'Skill 草稿' }}</h2>
            <span v-if="draft" class="muted small">
              {{ draft.latest_version ? `已发布 v${draft.latest_version}` : '未发布草稿' }}
            </span>
          </div>
        </div>
        <button type="button" class="icon-button" aria-label="关闭 Skill 草稿" :disabled="Boolean(pending)" @click="requestClose">
          <Icon name="close" :size="17" />
        </button>
      </header>

      <nav v-if="draft" class="skill-draft-nav" aria-label="Skill 草稿操作">
        <button v-for="item in stages" :key="item.id" type="button" :aria-pressed="stage === item.id"
          :disabled="Boolean(pending)" @click="selectStage(item.id)">{{ item.label }}</button>
      </nav>

      <div ref="body" class="skill-draft-body">
        <div v-if="draft && stage === 'draft'" class="skill-draft-grid">
          <section class="modal-card">
            <h3>SKILL.md</h3>
            <div class="modal-card-content">
              <label class="modal-field">
                <span class="sr-only">编辑 SKILL.md</span>
                <textarea id="skill-draft-markdown" v-model="markdown" rows="15" spellcheck="false" :disabled="blocked" />
              </label>
            </div>
          </section>
          <section class="modal-card">
            <h3>{{ draft.latest_version ? `与 v${draft.latest_version} 的差异` : '新增内容' }}</h3>
            <div class="modal-card-content">
              <p v-if="dirty" class="muted small">保存草稿后更新差异。</p>
              <pre v-if="diffLines.length" class="skill-draft-preview" aria-label="保存的差异"><span
                v-for="(line, index) in diffLines"
                :key="index"
                :data-change="line[0]"
              >{{ line || ' ' }}</span></pre>
              <p v-else class="muted">SKILL.md 与最新发布版本一致。</p>
            </div>
          </section>
        </div>

        <div v-else-if="draft && stage === 'examples'" class="skill-draft-grid">
          <section class="modal-card">
            <h3>样例</h3>
            <div class="modal-card-content">
              <div class="skill-draft-inline">
                <DarkSelect v-if="examples.length" v-model="exampleChoice" :options="exampleOptions" aria-label="选择样例" :disabled="blocked" />
                <button type="button" :disabled="blocked || examples.length >= 16" @click="addExample">
                  <Icon name="plus" :size="14" /> 添加样例
                </button>
              </div>
              <template v-if="selectedExample">
                <label class="modal-field">
                  <span>样例名称</span>
                  <input id="skill-example-name" v-model="selectedExample.name" maxlength="80" :disabled="blocked">
                </label>
                <label class="modal-field">
                  <span>样例输入</span>
                  <textarea v-model="selectedExample.input" rows="4" :disabled="blocked" />
                </label>
                <label class="modal-field">
                  <span>预期结果（选填）</span>
                  <textarea v-model="selectedExample.expected" rows="3" :disabled="blocked" />
                </label>
                <button type="button" class="text-button" :disabled="blocked" @click="removeExample">移除此样例</button>
              </template>
              <p v-else class="muted">添加并保存一条可重复使用的输入。</p>
            </div>
          </section>
          <section class="modal-card">
            <h3>试跑结果</h3>
            <div class="modal-card-content">
              <label class="modal-field">
                <span>试跑 Bot</span>
                <DarkSelect v-model="trialBot" :options="botOptions" aria-label="试跑 Bot" :disabled="blocked" />
              </label>
              <p class="muted small">使用该 Bot 的模型和分工进行文本试跑。</p>
              <button type="button" class="accent" :disabled="blocked || dirty || !selectedExample || !trialBot" @click="runExample">
                <Icon name="play" :size="14" /> 试跑所选样例
              </button>
              <template v-if="trialResult">
                <pre class="skill-draft-preview" aria-label="样例输出">{{ trialResult.output }}</pre>
                <template v-if="trialResult.expected">
                  <h4>预期结果</h4>
                  <pre class="skill-draft-preview">{{ trialResult.expected }}</pre>
                </template>
              </template>
            </div>
          </section>
        </div>

        <div v-else-if="draft && stage === 'publish'" class="skill-draft-grid">
          <section class="modal-card">
            <h3>发布给 Bot</h3>
            <div class="modal-card-content">
              <div v-if="activeBots.length" class="skill-draft-targets">
                <label v-for="bot in activeBots" :key="bot.id">
                  <input v-model="targets" type="checkbox" :value="bot.id" :disabled="blocked">
                  <span>{{ bot.name }}</span>
                  <span class="muted small">{{ draft.bindings[bot.id] ? `v${draft.bindings[bot.id]}` : '未启用' }}</span>
                </label>
              </div>
              <p v-else class="muted">当前没有可选的 Bot。</p>
              <button type="button" class="accent" :disabled="blocked || dirty || !targets.length" @click="publish">
                发布 v{{ publishVersion }}
              </button>
            </div>
          </section>
          <section class="modal-card">
            <h3>版本与回退</h3>
            <div class="modal-card-content">
              <template v-if="view?.versions.length">
                <label class="modal-field">
                  <span>管理 Bot</span>
                  <DarkSelect v-model="bindingBot" :options="botOptions" aria-label="管理 Bot" :disabled="blocked" />
                </label>
                <label class="modal-field">
                  <span>固定版本</span>
                  <DarkSelect v-model="bindingVersion" :options="versionOptions" aria-label="固定版本" :disabled="blocked || !bindingBot" />
                </label>
                <button type="button" :disabled="blocked || dirty || !bindingBot || currentBinding === Number(bindingVersion)" @click="applyBinding">
                  {{ Number(bindingVersion) > 0 && currentBinding > Number(bindingVersion) ? '回退所选 Bot' : '更新版本绑定' }}
                </button>
                <ul class="skill-draft-versions" aria-label="已发布版本">
                  <li v-for="version in view.versions" :key="version.version">
                    <span>v{{ version.version }} · {{ version.name }}</span>
                    <time class="muted small" :datetime="version.published_at">{{ formatMessageDividerTime(version.published_at) }}</time>
                    <button type="button" class="text-button" :disabled="blocked" @click="inspectVersion(version.version)">查看</button>
                  </li>
                </ul>
              </template>
              <p v-else class="muted">发布后可为每个 Bot 单独切换版本。</p>
            </div>
          </section>
          <section v-if="preview" class="modal-card skill-draft-version-preview">
            <h3>v{{ preview.version }} · {{ preview.name }}</h3>
            <div class="modal-card-content"><pre class="skill-draft-preview">{{ preview.markdown }}</pre></div>
          </section>
        </div>
      </div>

      <footer class="skill-draft-footer">
        <div aria-live="polite">
          <p v-if="error" class="error small" role="alert">{{ error }}</p>
          <p v-else-if="pending || notice" class="muted small" role="status">{{ pending || notice }}</p>
          <p v-else-if="dirty" class="muted small">还有未保存的更改。</p>
        </div>
        <div class="skill-draft-footer-actions">
          <button v-if="stale || (!draft && error)" type="button" :disabled="Boolean(pending)" @click="load">
            {{ stale ? '重新读取草稿' : '重试' }}
          </button>
          <button v-if="draft" type="button" class="accent" :disabled="blocked || !dirty" @click="save">保存草稿</button>
        </div>
      </footer>
    </dialog>
  </Teleport>
  <ConfirmDialog
    v-if="discard"
    title="放弃未保存的更改？"
    text="关闭后会保留上次保存的草稿和样例。"
    confirm="放弃更改"
    cancel="继续编辑"
    @confirm="close"
    @close="discard = false"
  />
</template>
