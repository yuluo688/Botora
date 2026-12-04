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
import { useLocale } from '@/composables/useLocale'
import { formatErrorMessage, formatMessageDividerTime } from '@/utils/format'
import { ApiError, type Bot, type SkillDraftView, type SkillExample, type SkillExampleResult, type SkillVersion } from '@/types'

const props = defineProps<{ taskId: string; create?: boolean; bots: Bot[] }>()
const emit = defineEmits<{ close: []; expired: [] }>()

const { t } = useLocale()

const stages = computed(() => [
  { id: 'draft', label: t('skillDraft.stageDraft') },
  { id: 'examples', label: t('skillDraft.stageExamples') },
  { id: 'publish', label: t('skillDraft.stagePublish') },
] as const)
const stage = ref<(typeof stages.value)[number]['id']>('draft')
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
  label: example.name.trim() || t('skillDraft.newExample'),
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
  { value: '0', label: t('mcp.disable') },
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
  await perform(props.create && !view.value ? t('skillDraft.creatingFromTask') : t('skillDraft.loadingDraft'), async () => {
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
  void perform(t('skillDraft.savingDraft'), async () => {
    setEditor(await saveSkillDraft(props.taskId, { revision, markdown: markdown.value, examples: examples.value }))
    notice.value = t('skillDraft.draftSaved')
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
  void perform(t('skillDraft.runningExample'), async () => {
    trialResult.value = await trialSkillDraft(props.taskId, revision, trialBot.value, Number(exampleChoice.value))
  })
}

function publish(): void {
  const saved = draft.value
  if (!saved || !targets.value.length || dirty.value || blocked.value) return
  const selected = targets.value.map((bot) => ({ bot_id: bot, version: saved.bindings[bot] || 0 }))
  void perform(t('skillDraft.publishing'), async () => {
    const next = await publishSkillDraft(props.taskId, saved.revision, selected)
    view.value = next
    bindingBot.value = selected[0]?.bot_id ?? bindingBot.value
    targets.value = []
    notice.value = t('skillDraft.publishedNotice', { version: next.draft.latest_version })
  })
}

function applyBinding(): void {
  const botId = bindingBot.value
  const version = Number(bindingVersion.value)
  if (!botId || version === currentBinding.value || blocked.value || dirty.value) return
  void perform(t('skillDraft.switchingVersion'), async () => {
    setEditor(await bindSkillVersion(props.taskId, botId, currentBinding.value, version))
    notice.value = version ? t('skillDraft.pinnedNotice', { version }) : t('skillDraft.disabledForBotNotice')
  })
}

function inspectVersion(version: number): void {
  void perform(t('skillDraft.loadingVersions'), async () => {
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
            <h2 :id="titleId" ref="heading" tabindex="-1">{{ draft?.name || t('skillDraft.titleFallback') }}</h2>
            <span v-if="draft" class="muted small">
              {{ draft.latest_version ? t('skills.publishedVersion', { version: draft.latest_version }) : t('skills.unpublishedDraft') }}
            </span>
          </div>
        </div>
        <button type="button" class="icon-button" :aria-label="t('skillDraft.closeAria')" :disabled="Boolean(pending)" @click="requestClose">
          <Icon name="close" :size="17" />
        </button>
      </header>

      <nav v-if="draft" class="skill-draft-nav" :aria-label="t('skillDraft.navAria')">
        <button v-for="item in stages" :key="item.id" type="button" :aria-pressed="stage === item.id"
          :disabled="Boolean(pending)" @click="selectStage(item.id)">{{ item.label }}</button>
      </nav>

      <div ref="body" class="skill-draft-body">
        <div v-if="draft && stage === 'draft'" class="skill-draft-grid">
          <section class="modal-card">
            <h3>SKILL.md</h3>
            <div class="modal-card-content">
              <label class="modal-field">
                <span class="sr-only">{{ t('skillDraft.editMdSr') }}</span>
                <textarea id="skill-draft-markdown" v-model="markdown" rows="15" spellcheck="false" :disabled="blocked" />
              </label>
            </div>
          </section>
          <section class="modal-card">
            <h3>{{ draft.latest_version ? t('skillDraft.diffFromVersion', { version: draft.latest_version }) : t('skillDraft.newContentHeading') }}</h3>
            <div class="modal-card-content">
              <p v-if="dirty" class="muted small">{{ t('skillDraft.saveToUpdateDiff') }}</p>
              <pre v-if="diffLines.length" class="skill-draft-preview" :aria-label="t('skillDraft.savedDiffAria')"><span
                v-for="(line, index) in diffLines"
                :key="index"
                :data-change="line[0]"
              >{{ line || ' ' }}</span></pre>
              <p v-else class="muted">{{ t('skillDraft.matchesLatest') }}</p>
            </div>
          </section>
        </div>

        <div v-else-if="draft && stage === 'examples'" class="skill-draft-grid">
          <section class="modal-card">
            <h3>{{ t('skillDraft.examplesHeading') }}</h3>
            <div class="modal-card-content">
              <div class="skill-draft-inline">
                <DarkSelect v-if="examples.length" v-model="exampleChoice" :options="exampleOptions" :aria-label="t('skillDraft.selectExampleAria')" :disabled="blocked" />
                <button type="button" :disabled="blocked || examples.length >= 16" @click="addExample">
                  <Icon name="plus" :size="14" /> {{ t('skillDraft.addExample') }}
                </button>
              </div>
              <template v-if="selectedExample">
                <label class="modal-field">
                  <span>{{ t('skillDraft.exampleName') }}</span>
                  <input id="skill-example-name" v-model="selectedExample.name" maxlength="80" :disabled="blocked">
                </label>
                <label class="modal-field">
                  <span>{{ t('skillDraft.exampleInput') }}</span>
                  <textarea v-model="selectedExample.input" rows="4" :disabled="blocked" />
                </label>
                <label class="modal-field">
                  <span>{{ t('skillDraft.expectedOutputOptional') }}</span>
                  <textarea v-model="selectedExample.expected" rows="3" :disabled="blocked" />
                </label>
                <button type="button" class="text-button" :disabled="blocked" @click="removeExample">{{ t('skillDraft.removeExample') }}</button>
              </template>
              <p v-else class="muted">{{ t('skillDraft.examplesEmpty') }}</p>
            </div>
          </section>
          <section class="modal-card">
            <h3>{{ t('skillDraft.trialHeading') }}</h3>
            <div class="modal-card-content">
              <label class="modal-field">
                <span>{{ t('skillDraft.trialBot') }}</span>
                <DarkSelect v-model="trialBot" :options="botOptions" :aria-label="t('skillDraft.trialBot')" :disabled="blocked" />
              </label>
              <p class="muted small">{{ t('skillDraft.trialHint') }}</p>
              <button type="button" class="accent" :disabled="blocked || dirty || !selectedExample || !trialBot" @click="runExample">
                <Icon name="play" :size="14" /> {{ t('skillDraft.runSelectedExample') }}
              </button>
              <template v-if="trialResult">
                <pre class="skill-draft-preview" :aria-label="t('skillDraft.exampleOutputAria')">{{ trialResult.output }}</pre>
                <template v-if="trialResult.expected">
                  <h4>{{ t('skillDraft.expectedResultHeading') }}</h4>
                  <pre class="skill-draft-preview">{{ trialResult.expected }}</pre>
                </template>
              </template>
            </div>
          </section>
        </div>

        <div v-else-if="draft && stage === 'publish'" class="skill-draft-grid">
          <section class="modal-card">
            <h3>{{ t('skillDraft.publishToBotsHeading') }}</h3>
            <div class="modal-card-content">
              <div v-if="activeBots.length" class="skill-draft-targets">
                <label v-for="bot in activeBots" :key="bot.id">
                  <input v-model="targets" type="checkbox" :value="bot.id" :disabled="blocked">
                  <span>{{ bot.name }}</span>
                  <span class="muted small">{{ draft.bindings[bot.id] ? `v${draft.bindings[bot.id]}` : t('skillDraft.notEnabled') }}</span>
                </label>
              </div>
              <p v-else class="muted">{{ t('skillDraft.noAvailableBots') }}</p>
              <button type="button" class="accent" :disabled="blocked || dirty || !targets.length" @click="publish">
                {{ t('skillDraft.publishVersion', { version: publishVersion }) }}
              </button>
            </div>
          </section>
          <section class="modal-card">
            <h3>{{ t('skillDraft.versionsAndRollbackHeading') }}</h3>
            <div class="modal-card-content">
              <template v-if="view?.versions.length">
                <label class="modal-field">
                  <span>{{ t('skillDraft.manageBot') }}</span>
                  <DarkSelect v-model="bindingBot" :options="botOptions" :aria-label="t('skillDraft.manageBot')" :disabled="blocked" />
                </label>
                <label class="modal-field">
                  <span>{{ t('skillDraft.pinnedVersion') }}</span>
                  <DarkSelect v-model="bindingVersion" :options="versionOptions" :aria-label="t('skillDraft.pinnedVersion')" :disabled="blocked || !bindingBot" />
                </label>
                <button type="button" :disabled="blocked || dirty || !bindingBot || currentBinding === Number(bindingVersion)" @click="applyBinding">
                  {{ Number(bindingVersion) > 0 && currentBinding > Number(bindingVersion) ? t('skillDraft.rollbackSelectedBot') : t('skillDraft.updateVersionBinding') }}
                </button>
                <ul class="skill-draft-versions" :aria-label="t('skillDraft.publishedVersionsAria')">
                  <li v-for="version in view.versions" :key="version.version">
                    <span>v{{ version.version }} · {{ version.name }}</span>
                    <time class="muted small" :datetime="version.published_at">{{ formatMessageDividerTime(version.published_at) }}</time>
                    <button type="button" class="text-button" :disabled="blocked" @click="inspectVersion(version.version)">{{ t('vault.view') }}</button>
                  </li>
                </ul>
              </template>
              <p v-else class="muted">{{ t('skillDraft.versionsHint') }}</p>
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
          <p v-else-if="dirty" class="muted small">{{ t('skillDraft.unsavedChanges') }}</p>
        </div>
        <div class="skill-draft-footer-actions">
          <button v-if="stale || (!draft && error)" type="button" :disabled="Boolean(pending)" @click="load">
            {{ stale ? t('skillDraft.reloadDraft') : t('task.retry') }}
          </button>
          <button v-if="draft" type="button" class="accent" :disabled="blocked || !dirty" @click="save">{{ t('skillDraft.saveDraft') }}</button>
        </div>
      </footer>
    </dialog>
  </Teleport>
  <ConfirmDialog
    v-if="discard"
    :title="t('skillDraft.discardTitle')"
    :text="t('skillDraft.discardText')"
    :confirm="t('skillDraft.discardConfirm')"
    :cancel="t('skillDraft.continueEditing')"
    @confirm="close"
    @close="discard = false"
  />
</template>
