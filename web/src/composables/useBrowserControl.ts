import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch, type Ref } from 'vue'
import { cancelTask, runWorkspaceAction } from '@/api'
import type { ConfirmationRequest } from '@/composables/useConfirmation'
import { formatErrorMessage } from '@/utils/format'
import { extractHostname } from '@/utils/url'
import type {
  ControlAckPacket,
  ControlFrame,
  ControlGesture,
  ControlPacket,
  Task,
  TaskActionResult,
  TaskDetail,
  WebDialogState,
  Workspace,
  WorkspacePage,
} from '@/types'

export type ControlActionKind = 'takeover' | 'release' | 'authorize-login-read' | 'cancel'

export interface UseBrowserControlOptions {
  activeBot: Ref<string>
  selectedTaskId: Ref<string>
  task: Ref<TaskDetail | null>
  workspace: Ref<Workspace | null>
  view: Ref<'dashboard' | 'detail' | 'control'>
  inspectorTab: Ref<'screen' | 'files' | 'manage'>
  mobilePane: Ref<'list' | 'chat' | 'inspector'>
  sidebarOpen: Ref<boolean>
  isNarrow: Ref<boolean>
  selection: Ref<number>
  bumpSelection: () => number
  sync: () => Promise<void>
  scheduleSync: () => void
  notifyMessage: (msg: string) => void
  requestConfirmation: ConfirmationRequest
  onWorkspaceError: (msg: string) => void
}

const PASSIVE_KINDS = new Set(['move', 'scroll', 'hover'])
const SPECIAL_KEYS = new Set([
  'Tab',
  'Escape',
  'PageUp',
  'PageDown',
  'End',
  'Home',
  'ArrowLeft',
  'ArrowRight',
  'ArrowUp',
  'ArrowDown',
  'Delete',
])
const DESKTOP_EXTRA_KEYS = new Set([
  'Insert',
  'F1',
  'F2',
  'F3',
  'F4',
  'F5',
  'F6',
  'F7',
  'F8',
  'F9',
  'F10',
  'F11',
  'F12',
])

const CODE_CHAR_MAP: Record<string, string> = {
  Space: 'Space',
  Minus: '-',
  Equal: '=',
  BracketLeft: '[',
  BracketRight: ']',
  Backslash: '\\',
  Semicolon: ';',
  Quote: "'",
  Comma: ',',
  Period: '.',
  Slash: '/',
  Backquote: '`',
}

function resolveDesktopChordKey(e: KeyboardEvent): string {
  if (e.key === ' ') return 'Space'
  if (e.key === '+') return 'plus'
  if (
    e.key === 'Enter' ||
    e.key === 'Backspace' ||
    SPECIAL_KEYS.has(e.key) ||
    DESKTOP_EXTRA_KEYS.has(e.key)
  ) {
    return e.key
  }
  if (e.altKey && e.code) {
    if (/^Key[A-Z]$/.test(e.code)) return e.code.slice(3).toLowerCase()
    if (/^Digit[0-9]$/.test(e.code)) return e.code.slice(5)
    if (CODE_CHAR_MAP[e.code]) return CODE_CHAR_MAP[e.code]
  }
  return [...e.key].length === 1 ? e.key : ''
}

const utf8Encoder = new TextEncoder()

function utf8Chunks(value: string, maxBytes = 512): string[] {
  if (!value) return []
  if (utf8Encoder.encode(value).length <= maxBytes) return [value]
  const chunks: string[] = []
  let chunk = ''
  let bytes = 0
  for (const ch of value) {
    const chBytes = utf8Encoder.encode(ch).length
    if (bytes + chBytes > maxBytes && chunk) {
      chunks.push(chunk)
      chunk = ch
      bytes = chBytes
    } else {
      chunk += ch
      bytes += chBytes
    }
  }
  if (chunk) chunks.push(chunk)
  return chunks
}

function isAckPacket(packet: ControlPacket): packet is ControlAckPacket {
  return 'ack' in packet && packet.ack !== undefined
}

function isFramePacket(packet: ControlPacket): packet is ControlFrame {
  return 'jpeg' in packet && typeof packet.jpeg === 'string'
}

