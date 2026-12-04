<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import {
  createWorkspaceDirectory,
  listWorkspaceFiles,
  readWorkspaceText,
  saveWorkspaceTextCopy,
  uploadWorkspaceFile,
} from '@/api'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/common/Icon.vue'
import MarkdownText from '@/components/common/MarkdownText.vue'
import { useConfirmation } from '@/composables/useConfirmation'
import { formatFileSize, isVideoFileName } from '@/utils/fileTypes'
import { formatErrorMessage, formatSidebarTime } from '@/utils/format'
import { formatByteLimit, resolveCapacityLimits } from '@/utils/limits'
import type {
  Bot,
  SessionInfo,
  WorkspaceDraft,
  WorkspaceFileEntry,
  WorkspaceTextFile,
} from '@/types'

type FilePreview =
  | (WorkspaceTextFile & {
      kind: 'text'
      path: string
      name: string
      folder: string
    })
  | {
      kind: 'video'
      path: string
      name: string
      folder: string
      src: string
    }

const props = withDefaults(
  defineProps<{
    bot: Bot
    session?: SessionInfo | null
    active?: boolean
    drafts: Record<string, WorkspaceDraft>
    initialTarget?: { botId: string; path: string; directory: boolean; nonce: number } | null
  }>(),
  {
    session: null,
    active: false,
    initialTarget: null,
  },
)

const activeLimits = computed(() => resolveCapacityLimits(props.session?.limits))

const path = ref(props.drafts[props.bot.id]?.folder || '')
const { confirmation, requestConfirmation, resolveConfirmation } = useConfirmation()
const entries = ref<WorkspaceFileEntry[]>([])
const error = ref('')
const loading = ref(false)
const uploading = ref(false)
const creating = ref(false)
const directoryName = ref('')
const notice = ref('')
const picker = ref<HTMLInputElement | null>(null)
const editingBusy = ref(false)
const preview = ref<FilePreview | null>(null)
const directoryForm = ref(false)
const directoryInput = ref<HTMLInputElement | null>(null)
const editorGutter = ref<HTMLElement | null>(null)

let generation = 0

const draft = computed<WorkspaceDraft | undefined>(() => props.drafts[props.bot.id])
const editingPath = computed(() => draft.value?.path || '')
const editText = computed({
  get: () => draft.value?.text || '',
  set: (value: string) => {
    if (draft.value) draft.value.text = value
  },
})
const lineNumbers = computed(() =>
  editText.value.split('\n').map((_, index) => index + 1).join('\n'),
)
const copyName = computed({
  get: () => draft.value?.name || '',
  set: (value: string) => {
    if (draft.value) draft.value.name = value
  },
})
const dirty = computed(
  () =>
    Boolean(draft.value) &&
    (draft.value!.text !== draft.value!.original || Boolean(draft.value!.name)),
)

const parentPath = (): string =>
  path.value.includes('/') ? path.value.slice(0, path.value.lastIndexOf('/')) : ''

const isBusy = computed(
  () => loading.value || uploading.value || creating.value || editingBusy.value,
)

async function toggleDirectoryForm(): Promise<void> {
  directoryForm.value = !directoryForm.value
  if (directoryForm.value) {
    preview.value = null
    await nextTick()
    directoryInput.value?.focus()
  }
}

function syncEditorGutter(event: Event): void {
  if (editorGutter.value && event.currentTarget instanceof HTMLTextAreaElement) {
    editorGutter.value.scrollTop = event.currentTarget.scrollTop
  }
}

onBeforeUnmount(() => {
  generation += 1
})

async function load(next = path.value): Promise<void> {
  const marker = ++generation
  const botId = props.bot.id
  loading.value = true
  error.value = ''
  try {
    const result = await listWorkspaceFiles(botId, next)
    if (marker === generation) {
      path.value = next
      entries.value = result
    }
  } catch (err) {
    if (marker === generation) error.value = formatErrorMessage(err)
  } finally {
    if (marker === generation) loading.value = false
  }
}

