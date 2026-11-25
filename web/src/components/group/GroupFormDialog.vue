<script setup lang="ts">
import { computed, ref } from 'vue'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'

const GROUP_MODE_OPTIONS = [
  { value: 'discuss', label: '自由互聊（Bot 自主讨论，直至结论收敛或手动停止）' },
  { value: 'mention', label: '仅 @ 触发（点名或互相 @ 时回复）' },
] as const
import type { Bot } from '@/types'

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

const validCount = computed(() => memberIds.value.length >= 2)

function toggleMember(id: string): void {
  if (props.saving) return
  if (memberIds.value.includes(id)) {
    memberIds.value = memberIds.value.filter((item) => item !== id)
  } else {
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
    <header class="section-header">
      <h2 id="group-dialog-title">{{ editing ? '群聊设置' : '新建群聊' }}</h2>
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

    <form class="group-settings" @submit.prevent="emit('save')">
      <label for="group-name">群聊名称</label>
      <input
        id="group-name"
        v-model="name"
        maxlength="40"
        placeholder="例如：产品与技术评审组"
        :disabled="saving"
        required
      >

      <label for="group-topic">讨论主题或协作说明</label>
      <textarea
        id="group-topic"
        v-model="topic"
        maxlength="500"
        rows="2"
        placeholder="例如：研究资料、推敲文案、交叉复核结论"
        :disabled="saving"
      />

      <label for="group-mode">协作模式</label>
      <DarkSelect
        id="group-mode"
        v-model="mode"
        :options="GROUP_MODE_OPTIONS"
        aria-label="协作模式"
        :disabled="saving"
      />

      <label>选择群成员（至少 2 个 Bot）</label>
      <div class="group-member-picker">
          <button
            v-for="bot in bots"
            :key="bot.id"
            type="button"
            class="group-member-option"
            :class="{ selected: memberIds.includes(bot.id) }"
            :aria-label="bot.role ? `${bot.name}（${bot.role}）` : bot.name"
            :aria-pressed="memberIds.includes(bot.id)"
            :disabled="saving"
            @click="toggleMember(bot.id)"
          >
            <BotAvatar :id="bot.id" :appearance="bot.appearance" state="idle" static />
            <span>
              <strong>{{ bot.name }}</strong>
              <small>{{ bot.role || '默认分工' }}</small>
            </span>
            <Icon v-if="memberIds.includes(bot.id)" name="check" :size="14" />
          </button>
      </div>
      <p v-if="!validCount" class="muted small role-note">请至少选择 2 个 Bot 加入群聊。</p>
      <p v-if="error" role="alert" class="error">{{ error }}</p>

      <footer class="create-actions">
        <button type="button" :disabled="saving" @click="close">取消</button>
        <button class="accent" :disabled="saving || !validCount || !name.trim()">
          {{ editing ? '保存设置' : '创建群聊' }}
        </button>
      </footer>
    </form>
  </dialog>
</template>
