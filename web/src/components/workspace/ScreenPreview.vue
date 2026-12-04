<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { useLocale } from '@/composables/useLocale'
import { LIVE_WORKSPACE_REVISION } from '@/constants/taskStates'
import type { Bot, Task, Workspace, WorkspaceRestore } from '@/types'

const { t } = useLocale()

const props = withDefaults(
  defineProps<{
    bot: Bot
    workspace?: Workspace | null
    enabled?: boolean
    locked?: boolean
    opening?: boolean
    error?: string
  }>(),
  {
    workspace: null,
    enabled: false,
    locked: false,
    opening: false,
    error: '',
  },
)

export type ScreenEntry = Task | { saved_revision: string } | null

const emit = defineEmits<{
  task: [task: Task]
  takeover: [entry: ScreenEntry]
  release: [entry: ScreenEntry]
  restore: [candidates: WorkspaceRestore]
}>()

const image = ref('')
const visible = ref(typeof document !== 'undefined' ? !document.hidden : true)

const task = computed(() => props.workspace?.task)
const pages = computed(() => props.workspace?.pages ?? [])
const hasHostDesktop = computed(() => pages.value.some((p) => p.host_desktop))
const hasWebPages = computed(() => pages.value.some((p) => !p.host_desktop))
const hostDesktopOnly = computed(() => hasHostDesktop.value && !hasWebPages.value)
const selectedHostDesktop = computed(() =>
  pages.value.some((p) => p.id === props.workspace?.selected_page && p.host_desktop),
)
const live = computed(
  () => props.workspace?.saved_revision === LIVE_WORKSPACE_REVISION,
)
const entry = computed<ScreenEntry>(() =>
  task.value ?? (live.value ? { saved_revision: LIVE_WORKSPACE_REVISION } : null),
)

const status = computed(() => {
  if (live.value) return props.workspace?.can_release ? t('workspace.screenManual') : t('workspace.browserOpen')
  if (task.value?.state === 'manual') return t('workspace.screenManual')
  if (task.value?.state === 'pausing') return t('workspace.handingControl')
  if (task.value?.state === 'waiting_user') {
    return props.workspace?.can_takeover ? t('state.waiting_user') : t('workspace.waitingReply')
  }
  if (task.value) return t('state.running')
  return t('state.idle')
})

const takeoverLabel = computed(() => {
  if (props.opening) return t('workspace.connecting')
  if (props.locked) return t('common.processing')
  if (live.value) return t('chat.takeoverBrowser')
  const target = hostDesktopOnly.value
    ? t('workspace.takeoverTargetDesktop')
    : hasWebPages.value
      ? t('workspace.takeoverTargetBrowser')
      : t('common.bot')
  return task.value?.state === 'manual'
    ? t('workspace.reTakeover', { target: target === t('common.bot') ? ` ${target}` : target })
    : t('workspace.takeoverTarget', { target: target === t('common.bot') ? ` ${target}` : target })
})

const syncVisibility = (): void => {
  visible.value = !document.hidden
}

let request: AbortController | undefined
let timer: ReturnType<typeof setTimeout> | undefined
let generation = 0

function inspectable(current?: Task): current is Task {
  return Boolean(current && ['running', 'waiting_user'].includes(current.state))
}

function replaceImage(url = ''): void {
  if (image.value) URL.revokeObjectURL(image.value)
  image.value = url
}

function stop(): void {
  generation += 1
  clearTimeout(timer)
  timer = undefined
  request?.abort()
  replaceImage()
}

watch(
  [
    () => Boolean(props.enabled && visible.value),
    () => task.value?.id,
    () => task.value?.state,
    () => props.workspace?.selected_page,
  ],
  ([active, id, , page]) => {
    stop()
    if (!active || !id || !page || !inspectable(task.value)) return
    const marker = generation

    async function capture(): Promise<void> {
      request = new AbortController()
      try {
        const res = await fetch(`/api/tasks/${id}/screen`, {
          signal: request.signal,
        })
        if (
          res.status === 200 &&
          res.headers.get('Content-Type')?.startsWith('image/jpeg')
        ) {
          const data = await res.blob()
          if (marker === generation) replaceImage(URL.createObjectURL(data))
        }
      } catch {
        // Transient busy state; the control action is still available.
      }
      if (marker === generation) {
        timer = setTimeout(() => {
          void capture()
        }, 2000)
      }
    }

    void capture()
  },
  { immediate: true },
)

onMounted(() => {
  if (typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', syncVisibility)
  }
})

