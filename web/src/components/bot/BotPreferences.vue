<script setup lang="ts">
import BotMemoryInspector from './BotMemoryInspector.vue'
import type { Bot } from '@/types'

defineProps<{
  bot: Bot
}>()
</script>

<template>
  <section class="panel bot-preferences">
    <BotMemoryInspector :bot-id="bot.id" />
  </section>
</template>
