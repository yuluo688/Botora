import { afterEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import BotTurnBody from '@/components/chat/BotTurnBody.vue'
import { useEventSync } from '@/composables/useEventSync'
import type {
  Bot,
  ChatGroup,
  Conversation,
  GroupConversation,
  SessionInfo,
  SystemUpdateStatus,
} from '@/types'

const apiMocks = vi.hoisted(() => ({
  getConversation: vi.fn(),
  getGroupConversation: vi.fn(),
  getSession: vi.fn(),
  getTaskDetail: vi.fn(),
  getWorkspace: vi.fn(),
  listBots: vi.fn(),
  listGroups: vi.fn(),
}))

vi.mock('@/api', () => apiMocks)

class MockEventSource extends EventTarget {
  static readonly CLOSED = 2
  static instances: MockEventSource[] = []
  readyState = 1
  onopen: ((ev: Event) => void) | null = null
  onmessage: ((ev: MessageEvent<string>) => void) | null = null
  onerror: ((ev: Event) => void) | null = null

  constructor(public url: string) {
    super()
    MockEventSource.instances.push(this)
  }

  emitEvent(type: string, data: unknown): void {
    this.dispatchEvent(new MessageEvent(type, { data: JSON.stringify(data) }))
  }

  emitMessage(data: unknown): void {
    this.onmessage?.(new MessageEvent('message', { data: JSON.stringify(data) }))
  }

  close(): void {
    this.readyState = 2
  }
}

const session: SessionInfo = {
  csrf: 'csrf-token',
  settings: true,
  password_minimum: 8,
  chat: true,
  chat_open: true,
}

const bot: Bot = {
  id: 'b1',
  name: '助手',
  role: '通用助手',
  pinned: false,
  queued: 0,
  appearance: { color: 'mint', shape: 'round', style: 'volume', eyes: 'wink', followState: true },
}

const group: ChatGroup = {
  id: 'g1',
  name: '协作群',
  topic: '讨论',
  mode: 'discuss',
  max_rounds: 3,
  pinned: false,
  member_ids: ['b1'],
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((res) => {
    resolve = res
  })
  return { promise, resolve }
}

function mountSync(mode: 'bot' | 'group' = 'bot') {
  let state!: ReturnType<typeof useEventSync>
  const Harness = defineComponent({
    components: { BotTurnBody },
    setup() {
      state = useEventSync({
        auth: ref(session),
        activeMode: ref(mode),
        activeBot: ref('b1'),
        activeGroup: ref('g1'),
        selectedTaskId: ref(''),
        view: ref<'dashboard' | 'detail' | 'control'>('dashboard'),
        getSavedReview: () => '',
        inspectorTab: ref<'screen' | 'files' | 'manage'>('screen'),
        manageMounted: ref(false),
        onUnauthorized: vi.fn(),
        onTaskError: vi.fn(),
        onCloseViewer: vi.fn(),
        onReminder: vi.fn(),
        onRoutineChange: vi.fn(),
        onSystemUpdate: vi.fn<(status: SystemUpdateStatus) => void>(),
      })
      return { state, mode }
    },
    template: `
      <div>
        <BotTurnBody
          v-if="mode === 'bot' && state.conversation.value?.turns[0]"
          :state="state.conversation.value.turns[0].state"
          :message="state.conversation.value.turns[0].message"
          :progress="state.conversation.value.turns[0].progress"
          :reply="state.conversation.value.turns[0].reply"
          :live="state.liveChat.value[state.conversation.value.turns[0].task_id]"
          :task-id="state.conversation.value.turns[0].task_id"
        />
        <BotTurnBody
          v-if="mode === 'group' && state.groupConversation.value?.messages[0]"
          :state="state.groupConversation.value.messages[0].state"
          :message="state.groupConversation.value.messages[0].status_text"
          :progress="state.groupConversation.value.messages[0].progress"
          :reply="state.groupConversation.value.messages[0].body"
          :live="state.groupConversation.value.messages[0].task_id ? state.liveChat.value[state.groupConversation.value.messages[0].task_id] : undefined"
          :task-id="state.groupConversation.value.messages[0].task_id"
        />
      </div>
    `,
  })
  const wrapper = mount(Harness)
  return { wrapper, state }
}

describe('useEventSync liveChat transition continuity', () => {
  afterEach(() => {
    MockEventSource.instances = []
    vi.useRealTimers()
    vi.unstubAllGlobals()
    vi.clearAllMocks()
  })

  it('reopens a closed event stream when the session check recovers', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('EventSource', MockEventSource)
    apiMocks.getSession.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(session)
    const { wrapper, state } = mountSync()
    state.startEvents()
    const stream = MockEventSource.instances[0]!
    stream.onopen?.(new Event('open'))
    stream.close()
    stream.onerror?.(new Event('error'))
    await vi.advanceTimersByTimeAsync(2000)
    expect(apiMocks.getSession).toHaveBeenCalledTimes(2)
    expect(MockEventSource.instances).toHaveLength(2)
    wrapper.unmount()
  })

  it('retains streamed reply text across empty chat_stream until thread sync completes without flashing thinking status', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('EventSource', MockEventSource)
    apiMocks.listBots.mockResolvedValue([bot])
    apiMocks.listGroups.mockResolvedValue([])
    apiMocks.getWorkspace.mockResolvedValue({ pages: [] })

    const runningConversation: Conversation = {
      id: 'c1',
      turns: [
        {
          id: 1,
          task_id: 't1',
          task_version: 2,
          kind: 'chat',
          prompt: '你好',
          reply: '',
          state: 'running',
          message: '正在思考',
          progress: '正在思考',
          created_at: '2026-12-02T00:00:00Z',
        },
      ],
    }
    const completedConversation: Conversation = {
      id: 'c1',
      turns: [
        {
          id: 1,
          task_id: 't1',
          task_version: 3,
          kind: 'chat',
          prompt: '你好',
          reply: '你好！这是完整的回复内容。',
          state: 'succeeded',
          message: '模型已回复；没有登记操作回执',
          created_at: '2026-12-02T00:00:00Z',
        },
      ],
    }

    const delayedCompletion = deferred<Conversation>()
    apiMocks.getConversation
      .mockResolvedValueOnce(runningConversation)
      .mockReturnValueOnce(delayedCompletion.promise)

    const { wrapper, state } = mountSync('bot')
    await state.sync()
    state.startEvents()
    const stream = MockEventSource.instances[0]!
    stream.onopen?.(new Event('open'))

    // 1. Stream delivers full text while turn is still running.
    stream.emitEvent('chat_stream', [{ task_id: 't1', text: '你好！这是完整的回复内容。' }])
    await flushPromises()
    expect(wrapper.get('.chat-bubble.reply').text()).toContain('你好！这是完整的回复内容。')
    expect(wrapper.find('.bot-live-status').exists()).toBe(false)

    // 2. Task finishes: durable succeeded event schedules debounced sync, and chat_stream clears active list first.
    stream.emitMessage({ id: 10, task_id: 't1', bot_id: 'b1', type: 'succeeded', message: '完成', time: '2026-12-02T00:00:01Z' })
    stream.emitEvent('chat_stream', [])
    await flushPromises()

    // Must still display streamed text and NOT flash "正在思考" before getConversation starts or finishes!
    expect(wrapper.get('.chat-bubble.reply').text()).toContain('你好！这是完整的回复内容。')
    expect(wrapper.find('.bot-live-status').exists()).toBe(false)
    expect(state.liveChat.value.t1?.text).toBe('你好！这是完整的回复内容。')

    // 3. Debounce fires getConversation, still in flight.
    await vi.advanceTimersByTimeAsync(150)
    await flushPromises()
    expect(apiMocks.getConversation).toHaveBeenCalledTimes(2)
    expect(wrapper.get('.chat-bubble.reply').text()).toContain('你好！这是完整的回复内容。')
    expect(wrapper.find('.bot-live-status').exists()).toBe(false)

    // 4. Persisted conversation arrives: seamless handoff to turn.reply and liveChat entry pruned.
    delayedCompletion.resolve(completedConversation)
    await flushPromises()
    expect(wrapper.get('.chat-bubble.reply').text()).toContain('你好！这是完整的回复内容。')
    expect(wrapper.find('.bot-live-status').exists()).toBe(false)
    expect(state.liveChat.value.t1).toBeUndefined()
  })

  it('updates liveChat immediately when a running task switches from text to tool call', async () => {
    vi.stubGlobal('EventSource', MockEventSource)
    apiMocks.listBots.mockResolvedValue([bot])
    apiMocks.listGroups.mockResolvedValue([])
    apiMocks.getWorkspace.mockResolvedValue({ pages: [] })
    apiMocks.getConversation.mockResolvedValue({
      id: 'c1',
      turns: [
        {
          id: 1,
          task_id: 't1',
          task_version: 2,
          kind: 'chat',
          prompt: '帮我查网页',
          reply: '',
          state: 'running',
          message: '正在思考',
          progress: '正在思考',
          created_at: '2026-12-02T00:00:00Z',
        },
      ],
    })

    const { wrapper, state } = mountSync('bot')
    await state.sync()
    state.startEvents()
    const stream = MockEventSource.instances[0]!

    stream.emitEvent('chat_stream', [{ task_id: 't1', text: '我先打开网页看一下。' }])
    await flushPromises()
    expect(wrapper.get('.chat-bubble.reply').text()).toContain('我先打开网页看一下。')

    stream.emitEvent('chat_stream', [{ task_id: 't1', tool: 'open_browser_workspace' }])
    await flushPromises()
    expect(wrapper.find('.chat-bubble.reply').exists()).toBe(false)
    expect(wrapper.get('.bot-live-status').text()).toContain('正在调用工具 open_browser_workspace')
  })

  it('retains streamed group message text across empty chat_stream and SSE reconnect until group thread syncs', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('EventSource', MockEventSource)
    apiMocks.listBots.mockResolvedValue([bot])
    apiMocks.listGroups.mockResolvedValue([group])
    apiMocks.getWorkspace.mockResolvedValue({ pages: [] })

    const runningGroup: GroupConversation = {
      id: 'g1',
      group,
      messages: [
        {
          id: 1,
          group_id: 'g1',
          sender_type: 'bot',
          sender_bot_id: 'b1',
          task_id: 'tg1',
          body: '',
          state: 'running',
          status_text: '正在思考',
          progress: '正在思考',
          created_at: '2026-12-02T00:00:00Z',
        },
      ],
    }
    const doneGroup: GroupConversation = {
      id: 'g1',
      group,
      messages: [
        {
          id: 1,
          group_id: 'g1',
          sender_type: 'bot',
          sender_bot_id: 'b1',
          task_id: 'tg1',
          body: '群聊里的完整回复',
          state: 'succeeded',
          status_text: '模型已回复；没有登记操作回执',
          created_at: '2026-12-02T00:00:00Z',
        },
      ],
    }

    apiMocks.getGroupConversation
      .mockResolvedValueOnce(runningGroup)
      .mockResolvedValueOnce(doneGroup)

    const { wrapper, state } = mountSync('group')
    await state.sync()
    state.startEvents()
    const stream = MockEventSource.instances[0]!

    stream.emitEvent('chat_stream', [{ task_id: 'tg1', text: '群聊里的完整回复' }])
    await flushPromises()
    expect(wrapper.get('.chat-bubble.reply').text()).toContain('群聊里的完整回复')

    // Simulate SSE reconnect + empty chat_stream before group conversation refreshes.
    stream.onopen?.(new Event('open'))
    stream.emitEvent('chat_stream', [])
    stream.emitMessage({
      id: 11,
      task_id: 'tg1',
      bot_id: 'b1',
      group_id: 'g1',
      type: 'succeeded',
      message: '完成',
      time: '2026-12-02T00:00:01Z',
    })
    await flushPromises()

    expect(wrapper.get('.chat-bubble.reply').text()).toContain('群聊里的完整回复')
    expect(wrapper.find('.bot-live-status').exists()).toBe(false)

    await vi.advanceTimersByTimeAsync(150)
    await flushPromises()
    expect(wrapper.get('.chat-bubble.reply').text()).toContain('群聊里的完整回复')
    expect(wrapper.find('.bot-live-status').exists()).toBe(false)
    expect(state.liveChat.value.tg1).toBeUndefined()
  })

  it('prevents stale in-flight listBots/listGroups snapshots from overwriting applyBots/applyGroups', async () => {
    const staleBots = deferred<Bot[]>()
    const staleGroups = deferred<ChatGroup[]>()
    const b2: Bot = { ...bot, id: 'b2', name: '二号' }
    const g2: ChatGroup = { ...group, id: 'g2', name: '二群' }

    apiMocks.listBots.mockReturnValueOnce(staleBots.promise)
    apiMocks.listGroups.mockReturnValueOnce(staleGroups.promise)
    apiMocks.getConversation.mockResolvedValue({ id: 'c1', turns: [] })
    apiMocks.getWorkspace.mockResolvedValue({ pages: [] })

    const { state } = mountSync('bot')
    const syncPromise = state.sync()

    state.applyBots([b2, bot])
    state.applyGroups([g2, group])

    staleBots.resolve([bot, b2])
    staleGroups.resolve([group, g2])
    await syncPromise

    expect(state.bots.value.map((item) => item.id)).toEqual(['b2', 'b1'])
    expect(state.groups.value.map((item) => item.id)).toEqual(['g2', 'g1'])
  })

  it('refreshes groups and bots immediately when a bot task emits groups_changed, bots_changed, or completes without group_id', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('EventSource', MockEventSource)
    const b2: Bot = { ...bot, id: 'b2', name: '二号' }
    apiMocks.listBots
      .mockResolvedValueOnce([bot])
      .mockResolvedValueOnce([bot, b2])
      .mockResolvedValue([bot, b2])
    apiMocks.listGroups
      .mockResolvedValueOnce([])
      .mockResolvedValueOnce([group])
      .mockResolvedValue([group])
    apiMocks.getConversation.mockResolvedValue({ id: 'c1', turns: [] })
    apiMocks.getWorkspace.mockResolvedValue({ pages: [] })

    const { state } = mountSync('bot')
    await state.sync()
    state.startEvents()
    const stream = MockEventSource.instances[0]!
    stream.onopen?.(new Event('open'))

    expect(state.groups.value).toEqual([])

    stream.emitMessage({
      id: 20,
      task_id: 't1',
      bot_id: 'b1',
      type: 'bots_changed',
      message: '',
      time: '2026-12-04T00:00:00Z',
    })
    await vi.advanceTimersByTimeAsync(150)
    await flushPromises()
    expect(state.bots.value.map((item) => item.id)).toEqual(['b1', 'b2'])

    stream.emitMessage({
      id: 21,
      task_id: 't1',
      bot_id: 'b1',
      type: 'groups_changed',
      message: '',
      time: '2026-12-04T00:00:01Z',
    })
    await vi.advanceTimersByTimeAsync(150)
    await flushPromises()
    expect(state.groups.value.map((item) => item.id)).toEqual(['g1'])

    const g2: ChatGroup = { ...group, id: 'g2', name: '新群' }
    apiMocks.listGroups.mockResolvedValueOnce([group, g2])
    stream.emitMessage({
      id: 22,
      task_id: 't1',
      bot_id: 'b1',
      type: 'succeeded',
      message: '完成',
      time: '2026-12-04T00:00:02Z',
    })
    await vi.advanceTimersByTimeAsync(150)
    await flushPromises()
    expect(state.groups.value.map((item) => item.id)).toEqual(['g1', 'g2'])
  })

  it('updates activeBot to a member of the fallback group when the active group disappears', async () => {
    const b2: Bot = { ...bot, id: 'b2', name: '二号' }
    const b3: Bot = { ...bot, id: 'b3', name: '三号' }
    const g2: ChatGroup = { ...group, id: 'g2', name: '二群', member_ids: ['b2', 'b3'] }

    const activeMode = ref<'bot' | 'group'>('group')
    const activeBot = ref('b1')
    const activeGroup = ref('g1')
    apiMocks.listBots.mockResolvedValue([bot, b2, b3])
    apiMocks.listGroups.mockResolvedValue([g2])
    apiMocks.getGroupConversation.mockResolvedValue({ id: 'g2', group: g2, messages: [] })
    apiMocks.getWorkspace.mockResolvedValue({ pages: [] })

    const Harness = defineComponent({
      setup() {
        const state = useEventSync({
          auth: ref(session),
          activeMode,
          activeBot,
          activeGroup,
          selectedTaskId: ref(''),
          view: ref<'dashboard' | 'detail' | 'control'>('dashboard'),
          getSavedReview: () => '',
          inspectorTab: ref<'screen' | 'files' | 'manage'>('screen'),
          manageMounted: ref(false),
          onUnauthorized: vi.fn(),
          onTaskError: vi.fn(),
          onCloseViewer: vi.fn(),
          onReminder: vi.fn(),
          onRoutineChange: vi.fn(),
        })
        return { state }
      },
      template: '<div />',
    })
    const wrapper = mount(Harness)
    await wrapper.vm.state.sync()

    expect(activeMode.value).toBe('group')
    expect(activeGroup.value).toBe('g2')
    expect(activeBot.value).toBe('b2')
    expect(apiMocks.getGroupConversation).toHaveBeenCalledWith('g2')
    expect(apiMocks.getWorkspace).toHaveBeenCalledWith('b2')
  })
})
