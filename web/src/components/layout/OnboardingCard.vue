<script setup lang="ts">
import { ref } from 'vue'
import Icon from '@/components/common/Icon.vue'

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
    <p v-if="canManageSettings" class="no-bots-step">第 {{ needsModelSetup ? 1 : 2 }} 步，共 2 步</p>
    <h2 id="first-bot-title">{{ needsModelSetup ? '配置模型 API' : '创建第一个 Bot' }}</h2>
    <p v-if="canManageSettings">
      {{ needsModelSetup
        ? '填写 API 地址和密钥，然后选择模型。'
        : '给 Bot 起个名字，就可以开始对话。' }}
    </p>
    <button
      v-if="needsModelSetup"
      ref="actionButton"
      type="button"
      class="accent"
      @click="emit('setupModel')"
    >
      <Icon name="arrowRight" :size="14" />配置 API
    </button>
    <button
      v-else
      ref="actionButton"
      type="button"
      class="accent"
      @click="emit('createBot')"
    >
      <Icon name="plus" :size="14" />新建 Bot
    </button>
  </section>
</template>