watch(
  () => props.bot.id,
  () => {
    generation += 1
    preview.value = null
    path.value = draft.value?.folder || ''
    entries.value = []
    directoryName.value = ''
    notice.value = ''
    if (picker.value) picker.value.value = ''
    if (props.active) void load()
  },
)

watch(
  () => props.active,
  (active) => {
    if (active) void load(draft.value?.folder ?? path.value)
  },
  { immediate: true },
)

watch(
  () => props.initialTarget?.nonce,
  async () => {
    const target = props.initialTarget
    if (!target || target.botId !== props.bot.id || !props.active) return
    if (target.directory) {
      preview.value = null
      await load(target.path)
      return
    }
    const idx = target.path.lastIndexOf('/')
    const folder = idx >= 0 ? target.path.slice(0, idx) : ''
    const name = idx >= 0 ? target.path.slice(idx + 1) : target.path
    await load(folder)
    await openEntryPreview({ name, path: target.path, directory: false })
  },
  { immediate: true },
)

function isTextPreviewFile(name: string): boolean {
  return /\.(txt|md)$/i.test(name)
}

function previewVideo(entry: WorkspaceFileEntry): void {
  error.value = ''
  preview.value = {
    kind: 'video',
    path: entry.path,
    name: entry.name,
    folder: path.value,
    src: `/api/bots/${encodeURIComponent(props.bot.id)}/files/download?path=${encodeURIComponent(entry.path)}&inline=1`,
  }
}

async function openEntryPreview(entry: WorkspaceFileEntry): Promise<void> {
  if (isVideoFileName(entry.name)) {
    previewVideo(entry)
    return
  }
  await previewText(entry)
}

async function previewText(entry: WorkspaceFileEntry): Promise<void> {
  const marker = generation
  const botId = props.bot.id
  editingBusy.value = true
  error.value = ''
  try {
    const result = await readWorkspaceText(botId, entry.path)
    if (marker === generation && botId === props.bot.id) {
      preview.value = {
        kind: 'text',
        ...result,
        path: entry.path,
        name: entry.name,
        folder: path.value,
      }
    }
  } catch (err) {
    error.value = formatErrorMessage(err)
  } finally {
    editingBusy.value = false
  }
}

function editPreview(): void {
  const item = preview.value
  if (!item || item.kind !== 'text') return
  const text = item.content.replace(/\r\n?/g, '\n')
  props.drafts[props.bot.id] = {
    path: item.path,
    folder: item.folder,
    text,
    original: text,
    version: item.version,
    name: '',
  }
}

async function upload(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement | null
  const file = input?.files?.[0]
  if (!file || uploading.value) return

  const botId = props.bot.id
  const folder = path.value
  const marker = generation
  error.value = ''
  notice.value = ''

  if (file.size > activeLimits.value.workspace_file_max_bytes) {
    error.value = `文件超过 ${formatByteLimit(activeLimits.value.workspace_file_max_bytes)}`
    if (input) input.value = ''
    return
  }

  const target = folder ? `${folder}/${file.name}` : file.name
  uploading.value = true
  try {
    await uploadWorkspaceFile(botId, target, file)
    if (marker === generation && props.bot.id === botId) {
      await load(folder)
      if (props.bot.id === botId && path.value === folder) {
        notice.value = '上传完成，不会覆盖已有文件。'
      }
    }
  } catch (err) {
    if (marker === generation && props.bot.id === botId) {
      error.value = formatErrorMessage(err, '上传失败')
    }
  } finally {
    uploading.value = false
    if (input) input.value = ''
  }
}

