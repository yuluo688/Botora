import { defineComponent, nextTick, ref } from 'vue'
import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useBrowserControl } from '@/composables/useBrowserControl'
import type { TaskDetail, Workspace } from '@/types'

class MockWebSocket {
  static OPEN = 1
  static CLOSED = 3
  static instances: MockWebSocket[] = []

  readonly url: string
  readyState = MockWebSocket.OPEN
  sent: string[] = []
  onopen: ((ev: Event) => void) | null = null
  onmessage: ((ev: MessageEvent<string>) => void) | null = null
  onerror: ((ev: Event) => void) | null = null
  onclose: ((ev: CloseEvent) => void) | null = null

  constructor(url: string) {
    this.url = url
    MockWebSocket.instances.push(this)
  }

  send(data: string): void {
    this.sent.push(data)
  }

  close(): void {
    this.readyState = MockWebSocket.CLOSED
    this.onclose?.(new CloseEvent('close'))
  }

  emitOpen(): void {
    this.onopen?.(new Event('open'))
  }

  emitJSON(payload: unknown): void {
    this.onmessage?.(new MessageEvent('message', { data: JSON.stringify(payload) }))
  }
}

function createControlHarness() {
  const activeBot = ref('bot-1')
  const selectedTaskId = ref('task-1')
  const task = ref<TaskDetail | null>({
    id: 'task-1',
    bot_id: 'bot-1',
    goal: '控制桌面',
    kind: 'chat',
    state: 'manual',
    version: 1,
    message: '等待接管',
    created_at: '2026-11-29T00:00:00Z',
    updated_at: '2026-11-29T00:00:00Z',
    recent_events: [],
    allowed_actions: ['release'],
  })
  const workspace = ref<Workspace | null>({
    pages: [
      {
        id: 'host-desktop',
        title: '电脑桌面',
        read_only: false,
        host_desktop: true,
      },
    ],
    selected_page: 'host-desktop',
    can_takeover: false,
    can_release: true,
  })
  const view = ref<'dashboard' | 'detail' | 'control'>('control')
  const inspectorTab = ref<'screen' | 'files' | 'manage'>('screen')
  const mobilePane = ref<'list' | 'chat' | 'inspector'>('inspector')
  const sidebarOpen = ref(true)
  const isNarrow = ref(false)
  const selection = ref(1)

  let ctrl!: ReturnType<typeof useBrowserControl>
  const wrapper = mount(
    defineComponent({
      setup() {
        ctrl = useBrowserControl({
          activeBot,
          selectedTaskId,
          task,
          workspace,
          view,
          inspectorTab,
          mobilePane,
          sidebarOpen,
          isNarrow,
          selection,
          bumpSelection: () => ++selection.value,
          sync: vi.fn(async () => {}),
          scheduleSync: vi.fn(),
          notifyMessage: vi.fn(),
          requestConfirmation: vi.fn(async () => true),
          onWorkspaceError: vi.fn(),
        })
        return () => null
      },
    }),
  )

  return { wrapper, ctrl }
}

function createMockCanvas() {
  const drawImage = vi.fn()
  const canvas = document.createElement('canvas')
  Object.defineProperty(canvas, 'getContext', {
    value: vi.fn(() => ({ drawImage, clearRect: vi.fn() })),
  })
  Object.defineProperty(canvas, 'getBoundingClientRect', {
    value: vi.fn(() => ({
      left: 0,
      top: 0,
      width: 640,
      height: 360,
      right: 640,
      bottom: 360,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    })),
  })
  Object.defineProperty(canvas, 'setPointerCapture', {
    value: vi.fn(),
  })
  Object.defineProperty(canvas, 'focus', {
    value: vi.fn(),
  })
  return { canvas, drawImage }
}

async function flushMicrotasks(): Promise<void> {
  await Promise.resolve()
  await Promise.resolve()
  await nextTick()
}

