<script setup lang="ts">
import { computed, ref } from 'vue'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import GroupAvatar from './GroupAvatar.vue'
import { useLocale } from '@/composables/useLocale'
import { formatErrorMessage } from '@/utils/format'
import { uploadCustomAvatar } from '@/utils/imageUpload'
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
const avatarImageId = defineModel<string>('avatarImageId', { default: '' })

const dialog = ref<HTMLDialogElement | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)
const uploadingAvatar = ref(false)
const avatarError = ref('')
const draggingOver = ref(false)

const validCount = computed(() => memberIds.value.length >= 2 && memberIds.value.length <= 64)
const selectedMemberBots = computed(() =>
  memberIds.value
    .map((id) => props.bots.find((b) => b.id === id))
    .filter((b): b is Bot => Boolean(b)),
)

function toggleMember(id: string): void {
  if (props.saving) return
  if (memberIds.value.includes(id)) {
    memberIds.value = memberIds.value.filter((item) => item !== id)
  } else {
    if (memberIds.value.length >= 64) return
    memberIds.value = [...memberIds.value, id]
  }
}

function triggerFilePicker(): void {
  if (props.saving || uploadingAvatar.value) return
  fileInput.value?.click()
}

function clearAvatar(): void {
  if (props.saving || uploadingAvatar.value) return
  avatarImageId.value = ''
  avatarError.value = ''
}

async function handleAvatarFile(file: File | null | undefined): Promise<void> {
  if (!file || props.saving || uploadingAvatar.value) return
  uploadingAvatar.value = true
  avatarError.value = ''
  try {
    const uploaded = await uploadCustomAvatar(file, file.name)
    avatarImageId.value = uploaded.id
  } catch (err) {
    avatarError.value = formatErrorMessage(err)
  } finally {
    uploadingAvatar.value = false
  }
}

function onFileChange(event: Event): void {
  const input = event.target as HTMLInputElement | null
  const file = input?.files?.[0]
  if (input) input.value = ''
  void handleAvatarFile(file)
}

function onDrop(event: DragEvent): void {
  draggingOver.value = false
  if (props.saving || uploadingAvatar.value) return
  const file = event.dataTransfer?.files?.[0]
  void handleAvatarFile(file)
}

function handleCancel(event: Event): void {
  if (props.saving || uploadingAvatar.value) event.preventDefault()
}

function showModal(): void {
  avatarError.value = ''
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
      <button type="button" class="icon-button" :aria-label="t('common.close')" :disabled="saving || uploadingAvatar" @click="close">
        <Icon name="close" :size="16" />
      </button>
    </header>

    <form class="group-settings" @submit.prevent="emit('save')">
      <div class="group-form-content">
        <div
          class="group-avatar-field"
          :class="{ 'is-dragging': draggingOver }"
          @dragenter.prevent="draggingOver = true"
          @dragover.prevent="draggingOver = true"
          @dragleave.prevent="draggingOver = false"
          @drop.prevent="onDrop"
        >
          <div class="group-avatar-preview-box">
            <GroupAvatar
              :avatar-image-id="avatarImageId"
              :members="selectedMemberBots"
              mode="stack"
              :icon-size="22"
            />
          </div>
          <div class="group-avatar-meta">
            <span class="group-avatar-label">{{ t('groupForm.avatarLabel') }}</span>
            <small class="muted">{{ avatarImageId ? t('groupForm.avatarCustomHint') : t('groupForm.avatarDefaultHint') }}</small>
            <div class="group-avatar-actions">
              <button type="button" :disabled="saving || uploadingAvatar" @click="triggerFilePicker">
                <Icon name="upload" :size="14" />
                {{ uploadingAvatar ? t('chat.uploading') : avatarImageId ? t('avatar.change') : t('avatar.upload') }}
              </button>
              <button
                v-if="avatarImageId"
                type="button"
                class="quiet"
                :disabled="saving || uploadingAvatar"
                @click="clearAvatar"
              >
                {{ t('avatar.resetDefault') }}
              </button>
            </div>
            <p v-if="avatarError" role="alert" class="error small">{{ avatarError }}</p>
          </div>
          <input
            ref="fileInput"
            type="file"
            accept="image/jpeg,image/png,image/webp,image/gif"
            class="sr-only"
            @change="onFileChange"
          >
        </div>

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
        <button type="button" :disabled="saving || uploadingAvatar" @click="close">{{ t('common.cancel') }}</button>
        <button class="accent" :disabled="saving || uploadingAvatar || !validCount || !name.trim()">
          {{ editing ? t('bot.form.saveSettings') : t('groupForm.create') }}
        </button>
      </footer>
    </form>
  </dialog>
</template>
