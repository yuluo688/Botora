<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  BOT_COLORS,
  BOT_EFFECTS,
  BOT_EYES,
  BOT_SHAPES,
  BOT_STATES,
} from '@/constants/appearance'
import { normalizeAppearance } from '@/utils/avatarSvg'
import type { BotAppearance, BotMotionState, NormalizedBotAppearance } from '@/types'
import BotAvatar from './BotAvatar.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { useMediaQuery } from '@/composables/useMediaQuery'

const previewStateOptions = BOT_STATES.map((st) => ({ value: st.id, label: st.name }))

const props = withDefaults(
  defineProps<{
    modelValue?: BotAppearance | null
    disabled?: boolean
  }>(),
  {
    modelValue: undefined,
    disabled: false,
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: NormalizedBotAppearance]
}>()

const tab = ref<'shape' | 'eyes'>('shape')
const mobile = useMediaQuery('(max-width: 600px)')
const preview = ref<BotMotionState>('idle')

const baseAppearance = computed(() => normalizeAppearance(props.modelValue))
const pendingAppearance = ref<NormalizedBotAppearance | null>(null)
const appearance = computed(() => pendingAppearance.value ?? baseAppearance.value)

watch(
  () => props.modelValue,
  () => {
    pendingAppearance.value = null
  },
  { flush: 'sync' },
)

const appearanceSummary = computed(() => [
  BOT_COLORS.find(({ id }) => id === appearance.value.color)?.name,
  BOT_SHAPES.find(({ id }) => id === appearance.value.shape)?.name,
  BOT_EYES.find(({ id }) => id === appearance.value.eyes)?.name,
].filter(Boolean).join(' · '))

function update<K extends keyof NormalizedBotAppearance>(
  key: K,
  value: NormalizedBotAppearance[K],
): void {
  const next = { ...appearance.value, [key]: value }
  pendingAppearance.value = next
  emit('update:modelValue', next)
}

function randomizeSelection(): void {
  if (tab.value === 'shape') {
    const options = BOT_SHAPES.filter((s) => s.id !== appearance.value.shape)
    if (!options.length) return
    update('shape', options[Math.floor(Math.random() * options.length)].id)
    return
  }
  const options = BOT_EYES.filter((e) => e.id !== appearance.value.eyes)
  if (!options.length) return
  update('eyes', options[Math.floor(Math.random() * options.length)].id)
}

function handleFollowStateChange(event: Event): void {
  const target = event.target as HTMLInputElement | null
  if (target) update('followState', target.checked)
}

function switchTab(event: KeyboardEvent): void {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  event.preventDefault()
  tab.value =
    event.key === 'Home'
      ? 'shape'
      : event.key === 'End'
        ? 'eyes'
        : tab.value === 'shape'
          ? 'eyes'
          : 'shape'
  const currentTarget = event.currentTarget as HTMLElement | null
  currentTarget?.querySelector<HTMLButtonElement>(`[data-tab=${tab.value}]`)?.focus()
}

defineExpose({ randomizeSelection })
</script>