async function createDirectory(): Promise<void> {
  if (creating.value || uploading.value || loading.value || !directoryName.value) return
  const botId = props.bot.id
  const folder = path.value
  const name = directoryName.value
  const marker = generation
  error.value = ''
  notice.value = ''
  creating.value = true

  try {
    await createWorkspaceDirectory(botId, { parent: folder, name })
    if (marker === generation && props.bot.id === botId) {
      directoryName.value = ''
      await load(folder)
      if (props.bot.id === botId && path.value === folder) {
        notice.value = `已创建目录 ${name}。`
      }
    }
  } catch (err) {
    if (marker === generation && props.bot.id === botId) {
      error.value = formatErrorMessage(err, '创建失败')
    }
  } finally {
    creating.value = false
  }
}

async function saveCopy(): Promise<void> {
  const currentDraft = draft.value
  if (editingBusy.value || !editingPath.value || !copyName.value || !currentDraft) return
  if (new Blob([currentDraft.text]).size > activeLimits.value.workspace_text_editor_max_bytes) {
    error.value = `编辑文本不能超过 ${formatByteLimit(activeLimits.value.workspace_text_editor_max_bytes)}`
    return
  }

  const marker = generation
  const botId = props.bot.id
  const folder = path.value
  const payload = {
    path: currentDraft.path,
    version: currentDraft.version,
    name: currentDraft.name,
    content: currentDraft.text,
  }
  editingBusy.value = true
  error.value = ''
  notice.value = ''

  try {
    await saveWorkspaceTextCopy(botId, payload)
    if (
      props.drafts[botId] === currentDraft &&
      currentDraft.text === payload.content &&
      currentDraft.name === payload.name
    ) {
      delete props.drafts[botId]
    }
    if (marker === generation && props.bot.id === botId) {
      await load(folder)
      if (props.bot.id === botId && path.value === folder) {
        notice.value = '编辑副本已保存，原文件未覆盖。'
      }
    }
  } catch (err) {
    if (marker === generation && props.bot.id === botId) {
      error.value = formatErrorMessage(err, '保存失败')
    }
  } finally {
    editingBusy.value = false
  }
}

async function closeEdit(): Promise<void> {
  const botId = props.bot.id
  const currentDraft = draft.value
  if (dirty.value && !(await requestConfirmation({
    title: '丢弃文件草稿',
    text: '关闭后会丢弃尚未保存的编辑。',
    confirm: '丢弃草稿',
    icon: 'file',
  }))) return
  if (props.bot.id === botId && draft.value === currentDraft) {
    delete props.drafts[botId]
  }
}

function downloadDraft(): void {
  if (!draft.value) return
  let url = ''
  try {
    const source = draft.value.path.split('/').pop() || 'draft.txt'
    const name = source.replace(/(\.txt|\.md)$/i, '-draft$1')
    url = URL.createObjectURL(
      new Blob([draft.value.text], { type: 'text/plain;charset=utf-8' }),
    )
    const link = document.createElement('a')
    link.href = url
    link.download = name
    document.body.appendChild(link)
    try {
      link.click()
    } finally {
      link.remove()
    }
    notice.value = '已请求浏览器下载草稿；请检查下载结果。工作区未保存，草稿仍保留。'
  } catch {
    error.value = '无法启动下载；草稿仍保留，可手动复制文本。'
  } finally {
    if (url) {
      const revoked = url
      setTimeout(() => URL.revokeObjectURL(revoked), 60_000)
    }
  }
}
</script>

