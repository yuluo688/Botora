<script setup lang="ts">
import { computed, useId } from 'vue'
import type { IconName } from '@/types'
import { getIcon } from './iconAssets'

const props = withDefaults(
  defineProps<{ name: IconName | (string & {}); size?: number }>(),
  { size: 18 },
)

const instance = useId()
const icon = computed(() => getIcon(props.name))
const markup = computed(() => icon.value?.markup.replaceAll('FIGMA_ICON_CLIP', `figma-icon-${instance}`))
</script>

<template>
  <svg
    :width="size"
    :height="size"
    :viewBox="icon?.viewBox ?? '0 0 16 16'"
    fill="none"
    overflow="hidden"
    focusable="false"
    aria-hidden="true"
    v-html="markup"
  />
</template>
