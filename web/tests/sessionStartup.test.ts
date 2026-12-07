import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import App from '@/App.vue'
import { setCsrfProvider } from '@/api/client'
import AuthScreen from '@/components/auth/AuthScreen.vue'
import type { Bot, ChatGroup, Conversation, GroupConversation, SessionInfo, TaskDetail, Workspace } from '@/types'

const session: SessionInfo = {
  csrf: 'synthetic-token',
  settings: false,
  password_minimum: 8,
  chat: true,
  chat_open: true,
}

function pendingResponse() {
  let respond!: (response: Response) => void
  const response = new Promise<Response>((resolve) => { respond = resolve })
  return { response, respond }
}

enableAutoUnmount(afterEach)

afterEach(() => {
  setCsrfProvider(() => undefined)
  vi.unstubAllGlobals()
})

describe('session check on page load', () => {
  it('shows the workspace after a valid session without mounting the sign-in screen', async () => {
    const sessionCheck = pendingResponse()
    vi.stubGlobal('fetch', vi.fn().mockReturnValueOnce(sessionCheck.response).mockResolvedValue(Response.json([])))
    vi.stubGlobal('EventSource', class extends EventTarget {
      close() {}
    })
    const wrapper = mount(App)

    expect(wrapper.get('[role="status"]').text()).toContain('正在连接')
    expect(wrapper.find('.signin').exists()).toBe(false)
    expect(wrapper.find('.workspace').exists()).toBe(false)

    sessionCheck.respond(Response.json(session))
    await flushPromises()

    expect(wrapper.find('.workspace').exists()).toBe(true)
    expect(wrapper.find('.signin').exists()).toBe(false)
  })

  it.each([
    { required: false, field: '#password' },
    { required: true, field: '#setup-password' },
  ])('waits for initialization status after a 401 (required=$required)', async ({ required, field }) => {
    const setupCheck = pendingResponse()
    vi.stubGlobal('fetch', vi.fn()
      .mockResolvedValueOnce(Response.json({}, { status: 401 }))
      .mockReturnValueOnce(setupCheck.response))
    const wrapper = mount(App)
    await flushPromises()

    expect(wrapper.find('.signin').exists()).toBe(false)

    setupCheck.respond(Response.json({ required, password_minimum: 8, setup_link_required: false }))
    await flushPromises()

    expect(wrapper.find(`.signin ${field}`).exists()).toBe(true)
    expect(wrapper.find('#confirm-password').exists()).toBe(required)
  })

  it('shows a connection error when the session check fails', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('Failed to fetch')))
    const wrapper = mount(App)
    await flushPromises()

    expect(wrapper.get('[role="alert"]').text()).toContain('无法连接到工作台')
    expect(wrapper.find('.signin').exists()).toBe(false)
  })

  it('shows 密码错误 on invalid login and follows the server setup state', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        const method = init?.method ?? 'GET'
        if (url === '/api/session' && method === 'GET') {
          return Response.json({ code: 'unauthorized', message: '请先登录' }, { status: 401 })
        }
        if (url === '/api/setup' && method === 'GET') {
          return Response.json({ required: false, password_minimum: 8, setup_link_required: false })
        }
        if (url === '/api/setup' && method === 'POST') {
          return Response.json({ code: 'already_initialized', message: '管理员密码已设置' }, { status: 409 })
        }
        if (url === '/api/session' && method === 'POST') {
          const body = JSON.parse(String(init?.body ?? '{}')) as { password?: string }
          if (body.password === 'wrong-pass') {
            return Response.json({ code: 'invalid_login', message: '密码错误' }, { status: 401 })
          }
          return Response.json(
            { code: 'setup_required', message: '尚未设置管理员密码，请先完成首次初始化' },
            { status: 409 },
          )
        }
        return Response.json({})
      }),
    )

    const wrapper = mount(App)
    await flushPromises()

    await wrapper.get('#password').setValue('wrong-pass')
    await wrapper.get('form.auth-form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('.auth-feedback.error').text()).toBe('密码错误')
    expect(wrapper.find('#setup-password').exists()).toBe(false)

    await wrapper.get('#password').setValue('trigger-setup')
    await wrapper.get('form.auth-form').trigger('submit')
    await flushPromises()
    expect(wrapper.find('#setup-password').exists()).toBe(true)
    expect(wrapper.get('.auth-feedback.error').text()).toBe('尚未设置管理员密码，请先完成首次初始化')

    await wrapper.get('#setup-password').setValue('Setup1!X')
    await wrapper.get('#confirm-password').setValue('Setup1!X')
    await wrapper.get('form.auth-form').trigger('submit')
    await flushPromises()
    expect(wrapper.find('#setup-password').exists()).toBe(false)
    expect((wrapper.get('#password').element as HTMLInputElement).value).toBe('')
  })

  it('restores a cookie session on reload and shows login after revocation', async () => {
    let hasSessionCookie = false
    vi.stubGlobal('EventSource', class extends EventTarget {
      close() {}
    })
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const method = init?.method ?? 'GET'
      if (url === '/api/session' && method === 'GET') {
        if (hasSessionCookie && init?.credentials === 'same-origin') {
          return Response.json(session)
        }
        return Response.json({ code: 'unauthorized', message: '请先登录' }, { status: 401 })
      }
      if (url === '/api/setup' && method === 'GET') {
        return Response.json({ required: false, password_minimum: 8, setup_link_required: false })
      }
      if (url === '/api/session' && method === 'POST') {
        hasSessionCookie = init?.credentials === 'same-origin'
        return Response.json(session)
      }
      return Response.json([])
    })
    vi.stubGlobal('fetch', fetchMock)

    const firstMount = mount(App)
    await flushPromises()
    await firstMount.get('#password').setValue('Abcdef1!')
    await firstMount.get('form.auth-form').trigger('submit')
    await flushPromises()

    expect(firstMount.find('.workspace').exists()).toBe(true)
    firstMount.unmount()

    const secondMount = mount(App)
    await flushPromises()
    expect(secondMount.find('.workspace').exists()).toBe(true)
    expect(secondMount.find('.signin').exists()).toBe(false)
    secondMount.unmount()

    hasSessionCookie = false
    const thirdMount = mount(App)
    await flushPromises()
    expect(thirdMount.find('.signin').exists()).toBe(true)
  })
})

