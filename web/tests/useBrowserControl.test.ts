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

  it('coalesces wheel bursts and enforces hover deadzone', async () => {
    vi.useFakeTimers()
    apiMocks.runWorkspaceAction.mockResolvedValue({ token: 'ctrl-tok', state: 'manual' })
    vi.stubGlobal('WebSocket', MockWebSocket)
    vi.stubGlobal(
      'Image',
      class {
        src = ''
        decode = vi.fn().mockResolvedValue(undefined)
      },
    )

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
    canvasEl.getBoundingClientRect = () =>
      ({ left: 0, top: 0, width: 960, height: 540, right: 960, bottom: 540, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect
    ctrl.canvas.value = canvasEl

    await ctrl.runAction('takeover')
    const socket = MockWebSocket.instances[0]
    socket.onopen?.(new Event('open'))
    socket.onmessage?.({ data: JSON.stringify({ ack: 0, selected_page: 'p1', interactive_web: true }) } as MessageEvent)
    socket.onmessage?.({
      data: JSON.stringify({
        frame_id: 1,
        navigation: 1,
        viewport: 1,
        target_id: 'p1',
        width: 960,
        height: 540,
        css_width: 1440,
        css_height: 810,
        jpeg: 'AA==',
      }),
    } as MessageEvent)
    await vi.runAllTicks()
    await Promise.resolve()
    await Promise.resolve()

    const baseline = socket.sent.length
    ctrl.wheel({ clientX: 200, clientY: 200, deltaY: 120, deltaMode: 0 } as WheelEvent)
    ctrl.wheel({ clientX: 200, clientY: 200, deltaY: 120, deltaMode: 0 } as WheelEvent)
    ctrl.wheel({ clientX: 200, clientY: 200, deltaY: 120, deltaMode: 0 } as WheelEvent)
    expect(socket.sent.length - baseline).toBe(1)

    vi.advanceTimersByTime(40)
    expect(socket.sent.length - baseline).toBe(2)
    expect(JSON.parse(socket.sent[baseline + 1])).toMatchObject({ kind: 'scroll', delta: 240 })

    ctrl.move({ clientX: 100, clientY: 100, pointerType: 'mouse', timeStamp: 1000 } as PointerEvent)
    ctrl.move({ clientX: 101, clientY: 100, pointerType: 'mouse', timeStamp: 1100 } as PointerEvent)
    expect(socket.sent.filter((s) => JSON.parse(s).kind === 'hover').length).toBe(1)

    ctrl.move({ clientX: 120, clientY: 100, pointerType: 'mouse', timeStamp: 1100 } as PointerEvent)
    expect(socket.sent.filter((s) => JSON.parse(s).kind === 'hover').length).toBe(2)

    vi.useRealTimers()
    wrapper.unmount()
  })

  it('batches rapid text bursts, preserves key ordering, and supports Chinese IME composition', async () => {
    vi.useFakeTimers()
    apiMocks.runWorkspaceAction.mockResolvedValue({ token: 'ctrl-tok', state: 'manual' })
    vi.stubGlobal('WebSocket', MockWebSocket)
    vi.stubGlobal(
      'Image',
      class {
        src = ''
        decode = vi.fn().mockResolvedValue(undefined)
      },
    )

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
    canvasEl.getBoundingClientRect = () =>
      ({ left: 0, top: 0, width: 960, height: 540, right: 960, bottom: 540, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect
    const imeEl = document.createElement('textarea')
    const imeFocus = vi.spyOn(imeEl, 'focus')
    ctrl.canvas.value = canvasEl
    ctrl.imeInput.value = imeEl

    await ctrl.runAction('takeover')
    const socket = MockWebSocket.instances[0]
    socket.onopen?.(new Event('open'))
    socket.onmessage?.({ data: JSON.stringify({ ack: 0, selected_page: 'p1', interactive_web: true }) } as MessageEvent)
    socket.onmessage?.({
      data: JSON.stringify({
        frame_id: 1,
        navigation: 1,
        viewport: 1,
        target_id: 'p1',
        width: 960,
        height: 540,
        css_width: 1440,
        css_height: 810,
        jpeg: 'AA==',
      }),
    } as MessageEvent)
    await vi.runAllTicks()
    await Promise.resolve()
    await Promise.resolve()

    const canvasSpy = vi.fn()
    canvasEl.setPointerCapture = canvasSpy
    ctrl.down({ button: 0, pointerId: 1, pointerType: 'mouse', clientX: 120, clientY: 90 } as PointerEvent)
    expect(imeFocus).toHaveBeenCalledTimes(1)
    expect(ctrl.imeStyle.value).toEqual({ left: '120px', top: '90px' })
    ctrl.up({ pointerId: 1, clientX: 120, clientY: 90 } as PointerEvent)

    const baseline = socket.sent.length
    const keyEvent = (key: string) => ({ key, preventDefault: vi.fn(), isComposing: false, ctrlKey: false, altKey: false, metaKey: false } as unknown as KeyboardEvent)
    ctrl.sendKey(keyEvent('a'))
    ctrl.sendKey(keyEvent('b'))
    ctrl.sendKey(keyEvent('c'))
    // First key goes out immediately; rapid follow-ups batch before Enter flushes them in order.
    expect(socket.sent.slice(baseline).map((s) => JSON.parse(s).kind)).toEqual(['text'])
    expect(JSON.parse(socket.sent[baseline])).toMatchObject({ kind: 'text', text: 'a' })

    ctrl.handleImeKeydown(keyEvent('Enter'))
    expect(socket.sent.slice(baseline).map((s) => ({ kind: JSON.parse(s).kind, text: JSON.parse(s).text }))).toEqual([
      { kind: 'text', text: 'a' },
      { kind: 'text', text: 'bc' },
      { kind: 'enter', text: undefined },
    ])

    // IME composition should wait until compositionend, then send committed text once.
    vi.advanceTimersByTime(30)
    const imeBase = socket.sent.length
    ctrl.handleImeCompositionStart()
    imeEl.value = 'nih'
    ctrl.handleImeInput({ target: imeEl, isComposing: true } as unknown as Event)
    expect(socket.sent.length).toBe(imeBase)

    imeEl.value = '你好'
    ctrl.handleImeCompositionEnd({ target: imeEl } as unknown as CompositionEvent)
    ctrl.handleImeInput({ target: imeEl, isComposing: false } as unknown as Event)
    expect(imeEl.value).toBe('')
    expect(socket.sent.slice(imeBase).map((s) => JSON.parse(s))).toMatchObject([{ kind: 'text', text: '你好' }])

    vi.useRealTimers()
    wrapper.unmount()
  })
})
