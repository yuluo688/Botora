<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { useMediaQuery } from '@/composables/useMediaQuery'
import { HOST_CONTROL_OPTIONS, buildModelSelectOptions } from '@/utils/settings'
import AppearanceEditor from './AppearanceEditor.vue'
import BotAvatar from './BotAvatar.vue'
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

const hostControlOptions = HOST_CONTROL_OPTIONS.map(({ value, label }) => ({
  value,
  label,
  triggerLabel: label.split('（', 1)[0],
}))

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


type BotDialogTab = 'profile' | 'appearance' | 'permissions'

const tabs = [
  { id: 'profile', name: '资料', icon: 'bot' },
  { id: 'appearance', name: '外观', icon: 'sparkle' },
  { id: 'permissions', name: '权限', icon: 'lock' },
] as const
const tab = ref<BotDialogTab>('profile')
const mobile = useMediaQuery('(max-width: 600px)')
const appearanceEditor = ref<{ randomizeSelection: () => void } | null>(null)
const originalAppearance = ref<NormalizedBotAppearance | null>(null)
const showMobileAppearance = computed(() => mobile.value && tab.value === 'appearance')
const showMobileForm = computed(() => mobile.value && !showMobileAppearance.value)
const controlDescription = computed(() => {
  const descriptions: Record<HostControlLevel, string> = {
    standard: '桌面键鼠与敏感操作需确认。',
    full: '常规桌面、文件和应用操作免确认。',
    off: '禁止宿主机控制。',
  }
  return descriptions[hostControl.value]
})

const dialog = ref<HTMLDialogElement | null>(null)
const nameField = ref<HTMLInputElement | null>(null)

watch(mobile, (isMob) => {
  if (!isMob) originalAppearance.value = null
})

function handleCancel(event: Event): void {
  if (props.saving || (showMobileAppearance.value && originalAppearance.value)) {
    event.preventDefault()
    if (!props.saving) cancelEdit()
  }
}

function showModal(initialTab: BotDialogTab = 'profile', focusName = false): void {
  originalAppearance.value = null
  tab.value = initialTab
  dialog.value?.showModal?.()
  dialog.value?.focus?.()
  if (focusName) {
    void nextTick(() => {
      nameField.value?.focus()
      nameField.value?.select()
    })
  }
}

function close(): void {
  dialog.value?.close?.()
}

function editAppearance(): void {
  originalAppearance.value = mobile.value ? { ...appearance.value } : null
  tab.value = 'appearance'
}

function applyAppearance(): void {
  originalAppearance.value = null
  tab.value = 'profile'
}

function cancelEdit(): void {
  if (showMobileAppearance.value && originalAppearance.value) {
    appearance.value = originalAppearance.value
    applyAppearance()
  } else {
    originalAppearance.value = null
    close()
  }
}

function submit(): void {
  if (showMobileAppearance.value && originalAppearance.value) applyAppearance()
  else emit('save')
}

defineExpose({ showModal, close })
</script>

<template>
  <dialog
    ref="dialog"
    class="bot-dialog bot-form-dialog"
    tabindex="-1"
    aria-labelledby="bot-dialog-title"
    @cancel="handleCancel"
  >
    <header class="section-header modal-header">
      <div class="modal-title">
        <span class="modal-glyph"><Icon name="bot" :size="18" /></span>
        <h2 id="bot-dialog-title">{{ showMobileAppearance ? 'Bot 外观' : editing ? 'Bot 设置' : '新建 Bot' }}</h2>
      </div>
      <div class="bot-form-header-actions">
        <button v-if="showMobileAppearance" type="button" class="icon-button" aria-label="随机外观" :disabled="saving" @click="appearanceEditor?.randomizeSelection()">
          <Icon name="rotate" :size="16" />
        </button>
        <button type="button" class="icon-button" aria-label="关闭" :disabled="saving" @click="cancelEdit">
          <Icon name="close" :size="16" />
        </button>
      </div>
    </header>

    <form class="bot-settings bot-form" @submit.prevent="submit">
      <div class="bot-form-content">
        <nav v-if="!mobile" class="bot-form-navigation" aria-label="Bot 设置分类">
          <button
            v-for="item in tabs"
            :key="item.id"
            type="button"
            :aria-pressed="tab === item.id"
            :disabled="saving"
            @click="tab = item.id"
          >
            <Icon :name="item.icon" :size="14" />{{ item.name }}
          </button>
        </nav>

        <div v-show="tab === 'profile' || showMobileForm" class="bot-profile-grid">
          <section class="modal-card">
            <h3>Bot 资料</h3>
            <div class="modal-card-content">
              <label class="modal-field">
                <span>名称</span>
                <input id="bot-name" ref="nameField" v-model="name" maxlength="40" :disabled="saving" :required="tab === 'profile' || showMobileForm">
              </label>

              <div v-if="providers.length" class="modal-field">
                <label for="bot-model">使用模型</label>
                <DarkSelect id="bot-model" v-model="selectedModelKey" :options="modelOptions" aria-label="使用模型" :disabled="saving" />
              </div>

              <label class="modal-field">
                <span>分工</span>
                <textarea id="bot-role" v-model="role" maxlength="500" rows="3" placeholder="选填；留空将根据名称自动生成" :disabled="saving" />
              </label>
            </div>
          </section>

          <section class="modal-card bot-profile-preview">
            <h3>头像预览</h3>
            <div class="modal-card-content">
              <div class="bot-profile-avatar">
                <BotAvatar :appearance="appearance" state="idle" />
              </div>
              <strong v-if="name.trim()">{{ name }}</strong>
              <button type="button" :disabled="saving" @click="editAppearance">
                <Icon name="sparkle" class="bot-appearance-desktop-label" :size="15" />
                <Icon name="edit" class="bot-appearance-mobile-label" :size="15" />
                <span class="bot-appearance-desktop-label">编辑外观</span><span class="bot-appearance-mobile-label">自定义</span>
              </button>
            </div>
          </section>
        </div>

        <AppearanceEditor v-show="tab === 'appearance'" ref="appearanceEditor" v-model="appearance" :disabled="saving" />

        <div v-show="tab === 'permissions' || showMobileForm" class="bot-permissions-grid">
          <section class="modal-card bot-permissions-host">
            <h3>电脑控制权限</h3>
            <div class="modal-card-content">
              <div class="modal-field">
                <label for="bot-host-control">控制级别</label>
                <DarkSelect
                  id="bot-host-control"
                  v-model="hostControl"
                  :options="hostControlOptions"
                  aria-label="电脑控制权限"
                  :disabled="saving"
                />
              </div>
              <p class="muted small">{{ controlDescription }}</p>
            </div>
          </section>
          <BotExtensionsPicker
            v-model:mcp-ids="mcpIds"
            v-model:skill-ids="skillIds"
            :mcp-servers="mcpServers"
            :skills="skills"
            :disabled="saving"
            panels
          />
        </div>
      </div>

      <footer class="create-actions modal-actions">
        <p v-if="error" role="alert" class="error">{{ error }}</p>
        <button type="button" :disabled="saving" @click="cancelEdit">取消</button>
        <button class="accent" :disabled="saving || (!name.trim() && !originalAppearance)">{{ showMobileAppearance ? '应用外观' : editing ? '保存设置' : '创建 Bot' }}</button>
      </footer>
    </form>
  </dialog>
</template>
