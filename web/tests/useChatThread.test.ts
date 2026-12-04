import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import ChatPanel from '@/components/chat/ChatPanel.vue'
import GroupChatPanel from '@/components/chat/GroupChatPanel.vue'
import type { Bot, ChatGroup, ChatTurn, GroupMessage, SessionInfo } from '@/types'

const sampleBot: Bot = {
  id: 'b1',
  name: '研究助手',
  role: '通用助手',
  pinned: false,
  queued: 0,
  appearance: { color: 'mint', shape: 'round', style: 'volume', eyes: 'wink', followState: true },
}

const sampleGroup: ChatGroup = {
  id: 'g1',
  name: '协作群',
  topic: '讨论方案',
  mode: 'discuss',
  max_rounds: 3,
  pinned: false,
  member_ids: ['b1'],
  members: [sampleBot],
}

const activeSession: SessionInfo = {
  csrf: 'csrf-token',
  settings: true,
  password_minimum: 8,
  chat: true,
  chat_open: true,
}

function makeTurn(id: number, overrides: Partial<ChatTurn> = {}): ChatTurn {
  return {
    id,
    task_id: `t-${id}`,
    kind: 'chat',
    prompt: `消息 ${id}`,
    reply: `回复 ${id}`,
    state: 'succeeded',
    message: '已完成',
    created_at: '2026-12-02T00:00:00Z',
    ...overrides,
  }
}

function makeGroupMessage(id: number, overrides: Partial<GroupMessage> = {}): GroupMessage {
  return {
    id,
    group_id: 'g1',
    sender_type: 'user',
    body: `群消息 ${id}`,
    state: 'succeeded',
    created_at: '2026-12-02T00:00:00Z',
    ...overrides,
  }
}

function attachScrollMetrics(
  el: HTMLElement,
  initial: { scrollHeight: number; clientHeight: number; scrollTop?: number },
) {
  const metrics = {
    scrollHeight: initial.scrollHeight,
    clientHeight: initial.clientHeight,
    scrollTop: initial.scrollTop ?? Math.max(0, initial.scrollHeight - initial.clientHeight),
  }
  const clamp = (value: number) =>
    Math.max(0, Math.min(value, Math.max(0, metrics.scrollHeight - metrics.clientHeight)))

  Object.defineProperty(el, 'scrollHeight', {
    configurable: true,
    get: () => metrics.scrollHeight,
  })
  Object.defineProperty(el, 'clientHeight', {
    configurable: true,
    get: () => metrics.clientHeight,
  })
  Object.defineProperty(el, 'scrollTop', {
    configurable: true,
    get: () => metrics.scrollTop,
    set: (next: number) => {
      metrics.scrollTop = clamp(Number(next) || 0)
    },
  })
  return {
    metrics,
    resize(next: { scrollHeight?: number; clientHeight?: number }) {
      if (next.scrollHeight !== undefined) metrics.scrollHeight = next.scrollHeight
      if (next.clientHeight !== undefined) {
        metrics.clientHeight = next.clientHeight
        metrics.scrollTop = clamp(metrics.scrollTop)
      }
    },
  }
}

