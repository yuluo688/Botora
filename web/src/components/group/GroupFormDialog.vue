<script setup lang="ts">
import { computed, ref } from 'vue'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import type { Bot } from '@/types'

const GROUP_MODE_OPTIONS = [
  { value: 'discuss', label: '自由互聊（Bot 自主讨论，直至结论收敛或手动停止）', triggerLabel: '自由互聊' },
  { value: 'mention', label: '仅 @ 触发（点名或互相 @ 时回复）', triggerLabel: '仅 @ 触发' },
] as const

const props = withDefaults(
  defineProps<{
    bots: Bot[]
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
const topic = defineModel<string>('topic', { required: true })
const mode = defineModel<'discuss' | 'mention'>('mode', { required: true })
const memberIds = defineModel<string[]>('memberIds', { required: true })

const dialog = ref<HTMLDialogElement | null>(null)

const validCount = computed(() => memberIds.value.length >= 2 && memberIds.value.length <= 64)

function toggleMember(id: string): void {
  if (props.saving) return
  if (memberIds.value.includes(id)) {
    memberIds.value = memberIds.value.filter((item) => item !== id)
  } else {
    if (memberIds.value.length >= 64) return
    memberIds.value = [...memberIds.value, id]
  }
}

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
    class="bot-dialog group-dialog"
    tabindex="-1"
    aria-labelledby="group-dialog-title"
    @cancel="handleCancel"
  >
    <header class="section-header modal-header">
      <div class="modal-title">
        <span class="modal-glyph"><Icon name="users" :size="18" /></span>
        <h2 id="group-dialog-title">{{ editing ? '群聊设置' : '新建群聊' }}</h2>
      </div>
      <button type="button" class="icon-button" aria-label="关闭" :disabled="saving" @click="close">
        <Icon name="close" :size="16" />
      </button>
    </header>

    <form class="group-settings" @submit.prevent="emit('save')">
      <div class="group-form-content">
        <div class="group-form-fields">
          <label class="modal-field">
            <span>群聊名称</span>
            <input id="group-name" v-model="name" maxlength="40" :disabled="saving" required>
          </label>
          <div class="modal-field">
            <label for="group-mode">协作模式</label>
            <DarkSelect id="group-mode" v-model="mode" :options="GROUP_MODE_OPTIONS" aria-label="协作模式" :disabled="saving" />
          </div>
        </div>
        <label class="modal-field">
          <span>讨论主题（可选）</span>
          <textarea id="group-topic" v-model="topic" maxlength="500" rows="2" :disabled="saving" />
        </label>

        <div class="group-members-form">
          <div class="group-members-form-head">
            <h3>群成员</h3>
            <span aria-live="polite">2–64 位 · 已选 {{ memberIds.length }} 位</span>
          </div>
          <div class="group-member-picker">
            <button
              v-for="bot in bots"
              :key="bot.id"
              type="button"
              class="group-member-option"
              :class="{ selected: memberIds.includes(bot.id) }"
              :aria-label="bot.role ? bot.name + '（' + bot.role + '）' : bot.name"
              :aria-pressed="memberIds.includes(bot.id)"
              :disabled="saving"
              @click="toggleMember(bot.id)"
            >
              <BotAvatar :id="bot.id" :appearance="bot.appearance" state="idle" static />
              <span>
                <strong>{{ bot.name }}</strong>
                <small v-if="bot.role">{{ bot.role }}</small>
              </span>
              <span class="group-member-tick" aria-hidden="true">
                <Icon v-if="memberIds.includes(bot.id)" name="check" :size="12" />
              </span>
            </button>
          </div>
        </div>
      </div>

      <footer class="create-actions modal-actions">
        <p v-if="error" role="alert" class="error">{{ error }}</p>
        <button type="button" :disabled="saving" @click="close">取消</button>
        <button class="accent" :disabled="saving || !validCount || !name.trim()">
          {{ editing ? '保存设置' : '创建群聊' }}
        </button>
      </footer>
    </form>
  </dialog>
</template>
