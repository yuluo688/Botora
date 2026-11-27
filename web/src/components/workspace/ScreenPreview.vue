<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { LIVE_WORKSPACE_REVISION } from '@/constants/taskStates'
import { releaseButtonLabel } from '@/utils/format'
import type { Bot, Task, Workspace, WorkspaceRestore } from '@/types'

const props = withDefaults(
  defineProps<{
    bot: Bot
    workspace?: Workspace | null
    enabled?: boolean
    locked?: boolean
    opening?: boolean
    error?: string
    loginUrl?: string
  }>(),
  {
    workspace: null,
    enabled: false,
    locked: false,
    opening: false,
    error: '',
    loginUrl: '',
  },
)

export type ScreenEntry = Task | { saved_revision: string } | null

const emit = defineEmits<{
  task: [task: Task]
  takeover: [entry: ScreenEntry]
  release: [entry: ScreenEntry]
  clear: [entry: ScreenEntry]
  login: []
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
const saved = computed<{ saved_revision: string } | null>(() =>
  props.workspace?.saved_revision
    ? { saved_revision: props.workspace.saved_revision }
    : null,
)
const live = computed(
  () => props.workspace?.saved_revision === LIVE_WORKSPACE_REVISION,
)
const entry = computed<ScreenEntry>(() => task.value ?? saved.value)

const savedStatus: Record<string, string> = {
  saved: '页面已保存',
  opening: '正在重新核对',
  manual: '复查中',
  closing: '正在结束复查',
}

const status = computed(() => {
  if (live.value) return props.workspace?.can_release ? '人工控制' : '浏览器已打开'
  if (task.value?.state === 'manual') return '人工控制'
  if (task.value?.state === 'pausing') return '正在移交控制权'
  if (task.value?.state === 'waiting_user') {
    return props.workspace?.can_takeover ? '等待人工' : '等待回复'
  }
  if (task.value) return '运行中'
  return savedStatus[props.workspace?.saved_state ?? ''] || '空闲'
})

const takeoverLabel = computed(() => {
  if (props.opening) return '正在连接…'
  if (props.locked) return '处理中…'
  if (live.value) return '接管浏览器'
  if (saved.value) return '接管已保存页面'
  if (props.workspace?.login_read_url) return '接管并登录'
  const target = hostDesktopOnly.value ? '桌面' : hasWebPages.value ? '浏览器' : 'Bot'
  return `${task.value?.state === 'manual' ? '重新' : ''}接管${target === 'Bot' ? ' Bot' : target}`
})

const syncVisibility = (): void => {
  visible.value = !document.hidden
}

let request: AbortController | undefined
let timer: ReturnType<typeof setTimeout> | undefined
let generation = 0

function inspectable(current?: Task): current is Task {
  return Boolean(
    current &&
      !props.workspace?.login_read_url &&
      ['running', 'waiting_user'].includes(current.state) &&
      !['profile', 'desktop'].includes(current.kind),
  )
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
    () => props.workspace?.login_read_url,
  ],
  ([active, id, , page]) => {
    stop()
    if (!active || !id || !page || !inspectable(task.value)) return
    const marker = generation

    async function capture(): Promise<void> {
      request = new AbortController()
      try {
        const res = await fetch(`/api/tasks/${id}/screen`, { signal: request.signal })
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
  <section class="bot-screen" :aria-label="`${bot.name}的工作区`">
    <section v-if="workspace?.restore_candidates" class="panel">
      <strong>上次浏览器的恢复候选</strong>
      <p class="muted small">
        可重新打开 {{ workspace.restore_candidates.origins?.length || 0 }} 个站点根地址；
        {{ workspace.restore_candidates.omitted }} 个其他页面未保存。重新打开会访问网站，表单、历史和实时状态不会恢复。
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
        重新打开这些标签
      </button>
    </section>

    <div class="screen-layout">
      <header class="section-header screen-status">
        <h2>{{ hasHostDesktop ? (hasWebPages ? '工作区画面' : '电脑桌面') : '浏览器画面' }}</h2>
        <span v-if="workspace" class="badge" :data-state="task?.state || 'idle'">
          {{ status }}
        </span>
      </header>

      <div v-if="pages.length" class="screen-preview">
        <header class="screen-address">
          <Icon :name="selectedHostDesktop ? 'screen' : 'globe'" :size="14" />
          <span>{{ pages.find((p) => p.id === workspace?.selected_page)?.url || pages[0]?.title || '浏览器画面' }}</span>
        </header>
        <div class="screen-tile">
          <img v-if="image" :src="image" alt="当前浏览器画面（只读预览）">
          <p v-else class="muted small">
            <Icon name="screen" :size="20" />
            {{
              live
                ? '接管后可见当前页面'
                : saved
                  ? '在 Bot 浏览器中重新打开并核对'
                  : workspace?.login_read_url ||
                      ['profile', 'desktop'].includes(task?.kind ?? '') ||
                      task?.state === 'manual'
                    ? '接管后可见'
                    : '暂无预览'
            }}
          </p>
        </div>
      </div>
      <div v-else class="workspace-placeholder">
        <Icon name="screen" :size="26" />
        <strong>{{ workspace ? '暂无可接管的画面' : '正在同步画面…' }}</strong>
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
          v-if="workspace?.can_release && !workspace?.login_read_url"
          :disabled="locked"
          type="button"
          @click="emit('release', entry)"
        >
          {{ live ? '交还 Bot' : saved ? '结束复查' : releaseButtonLabel(task) }}
        </button>
        <button
          v-if="task"
          class="text-button screen-task-link"
          :disabled="locked"
          type="button"
          @click="emit('task', task)"
        >
          <Icon name="arrowRight" :size="12" /> 当前任务
        </button>
      </div>

      <aside v-if="pages.length" class="screen-pages" aria-label="可控页面">
        <h3>{{ hostDesktopOnly ? '电脑桌面' : '浏览器标签页' }}</h3>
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
        v-if="
          workspace?.can_clear ||
          (image && pages.some((p) => p.id === workspace?.selected_page && (p.public_frame || p.host_desktop)))
        "
        class="workspace-actions"
      >
        <button
          v-if="workspace?.can_clear"
          class="text-button"
          :disabled="locked"
          type="button"
          @click="emit('clear', saved)"
        >
          清空已保存页面
        </button>
        <a
          v-if="image && pages.some((p) => p.id === workspace?.selected_page && (p.public_frame || p.host_desktop))"
          class="save-preview text-button"
          :href="image"
          :download="selectedHostDesktop ? 'bothub-host-screen.jpg' : 'bothub-public-page.jpg'"
        >
          保存预览截图
        </a>
      </footer>
    </div>

    <p v-if="error" role="alert" class="error small workspace-empty">{{ error }}</p>

    <p v-if="workspace?.login_read_url" class="muted small workspace-address">
      需要你正常登录；原任务仅可读取 {{ workspace.login_read_url }}。
    </p>
    <template
      v-if="
        loginUrl &&
        workspace &&
        !task &&
        !bot.queued &&
        !['opening', 'manual', 'closing'].includes(workspace.saved_state ?? '')
      "
    >
      <p class="muted small workspace-address">
        人工登录站点：{{ loginUrl }}。资料仅供此 Bot 的人工会话使用。
      </p>
      <button
        class="text-button workspace-login"
        :disabled="locked"
        type="button"
        @click="emit('login')"
      >
        打开登录会话
      </button>
    </template>
  </section>
</template>
