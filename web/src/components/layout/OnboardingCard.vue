<script setup lang="ts">
import { ref } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'

const { t } = useLocale()

defineProps<{
  canManageSettings: boolean
  needsModelSetup: boolean
}>()

const emit = defineEmits<{
  setupModel: []
  createBot: []
}>()

const actionButton = ref<HTMLButtonElement | null>(null)

function focusAction(): void {
  actionButton.value?.focus()
}

defineExpose({ focusAction })
</script>

<template>
  <section class="no-bots" aria-labelledby="first-bot-title">
    <span class="no-bots-icon">
      <Icon :name="needsModelSetup ? 'sparkle' : 'bot'" :size="24" />
    </span>
    <p v-if="canManageSettings" class="no-bots-step">{{ t('onboarding.step', { step: needsModelSetup ? 1 : 2 }) }}</p>
    <h2 id="first-bot-title">{{ needsModelSetup ? t('onboarding.setupApiTitle') : t('onboarding.createBotTitle') }}</h2>
    <p v-if="canManageSettings">
      {{ needsModelSetup
        ? t('onboarding.setupApiHint')
        : t('onboarding.createBotHint') }}
    </p>
    <button
      v-if="needsModelSetup"
      ref="actionButton"
      type="button"
      class="accent"
      @click="emit('setupModel')"
    >
      <Icon name="arrowRight" :size="14" />{{ t('sidebar.configureApi') }}
    </button>
    <button
      v-else
      ref="actionButton"
      type="button"
      class="accent"
      @click="emit('createBot')"
    >
      <Icon name="plus" :size="14" />{{ t('sidebar.newBot') }}
    </button>
  </section>
</template>
