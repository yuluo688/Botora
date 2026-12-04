<script setup lang="ts">
import Icon from './Icon.vue'

defineProps<{
  message: string
}>()
</script>

<template>
  <div v-if="message" class="toast" role="status">
    <Icon v-if="message.startsWith('已')" name="check" :size="17" class="toast-check" />
    <span>{{ message }}</span>
  </div>
</template>

<style scoped>
.toast {
  position: fixed;
  z-index: 250;
  right: max(16px, calc(50% - 485px));
  bottom: 32px;
  left: auto;
  display: flex;
  align-items: center;
  gap: 13px;
  width: 302px;
  min-height: 52px;
  max-width: calc(100vw - 32px);
  padding: 12px 14px;
  border: 1px solid var(--line-strong);
  border-radius: 10px;
  background: var(--surface);
  color: var(--text);
  font-size: 13px;
  font-weight: 600;
  overflow-wrap: anywhere;
}

.toast-check {
  flex: none;
  color: var(--ok-text);
}

@media (max-width: 850px) {
  .toast {
    right: 16px;
    bottom: calc(84px + env(safe-area-inset-bottom));
  }
}
</style>
