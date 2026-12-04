<script setup lang="ts">
import { computed } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import type { MCPServer, SkillItem } from '@/types'

const { t } = useLocale()

const props = withDefaults(
  defineProps<{
    mcpServers?: MCPServer[]
    skills?: SkillItem[]
    disabled?: boolean
  panels?: boolean
  }>(),
  {
    mcpServers: () => [],
    skills: () => [],
    disabled: false,
  },
)

const selectedMcpIds = defineModel<string[]>('mcpIds', { default: () => [] })
const selectedSkillIds = defineModel<string[]>('skillIds', { default: () => [] })

const visibleMcpServers = computed(() =>
  props.mcpServers.filter(
    (srv) => srv.enabled || selectedMcpIds.value.includes(srv.id),
  ),
)

const visibleSkills = computed(() =>
  props.skills.filter(
    (sk) => sk.enabled || selectedSkillIds.value.includes(sk.id),
  ),
)

function toggleId(target: 'mcp' | 'skill', id: string): void {
  const model = target === 'mcp' ? selectedMcpIds : selectedSkillIds
  const current = model.value ?? []
  if (current.includes(id)) {
    model.value = current.filter((item) => item !== id)
  } else {
    model.value = [...current, id]
  }
}
</script>

<template>
  <section v-if="visibleMcpServers.length > 0" :class="{ 'modal-card': panels }">
    <h3 v-if="panels">{{ t('bot.ext.mcpServers') }}</h3>
    <span v-else class="settings-label-text">{{ t('bot.ext.mcpServers') }}</span>
    <div class="provider-check-grid" :class="{ 'modal-card-content': panels }">
      <label v-for="srv in visibleMcpServers" :key="srv.id" class="provider-check-pill">
        <Icon v-if="panels" class="permission-item-icon" name="settings" :size="16" />
        <input type="checkbox" :checked="selectedMcpIds.includes(srv.id)" :disabled="disabled" @change="toggleId('mcp', srv.id)">
        <span>
          {{ srv.name }}
          <template v-if="!srv.enabled">{{ t('bot.ext.globallyDisabled') }}</template>
          <template v-else-if="srv.skip_confirmation">{{ t('bot.ext.skipConfirmSuffix') }}</template>
        </span>
      </label>
    </div>
  </section>

  <section v-if="visibleSkills.length > 0" :class="{ 'modal-card': panels }">
    <h3 v-if="panels">{{ t('bot.ext.skills') }}</h3>
    <span v-else class="settings-label-text">{{ t('bot.ext.skills') }}</span>
    <div class="provider-check-grid" :class="{ 'modal-card-content': panels }">
      <label v-for="sk in visibleSkills" :key="sk.id" class="provider-check-pill" :title="sk.description">
        <Icon v-if="panels" class="permission-item-icon" name="file" :size="16" />
        <input type="checkbox" :checked="selectedSkillIds.includes(sk.id)" :disabled="disabled" @change="toggleId('skill', sk.id)">
        <span>
          {{ sk.name || sk.id }}
          <template v-if="!sk.enabled">{{ t('bot.ext.globallyDisabled') }}</template>
        </span>
      </label>
    </div>
  </section>
</template>
