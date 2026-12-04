import { computed, ref, type Ref } from 'vue'
import { getAppSettings, listSkills } from '@/api'
import type { MCPServer, ModelProvider, SessionInfo, SkillItem } from '@/types'
import { buildModelSelectOptions, extractProvidersFromSettings } from '@/utils/settings'

export function useModelCatalog(auth: Ref<SessionInfo | null>) {
  const modelProviders = ref<ModelProvider[]>([])
  const availableMCPServers = ref<MCPServer[]>([])
  const availableSkills = ref<SkillItem[]>([])
  const defaultProviderId = ref('')
  const defaultModelId = ref('')

  const defaultModelLabel = computed(() => {
    if (!defaultModelId.value) return ''
    const prov = modelProviders.value.find((p) => p.id === defaultProviderId.value)
    return prov ? `${prov.name} · ${defaultModelId.value}` : defaultModelId.value
  })

  const headerModelOptions = computed(() =>
    buildModelSelectOptions(
      modelProviders.value,
      '',
      '使用全局默认模型',
      defaultModelId.value || '默认',
    ).map((option) => (option.value ? option : { ...option, icon: 'sparkle' as const })),
  )

  async function loadModelProviders(): Promise<void> {
    if (!auth.value?.settings) return
    try {
      const [res, skillRes] = await Promise.all([
        getAppSettings(),
        listSkills().catch(() => ({ skills: [] as SkillItem[] })),
      ])
      modelProviders.value = extractProvidersFromSettings(res.settings)
      availableMCPServers.value = res.settings.mcp_servers ?? []
      availableSkills.value = skillRes.skills ?? []
      defaultProviderId.value = res.settings.default_provider_id ?? ''
      defaultModelId.value = res.settings.default_model_id ?? ''
    } catch {
      // ignore transient settings lookup failure
    }
  }

  function resetModelCatalog(): void {
    modelProviders.value = []
    availableMCPServers.value = []
    availableSkills.value = []
    defaultProviderId.value = ''
    defaultModelId.value = ''
  }

  return {
    modelProviders,
    availableMCPServers,
    availableSkills,
    defaultProviderId,
    defaultModelId,
    defaultModelLabel,
    headerModelOptions,
    loadModelProviders,
    resetModelCatalog,
  }
}