<template>
  <section class="panel workspace-files" aria-label="Bot 文件工作区">
    <div class="files-toolbar">
      <nav class="file-breadcrumb" aria-label="文件路径">
        <button type="button" :disabled="!!editingPath" @click="load(''); preview = null">
          <Icon name="folder" :size="16" /> 根目录
        </button>
        <template v-if="path">
          <Icon name="chevron" :size="13" />
          <button type="button" :disabled="!!editingPath" @click="load(parentPath()); preview = null">
            {{ path }}
          </button>
        </template>
      </nav>
      <div class="workspace-actions">
        <button
          v-if="path"
          type="button"
          :disabled="isBusy || !!editingPath"
          @click="load(parentPath()); preview = null"
        >
          上一级
        </button>
        <button
          type="button"
          class="icon-button"
          aria-label="刷新文件"
          :disabled="isBusy || !!editingPath"
          @click="load()"
        >
          <Icon name="refresh" :size="15" />
        </button>
        <button
          class="new-directory-button"
          type="button"
          aria-label="新建目录"
          title="新建目录"
          :disabled="isBusy || !!editingPath"
          :aria-expanded="directoryForm"
          @click="toggleDirectoryForm"
        >
          <Icon name="plus" :size="15" />
          <span>新建目录</span>
        </button>
        <label class="upload-button" for="workspace-upload">
          <Icon name="upload" :size="13" />
          上传
        </label>
        <input
          id="workspace-upload"
          ref="picker"
          class="sr-only"
          type="file"
          :disabled="isBusy || !!editingPath"
          @change="upload"
        >
      </div>
    </div>

    <form
      v-if="directoryForm"
      class="workspace-actions directory-form"
      @submit.prevent="createDirectory"
    >
      <div class="directory-form-head">
        <label for="workspace-new-directory"><Icon name="folder" :size="16" /> 新建目录</label>
        <button class="icon-button" type="button" aria-label="关闭新建目录" @click="directoryForm = false">
          <Icon name="close" :size="14" />
        </button>
      </div>
      <input
        id="workspace-new-directory"
        ref="directoryInput"
        v-model="directoryName"
        type="text"
        maxlength="80"
        placeholder="例如 reports"
        :disabled="isBusy || !!editingPath"
        required
      >
      <div class="directory-form-actions">
        <button type="button" @click="directoryForm = false">取消</button>
        <button class="accent" type="submit" :disabled="isBusy || !!editingPath || !directoryName">
          创建目录
        </button>
      </div>
    </form>

    <p v-if="uploading" role="status">正在上传…</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <p v-else-if="loading" role="status">正在加载…</p>

    <div
      class="file-browser"
      :class="{
        'has-active-preview': Boolean(preview || editingPath),
        'has-markdown-preview': preview?.kind === 'text' && /\.md$/i.test(preview.name) && !editingPath,
      }"
    >
      <div class="file-list-panel">
        <header>
          <span>名称</span>
          <span>大小</span>
        </header>
        <p v-if="!loading && !entries.length" class="file-empty muted">此目录为空</p>
        <ul>
          <li
            v-for="entry in entries"
            :key="entry.path"
            :class="{ selected: entry.path === preview?.path }"
          >
            <Icon :name="entry.directory ? 'folder' : /\.md$/i.test(entry.name) ? 'markdown' : isVideoFileName(entry.name) ? 'play' : 'file'" :size="17" />
            <button
              v-if="entry.directory"
              type="button"
              class="text-button"
              :disabled="uploading || creating || editingBusy || !!editingPath"
              @click="load(entry.path); preview = null"
            >
              {{ entry.name }}
            </button>
            <template v-else>
              <button
                v-if="isTextPreviewFile(entry.name) || isVideoFileName(entry.name)"
                class="text-button file-name"
                type="button"
                :disabled="editingBusy || !!editingPath"
                @click="openEntryPreview(entry)"
              >
                {{ entry.name }}
              </button>
              <a
                v-else
                class="file-name"
                :href="`/api/bots/${bot.id}/files/download?path=${encodeURIComponent(entry.path)}`"
                download
              >
                {{ entry.name }}
              </a>
              <small v-if="entry.size !== undefined">
                {{ formatFileSize(entry.size) }}<template v-if="entry.updated_at"> · {{ formatSidebarTime(entry.updated_at) }}</template>
              </small>
            </template>
            <Icon
              :name="entry.path === preview?.path ? 'down' : 'chevron'"
              class="file-row-indicator"
              :size="13"
            />
          </li>
        </ul>
        <div class="file-limit">
          <strong><Icon name="info" :size="13" /> 每个文件最大 {{ formatByteLimit(activeLimits.workspace_file_max_bytes) }}</strong>
        </div>
      </div>

      <div v-if="!editingPath" class="file-preview">
        <header>
          <button
            v-if="preview"
            type="button"
            class="text-button narrow-file-back"
            @click="preview = null"
          >
            <Icon name="left" :size="13" /> 文件列表
          </button>
          <strong>{{ preview?.name || '文件预览' }}</strong>
          <template v-if="preview">
            <button
              v-if="preview.kind === 'text'"
              type="button"
              class="icon-button preview-edit"
              title="编辑副本"
              aria-label="编辑副本"
              :disabled="editingBusy"
              @click="editPreview"
            >
              <Icon name="edit" :size="15" />
            </button>
            <a
              class="icon-button preview-download"
              :href="`/api/bots/${bot.id}/files/download?path=${encodeURIComponent(preview.path)}`"
              title="下载原文件"
              aria-label="下载原文件"
              download
            >
              <Icon name="download" :size="15" />
            </a>
          </template>
        </header>
        <template v-if="preview">
          <div v-if="preview.kind === 'video'" class="workspace-video-preview">
            <video
              :key="preview.src"
              :src="preview.src"
              controls
              playsinline
              preload="metadata"
              :aria-label="`预览视频 ${preview.name}`"
            />
          </div>
          <MarkdownText
            v-else-if="/\.md$/i.test(preview.name)"
            class="document-content"
            :bot-id="bot.id"
            :text="preview.content"
          />
          <pre v-else class="document-content">{{ preview.content }}</pre>
          <footer>
            <button
              v-if="preview.kind === 'text'"
              type="button"
              class="accent"
              :disabled="editingBusy"
              @click="editPreview"
            >
              <Icon name="edit" :size="14" />
              编辑副本
            </button>
            <a
              class="button-link"
              :href="`/api/bots/${bot.id}/files/download?path=${encodeURIComponent(preview.path)}`"
              download
            >
              <Icon name="download" :size="14" />
              下载原文件
            </a>
          </footer>
        </template>
        <div v-else class="file-preview-empty">
          <Icon name="file" :size="30" />
          <p>选择文件以预览</p>
        </div>
      </div>

      <form
        v-if="editingPath"
        class="workspace-text-editor file-preview"
        @submit.prevent="saveCopy"
      >
        <header>
          <Icon name="edit" :size="16" />
          <strong>编辑副本</strong>
          <button type="button" class="icon-button" aria-label="关闭编辑" :disabled="editingBusy" @click="closeEdit">
            <Icon name="close" :size="16" />
            <span class="sr-only">关闭编辑</span>
          </button>
        </header>
        <label for="workspace-copy-name">副本名称</label>
        <input
          id="workspace-copy-name"
          v-model="copyName"
          maxlength="80"
          :disabled="editingBusy"
          required
        >
        <div class="workspace-edit-caption">
          <label for="workspace-edit-text">文本内容</label>
          <small v-if="dirty" role="status">有未保存的编辑</small>
        </div>
        <div class="workspace-editor-content">
          <pre ref="editorGutter" aria-hidden="true">{{ lineNumbers }}</pre>
          <textarea
            id="workspace-edit-text"
            v-model="editText"
            rows="10"
            wrap="off"
            :disabled="editingBusy"
            spellcheck="false"
            @scroll="syncEditorGutter"
          />
        </div>
        <p class="muted small">UTF-8 · 最多 {{ formatByteLimit(activeLimits.workspace_text_editor_max_bytes) }}</p>
        <footer>
          <button type="button" @click="downloadDraft"><Icon name="download" :size="15" /> 下载草稿</button>
          <button class="accent" type="submit" :disabled="editingBusy || !copyName">保存副本</button>
        </footer>
      </form>
    </div>
    <ConfirmDialog
      v-if="confirmation"
      v-bind="confirmation"
      @confirm="resolveConfirmation(true)"
      @close="resolveConfirmation(false)"
    />
  </section>
</template>
