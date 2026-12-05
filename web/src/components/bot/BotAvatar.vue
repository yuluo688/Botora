<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { TASK_MOTION_MAP } from '@/constants/taskStates'
import { usePointerGaze } from '@/composables/usePointerGaze'
import { useTheme } from '@/composables/useTheme'
import { avatarImageUrl, creatureSVG, normalizeAppearance, resolveEyes } from '@/utils/avatarSvg'
import type { BotAppearance, BotMotionState, TaskState } from '@/types'

const props = withDefaults(
  defineProps<{
    id?: string
    appearance?: BotAppearance | null
    state?: TaskState | BotMotionState
    static?: boolean
  }>(),
  {
    id: undefined,
    appearance: undefined,
    state: 'idle',
    static: false,
  },
)

const uniqueId = useId()
const root = ref<HTMLSpanElement | null>(null)
const offscreen = ref(false)
const hidden = ref(typeof document !== 'undefined' ? document.hidden : false)

const { resolvedTheme } = useTheme()

const normalized = computed(() => normalizeAppearance(props.appearance))
const customId = computed(() => normalized.value.imageId ?? '')
const imageBroken = ref(false)
watch(customId, () => {
  imageBroken.value = false
})
const customSrc = computed(() =>
  customId.value && !imageBroken.value ? avatarImageUrl(customId.value) : '',
)

usePointerGaze(root, () => !customSrc.value && !props.static && !offscreen.value && !hidden.value)

const motion = computed<BotMotionState>(() => {
  const raw = props.state ?? 'idle'
  return (TASK_MOTION_MAP[raw] ?? raw ?? 'idle') as BotMotionState
})
const drawing = computed(() =>
  customSrc.value
    ? ''
    : creatureSVG(normalized.value, { state: motion.value, uniqueId, theme: resolvedTheme.value }),
)

const syncVisibility = (): void => {
  hidden.value = document.hidden
}

let observer: IntersectionObserver | undefined

onMounted(() => {
  if (typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', syncVisibility)
  }
  if (typeof IntersectionObserver === 'function' && root.value) {
    observer = new IntersectionObserver(([entry]) => {
      if (entry) offscreen.value = !entry.isIntersecting
    })
    observer.observe(root.value)
  }
})

onBeforeUnmount(() => {
  observer?.disconnect()
  if (typeof document !== 'undefined') {
    document.removeEventListener('visibilitychange', syncVisibility)
  }
})
</script>

<template>
  <span
    v-if="customSrc"
    ref="root"
    class="bot-avatar bot-avatar-custom"
    :data-state="motion"
    :data-static="static"
    aria-hidden="true"
  >
    <img :src="customSrc" alt="" loading="lazy" draggable="false" @error="imageBroken = true">
  </span>
  <span
    v-else
    ref="root"
    class="bot-avatar bot-creature"
    :data-state="motion"
    :data-static="static"
    :data-offscreen="offscreen || hidden"
    :data-color="normalized.color"
    :data-shape="normalized.shape"
    :data-follow-state="normalized.followState"
    :data-effect="normalized.style"
    :data-eyes="normalized.eyes"
    :data-expression="resolveEyes(normalized.eyes, motion, normalized.followState)"
    :style="{ '--blink-delay': `-${(Number(id?.slice(1) || 1) % 17) / 3}s` }"
    aria-hidden="true"
    v-html="drawing"
  />
</template>