onBeforeUnmount(() => {
  if (typeof document !== 'undefined') {
    document.removeEventListener('visibilitychange', syncVisibility)
  }
  stop()
})
</script>

<template>
  <section class="bot-screen" :aria-label="t('workspace.ariaLabel', { name: bot.name })">
    <section v-if="workspace?.restore_candidates" class="panel">
      <strong>{{ t('workspace.restoreTitle') }}</strong>
      <p class="muted small">
        {{ t('workspace.restoreSummary', { origins: workspace.restore_candidates.origins?.length || 0, omitted: workspace.restore_candidates.omitted }) }}
      </p>
      <ul>
        <li v-for="(url, i) in workspace.restore_candidates.origins" :key="i">
          {{ url }}
        </li>
      </ul>
      <button
        v-if="workspace.restore_candidates.origins?.length"
        type="button"
        class="workspace-restore-btn"
        :disabled="locked || !!task"
        @click="emit('restore', workspace.restore_candidates)"
      >
        {{ t('workspace.reopenTabs') }}
      </button>
    </section>

    <div class="screen-layout">
      <header class="section-header screen-status">
        <h2>{{ hasHostDesktop ? (hasWebPages ? t('workspace.titleMixed') : t('workspace.titleDesktop')) : t('workspace.titleBrowser') }}</h2>
        <span v-if="workspace" class="badge" :data-state="task?.state || 'idle'">
          {{ status }}
        </span>
      </header>

      <div v-if="pages.length" class="screen-preview">
        <header class="screen-address">
          <Icon :name="selectedHostDesktop ? 'screen' : 'globe'" :size="14" />
          <span>{{ pages.find((p) => p.id === workspace?.selected_page)?.url || pages[0]?.title || t('workspace.titleBrowser') }}</span>
        </header>
        <div class="screen-tile">
          <img v-if="image" :src="image" :alt="t('workspace.readonlyPreviewAlt')">
          <p v-else class="muted small">
            <Icon name="screen" :size="20" />
            {{
              live
                ? t('workspace.visibleAfterTakeover')
                : task?.state === 'manual'
                  ? t('workspace.visibleOnTakeover')
                  : t('workspace.noPreview')
            }}
          </p>
        </div>
      </div>
      <div v-else class="workspace-placeholder">
        <Icon name="screen" :size="26" />
        <strong>{{ workspace ? t('workspace.noControllableScreen') : t('workspace.syncingScreen') }}</strong>
      </div>

      <div
        v-if="workspace?.can_takeover || opening || workspace?.can_release || task"
        class="workspace-actions"
      >
        <button
          v-if="workspace?.can_takeover || opening"
          class="accent"
          :disabled="locked"
          type="button"
          @click="emit('takeover', entry)"
        >
          <Icon name="hand" :size="14" />
          {{ takeoverLabel }}
        </button>
        <button
          v-if="workspace?.can_release"
          :disabled="locked"
          type="button"
          @click="emit('release', entry)"
        >
          {{ t('task.releaseToBot') }}
        </button>
        <button
          v-if="task"
          class="text-button screen-task-link"
          :disabled="locked"
          type="button"
          @click="emit('task', task)"
        >
          <Icon name="arrowRight" :size="12" /> {{ t('workspace.currentTask') }}
        </button>
      </div>

      <aside v-if="pages.length" class="screen-pages" :aria-label="t('workspace.controllablePagesAria')">
        <h3>{{ hostDesktopOnly ? t('workspace.titleDesktop') : t('workspace.browserTabs') }}</h3>
        <ul class="workspace-pages">
          <li
            v-for="p in pages"
            :key="p.id"
            :title="p.url || p.title"
            :class="{ 'current-page': p.id === workspace?.selected_page }"
            :aria-current="p.id === workspace?.selected_page ? 'true' : undefined"
          >
            <Icon :name="p.host_desktop ? 'screen' : 'globe'" :size="15" />
            <span>
              <strong>{{ p.title || p.url }}</strong>
              <small v-if="p.url && p.title" class="muted">{{ p.url }}</small>
            </span>
            <i v-if="p.id === workspace?.selected_page" class="current-page-dot" aria-hidden="true" />
          </li>
        </ul>
      </aside>

      <footer
        v-if="image && pages.some((p) => p.id === workspace?.selected_page && p.host_desktop)"
        class="workspace-actions"
      >
        <a
          class="save-preview text-button"
          :href="image"
          download="botora-host-screen.jpg"
        >
          {{ t('workspace.savePreviewScreenshot') }}
        </a>
      </footer>
    </div>

    <p v-if="error" role="alert" class="error small workspace-empty">{{ error }}</p>
  </section>
</template>