describe('auth password visibility button placement', () => {
  it('places the visibility toggle inside each password field input group and removes bottom checkbox', async () => {
    const unlock = mount(AuthScreen, {
      props: {
        setup: { required: false, password_minimum: 8, setup_link_required: false },
        setupToken: '',
        locking: false,
        message: '',
      },
    })
    expect(unlock.find('.auth-mobile-reveal').exists()).toBe(false)
    const unlockInput = unlock.get('#password')
    const unlockBtn = unlock.get('.input-with-action .input-visibility-btn')
    expect(unlockInput.attributes('type')).toBe('password')
    expect(unlockBtn.text()).toBe('显示')
    await unlockBtn.trigger('click')
    expect(unlockInput.attributes('type')).toBe('text')
    expect(unlockBtn.text()).toBe('隐藏')

    const firstSetup = mount(AuthScreen, {
      props: {
        setup: { required: true, password_minimum: 8, setup_link_required: false },
        setupToken: '',
        locking: false,
        message: '',
      },
    })
    expect(firstSetup.find('.auth-mobile-reveal').exists()).toBe(false)
    const setupButtons = firstSetup.findAll('.input-with-action .input-visibility-btn')
    expect(setupButtons).toHaveLength(2)
    await setupButtons[0]!.trigger('click')
    expect(firstSetup.get('#setup-password').attributes('type')).toBe('text')
    expect(firstSetup.get('#confirm-password').attributes('type')).toBe('password')
  })
})

describe('new administrator password form', () => {
  it('requires the password policy during first setup', async () => {
    const wrapper = mount(AuthScreen, {
      props: {
        setup: { required: true, password_minimum: 8, setup_link_required: false },
        setupToken: '',
        locking: false,
        message: '',
      },
    })
    const input = wrapper.get('#setup-password')
    const requirements = wrapper.get('#setup-password-requirements')
    const form = wrapper.get('form')
    const button = wrapper.get('button[type="submit"]')
    expect(requirements.text()).toContain('至少 8 位，包含大写字母、小写字母、数字和符号')

    await input.setValue('Àà９🔒用户密')
    expect(requirements.text()).toContain('至少需要 8 位')
    await input.setValue('Abcdef12')
    expect(requirements.text()).toContain('还需包含符号')
    expect(button.attributes('disabled')).toBeDefined()
    await form.trigger('submit')
    expect(wrapper.emitted('submit')).toBeUndefined()

    const validPassword = 'Àà９🔒用户密码'
    await input.setValue(validPassword)
    await wrapper.get('#confirm-password').setValue(validPassword)
    expect(button.attributes('disabled')).toBeUndefined()
    await form.trigger('submit')
    expect(wrapper.emitted('submit')).toEqual([[
      {
        password: '',
        newPassword: validPassword,
        confirmPassword: validPassword,
        setupToken: '',
      },
    ]])
  })
})

