<script setup lang="ts">
import { ref } from 'vue'
import Icon from '@/components/common/Icon.vue'
import AppearanceEditor from './AppearanceEditor.vue'
import type { NormalizedBotAppearance } from '@/types'

const props = withDefaults(
  defineProps<{
    editing: boolean
    saving: boolean
    error: string
  }>(),
  {
    editing: false,
    saving: false,
    error: '',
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

      <label for="bot-role">分工</label>
      <textarea
        id="bot-role"
        v-model="role"
        maxlength="500"
        rows="3"
        placeholder="例如：核对资料并附来源链接"
        :disabled="saving"
      />
      <p class="muted small role-note">分工会发送给模型，请勿填写密钥。</p>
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
