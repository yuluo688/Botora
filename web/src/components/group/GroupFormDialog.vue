<script setup lang="ts">
import { computed, ref } from 'vue'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import type { Bot } from '@/types'

const { t, isEnglish } = useLocale()

const groupModeOptions = computed(() => [
  { value: 'discuss', label: t('groupForm.mode.discussLabel'), triggerLabel: t('groupForm.mode.discussTrigger') },
  { value: 'mention', label: t('groupForm.mode.mentionLabel'), triggerLabel: t('groupForm.mode.mentionTrigger') },
] as const)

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
        <h2 id="group-dialog-title">{{ editing ? t('groupForm.titleEdit') : t('groupForm.titleNew') }}</h2>
      </div>
      <button type="button" class="icon-button" :aria-label="t('common.close')" :disabled="saving" @click="close">
        <Icon name="close" :size="16" />
      </button>
    </header>

    <form class="group-settings" @submit.prevent="emit('save')">
      <div class="group-form-content">
        <div class="group-form-fields">
          <label class="modal-field">
            <span>{{ t('groupForm.nameLabel') }}</span>
            <input id="group-name" v-model="name" maxlength="40" :disabled="saving" required>
          </label>
          <div class="modal-field">
            <label for="group-mode">{{ t('groupForm.modeLabel') }}</label>
            <DarkSelect id="group-mode" v-model="mode" :options="[...groupModeOptions]" :aria-label="t('groupForm.modeLabel')" :disabled="saving" />
          </div>
        </div>
        <label class="modal-field">
          <span>{{ t('groupForm.topicLabel') }}</span>
          <textarea id="group-topic" v-model="topic" maxlength="500" rows="2" :disabled="saving" />
        </label>

        <div class="group-members-form">
          <div class="group-members-form-head">
            <h3>{{ t('groupForm.membersHeading') }}</h3>
            <span aria-live="polite">{{ t('groupForm.membersSelected', { count: memberIds.length }) }}</span>
          </div>
          <div class="group-member-picker">
            <button
              v-for="bot in bots"
              :key="bot.id"
              type="button"
              class="group-member-option"
              :class="{ selected: memberIds.includes(bot.id) }"
              :aria-label="bot.role ? (isEnglish ? `${bot.name} (${bot.role})` : `${bot.name}（${bot.role}）`) : bot.name"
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
        <button type="button" :disabled="saving" @click="close">{{ t('common.cancel') }}</button>
        <button class="accent" :disabled="saving || !validCount || !name.trim()">
          {{ editing ? t('bot.form.saveSettings') : t('groupForm.create') }}
        </button>
      </footer>
    </form>
  </dialog>
</template>
