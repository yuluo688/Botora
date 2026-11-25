import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, ref } from 'vue'
import { setCsrfProvider } from '@/api/client'
import BotFormDialog from '@/components/bot/BotFormDialog.vue'
import BotManagePanel from '@/components/bot/BotManagePanel.vue'
import BotTurnBody from '@/components/chat/BotTurnBody.vue'
import ScreenshotAttachment from '@/components/chat/ScreenshotAttachment.vue'
import ScreenPreview from '@/components/workspace/ScreenPreview.vue'
import { useBrowserControl } from '@/composables/useBrowserControl'
import { normalizeAppearance } from '@/utils/avatarSvg'
import type { Bot, SessionInfo, TaskDetail, Workspace } from '@/types'

const baseBot: Bot = {
  id: 'b1',
  name: '桌面助手',
  role: '控制电脑完成任务',
  host_control: 'standard',
  queued: 0,
  appearance: { color: 'teal', shape: 'round', style: 'volume', eyes: 'natural' },
  pinned: false,
}

const session: SessionInfo = {
  csrf: 'csrf-token',
  settings: true,
  password_minimum: 8,
  chat: true,
  chat_open: true,
  x_account_id: '',
  github_login: false,
  workspace_patches: false,
  desktop_editor: false,
  browser_login_url: '',
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('Host desktop UI & bot permissions', () => {
  it('renders host desktop screenshots without external source link', () => {
    const wrapper = mount(ScreenshotAttachment, {
      props: {
        botId: 'b1',
        taskId: 't1',
        screenshot: {
          url: 'host://screen',
          width: 1280,
          height: 720,
          host: true,
        },
      },
    })

    expect(wrapper.text()).toContain('本次任务截取 · 电脑屏幕')
    expect(wrapper.text()).toContain('宿主机电脑桌面 · 1280 × 720 · 宿主机桌面截图')
    expect(wrapper.text()).not.toContain('截图来源')
    expect(wrapper.find('a[download]').attributes('download')).toBe('bothub-host-screen.jpg')
  })

  it('edits host_control permission in BotFormDialog and BotManagePanel', async () => {
    const dialog = mount(BotFormDialog, {
      props: {
        editing: true,
        saving: false,
        error: '',
        name: baseBot.name,
        role: baseBot.role,
        appearance: normalizeAppearance(baseBot.appearance),
        hostControl: 'standard',
      },
    })

    const select = dialog.find('select#bot-host-control')
    expect((select.element as HTMLSelectElement).value).toBe('standard')
    await select.setValue('full')
    expect(dialog.emitted('update:hostControl')?.at(-1)).toEqual(['full'])

    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      text: async () => JSON.stringify({ ...baseBot, host_control: 'full' }),
    })
    vi.stubGlobal('fetch', fetchMock)
    setCsrfProvider(() => 'csrf-token')

    const manage = mount(BotManagePanel, {
      props: {
        bot: baseBot,
        session,
        section: 'profile',
      },
    })

    await manage.find('select#profile-host-control').setValue('full')
    await manage.find('section.bot-profile form').trigger('submit')
    await flushPromises()

    expect(fetchMock).toHaveBeenCalledTimes(1)
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/bots/b1')
    expect(init.method).toBe('PATCH')
    expect(JSON.parse(String(init.body)).host_control).toBe('full')
    expect(manage.emitted('updated')?.at(-1)?.[0]).toMatchObject({ host_control: 'full' })
  })

  it('shows host desktop labels in ScreenPreview and BotTurnBody', () => {
    const workspace: Workspace = {
      task: {
        id: 't1',
        bot_id: 'b1',
        goal: '操作电脑桌面',
        state: 'waiting_user',
        version: 1,
        message: '等待接管',
        created_at: '2026-11-25T00:00:00Z',
        updated_at: '2026-11-25T00:00:00Z',
        kind: 'chat',
      },
      selected_page: 'host-desktop',
      pages: [
        {
          id: 'host-desktop',
          title: '宿主机桌面',
          read_only: false,
          host_desktop: true,
        },
      ],
      can_takeover: true,
      can_release: false,
      can_clear: false,
    }

    const preview = mount(ScreenPreview, {
      props: {
        bot: baseBot,
        workspace,
        enabled: true,
      },
    })
    expect(preview.find('header.section-header h2').text()).toBe('电脑桌面')
    expect(preview.find('.workspace-actions button.accent').text()).toContain('接管桌面')

    const turn = mount(BotTurnBody, {
      props: {
        state: 'waiting_user',
        fallbackNotice: '需要点击本地弹窗确定按钮',
        canTakeover: true,
        hostDesktop: true,
      },
    })
    expect(turn.find('.takeover-actions button.accent').text()).toBe('接管桌面')
  })

  it('handles host_desktop ack and chord keyboard input in useBrowserControl', async () => {
    class FakeWebSocket {
      static readonly OPEN = 1
      static instances: FakeWebSocket[] = []
      readyState = FakeWebSocket.OPEN
      bufferedAmount = 0
      sent: string[] = []
      onopen: (() => void) | null = null
      onmessage: ((e: MessageEvent<string>) => void) | null = null
      onclose: (() => void) | null = null
      constructor() {
        FakeWebSocket.instances.push(this)
      }
      send(data: string) {
        this.sent.push(data)
      }
      close() {
        this.onclose?.()
      }
    }
    vi.stubGlobal('WebSocket', FakeWebSocket as unknown as typeof WebSocket)
    vi.stubGlobal(
      'Image',
      class FakeImage {
        src = ''
        decode() {
          return Promise.resolve()
        }
      },
    )
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => {
      cb(0)
      return 1
    })

    let ctrl!: ReturnType<typeof useBrowserControl>
    const Host = defineComponent({
      setup() {
        ctrl = useBrowserControl({
          activeBot: ref('b1'),
          selectedTaskId: ref('t1'),
          task: ref<TaskDetail | null>(null),
          workspace: ref<Workspace | null>(null),
          view: ref<'dashboard' | 'detail' | 'control'>('control'),
          inspectorTab: ref<'screen' | 'files' | 'manage'>('screen'),
          mobilePane: ref<'list' | 'chat' | 'inspector'>('chat'),
          sidebarOpen: ref(true),
          isNarrow: ref(false),
          selection: ref(1),
          bumpSelection: () => 1,
          sync: async () => {},
          scheduleSync: () => {},
          notifyMessage: () => {},
          onWorkspaceError: () => {},
        })
        return () => null
      },
    })

    mount(Host)
    ctrl.canvas.value = {
      width: 1280,
      height: 720,
      getContext: () => ({ drawImage: vi.fn() }),
    } as unknown as HTMLCanvasElement
    ctrl.controlToken.value = 'tok-1'
    ctrl.connect()
    const ws = FakeWebSocket.instances[0]
    ws.onopen?.()

    ws.onmessage?.({
      data: JSON.stringify({
        ack: 1,
        selected_page: 'host-desktop',
        host_desktop: true,
      }),
    } as MessageEvent<string>)
    expect(ctrl.hostDesktop.value).toBe(true)
    expect(ctrl.isReadOnly({ kind: 'chat' })).toBe(false)

    ws.onmessage?.({
      data: JSON.stringify({
        frame_id: 1,
        navigation: 1,
        viewport: 'host',
        target_id: 'host-desktop',
        width: 1280,
        height: 720,
        css_width: 1280,
        css_height: 720,
        jpeg: 'AQ==',
      }),
    } as MessageEvent<string>)
    await flushPromises()

    const prevent = vi.fn()
    ctrl.sendKey({
      key: 'c',
      ctrlKey: true,
      altKey: false,
      metaKey: false,
      shiftKey: false,
      isComposing: false,
      preventDefault: prevent,
    } as unknown as KeyboardEvent)
    ctrl.sendKey({
      key: 'F5',
      ctrlKey: false,
      altKey: false,
      metaKey: false,
      shiftKey: false,
      isComposing: false,
      preventDefault: prevent,
    } as unknown as KeyboardEvent)

    const payloads = ws.sent.slice(1).map((raw) => JSON.parse(raw))
    expect(payloads).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ kind: 'key', key: 'Ctrl+c' }),
        expect.objectContaining({ kind: 'key', key: 'F5' }),
      ]),
    )
  })
})
