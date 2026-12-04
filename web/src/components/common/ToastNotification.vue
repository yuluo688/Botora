<script setup lang="ts">
import { computed } from 'vue'
import Icon from './Icon.vue'

const props = defineProps<{
  message: string
}>()

const showCheck = computed(() =>
  /^(?:已|Saved|Copied|Added|Enabled|Disabled|Scheduled|Removed|Created|Updated|Signed|Cleared)|(?:しました|完了|コピー)/.test(
    props.message,
  ),
)
</script>

<template>
  <div v-if="message" class="toast" role="status">
    <Icon v-if="showCheck" name="check" :size="17" class="toast-check" />
    <span>{{ message }}</span>
  </div>
</template>

<style scoped>
.toast {
  position: fixed;
  z-index: 250;
  top: calc(var(--head-height, 64px) + 12px + env(safe-area-inset-top, 0px));
  left: calc(50% + (var(--toast-left-inset, 0px) - var(--toast-right-inset, 0px)) / 2);
  transform: translateX(-50%);
  display: flex;
  align-items: center;
  gap: 10px;
  width: max-content;
  min-height: 40px;
  max-width: min(420px, calc(100vw - 32px));
  padding: 9px 14px;
  border: 1px solid var(--line-strong);
  border-radius: 10px;
  background: var(--surface);
  color: var(--text);
  box-shadow: var(--shadow-card);
  font-size: 13px;
  font-weight: 600;
  overflow-wrap: anywhere;
  pointer-events: none;
}

.toast > span {
  min-width: 0;
}

.toast-check {
  flex: none;
  color: var(--ok-text);
}

@media (max-width: 850px) {
  .toast {
    top: calc(var(--head-height, 56px) + 10px + env(safe-area-inset-top, 0px));
    left: 50%;
  }
}
</style>
