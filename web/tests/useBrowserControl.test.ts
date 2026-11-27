import { afterEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { useBrowserControl } from '@/composables/useBrowserControl'
import type { TaskDetail, Workspace } from '@/types'

const apiMocks = vi.hoisted(() => ({
  runWorkspaceAction: vi.fn(),
  cancelTask: vi.fn(),
}))

vi.mock('@/api', () => apiMocks)

class MockWebSocket {
  static OPEN = 1
  static instances: MockWebSocket[] = []
  readyState = MockWebSocket.OPEN
  onopen: ((ev: Event) => void) | null = null
  onmessage: ((ev: MessageEvent) => void) | null = null
  onclose: ((ev: CloseEvent) => void) | null = null
  onerror: ((ev: Event) => void) | null = null
  sent: string[] = []

  constructor(public url: string) {
    MockWebSocket.instances.push(this)
  }

  send(data: string): void {
    this.sent.push(data)
  }

  close(): void {
    this.readyState = 3
  }
}

describe('useBrowserControl stability behavior', () => {
  afterEach(() => {
    MockWebSocket.instances = []
    vi.unstubAllGlobals()
    vi.clearAllMocks()
  })

  it('caps --frame-width at 960 for 1440px viewports and clears stale controlHint on ack and navigation advance', async () => {
    apiMocks.runWorkspaceAction.mockResolvedValue({ token: 'ctrl-tok', state: 'manual' })
    vi.stubGlobal('WebSocket', MockWebSocket)
    vi.stubGlobal(
      'Image',
      class {
        src = ''
        decode = vi.fn().mockResolvedValue(undefined)
      },
    )
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => {
      queueMicrotask(() => cb(16))
      return 1
    })

    let ctrl!: ReturnType<typeof useBrowserControl>
    const Harness = defineComponent({
      setup() {
        ctrl = useBrowserControl({
          activeBot: ref('b1'),
          selectedTaskId: ref('t1'),
          task: ref({ id: 't1', state: 'running', message: '' } as unknown as TaskDetail),
          workspace: ref(null as Workspace | null),
          view: ref<'dashboard' | 'detail' | 'control'>('detail'),
          inspectorTab: ref<'screen' | 'files' | 'manage'>('screen'),
          mobilePane: ref<'list' | 'chat' | 'inspector'>('inspector'),
          sidebarOpen: ref(true),
          isNarrow: ref(false),
          selection: ref(1),
          bumpSelection: () => 2,
          sync: vi.fn().mockResolvedValue(undefined),
          scheduleSync: vi.fn(),
          notifyMessage: vi.fn(),
          onWorkspaceError: vi.fn(),
          requestConfirmation: async () => true,
        })
        return {}
      },
      template: '<canvas ref="el" />',
    })

    const wrapper = mount(Harness)
    const canvasEl = document.createElement('canvas')
    ctrl.canvas.value = canvasEl

    await ctrl.runAction('takeover')
    const socket = MockWebSocket.instances[0]
    expect(socket).toBeDefined()
    socket.onopen?.(new Event('open'))

    socket.onmessage?.({
      data: JSON.stringify({
        frame_id: 1,
        navigation: 1,
        viewport: 1,
        target_id: 'tab-1',
        width: 1440,
        height: 900,
        css_width: 1440,
        css_height: 900,
        jpeg: 'AA==',
      }),
    } as MessageEvent)
    await flushPromises()

    expect(canvasEl.style.getPropertyValue('--frame-width')).toBe('960px')

    socket.onmessage?.({
      data: JSON.stringify({
        ack: 1,
        notice: '输入未确认或画面已变化，请检查页面后再操作',
      }),
    } as MessageEvent)
    expect(ctrl.controlHint.value).toBe('输入未确认或画面已变化，请检查页面后再操作')

    socket.onmessage?.({
      data: JSON.stringify({
        ack: 2,
      }),
    } as MessageEvent)
    expect(ctrl.controlHint.value).toBe('')

    socket.onmessage?.({
      data: JSON.stringify({
        ack: 3,
        notice: '页面已变化，请等待新画面',
      }),
    } as MessageEvent)
    expect(ctrl.controlHint.value).toBe('页面已变化，请等待新画面')

    socket.onmessage?.({
      data: JSON.stringify({
        frame_id: 2,
        navigation: 2,
        viewport: 1,
        target_id: 'tab-1',
        width: 1440,
        height: 900,
        css_width: 1440,
        css_height: 900,
        jpeg: 'AA==',
      }),
    } as MessageEvent)
    await flushPromises()

    expect(ctrl.controlHint.value).toBe('')
    wrapper.unmount()
  })
})