describe('useBrowserControl host desktop fixes', () => {
  const wrappers: Array<{ unmount: () => void }> = []

  afterEach(() => {
    while (wrappers.length) {
      wrappers.pop()?.unmount()
    }
    MockWebSocket.instances = []
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('preserves server error notice when WebSocket closes before any frame arrives', async () => {
    vi.stubGlobal('WebSocket', MockWebSocket)
    const { wrapper, ctrl } = createControlHarness()
    wrappers.push(wrapper)

    ctrl.controlToken.value = 'tok-1'
    ctrl.connect()
    const ws = MockWebSocket.instances[0]
    expect(ws).toBeDefined()

    ws.emitOpen()
    ws.emitJSON({
      ack: 0,
      notice: '当前进程运行在隔离或非交互式桌面，无法捕获真实桌面',
    })
    ws.close()
    await nextTick()

    expect(ctrl.hasFrame.value).toBe(false)
    expect(ctrl.controlState.value).toBe('无法开启接管画面')
    expect(ctrl.controlHint.value).toBe(
      '当前进程运行在隔离或非交互式桌面，无法捕获真实桌面',
    )
  })

  it('uses the server ICE credentials and requests compatibility playback if video fails', async () => {
    vi.stubGlobal('WebSocket', MockWebSocket)
    const configured = vi.fn()
    const close = vi.fn()
    vi.stubGlobal('RTCRtpReceiver', { getCapabilities: () => ({ codecs: [] }) })
    vi.stubGlobal('RTCPeerConnection', class {
      iceGatheringState = 'complete'
      localDescription = { sdp: 'a=rtpmap:96 H264/90000' }
      addTransceiver = vi.fn()
      createDataChannel = vi.fn()
      createOffer = vi.fn(async () => this.localDescription)
      setLocalDescription = vi.fn(async () => {})
      close = close

      constructor(config: RTCConfiguration) {
        configured(config)
      }
    })

    const { wrapper, ctrl } = createControlHarness()
    wrappers.push(wrapper)
    ctrl.controlToken.value = 'tok-turn'
    ctrl.connect()
    const ws = MockWebSocket.instances[0]
    ws.emitOpen()
    const iceServers = [{ urls: ['turns:turn.example.test:443?transport=tcp'], username: 'u', credential: 'c' }]
    ws.emitJSON({
      ack: 0,
      selected_page: 'host-desktop',
      host_desktop: true,
      desktop_video: true,
      desktop_video_ice_servers: iceServers,
    })
    await flushMicrotasks()

    expect(configured).toHaveBeenCalledExactlyOnceWith({ iceServers })
    const offer = JSON.parse(ws.sent[1])
    expect(offer).toMatchObject({ kind: 'desktop_video_offer', sdp: 'a=rtpmap:96 H264/90000' })
    ws.emitJSON({ video_id: offer.video_id, desktop_video_unavailable: true })
    expect(close).toHaveBeenCalledTimes(1)
    expect(ctrl.desktopVideo.value).toBe(false)
    expect(JSON.parse(ws.sent[2])).toEqual({ kind: 'desktop_video_fallback', video_id: offer.video_id })
  })

  it('paints a buffered frame once canvas mounts and sends right-click and Ctrl+plus shortcuts', async () => {
    vi.stubGlobal('WebSocket', MockWebSocket)
    vi.stubGlobal(
      'Image',
      class MockImage {
        src = ''
        width = 1280
        height = 720
        async decode(): Promise<void> {}
      },
    )

    const { wrapper, ctrl } = createControlHarness()
    wrappers.push(wrapper)

    ctrl.controlToken.value = 'tok-2'
    ctrl.connect()
    const ws = MockWebSocket.instances[0]
    ws.emitOpen()
    ws.emitJSON({ ack: 0, host_desktop: true, selected_page: 'host-desktop' })
    // Frame arrives before canvas ref binds.
    ws.emitJSON({
      frame_id: 1,
      navigation: 1,
      viewport: 1,
      target_id: 'host-desktop',
      width: 1280,
      height: 720,
      css_width: 1280,
      css_height: 720,
      jpeg: 'AAAA',
    })
    await flushMicrotasks()
    expect(ctrl.hasFrame.value).toBe(false)

    // Bind canvas late; watch(canvas) should paint buffered latest frame immediately.
    const { canvas, drawImage } = createMockCanvas()
    ctrl.canvas.value = canvas
    await flushMicrotasks()

    expect(drawImage).toHaveBeenCalledTimes(1)
    expect(ctrl.hasFrame.value).toBe(true)
    expect(ctrl.hostDesktop.value).toBe(true)

    // Right-click down/up includes button: 'right'; left-click preserves compact payload without button.
    ctrl.down({
      pointerId: 1,
      button: 2,
      clientX: 320,
      clientY: 180,
      pointerType: 'mouse',
    } as PointerEvent)
    ctrl.up({
      pointerId: 1,
      button: 2,
      clientX: 320,
      clientY: 180,
      pointerType: 'mouse',
    } as PointerEvent)
    ctrl.down({
      pointerId: 2,
      button: 0,
      clientX: 160,
      clientY: 90,
      pointerType: 'mouse',
    } as PointerEvent)
    ctrl.up({
      pointerId: 2,
      button: 0,
      clientX: 160,
      clientY: 90,
      pointerType: 'mouse',
    } as PointerEvent)

    // Ctrl++ keydown maps '+' to 'plus' so chord stays unambiguous.
    const preventDefault = vi.fn()
    ctrl.sendKey({
      key: '+',
      ctrlKey: true,
      altKey: false,
      metaKey: false,
      shiftKey: false,
      isComposing: false,
      preventDefault,
    } as unknown as KeyboardEvent)
    expect(preventDefault).toHaveBeenCalledTimes(1)

    const sentPackets = ws.sent.slice(1).map((raw) => JSON.parse(raw))
    expect(sentPackets).toContainEqual(
      expect.objectContaining({ kind: 'down', button: 'right', x: 640, y: 360 }),
    )
    expect(sentPackets).toContainEqual(
      expect.objectContaining({ kind: 'up', button: 'right', x: 640, y: 360 }),
    )
    const leftDown = sentPackets.find((p) => p.kind === 'down' && p.x === 320)
    expect(leftDown).toBeDefined()
    expect(leftDown.button).toBeUndefined()
    expect(sentPackets).toContainEqual(
      expect.objectContaining({ kind: 'key', key: 'Ctrl+plus' }),
    )
  })

  it('tracks darwin host_os and maps Option+letter codes and Cmd chords cleanly', async () => {
    vi.stubGlobal('WebSocket', MockWebSocket)
    vi.stubGlobal(
      'Image',
      class MockImage {
        src = ''
        width = 1280
        height = 720
        async decode(): Promise<void> {}
      },
    )

    const { wrapper, ctrl } = createControlHarness()
    wrappers.push(wrapper)

    const { canvas } = createMockCanvas()
    ctrl.canvas.value = canvas
    ctrl.controlToken.value = 'tok-mac'
    ctrl.connect()

    const ws = MockWebSocket.instances[0]
    ws.emitOpen()
    ws.emitJSON({
      ack: 0,
      host_desktop: true,
      host_os: 'darwin',
      selected_page: 'host-desktop',
    })
    ws.emitJSON({
      frame_id: 1,
      navigation: 1,
      viewport: 1,
      target_id: 'host-desktop',
      width: 1280,
      height: 720,
      css_width: 1280,
      css_height: 720,
      jpeg: 'AAAA',
    })
    await flushMicrotasks()

    expect(ctrl.hostOS.value).toBe('darwin')

    const preventDefault = vi.fn()
    ctrl.sendKey({
      key: 'c',
      code: 'KeyC',
      ctrlKey: false,
      altKey: false,
      metaKey: true,
      shiftKey: false,
      isComposing: false,
      preventDefault,
    } as unknown as KeyboardEvent)

    // macOS Option+C produces e.key === 'ç' in browser, must normalize to Alt+c via e.code.
    ctrl.sendKey({
      key: 'ç',
      code: 'KeyC',
      ctrlKey: false,
      altKey: true,
      metaKey: false,
      shiftKey: false,
      isComposing: false,
      preventDefault,
    } as unknown as KeyboardEvent)

    const sentPackets = ws.sent.slice(1).map((raw) => JSON.parse(raw))
    expect(sentPackets).toContainEqual(expect.objectContaining({ kind: 'key', key: 'Cmd+c' }))
    expect(sentPackets).toContainEqual(expect.objectContaining({ kind: 'key', key: 'Alt+c' }))

    ws.close()
    await nextTick()
    expect(ctrl.hostOS.value).toBe('')
  })
})
