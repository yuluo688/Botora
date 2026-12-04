<script setup lang="ts">
import BotAvatar from '@/components/bot/BotAvatar.vue'
import Icon from '@/components/common/Icon.vue'
import type { ComponentPublicInstance, UnwrapNestedRefs } from 'vue'
import type { useBrowserControl } from '@/composables/useBrowserControl'
import { useLocale } from '@/composables/useLocale'
import type { Bot, SessionInfo, TaskDetail } from '@/types'
import WebsiteDialog from './WebsiteDialog.vue'

const { t } = useLocale()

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
          v-if="!isNarrow && (control.interactiveWeb || control.hostDesktop)"
          class="browser-layout-toggle viewer-back"
          type="button"
          :aria-pressed="control.wideViewer"
          @click="control.cancelGesture(); control.wideViewer ? emit('back') : control.wideViewer = true"
        >
          <Icon :name="control.wideViewer ? 'left' : 'external'" :size="16" />
          {{ control.wideViewer ? t('viewer.backToChat') : control.hostDesktop ? t('viewer.fullscreenDesktop') : t('viewer.fullscreenBrowser') }}
        </button>
        <button v-else class="viewer-back" type="button" :aria-label="t('viewer.backToChat')" @click="emit('back')">
          <Icon name="left" :size="16" />
        </button>
        <div class="viewer-identity">
          <BotAvatar v-if="bot" :id="bot.id" :appearance="bot.appearance" static />
          <span>{{ isNarrow ? (control.hostDesktop ? t('workspace.titleDesktop') : t('viewer.browser')) : bot?.name || (control.hostDesktop ? t('workspace.titleDesktop') : t('viewer.browser')) }}</span>
        </div>
        <strong class="viewer-control-state" role="status">
          {{
            control.controllable && (control.hostDesktop || control.interactiveWeb)
              ? t('workspace.screenManual')
              : control.controlState
          }}
          <span v-if="control.controllable && (control.hostDesktop || control.interactiveWeb)" class="sr-only">{{ t('viewer.inControlSr') }}</span>
        </strong>
        <span
          v-if="control.hostDesktop"
          class="host-security-badge"
          :title="t('viewer.hostDesktopTitle')"
        >
          <Icon name="screen" :size="11" />
          <span>{{ t('viewer.hostDesktopBadge') }}<span v-if="control.hasFrame && !control.desktopVideo"> · {{ t('viewer.compatStream') }}</span></span>
        </span>
        <span
          v-else-if="control.interactiveWeb || control.currentPage?.url"
          class="host-security-badge"
          :data-https="(control.currentPage?.url || '').startsWith('https://')"
          :title="control.currentPage?.url || control.browserHost"
        >
          <Icon :name="(control.currentPage?.url || '').startsWith('https://') ? 'lock' : 'globe'" :size="11" />
          <span>{{ control.browserHost || t('viewer.noPageOpen') }}</span>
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
          {{ t('viewer.inputText') }}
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
          {{ t('viewer.more') }}
        </button>
        <slot name="actions" />
      </div>
    </div>

    <nav v-if="control.pages.length" class="workspace-tabs" :aria-label="t('viewer.switchPageAria')">
      <span v-for="p in control.pages" :key="p.id">
        <button
          type="button"
          :title="p.url || p.title"
          :aria-pressed="p.id === control.pageID"
          :disabled="!control.controllable || control.locking"
          @click="control.switchPage(p.id)"
        >
          <Icon :name="p.host_desktop ? 'screen' : 'globe'" :size="12" />
          {{ p.title || p.url }}
        </button>
        <button
          v-if="p.shared_browser"
          type="button"
          :aria-label="t('viewer.closeTabAria', { title: p.title || t('browserControl.defaultPageTitle') })"
          :disabled="
            control.pages.length <= 1 ||
            !control.controllable ||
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
          :title="t('viewer.back')"
          :aria-label="t('viewer.back')"
          :disabled="!control.controllable || !!control.webState?.dialog"
          @click="control.send('back')"
        >
          <Icon name="left" :size="12" />
        </button>
        <button
          type="button"
          :title="t('viewer.forward')"
          :aria-label="t('viewer.forward')"
          :disabled="!control.controllable || !!control.webState?.dialog"
          @click="control.send('forward')"
        >
          <Icon name="chevron" :size="12" />
        </button>
        <button
          type="button"
          :title="t('viewer.refresh')"
          :aria-label="t('viewer.refresh')"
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
          :aria-label="t('viewer.addressAria')"
          inputmode="url"
          autocomplete="off"
          spellcheck="false"
          maxlength="2048"
          :disabled="!control.controllable || !!control.webState?.dialog"
          placeholder="https://"
        >
        <button :disabled="!control.controllable || !!control.webState?.dialog">{{ t('viewer.openUrl') }}</button>
      </div>
    </form>

    <p v-if="control.interactiveWeb && control.moreControls" class="muted small workspace-address">
      {{ t('viewer.currentSiteLabel') }}<strong>{{ control.browserHost || t('viewer.noHttpsOpen') }}</strong>. {{
        control.currentPage?.shared_browser
          ? t('viewer.sharedSessionHint')
          : t('viewer.isolatedSessionHint')
      }}
    </p>

    <div
      v-if="control.interactiveWeb && control.credentialCard"
      class="credential-card panel"
    >
      <header>
        <h2><Icon name="lock" :size="16" /> {{ t('viewer.credentialTitle') }}</h2>
        <button type="button" class="icon-button" :aria-label="t('viewer.closeCredential')" @click="toggleCredentialCard">
          <Icon name="close" :size="15" />
        </button>
      </header>
      <p class="muted small">
        {{ t('viewer.credentialNotice') }}
      </p>
      <label for="control-username">{{ t('viewer.username') }}</label>
      <div class="input-row">
        <input
          id="control-username"
          v-model="control.credentialUser"
          autocomplete="off"
          :placeholder="t('viewer.usernamePlaceholder')"
          maxlength="160"
        >
        <button
          type="button"
          :disabled="!control.controllable || !control.credentialUser || !!control.webState?.dialog"
          @click="control.sendCredential('user')"
        >
          {{ t('viewer.sendUsername') }}
        </button>
      </div>
      <label for="control-password">{{ t('viewer.password') }}</label>
      <div class="input-row">
        <input
          id="control-password"
          v-model="control.credentialPassword"
          type="password"
          autocomplete="off"
          :placeholder="t('viewer.passwordPlaceholder')"
          maxlength="160"
        >
        <button
          type="button"
          :disabled="!control.controllable || !control.credentialPassword || !!control.webState?.dialog"
          @click="control.sendCredential('password')"
        >
          {{ t('viewer.sendPassword') }}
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

    <p v-if="control.switchingPage" role="status" class="muted small">{{ t('viewer.switchingPage') }}</p>

    <div class="screen">
      <section v-if="!control.socketActive && control.controlHint" class="viewer-reconnect-card panel">
        <h2><Icon name="refresh" :size="17" /> {{ t('viewer.disconnectedTitle') }}</h2>
        <p class="muted">{{ control.controlHint }}</p>
        <div>
          <button type="button" :disabled="control.locking" @click="control.closeViewer()">
            {{ t('task.backToWorkspace') }}
          </button>
          <button class="accent reconnect-button" type="button" @click="control.connect()">{{ t('viewer.reconnect') }}</button>
        </div>
      </section>
      <p v-else-if="!control.hasFrame && !control.switchingPage" class="muted">{{ t('viewer.waitingFrame') }}</p>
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
        :aria-label="t('viewer.surfaceAria')"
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

    <div
      v-if="control.socketActive && (control.moreControls || (control.textControls && !control.isReadOnly(task)))"
      class="controls viewer-tool-panel"
    >
      <header>
        <h2>
          <Icon :name="control.moreControls ? 'more' : 'keyboard'" :size="15" />
          {{ control.moreControls ? t('viewer.moreControls') : t('viewer.inputText') }}
        </h2>
        <button
          class="icon-button"
          type="button"
          :aria-label="t('viewer.closePanel')"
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
          type="text"
          :aria-label="t('viewer.textToSendAria')"
          :placeholder="t('viewer.textToSendPlaceholder')"
          autocomplete="off"
          maxlength="160"
        >
        <button class="accent" :disabled="!control.controllable || !control.typed || !!control.webState?.dialog">
          {{ t('viewer.sendText') }}
        </button>
      </form>
      <div v-if="control.moreControls" class="control-row">
        <button
          v-if="
            (control.interactiveWeb || control.hostDesktop) &&
            control.controllable &&
            !control.switchingPage
          "
          type="button"
          class="save-frame"
          @click="control.saveFrame()"
        >
          <Icon name="download" :size="14" /> {{ t('viewer.saveScreenshot') }}
        </button>
        <button
          v-if="!control.isReadOnly(task) && (control.hostDesktop || !control.interactiveWeb || !isNarrow)"
          type="button"
          :aria-pressed="control.scrolling"
          @click="control.scrolling = !control.scrolling; control.cancelGesture()"
        >
          {{ control.scrolling ? t('viewer.gestureScroll') : t('viewer.gestureDrag') }}
        </button>
        <button
          v-if="!control.isReadOnly(task)"
          type="button"
          :disabled="!control.controllable || !!control.webState?.dialog"
          @click="control.send('enter')"
        >
          <Icon name="keyboard" :size="14" /> {{ t('viewer.keyEnter') }}
        </button>
        <button
          v-if="!control.isReadOnly(task) && (control.interactiveWeb || control.hostDesktop)"
          type="button"
          :disabled="!control.controllable || !!control.webState?.dialog"
          @click="control.send('backspace')"
        >
          <Icon name="left" :size="14" /> {{ t('viewer.keyBackspace') }}
        </button>
        <button
          v-if="control.interactiveWeb && !control.credentialCard"
          type="button"
          @click="control.moreControls = false; toggleCredentialCard()"
        >
          <Icon name="lock" :size="14" /> {{ t('viewer.enterCredentials') }}
        </button>
        <template v-if="control.hostDesktop">
          <template v-if="control.hostOS === 'darwin'">
            <button
              type="button"
              :disabled="!control.controllable"
              @click="control.moreControls = false; control.send('key', { key: 'Cmd' })"
            >
              <Icon name="keyboard" :size="14" /> {{ t('viewer.sendCmd') }}
            </button>
            <button
              type="button"
              :disabled="!control.controllable"
              @click="control.moreControls = false; control.send('key', { key: 'Cmd+Tab' })"
            >
              <Icon name="keyboard" :size="14" /> {{ t('viewer.switchAppMac') }}
            </button>
            <button
              type="button"
              :disabled="!control.controllable"
              @click="control.moreControls = false; control.send('key', { key: 'Cmd+Space' })"
            >
              <Icon name="search" :size="14" /> {{ t('viewer.spotlightMac') }}
            </button>
          </template>
          <template v-else>
            <button
              type="button"
              :disabled="!control.controllable"
              @click="control.moreControls = false; control.send('key', { key: 'Win' })"
            >
              <Icon name="keyboard" :size="14" /> {{ t('viewer.sendWin') }}
            </button>
            <button
              type="button"
              :disabled="!control.controllable"
              @click="control.moreControls = false; control.send('key', { key: 'Alt+Tab' })"
            >
              <Icon name="keyboard" :size="14" /> {{ t('viewer.switchWindowWin') }}
            </button>
          </template>
          <button
            type="button"
            :disabled="!control.controllable"
            @click="control.moreControls = false; control.send('key', { key: 'Escape' })"
          >
            <Icon name="keyboard" :size="14" /> {{ t('viewer.sendEsc') }}
          </button>
          <button
            type="button"
            :disabled="!control.controllable"
            @click="control.moreControls = false; control.send('key', { key: 'Tab' })"
          >
            <Icon name="keyboard" :size="14" /> {{ t('viewer.sendTab') }}
          </button>
          <button
            type="button"
            :disabled="!control.controllable"
            @click="control.moreControls = false; control.send('key', { key: control.hostOS === 'darwin' ? 'Cmd+c' : 'Ctrl+c' })"
          >
            <Icon name="copy" :size="14" /> {{ control.hostOS === 'darwin' ? t('viewer.copyMac') : t('viewer.copyWin') }}
          </button>
          <button
            type="button"
            :disabled="!control.controllable"
            @click="control.moreControls = false; control.send('key', { key: control.hostOS === 'darwin' ? 'Cmd+v' : 'Ctrl+v' })"
          >
            <Icon name="edit" :size="14" /> {{ control.hostOS === 'darwin' ? t('viewer.pasteMac') : t('viewer.pasteWin') }}
          </button>
        </template>
      </div>
    </div>
  </div>
</template>
