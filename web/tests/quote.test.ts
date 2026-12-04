import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import ChatPanel from '@/components/chat/ChatPanel.vue'
import GroupChatPanel from '@/components/chat/GroupChatPanel.vue'
import { useMessageSubmissions } from '@/composables/useMessageSubmissions'
import type { Bot, ChatGroup, SessionInfo } from '@/types'

const sampleBots: Bot[] = [
  {
    id: 'b1',
    name: '产品策划',
    role: '产品设计与拆解',
    queued: 0,
    appearance: { color: 'teal', shape: 'round', style: 'volume', eyes: 'round' },
    pinned: false,
  },
  {
    id: 'b2',
    name: '技术架构',
    role: '架构与代码评审',
    queued: 0,
    appearance: { color: 'blue', shape: 'hexagon', style: 'volume', eyes: 'focused' },
    pinned: false,
  },
]

const sampleGroup: ChatGroup = {
  id: 'g1',
  name: '评审组',
  topic: '',
  mode: 'mention',
  max_rounds: 2,
  pinned: false,
  member_ids: ['b1', 'b2'],
  members: sampleBots,
  active_run: null,
}

const activeSession: SessionInfo = {
  csrf: 'csrf-token',
  settings: true,
  password_minimum: 8,
  chat: true,
  chat_open: true,
}