<template>
  <div class="appearance-editor">
    <section class="modal-card appearance-preview">
      <h3>头像预览</h3>
      <div class="modal-card-content">
        <div class="appearance-stage">
          <BotAvatar :appearance="appearance" :state="preview" />
          <small>{{ appearanceSummary }}</small>
        </div>
        <div class="modal-field">
          <label for="appearance-preview-state">预览状态</label>
          <DarkSelect id="appearance-preview-state" v-model="preview" :options="previewStateOptions" aria-label="预览状态" />
        </div>
        <label v-if="!mobile" class="follow-state">
          <span>表情随状态</span>
          <input type="checkbox" role="switch" :checked="appearance.followState" :disabled="disabled" @change="handleFollowStateChange">
          <span class="switch-track" aria-hidden="true" />
        </label>
      </div>
    </section>

    <div class="appearance-choices">

      <fieldset class="effect-fieldset">
        <legend>效果</legend>
        <div class="effect-options">
          <label v-for="effect in BOT_EFFECTS" :key="effect.id">
            <input
              type="radio"
              name="bot-effect"
              :aria-label="effect.name"
              :checked="appearance.style === effect.id"
              :disabled="disabled"
              @change="update('style', effect.id)"
            >
            <span>{{ effect.name }}</span>
          </label>
        </div>
      </fieldset>

      <fieldset class="color-fieldset">
        <legend>颜色</legend>
        <div class="color-options">
          <label
            v-for="color in BOT_COLORS"
            :key="color.id"
            class="color-choice"
            :title="color.name"
          >
            <input
              type="radio"
              name="bot-color"
              :aria-label="color.name"
              :checked="appearance.color === color.id"
              :disabled="disabled"
              @change="update('color', color.id)"
            >
            <span class="color-swatch" :style="{ '--swatch': color.hex }" />
          </label>
        </div>
      </fieldset>

      <fieldset class="visual-fieldset">
        <legend class="sr-only">形状与眼神</legend>
        <div class="visual-heading">
          <div class="visual-tabs" role="tablist" aria-label="外观选项" @keydown="switchTab">
            <button
              v-for="item in [
                { id: 'shape', name: '形状' },
                { id: 'eyes', name: '眼神' },
              ] as const"
              :id="`appearance-${item.id}`"
              :key="item.id"
              type="button"
              role="tab"
              :data-tab="item.id"
              :aria-selected="tab === item.id"
              :tabindex="tab === item.id ? 0 : -1"
              aria-controls="appearance-options"
              @click="tab = item.id"
            >
              {{ item.name }}
            </button>
          </div>
          <button
            v-if="!mobile"
            type="button"
            class="random-eyes"
            :aria-label="tab === 'shape' ? '随机形状' : '随机眼神'"
            :title="tab === 'shape' ? '随机形状' : '随机眼神'"
            :disabled="disabled"
            @click="randomizeSelection"
          >
            <Icon name="rotate" :size="14" />{{ tab === 'shape' ? '随机形状' : '随机眼神' }}
          </button>
        </div>

        <div
          v-if="tab === 'shape'"
          id="appearance-options"
          class="shape-options"
          role="tabpanel"
          aria-labelledby="appearance-shape"
        >
          <label
            v-for="item in BOT_SHAPES"
            :key="item.id"
            class="shape-choice"
            :title="item.name"
          >
            <input
              type="radio"
              name="bot-shape"
              :aria-label="item.name"
              :checked="appearance.shape === item.id"
              :disabled="disabled"
              @change="update('shape', item.id)"
            >
            <BotAvatar :appearance="{ ...appearance, shape: item.id, style: 'flat' }" state="idle" static />
            <span>{{ item.name }}</span>
          </label>
        </div>

        <div
          v-else
          id="appearance-options"
          class="shape-options eye-options"
          role="tabpanel"
          aria-labelledby="appearance-eyes"
        >
          <label
            v-for="item in BOT_EYES"
            :key="item.id"
            class="shape-choice eye-choice"
            :title="item.name"
          >
            <input
              type="radio"
              name="bot-eyes"
              :aria-label="item.name"
              :checked="appearance.eyes === item.id"
              :disabled="disabled"
              @change="update('eyes', item.id)"
            >
            <BotAvatar :appearance="{ ...appearance, eyes: item.id, style: 'flat', followState: false }" state="idle" static />
            <span>{{ item.name }}</span>
          </label>
        </div>
      </fieldset>
    </div>
    <label v-if="mobile" class="follow-state">
      <span>随状态切换眼神</span>
      <input type="checkbox" role="switch" :checked="appearance.followState" :disabled="disabled" @change="handleFollowStateChange">
      <span class="switch-track" aria-hidden="true" />
    </label>
  </div>
</template>
