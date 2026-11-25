<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { updateBotProfile } from '@/api'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { formatErrorMessage } from '@/utils/format'
import { buildModelSelectOptions } from '@/utils/settings'
import BotAvatar from './BotAvatar.vue'
import BotPreferences from './BotPreferences.vue'
import BotRoutines from './BotRoutines.vue'
import type { Bot, ModelProvider, SessionInfo, TaskState } from '@/types'

const props = withDefaults(
  defineProps<{
    bot: Bot
    session: SessionInfo
    taskState?: TaskState
    providers?: ModelProvider[]
    defaultModelLabel?: string
  }>(),
  {
    taskState: undefined,
    providers: () => [],
    defaultModelLabel: '',
  },
)

const emit = defineEmits<{
  appearance: []
  updated: [bot: Bot]
  task: [target: { id: string; bot_id?: string }]
}>()

const section = defineModel<'profile' | 'preferences' | 'routines'>('section', {
  required: true,
})

const profileName = ref('')
const profileRole = ref('')
const profileProviderId = ref('')
const profileModelId = ref('')
const profileBusy = ref(false)
const profileNotice = ref('')

const profileModelOptions = computed(() =>
  buildModelSelectOptions(props.providers, props.defaultModelLabel, '使用全局默认'),
)

const profileModelKey = computed({
  get: () =>
    profileProviderId.value && profileModelId.value
      ? `${profileProviderId.value}\0${profileModelId.value}`
      : '',
  set: (val: string) => {
    if (!val) {
      profileProviderId.value = ''
      profileModelId.value = ''
      return
    }
    const idx = val.indexOf('\0')
    profileProviderId.value = idx >= 0 ? val.slice(0, idx) : ''
    profileModelId.value = idx >= 0 ? val.slice(idx + 1) : ''
  },
})

watch(
  () => [props.bot.id, props.bot.name, props.bot.role, props.bot.model_provider_id ?? '', props.bot.model_id ?? ''] as const,
  (next, prev) => {
    if (!prev || next[0] !== prev[0] || profileName.value === prev[1]) {
      profileName.value = next[1]
    }
    if (!prev || next[0] !== prev[0] || profileRole.value === prev[2]) {
      profileRole.value = next[2]
    }
    if (!prev || next[0] !== prev[0] || profileProviderId.value === prev[3]) {
      profileProviderId.value = next[3]
    }
    if (!prev || next[0] !== prev[0] || profileModelId.value === prev[4]) {
      profileModelId.value = next[4]
    }
    if (!prev || next[0] !== prev[0]) {
      profileNotice.value = ''
    }
  },
  { immediate: true },
)

async function saveProfile(): Promise<void> {
  if (profileBusy.value) return
  profileBusy.value = true
  profileNotice.value = ''
  try {
    const saved = await updateBotProfile(props.bot.id, {
      name: profileName.value,
      role: profileRole.value,
      model_provider_id: profileProviderId.value,
      model_id: profileModelId.value,
    })
    emit('updated', saved)
    profileNotice.value = '已保存'
  } catch (err) {
    profileNotice.value = formatErrorMessage(err)
  } finally {
    profileBusy.value = false
  }
}
</script>

<template>
  <div class="manage-panels">
    <nav class="manage-nav" aria-label="Bot 管理">
      <BotAvatar :id="bot.id" :appearance="bot.appearance" :state="taskState" />
      <strong>{{ bot.name }}</strong>
      <button
        type="button"
        :aria-pressed="section === 'profile'"
        @click="section = 'profile'"
      >
        <Icon name="bot" :size="15" />Bot 资料
      </button>
      <button
        type="button"
        :aria-pressed="section === 'preferences'"
        @click="section = 'preferences'"
      >
        <Icon name="sparkle" :size="15" />长期偏好
      </button>
      <button
        type="button"
        :aria-pressed="section === 'routines'"
        @click="section = 'routines'"
      >
        <Icon name="repeat" :size="15" />定时例程
      </button>
    </nav>

    <div class="manage-body">
      <section v-show="section === 'profile'" class="panel bot-profile">
        <div class="profile-heading">
          <h3>Bot 资料</h3>
          <button type="button" @click="emit('appearance')">外观设置</button>
        </div>
        <form @submit.prevent="saveProfile">
          <label for="profile-name">名称</label>
          <input id="profile-name" v-model="profileName" maxlength="40" required>
          <template v-if="providers.length">
            <label for="profile-model">使用模型</label>
            <DarkSelect
              id="profile-model"
              v-model="profileModelKey"
              :options="profileModelOptions"
              aria-label="使用模型"
            />
          </template>
          <label for="profile-role">分工</label>
          <textarea id="profile-role" v-model="profileRole" maxlength="500" rows="3" />
          <p class="muted small">分工会发送给模型，不影响工具权限。</p>
          <footer>
            <span role="status">{{ profileNotice }}</span>
            <button class="accent" :disabled="profileBusy">保存设置</button>
          </footer>
        </form>
      </section>
      <BotRoutines
        v-if="section === 'routines'"
        :key="`routines-${bot.id}`"
        :bot="bot"
        :session="session"
        @task="emit('task', $event)"
      />
      <BotPreferences
        v-if="section === 'preferences'"
        :key="`prefs-${bot.id}`"
        :bot="bot"
        @task="emit('task', $event)"
      />
    </div>
  </div>
</template>
