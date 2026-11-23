<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import Icon from './Icon.vue'
import MarkdownText from './MarkdownText.vue'

const props = defineProps({ bot: Object, api: Function, active: Boolean, csrf: String, drafts: Object })
const path = ref(props.drafts[props.bot.id]?.folder || ''), entries = ref([]), error = ref(''), loading = ref(false), uploading = ref(false), creating = ref(false), directoryName = ref(''), notice = ref(''), picker = ref(null)
const editingBusy = ref(false)
const preview=ref(null),directoryForm=ref(false)
async function previewText(entry){const marker=generation,bot=props.bot.id;editingBusy.value=true;error.value='';try{const result=await props.api(`/bots/${bot}/files/text?path=${encodeURIComponent(entry.path)}`);if(marker===generation&&bot===props.bot.id)preview.value={...result,path:entry.path,name:entry.name,folder:path.value}}catch(err){error.value=err.message}finally{editingBusy.value=false}}
function editPreview(){const item=preview.value;if(!item)return;const text=item.content.replace(/\r\n?/g,'\n');props.drafts[props.bot.id]={path:item.path,folder:item.folder,text,original:text,version:item.version,name:''}}
const draft = computed(() => props.drafts[props.bot.id])
const editingPath = computed(() => draft.value?.path || '')
const editText = computed({ get: () => draft.value?.text || '', set: value => { if (draft.value) draft.value.text = value } })
const editVersion = computed(() => draft.value?.version || '')
const copyName = computed({ get: () => draft.value?.name || '', set: value => { if (draft.value) draft.value.name = value } })
const dirty = computed(() => !!draft.value && (draft.value.text !== draft.value.original || !!draft.value.name))
let generation = 0
onBeforeUnmount(() => { generation++ })
async function load(next = path.value) {
  const marker = ++generation, bot = props.bot.id
  loading.value = true; error.value = ''
  try {
    const result = await props.api(`/bots/${bot}/files?path=${encodeURIComponent(next)}`)
    if (marker === generation) { path.value = next; entries.value = result }
  } catch (err) { if (marker === generation) error.value = err.message }
  finally { if (marker === generation) loading.value = false }
}
watch(() => props.bot.id, () => { generation++; preview.value=null;path.value = draft.value?.folder || ''; entries.value = []; directoryName.value = ''; notice.value = ''; if (picker.value) picker.value.value = ''; if (props.active) load() })
watch(() => props.active, active => { if (active) load(draft.value?.folder ?? path.value) },{immediate:true})
const parent = () => path.value.includes('/') ? path.value.slice(0, path.value.lastIndexOf('/')) : ''
async function upload(event) {
  const file = event.target.files?.[0]
  if (!file || uploading.value) return
  const bot = props.bot.id, folder = path.value, marker = generation
  error.value = ''; notice.value = ''
  if (file.size > 8 * 1024 * 1024) { error.value = '文件超过 8 MiB'; event.target.value = ''; return }
  const target = folder ? `${folder}/${file.name}` : file.name
  uploading.value = true
  try {
    const response = await fetch(`/api/bots/${bot}/files?path=${encodeURIComponent(target)}`, { method: 'POST', headers: { 'Content-Type': 'application/octet-stream', 'X-CSRF-Token': props.csrf }, body: file })
    const result = await response.json()
    if (!response.ok) throw new Error(result.message || '上传失败')
    if (marker === generation && props.bot.id === bot) { await load(folder); if (props.bot.id === bot && path.value === folder) notice.value = '上传完成，不会覆盖已有文件。' }
  } catch (err) { if (marker === generation && props.bot.id === bot) error.value = err.message || '上传失败' }
  finally { uploading.value = false; event.target.value = '' }
}
async function createDirectory() {
  if (creating.value || uploading.value || loading.value || !directoryName.value) return
  const bot = props.bot.id, folder = path.value, name = directoryName.value, marker = generation
  error.value = ''; notice.value = ''; creating.value = true
  try {
    await props.api(`/bots/${bot}/files/directories`, 'POST', { parent: folder, name })
    if (marker === generation && props.bot.id === bot) {
      directoryName.value = ''
      await load(folder)
      if (props.bot.id === bot && path.value === folder) notice.value = `已创建目录 ${name}。`
    }
  } catch (err) { if (marker === generation && props.bot.id === bot) error.value = err.message || '创建失败' }
  finally { creating.value = false }
}
async function openText(entry) {
  const marker = generation, bot = props.bot.id
  editingBusy.value = true; error.value = ''; notice.value = ''
  try {
    const result = await props.api(`/bots/${bot}/files/text?path=${encodeURIComponent(entry.path)}`)
    if (marker === generation && props.bot.id === bot) { const text = result.content.replace(/\r\n?/g, '\n'); props.drafts[bot] = { path: entry.path, folder: path.value, text, original: text, version: result.version, name: '' } }
  } catch (err) { if (marker === generation && props.bot.id === bot) error.value = err.message || '读取失败' }
  finally { editingBusy.value = false }
}
async function saveCopy() {
  if (editingBusy.value || !editingPath.value || !copyName.value) return
  const marker = generation, bot = props.bot.id, folder = path.value, savedDraft = draft.value
  const payload = { path: savedDraft.path, version: savedDraft.version, name: savedDraft.name, content: savedDraft.text }
  editingBusy.value = true; error.value = ''; notice.value = ''
  try {
    await props.api(`/bots/${bot}/files/text-copy`, 'POST', payload)
    if (props.drafts[bot] === savedDraft && savedDraft.text === payload.content && savedDraft.name === payload.name) delete props.drafts[bot]
    if (marker === generation && props.bot.id === bot) { await load(folder); if (props.bot.id === bot && path.value === folder) notice.value = '编辑副本已保存，原文件未覆盖。' }
  } catch (err) { if (marker === generation && props.bot.id === bot) error.value = err.message || '保存失败' }
  finally { editingBusy.value = false }
}
function closeEdit() {
  if (dirty.value && !window.confirm('编辑内容尚未保存，确定丢弃草稿吗？')) return
  delete props.drafts[props.bot.id]
}
function downloadDraft() {
  if (!draft.value) return
  let url
  try {
    const source = draft.value.path.split('/').pop()
    const name = source.replace(/(\.txt|\.md)$/i, '-draft$1')
    url = URL.createObjectURL(new Blob([draft.value.text], { type: 'text/plain;charset=utf-8' }))
    const link = document.createElement('a')
    link.href = url; link.download = name
    document.body.appendChild(link)
    try { link.click() } finally { link.remove() }
    notice.value = '已请求浏览器下载草稿；请检查下载结果。工作区未保存，草稿仍保留。'
  } catch {
    error.value = '无法启动下载；草稿仍保留，可手动复制文本。'
  } finally {
    if (url) setTimeout(() => URL.revokeObjectURL(url), 60000)
  }
}
</script>

