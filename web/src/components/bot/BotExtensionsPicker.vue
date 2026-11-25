<script setup lang="ts">
import { computed } from 'vue'
import type { MCPServer, SkillItem } from '@/types'

const props = withDefaults(
  defineProps<{
    mcpServers?: MCPServer[]
    skills?: SkillItem[]
    disabled?: boolean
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
  <template v-if="visibleMcpServers.length > 0">
    <span class="settings-label-text">MCP 工具服务</span>
    <div class="provider-check-grid">
      <label
        v-for="srv in visibleMcpServers"
        :key="srv.id"
        class="provider-check-pill"
      >
        <input
          type="checkbox"
          :checked="selectedMcpIds.includes(srv.id)"
          :disabled="disabled"
          @change="toggleId('mcp', srv.id)"
        >
        <span>
          {{ srv.name }}
          <template v-if="!srv.enabled">（已全局停用）</template>
          <template v-else-if="srv.skip_confirmation"> · 免确认</template>
        </span>
      </label>
    </div>
  </template>

  <template v-if="visibleSkills.length > 0">
    <span class="settings-label-text">Skill 技能</span>
    <div class="provider-check-grid">
      <label
        v-for="sk in visibleSkills"
        :key="sk.id"
        class="provider-check-pill"
        :title="sk.description"
      >
        <input
          type="checkbox"
          :checked="selectedSkillIds.includes(sk.id)"
          :disabled="disabled"
          @change="toggleId('skill', sk.id)"
        >
        <span>
          {{ sk.name || sk.id }}
          <template v-if="!sk.enabled">（已全局停用）</template>
        </span>
      </label>
    </div>
  </template>
</template>