it('submits the initialization code entered for a remote HTTP setup', async () => {
  const fetchMock = vi.fn(async (input: string, init?: RequestInit) => {
    if (input.endsWith('/session')) return new Response(null, { status: 401 })
    if (input.endsWith('/setup')) {
      return init?.method === 'POST'
        ? new Response(null, { status: 403 })
        : Response.json({ required: true, password_minimum: 8, setup_link_required: true })
    }
    return Response.json([])
  })
  vi.stubGlobal('fetch', fetchMock)
  const wrapper = mount(App)
  await flushPromises()
  const form = wrapper.get('.auth-form')
  const button = form.get('button[type="submit"]')
  await form.get('#setup-password').setValue('Setup1!X')
  await form.get('#confirm-password').setValue('Setup1!X')
  expect(button.attributes('disabled')).toBeDefined()
  await form.get('#setup-code').setValue(' sample-setup-code ')
  expect(button.attributes('disabled')).toBeUndefined()
  await form.trigger('submit')
  await flushPromises()
  const post = fetchMock.mock.calls.find(([input, init]) => input.endsWith('/setup') && init?.method === 'POST')
  expect(JSON.parse(post?.[1]?.body as string)).toMatchObject({ setup_token: 'sample-setup-code' })
})

describe('task detail back navigation', () => {
  const bot: Bot = {
    id: 'b1',
    name: '主管',
    role: '协调开发',
    pinned: false,
    queued: 0,
    appearance: { color: 'mint', shape: 'round', style: 'volume', eyes: 'wink', followState: true },
  }

  const taskDetail: TaskDetail = {
    id: 't-1',
    bot_id: 'b1',
    goal: '创建项目工程',
    kind: 'chat',
    state: 'succeeded',
    version: 1,
    message: '已完成',
    created_at: '2026-12-02T00:00:00Z',
    updated_at: '2026-12-02T00:00:05Z',
    allowed_actions: [],
    recent_events: [
      { id: 1, task_id: 't-1', type: 'step', message: '初始化工程', time: '2026-12-02T00:00:02Z' },
    ],
  }

  const conversation: Conversation = {
    id: 'b1',
    turns: [
      {
        id: 1,
        task_id: 't-1',
        kind: 'chat',
        prompt: '要工程项目',
        reply: '已创建完成',
        state: 'succeeded',
        message: '已完成',
        created_at: '2026-12-02T00:00:00Z',
        steps: taskDetail.recent_events,
      },
    ],
  }

  const workspace: Workspace = {
    pages: [],
    can_takeover: false,
    can_release: false,
    task: taskDetail,
  }

  function stubAppApis() {
    class MockEventSource extends EventTarget {
      static instances: MockEventSource[] = []
      onopen: ((ev: Event) => void) | null = null
      onmessage: ((ev: MessageEvent<string>) => void) | null = null
      onerror: ((ev: Event) => void) | null = null

      constructor(public url: string) {
        super()
        MockEventSource.instances.push(this)
      }

      emitReady(fresh = true) {
        this.dispatchEvent(new MessageEvent('ready', { data: JSON.stringify({ fresh }) }))
      }

      close() {}
    }
    vi.stubGlobal('EventSource', MockEventSource)
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        if (url === '/api/session') return Response.json(session)
        if (url === '/api/bots') return Response.json([bot])
        if (url === '/api/groups') return Response.json([])
        if (url === '/api/bots/b1/conversation') return Response.json(conversation)
        if (url === '/api/bots/b1/workspace') return Response.json(workspace)
        if (url === '/api/tasks/t-1') return Response.json(taskDetail)
        return Response.json([])
      }),
    )
    return MockEventSource
  }

  it('returns directly to chat on mobile when opened from chat, and to workspace when opened from workspace', async () => {
    vi.useFakeTimers()
    try {
      vi.stubGlobal(
        'matchMedia',
        vi.fn((query: string) => ({
          matches: query.includes('max-width: 850px'),
          media: query,
          addEventListener: vi.fn(),
          removeEventListener: vi.fn(),
        })),
      )
      const MockEventSource = stubAppApis()
      const wrapper = mount(App)
      await flushPromises()
      MockEventSource.instances[0]?.emitReady(true)
      await vi.advanceTimersByTimeAsync(150)
      await flushPromises()

      await wrapper.get('.bot-row').trigger('click')
      await flushPromises()
      expect(wrapper.get('.workspace').attributes('data-mobile')).toBe('chat')

      // Open process detail from chat -> back goes directly to chat
      await wrapper.get('.chat-process').trigger('click')
      await flushPromises()
      expect(wrapper.get('.workspace').attributes('data-mobile')).toBe('inspector')
      expect(wrapper.find('.task-inspector').exists()).toBe(true)
      const backFromChat = wrapper.get('.inspector-head > button.mobile-only')
      expect(backFromChat.attributes('aria-label')).toBe('返回对话')

      await backFromChat.trigger('click')
      await flushPromises()
      expect(wrapper.get('.workspace').attributes('data-mobile')).toBe('chat')
      expect(wrapper.find('.task-inspector').exists()).toBe(false)

      // Open task detail from workspace -> back returns to workspace
      await wrapper.get('.header-inspector').trigger('click')
      await flushPromises()
      expect(wrapper.get('.workspace').attributes('data-mobile')).toBe('inspector')

      await wrapper.get('.screen-task-link').trigger('click')
      await flushPromises()
      expect(wrapper.find('.task-inspector').exists()).toBe(true)
      const backFromWorkspace = wrapper.get('.inspector-head > button.mobile-only')
      expect(backFromWorkspace.attributes('aria-label')).toBe('返回工作区')

      await backFromWorkspace.trigger('click')
      await flushPromises()
      expect(wrapper.get('.workspace').attributes('data-mobile')).toBe('inspector')
      expect(wrapper.find('.task-inspector').exists()).toBe(false)
      expect(wrapper.find('.bot-screen').exists()).toBe(true)
    } finally {
      vi.useRealTimers()
    }
  })

  it('closes the desktop inspector when returning from chat-opened task detail if it was closed before', async () => {
    vi.useFakeTimers()
    try {
      vi.stubGlobal(
        'matchMedia',
        vi.fn((query: string) => ({
          matches: false,
          media: query,
          addEventListener: vi.fn(),
          removeEventListener: vi.fn(),
        })),
      )
      const MockEventSource = stubAppApis()
      const wrapper = mount(App)
      await flushPromises()
      MockEventSource.instances[0]?.emitReady(true)
      await vi.advanceTimersByTimeAsync(150)
      await flushPromises()

      expect(wrapper.get('.workspace').classes()).toContain('inspector-closed')

      await wrapper.get('.chat-process').trigger('click')
      await flushPromises()
      expect(wrapper.get('.workspace').classes()).not.toContain('inspector-closed')
      const desktopBack = wrapper.get('.task-inspector .back')
      expect(desktopBack.text()).toContain('返回对话')

      await desktopBack.trigger('click')
      await flushPromises()
      expect(wrapper.find('.task-inspector').exists()).toBe(false)
      expect(wrapper.get('.workspace').classes()).toContain('inspector-closed')

      // When workspace is already open, opening task detail from workspace returns to workspace
      await wrapper.get('.header-inspector').trigger('click')
      await flushPromises()
      await wrapper.get('.screen-task-link').trigger('click')
      await flushPromises()
      const desktopBackWorkspace = wrapper.get('.task-inspector .back')
      expect(desktopBackWorkspace.text()).toContain('返回工作区')

      await desktopBackWorkspace.trigger('click')
      await flushPromises()
      expect(wrapper.find('.task-inspector').exists()).toBe(false)
      expect(wrapper.get('.workspace').classes()).not.toContain('inspector-closed')
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('active bot and group persistence across reload', () => {
  const b1: Bot = {
    id: 'b1',
    name: '一号助手',
    role: '通用',
    pinned: false,
    queued: 0,
    appearance: { color: 'mint', shape: 'round', style: 'volume', eyes: 'wink', followState: true },
  }
  const b2: Bot = {
    id: 'b2',
    name: '二号助手',
    role: '研发',
    pinned: false,
    queued: 0,
    appearance: { color: 'sky', shape: 'round', style: 'volume', eyes: 'focused', followState: true },
  }
  const b3: Bot = {
    id: 'b3',
    name: '三号助手',
    role: '测试',
    pinned: false,
    queued: 0,
    appearance: { color: 'orange', shape: 'round', style: 'volume', eyes: 'round', followState: true },
  }
  const g1: ChatGroup = {
    id: 'g1',
    name: '研发群',
    topic: '协作开发',
    mode: 'discuss',
    max_rounds: 0,
    pinned: false,
    member_ids: ['b2', 'b3'],
    members: [b2, b3],
  }
  const g2: ChatGroup = {
    id: 'g2',
    name: '测试群',
    topic: '回归测试',
    mode: 'mention',
    max_rounds: 0,
    pinned: false,
    member_ids: ['b1', 'b3'],
    members: [b1, b3],
  }

  function stubWorkspaceApis(options?: {
    requireLogin?: boolean
    bots?: Bot[]
    groups?: ChatGroup[]
  }) {
    let loggedIn = !options?.requireLogin
    const botList = options?.bots ?? [b1, b2, b3]
    const groupList = options?.groups ?? [g1, g2]

    class MockEventSource extends EventTarget {
      static instances: MockEventSource[] = []
      onopen: ((ev: Event) => void) | null = null
      onmessage: ((ev: MessageEvent<string>) => void) | null = null
      onerror: ((ev: Event) => void) | null = null

      constructor(public url: string) {
        super()
        MockEventSource.instances.push(this)
      }

      emitReady(fresh = true) {
        this.dispatchEvent(new MessageEvent('ready', { data: JSON.stringify({ fresh }) }))
      }

      close() {}
    }

    vi.stubGlobal(
      'matchMedia',
      vi.fn((query: string) => ({
        matches: false,
        media: query,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      })),
    )
    vi.stubGlobal('EventSource', MockEventSource)
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        const method = init?.method ?? 'GET'
        if (url === '/api/session' && method === 'GET') {
          if (loggedIn) return Response.json(session)
          return Response.json({ code: 'unauthorized', message: '请先登录' }, { status: 401 })
        }
        if (url === '/api/setup' && method === 'GET') {
          return Response.json({ required: false, password_minimum: 8, setup_link_required: false })
        }
        if (url === '/api/session' && method === 'POST') {
          loggedIn = true
          return Response.json(session)
        }
        if (url === '/api/bots') return Response.json(botList)
        if (url === '/api/groups') return Response.json(groupList)
        if (url.startsWith('/api/bots/') && url.endsWith('/conversation')) {
          const id = url.split('/')[3] || 'b1'
          const conv: Conversation = { id, turns: [] }
          return Response.json(conv)
        }
        if (url.startsWith('/api/bots/') && url.endsWith('/workspace')) {
          return Response.json({ pages: [], can_takeover: false, can_release: false } satisfies Workspace)
        }
        if (url.startsWith('/api/groups/') && url.endsWith('/conversation')) {
          const id = url.split('/')[3] || 'g1'
          const group = groupList.find((item) => item.id === id) ?? g1
          const conv: GroupConversation = { id, group, messages: [] }
          return Response.json(conv)
        }
        return Response.json([])
      }),
    )
    return MockEventSource
  }

  beforeEach(() => {
    window.sessionStorage.clear()
  })

  afterEach(() => {
    window.sessionStorage.clear()
    vi.useRealTimers()
  })

  it('stays in the selected group chat when the page reloads instead of jumping back to a bot', async () => {
    vi.useFakeTimers()
    const MockEventSource = stubWorkspaceApis()

    const firstMount = mount(App)
    await flushPromises()
    MockEventSource.instances.at(-1)?.emitReady(true)
    await vi.advanceTimersByTimeAsync(150)
    await flushPromises()

    expect(firstMount.get('#chat-title').text()).toBe('一号助手')
    expect(firstMount.find('.single-chat').exists()).toBe(true)

    await firstMount.get('.group-row').trigger('click')
    await flushPromises()

    expect(firstMount.get('#chat-title').text()).toBe('研发群')
    expect(firstMount.find('.group-chat').exists()).toBe(true)
    expect(window.sessionStorage.getItem('botora.activeGroup')).toBe('g1')
    expect(window.sessionStorage.getItem('botora.activeBot')).toBe('b2')

    firstMount.unmount()

    const reloadedMount = mount(App)
    await flushPromises()
    MockEventSource.instances.at(-1)?.emitReady(true)
    await vi.advanceTimersByTimeAsync(150)
    await flushPromises()

    expect(reloadedMount.get('#chat-title').text()).toBe('研发群')
    expect(reloadedMount.find('.group-chat').exists()).toBe(true)
    expect(reloadedMount.find('.single-chat').exists()).toBe(false)
    expect(reloadedMount.get('.group-row').attributes('aria-current')).toBe('true')
    expect(reloadedMount.find('.bot-row:not(.group-row)[aria-current="true"]').exists()).toBe(false)

    // Switching back to a bot clears the stored group and stays on that bot on next reload.
    await reloadedMount.get('.bot-row').trigger('click')
    await flushPromises()
    expect(reloadedMount.get('#chat-title').text()).toBe('一号助手')
    expect(window.sessionStorage.getItem('botora.activeGroup')).toBeNull()
    expect(window.sessionStorage.getItem('botora.activeBot')).toBe('b1')

    reloadedMount.unmount()

    const afterBotSwitch = mount(App)
    await flushPromises()
    MockEventSource.instances.at(-1)?.emitReady(true)
    await vi.advanceTimersByTimeAsync(150)
    await flushPromises()

    expect(afterBotSwitch.get('#chat-title').text()).toBe('一号助手')
    expect(afterBotSwitch.find('.single-chat').exists()).toBe(true)
    expect(afterBotSwitch.find('.group-chat').exists()).toBe(false)
  })

  it('restores the active group chat after re-login when session expires', async () => {
    vi.useFakeTimers()
    window.sessionStorage.setItem('botora.activeGroup', 'g1')
    window.sessionStorage.setItem('botora.activeBot', 'b2')
    const MockEventSource = stubWorkspaceApis({ requireLogin: true })

    const wrapper = mount(App)
    await flushPromises()
    expect(wrapper.find('.signin').exists()).toBe(true)

    await wrapper.get('#password').setValue('Abcdef1!')
    await wrapper.get('form.auth-form').trigger('submit')
    await flushPromises()
    MockEventSource.instances.at(-1)?.emitReady(true)
    await vi.advanceTimersByTimeAsync(150)
    await flushPromises()

    expect(wrapper.get('#chat-title').text()).toBe('研发群')
    expect(wrapper.find('.group-chat').exists()).toBe(true)
  })

  it('falls back cleanly when the stored group no longer exists on reload', async () => {
    vi.useFakeTimers()
    window.sessionStorage.setItem('botora.activeGroup', 'g-deleted')
    window.sessionStorage.setItem('botora.activeBot', 'b2')
    const MockEventSource = stubWorkspaceApis({ groups: [g2] })

    const wrapper = mount(App)
    await flushPromises()
    MockEventSource.instances.at(-1)?.emitReady(true)
    await vi.advanceTimersByTimeAsync(150)
    await flushPromises()

    expect(wrapper.get('#chat-title').text()).toBe('测试群')
    expect(wrapper.find('.group-chat').exists()).toBe(true)
    expect(window.sessionStorage.getItem('botora.activeGroup')).toBe('g2')
    expect(window.sessionStorage.getItem('botora.activeBot')).toBe('b1')
  })

  it('falls back to bot mode when stored group was deleted and no groups remain', async () => {
    vi.useFakeTimers()
    window.sessionStorage.setItem('botora.activeGroup', 'g-deleted')
    window.sessionStorage.setItem('botora.activeBot', 'b2')
    const MockEventSource = stubWorkspaceApis({ groups: [] })

    const wrapper = mount(App)
    await flushPromises()
    MockEventSource.instances.at(-1)?.emitReady(true)
    await vi.advanceTimersByTimeAsync(150)
    await flushPromises()

    expect(wrapper.get('#chat-title').text()).toBe('二号助手')
    expect(wrapper.find('.single-chat').exists()).toBe(true)
    expect(window.sessionStorage.getItem('botora.activeGroup')).toBeNull()
    expect(window.sessionStorage.getItem('botora.activeBot')).toBe('b2')
  })

  it('re-aligns activeBot to a current group member on reload if stored bot was removed from the group', async () => {
    vi.useFakeTimers()
    window.sessionStorage.setItem('botora.activeGroup', 'g1')
    window.sessionStorage.setItem('botora.activeBot', 'b1')
    const MockEventSource = stubWorkspaceApis()

    const wrapper = mount(App)
    await flushPromises()
    MockEventSource.instances.at(-1)?.emitReady(true)
    await vi.advanceTimersByTimeAsync(150)
    await flushPromises()

    expect(wrapper.get('#chat-title').text()).toBe('研发群')
    expect(wrapper.find('.group-chat').exists()).toBe(true)
    expect(window.sessionStorage.getItem('botora.activeGroup')).toBe('g1')
    expect(window.sessionStorage.getItem('botora.activeBot')).toBe('b2')
  })
})
