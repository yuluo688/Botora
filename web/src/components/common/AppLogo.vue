<script setup lang="ts">
import botoraLogo from '@/assets/botora-logo.png'

withDefaults(defineProps<{ size?: number; alt?: string }>(), { size: 32, alt: '' })
</script>

<template>
  <img
    class="app-logo"
    :src="botoraLogo"
    :width="size"
    :height="size"
    :alt="alt"
    :style="{ borderRadius: `${Math.round(size * 0.3)}px` }"
    draggable="false"
  >
</template>

<style scoped>
.app-logo {
  display: block;
  flex: none;
  object-fit: contain;
}
</style>