describe('ChatPanel and GroupChatPanel auto-scroll behavior', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('scrolls ChatPanel to the latest message after sending even when previously scrolled up or racing with scroll events', async () => {
    const resizeCallbacks: ResizeObserverCallback[] = []
    class MockResizeObserver {
      constructor(cb: ResizeObserverCallback) {
        resizeCallbacks.push(cb)
      }
      observe() {}
      disconnect() {}
      unobserve() {}
    }
    vi.stubGlobal('ResizeObserver', MockResizeObserver)

    const initialTurns = [makeTurn(1), makeTurn(2), makeTurn(3)]
    const wrapper = mount(ChatPanel, {
      props: {
        bot: sampleBot,
        bots: [sampleBot],
        draft: '请帮我总结一下',
        conversation: { id: 'b1', turns: initialTurns },
        session: activeSession,
        taskState: () => '已完成',
      },
      global: { stubs: { Teleport: true } },
    })

    const triggerResize = () => {
      for (const cb of resizeCallbacks) cb([], {} as ResizeObserver)
    }

    const logEl = wrapper.get('.chat-log').element as HTMLElement
    const { metrics, resize } = attachScrollMetrics(logEl, {
      scrollHeight: 1600,
      clientHeight: 500,
      scrollTop: 1100,
    })
    triggerResize()
    await flushPromises()
    expect(metrics.scrollTop).toBe(1100)
    expect(wrapper.find('.jump-latest').exists()).toBe(false)

    // User manually scrolls up and reads earlier turns.
    logEl.scrollTop = 200
    await wrapper.get('.chat-log').trigger('scroll')
    expect(wrapper.find('.jump-latest').exists()).toBe(true)

    // Background turn update while scrolled up must NOT force-scroll.
    resize({ scrollHeight: 1750 })
    await wrapper.setProps({
      conversation: { id: 'b1', turns: [...initialTurns, makeTurn(4)] },
    })
    triggerResize()
    expect(metrics.scrollTop).toBe(200)
    expect(wrapper.find('.jump-latest').exists()).toBe(true)

    // User sends a new message: submission becomes busy, then accepted, composer shrinks,
    // and a stale scroll event fires BEFORE the new turn renders & ResizeObserver runs.
    await wrapper.setProps({
      submission: {
        busy: true,
        error: '',
        accepted: '',
        sentDraft: '请帮我总结一下',
        request: { text: '请帮我总结一下', client_request_id: 'req-5' },
      },
    })
    await flushPromises()
    expect(metrics.scrollTop).toBe(1250)
    expect(wrapper.find('.jump-latest').exists()).toBe(false)

    // Accepted clears draft & shows pendingSync (clientHeight shrinks briefly), then new turn arrives.
    resize({ clientHeight: 475 })
    await wrapper.setProps({
      draft: '',
      submission: { accepted: 't-5' },
    })
    await flushPromises()
    expect(metrics.scrollTop).toBe(1275)

    // Simulate composer expanding back as pendingSync clears, AND new turn increasing scrollHeight,
    // while a queued scroll event arrives before ResizeObserver runs.
    resize({ clientHeight: 500, scrollHeight: 1950 })
    await wrapper.get('.chat-log').trigger('scroll')
    expect(wrapper.find('.jump-latest').exists()).toBe(false)

    await wrapper.setProps({
      conversation: {
        id: 'b1',
        turns: [...initialTurns, makeTurn(4), makeTurn(5, { prompt: '请帮我总结一下', reply: '', state: 'running' })],
      },
    })
    await flushPromises()
    expect(metrics.scrollTop).toBe(1450)
    expect(wrapper.find('.jump-latest').exists()).toBe(false)

    // Streaming live reply expands scrollHeight; even if a scroll event fires before ResizeObserver,
    // auto-follow stays active and pins to the latest bottom.
    resize({ scrollHeight: 2200 })
    await wrapper.get('.chat-log').trigger('scroll')
    await wrapper.setProps({
      liveChat: { 't-5': { task_id: 't-5', text: '这是很长的流式回复内容…' } },
    })
    await flushPromises()
    expect(metrics.scrollTop).toBe(1700)
    expect(wrapper.find('.jump-latest').exists()).toBe(false)

    wrapper.unmount()
  })

  it('keeps following bottom when composer shrinks on send while already at the bottom', async () => {
    const wrapper = mount(ChatPanel, {
      props: {
        bot: sampleBot,
        bots: [sampleBot],
        draft: '第一行\n第二行\n第三行',
        conversation: { id: 'b1', turns: [makeTurn(1), makeTurn(2)] },
        session: activeSession,
        taskState: () => '已完成',
      },
      global: { stubs: { Teleport: true } },
    })

    const logEl = wrapper.get('.chat-log').element as HTMLElement
    // Multi-line composer reduced clientHeight to 440; user is at the very bottom (1000 - 440 = 560).
    const { metrics, resize } = attachScrollMetrics(logEl, {
      scrollHeight: 1000,
      clientHeight: 440,
      scrollTop: 560,
    })
    await wrapper.get('.chat-log').trigger('scroll')

    // Accepted clears multi-line draft -> clientHeight grows to 500 -> browser clamps scrollTop to 500,
    // and new turn expands scrollHeight to 1200 before the queued scroll event fires.
    await wrapper.setProps({ draft: '', submission: { accepted: 't-3' } })
    resize({ clientHeight: 500, scrollHeight: 1200 })
    await wrapper.get('.chat-log').trigger('scroll')
    expect(wrapper.find('.jump-latest').exists()).toBe(false)

    await wrapper.setProps({
      conversation: {
        id: 'b1',
        turns: [makeTurn(1), makeTurn(2), makeTurn(3, { prompt: '第一行\n第二行\n第三行', reply: '', state: 'running' })],
      },
    })
    await flushPromises()
    expect(metrics.scrollTop).toBe(700)
    expect(wrapper.find('.jump-latest').exists()).toBe(false)

    wrapper.unmount()
  })

  it('scrolls GroupChatPanel to the latest message after sending while scrolled up', async () => {
    const initialMessages = [makeGroupMessage(1), makeGroupMessage(2)]
    const wrapper = mount(GroupChatPanel, {
      props: {
        group: sampleGroup,
        bots: [sampleBot],
        draft: '@研究助手 一起看看',
        conversation: { id: 'g1', group: sampleGroup, messages: initialMessages },
        session: activeSession,
        taskState: () => '已完成',
      },
      global: { stubs: { Teleport: true } },
    })

    const logEl = wrapper.get('.chat-log').element as HTMLElement
    const { metrics, resize } = attachScrollMetrics(logEl, {
      scrollHeight: 1400,
      clientHeight: 500,
      scrollTop: 900,
    })
    await wrapper.get('.chat-log').trigger('scroll')

    // Scroll up
    logEl.scrollTop = 120
    await wrapper.get('.chat-log').trigger('scroll')
    expect(wrapper.find('.jump-latest').exists()).toBe(true)

    // Send group message
    await wrapper.setProps({
      submission: {
        busy: true,
        error: '',
        accepted: '',
        sentDraft: '@研究助手 一起看看',
        request: { text: '@研究助手 一起看看', client_request_id: 'grp-req-3' },
      },
    })
    await flushPromises()
    expect(metrics.scrollTop).toBe(900)
    expect(wrapper.find('.jump-latest').exists()).toBe(false)

    await wrapper.setProps({
      draft: '',
      submission: { accepted: '3' },
    })
    resize({ scrollHeight: 1620 })
    await wrapper.get('.chat-log').trigger('scroll')
    await wrapper.setProps({
      conversation: {
        id: 'g1',
        group: sampleGroup,
        messages: [...initialMessages, makeGroupMessage(3, { body: '@研究助手 一起看看' })],
      },
    })
    await flushPromises()

    expect(metrics.scrollTop).toBe(1120)
    expect(wrapper.find('.jump-latest').exists()).toBe(false)

    wrapper.unmount()
  })
})