export function useBrowserControl(options: UseBrowserControlOptions) {
  const locking = ref(false)
  const savedReview = ref('')
  const openingReview = ref(false)
  const pageID = ref('')
  const switchingPage = ref('')
  const interactiveWeb = ref(false)
  const hostDesktop = ref(false)
  const hostOS = ref('')
  const webState = ref<WebDialogState | null>(null)
  const address = ref('')
  const dialogText = ref('')
  const controlState = ref('连接中')
  const controlHint = ref('')
  const canvas = ref<HTMLCanvasElement | null>(null)
  const video = ref<HTMLVideoElement | null>(null)
  const desktopVideo = ref(false)
  const imeInput = ref<HTMLTextAreaElement | null>(null)
  const imeStyle = ref<{ left: string; top: string }>({ left: '12px', top: '12px' })
  const typed = ref('')
  const scrolling = ref(false)
  const textControls = ref(false)
  const moreControls = ref(false)
  const credentialCard = ref(false)
  const credentialUser = ref('')
  const credentialPassword = ref('')
  const controllable = ref(false)
  const hasFrame = ref(false)
  const socketActive = ref(false)
  const publicFrame = ref(false)
  const wideViewer = ref(false)
  const teaching = ref(false)
  const controlToken = ref<string | null>(null)

  let ws: WebSocket | null = null
  let peer: RTCPeerConnection | null = null
  let pointerChannel: RTCDataChannel | null = null
  let videoStream: MediaStream | null = null
  let videoFrame: ControlFrame | null = null
  let videoID = 0
  let videoRetry = false
  let videoTimer: ReturnType<typeof setTimeout> | null = null
  let reconnectTimer: ReturnType<typeof setTimeout> | null = null
  let reconnectCount = 0
  let seq = 0
  let frame: ControlFrame | null = null
  let latest: ControlFrame | null = null
  let painting = false
  let paintEpoch = 0
  let gesture: ControlGesture | null = null
  const PASSIVE_THROTTLE_MS = 32
  const HOVER_THROTTLE_MS = 80
  const HOVER_DEADZONE_PX = 3
  const DESKTOP_HOVER_RETRY_MS = 55
  const TEXT_BATCH_MS = 24

  let lastHover = -HOVER_THROTTLE_MS
  let lastHoverPoint: { x: number; y: number } | null = null
  let hoverRetryTimer: ReturnType<typeof setTimeout> | null = null
  let lastMove = -PASSIVE_THROTTLE_MS
  let moveTimer: ReturnType<typeof setTimeout> | null = null
  let pendingMove: { x: number; y: number } | null = null
  let lastScroll = -PASSIVE_THROTTLE_MS
  let scrollTimer: ReturnType<typeof setTimeout> | null = null
  let pendingScroll: { x: number; y: number; delta: number } | null = null
  let lastTextSent = -TEXT_BATCH_MS
  let textTimer: ReturnType<typeof setTimeout> | null = null
  let pendingText = ''
  let imeComposing = false
  let disposed = false

  const pages = computed<WorkspacePage[]>(() => options.workspace.value?.pages ?? [])
  const currentPage = computed<WorkspacePage | undefined>(() =>
    pages.value.find((p) => p.id === pageID.value),
  )
  const loginRead = computed<string>(() =>
    options.workspace.value?.task?.id === options.selectedTaskId.value
      ? (options.workspace.value?.login_read_url ?? '')
      : '',
  )
  const browserHost = computed<string>(() => extractHostname(webState.value?.url))

  function isReadOnly(entry?: Pick<Task, 'kind'> | null): boolean {
    return (
      !interactiveWeb.value &&
      !hostDesktop.value &&
      (Boolean(savedReview.value) ||
        (currentPage.value?.read_only ??
          ['chat', 'chat_browse', 'lesson'].includes(entry?.kind ?? '')))
    )
  }

  function send(kind: string, data: Record<string, unknown> = {}): void {
    clearHoverRetry()
    if (kind !== 'text' && kind !== 'hover' && kind !== 'move' && pendingText) {
      flushText()
    }
    const socket = ws
    if (!frame || switchingPage.value || !socket || socket.readyState !== WebSocket.OPEN) return
    const channel = kind === 'hover' && desktopVideo.value && pointerChannel?.readyState === 'open'
      ? pointerChannel
      : socket
    if (channel.bufferedAmount > 24_000 && PASSIVE_KINDS.has(kind)) return
    const { frame_id, navigation, viewport, target_id } = frame
    const packet = JSON.stringify({ kind, seq: ++seq, frame_id, navigation, viewport, target_id, ...data })
    channel.send(packet)
    if (channel !== socket) {
      // A lost final move has no subsequent hover to correct it.
      hoverRetryTimer = setTimeout(() => {
        hoverRetryTimer = null
        if (ws === socket && socket.readyState === WebSocket.OPEN && socket.bufferedAmount <= 24_000) {
          socket.send(packet)
        }
      }, DESKTOP_HOVER_RETRY_MS)
    }
  }

  function clearHoverRetry(): void {
    if (hoverRetryTimer !== null) {
      clearTimeout(hoverRetryTimer)
      hoverRetryTimer = null
    }
  }

  function flushText(): void {
    if (textTimer !== null) {
      clearTimeout(textTimer)
      textTimer = null
    }
    const value = pendingText
    pendingText = ''
    if (!value || !controllable.value || !frame || switchingPage.value || ws?.readyState !== WebSocket.OPEN) {
      return
    }
    lastTextSent = Date.now()
    for (const chunk of utf8Chunks(value)) {
      send('text', { text: chunk })
    }
  }

  function queueText(value: string): void {
    if (!value || !controllable.value || !frame || switchingPage.value || ws?.readyState !== WebSocket.OPEN) {
      return
    }
    if (utf8Encoder.encode(pendingText + value).length > 512) {
      flushText()
    }
    pendingText += value
    const now = Date.now()
    const elapsed = now - lastTextSent
    if (elapsed >= TEXT_BATCH_MS && textTimer === null) {
      flushText()
    } else if (textTimer === null) {
      textTimer = setTimeout(flushText, Math.max(0, TEXT_BATCH_MS - elapsed))
    }
  }

  function clearPassiveTimers(): void {
    clearHoverRetry()
    if (moveTimer !== null) {
      clearTimeout(moveTimer)
      moveTimer = null
    }
    pendingMove = null
    if (scrollTimer !== null) {
      clearTimeout(scrollTimer)
      scrollTimer = null
    }
    pendingScroll = null
    if (textTimer !== null) {
      clearTimeout(textTimer)
      textTimer = null
    }
    pendingText = ''
    imeComposing = false
    if (imeInput.value) imeInput.value.value = ''
    lastHoverPoint = null
  }

  function flushMove(): void {
    if (moveTimer !== null) {
      clearTimeout(moveTimer)
      moveTimer = null
    }
    const pointToSend = pendingMove
    pendingMove = null
    if (pointToSend && gesture && !gesture.scroll) {
      lastMove = Date.now()
      send('move', pointToSend)
    }
  }

  function flushScroll(): void {
    if (scrollTimer !== null) {
      clearTimeout(scrollTimer)
      scrollTimer = null
    }
    const scrollToSend = pendingScroll
    pendingScroll = null
    if (scrollToSend && frame && !switchingPage.value && !teaching.value) {
      lastScroll = Date.now()
      send('scroll', scrollToSend)
    }
  }

  function stopDesktopVideo(): void {
    if (videoTimer !== null) clearTimeout(videoTimer)
    videoTimer = null
    const oldPeer = peer
    peer = null
    pointerChannel = null
    oldPeer?.close()
    if (video.value) video.value.srcObject = null
    videoStream = null
    videoFrame = null
    desktopVideo.value = false
  }

  function desktopPlaybackReady(): void {
    const element = video.value
    if (!desktopVideo.value || !videoFrame || !element?.videoWidth || element.readyState < 2) return
    if (frame?.viewport !== videoFrame.viewport) cancelGesture()
    frame = videoFrame
    element.style.setProperty('--frame-ratio', String(element.videoWidth / element.videoHeight))
    element.style.setProperty('--frame-width', `${Math.min(element.videoWidth, 960)}px`)
    hasFrame.value = true
    controllable.value = true
    controlState.value = '由你控制'
    if (videoTimer !== null) clearTimeout(videoTimer)
    videoTimer = null
  }

  function fallbackDesktopVideo(socket: WebSocket): void {
    if (ws !== socket || socket.readyState !== WebSocket.OPEN || !hostDesktop.value || switchingPage.value) return
    cancelGesture()
    stopDesktopVideo()
    frame = null
    hasFrame.value = false
    controllable.value = false
    controlState.value = '正在连接兼容画面'
    socket.send(JSON.stringify({ kind: 'desktop_video_fallback', video_id: videoID }))
  }

  function recoverDesktopVideo(socket: WebSocket, iceServers?: RTCIceServer[]): void {
    if (!hasFrame.value || videoRetry) {
      fallbackDesktopVideo(socket)
    } else if (iceServers?.length) {
      // A new control socket requests fresh credentials even after a long takeover.
      socket.close(4000, 'desktop video reconnect')
    } else {
      void startDesktopVideo(socket, iceServers, true)
    }
  }

  async function startDesktopVideo(socket: WebSocket, iceServers?: RTCIceServer[], retry = false): Promise<void> {
    cancelGesture()
    stopDesktopVideo()
    frame = null
    latest = null
    paintEpoch += 1
    hasFrame.value = false
    controllable.value = false
    const id = ++videoID
    videoRetry = retry
    desktopVideo.value = true
    controlState.value = retry ? '正在重连桌面视频' : '正在连接桌面视频'
    let current: RTCPeerConnection
    try {
      current = new RTCPeerConnection({ iceServers })
    } catch {
      fallbackDesktopVideo(socket)
      return
    }
    peer = current
    const active = () => peer === current && ws === socket && socket.readyState === WebSocket.OPEN
    videoTimer = setTimeout(() => {
      if (active()) fallbackDesktopVideo(socket)
    }, (hostOS.value === 'linux' ? 105_000 : 18_000) + (iceServers?.length ? 10_000 : 0))
    current.onconnectionstatechange = () => {
      if (!active() || current.connectionState !== 'failed') return
      recoverDesktopVideo(socket, iceServers)
    }
    current.ontrack = (event) => {
      if (!active() || event.track.kind !== 'video') return
      if ('jitterBufferTarget' in event.receiver) event.receiver.jitterBufferTarget = 0
      videoStream = event.streams[0] ?? new MediaStream([event.track])
      if (video.value) video.value.srcObject = videoStream
    }
    try {
      const transceiver = current.addTransceiver('video', { direction: 'recvonly' })
      const h264 = RTCRtpReceiver.getCapabilities?.('video')?.codecs.filter(
        (codec) => codec.mimeType.toLowerCase() === 'video/h264',
      )
      if (h264?.length) transceiver.setCodecPreferences?.(h264)
      pointerChannel = current.createDataChannel('desktop-pointer', { ordered: false, maxRetransmits: 0 })
      await current.setLocalDescription(await current.createOffer())
      if (current.iceGatheringState !== 'complete') {
        await new Promise<void>((resolve) => {
          const done = () => {
            current.removeEventListener('icegatheringstatechange', change)
            clearTimeout(timeout)
            resolve()
          }
          const change = () => {
            if (current.iceGatheringState === 'complete') done()
          }
          const timeout = setTimeout(done, iceServers?.length ? 5000 : 1800)
          current.addEventListener('icegatheringstatechange', change)
        })
      }
      if (!active()) return
      const sdp = current.localDescription?.sdp
      if (!sdp?.includes('H264/90000')) {
        fallbackDesktopVideo(socket)
        return
      }
      socket.send(JSON.stringify({ kind: 'desktop_video_offer', video_id: id, sdp }))
    } catch {
      if (active()) fallbackDesktopVideo(socket)
    }
  }

  function queueScroll(p: { x: number; y: number }, rawDelta: number): void {
    if (!rawDelta) return
    const prevDelta = pendingScroll?.delta ?? 0
    pendingScroll = {
      x: p.x,
      y: p.y,
      delta: Math.max(-1200, Math.min(1200, prevDelta + rawDelta)),
    }
    const now = Date.now()
    const elapsed = now - lastScroll
    if (elapsed >= PASSIVE_THROTTLE_MS && scrollTimer === null) {
      flushScroll()
    } else if (scrollTimer === null) {
      scrollTimer = setTimeout(flushScroll, Math.max(0, PASSIVE_THROTTLE_MS - elapsed))
    }
  }

  function cancelGesture(): void {
    clearPassiveTimers()
    if (gesture) {
      gesture = null
      send('cancel')
    }
  }

  async function paint(): Promise<void> {
    if (painting) return
    painting = true
    try {
      while (!disposed && latest && canvas.value) {
        const packet = latest
        const epoch = paintEpoch
        latest = null
        const image = new Image()
        image.src = `data:image/jpeg;base64,${packet.jpeg}`
        try {
          await image.decode()
        } catch {
          continue
        }
        if (disposed || epoch !== paintEpoch || !canvas.value) continue
        if (latest) continue
        if (
          frame &&
          (frame.navigation !== packet.navigation ||
            frame.viewport !== packet.viewport ||
            frame.target_id !== packet.target_id)
        ) {
          cancelGesture()
          controlHint.value = ''
        }
        const target = canvas.value
        if (target.width !== packet.width || target.height !== packet.height) {
          target.width = packet.width
          target.height = packet.height
          const displayWidth = packet.css_width >= 1440 ? Math.min(packet.width, 960) : packet.width
          target.style.setProperty('--frame-width', `${displayWidth}px`)
          target.style.setProperty('--frame-ratio', String(packet.width / packet.height))
        }
        const context = target.getContext('2d', { alpha: false })
        context?.drawImage(image, 0, 0)
        frame = packet
        hasFrame.value = true
        controllable.value = true
        controlState.value = '由你控制'
      }
    } finally {
      painting = false
    }
  }

  function connect(): void {
    if (!controlToken.value || ws || options.view.value !== 'control') return
    if (reconnectTimer !== null) clearTimeout(reconnectTimer)
    reconnectTimer = null
    seq = 0
    frame = null
    hasFrame.value = false
    publicFrame.value = false
    interactiveWeb.value = false
    hostDesktop.value = false
    hostOS.value = ''
    webState.value = null
    latest = null
    paintEpoch += 1
    controlState.value = '正在取得控制权'
    controlHint.value = ''

    const taskID = options.selectedTaskId.value
    const revision = savedReview.value
    const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const socket = new WebSocket(
      `${protocol}//${location.host}/api/bots/${options.activeBot.value}/workspace/control`,
    )
    ws = socket
    socketActive.value = true
    let desktopVideoICE: RTCIceServer[] | undefined

    socket.onopen = () => {
      if (ws !== socket) return
      const hello = revision
        ? { token: controlToken.value, saved_revision: revision }
        : { token: controlToken.value, task_id: taskID, desktop_video: true }
      socket.send(JSON.stringify(hello))
    }

    socket.onmessage = (event: MessageEvent<string>) => {
      if (ws !== socket) return
      const packet = JSON.parse(event.data) as ControlPacket
      if ('video_id' in packet) {
        if (packet.video_id !== videoID || !peer || !hostDesktop.value || switchingPage.value) return
        if (packet.desktop_video_blocked) {
          stopDesktopVideo()
          frame = null
          hasFrame.value = false
          controllable.value = false
          controlState.value = '桌面尚未授权'
          controlHint.value = packet.desktop_video_blocked
        } else if (packet.desktop_video_unavailable) {
          recoverDesktopVideo(socket, desktopVideoICE)
        } else if (packet.desktop_video_answer) {
          const current = peer
          void current.setRemoteDescription({ type: 'answer', sdp: packet.desktop_video_answer }).catch(() => {
            if (peer === current) fallbackDesktopVideo(socket)
          })
        } else if (packet.desktop_video_frame) {
          videoFrame = packet.desktop_video_frame
          desktopPlaybackReady()
        }
        return
      }
      if ('workspace_pages' in packet && packet.workspace_pages) {
        if (options.workspace.value) {
          options.workspace.value = {
            ...options.workspace.value,
            pages: packet.workspace_pages,
          }
        }
        return
      }
      if (isAckPacket(packet)) {
        if (packet.selected_page) {
          const changed =
            pageID.value !== packet.selected_page ||
            interactiveWeb.value !== Boolean(packet.interactive_web) ||
            hostDesktop.value !== Boolean(packet.host_desktop)
          pageID.value = packet.selected_page
          publicFrame.value = packet.public_frame === true
          interactiveWeb.value = packet.interactive_web === true
          hostDesktop.value = packet.host_desktop === true
          hostOS.value = packet.host_desktop === true ? (packet.host_os ?? '') : ''
          switchingPage.value = ''
          if (changed) {
            stopDesktopVideo()
            frame = null
            latest = null
            paintEpoch += 1
            hasFrame.value = false
            typed.value = ''
          }
          controllable.value = Boolean(frame)
          if (changed || isReadOnly(options.task.value)) {
            scrolling.value = isReadOnly(options.task.value)
          }
          if (changed) {
            desktopVideoICE = packet.desktop_video_ice_servers
            if (packet.desktop_video) void startDesktopVideo(socket, desktopVideoICE)
          }
        }
        if (packet.notice) controlHint.value = packet.notice
        else if (packet.ack > 0) controlHint.value = ''
        return
      }
      if ('web' in packet && packet.web) {
        if (webState.value?.url !== packet.web.url) address.value = packet.web.url
        if (webState.value?.dialog !== packet.web.dialog) dialogText.value = ''
        webState.value = packet.web
        return
      }
      if (switchingPage.value) return
      if (isFramePacket(packet)) {
        if (desktopVideo.value) return
        latest = packet
        void paint()
      }
    }

    socket.onclose = (event) => {
      if (ws !== socket) return
      const hadFrame = hasFrame.value || frame !== null || latest !== null
      const wasDesktop = hostDesktop.value
      stopDesktopVideo()
      const priorHint = controlHint.value.trim()
      const defaultDisconnectHint = '短时间内可重连，超时请回到工作区重新接管。'
      clearPassiveTimers()
      ws = null
      socketActive.value = false
      frame = null
      latest = null
      gesture = null
      paintEpoch += 1
      controllable.value = false
      switchingPage.value = ''
      hasFrame.value = false
      publicFrame.value = false
      typed.value = ''
      interactiveWeb.value = false
      hostDesktop.value = false
      hostOS.value = ''
      webState.value = null
      address.value = ''
      dialogText.value = ''
      controlState.value = savedReview.value
        ? '连接中断 · Bot 浏览器'
        : hadFrame
          ? '连接中断 · 任务仍暂停'
          : '无法开启接管画面'
      controlHint.value =
        priorHint && priorHint !== defaultDisconnectHint
          ? priorHint
          : hadFrame
            ? defaultDisconnectHint
            : '未能获取接管画面，请确认桌面会话或页面状态后重试。'
      options.scheduleSync()
      if (wasDesktop && hadFrame) reconnectCount = 0
      if ((wasDesktop || reconnectCount > 0) && event.code !== 1008 && reconnectCount < 3 && controlToken.value) {
        const delay = 400 * 2 ** reconnectCount++
        reconnectTimer = setTimeout(connect, delay)
      }
    }
  }

  function stopControl(): void {
    cancelGesture()
    stopDesktopVideo()
    if (reconnectTimer !== null) clearTimeout(reconnectTimer)
    reconnectTimer = null
    reconnectCount = 0
    const socket = ws
    ws = null
    socket?.close()
    controlToken.value = null
    socketActive.value = false
    frame = null
    latest = null
    paintEpoch += 1
    controllable.value = false
    hasFrame.value = false
    publicFrame.value = false
    typed.value = ''
    teaching.value = false
    wideViewer.value = false
    textControls.value = false
    moreControls.value = false
    switchingPage.value = ''
    pageID.value = ''
    savedReview.value = ''
    interactiveWeb.value = false
    hostDesktop.value = false
    hostOS.value = ''
    webState.value = null
    address.value = ''
    dialogText.value = ''
    credentialCard.value = false
    credentialUser.value = ''
    credentialPassword.value = ''
  }

  function closeViewer(): void {
    stopControl()
    options.bumpSelection()
    options.selectedTaskId.value = ''
    options.task.value = null
    options.view.value = 'dashboard'
    options.inspectorTab.value = 'screen'
    options.scheduleSync()
  }

  function switchPage(id: string): void {
    if (
      !id ||
      id === pageID.value ||
      !controllable.value ||
      switchingPage.value ||
      locking.value ||
      teaching.value ||
      ws?.readyState !== WebSocket.OPEN
    ) {
      return
    }
    cancelGesture()
    switchingPage.value = id
    latest = null
    paintEpoch += 1
    controllable.value = false
    controlHint.value = ''
    ws.send(JSON.stringify({ kind: 'select_page', seq: ++seq, page_id: id }))
  }

  async function closePage(page: WorkspacePage): Promise<void> {
    const socket = ws
    const canClose = () =>
      socket?.readyState === WebSocket.OPEN &&
      socket === ws &&
      pages.value.length > 1 &&
      pages.value.some((current) => current.id === page.id && current.shared_browser) &&
      controllable.value &&
      !switchingPage.value &&
      !locking.value &&
      !teaching.value
    if (!socket || !canClose()) return
    cancelGesture()
    const confirmed = await options.requestConfirmation({
      title: options.isNarrow.value ? '关闭浏览器标签' : `关闭「${page.title || '浏览器页面'}」？`,
      text: options.isNarrow.value
        ? `关闭「${page.title || '浏览器页面'}」？\n未保存的页面内容可能丢失。`
        : '此标签页中未保存的内容可能丢失。',
      confirm: '关闭标签',
      icon: 'close',
    })
    if (!confirmed || !canClose()) return
    cancelGesture()
    switchingPage.value = page.id
    latest = null
    paintEpoch += 1
    controllable.value = false
    controlHint.value = ''
    socket.send(JSON.stringify({ kind: 'close_page', seq: ++seq, page_id: page.id }))
  }

  async function saveFrame(): Promise<void> {
    const image = frame?.jpeg
    const socket = ws
    const page = pageID.value
    const desktop = hostDesktop.value
    const browser = interactiveWeb.value
    if (
      (!publicFrame.value && !browser && !desktop) ||
      (!image && !desktopVideo.value) ||
      !controllable.value ||
      switchingPage.value ||
      socket?.readyState !== WebSocket.OPEN
    ) {
      return
    }
    if (browser || desktop) {
      cancelGesture()
      const confirmed = await options.requestConfirmation({
        title: desktop ? '保存桌面截图' : '保存浏览器截图',
        text: desktop
          ? '截图包含当前电脑桌面。\n文件仅保存到本机。'
          : '截图可能含个人信息。\n文件仅保存到本机。',
        confirm: '保存截图',
        icon: 'download',
        tone: 'primary',
      })
      if (
        !confirmed ||
        socket !== ws ||
        socket.readyState !== WebSocket.OPEN ||
        page !== pageID.value ||
        !controllable.value ||
        switchingPage.value
      ) return
    }
    const link = document.createElement('a')
    if (desktopVideo.value && video.value?.videoWidth) {
      const still = document.createElement('canvas')
      still.width = video.value.videoWidth
      still.height = video.value.videoHeight
      still.getContext('2d')?.drawImage(video.value, 0, 0)
      link.href = still.toDataURL('image/jpeg', 0.9)
    } else if (image) {
      link.href = `data:image/jpeg;base64,${image}`
    } else {
      return
    }
    link.download = desktop
      ? 'botora-host-screen.jpg'
      : browser
        ? 'botora-browser-screen.jpg'
        : 'botora-public-page.jpg'
    link.click()
  }

  function point(event: { clientX: number; clientY: number }): { x: number; y: number } {
    const surface = desktopVideo.value ? video.value : canvas.value
    if (!surface || !frame) return { x: 0, y: 0 }
    const bounds = surface.getBoundingClientRect()
    if (bounds.width <= 0 || bounds.height <= 0) return { x: 0, y: 0 }
    return {
      x: Math.max(
        0,
        Math.min(
          frame.css_width - 1,
          ((event.clientX - bounds.left) * frame.css_width) / bounds.width,
        ),
      ),
      y: Math.max(
        0,
        Math.min(
          frame.css_height - 1,
          ((event.clientY - bounds.top) * frame.css_height) / bounds.height,
        ),
      ),
    }
  }

  function pointerButton(button: number): 'left' | 'right' | 'middle' {
    if (button === 1) return 'middle'
    if (button === 2) return 'right'
    return 'left'
  }

  function down(e: PointerEvent): void {
    const surface = desktopVideo.value ? video.value : canvas.value
    const allowExtraButton = hostDesktop.value && (e.button === 1 || e.button === 2)
    if (
      !frame ||
      !surface ||
      switchingPage.value ||
      teaching.value ||
      webState.value?.dialog ||
      gesture ||
      (e.button !== 0 && !allowExtraButton)
    ) {
      return
    }
    if (pendingScroll) flushScroll()
    lastHoverPoint = null
    const directInput = interactiveWeb.value || hostDesktop.value
    if (directInput) {
      const bounds = surface.getBoundingClientRect()
      if (bounds.width > 0 && bounds.height > 0) {
        const localX = Math.max(4, Math.min(bounds.width - 8, e.clientX - bounds.left))
        const localY = Math.max(4, Math.min(bounds.height - 24, e.clientY - bounds.top))
        imeStyle.value = { left: `${Math.round(localX)}px`, top: `${Math.round(localY)}px` }
      }
      if (imeInput.value && e.pointerType !== 'touch') {
        imeInput.value.focus({ preventScroll: true })
      } else {
        surface.focus({ preventScroll: true })
      }
    }
    surface.setPointerCapture(e.pointerId)
    const p = point(e)
    const button = pointerButton(e.button)
    gesture = {
      id: e.pointerId,
      x: p.x,
      y: p.y,
      moved: false,
      scroll: scrolling.value || (interactiveWeb.value && e.pointerType === 'touch'),
      button,
    }
    if (!gesture.scroll) send('down', button === 'left' ? p : { ...p, button })
  }

  function move(e: PointerEvent): void {
    if (!frame || switchingPage.value || webState.value?.dialog) return
    if (!gesture) {
      const now = e.timeStamp || Date.now()
      const hoverInterval = hostDesktop.value ? 16 : HOVER_THROTTLE_MS
      if (
        (interactiveWeb.value || hostDesktop.value) &&
        e.pointerType === 'mouse' &&
        now - lastHover >= hoverInterval
      ) {
        const p = point(e)
        if (
          !lastHoverPoint ||
          Math.hypot(p.x - lastHoverPoint.x, p.y - lastHoverPoint.y) >= (hostDesktop.value ? 1 : HOVER_DEADZONE_PX)
        ) {
          lastHover = now
          lastHoverPoint = p
          send('hover', p)
        }
      }
      return
    }
    if (gesture.id !== e.pointerId) return
    const p = point(e)
    if (!gesture.scroll) {
      const now = Date.now()
      const elapsed = now - lastMove
      const moveInterval = hostDesktop.value ? 16 : PASSIVE_THROTTLE_MS
      if (elapsed >= moveInterval && moveTimer === null) {
        lastMove = now
        send('move', p)
      } else {
        pendingMove = p
        if (moveTimer === null) {
          moveTimer = setTimeout(flushMove, Math.max(0, moveInterval - elapsed))
        }
      }
      return
    }
    const delta = gesture.y - p.y
    if (Math.abs(delta) >= 2) {
      gesture.moved = true
      gesture.y = p.y
      queueScroll(p, delta)
    }
  }

  function up(e: PointerEvent): void {
    if (!frame || !gesture || gesture.id !== e.pointerId) return
    const current = gesture
    gesture = null
    if (moveTimer !== null) {
      clearTimeout(moveTimer)
      moveTimer = null
    }
    pendingMove = null
    const p = point(e)
    const payload =
      current.button && current.button !== 'left' ? { ...p, button: current.button } : p
    if (!current.scroll) send('up', payload)
    else {
      if (pendingScroll) flushScroll()
      if (!current.moved && !isReadOnly(options.task.value)) send('tap', payload)
    }
  }

  function wheel(e: WheelEvent): void {
    if (frame && !teaching.value) {
      const rawDelta =
        e.deltaMode === 1 ? e.deltaY * 40 : e.deltaMode === 2 ? e.deltaY * 800 : e.deltaY
      queueScroll(point(e), rawDelta)
    }
  }

  function sendText(): void {
    if (controllable.value && typed.value) {
      flushText()
      lastTextSent = Date.now()
      for (const chunk of utf8Chunks(typed.value)) {
        send('text', { text: chunk })
      }
      typed.value = ''
    }
  }

  function sendCredential(field: 'user' | 'password'): void {
    if (
      !controllable.value ||
      !interactiveWeb.value ||
      webState.value?.dialog ||
      !frame ||
      switchingPage.value ||
      ws?.readyState !== WebSocket.OPEN
    ) {
      return
    }
    const value = field === 'user' ? credentialUser.value : credentialPassword.value
    if (!value) return
    send('text', { text: value })
    if (field === 'user') credentialUser.value = ''
    else credentialPassword.value = ''
  }

  function sendKey(e: KeyboardEvent): void {
    if (
      (!interactiveWeb.value && !hostDesktop.value) ||
      !controllable.value ||
      webState.value?.dialog ||
      e.isComposing
    ) {
      return
    }
    if (hostDesktop.value && (e.ctrlKey || e.altKey || e.metaKey)) {
      if (['Control', 'Alt', 'Meta', 'Shift'].includes(e.key)) return
      const keyName = resolveDesktopChordKey(e)
      if (!keyName) return
      const parts: string[] = []
      if (e.ctrlKey) parts.push('Ctrl')
      if (e.altKey) parts.push('Alt')
      if (e.metaKey) parts.push(hostOS.value === 'darwin' ? 'Cmd' : 'Win')
      if (e.shiftKey) parts.push('Shift')
      parts.push(keyName)
      e.preventDefault()
      send('key', { key: parts.join('+') })
      return
    }
    if (e.ctrlKey || e.altKey || e.metaKey) {
      return
    }
    const mapped = e.key === 'Enter' ? 'enter' : e.key === 'Backspace' ? 'backspace' : ''
    if (mapped) {
      e.preventDefault()
      send(mapped)
    } else if (SPECIAL_KEYS.has(e.key) || (hostDesktop.value && DESKTOP_EXTRA_KEYS.has(e.key))) {
      e.preventDefault()
      send('key', { key: e.key })
    } else if ([...e.key].length === 1) {
      e.preventDefault()
      queueText(e.key)
    }
  }

  function handleImeCompositionStart(): void {
    imeComposing = true
  }

  function handleImeCompositionEnd(event: CompositionEvent): void {
    imeComposing = false
    const el = (event.target as HTMLTextAreaElement | null) ?? imeInput.value
    const value = el?.value ?? ''
    if (el) el.value = ''
    if (value && controllable.value && !webState.value?.dialog) {
      queueText(value)
    }
  }

  function handleImeInput(event: Event): void {
    if (imeComposing || ('isComposing' in event && (event as InputEvent).isComposing)) {
      return
    }
    const el = (event.target as HTMLTextAreaElement | null) ?? imeInput.value
    const value = el?.value ?? ''
    if (el) el.value = ''
    if (value && controllable.value && !webState.value?.dialog) {
      queueText(value)
    }
  }

  function handleImeKeydown(e: KeyboardEvent): void {
    if (e.isComposing || e.keyCode === 229 || imeComposing) return
    if (hostDesktop.value && (e.ctrlKey || e.altKey || e.metaKey)) {
      sendKey(e)
      return
    }
    if (e.ctrlKey || e.altKey || e.metaKey) return
    if (
      e.key === 'Enter' ||
      e.key === 'Backspace' ||
      SPECIAL_KEYS.has(e.key) ||
      (hostDesktop.value && DESKTOP_EXTRA_KEYS.has(e.key))
    ) {
      sendKey(e)
    }
  }

  function navigateWeb(): void {
    if (address.value.trim()) {
      send('navigate', { text: address.value.trim() })
    }
  }

  async function runAction(
    kind: ControlActionKind,
    entry?: (Partial<Task> & { saved_revision?: string }) | null,
  ): Promise<void> {
    const targetEntry = entry === undefined ? options.task.value : entry
    const entryRevision =
      targetEntry && 'saved_revision' in targetEntry ? targetEntry.saved_revision : undefined
    const revision =
      entryRevision || (options.view.value === 'control' ? savedReview.value : '')
    if ((!targetEntry && !revision) || locking.value) return
    const marker = options.selection.value
    const bot = options.activeBot.value
    if (kind === 'cancel') {
      cancelGesture()
      const confirmed = await options.requestConfirmation({
        title: '取消任务',
        text: '任务会停止，已完成的操作保留。\n未保存的网页内容可能丢失。',
        confirm: '取消任务',
        icon: 'stop',
      })
      const currentTask = options.task.value?.id === targetEntry?.id
        ? options.task.value
        : options.workspace.value?.task
      if (
        !confirmed ||
        locking.value ||
        marker !== options.selection.value ||
        bot !== options.activeBot.value ||
        (currentTask?.id === targetEntry?.id && currentTask?.version !== targetEntry?.version)
      ) return
    }

    locking.value = true
    openingReview.value = Boolean(revision) && kind === 'takeover'
    options.notifyMessage('')
    controlHint.value = ''
    options.onWorkspaceError('')

    try {
      let changed: TaskActionResult
      if (kind === 'cancel') {
        if (!targetEntry?.id) return
        changed = await cancelTask(targetEntry.id, targetEntry.version ?? 0)
      } else {
        const body = revision
          ? { saved_revision: revision }
          : { task_id: targetEntry?.id, version: targetEntry?.version }
        changed = await runWorkspaceAction(bot, kind, body)
      }

      if (marker !== options.selection.value) return
      options.bumpSelection()

      const { token: credential, ...snapshot } = changed
      if (!revision && targetEntry?.id && options.selectedTaskId.value === targetEntry.id && options.task.value) {
        options.task.value = { ...options.task.value, ...snapshot }
      }

      if (kind === 'takeover') {
        credentialCard.value = Boolean(targetEntry?.message?.includes('需要人工登录'))
        savedReview.value = revision
        options.selectedTaskId.value = revision ? '' : (targetEntry?.id ?? '')
        options.task.value = revision
          ? null
          : options.task.value?.id === targetEntry?.id && options.task.value
            ? { ...options.task.value, ...snapshot }
            : ({
                recent_events: [],
                allowed_actions: [],
                ...snapshot,
              } as TaskDetail)
        pageID.value = options.workspace.value?.selected_page ?? ''
        controlToken.value = credential ?? null
        scrolling.value = isReadOnly(options.task.value)
        wideViewer.value = !options.isNarrow.value
        options.view.value = 'control'
        options.mobilePane.value = 'inspector'
        options.sidebarOpen.value = true
        controlState.value = '正在取得控制权'
        await nextTick()
        connect()
      } else if (
        ['release', 'authorize-login-read', 'cancel'].includes(kind) &&
        options.view.value === 'control'
      ) {
        closeViewer()
        if (kind === 'authorize-login-read') {
          if (['failed', 'interrupted'].includes(snapshot.state ?? '')) {
            options.onWorkspaceError(snapshot.message ?? '')
          }
          options.mobilePane.value = 'chat'
        }
        if (targetEntry?.kind === 'profile') {
          if (snapshot.state === 'succeeded') options.notifyMessage(snapshot.message ?? '')
          else options.onWorkspaceError(snapshot.message ?? '')
        }
      }
    } catch (err) {
      if (marker === options.selection.value) {
        const msg = formatErrorMessage(err)
        if (options.view.value === 'dashboard') {
          options.onWorkspaceError(msg)
        } else {
          options.notifyMessage(msg)
          controlHint.value = msg
        }
      }
    } finally {
      openingReview.value = false
      locking.value = false
      void options.sync()
    }
  }

  watch(canvas, (el) => {
    if (el && latest && !painting) {
      void paint()
    }
  })

  watch(video, (el) => {
    if (el && videoStream) el.srcObject = videoStream
  })

  onMounted(() => {
    window.addEventListener('resize', cancelGesture)
    window.addEventListener('blur', cancelGesture)
  })

  onBeforeUnmount(() => {
    disposed = true
    window.removeEventListener('resize', cancelGesture)
    window.removeEventListener('blur', cancelGesture)
    stopControl()
  })

  return {
    locking,
    savedReview,
    openingReview,
    pageID,
    switchingPage,
    interactiveWeb,
    hostDesktop,
    hostOS,
    webState,
    address,
    dialogText,
    controlState,
    controlHint,
    canvas,
    video,
    desktopVideo,
    desktopPlaybackReady,
    imeInput,
    imeStyle,
    typed,
    scrolling,
    textControls,
    moreControls,
    credentialCard,
    credentialUser,
    credentialPassword,
    controllable,
    hasFrame,
    socketActive,
    publicFrame,
    wideViewer,
    teaching,
    controlToken,
    pages,
    currentPage,
    loginRead,
    browserHost,
    isReadOnly,
    connect,
    stopControl,
    closeViewer,
    switchPage,
    closePage,
    send,
    saveFrame,
    down,
    move,
    up,
    cancelGesture,
    wheel,
    sendText,
    sendCredential,
    sendKey,
    handleImeCompositionStart,
    handleImeCompositionEnd,
    handleImeInput,
    handleImeKeydown,
    navigateWeb,
    runAction,
  }
}