describe('Message quoting without echoing quoted text into sent body', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('keeps ChatPanel draft clean, sends structured quote, clears on accept, and renders compact quote card', async () => {
    const wrapper = mount(ChatPanel, {
      props: {
        bot: sampleBots[0]!,
        bots: sampleBots,
        draft: '',
        session: activeSession,
        taskState: () => '已完成',
        conversation: {
          id: 'b1',
          turns: [
            {
              id: 1,
              task_id: 't1',
              kind: 'chat',
              prompt: '第一轮问题',
              reply: '这是一段很长的模型回复\n第二行补充说明',
              state: 'succeeded',
              message: '已完成',
              created_at: '2026-11-24T12:00:00Z',
            },
          ],
        },
      },
      global: { stubs: { Teleport: true } },
    })

    // Quote the assistant message via hover action button
    await wrapper.get('.assistant-actions button[aria-label="引用"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('.quote-strip').text()).toContain('产品策划')
    expect(wrapper.find('.quote-strip').text()).toContain('这是一段很长的模型回复 第二行补充说明')

    // Type user's reply and submit
    const draft = '第二行具体是什么意思？'
    await wrapper.setProps({ draft })
    await wrapper.find('form.chat-compose').trigger('submit')

    // Draft must NOT be rewritten to contain 「...」
    const draftUpdates = wrapper.emitted('update:draft') ?? []
    expect(draftUpdates.some(([val]) => String(val).includes('「'))).toBe(false)

    // Payload emits structured quote separately
    const sent = wrapper.emitted('send')
    expect(sent).toHaveLength(1)
    expect(sent?.[0]?.[0]).toEqual({
      imageIds: [],
      fileIds: [],
      quote: {
        text: '这是一段很长的模型回复\n第二行补充说明',
        role: 'assistant',
        sender_name: '产品策划',
        task_id: 't1',
      },
    })

    // Accepting submission clears quote strip cleanly
    await wrapper.setProps({
      submission: { accepted: 't2', busy: false },
    })
    await flushPromises()
    expect(wrapper.find('.quote-strip').exists()).toBe(false)

    // Rendering a quoted turn keeps user bubble text clean and renders compact quote card below
    await wrapper.setProps({
      conversation: {
        id: 'b1',
        turns: [
          {
            id: 1,
            task_id: 't1',
            kind: 'chat',
            prompt: '第一轮问题',
            reply: '这是一段很长的模型回复\n第二行补充说明',
            state: 'succeeded',
            message: '已完成',
            created_at: '2026-11-24T12:00:00Z',
          },
          {
            id: 2,
            task_id: 't2',
            kind: 'chat',
            prompt: '第二行具体是什么意思？',
            quote: {
              text: '这是一段很长的模型回复\n第二行补充说明',
              role: 'assistant',
              sender_name: '产品策划',
              task_id: 't1',
            },
            state: 'running',
            message: '处理中',
            created_at: '2026-11-24T12:01:00Z',
          },
        ],
      },
    })
    await flushPromises()

    const bubbles = wrapper.findAll('.chat-bubble.prompt')
    expect(bubbles[1]!.text()).toBe('第二行具体是什么意思？')
    const quoteCard = wrapper.get('.message-quote-card')
    expect(quoteCard.text()).toContain('产品策划：')
    expect(quoteCard.text()).toContain('这是一段很长的模型回复 第二行补充说明')

    // Clicking quote card jumps to and highlights original assistant message when present
    const scrollSpy = vi.fn()
    const targetEl = wrapper.get('[data-message-key="assistant:t1"]').element as HTMLElement
    targetEl.scrollIntoView = scrollSpy
    await quoteCard.trigger('click')
    expect(scrollSpy).toHaveBeenCalledTimes(1)
    expect(targetEl.classList.contains('quote-target-flash')).toBe(true)

    // Clicking quote card whose target isn't in DOM toggles inline expansion
    await wrapper.setProps({
      conversation: {
        id: 'b1',
        turns: [
          {
            id: 2,
            task_id: 't2',
            kind: 'chat',
            prompt: '第二行具体是什么意思？',
            quote: {
              text: '第一行\n第二行',
              role: 'assistant',
              sender_name: '产品策划',
              task_id: 'deleted-task',
            },
            state: 'succeeded',
            message: '已完成',
            created_at: '2026-11-24T12:01:00Z',
          },
        ],
      },
    })
    await flushPromises()
    const orphanCard = wrapper.get('.message-quote-card')
    expect(orphanCard.classes()).not.toContain('expanded')
    await orphanCard.trigger('click')
    expect(orphanCard.classes()).toContain('expanded')
    expect(orphanCard.get('.message-quote-text').text()).toBe('第一行\n第二行')

    wrapper.unmount()
  })

  it('keeps GroupChatPanel quote separated so quoted @mentions do not trigger false mentions', async () => {
    const wrapper = mount(GroupChatPanel, {
      props: {
        group: sampleGroup,
        bots: sampleBots,
        draft: '',
        session: activeSession,
        taskState: () => '已完成',
        conversation: {
          id: 'g1',
          group: sampleGroup,
          messages: [
            {
              id: 10,
              group_id: 'g1',
              sender_type: 'bot',
              sender_bot_id: 'b1',
              body: '请 @技术架构 确认方案',
              state: 'succeeded',
              created_at: '2026-11-24T12:00:00Z',
            },
          ],
        },
      },
      global: { stubs: { Teleport: true } },
    })

    await wrapper.get('.message-hover-actions button[title="引用"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('.quote-strip').text()).toContain('产品策划')

    await wrapper.setProps({ draft: '收到，我也同意' })
    await wrapper.find('form.chat-compose').trigger('submit')

    const sent = wrapper.emitted('send')
    expect(sent).toHaveLength(1)
    expect(sent?.[0]?.[0]).toEqual({
      mentions: [],
      imageIds: [],
      fileIds: [],
      quote: {
        text: '请 @技术架构 确认方案',
        role: 'bot',
        sender_name: '产品策划',
        message_id: 10,
      },
    })

    // User bubble only shows user's text while quote card shows the referenced message
    await wrapper.setProps({
      conversation: {
        id: 'g1',
        group: sampleGroup,
        messages: [
          {
            id: 11,
            group_id: 'g1',
            sender_type: 'user',
            body: '收到，我也同意',
            quote: {
              text: '请 @技术架构 确认方案',
              role: 'bot',
              sender_name: '产品策划',
              message_id: 10,
            },
            state: 'succeeded',
            created_at: '2026-11-24T12:01:00Z',
          },
        ],
      },
    })
    await flushPromises()
    expect(wrapper.get('.chat-bubble.prompt').text()).toBe('收到，我也同意')
    expect(wrapper.get('.message-quote-card').text()).toContain('产品策划：')
    wrapper.unmount()
  })

  it('preserves quote across failed submission retries in useMessageSubmissions', async () => {
    let fail = true
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => {
      if (fail) {
        return new Response(JSON.stringify({ message: 'temporary error' }), {
          status: 500,
          headers: { 'Content-Type': 'application/json' },
        })
      }
      return new Response(JSON.stringify({ id: 'task-ok' }), {
        status: 202,
        headers: { 'Content-Type': 'application/json' },
      })
    })
    vi.stubGlobal('fetch', fetchMock)

    const mgr = useMessageSubmissions({
      auth: ref(activeSession),
      groups: ref([sampleGroup]),
      isNarrow: ref(false),
      sessionCycle: () => 1,
      onSignedOut: vi.fn(),
      sync: async () => {},
      requestConfirmation: async () => true,
      notify: vi.fn(),
      selectGroup: vi.fn(),
    })

    mgr.drafts.value.b1 = '我的问题'
    await mgr.sendMessage('b1', false, {
      quote: { text: '原消息', role: 'assistant', sender_name: '产品策划', task_id: 't1' },
    })
    expect(mgr.submissions.value.b1?.error).toBeTruthy()
    expect(mgr.drafts.value.b1).toBe('我的问题')

    fail = false
    await mgr.sendMessage('b1', true)
    expect(mgr.submissions.value.b1?.accepted).toBe('task-ok')
    expect(mgr.drafts.value.b1).toBe('')
    const retryBody = JSON.parse(String(fetchMock.mock.calls[1]?.[1]?.body))
    expect(retryBody.text).toBe('我的问题')
    expect(retryBody.quote).toEqual({
      text: '原消息',
      role: 'assistant',
      sender_name: '产品策划',
      task_id: 't1',
    })
  })
})