<template>
  <section class="panel workspace-files" aria-label="Bot 文件工作区">
    <div class="files-toolbar"><nav class="file-breadcrumb" aria-label="文件路径"><button type="button" :disabled="!!editingPath" @click="load('');preview=null">workspace</button><template v-if="path"><span>›</span><button :disabled="!!editingPath" @click="load(parent());preview=null">{{path}}</button></template></nav><div class="workspace-actions"><button v-if="path" type="button" :disabled="loading || uploading || creating || editingBusy || !!editingPath" @click="load(parent());preview=null">上一级</button><button type="button" class="icon-button" aria-label="刷新文件" :disabled="loading || uploading || creating || editingBusy || !!editingPath" @click="load()"><Icon name="repeat" :size="14"/></button><button type="button" :aria-expanded="directoryForm" @click="directoryForm=!directoryForm"><Icon name="folder" :size="14"/>新建目录</button><label class="upload-button accent" for="workspace-upload"><Icon name="send" :size="14"/>上传文件</label><input id="workspace-upload" ref="picker" class="sr-only" type="file" :disabled="loading || uploading || creating || editingBusy || !!editingPath" @change="upload"></div></div>
    <form v-if="directoryForm" class="workspace-actions directory-form" @submit.prevent="createDirectory"><label for="workspace-new-directory">新目录名称</label><input id="workspace-new-directory" v-model="directoryName" type="text" maxlength="80" placeholder="例如 reports" :disabled="loading || uploading || creating || editingBusy || !!editingPath" required><button type="submit" :disabled="loading || uploading || creating || editingBusy || !!editingPath || !directoryName">新建目录</button></form>
    <p v-if="uploading" role="status">正在上传…</p><p v-if="notice" role="status">{{ notice }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <p v-else-if="loading" role="status">正在加载…</p>
    <div class="file-browser"><div class="file-list-panel"><header><span>名称</span><span>大小</span></header><p v-if="!loading&&!entries.length" class="file-empty muted">此目录为空</p><ul><li v-for="entry in entries" :key="entry.path" :class="{selected:entry.path===preview?.path}"><Icon :name="entry.directory?'folder':'file'" :size="17"/><button v-if="entry.directory" type="button" class="text-button" :disabled="uploading || creating || editingBusy || !!editingPath" @click="load(entry.path);preview=null">{{entry.name}}</button><template v-else><button v-if="/\.(txt|md)$/i.test(entry.name)" class="text-button file-name" type="button" :disabled="editingBusy || !!editingPath" @click="previewText(entry)">{{entry.name}}</button><a v-else class="file-name" :href="`/api/bots/${bot.id}/files/download?path=${encodeURIComponent(entry.path)}`" download>{{entry.name}}</a><small>{{Math.ceil(entry.size/1024)}} KB</small></template></li></ul><div class="file-limit"><strong>每个文件最大 8 MiB</strong><p>编辑后另存副本，不覆盖原件。</p></div></div>
    <div v-if="!editingPath" class="file-preview"><header><Icon name="file" :size="17"/><strong>{{preview?.name||'文件预览'}}</strong></header><template v-if="preview"><MarkdownText v-if="/\.md$/i.test(preview.name)" class="document-content" :text="preview.content"/><pre v-else class="document-content">{{preview.content}}</pre><footer><button class="accent" :disabled="editingBusy" @click="editPreview"><Icon name="edit" :size="14"/>编辑副本</button><a class="button-link" :href="`/api/bots/${bot.id}/files/download?path=${encodeURIComponent(preview.path)}`" download><Icon name="down" :size="14"/>下载原文件</a></footer><p class="muted small">编辑后另存为新文件。</p></template><div v-else class="file-preview-empty"><Icon name="file" :size="30"/><p>选择文件以预览</p></div></div>
    <form v-if="editingPath" class="workspace-text-editor file-preview" @submit.prevent="saveCopy"><header><Icon name="edit" :size="16"/><strong>{{editingPath}}</strong></header><p class="muted small">32 KiB 以内 UTF-8 文本；另存新文件。草稿刷新后会丢失。</p><p v-if="dirty" role="status" class="small">有未保存的编辑</p><label for="workspace-edit-text">文本内容</label><textarea id="workspace-edit-text" v-model="editText" rows="10" :disabled="editingBusy"></textarea><label for="workspace-copy-name">副本名称（.txt 或 .md）</label><input id="workspace-copy-name" v-model="copyName" maxlength="80" :disabled="editingBusy" required><footer><button class="accent" type="submit" :disabled="editingBusy || !copyName">保存副本</button><button type="button" @click="downloadDraft">下载草稿</button><button type="button" :disabled="editingBusy" @click="closeEdit">关闭编辑</button></footer></form></div>
  </section>
</template>
