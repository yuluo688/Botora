<script setup lang="ts">
import BotAvatar from '@/components/bot/BotAvatar.vue'
import Icon from '@/components/common/Icon.vue'
import type { ComponentPublicInstance, UnwrapNestedRefs } from 'vue'
import type { useBrowserControl } from '@/composables/useBrowserControl'
import type { Bot, SessionInfo, TaskDetail } from '@/types'
import LessonPanel from './LessonPanel.vue'
import WebsiteDialog from './WebsiteDialog.vue'

export type ReactiveBrowserControl = UnwrapNestedRefs<
  ReturnType<typeof useBrowserControl>
>

const props = defineProps<{
  control: ReactiveBrowserControl
  task: TaskDetail | null
  bot?: Bot | null
  session: SessionInfo
  isNarrow: boolean
}>()

const emit = defineEmits<{
  refresh: []
  back: []
}>()

function bindSurface(el: Element | ComponentPublicInstance | null): void {
  props.control.canvas = el instanceof HTMLCanvasElement ? el : null
  props.control.video = el instanceof HTMLVideoElement ? el : null
}

function bindImeInput(el: Element | ComponentPublicInstance | null): void {
  props.control.imeInput = el instanceof HTMLTextAreaElement ? el : null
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

function toggleCredentialCard(): void {
  props.control.credentialCard = !props.control.credentialCard
  props.control.credentialUser = ''
  props.control.credentialPassword = ''
}
</script>

<template>
  <div class="viewer">
    <div class="view-head">
      <div class="view-head-main">
        <button
          v-if="!isNarrow && (control.publicFrame || control.interactiveWeb || control.hostDesktop)"
          class="browser-layout-toggle viewer-back"
          type="button"
          :aria-pressed="control.wideViewer"
          @click="control.cancelGesture(); control.wideViewer ? emit('back') : control.wideViewer = true"
        >
          <Icon :name="control.wideViewer ? 'left' : 'external'" :size="16" />
          {{ control.wideViewer ? '返回对话' : control.hostDesktop ? '全屏桌面' : '全屏浏览器' }}
        </button>
        <button v-else class="viewer-back" type="button" aria-label="返回对话" @click="emit('back')">
          <Icon name="left" :size="16" />
        </button>
        <div class="viewer-identity">
          <BotAvatar v-if="bot" :id="bot.id" :appearance="bot.appearance" static />
          <span>{{ isNarrow ? (control.hostDesktop ? '电脑桌面' : '浏览器') : bot?.name || (control.hostDesktop ? '电脑桌面' : '浏览器') }}</span>
        </div>
        <strong class="viewer-control-state" role="status">
          {{
            control.controllable && (control.hostDesktop || control.interactiveWeb)
              ? '人工控制'
              : control.controllable && task?.kind === 'lesson'
                ? '公开浏览示教'
                : control.controlState
          }}
          <span v-if="control.controllable && (control.hostDesktop || control.interactiveWeb)" class="sr-only">由你控制 · Bot 已暂停</span>
        </strong>
        <span
          v-if="control.hostDesktop"
          class="host-security-badge"
          title="宿主机桌面画面"
        >
          <Icon name="screen" :size="11" />
          <span>宿主机桌面<span v-if="control.hasFrame && !control.desktopVideo"> · 兼容画面</span></span>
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
          v-if="control.socketActive"
          type="button"
          class="viewer-tool viewer-tool-text"
          :aria-expanded="control.textControls"
          @click="
            control.textControls = !control.textControls;
            control.moreControls = false;
            if (control.credentialCard) toggleCredentialCard()
          "
        >
          <Icon name="keyboard" :size="14" />
          输入文字
        </button>
        <button
          v-if="control.socketActive"
          class="text-button viewer-tool viewer-tool-more"
          type="button"
          :aria-expanded="control.moreControls"
          @click="
            control.moreControls = !control.moreControls;
            control.textControls = false;
            if (control.credentialCard) toggleCredentialCard()
          "
        >
          <Icon name="more" :size="14" />
          更多
        </button>
        <slot name="actions" />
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
          <Icon :name="p.host_desktop ? 'screen' : 'globe'" :size="12" />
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
        <Icon :name="control.address.startsWith('https://') ? 'lock' : 'globe'" :size="15" />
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

    <p v-if="control.interactiveWeb && control.moreControls" class="muted small workspace-address">
      当前站点：<strong>{{ control.browserHost || '未打开 HTTPS 页面' }}</strong>。{{
        control.currentPage?.shared_browser
          ? '你与 Bot 操作同一页面；交还后 Bot 可使用此浏览器的登录状态。请勿在对话中发送密码。'
          : '登录、表单和浏览状态不会随交还传给 Bot。'
      }}
    </p>

    <div
      v-if="control.interactiveWeb && !control.loginRead && control.credentialCard"
      class="credential-card panel"
    >
      <header>
        <h2><Icon name="lock" :size="16" /> 网页账号或密码</h2>
        <button type="button" class="icon-button" aria-label="关闭账号密码输入" @click="toggleCredentialCard">
          <Icon name="close" :size="15" />
        </button>
      </header>
      <p class="muted small">
        在可信网页中选中输入框后发送。网页可读取输入内容，交还后 Bot 可能看到页面或登录状态。账号密码不会写入对话。
      </p>
      <label for="control-username">账号</label>
      <div class="input-row">
        <input
          id="control-username"
          v-model="control.credentialUser"
          autocomplete="off"
          placeholder="输入账号"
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
      <label for="control-password">密码</label>
      <div class="input-row">
        <input
          id="control-password"
          v-model="control.credentialPassword"
          type="password"
          autocomplete="off"
          placeholder="输入密码"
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
    </div>
    <p
      v-else-if="control.currentPage?.url && !control.interactiveWeb"
      class="muted small workspace-address"
      :title="control.currentPage.url"
    >
      {{ control.currentPage.url }}
    </p>

    <p v-if="task?.kind === 'profile'" class="viewer-note">
      人工登录 · {{ task.site === session.browser_login_url ? session.browser_login_url : '旧版站点' }}。确认站点后再输入，勿把凭据发到对话。
    </p>
    <p v-if="control.loginRead" class="viewer-note">
      原页面限制了访问，登录不一定能解决。若站点允许，请在
      {{ session.browser_login_url || '下方网页' }}
      正常登录，不用自己找正文或复制；若遇到验证码或其他限制，请停止，不要绕过。授权后，只把下方目标的指定可见正文发给当前模型；不发送密码、Cookie 或画面。取消任务会停止尚未完成的读取，不能撤回已发送的内容。
    </p>
    <p v-if="control.loginRead" class="viewer-note">
      授权读取：<strong>{{ control.loginRead }}</strong>
    </p>
    <p v-if="control.switchingPage" role="status" class="muted small">正在切换页面…</p>

    <div class="screen">
      <section v-if="!control.socketActive && control.controlHint" class="viewer-reconnect-card panel">
        <h2><Icon name="refresh" :size="17" /> 接管连接中断</h2>
        <p class="muted">{{ control.controlHint }}</p>
        <div>
          <button type="button" :disabled="control.locking" @click="control.closeViewer()">
            返回工作区
          </button>
          <button class="accent reconnect-button" type="button" @click="control.connect()">重连</button>
        </div>
      </section>
      <p v-else-if="!control.hasFrame && !control.switchingPage" class="muted">等待画面…</p>
      <textarea
        v-if="control.hasFrame && !control.switchingPage && (control.interactiveWeb || control.hostDesktop) && !control.isReadOnly(task)"
        :ref="bindImeInput"
        class="viewer-ime-input"
        :style="control.imeStyle"
        aria-hidden="true"
        tabindex="-1"
        autocomplete="off"
        autocapitalize="off"
        spellcheck="false"
        @keydown="control.handleImeKeydown"
        @compositionstart="control.handleImeCompositionStart"
        @compositionend="control.handleImeCompositionEnd"
        @input="control.handleImeInput"
      />
      <component
        :is="control.desktopVideo ? 'video' : 'canvas'"
        v-show="(control.hasFrame || control.desktopVideo) && !control.switchingPage"
        :ref="bindSurface"
        :class="{ 'viewer-video': control.desktopVideo }"
        :autoplay="control.desktopVideo || undefined"
        :playsinline="control.desktopVideo || undefined"
        :muted="control.desktopVideo || undefined"
        :width="control.desktopVideo ? 960 : 520"
        :height="control.desktopVideo ? 540 : 760"
        aria-label="当前接管画面"
        :tabindex="control.interactiveWeb || control.hostDesktop ? 0 : undefined"
        @loadeddata="control.desktopPlaybackReady"
        @playing="control.desktopPlaybackReady"
        @resize="control.desktopPlaybackReady"
        @keydown="control.sendKey"
        @pointerdown.prevent="control.down"
        @pointermove.prevent="control.move"
        @pointerup.prevent="control.up"
        @pointercancel="control.cancelGesture"
        @lostpointercapture="control.cancelGesture"
        @contextmenu="control.hostDesktop && $event.preventDefault()"
        @wheel.prevent="control.wheel"
      />
    </div>

    <WebsiteDialog
      v-if="control.interactiveWeb && control.webState?.dialog"
      v-model="control.dialogText"
      :kind="control.webState.dialog"
      :host="control.browserHost"
      :message="control.webState.message || ''"
      :is-narrow="isNarrow"
      @accept="control.send('dialog_accept', { text: $event })"
      @dismiss="control.send('dialog_dismiss')"
    />

    <p v-if="control.socketActive && control.controlHint" role="status" class="error hint">{{ control.controlHint }}</p>

    <LessonPanel
      v-if="task && (task.can_teach || task.lesson)"
      :task="task"
      :connected="control.controllable"
      :token="control.controlToken"
      @recording="handleRecording"
      @refresh="emit('refresh')"
    />

    <div
      v-if="control.socketActive && (control.moreControls || (control.textControls && !control.isReadOnly(task)))"
      class="controls viewer-tool-panel"
    >
      <header>
        <h2>
          <Icon :name="control.moreControls ? 'more' : 'keyboard'" :size="15" />
          {{ control.moreControls ? '更多控制' : '输入文字' }}
        </h2>
        <button
          class="icon-button"
          type="button"
          aria-label="关闭工具面板"
          @click="control.moreControls = false; control.textControls = false"
        >
          <Icon name="close" :size="15" />
        </button>
      </header>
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
        <button class="accent" :disabled="!control.controllable || !control.typed || !!control.webState?.dialog">
          发送文字
        </button>
      </form>
      <div v-if="control.moreControls" class="control-row">
        <button
          v-if="
            (control.publicFrame || control.interactiveWeb || control.hostDesktop) &&
            control.controllable &&
            !control.switchingPage
          "
          type="button"
          class="save-frame"
          @click="control.saveFrame()"
        >
          <Icon name="download" :size="14" /> 保存截图
        </button>
        <button
          v-if="!control.isReadOnly(task) && (control.hostDesktop || !control.interactiveWeb || !isNarrow)"
          type="button"
          :aria-pressed="control.scrolling"
          @click="control.scrolling = !control.scrolling; control.cancelGesture()"
        >
          {{ control.scrolling ? '手势：滚动' : '手势：点击 / 拖动' }}
        </button>
        <button
          v-if="!control.isReadOnly(task)"
          type="button"
          :disabled="!control.controllable || !!control.webState?.dialog"
          @click="control.send('enter')"
        >
          <Icon name="keyboard" :size="14" /> 回车
        </button>
        <button
          v-if="
            !control.isReadOnly(task) &&
            (control.interactiveWeb ||
              control.hostDesktop ||
              control.loginRead ||
              ['desktop', 'profile'].includes(task?.kind ?? ''))
          "
          type="button"
          :disabled="!control.controllable || !!control.webState?.dialog"
          @click="control.send('backspace')"
        >
          <Icon name="left" :size="14" /> 退格
        </button>
        <button
          v-if="control.interactiveWeb && !control.loginRead && !control.credentialCard"
          type="button"
          @click="control.moreControls = false; toggleCredentialCard()"
        >
          <Icon name="lock" :size="14" /> 输入账号或密码
        </button>
        <template v-if="control.hostDesktop">
          <template v-if="control.hostOS === 'darwin'">
            <button
              type="button"
              :disabled="!control.controllable || control.teaching"
              @click="control.moreControls = false; control.send('key', { key: 'Cmd' })"
            >
              <Icon name="keyboard" :size="14" /> 发送 Cmd 键
            </button>
            <button
              type="button"
              :disabled="!control.controllable || control.teaching"
              @click="control.moreControls = false; control.send('key', { key: 'Cmd+Tab' })"
            >
              <Icon name="keyboard" :size="14" /> 切换应用 (Cmd+Tab)
            </button>
            <button
              type="button"
              :disabled="!control.controllable || control.teaching"
              @click="control.moreControls = false; control.send('key', { key: 'Cmd+Space' })"
            >
              <Icon name="search" :size="14" /> 聚焦搜索 (Cmd+Space)
            </button>
          </template>
          <template v-else>
            <button
              type="button"
              :disabled="!control.controllable || control.teaching"
              @click="control.moreControls = false; control.send('key', { key: 'Win' })"
            >
              <Icon name="keyboard" :size="14" /> 发送 Win 键
            </button>
            <button
              type="button"
              :disabled="!control.controllable || control.teaching"
              @click="control.moreControls = false; control.send('key', { key: 'Alt+Tab' })"
            >
              <Icon name="keyboard" :size="14" /> 切换窗口 (Alt+Tab)
            </button>
          </template>
          <button
            type="button"
            :disabled="!control.controllable || control.teaching"
            @click="control.moreControls = false; control.send('key', { key: 'Escape' })"
          >
            <Icon name="keyboard" :size="14" /> 发送 Esc
          </button>
          <button
            type="button"
            :disabled="!control.controllable || control.teaching"
            @click="control.moreControls = false; control.send('key', { key: 'Tab' })"
          >
            <Icon name="keyboard" :size="14" /> 发送 Tab
          </button>
          <button
            type="button"
            :disabled="!control.controllable || control.teaching"
            @click="control.moreControls = false; control.send('key', { key: control.hostOS === 'darwin' ? 'Cmd+c' : 'Ctrl+c' })"
          >
            <Icon name="copy" :size="14" /> {{ control.hostOS === 'darwin' ? '复制 (Cmd+C)' : '复制 (Ctrl+C)' }}
          </button>
          <button
            type="button"
            :disabled="!control.controllable || control.teaching"
            @click="control.moreControls = false; control.send('key', { key: control.hostOS === 'darwin' ? 'Cmd+v' : 'Ctrl+v' })"
          >
            <Icon name="edit" :size="14" /> {{ control.hostOS === 'darwin' ? '粘贴 (Cmd+V)' : '粘贴 (Ctrl+V)' }}
          </button>
        </template>
      </div>
    </div>
  </div>
</template>
