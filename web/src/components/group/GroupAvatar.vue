<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import Icon from '@/components/common/Icon.vue'
import { avatarImageUrl } from '@/utils/avatarSvg'
import type { Bot } from '@/types'

const props = withDefaults(
  defineProps<{
    avatarImageId?: string
    members?: Bot[]
    mode?: 'icon' | 'stack'
    iconSize?: number
  }>(),
  {
    avatarImageId: '',
    members: () => [],
    mode: 'icon',
    iconSize: 17,
  },
)

const cleanId = computed(() => props.avatarImageId?.trim() || '')
const imageBroken = ref(false)
watch(cleanId, () => {
  imageBroken.value = false
})
const customSrc = computed(() =>
  cleanId.value && !imageBroken.value ? avatarImageUrl(cleanId.value) : '',
)
</script>

<template>
  <span v-if="customSrc" class="group-avatar-custom" aria-hidden="true">
    <img :src="customSrc" alt="" loading="lazy" draggable="false" @error="imageBroken = true">
  </span>
  <span v-else-if="mode === 'stack' && members.length" class="group-avatar-stack" aria-hidden="true">
    <BotAvatar
      v-for="member in members.slice(0, 3)"
      :id="member.id"
      :key="member.id"
      :appearance="member.appearance"
      static
    />
  </span>
  <span v-else class="group-row-avatar" aria-hidden="true">
    <Icon name="users" :size="iconSize" />
  </span>
</template>
