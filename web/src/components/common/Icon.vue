<script setup lang="ts">
import type { IconName } from '@/types'

withDefaults(
  defineProps<{
    name: IconName | (string & {})
    size?: number
  }>(),
  { size: 18 },
)
</script>

<template>
  <svg
    :width="size"
    :height="size"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    stroke-width="1.65"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
  >
    <path v-if="name === 'plus'" d="M12 5v14M5 12h14" />
    <template v-else-if="name === 'bot'">
      <rect x="4" y="6" width="16" height="14" rx="4" />
      <path d="M12 3v3M1 11v5m22-5v5M8 16h8" />
      <circle cx="8.5" cy="11.5" r=".7" />
      <circle cx="15.5" cy="11.5" r=".7" />
    </template>
    <path v-else-if="name === 'chat'" d="M20 11a8 8 0 0 1-8 8H4v-8a8 8 0 1 1 16 0Z" />
    <path v-else-if="name === 'repeat'" d="m17 2 4 4-4 4M3 6h18M7 22l-4-4 4-4m14 4H3" />
    <path v-else-if="name === 'pin'" d="m14 3 7 7-3 1-3 5-2 1-3-3-6 6m7-7-4-4 2-1 4-3Z" />
    <path v-else-if="name === 'edit'" d="m15 4 5 5M4 20l5-1L21 7l-5-5L4 14v6Z" />
    <path v-else-if="name === 'trash'" d="M3 6h18M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7m4-7v7" />
    <path v-else-if="name === 'copy'" d="M8 8h13v13H8zM16 8V3H3v13h5" />
    <path v-else-if="name === 'reply'" d="m9 5-6 6 6 6m-6-6h10c5 0 8 3 8 8" />
    <path v-else-if="name === 'file'" d="M5 3h9l5 5v13H5zM14 3v6h5M8 13h8m-8 4h6" />
    <path v-else-if="name === 'sparkle'" d="m12 2 3 7 7 3-7 3-3 7-3-7-7-3 7-3Z" />
    <path v-else-if="name === 'expand'" d="M14 3h7v7m0-7-9 9M9 3H3v18h18v-6" />
    <path v-else-if="name === 'chevron-down'" d="m7 10 5 5 5-5" />
    <template v-else-if="name === 'more'">
      <circle cx="5" cy="12" r="1" />
      <circle cx="12" cy="12" r="1" />
      <circle cx="19" cy="12" r="1" />
    </template>
    <path v-else-if="name === 'search'" d="m20 20-4-4M18 10.5a7.5 7.5 0 1 1-15 0 7.5 7.5 0 0 1 15 0Z" />
    <path v-else-if="name === 'screen'" d="M3 4h18v12H3zM8 20h8m-4-4v4" />
    <path v-else-if="name === 'folder'" d="M3 6h7l2 2h9v11H3z" />
    <path v-else-if="name === 'clock'" d="M12 7v5H8m13 0a9 9 0 1 1-18 0 9 9 0 0 1 18 0Z" />
    <path v-else-if="name === 'send'" d="M12 19V5m-6 6 6-6 6 6" />
    <path v-else-if="name === 'back'" d="m14 6-6 6 6 6" />
    <path v-else-if="name === 'panel'" d="M3 5h18v14H3zM15 5v14" />
    <path v-else-if="name === 'list'" d="M5 6h14M5 12h14M5 18h10" />
    <path v-else-if="name === 'down'" d="M12 5v14m-5-5 5 5 5-5" />
    <path
      v-else-if="name === 'logo'"
      d="m12 3 8 4.5v9L12 21l-8-4.5v-9l8-4.5Zm0 9 8-4.5M12 12 4 7.5m8 4.5v9"
    />
    <path v-else-if="name === 'sliders'" d="M4 7h7m4 0h5M4 17h3m4 0h9M11 4v6M7 14v6" />
    <path v-else-if="name === 'close'" d="m6 6 12 12M18 6 6 18" />
    <path v-else-if="name === 'logout'" d="M10 4H4v16h6m4-13 5 5-5 5m5-5H9" />
    <template v-else-if="name === 'settings'">
      <path d="m10 3-.7 2.4-1.5.9-2.4-.5-2 3.4L5 11v2l-1.6 1.8 2 3.4 2.4-.5 1.5.9.7 2.4h4l.7-2.4 1.5-.9 2.4.5 2-3.4L19 13v-2l1.6-1.8-2-3.4-2.4.5-1.5-.9L14 3z" />
      <circle cx="12" cy="12" r="3" />
    </template>
  </svg>
</template>
