<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { updateBotProfile } from '@/api'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import { formatErrorMessage } from '@/utils/format'
import { getHostControlOptions, buildModelSelectOptions } from '@/utils/settings'
import BotAvatar from './BotAvatar.vue'
import BotExtensionsPicker from './BotExtensionsPicker.vue'
import BotPreferences from './BotPreferences.vue'
import BotRoutines from './BotRoutines.vue'
import BotEventRules from './BotEventRules.vue'
import type { Bot, HostControlLevel, MCPServer, ModelProvider, SkillItem, TaskState } from '@/types'

const { t } = useLocale()

const props = withDefaults(
  defineProps<{
    bot: Bot
    taskState?: TaskState
    providers?: ModelProvider[]
    mcpServers?: MCPServer[]
    skills?: SkillItem[]
    defaultModelLabel?: string
    routineRevision?: number
  }>(),
  {
    taskState: undefined,
    providers: () => [],
    mcpServers: () => [],
    skills: () => [],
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
const profileHostControl = ref<HostControlLevel>('standard')
const profileMcpIds = ref<string[]>([])
const profileSkillIds = ref<string[]>([])
const profileBusy = ref(false)
const profileNotice = ref('')

const hostControlOptions = computed(() =>
  getHostControlOptions().map(({ value, label }) => ({
    value,
    label,
    triggerLabel: label.split(/[（(]/, 1)[0].trim(),
  })),
)
const permissionNote = computed(() => ({
  standard: t('bot.manage.hostNote.standard'),
  full: t('bot.manage.hostNote.full'),
  off: t('bot.manage.hostNote.off'),
})[profileHostControl.value])

const profileModelOptions = computed(() =>
  buildModelSelectOptions(props.providers, props.defaultModelLabel, t('settingsUtil.defaultModelPrefix')),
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
  () => [
    props.bot.id,
    props.bot.name,
    props.bot.role,
    props.bot.model_provider_id ?? '',
    props.bot.model_id ?? '',
    props.bot.host_control ?? 'standard',
    (props.bot.mcp_servers ?? []).join('\0'),
    (props.bot.skills ?? []).join('\0'),
  ] as const,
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
    if (!prev || next[0] !== prev[0] || profileHostControl.value === prev[5]) {
      profileHostControl.value = next[5]
    }
    if (!prev || next[0] !== prev[0] || profileMcpIds.value.join('\0') === prev[6]) {
      profileMcpIds.value = [...(props.bot.mcp_servers ?? [])]
    }
    if (!prev || next[0] !== prev[0] || profileSkillIds.value.join('\0') === prev[7]) {
      profileSkillIds.value = [...(props.bot.skills ?? [])]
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
      host_control: profileHostControl.value,
      model_provider_id: profileProviderId.value,
      model_id: profileModelId.value,
      mcp_servers: [...profileMcpIds.value],
      skills: [...profileSkillIds.value],
    })
    emit('updated', saved)
    profileNotice.value = t('bot.manage.saved')
  } catch (err) {
    profileNotice.value = formatErrorMessage(err)
  } finally {
    profileBusy.value = false
  }
}
</script>

<template>
  <div class="manage-panels">
    <nav class="manage-nav" :aria-label="t('bot.manage.navAria')">
      <BotAvatar :id="bot.id" :appearance="bot.appearance" :state="taskState" />
      <strong>{{ bot.name }}</strong>
      <button
        type="button"
        :aria-pressed="section === 'profile'"
        @click="section = 'profile'"
      >
        <Icon name="bot" :size="15" />{{ t('bot.form.tabProfile') }}
      </button>
      <button
        type="button"
        :aria-pressed="section === 'preferences'"
        @click="section = 'preferences'"
      >
        <Icon name="sparkle" :size="15" />{{ t('bot.manage.tabPreferences') }}
      </button>
      <button
        type="button"
        :aria-pressed="section === 'routines'"
        @click="section = 'routines'"
      >
        <Icon name="repeat" :size="15" />{{ t('bot.manage.tabRoutines') }}
      </button>
    </nav>

    <div class="manage-body">
      <section v-show="section === 'profile'" class="panel bot-profile">
        <div class="profile-heading">
          <BotAvatar :id="bot.id" :appearance="bot.appearance" :state="taskState" />
          <h3>{{ bot.name }}</h3>
          <button type="button" @click="emit('appearance')"><Icon name="edit" :size="15" />{{ t('bot.manage.appearanceSettings') }}</button>
        </div>
        <form @submit.prevent="saveProfile">
          <label class="modal-field">
            <span>{{ t('bot.form.name') }}</span>
            <input id="profile-name" v-model="profileName" maxlength="40" required>
          </label>
          <div v-if="providers.length" class="modal-field">
            <label for="profile-model">{{ t('bot.form.model') }}</label>
            <DarkSelect id="profile-model" v-model="profileModelKey" :options="profileModelOptions" :aria-label="t('bot.form.model')" />
          </div>
          <label class="modal-field">
            <span>{{ t('bot.form.role') }}</span>
            <textarea id="profile-role" v-model="profileRole" maxlength="500" rows="3" />
          </label>
          <div class="modal-field">
            <label for="profile-host-control">{{ t('bot.form.sectionPermissions') }}</label>
            <DarkSelect id="profile-host-control" v-model="profileHostControl" :options="hostControlOptions" :aria-label="t('bot.form.sectionPermissions')" />
            <small>{{ permissionNote }}</small>
          </div>
          <BotExtensionsPicker
            v-model:mcp-ids="profileMcpIds"
            v-model:skill-ids="profileSkillIds"
            :mcp-servers="mcpServers"
            :skills="skills"
            :disabled="profileBusy"
          />
          <footer>
            <span role="status">{{ profileNotice }}</span>
            <button class="accent" :disabled="profileBusy">{{ t('bot.form.saveSettings') }}</button>
          </footer>
        </form>
      </section>
      <template v-if="section === 'routines'">
        <BotRoutines
          :key="`routines-${bot.id}`"
          :bot="bot"
          :revision="routineRevision"
          @task="emit('task', $event)"
        />
        <BotEventRules
          :key="`rules-${bot.id}`"
          :bot-id="bot.id"
        />
      </template>
      <BotPreferences
        v-if="section === 'preferences'"
        :key="`prefs-${bot.id}`"
        :bot="bot"
      />
    </div>
  </div>
</template>
