<script setup lang="ts">
import Icon from '@/components/common/Icon.vue'
import type { ComponentPublicInstance, UnwrapNestedRefs } from 'vue'
import type { useBrowserControl } from '@/composables/useBrowserControl'
import type { SessionInfo, TaskDetail } from '@/types'
import LessonPanel from './LessonPanel.vue'

export type ReactiveBrowserControl = UnwrapNestedRefs<
  ReturnType<typeof useBrowserControl>
>

const props = defineProps<{
  control: ReactiveBrowserControl
  task: TaskDetail | null
  session: SessionInfo
  isNarrow: boolean
}>()

const emit = defineEmits<{
  refresh: []
}>()

function bindCanvas(el: Element | ComponentPublicInstance | null): void {
  props.control.canvas = el instanceof HTMLCanvasElement ? el : null
}

function preventImeEnter(event: KeyboardEvent): void {
  if (event.isComposing || event.keyCode === 229) {
    event.preventDefault()
  }
}

function handleRecording(value: boolean): void {
  props.control.cancelGesture()
  props.control.teaching = value
}
</script>

<template>
  <div class="viewer">
    <div class="view-head">
      <div class="view-head-main">
        <button
          v-if="(control.publicFrame || control.interactiveWeb || control.hostDesktop) && !isNarrow"
          class="text-button browser-layout-toggle"
          type="button"
          :aria-pressed="control.wideViewer"
          @click="control.cancelGesture(); control.wideViewer = !control.wideViewer"
        >
          <Icon :name="control.wideViewer ? 'chat' : 'external'" :size="14" />
          {{
            control.wideViewer
              ? '返回对话'
              : control.hostDesktop
                ? '全屏桌面'
                : '全屏浏览器'
          }}
        </button>
        <strong role="status">
          {{
            control.controllable && control.hostDesktop
              ? '由你控制电脑桌面 · Bot 已暂停'
              : control.controllable && control.interactiveWeb
                ? '由你控制 · Bot 已暂停'
                : control.controllable && task?.kind === 'lesson'
                  ? '公开浏览示教'
                  : control.controlState
          }}
        </strong>
        <span
          v-if="control.hostDesktop"
          class="host-security-badge"
          title="宿主机桌面画面"
        >
          <Icon name="screen" :size="11" />
          <span>宿主机桌面</span>
        </span>
        <span
          v-else-if="control.interactiveWeb || control.currentPage?.url"
          class="host-security-badge"
          :data-https="(control.currentPage?.url || '').startsWith('https://')"
          :title="control.currentPage?.url || control.browserHost"
        >
          <Icon :name="(control.currentPage?.url || '').startsWith('https://') ? 'lock' : 'globe'" :size="11" />
          <span>{{ control.browserHost || '未打开网页' }}</span>
        </span>
      </div>
      <div class="view-head-actions">
        <button
          type="button"
          class="text-button"
          :aria-expanded="control.textControls"
          @click="control.textControls = !control.textControls"
        >
          <Icon name="keyboard" :size="14" />
          输入文字
        </button>
        <button
          class="text-button"
          type="button"
          :aria-expanded="control.moreControls"
          @click="control.moreControls = !control.moreControls"
        >
          <Icon name="more" :size="14" />
          更多
        </button>
        <template v-if="!control.socketActive">
          <button class="reconnect-button" type="button" @click="control.connect()">
            重连
          </button>
          <button
            type="button"
            class="text-button"
            :disabled="control.locking"
            @click="control.closeViewer()"
          >
            返回工作区
          </button>
        </template>
      </div>
    </div>

    <nav v-if="control.pages.length" class="workspace-tabs" aria-label="切换接管页面">
      <span v-for="p in control.pages" :key="p.id">
        <button
          type="button"
          :title="p.url || p.title"
          :aria-pressed="p.id === control.pageID"
          :disabled="!control.controllable || control.teaching || control.locking"
          @click="control.switchPage(p.id)"
        >
          <Icon name="globe" :size="12" />
          {{ p.title || p.url }}
        </button>
        <button
          v-if="p.shared_browser"
          type="button"
          :aria-label="`关闭标签 ${p.title || '浏览器页面'}`"
          :disabled="
            control.pages.length <= 1 ||
            !control.controllable ||
            control.teaching ||
            control.locking
          "
          @click="control.closePage(p)"
        >
          <Icon name="close" :size="11" />
        </button>
      </span>
    </nav>

    <form
      v-if="control.interactiveWeb"
      class="browser-toolbar"
      @submit.prevent="control.navigateWeb()"
    >
      <div class="browser-buttons">
        <button
          type="button"
          title="后退"
          aria-label="后退"
          :disabled="!control.controllable || !!control.webState?.dialog"
          @click="control.send('back')"
        >
          <Icon name="left" :size="12" />
        </button>
        <button
          type="button"
          title="前进"
          aria-label="前进"
          :disabled="!control.controllable || !!control.webState?.dialog"
          @click="control.send('forward')"
        >
          <Icon name="chevron" :size="12" />
        </button>
        <button
          type="button"
          title="刷新"
          aria-label="刷新"
          :disabled="!control.controllable || !!control.webState?.dialog"
          @click="control.send('reload')"
        >
          <Icon name="refresh" :size="12" />
        </button>
      </div>
      <div class="browser-address">
        <input
          v-model="control.address"
          aria-label="浏览器地址"
          inputmode="url"
          autocomplete="off"
          spellcheck="false"
          maxlength="2048"
          :disabled="!control.controllable || !!control.webState?.dialog"
          placeholder="https://"
        >
        <button :disabled="!control.controllable || !!control.webState?.dialog">打开</button>
      </div>
    </form>

    <p v-if="control.interactiveWeb" class="muted small workspace-address">
      当前站点：<strong>{{ control.browserHost || '未打开 HTTPS 页面' }}</strong>。{{
        control.currentPage?.shared_browser
          ? '你与 Bot 操作同一页面；交还后 Bot 可使用此浏览器的登录状态。请勿在对话中发送密码。'
          : '登录、表单和浏览状态不会随交还传给 Bot。'
      }}
    </p>

    <div
      v-if="
        control.interactiveWeb &&
        !control.loginRead &&
        (control.moreControls || control.credentialCard)
      "
      class="credential-card panel"
    >
      <button
        type="button"
        class="text-button"
        :aria-expanded="control.credentialCard"
        @click="
          control.credentialCard = !control.credentialCard;
          control.credentialUser = '';
          control.credentialPassword = ''
        "
      >
        {{ control.credentialCard ? '收起账号密码输入' : '输入账号或密码' }}
      </button>
      <template v-if="control.credentialCard">
        <p class="muted small">
          先在下方画面中点选网页输入框，再发送对应内容。请确认当前站点可信；不会写入聊天记录，但网页可读取输入内容，交还后 Bot 也可能看到页面或登录状态。
        </p>
        <div class="input-row">
          <label class="sr-only" for="control-username">账号</label>
          <input
            id="control-username"
            v-model="control.credentialUser"
            autocomplete="off"
            placeholder="账号"
            maxlength="160"
          >
          <button
            type="button"
            :disabled="!control.controllable || !control.credentialUser || !!control.webState?.dialog"
            @click="control.sendCredential('user')"
          >
            发送账号
          </button>
        </div>
        <div class="input-row">
          <label class="sr-only" for="control-password">密码</label>
          <input
            id="control-password"
            v-model="control.credentialPassword"
            type="password"
            autocomplete="off"
            placeholder="密码"
            maxlength="160"
          >
          <button
            type="button"
            :disabled="!control.controllable || !control.credentialPassword || !!control.webState?.dialog"
            @click="control.sendCredential('password')"
          >
            发送密码
          </button>
        </div>
      </template>
    </div>
    <p
      v-else-if="control.currentPage?.url"
      class="muted small workspace-address"
      :title="control.currentPage.url"
    >
      {{ control.currentPage.url }}
    </p>

    <p v-if="task?.kind === 'profile'" class="muted small workspace-address">
      人工登录 · {{ task.site === session.browser_login_url ? session.browser_login_url : '旧版站点' }}。确认站点后再输入，勿把凭据发到对话。
    </p>
    <p v-if="control.loginRead" class="muted small workspace-address">
      原页面限制了访问，登录不一定能解决。若站点允许，请在
      {{ session.browser_login_url || '下方网页' }}
      正常登录，不用自己找正文或复制；若遇到验证码或其他限制，请停止，不要绕过。授权后，只把下方目标的指定可见正文发给当前模型；不发送密码、Cookie 或画面。取消任务会停止尚未完成的读取，不能撤回已发送的内容。
    </p>
    <p v-if="control.loginRead" class="muted small workspace-address">
      授权读取：<strong>{{ control.loginRead }}</strong>
    </p>
    <p v-if="control.switchingPage" role="status" class="muted small">正在切换页面…</p>

    <div class="screen">
      <p v-if="!control.hasFrame && !control.switchingPage" class="muted">等待画面…</p>
      <canvas
        v-show="control.hasFrame && !control.switchingPage"
        :ref="bindCanvas"
        width="520"
        height="760"
        aria-label="当前接管画面"
        :tabindex="control.interactiveWeb || control.hostDesktop ? 0 : undefined"
        @keydown="control.sendKey"
        @pointerdown.prevent="control.down"
        @pointermove.prevent="control.move"
        @pointerup.prevent="control.up"
        @pointercancel="control.cancelGesture"
        @lostpointercapture="control.cancelGesture"
        @wheel.prevent="control.wheel"
      />
    </div>

    <form
      v-if="control.interactiveWeb && control.webState?.dialog"
      class="browser-dialog panel"
      @submit.prevent="control.send('dialog_accept', { text: control.dialogText })"
    >
      <strong>网页提示 · {{ control.browserHost || '当前页面' }}</strong>
      <p>{{ control.webState.message }}</p>
      <input
        v-if="control.webState.dialog === 'prompt'"
        v-model="control.dialogText"
        aria-label="网页提示的输入"
        maxlength="160"
        autocomplete="off"
      >
      <div class="control-row">
        <button
          v-if="control.webState.dialog !== 'alert'"
          type="button"
          @click="control.send('dialog_dismiss')"
        >
          取消
        </button>
        <button class="accent">确定</button>
      </div>
    </form>

    <p v-if="control.controlHint" role="status" class="error hint">{{ control.controlHint }}</p>

    <LessonPanel
      v-if="task && (task.can_teach || task.lesson)"
      :task="task"
      :connected="control.controllable"
      :token="control.controlToken"
      @recording="handleRecording"
      @refresh="emit('refresh')"
    />

    <div class="controls">
      <button
        v-if="
          control.moreControls &&
          (control.publicFrame || control.interactiveWeb || control.hostDesktop) &&
          control.controllable &&
          !control.switchingPage
        "
        type="button"
        class="save-frame"
        @click="control.saveFrame()"
      >
        保存截图
      </button>
      <form
        v-if="control.textControls && !control.isReadOnly(task)"
        class="input-row"
        @submit.prevent="control.sendText()"
        @keydown.enter="preventImeEnter"
      >
        <input
          v-model="control.typed"
          :type="control.loginRead || task?.kind === 'profile' ? 'password' : 'text'"
          aria-label="发送到页面的文字"
          placeholder="点选页面输入框后在此输入"
          autocomplete="off"
          maxlength="160"
        >
        <button :disabled="!control.controllable || !control.typed || !!control.webState?.dialog">
          发送文字
        </button>
      </form>
      <div v-if="control.moreControls && !control.isReadOnly(task)" class="control-row">
        <button
          v-if="(!control.interactiveWeb && !control.hostDesktop) || !isNarrow"
          type="button"
          :aria-pressed="control.scrolling"
          @click="control.scrolling = !control.scrolling; control.cancelGesture()"
        >
          {{ control.scrolling ? '手势：滚动' : '手势：点击 / 拖动' }}
        </button>
        <button
          type="button"
          :disabled="!control.controllable || !!control.webState?.dialog"
          @click="control.send('enter')"
        >
          回车
        </button>
        <button
          v-if="
            control.interactiveWeb ||
            control.hostDesktop ||
            control.loginRead ||
            ['desktop', 'profile'].includes(task?.kind ?? '')
          "
          type="button"
          :disabled="!control.controllable || !!control.webState?.dialog"
          @click="control.send('backspace')"
        >
          退格
        </button>
      </div>
    </div>
  </div>
</template>
