<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  BOT_COLORS,
  BOT_EFFECTS,
  BOT_EYES,
  BOT_SHAPES,
  BOT_STATES,
  getBotColorName,
  getBotEffectName,
  getBotEyeName,
  getBotMotionStateName,
  getBotShapeName,
} from '@/constants/appearance'
import { normalizeAppearance } from '@/utils/avatarSvg'
import type { BotAppearance, BotMotionState, NormalizedBotAppearance } from '@/types'
import BotAvatar from './BotAvatar.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import { useMediaQuery } from '@/composables/useMediaQuery'

const { t } = useLocale()
const previewStateOptions = computed(() =>
  BOT_STATES.map((st) => ({ value: st.id, label: getBotMotionStateName(st.id) })),
)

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
  getBotColorName(appearance.value.color),
  getBotShapeName(appearance.value.shape),
  getBotEyeName(appearance.value.eyes),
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
      <h3>{{ t('bot.avatarPreview') }}</h3>
      <div class="modal-card-content">
        <div class="appearance-stage">
          <BotAvatar :appearance="appearance" :state="preview" />
          <small>{{ appearanceSummary }}</small>
        </div>
        <div class="modal-field">
          <label for="appearance-preview-state">{{ t('bot.previewState') }}</label>
          <DarkSelect id="appearance-preview-state" v-model="preview" :options="previewStateOptions" :aria-label="t('bot.previewState')" />
        </div>
        <label v-if="!mobile" class="follow-state">
          <span>{{ t('bot.expressionFollowsState') }}</span>
          <input type="checkbox" role="switch" :checked="appearance.followState" :disabled="disabled" @change="handleFollowStateChange">
          <span class="switch-track" aria-hidden="true" />
        </label>
      </div>
    </section>

    <div class="appearance-choices">

      <fieldset class="effect-fieldset">
        <legend>{{ t('bot.appearance.effect') }}</legend>
        <div class="effect-options">
          <label v-for="effect in BOT_EFFECTS" :key="effect.id">
            <input
              type="radio"
              name="bot-effect"
              :aria-label="getBotEffectName(effect.id)"
              :checked="appearance.style === effect.id"
              :disabled="disabled"
              @change="update('style', effect.id)"
            >
            <span>{{ getBotEffectName(effect.id) }}</span>
          </label>
        </div>
      </fieldset>

      <fieldset class="color-fieldset">
        <legend>{{ t('bot.appearance.color') }}</legend>
        <div class="color-options">
          <label
            v-for="color in BOT_COLORS"
            :key="color.id"
            class="color-choice"
            :title="getBotColorName(color.id)"
          >
            <input
              type="radio"
              name="bot-color"
              :aria-label="getBotColorName(color.id)"
              :checked="appearance.color === color.id"
              :disabled="disabled"
              @change="update('color', color.id)"
            >
            <span class="color-swatch" :style="{ '--swatch': color.hex }" />
          </label>
        </div>
      </fieldset>

      <fieldset class="visual-fieldset">
        <legend class="sr-only">{{ t('bot.appearance.shapeAndEyes') }}</legend>
        <div class="visual-heading">
          <div class="visual-tabs" role="tablist" :aria-label="t('bot.appearance.optionsAria')" @keydown="switchTab">
            <button
              v-for="item in [
                { id: 'shape', name: t('bot.appearance.shape') },
                { id: 'eyes', name: t('bot.appearance.eyes') },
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
            :aria-label="tab === 'shape' ? t('bot.appearance.randomShape') : t('bot.appearance.randomEyes')"
            :title="tab === 'shape' ? t('bot.appearance.randomShape') : t('bot.appearance.randomEyes')"
            :disabled="disabled"
            @click="randomizeSelection"
          >
            <Icon name="rotate" :size="14" />{{ tab === 'shape' ? t('bot.appearance.randomShape') : t('bot.appearance.randomEyes') }}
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
            :title="getBotShapeName(item.id)"
          >
            <input
              type="radio"
              name="bot-shape"
              :aria-label="getBotShapeName(item.id)"
              :checked="appearance.shape === item.id"
              :disabled="disabled"
              @change="update('shape', item.id)"
            >
            <BotAvatar :appearance="{ ...appearance, shape: item.id, style: 'flat' }" state="idle" static />
            <span>{{ getBotShapeName(item.id) }}</span>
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
            :title="getBotEyeName(item.id)"
          >
            <input
              type="radio"
              name="bot-eyes"
              :aria-label="getBotEyeName(item.id)"
              :checked="appearance.eyes === item.id"
              :disabled="disabled"
              @change="update('eyes', item.id)"
            >
            <BotAvatar :appearance="{ ...appearance, eyes: item.id, style: 'flat', followState: false }" state="idle" static />
            <span>{{ getBotEyeName(item.id) }}</span>
          </label>
        </div>
      </fieldset>
    </div>
    <label v-if="mobile" class="follow-state">
      <span>{{ t('bot.appearance.followStateEyes') }}</span>
      <input type="checkbox" role="switch" :checked="appearance.followState" :disabled="disabled" @change="handleFollowStateChange">
      <span class="switch-track" aria-hidden="true" />
    </label>
  </div>
</template>
