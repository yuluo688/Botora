<script setup lang="ts">
import { computed, ref } from 'vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { HOST_CONTROL_OPTIONS, buildModelSelectOptions } from '@/utils/settings'
import AppearanceEditor from './AppearanceEditor.vue'
import BotExtensionsPicker from './BotExtensionsPicker.vue'
import type { HostControlLevel, MCPServer, ModelProvider, NormalizedBotAppearance, SkillItem } from '@/types'

const props = withDefaults(
  defineProps<{
    editing: boolean
    saving: boolean
    error: string
    providers?: ModelProvider[]
    mcpServers?: MCPServer[]
    skills?: SkillItem[]
    defaultModelLabel?: string
  }>(),
  {
    editing: false,
    saving: false,
    error: '',
    providers: () => [],
    mcpServers: () => [],
    skills: () => [],
    defaultModelLabel: '',
  },
)

const emit = defineEmits<{
  save: []
}>()

const name = defineModel<string>('name', { required: true })
const role = defineModel<string>('role', { required: true })
const appearance = defineModel<NormalizedBotAppearance>('appearance', {
  required: true,
})
const modelProviderId = defineModel<string>('modelProviderId', { default: '' })
const modelId = defineModel<string>('modelId', { default: '' })
const hostControl = defineModel<HostControlLevel>('hostControl', { default: 'standard' })
const mcpIds = defineModel<string[]>('mcpIds', { default: () => [] })
const skillIds = defineModel<string[]>('skillIds', { default: () => [] })

const hostControlOptions = [...HOST_CONTROL_OPTIONS]

const modelOptions = computed(() =>
  buildModelSelectOptions(props.providers, props.defaultModelLabel, '使用全局默认'),
)

const selectedModelKey = computed({
  get: () =>
    modelProviderId.value && modelId.value
      ? `${modelProviderId.value}\0${modelId.value}`
      : '',
  set: (val: string) => {
    if (!val) {
      modelProviderId.value = ''
      modelId.value = ''
      return
    }
    const idx = val.indexOf('\0')
    modelProviderId.value = idx >= 0 ? val.slice(0, idx) : ''
    modelId.value = idx >= 0 ? val.slice(idx + 1) : ''
  },
})

const dialog = ref<HTMLDialogElement | null>(null)

function handleCancel(event: Event): void {
  if (props.saving) event.preventDefault()
}

function showModal(): void {
  dialog.value?.showModal?.()
  dialog.value?.focus?.()
}

function close(): void {
  dialog.value?.close?.()
}

defineExpose({ showModal, close })
</script>

<template>
  <dialog
    ref="dialog"
    class="bot-dialog"
    tabindex="-1"
    aria-labelledby="bot-dialog-title"
    @cancel="handleCancel"
  >
    <header class="section-header">
      <h2 id="bot-dialog-title">{{ editing ? 'Bot 设置' : '新建 Bot' }}</h2>
      <button
        type="button"
        class="icon-button"
        aria-label="关闭"
        :disabled="saving"
        @click="close"
      >
        <Icon name="close" />
      </button>
    </header>

    <form class="bot-settings" @submit.prevent="emit('save')">
      <AppearanceEditor v-model="appearance" :disabled="saving" />

      <label for="bot-name">名称</label>
      <input
        id="bot-name"
        v-model="name"
        maxlength="40"
        placeholder="例如：研究助手"
        :disabled="saving"
        required
      >

      <template v-if="providers.length">
        <label for="bot-model">使用模型</label>
        <DarkSelect
          id="bot-model"
          v-model="selectedModelKey"
          :options="modelOptions"
          aria-label="使用模型"
          :disabled="saving"
        />
      </template>

      <label for="bot-role">分工</label>
      <textarea
        id="bot-role"
        v-model="role"
        maxlength="500"
        rows="3"
        placeholder="例如：核对资料并附来源链接"
        :disabled="saving"
      />

      <label for="bot-host-control">电脑控制权限</label>
      <DarkSelect
        id="bot-host-control"
        v-model="hostControl"
        :options="hostControlOptions"
        aria-label="电脑控制权限"
        :disabled="saving"
      />

      <BotExtensionsPicker
        v-model:mcp-ids="mcpIds"
        v-model:skill-ids="skillIds"
        :mcp-servers="mcpServers"
        :skills="skills"
        :disabled="saving"
      />
      <p v-if="error" role="alert" class="error">{{ error }}</p>

      <footer class="create-actions">
        <button type="button" :disabled="saving" @click="close">取消</button>
        <button class="accent" :disabled="saving">
          {{ editing ? '保存设置' : '创建 Bot' }}
        </button>
      </footer>
    </form>
  </dialog>
</template>
