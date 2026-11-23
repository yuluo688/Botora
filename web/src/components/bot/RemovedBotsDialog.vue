<script setup lang="ts">
import { ref } from 'vue'
import Icon from '@/components/common/Icon.vue'
import BotAvatar from './BotAvatar.vue'
import type { Bot } from '@/types'

defineProps<{
  bots: Bot[]
}>()

const emit = defineEmits<{
  restore: [bot: Bot]
}>()

const dialog = ref<HTMLDialogElement | null>(null)

function showModal(): void {
  dialog.value?.showModal?.()
}

function close(): void {
  dialog.value?.close?.()
}

defineExpose({ showModal, close })
</script>

<template>
  <dialog ref="dialog" class="bot-dialog removed-bots" aria-label="已删除的 Bot">
    <header class="section-header">
      <h2>已删除的 Bot</h2>
      <button
        type="button"
        class="icon-button"
        aria-label="关闭已删除列表"
        @click="close"
      >
        <Icon name="close" />
      </button>
    </header>
    <p class="muted small">历史与文件保留，例程已暂停。</p>
    <p v-if="!bots.length" class="muted">没有已删除的 Bot。</p>
    <div v-for="bot in bots" :key="bot.id" class="removed-bot">
      <BotAvatar :appearance="bot.appearance" static />
      <span>{{ bot.name }}</span>
      <button type="button" @click="emit('restore', bot)">恢复</button>
    </div>
  </dialog>
</template>
